package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	"routehelm/internal/vault"
)

func TestImportLegacyReadOnlySanitizesInvalidUTF8WithoutModifyingSource(t *testing.T) {
	ctx := context.Background()
	legDir := t.TempDir()
	legDBPath := filepath.Join(legDir, "legacy.db")

	legDB, err := sql.Open("sqlite", legDBPath)
	if err != nil {
		t.Fatalf("create legacy db: %v", err)
	}
	_, err = legDB.Exec(`
CREATE TABLE credentials (
	ref TEXT PRIMARY KEY,
	label TEXT NOT NULL,
	kind TEXT NOT NULL,
	hint BLOB NOT NULL,
	ciphertext BLOB NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE vps_assets (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	host TEXT NOT NULL,
	port INTEGER NOT NULL,
	username TEXT NOT NULL,
	auth_cred_ref TEXT NOT NULL,
	host_key_fp TEXT NOT NULL,
	provider TEXT NOT NULL,
	region TEXT NOT NULL,
	line_tags TEXT NOT NULL,
	role TEXT NOT NULL,
	monthly_bw_gb REAL NOT NULL,
	used_bw_gb REAL NOT NULL,
	expire_date TEXT NOT NULL,
	status TEXT NOT NULL,
	last_latency_ms INTEGER NOT NULL,
	system_snapshot TEXT NOT NULL,
	notes TEXT NOT NULL
);`)
	if err != nil {
		t.Fatalf("init legacy schema: %v", err)
	}

	// Encrypt dummy payload with AES-GCM (though no DPAPI file is supplied, row must be safely recorded locked & hint sanitized)
	block, _ := aes.NewCipher([]byte("0123456789abcdef0123456789abcdef"))
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	_, _ = io.ReadFull(rand.Reader, nonce)
	payloadBytes, _ := json.Marshal(vault.SecretPayload{Secret: "legacy-secret"})
	ct := append(nonce, gcm.Seal(nil, nonce, payloadBytes, []byte("cred_ssh_c651a57a|ssh_password"))...)

	badHint := []byte("****\xbd\x95")
	if _, err := legDB.Exec(`
INSERT INTO credentials (ref, label, kind, hint, ciphertext, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"cred_ssh_c651a57a", "Chat-Intercepted SSH Password", "ssh_password", badHint, ct, "2026-11-16T11:03:43Z", "2026-11-16T11:03:43Z"); err != nil {
		t.Fatalf("insert bad hint row: %v", err)
	}
	if _, err := legDB.Exec(`
INSERT INTO vps_assets (id, name, host, port, username, auth_cred_ref, host_key_fp, provider, region, line_tags, role, monthly_bw_gb, used_bw_gb, expire_date, status, last_latency_ms, system_snapshot, notes)
VALUES ('vps_1', 'SG-NAT', '13.212.174.74', 54098, 'root', 'cred_ssh_c651a57a', '', 'AWS', 'SG', '["NAT"]', 'entry', 192.0, 12.0, '2026-11-18', 'online', 35, '{}', 'test')`); err != nil {
		t.Fatalf("insert vps_asset: %v", err)
	}
	_ = legDB.Close()

	beforeBytes, err := os.ReadFile(legDBPath)
	if err != nil {
		t.Fatalf("read legacy db: %v", err)
	}
	beforeHash := sha256.Sum256(beforeBytes)

	v1Dir := t.TempDir()
	st, err := Open(filepath.Join(v1Dir, "v1.db"))
	if err != nil {
		t.Fatalf("Open v1 store: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}

	rep, err := ImportLegacyReadOnly(ctx, legDBPath, "", st, v)
	if err != nil {
		t.Fatalf("ImportLegacyReadOnly: %v", err)
	}
	if rep.SanitizedHints != 1 {
		t.Fatalf("expected SanitizedHints=1, got %d", rep.SanitizedHints)
	}
	if rep.HostsImported != 1 {
		t.Fatalf("expected HostsImported=1, got %d", rep.HostsImported)
	}
	if rep.CredentialsLocked != 1 {
		t.Fatalf("expected CredentialsLocked=1 (no DPAPI key passed), got %d", rep.CredentialsLocked)
	}

	// Idempotent second run
	rep2, err := ImportLegacyReadOnly(ctx, legDBPath, "", st, v)
	if err != nil || rep2.HostsImported != 1 {
		t.Fatalf("second ImportLegacyReadOnly failed: %+v %v", rep2, err)
	}
	hosts, err := st.ListHosts(ctx)
	if err != nil || len(hosts) != 1 || !utf8.ValidString(hosts[0].Name) {
		t.Fatalf("unexpected v1 hosts: %+v %v", hosts, err)
	}

	// Verify source directory has zero -wal/-shm files and identical SHA-256
	if _, err := os.Stat(legDBPath + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("legacy db -wal file was created!")
	}
	if _, err := os.Stat(legDBPath + "-shm"); !os.IsNotExist(err) {
		t.Fatalf("legacy db -shm file was created!")
	}
	afterBytes, _ := os.ReadFile(legDBPath)
	afterHash := sha256.Sum256(afterBytes)
	if hex.EncodeToString(beforeHash[:]) != hex.EncodeToString(afterHash[:]) {
		t.Fatalf("legacy db file was modified!")
	}
}

func TestImportLegacyNullColumns(t *testing.T) {
	ctx := context.Background()
	nullDir := t.TempDir()
	nullDBPath := filepath.Join(nullDir, "legacy_null.db")
	nullDB, err := sql.Open("sqlite", nullDBPath)
	if err != nil {
		t.Fatalf("open nullDB: %v", err)
	}
	_, err = nullDB.Exec(`
CREATE TABLE credentials (ref TEXT PRIMARY KEY, label TEXT, kind TEXT, hint BLOB, ciphertext BLOB);
CREATE TABLE vps_assets (id TEXT PRIMARY KEY, name TEXT, host TEXT, port INTEGER, username TEXT, auth_cred_ref TEXT, host_key_fp TEXT, provider TEXT, region TEXT, line_tags TEXT, role TEXT, monthly_bw_gb REAL, used_bw_gb REAL, expire_date TEXT, status TEXT, last_latency_ms INTEGER, system_snapshot TEXT, notes TEXT);
INSERT INTO credentials (ref, label, kind, hint, ciphertext) VALUES ('cred_ssh_null1', NULL, NULL, NULL, NULL);
INSERT INTO vps_assets (id, name, host, port, username, auth_cred_ref, host_key_fp, provider, region, line_tags, role, monthly_bw_gb, used_bw_gb, expire_date, status, last_latency_ms, system_snapshot, notes)
VALUES ('vps_null', 'Null-Node', '1.2.3.4', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
`)
	if err != nil {
		t.Fatalf("seed nullDB: %v", err)
	}
	_ = nullDB.Close()

	v1Dir := t.TempDir()
	st, err := Open(filepath.Join(v1Dir, "v1.db"))
	if err != nil {
		t.Fatalf("Open v1 store: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}
	rep, err := ImportLegacyReadOnly(ctx, nullDBPath, "", st, v)
	if err != nil || rep.HostsImported != 1 {
		t.Fatalf("ImportLegacyReadOnly with NULL columns failed: rep=%+v err=%v", rep, err)
	}
}
