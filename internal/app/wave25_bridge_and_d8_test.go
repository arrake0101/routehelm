package app

import (
	"context"
	"encoding/json"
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

func TestWave25WorkflowRPCsTrustGateDistillAndD8Bridge(t *testing.T) {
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

	// Verify D8 default autonomy & NormalizeAutonomy backward compatibility
	if deps.Config.Get().Agent.Autonomy != "smart" {
		t.Fatalf("expected default autonomy 'smart', got %q", deps.Config.Get().Agent.Autonomy)
	}
	if config.NormalizeAutonomy("controlled") != "strict" ||
		config.NormalizeAutonomy("hot-preview") != "smart" ||
		config.NormalizeAutonomy("auto_ops") != "auto_ops" {
		t.Fatalf("NormalizeAutonomy mapping broken")
	}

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
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "SSH PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store ssh: %v", err)
	}
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "jp-tokyo-01", Name: "JP-Tokyo-01", Host: "127.0.0.1", Port: sshSrv.Port("jp-tokyo-01"),
		Username: "root", CredRef: pwMeta.Ref, Region: "Tokyo", TagsJSON: `["prod","edge"]`, Status: "online",
	})
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "sg-bgp-02", Name: "SG-BGP-02", Host: "127.0.0.1", Port: sshSrv.Port("sg-bgp-02"),
		Username: "root", CredRef: pwMeta.Ref, Region: "Singapore", TagsJSON: `["staging"]`, Status: "offline",
	})

	ts, _ := newTestBridgeServer(t, deps, nil)

	// 1. WorkflowService.ResolveHostSelector (dynamic tag + onlineOnly)
	selRes := callRPC(t, ts.URL, "WorkflowService.ResolveHostSelector", map[string]any{
		"mode":       "dynamic",
		"tags":       []string{"prod"},
		"onlineOnly": true,
	}, http.StatusOK)
	selArr, _ := selRes["result"].([]any)
	if len(selArr) != 1 {
		t.Fatalf("expected 1 dynamic matched host, got %+v", selRes)
	}

	// 2. WorkflowService.GenerateStepFromPrompt (Alpine/systemd aware + risk classification)
	genRes := callRPC(t, ts.URL, "WorkflowService.GenerateStepFromPrompt", map[string]any{
		"prompt":       "重启 nginx 服务",
		"targetHostId": "jp-tokyo-01",
		"locale":       "zh-CN",
	}, http.StatusOK)
	genMap, _ := genRes["result"].(map[string]any)
	if genMap["riskLevel"] != "write_confirm" || !strings.Contains(genMap["command"].(string), "nginx") {
		t.Fatalf("unexpected GenerateStepFromPrompt result: %+v", genMap)
	}

	// 3. TrustDigest lifecycle over HTTP RPC + workflow:updated event emission!
	ch, unsub := deps.SubscribeEvents()
	defer unsub()

	wfDef := workflow.Definition{
		ID:            "wf_bridge_trust",
		Name:          "Bridge Mutating Flow",
		TargetHostIDs: []string{"jp-tokyo-01"},
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Label: "Start"},
			{ID: "w1", Type: "ssh.exec", Label: "Write Marker", Config: map[string]any{"script": "mkdir -p /tmp/w25_bridge && echo ok"}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "w1"}},
	}
	saveRes := callRPC(t, ts.URL, "WorkflowService.SaveWorkflow", wfDef, http.StatusOK)
	savedMap, _ := saveRes["result"].(map[string]any)
	if savedMap["isTrusted"] != false {
		t.Fatalf("newly saved mutating workflow must start untrusted, got %+v", savedMap)
	}

	// Untrusted RunWorkflow returns waiting_trust + trustOverview
	untrustedRun := callRPC(t, ts.URL, "WorkflowService.RunWorkflow", map[string]any{
		"workflowId": wfDef.ID,
	}, http.StatusOK)
	uRunMap, _ := untrustedRun["result"].(map[string]any)
	if uRunMap["status"] != "waiting_trust" || uRunMap["trustOverview"] == nil {
		t.Fatalf("expected waiting_trust for untrusted mutating workflow, got %+v", uRunMap)
	}

	// GetTrustOverview + TrustWorkflow -> now RunWorkflow executes 0-popup automatically!
	ovRes := callRPC(t, ts.URL, "WorkflowService.GetTrustOverview", map[string]any{
		"workflowId": wfDef.ID,
		"locale":     "zh-CN",
	}, http.StatusOK)
	ovMap, _ := ovRes["result"].(map[string]any)
	digest, _ := ovMap["currentDigest"].(string)
	if digest == "" || ovMap["isTrusted"] != false {
		t.Fatalf("unexpected GetTrustOverview: %+v", ovMap)
	}

	trustRes := callRPC(t, ts.URL, "WorkflowService.TrustWorkflow", map[string]any{
		"workflowId":     wfDef.ID,
		"expectedDigest": digest,
	}, http.StatusOK)
	trMap, _ := trustRes["result"].(map[string]any)
	if trMap["isTrusted"] != true {
		t.Fatalf("expected isTrusted=true after TrustWorkflow, got %+v", trMap)
	}

	trustedRun := callRPC(t, ts.URL, "WorkflowService.RunWorkflow", map[string]any{
		"workflowId": wfDef.ID,
	}, http.StatusOK)
	tRunMap, _ := trustedRun["result"].(map[string]any)
	if tRunMap["status"] != "passed" {
		t.Fatalf("expected 0-popup automatic passed run on trusted workflow, got %+v", tRunMap)
	}

	// RevokeWorkflowTrust clears trust
	revRes := callRPC(t, ts.URL, "WorkflowService.RevokeWorkflowTrust", map[string]any{
		"workflowId": wfDef.ID,
	}, http.StatusOK)
	revMap, _ := revRes["result"].(map[string]any)
	if revMap["isTrusted"] != false {
		t.Fatalf("expected isTrusted=false after RevokeWorkflowTrust, got %+v", revMap)
	}

	// Verify workflow:updated events were broadcast
	sawWfUpdated := false
	for len(ch) > 0 {
		ev := <-ch
		if ev.Event == "workflow:updated" {
			sawWfUpdated = true
			break
		}
	}
	if !sawWfUpdated {
		t.Fatalf("expected workflow:updated event emitted on Save/Trust/Revoke")
	}

	// 4. DistillWorkflowFromSession over HTTP RPC
	sess, err := deps.Store.CreateChatSession(ctx, deps.Vault, store.ChatSessionRecord{Title: "Ops Session"})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	partsBytes, _ := json.Marshal([]agent.UIMessagePart{
		{Type: "tool-call", ToolCallID: "tc1", ToolName: "ssh_exec", Args: map[string]any{"hostId": "jp-tokyo-01", "command": "uptime"}},
		{Type: "tool-result", ToolCallID: "tc1", ToolName: "ssh_exec", Status: "ok", Result: map[string]any{"exitCode": 0, "stdout": "up 10 days"}},
		{Type: "tool-call", ToolCallID: "tc2", ToolName: "ssh_exec", Args: map[string]any{"hostId": "jp-tokyo-01", "command": "badcmd"}},
		{Type: "tool-result", ToolCallID: "tc2", ToolName: "ssh_exec", Status: "error", Result: map[string]any{"exitCode": 127, "error": "not found"}},
		{Type: "approval-request", ApprovalID: "ap1", ApprovalKind: "ssh_exec", ApprovalStatus: "completed", HostIDs: []string{"jp-tokyo-01"}, Command: "systemctl reload nginx", Summary: "Reload Nginx"},
	})
	if _, err := deps.Store.AppendChatMessage(ctx, deps.Vault, store.ChatMessageRecord{
		SessionID: sess.ID, Role: "assistant", PartsJSON: string(partsBytes), PlainText: "done",
	}); err != nil {
		t.Fatalf("AppendChatMessage: %v", err)
	}

	distRes := callRPC(t, ts.URL, "WorkflowService.DistillWorkflowFromSession", map[string]any{
		"sessionId": sess.ID,
		"name":      "Nginx Check & Reload",
		"locale":    "en-US",
	}, http.StatusOK)
	distMap, _ := distRes["result"].(map[string]any)
	if int(distMap["retainedStepCount"].(float64)) != 2 || int(distMap["filteredNoiseCount"].(float64)) != 1 {
		t.Fatalf("expected 2 retained steps and 1 filtered error, got %+v", distMap)
	}
	distWF, _ := distMap["workflow"].(map[string]any)
	if distWF["isDraftFromChat"] != true || distWF["isTrusted"] != false {
		t.Fatalf("distilled workflow must be draft & untrusted, got %+v", distWF)
	}

	// 5. D8 AgentService batch/scoped HITL HTTP Bridge endpoints validate inputs & map errors cleanly
	_ = callRPC(t, ts.URL, "AgentService.ApproveHITLBatch", map[string]any{
		"approvalIds":      []string{},
		"grantSessionHost": false,
	}, http.StatusBadRequest)
	_ = callRPC(t, ts.URL, "AgentService.RejectHITLBatch", map[string]any{
		"approvalIds": []string{},
		"reason":      "cancelled",
	}, http.StatusBadRequest)
	_ = callRPC(t, ts.URL, "AgentService.ApproveHITLWithScope", map[string]any{
		"approvalId":       "missing_approval_id",
		"editedCommand":    "",
		"grantSessionHost": true,
	}, http.StatusNotFound)
}

func TestWave26HostAutoTagsValidationAndUpdateHostIsolation(t *testing.T) {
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

	ctx := context.Background()
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "SSH PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   "wave26-test-pw",
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:       "h-w26-iso",
		Name:     "Tokyo-W26",
		Host:     "203.0.113.55",
		Port:     22,
		Username: "root",
		CredRef:  pwMeta.Ref,
		Role:     "direct",
		TagsJSON: `["manual-keep"]`,
		Status:   "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if _, err := deps.Store.UpsertHostAutoTags(ctx, "h-w26-iso", map[string]store.AutoTagEntry{
		store.AutoTagDimProbe:  {Value: "online", LabelZh: "探针在线", LabelEn: "Probe Online", Tone: "success", Source: "probe.hub"},
		store.AutoTagDimIPType: {Value: "native", LabelZh: "原生IP", LabelEn: "Native IP", Tone: "success", Source: "official.ip.quality"},
	}, nil); err != nil {
		t.Fatalf("UpsertHostAutoTags: %v", err)
	}

	ts, _ := newTestBridgeServer(t, deps, nil)

	// 1. Invalid auto-tag dimension on HostService.SetHostMutedAutoTags MUST return HTTP 400!
	_ = callRPC(t, ts.URL, "HostService.SetHostMutedAutoTags", map[string]any{
		"hostId":    "h-w26-iso",
		"mutedDims": []string{"not_a_real_dim"},
	}, http.StatusBadRequest)

	// 2. Valid mute + restore preserve manual tags_json 100%!
	mutedRes := callRPC(t, ts.URL, "HostService.SetHostMutedAutoTags", map[string]any{
		"hostId":    "h-w26-iso",
		"mutedDims": []string{"probe"},
	}, http.StatusOK)
	mutedBytes, _ := json.Marshal(mutedRes["result"])
	var mutedHost store.HostRecord
	if err := json.Unmarshal(mutedBytes, &mutedHost); err != nil {
		t.Fatalf("unmarshal mutedHost: %v", err)
	}
	if mutedHost.TagsJSON != `["manual-keep"]` || !strings.Contains(mutedHost.AutoTagsJSON, `"muted":["probe"]`) {
		t.Fatalf("unexpected mutedHost: tags=%s autoTags=%s", mutedHost.TagsJSON, mutedHost.AutoTagsJSON)
	}

	// 3. HostService.UpdateHost modifying manual tags & notes MUST preserve auto_tags_json (including muted)!
	updated, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:       "h-w26-iso",
		Name:     "Tokyo-W26-Edited",
		Host:     "203.0.113.55",
		Port:     22,
		Username: "root",
		CredMode: "keep",
		Role:     "direct",
		Tags:     []string{"manual-keep", "manual-added"},
		Notes:    "updated notes",
	})
	if err != nil {
		t.Fatalf("UpdateHost: %v", err)
	}
	if updated.TagsJSON != `["manual-keep","manual-added"]` {
		t.Fatalf("expected updated manual tags, got %s", updated.TagsJSON)
	}
	at := store.ParseHostAutoTags(updated.AutoTagsJSON)
	if at.Dims[store.AutoTagDimIPType].Value != "native" || len(at.Muted) != 1 || at.Muted[0] != "probe" {
		t.Fatalf("UpdateHost clobbered auto_tags_json! got %+v", at)
	}
}
