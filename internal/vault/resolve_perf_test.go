package vault

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync/atomic"
	"testing"

	_ "modernc.org/sqlite"
)

func BenchmarkVaultResolve_WithScanners(b *testing.B) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(b.TempDir(), "vault.db"))
	if err != nil {
		b.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	v, err := OpenWithKey(db, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		b.Fatalf("OpenWithKey: %v", err)
	}
	meta, err := v.Store(ctx, ScopeSSH, "bench", KindSSHPassword, SecretPayload{Secret: "SuperSecretResolvePass999"})
	if err != nil {
		b.Fatalf("Store: %v", err)
	}

	// Simulate the 4 production RefScanners registered in app.NewDeps (settings + flow + subscription + proxy).
	var scannerCalls atomic.Int64
	for i := 0; i < 4; i++ {
		v.AddRefScanner(func(ctx context.Context) (map[string][]CredentialRefUsage, error) {
			scannerCalls.Add(1)
			// Realistic scanner cost: query SQLite table + build map.
			var n int
			_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM credentials`).Scan(&n)
			return map[string][]CredentialRefUsage{
				meta.Ref: {{CredRef: meta.Ref, OwnerType: "test", OwnerID: "1", Field: "cred"}},
			}, nil
		})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, _, err := v.Resolve(ctx, meta.Ref)
		if err != nil || p.Secret != "SuperSecretResolvePass999" {
			b.Fatalf("Resolve: err=%v", err)
		}
	}
}
