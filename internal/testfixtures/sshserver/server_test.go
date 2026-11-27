package sshserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
