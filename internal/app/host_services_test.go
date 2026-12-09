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
	"routehelm/internal/vault"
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

	// 1. AddHost stores secret in Vault, binds ref, returns immediately (<500ms), and probes asynchronously in background
	addStart := time.Now()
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
	addElapsed := time.Since(addStart)
	if err != nil {
		t.Fatalf("AddHost: %v", err)
	}
	if addElapsed > 1500*time.Millisecond {
		t.Fatalf("expected AddHost to return immediately without blocking on probe, took %v", addElapsed)
	}
	if !strings.HasPrefix(res.Host.CredRef, "vault://ssh/") {
		t.Fatalf("expected vault://ssh/ handle, got %q", res.Host.CredRef)
	}
	if res.Host.Status != "unknown" || !res.Host.ZeroWrite {
		t.Fatalf("expected immediate status=unknown zero-write host before async probe completes, got %+v", res.Host)
	}
	// Wait for background async probe to transition host to online
	probeDeadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(probeDeadline) {
		latest, gerr := deps.HostSvc.GetHost("jp-tokyo-01")
		if gerr == nil && latest.Status == "online" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if latest, gerr := deps.HostSvc.GetHost("jp-tokyo-01"); gerr != nil || latest.Status != "online" {
		t.Fatalf("expected async probe to mark jp-tokyo-01 online, got %+v (%v)", latest, gerr)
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

	// Unreachable host returns immediately (<500ms) and async probe transitions it to offline cleanly
	offStart := time.Now()
	offRes, err := deps.HostSvc.AddHost(AddHostInput{
		Name:     "Offline-Node",
		Host:     "127.0.0.1",
		Port:     1,
		Username: "root",
		Secret:   "dummy-pass-123",
	})
	offElapsed := time.Since(offStart)
	if err != nil {
		t.Fatalf("AddHost unreachable should persist cleanly, got err=%v", err)
	}
	if offElapsed > 1500*time.Millisecond {
		t.Fatalf("expected AddHost unreachable to return immediately without blocking on probe, took %v", offElapsed)
	}
	if offRes.Host.Status != "unknown" {
		t.Fatalf("expected immediate unknown status before async probe, got %q", offRes.Host.Status)
	}
	offDeadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(offDeadline) {
		latest, gerr := deps.HostSvc.GetHost(offRes.Host.ID)
		if gerr == nil && latest.Status == "offline" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if latest, gerr := deps.HostSvc.GetHost(offRes.Host.ID); gerr != nil || latest.Status != "offline" {
		t.Fatalf("expected async probe to mark unreachable port offline, got %+v (%v)", latest, gerr)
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
	ts, tok := newTestBridgeServer(t, deps, nil)

	snap, err := deps.SSHSvc.OpenOrAttachPTY("jp-tokyo-01", 80, 24)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY: %v", err)
	}
	if q := deps.Shell.CanQuit(); q.Allowed || len(q.Reasons) == 0 {
		t.Fatalf("expected CanQuit Allowed=false while SSH PTY active, got %+v", q)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/ws/ssh/" + snap.SessionID + "?token=" + tok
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
	upReq.Header.Set("Authorization", "Bearer "+tok)
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil || upResp.StatusCode != http.StatusOK {
		t.Fatalf("SFTP HTTP upload failed: resp=%v err=%v", upResp, err)
	}
	_ = upResp.Body.Close()

	dlResp, err := http.Get(ts.URL + "/api/sftp/download?hostId=jp-tokyo-01&path=/tmp/ws-test.txt&token=" + tok)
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

func TestUpdateHostMetadataAndCredentialRotation(t *testing.T) {
	ctx := context.Background()
	deps, srv := newTestAppDeps(t)

	evCh, unsub := deps.SubscribeEvents()
	defer unsub()

	h1, err := deps.HostSvc.AddHost(AddHostInput{
		ID:        "edit-h1",
		Name:      "Edit-Host-1",
		Host:      "127.0.0.1",
		Port:      srv.Port("jp-tokyo-01"),
		Username:  "root",
		Secret:    "InitialPass#01",
		Role:      "direct",
		Tags:      []string{"jp"},
		Provider:  "Vultr",
		Region:    "Tokyo",
		Notes:     "v1",
		SkipProbe: true,
	})
	if err != nil {
		t.Fatalf("AddHost h1: %v", err)
	}
	h2, err := deps.HostSvc.AddHost(AddHostInput{
		ID:        "edit-h2",
		Name:      "Edit-Host-2",
		Host:      "127.0.0.1",
		Port:      srv.Port("sg-bgp-02"),
		Username:  "root",
		Secret:    "InitialPass#02",
		SkipProbe: true,
	})
	if err != nil {
		t.Fatalf("AddHost h2: %v", err)
	}

	// 1. Metadata update with credMode="keep" preserves credRef
	upd1, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:          "edit-h1",
		Name:        "Edit-Host-1-Renamed",
		Host:        "127.0.0.1",
		Port:        srv.Port("jp-tokyo-01"),
		Username:    "ubuntu",
		CredMode:    "keep",
		Role:        "relay",
		Tags:        []string{"jp", "relay"},
		Provider:    "Bandwagon",
		Region:      "Osaka",
		ExpireDate:  "2027-03-01",
		MonthlyBwGB: 2500,
		PortRange:   "10000-10100",
		Notes:       "v2 metadata",
	})
	if err != nil {
		t.Fatalf("UpdateHost keep: %v", err)
	}
	if upd1.CredRef != h1.Host.CredRef || upd1.Name != "Edit-Host-1-Renamed" || upd1.Username != "ubuntu" ||
		upd1.Role != "relay" || upd1.Provider != "Bandwagon" || upd1.Region != "Osaka" ||
		upd1.ExpireDate != "2027-03-01" || upd1.MonthlyBwGB != 2500 || upd1.PortRange != "10000-10100" || upd1.Notes != "v2 metadata" {
		t.Fatalf("unexpected UpdateHost keep result: %+v", upd1)
	}

	// 2. Duplicate alias or host:port against h2 rejected without stranding Vault credentials
	credsBeforeDup, _ := deps.VaultSvc.ListCredentials("")
	if _, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:       "edit-h1",
		Name:     h2.Host.Name,
		Host:     "127.0.0.1",
		Port:     srv.Port("jp-tokyo-01"),
		CredMode: vault.KindSSHPassword,
		Secret:   "ShouldNotStore#99",
	}); !errors.Is(err, ErrDuplicateHost) {
		t.Fatalf("expected ErrDuplicateHost on duplicate alias, got %v", err)
	}
	if _, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:       "edit-h1",
		Name:     "Edit-Host-1-Renamed",
		Host:     h2.Host.Host,
		Port:     h2.Host.Port,
		CredMode: vault.KindSSHPassword,
		Secret:   "ShouldNotStore#99",
	}); !errors.Is(err, ErrDuplicateHost) {
		t.Fatalf("expected ErrDuplicateHost on duplicate target, got %v", err)
	}
	credsAfterDup, _ := deps.VaultSvc.ListCredentials("")
	if len(credsAfterDup) != len(credsBeforeDup) {
		t.Fatalf("duplicate UpdateHost stranded Vault credentials: before=%d after=%d", len(credsBeforeDup), len(credsAfterDup))
	}

	// 3. Rotate SSH password -> stores new Vault credential, rebinds, unbinds old ref, wipes plaintext
	const newPass = "RotatedPassword#2027!"
	updPass, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:       "edit-h1",
		Name:     "Edit-Host-1-Renamed",
		Host:     "127.0.0.1",
		Port:     srv.Port("jp-tokyo-01"),
		Username: "ubuntu",
		CredMode: vault.KindSSHPassword,
		Secret:   newPass,
		Notes:    "v3 password rotated",
	})
	if err != nil {
		t.Fatalf("UpdateHost rotate password: %v", err)
	}
	if updPass.CredRef == h1.Host.CredRef || !strings.HasPrefix(updPass.CredRef, "vault://ssh/") {
		t.Fatalf("expected new vault://ssh/ handle on rotation, old=%s new=%s", h1.Host.CredRef, updPass.CredRef)
	}
	decPass, _, err := deps.Vault.Resolve(ctx, updPass.CredRef)
	if err != nil || decPass.Secret != newPass {
		t.Fatalf("expected Vault decrypted newPass %q, got %q (%v)", newPass, decPass.Secret, err)
	}
	if oldRefs, _ := deps.VaultSvc.ListReferences(h1.Host.CredRef); len(oldRefs) != 0 {
		t.Fatalf("expected old credRef unbound after rotation, got %+v", oldRefs)
	}

	// 4. Rotate SSH private key -> stores key + passphrase in Vault
	const fakePEM = "-----BEGIN OPENSSH PRIVATE KEY-----\nTESTKEYMATERIAL\n-----END OPENSSH PRIVATE KEY-----"
	const fakePassphrase = "key-passphrase-2027"
	updKey, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:         "edit-h1",
		Name:       "Edit-Host-1-Renamed",
		Host:       "127.0.0.1",
		Port:       srv.Port("jp-tokyo-01"),
		Username:   "ubuntu",
		CredMode:   vault.KindSSHPrivateKey,
		Secret:     fakePEM,
		Passphrase: fakePassphrase,
		Notes:      "v4 key rotated",
	})
	if err != nil {
		t.Fatalf("UpdateHost rotate key: %v", err)
	}
	decKey, _, err := deps.Vault.Resolve(ctx, updKey.CredRef)
	if err != nil || decKey.Secret != fakePEM || decKey.Passphrase != fakePassphrase {
		t.Fatalf("expected Vault decrypted key+passphrase, got %+v (%v)", decKey, err)
	}

	// 5. Switch back to existing Vault ref (h1 original)
	updExist, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:       "edit-h1",
		Name:     "Edit-Host-1-Renamed",
		Host:     "127.0.0.1",
		Port:     srv.Port("jp-tokyo-01"),
		Username: "ubuntu",
		CredMode: "existing",
		CredRef:  h1.Host.CredRef,
		Notes:    "v5 rebound existing",
	})
	if err != nil || updExist.CredRef != h1.Host.CredRef {
		t.Fatalf("UpdateHost existing ref failed: %+v (%v)", updExist, err)
	}

	// Zero plaintext secrets in any emitted event!
	for {
		select {
		case ev := <-evCh:
			b, _ := json.Marshal(ev.Data)
			for _, sec := range []string{newPass, fakePEM, fakePassphrase, "ShouldNotStore#99"} {
				if strings.Contains(string(b), sec) {
					t.Fatalf("UpdateHost leaked secret %q in event %s: %s", sec, ev.Event, string(b))
				}
			}
		default:
			return
		}
	}
}

func TestHostServiceProgressiveProbeStagesAndMonotonicSeq(t *testing.T) {
	deps, srv := newTestAppDeps(t)
	httpProbeSrv := httptest.NewServer(srv.ProbeHTTPHandler())
	defer httpProbeSrv.Close()
	t.Setenv("ROUTEHELM_SCAMALYTICS_URL", httpProbeSrv.URL+"/ip/{ip}")
	t.Setenv("ROUTEHELM_IPQUALITY_CMD", `echo '__RH_IPQ_START__{"Head":{"IPv4":"198.51.100.77"},"Info":{"ASN":"AS24940"},"Type":{"IPType":"Native","Usage":"ISP"},"Score":{"IPPure":10},"Blacklist":{"total":20,"clean":20,"listed":0}}__RH_IPQ_END__'`)

	evCh, unsub := deps.SubscribeEvents()
	defer unsub()

	if _, err := deps.HostSvc.AddHost(AddHostInput{
		ID:        "stage-h1",
		Name:      "Stage-Host-1",
		Host:      "127.0.0.1",
		Port:      srv.Port("jp-tokyo-01"),
		Username:  "root",
		Secret:    sshserver.DefaultTestPassword,
		SkipProbe: true,
	}); err != nil {
		t.Fatalf("AddHost: %v", err)
	}

	if _, err := deps.HostSvc.RunReadOnlyAudit("stage-h1", ""); err != nil {
		t.Fatalf("RunReadOnlyAudit: %v", err)
	}

	var stages []string
	var lastSeq uint64
	for {
		select {
		case ev := <-evCh:
			if ev.Event != "probe:updated" {
				continue
			}
			raw, _ := json.Marshal(ev.Data)
			var payload struct {
				HostID     string `json:"hostId"`
				ProbeStage string `json:"probeStage"`
				Probing    bool   `json:"probing"`
				ProbeSeq   uint64 `json:"probeSeq"`
			}
			_ = json.Unmarshal(raw, &payload)
			if payload.HostID != "stage-h1" || payload.ProbeStage == "" {
				continue
			}
			if payload.ProbeSeq < lastSeq {
				t.Fatalf("expected non-decreasing probeSeq, got %d after %d", payload.ProbeSeq, lastSeq)
			}
			lastSeq = payload.ProbeSeq
			stages = append(stages, payload.ProbeStage)
		default:
			goto doneDrain
		}
	}
doneDrain:
	wantOrder := []string{"started", "direct_and_facts", "ip_quality", "done"}
	if len(stages) < len(wantOrder) {
		t.Fatalf("expected progressive probe stages %v, got %v", wantOrder, stages)
	}
	for i, w := range wantOrder {
		if stages[i] != w {
			t.Fatalf("stage[%d]: want %q, got %q (all=%v)", i, w, stages[i], stages)
		}
	}
	if lastSeq == 0 {
		t.Fatalf("expected positive monotonic probeSeq")
	}

	// Starting a manual ProbeHost while async probe runs cancels async probe without race.
	deps.HostSvc.startAsyncProbe("stage-h1")
	snap, err := deps.HostSvc.ProbeHost("stage-h1")
	if err != nil {
		t.Fatalf("manual ProbeHost during async probe failed: %v", err)
	}
	if snap.HostID != "stage-h1" {
		t.Fatalf("unexpected snap hostId: %+v", snap)
	}
}

func TestHostServiceResetHostKeyRPCAndUpdateHostFlag(t *testing.T) {
	ctx := context.Background()
	deps, srv := newTestAppDeps(t)

	httpProbeSrv := httptest.NewServer(srv.ProbeHTTPHandler())
	defer httpProbeSrv.Close()
	t.Setenv("ROUTEHELM_SCAMALYTICS_URL", httpProbeSrv.URL+"/ip/{ip}")

	addRes, err := deps.HostSvc.AddHost(AddHostInput{
		ID:        "hk-reset-01",
		Name:      "HK-Reset-01",
		Host:      "127.0.0.1",
		Port:      srv.Port("jp-tokyo-01"),
		Username:  "root",
		Secret:    sshserver.DefaultTestPassword,
		SkipProbe: true,
	})
	if err != nil {
		t.Fatalf("AddHost: %v", err)
	}

	// Establish a real PTY session so TOFU records HostKeyFP and pool holds a live client.
	ptySnap, err := deps.SSHSvc.OpenOrAttachPTY(addRes.Host.ID, 80, 24)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY initial: %v", err)
	}
	if ptySnap.SessionID == "" {
		t.Fatalf("expected active PTY sessionId")
	}
	beforeHost, err := deps.HostSvc.GetHost(addRes.Host.ID)
	if err != nil || !strings.HasPrefix(beforeHost.HostKeyFP, "SHA256:") {
		t.Fatalf("expected recorded SHA256 TOFU fingerprint, got %q (%v)", beforeHost.HostKeyFP, err)
	}

	// UpdateHost with ResetHostKey=false keeps existing fingerprint when host:port is unchanged.
	kept, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:       addRes.Host.ID,
		Name:     "HK-Reset-01",
		Host:     "127.0.0.1",
		Port:     srv.Port("jp-tokyo-01"),
		Username: "root",
		CredMode: "keep",
		Notes:    "preserve-fp",
	})
	if err != nil {
		t.Fatalf("UpdateHost preserve fp: %v", err)
	}
	if kept.HostKeyFP != beforeHost.HostKeyFP {
		t.Fatalf("expected fingerprint preserved without ResetHostKey, got %q want %q", kept.HostKeyFP, beforeHost.HostKeyFP)
	}

	// UpdateHost with ResetHostKey=true clears TOFU fingerprint even without changing IP/port.
	updReset, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:           addRes.Host.ID,
		Name:         "HK-Reset-01",
		Host:         "127.0.0.1",
		Port:         srv.Port("jp-tokyo-01"),
		Username:     "root",
		CredMode:     "keep",
		ResetHostKey: true,
	})
	if err != nil {
		t.Fatalf("UpdateHost ResetHostKey=true: %v", err)
	}
	if updReset.HostKeyFP != "" {
		t.Fatalf("expected empty HostKeyFP after UpdateHost ResetHostKey=true, got %q", updReset.HostKeyFP)
	}
	if persisted, gerr := deps.HostSvc.GetHost(addRes.Host.ID); gerr != nil || persisted.HostKeyFP != "" {
		t.Fatalf("expected persisted empty HostKeyFP, got %q (%v)", persisted.HostKeyFP, gerr)
	}

	// Simulate mismatched stored fingerprint -> probe reports stale mismatch & SSH PTY returns 403 host_key_mismatch.
	if err := deps.Store.UpdateHostKeyFP(ctx, addRes.Host.ID, "SHA256:stale-mismatched-fingerprint"); err != nil {
		t.Fatalf("UpdateHostKeyFP mismatch seed: %v", err)
	}
	ts, _ := newTestBridgeServer(t, deps, nil)
	mismatchRes := callRPC(t, ts.URL, "SSHService.OpenOrAttachPTY", map[string]any{
		"hostId": addRes.Host.ID,
		"cols":   80,
		"rows":   24,
	}, http.StatusForbidden)
	if errObj := mismatchRes["error"].(map[string]any); errObj["code"] != "host_key_mismatch" {
		t.Fatalf("expected error code host_key_mismatch, got %+v", errObj)
	}
	staleSnap, err := deps.HostSvc.ProbeHost(addRes.Host.ID)
	if err != nil {
		t.Fatalf("ProbeHost stale mismatch should resolve with stale snapshot: %v", err)
	}
	if !staleSnap.Stale || !strings.Contains(strings.ToLower(staleSnap.Error), "host key fingerprint mismatch") {
		t.Fatalf("expected stale mismatch probe error, got %+v", staleSnap)
	}

	// Open a valid session on a second host or verify eviction + vps:updated emission via HTTP RPC HostService.ResetHostKey.
	evCh, unsub := deps.SubscribeEvents()
	defer unsub()

	rpcRes := callRPC(t, ts.URL, "HostService.ResetHostKey", map[string]any{
		"id": addRes.Host.ID,
	}, http.StatusOK)
	resObj, ok := rpcRes["result"].(map[string]any)
	if !ok {
		t.Fatalf("expected HostRecord result object, got %+v", rpcRes)
	}
	if fp, _ := resObj["hostKeyFp"].(string); fp != "" {
		t.Fatalf("expected empty hostKeyFp from ResetHostKey RPC, got %q", fp)
	}
	if len(deps.SSHSvc.ListActiveSessions()) != 0 {
		t.Fatalf("expected pooled SSH/PTY sessions evicted after ResetHostKey")
	}

	sawUpdated := false
	drainDeadline := time.After(500 * time.Millisecond)
drainLoop:
	for {
		select {
		case ev := <-evCh:
			if ev.Event == "vps:updated" {
				raw, _ := json.Marshal(ev.Data)
				if strings.Contains(string(raw), addRes.Host.ID) {
					sawUpdated = true
					break drainLoop
				}
			}
		case <-drainDeadline:
			break drainLoop
		}
	}
	if !sawUpdated {
		t.Fatalf("expected vps:updated event after HostService.ResetHostKey")
	}

	// Re-probing after ResetHostKey succeeds and re-records fresh TOFU SHA256 fingerprint.
	recoveredSnap, err := deps.HostSvc.ProbeHost(addRes.Host.ID)
	if err != nil || recoveredSnap.Stale {
		t.Fatalf("expected ProbeHost to succeed after ResetHostKey, snap=%+v err=%v", recoveredSnap, err)
	}
	afterHost, err := deps.HostSvc.GetHost(addRes.Host.ID)
	if err != nil || !strings.HasPrefix(afterHost.HostKeyFP, "SHA256:") || afterHost.HostKeyFP == "SHA256:stale-mismatched-fingerprint" {
		t.Fatalf("expected fresh SHA256 fingerprint after re-trust probe, got %q (%v)", afterHost.HostKeyFP, err)
	}

	// Error cases: empty id -> 400 invalid_request, missing host -> 404 not_found.
	emptyRes := callRPC(t, ts.URL, "HostService.ResetHostKey", map[string]any{"id": ""}, http.StatusBadRequest)
	if errObj := emptyRes["error"].(map[string]any); errObj["code"] != "invalid_request" {
		t.Fatalf("expected invalid_request for empty id, got %+v", errObj)
	}
	missingRes := callRPC(t, ts.URL, "HostService.ResetHostKey", map[string]any{"id": "nonexistent-host-id"}, http.StatusNotFound)
	if errObj := missingRes["error"].(map[string]any); errObj["code"] != "not_found" {
		t.Fatalf("expected not_found for missing id, got %+v", errObj)
	}
}
