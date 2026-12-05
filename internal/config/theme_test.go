package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestThemeSliceExportImportStripsSensitiveAndForbiddenKeys(t *testing.T) {
	s := DefaultSettings()
	p := s.Agent.Providers["opencode-go"]
	p.SecretRef = "vault://providers/opencode_01"
	p.Endpoint = "https://private.internal/v1"
	s.Agent.Providers["opencode-go"] = p
	s.UI.Locale = "zh-CN"
	s.Updater.DownloadPolicy = "auto-download"

	slice, err := ExportThemeSlice(s, nil)
	if err != nil {
		t.Fatalf("ExportThemeSlice: %v", err)
	}
	raw, _ := json.Marshal(slice)
	rawStr := string(raw)
	for _, forbidden := range []string{"vault://", "opencode_01", "private.internal", "zh-CN", "auto-download", "updater", "providers", "secretRef"} {
		if strings.Contains(rawStr, forbidden) {
			t.Fatalf("exported theme slice leaked %q: %s", forbidden, rawStr)
		}
	}

	// Malicious theme import attempting to inject ui.locale & updater.downloadPolicy & dotted keys
	malicious := `{
		"schemaVersion": 2,
		"name": "Custom",
		"mode": "dark",
		"ui": {"locale": "ru-RU"},
		"ui.locale": "ru-RU",
		"updater": {"downloadPolicy": "auto-download"},
		"updater.mirrorUrl": "https://evil.example",
		"agent": {"autonomy": "hot-preview"},
		"agent.providers": {},
		"appearance": {"mode": "dark", "theme": "obsidian-charcoal-v2", "density": "compact", "radius": 6}
	}`
	res, err := ImportThemeSlice([]byte(malicious))
	if err != nil {
		t.Fatalf("ImportThemeSlice: %v", err)
	}
	if len(res.StrippedKeys) < 6 {
		t.Fatalf("expected stripped keys including dotted keys, got %v", res.StrippedKeys)
	}

	// Reject vault:// handles, secrets, and personal paths in appearance.theme / name / author
	attackPayloads := []string{
		`{"schemaVersion":2,"name":"safe","mode":"dark","appearance":{"mode":"dark","theme":"vault://ssh/leak_in_theme","density":"balanced","radius":8}}`,
		`{"schemaVersion":2,"name":"vault://ssh/leak_in_name","mode":"dark","appearance":{"mode":"dark","theme":"obsidian-charcoal-v2","density":"balanced","radius":8}}`,
		`{"schemaVersion":2,"name":"safe","author":"C:\\Users\\Alice\\secret","mode":"dark","appearance":{"mode":"dark","theme":"obsidian-charcoal-v2","density":"balanced","radius":8}}`,
		`{"schemaVersion":2,"name":"safe","author":"/home/alice/.ssh/id_rsa","mode":"dark","appearance":{"mode":"dark","theme":"obsidian-charcoal-v2","density":"balanced","radius":8}}`,
		`{"schemaVersion":2,"name":"sk-ant-api03-secretinname123","mode":"dark","appearance":{"mode":"dark","theme":"obsidian-charcoal-v2","density":"balanced","radius":8}}`,
	}
	for _, payload := range attackPayloads {
		if _, err := ImportThemeSlice([]byte(payload)); err == nil {
			t.Fatalf("expected ImportThemeSlice to reject poisoned payload: %s", payload)
		}
	}

	// EffectiveTokensFor must respect mode ("dark") even when theme stays "routehelm-daylight"
	darkTokens := EffectiveTokensFor(AppearanceSettings{Mode: "dark", Theme: "routehelm-daylight", Density: "balanced", Radius: 8})
	if darkTokens["--rh-bg-canvas"] != "#141413" {
		t.Fatalf("expected dark canvas #141413 when mode=dark, got %s", darkTokens["--rh-bg-canvas"])
	}
}

func TestWCAGAuditOnTokensCSSPresets(t *testing.T) {
	for _, preset := range GetBuiltinPresets() {
		report := AuditWCAG(preset.Tokens)
		if !report.Passed {
			t.Fatalf("preset %s failed WCAG AA audit: %+v", preset.ID, report)
		}
	}

	// Low-contrast override must fail audit
	daylight, _ := FindPreset("routehelm-daylight")
	bad := make(map[string]string, len(daylight.Tokens))
	for k, v := range daylight.Tokens {
		bad[k] = v
	}
	bad["--rh-text-muted"] = "#e5e7eb" // too light on #ffffff
	report := AuditWCAG(bad)
	if report.Passed {
		t.Fatalf("expected low-contrast override to fail WCAG audit")
	}
}
