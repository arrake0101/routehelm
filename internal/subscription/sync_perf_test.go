package subscription

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func BenchmarkSyncSource_100Nodes_Resync(b *testing.B) {
	SetAllowLoopbackHTTPForTest(true)
	defer SetAllowLoopbackHTTPForTest(false)

	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, fmt.Sprintf(
			"vless://11111111-2222-3333-4444-%012d@node-%03d.example.com:443?encryption=none&security=tls&sni=node-%03d.example.com&type=ws&path=%%2Fws#JP-Node-%03d",
			i, i, i, i,
		))
	}
	payload := base64.StdEncoding.EncodeToString([]byte(strings.Join(lines, "\n")))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	dir := b.TempDir()
	st, err := store.Open(filepath.Join(dir, "sub.db"))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		b.Fatalf("OpenWithKey: %v", err)
	}
	v.AddRefScanner(st.SubscriptionVaultRefScanner())

	mgr := NewManager(dir, st, v, nil, srv.Client(), nil, nil)
	ctx := context.Background()
	src, err := mgr.SaveSource(ctx, SaveSourceInput{
		Name:        "bench-100",
		URL:         srv.URL + "/sub",
		DefaultTier: "proxy",
	})
	if err != nil {
		b.Fatalf("SaveSource: %v", err)
	}
	// Initial sync populates 100 nodes + 100 secrets.
	if _, err := mgr.SyncSource(ctx, src.ID); err != nil {
		b.Fatalf("initial SyncSource: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := mgr.SyncSource(ctx, src.ID)
		if err != nil || res.TotalNodes != 100 {
			b.Fatalf("SyncSource: total=%d err=%v", res.TotalNodes, err)
		}
	}
}
