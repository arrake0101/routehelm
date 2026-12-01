package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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

	ts, _ := newTestBridgeServer(t, deps, nil)

	// 1. ListBlocks returns 12 atomic nodes, ListTemplates returns 3 official Wave 16 templates
	blocksRes := callRPC(t, ts.URL, "WorkflowService.ListBlocks", map[string]any{}, http.StatusOK)
	blocksArr, _ := blocksRes["result"].([]any)
	if len(blocksArr) != 12 {
		t.Fatalf("expected 12 atomic blocks via HTTP RPC, got %d", len(blocksArr))
	}
	tplRes := callRPC(t, ts.URL, "WorkflowService.ListTemplates", map[string]any{}, http.StatusOK)
	tplArr, _ := tplRes["result"].([]any)
	if len(tplArr) != 4 {
		t.Fatalf("expected 4 official Wave 17 templates via HTTP RPC, got %d", len(tplArr))
	}

	// 2. CloneTemplate + SearchCommandPalette includes cloned workflow & official templates (tpl-01 & tpl-04)
	cloneRes := callRPC(t, ts.URL, "WorkflowService.CloneTemplate", map[string]any{
		"templateId":    "tpl-01-deploy-speedtest",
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
	_ = callRPC(t, ts.URL, "WorkflowService.SaveWorkflow", clonedDef, http.StatusOK)

	palItems := deps.Shell.SearchCommandPalette("Bridge Cloned Flow")
	if len(palItems) == 0 || !strings.HasPrefix(palItems[0].Action, "workflow:open:") {
		t.Fatalf("expected cloned workflow in command palette, got %+v", palItems)
	}
	tplPal := deps.Shell.SearchCommandPalette("01 · 新机五步上线")
	if len(tplPal) == 0 || tplPal[0].Action != "workflow:template:tpl-01-deploy-speedtest" {
		t.Fatalf("expected Wave 17 template 01 in command palette, got %+v", tplPal)
	}
	tpl4Pal := deps.Shell.SearchCommandPalette("04 · 主机只读深度验机")
	if len(tpl4Pal) == 0 || tpl4Pal[0].Action != "workflow:template:tpl-04-host-inspect" {
		t.Fatalf("expected Wave 17 template 04 in command palette, got %+v", tpl4Pal)
	}

	// 2b. Verify Wave 17 HostService RPCs (ListPhysicalNICs, ProbePhysicalDirect, RunReadOnlyAudit, BuildSingBoxClientBundle, RunProtocolQuickSpeedtest) + SSH 4-mode route persistence
	_ = callRPC(t, ts.URL, "HostService.ListPhysicalNICs", map[string]any{}, http.StatusOK)
	updHostRes := callRPC(t, ts.URL, "HostService.UpdateHost", map[string]any{
		"id":              "jp-tokyo-01",
		"name":            "JP-Tokyo-01",
		"host":            "127.0.0.1",
		"port":            sshSrv.Port("jp-tokyo-01"),
		"username":        "root",
		"sshRouteMode":    "system",
		"consoleUrl":      "https://panel.example.com/vm/jp-01",
		"consoleNote":     "NAT port range 20000-20050",
		"replaceOptional": true,
	}, http.StatusOK)
	updHostMap := updHostRes["result"].(map[string]any)
	if updHostMap["sshRouteMode"] != "system" || updHostMap["consoleUrl"] != "https://panel.example.com/vm/jp-01" {
		t.Fatalf("expected persisted sshRouteMode & consoleUrl, got %+v", updHostMap)
	}
	_ = callRPC(t, ts.URL, "HostService.ProbePhysicalDirect", map[string]any{"hostId": "jp-tokyo-01"}, http.StatusOK)
	bundleRes := callRPC(t, ts.URL, "HostService.BuildSingBoxClientBundle", map[string]any{
		"nodeName":         "JP-Tokyo-01",
		"publicHost":       "203.0.113.88",
		"vlessPort":        11443,
		"anytlsPort":       10443,
		"vlessUuid":        "11111111-2222-3333-4444-555555555555",
		"anytlsPassword":   "anytls-pass-bridge",
		"realityPublicKey": "PUBKEY_BRIDGE",
		"realityShortId":   "a1b2c3d4",
	}, http.StatusOK)
	bundleMap := bundleRes["result"].(map[string]any)
	if bundleMap["recommendedPrimary"] != "vless" || int(bundleMap["mobileMtu"].(float64)) != 1400 {
		t.Fatalf("unexpected BuildSingBoxClientBundle RPC result: %+v", bundleMap)
	}
	if strings.Contains(bundleMap["mobileConfigJson"].(string), `"detour": "direct"`) {
		t.Fatalf("BuildSingBoxClientBundle emitted forbidden detour:direct")
	}
	t.Setenv("ROUTEHELM_IPQUALITY_CMD", `echo '__RH_IPQ_START__{"Head":{"IPv4":"198.51.100.88"},"Type":{"IPType":"Native","Usage":"ISP"},"Score":{"IPPure":11,"Scamalytics":-1}}__RH_IPQ_END__'`)
	auditRes := callRPC(t, ts.URL, "HostService.RunReadOnlyAudit", map[string]any{"hostId": "jp-tokyo-01"}, http.StatusOK)
	auditMap := auditRes["result"].(map[string]any)
	if auditMap["ipQuality"] == nil || auditMap["directProbe"] == nil {
		t.Fatalf("expected RunReadOnlyAudit to return ipQuality & directProbe, got %+v", auditMap)
	}
	speedRes := callRPC(t, ts.URL, "HostService.RunProtocolQuickSpeedtest", map[string]any{
		"hostId": "jp-tokyo-01",
		"protocols": []map[string]any{
			{"protocol": "vless", "host": "127.0.0.1", "port": sshSrv.Port("jp-tokyo-01")},
		},
	}, http.StatusOK)
	if speedRes["result"].(map[string]any)["hostId"] != "jp-tokyo-01" {
		t.Fatalf("unexpected RunProtocolQuickSpeedtest RPC result: %+v", speedRes)
	}

	// 3. StartRun -> pause at hitl.approve -> ShellService.CanQuit() Allowed=false -> ResolveApproval -> passed + GetRunArtifacts + CanQuit() Allowed=true
	hitlWF := workflow.Definition{
		Version: 2,
		Name:    "Bridge HITL QuitGuard Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "ssh_1", Type: "ssh.exec", Target: "host", Config: map[string]any{"hostRef": "jp-tokyo-01", "script": "echo step1_ok"}},
			{ID: "app_1", Type: "hitl.approve", Target: "memory", Config: map[string]any{
				"summary": "Confirm domain",
				"tweakFields": []workflow.WorkflowInputField{
					{Key: "domain", Label: "Domain", Type: "text", DefaultValue: "init.example.com"},
				},
			}},
			{ID: "art_1", Type: "output.artifact", Target: "memory", Config: map[string]any{
				"artifacts": []workflow.ArtifactSpec{
					{Kind: "url_copy", Title: "Sub URL", ValueTemplate: "https://{{inputs.domain}}/sub"},
				},
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "ssh_1"},
			{ID: "e2", Source: "ssh_1", SourceHandle: "out", Target: "app_1"},
			{ID: "e3", Source: "app_1", SourceHandle: "approved", Target: "art_1"},
		},
	}
	savedHitl := callRPC(t, ts.URL, "WorkflowService.SaveWorkflow", hitlWF, http.StatusOK)
	savedHitlID, _ := savedHitl["result"].(map[string]any)["id"].(string)

	runRes := callRPC(t, ts.URL, "WorkflowService.StartRun", map[string]any{
		"workflowId": savedHitlID,
		"hostIds":    []string{"jp-tokyo-01"},
		"inputs":     map[string]any{"domain": "init.example.com"},
	}, http.StatusOK)
	runMap, _ := runRes["result"].(map[string]any)
	runID, _ := runMap["id"].(string)
	if runMap["status"] != "waiting_hitl" || runMap["resumable"] != true {
		t.Fatalf("expected waiting_hitl resumable run, got %+v", runMap)
	}
	pendApp, _ := runMap["pendingApproval"].(map[string]any)
	approvalID, _ := pendApp["approvalId"].(string)
	if approvalID == "" {
		t.Fatalf("expected pendingApproval.approvalId, got %+v", runMap)
	}

	quitStatus := deps.Shell.CanQuit()
	if quitStatus.Allowed || len(quitStatus.Reasons) == 0 {
		t.Fatalf("expected CanQuit() blocked while workflow is waiting_hitl, got %+v", quitStatus)
	}

	// ResolveApproval via HTTP bridge RPC -> completes run & unblocks CanQuit!
	resApp := callRPC(t, ts.URL, "WorkflowService.ResolveApproval", map[string]any{
		"runId":       runID,
		"approvalId":  approvalID,
		"approve":     true,
		"tweakParams": map[string]any{"domain": "bridge-tweaked.example.com"},
	}, http.StatusOK)
	resAppMap, _ := resApp["result"].(map[string]any)
	if resAppMap["status"] != "passed" {
		t.Fatalf("expected workflow passed after ResolveApproval, got %+v", resAppMap)
	}
	if q2 := deps.Shell.CanQuit(); !q2.Allowed {
		t.Fatalf("expected CanQuit() allowed after workflow completion, got %+v", q2)
	}

	artRes := callRPC(t, ts.URL, "WorkflowService.GetRunArtifacts", map[string]any{"runId": runID}, http.StatusOK)
	artArr, _ := artRes["result"].([]any)
	if len(artArr) != 1 || artArr[0].(map[string]any)["value"] != "https://bridge-tweaked.example.com/sub" {
		t.Fatalf("expected persisted tweaked artifact via GetRunArtifacts, got %+v", artRes)
	}

	// 4. Test RerunFromNode & StartBatchRun over HTTP bridge RPC
	simpleWF := workflow.Definition{
		Version: 2,
		Name:    "Bridge Batch & Rerun Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "ssh_a", Type: "ssh.exec", Target: "host", Config: map[string]any{"hostRef": "jp-tokyo-01", "script": "echo A_{{inputs.tag}}"}},
			{ID: "ssh_b", Type: "ssh.exec", Target: "host", Config: map[string]any{"hostRef": "jp-tokyo-01", "script": "echo B_V1"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "ssh_a"},
			{ID: "e2", Source: "ssh_a", SourceHandle: "out", Target: "ssh_b"},
		},
	}
	savedSimple := callRPC(t, ts.URL, "WorkflowService.SaveWorkflow", simpleWF, http.StatusOK)
	simpleID, _ := savedSimple["result"].(map[string]any)["id"].(string)

	batchRes := callRPC(t, ts.URL, "WorkflowService.StartBatchRun", map[string]any{
		"workflowId": simpleID,
		"batchInputs": []map[string]any{
			{"tag": "one"},
			{"tag": "two"},
		},
	}, http.StatusOK)
	batchMap, _ := batchRes["result"].(map[string]any)
	batchRuns, _ := batchMap["runs"].([]any)
	if len(batchRuns) != 2 {
		t.Fatalf("expected 2 runs from StartBatchRun, got %+v", batchRes)
	}
	firstBatchRunID, _ := batchRuns[0].(map[string]any)["id"].(string)

	rerunRes := callRPC(t, ts.URL, "WorkflowService.RerunFromNode", map[string]any{
		"runId":         firstBatchRunID,
		"nodeId":        "ssh_b",
		"patchedConfig": map[string]any{"script": "echo B_PATCHED"},
	}, http.StatusOK)
	rerunMap, _ := rerunRes["result"].(map[string]any)
	if rerunMap["status"] != "passed" || rerunMap["id"] == firstBatchRunID {
		t.Fatalf("unexpected RerunFromNode result: %+v", rerunMap)
	}

	// 5. Wave 25 + D8: Agent workflow_run on a trusted clone of tpl-03-cron-patrol-heal runs with 0 popups!
	cloneT03Res := callRPC(t, ts.URL, "WorkflowService.CloneTemplate", map[string]any{
		"templateId":    "tpl-03-cron-patrol-heal",
		"customName":    "Trusted Patrol Heal Bridge",
		"targetHostIds": []string{"jp-tokyo-01"},
	}, http.StatusOK)
	cloneT03ID, _ := cloneT03Res["result"].(map[string]any)["id"].(string)
	ovT03Res := callRPC(t, ts.URL, "WorkflowService.GetTrustOverview", map[string]any{
		"workflow": map[string]any{"id": cloneT03ID},
		"locale":   "en-US",
	}, http.StatusOK)
	ovT03Digest, _ := ovT03Res["result"].(map[string]any)["currentDigest"].(string)
	_ = callRPC(t, ts.URL, "WorkflowService.TrustWorkflow", map[string]any{
		"workflowId":     cloneT03ID,
		"expectedDigest": ovT03Digest,
	}, http.StatusOK)

	hasToolFalse := false
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "Run trusted patrol clone",
			HasToolResult:      &hasToolFalse,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "c_wf_run",
					ToolName:   "workflow_run",
					Arguments:  fmt.Sprintf(`{"workflowId":%q,"hostIds":["jp-tokyo-01"],"inputs":{"targetHostId":"jp-tokyo-01"}}`, cloneT03ID),
				},
			},
		},
	})
	ack, err := deps.Agent.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Run trusted patrol clone on jp-tokyo-01",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = deps.Agent.WaitRun(ctx, ack.RunID)
	pend2, _ := deps.Agent.ListPendingHITL(ctx)
	if len(pend2) != 0 {
		t.Fatalf("expected 0 HITL cards for trusted workflow_run under Wave 25, got %+v", pend2)
	}
	runs, _ := deps.Workflow.ListRuns(ctx, cloneT03ID, 10)
	if len(runs) == 0 {
		t.Fatalf("expected recorded run for trusted clone %s", cloneT03ID)
	}

	// Verify official template immutable via HTTP RPC (403 Forbidden)
	var badDef workflow.Definition
	b, _ := json.Marshal(tplArr[0].(map[string]any)["definition"])
	_ = json.Unmarshal(b, &badDef)
	_ = callRPC(t, ts.URL, "WorkflowService.SaveWorkflow", badDef, http.StatusForbidden)

	// 6. Verify RunWorkflow emits Wave 16 events (workflow:run, workflow:step, workflow:artifact, workflow:run_updated with non-null steps)
	ch, unsub := deps.SubscribeEvents()
	defer unsub()
	ovOffRes := callRPC(t, ts.URL, "WorkflowService.GetTrustOverview", map[string]any{
		"workflow": map[string]any{"id": "tpl-03-cron-patrol-heal"},
		"locale":   "en-US",
	}, http.StatusOK)
	ovOffDigest, _ := ovOffRes["result"].(map[string]any)["currentDigest"].(string)
	_ = callRPC(t, ts.URL, "WorkflowService.RunWorkflow", map[string]any{
		"workflowId":     "tpl-03-cron-patrol-heal",
		"hostIds":        []string{"jp-tokyo-01"},
		"inputs":         map[string]any{"targetHostId": "jp-tokyo-01"},
		"trustAndRun":    true,
		"expectedDigest": ovOffDigest,
	}, http.StatusOK)

	seenRunUpdated, seenRun, seenRunningEvent, seenStep, seenArtifact := false, false, false, false, false
	for len(ch) > 0 {
		ev := <-ch
		switch ev.Event {
		case "workflow:run_updated":
			seenRunUpdated = true
			rawEv, _ := json.Marshal(ev.Data)
			if strings.Contains(string(rawEv), `"steps":null`) {
				t.Fatalf("SSE workflow:run_updated emitted steps:null: %s", string(rawEv))
			}
			if !strings.Contains(string(rawEv), `"steps":[`) {
				t.Fatalf("SSE workflow:run_updated missing steps array: %s", string(rawEv))
			}
		case "workflow:run":
			seenRun = true
			rawEv, _ := json.Marshal(ev.Data)
			var runPayload map[string]any
			if err := json.Unmarshal(rawEv, &runPayload); err != nil {
				t.Fatalf("SSE workflow:run invalid JSON: %v", err)
			}
			idStr, _ := runPayload["id"].(string)
			wfStr, _ := runPayload["workflowId"].(string)
			stStr, _ := runPayload["status"].(string)
			if !strings.HasPrefix(idStr, "wfr_") || wfStr == "" {
				t.Fatalf("SSE workflow:run must emit full RunDetail with id (not partial runId map): %s", string(rawEv))
			}
			if strings.Contains(string(rawEv), `"steps":null`) || !strings.Contains(string(rawEv), `"steps":[`) {
				t.Fatalf("SSE workflow:run missing non-null steps array: %s", string(rawEv))
			}
			if stStr == "running" {
				seenRunningEvent = true
			}
		case "workflow:step":
			seenStep = true
		case "workflow:artifact":
			seenArtifact = true
		}
	}
	if !seenRunUpdated || !seenRun || !seenRunningEvent || !seenStep || !seenArtifact {
		t.Fatalf("expected all workflow SSE events (incl. full running RunDetail), got runUpdated=%v run=%v running=%v step=%v artifact=%v",
			seenRunUpdated, seenRun, seenRunningEvent, seenStep, seenArtifact)
	}

	// 7. Verify SearchCommandPalette honors ui.locale (en-US has zero CJK; zh-CN has Chinese titles)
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
			continue // user-created workflow names
		}
		if containsCJK(it.Title) || containsCJK(it.Subtitle) {
			t.Fatalf("en-US SearchCommandPalette leaked CJK text: %+v", it)
		}
	}
	updInEn := deps.Shell.SearchCommandPalette("Update")
	if len(updInEn) == 0 || updInEn[0].Action != "action:check-updates" {
		t.Fatalf("expected action:check-updates first for Update query in en-US, got %+v", updInEn)
	}
	if _, err := deps.I18nSvc.SetUILocale("zh-CN"); err != nil {
		t.Fatalf("SetUILocale zh-CN: %v", err)
	}
	zhItems := deps.Shell.SearchCommandPalette("01 · 新机五步上线")
	if len(zhItems) == 0 || zhItems[0].Action != "workflow:template:tpl-01-deploy-speedtest" || !containsCJK(zhItems[0].Subtitle) {
		t.Fatalf("expected zh-CN template 01 with Chinese subtitle, got %+v", zhItems)
	}

	// 8. Wave 19 CustomNode RPCs + InspectLocalScriptMeta + PickLocalScriptPath (headless fallback)
	cnListRes := callRPC(t, ts.URL, "WorkflowService.ListCustomNodes", map[string]any{}, http.StatusOK)
	cnArr := cnListRes["result"].([]any)
	if len(cnArr) < 5 {
		t.Fatalf("expected >= 5 seeded official custom nodes via HTTP RPC, got %d", len(cnArr))
	}
	cnGetRes := callRPC(t, ts.URL, "WorkflowService.GetCustomNode", map[string]any{"id": "official.protocol.singbox"}, http.StatusOK)
	if cnGetRes["result"].(map[string]any)["id"] != "official.protocol.singbox" {
		t.Fatalf("unexpected GetCustomNode RPC result: %+v", cnGetRes)
	}
	cnDupRes := callRPC(t, ts.URL, "WorkflowService.DuplicateCustomNode", map[string]any{"id": "official.host.facts", "newName": "Bridge Copy"}, http.StatusOK)
	dupID := cnDupRes["result"].(map[string]any)["id"].(string)
	cnExpRes := callRPC(t, ts.URL, "WorkflowService.ExportCustomNodeJSON", map[string]any{"id": dupID}, http.StatusOK)
	exportedStr := cnExpRes["result"].(string)
	cnImpRes := callRPC(t, ts.URL, "WorkflowService.ImportCustomNodeJSON", map[string]any{"rawJson": exportedStr}, http.StatusOK)
	impID := cnImpRes["result"].(map[string]any)["id"].(string)
	_ = callRPC(t, ts.URL, "WorkflowService.ResetOfficialCustomNode", map[string]any{"id": "official.protocol.singbox"}, http.StatusOK)
	_ = callRPC(t, ts.URL, "WorkflowService.DeleteCustomNode", map[string]any{"id": dupID}, http.StatusOK)
	_ = callRPC(t, ts.URL, "WorkflowService.DeleteCustomNode", map[string]any{"id": impID}, http.StatusOK)
	_ = callRPC(t, ts.URL, "WorkflowService.DeleteCustomNode", map[string]any{"id": "official.host.facts"}, http.StatusForbidden)
	inspRes := callRPC(t, ts.URL, "WorkflowService.InspectLocalScriptMeta", map[string]any{"path": paths.NodesDir, "isDir": true}, http.StatusOK)
	if !inspRes["result"].(map[string]any)["exists"].(bool) {
		t.Fatalf("expected InspectLocalScriptMeta on nodes dir to exist: %+v", inspRes)
	}
	pickRes := callRPC(t, ts.URL, "WorkflowService.PickLocalScriptPath", map[string]any{"mode": "file"}, http.StatusOK)
	if pickRes["result"].(string) != "" {
		t.Fatalf("expected empty fallback string in headless PickLocalScriptPath, got %+v", pickRes)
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
