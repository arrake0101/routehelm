package workflow_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
)

func TestWave26_MigrationV13AutoTagsIdempotencyAndMuteGuard(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Seed manual tags on jp-tokyo-01 — MUST NEVER be modified by auto-tags or mute operations!
	rec, err := h.st.GetHost(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	rec.TagsJSON = `["vip","tokyo-prod"]`
	if err := h.st.UpsertHost(ctx, rec); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	// 1. Initial broken DNS -> net_env = dns_warning (DNS异常)
	patch1, rem1 := probe.ExtractHostFactsAutoTags(probe.HostFacts{
		PublicIPv4: "203.0.113.10",
		PublicIPv6: "2001:db8::10",
		DNSWarning: "broken fd91::1 resolver",
	}, "official.host.facts")
	updated1, err := h.st.UpsertHostAutoTags(ctx, "jp-tokyo-01", patch1, rem1)
	if err != nil {
		t.Fatalf("UpsertHostAutoTags dns_warning: %v", err)
	}
	if updated1.TagsJSON != `["vip","tokyo-prod"]` {
		t.Fatalf("manual tags_json mutated by auto-tag upsert: %s", updated1.TagsJSON)
	}
	at1 := store.ParseHostAutoTags(updated1.AutoTagsJSON)
	if at1.Dims[store.AutoTagDimNetEnv].LabelZh != "DNS异常" {
		t.Fatalf("expected DNS异常 on net_env, got %+v", at1.Dims)
	}

	// 2. Fix DNS and re-probe -> net_env idempotently replaced by 公网双栈 (old condition auto-cleared!)
	patch2, rem2 := probe.ExtractHostFactsAutoTags(probe.HostFacts{
		PublicIPv4: "203.0.113.10",
		PublicIPv6: "2001:db8::10",
		DNSServers: []string{"1.1.1.1"},
	}, "official.host.facts")
	updated2, err := h.st.UpsertHostAutoTags(ctx, "jp-tokyo-01", patch2, rem2)
	if err != nil {
		t.Fatalf("UpsertHostAutoTags dual_stack: %v", err)
	}
	at2 := store.ParseHostAutoTags(updated2.AutoTagsJSON)
	if at2.Dims[store.AutoTagDimNetEnv].Value != "dual_stack" || at2.Dims[store.AutoTagDimNetEnv].LabelZh != "公网双栈" {
		t.Fatalf("expected dual_stack/公网双栈 after DNS fixed, got %+v", at2.Dims)
	}

	// 3. Mute net_env -> subsequent re-probes update dims fact but NEVER resurrect muted display!
	mutedRec, err := h.st.SetHostMutedAutoTags(ctx, "jp-tokyo-01", []string{store.AutoTagDimNetEnv, "invalid_dim"})
	if err != nil {
		t.Fatalf("SetHostMutedAutoTags: %v", err)
	}
	if mutedRec.TagsJSON != `["vip","tokyo-prod"]` {
		t.Fatalf("SetHostMutedAutoTags modified manual tags_json: %s", mutedRec.TagsJSON)
	}
	if active := store.ActiveAutoTags(mutedRec.AutoTagsJSON); len(active) != 0 {
		t.Fatalf("expected net_env excluded from ActiveAutoTags while muted, got %+v", active)
	}

	// Re-probe net_env with NAT while muted -> underlying dims updates to nat, muted MUST stay intact!
	patch3, _ := probe.ExtractHostFactsAutoTags(probe.HostFacts{IsNatEgress: true}, "official.host.facts")
	afterReprobe, err := h.st.UpsertHostAutoTags(ctx, "jp-tokyo-01", patch3, nil)
	if err != nil {
		t.Fatalf("UpsertHostAutoTags while muted: %v", err)
	}
	at3 := store.ParseHostAutoTags(afterReprobe.AutoTagsJSON)
	if at3.Dims[store.AutoTagDimNetEnv].Value != "nat" {
		t.Fatalf("expected underlying dims.net_env updated to nat, got %+v", at3.Dims)
	}
	if len(at3.Muted) != 1 || at3.Muted[0] != store.AutoTagDimNetEnv {
		t.Fatalf("re-probe resurrected muted dimension! muted=%+v", at3.Muted)
	}
	if active := store.ActiveAutoTags(afterReprobe.AutoTagsJSON); len(active) != 0 {
		t.Fatalf("muted net_env leaked into ActiveAutoTags after re-probe: %+v", active)
	}

	// 4. Verify v13 auto_tags_json persists across full SQLite reopen!
	_ = h.mgr.Close()
	_ = h.agtMgr.Close()
	_ = h.sshMgr.CloseAll()
	_ = h.st.Close()

	st2, err := store.Open(h.dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	reloaded, err := st2.GetHost(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("GetHost after reopen: %v", err)
	}
	if reloaded.TagsJSON != `["vip","tokyo-prod"]` {
		t.Fatalf("manual tags lost across reopen: %s", reloaded.TagsJSON)
	}
	atReload := store.ParseHostAutoTags(reloaded.AutoTagsJSON)
	if atReload.Dims[store.AutoTagDimNetEnv].Value != "nat" || len(atReload.Muted) != 1 || atReload.Muted[0] != store.AutoTagDimNetEnv {
		t.Fatalf("auto_tags_json lost across reopen: %+v", atReload)
	}
}

func TestWave26_ResolveHostSelectorMergedAutoAndManualTags(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Seed manual tag on jp-tokyo-01 + auto-tags on jp-tokyo-01 (原生IP + 高速) & sg-bgp-02 (待装探针)
	isNative := true
	ipPatch, _ := probe.ExtractIPQualityAutoTags(probe.IPQualityReport{
		IsNative:  &isNative,
		UsageType: "datacenter",
		RiskSources: []probe.IPRiskSource{
			{Provider: "scamalytics", Score: 5, RiskLevel: "low"},
		},
		Unlock: []probe.UnlockStatus{
			{Service: "Netflix", Status: "Unlocked"},
			{Service: "ChatGPT", Status: "Unlocked"},
		},
	}, "official.ip.quality")
	spPatch, _ := probe.ExtractSpeedtestAutoTags(probe.SpeedtestV1Report{
		Results: []probe.SpeedtestProtocolResult{
			{Protocol: "vless", Reachable: true, TTFBMs: 42, ConcurrentMbps: 240.0},
		},
	}, "official.speedtest.nic")
	for k, v := range spPatch {
		ipPatch[k] = v
	}
	if _, err := h.st.UpsertHostAutoTags(ctx, "jp-tokyo-01", ipPatch, nil); err != nil {
		t.Fatalf("UpsertHostAutoTags jp: %v", err)
	}
	if _, err := h.st.UpsertHostAutoTags(ctx, "sg-bgp-02", map[string]store.AutoTagEntry{
		store.AutoTagDimProbe: probe.BuildProbeAutoTag("needs_probe", "official.probe.cfsm"),
	}, nil); err != nil {
		t.Fatalf("UpsertHostAutoTags sg: %v", err)
	}

	// 1. Match by Chinese label ("原生IP"), English label ("native ip"), and canonical value ("fast")
	for _, qTag := range []string{"原生IP", "native ip", "fast", "高速", "全解锁"} {
		res, err := h.mgr.ResolveHostSelector(ctx, workflow.HostSelector{
			Mode: "dynamic",
			Tags: []string{qTag},
		})
		if err != nil || len(res) != 1 || res[0].ID != "jp-tokyo-01" {
			t.Fatalf("ResolveHostSelector tag=%q expected [jp-tokyo-01], got %+v (%v)", qTag, res, err)
		}
	}

	// 2. Match 待装探针 -> sg-bgp-02
	needProbeHosts, err := h.mgr.ResolveHostSelector(ctx, workflow.HostSelector{
		Mode: "dynamic",
		Tags: []string{"待装探针"},
	})
	if err != nil || len(needProbeHosts) != 1 || needProbeHosts[0].ID != "sg-bgp-02" {
		t.Fatalf("ResolveHostSelector 待装探针 expected [sg-bgp-02], got %+v (%v)", needProbeHosts, err)
	}

	// 3. Muting ip_type MUST exclude jp-tokyo-01 from "原生IP" dynamic selector!
	if _, err := h.st.SetHostMutedAutoTags(ctx, "jp-tokyo-01", []string{store.AutoTagDimIPType}); err != nil {
		t.Fatalf("SetHostMutedAutoTags: %v", err)
	}
	afterMute, err := h.mgr.ResolveHostSelector(ctx, workflow.HostSelector{
		Mode: "dynamic",
		Tags: []string{"原生IP"},
	})
	if err != nil || len(afterMute) != 0 {
		t.Fatalf("expected muted ip_type excluded from ResolveHostSelector, got %+v (%v)", afterMute, err)
	}

	// 4. Role tag parity with HostSelectorModal / standaloneResolveHostSelector (sg-bgp-02 has Role="relay")
	byRole, err := h.mgr.ResolveHostSelector(ctx, workflow.HostSelector{
		Mode: "dynamic",
		Tags: []string{"relay"},
	})
	if err != nil || len(byRole) != 1 || byRole[0].ID != "sg-bgp-02" {
		t.Fatalf("expected ResolveHostSelector role='relay' -> [sg-bgp-02], got %+v (%v)", byRole, err)
	}
}

func TestWave26_Template01FiveStepOrderPreFlightAndThreeWayFallback(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// 1. Verify tpl-01-deploy-speedtest exact linear 5-step order (no redundant loop edges!)
	tpl, ok := workflow.FindOfficialTemplate("tpl-01-deploy-speedtest")
	if !ok {
		t.Fatalf("missing tpl-01-deploy-speedtest")
	}
	wantNodeOrder := []string{"trg_form", "step1_facts", "step2_ipq", "step3_singbox", "step4_speed", "step5_cfsm", "art_deliver"}
	if len(tpl.Definition.Nodes) != len(wantNodeOrder) {
		t.Fatalf("expected %d nodes in 5-step tpl-01, got %d: %+v", len(wantNodeOrder), len(tpl.Definition.Nodes), tpl.Definition.Nodes)
	}
	for i, wantID := range wantNodeOrder {
		if tpl.Definition.Nodes[i].ID != wantID {
			t.Fatalf("tpl-01 node[%d] = %q, want %q", i, tpl.Definition.Nodes[i].ID, wantID)
		}
	}

	// 2. Seed public-IP host facts with DNS warning on jp-tokyo-01 & NAT on us-lax-03 for PreFlightChecks
	setHostFacts := func(hostID string, facts probe.HostFacts, netMode, portRange, addr string) {
		rec, err := h.st.GetHost(ctx, hostID)
		if err != nil {
			t.Fatalf("GetHost %s: %v", hostID, err)
		}
		b, _ := json.Marshal(facts)
		rec.FactsJSON = string(b)
		rec.NetworkMode = netMode
		rec.PortRange = portRange
		if addr != "" {
			rec.Host = addr
		}
		if err := h.st.UpsertHost(ctx, rec); err != nil {
			t.Fatalf("UpsertHost %s: %v", hostID, err)
		}
	}
	setHostFacts("jp-tokyo-01", probe.HostFacts{
		OS:             "Debian GNU/Linux 12",
		Arch:           "x86_64",
		ServiceManager: "systemd",
		PublicIPv4:     "203.0.113.21",
		DNSServers:     []string{"fd91::1"},
		DNSWarning:     "unreliable fd91::1 DNS",
		Tools:          map[string]bool{"curl": true, "wget": false},
	}, "public_ip", "", "")
	setHostFacts("us-lax-03", probe.HostFacts{
		OS:             "Alpine Linux 3.20",
		Arch:           "arm64",
		ServiceManager: "openrc",
		IsNatEgress:    true,
		Tools:          map[string]bool{"curl": false, "wget": true},
	}, "nat", "20000-20050", "")

	clone, err := h.mgr.CloneTemplate(ctx, "tpl-01-deploy-speedtest", "Wave26 5-Step Flow", []string{"jp-tokyo-01"})
	if err != nil {
		t.Fatalf("CloneTemplate: %v", err)
	}

	// 3. PreviewStepPlan on step5_cfsm MUST expose server blocked lights + target DNS warn + fallback public host eligibility!
	planJP, err := h.mgr.PreviewStepPlan(ctx, workflow.PreviewStepPlanRequest{
		Workflow:     clone,
		NodeID:       "step5_cfsm",
		SampleHostID: "jp-tokyo-01",
		Locale:       "zh-CN",
	})
	if err != nil {
		t.Fatalf("PreviewStepPlan step5_cfsm: %v", err)
	}
	if !planJP.ProbeHubUnready || !planJP.ProbeFallbackEligible || planJP.ProbeFallbackHostID != "jp-tokyo-01" {
		t.Fatalf("expected jp-tokyo-01 hub-unready & eligible as fallback public hub, got unready=%v eligible=%v hostId=%q", planJP.ProbeHubUnready, planJP.ProbeFallbackEligible, planJP.ProbeFallbackHostID)
	}
	seenServerBlocked := false
	seenTargetDNSWarn := false
	for _, c := range planJP.PreFlightChecks {
		if c.Scope == "server" && c.Status == "blocked" {
			seenServerBlocked = true
		}
		if c.Key == "target_dns" && c.Scope == "target" && c.Status == "warn" {
			seenTargetDNSWarn = true
		}
	}
	if !seenServerBlocked || !seenTargetDNSWarn {
		t.Fatalf("expected server blocked + target_dns warn in PreFlightChecks, got %+v", planJP.PreFlightChecks)
	}

	// NAT host MUST NOT be offered as fallback public hub!
	planNAT, err := h.mgr.PreviewStepPlan(ctx, workflow.PreviewStepPlanRequest{
		Workflow:     clone,
		NodeID:       "step5_cfsm",
		SampleHostID: "us-lax-03",
		Locale:       "zh-CN",
	})
	if err != nil {
		t.Fatalf("PreviewStepPlan NAT: %v", err)
	}
	if planNAT.ProbeFallbackEligible {
		t.Fatalf("expected NAT host us-lax-03 NOT eligible as fallback hub, got %+v", planNAT)
	}

	// Offline public-IP host MUST NOT be offered as fallback public hub!
	if sgRec, gerr := h.st.GetHost(ctx, "sg-bgp-02"); gerr == nil {
		sgRec.Status = "offline"
		sgRec.NetworkMode = "public_ip"
		sgRec.Host = "198.51.100.77"
		if err := h.st.UpsertHost(ctx, sgRec); err != nil {
			t.Fatalf("UpsertHost sg-bgp-02 offline: %v", err)
		}
	}
	planOffline, err := h.mgr.PreviewStepPlan(ctx, workflow.PreviewStepPlanRequest{
		Workflow:     clone,
		NodeID:       "step5_cfsm",
		SampleHostID: "sg-bgp-02",
		Locale:       "zh-CN",
	})
	if err != nil {
		t.Fatalf("PreviewStepPlan offline: %v", err)
	}
	if planOffline.ProbeFallbackEligible || planOffline.ProbeFallbackHostID != "" {
		t.Fatalf("expected offline public host sg-bgp-02 NOT eligible as fallback hub, got eligible=%v hostId=%q", planOffline.ProbeFallbackEligible, planOffline.ProbeFallbackHostID)
	}

	// TrustOverview MUST surface ProbeHubUnready=true + ProbeFallbackEligible=true + PreFlightChecks!
	ov, err := h.mgr.GetTrustOverview(ctx, clone, "zh-CN")
	if err != nil {
		t.Fatalf("GetTrustOverview: %v", err)
	}
	if !ov.ProbeHubUnready || !ov.ProbeFallbackEligible || ov.ProbeFallbackHostID != "jp-tokyo-01" || len(ov.PreFlightChecks) == 0 {
		t.Fatalf("expected ProbeHubUnready=true + ProbeFallbackEligible=true + fallbackHost=jp-tokyo-01 + preFlightChecks in TrustOverview, got %+v", ov)
	}

	// Bind real loopback TCP listeners and configure concrete step3_singbox/step4_speed ports on cloned playbook
	anyLn, _ := net.Listen("tcp", "127.0.0.1:0")
	vlLn, _ := net.Listen("tcp", "127.0.0.1:0")
	t.Cleanup(func() { _ = anyLn.Close(); _ = vlLn.Close() })
	go func() {
		for {
			c, e := anyLn.Accept()
			if e != nil {
				return
			}
			_ = c.Close()
		}
	}()
	go func() {
		for {
			c, e := vlLn.Accept()
			if e != nil {
				return
			}
			_ = c.Close()
		}
	}()
	anyPort := anyLn.Addr().(*net.TCPAddr).Port
	vlPort := vlLn.Addr().(*net.TCPAddr).Port
	for i := range clone.Nodes {
		if clone.Nodes[i].ID == "step3_singbox" || clone.Nodes[i].ID == "step4_speed" {
			if clone.Nodes[i].Config == nil {
				clone.Nodes[i].Config = map[string]any{}
			}
			clone.Nodes[i].Config["anytlsPort"] = anyPort
			clone.Nodes[i].Config["vlessPort"] = vlPort
		}
	}
	clone, err = h.mgr.SaveWorkflow(ctx, clone)
	if err != nil {
		t.Fatalf("SaveWorkflow updated ports: %v", err)
	}
	ov2, err := h.mgr.GetTrustOverview(ctx, clone, "zh-CN")
	if err != nil {
		t.Fatalf("GetTrustOverview after port update: %v", err)
	}
	if _, err := h.mgr.TrustWorkflow(ctx, clone.ID, ov2.CurrentDigest); err != nil {
		t.Fatalf("TrustWorkflow: %v", err)
	}

	var hostUpdatedEvents atomic.Int64
	h.mgr.SetHostUpdatedHook(func(rec store.HostRecord) {
		if rec.ID == "jp-tokyo-01" {
			hostUpdatedEvents.Add(1)
		}
	})

	// 4. Running WITHOUT skipProbeIfUnready MUST BLOCK/FAIL explicitly at step5_cfsm (NO silent fake pass!)
	runBlocked, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: clone.ID,
		HostIDs:    []string{"jp-tokyo-01"},
		Inputs: map[string]any{
			"targetHostId":  "jp-tokyo-01",
			"anytlsPort":    anyPort,
			"vlessPort":     vlPort,
			"realityServer": "www.apple.com",
		},
	})
	if err != nil {
		t.Fatalf("RunWorkflow blocked: %v", err)
	}
	if runBlocked.Status == "passed" {
		t.Fatalf("expected unconfigured Probe Hub WITHOUT skipProbeIfUnready to FAIL/BLOCK step5_cfsm, NOT silently pass! steps=%+v", runBlocked.Steps)
	}
	foundUnreadyStep := false
	for _, st := range runBlocked.Steps {
		if st.NodeID == "step5_cfsm" && st.Output["probeHubUnready"] == true && st.Output["probeStatus"] == "hub_unready" {
			foundUnreadyStep = true
		}
	}
	if !foundUnreadyStep {
		t.Fatalf("expected step5_cfsm output probeHubUnready=true & probeStatus=hub_unready, got steps=%+v", runBlocked.Steps)
	}

	// 5. Running WITH skipProbeIfUnready=true MUST pass cleanly AND tag jp-tokyo-01 with 待装探针!
	runSkipped, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID:         clone.ID,
		HostIDs:            []string{"jp-tokyo-01"},
		SkipProbeIfUnready: true,
		Inputs: map[string]any{
			"targetHostId":  "jp-tokyo-01",
			"anytlsPort":    anyPort,
			"vlessPort":     vlPort,
			"realityServer": "www.apple.com",
		},
	})
	if err != nil || runSkipped.Status != "passed" {
		t.Fatalf("expected RunWorkflow with SkipProbeIfUnready=true to pass, got status=%s err=%v steps=%+v", runSkipped.Status, err, runSkipped.Steps)
	}
	foundSkippedProbe := false
	for _, st := range runSkipped.Steps {
		if st.NodeID == "step5_cfsm" && st.Output["probeStatus"] == "skipped_pending_probe" && st.Output["autoTag"] == "待装探针" {
			foundSkippedProbe = true
		}
	}
	if !foundSkippedProbe {
		t.Fatalf("expected step5_cfsm skipped_pending_probe output, got steps=%+v", runSkipped.Steps)
	}
	hostAfter, _ := h.st.GetHost(ctx, "jp-tokyo-01")
	autoAfter := store.ParseHostAutoTags(hostAfter.AutoTagsJSON)
	if autoAfter.Dims[store.AutoTagDimProbe].Value != "needs_probe" || autoAfter.Dims[store.AutoTagDimProbe].LabelZh != "待装探针" {
		t.Fatalf("expected probe auto-tag 待装探针 persisted on host, got %+v", autoAfter.Dims)
	}
	if autoAfter.Dims[store.AutoTagDimSpeed].Value == "" {
		t.Fatalf("expected step4_speed to persist speed auto-tag on host, got %+v", autoAfter.Dims)
	}
	if hostUpdatedEvents.Load() == 0 {
		t.Fatalf("expected vps:updated host hook fired during 5-step execution")
	}
}

func TestWave26_Step5LiveHubHeartbeatOnlineVsPendingReport(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })

	// Spin up an httptest mock Probe Hub serving /healthz and /v1/snapshot
	var frameMu sync.RWMutex
	var currentFrames []probe.HostTelemetryFrame
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/probe") {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/v1/snapshot":
			frameMu.RLock()
			cp := append([]probe.HostTelemetryFrame(nil), currentFrames...)
			frameMu.RUnlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"frames": cp})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(hubSrv.Close)

	wMeta, err := h.v.Store(ctx, vault.ScopeProbe, "Hub Write Secret", vault.KindProbeWriteSecret, vault.SecretPayload{Secret: "hub-write-master-wave26-secret"})
	if err != nil {
		t.Fatalf("store write secret: %v", err)
	}
	rMeta, err := h.v.Store(ctx, vault.ScopeProbe, "Hub Read Token", vault.KindProbeReadToken, vault.SecretPayload{Secret: "hub-read-token-wave26-secret"})
	if err != nil {
		t.Fatalf("store read token: %v", err)
	}
	if _, _, err := h.cfg.UpdateProbeHubWithRev(config.ProbeHubSettings{
		Mode:                  "host",
		FallbackPublicBaseURL: hubSrv.URL,
		FallbackHostID:        "jp-tokyo-01",
		FallbackPort:          19080,
		WriteSecretRef:        wMeta.Ref,
		ReadSecretRef:         rMeta.Ref,
		MonthlyQuotaWarnPct:   95,
	}); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	hubMgr := probe.NewHubManager(h.cfg, h.st, h.v, h.sshMgr, nil, nil)
	hubMgr.SetTestOverrides(hubSrv.Client(), "")
	t.Cleanup(hubMgr.Close)
	h.mgr.SetProbeHubPort(hubMgr)
	h.mgr.SetProbeHeartbeatTimeoutForTest(400 * time.Millisecond)

	cfsmWF, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version:       2,
		Name:          "CFSM Heartbeat Verification Flow",
		TargetHostIDs: []string{"jp-tokyo-01"},
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "step5_cfsm", Type: workflow.CustomNodeType, CustomNodeID: "official.probe.cfsm", Label: "Install Probe", Target: "host", Config: map[string]any{
				"customNodeId": "official.probe.cfsm",
				"targetHostId": "jp-tokyo-01",
			}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "step5_cfsm"}},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	ov, err := h.mgr.GetTrustOverview(ctx, cfsmWF, "zh-CN")
	if err != nil {
		t.Fatalf("GetTrustOverview: %v", err)
	}
	if ov.ProbeHubUnready {
		t.Fatalf("expected healthy configured hub NOT marked ProbeHubUnready, checks=%+v", ov.PreFlightChecks)
	}
	if _, err := h.mgr.TrustWorkflow(ctx, cfsmWF.ID, ov.CurrentDigest); err != nil {
		t.Fatalf("TrustWorkflow: %v", err)
	}

	// Case A: Hub has ONLY an OLD stale telemetry frame (10 min ago) -> MUST NOT fake online; tags 探针待上报!
	frameMu.Lock()
	currentFrames = []probe.HostTelemetryFrame{
		{
			HostID:     "jp-tokyo-01",
			Online:     true,
			ReportedAt: time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339Nano),
			CPUPct:     5.0,
		},
	}
	frameMu.Unlock()

	runPending, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: cfsmWF.ID,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runPending.Status != "passed" {
		t.Fatalf("RunWorkflow pending heartbeat: status=%s err=%v", runPending.Status, err)
	}
	var pendingStep *workflow.StepLogDTO
	for i := range runPending.Steps {
		if runPending.Steps[i].NodeID == "step5_cfsm" {
			pendingStep = &runPending.Steps[i]
		}
	}
	if pendingStep == nil || pendingStep.Output["probeStatus"] != "pending_report" || pendingStep.Output["heartbeatVerified"] != false {
		t.Fatalf("expected probeStatus=pending_report & heartbeatVerified=false when only stale frame exists, got %+v", pendingStep)
	}
	hostPending, _ := h.st.GetHost(ctx, "jp-tokyo-01")
	if store.ParseHostAutoTags(hostPending.AutoTagsJSON).Dims[store.AutoTagDimProbe].LabelZh != "探针待上报" {
		t.Fatalf("expected host auto-tag 探针待上报, got %s", hostPending.AutoTagsJSON)
	}

	// Case B: Fresh heartbeat arrives right after install starts -> probeStatus=online + cpu/mem + host tag upgraded to 探针在线!
	go func() {
		time.Sleep(120 * time.Millisecond)
		frameMu.Lock()
		currentFrames = []probe.HostTelemetryFrame{
			{
				HostID:     "jp-tokyo-01",
				Online:     true,
				ReportedAt: time.Now().UTC().Format(time.RFC3339Nano),
				CPUPct:     14.5,
				MemUsedMB:  256,
				MemTotalMB: 1024,
			},
		}
		frameMu.Unlock()
	}()

	runOnline, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: cfsmWF.ID,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runOnline.Status != "passed" {
		t.Fatalf("RunWorkflow fresh heartbeat: status=%s err=%v", runOnline.Status, err)
	}
	var onlineStep *workflow.StepLogDTO
	for i := range runOnline.Steps {
		if runOnline.Steps[i].NodeID == "step5_cfsm" {
			onlineStep = &runOnline.Steps[i]
		}
	}
	if onlineStep == nil || onlineStep.Output["probeStatus"] != "online" || onlineStep.Output["heartbeatVerified"] != true {
		t.Fatalf("expected probeStatus=online & heartbeatVerified=true on fresh heartbeat, got %+v", onlineStep)
	}
	if cpu, _ := onlineStep.Output["cpuPct"].(float64); cpu != 14.5 {
		t.Fatalf("expected first-frame cpuPct=14.5, got %v", onlineStep.Output["cpuPct"])
	}
	if mem, _ := onlineStep.Output["memPct"].(float64); mem != 25.0 {
		t.Fatalf("expected first-frame memPct=25.0, got %v", onlineStep.Output["memPct"])
	}
	hostOnline, _ := h.st.GetHost(ctx, "jp-tokyo-01")
	if !strings.Contains(hostOnline.AutoTagsJSON, "探针在线") {
		t.Fatalf("expected host auto-tag upgraded to 探针在线, got %s", hostOnline.AutoTagsJSON)
	}
}
