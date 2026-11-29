package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
)

func TestReviewRegressionsExpiredDismissFailedConnectorHITLAndRetryHostGuard(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()

	var evMu sync.Mutex
	var emittedHITL []agent.HITLState
	mgr := agent.NewManager(
		h.homeDir,
		h.st,
		h.v,
		h.cfg,
		nil,
		sshPortAdapter{mgr: h.sshMgr, st: h.st},
		nil,
		func(event string, data any) {
			evMu.Lock()
			defer evMu.Unlock()
			if event == "agent:hitl" {
				if st, ok := data.(agent.HITLState); ok {
					emittedHITL = append(emittedHITL, st)
				}
			}
		},
		nil,
	)
	defer mgr.Close()
	agent.SetAllowLoopbackForTest(mgr, true)
	t.Cleanup(func() { agent.SetAllowLoopbackForTest(mgr, false) })

	sess, err := h.st.CreateChatSession(ctx, h.v, store.ChatSessionRecord{Title: "Review Regression Session"})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	run, err := h.st.CreateAgentRun(ctx, h.v, store.AgentRunRecord{
		ID:        "run_rev_1",
		SessionID: sess.ID,
		Status:    "waiting_hitl",
	})
	if err != nil {
		t.Fatalf("CreateAgentRun: %v", err)
	}

	// 1. RejectHITL MUST succeed on an expired HITL approval and persist "rejected" in chat_messages!
	pastExp := time.Now().UTC().Add(-15 * time.Minute).Format(time.RFC3339)
	hitlID := "hitl_expired_dismiss_1"
	partsExp, _ := json.Marshal([]agent.UIMessagePart{{
		Type:           "approval-request",
		ApprovalID:     hitlID,
		ApprovalKind:   "ssh_exec",
		ApprovalStatus: "pending",
		Summary:        "Expired command",
		Command:        "uptime",
	}})
	if _, err := h.st.AppendChatMessage(ctx, h.v, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PartsJSON: string(partsExp),
	}); err != nil {
		t.Fatalf("AppendChatMessage hitl: %v", err)
	}
	if _, err := h.st.UpsertHITLRequest(ctx, h.v, store.AgentHITLRecord{
		ID:          hitlID,
		RunID:       run.ID,
		SessionID:   sess.ID,
		Kind:        "ssh_exec",
		Status:      "pending",
		Summary:     "Expired command",
		PayloadJSON: `{"command":"uptime","hostIds":["jp-tokyo-01"]}`,
		ExpiresAt:   pastExp,
	}); err != nil {
		t.Fatalf("UpsertHITLRequest expired: %v", err)
	}
	// ApproveHITL must reject expired approval AND sync "expired" state to UI/DB
	if _, err := mgr.ApproveHITL(ctx, hitlID, "", "", ""); !errors.Is(err, store.ErrHITLAlreadyClaimed) {
		t.Fatalf("expected ApproveHITL on expired card to return ErrHITLAlreadyClaimed, got %v", err)
	}
	// RejectHITL must still cleanly transition expired card to "rejected"
	rejState, err := mgr.RejectHITL(ctx, hitlID, "dismiss stale card")
	if err != nil {
		t.Fatalf("RejectHITL on expired approval failed: %v", err)
	}
	if rejState.Status != "rejected" {
		t.Fatalf("expected rejected status after dismissing expired HITL, got %q", rejState.Status)
	}
	detAfterRej, _ := mgr.GetSession(ctx, sess.ID)
	foundRejectedPart := false
	for _, m := range detAfterRej.Messages {
		for _, p := range m.Parts {
			if p.ApprovalID == hitlID && p.ApprovalStatus == "rejected" {
				foundRejectedPart = true
			}
		}
	}
	if !foundRejectedPart {
		t.Fatalf("expected session message part updated to rejected for expired HITL %s", hitlID)
	}

	// 2. ResolveSecretInput(cancel) MUST succeed on an expired secret prompt and persist "cancelled"!
	spRec, err := h.st.CreateSecretPrompt(ctx, h.v, store.AgentSecretPromptRecord{
		RunID:       run.ID,
		SessionID:   sess.ID,
		Kind:        "api_key",
		Status:      "awaiting_secret_input",
		Label:       "Expired API Key",
		VaultPrefix: "vault://api/",
		ExpiresAt:   pastExp,
	})
	if err != nil {
		t.Fatalf("CreateSecretPrompt expired: %v", err)
	}
	spParts, _ := json.Marshal([]agent.UIMessagePart{{
		Type: "secret-input-request",
		SecretPrompt: &agent.SecretPromptState{
			RequestID: spRec.ID,
			SessionID: sess.ID,
			Kind:      "api_key",
			Status:    "awaiting_secret_input",
			Label:     "Expired API Key",
		},
	}})
	if _, err := h.st.AppendChatMessage(ctx, h.v, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PartsJSON: string(spParts),
	}); err != nil {
		t.Fatalf("AppendChatMessage secret: %v", err)
	}
	cancelSt, err := mgr.ResolveSecretInput(ctx, sess.ID, spRec.ID, agent.ResolveSecretInputPayload{
		Action: "cancel",
	})
	if err != nil {
		t.Fatalf("ResolveSecretInput(cancel) on expired prompt failed: %v", err)
	}
	if cancelSt.Status != "cancelled" {
		t.Fatalf("expected cancelled status on expired secret prompt, got %q", cancelSt.Status)
	}

	// 3. Failed connector_http_call ApproveHITL MUST emit & persist "failed" status (never stuck "pending")
	applyCap := func(ops []config.PatchOp) {
		out, perr := h.cfg.Patch(config.PatchRequest{Caller: "user", Ops: ops})
		if errors.Is(perr, config.ErrHITLRequired) && out.HITLCard != nil {
			if _, perr2 := h.cfg.Patch(config.PatchRequest{Caller: "user", Ops: ops, ApprovalToken: out.HITLCard.Token}); perr2 != nil {
				t.Fatalf("approve cap patch: %v", perr2)
			}
		} else if perr != nil {
			t.Fatalf("cap patch: %v", perr)
		}
	}
	applyCap([]config.PatchOp{
		{Path: "agent.capabilities.apiConnectors", Value: true},
		{Path: "agent.capabilities.sshExec", Value: true},
	})
	if _, _, _, err := h.cfg.UpsertConnectorWithRev(config.ConnectorConfig{
		ID:           "fail-conn",
		Name:         "Fail Conn",
		BaseURL:      "http://127.0.0.1:1",
		AllowedHosts: []string{"127.0.0.1:1"},
		AuthType:     "none",
		Enabled:      true,
	}); err != nil {
		t.Fatalf("UpsertConnectorWithRev: %v", err)
	}
	httpHitlID := "hitl_conn_http_fail_1"
	httpParts, _ := json.Marshal([]agent.UIMessagePart{{
		Type:           "approval-request",
		ApprovalID:     httpHitlID,
		ApprovalKind:   "connector_http_call",
		ApprovalStatus: "pending",
		Summary:        "POST /v1/fail",
	}})
	if _, err := h.st.AppendChatMessage(ctx, h.v, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PartsJSON: string(httpParts),
	}); err != nil {
		t.Fatalf("AppendChatMessage http hitl: %v", err)
	}
	httpPayload, _ := json.Marshal(map[string]any{
		"prepared": map[string]any{
			"connectorId": "fail-conn",
			"sessionId":   sess.ID,
			"method":      "POST",
			"url":         "http://127.0.0.1:1/v1/fail",
			"path":        "/v1/fail",
		},
	})
	if _, err := h.st.UpsertHITLRequest(ctx, h.v, store.AgentHITLRecord{
		ID:          httpHitlID,
		RunID:       run.ID,
		SessionID:   sess.ID,
		Kind:        "connector_http_call",
		Status:      "pending",
		Summary:     "POST /v1/fail",
		PayloadJSON: string(httpPayload),
		ExpiresAt:   time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertHITLRequest http fail: %v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, httpHitlID, "", "", ""); err == nil {
		t.Fatalf("expected ApproveHITL to return error for failed connector_http_call")
	}
	detAfterFail, _ := mgr.GetSession(ctx, sess.ID)
	foundFailedPart := false
	for _, m := range detAfterFail.Messages {
		for _, p := range m.Parts {
			if p.ApprovalID == httpHitlID && p.ApprovalStatus == "failed" {
				foundFailedPart = true
			}
		}
	}
	if !foundFailedPart {
		t.Fatalf("expected failed connector_http_call approval part updated to 'failed' in session messages")
	}
	evMu.Lock()
	sawFailedEvent := false
	for _, ev := range emittedHITL {
		if ev.ApprovalID == httpHitlID && ev.Status == "failed" {
			sawFailedEvent = true
		}
	}
	evMu.Unlock()
	if !sawFailedEvent {
		t.Fatalf("expected agent:hitl event emitted with status='failed' for %s", httpHitlID)
	}

	// 4. RetryHost MUST reject workflow_run approval cards (workflowId != "") instead of running "workflow.run(...)" via SSH!
	wfHitlID := "hitl_wf_run_no_ssh_retry"
	if _, err := h.st.UpsertHITLRequest(ctx, h.v, store.AgentHITLRecord{
		ID:          wfHitlID,
		RunID:       run.ID,
		SessionID:   sess.ID,
		Kind:        "workflow_multihost",
		Status:      "completed",
		Summary:     "Dispatch workflow wf_demo",
		PayloadJSON: `{"workflowId":"wf_demo","command":"workflow.run(wf_demo)","hostIds":["jp-tokyo-01"],"matrix":[{"hostId":"jp-tokyo-01","hostName":"JP-Tokyo-01","status":"fail"}]}`,
		ExpiresAt:   time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertHITLRequest wf_run: %v", err)
	}
	if _, err := mgr.RetryHost(ctx, wfHitlID, "jp-tokyo-01"); !errors.Is(err, agent.ErrInvalidInput) {
		t.Fatalf("expected RetryHost to reject workflow_run HITL with ErrInvalidInput, got %v", err)
	}

	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = mgr.WaitAllContinuations(waitCtx)
}

func TestContinuationTimeoutPreservesExecutedToolParts(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	// Round 1 executes read-only tool vps_facts_read quickly; round 2 hangs past continuationTimeout.
	// Fallback summary MUST be appended while preserving round-1 tool-call & tool-result parts!
	h.mgr.SetContinuationTimeout(450 * time.Millisecond)

	sess, err := h.st.CreateChatSession(ctx, h.v, store.ChatSessionRecord{Title: "Cont Timeout Preserve Parts"})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	run, err := h.st.CreateAgentRun(ctx, h.v, store.AgentRunRecord{
		ID:        "run_cont_preserve",
		SessionID: sess.ID,
		Status:    "awaiting_secret_input",
	})
	if err != nil {
		t.Fatalf("CreateAgentRun: %v", err)
	}
	spRec, err := h.st.CreateSecretPrompt(ctx, h.v, store.AgentSecretPromptRecord{
		RunID:       run.ID,
		SessionID:   sess.ID,
		Kind:        "api_key",
		Status:      "awaiting_secret_input",
		Label:       "Preserve Parts Key",
		VaultPrefix: "vault://api/",
		ExpiresAt:   time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("CreateSecretPrompt: %v", err)
	}

	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:  "magpie",
			OneShot: true,
			Action:  "stream_script",
			Script: []agenthttp.ScriptStep{{
				Kind:       "tool_call",
				ToolCallID: "tc_round1_facts",
				ToolName:   "vps_facts_read",
				Arguments:  `{"hostId":"jp-tokyo-01"}`,
			}},
		},
		{
			Target:  "magpie",
			OneShot: true,
			Action:  "hang_ms",
			HangMs:  1500,
		},
	})

	if _, err := h.mgr.ResolveSecretInput(ctx, sess.ID, spRec.ID, agent.ResolveSecretInputPayload{
		Action: "cancel",
	}); err != nil {
		t.Fatalf("ResolveSecretInput: %v", err)
	}

	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := h.mgr.WaitAllContinuations(waitCtx); err != nil {
		t.Fatalf("WaitAllContinuations: %v", err)
	}

	det, err := h.mgr.GetSession(ctx, sess.ID)
	if err != nil || len(det.Messages) == 0 {
		t.Fatalf("GetSession: %+v (%v)", det, err)
	}
	last := det.Messages[len(det.Messages)-1]
	hasToolCall := false
	hasToolResult := false
	hasFallbackText := false
	for _, p := range last.Parts {
		if p.Type == "tool-call" && p.ToolName == "vps_facts_read" {
			hasToolCall = true
		}
		if p.Type == "tool-result" && p.ToolName == "vps_facts_read" {
			hasToolResult = true
		}
		if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
			hasFallbackText = true
		}
	}
	if !hasToolCall || !hasToolResult || !hasFallbackText {
		t.Fatalf("expected timeout continuation to preserve tool-call & tool-result parts alongside fallback text, got parts=%+v", last.Parts)
	}
}
