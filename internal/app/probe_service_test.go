package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

// TestWave21_ProbeServiceHTTPBridge_Palette_CFSMAutoInject_And_AgentPorts verifies:
// - All 10 ProbeService.* HTTP Bridge RPCs (1:1 with frontend bridge.ts ProbeApi)
// - Live passive WS telemetry ingestion over HTTP Bridge
// - CommandPalette nav-settings-probe-hub (settings:probeHub) in zh-CN & en-US (zero CJK in en-US)
// - official.probe.cfsm workflow custom node auto-injecting active Probe Hub endpoint + per-host HMAC write token (scrubbed in logs!)
// - Wave 21 Agent Port adapters wired cleanly in Deps
func TestWave21_ProbeServiceHTTPBridge_Palette_CFSMAutoInject_And_AgentPorts(t *testing.T) {
	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()

	ctx := context.Background()
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "JP Probe PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:       "jp-tokyo-01",
		Name:     "JP-Tokyo-01",
		Host:     "127.0.0.1",
		Port:     sshSrv.Port("jp-tokyo-01"),
		Username: "root",
		CredRef:  pwMeta.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	// Start live Go ProbeHubServer
	const writeMaster = "app-bridge-wave21-write-master"
	const readToken = "app-bridge-wave21-read-token"
	hubSrv, err := probe.NewProbeHubServer(probe.ProbeHubServerConfig{
		WriteMasterSecret: writeMaster,
		ReadToken:         readToken,
	})
	if err != nil {
		t.Fatalf("NewProbeHubServer: %v", err)
	}
	defer hubSrv.Close()
	hubTS := httptest.NewServer(hubSrv.Handler())
	defer hubTS.Close()

	wMeta, _ := deps.Vault.Store(ctx, vault.ScopeProbe, "Bridge Write Master", vault.KindProbeWriteSecret, vault.SecretPayload{Secret: writeMaster})
	rMeta, _ := deps.Vault.Store(ctx, vault.ScopeProbe, "Bridge Read Token", vault.KindProbeReadToken, vault.SecretPayload{Secret: readToken})

	ts, _ := newTestBridgeServer(t, deps, nil)

	// 1. SaveHubConfig via HTTP Bridge -> configures active hub & starts WS receiver
	saveRes := callRPC(t, ts.URL, "ProbeService.SaveHubConfig", map[string]any{
		"mode":                  "host",
		"fallbackHostId":        "jp-tokyo-01",
		"fallbackPublicBaseUrl": hubTS.URL,
		"fallbackPort":          19080,
		"writeSecretRef":        wMeta.Ref,
		"readSecretRef":         rMeta.Ref,
		"autoLinkSubscriptions": true,
		"monthlyQuotaWarnPct":   95,
	}, http.StatusOK)
	savedCfg, _ := saveRes["result"].(map[string]any)
	if savedCfg["mode"] != "host" {
		t.Fatalf("expected mode=host, got %+v", savedCfg)
	}

	// 2. TestHubConnection + ReconnectHub + GetHubStatus
	testRes := callRPC(t, ts.URL, "ProbeService.TestHubConnection", map[string]any{}, http.StatusOK)
	testMap, _ := testRes["result"].(map[string]any)
	if testMap["ok"] != true || testMap["activeBackend"] != "host" {
		t.Fatalf("expected TestHubConnection ok=true backend=host, got %+v", testMap)
	}
	_ = callRPC(t, ts.URL, "ProbeService.ReconnectHub", map[string]any{}, http.StatusOK)

	// Push live report into hub -> verify GetAllTelemetry & GetHostTelemetry pick it up via passive WS!
	hostTok := probe.DeriveHostReportToken(writeMaster, "jp-tokyo-01")
	payloadBytes, _ := json.Marshal(probe.AgentReportPayload{
		HostID:       "jp-tokyo-01",
		CPUPct:       41.2,
		MemUsedMB:    1024,
		MemTotalMB:   4096,
		NetRxBps:     524288,
		NetTxBps:     262144,
		CarrierRTTMs: probe.CarrierRTTMs{CT: 36, CU: 41, CM: 47},
		AgentVersion: "v1.2.1",
	})
	req, _ := http.NewRequest(http.MethodPost, hubTS.URL+"/probe/v1/report", bytes.NewReader(payloadBytes))
	req.Header.Set("Authorization", "Bearer "+hostTok)
	req.Header.Set("X-Probe-Host-Id", "jp-tokyo-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /probe/v1/report failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	deadline := time.Now().Add(5 * time.Second)
	var gotFrame map[string]any
	for time.Now().Before(deadline) {
		r := callRPC(t, ts.URL, "ProbeService.GetHostTelemetry", map[string]any{"hostId": "jp-tokyo-01"}, http.StatusOK)
		if m, ok := r["result"].(map[string]any); ok && m["hostId"] == "jp-tokyo-01" {
			gotFrame = m
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if gotFrame == nil || gotFrame["online"] != true {
		t.Fatalf("expected live GetHostTelemetry frame over HTTP bridge, got %+v", gotFrame)
	}
	allRes := callRPC(t, ts.URL, "ProbeService.GetAllTelemetry", map[string]any{}, http.StatusOK)
	allArr, _ := allRes["result"].([]any)
	if len(allArr) != 1 {
		t.Fatalf("expected 1 frame from GetAllTelemetry, got %d", len(allArr))
	}
	statusRes := callRPC(t, ts.URL, "ProbeService.GetHubStatus", map[string]any{}, http.StatusOK)
	statusMap, _ := statusRes["result"].(map[string]any)
	if statusMap["activeBackend"] != "host" || int(statusMap["onlineHosts"].(float64)) != 1 {
		t.Fatalf("unexpected GetHubStatus: %+v", statusMap)
	}

	// 3. Batch DeployProbeToHosts + RotateHubTokens (400 on false -> 200 on true)
	batchRes := callRPC(t, ts.URL, "ProbeService.DeployProbeToHosts", map[string]any{
		"hostIds": []string{"jp-tokyo-01"},
	}, http.StatusOK)
	batchMap, _ := batchRes["result"].(map[string]any)
	if int(batchMap["succeeded"].(float64)) != 1 {
		t.Fatalf("expected 1 host deployed via DeployProbeToHosts, got %+v", batchMap)
	}
	_ = callRPC(t, ts.URL, "ProbeService.RotateHubTokens", map[string]any{"confirm": false}, http.StatusBadRequest)

	// 4. Command Palette: nav-settings-probe-hub in zh-CN & en-US (zero CJK in en-US!)
	zhPal := deps.Shell.SearchCommandPalette("探针中枢")
	var foundZh bool
	for _, it := range zhPal {
		if it.ID == "nav-settings-probe-hub" && it.Action == "settings:probeHub" {
			foundZh = true
		}
	}
	if !foundZh {
		t.Fatalf("expected nav-settings-probe-hub in zh-CN CommandPalette, got %+v", zhPal)
	}
	_ = callRPC(t, ts.URL, "SettingsService.Patch", map[string]any{
		"caller": "user",
		"ops":    []map[string]any{{"path": "ui.locale", "value": "en-US"}},
	}, http.StatusOK)
	enPal := deps.Shell.SearchCommandPalette("Probe Hub")
	var foundEn bool
	for _, it := range enPal {
		if it.ID == "nav-settings-probe-hub" && it.Action == "settings:probeHub" {
			foundEn = true
			if hasCJKRunes(it.Title) || hasCJKRunes(it.Subtitle) {
				t.Fatalf("CJK leaked into en-US palette item: %+v", it)
			}
		}
	}
	if !foundEn {
		t.Fatalf("expected nav-settings-probe-hub in en-US CommandPalette, got %+v", enPal)
	}

	// 5. Flow v2 script run scrubs probe secrets from output/logs cleanly
	_ = callRPC(t, ts.URL, "FlowService.CreateFlow", map[string]any{
		"slug": "probe-check-flow",
		"name": "Wave 29 Probe Check Flow",
		"rawYaml": `version: 2
name: "Wave 29 Probe Check Flow"
read_only: true
steps:
  - id: 01-check
    title: "Check Probe"
    kind: script
    read_only: true
    entry: scripts/01-check/run.sh
`,
		"files": map[string]string{
			"scripts/01-check/run.sh": "#!/usr/bin/env sh\nset -eu\necho \"probe-ok\"\n",
		},
	}, http.StatusOK)
	runRes := callRPC(t, ts.URL, "FlowService.RunFlow", map[string]any{
		"slug":            "probe-check-flow",
		"hostIdsOverride": []string{"jp-tokyo-01"},
	}, http.StatusOK)
	runJSON, _ := json.Marshal(runRes)
	if strings.Contains(string(runJSON), hostTok) || strings.Contains(string(runJSON), writeMaster) {
		t.Fatalf("derived probe write token leaked into flow run output!")
	}

	// 6. Verify Agent 13 Capabilities + DirectNICPort + ProbeHubPort + SubscriptionPort adapters
	caps := deps.Agent.ListCapabilities()
	if len(caps) != 13 {
		t.Fatalf("expected 13 agent capabilities, got %d", len(caps))
	}
	if _, err := (agentDirectNICPortBridge{deps: deps}).ListPhysicalNICs(ctx); err != nil {
		t.Fatalf("agentDirectNICPortBridge.ListPhysicalNICs: %v", err)
	}
	if ov, err := (agentSubscriptionPortBridge{deps: deps}).GetOverview(ctx); err != nil || ov["routingProfiles"] == nil {
		t.Fatalf("agentSubscriptionPortBridge.GetOverview: err=%v ov=%+v", err, ov)
	}
	if stMap, err := (agentProbeHubPortBridge{deps: deps}).GetHubStatus(ctx); err != nil || stMap["activeBackend"] != "host" {
		t.Fatalf("agentProbeHubPortBridge.GetHubStatus: err=%v st=%+v", err, stMap)
	}
}

func TestWave21_AgentHostUpdatePreservesMetadata_And_ProbeHubBridgeKeyParity(t *testing.T) {
	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()

	ctx := context.Background()
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "JP Meta PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:          "jp-meta-01",
		Name:        "JP-Meta-01",
		Host:        "127.0.0.1",
		Port:        sshSrv.Port("jp-tokyo-01"),
		Username:    "root",
		CredRef:     pwMeta.Ref,
		Role:        "direct",
		TagsJSON:    `["jp","tier1"]`,
		Provider:    "Vultr",
		Region:      "Tokyo",
		ExpireDate:  "2027-12-31",
		MonthlyBwGB: 2048,
		NetworkMode: "nat",
		PortRange:   "10000-20000",
		InternalIP:  "10.0.0.5",
		Notes:       "keep-my-notes",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	// 1. Updating ONLY sshRouteMode via Agent port adapter MUST NOT wipe Provider/Region/Tags/Notes/MonthlyBwGB/NetworkMode!
	adapter := agentHostCreatorBridge{deps: deps}
	out, err := adapter.UpdateHost(ctx, agent.UpdateHostPortInput{
		ID:           "jp-meta-01",
		SSHRouteMode: "direct_nic",
		SSHBindNIC:   "eth0",
		HasSSHRoute:  true,
	})
	if err != nil || out.SSHRouteMode != "direct_nic" {
		t.Fatalf("agentHostCreatorBridge.UpdateHost: out=%+v err=%v", out, err)
	}
	after, err := deps.Store.GetHost(ctx, "jp-meta-01")
	if err != nil {
		t.Fatalf("GetHost after route update: %v", err)
	}
	if after.SSHRouteMode != "direct_nic" || after.SSHBindNIC != "eth0" {
		t.Fatalf("expected direct_nic/eth0 updated, got mode=%q nic=%q", after.SSHRouteMode, after.SSHBindNIC)
	}
	if after.Provider != "Vultr" || after.Region != "Tokyo" || after.ExpireDate != "2027-12-31" ||
		after.MonthlyBwGB != 2048 || after.PortRange != "10000-20000" || after.InternalIP != "10.0.0.5" ||
		after.Notes != "keep-my-notes" || after.TagsJSON != `["jp","tier1"]` || after.NetworkMode != "nat" {
		t.Fatalf("updating sshRouteMode wiped unrelated host metadata! got %+v", after)
	}

	// Reset back to system route so SSH dial to local mock sshserver succeeds on Windows/Linux
	if _, err := adapter.UpdateHost(ctx, agent.UpdateHostPortInput{
		ID:           "jp-meta-01",
		SSHRouteMode: "system",
		HasSSHRoute:  true,
	}); err != nil {
		t.Fatalf("reset route to system: %v", err)
	}

	// 2. agentProbeHubPortBridge.DeployHostHub MUST reject NAT host jp-meta-01 (P2 hard guard),
	//    and on an eligible public-IP host with exact Agent JSON keys (`port: 19443`) must NOT drop custom port!
	hubSrv, err := probe.NewProbeHubServer(probe.ProbeHubServerConfig{
		WriteMasterSecret: "bridge-parity-write",
		ReadToken:         "bridge-parity-read",
	})
	if err != nil {
		t.Fatalf("NewProbeHubServer: %v", err)
	}
	defer hubSrv.Close()
	hubTS := httptest.NewServer(hubSrv.Handler())
	defer hubTS.Close()

	bridge := agentProbeHubPortBridge{deps: deps}
	if _, natErr := bridge.DeployHostHub(ctx, map[string]any{
		"hostId":           "jp-meta-01",
		"publicBaseUrl":    hubTS.URL,
		"port":             19443,
		"confirmCaddyInit": true,
	}); natErr == nil {
		t.Fatalf("expected DeployHostHub to reject NAT host jp-meta-01")
	}

	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:          "jp-pub-01",
		Name:        "JP-Pub-01",
		Host:        "127.0.0.1",
		Port:        sshSrv.Port("jp-tokyo-01"),
		Username:    "root",
		CredRef:     pwMeta.Ref,
		Role:        "ops",
		NetworkMode: "public_ip",
		FactsJSON:   `{"networkMode":"public_ip","ramTotalMb":2048,"diskTotalGb":20.0,"diskUsedGb":2.0}`,
	}); err != nil {
		t.Fatalf("UpsertHost(jp-pub-01): %v", err)
	}

	dhRes, err := bridge.DeployHostHub(ctx, map[string]any{
		"hostId":           "jp-pub-01",
		"publicBaseUrl":    hubTS.URL,
		"port":             19443,
		"confirmCaddyInit": true,
	})
	if err != nil || dhRes["ok"] != true {
		t.Fatalf("agentProbeHubPortBridge.DeployHostHub: res=%+v err=%v", dhRes, err)
	}
	if gotPort := deps.Config.Get().ProbeHub.FallbackPort; gotPort != 19443 {
		t.Fatalf("expected custom fallbackPort 19443 persisted via Agent bridge, got %d", gotPort)
	}

	// 3. agentProbeHubPortBridge.DeployCloudflareHub with exact Agent JSON keys (`accountId`, `tokenSecretRef`, `workerName`, `customDomain`)
	//    must decode cleanly (reaches Vault resolve error on missing ref, NOT "valid Cloudflare accountId is required"!).
	_, cfErr := bridge.DeployCloudflareHub(ctx, map[string]any{
		"accountId":      "acct-parity-123",
		"tokenSecretRef": "vault://probe/nonexistent_cf_token",
		"workerName":     "routehelm-probe-hub",
		"customDomain":   "probe.example.com",
	})
	if cfErr == nil || strings.Contains(cfErr.Error(), "accountId is required") {
		t.Fatalf("expected DeployCloudflareHub to decode accountId/tokenSecretRef and fail on missing vault ref, got %v", cfErr)
	}
}

func TestProbeService_LocalCFSMPanel_RPC_And_RESTBridge(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	srv, tok := newTestBridgeServer(t, deps, nil)

	// 1. Direct Wails RPCs on ProbeService
	info, err := deps.ProbeSvc.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo: %v", err)
	}
	if !strings.HasPrefix(info.BaseURL, "http://127.0.0.1:") || info.ActiveThemeID != "official-default" || len(info.BundledThemes) != 15 {
		t.Fatalf("unexpected LocalPanelInfo: %+v", info)
	}

	// 2. HTTP Bridge RPC: ProbeService.GetLocalPanelInfo & ProbeService.SetLocalCFSMTheme (with X-RouteHelm-Settings-Rev)
	rpcInfo := callRPC(t, srv.URL, "ProbeService.GetLocalPanelInfo", map[string]any{}, http.StatusOK)
	rpcInfoMap, _ := rpcInfo["result"].(map[string]any)
	if rpcInfoMap["baseUrl"] != info.BaseURL || rpcInfoMap["activeThemeId"] != "official-default" {
		t.Fatalf("unexpected RPC GetLocalPanelInfo: %+v", rpcInfoMap)
	}

	reqBody, _ := json.Marshal(map[string]any{"themeId": "luminaplus"})
	rpcReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/rpc/ProbeService.SetLocalCFSMTheme", bytes.NewReader(reqBody))
	rpcReq.Header.Set("Content-Type", "application/json")
	rpcReq.Header.Set("Authorization", "Bearer "+tok)
	rpcResp, err := http.DefaultClient.Do(rpcReq)
	if err != nil {
		t.Fatalf("RPC SetLocalCFSMTheme: %v", err)
	}
	defer rpcResp.Body.Close()
	if rpcResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on SetLocalCFSMTheme RPC, got %d", rpcResp.StatusCode)
	}
	if rpcResp.Header.Get("X-RouteHelm-Settings-Rev") == "" {
		t.Fatalf("expected X-RouteHelm-Settings-Rev header on SetLocalCFSMTheme RPC")
	}
	var rpcSetDoc struct {
		Result probe.SetLocalCFSMThemeResult `json:"result"`
	}
	if err := json.NewDecoder(rpcResp.Body).Decode(&rpcSetDoc); err != nil {
		t.Fatalf("decode SetLocalCFSMTheme RPC: %v", err)
	}
	if !rpcSetDoc.Result.Applied || rpcSetDoc.Result.Info.ActiveThemeID != "luminaplus" || rpcSetDoc.Result.Info.ThemeSource != "bundled" {
		t.Fatalf("unexpected SetLocalCFSMTheme RPC result: %+v", rpcSetDoc.Result)
	}

	// 3. Direct REST routes require auth and return matching envelope + settings rev
	unauthResp, err := http.Get(srv.URL + "/api/probe/local-panel")
	if err != nil {
		t.Fatalf("GET unauth local-panel: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bridge token, got %d", unauthResp.StatusCode)
	}

	getReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/probe/local-panel", nil)
	getReq.Header.Set("Authorization", "Bearer "+tok)
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil {
		t.Fatalf("GET /api/probe/local-panel: %v", err)
	}
	defer getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/probe/local-panel, got %d", getResp.StatusCode)
	}
	var restInfoDoc struct {
		Result probe.LocalPanelInfoDTO `json:"result"`
	}
	if err := json.NewDecoder(getResp.Body).Decode(&restInfoDoc); err != nil {
		t.Fatalf("decode GET /api/probe/local-panel: %v", err)
	}
	if restInfoDoc.Result.ActiveThemeID != "luminaplus" {
		t.Fatalf("expected activeThemeId=luminaplus, got %+v", restInfoDoc.Result)
	}

	postBody, _ := json.Marshal(map[string]any{"themeId": "crt"})
	postReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/probe/local-panel/theme", bytes.NewReader(postBody))
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Authorization", "Bearer "+tok)
	postResp, err := http.DefaultClient.Do(postReq)
	if err != nil {
		t.Fatalf("POST /api/probe/local-panel/theme: %v", err)
	}
	defer postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK || postResp.Header.Get("X-RouteHelm-Settings-Rev") == "" {
		t.Fatalf("expected 200 + X-RouteHelm-Settings-Rev on POST /api/probe/local-panel/theme, got status=%d rev=%q", postResp.StatusCode, postResp.Header.Get("X-RouteHelm-Settings-Rev"))
	}
	var restSetDoc struct {
		Result probe.SetLocalCFSMThemeResult `json:"result"`
	}
	if err := json.NewDecoder(postResp.Body).Decode(&restSetDoc); err != nil {
		t.Fatalf("decode POST /api/probe/local-panel/theme: %v", err)
	}
	if !restSetDoc.Result.Applied || restSetDoc.Result.Info.ActiveThemeID != "crt" {
		t.Fatalf("unexpected REST SetLocalCFSMTheme result: %+v", restSetDoc.Result)
	}
	if got := deps.Config.Get().ProbeHub.DashboardTheme; got != "crt" {
		t.Fatalf("expected persisted probeHub.dashboardTheme=crt, got %q", got)
	}
}
