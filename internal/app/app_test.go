package app

import (
	"context"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

func TestLogBusScrubsVaultSecretsOnPublish(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	meta, err := deps.VaultSvc.StoreCredential(StoreCredentialInput{
		Scope:  vault.ScopeSSH,
		Label:  "LogBus Test Key",
		Kind:   vault.KindSSHPassword,
		Secret: "UltraSecretLogTest999!",
	})
	if err != nil {
		t.Fatalf("StoreCredential: %v", err)
	}

	ch, unsub := deps.Logs.Subscribe()
	defer unsub()

	entry := deps.Logs.Publish(CategoryAlert, "error", "ssh.test", "connect failed using "+meta.Ref+" secret=UltraSecretLogTest999!", map[string]any{
		"password": "UltraSecretLogTest999!",
		"credRef":  meta.Ref,
	})

	if strings.Contains(entry.Message, "UltraSecretLogTest999!") {
		t.Fatalf("LogEntry message leaked secret: %s", entry.Message)
	}
	if !strings.Contains(entry.Message, meta.Ref) {
		t.Fatalf("LogEntry message stripped vault:// handle: %s", entry.Message)
	}
	if entry.Meta["password"] != vault.RedactedPlaceholder {
		t.Fatalf("LogEntry meta password not redacted: %+v", entry.Meta)
	}

	got := <-ch
	if strings.Contains(got.Message, "UltraSecretLogTest999!") {
		t.Fatalf("SSE/sub LogEntry leaked secret: %s", got.Message)
	}

	listed := deps.LogSvc.ListLogs("alert", "connect failed", 10)
	if len(listed) != 1 {
		t.Fatalf("expected 1 alert log, got %d", len(listed))
	}

	// Verify LogBus.Publish also scrubs entry.Source
	srcEntry := deps.Logs.Publish(CategoryAlert, "warn", "sk-ant-api03-secretinsource999", "ping", nil)
	if strings.Contains(srcEntry.Source, "secretinsource999") {
		t.Fatalf("LogEntry source leaked secret: %s", srcEntry.Source)
	}
	_ = context.Background()
}
