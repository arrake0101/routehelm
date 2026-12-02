package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"routehelm/internal/config"
)

type mockWave25WorkflowPort struct {
	*mockWorkflowManagePort
	defs          map[string]map[string]any
	trustMap      map[string]map[string]any
	runResults    map[string]map[string]any
	runCalls      []map[string]any
	distillCalls  []map[string]any
}

func (m *mockWave25WorkflowPort) GetWorkflowDefinition(_ context.Context, workflowID string) (map[string]any, error) {
	if def, ok := m.defs[workflowID]; ok {
		return cloneAgentJSONMap(def), nil
	}
	return nil, errors.New("workflow not found")
}

func (m *mockWave25WorkflowPort) SaveWorkflow(ctx context.Context, raw map[string]any) (map[string]any, error) {
	saved, err := m.mockWorkflowManagePort.SaveWorkflow(ctx, raw)
	if err != nil {
		return nil, err
	}
	id := stringArg(raw, "id")
	if id != "" {
		m.defs[id] = cloneAgentJSONMap(raw)
	}
	return saved, nil
}

func (m *mockWave25WorkflowPort) GetTrustOverview(_ context.Context, workflowID string) (map[string]any, error) {
	if ov, ok := m.trustMap[workflowID]; ok {
		return cloneAgentJSONMap(ov), nil
	}
	return nil, errors.New("workflow not found")
}

func (m *mockWave25WorkflowPort) RunTrustedWorkflow(_ context.Context, workflowID string, inputs map[string]any, hostIDs []string, mode, failPolicy string) (map[string]any, error) {
	m.runCalls = append(m.runCalls, map[string]any{
		"workflowId": workflowID,
		"inputs":     inputs,
		"hostIds":    hostIDs,
		"mode":       mode,
		"failPolicy": failPolicy,
	})
	if res, ok := m.runResults[workflowID]; ok {
		return cloneAgentJSONMap(res), nil
	}
	return map[string]any{
		"id":               "run_w25_001",
		"runId":            "run_w25_001",
		"workflowId":       workflowID,
		"workflowName":     "Trusted Nightly Check",
		"status":           "completed",
		"durationMs":       1420,
		"hostCount":        2,
		"passedHosts":      2,
		"failedHosts":      0,
		"failedHostIds":    []string{},
		"stoppedEarlyByAi": false,
		"summary":          "All 2 hosts healthy",
		"token":            "MUST_NEVER_LEAK_W25_RUN_TOKEN",
	}, nil
}

func (m *mockWave25WorkflowPort) DistillWorkflowFromSession(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.distillCalls = append(m.distillCalls, cloneAgentJSONMap(raw))
	return map[string]any{
		"workflowId":         "wf_draft_distill_01",
		"workflowName":       nonEmptyStr(stringArg(raw, "name"), "Distilled Proxy Check"),
		"retainedStepCount":  3,
		"filteredNoiseCount": 2,
		"boundHosts":         []string{"jp-01"},
		"steps": []map[string]any{
			{"id": "s1", "label": "Host Facts", "type": "custom.node"},
			{"id": "s2", "label": "Check sing-box", "type": "ssh.exec"},
			{"id": "s3", "label": "Publish Sub", "type": "custom.node"},
		},
		"secret": "MUST_NEVER_LEAK_DISTILL_SECRET",
	}, nil
}

func TestWave25CapabilitiesPromptAndActiveWorkflowContext(t *testing.T) {
	mgr, _, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave25 Cap Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Exact 13 capabilities; workflowEdit includes workflow_update & workflow_distill_from_chat.
	caps := mgr.ListCapabilities()
	if len(caps) != 13 {
		t.Fatalf("expected 13 capabilities, got %d", len(caps))
	}
	var hasUpdate, hasDistill bool
	for _, c := range caps {
		if c.Key == "workflowEdit" {
			for _, tn := range c.ToolNames {
				if tn == "workflow_update" {
					hasUpdate = true
				}
				if tn == "workflow_distill_from_chat" {
					hasDistill = true
				}
			}
		}
	}
	if !hasUpdate || !hasDistill {
		t.Fatalf("expected workflow_update & workflow_distill_from_chat under workflowEdit")
	}

	// 2. Disable workflowEdit -> hides & blocks both tools.
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowEdit", Value: false})
	for _, td := range mgr.caps.ToolDefinitions(cfg.Get()) {
		if td.Name == "workflow_update" || td.Name == "workflow_distill_from_chat" {
			t.Fatalf("%s must be hidden when workflowEdit=false", td.Name)
		}
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{"workflowId": "wf-1", "name": "X"}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for workflow_update, got %v", err)
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_distill_from_chat", nil); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for workflow_distill_from_chat, got %v", err)
	}

	// 3. Capability-gated system prompt omits disabled workflowEdit guidance and teaches /flow, workflow_update, workflow_distill_from_chat & TrustDigest when enabled;
	// hydrateContextRefsForLLM surfaces (workflowId: <id>) for active workflow ContextRef!
	msgsDisabled := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgsDisabled) == 0 || strings.Contains(msgsDisabled[0].Content, "TrustDigest") {
		t.Fatalf("expected capability-gated system prompt to omit workflowEdit TrustDigest guidance when workflowEdit=false")
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowEdit", Value: true})
	msgs := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgs) == 0 ||
		!strings.Contains(msgs[0].Content, "workflow_update") ||
		!strings.Contains(msgs[0].Content, "workflow_distill_from_chat") ||
		!strings.Contains(msgs[0].Content, "/flow") ||
		!strings.Contains(msgs[0].Content, "TrustDigest") {
		t.Fatalf("expected system prompt to include Wave 25 bidirectional /flow & TrustDigest guidance")
	}
	hydrated := mgr.hydrateContextRefsForLLM(ctx, []ContextRef{
		{Type: "workflow", ID: "wf-daily-01", Label: "Daily Edge Patrol"},
	})
	if !strings.Contains(hydrated, "(workflowId: wf-daily-01)") {
		t.Fatalf("expected hydrateContextRefsForLLM to include workflowId, got %q", hydrated)
	}
}

func TestWave25WorkflowUpdateIncrementalAndTrustInvalidation(t *testing.T) {
	mgr, st, _, _, _, _, _, baseWfManage, _, _ := newWave21TestHarness(t)
	seedWave24TestHosts(t, st)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave25 Update Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	w25Port := &mockWave25WorkflowPort{
		mockWorkflowManagePort: baseWfManage,
		defs: map[string]map[string]any{
			"wf-editable": {
				"id":            "wf-editable",
				"name":          "Old Patrol",
				"isOfficial":    false,
				"trustedDigest": "sha256_previously_trusted_version",
				"trustedAt":     "2026-12-01T00:00:00Z",
				"isTrusted":     true,
				"targetHostIds": []any{"jp-01"},
				"nodes": []any{
					map[string]any{"id": "step-1", "type": "custom.node", "label": "Facts", "customNodeId": "official.host.facts", "config": map[string]any{"timeout": 30}},
					map[string]any{"id": "step-2", "type": "ssh.exec", "label": "Old Cleanup", "config": map[string]any{"script": "rm -f /tmp/old"}},
				},
				"edges": []any{
					map[string]any{"id": "e1", "source": "step-1", "sourceHandle": "out", "target": "step-2"},
				},
			},
			"tpl-official": {
				"id":         "tpl-official",
				"name":       "Official ReadOnly Template",
				"isOfficial": true,
				"nodes":      []any{map[string]any{"id": "n1", "type": "host.facts"}},
			},
		},
	}
	// Auto-detect via WorkflowManagePort without explicit SetWorkflowWave25Port!
	mgr.SetWorkflowManagePort(w25Port)

	// 1. Security / hygiene rejections:
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{"workflowId": "tpl-official", "name": "Hacked"}); err == nil {
		t.Fatalf("expected editing official template to be rejected")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{"workflowId": "wf-editable"}); err == nil {
		t.Fatalf("expected no-op workflow_update to be rejected")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{"workflowId": "wf-editable", "targetHostIds": []any{"ghost-host"}}); err == nil {
		t.Fatalf("expected unknown targetHostIds rejected")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{"workflowId": "wf-editable", "hostSelector": map[string]any{"mode": "static", "hostIds": []any{"ghost-host"}}}); err == nil {
		t.Fatalf("expected unknown hostSelector.hostIds rejected")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{"workflowId": "wf-editable", "cronEnabled": true, "cronExpr": "bad"}); err == nil {
		t.Fatalf("expected invalid cronExpr rejected")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{
		"workflowId": "wf-editable",
		"addSteps": []any{
			map[string]any{
				"id": "s-leak", "type": "custom.node", "label": "Leak",
				"inlineDef": map[string]any{
					"name": "Leak", "riskLevel": "read_only",
					"runner": map[string]any{"kind": "script_remote", "source": map[string]any{"kind": "inline", "inlineScript": "sshpass -p hunter22 ssh root@1.2.3.4"}},
				},
			},
		},
	}); err == nil {
		t.Fatalf("expected plaintext secret in addSteps.inlineDef rejected")
	}

	// 2. Valid incremental update: renames, sets dynamic hostSelector, cron, batchFirstGuard, updates step-1, removes step-2, adds step-3,
	// AND invalidates previous TrustedDigest!
	updOut, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{
		"workflowId":      "wf-editable",
		"name":            "Edge Nightly Patrol v2",
		"hostSelector":    map[string]any{"mode": "dynamic", "tags": []any{"edge"}, "onlineOnly": true},
		"cronExpr":        "0 4 * * *",
		"cronEnabled":     true,
		"batchFirstGuard": true,
		"updateSteps": []any{
			map[string]any{"nodeId": "step-1", "hostId": "sg-02", "configPatch": map[string]any{"timeout": 60}},
		},
		"removeStepIds": []any{"step-2"},
		"addSteps": []any{
			map[string]any{
				"id": "step-3", "type": "custom.node", "label": "IP Quality Check",
				"inlineDef": map[string]any{
					"name": "IP Quality Check", "riskLevel": "read_only",
					"runner": map[string]any{"kind": "script_remote", "source": map[string]any{"kind": "inline", "inlineScript": "curl -sS https://ipinfo.io/json"}},
				},
			},
		},
	})
	if err != nil || updOut.PendingHITL != nil {
		t.Fatalf("expected incremental workflow_update to succeed immediately (invalidating trust), got err=%v hitl=%+v", err, updOut.PendingHITL)
	}
	resMap, _ := updOut.Result.(map[string]any)
	if stringArg(resMap, "status") != "updated" || !boolArg(resMap, "trustInvalidated") || boolArg(resMap, "isTrusted") {
		t.Fatalf("expected trustInvalidated=true & isTrusted=false, got %+v", resMap)
	}
	if intArg(resMap, "stepCount", 0) != 2 {
		t.Fatalf("expected 2 steps after removing step-2 and adding step-3, got %+v", resMap)
	}
	savedDef := w25Port.defs["wf-editable"]
	if stringArg(savedDef, "trustedDigest") != "" || boolArg(savedDef, "isTrusted") {
		t.Fatalf("expected persisted workflow TrustedDigest cleared on update, got %+v", savedDef)
	}
	if !boolArg(savedDef, "batchFirstGuard") || !boolArg(savedDef, "cronEnabled") {
		t.Fatalf("expected batchFirstGuard & cronEnabled persisted, got %+v", savedDef)
	}
}

func TestWave25WorkflowDistillFromChat(t *testing.T) {
	mgr, _, _, _, _, _, _, baseWfManage, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave25 Distill Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	w25Port := &mockWave25WorkflowPort{mockWorkflowManagePort: baseWfManage}
	mgr.SetWorkflowWave25Port(w25Port)

	// Reject plaintext secret in name.
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_distill_from_chat", map[string]any{
		"name": "Deploy sk-1234567890abcdef1234567890",
	}); err == nil {
		t.Fatalf("expected secret in distilled workflow name rejected")
	}

	// Default sessionId = current chat session; returns scrubbed draft review card data!
	out, err := mustExecTool(t, mgr, sess.ID, "workflow_distill_from_chat", map[string]any{
		"name":   "JP Edge Health & Publish",
		"prompt": "Keep only the verified steps",
	})
	if err != nil || out.PendingHITL != nil {
		t.Fatalf("workflow_distill_from_chat failed: err=%v hitl=%+v", err, out.PendingHITL)
	}
	if len(w25Port.distillCalls) != 1 || stringArg(w25Port.distillCalls[0], "sessionId") != sess.ID {
		t.Fatalf("expected DistillWorkflowFromSession called with sessionId=%q, got %+v", sess.ID, w25Port.distillCalls)
	}
	resMap, _ := out.Result.(map[string]any)
	if stringArg(resMap, "status") != "distilled" || !boolArg(resMap, "isDraftFromChat") || boolArg(resMap, "isTrusted") || intArg(resMap, "retainedStepCount", 0) != 3 || intArg(resMap, "filteredNoiseCount", 0) != 2 {
		t.Fatalf("unexpected distill result card shape: %+v", resMap)
	}
	resJSON, _ := json.Marshal(out.Result)
	if strings.Contains(string(resJSON), "MUST_NEVER_LEAK_DISTILL_SECRET") {
		t.Fatalf("workflow_distill_from_chat leaked secret: %s", string(resJSON))
	}
}

func TestWave25TrustAwareWorkflowRun(t *testing.T) {
	mgr, st, _, cfg, _, _, _, baseWfManage, _, _ := newWave21TestHarness(t)
	seedWave24TestHosts(t, st)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave25 Trust Run"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	w25Port := &mockWave25WorkflowPort{
		mockWorkflowManagePort: baseWfManage,
		trustMap: map[string]map[string]any{
			"wf-trusted-write": {
				"workflowId":       "wf-trusted-write",
				"workflowName":     "Trusted Deploy",
				"currentDigest":    "sha256_abc",
				"trustedDigest":    "sha256_abc",
				"isTrusted":        true,
				"requiresTrust":    true, // matches real internal/workflow/trust.go: stays true for mutating workflows even after trusted!
				"hasMutatingSteps": true,
				"reason":           "trusted",
			},
			"wf-readonly-untrusted": {
				"workflowId":       "wf-readonly-untrusted",
				"workflowName":     "ReadOnly Patrol",
				"currentDigest":    "sha256_ro",
				"isTrusted":        false,
				"requiresTrust":    false,
				"hasMutatingSteps": false,
				"hasLocalSteps":    false,
				"reason":           "read_only",
			},
			"wf-untrusted-write": {
				"workflowId":       "wf-untrusted-write",
				"workflowName":     "Modified Deploy",
				"currentDigest":    "sha256_new",
				"trustedDigest":    "sha256_old",
				"isTrusted":        false,
				"requiresTrust":    true,
				"hasMutatingSteps": true,
				"reason":           "modified",
				"token":            "MUST_NEVER_LEAK_OVERVIEW_TOKEN",
			},
			"wf-drifted-race": {
				"workflowId":       "wf-drifted-race",
				"workflowName":     "Drifted Script Flow",
				"isTrusted":        true,
				"requiresTrust":    false,
				"hasMutatingSteps": true,
			},
		},
		runResults: map[string]map[string]any{
			"wf-drifted-race": {
				"status":        "waiting_trust",
				"trustRequired": true,
				"trustOverview": map[string]any{"reason": "script_drifted", "scriptDrifted": true},
			},
		},
	}
	mgr.SetWorkflowWave25Port(w25Port)

	// 1. Trusted write workflow auto-runs with ZERO HITL popup and returns compact run card with runId!
	trOut, err := mustExecTool(t, mgr, sess.ID, "workflow_run", map[string]any{
		"workflowId": "wf-trusted-write",
	})
	if err != nil || trOut.PendingHITL != nil {
		t.Fatalf("expected trusted workflow_run to auto-run without HITL, got err=%v hitl=%+v", err, trOut.PendingHITL)
	}
	trMap, _ := trOut.Result.(map[string]any)
	if !boolArg(trMap, "autoExecuted") || stringArg(trMap, "runId") != "run_w25_001" {
		t.Fatalf("unexpected trusted run card result: %+v", trMap)
	}
	trJSON, _ := json.Marshal(trOut.Result)
	if strings.Contains(string(trJSON), "MUST_NEVER_LEAK_W25_RUN_TOKEN") {
		t.Fatalf("trusted workflow_run leaked token: %s", string(trJSON))
	}
	// Verify omitting hostIds passes nil (preserving workflow's own HostSelector!).
	if len(w25Port.runCalls) != 1 {
		t.Fatalf("expected 1 RunTrustedWorkflow call, got %d", len(w25Port.runCalls))
	}
	if hids, _ := w25Port.runCalls[0]["hostIds"].([]string); len(hids) != 0 {
		t.Fatalf("expected nil/empty explicit hostIds when omitted, got %v", hids)
	}

	// 2. Pure read-only workflow also auto-runs cleanly!
	roOut, err := mustExecTool(t, mgr, sess.ID, "workflow_run", map[string]any{"workflowId": "wf-readonly-untrusted"})
	if err != nil || roOut.PendingHITL != nil || !boolArg(roOut.Result.(map[string]any), "autoExecuted") {
		t.Fatalf("expected read-only workflow_run to auto-run, got err=%v res=%+v", err, roOut.Result)
	}

	// 3. Untrusted write workflow MUST NOT run and MUST return trustRequired=true + scrubbed trustOverview!
	unOut, err := mustExecTool(t, mgr, sess.ID, "workflow_run", map[string]any{"workflowId": "wf-untrusted-write"})
	if err != nil || unOut.PendingHITL != nil {
		t.Fatalf("untrusted workflow_run should return waiting_trust without HITL error, got err=%v", err)
	}
	unMap, _ := unOut.Result.(map[string]any)
	if !boolArg(unMap, "trustRequired") || stringArg(unMap, "status") != "waiting_trust" || stringArg(unMap, "trustReason") != "modified" {
		t.Fatalf("expected trustRequired=true + waiting_trust, got %+v", unMap)
	}
	if len(w25Port.runCalls) != 2 {
		t.Fatalf("RunTrustedWorkflow MUST NOT be called for untrusted write workflow; calls=%d", len(w25Port.runCalls))
	}
	unJSON, _ := json.Marshal(unOut.Result)
	if strings.Contains(string(unJSON), "MUST_NEVER_LEAK_OVERVIEW_TOKEN") {
		t.Fatalf("untrusted trustOverview leaked token: %s", string(unJSON))
	}

	// 4. TOCTOU disk script drift detected at RunTrustedWorkflow time -> surfaces trustRequired=true!
	drOut, err := mustExecTool(t, mgr, sess.ID, "workflow_run", map[string]any{"workflowId": "wf-drifted-race"})
	if err != nil || !boolArg(drOut.Result.(map[string]any), "trustRequired") {
		t.Fatalf("expected TOCTOU drifted run to return trustRequired=true, got err=%v res=%+v", err, drOut.Result)
	}

	// 5. Explicit unknown hostIds rejected; disabling workflowDispatch blocks workflow_run!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_run", map[string]any{
		"workflowId": "wf-trusted-write",
		"hostIds":    []any{"ghost-host-999"},
	}); err == nil {
		t.Fatalf("expected unknown explicit hostIds rejected in workflow_run")
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowDispatch", Value: false})
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_run", map[string]any{"workflowId": "wf-trusted-write"}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled when workflowDispatch=false, got %v", err)
	}
}

func TestWave25ReviewPlaintextSecretInPlainStepAndEdgeBridge(t *testing.T) {
	mgr, st, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	seedWave24TestHosts(t, st)
	w25Port := &mockWave25WorkflowPort{
		mockWorkflowManagePort: &mockWorkflowManagePort{},
		defs: map[string]map[string]any{
			"wf-chain": {
				"id":            "wf-chain",
				"name":          "Linear Chain",
				"isOfficial":    false,
				"targetHostIds": []any{"jp-01"},
				"nodes": []any{
					map[string]any{"id": "trg", "type": "trigger.form", "label": "Start"},
					map[string]any{"id": "s1", "type": "ssh.exec", "label": "S1", "config": map[string]any{"script": "uptime"}},
					map[string]any{"id": "s2", "type": "ssh.exec", "label": "S2", "config": map[string]any{"script": "df -h"}},
					map[string]any{"id": "s3", "type": "ssh.exec", "label": "S3", "config": map[string]any{"script": "free -m"}},
				},
				"edges": []any{
					map[string]any{"id": "e1", "source": "trg", "sourceHandle": "out", "target": "s1"},
					map[string]any{"id": "e2", "source": "s1", "sourceHandle": "out", "target": "s2"},
					map[string]any{"id": "e3", "source": "s2", "sourceHandle": "out", "target": "s3"},
				},
			},
		},
		trustMap:   map[string]map[string]any{},
		runResults: map[string]map[string]any{},
	}
	mgr.SetWorkflowManagePort(w25Port)
	mgr.SetWorkflowWave25Port(w25Port)
	_ = cfg

	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave 25 Update Audit"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Plain ssh.exec (no inlineDef) containing plaintext secret MUST be rejected!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{
		"workflowId": "wf-chain",
		"addSteps": []any{
			map[string]any{
				"id":     "s_leak",
				"type":   "ssh.exec",
				"label":  "Bad Secret",
				"config": map[string]any{"script": "curl -H 'Authorization: Bearer sk-abcdefghijklmnopqrstuvwxyz1234' https://example.com"},
			},
		},
	}); err == nil || !strings.Contains(err.Error(), "PLAINTEXT_SECRET_FORBIDDEN") {
		t.Fatalf("expected PLAINTEXT_SECRET_FORBIDDEN for plain ssh.exec config secret, got %v", err)
	}

	// 2. Removing middle step s2 MUST bridge s1 -> s3 cleanly!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_update", map[string]any{
		"workflowId":    "wf-chain",
		"removeStepIds": []any{"s2"},
	}); err != nil {
		t.Fatalf("workflow_update removeStepIds: %v", err)
	}
	saved := w25Port.defs["wf-chain"]
	rawEdges, _ := saved["edges"].([]any)
	bridged := false
	for _, re := range rawEdges {
		if em, ok := re.(map[string]any); ok && stringArg(em, "source") == "s1" && stringArg(em, "target") == "s3" {
			bridged = true
		}
	}
	if !bridged {
		t.Fatalf("expected removing middle step s2 to bridge edge s1 -> s3, got edges=%+v", rawEdges)
	}
}
