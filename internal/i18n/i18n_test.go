package i18n

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinParityAndExternalFallback(t *testing.T) {
	locDir := t.TempDir()
	// Valid partial external pack ja-JP.json + malformed broken.json
	if err := os.WriteFile(filepath.Join(locDir, "ja-JP.json"), []byte(`{
		"_meta.name": "日本語",
		"core.shell.nav.hosts": "ホスト"
	}`), 0o600); err != nil {
		t.Fatalf("write ja-JP: %v", err)
	}
	if err := os.WriteFile(filepath.Join(locDir, "broken.json"), []byte(`{bad json`), 0o600); err != nil {
		t.Fatalf("write broken.json: %v", err)
	}

	var warnings []string
	eng, err := NewEngine(locDir, func(msg string) {
		warnings = append(warnings, msg)
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning for broken.json, got %v", warnings)
	}

	enCat := eng.Catalog("en-US")
	zhCat := eng.Catalog("zh-CN")
	if len(enCat) == 0 || len(enCat) != len(zhCat) {
		t.Fatalf("expected 100%% parity between en-US (%d) and zh-CN (%d)", len(enCat), len(zhCat))
	}
	for k := range enCat {
		if strings.TrimSpace(zhCat[k]) == "" {
			t.Fatalf("missing zh-CN key %q", k)
		}
	}

	// External ja-JP override + en-US fallback for missing keys
	if got := eng.T("ja-JP", "core.shell.nav.hosts"); got != "ホスト" {
		t.Fatalf("expected ja-JP override, got %q", got)
	}
	if got := eng.T("ja-JP", "core.settings.title"); got != "Settings" {
		t.Fatalf("expected en-US fallback for missing ja-JP key, got %q", got)
	}

	// Verify ListLocales reports ja-JP partial coverage and broken invalid
	locales := eng.ListLocales()
	var foundJP, foundBroken bool
	for _, info := range locales {
		if info.Code == "ja-JP" {
			foundJP = true
			if !info.Valid || info.Coverage <= 0 || info.Coverage >= 100 {
				t.Fatalf("unexpected ja-JP coverage info: %+v", info)
			}
		}
		if info.Code == "broken" {
			foundBroken = true
			if info.Valid {
				t.Fatalf("expected broken.json Valid=false")
			}
		}
	}
	if !foundJP || !foundBroken {
		t.Fatalf("missing expected locale entries: %+v", locales)
	}
}

func TestASCIIInvariantAndBuiltinLocaleParity(t *testing.T) {
	eng, err := NewEngine(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	uiLocale := eng.ResolveEffectiveUILocale("zh-CN", "zh-CN")
	if uiLocale != "zh-CN" {
		t.Fatalf("expected zh-CN uiLocale, got %q", uiLocale)
	}

	zhCat := eng.builtin["zh-CN"]
	enCat := eng.builtin["en-US"]
	if len(zhCat) != len(enCat) {
		t.Fatalf("zh-CN (%d) and en-US (%d) key count mismatch", len(zhCat), len(enCat))
	}
	for k := range zhCat {
		if _, ok := enCat[k]; !ok {
			t.Fatalf("key %q present in zh-CN but missing in en-US", k)
		}
	}
	for _, dropped := range []string{"export.refund.header", "host.overview.refundTitle", "core.i18n.refundLocale"} {
		if _, ok := zhCat[dropped]; ok {
			t.Fatalf("dropped refund key %q still present in zh-CN", dropped)
		}
		if _, ok := enCat[dropped]; ok {
			t.Fatalf("dropped refund key %q still present in en-US", dropped)
		}
	}

	if !IsPureASCII("vault://ssh/abc12345\n--- settings.json\n+++ settings.json") {
		t.Fatalf("expected pure ASCII to pass")
	}
	if IsPureASCII("status: 正常") {
		t.Fatalf("expected CJK rune to fail IsPureASCII")
	}
	if err := ValidateASCIIInvariant("mono", "error: 中文不可混入"); err == nil {
		t.Fatalf("expected ValidateASCIIInvariant error on CJK")
	}
}
