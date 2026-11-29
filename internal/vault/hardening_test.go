package vault

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestVaultDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "vault_test.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, dir
}

func TestEphemeralVaultIsolationCapAndZeroing(t *testing.T) {
	db, dir := openTestVaultDB(t)
	v, err := Open(db, filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatalf("vault.Open: %v", err)
	}

	ref, err := v.StoreEphemeral("EphemeralRootPass#2026!", 5*time.Minute, EphemeralMeta{
		SessionID:   "sess-A",
		ConnectorID: "conn-A",
		FieldPath:   "credentials.password",
	})
	if err != nil {
		t.Fatalf("StoreEphemeral: %v", err)
	}

	// Same session + same connector -> allowed
	sec, _, err := v.ResolveEphemeralScoped(ref, "sess-A", "conn-A", true)
	if err != nil || sec != "EphemeralRootPass#2026!" {
		t.Fatalf("expected same-scope resolve success, got %q (%v)", sec, err)
	}

	// Cross-session -> forbidden
	if _, err := v.CheckEphemeralScope(ref, "sess-B", "conn-A", true); !errors.Is(err, ErrEphemeralScopeForbidden) {
		t.Fatalf("expected ErrEphemeralScopeForbidden on cross-session, got %v", err)
	}
	if _, _, err := v.ResolveEphemeralScoped(ref, "sess-B", "conn-A", false); !errors.Is(err, ErrEphemeralScopeForbidden) {
		t.Fatalf("expected ErrEphemeralScopeForbidden on cross-session promotion, got %v", err)
	}

	// Cross-connector -> forbidden when requireConnector=true
	if _, _, err := v.ResolveEphemeralScoped(ref, "sess-A", "conn-B", true); !errors.Is(err, ErrEphemeralScopeForbidden) {
		t.Fatalf("expected ErrEphemeralScopeForbidden on cross-connector, got %v", err)
	}

	// Ephemeral secret must be scrubbed WITHOUT polluting persistent activeSecrets
	v.mu.RLock()
	persistentCount := len(v.activeSecrets)
	v.mu.RUnlock()
	if persistentCount != 0 {
		t.Fatalf("expected 0 persistent activeSecrets for ephemeral-only store, got %d", persistentCount)
	}
	if scrubbed := v.ScrubText("leaked EphemeralRootPass#2026! here"); strings.Contains(scrubbed, "EphemeralRootPass#2026!") {
		t.Fatalf("expected ephemeral secret scrubbed, got %q", scrubbed)
	}

	// Capacity cap & LRU eviction (> MaxEphemeralSlots)
	var firstRef string
	for i := 0; i < MaxEphemeralSlots+10; i++ {
		r, err := v.StoreEphemeral(fmt.Sprintf("EphCapSecret_%04d_XYZ", i), 5*time.Minute, EphemeralMeta{
			SessionID:   "sess-cap",
			ConnectorID: "conn-cap",
		})
		if err != nil {
			t.Fatalf("StoreEphemeral[%d]: %v", i, err)
		}
		if i == 0 {
			firstRef = r
		}
	}
	v.ephemeralMu.Lock()
	slotCount := len(v.ephemeralSlots)
	v.ephemeralMu.Unlock()
	if slotCount > MaxEphemeralSlots {
		t.Fatalf("expected slotCount <= %d, got %d", MaxEphemeralSlots, slotCount)
	}
	if _, err := v.PeekEphemeralMeta(firstRef); err == nil {
		t.Fatalf("expected oldest ephemeral slot %s evicted by LRU cap", firstRef)
	}
}

func TestScrubTextHardenedPatternsAndStreamScrubber(t *testing.T) {
	db, dir := openTestVaultDB(t)
	v, err := Open(db, filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatalf("vault.Open: %v", err)
	}
	if _, err := v.Store(context.Background(), ScopeGeneric, "Test", KindGenericSecret, SecretPayload{
		Secret: "SuperChunkedSecret_987654321",
	}); err != nil {
		t.Fatalf("Store: %v", err)
	}

	basicAuth := base64.StdEncoding.EncodeToString([]byte("admin:TopBasicPass99!"))
	samples := []struct {
		name      string
		input     string
		mustHide  string
	}{
		{"BasicAuth", "Authorization: Basic " + basicAuth, basicAuth},
		{"SetCookie", "Set-Cookie: session_id=abc123secretcookie999; HttpOnly", "abc123secretcookie999"},
		{"Cookie", "Cookie: sid=mysecretcookieval888; theme=dark", "mysecretcookieval888"},
		{"PassShort", "pass: MyShortPass123", "MyShortPass123"},
		{"ChineseKey", "秘钥: cn_secret_val_445566", "cn_secret_val_445566"},
		{"PostgresDSN", "dsn=postgres://appuser:PgSecret#99@db.example.com:5432/prod", "PgSecret#99"},
		{"RedisEmptyUserDSN", "redis://:RedisAuthPass77@cache.example.com:6379/0", "RedisAuthPass77"},
		{"DoubleEscapedJSON", `payload="{\"password\":\"EscapedPass_778899\"}"`, "EscapedPass_778899"},
	}
	for _, tc := range samples {
		got := v.ScrubText(tc.input)
		if strings.Contains(got, tc.mustHide) {
			t.Errorf("%s: leaked %q in %q", tc.name, tc.mustHide, got)
		}
	}

	// Token-boundary IsSensitiveFieldName checks
	for _, sensitive := range []string{"root_password", "access_token", "refresh_token", "client_secret", "cookie", "set-cookie", "db_passwd"} {
		if !IsSensitiveFieldName(sensitive) {
			t.Errorf("expected IsSensitiveFieldName(%q) == true", sensitive)
		}
	}
	for _, safe := range []string{"patchToken", "approvalToken", "tokenUsageJson", "secretRef", "authMode", "secretPaths", "hostKeyFp"} {
		if IsSensitiveFieldName(safe) {
			t.Errorf("expected IsSensitiveFieldName(%q) == false", safe)
		}
	}

	// StreamScrubber catches secrets split across multiple SSE chunks AND preserves UTF-8 CJK!
	ss := NewStreamScrubber(v)
	chunks := []string{
		"你好，结果是 SuperChun",
		"kedSecret_987",
		"654321 已经处理完成！",
	}
	var out strings.Builder
	for _, ch := range chunks {
		out.WriteString(ss.Push(ch))
	}
	out.WriteString(ss.Flush())
	final := out.String()
	if strings.Contains(final, "SuperChunkedSecret_987654321") {
		t.Fatalf("StreamScrubber leaked chunk-split secret: %q", final)
	}
	if !strings.Contains(final, RedactedPlaceholder) || !strings.Contains(final, "你好") || !strings.Contains(final, "已经处理完成！") {
		t.Fatalf("StreamScrubber corrupted surrounding UTF-8 text: %q", final)
	}
}

func TestRotateMasterKeyCrashRecovery(t *testing.T) {
	db, dir := openTestVaultDB(t)
	keyPath := filepath.Join(dir, "vault.key")
	v, err := Open(db, keyPath)
	if err != nil {
		t.Fatalf("vault.Open: %v", err)
	}
	ctx := context.Background()
	meta, err := v.Store(ctx, ScopeSSH, "CrashTest", KindSSHPassword, SecretPayload{
		Secret: "RotateSurvivePass!2026",
	})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}

	// Save copy of v1 key before rotating
	oldKeyBytes, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read v1 key: %v", err)
	}

	if err := v.RotateMasterKey(ctx, keyPath); err != nil {
		t.Fatalf("RotateMasterKey: %v", err)
	}
	if v.keyVersion != 2 {
		t.Fatalf("expected keyVersion 2 after rotation, got %d", v.keyVersion)
	}
	newKeyBytes, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read v2 key: %v", err)
	}

	// Simulate crash right after SQLite commit BEFORE rename completed:
	// vault.key still has v1 key, vault.key.pending has v2 key.
	if err := os.WriteFile(keyPath, oldKeyBytes, 0o600); err != nil {
		t.Fatalf("restore v1 key: %v", err)
	}
	if err := os.WriteFile(keyPath+".pending", newKeyBytes, 0o600); err != nil {
		t.Fatalf("write pending v2 key: %v", err)
	}

	recovered, err := Open(db, keyPath)
	if err != nil {
		t.Fatalf("Open crash recovery failed: %v", err)
	}
	dec, _, err := recovered.Resolve(ctx, meta.Ref)
	if err != nil || dec.Secret != "RotateSurvivePass!2026" {
		t.Fatalf("expected recovered secret after pending key recovery, got %q (%v)", dec.Secret, err)
	}
	if _, err := os.Stat(keyPath + ".pending"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected vault.key.pending cleaned up after recovery, stat err=%v", err)
	}
}

func TestProbeScopePreservedByStoreAndScrub(t *testing.T) {
	db, dir := openTestVaultDB(t)
	v, err := Open(db, filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatalf("vault.Open: %v", err)
	}
	meta, err := v.Store(context.Background(), ScopeProbe, "Komari Probe", KindProbeSecret, SecretPayload{
		Secret: "komari_probe_secret_998877",
	})
	if err != nil {
		t.Fatalf("Store ScopeProbe: %v", err)
	}
	if !strings.HasPrefix(meta.Ref, "vault://probe/") {
		t.Fatalf("expected vault://probe/ ref for ScopeProbe, got %q", meta.Ref)
	}
	text := fmt.Sprintf("token=%s secretRef=%q raw=komari_probe_secret_998877", meta.Ref, meta.Ref)
	scrubbed := v.ScrubText(text)
	if strings.Contains(scrubbed, "komari_probe_secret_998877") {
		t.Fatalf("ScrubText leaked probe secret: %q", scrubbed)
	}
	if !strings.Contains(scrubbed, meta.Ref) {
		t.Fatalf("ScrubText redacted valid vault://probe/ handle %q: %q", meta.Ref, scrubbed)
	}
}
