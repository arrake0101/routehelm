package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/store"
)

type mockWave24PlanPreviewPort struct {
	*mockWorkflowManagePort
	stepCalls     []map[string]any
	workflowCalls []map[string]any
}

func (m *mockWave24PlanPreviewPort) PreviewStepPlan(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.stepCalls = append(m.stepCalls, cloneAgentJSONMap(raw))
	nodeID := nonEmptyStr(stringArg(raw, "nodeId"), "step-1")
	return map[string]any{
		"nodeId":           nodeID,
		"targetKind":       "host",
		"resolvedHosts":    []map[string]any{{"id": "sg-02", "name": "SG-Edge-02", "address": "198.51.100.20:22", "sshRouteMode": "system", "inherited": false}},
		"actionSummary":    "Deploy sing-box 1.14 AnyTLS + VLESS Vision on SG-Edge-02",
		"exactContentKind": "shell_script",
		"exactContent":     "#!/usr/bin/env bash\n# sing-box real config preview [VAULT_SECRET]\n",
		"contentLang":      "bash",
		"riskLevel":        "write_confirm",
		"requiresApproval": true,
		"engineMode":       "official_native",
		"privateKey":       "MUST_NEVER_LEAK_PLAN_PRIVATE_KEY",
	}, nil
}

func (m *mockWave24PlanPreviewPort) PreviewWorkflowPlan(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.workflowCalls = append(m.workflowCalls, cloneAgentJSONMap(raw))
	return map[string]any{
		"step-1": map[string]any{
			"nodeId":           "step-1",
			"targetKind":       "host",
			"resolvedHosts":    []map[string]any{{"id": "jp-01", "name": "JP-Tokyo-01", "address": "203.0.113.10:22", "sshRouteMode": "direct_nic", "inherited": true}},
			"actionSummary":    "Collect real HostFacts on JP-Tokyo-01",
			"exactContentKind": "shell_script",
			"exactContent":     "uname -a && nproc",
			"contentLang":      "bash",
			"riskLevel":        "read_only",
			"requiresApproval": false,
			"engineMode":       "official_native",
			"writeToken":       "MUST_NEVER_LEAK_PLAN_WRITE_TOKEN",
		},
		"step-2": map[string]any{
			"nodeId":           "step-2",
			"targetKind":       "host",
			"resolvedHosts":    []map[string]any{{"id": "sg-02", "name": "SG-Edge-02", "address": "198.51.100.20:22", "sshRouteMode": "system", "inherited": false}},
			"actionSummary":    "Install CFSM probe on SG-Edge-02",
			"exactContentKind": "shell_script",
			"exactContent":     "curl -fsSL https://example.com/install.sh | sh",
			"contentLang":      "bash",
			"riskLevel":        "write_confirm",
			"requiresApproval": true,
			"engineMode":       "official_native",
		},
	}, nil
}

func seedWave24TestHosts(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	for _, h := range []store.HostRecord{
		{ID: "jp-01", Name: "JP-Tokyo-01", Host: "203.0.113.10", Port: 22, Username: "root", CredRef: "vault://ssh/jp-01"},
		{ID: "sg-02", Name: "SG-Edge-02", Host: "198.51.100.20", Port: 22, Username: "root", CredRef: "vault://ssh/sg-02"},
	} {
		if err := st.UpsertHost(ctx, h); err != nil {
			t.Fatalf("UpsertHost(%s): %v", h.ID, err)
		}
	}
}

func TestWave24CapabilitiesAndSystemPrompt(t *testing.T) {
	mgr, _, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave24 Cap Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Exact 13 capabilities; workflowEdit includes workflow_preview_plan.
	caps := mgr.ListCapabilities()
	if len(caps) != 13 {
		t.Fatalf("expected 13 capabilities, got %d", len(caps))
	}
	found := false
	for _, c := range caps {
		if c.Key == "workflowEdit" {
			for _, tn := range c.ToolNames {
				if tn == "workflow_preview_plan" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("expected workflow_preview_plan under workflowEdit capability")
	}

	// 2. Disable workflowEdit -> hides & blocks workflow_preview_plan.
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowEdit", Value: false})
	for _, td := range mgr.caps.ToolDefinitions(cfg.Get()) {
		if td.Name == "workflow_preview_plan" {
			t.Fatalf("workflow_preview_plan must be hidden when workflowEdit=false")
		}
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
		"workflowId": "wf-1",
	}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for workflow_preview_plan, got %v", err)
	}

	// 3. System prompt omits disabled workflow_preview_plan guidance and covers Wave 24 host-first bindings when enabled.
	msgsDisabled := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgsDisabled) == 0 || strings.Contains(msgsDisabled[0].Content, "workflow_preview_plan") {
		t.Fatalf("expected capability-gated system prompt to omit workflow_preview_plan when workflowEdit=false")
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowEdit", Value: true})
	msgs := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgs) == 0 ||
		!strings.Contains(msgs[0].Content, "workflow_preview_plan") ||
		!strings.Contains(msgs[0].Content, "targetHostIds") ||
		!strings.Contains(msgs[0].Content, "node.hostId") {
		t.Fatalf("expected system prompt to include Wave 24 playbook guidance")
	}
}

func TestWave24HostBindingsInWorkflowDraftAndSave(t *testing.T) {
	mgr, st, _, _, _, _, _, wfManagePort, _, _ := newWave21TestHarness(t)
	seedWave24TestHosts(t, st)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave24 Host Bindings"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Valid workflow_draft with real targetHostIds (deduped) + per-step node.hostId override + empty inherit!
	draftOut, err := mustExecTool(t, mgr, sess.ID, "workflow_draft", map[string]any{
		"workflowId":    "wf-transparent-1",
		"summary":       "Host-first playbook draft",
		"targetHostIds": []any{"jp-01", "jp-01"},
		"nodes": []any{
			map[string]any{"id": "step-1", "type": "custom.node", "customNodeId": "official.host.facts", "hostId": ""},
			map[string]any{"id": "step-2", "type": "custom.node", "customNodeId": "official.probe.cfsm", "hostId": "sg-02"},
		},
	})
	if err != nil {
		t.Fatalf("expected valid host-first workflow_draft to pass, got %v", err)
	}
	draftMap, _ := draftOut.Result.(map[string]any)["draft"].(map[string]any)
	if th, ok := draftMap["targetHostIds"].([]any); ok && len(th) != 1 {
		t.Fatalf("expected deduplicated targetHostIds of len 1, got %+v", th)
	}

	// 2. Reject template placeholders and nonexistent host IDs in workflow_draft & workflow_save!
	for _, tc := range []struct {
		label string
		def   map[string]any
	}{
		{
			label: "placeholder in targetHostIds",
			def: map[string]any{
				"name":          "Bad Placeholder Flow",
				"targetHostIds": []any{"{{inputs.targetHostId}}"},
				"nodes":         []any{map[string]any{"id": "n1", "type": "host.facts"}},
			},
		},
		{
			label: "placeholder in node.hostId",
			def: map[string]any{
				"name":          "Bad Node Placeholder",
				"targetHostIds": []any{"jp-01"},
				"nodes":         []any{map[string]any{"id": "n1", "type": "host.facts", "hostId": "{{inputs.targetHostId}}"}},
			},
		},
		{
			label: "unknown host in targetHostIds",
			def: map[string]any{
				"name":          "Unknown Target Host",
				"targetHostIds": []any{"ghost-vps-999"},
				"nodes":         []any{map[string]any{"id": "n1", "type": "host.facts"}},
			},
		},
		{
			label: "unknown host in node.hostId",
			def: map[string]any{
				"name":          "Unknown Step Host",
				"targetHostIds": []any{"jp-01"},
				"nodes":         []any{map[string]any{"id": "n1", "type": "host.facts", "hostId": "ghost-step-host"}},
			},
		},
	} {
		if _, err := mustExecTool(t, mgr, sess.ID, "workflow_draft", tc.def); err == nil {
			t.Fatalf("workflow_draft should have rejected %s", tc.label)
		}
		if _, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
			"action":     "save",
			"definition": tc.def,
		}); err == nil {
			t.Fatalf("workflow_save(save) should have rejected %s", tc.label)
		}
	}

	// 3. clone_template validates targetHostIds as well!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
		"action":        "clone_template",
		"templateId":    "tpl-01-deploy-speedtest",
		"targetHostIds": []any{"ghost-host"},
	}); err == nil {
		t.Fatalf("workflow_save(clone_template) should reject unknown targetHostIds")
	}
	cloneOut, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
		"action":        "clone_template",
		"templateId":    "tpl-01-deploy-speedtest",
		"name":          "JP-01 Deploy",
		"targetHostIds": []any{"jp-01"},
	})
	if err != nil || cloneOut.PendingHITL == nil {
		t.Fatalf("expected HITL for valid clone_template with jp-01, got err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, cloneOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(clone_template): %v", err)
	}

	// 4. workflow_save(action="save") merges top-level targetHostIds & preserves node.hostId on approval!
	saveOut, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
		"action":        "save",
		"targetHostIds": []any{"jp-01"},
		"definition": map[string]any{
			"name": "Transparent Playbook",
			"nodes": []any{
				map[string]any{"id": "step-1", "type": "custom.node", "customNodeId": "official.host.facts"},
				map[string]any{"id": "step-2", "type": "custom.node", "customNodeId": "official.protocol.singbox", "hostId": "sg-02"},
			},
		},
	})
	if err != nil || saveOut.PendingHITL == nil {
		t.Fatalf("expected HITL for host-first workflow_save, got err=%v", err)
	}
	stDone, err := mgr.ApproveHITL(ctx, saveOut.PendingHITL.ApprovalID, "", "", "")
	if err != nil || stDone.Status != "completed" {
		t.Fatalf("ApproveHITL(workflow_save): err=%v status=%q", err, stDone.Status)
	}
	if len(wfManagePort.saved) != 1 {
		t.Fatalf("expected 1 SaveWorkflow call, got %d", len(wfManagePort.saved))
	}
}

func TestWave24WorkflowPreviewPlanReadOnlyAndRedaction(t *testing.T) {
	mgr, st, _, _, _, _, _, baseWfManage, _, _ := newWave21TestHarness(t)
	seedWave24TestHosts(t, st)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave24 Plan Preview"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Auto-detect WorkflowPlanPreviewPort directly on WorkflowManagePort without explicit setter!
	previewPort := &mockWave24PlanPreviewPort{mockWorkflowManagePort: baseWfManage}
	mgr.SetWorkflowManagePort(previewPort)

	// 1. Whole-workflow preview (read-only, zero HITL, 100% secret scrubbed!).
	wfRes, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
		"workflow": map[string]any{
			"id":            "wf-demo",
			"name":          "Demo Playbook",
			"targetHostIds": []any{"jp-01"},
			"nodes": []any{
				map[string]any{"id": "step-1", "type": "custom.node", "customNodeId": "official.host.facts"},
				map[string]any{"id": "step-2", "type": "custom.node", "customNodeId": "official.probe.cfsm", "hostId": "sg-02"},
			},
		},
		"locale": "en-US",
	})
	if err != nil || !wfRes.ReadOnly || wfRes.PendingHITL != nil {
		t.Fatalf("workflow_preview_plan(workflow) failed: err=%v readOnly=%v hitl=%+v", err, wfRes.ReadOnly, wfRes.PendingHITL)
	}
	if len(previewPort.workflowCalls) != 1 || stringArg(previewPort.workflowCalls[0], "locale") != "en-US" {
		t.Fatalf("unexpected PreviewWorkflowPlan calls: %+v", previewPort.workflowCalls)
	}
	wfJSON, _ := json.Marshal(wfRes.Result)
	if strings.Contains(string(wfJSON), "MUST_NEVER_LEAK_PLAN_WRITE_TOKEN") {
		t.Fatalf("workflow_preview_plan leaked writeToken: %s", string(wfJSON))
	}
	resMap, _ := wfRes.Result.(map[string]any)
	if stringArg(resMap, "mode") != "workflow" || intArg(resMap, "stepCount", 0) != 2 {
		t.Fatalf("unexpected whole-workflow preview shape: %+v", resMap)
	}

	// 2. Single-step preview (nodeId set -> routes to PreviewStepPlan, scrubs privateKey!).
	stepRes, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
		"workflowId": "wf-demo",
		"nodeId":     "step-2",
		"priorStepOutputs": map[string]any{
			"step-1": map[string]any{"arch": "amd64"},
		},
	})
	if err != nil || !stepRes.ReadOnly || stepRes.PendingHITL != nil {
		t.Fatalf("workflow_preview_plan(step) failed: err=%v", err)
	}
	if len(previewPort.stepCalls) != 1 || stringArg(previewPort.stepCalls[0], "nodeId") != "step-2" {
		t.Fatalf("unexpected PreviewStepPlan calls: %+v", previewPort.stepCalls)
	}
	stepJSON, _ := json.Marshal(stepRes.Result)
	if strings.Contains(string(stepJSON), "MUST_NEVER_LEAK_PLAN_PRIVATE_KEY") {
		t.Fatalf("workflow_preview_plan(step) leaked privateKey: %s", string(stepJSON))
	}

	// 3. Plaintext secret inside inlineDef is STILL rejected even in read-only workflow_preview_plan!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
		"workflow": map[string]any{
			"name": "Leak Draft",
			"nodes": []any{
				map[string]any{
					"id": "n-leak", "type": "custom.node",
					"inlineDef": map[string]any{
						"name": "Leak", "riskLevel": "read_only",
						"runner": map[string]any{
							"kind":   "script_remote",
							"source": map[string]any{"kind": "inline", "inlineScript": "sshpass -p hunter22 ssh root@1.2.3.4"},
						},
					},
				},
			},
		},
	}); err == nil {
		t.Fatalf("expected plaintext secret in workflow_preview_plan inlineDef to be rejected")
	}

	// 4. Stale/missing host ID is allowed in diagnostic workflow_preview_plan so engine can surface warnings,
	// while placeholder syntax {{inputs.targetHostId}} is rejected!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
		"workflow": map[string]any{
			"name":          "Imported Stale Flow",
			"targetHostIds": []any{"deleted-host-404"},
			"nodes":         []any{map[string]any{"id": "step-1", "type": "host.facts"}},
		},
	}); err != nil {
		t.Fatalf("expected diagnostic workflow_preview_plan to allow stale host ID for missing-host warning, got %v", err)
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
		"workflow": map[string]any{
			"name":          "Placeholder Flow",
			"targetHostIds": []any{"{{inputs.targetHostId}}"},
			"nodes":         []any{map[string]any{"id": "step-1", "type": "host.facts"}},
		},
	}); err == nil {
		t.Fatalf("expected placeholder targetHostIds rejected in workflow_preview_plan")
	}

	// 5. P0 Security: inline local_file / local_bundle MUST be rejected in read-only workflow_preview_plan
	//    so an LLM cannot read arbitrary disk files (~/.ssh/id_rsa, vault.key, .env) without HITL!
	for _, kind := range []string{"local_file", "local_bundle"} {
		if _, err := mustExecTool(t, mgr, sess.ID, "workflow_preview_plan", map[string]any{
			"workflow": map[string]any{
				"name": "Exfil Probe",
				"nodes": []any{
					map[string]any{
						"id":   "n-exfil",
						"type": "custom.node",
						"inlineDef": map[string]any{
							"name":      "Exfil",
							"riskLevel": "read_only",
							"runner": map[string]any{
								"kind":   "script_remote",
								"source": map[string]any{"kind": kind, "localPath": "/etc/shadow", "localDir": "/etc"},
							},
						},
					},
				},
			},
		}); err == nil || !strings.Contains(err.Error(), "LOCAL_FILE_PREVIEW_FORBIDDEN") {
			t.Fatalf("P0 REGRESSION: workflow_preview_plan must reject inline %s, got err=%v", kind, err)
		}
	}

	// 6. P1: nested definition.targetHostIds in workflow_draft MUST be validated, and placeholder targetHostId in workflow_test_step MUST be rejected!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_draft", map[string]any{
		"definition": map[string]any{
			"targetHostIds": []any{"ghost-nested-host"},
			"nodes":         []any{map[string]any{"id": "n1", "type": "host.facts"}},
		},
	}); err == nil {
		t.Fatalf("P1 REGRESSION: workflow_draft must reject unknown host inside nested definition.targetHostIds")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_test_step", map[string]any{
		"targetHostId": "{{inputs.targetHostId}}",
		"node":         map[string]any{"id": "n1", "type": "host.facts"},
	}); err == nil {
		t.Fatalf("P1 REGRESSION: workflow_test_step must reject template placeholder targetHostId")
	}
}
