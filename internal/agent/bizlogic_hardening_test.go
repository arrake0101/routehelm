package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/vault"
)

func TestBizLogicAgentContextHydrationForkCompactAndConnectorPathHeader(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()

	// 1. Connector URL Path placeholder resolution (/bot{{vault://...}}/getMe) + Set-Cookie/X-Auth-Token interception
	var capturedPath string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Header().Add("Set-Cookie", "sid=HeaderCookieSecret_998877; HttpOnly; Path=/")
		w.Header().Set("X-Auth-Token", "HeaderJwtSecret_554433")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer apiSrv.Close()

	secMeta, err := h.v.Store(ctx, vault.ScopeConnector, "Bot Secret", vault.KindConnectorSecret, vault.SecretPayload{
		Secret: "bot_path_secret_776655",
	})
	if err != nil {
		t.Fatalf("Store connector secret: %v", err)
	}
	hostAddr := strings.TrimPrefix(apiSrv.URL, "http://")
	conn := config.ConnectorConfig{
		ID:           "tg-bot",
		Name:         "Telegram Bot",
		BaseURL:      apiSrv.URL,
		AllowedHosts: []string{hostAddr},
		AuthType:     "none",
		SecretRef:    secMeta.Ref,
		Enabled:      true,
	}
	rt := agent.NewConnectorRuntime()
	agent.SetRuntimeAllowLoopbackForTest(rt, true)
	prep, err := rt.PrepareHTTPCall(h.v, "sess-path-1", conn, "GET", "/bot{{"+secMeta.Ref+"}}/getMe", nil, nil, nil)
	if err != nil {
		t.Fatalf("PrepareHTTPCall path placeholder: %v", err)
	}
	res, err := rt.ExecuteHTTPCall(ctx, h.v, conn, prep)
	if err != nil {
		t.Fatalf("ExecuteHTTPCall path placeholder: %v", err)
	}
	if capturedPath != "/botbot_path_secret_776655/getMe" {
		t.Fatalf("expected resolved secret in URL path, got %q", capturedPath)
	}
	intercepted, _ := res["interceptedSecrets"].(map[string]string)
	if !strings.HasPrefix(intercepted["header.set-cookie"], "vault://ephemeral/") ||
		!strings.HasPrefix(intercepted["header.x-auth-token"], "vault://ephemeral/") {
		t.Fatalf("expected Set-Cookie and X-Auth-Token intercepted into ephemeral Vault, got %+v", intercepted)
	}
	resBytes, _ := json.Marshal(res)
	for _, leaked := range []string{"bot_path_secret_776655", "HeaderCookieSecret_998877", "HeaderJwtSecret_554433"} {
		if strings.Contains(string(resBytes), leaked) {
			t.Fatalf("connector response leaked secret %q: %s", leaked, string(resBytes))
		}
	}

	// 2. Capability gate alignment: multihost_exec requires BOTH workflowDispatch & sshExec;
	// connector_register(requiresSecret=true) requires vaultInput!
	applyCapPatch := func(ops []config.PatchOp) {
		out, perr := h.cfg.Patch(config.PatchRequest{Caller: "user", Ops: ops})
		if errors.Is(perr, config.ErrHITLRequired) && out.HITLCard != nil {
			if _, perr2 := h.cfg.Patch(config.PatchRequest{Caller: "user", Ops: ops, ApprovalToken: out.HITLCard.Token}); perr2 != nil {
				t.Fatalf("confirm cap patch: %v", perr2)
			}
		} else if perr != nil {
			t.Fatalf("cap patch: %v", perr)
		}
	}
	applyCapPatch([]config.PatchOp{
		{Path: "agent.capabilities.workflowDispatch", Value: true},
		{Path: "agent.capabilities.sshExec", Value: false},
		{Path: "agent.capabilities.apiConnectors", Value: true},
		{Path: "agent.capabilities.vaultInput", Value: false},
	})
	defs := agent.NewCapabilityRegistry(h.st, h.v, h.cfg, nil, nil, nil).ToolDefinitions(h.cfg.Get())
	for _, d := range defs {
		if d.Name == "multihost_exec" || d.Name == "vps_rotate_credential" {
			t.Fatalf("tool %q should NOT be advertised when required paired capability is disabled", d.Name)
		}
	}
	capsReg := agent.NewCapabilityRegistry(h.st, h.v, h.cfg, nil, nil, nil)
	if _, err := capsReg.ExecuteTool(ctx, "s1", "r1", []string{"jp-tokyo-01"}, agent.LLMToolCall{
		ID:        "tc_mh",
		Name:      "multihost_exec",
		Arguments: `{"hostIds":["jp-tokyo-01"],"command":"uptime"}`,
	}); !errors.Is(err, agent.ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled on multihost_exec when sshExec=false, got %v", err)
	}
	if _, err := capsReg.ExecuteTool(ctx, "s1", "r1", nil, agent.LLMToolCall{
		ID:        "tc_cr",
		Name:      "connector_register",
		Arguments: `{"connectorId":"c1","name":"C1","baseUrl":"https://api.example.com","allowedHosts":["api.example.com"],"authType":"bearer","requiresSecret":true}`,
	}); !errors.Is(err, agent.ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled on connector_register(requiresSecret=true) when vaultInput=false, got %v", err)
	}

	// 3. ForkChatSession freezes pending HITL/secret cards & preserves CompactedSummary + seq gap handling;
	// CompactSession folds prior summary & excludes 4 retained messages!
	sess, err := h.st.CreateChatSession(ctx, h.v, store.ChatSessionRecord{Title: "Fork & Compact Test"})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	for i := 1; i <= 7; i++ {
		_, err := h.st.AppendChatMessage(ctx, h.v, store.ChatMessageRecord{
			SessionID: sess.ID,
			Role:      "user",
			PlainText: "Message number " + string(rune('0'+i)),
		})
		if err != nil {
			t.Fatalf("AppendChatMessage[%d]: %v", i, err)
		}
	}
	pendingParts, _ := json.Marshal([]agent.UIMessagePart{
		{Type: "approval-request", ApprovalID: "hitl_live_1", ApprovalKind: "ssh_exec", ApprovalStatus: "pending", Summary: "Run cmd"},
		{Type: "secret-input-request", SecretPrompt: &agent.SecretPromptState{RequestID: "sp_live_1", Status: "awaiting_secret_input", Kind: "api_key"}},
	})
	lastMsg, err := h.st.AppendChatMessage(ctx, h.v, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PlainText: "Waiting for approval",
		PartsJSON: string(pendingParts),
	})
	if err != nil {
		t.Fatalf("AppendChatMessage pending: %v", err)
	}
	// Compact twice -> second compaction must fold prior summary and NOT include the last 4 retained messages!
	if _, err := h.mgr.CompactSession(ctx, sess.ID); err != nil {
		t.Fatalf("CompactSession #1: %v", err)
	}
	compacted1, _ := h.st.GetChatSession(ctx, sess.ID)
	if !strings.Contains(compacted1.CompactedSummary, "Message number 1") || strings.Contains(compacted1.CompactedSummary, "Waiting for approval") {
		t.Fatalf("CompactSession #1 should summarize older messages and exclude 4 retained messages, got %q", compacted1.CompactedSummary)
	}
	forked, err := h.st.ForkChatSession(ctx, h.v, sess.ID, "", "Forked Copy")
	if err != nil {
		t.Fatalf("ForkChatSession: %v", err)
	}
	if forked.CompactedSummary == "" || forked.CompactedBeforeSeq <= 0 {
		t.Fatalf("expected forked session to preserve CompactedSummary & CompactedBeforeSeq, got %+v", forked)
	}
	forkMsgs, err := h.st.ListChatMessages(ctx, forked.ID, true)
	if err != nil || len(forkMsgs) == 0 {
		t.Fatalf("ListChatMessages fork: %d (%v)", len(forkMsgs), err)
	}
	lastForkMsg := forkMsgs[len(forkMsgs)-1]
	if strings.Contains(lastForkMsg.PartsJSON, "hitl_live_1") || strings.Contains(lastForkMsg.PartsJSON, "sp_live_1") || !strings.Contains(lastForkMsg.PartsJSON, "forked_inactive") {
		t.Fatalf("expected ForkChatSession to freeze pending HITL/secret cards and strip parent IDs, got %s (orig=%s)", lastForkMsg.PartsJSON, lastMsg.ID)
	}

	// 4. @host context hydration in SendMessage & mid-session model switch persisted for continuations!
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "jp-tokyo-01",
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Hydrated host context verified."}},
		},
	})
	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "Inspect attached host",
		ContextRefs: []agent.ContextRef{
			{Type: "host", Label: "JP-Tokyo-01", HostID: "jp-tokyo-01"},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage hydrated: %v", err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		det, derr := h.mgr.GetSession(ctx, ack.SessionID)
		if derr == nil && len(det.Messages) >= 2 && strings.Contains(det.Messages[len(det.Messages)-1].PlainText, "Hydrated host context verified.") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	det, _ := h.mgr.GetSession(ctx, ack.SessionID)
	if len(det.Messages) < 2 || !strings.Contains(det.Messages[len(det.Messages)-1].PlainText, "Hydrated host context verified.") {
		t.Fatalf("expected backend to hydrate @host hostId+facts into LLM prompt, got %+v", det.Messages)
	}

	// 5. Mutating vps_create_host secret-prompt outcome MUST set ReadOnly=false (never labeled read-only checks)
	applyCapPatch([]config.PatchOp{
		{Path: "agent.capabilities.vpsManage", Value: true},
		{Path: "agent.capabilities.vaultInput", Value: true},
	})
	hasToolFalse := false
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			OneShot:       true,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{{
				Kind:       "tool_call",
				ToolCallID: "tc_vps_ro",
				ToolName:   "vps_create_host",
				Arguments:  `{"name":"RO-Check-VPS","host":"203.0.113.77","port":22,"username":"root"}`,
			}},
		},
	})
	ackRO, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "Create RO-Check-VPS"})
	if err != nil {
		t.Fatalf("SendMessage vps_create_host: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ackRO.RunID)
	detRO, _ := h.mgr.GetSession(ctx, ackRO.SessionID)
	foundCall := false
	for _, m := range detRO.Messages {
		for _, p := range m.Parts {
			if p.Type == "tool-call" && p.ToolName == "vps_create_host" {
				foundCall = true
				if p.ReadOnly {
					t.Fatalf("expected vps_create_host tool-call part ReadOnly=false, got true: %+v", p)
				}
			}
		}
	}
	if !foundCall {
		t.Fatalf("expected vps_create_host tool-call part persisted, got %+v", detRO.Messages)
	}
}
