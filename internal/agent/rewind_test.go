package agent_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/vault"
)

func TestRewindSessionAndRetryFromMessageIDTruncatesSubsequentHistory(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("44556677889900aabbccddeeff112233"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}
	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = httpSrv.Close() })
	if err := httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	var evMu sync.Mutex
	var rewindEvents []map[string]any
	mgr := agent.NewManager(
		homeDir,
		st,
		v,
		cfg,
		eng,
		nil,
		nil,
		func(ev string, payload any) {
			if ev == "agent:session" {
				if m, ok := payload.(map[string]any); ok && m["action"] == "rewound" {
					evMu.Lock()
					rewindEvents = append(rewindEvents, m)
					evMu.Unlock()
				}
			}
		},
		nil,
	)
	t.Cleanup(func() { _ = mgr.Close() })

	// --- Scenario A: 4-turn chat rewound to U2 -> leaves U1/A1, cancels orphaned HITL & secret prompt, resets compaction, evicts deleted ephemeral secret ---
	sessA, err := mgr.CreateSession(ctx, agent.CreateSessionInput{Title: "Wave 13 Rewind A"})
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}

	ephKept, err := v.StoreEphemeral("kept-ephemeral-secret-111", 5*time.Minute, vault.EphemeralMeta{SessionID: sessA.ID, ConnectorID: "c1"})
	if err != nil {
		t.Fatalf("StoreEphemeral kept: %v", err)
	}
	ephDeleted, err := v.StoreEphemeral("deleted-ephemeral-secret-222", 5*time.Minute, vault.EphemeralMeta{SessionID: sessA.ID, ConnectorID: "c1"})
	if err != nil {
		t.Fatalf("StoreEphemeral deleted: %v", err)
	}

	_, _ = st.CreateAgentRun(ctx, v, store.AgentRunRecord{ID: "run_rw_a3", SessionID: sessA.ID, Status: "waiting_hitl"})
	_, _ = st.CreateAgentRun(ctx, v, store.AgentRunRecord{ID: "run_rw_a4", SessionID: sessA.ID, Status: "awaiting_secret_input"})
	_, err = st.UpsertHITLRequest(ctx, v, store.AgentHITLRecord{
		ID: "hitl_rw_a3", RunID: "run_rw_a3", SessionID: sessA.ID, Kind: "ssh_exec", Status: "pending", Summary: "Pending on A3",
	})
	if err != nil {
		t.Fatalf("UpsertHITLRequest: %v", err)
	}
	_, err = st.CreateSecretPrompt(ctx, v, store.AgentSecretPromptRecord{
		ID: "sp_rw_a4", RunID: "run_rw_a4", SessionID: sessA.ID, Kind: "host_secret", Status: "awaiting_secret_input", Label: "Pending on A4",
	})
	if err != nil {
		t.Fatalf("CreateSecretPrompt: %v", err)
	}

	appendMsg := func(sid, role, text, parts string) store.ChatMessageRecord {
		t.Helper()
		m, aerr := st.AppendChatMessage(ctx, v, store.ChatMessageRecord{
			SessionID: sid, Role: role, PlainText: text, PartsJSON: parts,
		})
		if aerr != nil {
			t.Fatalf("AppendChatMessage(%s): %v", text, aerr)
		}
		return m
	}

	u1 := appendMsg(sessA.ID, "user", "Turn 1 prompt", `[{"type":"text","text":"Turn 1 prompt"}]`)
	a1 := appendMsg(sessA.ID, "assistant", "Turn 1 reply "+ephKept, fmt.Sprintf(`[{"type":"text","text":"Turn 1 reply %s"}]`, ephKept))
	u2 := appendMsg(sessA.ID, "user", "Turn 2 prompt", `[{"type":"text","text":"Turn 2 prompt"}]`)
	_ = appendMsg(sessA.ID, "assistant", "Turn 2 reply", `[{"type":"text","text":"Turn 2 reply"}]`)
	_ = appendMsg(sessA.ID, "user", "Turn 3 prompt", `[{"type":"text","text":"Turn 3 prompt"}]`)
	_ = appendMsg(sessA.ID, "assistant", "Turn 3 reply "+ephDeleted, fmt.Sprintf(`[{"type":"text","text":"Turn 3 reply %s"},{"type":"approval-request","approvalId":"hitl_rw_a3","approvalStatus":"pending"}]`, ephDeleted))
	_ = appendMsg(sessA.ID, "user", "Turn 4 prompt", `[{"type":"text","text":"Turn 4 prompt"}]`)
	_ = appendMsg(sessA.ID, "assistant", "Turn 4 reply", `[{"type":"secret-input-request","secretPrompt":{"requestId":"sp_rw_a4","status":"awaiting_secret_input"}}]`)

	// Compact session so compacted_before_seq = 4 (overlaps rewind cutoff seq=3!)
	if _, err := st.CompactChatSession(ctx, v, sessA.ID, "Summary containing Turn 2", 4); err != nil {
		t.Fatalf("CompactChatSession: %v", err)
	}

	rewound, err := mgr.RewindSession(ctx, sessA.ID, u2.ID)
	if err != nil {
		t.Fatalf("RewindSession(u2): %v", err)
	}
	if len(rewound.Messages) != 2 || rewound.Messages[0].ID != u1.ID || rewound.Messages[1].ID != a1.ID {
		t.Fatalf("expected only [U1, A1] remaining after rewind to U2, got %+v", rewound.Messages)
	}
	if rewound.Session.MessageCount != 2 || rewound.Session.CompactedSummary != "" {
		t.Fatalf("expected messageCount=2 and cleared compaction, got %+v", rewound.Session)
	}
	sessARec, _ := st.GetChatSession(ctx, sessA.ID)
	if sessARec.CompactedBeforeSeq != 0 || sessARec.CompactedSummary != "" {
		t.Fatalf("expected SQLite compaction reset, got %+v", sessARec)
	}

	// Orphaned HITL & secret prompts must be cancelled and rejected if approved/submitted!
	pendHITL, _ := mgr.ListPendingHITL(ctx)
	if len(pendHITL) != 0 {
		t.Fatalf("expected 0 pending HITL after rewind, got %+v", pendHITL)
	}
	pendSec, _ := mgr.ListPendingSecretPrompts(ctx)
	if len(pendSec) != 0 {
		t.Fatalf("expected 0 pending secret prompts after rewind, got %+v", pendSec)
	}
	if _, err := mgr.ApproveHITL(ctx, "hitl_rw_a3", "", "", ""); err == nil {
		t.Fatalf("expected ApproveHITL on cancelled rewound approval to fail")
	}
	spRec, gerr := st.GetSecretPrompt(ctx, "sp_rw_a4")
	if gerr != nil || spRec.Status != "cancelled" {
		t.Fatalf("expected sp_rw_a4 status=cancelled after rewind, got %+v (err=%v)", spRec, gerr)
	}
	if spRes, serr := mgr.ResolveSecretInput(ctx, sessA.ID, "sp_rw_a4", agent.ResolveSecretInputPayload{Action: "submit", Secret: "should-not-store"}); serr == nil && spRes.Status != "cancelled" {
		t.Fatalf("expected ResolveSecretInput on cancelled rewound prompt to remain cancelled without executing, got %+v", spRes)
	}
	if creds, _ := v.ListMeta(ctx, ""); len(creds) != 0 {
		t.Fatalf("expected 0 vault credentials stored from cancelled rewound prompt, got %+v", creds)
	}

	// Ephemeral secret in kept A1 survives; ephemeral secret in deleted A3 is evicted!
	if _, err := v.PeekEphemeralMeta(ephKept); err != nil {
		t.Fatalf("expected kept ephemeral secret to survive rewind, got %v", err)
	}
	if _, err := v.PeekEphemeralMeta(ephDeleted); err == nil {
		t.Fatalf("expected deleted turn ephemeral secret %s to be evicted", ephDeleted)
	}

	evMu.Lock()
	if len(rewindEvents) != 1 || rewindEvents[0]["sessionId"] != sessA.ID || rewindEvents[0]["fromMessageId"] != u2.ID {
		evMu.Unlock()
		t.Fatalf("expected 1 agent:session rewound event, got %+v", rewindEvents)
	}
	evMu.Unlock()

	// Validation & NotFound checks
	if _, err := mgr.RewindSession(ctx, "", u1.ID); !errors.Is(err, agent.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty sessionId, got %v", err)
	}
	if _, err := mgr.RewindSession(ctx, sessA.ID, ""); !errors.Is(err, agent.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty fromMessageId, got %v", err)
	}
	if _, err := mgr.RewindSession(ctx, "sess_missing_404", u1.ID); !errors.Is(err, agent.ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound, got %v", err)
	}
	if _, err := mgr.RewindSession(ctx, sessA.ID, "msg_missing_404"); !errors.Is(err, agent.ErrMessageNotFound) {
		t.Fatalf("expected ErrMessageNotFound, got %v", err)
	}

	// --- Scenario B: RetryFromMessageID on A2 of a 4-turn chat deletes U3/A3/U4/A4 & cancels their pending approvals ---
	sessB, err := mgr.CreateSession(ctx, agent.CreateSessionInput{Title: "Wave 13 Retry B"})
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}
	_, _ = st.CreateAgentRun(ctx, v, store.AgentRunRecord{ID: "run_rt_a3", SessionID: sessB.ID, Status: "waiting_hitl"})
	_, _ = st.UpsertHITLRequest(ctx, v, store.AgentHITLRecord{
		ID: "hitl_rt_a3", RunID: "run_rt_a3", SessionID: sessB.ID, Kind: "ssh_exec", Status: "pending", Summary: "Stale retry HITL",
	})
	_, _ = st.CreateSecretPrompt(ctx, v, store.AgentSecretPromptRecord{
		ID: "sp_rt_a4", RunID: "run_rt_a3", SessionID: sessB.ID, Kind: "host_secret", Status: "awaiting_secret_input", Label: "Stale retry secret",
	})

	bU1 := appendMsg(sessB.ID, "user", "B-Turn-1-User", `[{"type":"text","text":"B-Turn-1-User"}]`)
	bA1 := appendMsg(sessB.ID, "assistant", "B-Turn-1-Reply", `[{"type":"text","text":"B-Turn-1-Reply"}]`)
	bU2 := appendMsg(sessB.ID, "user", "B-Turn-2-User-RetryTarget", `[{"type":"text","text":"B-Turn-2-User-RetryTarget"}]`)
	bA2 := appendMsg(sessB.ID, "assistant", "B-Turn-2-OldReply", `[{"type":"text","text":"B-Turn-2-OldReply"}]`)
	_ = appendMsg(sessB.ID, "user", "B-Turn-3-MustBeDeleted", `[{"type":"text","text":"B-Turn-3-MustBeDeleted"}]`)
	_ = appendMsg(sessB.ID, "assistant", "B-Turn-3-Reply-MustBeDeleted", `[{"type":"approval-request","approvalId":"hitl_rt_a3","approvalStatus":"pending"}]`)
	_ = appendMsg(sessB.ID, "user", "B-Turn-4-MustBeDeleted", `[{"type":"text","text":"B-Turn-4-MustBeDeleted"}]`)
	_ = appendMsg(sessB.ID, "assistant", "B-Turn-4-Reply-MustBeDeleted", `[{"type":"secret-input-request","secretPrompt":{"requestId":"sp_rt_a4","status":"awaiting_secret_input"}}]`)

	reqCountBeforeRetry := len(httpSrv.Requests())
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "B-Turn-2-User-RetryTarget",
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "B-Turn-2-Regenerated-Clean"}},
		},
	})

	retryAck, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		SessionID:          sessB.ID,
		Prompt:             "B-Turn-2-User-RetryTarget",
		RetryFromMessageID: bA2.ID,
	})
	if err != nil {
		t.Fatalf("SendMessage RetryFromMessageID: %v", err)
	}
	if err := mgr.WaitRun(ctx, retryAck.RunID); err != nil {
		t.Fatalf("WaitRun retry: %v", err)
	}

	detB, err := mgr.GetSession(ctx, sessB.ID)
	if err != nil {
		t.Fatalf("GetSession B: %v", err)
	}
	if len(detB.Messages) != 4 {
		t.Fatalf("expected exactly 4 messages [U1,A1,U2,A2] after retrying A2, got %d: %+v", len(detB.Messages), detB.Messages)
	}
	if detB.Messages[0].ID != bU1.ID || detB.Messages[1].ID != bA1.ID || detB.Messages[2].ID != bU2.ID || detB.Messages[3].ID != bA2.ID {
		t.Fatalf("unexpected message IDs after retry: %+v", detB.Messages)
	}
	if detB.Messages[3].PlainText != "B-Turn-2-Regenerated-Clean" {
		t.Fatalf("expected regenerated A2 text, got %q", detB.Messages[3].PlainText)
	}
	hitlRt, _ := st.GetHITLRequest(ctx, "hitl_rt_a3")
	if hitlRt.Status != "cancelled" {
		t.Fatalf("expected stale HITL on deleted A3 to be cancelled, got %+v", hitlRt)
	}
	spRt, _ := st.GetSecretPrompt(ctx, "sp_rt_a4")
	if spRt.Status != "cancelled" {
		t.Fatalf("expected stale secret prompt on deleted A4 to be cancelled, got %+v", spRt)
	}

	retryReqs := httpSrv.Requests()[reqCountBeforeRetry:]
	if len(retryReqs) == 0 {
		t.Fatalf("expected LLM request for retry")
	}
	if strings.Contains(retryReqs[0].BodyRaw, "MustBeDeleted") {
		t.Fatalf("deleted turns leaked into retry LLM request body: %s", retryReqs[0].BodyRaw)
	}

	// --- Scenario C: Running-session rejection on both RewindSession & RetryFromMessageID ---
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "slow-stream-guard",
			OneShot:            true,
			Action:             "stream_script",
			TokenDelayMs:       350,
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "chunk-1 "},
				{Kind: "text", Text: "chunk-2 "},
				{Kind: "text", Text: "chunk-3 "},
				{Kind: "text", Text: "chunk-4 "},
				{Kind: "text", Text: "chunk-5 "},
			},
		},
	})
	slowAck, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		SessionID: sessB.ID,
		Prompt:    "slow-stream-guard check busy rejection",
	})
	if err != nil {
		t.Fatalf("SendMessage slow-stream-guard: %v", err)
	}
	if _, err := mgr.RewindSession(ctx, sessB.ID, bU2.ID); !errors.Is(err, agent.ErrSessionBusy) {
		_ = mgr.StopRun(slowAck.RunID)
		t.Fatalf("expected agent.ErrSessionBusy during active stream for RewindSession, got %v", err)
	}
	if _, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		SessionID:          sessB.ID,
		Prompt:             "retry while busy",
		RetryFromMessageID: bA2.ID,
	}); !errors.Is(err, agent.ErrSessionBusy) {
		_ = mgr.StopRun(slowAck.RunID)
		t.Fatalf("expected agent.ErrSessionBusy during active stream for RetryFromMessageID, got %v", err)
	}
	if err := mgr.StopRun(slowAck.RunID); err != nil {
		t.Fatalf("StopRun slowAck: %v", err)
	}

	// Once stopped, RewindSession succeeds cleanly!
	afterStop, err := mgr.RewindSession(ctx, sessB.ID, bU2.ID)
	if err != nil {
		t.Fatalf("RewindSession after StopRun: %v", err)
	}
	if len(afterStop.Messages) != 2 {
		t.Fatalf("expected 2 messages [U1,A1] after post-stop rewind, got %d", len(afterStop.Messages))
	}
}
