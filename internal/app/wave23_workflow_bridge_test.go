package app

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/workflow"
)

func TestWave23WorkflowTestStepHTTPBridgeAndAgentPort(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	paths, err := config.ResolveHomePathsAt(filepath.Join(tmp, "home"))
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	handler := NewHTTPHandler(deps, nil)
	token := BridgeTokenOf(handler)

	// 1. HTTP RPC: WorkflowService.TestStep on read-only data.transform with priorStepOutputs
	code, resp := postWave22RPC(t, handler, token, "WorkflowService.TestStep", workflow.TestStepRequest{
		Node: workflow.Node{
			ID:      "step_tx_http",
			Type:    "data.transform",
			Label:   "Transform Test",
			Section: "整理",
			Config: map[string]any{
				"mode":     "template",
				"template": "OS={{steps.facts.os}}",
			},
		},
		PriorStepOutputs: map[string]map[string]any{
			"facts": {"os": "Ubuntu 24.04"},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("WorkflowService.TestStep HTTP %d: %+v", code, resp)
	}
	resMap, _ := resp["result"].(map[string]any)
	if resMap["status"] != "completed" {
		t.Fatalf("expected completed, got %+v", resMap)
	}
	outMap, _ := resMap["output"].(map[string]any)
	if outMap["text"] != "OS=Ubuntu 24.04" {
		t.Fatalf("unexpected output: %+v", outMap)
	}

	// 2. HTTP RPC: WorkflowService.TestStep on unconfirmed write step returns waiting_approval
	code, resp = postWave22RPC(t, handler, token, "WorkflowService.TestStep", workflow.TestStepRequest{
		Node: workflow.Node{
			ID:     "step_local_http",
			Type:   "local.exec",
			Label:  "Local Cmd",
			Config: map[string]any{"command": "echo hi"},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("WorkflowService.TestStep gated HTTP %d: %+v", code, resp)
	}
	gatedMap, _ := resp["result"].(map[string]any)
	if gatedMap["status"] != "waiting_approval" || gatedMap["approvalRequired"] != true {
		t.Fatalf("expected waiting_approval for local.exec, got %+v", gatedMap)
	}

	// 3. HTTP RPC: WorkflowService.GetOfficialCustomNodeDefault
	code, resp = postWave22RPC(t, handler, token, "WorkflowService.GetOfficialCustomNodeDefault", map[string]any{
		"id": "official.host.facts",
	})
	if code != http.StatusOK {
		t.Fatalf("GetOfficialCustomNodeDefault HTTP %d: %+v", code, resp)
	}
	defMap, _ := resp["result"].(map[string]any)
	if defMap["id"] != "official.host.facts" {
		t.Fatalf("unexpected official default: %+v", defMap)
	}

	// 4. Wave 23 Agent Port Adapter: agentWorkflowManagePortBridge.TestStep
	bridge := agentWorkflowManagePortBridge{deps: deps}
	portRes, err := bridge.TestStep(ctx, map[string]any{
		"node": map[string]any{
			"id":    "step_port",
			"type":  "data.transform",
			"label": "Port Check",
			"config": map[string]any{
				"mode":     "template",
				"template": "ok-{{inputs.env}}",
			},
		},
		"inputs": map[string]any{"env": "prod"},
	})
	if err != nil {
		t.Fatalf("agentWorkflowManagePortBridge.TestStep: %v", err)
	}
	portOut, _ := portRes["output"].(map[string]any)
	if portRes["status"] != "completed" || portOut["text"] != "ok-prod" {
		t.Fatalf("expected completed via Agent port, got %+v", portRes)
	}
}
