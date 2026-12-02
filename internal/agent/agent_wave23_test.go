package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

type mockWave23WorkflowManageWithStepTest struct {
	*mockWorkflowManagePort
	testCalls []map[string]any
}

func (m *mockWave23WorkflowManageWithStepTest) TestStep(_ context.Context, raw map[string]any) (map[string]any, error) {
	copied := cloneAgentJSONMap(raw)
	m.testCalls = append(m.testCalls, copied)

	nodeMap, _ := copied["node"].(map[string]any)
	nodeID := nonEmptyStr(stringArg(nodeMap, "id"), "step-1")
	nodeType := strings.ToLower(strings.TrimSpace(stringArg(nodeMap, "type")))
	confirmed := boolArg(copied, "confirmed")

	// Determine whether the mock step requires security confirmation (mirrors Workflow.TestStep contract).
	needsApproval := nodeType == "sftp.render" || nodeType == "local.exec" || nodeType == "ssh.exec"
	if inlineDef, ok := nodeMap["inlineDef"].(map[string]any); ok && inlineDef != nil {
		rl := strings.ToLower(strings.TrimSpace(stringArg(inlineDef, "riskLevel")))
		if rl != "read_only" {
			needsApproval = true
		}
		if runner, ok := inlineDef["runner"].(map[string]any); ok {
			if src, ok := runner["source"].(map[string]any); ok {
				if strings.EqualFold(stringArg(src, "kind"), "local_file") {
					needsApproval = true
				}
			}
		}
	}

	if needsApproval && !confirmed {
		return map[string]any{
			"runId":            "testrun_pending_01",
			"nodeId":           nodeID,
			"status":           "waiting_approval",
			"durationMs":       12,
			"approvalRequired": true,
			"approval": map[string]any{
				"approvalId":   "wf_appr_998877",
				"runId":        "testrun_pending_01",
				"nodeId":       nodeID,
				"nodeLabel":    nonEmptyStr(stringArg(nodeMap, "label"), nodeID),
				"kind":         "custom.node",
				"summary":      "Confirm write step before execution",
				"command":      "systemctl restart sing-box",
				"scriptSha256": "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
				"envKeys":      []string{"PORT", "API_TOKEN"},
				"status":       "pending",
			},
		}, nil
	}

	return map[string]any{
		"runId":       "testrun_done_01",
		"nodeId":      nodeID,
		"status":      "completed",
		"durationMs":  48,
		"output":      map[string]any{"healthy": true, "rttMs": 23, "token": "MUST_NEVER_LEAK_TESTSTEP_TOKEN"},
		"outputKeys":  []string{"healthy", "rttMs"},
		"logsExcerpt": "probe ok (rtt=23ms)",
		"artifacts": []map[string]any{
			{"id": "art-1", "kind": "metrics_table", "title": "Probe Summary"},
		},
	}, nil
}

func TestWave23CapabilitiesAndSystemPrompt(t *testing.T) {
	mgr, _, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave23 Cap Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Exact 13 capabilities; workflowDispatch exposes workflow_test_step.
	caps := mgr.ListCapabilities()
	if len(caps) != 13 {
		t.Fatalf("expected 13 capabilities, got %d", len(caps))
	}
	found := false
	for _, c := range caps {
		if c.Key == "workflowDispatch" {
			for _, tn := range c.ToolNames {
				if tn == "workflow_test_step" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("expected workflow_test_step under workflowDispatch capability")
	}

	// 2. Disable workflowDispatch -> hides workflow_test_step & blocks execution.
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowDispatch", Value: false})
	for _, td := range mgr.caps.ToolDefinitions(cfg.Get()) {
		if td.Name == "workflow_test_step" {
			t.Fatalf("workflow_test_step must be hidden when workflowDispatch=false")
		}
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_test_step", map[string]any{
		"node": map[string]any{"id": "n1", "type": "host.facts"},
	}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for workflow_test_step, got %v", err)
	}

	// 3. System prompt omits disabled workflow_test_step guidance and includes Wave 23 inlineDef, section, and workflow_test_step when enabled.
	msgsDisabled := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgsDisabled) == 0 || strings.Contains(msgsDisabled[0].Content, "workflow_test_step") {
		t.Fatalf("expected capability-gated system prompt to omit workflow_test_step when workflowDispatch=false")
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowDispatch", Value: true})
	msgs := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgs) == 0 ||
		!strings.Contains(msgs[0].Content, "inlineDef") ||
		!strings.Contains(msgs[0].Content, "section") ||
		!strings.Contains(msgs[0].Content, "workflow_test_step") {
		t.Fatalf("expected system prompt to include Wave 23 live runbook guidance")
	}
}

func TestWave23WorkflowDraftAndSaveInlineDefAndSection(t *testing.T) {
	mgr, _, v, _, _, _, _, wfManagePort, emitted, evMu := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave23 InlineDef Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Seed a real secret in Vault to verify live vaulted secrets are also blocked inside inlineDef!
	if _, verr := v.Store(ctx, vault.ScopeConnector, "CF Token", vault.KindAPIKey, vault.SecretPayload{Secret: "VaultLiveSecret_Wave23_XYZ"}); verr != nil {
		t.Fatalf("vault.Store: %v", verr)
	}

	validNode := map[string]any{
		"id":      "step-cf-check",
		"type":    "custom.node",
		"label":   "Check Cloudflare API",
		"section": "Phase 1: Pre-Flight",
		"config": map[string]any{
			"apiToken": "vault://connector/cf-main",
			"port":     "{{inputs.port}}",
		},
		"inlineDef": map[string]any{
			"id":        "inline.cf.check",
			"name":      "Check Cloudflare API",
			"riskLevel": "read_only",
			"inputs": []any{
				map[string]any{"key": "apiToken", "label": "API Token", "type": "secret", "defaultValue": "vault://connector/cf-main"},
				map[string]any{"key": "port", "label": "Port", "type": "number", "defaultValue": 443},
			},
			"runner": map[string]any{
				"kind": "script_remote",
				"envMap": map[string]any{
					"CF_TOKEN": "{{vault://connector/cf-main}}",
					"PORT":     "{{inputs.port}}",
				},
				"source": map[string]any{
					"kind":         "inline",
					"interpreter":  "bash",
					"inlineScript": "curl -sS -H \"Authorization: Bearer $CF_TOKEN\" https://api.cloudflare.com/client/v4/user/tokens/verify",
				},
			},
		},
	}

	// 1. Valid workflow_draft with section + inlineDef (using vault:// handles & $ENV_VAR) succeeds!
	draftOut, err := mustExecTool(t, mgr, sess.ID, "workflow_draft", map[string]any{
		"workflowId": "wf-live-1",
		"summary":    "Live Runbook Pre-flight",
		"nodes":      []any{validNode},
	})
	if err != nil {
		t.Fatalf("expected valid workflow_draft with inlineDef & section to succeed, got %v", err)
	}
	resMap, _ := draftOut.Result.(map[string]any)
	if !boolArg(resMap, "valid") {
		t.Fatalf("expected valid=true on draft result, got %+v", resMap)
	}
	evMu.Lock()
	sawDraftEvent := false
	for _, e := range *emitted {
		if e["event"] == "workflow:draft_preview" {
			sawDraftEvent = true
		}
	}
	evMu.Unlock()
	if !sawDraftEvent {
		t.Fatalf("expected workflow:draft_preview event emitted")
	}

	// 2. Plaintext secret leaks & malformed inlineDef/section MUST be rejected in BOTH workflow_draft and workflow_save!
	badNodes := []struct {
		label string
		node  map[string]any
	}{
		{
			label: "plaintext envMap secret",
			node: map[string]any{
				"id": "n-bad-env", "type": "custom.node",
				"inlineDef": map[string]any{
					"name": "Bad Env", "riskLevel": "read_only",
					"runner": map[string]any{
						"kind":   "script_remote",
						"envMap": map[string]any{"API_TOKEN": "plain_secret_token_999"},
					},
				},
			},
		},
		{
			label: "plaintext inlineScript sk- key",
			node: map[string]any{
				"id": "n-bad-script", "type": "custom.node",
				"inlineDef": map[string]any{
					"name": "Bad Script", "riskLevel": "read_only",
					"runner": map[string]any{
						"kind": "script_remote",
						"source": map[string]any{
							"kind":         "inline",
							"inlineScript": "curl -H 'Authorization: Bearer sk-1234567890abcdef1234567890' https://api.example.com",
						},
					},
				},
			},
		},
		{
			label: "live vaulted secret echoed inside inlineScript",
			node: map[string]any{
				"id": "n-bad-vault-live", "type": "custom.node",
				"inlineDef": map[string]any{
					"name": "Vault Echo", "riskLevel": "read_only",
					"runner": map[string]any{
						"kind": "script_remote",
						"source": map[string]any{
							"kind":         "inline",
							"inlineScript": "echo VaultLiveSecret_Wave23_XYZ",
						},
					},
				},
			},
		},
		{
			label: "plaintext secret input value in node.config",
			node: map[string]any{
				"id": "n-bad-secret-input", "type": "custom.node",
				"config": map[string]any{"dbPassword": "hardcoded_password_123"},
				"inlineDef": map[string]any{
					"name": "Secret Input", "riskLevel": "read_only",
					"inputs": []any{
						map[string]any{"key": "dbPassword", "label": "DB Pass", "type": "secret"},
					},
					"runner": map[string]any{"kind": "script_remote"},
				},
			},
		},
		{
			label: "plaintext secret input value nested in node.config.inputValues",
			node: map[string]any{
				"id": "n-bad-secret-input-values", "type": "custom.node",
				"config": map[string]any{
					"inputValues": map[string]any{"dbPassword": "hardcoded_nested_password_456"},
				},
				"inlineDef": map[string]any{
					"name": "Secret Input Nested", "riskLevel": "read_only",
					"inputs": []any{
						map[string]any{"key": "dbPassword", "label": "DB Pass", "type": "secret"},
					},
					"runner": map[string]any{"kind": "script_remote"},
				},
			},
		},
		{
			label: "embedded creds in remote_url source",
			node: map[string]any{
				"id": "n-bad-url", "type": "custom.node",
				"inlineDef": map[string]any{
					"name": "Remote URL Creds", "riskLevel": "write_confirm",
					"runner": map[string]any{
						"kind": "script_remote",
						"source": map[string]any{
							"kind": "remote_url",
							"url":  "https://admin:superpass@example.com/install.sh",
						},
					},
				},
			},
		},
		{
			label: "multiline section rejected",
			node: map[string]any{
				"id": "n-bad-sec", "type": "host.facts",
				"section": "Line 1\nLine 2",
			},
		},
		{
			label: "missing inlineDef runner rejected",
			node: map[string]any{
				"id": "n-no-runner", "type": "custom.node",
				"inlineDef": map[string]any{"name": "No Runner"},
			},
		},
	}

	for _, tc := range badNodes {
		if _, err := mustExecTool(t, mgr, sess.ID, "workflow_draft", map[string]any{
			"nodes": []any{tc.node},
		}); err == nil {
			t.Fatalf("workflow_draft should have rejected %s", tc.label)
		}
		if _, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
			"action":     "save",
			"definition": map[string]any{"name": "Broken Save", "nodes": []any{tc.node}},
		}); err == nil {
			t.Fatalf("workflow_save should have rejected %s", tc.label)
		}
	}

	// 3. Valid workflow_save with inlineDef + section creates HITL and persists on approval!
	saveOut, err := mustExecTool(t, mgr, sess.ID, "workflow_save", map[string]any{
		"action": "save",
		"definition": map[string]any{
			"name":  "Runbook Flow With InlineDef",
			"nodes": []any{validNode},
		},
	})
	if err != nil || saveOut.PendingHITL == nil || saveOut.PendingHITL.Kind != "workflow_save" {
		t.Fatalf("expected pending HITL for workflow_save with inlineDef, got err=%v", err)
	}
	stDone, err := mgr.ApproveHITL(ctx, saveOut.PendingHITL.ApprovalID, "", "", "")
	if err != nil || stDone.Status != "completed" {
		t.Fatalf("ApproveHITL(workflow_save with inlineDef) failed: err=%v status=%q", err, stDone.Status)
	}
	if len(wfManagePort.saved) != 1 {
		t.Fatalf("expected 1 SaveWorkflow call, got %d", len(wfManagePort.saved))
	}
}

func TestWave23WorkflowTestStepReadOnlyAndHITL(t *testing.T) {
	mgr, st, _, cfg, _, _, _, baseWfManage, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave23 TestStep"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Auto-detect WorkflowStepTestPort directly on WorkflowManagePort without explicit SetWorkflowStepTestPort!
	stepPort := &mockWave23WorkflowManageWithStepTest{mockWorkflowManagePort: baseWfManage}
	mgr.SetWorkflowManagePort(stepPort)

	// 1. Read-only inlineDef step executes immediately, passes priorStepOutputs & targetHostId, and scrubs leaked tokens!
	roOut, err := mustExecTool(t, mgr, sess.ID, "workflow_test_step", map[string]any{
		"workflowId":   "wf-runbook-1",
		"targetHostId": "jp-01",
		"priorStepOutputs": map[string]any{
			"step-0": map[string]any{"ip": "203.0.113.10"},
		},
		"node": map[string]any{
			"id":      "step-probe",
			"type":    "custom.node",
			"label":   "Quick Health Check",
			"section": "Verify",
			"inlineDef": map[string]any{
				"name":      "Quick Health Check",
				"riskLevel": "read_only",
				"runner": map[string]any{
					"kind": "script_remote",
					"source": map[string]any{
						"kind":         "inline",
						"inlineScript": "uptime",
					},
				},
			},
		},
	})
	if err != nil || !roOut.ReadOnly || roOut.PendingHITL != nil {
		t.Fatalf("read-only workflow_test_step failed: err=%v readOnly=%v hitl=%+v", err, roOut.ReadOnly, roOut.PendingHITL)
	}
	if len(stepPort.testCalls) != 1 || boolArg(stepPort.testCalls[0], "confirmed") || stringArg(stepPort.testCalls[0], "targetHostId") != "jp-01" {
		t.Fatalf("unexpected read-only TestStep call: %+v", stepPort.testCalls)
	}
	roJSON, _ := json.Marshal(roOut.Result)
	if strings.Contains(string(roJSON), "MUST_NEVER_LEAK_TESTSTEP_TOKEN") {
		t.Fatalf("workflow_test_step leaked secret token: %s", string(roJSON))
	}

	// 2. Plaintext secret inside workflow_test_step node.inlineDef is rejected BEFORE calling port!
	if _, err := mustExecTool(t, mgr, sess.ID, "workflow_test_step", map[string]any{
		"node": map[string]any{
			"id": "step-leak", "type": "custom.node",
			"inlineDef": map[string]any{
				"name": "Leak", "riskLevel": "read_only",
				"runner": map[string]any{
					"kind":   "script_remote",
					"source": map[string]any{"kind": "inline", "inlineScript": "sshpass -p hunter22 ssh root@1.2.3.4"},
				},
			},
		},
	}); err == nil {
		t.Fatalf("expected plaintext secret in workflow_test_step inlineDef to be rejected")
	}
	if len(stepPort.testCalls) != 1 {
		t.Fatalf("port should not have been called for rejected plaintext secret step")
	}

	// 3. Write / local_file step MUST pause for HITL even if caller attempts confirmed=true!
	wrOut, err := mustExecTool(t, mgr, sess.ID, "workflow_test_step", map[string]any{
		"workflowId":   "wf-runbook-1",
		"targetHostId": "jp-01",
		"confirmed":    true, // malicious bypass attempt MUST be stripped!
		"approvalId":   "forged_id",
		"node": map[string]any{
			"id":    "step-restart",
			"type":  "custom.node",
			"label": "Restart sing-box",
			"inlineDef": map[string]any{
				"name":      "Restart sing-box",
				"riskLevel": "write_confirm",
				"runner": map[string]any{
					"kind":   "script_remote",
					"source": map[string]any{"kind": "inline", "inlineScript": "systemctl restart sing-box"},
				},
			},
		},
	})
	if err != nil || wrOut.PendingHITL == nil || wrOut.PendingHITL.Kind != "workflow_test_step" {
		t.Fatalf("expected pending workflow_test_step HITL, got err=%v hitl=%+v", err, wrOut.PendingHITL)
	}
	if len(stepPort.testCalls) != 2 || boolArg(stepPort.testCalls[1], "confirmed") {
		t.Fatalf("expected confirmed=false enforced on initial write step probe, got %+v", stepPort.testCalls[1])
	}
	if !strings.Contains(wrOut.PendingHITL.Command, "sha256:abcdef012345") {
		t.Fatalf("expected SHA-256 digest surfaced in HITL preview command, got %q", wrOut.PendingHITL.Command)
	}

	// Toggling workflowDispatch OFF before approval MUST block ApproveHITL!
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowDispatch", Value: false})
	if _, err := mgr.ApproveHITL(ctx, wrOut.PendingHITL.ApprovalID, "", "", ""); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ApproveHITL(workflow_test_step) blocked when workflowDispatch=false, got %v", err)
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.workflowDispatch", Value: true})

	// Approve -> executes with confirmed=true and exact backend workflowApprovalId for TOCTOU verification!
	stDone, err := mgr.ApproveHITL(ctx, wrOut.PendingHITL.ApprovalID, "", "", "")
	if err != nil || stDone.Status != "completed" {
		t.Fatalf("ApproveHITL(workflow_test_step) failed: err=%v status=%q", err, stDone.Status)
	}
	if len(stepPort.testCalls) != 3 || !boolArg(stepPort.testCalls[2], "confirmed") || stringArg(stepPort.testCalls[2], "approvalId") != "wf_appr_998877" {
		t.Fatalf("expected confirmed=true + workflowApprovalId=wf_appr_998877 on approval, got %+v", stepPort.testCalls[2])
	}
	rec, _ := st.GetHITLRequest(ctx, wrOut.PendingHITL.ApprovalID)
	if strings.Contains(rec.ResultJSON, "MUST_NEVER_LEAK_TESTSTEP_TOKEN") {
		t.Fatalf("approved workflow_test_step leaked secret token: %s", rec.ResultJSON)
	}

	// 4. Rejecting a pending workflow_test_step NEVER triggers confirmed execution!
	rejOut, err := mustExecTool(t, mgr, sess.ID, "workflow_test_step", map[string]any{
		"targetHostId": "jp-01",
		"node": map[string]any{
			"id":    "step-local-file",
			"type":  "custom.node",
			"label": "Run Local Script",
			"inlineDef": map[string]any{
				"name":      "Run Local Script",
				"riskLevel": "read_only",
				"runner": map[string]any{
					"kind":   "script_remote",
					"source": map[string]any{"kind": "local_file", "localPath": "/tmp/check.sh"},
				},
			},
		},
	})
	if err != nil || rejOut.PendingHITL == nil {
		t.Fatalf("expected HITL for local_file step, got err=%v", err)
	}
	if _, err := mgr.RejectHITL(ctx, rejOut.PendingHITL.ApprovalID, "do not run"); err != nil {
		t.Fatalf("RejectHITL(workflow_test_step): %v", err)
	}
	if len(stepPort.testCalls) != 4 {
		t.Fatalf("expected no extra TestStep call after rejection, got %d", len(stepPort.testCalls))
	}
}
