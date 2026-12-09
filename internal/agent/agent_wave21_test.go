package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type mockSubscriptionPort struct {
	mu                     sync.Mutex
	overview               map[string]any
	savedSources           []map[string]any
	deletedSources         []string
	syncedSources          []string
	tierUpdates            []string
	primaryUpdates         []string
	savedNodes             []map[string]any
	importedTexts          []string
	savedRoutingProfiles   []map[string]any
	savedSubProfiles       []map[string]any
	publishedProfiles      []string
	rotatedProfiles        []string
	revokedProfiles        []string
	exportedProfiles       []string
	initHostCalls          []string
	routeCalls             []map[string]any
	connectivityCalls      []string
	secretTokenToTestScrub string
}

func (m *mockSubscriptionPort) GetOverview(_ context.Context) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.overview != nil {
		return m.overview, nil
	}
	return map[string]any{
		"nodes": []map[string]any{
			{"id": "n-self-1", "name": "JP-VLESS", "sourceType": "self_hosted", "tier": "quality", "password": m.secretTokenToTestScrub},
			{"id": "n-ext-1", "name": "Airport-HK", "sourceType": "subscription", "tier": "proxy"},
		},
		"sources":  []map[string]any{{"id": "src-1", "name": "DemoAirport", "defaultTier": "proxy", "rawUrl": "https://secret.example.com/sub?tok=" + m.secretTokenToTestScrub}},
		"profiles": []map[string]any{{"id": "sp_mobile_main", "name": "Mobile Main", "token": m.secretTokenToTestScrub}},
	}, nil
}

func (m *mockSubscriptionPort) PreviewCompile(_ context.Context, profileID string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return map[string]any{
		"profileId":     profileID,
		"strictGuardOk": true,
		"validatorMode": "builtin",
		"slotCounts":    map[string]int{"strict": 1, "quality": 2, "proxy": 3},
		"subscribeUrl":  "https://pub.example.com/s/" + m.secretTokenToTestScrub + "/mobile.json",
		"redactedJson":  `{"outbounds":[{"tag":"Direct"}]}`,
	}, nil
}

func (m *mockSubscriptionPort) SaveSource(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.savedSources = append(m.savedSources, raw)
	return map[string]any{"id": "src-new-1", "name": raw["name"], "defaultTier": raw["defaultTier"]}, nil
}

func (m *mockSubscriptionPort) DeleteSource(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletedSources = append(m.deletedSources, id)
	return nil
}

func (m *mockSubscriptionPort) SyncSource(_ context.Context, sourceID string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncedSources = append(m.syncedSources, sourceID)
	return map[string]any{"sourceId": sourceID, "added": 2, "updated": 1, "removed": 0}, nil
}

func (m *mockSubscriptionPort) UpdateNodeTier(_ context.Context, nodeID, tier string, confirmStrict bool) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tierUpdates = append(m.tierUpdates, nodeID+":"+tier)
	return map[string]any{"id": nodeID, "tier": tier, "confirmStrict": confirmStrict}, nil
}

func (m *mockSubscriptionPort) SetHostPrimaryNode(_ context.Context, hostID, nodeID string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.primaryUpdates = append(m.primaryUpdates, hostID+":"+nodeID)
	return map[string]any{"hostId": hostID, "primaryNodeId": nodeID}, nil
}

func (m *mockSubscriptionPort) SaveNode(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneStringAnyMap(raw)
	if stringArg(cp, "id") == "" {
		cp["id"] = "node-gen-" + stringArg(cp, "name")
	}
	m.savedNodes = append(m.savedNodes, cp)
	return cp, nil
}

func (m *mockSubscriptionPort) DeleteNode(_ context.Context, _ string) error { return nil }

func (m *mockSubscriptionPort) ImportNodesFromText(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rawText := stringArg(raw, "rawText")
	m.importedTexts = append(m.importedTexts, rawText)
	var nodes []map[string]any
	if strings.Contains(strings.ToLower(rawText), "http://") || strings.Contains(strings.ToLower(rawText), "socks5://") {
		nodes = append(nodes, map[string]any{
			"id":           "n-imp-res-1",
			"name":         "US-Webshare-URI",
			"protocol":     "http",
			"detourNodeId": "__relay_group__",
			"tier":         stringArg(raw, "defaultTier"),
			"password":     m.secretTokenToTestScrub,
		})
	}
	return map[string]any{"imported": 1, "defaultTier": raw["defaultTier"], "nodes": nodes}, nil
}

func (m *mockSubscriptionPort) SimulateRoute(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routeCalls = append(m.routeCalls, cloneStringAnyMap(raw))
	return map[string]any{
		"routingProfileId": stringArg(raw, "routingProfileId"),
		"target":           stringArg(raw, "target"),
		"queryType":        stringArg(raw, "queryType"),
		"matchedLayer":     "L1",
		"matchedRule":      "process_name:ToDesk.exe",
		"targetSlot":       "direct",
		"dnsRouteNote":     "Direct DoH 223.5.5.5",
		"hopChain":         []string{"Direct"},
		"token":            m.secretTokenToTestScrub,
	}, nil
}

func (m *mockSubscriptionPort) TestProfileConnectivity(_ context.Context, profileID string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connectivityCalls = append(m.connectivityCalls, profileID)
	return map[string]any{
		"profileId":       profileID,
		"ok":              true,
		"compileOk":       true,
		"reachableGroups": 5,
		"totalGroups":     5,
		"summary":         "5/5 policy groups reachable",
		"subscribeUrl":    "https://pub.example.com/s/" + m.secretTokenToTestScrub + "/mobile.json",
		"groups": []map[string]any{
			{"groupId": "strict", "groupName": "Claude", "viaRelayGroup": true, "reachable": true, "latencyMs": 168},
		},
	}, nil
}

func (m *mockSubscriptionPort) SaveRoutingProfile(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.savedRoutingProfiles = append(m.savedRoutingProfiles, raw)
	return map[string]any{"id": "rp-custom-1", "name": raw["name"]}, nil
}

func (m *mockSubscriptionPort) DeleteRoutingProfile(_ context.Context, _ string) error { return nil }

func (m *mockSubscriptionPort) SaveSubscriptionProfile(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.savedSubProfiles = append(m.savedSubProfiles, raw)
	return map[string]any{"id": "sp_mobile_main", "name": raw["name"]}, nil
}

func (m *mockSubscriptionPort) DeleteSubscriptionProfile(_ context.Context, _ string) error { return nil }

func (m *mockSubscriptionPort) InitPublishHost(_ context.Context, hostID, remoteDir, publicBaseURL string, confirmed bool) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.initHostCalls = append(m.initHostCalls, hostID)
	return map[string]any{"hostId": hostID, "remoteDir": remoteDir, "publicBaseUrl": publicBaseURL, "confirmed": confirmed, "ready": true}, nil
}

func (m *mockSubscriptionPort) PublishSubscription(_ context.Context, profileID string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.publishedProfiles = append(m.publishedProfiles, profileID)
	return map[string]any{
		"profileId":    profileID,
		"nodeCount":    4,
		"sha256":       "abc123def456",
		"verifyStatus": "verified",
		"token":        m.secretTokenToTestScrub,
		"subscribeUrl": "https://pub.example.com/s/" + m.secretTokenToTestScrub + "/mobile.json",
	}, nil
}

func (m *mockSubscriptionPort) RotatePublishToken(_ context.Context, profileID string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rotatedProfiles = append(m.rotatedProfiles, profileID)
	return map[string]any{"profileId": profileID, "rotated": true, "token": "rotated-secret-never-echo"}, nil
}

func (m *mockSubscriptionPort) RevokeSubscription(_ context.Context, profileID string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revokedProfiles = append(m.revokedProfiles, profileID)
	return map[string]any{"profileId": profileID, "revoked": true}, nil
}

func (m *mockSubscriptionPort) ExportLocalSubscription(_ context.Context, profileID, destPath string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exportedProfiles = append(m.exportedProfiles, profileID+":"+destPath)
	return map[string]any{"profileId": profileID, "destPath": destPath}, nil
}

type mockProbeHubPort struct {
	mu               sync.Mutex
	savedConfigs     []map[string]any
	deployedCF       []map[string]any
	deployedHosts    []map[string]any
	deployedProbes   []map[string]any
	rotatedCount     int
	reconnectedCount int
	testCalls        int
}

func (m *mockProbeHubPort) GetHubStatus(_ context.Context) (map[string]any, error) {
	return map[string]any{
		"configuredMode":  "auto",
		"activeBackend":   "cloudflare",
		"connectionState": "connected",
		"onlineHosts":     2,
		"totalHosts":      3,
		"readToken":       "must-never-leak-read-token",
	}, nil
}

func (m *mockProbeHubPort) GetAllTelemetry(_ context.Context) ([]map[string]any, error) {
	return []map[string]any{
		{
			"hostId":       "jp-01",
			"online":       true,
			"cpuPct":       18.5,
			"carrierRttMs": map[string]any{"CT": 42, "CU": 48, "CM": 55},
		},
	}, nil
}

func (m *mockProbeHubPort) GetHostTelemetry(_ context.Context, hostID string) (map[string]any, error) {
	return map[string]any{
		"hostId":       hostID,
		"online":       true,
		"cpuPct":       18.5,
		"carrierRttMs": map[string]any{"CT": 42, "CU": 48, "CM": 55},
	}, nil
}

func (m *mockProbeHubPort) SaveHubConfig(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.savedConfigs = append(m.savedConfigs, raw)
	return raw, nil
}

func (m *mockProbeHubPort) DeployCloudflareHub(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deployedCF = append(m.deployedCF, raw)
	return map[string]any{"ok": true, "endpoint": "https://routehelm-probe-hub.workers.dev", "writeToken": "secret-should-be-redacted"}, nil
}

func (m *mockProbeHubPort) DeployHostHub(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deployedHosts = append(m.deployedHosts, raw)
	return map[string]any{"ok": true, "hostId": raw["hostId"]}, nil
}

func (m *mockProbeHubPort) TestHubConnection(_ context.Context) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.testCalls++
	return map[string]any{"ok": true, "latencyMs": 32}, nil
}

func (m *mockProbeHubPort) ReconnectHub(_ context.Context) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reconnectedCount++
	return map[string]any{"reconnected": true}, nil
}

func (m *mockProbeHubPort) RotateHubTokens(_ context.Context, confirm bool) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rotatedCount++
	return map[string]any{"rotated": confirm}, nil
}

func (m *mockProbeHubPort) DeployProbeToHosts(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deployedProbes = append(m.deployedProbes, raw)
	return map[string]any{"deployed": true}, nil
}

type mockDirectNICPort struct {
	mu         sync.Mutex
	probedHost string
	probedNIC  string
}

func (m *mockDirectNICPort) ListPhysicalNICs(_ context.Context) ([]map[string]any, error) {
	return []map[string]any{
		{"name": "WLAN", "ipv4": "192.168.1.50", "up": true},
		{"name": "Ethernet", "ipv4": "10.0.0.12", "up": true},
	}, nil
}

func (m *mockDirectNICPort) ProbePhysicalDirect(_ context.Context, hostID, preferredNIC string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.probedHost = hostID
	m.probedNIC = preferredNIC
	return map[string]any{"ok": true, "hostId": hostID, "nic": preferredNIC, "rttMs": 28}, nil
}

type mockWorkflowManagePort struct {
	mu            sync.Mutex
	cloned        []string
	saved         []map[string]any
	cronCalls     []string
	deletedNodes  []string
	resetOfficial []string
}

func (m *mockWorkflowManagePort) CloneTemplate(_ context.Context, templateID, customName string, _ []string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cloned = append(m.cloned, templateID+":"+customName)
	return map[string]any{"id": "wf-cloned-1", "templateId": templateID, "name": customName}, nil
}

func (m *mockWorkflowManagePort) SaveWorkflow(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved = append(m.saved, raw)
	return map[string]any{"id": "wf-saved-1", "name": raw["name"]}, nil
}

func (m *mockWorkflowManagePort) SetCronEnabled(_ context.Context, workflowID, cronExpr string, enabled bool) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cronCalls = append(m.cronCalls, workflowID+":"+cronExpr)
	return map[string]any{"id": workflowID, "cronExpr": cronExpr, "cronEnabled": enabled}, nil
}

func (m *mockWorkflowManagePort) DeleteCustomNode(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletedNodes = append(m.deletedNodes, id)
	return nil
}

func (m *mockWorkflowManagePort) ResetOfficialCustomNode(_ context.Context, id string) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetOfficial = append(m.resetOfficial, id)
	return map[string]any{"id": id, "origin": "official"}, nil
}

type mockValidateWorkflowPort struct{}

func (mockValidateWorkflowPort) ValidateDraft(draft map[string]any) (bool, []string, error) {
	nodes, _ := draft["nodes"].([]any)
	if len(nodes) == 0 {
		return false, []string{"workflow must have at least one node"}, nil
	}
	return true, nil, nil
}
func (mockValidateWorkflowPort) ListWorkflowsSummary(_ context.Context) ([]map[string]any, error) { return nil, nil }
func (mockValidateWorkflowPort) RunApprovedWorkflow(_ context.Context, _ string, _ []string, _, _ string) (map[string]any, error) {
	return nil, nil
}
func (mockValidateWorkflowPort) RunApprovedWorkflowWithInputs(_ context.Context, _ string, _ map[string]any, _ []string, _, _ string) (map[string]any, error) {
	return nil, nil
}
func (mockValidateWorkflowPort) ListCustomNodesSummary(_ context.Context) ([]map[string]any, error) { return nil, nil }
func (mockValidateWorkflowPort) SaveAgentCustomNode(_ context.Context, raw map[string]any) (map[string]any, error) {
	return raw, nil
}

func newWave21TestHarness(t *testing.T) (
	*Manager,
	*store.Store,
	*vault.Vault,
	*config.Manager,
	*mockSubscriptionPort,
	*mockProbeHubPort,
	*mockDirectNICPort,
	*mockWorkflowManagePort,
	*[]map[string]any,
	*sync.Mutex,
) {
	t.Helper()
	homeDir := t.TempDir()
	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	v.SetSettingsRefScanner(cfg.VaultRefScanner())

	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	var mu sync.Mutex
	var emitted []map[string]any
	mgr := NewManager(homeDir, st, v, cfg, eng, nil, nil, func(ev string, data any) {
		mu.Lock()
		emitted = append(emitted, map[string]any{"event": ev, "data": data})
		mu.Unlock()
	}, nil)
	t.Cleanup(func() { _ = mgr.Close() })

	subPort := &mockSubscriptionPort{secretTokenToTestScrub: "SUPER_SECRET_SUB_TOKEN_9988"}
	probePort := &mockProbeHubPort{}
	nicPort := &mockDirectNICPort{}
	wfManagePort := &mockWorkflowManagePort{}
	mgr.SetSubscriptionPort(subPort)
	mgr.SetProbeHubPort(probePort)
	mgr.SetDirectNICPort(nicPort)
	mgr.SetWorkflowPort(mockValidateWorkflowPort{})
	mgr.SetWorkflowManagePort(wfManagePort)

	return mgr, st, v, cfg, subPort, probePort, nicPort, wfManagePort, &emitted, &mu
}

func mustExecTool(t *testing.T, mgr *Manager, sessionID, name string, args map[string]any) (toolExecOutcome, error) {
	t.Helper()
	b, _ := json.Marshal(args)
	return mgr.caps.ExecuteTool(context.Background(), sessionID, "run-wave21", nil, LLMToolCall{
		ID:        "tc-" + name,
		Name:      name,
		Arguments: string(b),
	})
}

func setCapTest(t *testing.T, cfg *config.Manager, ops ...config.PatchOp) {
	t.Helper()
	out, err := cfg.Patch(config.PatchRequest{Caller: "user", Ops: ops})
	if errors.Is(err, config.ErrHITLRequired) && out.HITLCard != nil {
		if _, err2 := cfg.Patch(config.PatchRequest{Caller: "user", Ops: ops, ApprovalToken: out.HITLCard.Token}); err2 != nil {
			t.Fatalf("confirm cap patch: %v", err2)
		}
		return
	}
	if err != nil {
		t.Fatalf("cap patch: %v", err)
	}
}

func TestWave21CapabilitySwitchesAndIsolation(t *testing.T) {
	mgr, _, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()

	// 1. Default settings expose exact 13 capabilities with subscriptionRead & subscriptionManage enabled.
	caps := mgr.ListCapabilities()
	if len(caps) != 13 {
		t.Fatalf("expected 13 capabilities, got %d", len(caps))
	}
	byKey := map[string]CapabilityMeta{}
	for _, c := range caps {
		byKey[c.Key] = c
	}
	if !byKey["subscriptionRead"].Enabled || !byKey["subscriptionManage"].Enabled {
		t.Fatalf("expected subscriptionRead & subscriptionManage enabled by default: %+v", byKey)
	}

	// 2. Disable subscriptionRead -> tools hidden & execution blocked.
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.subscriptionRead", Value: false})
	for _, td := range mgr.caps.ToolDefinitions(cfg.Get()) {
		if td.Name == "sub_overview_read" || td.Name == "sub_preview_compile" {
			t.Fatalf("expected %s hidden when subscriptionRead=false", td.Name)
		}
	}
	if _, err := mustExecTool(t, mgr, "s1", "sub_overview_read", nil); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for sub_overview_read, got %v", err)
	}

	// 3. Disable subscriptionManage -> tools hidden & execution blocked.
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.subscriptionManage", Value: false})
	if _, err := mustExecTool(t, mgr, "s1", "sub_profile_publish", map[string]any{"action": "publish", "profileId": "sp_mobile_main"}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for sub_profile_publish, got %v", err)
	}

	// 4. Disable vpsRead -> blocks probe_telemetry_read & vps_direct_nic_probe.
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.vpsRead", Value: false})
	if _, err := mustExecTool(t, mgr, "s1", "probe_telemetry_read", nil); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for probe_telemetry_read, got %v", err)
	}
	if _, err := mustExecTool(t, mgr, "s1", "vps_direct_nic_probe", map[string]any{"listOnly": true}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for vps_direct_nic_probe, got %v", err)
	}

	// 5. Disable vpsManage -> blocks probe_hub_manage; disable workflowEdit -> blocks workflow_save & custom_node_manage.
	setCapTest(t, cfg,
		config.PatchOp{Path: "agent.capabilities.vpsManage", Value: false},
		config.PatchOp{Path: "agent.capabilities.workflowEdit", Value: false},
	)
	if _, err := mustExecTool(t, mgr, "s1", "probe_hub_manage", map[string]any{"action": "reconnect"}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for probe_hub_manage, got %v", err)
	}
	if _, err := mustExecTool(t, mgr, "s1", "workflow_save", map[string]any{"action": "clone_template", "templateId": "tpl-01-deploy-speedtest"}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for workflow_save, got %v", err)
	}
	if _, err := mustExecTool(t, mgr, "s1", "custom_node_manage", map[string]any{"action": "delete", "id": "custom.foo"}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for custom_node_manage, got %v", err)
	}
	_ = ctx
}

func TestWave21SubscriptionToolsSecurityAndHITL(t *testing.T) {
	mgr, st, v, cfg, subPort, _, _, _, _, _ := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave21 Sub Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Read-only sub_overview_read & sub_preview_compile NEVER leak secret fields!
	ovOut, err := mustExecTool(t, mgr, sess.ID, "sub_overview_read", nil)
	if err != nil || !ovOut.ReadOnly {
		t.Fatalf("sub_overview_read failed: err=%v readOnly=%v", err, ovOut.ReadOnly)
	}
	ovJSON, _ := json.Marshal(ovOut.Result)
	if strings.Contains(string(ovJSON), subPort.secretTokenToTestScrub) {
		t.Fatalf("sub_overview_read leaked plaintext secret: %s", string(ovJSON))
	}

	prevOut, err := mustExecTool(t, mgr, sess.ID, "sub_preview_compile", map[string]any{"profileId": "sp_mobile_main"})
	if err != nil || !prevOut.ReadOnly {
		t.Fatalf("sub_preview_compile failed: err=%v", err)
	}
	prevJSON, _ := json.Marshal(prevOut.Result)
	if strings.Contains(string(prevJSON), subPort.secretTokenToTestScrub) {
		t.Fatalf("sub_preview_compile leaked plaintext secret: %s", string(prevJSON))
	}

	// 2. sub_source_manage guards: reject defaultTier=strict, guide vault_request_secret on missing/plaintext URL, reject cross-scope ref.
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_source_manage", map[string]any{
		"action":       "save",
		"name":         "BadAirport",
		"urlSecretRef": "vault://sub/s1",
		"defaultTier":  "strict",
	}); err == nil {
		t.Fatalf("expected external source defaultTier=strict to be rejected")
	}

	needSec, err := mustExecTool(t, mgr, sess.ID, "sub_source_manage", map[string]any{
		"action":      "save",
		"name":        "DemoAirport",
		"defaultTier": "proxy",
	})
	if err != nil {
		t.Fatalf("sub_source_manage missing secret should return needs_secret guidance, got err: %v", err)
	}
	if m, _ := needSec.Result.(map[string]any); stringArg(m, "recommendedTool") != "vault_request_secret" || stringArg(m, "secretKind") != "subscription_url" {
		t.Fatalf("expected vault_request_secret(subscription_url) guidance, got %+v", needSec.Result)
	}

	if _, err := mustExecTool(t, mgr, sess.ID, "sub_source_manage", map[string]any{
		"action":       "save",
		"name":         "WrongScope",
		"urlSecretRef": "vault://ssh/not-sub",
		"defaultTier":  "proxy",
	}); err == nil {
		t.Fatalf("expected cross-scope vault://ssh/* ref to be rejected for sub_source_manage")
	}

	// Valid vault_request_secret(subscription_url) -> stores under vault://sub/*
	secPrompt, err := mustExecTool(t, mgr, sess.ID, "vault_request_secret", map[string]any{
		"kind":  "subscription_url",
		"label": "Airport Sub Link",
	})
	if err != nil || secPrompt.PendingSecret == nil {
		t.Fatalf("vault_request_secret(subscription_url) failed: err=%v", err)
	}
	if secPrompt.PendingSecret.VaultPrefix != "vault://sub/" {
		t.Fatalf("expected vault://sub/ prefix, got %q", secPrompt.PendingSecret.VaultPrefix)
	}
	resolvedSec, err := mgr.ResolveSecretInput(ctx, sess.ID, secPrompt.PendingSecret.RequestID, ResolveSecretInputPayload{
		Action: "submit",
		Secret: "https://airport.example.com/sub?token=REAL_SUB_SECRET_777",
	})
	if err != nil || !strings.HasPrefix(resolvedSec.VaultRef, "vault://sub/") {
		t.Fatalf("ResolveSecretInput(subscription_url) failed: err=%v ref=%q", err, resolvedSec.VaultRef)
	}

	// Now save source via HITL -> ApproveHITL executes SaveSource cleanly
	srcOut, err := mustExecTool(t, mgr, sess.ID, "sub_source_manage", map[string]any{
		"action":       "save",
		"name":         "DemoAirport",
		"urlSecretRef": resolvedSec.VaultRef,
		"defaultTier":  "download",
	})
	if err != nil || srcOut.PendingHITL == nil || srcOut.PendingHITL.Kind != "sub_source_manage" {
		t.Fatalf("expected pending sub_source_manage HITL, got err=%v hitl=%+v", err, srcOut.PendingHITL)
	}
	// Toggle subscriptionManage OFF -> ApproveHITL MUST fail with ErrCapabilityDisabled!
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.subscriptionManage", Value: false})
	if _, err := mgr.ApproveHITL(ctx, srcOut.PendingHITL.ApprovalID, "", "", ""); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ApproveHITL blocked when subscriptionManage disabled, got %v", err)
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.subscriptionManage", Value: true})

	stApproved, err := mgr.ApproveHITL(ctx, srcOut.PendingHITL.ApprovalID, "", "", "")
	if err != nil || stApproved.Status != "completed" {
		t.Fatalf("ApproveHITL(sub_source_manage) failed: err=%v status=%q", err, stApproved.Status)
	}
	if len(subPort.savedSources) != 1 {
		t.Fatalf("expected 1 SaveSource call, got %d", len(subPort.savedSources))
	}

	// 3. sub_node_manage: strict tier confirmation, external source anti-contamination, & zero-trust URI import Vault stash!
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action": "update_tier",
		"nodeId": "n-self-1",
		"tier":   "strict",
	}); err == nil || !strings.Contains(err.Error(), "STRICT_CONFIRM_REQUIRED") {
		t.Fatalf("expected STRICT_CONFIRM_REQUIRED without confirmStrict, got %v", err)
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":        "update_tier",
		"nodeId":        "n-ext-1",
		"tier":          "strict",
		"confirmStrict": true,
	}); err == nil || !strings.Contains(err.Error(), "STRICT_GUARD_BLOCKED") {
		t.Fatalf("expected STRICT_GUARD_BLOCKED on external subscription node, got %v", err)
	}
	tierOut, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":        "update_tier",
		"nodeId":        "n-self-1",
		"tier":          "strict",
		"confirmStrict": true,
	})
	if err != nil || tierOut.PendingHITL == nil {
		t.Fatalf("expected HITL for strict promotion on self_hosted node: err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, tierOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(update_tier) failed: %v", err)
	}

	// URI import must NOT store plaintext password in SQLite HITL payload_json!
	rawURI := "vless://550e8400-e29b-41d4-a716-446655440000@1.2.3.4:443?security=reality#JP-Secret-Node"
	impOut, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":      "import_uri",
		"rawText":     rawURI,
		"defaultTier": "proxy",
	})
	if err != nil || impOut.PendingHITL == nil {
		t.Fatalf("expected HITL for import_uri: err=%v", err)
	}
	hitlRec, err := st.GetHITLRequest(ctx, impOut.PendingHITL.ApprovalID)
	if err != nil {
		t.Fatalf("GetHITLRequest: %v", err)
	}
	if strings.Contains(hitlRec.PayloadJSON, "550e8400-e29b-41d4-a716-446655440000") {
		t.Fatalf("plaintext URI UUID leaked into SQLite HITL payload_json: %s", hitlRec.PayloadJSON)
	}
	var impPayload map[string]any
	_ = json.Unmarshal([]byte(hitlRec.PayloadJSON), &impPayload)
	stashRef := stringArg(impPayload, "rawTextVaultRef")
	if !strings.HasPrefix(stashRef, "vault://node/") {
		t.Fatalf("expected stashed rawTextVaultRef under vault://node/, got %q", stashRef)
	}
	if _, err := mgr.ApproveHITL(ctx, impOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(import_uri) failed: %v", err)
	}
	if len(subPort.importedTexts) != 1 || subPort.importedTexts[0] != rawURI {
		t.Fatalf("expected ImportNodesFromText to receive decrypted URI, got %+v", subPort.importedTexts)
	}
	// Verify temporary Vault stash was deleted after approval!
	if _, _, rerr := v.Resolve(ctx, stashRef); rerr == nil {
		t.Fatalf("expected temporary rawTextVaultRef %q to be deleted after approval", stashRef)
	}

	// 4. sub_routing_save & sub_profile_publish (HITL + zero plaintext token leak)
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_routing_save", map[string]any{
		"action": "delete",
		"id":     "rp_official_tiered",
	}); err == nil {
		t.Fatalf("expected deleting built-in rp_official_tiered to be blocked")
	}
	rtOut, err := mustExecTool(t, mgr, sess.ID, "sub_routing_save", map[string]any{
		"action":     "save",
		"name":       "Custom Mobile Tiered",
		"finalSlot":  "proxy",
		"l0Baseline": map[string]any{"mobileMtu": 1400},
	})
	if err != nil || rtOut.PendingHITL == nil {
		t.Fatalf("sub_routing_save HITL failed: err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, rtOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(sub_routing_save): %v", err)
	}

	pubOut, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":    "publish",
		"profileId": "sp_mobile_main",
	})
	if err != nil || pubOut.PendingHITL == nil {
		t.Fatalf("sub_profile_publish HITL failed: err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, pubOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(sub_profile_publish): %v", err)
	}
	pubRec, _ := st.GetHITLRequest(ctx, pubOut.PendingHITL.ApprovalID)
	if strings.Contains(pubRec.ResultJSON, subPort.secretTokenToTestScrub) {
		t.Fatalf("publish result leaked plaintext token: %s", pubRec.ResultJSON)
	}
	if len(subPort.publishedProfiles) != 1 || subPort.publishedProfiles[0] != "sp_mobile_main" {
		t.Fatalf("expected PublishSubscription called once, got %+v", subPort.publishedProfiles)
	}
}

func TestWave21ProbeHubTelemetryAndWave16To19GapTools(t *testing.T) {
	mgr, st, v, cfg, _, probePort, nicPort, wfManagePort, emitted, evMu := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave21 Probe & Gaps"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. probe_telemetry_read: read-only, zero SSH, scrubs readToken!
	telOut, err := mustExecTool(t, mgr, sess.ID, "probe_telemetry_read", nil)
	if err != nil || !telOut.ReadOnly {
		t.Fatalf("probe_telemetry_read failed: err=%v", err)
	}
	telJSON, _ := json.Marshal(telOut.Result)
	if strings.Contains(string(telJSON), "must-never-leak-read-token") {
		t.Fatalf("probe_telemetry_read leaked readToken: %s", string(telJSON))
	}

	// 2. probe_hub_manage: missing CF token -> guides vault_request_secret(probe_secret); test_connection is read-only; deploy_cloudflare is HITL!
	needCF, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":      "deploy_cloudflare",
		"cfAccountId": "cf-acc-123",
	})
	if err != nil {
		t.Fatalf("expected needs_secret guidance for deploy_cloudflare without token: %v", err)
	}
	if m, _ := needCF.Result.(map[string]any); stringArg(m, "recommendedTool") != "vault_request_secret" || stringArg(m, "secretKind") != "probe_secret" {
		t.Fatalf("expected vault_request_secret(probe_secret) guidance, got %+v", needCF.Result)
	}

	testOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{"action": "test_connection"})
	if err != nil || !testOut.ReadOnly || probePort.testCalls != 1 {
		t.Fatalf("probe_hub_manage(test_connection) failed: err=%v readOnly=%v calls=%d", err, testOut.ReadOnly, probePort.testCalls)
	}

	cfMeta, err := v.Store(ctx, vault.ScopeProbe, "CF API Token", vault.KindProbeSecret, vault.SecretPayload{Secret: "cf-real-token-secret"})
	if err != nil {
		t.Fatalf("vault.Store probe_secret: %v", err)
	}
	cfDeployOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":           "deploy_cloudflare",
		"cfAccountId":      "cf-acc-123",
		"cfTokenSecretRef": cfMeta.Ref,
		"cfWorkerName":     "routehelm-probe-hub",
	})
	if err != nil || cfDeployOut.PendingHITL == nil || cfDeployOut.PendingHITL.Kind != "probe_hub_manage" {
		t.Fatalf("expected pending probe_hub_manage HITL, got err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, cfDeployOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(deploy_cloudflare): %v", err)
	}
	cfRec, _ := st.GetHITLRequest(ctx, cfDeployOut.PendingHITL.ApprovalID)
	if strings.Contains(cfRec.ResultJSON, "secret-should-be-redacted") {
		t.Fatalf("deploy_cloudflare result leaked writeToken: %s", cfRec.ResultJSON)
	}

	// 3. ui_nav: subscriptions + settings.probeHub normalization + invalid tab rejection!
	navOut, err := mustExecTool(t, mgr, sess.ID, "ui_nav", map[string]any{"route": "subscriptions", "tab": "publish"})
	if err != nil {
		t.Fatalf("ui_nav(subscriptions/publish) failed: %v", err)
	}
	_ = navOut
	navHub, err := mustExecTool(t, mgr, sess.ID, "ui_nav", map[string]any{"route": "settings", "tab": "probehub"})
	if err != nil {
		t.Fatalf("ui_nav(settings/probehub) failed: %v", err)
	}
	if m, _ := navHub.Result.(map[string]any); m != nil {
		if navMap, _ := m["nav"].(map[string]any); stringArg(navMap, "tab") != "probeHub" {
			t.Fatalf("expected tab normalized to probeHub, got %+v", navMap)
		}
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "ui_nav", map[string]any{"route": "subscriptions", "tab": "invalid_tab"}); err == nil {
		t.Fatalf("expected invalid subscriptions tab to be rejected")
	}
	evMu.Lock()
	foundSubNav := false
	for _, e := range *emitted {
		if e["event"] == "agent:ui_nav" {
			if dm, ok := e["data"].(map[string]any); ok && stringArg(dm, "route") == "subscriptions" && stringArg(dm, "tab") == "publish" {
				foundSubNav = true
			}
		}
	}
	evMu.Unlock()
	if !foundSubNav {
		t.Fatalf("expected agent:ui_nav event for subscriptions/publish")
	}

	// 4. vps_create_host & vps_update_host: sshRouteMode & sshRouteConfig + jump cycle rejection!
	hAOut, err := mustExecTool(t, mgr, sess.ID, "vps_create_host", map[string]any{
		"name":         "Bastion-A",
		"host":         "203.0.113.10",
		"port":         22,
		"username":     "root",
		"secret":       "pass-a-123",
		"sshRouteMode": "direct_nic",
		"sshBindNic":   "WLAN",
	})
	if err != nil {
		t.Fatalf("vps_create_host(Bastion-A) failed: %v", err)
	}
	hAID := stringArg(hAOut.Result.(map[string]any), "hostId")
	hARec, err := st.GetHost(ctx, hAID)
	if err != nil || hARec.SSHRouteMode != "direct_nic" || hARec.SSHBindNIC != "WLAN" {
		t.Fatalf("expected persisted direct_nic/WLAN on Bastion-A, got %+v err=%v", hARec, err)
	}

	// Create Target-B jumping through Bastion-A via nested sshRouteConfig
	hBOut, err := mustExecTool(t, mgr, sess.ID, "vps_create_host", map[string]any{
		"name":         "Target-B",
		"host":         "203.0.113.20",
		"port":         22,
		"username":     "root",
		"secret":       "pass-b-123",
		"sshRouteMode": "jump",
		"sshRouteConfig": map[string]any{
			"jumpHostId": hAID,
		},
	})
	if err != nil {
		t.Fatalf("vps_create_host(Target-B via jump) failed: %v", err)
	}
	hBID := stringArg(hBOut.Result.(map[string]any), "hostId")

	// Updating Bastion-A to jump through Target-B MUST be rejected as a jump cycle (A -> B -> A)!
	if _, err := mustExecTool(t, mgr, sess.ID, "vps_update_host", map[string]any{
		"hostId":        hAID,
		"sshRouteMode":  "jump",
		"sshJumpHostId": hBID,
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "cycle") {
		t.Fatalf("expected jump cycle error on A -> B -> A, got %v", err)
	}

	// Embedded credentials in sshProxyUrl MUST be rejected!
	if _, err := mustExecTool(t, mgr, sess.ID, "vps_update_host", map[string]any{
		"hostId":       hAID,
		"sshRouteMode": "proxy",
		"sshProxyUrl":  "socks5://user:pass@127.0.0.1:1080",
	}); err == nil {
		t.Fatalf("expected embedded credentials in sshProxyUrl to be rejected")
	}

	// 5. vps_direct_nic_probe: read-only local NIC list + direct TCP probe!
	nicOut, err := mustExecTool(t, mgr, sess.ID, "vps_direct_nic_probe", map[string]any{
		"hostId":       hAID,
		"preferredNic": "WLAN",
	})
	if err != nil || !nicOut.ReadOnly || nicPort.probedHost != hAID || nicPort.probedNIC != "WLAN" {
		t.Fatalf("vps_direct_nic_probe failed: err=%v host=%q nic=%q", err, nicPort.probedHost, nicPort.probedNIC)
	}

	// 6. workflow_save: HITL-gated clone_template + validation rejection on empty definition!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
		"action":     "save",
		"definition": map[string]any{"name": "Empty Broken Flow", "nodes": []any{}},
	}); err == nil {
		t.Fatalf("expected empty workflow definition to fail validation")
	}
	wfOut, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
		"action":     "clone_template",
		"templateId": "tpl-01-deploy-speedtest",
		"name":       "My 5-Step Flow",
	})
	if err != nil || wfOut.PendingHITL == nil || wfOut.PendingHITL.Kind != "workflow_save" {
		t.Fatalf("expected pending workflow_save HITL, got err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, wfOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(workflow_save): %v", err)
	}
	if len(wfManagePort.cloned) != 1 {
		t.Fatalf("expected CloneTemplate called once, got %+v", wfManagePort.cloned)
	}

	// 7. custom_node_manage: delete rejects official.*, reset_official rejects custom.*, HITL executes both cleanly!
	if _, err := mustExecTool(t, mgr, sess.ID, "custom_node_manage", map[string]any{
		"action": "delete",
		"id":     "official.host.facts",
	}); err == nil {
		t.Fatalf("expected deleting official.* custom node to be rejected")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "custom_node_manage", map[string]any{
		"action": "reset_official",
		"id":     "custom.my_script",
	}); err == nil {
		t.Fatalf("expected reset_official on custom.* node to be rejected")
	}
	cnOut, err := mustExecTool(t, mgr, sess.ID, "custom_node_manage", map[string]any{
		"action": "reset_official",
		"id":     "official.protocol.singbox",
	})
	if err != nil || cnOut.PendingHITL == nil || cnOut.PendingHITL.Kind != "custom_node_manage" {
		t.Fatalf("expected pending custom_node_manage HITL, got err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, cnOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(custom_node_manage): %v", err)
	}
	if len(wfManagePort.resetOfficial) != 1 || wfManagePort.resetOfficial[0] != "official.protocol.singbox" {
		t.Fatalf("expected ResetOfficialCustomNode called, got %+v", wfManagePort.resetOfficial)
	}

	// 8. System prompt includes Wave 21 tool routing guidelines!
	msgs := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgs) == 0 || !strings.Contains(msgs[0].Content, "sub_overview_read") || !strings.Contains(msgs[0].Content, "probe_telemetry_read") || !strings.Contains(msgs[0].Content, "vps_direct_nic_probe") {
		t.Fatalf("expected system prompt to include Wave 21 routing guidance")
	}
}

func TestWave21RemainingHITLActionsAndRejectCleanup(t *testing.T) {
	mgr, st, v, cfg, subPort, probePort, _, wfManagePort, _, _ := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave21 Full Coverage"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Rejecting sub_node_manage(import_uri) MUST delete the temporary Vault stash!
	impOut, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":      "import_uri",
		"rawText":     "anytls://secret-pass-999@198.51.100.10:10443#SG-AnyTLS",
		"defaultTier": "download",
	})
	if err != nil || impOut.PendingHITL == nil {
		t.Fatalf("import_uri HITL failed: err=%v", err)
	}
	hitlRec, _ := st.GetHITLRequest(ctx, impOut.PendingHITL.ApprovalID)
	var impPayload map[string]any
	_ = json.Unmarshal([]byte(hitlRec.PayloadJSON), &impPayload)
	stashRef := stringArg(impPayload, "rawTextVaultRef")
	if stashRef == "" {
		t.Fatalf("expected rawTextVaultRef in HITL payload")
	}
	if _, err := mgr.RejectHITL(ctx, impOut.PendingHITL.ApprovalID, "user cancelled"); err != nil {
		t.Fatalf("RejectHITL(import_uri): %v", err)
	}
	if _, _, rerr := v.Resolve(ctx, stashRef); rerr == nil {
		t.Fatalf("expected temporary rawTextVaultRef %q deleted on rejection", stashRef)
	}

	// 2. sub_source_manage(sync, delete), sub_node_manage(set_primary, set_enabled)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"sub_source_manage", map[string]any{"action": "sync", "sourceId": "src-1"}},
		{"sub_source_manage", map[string]any{"action": "delete", "sourceId": "src-1"}},
		{"sub_node_manage", map[string]any{"action": "set_primary", "hostId": "jp-01", "nodeId": "n-self-1"}},
		{"sub_node_manage", map[string]any{"action": "set_enabled", "nodeId": "n-self-1", "enabled": false}},
		{"sub_profile_publish", map[string]any{"action": "init_host", "hostId": "jp-01", "remoteDir": "/var/www/sub", "publicBaseUrl": "https://sub.example.com", "confirmed": true}},
		{"sub_profile_publish", map[string]any{"action": "rotate_token", "profileId": "sp_mobile_main"}},
		{"sub_profile_publish", map[string]any{"action": "revoke", "profileId": "sp_mobile_main"}},
		{"sub_profile_publish", map[string]any{"action": "export_local", "profileId": "sp_mobile_main", "destPath": "mobile-main.json"}},
		{"probe_hub_manage", map[string]any{"action": "deploy_host", "fallbackHostId": "jp-01", "fallbackPort": 19080}},
		{"probe_hub_manage", map[string]any{"action": "deploy_probes", "hostIds": []string{"jp-01", "sg-02"}}},
		{"probe_hub_manage", map[string]any{"action": "rotate_tokens", "confirm": true}},
		{"probe_hub_manage", map[string]any{"action": "reconnect"}},
		{"workflow_save", map[string]any{"action": "save", "definition": map[string]any{"name": "Valid Flow", "nodes": []any{map[string]any{"id": "n1", "type": "trigger.form"}}}}},
		{"workflow_save", map[string]any{"action": "set_cron", "workflowId": "wf-1", "cronExpr": "0 * * * *", "cronEnabled": true}},
		{"custom_node_manage", map[string]any{"action": "delete", "id": "custom.user_script"}},
	} {
		out, err := mustExecTool(t, mgr, sess.ID, tc.tool, tc.args)
		if err != nil || out.PendingHITL == nil {
			t.Fatalf("%s(%+v) expected pending HITL, got err=%v", tc.tool, tc.args, err)
		}
		stDone, err := mgr.ApproveHITL(ctx, out.PendingHITL.ApprovalID, "", "", "")
		if err != nil || stDone.Status != "completed" {
			t.Fatalf("ApproveHITL %s(%+v) failed: err=%v status=%q", tc.tool, tc.args, err, stDone.Status)
		}
	}

	if len(subPort.syncedSources) != 1 || len(subPort.deletedSources) != 1 ||
		len(subPort.primaryUpdates) != 1 || len(subPort.initHostCalls) != 1 ||
		len(subPort.rotatedProfiles) != 1 || len(subPort.revokedProfiles) != 1 ||
		len(subPort.exportedProfiles) != 1 {
		t.Fatalf("unexpected subscription port call counts: synced=%d del=%d primary=%d init=%d rot=%d rev=%d exp=%d",
			len(subPort.syncedSources), len(subPort.deletedSources), len(subPort.primaryUpdates),
			len(subPort.initHostCalls), len(subPort.rotatedProfiles), len(subPort.revokedProfiles), len(subPort.exportedProfiles))
	}
	if len(probePort.deployedHosts) != 1 || len(probePort.deployedProbes) != 1 ||
		probePort.rotatedCount != 1 || probePort.reconnectedCount != 1 {
		t.Fatalf("unexpected probe hub port call counts: hosts=%d probes=%d rot=%d reconn=%d",
			len(probePort.deployedHosts), len(probePort.deployedProbes), probePort.rotatedCount, probePort.reconnectedCount)
	}
	if len(wfManagePort.saved) != 1 || len(wfManagePort.cronCalls) != 1 || len(wfManagePort.deletedNodes) != 1 {
		t.Fatalf("unexpected workflow manage port counts: saved=%d cron=%d delCN=%d",
			len(wfManagePort.saved), len(wfManagePort.cronCalls), len(wfManagePort.deletedNodes))
	}

	// Path traversal in export_local and bad cron expression MUST be rejected!
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action": "export_local", "profileId": "sp_mobile_main", "destPath": "../../etc/passwd",
	}); err == nil {
		t.Fatalf("expected path traversal in export_local to be rejected")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
		"action": "set_cron", "workflowId": "wf-1", "cronExpr": "not-a-cron", "cronEnabled": true,
	}); err == nil {
		t.Fatalf("expected invalid cron expression to be rejected")
	}
}

func TestWave21_SecurityAndPayloadHardeningRegressions(t *testing.T) {
	mgr, st, v, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave21 Hardening"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. probe_hub_manage(deploy_cloudflare) MUST emit exact probe.DeployCloudflareHubRequest JSON keys!
	cfMeta, err := v.Store(ctx, vault.ScopeProbe, "CF Token", vault.KindAPIKey, vault.SecretPayload{Secret: "cf-tok-999"})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	cfOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":           "deploy_cloudflare",
		"cfAccountId":      "acct-xyz",
		"cfTokenSecretRef": cfMeta.Ref,
		"cfWorkerName":     "my-probe",
		"cfCustomDomain":   "probe.example.com",
	})
	if err != nil || cfOut.PendingHITL == nil {
		t.Fatalf("probe_hub_manage(deploy_cloudflare): err=%v", err)
	}
	cfRec, _ := st.GetHITLRequest(ctx, cfOut.PendingHITL.ApprovalID)
	var cfPayload map[string]any
	_ = json.Unmarshal([]byte(cfRec.PayloadJSON), &cfPayload)
	cfReq, _ := cfPayload["request"].(map[string]any)
	if cfReq["accountId"] != "acct-xyz" || cfReq["tokenSecretRef"] != cfMeta.Ref || cfReq["workerName"] != "my-probe" || cfReq["customDomain"] != "probe.example.com" {
		t.Fatalf("deploy_cloudflare request keys mismatch DeployCloudflareHubRequest: %+v", cfReq)
	}

	// 2. probe_hub_manage(deploy_host) MUST emit exact "port" key matching probe.DeployHostHubRequest!
	dhOut, err := mustExecTool(t, mgr, sess.ID, "probe_hub_manage", map[string]any{
		"action":                "deploy_host",
		"fallbackHostId":        "jp-01",
		"fallbackPublicBaseUrl": "https://probe.example.com",
		"fallbackPort":          19443,
	})
	if err != nil || dhOut.PendingHITL == nil {
		t.Fatalf("probe_hub_manage(deploy_host): err=%v", err)
	}
	dhRec, _ := st.GetHITLRequest(ctx, dhOut.PendingHITL.ApprovalID)
	var dhPayload map[string]any
	_ = json.Unmarshal([]byte(dhRec.PayloadJSON), &dhPayload)
	dhReq, _ := dhPayload["request"].(map[string]any)
	if int(dhReq["port"].(float64)) != 19443 || dhReq["hostId"] != "jp-01" || dhReq["confirmCaddyInit"] != true {
		t.Fatalf("deploy_host request keys mismatch DeployHostHubRequest: %+v", dhReq)
	}

	// 3. sshRouteConfig rejects plaintext password/secret fields!
	if _, err := mustExecTool(t, mgr, sess.ID, "vps_create_host", map[string]any{
		"name":         "BadProxyHost",
		"host":         "203.0.113.55",
		"port":         22,
		"username":     "root",
		"secret":       "ssh-pass",
		"sshRouteMode": "proxy",
		"sshRouteConfig": map[string]any{
			"proxyUrl":      "socks5://127.0.0.1:1080",
			"proxyPassword": "plaintext-leak-password",
		},
	}); err == nil || !strings.Contains(err.Error(), "PLAINTEXT_SECRET_FORBIDDEN") {
		t.Fatalf("expected sshRouteConfig plaintext proxyPassword rejected, got %v", err)
	}

	// 4. Jump chain > 3 hops rejected at Agent tool validation time (matching HostService.UpdateHost)!
	for _, h := range []store.HostRecord{
		{ID: "hop-1", Name: "Hop1", Host: "203.0.113.101", Port: 22, Username: "root", SSHRouteMode: "system"},
		{ID: "hop-2", Name: "Hop2", Host: "203.0.113.102", Port: 22, Username: "root", SSHRouteMode: "jump", SSHJumpHostID: "hop-1"},
		{ID: "hop-3", Name: "Hop3", Host: "203.0.113.103", Port: 22, Username: "root", SSHRouteMode: "jump", SSHJumpHostID: "hop-2"},
		{ID: "hop-4", Name: "Hop4", Host: "203.0.113.104", Port: 22, Username: "root", SSHRouteMode: "jump", SSHJumpHostID: "hop-3"},
	} {
		if err := st.UpsertHost(ctx, h); err != nil {
			t.Fatalf("UpsertHost(%s): %v", h.ID, err)
		}
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "vps_create_host", map[string]any{
		"name":          "Hop5TooDeep",
		"host":          "203.0.113.105",
		"port":          22,
		"username":      "root",
		"secret":        "ssh-pass",
		"sshRouteMode":  "jump",
		"sshJumpHostId": "hop-4",
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "max 3 jump hops") {
		t.Fatalf("expected 4-hop jump chain rejected, got %v", err)
	}

	// 5. sub_node_manage(save) rejects plaintext password/uuid and cross-scope secretRef!
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action": "save",
		"node": map[string]any{
			"name":     "SneakyNode",
			"password": "plaintext-node-password",
		},
	}); err == nil || !strings.Contains(err.Error(), "PLAINTEXT_SECRET_FORBIDDEN") {
		t.Fatalf("expected sub_node_manage(save) to reject plaintext password, got %v", err)
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action": "save",
		"node": map[string]any{
			"name":      "BadScopeNode",
			"secretRef": "vault://ssh/stolen-key",
		},
	}); err == nil || !strings.Contains(err.Error(), "vault://node/") {
		t.Fatalf("expected sub_node_manage(save) to reject non-vault://node/ secretRef, got %v", err)
	}
}

func TestWave21ResidentialConnectorImportDetourAndRejectCleanup(t *testing.T) {
	mgr, st, v, cfg, subPort, _, _, _, _, _ := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave21 Webshare Residential"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	wsUser := "ws_user_leakcheck_156"
	wsPass := "ws_pass_leakcheck_998877"

	// 1. Plaintext residential direct-dial guard: explicit detour="none" MUST be rejected!
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action": "upsert_nodes",
		"nodes": []any{
			map[string]any{
				"name":         "BadDirectHTTP",
				"protocol":     "http",
				"server":       "198.51.100.90",
				"port":         8080,
				"username":     wsUser,
				"password":     wsPass,
				"detourNodeId": "none",
			},
		},
	}); err == nil || !strings.Contains(err.Error(), "EXIT_RELAY_GUARD") {
		t.Fatalf("expected EXIT_RELAY_GUARD when importing http residential node with detour=none, got %v", err)
	}

	if _, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":       "import_uri",
		"rawText":      "http://" + wsUser + ":" + wsPass + "@198.51.100.90:8080#BadDirectURI",
		"detourNodeId": "direct",
	}); err == nil || !strings.Contains(err.Error(), "EXIT_RELAY_GUARD") {
		t.Fatalf("expected EXIT_RELAY_GUARD on http:// import_uri with detour=direct, got %v", err)
	}

	// 2. Structured upsert_nodes HITL proposal: zero credential leak, auto __relay_group__ detour, and cleanup on HITL reject!
	rejectProposal, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":        "upsert_nodes",
		"confirmStrict": true,
		"nodes": []any{
			map[string]any{
				"name":             "美家·156",
				"protocol":         "http",
				"server":           "198.51.100.156",
				"port":             8080,
				"username":         wsUser,
				"password":         wsPass,
				"tier":             "strict",
				"region":           "US",
				"ipQualitySummary": "Comcast Static · Fraud 1",
			},
			map[string]any{
				"name":             "美家·145",
				"protocol":         "socks5",
				"server":           "198.51.100.145",
				"port":             1080,
				"username":         "ws_user_leakcheck_145",
				"password":         "ws_pass_leakcheck_665544",
				"tier":             "quality",
				"ipQualitySummary": "AT&T Static · Fraud 0",
			},
		},
	})
	if err != nil || rejectProposal.PendingHITL == nil {
		t.Fatalf("expected pending HITL for upsert_nodes, got err=%v", err)
	}
	propResultBytes, _ := json.Marshal(rejectProposal.Result)
	if strings.Contains(string(propResultBytes), wsUser) || strings.Contains(string(propResultBytes), wsPass) ||
		strings.Contains(rejectProposal.PendingHITL.Summary, wsUser) || strings.Contains(rejectProposal.PendingHITL.Summary, wsPass) ||
		strings.Contains(rejectProposal.PendingHITL.Command, wsPass) {
		t.Fatalf("upsert_nodes leaked residential credentials in tool result or HITL summary/cmd: res=%s sum=%q", string(propResultBytes), rejectProposal.PendingHITL.Summary)
	}

	hitlRec, err := st.GetHITLRequest(ctx, rejectProposal.PendingHITL.ApprovalID)
	if err != nil {
		t.Fatalf("GetHITLRequest: %v", err)
	}
	if strings.Contains(hitlRec.PayloadJSON, wsUser) || strings.Contains(hitlRec.PayloadJSON, wsPass) ||
		strings.Contains(hitlRec.PayloadJSON, "ws_pass_leakcheck_665544") {
		t.Fatalf("plaintext residential credentials leaked into SQLite HITL payload_json: %s", hitlRec.PayloadJSON)
	}
	var parsedPayload map[string]any
	_ = json.Unmarshal([]byte(hitlRec.PayloadJSON), &parsedPayload)
	stashRefs := stringSliceArg(parsedPayload, "stashVaultRefs")
	if len(stashRefs) != 2 {
		t.Fatalf("expected 2 stashVaultRefs in upsert_nodes payload, got %+v", stashRefs)
	}
	prepNodes := extractMapSlice(parsedPayload, "nodes")
	if len(prepNodes) != 2 || prepNodes[0]["detourNodeId"] != "__relay_group__" || prepNodes[1]["detourNodeId"] != "__relay_group__" || prepNodes[1]["protocol"] != "socks" {
		t.Fatalf("expected automatic __relay_group__ detour & socks5->socks normalization, got %+v", prepNodes)
	}
	// Rejecting HITL MUST delete all stashed vault://node/* secrets!
	if _, err := mgr.RejectHITL(ctx, rejectProposal.PendingHITL.ApprovalID, "cancelled"); err != nil {
		t.Fatalf("RejectHITL(upsert_nodes): %v", err)
	}
	for _, ref := range stashRefs {
		if _, _, rerr := v.Resolve(ctx, ref); rerr == nil {
			t.Fatalf("expected stashed vault://node/* ref %q deleted on HITL reject", ref)
		}
	}

	// 3. Approved Webshare batch import + http:// URI import + set_detour + set_enabled(status)!
	approveProposal, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":        "upsert_nodes",
		"confirmStrict": true,
		"nodes": []any{
			map[string]any{
				"id":               "n-ws-156",
				"name":             "美家·156",
				"protocol":         "http",
				"server":           "198.51.100.156",
				"port":             8080,
				"username":         wsUser,
				"password":         wsPass,
				"tier":             "strict",
				"ipQualitySummary": "Comcast Static · Fraud 1",
			},
		},
	})
	if err != nil || approveProposal.PendingHITL == nil {
		t.Fatalf("upsert_nodes #2 failed: err=%v", err)
	}
	stDone, err := mgr.ApproveHITL(ctx, approveProposal.PendingHITL.ApprovalID, "", "", "")
	if err != nil || stDone.Status != "completed" {
		t.Fatalf("ApproveHITL(upsert_nodes): err=%v status=%q", err, stDone.Status)
	}
	approvedRec, _ := st.GetHITLRequest(ctx, approveProposal.PendingHITL.ApprovalID)
	if strings.Contains(approvedRec.ResultJSON, wsUser) || strings.Contains(approvedRec.ResultJSON, wsPass) {
		t.Fatalf("ApproveHITL result leaked credentials: %s", approvedRec.ResultJSON)
	}
	if len(subPort.savedNodes) != 1 || subPort.savedNodes[0]["detourNodeId"] != "__relay_group__" || subPort.savedNodes[0]["ipQualitySummary"] != "Comcast Static · Fraud 1" {
		t.Fatalf("unexpected saved node from upsert_nodes: %+v", subPort.savedNodes)
	}
	savedSecRef := stringArg(subPort.savedNodes[0], "secretRef")
	if sp, _, rerr := v.Resolve(ctx, savedSecRef); rerr != nil || !strings.Contains(sp.Secret, wsPass) {
		t.Fatalf("expected persisted node secretRef %q to remain resolvable after approval: err=%v", savedSecRef, rerr)
	}

	// Webshare-style http:// URI import -> zero leak + __relay_group__ + stash deleted on approve
	httpURI := "http://ws_uri_u77:ws_uri_p8899@198.51.100.200:8080#US-Webshare-URI"
	uriOut, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":           "import_uri",
		"rawText":          httpURI,
		"defaultTier":      "quality",
		"ipQualitySummary": "Verizon Static · Fraud 2",
	})
	if err != nil || uriOut.PendingHITL == nil {
		t.Fatalf("import_uri(http://) failed: err=%v", err)
	}
	uriRec, _ := st.GetHITLRequest(ctx, uriOut.PendingHITL.ApprovalID)
	if strings.Contains(uriRec.PayloadJSON, "ws_uri_p8899") || strings.Contains(uriRec.Summary, "ws_uri_p8899") {
		t.Fatalf("http:// URI credentials leaked into HITL record: %s", uriRec.PayloadJSON)
	}
	if _, err := mgr.ApproveHITL(ctx, uriOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(import_uri http://): %v", err)
	}

	// Seed residential HTTP node in overview to test set_detour guard & set_enabled(status)
	subPort.mu.Lock()
	subPort.overview = map[string]any{
		"nodes": []map[string]any{
			{"id": "n-ws-156", "name": "美家·156", "protocol": "http", "server": "198.51.100.156", "port": 8080, "detourNodeId": "__relay_group__", "tier": "strict", "status": "active", "secretRef": savedSecRef},
			{"id": "n-jp-iij", "name": "日·IIJ", "protocol": "anytls", "server": "203.0.113.10", "port": 443, "tier": "proxy", "status": "active"},
		},
	}
	subPort.mu.Unlock()

	if _, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":       "set_detour",
		"nodeId":       "n-ws-156",
		"detourNodeId": "none",
	}); err == nil || !strings.Contains(err.Error(), "EXIT_RELAY_GUARD") {
		t.Fatalf("expected set_detour(none) blocked on active http node, got %v", err)
	}

	detOut, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action":       "set_detour",
		"nodeId":       "n-ws-156",
		"detourNodeId": "n-jp-iij",
	})
	if err != nil || detOut.PendingHITL == nil {
		t.Fatalf("set_detour(n-jp-iij) failed: err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, detOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(set_detour): %v", err)
	}
	lastSaved := subPort.savedNodes[len(subPort.savedNodes)-1]
	if lastSaved["detourNodeId"] != "n-jp-iij" || lastSaved["secretRef"] != savedSecRef {
		t.Fatalf("expected set_detour to update detourNodeId and preserve secretRef, got %+v", lastSaved)
	}

	enOut, err := mustExecTool(t, mgr, sess.ID, "sub_node_manage", map[string]any{
		"action": "set_enabled",
		"nodeId": "n-jp-iij",
		"status": "disabled",
	})
	if err != nil || enOut.PendingHITL == nil {
		t.Fatalf("set_enabled(status=disabled) failed: err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, enOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(set_enabled): %v", err)
	}
}

func TestWave21RoutingIncrementalPatchAndDiagnostics(t *testing.T) {
	mgr, _, _, cfg, subPort, _, _, _, _, _ := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave21 Routing Patch & Sim"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Seed existing routing profile with pre-existing custom rule so we prove non-destructive patch!
	subPort.mu.Lock()
	subPort.overview = map[string]any{
		"nodes": []map[string]any{
			{"id": "n-sg-hd", "name": "新·HD", "protocol": "vless", "tier": "quality", "status": "active", "password": subPort.secretTokenToTestScrub},
			{"id": "n-jp-iij", "name": "日·IIJ", "protocol": "anytls", "tier": "proxy", "status": "active"},
		},
		"routingProfiles": []map[string]any{
			{
				"id":        "rp_official_tiered",
				"name":      "官方四层分流",
				"finalSlot": "proxy",
				"l0Baseline": map[string]any{
					"blockAAAA":      true,
					"blockHttpsSvcb": true,
					"dnsSplitBySlot": true,
					"mobileMtu":      1400,
				},
				"l1CustomRules": []map[string]any{
					{
						"id":        "r_existing_lan",
						"enabled":   true,
						"matchType": "ip_cidr",
						"values":    []string{"192.168.0.0/16"},
						"slot":      "direct",
						"comment":   "Home LAN",
					},
				},
			},
		},
		"subscriptionProfiles": []map[string]any{
			{"id": "sp_mobile_main", "name": "Mobile Main", "token": subPort.secretTokenToTestScrub},
		},
	}
	subPort.mu.Unlock()

	// 1. Removing built-in policy group MUST be rejected
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_routing_save", map[string]any{
		"action":         "patch",
		"removeGroupIds": []string{"Claude"},
	}); err == nil {
		t.Fatalf("expected removing built-in Claude group to be rejected")
	}

	// 2. Incremental patch: add ToDesk + 10.20.0.0/16 direct, upsert custom 流媒体 -> 新·HD, switch 中转 -> 日·IIJ, toggle sc_remote_desktop, patch DNS baseline!
	patchOut, err := mustExecTool(t, mgr, sess.ID, "sub_routing_save", map[string]any{
		"action": "patch",
		"id":     "rp_official_tiered",
		"upsertGroups": []any{
			map[string]any{
				"id":            "grp_streaming",
				"name":          "流媒体",
				"nameEn":        "Streaming",
				"role":          "custom",
				"defaultNodeId": "新·HD",
			},
		},
		"setGroupDefault": map[string]any{
			"中转": "日·IIJ",
		},
		"addRules": []any{
			map[string]any{
				"matchType": "process_name",
				"values":    []string{"ToDesk.exe"},
				"slot":      "direct",
			},
			map[string]any{
				"matchType": "ip_cidr",
				"values":    []string{"10.20.0.0/16"},
				"slot":      "direct",
			},
			map[string]any{
				"matchType": "domain_suffix",
				"values":    []string{"netflix.com"},
				"slot":      "流媒体",
			},
		},
		"toggleScenarios": map[string]any{
			"sc_remote_desktop": true,
			"sc_ai_split":       true,
		},
		"dnsBaselinePatch": map[string]any{
			"enableFakeIp": true,
			"ecsEvaluate":  true,
			"rejectQuic":   true,
		},
	})
	if err != nil || patchOut.PendingHITL == nil || patchOut.PendingHITL.Kind != "sub_routing_save" {
		t.Fatalf("expected pending HITL for sub_routing_save(patch), got err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, patchOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(sub_routing_save patch): %v", err)
	}
	if len(subPort.savedRoutingProfiles) != 1 {
		t.Fatalf("expected 1 saved routing profile, got %d", len(subPort.savedRoutingProfiles))
	}
	merged := subPort.savedRoutingProfiles[0]
	l1Rules := extractMapSlice(merged, "l1CustomRules")
	if len(l1Rules) != 4 {
		t.Fatalf("expected existing rule preserved + 3 added rules (total 4), got %d: %+v", len(l1Rules), l1Rules)
	}
	if stringArg(l1Rules[0], "id") != "r_existing_lan" {
		t.Fatalf("expected existing r_existing_lan preserved at index 0, got %+v", l1Rules[0])
	}
	if stringArg(l1Rules[3], "slot") != "grp_streaming" {
		t.Fatalf("expected netflix.com rule slot resolved to custom grp_streaming, got %+v", l1Rules[3])
	}

	groups := extractMapSlice(merged, "policyGroups")
	if len(groups) != 6 {
		t.Fatalf("expected 5 official groups + 1 custom 流媒体 group = 6, got %d: %+v", len(groups), groups)
	}
	foundStream, foundRelay := false, false
	for _, g := range groups {
		if stringArg(g, "id") == "grp_streaming" && stringArg(g, "defaultNodeId") == "n-sg-hd" {
			foundStream = true
		}
		if stringArg(g, "id") == "relay" && stringArg(g, "defaultNodeId") == "n-jp-iij" {
			foundRelay = true
		}
	}
	if !foundStream || !foundRelay {
		t.Fatalf("expected node name->id resolution on 流媒体(n-sg-hd) and 中转(n-jp-iij), got %+v", groups)
	}
	l0, _ := merged["l0Baseline"].(map[string]any)
	if !boolArg(l0, "dnsSplitBySlot") || !boolArg(l0, "enableFakeIp") || !boolArg(l0, "ecsEvaluate") || !boolArg(l0, "rejectQuic") {
		t.Fatalf("expected l0Baseline to preserve dnsSplitBySlot and apply DNS patches, got %+v", l0)
	}

	// 3. Rich read-only sub_overview_read with simulateTarget + on-demand test_connectivity (zero secret leak!)
	simOv, err := mustExecTool(t, mgr, sess.ID, "sub_overview_read", map[string]any{
		"simulateTarget":            "ToDesk.exe",
		"simulateQueryType":         "QUIC",
		"testConnectivityProfileId": "sp_mobile_main",
	})
	if err != nil || !simOv.ReadOnly || simOv.PendingHITL != nil {
		t.Fatalf("sub_overview_read(simulateTarget+connectivity) failed: err=%v readOnly=%v", err, simOv.ReadOnly)
	}
	simOvMap, _ := simOv.Result.(map[string]any)
	if simOvMap["routeSimulation"] == nil || simOvMap["connectivity"] == nil {
		t.Fatalf("expected routeSimulation and connectivity in overview result, got %+v", simOvMap)
	}
	simOvBytes, _ := json.Marshal(simOv.Result)
	if strings.Contains(string(simOvBytes), subPort.secretTokenToTestScrub) {
		t.Fatalf("sub_overview_read leaked secret token: %s", string(simOvBytes))
	}
	if len(subPort.routeCalls) != 1 || subPort.routeCalls[0]["queryType"] != "QUIC" || len(subPort.connectivityCalls) != 1 {
		t.Fatalf("unexpected SimulateRoute/TestProfileConnectivity calls: routes=%+v conn=%+v", subPort.routeCalls, subPort.connectivityCalls)
	}
}
