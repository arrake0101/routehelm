package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
)

func TestWorkflowServiceHTTPBridgeCanQuitAndPalette(t *testing.T) {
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
	pwMeta, _ := deps.Vault.Store(ctx, vault.ScopeSSH, "JP PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:       "jp-tokyo-01",
		Name:     "JP-Tokyo-01",
		Host:     "127.0.0.1",
		Port:     sshSrv.Port("jp-tokyo-01"),
		Username: "root",
		CredRef:  pwMeta.Ref,
	})

	ts := httptest.NewServer(NewHTTPHandler(deps, nil))
	defer ts.Close()

	// 1. ListBlocks returns 27 blocks, ListTemplates returns 5 templates
	blocksRes := callRPC(t, ts.URL, "WorkflowService.ListBlocks", map[string]any{}, http.StatusOK)
	blocksArr, _ := blocksRes["result"].([]any)
	if len(blocksArr) != 27 {
		t.Fatalf("expected 27 blocks via HTTP RPC, got %d", len(blocksArr))
	}
	tplRes := callRPC(t, ts.URL, "WorkflowService.ListTemplates", map[string]any{}, http.StatusOK)
	tplArr, _ := tplRes["result"].([]any)
	if len(tplArr) != 5 {
		t.Fatalf("expected 5 templates via HTTP RPC, got %d", len(tplArr))
	}

	// 2. CloneTemplate + SearchCommandPalette includes cloned workflow & official templates
	cloneRes := callRPC(t, ts.URL, "WorkflowService.CloneTemplate", map[string]any{
		"templateId":    "tpl-02-direct-proxy",
		"customName":    "Bridge Cloned Flow",
		"targetHostIds": []string{"jp-tokyo-01"},
	}, http.StatusOK)
	clonedMap, _ := cloneRes["result"].(map[string]any)
	clonedBytes, err := json.Marshal(clonedMap)
	if err != nil {
		t.Fatalf("marshal cloned workflow: %v", err)
	}
	var clonedDef workflow.Definition
	if err := json.Unmarshal(clonedBytes, &clonedDef); err != nil {
		t.Fatalf("unmarshal cloned workflow: %v", err)
	}
	if clonedDef.ID == "" {
		t.Fatalf("expected cloned workflow ID, got %+v", clonedMap)
	}
	updatedGate := false
	for i := range clonedDef.Nodes {
		if clonedDef.Nodes[i].ID == "gate_risk_04" {
			if clonedDef.Nodes[i].Params == nil {
				clonedDef.Nodes[i].Params = map[string]any{}
			}
			clonedDef.Nodes[i].Params["maxRttMs"] = 1500
			updatedGate = true
			break
		}
	}
	if !updatedGate {
		t.Fatalf("expected gate_risk_04 node in cloned tpl-02-direct-proxy")
	}
	_ = callRPC(t, ts.URL, "WorkflowService.SaveWorkflow", clonedDef, http.StatusOK)
	clonedID := clonedDef.ID

	palItems := deps.Shell.SearchCommandPalette("Bridge Cloned Flow")
	if len(palItems) == 0 || !strings.HasPrefix(palItems[0].Action, "workflow:open:") {
		t.Fatalf("expected cloned workflow in command palette, got %+v", palItems)
	}
	tplPal := deps.Shell.SearchCommandPalette("01 · 新机无痕验货")
	if len(tplPal) == 0 || tplPal[0].Action != "workflow:template:tpl-01-new-vps-audit" {
		t.Fatalf("expected template 01 in command palette, got %+v", tplPal)
	}

	// 3. Pause workflow at AI3 rescue HITL -> ShellService.CanQuit() must return Allowed=false!
	sshSrv.SetServiceActionFault("jp-tokyo-01", true, false)
	runRes := callRPC(t, ts.URL, "WorkflowService.RunWorkflow", map[string]any{
		"workflowId": clonedID,
		"hostIds":    []string{"jp-tokyo-01"},
	}, http.StatusOK)
	runMap, _ := runRes["result"].(map[string]any)
	runID, _ := runMap["id"].(string)
	if runMap["status"] != "waiting_hitl" {
		t.Fatalf("expected waiting_hitl status, got %+v", runMap)
	}

	quitStatus := deps.Shell.CanQuit()
	if quitStatus.Allowed || len(quitStatus.Reasons) == 0 {
		t.Fatalf("expected CanQuit() blocked while workflow is waiting_hitl, got %+v", quitStatus)
	}

	// Approve rescue HITL via AgentService -> workflow completes -> CanQuit() Allowed=true!
	pending, _ := deps.Agent.ListPendingHITL(ctx)
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending HITL, got %d", len(pending))
	}
	sshSrv.SetServiceActionFault("jp-tokyo-01", false, false)
	if _, err := deps.Agent.ApproveHITL(ctx, pending[0].ApprovalID, "systemctl restart sing-box", "", ""); err != nil {
		t.Fatalf("ApproveHITL: %v", err)
	}
	detRes := callRPC(t, ts.URL, "WorkflowService.GetRunDetail", map[string]any{"runId": runID}, http.StatusOK)
	detMap, _ := detRes["result"].(map[string]any)
	if detMap["status"] != "passed" {
		t.Fatalf("expected workflow run passed after HITL approve, got %+v", detMap["status"])
	}
	if q2 := deps.Shell.CanQuit(); !q2.Allowed {
		t.Fatalf("expected CanQuit() allowed after workflow completion, got %+v", q2)
	}

	// 4. Agent workflow_run tool creates workflow_multihost HITL plan approval & executes workflow on ApproveHITL
	hasToolFalse := false
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "Run official template 03",
			HasToolResult:      &hasToolFalse,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "c_wf_run",
					ToolName:   "workflow_run",
					Arguments:  `{"workflowId":"tpl-03-unlock-landing","hostIds":["jp-tokyo-01"],"strategy":"serial","failPolicy":"stop_on_error"}`,
				},
			},
		},
	})
	ack, err := deps.Agent.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Run official template 03 on jp-tokyo-01",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = deps.Agent.WaitRun(ctx, ack.RunID)
	pend2, _ := deps.Agent.ListPendingHITL(ctx)
	if len(pend2) != 1 || pend2[0].Kind != "workflow_multihost" || pend2[0].WorkflowID != "tpl-03-unlock-landing" {
		t.Fatalf("expected workflow_multihost HITL card for tpl-03, got %+v", pend2)
	}
	st2, err := deps.Agent.ApproveHITL(ctx, pend2[0].ApprovalID, "", "", "")
	if err != nil || st2.Status != "completed" {
		t.Fatalf("ApproveHITL workflow_run: %+v (%v)", st2, err)
	}
	// Verify workflow_runs recorded the agent-triggered run
	runs, _ := deps.Workflow.ListRuns(ctx, "tpl-03-unlock-landing", 10)
	if len(runs) == 0 {
		t.Fatalf("expected recorded run for tpl-03-unlock-landing")
	}

	// Verify official template immutable via HTTP RPC (403 Forbidden)
	var badDef workflow.Definition
	b, _ := json.Marshal(tplArr[0].(map[string]any)["definition"])
	_ = json.Unmarshal(b, &badDef)
	_ = callRPC(t, ts.URL, "WorkflowService.SaveWorkflow", badDef, http.StatusForbidden)

	// 5. Verify RunWorkflow emitted SSE "workflow:run_updated" has "steps":[] (never "steps":null)
	ch, unsub := deps.SubscribeEvents()
	defer unsub()
	_ = callRPC(t, ts.URL, "WorkflowService.RunWorkflow", map[string]any{
		"workflowId": "tpl-01-new-vps-audit",
		"hostIds":    []string{"jp-tokyo-01"},
	}, http.StatusOK)

	seenRunUpdated := false
	for len(ch) > 0 {
		ev := <-ch
		if ev.Event == "workflow:run_updated" {
			seenRunUpdated = true
			rawEv, _ := json.Marshal(ev.Data)
			if strings.Contains(string(rawEv), `"steps":null`) {
				t.Fatalf("SSE workflow:run_updated emitted steps:null: %s", string(rawEv))
			}
			if !strings.Contains(string(rawEv), `"steps":[`) {
				t.Fatalf("SSE workflow:run_updated missing steps array: %s", string(rawEv))
			}
		}
	}
	if !seenRunUpdated {
		t.Fatalf("expected workflow:run_updated SSE event")
	}

	// 6. Verify SearchCommandPalette honors ui.locale (en-US has zero CJK; zh-CN has Chinese titles)
	// and exposes locale:set:en-US / locale:set:zh-CN in both locales.
	zhEnItems := deps.Shell.SearchCommandPalette("en-US")
	foundEnInZh := false
	for _, it := range zhEnItems {
		if it.Action == "locale:set:en-US" {
			foundEnInZh = true
			break
		}
	}
	if !foundEnInZh {
		t.Fatalf("expected locale:set:en-US in zh-CN SearchCommandPalette(\"en-US\"), got %+v", zhEnItems)
	}
	if _, err := deps.I18nSvc.SetUILocale("en-US"); err != nil {
		t.Fatalf("SetUILocale en-US: %v", err)
	}
	enItems := deps.Shell.SearchCommandPalette("")
	for _, it := range enItems {
		if it.Group == "workflow" && strings.HasPrefix(it.Action, "workflow:open:") {
			continue // user-created workflow name "Bridge Cloned Flow"
		}
		if containsCJK(it.Title) || containsCJK(it.Subtitle) {
			t.Fatalf("en-US SearchCommandPalette leaked CJK text: %+v", it)
		}
	}
	enLocaleItems := deps.Shell.SearchCommandPalette("en-US")
	foundEnInEn := false
	for _, it := range enLocaleItems {
		if it.Action == "locale:set:en-US" {
			foundEnInEn = true
			break
		}
	}
	if !foundEnInEn {
		t.Fatalf("expected locale:set:en-US in en-US SearchCommandPalette(\"en-US\"), got %+v", enLocaleItems)
	}
	zhSwitchInEn := deps.Shell.SearchCommandPalette("zh-CN")
	foundZhInEn := false
	for _, it := range zhSwitchInEn {
		if it.Action == "locale:set:zh-CN" {
			foundZhInEn = true
			if containsCJK(it.Title) || containsCJK(it.Subtitle) {
				t.Fatalf("en-US zh-CN switch item leaked CJK: %+v", it)
			}
		}
	}
	if !foundZhInEn {
		t.Fatalf("expected locale:set:zh-CN in en-US SearchCommandPalette(\"zh-CN\"), got %+v", zhSwitchInEn)
	}
	updInEn := deps.Shell.SearchCommandPalette("Update")
	if len(updInEn) == 0 || updInEn[0].Action != "action:check-updates" {
		t.Fatalf("expected action:check-updates first for Update query in en-US, got %+v", updInEn)
	}
	if _, err := deps.I18nSvc.SetUILocale("zh-CN"); err != nil {
		t.Fatalf("SetUILocale zh-CN: %v", err)
	}
	zhItems := deps.Shell.SearchCommandPalette("01 · 新机无痕验货")
	if len(zhItems) == 0 || zhItems[0].Action != "workflow:template:tpl-01-new-vps-audit" || containsCJK(zhItems[0].Subtitle) == false {
		t.Fatalf("expected zh-CN template 01 with Chinese subtitle, got %+v", zhItems)
	}
}

func containsCJK(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) {
			return true
		}
	}
	return false
}
