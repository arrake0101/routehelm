package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"routehelm/internal/store"
)

type mockWave26PlanAndRunPort struct {
	*mockWave25WorkflowPort
	stepPlanCalls     []map[string]any
	workflowPlanCalls []map[string]any
}

func (m *mockWave26PlanAndRunPort) PreviewStepPlan(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.stepPlanCalls = append(m.stepPlanCalls, cloneAgentJSONMap(raw))
	return map[string]any{
		"nodeId":                nonEmptyStr(stringArg(raw, "nodeId"), "step5_cfsm"),
		"targetKind":            "host",
		"actionSummary":         "Install lightweight probe agent",
		"exactContentKind":      "shell_script",
		"exactContent":          "curl -fsSL https://probe.example.com/install.sh | sh",
		"contentLang":           "bash",
		"riskLevel":             "write_confirm",
		"requiresApproval":      true,
		"probeFallbackEligible": true,
		"probeFallbackHostId":   "jp-01",
		"preFlightChecks": []any{
			map[string]any{
				"key":         "probe_hub_config",
				"scope":       "server",
				"status":      "blocked",
				"title":       "Probe Hub not configured",
				"detail":      "No Cloudflare or fallback host hub configured",
				"remediation": "Configure in settings:probeHub or deploy fallback hub",
			},
			map[string]any{
				"key":    "target_arch",
				"scope":  "target",
				"status": "ready",
				"title":  "Target architecture supported",
				"detail": "linux/amd64",
			},
		},
		"writeToken": "MUST_NEVER_LEAK_W26_PLAN_TOKEN",
	}, nil
}

func (m *mockWave26PlanAndRunPort) PreviewWorkflowPlan(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.workflowPlanCalls = append(m.workflowPlanCalls, cloneAgentJSONMap(raw))
	step5, _ := m.PreviewStepPlan(context.Background(), map[string]any{"nodeId": "step5_cfsm"})
	return map[string]any{
		"step1_facts": map[string]any{
			"nodeId":           "step1_facts",
			"targetKind":       "host",
			"actionSummary":    "Collect HostFacts",
			"exactContentKind": "shell_script",
			"exactContent":     "uname -a",
			"riskLevel":        "read_only",
		},
		"step5_cfsm": step5,
	}, nil
}

func seedWave26AutoTagHosts(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	for _, h := range []store.HostRecord{
		{
			ID:       "jp-01",
			Name:     "JP-Tokyo-01",
			Host:     "203.0.113.10",
			Port:     22,
			Username: "root",
			CredRef:  "vault://ssh/jp-01",
			TagsJSON: `["edge","prod"]`,
		},
		{
			ID:       "sg-02",
			Name:     "SG-Edge-02",
			Host:     "198.51.100.20",
			Port:     22,
			Username: "root",
			CredRef:  "vault://ssh/sg-02",
			TagsJSON: `["backup"]`,
		},
	} {
		if err := st.UpsertHost(ctx, h); err != nil {
			t.Fatalf("UpsertHost(%s): %v", h.ID, err)
		}
	}
	if _, err := st.UpsertHostAutoTags(ctx, "jp-01", map[string]store.AutoTagEntry{
		store.AutoTagDimNetEnv: {Value: "dual_stack", LabelZh: "公网双栈", LabelEn: "Dual-Stack", Tone: "primary", Source: "host_facts"},
		store.AutoTagDimIPType: {Value: "native", LabelZh: "原生IP", LabelEn: "Native IP", Tone: "success", Source: "ip_quality"},
		store.AutoTagDimSpeed:  {Value: "fast", LabelZh: "高速", LabelEn: "Fast", Tone: "success", Source: "speedtest"},
		store.AutoTagDimProbe:  {Value: "pending_install", LabelZh: "待装探针", LabelEn: "Needs Probe", Tone: "warn", Source: "workflow_cfsm"},
	}, nil); err != nil {
		t.Fatalf("UpsertHostAutoTags(jp-01): %v", err)
	}
	if _, err := st.UpsertHostAutoTags(ctx, "sg-02", map[string]store.AutoTagEntry{
		store.AutoTagDimProbe: {Value: "online", LabelZh: "探针在线", LabelEn: "Probe Online", Tone: "success", Source: "probe_hub"},
	}, nil); err != nil {
		t.Fatalf("UpsertHostAutoTags(sg-02): %v", err)
	}
}

func TestWave26VPSFactsReadAndMutedAutoTagsIsolation(t *testing.T) {
	mgr, st, _, _, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
	seedWave26AutoTagHosts(t, st)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave26 AutoTags Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Single-host vps_facts_read returns manual tags, active autoTags & empty mutedAutoTags.
	singleOut, err := mustExecTool(t, mgr, sess.ID, "vps_facts_read", map[string]any{"hostId": "jp-01"})
	if err != nil || !singleOut.ReadOnly {
		t.Fatalf("vps_facts_read(jp-01): err=%v readOnly=%v", err, singleOut.ReadOnly)
	}
	singleJSON, _ := json.Marshal(singleOut.Result)
	for _, want := range []string{"原生IP", "高速", "待装探针", "公网双栈", `"edge"`, `"prod"`} {
		if !strings.Contains(string(singleJSON), want) {
			t.Fatalf("vps_facts_read(jp-01) missing %q: %s", want, string(singleJSON))
		}
	}

	// 2. All-hosts vps_facts_read also returns autoTags & mutedAutoTags per host.
	allOut, err := mustExecTool(t, mgr, sess.ID, "vps_facts_read", nil)
	if err != nil || !allOut.ReadOnly {
		t.Fatalf("vps_facts_read(all): err=%v", err)
	}
	allJSON, _ := json.Marshal(allOut.Result)
	if !strings.Contains(string(allJSON), "原生IP") || !strings.Contains(string(allJSON), "探针在线") {
		t.Fatalf("vps_facts_read(all) missing autoTags: %s", string(allJSON))
	}

	// 3. @host ContextRef hydration includes autoTags & mutedAutoTags.
	hydrated := mgr.hydrateContextRefsForLLM(ctx, []ContextRef{
		{Type: "host", HostID: "jp-01", Label: "JP-Tokyo-01"},
	})
	if !strings.Contains(hydrated, "原生IP") || !strings.Contains(hydrated, "mutedAutoTags") {
		t.Fatalf("hydrateContextRefsForLLM missing autoTags: %s", hydrated)
	}

	// 4. Invalid mutedAutoTags dimension rejected!
	if _, err := mustExecTool(t, mgr, sess.ID, "vps_update_host", map[string]any{
		"hostId":        "jp-01",
		"mutedAutoTags": []any{"invalid_dim"},
	}); err == nil {
		t.Fatalf("expected invalid mutedAutoTags dim rejected")
	}

	// 5. vps_update_host with ONLY mutedAutoTags updates muted dims & NEVER overwrites manual tags!
	muteOut, err := mustExecTool(t, mgr, sess.ID, "vps_update_host", map[string]any{
		"hostId":        "jp-01",
		"mutedAutoTags": []any{"speed", "probe"},
	})
	if err != nil {
		t.Fatalf("vps_update_host(mutedAutoTags): %v", err)
	}
	muteRes, _ := muteOut.Result.(map[string]any)
	atMap, _ := muteRes["autoTags"].(map[string]any)
	activeLabels := stringSliceArg(atMap, "activeLabels")
	for _, lbl := range activeLabels {
		if lbl == "高速" || lbl == "待装探针" {
			t.Fatalf("muted dims speed/probe must not appear in activeLabels: %v", activeLabels)
		}
	}
	if len(activeLabels) != 2 {
		t.Fatalf("expected 2 remaining active auto tags (公网双栈, 原生IP), got %v", activeLabels)
	}
	// Verify manual tags in SQLite are 100% untouched!
	recAfterMute, err := st.GetHost(ctx, "jp-01")
	if err != nil || recAfterMute.TagsJSON != `["edge","prod"]` {
		t.Fatalf("manual tags_json was mutated by mutedAutoTags update: %q (err=%v)", recAfterMute.TagsJSON, err)
	}
	evMu.Lock()
	sawVPSUpdated := false
	for _, e := range *emitted {
		if e["event"] == "vps:updated" {
			sawVPSUpdated = true
		}
	}
	evMu.Unlock()
	if !sawVPSUpdated {
		t.Fatalf("expected vps:updated event emitted after mutedAutoTags update")
	}

	// 6. Combined metadata update + empty mutedAutoTags=[] restores all 4 auto tags while preserving manual tags!
	restoreOut, err := mustExecTool(t, mgr, sess.ID, "vps_update_host", map[string]any{
		"hostId":        "jp-01",
		"name":          "JP-Tokyo-01-Renamed",
		"mutedAutoTags": []any{},
	})
	if err != nil {
		t.Fatalf("vps_update_host(name + restore mutedAutoTags): %v", err)
	}
	restoreMap, _ := restoreOut.Result.(map[string]any)
	if len(stringSliceArg(restoreMap, "mutedAutoTags")) != 0 {
		t.Fatalf("expected empty mutedAutoTags after restore, got %+v", restoreMap["mutedAutoTags"])
	}
	recAfterRestore, _ := st.GetHost(ctx, "jp-01")
	if recAfterRestore.Name != "JP-Tokyo-01-Renamed" || recAfterRestore.TagsJSON != `["edge","prod"]` {
		t.Fatalf("expected name updated & manual tags preserved, got name=%q tags=%q", recAfterRestore.Name, recAfterRestore.TagsJSON)
	}
}

func TestWave26WorkflowPreviewPlanAndRunPreFlightAndSkipProbe(t *testing.T) {
	mgr, st, _, _, _, _, _, baseWfManage, _, _ := newWave21TestHarness(t)
	seedWave26AutoTagHosts(t, st)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave26 PreFlight & SkipProbe"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	w25Base := &mockWave25WorkflowPort{
		mockWorkflowManagePort: baseWfManage,
		defs: map[string]map[string]any{
			"wf-5step": {
				"id":            "wf-5step",
				"name":          "New Host 5-Step Setup",
				"isOfficial":    false,
				"targetHostIds": []any{"jp-01"},
				"nodes": []any{
					map[string]any{"id": "step1_facts", "type": "custom.node", "customNodeId": "official.host.facts"},
					map[string]any{"id": "step5_cfsm", "type": "custom.node", "customNodeId": "official.probe.cfsm"},
				},
			},
		},
		trustMap: map[string]map[string]any{
			"wf-5step-untrusted": {
				"workflowId":          "wf-5step-untrusted",
				"workflowName":        "New Host 5-Step Setup",
				"currentDigest":       "sha256_w26",
				"isTrusted":           false,
				"requiresTrust":       true,
				"hasMutatingSteps":    true,
				"reason":              "never_trusted",
				"probeHubUnready":     true,
				"probeFallbackHostId": "jp-01",
				"preFlightChecks": []any{
					map[string]any{"key": "probe_hub_config", "scope": "server", "status": "blocked", "title": "Probe Hub not configured"},
				},
			},
			"wf-5step-trusted": {
				"workflowId":          "wf-5step-trusted",
				"workflowName":        "New Host 5-Step Setup",
				"currentDigest":       "sha256_w26",
				"trustedDigest":       "sha256_w26",
				"isTrusted":           true,
				"requiresTrust":       true,
				"hasMutatingSteps":    true,
				"reason":              "trusted",
				"probeHubUnready":     true,
				"probeFallbackHostId": "jp-01",
				"preFlightChecks": []any{
					map[string]any{"key": "probe_hub_config", "scope": "server", "status": "blocked", "title": "Probe Hub not configured"},
				},
			},
		},
	}
	w26Port := &mockWave26PlanAndRunPort{mockWave25WorkflowPort: w25Base}
	mgr.SetWorkflowManagePort(w26Port)
	mgr.SetWorkflowPlanPreviewPort(w26Port)
	mgr.SetWorkflowWave25Port(w26Port)

	// 1. workflow_preview_plan forwards skipProbeIfUnready & surfaces preFlightChecks + probeHubUnready (scrubbed)!
	stepPrev, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
		"workflowId":         "wf-5step",
		"nodeId":             "step5_cfsm",
		"skipProbeIfUnready": true,
	})
	if err != nil || !stepPrev.ReadOnly {
		t.Fatalf("workflow_preview_plan(step5_cfsm): err=%v", err)
	}
	if len(w26Port.stepPlanCalls) != 1 {
		t.Fatalf("expected 1 PreviewStepPlan call, got %d", len(w26Port.stepPlanCalls))
	}
	if inp, _ := w26Port.stepPlanCalls[0]["inputs"].(map[string]any); !boolArg(inp, "skipProbeIfUnready") {
		t.Fatalf("expected skipProbeIfUnready=true forwarded into PreviewStepPlan inputs, got %+v", w26Port.stepPlanCalls[0])
	}
	spMap, _ := stepPrev.Result.(map[string]any)
	if !boolArg(spMap, "probeHubUnready") || stringArg(spMap, "probeFallbackHostId") != "jp-01" || spMap["preFlightChecks"] == nil {
		t.Fatalf("expected preFlightChecks + probeHubUnready + probeFallbackHostId on step preview, got %+v", spMap)
	}
	spJSON, _ := json.Marshal(stepPrev.Result)
	if strings.Contains(string(spJSON), "MUST_NEVER_LEAK_W26_PLAN_TOKEN") {
		t.Fatalf("workflow_preview_plan leaked writeToken: %s", string(spJSON))
	}

	// Whole-workflow preview also aggregates preFlightChecks across steps!
	wfPrev, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
		"workflowId": "wf-5step",
	})
	if err != nil {
		t.Fatalf("workflow_preview_plan(all): %v", err)
	}
	wfPrevMap, _ := wfPrev.Result.(map[string]any)
	if !boolArg(wfPrevMap, "probeHubUnready") || stringArg(wfPrevMap, "probeFallbackHostId") != "jp-01" || wfPrevMap["preFlightChecks"] == nil {
		t.Fatalf("expected aggregated preFlightChecks + probeHubUnready on workflow preview, got %+v", wfPrevMap)
	}

	// 2. workflow_run on untrusted workflow surfaces preFlightChecks & probeHubUnready in waiting_trust response!
	unRun, err := mustExecTool(t, mgr, sess.ID, "workflow_run", map[string]any{
		"workflowId": "wf-5step-untrusted",
	})
	if err != nil {
		t.Fatalf("workflow_run(untrusted): %v", err)
	}
	unMap, _ := unRun.Result.(map[string]any)
	if !boolArg(unMap, "trustRequired") || !boolArg(unMap, "probeHubUnready") || stringArg(unMap, "probeFallbackHostId") != "jp-01" || unMap["preFlightChecks"] == nil {
		t.Fatalf("expected preFlightChecks + probeHubUnready surfaced in waiting_trust response, got %+v", unMap)
	}

	// 3. workflow_run on trusted workflow with skipProbeIfUnready=true forwards it to RunTrustedWorkflow!
	trRun, err := mustExecTool(t, mgr, sess.ID, "workflow_run", map[string]any{
		"workflowId":         "wf-5step-trusted",
		"skipProbeIfUnready": true,
	})
	if err != nil {
		t.Fatalf("workflow_run(trusted + skipProbeIfUnready): %v", err)
	}
	if len(w25Base.runCalls) != 1 {
		t.Fatalf("expected 1 RunTrustedWorkflow call, got %d", len(w25Base.runCalls))
	}
	if runInputs, _ := w25Base.runCalls[0]["inputs"].(map[string]any); !boolArg(runInputs, "skipProbeIfUnready") {
		t.Fatalf("expected skipProbeIfUnready=true forwarded into RunTrustedWorkflow inputs, got %+v", w25Base.runCalls[0])
	}
	trMap, _ := trRun.Result.(map[string]any)
	if !boolArg(trMap, "autoExecuted") || !boolArg(trMap, "skipProbeIfUnready") || trMap["preFlightChecks"] == nil {
		t.Fatalf("expected autoExecuted + skipProbeIfUnready + preFlightChecks on trusted run result, got %+v", trMap)
	}

	// 4. Natural-language dynamic selector workflow using auto-tags ("原生IP", "高速", "待装探针") passes workflow_update!
	updOut, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{
		"workflowId": "wf-5step",
		"hostSelector": map[string]any{
			"mode": "dynamic",
			"tags": []any{"原生IP", "高速", "待装探针"},
		},
	})
	if err != nil {
		t.Fatalf("workflow_update(auto-tag dynamic selector): %v", err)
	}
	if updMap, _ := updOut.Result.(map[string]any); stringArg(updMap, "status") != "updated" {
		t.Fatalf("expected status=updated, got %+v", updMap)
	}

	// 5. System prompt includes Wave 26 autoTags, mutedAutoTags, preFlightChecks, skipProbeIfUnready & dynamic auto-tag examples!
	msgs := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgs) == 0 ||
		!strings.Contains(msgs[0].Content, "autoTags") ||
		!strings.Contains(msgs[0].Content, "mutedAutoTags") ||
		!strings.Contains(msgs[0].Content, "原生IP") ||
		!strings.Contains(msgs[0].Content, "待装探针") ||
		!strings.Contains(msgs[0].Content, "preFlightChecks") ||
		!strings.Contains(msgs[0].Content, "skipProbeIfUnready") {
		t.Fatalf("expected system prompt to include Wave 26 auto-tag & pre-flight guidance")
	}
}
