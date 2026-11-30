package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/testfixtures/releaseserver"
	"routehelm/internal/updater"
	"routehelm/internal/vault"
)

func TestHTTPBridgeAuthStrictCORSAndContractParity(t *testing.T) {
	relSrv, err := releaseserver.NewServer()
	if err != nil {
		t.Fatalf("releaseserver.NewServer: %v", err)
	}
	defer relSrv.Close()
	t.Setenv("ROUTEHELM_UPDATER_URL", relSrv.ReleasesURL())
	t.Setenv("ROUTEHELM_UPDATER_PUBKEY", relSrv.PubKeyHex())
	t.Setenv("ROUTEHELM_APP_VERSION", "1.0.0")

	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	mockFS := fstest.MapFS{
		"frontend/dist/index.html": &fstest.MapFile{
			Data: []byte("<html><head><title>RH</title></head><body></body></html>"),
		},
	}
	srv, tok := newTestBridgeServer(t, deps, mockFS)
	if len(tok) < 32 {
		t.Fatalf("expected strong random bridge token, got %q", tok)
	}

	// 1. Unauthenticated requests to protected endpoints MUST fail with 401
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/rpc/ShellService.GetBootstrapState"},
		{http.MethodGet, "/api/events"},
		{http.MethodPost, "/api/agent/sessions/rename"},
		{http.MethodPost, "/api/sftp/upload?hostId=x&path=/tmp/a"},
		{http.MethodGet, "/api/sftp/download?hostId=x&path=/tmp/a"},
	} {
		req, _ := http.NewRequest(tc.method, srv.URL+tc.path, bytes.NewReader([]byte(`{}`)))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauthenticated %s %s, got %d", tc.method, tc.path, resp.StatusCode)
		}
	}

	// 2. Disallowed cross-site Origin MUST fail with 403 (no wildcard *)
	evilReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/rpc/ShellService.GetBootstrapState", bytes.NewReader([]byte(`{}`)))
	evilReq.Header.Set("Origin", "https://evil.attacker.example")
	evilReq.Header.Set("Authorization", "Bearer "+tok)
	evilResp, err := http.DefaultClient.Do(evilReq)
	if err != nil {
		t.Fatalf("evil origin req: %v", err)
	}
	_ = evilResp.Body.Close()
	if evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed Origin, got %d", evilResp.StatusCode)
	}
	if evilResp.Header.Get("Access-Control-Allow-Origin") == "*" {
		t.Fatalf("wildcard Access-Control-Allow-Origin: * must never be emitted")
	}

	// 3. Allowed localhost Origin echoes exact origin (NOT *) and allows Authorization header
	okReq, _ := http.NewRequest(http.MethodOptions, srv.URL+"/api/rpc/ShellService.GetBootstrapState", nil)
	okReq.Header.Set("Origin", "http://localhost:5173")
	okResp, err := http.DefaultClient.Do(okReq)
	if err != nil {
		t.Fatalf("localhost preflight req: %v", err)
	}
	_ = okResp.Body.Close()
	if okResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 for localhost preflight, got %d", okResp.StatusCode)
	}
	if got := okResp.Header.Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("expected exact origin echo, got %q", got)
	}
	if !strings.Contains(okResp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("expected Authorization in Allow-Headers, got %q", okResp.Header.Get("Access-Control-Allow-Headers"))
	}

	// 4. Malformed JSON on previously-unchecked RPCs MUST return 400 bad_json
	badJSONReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/rpc/LogService.ListLogs", bytes.NewReader([]byte(`{broken`)))
	badJSONReq.Header.Set("Authorization", "Bearer "+tok)
	badJSONResp, err := http.DefaultClient.Do(badJSONReq)
	if err != nil {
		t.Fatalf("bad JSON req: %v", err)
	}
	_ = badJSONResp.Body.Close()
	if badJSONResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 bad_json for malformed JSON, got %d", badJSONResp.StatusCode)
	}

	// 5. ssh:data is NOT broadcast to HTTP SSE subscribers (prevents PTY flooding the 64-slot SSE bus)
	sseCh, unsub := deps.SubscribeEvents()
	defer unsub()
	deps.Emit("ssh:data", map[string]any{"sessionId": "pty_1", "data": "flood"})
	deps.Emit("agent:ui_nav", map[string]any{"route": "hosts"})
	select {
	case ev := <-sseCh:
		if ev.Event != "agent:ui_nav" {
			t.Fatalf("expected ssh:data skipped on SSE and agent:ui_nav delivered first, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for agent:ui_nav SSE event")
	}

	// 6. UpdaterService.PrepareInstall Wails/HTTP parity: GuardBlockedError unwraps to ErrGuardBlocked AND serializes JSON code+details
	if _, err := deps.UpdaterSvc.CheckNow(); err != nil {
		t.Fatalf("CheckNow: %v", err)
	}
	if _, err := deps.UpdaterSvc.StartDownload(); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	// Trigger pending Settings HITL so guard blocks
	_, _ = deps.Settings.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "updater.channel", Value: "beta"}},
	})
	_, prepErr := deps.UpdaterSvc.PrepareInstall("")
	if !errors.Is(prepErr, updater.ErrGuardBlocked) {
		t.Fatalf("expected GuardBlockedError wrapping updater.ErrGuardBlocked, got %v", prepErr)
	}
	var parsedErr struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Details updater.StatusDTO `json:"details"`
	}
	if err := json.Unmarshal([]byte(prepErr.Error()), &parsedErr); err != nil || parsedErr.Code != "guard_blocked" || parsedErr.Details.GuardStatus == nil || parsedErr.Details.GuardStatus.Allowed {
		t.Fatalf("expected structured JSON guard_blocked error for Wails parity, got %q (%v)", prepErr.Error(), err)
	}

	// 7. AddHost rejects cross-scope credRef (non vault://ssh/)
	nonSSHMeta, err := deps.Vault.Store(context.Background(), vault.ScopeAPI, "API Only", vault.KindAPIKey, vault.SecretPayload{Secret: "api-key-val-123"})
	if err != nil {
		t.Fatalf("Store API key: %v", err)
	}
	if _, err := deps.HostSvc.AddHost(AddHostInput{
		Name:      "WrongScopeHost",
		Host:      "103.82.14.91",
		Port:      22,
		Username:  "root",
		CredRef:   nonSSHMeta.Ref,
		SkipProbe: true,
	}); err == nil {
		t.Fatalf("expected AddHost to reject non-ssh Vault scope %s", nonSSHMeta.Ref)
	}

	// 8. Command palette, official templates, and 27 block catalog entries use jargon-free Wave 9 copy
	bannedPalette := []string{"merchant email", "商家邮件解析器", "VPS", "HostFacts", "HITL", "n8n", "验货", "金丝雀", "物理网卡", "硬熔断", "积木", "落盘", "376px", "obsidian-charcoal-v2", "ui.locale"}
	for _, locale := range []string{"zh-CN", "en-US"} {
		if _, err := deps.I18nSvc.SetUILocale(locale); err != nil {
			t.Fatalf("SetUILocale %s: %v", locale, err)
		}
		for _, it := range deps.Shell.SearchCommandPalette("") {
			if it.Group == "host" && strings.HasPrefix(it.ID, "host-demo-hard-") {
				continue
			}
			for _, bad := range bannedPalette {
				if strings.Contains(it.Title, bad) || strings.Contains(it.Subtitle, bad) {
					t.Fatalf("locale=%s command palette item %s leaked banned jargon %q: title=%q subtitle=%q", locale, it.ID, bad, it.Title, it.Subtitle)
				}
			}
		}
	}
	bannedWorkflow := []string{"VPS", "HostFacts", "HITL", "验货", "金丝雀", "物理网卡", "硬熔断", "积木", "落盘", "商家"}
	for _, tpl := range deps.Workflow.ListTemplates() {
		fields := []string{tpl.NameZH, tpl.NameEN, tpl.DescZH, tpl.DescEN, tpl.BadgeZH, tpl.BadgeEN, tpl.Definition.Name, tpl.Definition.Description}
		for _, n := range tpl.Definition.Nodes {
			fields = append(fields, n.Title, n.RuleSummary)
		}
		for _, f := range fields {
			for _, bad := range bannedWorkflow {
				if strings.Contains(f, bad) {
					t.Fatalf("template %s leaked banned jargon %q in %q", tpl.ID, bad, f)
				}
			}
		}
	}
	for _, blk := range deps.Workflow.ListBlocks() {
		fields := []string{blk.TitleZH, blk.TitleEN, blk.SummaryZH, blk.SummaryEN}
		for _, fld := range blk.Fields {
			fields = append(fields, fld.LabelZH, fld.LabelEN)
		}
		for _, f := range fields {
			for _, bad := range bannedWorkflow {
				if strings.Contains(f, bad) {
					t.Fatalf("block %s leaked banned jargon %q in %q", blk.Type, bad, f)
				}
			}
		}
	}
}
