package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

type mockWave30CFSMProbeHubPort struct {
	*mockProbeHubPort
	mu               sync.Mutex
	authCalls        []bool
	verifyCalls      []string
	deployCalls      []map[string]any
	connectCalls     []map[string]any
	clearCalls       int
	listCalls        int
	listThemeCalls   int
	applyThemeCalls  []map[string]any
	adoptServerCalls []map[string]any
	leakedSecret     string
}

func (m *mockWave30CFSMProbeHubPort) GetCloudflareTokenTemplate(_ context.Context, includeCustomDomain bool) (map[string]any, error) {
	m.mu.Lock()
	m.authCalls = append(m.authCalls, includeCustomDomain)
	m.mu.Unlock()
	return buildDefaultCloudflareTokenTemplate(includeCustomDomain), nil
}

func (m *mockWave30CFSMProbeHubPort) VerifyCloudflareToken(_ context.Context, apiTokenOrRef string) (map[string]any, error) {
	m.mu.Lock()
	m.verifyCalls = append(m.verifyCalls, apiTokenOrRef)
	m.mu.Unlock()
	return map[string]any{"valid": true, "status": "active", "hasCustomDomainPerm": true}, nil
}

func (m *mockWave30CFSMProbeHubPort) DeployCFServerMonitor(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	m.deployCalls = append(m.deployCalls, cloneAgentJSONMap(raw))
	m.mu.Unlock()
	return map[string]any{
		"ok":                true,
		"panelUrl":          "https://status.example.com",
		"workerName":        nonEmptyStr(stringArg(raw, "workerName"), "cf-server-monitor"),
		"d1DatabaseId":      "d1-demo-001",
		"apiSecretRef":      "vault://probe/cfsm_api_secret",
		"customDomainBound": stringArg(raw, "customDomain") != "",
		"secret":            m.leakedSecret,
	}, nil
}

func (m *mockWave30CFSMProbeHubPort) ConnectCFServerMonitor(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	m.connectCalls = append(m.connectCalls, cloneAgentJSONMap(raw))
	m.mu.Unlock()
	return map[string]any{
		"ok":          true,
		"panelUrl":    stringArg(raw, "panelUrl"),
		"serverCount": 2,
		"onlineCount": 2,
		"authMode":    "api_secret",
		"token":       m.leakedSecret,
	}, nil
}

func (m *mockWave30CFSMProbeHubPort) ClearDeployCFToken(_ context.Context) (map[string]any, error) {
	m.mu.Lock()
	m.clearCalls++
	m.mu.Unlock()
	return map[string]any{"ok": true, "clearedCount": 1, "message": "Temporary Cloudflare deploy token removed"}, nil
}

func (m *mockWave30CFSMProbeHubPort) ListPanelServers(_ context.Context) ([]map[string]any, error) {
	m.mu.Lock()
	m.listCalls++
	m.mu.Unlock()
	return []map[string]any{
		{
			"serverId":      "srv-jp-01",
			"name":          "JP-Edge-01",
			"os":            "Debian 13",
			"arch":          "amd64",
			"online":        true,
			"cpuPct":        12.4,
			"memPct":        24.0,
			"boundHostId":   "edge-jp-01",
			"boundHostName": "JP-Edge-01",
			"secret":        m.leakedSecret,
		},
	}, nil
}

func (m *mockWave30CFSMProbeHubPort) ListCFSMThemes(_ context.Context) (map[string]any, error) {
	m.mu.Lock()
	m.listThemeCalls++
	m.mu.Unlock()
	return map[string]any{
		"panelUrl":        "https://status.example.org",
		"activeThemeUrl":  "",
		"activeThemeName": "Official Default",
		"catalogSource":   "builtin",
		"canManage":       true,
		"themes": []map[string]any{
			{"id": "official-default", "name": "Official Default", "themeUrl": "", "official": true, "source": "builtin"},
			{"id": "atlas", "name": "Atlas", "themeUrl": "https://cdn.example.org/themes/atlas", "source": "github"},
		},
		"secret": m.leakedSecret,
	}, nil
}

func (m *mockWave30CFSMProbeHubPort) ApplyCFSMTheme(_ context.Context, req map[string]any) (map[string]any, error) {
	m.mu.Lock()
	m.applyThemeCalls = append(m.applyThemeCalls, cloneAgentJSONMap(req))
	m.mu.Unlock()
	themeURL := stringArg(req, "themeUrl")
	name := "Official Default"
	if themeURL != "" {
		name = "Atlas"
	}
	return map[string]any{
		"ok":              true,
		"activeThemeUrl":  themeURL,
		"activeThemeName": name,
		"defaultSaved":    boolArg(req, "saveAsDefault"),
		"message":         "Theme applied",
		"token":           m.leakedSecret,
	}, nil
}

func (m *mockWave30CFSMProbeHubPort) AdoptPanelServer(_ context.Context, req map[string]any) (map[string]any, error) {
	m.mu.Lock()
	m.adoptServerCalls = append(m.adoptServerCalls, cloneAgentJSONMap(req))
	m.mu.Unlock()
	action := "adopted"
	hostID := stringArg(req, "hostId")
	if hostID != "" {
		action = "linked"
	} else {
		hostID = "panel-" + stringArg(req, "serverId")
	}
	return map[string]any{
		"ok":       true,
		"action":   action,
		"hostId":   hostID,
		"hostName": nonEmptyStr(stringArg(req, "name"), hostID),
		"serverId": stringArg(req, "serverId"),
		"message":  "Server reconciled",
		"secret":   m.leakedSecret,
	}, nil
}

func TestWave30NativeCFSMProbeHubActionsAndPolicyTiers(t *testing.T) {
	mgr, _, v, cfg, _, baseProbe, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()

	const vaultSec = "CFSM_WAVE30_SUPER_SECRET_8899"
	secMeta, err := v.Store(ctx, vault.ScopeProbe, "w30-cfsm-secret", vault.KindProbeSecret, vault.SecretPayload{Secret: vaultSec})
	if err != nil {
		t.Fatalf("v.Store probe secret: %v", err)
	}
	tokMeta, err := v.Store(ctx, vault.ScopeProbe, "w30-cf-deploy-tok", vault.KindProbeSecret, vault.SecretPayload{Secret: "cf-deploy-token-99887766"})
	if err != nil {
		t.Fatalf("v.Store deploy token: %v", err)
	}

	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave30 CFSM ProbeHub"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Legacy ProbeHubPort without CFSMProbeHubPort still serves built-in L0 get_auth_url fallback cleanly!
	fallbackAuth, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":              "get_auth_url",
		"includeCustomDomain": true,
	})
	if err != nil {
		t.Fatalf("fallback get_auth_url: %v", err)
	}
	if !fallbackAuth.ReadOnly || fallbackAuth.PendingHITL != nil {
		t.Fatalf("expected get_auth_url to be L0 read-only with no HITL")
	}
	if b, _ := json.Marshal(fallbackAuth.Result); !strings.Contains(string(b), "dash.cloudflare.com/profile/api-tokens") || !strings.Contains(string(b), "dns") {
		t.Fatalf("expected Feishu-style CF token template with custom-domain dns perm, got %s", string(b))
	}

	// Wire full Wave 30 CFSMProbeHubPort mock
	cfsmPort := &mockWave30CFSMProbeHubPort{
		mockProbeHubPort: baseProbe,
		leakedSecret:     vaultSec,
	}
	mgr.SetProbeHubPort(cfsmPort)

	// 2. L0 actions: get_auth_url, list_panel_servers, clear_deploy_token (all auto-exec even under strict!)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})

	authOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{"action": "get_auth_url", "includeCustomDomain": false})
	if err != nil || !authOut.ReadOnly || authOut.PendingHITL != nil || len(cfsmPort.authCalls) != 1 {
		t.Fatalf("get_auth_url via port failed: out=%+v err=%v calls=%v", authOut, err, cfsmPort.authCalls)
	}

	listOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{"action": "list_panel_servers"})
	if err != nil || !listOut.ReadOnly || listOut.PendingHITL != nil || cfsmPort.listCalls != 1 {
		t.Fatalf("list_panel_servers failed: out=%+v err=%v", listOut, err)
	}
	if b, _ := json.Marshal(listOut.Result); strings.Contains(string(b), vaultSec) || !strings.Contains(string(b), "edge-jp-01") {
		t.Fatalf("list_panel_servers must scrub secrets and preserve boundHostId, got %s", string(b))
	}

	clearOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{"action": "clear_deploy_token"})
	if err != nil || !clearOut.ReadOnly || clearOut.PendingHITL != nil || cfsmPort.clearCalls != 1 {
		t.Fatalf("clear_deploy_token failed: out=%+v err=%v", clearOut, err)
	}

	// 3. Zero-trust plaintext secret rejection + cross-scope ref rejection
	rawSecOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":    "connect_cfsm",
		"panelUrl":  "https://status.example.com",
		"apiSecret": "plaintext-must-be-blocked",
	})
	if err != nil {
		t.Fatalf("connect_cfsm plaintext check err: %v", err)
	}
	if resMap, _ := rawSecOut.Result.(map[string]any); stringArg(resMap, "status") != "needs_secret" || len(cfsmPort.connectCalls) != 0 {
		t.Fatalf("expected needs_secret for plaintext apiSecret, got %+v", rawSecOut.Result)
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":       "connect_cfsm",
		"panelUrl":     "https://status.example.com",
		"apiSecretRef": "vault://ssh/wrong_scope",
	}); err == nil || !strings.Contains(err.Error(), "vault://probe/*") {
		t.Fatalf("expected cross-scope apiSecretRef rejection, got %v", err)
	}

	// 4. connect_cfsm = L1 via unified PolicyEngine: strict -> HITL(grantable once per session), smart/auto_ops -> auto-exec!
	strictConn, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":       "connect_cfsm",
		"panelUrl":     "https://status.example.com",
		"apiSecretRef": secMeta.Ref,
	})
	if err != nil || strictConn.PendingHITL == nil || strictConn.PendingHITL.RiskTier != RiskTierL1 || !strictConn.PendingHITL.CanGrantSessionHost {
		t.Fatalf("expected strict connect_cfsm L1 HITL with CanGrantSessionHost=true, got out=%+v err=%v", strictConn.PendingHITL, err)
	}
	if _, err := mgr.ApproveHITLWithScope(ctx, strictConn.PendingHITL.ApprovalID, "", "", "", true); err != nil {
		t.Fatalf("ApproveHITLWithScope(connect_cfsm): %v", err)
	}
	if len(cfsmPort.connectCalls) != 1 || !mgr.HasSessionHostL1Grant(sess.ID, LocalOpsGrantScope) {
		t.Fatalf("expected connect_cfsm executed & LocalOpsGrantScope recorded (calls=%d)", len(cfsmPort.connectCalls))
	}

	// Subsequent connect_cfsm in same granted strict session auto-executes!
	strictConn2, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":       "connect_cfsm",
		"panelUrl":     "https://status2.example.com",
		"apiSecretRef": secMeta.Ref,
	})
	if err != nil || strictConn2.PendingHITL != nil || len(cfsmPort.connectCalls) != 2 {
		t.Fatalf("expected granted strict connect_cfsm to auto-execute, got hitl=%+v err=%v calls=%d", strictConn2.PendingHITL, err, len(cfsmPort.connectCalls))
	}

	// In smart mode on a fresh session, connect_cfsm auto-executes directly with zero popup!
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "smart"})
	sessSmartCF, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave30 Smart Auto"})
	if err != nil {
		t.Fatalf("CreateSession smart: %v", err)
	}
	smartConn, err := mustExecTool(t, mgr, sessSmartCF.ID, "probe_hub_manage", map[string]any{
		"action":       "connect_cfsm",
		"panelUrl":     "https://status-smart.example.com",
		"apiSecretRef": secMeta.Ref,
	})
	if err != nil || smartConn.PendingHITL != nil || len(cfsmPort.connectCalls) != 3 {
		t.Fatalf("expected smart connect_cfsm to auto-execute directly, got hitl=%+v err=%v calls=%d", smartConn.PendingHITL, err, len(cfsmPort.connectCalls))
	}

	// 5. deploy_cfsm = L2 HARD RED LINE — NEVER auto-executes even under auto_ops + active session grants!
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "auto_ops"})

	// Missing token -> guides needs_secret + get_auth_url
	noTokOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":         "deploy_cfsm",
		"cfWorkerName":   "cf-server-monitor",
		"cfCustomDomain": "status.example.com",
	})
	if err != nil {
		t.Fatalf("deploy_cfsm missing token err: %v", err)
	}
	if resMap, _ := noTokOut.Result.(map[string]any); stringArg(resMap, "status") != "needs_secret" {
		t.Fatalf("expected needs_secret when cfTokenSecretRef missing, got %+v", noTokOut.Result)
	}

	// With valid Vault token under auto_ops -> MUST STILL be L2 HITL (CanGrantSessionHost=false)!
	sessFresh, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave30 AutoOps Deploy L2"})
	if err != nil {
		t.Fatalf("CreateSession fresh: %v", err)
	}
	depOut, err := mustExecTool(t, mgr, sessFresh.ID, "probe_hub_manage", map[string]any{
		"action":           "deploy_cfsm",
		"cfTokenSecretRef": tokMeta.Ref,
		"cfWorkerName":     "cf-server-monitor",
		"cfCustomDomain":   "status.example.org",
		"themeUrl":         "https://cdn.example.org/themes/atlas",
		"apiSecretRef":     secMeta.Ref,
	})
	if err != nil {
		t.Fatalf("deploy_cfsm err: %v", err)
	}
	if depOut.PendingHITL == nil || depOut.PendingHITL.RiskTier != RiskTierL2 || depOut.PendingHITL.CanGrantSessionHost {
		t.Fatalf("CRITICAL: deploy_cfsm MUST be L2 hard-gated with CanGrantSessionHost=false even under auto_ops, got %+v", depOut.PendingHITL)
	}
	if len(cfsmPort.deployCalls) != 0 {
		t.Fatalf("CRITICAL: deploy_cfsm executed before HITL approval!")
	}
	if _, err := mgr.ApproveHITLWithScope(ctx, depOut.PendingHITL.ApprovalID, "", "", "", true); err != nil {
		t.Fatalf("ApproveHITLWithScope(deploy_cfsm): %v", err)
	}
	if len(cfsmPort.deployCalls) != 1 || stringArg(cfsmPort.deployCalls[0], "themeUrl") != "https://cdn.example.org/themes/atlas" {
		t.Fatalf("expected DeployCFServerMonitor called once with themeUrl pass-through, got %+v", cfsmPort.deployCalls)
	}
	if mgr.HasSessionHostL1Grant(sessFresh.ID, LocalOpsGrantScope) {
		t.Fatalf("CRITICAL: L2 deploy_cfsm approval must NEVER grant session scope!")
	}

	// 6. Wave 30B: list_themes (L0), apply_theme (L1), adopt_panel_server (L1) across strict / smart / auto_ops!
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	sess30B, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave30B Themes & Adoption"})
	if err != nil {
		t.Fatalf("CreateSession 30B: %v", err)
	}

	// 6a. list_themes = L0 read-only even under strict, secrets scrubbed
	themesOut, err := mustExecTool(t, mgr, sess30B.ID, "probe_hub_manage", map[string]any{"action": "list_themes"})
	if err != nil || !themesOut.ReadOnly || themesOut.PendingHITL != nil || cfsmPort.listThemeCalls != 1 {
		t.Fatalf("list_themes failed: out=%+v err=%v calls=%d", themesOut, err, cfsmPort.listThemeCalls)
	}
	if b, _ := json.Marshal(themesOut.Result); strings.Contains(string(b), vaultSec) || !strings.Contains(string(b), "Atlas") {
		t.Fatalf("list_themes must scrub secrets and return catalog, got %s", string(b))
	}

	// 6b. apply_theme rejects invalid URL scheme; allows empty (Official Default) and valid https://
	if _, err := mustExecTool(t, mgr, sess30B.ID, "probe_hub_manage", map[string]any{
		"action":   "apply_theme",
		"themeUrl": "ftp://invalid.example.org/theme",
	}); err == nil || !strings.Contains(err.Error(), "INVALID_ARGS") {
		t.Fatalf("expected INVALID_ARGS for non-http(s) themeUrl, got %v", err)
	}
	strictTheme, err := mustExecTool(t, mgr, sess30B.ID, "probe_hub_manage", map[string]any{
		"action":        "apply_theme",
		"themeUrl":      "https://cdn.example.org/themes/atlas",
		"siteTitle":     "Edge Fleet Monitor",
		"themeOptions":  map[string]any{"density": "compact"},
		"saveAsDefault": true,
	})
	if err != nil || strictTheme.PendingHITL == nil || strictTheme.PendingHITL.RiskTier != RiskTierL1 || !strictTheme.PendingHITL.CanGrantSessionHost {
		t.Fatalf("expected strict apply_theme L1 HITL with CanGrantSessionHost=true, got %+v err=%v", strictTheme.PendingHITL, err)
	}

	// 6c. adopt_panel_server validates serverId; L1 under strict (grantable)/smart/auto_ops
	if _, err := mustExecTool(t, mgr, sess30B.ID, "probe_hub_manage", map[string]any{
		"action": "adopt_panel_server",
	}); err == nil || !strings.Contains(err.Error(), "serverId") {
		t.Fatalf("expected serverId validation error, got %v", err)
	}
	strictAdopt, err := mustExecTool(t, mgr, sess30B.ID, "probe_hub_manage", map[string]any{
		"action":   "adopt_panel_server",
		"serverId": "srv-unmanaged-01",
		"name":     "SG-Edge-02",
		"ip":       "198.51.100.77",
		"os":       "Debian 12",
	})
	if err != nil || strictAdopt.PendingHITL == nil || strictAdopt.PendingHITL.RiskTier != RiskTierL1 || !strictAdopt.PendingHITL.CanGrantSessionHost {
		t.Fatalf("expected strict adopt_panel_server L1 HITL with CanGrantSessionHost=true, got %+v err=%v", strictAdopt.PendingHITL, err)
	}
	if _, err := mgr.ApproveHITLWithScope(ctx, strictAdopt.PendingHITL.ApprovalID, "", "", "", true); err != nil {
		t.Fatalf("ApproveHITLWithScope(adopt_panel_server): %v", err)
	}
	if len(cfsmPort.adoptServerCalls) != 1 || stringArg(cfsmPort.adoptServerCalls[0], "ip") != "198.51.100.77" {
		t.Fatalf("expected AdoptPanelServer invoked after strict approval, got %+v", cfsmPort.adoptServerCalls)
	}

	// Subsequent apply_theme (Official Default "") and link adopt_panel_server (with hostId) auto-execute in granted strict session!
	autoTheme, err := mustExecTool(t, mgr, sess30B.ID, "probe_hub_manage", map[string]any{
		"action":        "apply_theme",
		"themeUrl":      "",
		"siteTitle":     "Official Panel",
		"themeOptions":  map[string]any{"showTraffic": true},
		"saveAsDefault": true,
	})
	if err != nil || autoTheme.PendingHITL != nil || len(cfsmPort.applyThemeCalls) != 1 {
		t.Fatalf("expected granted strict apply_theme to auto-execute, got hitl=%+v err=%v calls=%d", autoTheme.PendingHITL, err, len(cfsmPort.applyThemeCalls))
	}
	if !boolArg(cfsmPort.applyThemeCalls[0], "saveAsDefault") || stringArg(cfsmPort.applyThemeCalls[0], "siteTitle") != "Official Panel" {
		t.Fatalf("unexpected ApplyCFSMTheme args: %+v", cfsmPort.applyThemeCalls[0])
	}

	autoLink, err := mustExecTool(t, mgr, sess30B.ID, "probe_hub_manage", map[string]any{
		"action":   "adopt_panel_server",
		"serverId": "srv-existing-02",
		"hostId":   "edge-jp-01",
	})
	if err != nil || autoLink.PendingHITL != nil || len(cfsmPort.adoptServerCalls) != 2 || stringArg(cfsmPort.adoptServerCalls[1], "hostId") != "edge-jp-01" {
		t.Fatalf("expected granted strict link adopt_panel_server to auto-execute, got hitl=%+v err=%v calls=%+v", autoLink.PendingHITL, err, cfsmPort.adoptServerCalls)
	}

	// Under smart on fresh session, apply_theme & adopt_panel_server auto-execute directly!
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "smart"})
	sessSmart30B, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave30B Smart"})
	if err != nil {
		t.Fatalf("CreateSession smart30B: %v", err)
	}
	if out, err := mustExecTool(t, mgr, sessSmart30B.ID, "probe_hub_manage", map[string]any{
		"action":   "apply_theme",
		"themeUrl": "https://cdn.example.org/themes/atlas",
	}); err != nil || out.PendingHITL != nil || len(cfsmPort.applyThemeCalls) != 2 {
		t.Fatalf("expected smart apply_theme auto-exec, got hitl=%+v err=%v calls=%d", out.PendingHITL, err, len(cfsmPort.applyThemeCalls))
	}

	// Under auto_ops on fresh session, apply_theme & adopt_panel_server both auto-execute directly!
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "auto_ops"})
	sessAuto30B, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave30B AutoOps"})
	if err != nil {
		t.Fatalf("CreateSession auto30B: %v", err)
	}
	if out, err := mustExecTool(t, mgr, sessAuto30B.ID, "probe_hub_manage", map[string]any{
		"action":   "apply_theme",
		"themeUrl": "https://cdn.example.org/themes/atlas",
	}); err != nil || out.PendingHITL != nil || len(cfsmPort.applyThemeCalls) != 3 {
		t.Fatalf("expected auto_ops apply_theme auto-exec, got hitl=%+v err=%v calls=%d", out.PendingHITL, err, len(cfsmPort.applyThemeCalls))
	}
	if out, err := mustExecTool(t, mgr, sessAuto30B.ID, "probe_hub_manage", map[string]any{
		"action":   "adopt_panel_server",
		"serverId": "srv-auto-03",
		"name":     "US-Edge-03",
	}); err != nil || out.PendingHITL != nil || len(cfsmPort.adoptServerCalls) != 3 {
		t.Fatalf("expected auto_ops adopt_panel_server auto-exec, got hitl=%+v err=%v calls=%d", out.PendingHITL, err, len(cfsmPort.adoptServerCalls))
	}
}
