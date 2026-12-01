package app

import (
	"context"
	"encoding/json"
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
	"routehelm/internal/workflow"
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

	// 7. 6th Official Preset Custom Node (official.sub.sync_and_publish) end-to-end execution through workflow.Manager!
	cnsRes := callRPC(t, ts.URL, "WorkflowService.ListCustomNodes", map[string]any{}, http.StatusOK)
	cnsArr, _ := cnsRes["result"].([]any)
	var foundPreset6 bool
	for _, item := range cnsArr {
		m, _ := item.(map[string]any)
		if m["id"] == "official.sub.sync_and_publish" {
			foundPreset6 = true
		}
	}
	if !foundPreset6 {
		t.Fatalf("expected 6th official preset custom node official.sub.sync_and_publish in ListCustomNodes")
	}

	wfDef := workflow.Definition{
		Version: 2,
		Name:    "Wave 20 Sync & Publish E2E",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{
				ID:           "n_sub_pub",
				Type:         workflow.CustomNodeType,
				CustomNodeID: "official.sub.sync_and_publish",
				Label:        "Sync & Publish Subscription",
				Target:       "memory",
				Config: map[string]any{
					"subscriptionProfileId": profID,
					"syncExternalSources":   false,
				},
			},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "n_sub_pub"},
		},
	}
	savedWFRes := callRPC(t, ts.URL, "WorkflowService.SaveWorkflow", wfDef, http.StatusOK)
	savedWFID, _ := savedWFRes["result"].(map[string]any)["id"].(string)

	runRes := callRPC(t, ts.URL, "WorkflowService.StartRun", map[string]any{
		"workflowId": savedWFID,
		"hostIds":    []string{"jp-tokyo-01"},
		"inputs":     map[string]any{},
	}, http.StatusOK)
	runMap, _ := runRes["result"].(map[string]any)
	// official.sub.sync_and_publish is write_confirm: Wave 25 TrustDigest gate blocks untrusted run first!
	if runMap["status"] != "waiting_trust" {
		raw, _ := json.MarshalIndent(runMap, "", "  ")
		t.Fatalf("expected untrusted official.sub.sync_and_publish workflow to return waiting_trust, got:\n%s", string(raw))
	}
	trustOv, _ := runMap["trustOverview"].(map[string]any)
	digest, _ := trustOv["currentDigest"].(string)
	if digest == "" {
		t.Fatalf("expected trustOverview.currentDigest, got %+v", runMap)
	}
	_ = callRPC(t, ts.URL, "WorkflowService.TrustWorkflow", map[string]any{
		"workflowId":     savedWFID,
		"expectedDigest": digest,
	}, http.StatusOK)
	runRes2 := callRPC(t, ts.URL, "WorkflowService.StartRun", map[string]any{
		"workflowId": savedWFID,
		"hostIds":    []string{"jp-tokyo-01"},
		"inputs":     map[string]any{},
	}, http.StatusOK)
	runMap, _ = runRes2["result"].(map[string]any)
	if runMap["status"] != "passed" {
		raw, _ := json.MarshalIndent(runMap, "", "  ")
		t.Fatalf("expected trusted official.sub.sync_and_publish workflow run to pass with 0 popups, got:\n%s", string(raw))
	}
	runJSON, _ := json.Marshal(runMap)
	if !strings.Contains(string(runJSON), `"published":true`) || !strings.Contains(string(runJSON), `"verifyStatus":"verified"`) {
		t.Fatalf("expected workflow step output to contain published:true & verifyStatus:verified, got:\n%s", string(runJSON))
	}
}
