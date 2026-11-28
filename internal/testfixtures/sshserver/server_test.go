package sshserver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

func TestSSHServerProfilesAuthPTYAndJailedSFTP(t *testing.T) {
	srv, err := NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	for _, id := range []string{"jp-tokyo-01", "sg-bgp-02", "us-lax-03", "bad-vps-04", "lxc-nat-05"} {
		if srv.Port(id) <= 0 {
			t.Fatalf("missing port for profile %s", id)
		}
	}

	// Dynamic profile registration
	dyn, err := srv.RegisterProfile(Profile{
		HostID:        "dyn-node-01",
		Name:          "Dyn-Node-01",
		Username:      "root",
		Password:      DefaultTestPassword,
		AllowPassword: true,
	})
	if err != nil || dyn.Port <= 0 {
		t.Fatalf("RegisterProfile failed: %+v %v", dyn, err)
	}

	// Ed25519 pubkey auth against sg-bgp-02
	signer, err := gossh.ParsePrivateKey([]byte(srv.ClientEd25519PrivateKeyPEM()))
	if err != nil {
		t.Fatalf("ParsePrivateKey Ed25519: %v", err)
	}
	client, err := gossh.Dial("tcp", "127.0.0.1:"+itoa(srv.Port("sg-bgp-02")), &gossh.ClientConfig{
		User:            "ubuntu",
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(signer)},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("Ed25519 dial sg-bgp-02: %v", err)
	}
	defer client.Close()

	// Jailed SFTP: read /etc/sing-box/config.json, reject write to /readonly/locked.conf
	sc, err := sftp.NewClient(client)
	if err != nil {
		t.Fatalf("sftp.NewClient: %v", err)
	}
	defer sc.Close()

	f, err := sc.Open("/etc/sing-box/config.json")
	if err != nil {
		t.Fatalf("open config.json: %v", err)
	}
	_ = f.Close()

	if _, err := sc.OpenFile("/readonly/locked.conf", os.O_WRONLY|os.O_TRUNC); !os.IsPermission(err) {
		t.Fatalf("expected permission error on /readonly/locked.conf, got %v", err)
	}

	// ForceAuthFail must isolate to bad-vps-04 only
	srv.ForceAuthFail("bad-vps-04", true)
	if _, err := gossh.Dial("tcp", "127.0.0.1:"+itoa(srv.Port("bad-vps-04")), &gossh.ClientConfig{
		User:            "root",
		Auth:            []gossh.AuthMethod{gossh.Password(DefaultTestPassword)},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
	}); err == nil {
		t.Fatalf("expected auth failure on bad-vps-04")
	}

	// MutatingCount for sg-bgp-02 must still be 0 after read-only SFTP open & rejected readonly write
	if cnt := srv.MutatingCount("sg-bgp-02"); cnt != 0 {
		t.Fatalf("expected MutatingCount=0, got %d", cnt)
	}

	if _, err := os.Stat(filepath.Join(srv.FSRoot("jp-tokyo-01"), "etc", "sing-box", "config.json")); err != nil {
		t.Fatalf("expected seeded config.json in fsRoot: %v", err)
	}
	if !strings.Contains(srv.HostKeyFingerprint(), "SHA256:") {
		t.Fatalf("unexpected host key fp: %s", srv.HostKeyFingerprint())
	}
}

func itoa(n int) string {
	return string([]byte{
		byte('0' + (n/10000)%10),
		byte('0' + (n/1000)%10),
		byte('0' + (n/100)%10),
		byte('0' + (n/10)%10),
		byte('0' + n%10),
	})
}

func TestSSHServerWave4ExecAndProbeHandlers(t *testing.T) {
	srv, err := NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	dial := func(hostID string) *gossh.Client {
		c, derr := gossh.Dial("tcp", "127.0.0.1:"+itoa(srv.Port(hostID)), &gossh.ClientConfig{
			User:            "root",
			Auth:            []gossh.AuthMethod{gossh.Password(DefaultTestPassword)},
			HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		})
		if derr != nil {
			t.Fatalf("dial %s: %v", hostID, derr)
		}
		return c
	}
	runExec := func(c *gossh.Client, cmd string) (string, error) {
		s, err := c.NewSession()
		if err != nil {
			return "", err
		}
		defer s.Close()
		out, err := s.CombinedOutput(cmd)
		return string(out), err
	}

	// 1. journalctl clean vs error_with_secrets + zero MutatingCount on bad-vps-04 with 2>/dev/null
	cBad := dial("bad-vps-04")
	defer cBad.Close()
	if out, err := runExec(cBad, "echo probe 2>/dev/null"); err != nil || !strings.Contains(out, "ok:") {
		t.Fatalf("echo 2>/dev/null: %v %s", err, out)
	}
	if srv.MutatingCount("bad-vps-04") != 0 {
		t.Fatalf("expected 0 mutating count after 2>/dev/null, got %d", srv.MutatingCount("bad-vps-04"))
	}

	cJP := dial("jp-tokyo-01")
	defer cJP.Close()
	out, err := runExec(cJP, "journalctl -u sing-box -n 20")
	if err != nil || !strings.Contains(out, "started cleanly") {
		t.Fatalf("journalctl clean: %v %s", err, out)
	}
	srv.SetJournalErrors("jp-tokyo-01", true)
	out, err = runExec(cJP, "journalctl -u sing-box -n 20")
	if err != nil || !strings.Contains(out, "sk-test-secret-TOKEN12345") || !strings.Contains(out, "km_live_998877") {
		t.Fatalf("journalctl errors: %v %s", err, out)
	}

	// 2. 3-net route probe
	out, err = runExec(cJP, "traceroute -n 1.1.1.1")
	if err != nil || !strings.Contains(out, "ROUTE|CT|") || !strings.Contains(out, "ROUTE|CM|") {
		t.Fatalf("route probe: %v %s", err, out)
	}

	// 3. failE2EVerify & systemctl reload/is-active fault
	srv.SetServiceActionFault("jp-tokyo-01", true, true)
	if _, err := runExec(cJP, "systemctl reload sing-box"); err == nil {
		t.Fatalf("expected systemctl reload fault")
	}
	if out, err := runExec(cJP, "systemctl is-active sing-box"); err == nil || !strings.Contains(out, "inactive") {
		t.Fatalf("expected inactive exit 3, got err=%v out=%s", err, out)
	}
	if _, err := runExec(cJP, "ss -tulnp"); err == nil {
		t.Fatalf("expected ss failure when failE2EVerify=true")
	}
	srv.SetServiceActionFault("jp-tokyo-01", false, false)
	if out, err := runExec(cJP, "ss -tulnp"); err != nil || !strings.Contains(out, ":443") {
		t.Fatalf("expected ss success, got err=%v out=%s", err, out)
	}

	// 4. sing-box check with quoted path
	if out, err := runExec(cJP, `sing-box check -c "/etc/sing-box/config.json"`); err != nil || !strings.Contains(out, "passed") {
		t.Fatalf("sing-box check quoted: %v %s", err, out)
	}

	// 5. sleep cancellation via SSH signal
	sess, err := cJP.NewSession()
	if err != nil {
		t.Fatalf("NewSession sleep: %v", err)
	}
	if err := sess.Start("sleep 30"); err != nil {
		t.Fatalf("Start sleep: %v", err)
	}
	start := time.Now()
	time.Sleep(50 * time.Millisecond)
	_ = sess.Signal(gossh.SIGKILL)
	_ = sess.Close()
	_ = sess.Wait()
	if time.Since(start) > 2*time.Second {
		t.Fatalf("sleep 30 did not cancel promptly on SIGKILL")
	}

	// 6. lxc-nat-05 Alpine/LXC checks
	cLXC := dial("lxc-nat-05")
	defer cLXC.Close()
	if _, err := runExec(cLXC, "command -v curl"); err == nil {
		t.Fatalf("expected command -v curl to fail on lxc-nat-05")
	}
	if _, err := runExec(cLXC, "command -v wget"); err != nil {
		t.Fatalf("expected command -v wget to pass on lxc-nat-05: %v", err)
	}
	if _, err := runExec(cLXC, "test -w /proc/sys/net/ipv4/tcp_congestion_control"); err == nil {
		t.Fatalf("expected /proc/sys BBR non-writable on lxc-nat-05")
	}

	// 7. ProbeHTTPHandler /speedtest/stream and /e2e-check
	ts := httptest.NewServer(srv.ProbeHTTPHandler())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/speedtest/stream?mb=2", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /speedtest/stream: %v", err)
	}
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 1024*1024))
	_ = resp.Body.Close()
	if n != 1024*1024 {
		t.Fatalf("expected 1MB capped read, got %d", n)
	}
	srv.SetServiceActionFault("jp-tokyo-01", false, true)
	rE2E, err := http.Get(ts.URL + "/e2e-check?hostId=jp-tokyo-01")
	if err != nil {
		t.Fatalf("GET /e2e-check: %v", err)
	}
	_ = rE2E.Body.Close()
	if rE2E.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on failE2EVerify, got %d", rE2E.StatusCode)
	}
}
