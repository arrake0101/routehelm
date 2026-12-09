package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func postWave22RPC(t *testing.T, handler http.Handler, token, method string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode rpc body: %v", err)
		}
	} else {
		buf.WriteString("{}")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/rpc/"+method, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestWave22SettingsSnippetsLegacyAndHITL(t *testing.T) {
	tmp := t.TempDir()
	// 1. Legacy settings.json without terminal.snippets -> hydrates 4 default read-only snippets
	legacyPath := filepath.Join(tmp, "legacy-settings.json")
	legacyJSON := `{
  "$schema": "routehelm://schemas/settings.v1.json",
  "appearance": {"mode":"light","theme":"routehelm-daylight","density":"balanced","radius":8},
  "terminal": {"fontSize":12,"heartbeatSec":30,"scrollback":5000,"palette":{"background":"#0b1220","foreground":"#e2e8f0","cursor":"#38bdf8","selectionBackground":"#1e3a5f"}},
  "ui": {"locale":"zh-CN","railExpanded":false,"logBarExpanded":false},
  "agent": {"autonomy":"controlled","replyLanguage":"follow-prompt","capabilities":{"uiNav":true,"settingsPatch":true,"vpsRead":true,"logSearch":true,"workflowEdit":true,"workflowDispatch":true,"sshExec":true,"sftpTransfer":false,"apiConnectors":false},"providers":{"magpie-local":{"kind":"magpie","endpoint":"http://127.0.0.1:3425/v1","enabled":true,"priority":1}},"routing":{"primary":"magpie-local"}},
  "workflow": {"autoBackup":true,"defaultMode":"canary","defaultFailPolicy":"stop_on_error"},
  "updater": {"channel":"stable","checkInterval":"daily","downloadPolicy":"notify-only","proxyMode":"system","autoBackupConfig":true,"installOnQuit":false}
}`
	if err := os.WriteFile(legacyPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}
	cfgMgr, err := config.NewManager(legacyPath)
	if err != nil {
		t.Fatalf("NewManager legacy: %v", err)
	}
	got := cfgMgr.Get()
	if len(got.Terminal.Snippets) != 4 {
		t.Fatalf("expected 4 default snippets hydrated from legacy settings, got %d", len(got.Terminal.Snippets))
	}
	if got.UI.CloseToTray {
		t.Fatalf("expected default closeToTray == false")
	}

	// 2. Explicit empty snippets [] stays empty across save & reload
	if _, _, _, err := cfgMgr.SaveTerminalSnippetsWithRev([]config.TerminalSnippet{}); err != nil {
		t.Fatalf("save empty snippets: %v", err)
	}
	cfgReload, err := config.NewManager(legacyPath)
	if err != nil {
		t.Fatalf("reload empty snippets: %v", err)
	}
	if len(cfgReload.Get().Terminal.Snippets) != 0 {
		t.Fatalf("expected explicit empty snippets [] preserved across reload, got %d", len(cfgReload.Get().Terminal.Snippets))
	}

	// 3. Patch ui.closeToTray -> RiskLow (applied immediately without HITL)
	lowOut, err := cfgMgr.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "ui.closeToTray", Value: true}},
	})
	if err != nil || !lowOut.Applied || !lowOut.Settings.UI.CloseToTray {
		t.Fatalf("expected ui.closeToTray low-risk patch applied immediately, out=%+v err=%v", lowOut, err)
	}

	// 4. Patch terminal.snippets -> RiskHigh (HITL required, then ApprovePatch applies)
	proposed := []map[string]any{
		{"id": "snip-custom-1", "label": "Check Load", "command": "uptime && free -m", "category": "system", "autoRun": true},
	}
	highOut, err := cfgMgr.Patch(config.PatchRequest{
		Caller: "agent",
		Ops:    []config.PatchOp{{Path: "terminal.snippets", Value: proposed}},
	})
	if !errors.Is(err, config.ErrHITLRequired) || highOut.HITLCard == nil || highOut.Applied {
		t.Fatalf("expected ErrHITLRequired for terminal.snippets patch, out=%+v err=%v", highOut, err)
	}
	approved, err := cfgMgr.ApprovePatch(highOut.HITLCard.Token)
	if err != nil || len(approved.Terminal.Snippets) != 1 || approved.Terminal.Snippets[0].ID != "snip-custom-1" {
		t.Fatalf("ApprovePatch terminal.snippets failed: settings=%+v err=%v", approved.Terminal.Snippets, err)
	}

	// 5. Hardcoded plaintext secret in snippet command MUST be rejected
	for _, secretCmd := range []string{
		"export OPENAI_API_KEY=sk-1234567890abcdef1234",
		"sshpass -p MyTopSecretPass ssh root@198.51.100.1",
		"curl -H 'Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.abcdef'",
	} {
		if _, _, _, verr := cfgMgr.SaveTerminalSnippetsWithRev([]config.TerminalSnippet{
			{ID: "bad-sec", Label: "Leak", Command: secretCmd},
		}); verr == nil {
			t.Fatalf("expected plaintext secret snippet %q to be rejected", secretCmd)
		}
	}
}

func TestWave22HTTPBridgeRPCsPortsAndTrayHelpers(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	srv, err := sshserver.NewServer(filepath.Join(tmp, "ssh-fixtures"))
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer srv.Close()

	paths, err := config.ResolveHomePathsAt(filepath.Join(tmp, "home"))
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	handler := NewHTTPHandler(deps, nil)
	token := BridgeTokenOf(handler)

	// Add mock SSH host & upload test file
	prof := sshserver.DefaultProfiles()[0]
	port := srv.Port(prof.HostID)
	credMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "wave22-host", vault.KindSSHPassword, vault.SecretPayload{
		Secret: prof.Password, Username: prof.Username,
	})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: prof.HostID, Name: "Wave22Host", Host: "127.0.0.1", Port: port,
		Username: prof.Username, CredRef: credMeta.Ref, Status: "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if err := deps.SSH.UploadBytes(ctx, prof.HostID, "/tmp/app-chmod.conf", []byte("key=value\n")); err != nil {
		t.Fatalf("UploadBytes: %v", err)
	}

	// 1. HTTP RPC: SubscriptionService.SimulateRoute
	code, resp := postWave22RPC(t, handler, token, "SubscriptionService.SimulateRoute", subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "claude.ai",
		QueryType:        "A",
	})
	if code != http.StatusOK {
		t.Fatalf("SimulateRoute HTTP %d: %+v", code, resp)
	}
	resMap, _ := resp["result"].(map[string]any)
	if resMap["matchedLayer"] != "L2" || resMap["targetSlot"] != "block" {
		t.Fatalf("unexpected SimulateRoute result (0 strict nodes should auto-block): %+v", resMap)
	}

	// 2. HTTP RPC: SFTPService.Chmod (valid 0600 + blocked 4755 + blocked '/')
	code, resp = postWave22RPC(t, handler, token, "SFTPService.Chmod", map[string]any{
		"hostId":     prof.HostID,
		"remotePath": "/tmp/app-chmod.conf",
		"modeOctal":  "0600",
	})
	if code != http.StatusOK {
		t.Fatalf("SFTPService.Chmod HTTP %d: %+v", code, resp)
	}
	chmodRes, _ := resp["result"].(map[string]any)
	if chmodRes["mode"] != "0600" {
		t.Fatalf("expected mode 0600 from SFTPService.Chmod, got %+v", chmodRes)
	}

	code, _ = postWave22RPC(t, handler, token, "SFTPService.Chmod", map[string]any{
		"hostId":     prof.HostID,
		"remotePath": "/tmp/app-chmod.conf",
		"modeOctal":  "4755",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 on SUID 4755 chmod, got %d", code)
	}

	code, _ = postWave22RPC(t, handler, token, "SFTPService.Chmod", map[string]any{
		"hostId":     prof.HostID,
		"remotePath": "/",
		"modeOctal":  "0755",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 on root '/' chmod, got %d", code)
	}

	// 3. HTTP RPC: ShellService.MinimizeToTray (safe no-op in headless + invokes hook when registered)
	var mu sync.Mutex
	minimizedCalled := false
	minimizedEventSeen := false
	deps.AddEmitter(func(event string, _ any) {
		if event == "shell:minimized_to_tray" {
			mu.Lock()
			minimizedEventSeen = true
			mu.Unlock()
		}
	})
	code, _ = postWave22RPC(t, handler, token, "ShellService.MinimizeToTray", nil)
	if code != http.StatusOK {
		t.Fatalf("expected 200 on headless MinimizeToTray, got %d", code)
	}
	deps.SetMinimizeToTray(func() error {
		mu.Lock()
		minimizedCalled = true
		mu.Unlock()
		return nil
	})
	code, _ = postWave22RPC(t, handler, token, "ShellService.MinimizeToTray", nil)
	if code != http.StatusOK {
		t.Fatalf("expected 200 on hooked MinimizeToTray, got %d", code)
	}
	mu.Lock()
	if !minimizedCalled || !minimizedEventSeen {
		t.Fatalf("expected minimize hook (%v) and shell:minimized_to_tray event (%v)", minimizedCalled, minimizedEventSeen)
	}
	mu.Unlock()

	// 4. Tray helpers bilingual resolution & tooltip check
	_, zhLabels := resolveTrayMenuLabels(deps)
	if zhLabels.OpenWindow == "" || zhLabels.SystemProxy == "" || zhLabels.TunMode == "" || zhLabels.RoutingMode == "" || zhLabels.Quit == "" {
		t.Fatalf("expected populated zh tray menu labels: %+v", zhLabels)
	}
	tipZh := buildTrayTooltip(deps)
	if !strings.Contains(tipZh, "RouteHelm") || !strings.Contains(tipZh, "/1") {
		t.Fatalf("unexpected zh tray tooltip: %q", tipZh)
	}
	if _, err := deps.I18nSvc.SetUILocale("en-US"); err != nil {
		t.Fatalf("SetUILocale en-US: %v", err)
	}
	_, enLabels := resolveTrayMenuLabels(deps)
	if !strings.Contains(strings.ToLower(enLabels.Quit), "quit") {
		t.Fatalf("expected English tray quit label, got %+v", enLabels)
	}
	tipEn := buildTrayTooltip(deps)
	if !strings.Contains(tipEn, "Hosts 0/1 online") {
		t.Fatalf("unexpected en tray tooltip: %q", tipEn)
	}

	// 5. Wave 22 Agent Port Adapters direct verification
	subBridge := agentSubscriptionPortBridge{deps: deps}
	simMap, err := subBridge.SimulateRoute(ctx, map[string]any{
		"routingProfileId": subscription.OfficialRoutingProfileID,
		"target":           "github.com",
		"queryType":        "A",
	})
	if err != nil || simMap["targetSlot"] != "download" {
		t.Fatalf("agentSubscriptionPortBridge.SimulateRoute failed: %+v err=%v", simMap, err)
	}

	sshBridge := sshPortBridge{deps: deps}
	chMap, err := sshBridge.Chmod(ctx, prof.HostID, "/tmp/app-chmod.conf", "0644")
	if err != nil || chMap["mode"] != "0644" {
		t.Fatalf("sshPortBridge.Chmod failed: %+v err=%v", chMap, err)
	}

	snipBridge := agentTerminalSnippetPortBridge{deps: deps}
	snips, err := snipBridge.ListSnippets(ctx)
	if err != nil || len(snips) != 4 {
		t.Fatalf("agentTerminalSnippetPortBridge.ListSnippets failed: len=%d err=%v", len(snips), err)
	}
	savedSnips, err := snipBridge.SaveSnippets(ctx, []map[string]any{
		{"id": "snip-a1", "label": "Memory", "command": "free -h", "category": "system", "autoRun": false},
	})
	if err != nil || len(savedSnips) != 1 || savedSnips[0]["id"] != "snip-a1" {
		t.Fatalf("agentTerminalSnippetPortBridge.SaveSnippets failed: %+v err=%v", savedSnips, err)
	}
}
