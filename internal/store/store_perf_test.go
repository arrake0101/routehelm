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
