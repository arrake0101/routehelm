package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/vault"
)

func TestAgentStoreMigrationSearchForkCompactAndScrub(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "routehelm.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Re-open to verify migration v3 idempotency
	_ = st.Close()
	st, err = Open(dbPath)
	if err != nil {
		t.Fatalf("Re-open: %v", err)
	}
	defer func() { _ = st.Close() }()

	v, err := vault.Open(st.DB(), filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatalf("vault.Open: %v", err)
	}
	ctx := context.Background()
	const secretVal = "sk-agent-store-secret-9988"
	meta, err := v.Store(ctx, "providers", "test-key", vault.KindLLMAPIKey, vault.SecretPayload{Secret: secretVal})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	// Resolve once so activeSecrets tracks secretVal
	if _, _, err := v.Resolve(ctx, meta.Ref); err != nil {
		t.Fatalf("vault.Resolve: %v", err)
	}

	s1, err := st.CreateChatSession(ctx, v, ChatSessionRecord{
		Title:       "Manual Chat",
		Category:    CategoryManual,
		HostIDsJSON: `["jp-tokyo-01"]`,
	})
	if err != nil {
		t.Fatalf("CreateChatSession s1: %v", err)
	}
	s2, err := st.CreateChatSession(ctx, v, ChatSessionRecord{
		Title:    "Cron Nightly Report",
		Category: CategoryCronReport,
		Unread:   true,
	})
	if err != nil {
		t.Fatalf("CreateChatSession s2: %v", err)
	}

	if unread, err := st.CountUnreadCronReports(ctx); err != nil || unread != 1 {
		t.Fatalf("expected 1 unread cron report, got %d (%v)", unread, err)
	}

	m1, err := st.AppendChatMessage(ctx, v, ChatMessageRecord{
		SessionID: s1.ID,
		Role:      "user",
		PlainText: "Diagnose sing-box timeout with key " + secretVal,
		PartsJSON: `[{"type":"text","text":"Diagnose sing-box timeout with key ` + secretVal + `"}]`,
	})
	if err != nil {
		t.Fatalf("AppendChatMessage m1: %v", err)
	}
	if strings.Contains(m1.PlainText, secretVal) || strings.Contains(m1.PartsJSON, secretVal) {
		t.Fatalf("plaintext secret leaked into stored message: %+v", m1)
	}

	_, err = st.AppendChatMessage(ctx, v, ChatMessageRecord{
		SessionID: s1.ID,
		Role:      "assistant",
		PlainText: "发现台湾节点 DoH 超时问题，正在排查。",
		PartsJSON: `[{"type":"text","text":"发现台湾节点 DoH 超时问题，正在排查。"}]`,
	})
	if err != nil {
		t.Fatalf("AppendChatMessage m2: %v", err)
	}

	// FTS English search
	hitsEN, err := st.ListChatSessions(ctx, ChatSessionFilter{Query: "sing-box"})
	if err != nil || len(hitsEN) != 1 || hitsEN[0].ID != s1.ID {
		t.Fatalf("expected s1 on FTS 'sing-box', got %+v (err=%v)", hitsEN, err)
	}

	// CJK substring fallback search
	hitsCJK, err := st.ListChatSessions(ctx, ChatSessionFilter{Query: "超时"})
	if err != nil || len(hitsCJK) != 1 || hitsCJK[0].ID != s1.ID {
		t.Fatalf("expected s1 on CJK '超时', got %+v (err=%v)", hitsCJK, err)
	}

	// Category isolation
	cronList, err := st.ListChatSessions(ctx, ChatSessionFilter{Category: CategoryCronReport})
	if err != nil || len(cronList) != 1 || cronList[0].ID != s2.ID {
		t.Fatalf("expected only s2 in cron_report, got %+v (err=%v)", cronList, err)
	}

	// Fork up to m1 and delete parent s1 -> forked session keeps m1 intact!
	forked, err := st.ForkChatSession(ctx, v, s1.ID, m1.ID, "Forked Branch")
	if err != nil {
		t.Fatalf("ForkChatSession: %v", err)
	}
	forkMsgs, err := st.ListChatMessages(ctx, forked.ID, true)
	if err != nil || len(forkMsgs) != 1 {
		t.Fatalf("expected 1 message in fork, got %d (%v)", len(forkMsgs), err)
	}
	if err := st.DeleteChatSession(ctx, s1.ID); err != nil {
		t.Fatalf("DeleteChatSession s1: %v", err)
	}
	forkMsgsAfter, err := st.ListChatMessages(ctx, forked.ID, true)
	if err != nil || len(forkMsgsAfter) != 1 {
		t.Fatalf("fork messages should survive parent deletion, got %d (%v)", len(forkMsgsAfter), err)
	}

	// Compaction retains recent messages and marks older ones compacted
	for i := 0; i < 6; i++ {
		_, err := st.AppendChatMessage(ctx, v, ChatMessageRecord{
			SessionID: forked.ID,
			Role:      "assistant",
			PlainText: "Turn message",
		})
		if err != nil {
			t.Fatalf("append for compact: %v", err)
		}
	}
	compactedSess, err := st.CompactChatSession(ctx, v, forked.ID, "Summary up to turn 5", 2)
	if err != nil {
		t.Fatalf("CompactChatSession: %v", err)
	}
	if compactedSess.CompactedSummary != "Summary up to turn 5" {
		t.Fatalf("unexpected compacted summary: %+v", compactedSess)
	}
	activeMsgs, err := st.ListChatMessages(ctx, forked.ID, false)
	if err != nil || len(activeMsgs) != 2 {
		t.Fatalf("expected 2 uncompacted messages, got %d (%v)", len(activeMsgs), err)
	}
}

func TestTruncateChatMessagesFromSeqAtomicityAndCleanup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "routehelm.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	sess, err := st.CreateChatSession(ctx, nil, ChatSessionRecord{
		Title:    "Rewind Store Test",
		Category: CategoryManual,
	})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}

	// Build 4 turns (seq 1..8) with HITL on A1 (kept), HITL on A3 (deleted on seq>=3), SecretPrompt on A4 (deleted on seq>6)
	_, err = st.CreateAgentRun(ctx, nil, AgentRunRecord{ID: "run_a1", SessionID: sess.ID, Status: "waiting_hitl"})
	if err != nil {
		t.Fatalf("CreateAgentRun a1: %v", err)
	}
	_, err = st.CreateAgentRun(ctx, nil, AgentRunRecord{ID: "run_a3", SessionID: sess.ID, Status: "waiting_hitl"})
	if err != nil {
		t.Fatalf("CreateAgentRun a3: %v", err)
	}
	_, err = st.CreateAgentRun(ctx, nil, AgentRunRecord{ID: "run_a4", SessionID: sess.ID, Status: "awaiting_secret_input"})
	if err != nil {
		t.Fatalf("CreateAgentRun a4: %v", err)
	}
	_, err = st.UpsertHITLRequest(ctx, nil, AgentHITLRecord{
		ID: "hitl_a1", RunID: "run_a1", SessionID: sess.ID, Kind: "ssh_exec", Status: "pending", Summary: "A1 approval",
	})
	if err != nil {
		t.Fatalf("UpsertHITLRequest a1: %v", err)
	}
	_, err = st.UpsertHITLRequest(ctx, nil, AgentHITLRecord{
		ID: "hitl_a3", RunID: "run_a3", SessionID: sess.ID, Kind: "ssh_exec", Status: "pending", Summary: "A3 approval",
	})
	if err != nil {
		t.Fatalf("UpsertHITLRequest a3: %v", err)
	}
	_, err = st.CreateSecretPrompt(ctx, nil, AgentSecretPromptRecord{
		ID: "sp_a4", RunID: "run_a4", SessionID: sess.ID, Kind: "host_secret", Status: "awaiting_secret_input", Label: "A4 secret",
	})
	if err != nil {
		t.Fatalf("CreateSecretPrompt a4: %v", err)
	}

	msgs := make([]ChatMessageRecord, 0, 8)
	specs := []struct {
		role  string
		text  string
		parts string
	}{
		{"user", "turn1-alpha-unique", `[{"type":"text","text":"turn1-alpha-unique"}]`},
		{"assistant", "answer1", `[{"type":"approval-request","approvalId":"hitl_a1","approvalStatus":"pending"}]`},
		{"user", "turn2-beta-unique", `[{"type":"text","text":"turn2-beta-unique"}]`},
		{"assistant", "answer2", `[{"type":"text","text":"answer2"}]`},
		{"user", "turn3-gamma-unique", `[{"type":"text","text":"turn3-gamma-unique"}]`},
		{"assistant", "answer3", `[{"type":"approval-request","approvalId":"hitl_a3","approvalStatus":"pending"}]`},
		{"user", "turn4-delta-unique", `[{"type":"text","text":"turn4-delta-unique"}]`},
		{"assistant", "answer4", `[{"type":"secret-input-request","secretPrompt":{"requestId":"sp_a4","status":"awaiting_secret_input"}}]`},
	}
	for _, sp := range specs {
		m, aerr := st.AppendChatMessage(ctx, nil, ChatMessageRecord{
			SessionID: sess.ID,
			Role:      sp.role,
			PlainText: sp.text,
			PartsJSON: sp.parts,
		})
		if aerr != nil {
			t.Fatalf("AppendChatMessage %s: %v", sp.text, aerr)
		}
		msgs = append(msgs, m)
	}

	// Compact keeping recent 4 -> compacted_before_seq = 4 (seq 1..4 compacted=1)
	comp, err := st.CompactChatSession(ctx, nil, sess.ID, "Summary of turns 1 and 2", 4)
	if err != nil {
		t.Fatalf("CompactChatSession: %v", err)
	}
	if comp.CompactedBeforeSeq != 4 || comp.CompactedSummary == "" {
		t.Fatalf("expected compacted_before_seq=4, got %+v", comp)
	}

	// 1. Exclusive truncation from seq 6 (delete seq > 6 -> U4, A4): preserves compaction (4 <= 6), cancels sp_a4 + run_a4 only.
	kept1, err := st.TruncateChatMessagesFromSeq(ctx, sess.ID, 6, false)
	if err != nil {
		t.Fatalf("TruncateChatMessagesFromSeq exclusive: %v", err)
	}
	if len(kept1) != 6 {
		t.Fatalf("expected 6 kept messages after exclusive seq>6, got %d", len(kept1))
	}
	spA4, _ := st.GetSecretPrompt(ctx, "sp_a4")
	if spA4.Status != "cancelled" {
		t.Fatalf("expected sp_a4 cancelled, got %+v", spA4)
	}
	runA4, _ := st.GetAgentRun(ctx, "run_a4")
	if runA4.Status != "cancelled" {
		t.Fatalf("expected run_a4 cancelled, got %+v", runA4)
	}
	hitlA3, _ := st.GetHITLRequest(ctx, "hitl_a3")
	if hitlA3.Status != "pending" {
		t.Fatalf("expected hitl_a3 still pending (seq 6 kept), got %+v", hitlA3)
	}
	sessMid, _ := st.GetChatSession(ctx, sess.ID)
	if sessMid.CompactedBeforeSeq != 4 || sessMid.CompactedSummary == "" || sessMid.MessageCount != 6 {
		t.Fatalf("expected compaction preserved & messageCount=6, got %+v", sessMid)
	}

	// 2. Inclusive truncation from seq 3 (delete seq >= 3 -> U2..A3): cancels hitl_a3 + run_a3, preserves hitl_a1 + run_a1,
	// resets stale compaction (4 >= 3) AND uncompacts surviving U1/A1, and cleans FTS!
	kept2, err := st.TruncateChatMessagesFromSeq(ctx, sess.ID, 3, true)
	if err != nil {
		t.Fatalf("TruncateChatMessagesFromSeq inclusive: %v", err)
	}
	if len(kept2) != 2 || kept2[0].ID != msgs[0].ID || kept2[1].ID != msgs[1].ID || kept2[0].Compacted || kept2[1].Compacted {
		t.Fatalf("expected 2 uncompacted messages [U1,A1], got %+v", kept2)
	}
	hitlA3After, _ := st.GetHITLRequest(ctx, "hitl_a3")
	if hitlA3After.Status != "cancelled" {
		t.Fatalf("expected hitl_a3 cancelled after inclusive seq>=3, got %+v", hitlA3After)
	}
	runA3After, _ := st.GetAgentRun(ctx, "run_a3")
	if runA3After.Status != "cancelled" {
		t.Fatalf("expected run_a3 cancelled after inclusive seq>=3, got %+v", runA3After)
	}
	hitlA1After, _ := st.GetHITLRequest(ctx, "hitl_a1")
	if hitlA1After.Status != "pending" {
		t.Fatalf("expected hitl_a1 preserved (still referenced in A1), got %+v", hitlA1After)
	}
	runA1After, _ := st.GetAgentRun(ctx, "run_a1")
	if runA1After.Status != "waiting_hitl" {
		t.Fatalf("expected run_a1 preserved, got %+v", runA1After)
	}
	sessAfter, _ := st.GetChatSession(ctx, sess.ID)
	if sessAfter.CompactedBeforeSeq != 0 || sessAfter.CompactedSummary != "" || sessAfter.MessageCount != 2 {
		t.Fatalf("expected compaction cleared & messageCount=2, got %+v", sessAfter)
	}
	visibleMsgs, _ := st.ListChatMessages(ctx, sess.ID, false)
	if len(visibleMsgs) != 2 {
		t.Fatalf("expected surviving U1/A1 visible (uncompacted), got %d", len(visibleMsgs))
	}
	// FTS must no longer match deleted turn3-gamma-unique, while still matching kept turn1-alpha-unique!
	hitsDeleted, err := st.ListChatSessions(ctx, ChatSessionFilter{Query: "turn3-gamma-unique"})
	if err != nil || len(hitsDeleted) != 0 {
		t.Fatalf("expected 0 FTS hits for deleted message, got %+v (err=%v)", hitsDeleted, err)
	}
	hitsKept, err := st.ListChatSessions(ctx, ChatSessionFilter{Query: "turn1-alpha-unique"})
	if err != nil || len(hitsKept) != 1 || hitsKept[0].ID != sess.ID {
		t.Fatalf("expected 1 FTS hit for kept message, got %+v (err=%v)", hitsKept, err)
	}
}
