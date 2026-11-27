package store

import (
	"context"
	"path/filepath"
	"testing"

	"routehelm/internal/vault"
)

func TestStoreMigrationsAndForeignKeys(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "routehelm.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	// Verify WAL mode and foreign_keys=ON
	var journalMode string
	if err := st.DB().QueryRow(`PRAGMA journal_mode;`).Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("expected journal_mode=wal, got %q", journalMode)
	}

	var fk int
	if err := st.DB().QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("expected foreign_keys=1, got (%d, %v)", fk, err)
	}

	// Migration idempotency: re-open same DB.
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-open store: %v", err)
	}
	_ = st2.Close()

	// ON DELETE RESTRICT enforces credential_refs integrity at SQLite level.
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}
	meta, err := v.Store(ctx, vault.ScopeSSH, "Node 1", vault.KindSSHPassword, vault.SecretPayload{Secret: "pw-12345"})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if err := v.BindReference(ctx, meta.Ref, "host", "h1", "credRef"); err != nil {
		t.Fatalf("BindReference: %v", err)
	}
	if _, err := st.DB().Exec(`DELETE FROM credentials WHERE ref = ?`, meta.Ref); err == nil {
		t.Fatalf("expected SQLite ON DELETE RESTRICT to block direct credential delete")
	}

	if err := st.SetKV(ctx, "boot", "ok"); err != nil {
		t.Fatalf("SetKV: %v", err)
	}
	got, err := st.GetKV(ctx, "boot")
	if err != nil || got != "ok" {
		t.Fatalf("GetKV got (%q, %v)", got, err)
	}
}
