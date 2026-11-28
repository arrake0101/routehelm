package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/config"
	"routehelm/internal/ssh"
	"routehelm/internal/testfixtures/sshserver"
)

func newTestAppDeps(t *testing.T) (*Deps, *sshserver.Server) {
	t.Helper()
	srv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	home := filepath.Join(t.TempDir(), ".routehelm")
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	t.Cleanup(func() { _ = deps.Close() })
	return deps, srv
}

func TestHostLifecycleVaultBindQuitGuardPaletteAndWebSocketSFTP(t *testing.T) {
	ctx := context.Background()
	deps, srv := newTestAppDeps(t)

	httpProbeSrv := httptest.NewServer(srv.ProbeHTTPHandler())
	defer httpProbeSrv.Close()
	t.Setenv("ROUTEHELM_SCAMALYTICS_URL", httpProbeSrv.URL+"/ip/{ip}")

	// 1. AddHost stores secret in Vault, binds ref, runs zero-write probe, wipes plaintext
	res, err := deps.HostSvc.AddHost(AddHostInput{
		ID:          "jp-tokyo-01",
		Name:        "JP-Tokyo-01",
		Host:        "127.0.0.1",
		Port:        srv.Port("jp-tokyo-01"),
		Username:    "root",
		Secret:      sshserver.DefaultTestPassword,
		Role:        "direct",
		Tags:        []string{"直连", "日本"},
		MonthlyBwGB: 1000,
	})
	if err != nil {
		t.Fatalf("AddHost: %v", err)
	}
	if !strings.HasPrefix(res.Host.CredRef, "vault://ssh/") {
		t.Fatalf("expected vault://ssh/ handle, got %q", res.Host.CredRef)
	}
	if res.Host.Status != "online" || !res.Host.ZeroWrite {
		t.Fatalf("expected online zero-write host, got %+v", res.Host)
	}
	if srv.MutatingCount("jp-tokyo-01") != 0 {
		t.Fatalf("initial probe mutated remote disk")
	}

	// Duplicate alias rejected
	if _, err := deps.HostSvc.AddHost(AddHostInput{
		Name:   "JP-Tokyo-01",
		Host:   "127.0.0.1",
		Port:   srv.Port("sg-bgp-02"),
		Secret: sshserver.DefaultTestPassword,
	}); !errors.Is(err, ErrDuplicateHost) {
		t.Fatalf("expected ErrDuplicateHost, got %v", err)
	}

	// Unreachable host still persists cleanly with offline status
	offRes, err := deps.HostSvc.AddHost(AddHostInput{
		Name:     "Offline-Node",
		Host:     "127.0.0.1",
		Port:     1,
		Username: "root",
		Secret:   "dummy-pass-123",
	})
	if err != nil {
		t.Fatalf("AddHost unreachable should persist cleanly, got err=%v", err)
	}
	if offRes.Host.Status != "offline" {
		t.Fatalf("expected offline status for unreachable port, got %q", offRes.Host.Status)
	}

	// 2. Command Palette includes persisted hosts
	items := deps.Shell.SearchCommandPalette("JP-Tokyo-01")
	foundHostSSH := false
	for _, it := range items {
		if it.Action == "host:jp-tokyo-01:ssh" {
			foundHostSSH = true
		}
	}
	if !foundHostSSH {
		t.Fatalf("expected host:jp-tokyo-01:ssh in CommandPalette results: %+v", items)
	}

	// 3. HTTP bridge + WebSocket PTY + Quit Guard + HTTP SFTP upload/download
	ts := httptest.NewServer(NewHTTPHandler(deps, nil))
	defer ts.Close()

	snap, err := deps.SSHSvc.OpenOrAttachPTY("jp-tokyo-01", 80, 24)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY: %v", err)
	}
	if q := deps.Shell.CanQuit(); q.Allowed || len(q.Reasons) == 0 {
		t.Fatalf("expected CanQuit Allowed=false while SSH PTY active, got %+v", q)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/ws/ssh/" + snap.SessionID
	wsConn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}

	// Send command over WebSocket
	inFrame, _ := json.Marshal(map[string]any{"type": "input", "data": "uname -r\n"})
	if err := wsConn.Write(ctx, websocket.MessageText, inFrame); err != nil {
		t.Fatalf("ws write: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var collected strings.Builder
	for time.Now().Before(deadline) {
		rctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		_, raw, rerr := wsConn.Read(rctx)
		cancel()
		if rerr != nil {
			continue
		}
		var chunk ssh.StreamChunk
		if json.Unmarshal(raw, &chunk) == nil && chunk.Type == "data" {
			collected.WriteString(chunk.Data)
			if strings.Contains(collected.String(), "6.1.0-26-amd64") {
				break
			}
		}
	}
	_ = wsConn.Close(websocket.StatusNormalClosure, "done")
	if !strings.Contains(collected.String(), "6.1.0-26-amd64") {
		t.Fatalf("did not receive expected uname output via WebSocket, got:\n%s", collected.String())
	}

	// Close session -> Quit Guard allows quit again
	if err := deps.SSHSvc.CloseSession(snap.SessionID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if q := deps.Shell.CanQuit(); !q.Allowed {
		t.Fatalf("expected CanQuit Allowed=true after session close, got %+v", q)
	}

	// HTTP SFTP upload & download streaming endpoints
	payload := []byte("hello-sftp-http-bridge\n")
	upReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sftp/upload?hostId=jp-tokyo-01&path=/tmp/ws-test.txt", bytes.NewReader(payload))
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil || upResp.StatusCode != http.StatusOK {
		t.Fatalf("SFTP HTTP upload failed: resp=%v err=%v", upResp, err)
	}
	_ = upResp.Body.Close()

	dlResp, err := http.Get(ts.URL + "/api/sftp/download?hostId=jp-tokyo-01&path=/tmp/ws-test.txt")
	if err != nil || dlResp.StatusCode != http.StatusOK {
		t.Fatalf("SFTP HTTP download failed: resp=%v err=%v", dlResp, err)
	}
	gotDL, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if !bytes.Equal(gotDL, payload) {
		t.Fatalf("downloaded bytes mismatch: got %q want %q", string(gotDL), string(payload))
	}

	// PrepareAgentDiagnostic scrubs Vault password & camelCase KomariToken=km_live_998877
	diag := deps.SSHSvc.PrepareAgentDiagnostic(
		"jp-tokyo-01",
		"Auth failed with "+sshserver.DefaultTestPassword+" KomariToken=km_live_998877",
	)
	if strings.Contains(diag, sshserver.DefaultTestPassword) || strings.Contains(diag, "km_live_998877") {
		t.Fatalf("PrepareAgentDiagnostic leaked secret: %s", diag)
	}

	// HTTP RPC 5MB UploadBase64 succeeds (> 4MB limit raised to 16MB)
	fiveMB := bytes.Repeat([]byte("A"), 5*1024*1024)
	_ = callRPC(t, ts.URL, "SFTPService.UploadBase64", map[string]string{
		"hostId":     "jp-tokyo-01",
		"remotePath": "/tmp/rpc-5mb.bin",
		"base64Data": base64.StdEncoding.EncodeToString(fiveMB),
	}, http.StatusOK)

	// HTTP RPC OpenOrAttachPTY returns 404 on missing hostId & 401 on ForceAuthFail
	notFoundRes := callRPC(t, ts.URL, "SSHService.OpenOrAttachPTY", map[string]any{
		"hostId": "no-such-host-999",
		"cols":   80,
		"rows":   24,
	}, http.StatusNotFound)
	if errObj := notFoundRes["error"].(map[string]any); errObj["code"] != "not_found" {
		t.Fatalf("expected error code not_found, got %+v", errObj)
	}

	_, err = deps.HostSvc.AddHost(AddHostInput{
		ID:        "bad-vps-04",
		Name:      "Bad-VPS-04",
		Host:      "127.0.0.1",
		Port:      srv.Port("bad-vps-04"),
		Username:  "root",
		Secret:    sshserver.DefaultTestPassword,
		SkipProbe: true,
	})
	if err != nil {
		t.Fatalf("AddHost bad-vps-04: %v", err)
	}
	srv.ForceAuthFail("bad-vps-04", true)
	authFailRes := callRPC(t, ts.URL, "SSHService.OpenOrAttachPTY", map[string]any{
		"hostId": "bad-vps-04",
		"cols":   80,
		"rows":   24,
	}, http.StatusUnauthorized)
	if errObj := authFailRes["error"].(map[string]any); errObj["code"] != "ssh_auth_failed" {
		t.Fatalf("expected error code ssh_auth_failed, got %+v", errObj)
	}

	// DeleteHost unbinds Vault reference so credential can be deleted cleanly
	if err := deps.HostSvc.DeleteHost("jp-tokyo-01"); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	if err := deps.VaultSvc.DeleteCredential(res.Host.CredRef); err != nil {
		t.Fatalf("DeleteCredential after DeleteHost failed: %v", err)
	}
}

func TestAddHost_DuplicateExplicitIDRejectedAndUploadBase64InvalidInput(t *testing.T) {
	deps, srv := newTestAppDeps(t)

	// 1. AddHost with explicit ID
	first, err := deps.HostSvc.AddHost(AddHostInput{
		ID:        "explicit-id-1",
		Name:      "FirstAlias",
		Host:      "127.0.0.1",
		Port:      srv.Port("jp-tokyo-01"),
		Username:  "root",
		Secret:    sshserver.DefaultTestPassword,
		SkipProbe: true,
	})
	if err != nil {
		t.Fatalf("AddHost first: %v", err)
	}

	// Second AddHost reusing same explicit ID with different alias/target MUST fail with ErrDuplicateHost
	credsBefore, _ := deps.VaultSvc.ListCredentials("")
	if _, err := deps.HostSvc.AddHost(AddHostInput{
		ID:        "explicit-id-1",
		Name:      "SecondAlias",
		Host:      "127.0.0.1",
		Port:      srv.Port("sg-bgp-02"),
		Username:  "root",
		Secret:    sshserver.DefaultTestPassword,
		SkipProbe: true,
	}); !errors.Is(err, ErrDuplicateHost) {
		t.Fatalf("expected ErrDuplicateHost on duplicate explicit ID, got %v", err)
	}
	got, err := deps.HostSvc.GetHost("explicit-id-1")
	if err != nil || got.Name != "FirstAlias" || got.CredRef != first.Host.CredRef {
		t.Fatalf("duplicate explicit ID mutated existing host: %+v (%v)", got, err)
	}
	credsAfter, _ := deps.VaultSvc.ListCredentials("")
	if len(credsAfter) != len(credsBefore) {
		t.Fatalf("duplicate explicit ID stranded extra credential in vault: before=%d after=%d", len(credsBefore), len(credsAfter))
	}

	// UpdateHost with invalid credRef preserves original Vault binding
	if _, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:      "explicit-id-1",
		Name:    "FirstAlias",
		Host:    "127.0.0.1",
		Port:    srv.Port("jp-tokyo-01"),
		CredRef: "vault://ssh/../evil",
	}); err == nil {
		t.Fatalf("expected UpdateHost with invalid credRef to fail")
	}
	refs, err := deps.VaultSvc.ListReferences(first.Host.CredRef)
	if err != nil || len(refs) != 1 {
		t.Fatalf("expected original credRef binding preserved, got refs=%+v err=%v", refs, err)
	}

	// 2. SFTPService.UploadBase64 invalid base64 wraps ssh.ErrInvalidInput
	if err := deps.SFTPSvc.UploadBase64("explicit-id-1", "/tmp/bad.txt", "!not-base64!"); !errors.Is(err, ssh.ErrInvalidInput) {
		t.Fatalf("expected ssh.ErrInvalidInput for invalid base64, got %v", err)
	}
}
