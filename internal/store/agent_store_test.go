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
