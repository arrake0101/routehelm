package vault

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON;`); err != nil {
		t.Fatalf("enable fk: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func testKey32() []byte {
	return []byte("0123456789abcdef0123456789abcdef")
}

func TestIsValidVaultRef(t *testing.T) {
	valid := []string{
		"vault://ssh/abc12345",
		"vault://providers/opencode_go-1",
		"vault://scripts/probe.token",
		"vault://generic/my-key_01",
	}
	for _, ref := range valid {
		if !IsValidVaultRef(ref) {
			t.Fatalf("expected valid ref %q", ref)
		}
	}

	invalid := []string{
		"",
		"cred_ssh_12345678",
		"vault://ssh/../secret",
		"vault://ssh/.hidden",
		"vault://unknown/abc",
		"vault://ssh/a/b",
		"vault://ssh/",
		"sk-plaintext-secret",
	}
	for _, ref := range invalid {
		if IsValidVaultRef(ref) {
			t.Fatalf("expected invalid ref %q", ref)
		}
	}
}

func TestBuildSafeHintUTF8(t *testing.T) {
	hint := BuildSafeHint(KindSSHPassword, "密码测试中文Abcd测试")
	if !utf8.ValidString(hint) {
		t.Fatalf("expected valid UTF-8 hint, got %q", hint)
	}
	if !strings.HasPrefix(hint, "****") {
		t.Fatalf("expected masked prefix, got %q", hint)
	}
	if hint != "****测试" {
		t.Fatalf("expected rune-sliced hint ****测试, got %q", hint)
	}
}

func TestVaultLifecycleRefsRotationBackup(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	v, err := OpenWithKey(db, testKey32())
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}

	meta, err := v.Store(ctx, ScopeSSH, "Tokyo Root", KindSSHPassword, SecretPayload{
		Secret:   "S3cr3tPass!99",
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if !strings.HasPrefix(meta.Ref, "vault://ssh/") {
		t.Fatalf("unexpected ref format: %s", meta.Ref)
	}
	if meta.Hint != "****99" {
		t.Fatalf("unexpected hint: %s", meta.Hint)
	}

	resolved, _, err := v.Resolve(ctx, meta.Ref)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Secret != "S3cr3tPass!99" {
		t.Fatalf("unexpected secret: %q", resolved.Secret)
	}

	// Bind reference and ensure Delete is blocked.
	if err := v.BindReference(ctx, meta.Ref, "host", "vps_1", "credRef"); err != nil {
		t.Fatalf("BindReference: %v", err)
	}
	if err := v.Delete(ctx, meta.Ref); !errors.Is(err, ErrCredentialInUse) {
		t.Fatalf("expected ErrCredentialInUse, got %v", err)
	}

	// Rotate credential preserves vault:// handle and updates secret.
	rotMeta, err := v.RotateCredential(ctx, meta.Ref, SecretPayload{Secret: "RotatedPass!77"})
	if err != nil {
		t.Fatalf("RotateCredential: %v", err)
	}
	if rotMeta.Ref != meta.Ref || rotMeta.Hint != "****77" {
		t.Fatalf("unexpected rotated meta: %+v", rotMeta)
	}
	resolved2, _, err := v.Resolve(ctx, meta.Ref)
	if err != nil || resolved2.Secret != "RotatedPass!77" {
		t.Fatalf("Resolve after rotate failed: %v %+v", err, resolved2)
	}

	// Settings scanner reference also blocks Delete.
	provMeta, err := v.Store(ctx, ScopeProviders, "OpenCode", KindLLMAPIKey, SecretPayload{Secret: "sk-live-secret-9999"})
	if err != nil {
		t.Fatalf("Store provider: %v", err)
	}
	v.SetSettingsRefScanner(func(_ context.Context) (map[string][]CredentialRefUsage, error) {
		return map[string][]CredentialRefUsage{
			provMeta.Ref: {{
				CredRef:   provMeta.Ref,
				OwnerType: "settings.provider",
				OwnerID:   "opencode-go",
				Field:     "agent.providers.opencode-go.secretRef",
			}},
		}, nil
	})
	if err := v.Delete(ctx, provMeta.Ref); !errors.Is(err, ErrCredentialInUse) {
		t.Fatalf("expected settings scanner to block delete, got %v", err)
	}

	// Store orphan and verify CleanupOrphans removes ONLY the orphan.
	orphan, err := v.Store(ctx, ScopeGeneric, "Orphan", KindGenericSecret, SecretPayload{Secret: "orphan-secret-1234"})
	if err != nil {
		t.Fatalf("Store orphan: %v", err)
	}
	cleaned, err := v.CleanupOrphans(ctx)
	if err != nil {
		t.Fatalf("CleanupOrphans: %v", err)
	}
	if len(cleaned) != 1 || cleaned[0] != orphan.Ref {
		t.Fatalf("expected only orphan %s cleaned, got %v", orphan.Ref, cleaned)
	}

	// Export & Import encrypted backup into a fresh Vault.
	blob, err := v.ExportEncryptedBackup(ctx, "backup-passphrase-123")
	if err != nil {
		t.Fatalf("ExportEncryptedBackup: %v", err)
	}
	db2 := openTestDB(t)
	v2, err := OpenWithKey(db2, testKey32())
	if err != nil {
		t.Fatalf("OpenWithKey v2: %v", err)
	}
	if _, err := v2.ImportEncryptedBackup(ctx, blob, "wrong-pass"); err == nil {
		t.Fatalf("expected wrong passphrase to fail")
	}
	n, err := v2.ImportEncryptedBackup(ctx, blob, "backup-passphrase-123")
	if err != nil || n != 2 {
		t.Fatalf("ImportEncryptedBackup got (%d, %v), want (2, nil)", n, err)
	}
	got, _, err := v2.Resolve(ctx, meta.Ref)
	if err != nil || got.Secret != "RotatedPass!77" {
		t.Fatalf("restored resolve failed: %v %+v", err, got)
	}

	// RotateMasterKey re-encrypts atomically; old key fails.
	keyPath := filepath.Join(t.TempDir(), "vault.key")
	if err := v.RotateMasterKey(ctx, keyPath); err != nil {
		t.Fatalf("RotateMasterKey: %v", err)
	}
	if v.keyVersion != 2 {
		t.Fatalf("expected keyVersion 2, got %d", v.keyVersion)
	}
	// Old static key cannot decrypt keyVersion 2 rows.
	oldVault, err := OpenWithKey(db, testKey32())
	if err != nil {
		t.Fatalf("open oldVault: %v", err)
	}
	if _, _, err := oldVault.Resolve(ctx, meta.Ref); err == nil {
		t.Fatalf("expected old key to fail decryption after RotateMasterKey")
	}
	// Current rotated vault decrypts cleanly.
	afterRot, _, err := v.Resolve(ctx, meta.Ref)
	if err != nil || afterRot.Secret != "RotatedPass!77" {
		t.Fatalf("rotated vault resolve failed: %v", err)
	}
}

func TestVault_BackupImportInvalidBase64AndDBSwapAndUnbind(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	v, err := OpenWithKey(db, testKey32())
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}

	meta, err := v.Store(ctx, ScopeSSH, "Swap Node", KindSSHPassword, SecretPayload{Secret: "SwapPass!23"})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if err := v.BindReference(ctx, meta.Ref, "host", "h-swap", "credRef"); err != nil {
		t.Fatalf("BindReference: %v", err)
	}
	if err := v.Delete(ctx, meta.Ref); !errors.Is(err, ErrCredentialInUse) {
		t.Fatalf("expected ErrCredentialInUse while bound, got %v", err)
	}

	b64, err := v.ExportEncryptedBackupBase64(ctx, "pass-xyz")
	if err != nil || b64 == "" {
		t.Fatalf("ExportEncryptedBackupBase64: %v", err)
	}

	// Malformed base64 & wrong passphrase both return ErrInvalidBackup
	if _, err := v.ImportEncryptedBackupBase64(ctx, "!not-valid-base64!", "pass-xyz"); !errors.Is(err, ErrInvalidBackup) {
		t.Fatalf("expected ErrInvalidBackup for bad base64, got %v", err)
	}
	if _, err := v.ImportEncryptedBackupBase64(ctx, b64, "wrong-pass"); !errors.Is(err, ErrInvalidBackup) {
		t.Fatalf("expected ErrInvalidBackup for wrong passphrase, got %v", err)
	}

	// Fresh DB + BeginDBSwap/EndDBSwap/SetDB + valid ImportEncryptedBackupBase64
	db2 := openTestDB(t)
	v2, err := OpenWithKey(db2, testKey32())
	if err != nil {
		t.Fatalf("OpenWithKey v2: %v", err)
	}
	n, err := v2.ImportEncryptedBackupBase64(ctx, b64, "pass-xyz")
	if err != nil || n != 1 {
		t.Fatalf("ImportEncryptedBackupBase64 got (%d, %v), want (1, nil)", n, err)
	}
	db3 := openTestDB(t)
	if err := EnsureSchema(db3); err != nil {
		t.Fatalf("EnsureSchema db3: %v", err)
	}
	v2.BeginDBSwap()
	v2.EndDBSwap(db3)
	v2.SetDB(db3)
	if _, err := v2.ImportEncryptedBackupBase64(ctx, b64, "pass-xyz"); err != nil {
		t.Fatalf("ImportEncryptedBackupBase64 after DB swap: %v", err)
	}

	// UnbindReference removes binding so Delete succeeds
	if err := v.UnbindReference(ctx, meta.Ref, "host", "h-swap", "credRef"); err != nil {
		t.Fatalf("UnbindReference: %v", err)
	}
	if err := v.Delete(ctx, meta.Ref); err != nil {
		t.Fatalf("Delete after UnbindReference failed: %v", err)
	}
}
