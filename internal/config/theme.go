package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"

	"strconv"
	"strings"

	"routehelm/internal/lazyre"
	"routehelm/internal/vault"
)

type ThemePreset struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Mode        string            `json:"mode"` // "light" | "dark"
	Description string            `json:"description"`
	Tokens      map[string]string `json:"tokens"`
	Terminal    TerminalPalette   `json:"terminal"`
}

type ThemeSlice struct {
	SchemaVersion   int                `json:"schemaVersion"`
	Name            string             `json:"name"`
	Author          string             `json:"author,omitempty"`
	Mode            string             `json:"mode"`
	Appearance      AppearanceSettings `json:"appearance"`
	TerminalPalette TerminalPalette    `json:"terminalPalette"`
}

type ThemeImportResult struct {
	Slice        ThemeSlice `json:"slice"`
	StrippedKeys []string   `json:"strippedKeys,omitempty"`
	Audit        WCAGReport `json:"audit"`
}

type WCAGPairResult struct {
	Name       string  `json:"name"`
	Foreground string  `json:"foreground"`
	Background string  `json:"background"`
	Ratio      float64 `json:"ratio"`
	PassAA     bool    `json:"passAA"`
}

type WCAGReport struct {
	Passed   bool             `json:"passed"`
	MinRatio float64          `json:"minRatio"`
	Pairs    []WCAGPairResult `json:"pairs"`
}

// GetBuiltinPresets returns the authoritative Wave 0 .spec/tokens.css presets.
func GetBuiltinPresets() []ThemePreset {
	return []ThemePreset{
		{
			ID:          "routehelm-daylight",
			Name:        "航舵晨光 (Daylight)",
			Mode:        "light",
			Description: "High-contrast light workbench theme from .spec/tokens.css",
			Tokens: map[string]string{
				"--rh-bg-canvas":       "#f8f8f6",
				"--rh-bg-surface":      "#ffffff",
				"--rh-bg-subtle":       "#f1f1ee",
				"--rh-bg-muted":        "#e8e8e3",
				"--rh-bg-input":        "#ffffff",
				"--rh-bg-terminal":     "#161614",
				"--rh-border-subtle":   "#e5e5e0",
				"--rh-border-default":  "#d6d6cf",
				"--rh-border-strong":   "#b8b8ae",
				"--rh-text-primary":    "#1d1d1b",
				"--rh-text-secondary":  "#52524d",
				"--rh-text-muted":      "#666660",
				"--rh-text-on-primary": "#ffffff",
				"--rh-primary":         "#2b2b28",
				"--rh-brand-text":      "#1f4e5f",
				"--rh-success":         "#166534",
				"--rh-warning":         "#92400e",
				"--rh-danger":          "#9f1239",
				"--rh-agent":           "#3a3a36",
				"--rh-agent-text":      "#33332f",
				"--rh-node-scope":      "#1f5e59",
				"--rh-term-fg":         "#e6e6e1",
			},
			Terminal: TerminalPalette{
				Background:          "#161614",
				Foreground:          "#e6e6e1",
				Cursor:              "#7dd3fc",
				SelectionBackground: "#2f3d4a",
			},
		},
		{
			ID:          "obsidian-charcoal-v2",
			Name:        "Obsidian Charcoal v2",
			Mode:        "dark",
			Description: "Obsidian charcoal dark theme from .spec/tokens.css",
			Tokens: map[string]string{
				"--rh-bg-canvas":       "#141413",
				"--rh-bg-surface":      "#1b1b19",
				"--rh-bg-subtle":       "#22221f",
				"--rh-bg-muted":        "#2b2b27",
				"--rh-bg-input":        "#161615",
				"--rh-bg-terminal":     "#10100f",
				"--rh-border-subtle":   "#2a2a26",
				"--rh-border-default":  "#383833",
				"--rh-border-strong":   "#4f4f48",
				"--rh-text-primary":    "#ecece8",
				"--rh-text-secondary":  "#b8b8b0",
				"--rh-text-muted":      "#92928a",
				"--rh-text-on-primary": "#ffffff",
				"--rh-primary":         "#2c586e",
				"--rh-brand-text":      "#9ec5d6",
				"--rh-success":         "#4ade80",
				"--rh-warning":         "#fbbf24",
				"--rh-danger":          "#f87171",
				"--rh-agent":           "#3a3a36",
				"--rh-agent-text":      "#d4d4cc",
				"--rh-node-scope":      "#5eead4",
				"--rh-term-fg":         "#e6e6e1",
			},
			Terminal: TerminalPalette{
				Background:          "#10100f",
				Foreground:          "#e6e6e1",
				Cursor:              "#7dd3fc",
				SelectionBackground: "#2f3d4a",
			},
		},
	}
}

func FindPreset(id string) (ThemePreset, bool) {
	for _, p := range GetBuiltinPresets() {
		if p.ID == id {
			return p, true
		}
	}
	return ThemePreset{}, false
}

// ExportThemeSlice exports ONLY appearance + terminal palette, strictly stripping secrets,
// endpoints, personal paths, ui.locale, export.*, workflow.*, and updater.*.
func ExportThemeSlice(s Settings, v *vault.Vault) (ThemeSlice, error) {
	overrides := make(map[string]string, len(s.Appearance.Overrides))
	for k, val := range s.Appearance.Overrides {
		if strings.HasPrefix(k, "--rh-") && IsValidCSSColor(val) {
			overrides[k] = val
		}
	}
	slice := ThemeSlice{
		SchemaVersion: 2,
		Name:          s.Appearance.Theme,
		Mode:          s.Appearance.Mode,
		Appearance: AppearanceSettings{
			Mode:      s.Appearance.Mode,
			Theme:     s.Appearance.Theme,
			Density:   s.Appearance.Density,
			Radius:    s.Appearance.Radius,
			Overrides: overrides,
		},
		TerminalPalette: s.Terminal.Palette,
	}
	raw, err := json.Marshal(slice)
	if err != nil {
		return ThemeSlice{}, err
	}
	if v != nil {
		scrubbed := v.ScrubText(string(raw))
		if scrubbed != string(raw) {
			return ThemeSlice{}, errors.New("theme slice export aborted: potential secret detected")
		}
	}
	if strings.Contains(string(raw), "vault://") {
		return ThemeSlice{}, errors.New("theme slice export must never contain vault:// references")
	}
	return slice, nil
}

// ImportThemeSlice parses a v2 theme slice (or v1 legacy active-theme.json),
// stripping any injected forbidden keys (ui, agent, updater, workflow, export, vault, paths).
func ImportThemeSlice(raw []byte) (ThemeImportResult, error) {
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return ThemeImportResult{}, fmt.Errorf("parse theme slice json: %w", err)
	}

	// Detect legacy schemaVersion == 1 (data/themes/active-theme.json)
	if ver, ok := rawMap["schemaVersion"].(float64); ok && int(ver) == 1 {
		return importLegacyThemeMap(rawMap)
	}

	forbidden := map[string]bool{
		"ui": true, "agent": true, "updater": true, "workflow": true, "export": true,
		"vault": true, "paths": true, "providers": true, "secretRef": true, "endpoint": true,
	}
	forbiddenPrefixes := []string{"ui.", "agent.", "updater.", "workflow.", "export.", "vault.", "paths.", "providers."}
	stripped := make([]string, 0)
	for key := range rawMap {
		isForbidden := forbidden[key]
		if !isForbidden {
			for _, pref := range forbiddenPrefixes {
				if strings.HasPrefix(key, pref) {
					isForbidden = true
					break
				}
			}
		}
		if isForbidden {
			stripped = append(stripped, key)
			delete(rawMap, key)
		}
	}
	if appObj, ok := rawMap["appearance"].(map[string]any); ok {
		for _, fk := range []string{"secretRef", "endpoint", "locale", "updater"} {
			if _, exists := appObj[fk]; exists {
				stripped = append(stripped, "appearance."+fk)
				delete(appObj, fk)
			}
		}
	}

	cleanBytes, err := json.Marshal(rawMap)
	if err != nil {
		return ThemeImportResult{}, err
	}
	var slice ThemeSlice
	if err := json.Unmarshal(cleanBytes, &slice); err != nil {
		return ThemeImportResult{}, fmt.Errorf("decode sanitized theme slice: %w", err)
	}
	if err := validateSafeThemeText("name", slice.Name); err != nil {
		return ThemeImportResult{}, err
	}
	if err := validateSafeThemeText("author", slice.Author); err != nil {
		return ThemeImportResult{}, err
	}
	if err := validateSafeThemeText("appearance.theme", slice.Appearance.Theme); err != nil {
		return ThemeImportResult{}, err
	}
	if slice.Appearance.Mode == "" {
		slice.Appearance.Mode = slice.Mode
	}
	if slice.Appearance.Mode == "" {
		slice.Appearance.Mode = "light"
	}
	if slice.Appearance.Theme == "" {
		if slice.Name != "" {
			slice.Appearance.Theme = slice.Name
		} else {
			slice.Appearance.Theme = "routehelm-daylight"
		}
	}
	if err := validateSafeThemeText("appearance.theme", slice.Appearance.Theme); err != nil {
		return ThemeImportResult{}, err
	}
	if slice.Appearance.Density == "" {
		slice.Appearance.Density = "balanced"
	}
	if slice.Appearance.Radius == 0 {
		slice.Appearance.Radius = 8
	}
	for k, val := range slice.Appearance.Overrides {
		if !strings.HasPrefix(k, "--rh-") || !IsValidCSSColor(val) {
			return ThemeImportResult{}, &ValidationError{
				Path:    "appearance.overrides." + k,
				Code:    "invalid_theme_override",
				Message: fmt.Sprintf("invalid theme override %q: %q", k, val),
			}
		}
	}

	tokens := EffectiveTokensFor(slice.Appearance)
	report := AuditWCAG(tokens)
	return ThemeImportResult{
		Slice:        slice,
		StrippedKeys: stripped,
		Audit:        report,
	}, nil
}

// ImportLegacyActiveTheme reads data/themes/active-theme.json in read-only mode.
func ImportLegacyActiveTheme(path string) (ThemeImportResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ThemeImportResult{}, err
	}
	return ImportThemeSlice(raw)
}

func importLegacyThemeMap(rawMap map[string]any) (ThemeImportResult, error) {
	name, _ := rawMap["name"].(string)
	if name == "" {
		name, _ = rawMap["id"].(string)
	}
	if name == "" {
		name = "routehelm-daylight"
	}
	if err := validateSafeThemeText("name", name); err != nil {
		return ThemeImportResult{}, err
	}
	mode := "light"
	themeID := "routehelm-daylight"
	if m, _ := rawMap["mode"].(string); m == "dark" {
		mode = "dark"
		themeID = "obsidian-charcoal-v2"
	}
	overrides := make(map[string]string)
	if colors, ok := rawMap["colors"].(map[string]any); ok {
		mapping := map[string]string{
			"bgCanvas":      "--rh-bg-canvas",
			"bgSurface":     "--rh-bg-surface",
			"bgSubtle":      "--rh-bg-subtle",
			"bgMuted":       "--rh-bg-muted",
			"borderDefault": "--rh-border-default",
			"textPrimary":   "--rh-text-primary",
			"textSecondary": "--rh-text-secondary",
			"textMuted":     "--rh-text-muted",
			"primary":       "--rh-primary",
			"success":       "--rh-success",
			"warning":       "--rh-warning",
			"danger":        "--rh-danger",
		}
		for srcKey, dstVar := range mapping {
			if v, ok := colors[srcKey].(string); ok && IsValidCSSColor(v) {
				overrides[dstVar] = v
			}
		}
	}
	slice := ThemeSlice{
		SchemaVersion: 2,
		Name:          name,
		Mode:          mode,
		Appearance: AppearanceSettings{
			Mode:      mode,
			Theme:     themeID,
			Density:   "balanced",
			Radius:    8,
			Overrides: overrides,
		},
		TerminalPalette: DefaultSettings().Terminal.Palette,
	}
	tokens := EffectiveTokensFor(slice.Appearance)
	return ThemeImportResult{
		Slice: slice,
		Audit: AuditWCAG(tokens),
	}, nil
}

func EffectiveTokensFor(app AppearanceSettings) map[string]string {
	effectiveMode := strings.TrimSpace(app.Mode)
	if effectiveMode != "light" && effectiveMode != "dark" {
		effectiveMode = ""
	}
	presetID := "routehelm-daylight"
	if effectiveMode == "dark" || (effectiveMode == "" && app.Theme == "obsidian-charcoal-v2") {
		presetID = "obsidian-charcoal-v2"
	}
	if p, ok := FindPreset(app.Theme); ok {
		if effectiveMode == "" || p.Mode == effectiveMode {
			presetID = p.ID
		}
	}
	preset, _ := FindPreset(presetID)
	out := make(map[string]string, len(preset.Tokens))
	for k, v := range preset.Tokens {
		out[k] = v
	}
	for k, v := range app.Overrides {
		out[k] = v
	}
	return out
}

// AuditWCAG verifies critical text/surface pairs against WCAG 2.1 AA (>= 4.5:1).
func AuditWCAG(tokens map[string]string) WCAGReport {
	pairs := []struct {
		name string
		fg   string
		bg   string
	}{
		{"text-primary/bg-canvas", "--rh-text-primary", "--rh-bg-canvas"},
		{"text-primary/bg-surface", "--rh-text-primary", "--rh-bg-surface"},
		{"text-secondary/bg-surface", "--rh-text-secondary", "--rh-bg-surface"},
		{"text-muted/bg-surface", "--rh-text-muted", "--rh-bg-surface"},
		{"text-on-primary/primary", "--rh-text-on-primary", "--rh-primary"},
		{"brand-text/bg-surface", "--rh-brand-text", "--rh-bg-surface"},
		{"success/bg-surface", "--rh-success", "--rh-bg-surface"},
		{"warning/bg-surface", "--rh-warning", "--rh-bg-surface"},
		{"danger/bg-surface", "--rh-danger", "--rh-bg-surface"},
		{"agent-text/bg-surface", "--rh-agent-text", "--rh-bg-surface"},
		{"term-fg/bg-terminal", "--rh-term-fg", "--rh-bg-terminal"},
	}

	report := WCAGReport{
		Passed:   true,
		MinRatio: 21.0,
		Pairs:    make([]WCAGPairResult, 0, len(pairs)),
	}
	for _, p := range pairs {
		fgStr := tokens[p.fg]
		bgStr := tokens[p.bg]
		ratio := ContrastRatio(fgStr, bgStr)
		pass := ratio >= 4.5
		if !pass {
			report.Passed = false
		}
		if ratio < report.MinRatio {
			report.MinRatio = ratio
		}
		report.Pairs = append(report.Pairs, WCAGPairResult{
			Name:       p.name,
			Foreground: fgStr,
			Background: bgStr,
			Ratio:      math.Round(ratio*100) / 100,
			PassAA:     pass,
		})
	}
	return report
}

type rgba struct {
	r, g, b, a float64
}

var reRGBA = lazyre.Regexp{Pattern: `^rgba?\(\s*(\d{1,3})\s*,\s*(\d{1,3})\s*,\s*(\d{1,3})(?:\s*,\s*(0|1|0?\.\d+))?\s*\)$`}

func parseColor(s string) (rgba, bool) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") {
		hexStr := s[1:]
		switch len(hexStr) {
		case 3:
			r, e1 := strconv.ParseUint(strings.Repeat(hexStr[0:1], 2), 16, 8)
			g, e2 := strconv.ParseUint(strings.Repeat(hexStr[1:2], 2), 16, 8)
			b, e3 := strconv.ParseUint(strings.Repeat(hexStr[2:3], 2), 16, 8)
			if e1 != nil || e2 != nil || e3 != nil {
				return rgba{}, false
			}
			return rgba{float64(r), float64(g), float64(b), 1}, true
		case 6, 8:
			r, e1 := strconv.ParseUint(hexStr[0:2], 16, 8)
			g, e2 := strconv.ParseUint(hexStr[2:4], 16, 8)
			b, e3 := strconv.ParseUint(hexStr[4:6], 16, 8)
			if e1 != nil || e2 != nil || e3 != nil {
				return rgba{}, false
			}
			a := 1.0
			if len(hexStr) == 8 {
				av, e4 := strconv.ParseUint(hexStr[6:8], 16, 8)
				if e4 != nil {
					return rgba{}, false
				}
				a = float64(av) / 255.0
			}
			return rgba{float64(r), float64(g), float64(b), a}, true
		}
		return rgba{}, false
	}
	m := reRGBA.FindStringSubmatch(s)
	if len(m) >= 4 {
		r, _ := strconv.ParseFloat(m[1], 64)
		g, _ := strconv.ParseFloat(m[2], 64)
		b, _ := strconv.ParseFloat(m[3], 64)
		a := 1.0
		if len(m) >= 5 && m[4] != "" {
			a, _ = strconv.ParseFloat(m[4], 64)
		}
		return rgba{r, g, b, a}, true
	}
	return rgba{}, false
}

func compositeOver(fg, bg rgba) rgba {
	a := fg.a + bg.a*(1-fg.a)
	if a == 0 {
		return rgba{0, 0, 0, 0}
	}
	return rgba{
		r: (fg.r*fg.a + bg.r*bg.a*(1-fg.a)) / a,
		g: (fg.g*fg.a + bg.g*bg.a*(1-fg.a)) / a,
		b: (fg.b*fg.a + bg.b*bg.a*(1-fg.a)) / a,
		a: a,
	}
}

func relLuminance(c rgba) float64 {
	conv := func(v float64) float64 {
		srgb := v / 255.0
		if srgb <= 0.03928 {
			return srgb / 12.92
		}
		return math.Pow((srgb+0.055)/1.055, 2.4)
	}
	return 0.2126*conv(c.r) + 0.7152*conv(c.g) + 0.0722*conv(c.b)
}

func ContrastRatio(fgStr, bgStr string) float64 {
	fg, ok1 := parseColor(fgStr)
	bg, ok2 := parseColor(bgStr)
	if !ok1 || !ok2 {
		return 1.0
	}
	if bg.a < 1 {
		bg = compositeOver(bg, rgba{255, 255, 255, 1})
	}
	if fg.a < 1 {
		fg = compositeOver(fg, bg)
	}
	l1 := relLuminance(fg)
	l2 := relLuminance(bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}
