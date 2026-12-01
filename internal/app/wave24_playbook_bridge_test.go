package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
)

func TestWave24PlaybookPlanHTTPBridgeAndAgentToolWiring(t *testing.T) {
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

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	defer httpSrv.Close()
	_ = httpSrv.SetMagpieRunning(true)
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())

	ctx := context.Background()
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "JP PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store ssh: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:           "jp-tokyo-01",
		Name:         "JP-Tokyo-01",
		Host:         "203.0.113.42",
		Port:         sshSrv.Port("jp-tokyo-01"),
		Username:     "root",
		CredRef:      pwMeta.Ref,
		SSHRouteMode: "system",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	const rawLeakSecret = "rh-w24-bridge-secret-5555"
	_, _ = deps.Vault.Store(ctx, vault.ScopeScripts, "W24 Bridge Secret", vault.KindGenericSecret, vault.SecretPayload{
		Secret: rawLeakSecret,
	})

	ts, _ := newTestBridgeServer(t, deps, nil)

	// 1. Clone tpl-01 via HTTP RPC -> concrete TargetHostIDs & defaults materialized
	cloneRes := callRPC(t, ts.URL, "WorkflowService.CloneTemplate", map[string]any{
		"templateId":    "tpl-01-deploy-speedtest",
		"customName":    "Tokyo Playbook W24",
		"targetHostIds": []string{"jp-tokyo-01"},
	}, http.StatusOK)
	clonedBytes, _ := json.Marshal(cloneRes["result"])
	var clonedDef workflow.Definition
	if err := json.Unmarshal(clonedBytes, &clonedDef); err != nil {
		t.Fatalf("unmarshal clonedDef: %v", err)
	}

	// 2. HTTP RPC WorkflowService.PreviewWorkflowPlan (batch single call)
	wfPlanRes := callRPC(t, ts.URL, "WorkflowService.PreviewWorkflowPlan", map[string]any{
		"workflow": clonedDef,
		"locale":   "zh-CN",
	}, http.StatusOK)
	plansMap, ok := wfPlanRes["result"].(map[string]any)
	if !ok || len(plansMap) != len(clonedDef.Nodes) {
		t.Fatalf("expected %d plans via HTTP bridge, got %+v", len(clonedDef.Nodes), wfPlanRes)
	}
	factsRaw, _ := json.Marshal(plansMap["step1_facts"])
	var factsPlan workflow.StepExecutionPlan
	_ = json.Unmarshal(factsRaw, &factsPlan)
	if factsPlan.ExactContent != probe.HostFactsProbeScript() || factsPlan.EngineMode != "native_probe" {
		t.Fatalf("HTTP bridge step1_facts plan mismatch: %+v", factsPlan)
	}
	if len(factsPlan.ResolvedHosts) != 1 || factsPlan.ResolvedHosts[0].Address != "203.0.113.42" || !factsPlan.ResolvedHosts[0].Inherited {
		t.Fatalf("expected resolved inherited JP-Tokyo-01 (203.0.113.42), got %+v", factsPlan.ResolvedHosts)
	}

	// 3. HTTP RPC WorkflowService.PreviewStepPlan (single step + secret scrub)
	secretDef := workflow.Definition{
		ID:            "wf_bridge_scrub",
		TargetHostIDs: []string{"jp-tokyo-01"},
		Nodes: []workflow.Node{
			{
				ID:     "n_write",
				Type:   "sftp.render",
				Label:  "Write Secret File",
				Config: map[string]any{"remotePath": "/etc/demo.env", "template": "TOKEN=" + rawLeakSecret},
			},
		},
	}
	stepPlanRes := callRPC(t, ts.URL, "WorkflowService.PreviewStepPlan", map[string]any{
		"workflow": secretDef,
		"nodeId":   "n_write",
		"locale":   "en-US",
	}, http.StatusOK)
	stepPlanBytes, _ := json.Marshal(stepPlanRes["result"])
	if strings.Contains(string(stepPlanBytes), rawLeakSecret) {
		t.Fatalf("plaintext Vault secret leaked through HTTP bridge PreviewStepPlan!")
	}
	var writePlan workflow.StepExecutionPlan
	_ = json.Unmarshal(stepPlanBytes, &writePlan)
	if writePlan.TargetPath != "/etc/demo.env" || writePlan.ExactContentKind != "file_write" || !writePlan.RequiresApproval {
		t.Fatalf("unexpected writePlan via HTTP bridge: %+v", writePlan)
	}

	// 4. End-to-end Agent tool `workflow_preview_plan` through wired SetWorkflowPlanPreviewPort (read-only, ZERO HITL!)
	hasToolFalse := false
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "Preview playbook execution plan",
			HasToolResult:      &hasToolFalse,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "c_wf_preview",
					ToolName:   "workflow_preview_plan",
					Arguments:  `{"workflowId":"` + clonedDef.ID + `","nodeId":"step4_singbox","locale":"en-US"}`,
				},
			},
		},
	})
	ack, err := deps.Agent.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Preview playbook execution plan for step4_singbox",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("Agent SendMessage: %v", err)
	}
	_ = deps.Agent.WaitRun(ctx, ack.RunID)

	// Must NOT trigger HITL approval (read-only tool!)
	pend, _ := deps.Agent.ListPendingHITL(ctx)
	if len(pend) != 0 {
		t.Fatalf("workflow_preview_plan must be strictly read-only (0 HITL cards), got %+v", pend)
	}

	// Verify tool_result message contains the real sing-box plan from wired WorkflowPlanPreviewPort
	msgs, err := deps.Store.ListChatMessages(ctx, ack.SessionID, true)
	if err != nil {
		t.Fatalf("ListChatMessages: %v", err)
	}
	msgsBlob, _ := json.Marshal(msgs)
	if !strings.Contains(string(msgsBlob), "ANYTLS_PORT=10443") || !strings.Contains(string(msgsBlob), "203.0.113.42") {
		t.Fatalf("expected Agent workflow_preview_plan tool result to contain real sing-box script & resolved host 203.0.113.42; msgs=%s", string(msgsBlob))
	}
}
