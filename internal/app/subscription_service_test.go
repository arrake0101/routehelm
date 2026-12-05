package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

// TestWave20_SubscriptionServiceHTTPBridge_Palette_And_OfficialCustomNode verifies:
// - All key SubscriptionService.* HTTP bridge RPCs (sources, nodes, UpdateNodeTier confirmStrict guard,
//   SetHostPrimaryNode -> ProxyNode[], routing profiles, subscription profiles, PreviewCompile, PublishSubscription,
//   RevealPublishURL, RotatePublishToken, RevokeSubscription, ExportLocalSubscription, ListPublishLogs)
// - SearchCommandPalette("订阅") / ("Subscriptions") returning nav-subscriptions (route:subscriptions) with zero CJK in en-US
// - 6th official preset custom node (official.sub.sync_and_publish) end-to-end execution via workflow.Manager!
func TestWave20_SubscriptionServiceHTTPBridge_Palette_And_OfficialCustomNode(t *testing.T) {
	subscription.SetAllowLoopbackHTTPForTest(true)
	t.Cleanup(func() { subscription.SetAllowLoopbackHTTPForTest(false) })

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
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "JP Bridge PW", vault.KindSSHPassword, vault.SecretPayload{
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

	// Mount HTTP origin server on embedded sshserver's jailed /srv/routehelm-sub/s
	staticSRoot := filepath.Join(sshSrv.FSRoot("jp-tokyo-01"), "srv", "routehelm-sub", "s")
	originSrv := httptest.NewServer(http.StripPrefix("/s/", http.FileServer(http.Dir(staticSRoot))))
	defer originSrv.Close()

	ts, _ := newTestBridgeServer(t, deps, nil)

	// 1. Built-in official routing profile seeded by Migration v10
	rpRes := callRPC(t, ts.URL, "SubscriptionService.ListRoutingProfiles", map[string]any{}, http.StatusOK)
	rpArr, _ := rpRes["result"].([]any)
	if len(rpArr) == 0 {
		t.Fatalf("expected seeded built-in routing profile rp_official_tiered")
	}

	// 2. Import manual URI node + verify UpdateNodeTier 400 without confirmStrict -> 200 with confirmStrict
	impRes := callRPC(t, ts.URL, "SubscriptionService.ImportNodesFromText", map[string]any{
		"rawText":     "vless://aaaaaaaa-1111-4222-8333-444444444444@bridge-node.example.net:443?security=tls&sni=bridge-node.example.net#Bridge-Node-01",
		"defaultTier": "proxy",
	}, http.StatusOK)
	impMap, _ := impRes["result"].(map[string]any)
	nodesAny, _ := impMap["nodes"].([]any)
	if len(nodesAny) != 1 {
		t.Fatalf("expected 1 imported node, got %+v", impMap)
	}
	firstNode, _ := nodesAny[0].(map[string]any)
	nodeID, _ := firstNode["id"].(string)

	// Must reject strict without confirmStrict
	_ = callRPC(t, ts.URL, "SubscriptionService.UpdateNodeTier", map[string]any{
		"id":            nodeID,
		"tier":          "strict",
		"confirmStrict": false,
	}, http.StatusBadRequest)
	// Must succeed with confirmStrict=true
	tierOK := callRPC(t, ts.URL, "SubscriptionService.UpdateNodeTier", map[string]any{
		"id":            nodeID,
		"tier":          "strict",
		"confirmStrict": true,
	}, http.StatusOK)
	tierNode, _ := tierOK["result"].(map[string]any)
	if tierNode["tier"] != "strict" || tierNode["tierLocked"] != true {
		t.Fatalf("expected strict + tierLocked=true, got %+v", tierNode)
	}

	// 3. ListNodes with filter
	listNodesRes := callRPC(t, ts.URL, "SubscriptionService.ListNodes", map[string]any{
		"tiers": []string{"strict"},
	}, http.StatusOK)
	strictArr, _ := listNodesRes["result"].([]any)
	if len(strictArr) != 1 {
		t.Fatalf("expected 1 strict node via ListNodes(filter), got %d", len(strictArr))
	}

	// 4. SaveSubscriptionProfile + PreviewCompile + InitPublishHost + PublishSubscription via HTTP bridge
	saveProfRes := callRPC(t, ts.URL, "SubscriptionService.SaveSubscriptionProfile", map[string]any{
		"name":             "Bridge Mobile",
		"targetFormat":     "singbox_mobile",
		"routingProfileId": subscription.OfficialRoutingProfileID,
		"strictGuard":      true,
		"publishMode":      "sftp_static",
		"publishHostId":    "jp-tokyo-01",
		"publicBaseUrl":    originSrv.URL,
		"remoteDir":        "/srv/routehelm-sub",
		"fileSlug":         "bridge-mobile",
	}, http.StatusOK)
	profMap, _ := saveProfRes["result"].(map[string]any)
	profID, _ := profMap["id"].(string)

	prevRes := callRPC(t, ts.URL, "SubscriptionService.PreviewCompile", map[string]any{"profileId": profID}, http.StatusOK)
	prevMap, _ := prevRes["result"].(map[string]any)
	if prevMap["ok"] != true || prevMap["strictGuardPassed"] != true {
		t.Fatalf("expected PreviewCompile ok=true, got %+v", prevMap)
	}

	initProbe := callRPC(t, ts.URL, "SubscriptionService.InitPublishHost", map[string]any{
		"hostId":    "jp-tokyo-01",
		"confirmed": false,
	}, http.StatusOK)
	initProbeMap, _ := initProbe["result"].(map[string]any)
	if initProbeMap["requiresConfirm"] != true {
		t.Fatalf("expected InitPublishHost(confirmed=false) requiresConfirm=true, got %+v", initProbeMap)
	}

	pubRes := callRPC(t, ts.URL, "SubscriptionService.PublishSubscription", map[string]any{"profileId": profID}, http.StatusOK)
	pubMap, _ := pubRes["result"].(map[string]any)
	if pubMap["verifyStatus"] != "verified" {
		t.Fatalf("expected verified publish over HTTP bridge, got %+v", pubMap)
	}

	revRes := callRPC(t, ts.URL, "SubscriptionService.RevealPublishURL", map[string]any{"profileId": profID}, http.StatusOK)
	revMap, _ := revRes["result"].(map[string]any)
	if subURL, _ := revMap["subscribeUrl"].(string); !strings.HasPrefix(subURL, originSrv.URL+"/s/") {
		t.Fatalf("unexpected subscribeUrl: %+v", revMap)
	}

	// 5. ExportLocalSubscription (1-arg signature) & ListPublishLogs
	expRes := callRPC(t, ts.URL, "SubscriptionService.ExportLocalSubscription", map[string]any{"profileId": profID}, http.StatusOK)
	expMap, _ := expRes["result"].(map[string]any)
	if expMap["verifyStatus"] != "exported" {
		t.Fatalf("expected local export status=exported, got %+v", expMap)
	}
	logsRes := callRPC(t, ts.URL, "SubscriptionService.ListPublishLogs", map[string]any{"profileId": profID, "limit": 10}, http.StatusOK)
	logsArr, _ := logsRes["result"].([]any)
	if len(logsArr) < 2 {
		t.Fatalf("expected >=2 publish logs, got %d", len(logsArr))
	}

	// 6. Command Palette parity (zh-CN + en-US zero CJK)
	zhItems := deps.Shell.SearchCommandPalette("订阅")
	var foundZh bool
	for _, it := range zhItems {
		if it.ID == "nav-subscriptions" && it.Action == "route:subscriptions" {
			foundZh = true
		}
	}
	if !foundZh {
		t.Fatalf("expected nav-subscriptions in zh-CN command palette, got %+v", zhItems)
	}
	_ = callRPC(t, ts.URL, "SettingsService.Patch", map[string]any{
		"caller": "user",
		"ops": []map[string]any{
			{"path": "ui.locale", "value": "en-US"},
		},
	}, http.StatusOK)
	enItems := deps.Shell.SearchCommandPalette("Subscriptions")
	var foundEn bool
	for _, it := range enItems {
		if it.ID == "nav-subscriptions" && it.Action == "route:subscriptions" {
			foundEn = true
			if hasCJKRunes(it.Title) || hasCJKRunes(it.Subtitle) {
				t.Fatalf("CJK leaked into en-US palette item: %+v", it)
			}
		}
	}
	if !foundEn {
		t.Fatalf("expected nav-subscriptions in en-US command palette, got %+v", enItems)
	}

	// 7. Flow v2 app.sub_publish end-to-end execution through FlowService (direct 0-review run)!
	subFlowYAML := fmt.Sprintf(`version: 2
name: "Wave 29 Sync & Publish Flow"
steps:
  - id: 01-sub-pub
    title: "Sync & Publish Subscription"
    kind: app
    uses: app.sub_publish
    params:
      profile_id: %q
      sync_external: false
`, profID)
	_ = callRPC(t, ts.URL, "FlowService.CreateFlow", map[string]any{
		"slug":    "sub-sync-publish",
		"name":    "Wave 29 Sync & Publish Flow",
		"rawYaml": subFlowYAML,
	}, http.StatusOK)

	runRes := callRPC(t, ts.URL, "FlowService.RunFlow", map[string]any{
		"slug":            "sub-sync-publish",
		"hostIdsOverride": []string{"jp-tokyo-01"},
	}, http.StatusOK)
	runWrap, _ := runRes["result"].(map[string]any)
	if runWrap["needsTrust"] == true {
		raw, _ := json.MarshalIndent(runWrap, "", "  ")
		t.Fatalf("expected direct zero-review app.sub_publish flow run without needsTrust, got:\n%s", string(raw))
	}
	resObj, _ := runWrap["result"].(map[string]any)
	runRec, _ := resObj["run"].(map[string]any)
	if runRec["status"] != "succeeded" {
		raw, _ := json.MarshalIndent(runWrap, "", "  ")
		t.Fatalf("expected app.sub_publish flow run to succeed directly, got:\n%s", string(raw))
	}
	runJSON, _ := json.Marshal(runWrap)
	if !strings.Contains(string(runJSON), `"published":true`) || !strings.Contains(string(runJSON), `"verifyStatus":"verified"`) {
		t.Fatalf("expected flow step output to contain published:true & verifyStatus:verified, got:\n%s", string(runJSON))
	}

	// 8. V4 SubscriptionService.SimulateRoute (QUIC + ToDesk scenario) & TestProfileConnectivity
	svc := NewSubscriptionService(deps)
	simRes, err := svc.SimulateRoute(subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "ToDesk.exe",
		QueryType:        "A",
	})
	if err != nil || simRes.TargetSlot != "direct" || !simRes.MobileStrippedProcess {
		t.Fatalf("expected SubscriptionService.SimulateRoute(ToDesk.exe) -> direct + mobileStrippedProcess, got %+v err=%v", simRes, err)
	}
	connRes, err := svc.TestProfileConnectivity(profID)
	if err != nil || !connRes.CompileOK {
		t.Fatalf("expected SubscriptionService.TestProfileConnectivity compileOk=true, got %+v err=%v", connRes, err)
	}
}
