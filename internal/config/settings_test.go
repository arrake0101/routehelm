package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveHomePathsIsolation(t *testing.T) {
	custom := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", custom)

	paths, err := ResolveHomePaths()
	if err != nil {
		t.Fatalf("ResolveHomePaths: %v", err)
	}
	absCustom, _ := filepath.Abs(custom)
	if paths.HomeDir != absCustom {
		t.Fatalf("expected HomeDir=%s, got %s", absCustom, paths.HomeDir)
	}
	if strings.Contains(strings.ToLower(paths.DBPath), `\routehelm\data\`) {
		t.Fatalf("HomePaths leaked into workspace data/: %s", paths.DBPath)
	}
}

func TestSchemaValidationRejectsUnknownFieldsAndPlaintextSecrets(t *testing.T) {
	// Unknown field rejected
	rawUnknown := `{"$schema":"routehelm://schemas/settings.v1.json","unknownKey":123}`
	if _, err := ParseAndValidateJSON([]byte(rawUnknown)); err == nil {
		t.Fatalf("expected unknown field to be rejected")
	}

	// Plaintext API key in secretRef rejected
	s := DefaultSettings()
	p := s.Agent.Providers["opencode-go"]
	p.SecretRef = "sk-live-plaintext-key-123456"
	s.Agent.Providers["opencode-go"] = p
	if err := ValidateSettings(s); err == nil {
		t.Fatalf("expected plaintext secretRef to fail validation")
	}

	// Valid vault:// handle passes
	p.SecretRef = "vault://providers/opencode_01"
	s.Agent.Providers["opencode-go"] = p
	if err := ValidateSettings(s); err != nil {
		t.Fatalf("expected valid vault:// secretRef to pass, got %v", err)
	}

	// Invalid enum / range rejected
	s.Appearance.Radius = 99
	if err := ValidateSettings(s); err == nil {
		t.Fatalf("expected invalid radius=99 to fail")
	}
	s.Appearance.Radius = 8
	s.Terminal.FontSize = 40
	if err := ValidateSettings(s); err == nil {
		t.Fatalf("expected fontSize=40 to fail")
	}
}

func TestManagerCreatesDefaultSettingsOnFreshHome(t *testing.T) {
	paths, err := ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	mgr, err := NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := os.Stat(paths.SettingsPath); err != nil {
		t.Fatalf("expected settings.json created on disk: %v", err)
	}
	if mgr.Get().Updater.DownloadPolicy != "notify-only" {
		t.Fatalf("expected default notify-only downloadPolicy")
	}
}
