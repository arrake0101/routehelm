package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/flow"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/updater"
	"routehelm/internal/vault"
)

func newMinimalTestDeps(t *testing.T) *Deps {
	t.Helper()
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
	return deps
}

func TestFlowHostAdapterNormalizesFactsAndIPQuality(t *testing.T) {
	ctx := context.Background()
	deps := newMinimalTestDeps(t)

	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:          "h-norm-1",
		Name:        "Tokyo-NAT",
		Host:        "203.0.113.10",
		Port:        22022,
		Username:    "root",
		NetworkMode: "public_ip",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	adapter := flowHostAdapter{deps: deps}
	if err := adapter.UpdateHostFacts(ctx, "h-norm-1", map[string]any{
		"os":             "Debian GNU/Linux 12",
		"kernel":         "6.1.0-25-amd64",
		"arch":           "amd64",
		"virtualization": "kvm",
		"serviceManager": "systemd",
		"cpuCores":       2,
		"ramUsedMb":      512,
		"ramTotalMb":     2048,
		"diskUsedGb":     4.2,
		"diskTotalGb":    20.0,
		"bbrStatus":      "bbr",
		"dns":            "1.1.1.1,8.8.8.8",
		"networkMode":    "nat",
		"portRange":      "30100-30120",
		"publicIp":       "198.51.100.7",
		"publicIpv4":     "198.51.100.7",
		"publicIpv6":     "2001:db8::7",
		"isNatEgress":    true,
	}); err != nil {
		t.Fatalf("UpdateHostFacts: %v", err)
	}

	rec, err := deps.Store.GetHost(ctx, "h-norm-1")
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	if rec.NetworkMode != "nat" || rec.PortRange != "30100-30120" {
		t.Fatalf("expected HostRecord networkMode=nat portRange=30100-30120, got mode=%q range=%q", rec.NetworkMode, rec.PortRange)
	}

	var storedFacts probe.HostFacts
	if err := json.Unmarshal([]byte(rec.FactsJSON), &storedFacts); err != nil {
		t.Fatalf("unmarshal facts_json: %v", err)
	}
	if storedFacts.Virt != "kvm" || storedFacts.PublicIPv4 != "198.51.100.7" || storedFacts.PublicIPv6 != "2001:db8::7" {
		t.Fatalf("canonical HostFacts mismatch: %+v", storedFacts)
	}
	if len(storedFacts.DNSServers) != 2 || storedFacts.DNSServers[0] != "1.1.1.1" || storedFacts.CollectedAt == "" {
		t.Fatalf("expected normalized dnsServers and collectedAt, got %+v", storedFacts)
	}

	if err := adapter.UpdateHostIPQuality(ctx, "h-norm-1", map[string]any{
		"country":       "JP",
		"org":           "AS2497 Internet Initiative Japan",
		"fraudScore":    12,
		"isResidential": true,
		"isBroadcast":   false,
		"ipTypeTag":     "住宅原生",
		"openai":        true,
		"claude":        true,
		"gemini":        false,
		"netflix":       true,
		"youtube":       true,
		"disney":        false,
	}); err != nil {
		t.Fatalf("UpdateHostIPQuality: %v", err)
	}

	rec, err = deps.Store.GetHost(ctx, "h-norm-1")
	if err != nil {
		t.Fatalf("GetHost after ipQuality: %v", err)
	}
	var snap probe.ProbeSnapshot
	if err := json.Unmarshal([]byte(rec.ProbeJSON), &snap); err != nil {
		t.Fatalf("unmarshal probe_json: %v", err)
	}
	if snap.HostFacts == nil || snap.HostFacts.Virt != "kvm" {
		t.Fatalf("expected probe_json.hostfacts preserved with virt=kvm, got %+v", snap.HostFacts)
	}
	if snap.IPQuality == nil {
		t.Fatalf("expected probe_json.ipQuality populated")
	}
	ipq := snap.IPQuality
	if ipq.Region != "JP" || ipq.ASN != "AS2497" || ipq.UsageType != "residential" || ipq.IPType != "native" {
		t.Fatalf("canonical IPQualityReport metadata mismatch: %+v", ipq)
	}
	if ipq.IsNative == nil || !*ipq.IsNative || !ipq.BlacklistClean || ipq.ProbedAt == "" {
		t.Fatalf("expected isNative=true blacklistClean=true probedAt set, got %+v", ipq)
	}
	if len(ipq.RiskSources) != 1 || ipq.RiskSources[0].Score != 12 || ipq.RiskSources[0].RiskLevel != "low" {
		t.Fatalf("unexpected riskSources: %+v", ipq.RiskSources)
	}
	if len(ipq.Unlock) != 6 {
		t.Fatalf("expected 6 canonical unlock services, got %d: %+v", len(ipq.Unlock), ipq.Unlock)
	}
	unlockBySvc := make(map[string]string, len(ipq.Unlock))
	for _, u := range ipq.Unlock {
		unlockBySvc[u.Service] = u.Status
	}
	if unlockBySvc["ChatGPT"] != "Unlocked" || unlockBySvc["Claude"] != "Unlocked" || unlockBySvc["Gemini"] != "Blocked" ||
		unlockBySvc["Netflix"] != "Unlocked" || unlockBySvc["YouTube"] != "Unlocked" || unlockBySvc["Disney+"] != "Blocked" {
		t.Fatalf("unexpected canonical unlock statuses: %+v", unlockBySvc)
	}
}

func TestFlowHostAdapterAutoTagsCanonicalValuesAndTones(t *testing.T) {
	ctx := context.Background()
	deps := newMinimalTestDeps(t)

	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:       "h-tag-1",
		Name:     "Tag-Host",
		Host:     "203.0.113.20",
		Port:     22,
		Username: "root",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	adapter := flowHostAdapter{deps: deps}
	if err := adapter.UpsertHostAutoTags(ctx, "h-tag-1", map[string]string{
		"net_env": "NAT主机",
		"ip_type": "住宅原生",
		"ip_risk": "中风险",
		"unlock":  "AI+流媒体解锁",
		"speed":   "低速",
		"probe":   "探针在线",
	}); err != nil {
		t.Fatalf("UpsertHostAutoTags: %v", err)
	}

	got, err := deps.Store.GetHostAutoTags(ctx, "h-tag-1")
	if err != nil {
		t.Fatalf("GetHostAutoTags: %v", err)
	}
	want := map[string]struct {
		value string
		tone  string
	}{
		store.AutoTagDimNetEnv: {value: "nat", tone: "warn"},
		store.AutoTagDimIPType: {value: "residential", tone: "success"},
		store.AutoTagDimIPRisk: {value: "medium", tone: "warn"},
		store.AutoTagDimUnlock: {value: "full", tone: "primary"},
		store.AutoTagDimSpeed:  {value: "slow", tone: "warn"},
		store.AutoTagDimProbe:  {value: "online", tone: "success"},
	}
	for dim, w := range want {
		entry, ok := got.Dims[dim]
		if !ok {
			t.Fatalf("missing auto-tag dim %q", dim)
		}
		if entry.Value != w.value || entry.Tone != w.tone {
			t.Fatalf("dim %q: got value=%q tone=%q, want value=%q tone=%q", dim, entry.Value, entry.Tone, w.value, w.tone)
		}
		if entry.LabelZh == "" || entry.LabelEn == "" {
			t.Fatalf("dim %q missing bilingual labels: %+v", dim, entry)
		}
		if strings.Contains(entry.LabelZh+entry.LabelEn, "VPS") || strings.Contains(entry.LabelZh+entry.LabelEn, "物理网卡") {
			t.Fatalf("dim %q contains banned jargon: %+v", dim, entry)
		}
	}

	for _, rawProbe := range []struct {
		input string
		val   string
		tone  string
	}{
		{"探针待上报", "pending_report", "warn"},
		{"待装探针", "needs_probe", "warn"},
		{"探针离线", "offline", "danger"},
	} {
		e := buildAutoTagEntry(store.AutoTagDimProbe, rawProbe.input, "2026-12-05T00:00:00Z")
		if e.Value != rawProbe.val || e.Tone != rawProbe.tone {
			t.Fatalf("probe %q: got value=%q tone=%q, want %q/%q", rawProbe.input, e.Value, e.Tone, rawProbe.val, rawProbe.tone)
		}
	}
}

func TestUpsertFlowNodePerProtocolStalePruningAndIPQualitySummary(t *testing.T) {
	ctx := context.Background()
	deps := newMinimalTestDeps(t)

	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:       "h-node-1",
		Name:     "SG-Edge",
		Host:     "198.51.100.33",
		Port:     22,
		Username: "root",
		Region:   "SG",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	hostAdapter := flowHostAdapter{deps: deps}
	if err := hostAdapter.UpdateHostIPQuality(ctx, "h-node-1", map[string]any{
		"country":    "SG",
		"org":        "AS45102 Example",
		"fraudScore": 18,
		"ipTypeTag":  "原生IP",
		"openai":     true,
	}); err != nil {
		t.Fatalf("UpdateHostIPQuality: %v", err)
	}

	uuidMeta, err := deps.Vault.Store(ctx, vault.ScopeFlow, "vless-uuid", vault.KindFlowSecret, vault.SecretPayload{Secret: "11111111-2222-3333-4444-555555555555"})
	if err != nil {
		t.Fatalf("store uuid: %v", err)
	}
	passMeta, err := deps.Vault.Store(ctx, vault.ScopeFlow, "anytls-pass", vault.KindFlowSecret, vault.SecretPayload{Secret: "plain-tls-pass-99"})
	if err != nil {
		t.Fatalf("store pass: %v", err)
	}

	var evMu sync.Mutex
	var events []string
	deps.AddEmitter(func(event string, _ any) {
		evMu.Lock()
		events = append(events, event)
		evMu.Unlock()
	})

	subAdapter := flowSubscriptionAdapter{deps: deps}
	if _, err := subAdapter.UpsertFlowNode(ctx, "h-node-1", map[string]any{
		"hostName":              "SG-Edge",
		"publicHost":            "198.51.100.33",
		"vlessPublicPort":       443,
		"vlessFlow":             "",
		"vlessFlowExplicit":     true,
		"vlessSni":              "www.apple.com",
		"vlessRealityPublicKey": "VLESS_PBK_ONLY",
		"vlessRealityShortId":   "aa11bb22",
		"vlessUuidRef":          uuidMeta.Ref,
		"anytlsPublicPort":      8443,
		"anytlsSni":             "plain.example.com",
		"anytlsReality":         false,
		"anytlsPassRef":         passMeta.Ref,
		"realityServer":         "www.apple.com",
		"realityPublicKey":      "VLESS_PBK_ONLY",
		"realityShortId":        "aa11bb22",
	}); err != nil {
		t.Fatalf("UpsertFlowNode dual: %v", err)
	}

	nodes, err := deps.Store.ListProxyNodesByHost(ctx, "h-node-1")
	if err != nil || len(nodes) != 2 {
		t.Fatalf("expected 2 self_hosted nodes, got %d err=%v", len(nodes), err)
	}
	var anytlsSecretRef string
	for _, n := range nodes {
		var cfg map[string]any
		if err := json.Unmarshal([]byte(n.ConfigJSON), &cfg); err != nil {
			t.Fatalf("unmarshal node config %s: %v", n.Protocol, err)
		}
		if !strings.Contains(n.IPQualitySummary, "Native SG") || !strings.Contains(n.IPQualitySummary, "Risk 18") {
			t.Fatalf("expected forwarded IPQualitySummary on %s, got %q", n.Protocol, n.IPQualitySummary)
		}
		switch n.Protocol {
		case "vless":
			if _, hasFlow := cfg["flow"]; hasFlow {
				t.Fatalf("non-vision VLESS must not force flow, got %+v", cfg)
			}
			if cfg["pbk"] != "VLESS_PBK_ONLY" || cfg["shortId"] != "aa11bb22" {
				t.Fatalf("unexpected VLESS Reality fields: %+v", cfg)
			}
		case "anytls":
			anytlsSecretRef = n.SecretRef
			if _, hasPBK := cfg["pbk"]; hasPBK {
				t.Fatalf("plain-TLS AnyTLS must not inherit VLESS pbk, got %+v", cfg)
			}
			if _, hasSec := cfg["security"]; hasSec {
				t.Fatalf("plain-TLS AnyTLS must not set security=reality, got %+v", cfg)
			}
			if cfg["sni"] != "plain.example.com" {
				t.Fatalf("expected AnyTLS SNI plain.example.com, got %+v", cfg)
			}
		}
	}

	evMu.Lock()
	events = nil
	evMu.Unlock()

	if _, err := subAdapter.UpsertFlowNode(ctx, "h-node-1", map[string]any{
		"hostName":              "SG-Edge",
		"publicHost":            "198.51.100.33",
		"vlessPublicPort":       443,
		"vlessFlow":             "xtls-rprx-vision",
		"vlessFlowExplicit":     true,
		"vlessSni":              "www.apple.com",
		"vlessRealityPublicKey": "VLESS_PBK_ONLY",
		"vlessRealityShortId":   "aa11bb22",
		"vlessUuidRef":          uuidMeta.Ref,
	}); err != nil {
		t.Fatalf("UpsertFlowNode single-protocol prune: %v", err)
	}

	afterNodes, err := deps.Store.ListProxyNodesByHost(ctx, "h-node-1")
	if err != nil || len(afterNodes) != 1 || afterNodes[0].Protocol != "vless" {
		t.Fatalf("expected stale anytls node pruned leaving only vless, got %+v err=%v", afterNodes, err)
	}
	if anytlsSecretRef != "" {
		if _, _, rerr := deps.Vault.Resolve(ctx, anytlsSecretRef); !errors.Is(rerr, vault.ErrCredentialNotFound) {
			t.Fatalf("expected pruned anytls secret %q deleted from Vault, got err=%v", anytlsSecretRef, rerr)
		}
	}

	evMu.Lock()
	sawVault, sawSub := false, false
	for _, ev := range events {
		if ev == "vault:updated" {
			sawVault = true
		}
		if ev == "subscription:updated" {
			sawSub = true
		}
	}
	evMu.Unlock()
	if !sawVault || !sawSub {
		t.Fatalf("expected vault:updated and subscription:updated events, got %v", events)
	}
}

func TestDeleteHostCascadingCleanupAndFlowTolerance(t *testing.T) {
	ctx := context.Background()
	deps := newMinimalTestDeps(t)

	hostsToAdd := []struct {
		id   string
		host string
	}{
		{"h-del-1", "198.51.100.50"},
		{"h-keep-2", "198.51.100.51"},
	}
	for _, item := range hostsToAdd {
		if _, err := deps.HostSvc.AddHost(AddHostInput{
			ID:        item.id,
			Name:      item.id,
			Host:      item.host,
			Port:      22,
			Username:  "root",
			Secret:    "HostPass#12345",
			SkipProbe: true,
		}); err != nil {
			t.Fatalf("AddHost %s: %v", item.id, err)
		}
	}

	uuidMeta, err := deps.Vault.Store(ctx, vault.ScopeFlow, "del-uuid", vault.KindFlowSecret, vault.SecretPayload{Secret: "22222222-3333-4444-5555-666666666666"})
	if err != nil {
		t.Fatalf("store uuid: %v", err)
	}
	subAdapter := flowSubscriptionAdapter{deps: deps}
	if _, err := subAdapter.UpsertFlowNode(ctx, "h-del-1", map[string]any{
		"hostName":              "h-del-1",
		"publicHost":            "198.51.100.50",
		"vlessPublicPort":       443,
		"vlessUuidRef":          uuidMeta.Ref,
		"vlessRealityPublicKey": "PUBKEY_DEL",
		"vlessRealityShortId":   "1234abcd",
	}); err != nil {
		t.Fatalf("UpsertFlowNode: %v", err)
	}
	nodesBefore, _ := deps.Store.ListProxyNodesByHost(ctx, "h-del-1")
	if len(nodesBefore) != 1 || nodesBefore[0].SecretRef == "" {
		t.Fatalf("expected 1 self_hosted node with secretRef, got %+v", nodesBefore)
	}
	nodeSecretRef := nodesBefore[0].SecretRef

	if err := deps.Store.UpsertHostTelemetryCache(ctx, deps.Vault, store.HostTelemetryCacheRecord{
		HostID:        "h-del-1",
		FrameJSON:     `{"online":true}`,
		SparklineJSON: `[]`,
		Online:        true,
		ReportedAt:    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertHostTelemetryCache: %v", err)
	}

	if _, err := deps.FlowRepo.MaterializeTemplate(flow.TemplateReadOnlyInspect, "inspect-cascade", "", true); err != nil {
		t.Fatalf("MaterializeTemplate: %v", err)
	}
	if _, err := deps.FlowSvc.UpdateBinding(flow.FlowBinding{
		Slug:    "inspect-cascade",
		Mode:    "static",
		HostIDs: []string{"h-del-1", "h-keep-2"},
	}); err != nil {
		t.Fatalf("UpdateBinding: %v", err)
	}
	sched, err := deps.FlowSvc.UpdateSchedule(flow.FlowSchedule{
		Slug:     "inspect-cascade",
		Name:     "nightly",
		CronExpr: "0 3 * * *",
		Enabled:  true,
		Binding: &flow.FlowBinding{
			Mode:    "static",
			HostIDs: []string{"h-del-1", "h-keep-2"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateSchedule: %v", err)
	}

	var evMu sync.Mutex
	var events []string
	deps.AddEmitter(func(event string, _ any) {
		evMu.Lock()
		events = append(events, event)
		evMu.Unlock()
	})

	if err := deps.HostSvc.DeleteHost("h-del-1"); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}

	if remNodes, _ := deps.Store.ListProxyNodesByHost(ctx, "h-del-1"); len(remNodes) != 0 {
		t.Fatalf("expected self_hosted proxy_nodes deleted, got %+v", remNodes)
	}
	if _, _, rerr := deps.Vault.Resolve(ctx, nodeSecretRef); !errors.Is(rerr, vault.ErrCredentialNotFound) {
		t.Fatalf("expected deleted host node secret %q removed from Vault, got err=%v", nodeSecretRef, rerr)
	}
	if _, terr := deps.Store.GetHostTelemetryCache(ctx, "h-del-1"); terr == nil {
		t.Fatalf("expected host_telemetry_cache row deleted for h-del-1")
	}

	binding, err := deps.Store.GetFlowBinding(ctx, "inspect-cascade")
	if err != nil {
		t.Fatalf("GetFlowBinding: %v", err)
	}
	if strings.Contains(binding.HostIDsJSON, "h-del-1") || !strings.Contains(binding.HostIDsJSON, "h-keep-2") {
		t.Fatalf("expected h-del-1 pruned from flow_bindings leaving h-keep-2, got %s", binding.HostIDsJSON)
	}

	gotSched, err := deps.Store.GetFlowSchedule(ctx, sched.ID)
	if err != nil {
		t.Fatalf("GetFlowSchedule: %v", err)
	}
	if strings.Contains(gotSched.BindingJSON, "h-del-1") || !strings.Contains(gotSched.BindingJSON, "h-keep-2") {
		t.Fatalf("expected h-del-1 pruned from flow_schedules leaving h-keep-2, got %s", gotSched.BindingJSON)
	}

	evMu.Lock()
	sawSub, sawVault, sawVPS := false, false, false
	for _, ev := range events {
		if ev == "subscription:updated" {
			sawSub = true
		}
		if ev == "vault:updated" {
			sawVault = true
		}
		if ev == "vps:updated" {
			sawVPS = true
		}
	}
	evMu.Unlock()
	if !sawSub || !sawVault || !sawVPS {
		t.Fatalf("expected subscription:updated, vault:updated, vps:updated after DeleteHost, got %v", events)
	}

	resolved, err := deps.FlowRunner.ResolveTargetHosts(ctx, "inspect-cascade", []string{"h-del-1", "h-keep-2"}, "")
	if err != nil || len(resolved) != 1 || resolved[0].ID != "h-keep-2" {
		t.Fatalf("expected ResolveTargetHosts to tolerate stale deleted host and keep h-keep-2, got %+v err=%v", resolved, err)
	}
	if _, err := deps.FlowRunner.ResolveTargetHosts(ctx, "inspect-cascade", []string{"h-del-1"}, ""); err == nil {
		t.Fatalf("expected error when zero resolvable hosts remain")
	}

	agentPort := flowAgentPortAdapter{deps: deps}
	eval, err := agentPort.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
		Slug:    "inspect-cascade",
		HostIDs: []string{"h-del-1", "h-keep-2"},
	})
	if err != nil || len(eval.ResolvedHostIDs) != 1 || eval.ResolvedHostIDs[0] != "h-keep-2" {
		t.Fatalf("expected EvaluateFlowRun to tolerate stale deleted host alongside valid host, got %+v err=%v", eval, err)
	}
}

func TestCrossModuleErrorCodeMigrationGuardPaletteAndVaultClose(t *testing.T) {
	ctx := context.Background()
	deps := newMinimalTestDeps(t)

	_, status, rpcErr := wrapRes(deps, nil, flow.ErrFlowExists)
	if status != http.StatusConflict || rpcErr == nil || rpcErr.Code != "flow_exists" {
		t.Fatalf("expected flow.ErrFlowExists -> 409 flow_exists, got status=%d err=%+v", status, rpcErr)
	}

	if _, err := deps.Store.UpsertFlowRun(ctx, deps.Vault, store.FlowRunRecord{
		ID:     "flr-wait-choice-guard",
		Slug:   "vps-onboarding",
		Status: flow.RunStatusWaitingChoice,
	}); err != nil {
		t.Fatalf("UpsertFlowRun: %v", err)
	}
	if _, err := deps.Settings.MigrateDataDir(filepath.Join(t.TempDir(), "migrated")); !errors.Is(err, updater.ErrGuardBlocked) {
		t.Fatalf("expected MigrateDataDir blocked by waiting_choice flow run with ErrGuardBlocked, got %v", err)
	}

	for _, loc := range []string{"zh-CN", "en-US"} {
		if _, err := deps.Settings.Patch(config.PatchRequest{
			Caller: "user",
			Ops:    []config.PatchOp{{Path: "ui.locale", Value: loc}},
		}); err != nil {
			t.Fatalf("Patch ui.locale=%s: %v", loc, err)
		}
		items := deps.Shell.SearchCommandPalette("")
		foundAgent := false
		for _, it := range items {
			if it.ID == "nav-agent" && it.Action == "route:agent" {
				foundAgent = true
			}
			combined := it.Title + " " + it.Subtitle
			for _, banned := range []string{"可视化流程中心", "可视化编排画布", "VPS", "物理网卡"} {
				if strings.Contains(combined, banned) {
					t.Fatalf("locale %s palette item %q contains obsolete/banned term %q: %+v", loc, it.ID, banned, it)
				}
			}
		}
		if !foundAgent {
			t.Fatalf("locale %s palette missing nav-agent (route:agent)", loc)
		}
	}

	if _, err := deps.Vault.StoreAirlockSecret("sess-close-1", vault.KindSSHPassword, "CloseSecret#99"); err != nil {
		t.Fatalf("StoreAirlockSecret: %v", err)
	}
	if !deps.Vault.HasAirlockSession("sess-close-1") {
		t.Fatalf("expected airlock session active before Close")
	}
	if err := deps.Close(); err != nil {
		t.Fatalf("Deps.Close: %v", err)
	}
	if deps.Vault.HasAirlockSession("sess-close-1") {
		t.Fatalf("expected Deps.Close() to close Vault and wipe in-memory Airlock sessions")
	}
}
