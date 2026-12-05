package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routehelm/internal/testfixtures/sshserver"
)

func TestHostAddParseAndOverview(t *testing.T) {
	rig := startRig(t, rigOptions{})

	// T1-F07-01: ParseMerchantEmail + AddHost on dynamic profile + zero-write initial probe
	dyn, err := rig.sshSrv.RegisterProfile(sshserver.Profile{
		HostID:        "tokyo-mail-01",
		Name:          "Tokyo-Mail-01",
		Role:          "direct",
		Tags:          []string{"直连"},
		Username:      "root",
		Password:      sshserver.DefaultTestPassword,
		AllowPassword: true,
		Virt:          "kvm",
		OS:            "Debian GNU/Linux 12",
		Kernel:        "6.1.0-26-amd64",
		Arch:          "x86_64",
		PrivilegeCmd:  "root",
		CPUCores:      2,
		RAMTotalMB:    2048,
		MonthlyBwGB:   1000,
		UsedBwGB:      100,
		PublicIP:      "203.0.113.201",
		FraudScore:    16,
		Unlock: map[string]string{
			"ChatGPT": "Unlocked:JP", "Claude": "Unlocked:JP", "Gemini": "Unlocked:JP",
			"Netflix": "Unlocked:Full", "YouTube": "Unlocked:JP", "Disney+": "Unlocked:CDN",
		},
	})
	if err != nil {
		t.Fatalf("RegisterProfile: %v", err)
	}

	rawMail := strings.Join([]string{
		"Welcome to CloudNode!",
		"IP: 127.0.0.1",
		"SSH Port: " + itoa(dyn.Port),
		"Username: root",
		"Password: " + sshserver.DefaultTestPassword,
		"Plan: Tokyo KVM 2C2G | Bandwidth: 1000GB/mo",
	}, "\n")
	var parsed map[string]any
	rig.rpc("HostService.ParseMerchantEmail", map[string]string{"raw": rawMail}, &parsed)
	if parsed["host"] != "127.0.0.1" || int(parsed["port"].(float64)) != dyn.Port || parsed["username"] != "root" {
		t.Fatalf("unexpected ParseMerchantEmail output: %+v", parsed)
	}

	// T2-F07-01: Gibberish merchant email leaves required host empty
	var emptyParsed map[string]any
	rig.rpc("HostService.ParseMerchantEmail", map[string]string{"raw": "Thank you for your order #9912"}, &emptyParsed)
	if emptyParsed["host"] != nil && emptyParsed["host"] != "" {
		t.Fatalf("expected empty host on gibberish email, got %+v", emptyParsed)
	}

	// AddHost from parsed email -> zero plaintext in homeDir, MutatingCount == 0
	var addRes struct {
		Host struct {
			ID        string `json:"id"`
			CredRef   string `json:"credRef"`
			ZeroWrite bool   `json:"zeroWrite"`
		} `json:"host"`
		Probe struct {
			Facts struct {
				Virt string `json:"virt"`
			} `json:"facts"`
			Fraud struct {
				Score int `json:"score"`
			} `json:"fraud"`
			Unlock []struct {
				Service string `json:"service"`
				Status  string `json:"status"`
			} `json:"unlock"`
		} `json:"probe"`
	}
	rig.rpc("HostService.AddHost", map[string]any{
		"id":          "tokyo-mail-01",
		"name":        "Tokyo-Mail-01",
		"host":        "127.0.0.1",
		"port":        dyn.Port,
		"username":    "root",
		"secret":      sshserver.DefaultTestPassword,
		"role":        "direct",
		"tags":        []string{"直连"},
		"monthlyBwGb": 1000,
	}, &addRes)
	if !strings.HasPrefix(addRes.Host.CredRef, "vault://ssh/") {
		t.Fatalf("expected vault://ssh/ credRef, got %s", addRes.Host.CredRef)
	}
	if !addRes.Host.ZeroWrite || rig.sshSrv.MutatingCount("tokyo-mail-01") != 0 {
		t.Fatalf("expected zero-write initial probe, mutating=%d", rig.sshSrv.MutatingCount("tokyo-mail-01"))
	}
	// AddHost returns immediately and runs zero-write probe asynchronously in background
	probeDeadline := time.Now().Add(10 * time.Second)
	var probedHost struct {
		Status    string `json:"status"`
		ProbeJSON string `json:"probeJson"`
	}
	for time.Now().Before(probeDeadline) {
		rig.rpc("HostService.GetHost", map[string]string{"id": "tokyo-mail-01"}, &probedHost)
		if probedHost.Status == "online" && probedHost.ProbeJSON != "" && probedHost.ProbeJSON != "{}" {
			// Progressive 2-stage probe persists Stage 1 (direct_and_facts) before Stage 2 (ip_quality);
			// wait until Stage 2 fraud/unlock fields are also persisted.
			if err := json.Unmarshal([]byte(probedHost.ProbeJSON), &addRes.Probe); err == nil &&
				addRes.Probe.Fraud.Score > 0 && len(addRes.Probe.Unlock) > 0 {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if probedHost.Status != "online" {
		t.Fatalf("expected async probe to mark tokyo-mail-01 online, got %+v", probedHost)
	}
	if err := json.Unmarshal([]byte(probedHost.ProbeJSON), &addRes.Probe); err != nil {
		t.Fatalf("unmarshal async probeJson: %v", err)
	}
	if addRes.Probe.Fraud.Score != 16 || len(addRes.Probe.Unlock) != 6 {
		t.Fatalf("unexpected probe fraud/unlock: %+v", addRes.Probe)
	}
	if rig.sshSrv.MutatingCount("tokyo-mail-01") != 0 {
		t.Fatalf("expected zero-write async probe, mutating=%d", rig.sshSrv.MutatingCount("tokyo-mail-01"))
	}
	assertNoPlaintextInDir(t, rig.homeDir, []string{sshserver.DefaultTestPassword})

	// T2-F07-02 & T2-F07-04: Invalid host/port & duplicate host rejected
	stBadHost, _, _, _ := rig.rpcRaw("HostService.AddHost", map[string]any{
		"name": "Bad", "host": "not a valid host!!", "port": 65536, "username": "root", "secret": "x",
	})
	if stBadHost == http.StatusOK {
		t.Fatalf("expected invalid host/port rejected")
	}
	stDup, _, errDup, _ := rig.rpcRaw("HostService.AddHost", map[string]any{
		"name": "Tokyo-Mail-01", "host": "127.0.0.1", "port": dyn.Port, "username": "root", "secret": "x",
	})
	if stDup != http.StatusConflict || errDup == nil || errDup.Code != "duplicate_host" {
		t.Fatalf("expected 409 duplicate_host, got status=%d err=%+v", stDup, errDup)
	}

	// T2-F07-06: Unreachable port saves host immediately and async probe marks it offline cleanly
	var unreachRes struct {
		Host struct {
			ID      string `json:"id"`
			CredRef string `json:"credRef"`
			Status  string `json:"status"`
		} `json:"host"`
	}
	rig.rpc("HostService.AddHost", map[string]any{
		"id": "dead-host", "name": "Dead-Host", "host": "127.0.0.1", "port": 1, "username": "root", "secret": "DeadPass123",
	}, &unreachRes)
	if unreachRes.Host.CredRef == "" {
		t.Fatalf("expected persisted credRef on unreachable host: %+v", unreachRes)
	}
	deadDeadline := time.Now().Add(10 * time.Second)
	var deadHost struct {
		Status    string `json:"status"`
		ProbeJSON string `json:"probeJson"`
	}
	for time.Now().Before(deadDeadline) {
		rig.rpc("HostService.GetHost", map[string]string{"id": "dead-host"}, &deadHost)
		if deadHost.Status == "offline" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if deadHost.Status != "offline" {
		t.Fatalf("expected async probe to mark dead-host offline, got %+v", deadHost)
	}

	// T1-F08-01 & T1-F08-02 & T2-F08-01: ProbeHost on jp-tokyo-01 -> stale snapshot preserved when banner drops
	rig.addDefaultHost("jp-tokyo-01", "ed25519", false)
	var jpSnap struct {
		Facts struct {
			OS           string `json:"os"`
			Virt         string `json:"virt"`
			BBRStatus    string `json:"bbrStatus"`
			PrivilegeCmd string `json:"privilegeCmd"`
		} `json:"facts"`
		Fraud struct {
			Score int `json:"score"`
		} `json:"fraud"`
		Unlock []map[string]any `json:"unlock"`
		Stale  bool             `json:"stale"`
	}
	rig.rpc("HostService.ProbeHost", map[string]string{"id": "jp-tokyo-01"}, &jpSnap)
	if jpSnap.Facts.Virt != "kvm" || jpSnap.Fraud.Score != 18 || len(jpSnap.Unlock) != 6 || jpSnap.Stale {
		t.Fatalf("unexpected jp-tokyo-01 ProbeHost snapshot: %+v", jpSnap)
	}
	if rig.sshSrv.MutatingCount("jp-tokyo-01") != 0 {
		t.Fatalf("expected MutatingCount == 0 for jp-tokyo-01")
	}

	// Drop banners -> ProbeHost returns 200 with Stale=true preserving cached Facts
	rig.sshSrv.SetBannerDropAll("jp-tokyo-01", true)
	var staleSnap struct {
		Stale bool   `json:"stale"`
		Error string `json:"error"`
		Facts struct {
			Virt string `json:"virt"`
		} `json:"facts"`
	}
	rig.rpc("HostService.ProbeHost", map[string]string{"id": "jp-tokyo-01"}, &staleSnap)
	if !staleSnap.Stale || staleSnap.Error == "" || staleSnap.Facts.Virt != "kvm" {
		t.Fatalf("expected stale cached HostFacts on unreachable probe, got: %+v", staleSnap)
	}
	rig.sshSrv.SetBannerDropAll("jp-tokyo-01", false)

	// T2-F08-03: lxc-nat-05 overview detects LXC + Alpine + doas + unavailable BBR
	rig.addDefaultHost("lxc-nat-05", "password", false)
	var lxcSnap struct {
		Facts struct {
			OS           string `json:"os"`
			Virt         string `json:"virt"`
			PrivilegeCmd string `json:"privilegeCmd"`
			BBRStatus    string `json:"bbrStatus"`
			PortRange    string `json:"portRange"`
		} `json:"facts"`
	}
	rig.rpc("HostService.ProbeHost", map[string]string{"id": "lxc-nat-05"}, &lxcSnap)
	if lxcSnap.Facts.Virt != "lxc" || !strings.Contains(lxcSnap.Facts.OS, "Alpine") || lxcSnap.Facts.PrivilegeCmd != "doas" {
		t.Fatalf("unexpected lxc-nat-05 HostFacts: %+v", lxcSnap.Facts)
	}

	// Mutating SFTP upload on bad-vps-04 clears ZeroWrite flag on host record
	rig.addDefaultHost("bad-vps-04", "password", false)
	rig.rpc("SFTPService.UploadBase64", map[string]string{
		"hostId":     "bad-vps-04",
		"remotePath": "/tmp/mutated.txt",
		"base64Data": base64.StdEncoding.EncodeToString([]byte("mutated")),
	}, nil)
	var badHost struct {
		ZeroWrite   bool `json:"zeroWrite"`
		MutatingOps int  `json:"mutatingOps"`
	}
	rig.rpc("HostService.GetHost", map[string]string{"id": "bad-vps-04"}, &badHost)
	if badHost.ZeroWrite || badHost.MutatingOps == 0 {
		t.Fatalf("mutated host should not remain zeroWrite=true: %+v", badHost)
	}

	// End-of-test full-directory scan verifying zero plaintext SSH secrets persisted to SQLite/logs
	assertNoPlaintextInDir(t, rig.homeDir, []string{
		sshserver.DefaultTestPassword,
		"DeadPass123",
		rig.sshSrv.ClientEd25519PrivateKeyPEM(),
	})
}

func TestPersistentSSHandPTY(t *testing.T) {
	rig := startRig(t, rigOptions{})
	rig.addDefaultHost("jp-tokyo-01", "password", true)
	rig.addDefaultHost("sg-bgp-02", "rsa", true)
	rig.addDefaultHost("bad-vps-04", "password", true)

	// T1-F09-01 & T1-F09-02 & T1-F09-03: Persistent PTY over WS + CWD/env across host switch + RSA pubkey
	var jpSess struct {
		SessionID string `json:"sessionId"`
		HostID    string `json:"hostId"`
	}
	rig.rpc("SSHService.OpenOrAttachPTY", map[string]any{"hostId": "jp-tokyo-01", "cols": 80, "rows": 24}, &jpSess)
	wsJP := rig.openSSHWS(jpSess.SessionID)
	wsJP.sendInput("uname -r && echo $USER\n")
	wsJP.waitOutput("6.1.0-26-amd64", 5*time.Second)
	wsJP.waitOutput("root", 5*time.Second)

	wsJP.sendInput("cd /etc/sing-box && export RH_KEEP=alive_123\n")
	wsJP.sendInput("ss -tulnp\n")
	wsJP.waitOutput(":443", 5*time.Second)

	// Switch to sg-bgp-02 (RSA key auth -> ubuntu) while jp-tokyo-01 stays alive
	var sgSess struct {
		SessionID string `json:"sessionId"`
	}
	rig.rpc("SSHService.OpenOrAttachPTY", map[string]any{"hostId": "sg-bgp-02", "cols": 80, "rows": 24}, &sgSess)
	wsSG := rig.openSSHWS(sgSess.SessionID)
	wsSG.sendInput("whoami\n")
	wsSG.waitOutput("ubuntu", 5*time.Second)

	var active []struct {
		HostID    string `json:"hostId"`
		SessionID string `json:"sessionId"`
	}
	rig.rpc("SSHService.ListActiveSessions", nil, &active)
	if len(active) < 2 {
		t.Fatalf("expected >= 2 active persistent SSH sessions, got %+v", active)
	}

	// Re-attach jp-tokyo-01 with ?scrollback=1 and verify CWD + RH_KEEP survived
	wsJP.close()
	var jpReattach struct {
		SessionID string `json:"sessionId"`
	}
	rig.rpc("SSHService.OpenOrAttachPTY", map[string]any{"hostId": "jp-tokyo-01", "cols": 80, "rows": 24}, &jpReattach)
	if jpReattach.SessionID != jpSess.SessionID {
		t.Fatalf("expected same sessionId %s on re-attach, got %s", jpSess.SessionID, jpReattach.SessionID)
	}
	wsJP2 := rig.openSSHWS(jpReattach.SessionID)
	wsJP2.waitOutput("6.1.0-26-amd64", 5*time.Second) // scrollback restored
	wsJP2.sendInput("pwd && echo $RH_KEEP\n")
	wsJP2.waitOutput("/etc/sing-box", 5*time.Second)
	wsJP2.waitOutput("alive_123", 5*time.Second)

	// T2-F09-03: ResizePTY -> stty size reflects updated cols/rows
	wsJP2.resize(62, 18)
	time.Sleep(100 * time.Millisecond)
	wsJP2.sendInput("stty size\n")
	wsJP2.waitOutput("18 62", 5*time.Second)

	// T2-F09-04: Ctrl+C interrupt + PrepareAgentDiagnostic secret scrubbing
	wsJP2.sendInput("tail -f /var/log/syslog\n")
	time.Sleep(80 * time.Millisecond)
	wsJP2.sendInput("\x03")
	wsJP2.waitOutput("^C", 5*time.Second)

	scrubbed := ""
	rig.rpc("SSHService.PrepareAgentDiagnostic", map[string]string{
		"hostId":  "jp-tokyo-01",
		"excerpt": "ERROR[0194] TLS handshake timeout pass=" + sshserver.DefaultTestPassword,
	}, &scrubbed)
	if strings.Contains(scrubbed, sshserver.DefaultTestPassword) || !strings.Contains(scrubbed, "[REDACTED_SECRET]") {
		t.Fatalf("PrepareAgentDiagnostic did not scrub password: %q", scrubbed)
	}

	// T2-F09-01: ForceAuthFail on bad-vps-04 -> fails auth isolated by port while jp-tokyo-01 stays alive
	rig.sshSrv.ForceAuthFail("bad-vps-04", true)
	stAuth, _, errAuth, _ := rig.rpcRaw("SSHService.OpenOrAttachPTY", map[string]any{"hostId": "bad-vps-04", "cols": 80, "rows": 24})
	if stAuth != http.StatusUnauthorized || errAuth == nil || errAuth.Code != "ssh_auth_failed" {
		t.Fatalf("expected 401 ssh_auth_failed, got status=%d err=%+v", stAuth, errAuth)
	}
	rig.sshSrv.ForceAuthFail("bad-vps-04", false)

	// T2-F09-02: DropActiveConnections -> state disconnected -> reconnect opens clean session
	rig.sshSrv.DropActiveConnections("jp-tokyo-01")
	wsJP2.waitState("disconnected", 5*time.Second)
	var jpNew struct {
		SessionID string `json:"sessionId"`
	}
	rig.rpc("SSHService.OpenOrAttachPTY", map[string]any{"hostId": "jp-tokyo-01", "cols": 80, "rows": 24}, &jpNew)
	wsJP3 := rig.openSSHWS(jpNew.SessionID)
	wsJP3.sendInput("echo reconnected_ok\n")
	wsJP3.waitOutput("reconnected_ok", 5*time.Second)
}

func TestRealSFTPOperations(t *testing.T) {
	rig := startRig(t, rigOptions{})
	rig.addDefaultHost("jp-tokyo-01", "password", true)

	// T1-F10-01: ListDir /etc/sing-box
	var entries []struct {
		Name string `json:"name"`
	}
	rig.rpc("SFTPService.ListDir", map[string]string{"hostId": "jp-tokyo-01", "remoteDir": "/etc/sing-box"}, &entries)
	foundCfg := false
	for _, e := range entries {
		if e.Name == "config.json" {
			foundCfg = true
		}
	}
	if !foundCfg {
		t.Fatalf("expected config.json in /etc/sing-box, got %+v", entries)
	}

	// T1-F10-02 & T2-F10-04: Upload (0-byte + ~5 MB + conf) via HTTP /api/sftp/upload & download via /api/sftp/download SHA-256 identity
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"upload-test.conf", []byte("server=jp-tokyo-01\nport=443\n")},
		{"empty.txt", []byte{}},
		{"blob.bin", bytes.Repeat([]byte("RH5MB!"), 873814)[:5*1024*1024]},
	} {
		remotePath := "/etc/sing-box/" + tc.name
		upReq, _ := http.NewRequest(http.MethodPost, rig.appURL+"/api/sftp/upload?hostId=jp-tokyo-01&path="+remotePath, bytes.NewReader(tc.data))
		upReq.Header.Set("Authorization", "Bearer "+rig.bridgeToken)
		upResp, err := http.DefaultClient.Do(upReq)
		if err != nil || upResp.StatusCode != http.StatusOK {
			t.Fatalf("upload %s failed: err=%v resp=%+v", tc.name, err, upResp)
		}
		_ = upResp.Body.Close()

		// Verify file on Fixture #1 disk
		diskPath := filepath.Join(rig.sshSrv.FSRoot("jp-tokyo-01"), "etc", "sing-box", tc.name)
		diskBytes, err := os.ReadFile(diskPath)
		if err != nil {
			t.Fatalf("read fixture disk %s: %v", diskPath, err)
		}
		if sha256Hex(diskBytes) != sha256Hex(tc.data) {
			t.Fatalf("fixture disk SHA-256 mismatch for %s", tc.name)
		}

		// Download back via HTTP /api/sftp/download
		dlResp, err := http.Get(rig.appURL + "/api/sftp/download?hostId=jp-tokyo-01&path=" + remotePath + "&token=" + rig.bridgeToken)
		if err != nil || dlResp.StatusCode != http.StatusOK {
			t.Fatalf("download %s failed: err=%v resp=%+v", tc.name, err, dlResp)
		}
		dlBytes, _ := io.ReadAll(dlResp.Body)
		_ = dlResp.Body.Close()
		if sha256Hex(dlBytes) != sha256Hex(tc.data) {
			t.Fatalf("downloaded SHA-256 mismatch for %s", tc.name)
		}
	}

	// T1-F10-03: Inline edit with createBackup=true creates .bak matching V1 byte-for-byte
	var preview struct {
		Content string `json:"content"`
	}
	rig.rpc("SFTPService.ReadTextPreview", map[string]string{"hostId": "jp-tokyo-01", "remotePath": "/etc/sing-box/config.json"}, &preview)
	v1 := preview.Content
	v2 := strings.Replace(v1, `"info"`, `"debug"`, 1)
	var saveRes struct {
		BackupPath string `json:"backupPath"`
	}
	rig.rpc("SFTPService.SaveTextFile", map[string]any{
		"hostId":       "jp-tokyo-01",
		"remotePath":   "/etc/sing-box/config.json",
		"content":      v2,
		"createBackup": true,
	}, &saveRes)
	if saveRes.BackupPath != "/etc/sing-box/config.json.bak" {
		t.Fatalf("unexpected backupPath: %+v", saveRes)
	}
	bakDisk, err := os.ReadFile(filepath.Join(rig.sshSrv.FSRoot("jp-tokyo-01"), "etc", "sing-box", "config.json.bak"))
	if err != nil || string(bakDisk) != v1 {
		t.Fatalf(".bak mismatch: err=%v got=%q want=%q", err, string(bakDisk), v1)
	}
	curDisk, _ := os.ReadFile(filepath.Join(rig.sshSrv.FSRoot("jp-tokyo-01"), "etc", "sing-box", "config.json"))
	if string(curDisk) != v2 {
		t.Fatalf("updated config.json mismatch: %q", string(curDisk))
	}

	// T2-F10-01: Permission error on /readonly/locked.conf leaves original intact and creates no .bak
	origLocked, _ := os.ReadFile(filepath.Join(rig.sshSrv.FSRoot("jp-tokyo-01"), "readonly", "locked.conf"))
	stPerm, _, _, _ := rig.rpcRaw("SFTPService.SaveTextFile", map[string]any{
		"hostId":       "jp-tokyo-01",
		"remotePath":   "/readonly/locked.conf",
		"content":      "overwrite-attempt",
		"createBackup": true,
	})
	if stPerm == http.StatusOK {
		t.Fatalf("expected /readonly/locked.conf save to fail with permission denied")
	}
	afterLocked, _ := os.ReadFile(filepath.Join(rig.sshSrv.FSRoot("jp-tokyo-01"), "readonly", "locked.conf"))
	if string(origLocked) != string(afterLocked) {
		t.Fatalf("/readonly/locked.conf was modified despite error!")
	}
	if _, err := os.Stat(filepath.Join(rig.sshSrv.FSRoot("jp-tokyo-01"), "readonly", "locked.conf.bak")); !os.IsNotExist(err) {
		t.Fatalf("unexpected .bak created for failed readonly save")
	}

	// T2-F10-03: Path traversal rejected & binary ruleset-cn.srs reports IsBinary=true
	for _, badPath := range []string{"../../../../etc/shadow", `..\..\win.ini`, "/etc/../../../secret"} {
		stTrav, _, _, _ := rig.rpcRaw("SFTPService.ReadTextPreview", map[string]string{
			"hostId":     "jp-tokyo-01",
			"remotePath": badPath,
		})
		if stTrav == http.StatusOK {
			t.Fatalf("expected path traversal %q to be rejected", badPath)
		}
	}
	var binPrev struct {
		IsBinary bool   `json:"isBinary"`
		Content  string `json:"content"`
	}
	rig.rpc("SFTPService.ReadTextPreview", map[string]string{
		"hostId":     "jp-tokyo-01",
		"remotePath": "/etc/sing-box/ruleset-cn.srs",
	}, &binPrev)
	if !binPrev.IsBinary || binPrev.Content != "" {
		t.Fatalf("expected IsBinary=true and empty content for .srs, got: %+v", binPrev)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
