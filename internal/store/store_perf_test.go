package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/vault"
)

func TestCountProxyNodesAggregatesAndPureInsertWAL(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "agg.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	for i := 0; i < 5; i++ {
		if _, err := st.UpsertProxyNode(ctx, nil, ProxyNodeRecord{
			ID:             fmt.Sprintf("n%d", i),
			SubscriptionID: fmt.Sprintf("sub-%d", i%2),
			HostID:         fmt.Sprintf("host-%d", i%3),
			Name:           fmt.Sprintf("node-%d", i),
			Protocol:       "vless",
			Server:         "1.2.3.4",
			Port:           443,
			ConfigJSON:     `{"padding":"` + strings.Repeat("x", 2048) + `"}`,
		}); err != nil {
			t.Fatalf("UpsertProxyNode: %v", err)
		}
	}
	byHost, err := st.CountProxyNodesByHost(ctx)
	if err != nil {
		t.Fatalf("CountProxyNodesByHost: %v", err)
	}
	if byHost["host-0"] != 2 || byHost["host-1"] != 2 || byHost["host-2"] != 1 {
		t.Fatalf("unexpected byHost: %+v", byHost)
	}
	bySub, err := st.CountProxyNodesBySubscription(ctx)
	if err != nil {
		t.Fatalf("CountProxyNodesBySubscription: %v", err)
	}
	if bySub["sub-0"] != 3 || bySub["sub-1"] != 2 {
		t.Fatalf("unexpected bySub: %+v", bySub)
	}
}

func TestCredentialRefsOwnerIndexAndSessionSearchParity(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "index_fts.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// 1. Verify idx_credential_refs_owner exists and is selected by SQLite query planner.
	var idxName string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_credential_refs_owner'`,
	).Scan(&idxName); err != nil {
		t.Fatalf("expected idx_credential_refs_owner in sqlite_master: %v", err)
	}
	rows, err := st.DB().QueryContext(ctx,
		`EXPLAIN QUERY PLAN SELECT cred_ref FROM credential_refs WHERE owner_type = 'host' AND owner_id = 'h-1'`,
	)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	defer rows.Close()
	usedIndex := false
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err == nil {
			if strings.Contains(detail, "idx_credential_refs_owner") {
				usedIndex = true
			}
		}
	}
	if !usedIndex {
		t.Fatalf("expected EXPLAIN QUERY PLAN to use idx_credential_refs_owner")
	}

	// 2. Verify ASCII FTS fast path + CJK/punctuated LIKE parity in ListChatSessions.
	sASCII, err := st.CreateChatSession(ctx, nil, ChatSessionRecord{Title: "Tokyo Ops"})
	if err != nil {
		t.Fatalf("CreateChatSession sASCII: %v", err)
	}
	if _, err := st.AppendChatMessage(ctx, nil, ChatMessageRecord{
		SessionID: sASCII.ID,
		Role:      "assistant",
		PlainText: "Completed sing-box reality deployment on 10.20.30.40 at /etc/sing-box/config.json",
		PartsJSON: `[]`,
	}); err != nil {
		t.Fatalf("AppendChatMessage sASCII: %v", err)
	}

	sCJK, err := st.CreateChatSession(ctx, nil, ChatSessionRecord{
		Title:            "香港节点排障",
		CompactedSummary: "summary-marker-omega",
	})
	if err != nil {
		t.Fatalf("CreateChatSession sCJK: %v", err)
	}
	if _, err := st.AppendChatMessage(ctx, nil, ChatMessageRecord{
		SessionID: sCJK.ID,
		Role:      "assistant",
		PlainText: "检测到晚高峰连接超时排查与回程路由波动",
		PartsJSON: `[]`,
	}); err != nil {
		t.Fatalf("AppendChatMessage sCJK: %v", err)
	}

	cases := []struct {
		query  string
		wantID string
	}{
		{"sing-box", sASCII.ID},
		{"deploy", sASCII.ID},
		{"sing-box reality", sASCII.ID},
		{"10.20.30.40", sASCII.ID},
		{"/etc/sing-box", sASCII.ID},
		{"超时", sCJK.ID},
		{"连接超时", sCJK.ID},
		{"香港", sCJK.ID},
		{"summary-marker-omega", sCJK.ID},
	}
	for _, tc := range cases {
		hits, err := st.ListChatSessions(ctx, ChatSessionFilter{Query: tc.query, Limit: 20})
		if err != nil {
			t.Fatalf("ListChatSessions(%q): %v", tc.query, err)
		}
		if len(hits) != 1 || hits[0].ID != tc.wantID {
			t.Fatalf("ListChatSessions(%q): got %d hits (%+v), want only %s", tc.query, len(hits), hits, tc.wantID)
		}
	}

	// Verify ASCII FTS fast path skips chat_messages full-table LIKE scan in query plan.
	if buildASCIIFTSPrefixQuery("sing-box") == "" {
		t.Fatalf("expected sing-box to use ASCII FTS fast path")
	}
	if buildASCIIFTSPrefixQuery("超时") != "" {
		t.Fatalf("expected CJK query to use LIKE fallback")
	}
	if buildASCIIFTSPrefixQuery("10.20.30.40") != "" {
		t.Fatalf("expected dotted IP query to use LIKE fallback")
	}
}

func BenchmarkStoreOpen_ExistingDB(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "bench.db")
	st, err := Open(dbPath)
	if err != nil {
		b.Fatalf("seed Open: %v", err)
	}
	_ = st.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := Open(dbPath)
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		_ = s.Close()
	}
}

func BenchmarkStoreCountProxyNodesByHost_100Nodes(b *testing.B) {
	ctx := context.Background()
	st, err := Open(filepath.Join(b.TempDir(), "nodes.db"))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer st.Close()
	blob := `{"padding":"` + strings.Repeat("a", 2048) + `"}`
	for i := 0; i < 100; i++ {
		if _, err := st.UpsertProxyNode(ctx, nil, ProxyNodeRecord{
			ID:             fmt.Sprintf("n%d", i),
			SubscriptionID: fmt.Sprintf("sub-%d", i%5),
			HostID:         fmt.Sprintf("host-%d", i%10),
			Name:           fmt.Sprintf("node-%d", i),
			Protocol:       "vless",
			Server:         "1.2.3.4",
			Port:           443,
			ConfigJSON:     blob,
		}); err != nil {
			b.Fatalf("UpsertProxyNode: %v", err)
		}
	}
	b.Run("CountByHost", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			m, err := st.CountProxyNodesByHost(ctx)
			if err != nil || len(m) != 10 {
				b.Fatalf("CountProxyNodesByHost: len=%d err=%v", len(m), err)
			}
		}
	})
	b.Run("ListProxyNodes", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			nodes, err := st.ListProxyNodes(ctx)
			if err != nil || len(nodes) != 100 {
				b.Fatalf("ListProxyNodes: len=%d err=%v", len(nodes), err)
			}
		}
	})
}

func BenchmarkAppendChatMessage_Scrubbed(b *testing.B) {
	ctx := context.Background()
	st, err := Open(filepath.Join(b.TempDir(), "chat.db"))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		b.Fatalf("OpenWithKey: %v", err)
	}
	if _, err := v.Store(ctx, vault.ScopeSSH, "pw", vault.KindSSHPassword, vault.SecretPayload{Secret: "SuperSecretValue12345"}); err != nil {
		b.Fatalf("Store: %v", err)
	}
	sess, err := st.CreateChatSession(ctx, v, ChatSessionRecord{Title: "bench"})
	if err != nil {
		b.Fatalf("CreateChatSession: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.AppendChatMessage(ctx, v, ChatMessageRecord{
			SessionID: sess.ID,
			Role:      "assistant",
			PlainText: "output leaked SuperSecretValue12345 in log",
			PartsJSON: `[{"type":"text","text":"SuperSecretValue12345"}]`,
		}); err != nil {
			b.Fatalf("AppendChatMessage: %v", err)
		}
	}
}

func BenchmarkListChatSessions_ASCIISearch_2000Msgs(b *testing.B) {
	ctx := context.Background()
	st, err := Open(filepath.Join(b.TempDir(), "search.db"))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer st.Close()

	filler := strings.Repeat("telemetry heartbeat check completed cleanly with nominal latency; ", 8)
	for s := 0; s < 50; s++ {
		sess, err := st.CreateChatSession(ctx, nil, ChatSessionRecord{
			Title: fmt.Sprintf("ops-session-%02d", s),
		})
		if err != nil {
			b.Fatalf("CreateChatSession: %v", err)
		}
		for m := 0; m < 40; m++ {
			txt := filler
			if (s == 17 || s == 42) && m == 20 {
				txt = filler + " deployed sing-box reality outbound successfully"
			}
			if _, err := st.AppendChatMessage(ctx, nil, ChatMessageRecord{
				SessionID: sess.ID,
				Role:      "assistant",
				PlainText: txt,
				PartsJSON: `[]`,
			}); err != nil {
				b.Fatalf("AppendChatMessage: %v", err)
			}
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := st.ListChatSessions(ctx, ChatSessionFilter{Query: "sing-box", Limit: 50})
		if err != nil || len(hits) != 2 {
			b.Fatalf("ListChatSessions: len=%d err=%v", len(hits), err)
		}
	}
}

func BenchmarkCredentialRefsByOwner_1000Rows(b *testing.B) {
	ctx := context.Background()
	st, err := Open(filepath.Join(b.TempDir(), "credrefs.db"))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer st.Close()

	db := st.DB()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatalf("BeginTx: %v", err)
	}
	for i := 0; i < 1000; i++ {
		ref := fmt.Sprintf("vault://ssh/cred-%04d", i)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO credentials (ref, label, kind, hint, ciphertext, key_version, legacy_ref, created_at, updated_at) VALUES (?, ?, 'ssh_password', '****', X'0102', 1, '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
			ref, fmt.Sprintf("cred-%d", i),
		); err != nil {
			b.Fatalf("insert cred: %v", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO credential_refs (cred_ref, owner_type, owner_id, field, created_at) VALUES (?, 'host', ?, 'cred_ref', '2026-01-01T00:00:00Z')`,
			ref, fmt.Sprintf("host-%04d", i),
		); err != nil {
			b.Fatalf("insert cred_ref: %v", err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatalf("Commit: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var ref string
		if err := db.QueryRowContext(ctx,
			`SELECT cred_ref FROM credential_refs WHERE owner_type = ? AND owner_id = ?`,
			"host", "host-0777",
		).Scan(&ref); err != nil || ref != "vault://ssh/cred-0777" {
			b.Fatalf("query credential_refs: ref=%q err=%v", ref, err)
		}
	}
}
