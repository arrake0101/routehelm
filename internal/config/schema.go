package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"routehelm/internal/vault"
)

type ValidationError struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("settings validation error [%s] at %s: %s", e.Code, e.Path, e.Message)
}

var (
	reHexColor      = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	reRGBAColor     = regexp.MustCompile(`^rgba?\(\s*\d{1,3}\s*,\s*\d{1,3}\s*,\s*\d{1,3}(?:\s*,\s*(?:0|1|0?\.\d+))?\s*\)$`)
	reWinDrivePath  = regexp.MustCompile(`(?i)(?:^|[\s"'=])[a-z]:[\\/]`)
	reUNCPath       = regexp.MustCompile(`\\\\[a-zA-Z0-9_.-]+\\`)
	reUnixHomePath  = regexp.MustCompile(`(?i)(?:^|[\s"'=])/(?:Users|home)/[^\s/]+`)
)

func ParseAndValidateJSON(raw []byte) (Settings, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Settings{}, &ValidationError{Path: "$", Code: "empty_json", Message: "settings.json cannot be empty"}
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()

	var s Settings
	if err := dec.Decode(&s); err != nil {
		return Settings{}, &ValidationError{Path: "$", Code: "invalid_json_schema", Message: err.Error()}
	}
	if dec.More() {
		return Settings{}, &ValidationError{Path: "$", Code: "trailing_json", Message: "unexpected trailing tokens"}
	}
	if err := ValidateSettings(s); err != nil {
		return Settings{}, err
	}
	return s, nil
}

func ValidateSettings(s Settings) error {
	if s.Schema != "" && s.Schema != SettingsSchemaID {
		return &ValidationError{Path: "$schema", Code: "invalid_schema", Message: "unsupported $schema value"}
	}
	switch s.Appearance.Mode {
	case "light", "dark", "auto":
	default:
		return &ValidationError{Path: "appearance.mode", Code: "invalid_enum", Message: "must be light, dark, or auto"}
	}
	if strings.TrimSpace(s.Appearance.Theme) == "" {
		return &ValidationError{Path: "appearance.theme", Code: "required", Message: "theme preset cannot be empty"}
	}
	if err := validateSafeThemeText("appearance.theme", s.Appearance.Theme); err != nil {
		return err
	}
	switch s.Appearance.Density {
	case "compact", "balanced", "comfortable":
	default:
		return &ValidationError{Path: "appearance.density", Code: "invalid_enum", Message: "must be compact, balanced, or comfortable"}
	}
	switch s.Appearance.Radius {
	case 6, 8, 12:
	default:
		return &ValidationError{Path: "appearance.radius", Code: "invalid_enum", Message: "must be 6, 8, or 12"}
	}
	for k, v := range s.Appearance.Overrides {
		if !strings.HasPrefix(k, "--rh-") {
			return &ValidationError{Path: "appearance.overrides." + k, Code: "invalid_token", Message: "override keys must start with --rh-"}
		}
		if !IsValidCSSColor(v) {
			return &ValidationError{Path: "appearance.overrides." + k, Code: "invalid_color", Message: "override value must be hex or rgb/rgba color"}
		}
	}

	if s.Terminal.FontSize < 10 || s.Terminal.FontSize > 24 {
		return &ValidationError{Path: "terminal.fontSize", Code: "out_of_range", Message: "must be between 10 and 24"}
	}
	if s.Terminal.HeartbeatSec < 5 || s.Terminal.HeartbeatSec > 300 {
		return &ValidationError{Path: "terminal.heartbeatSec", Code: "out_of_range", Message: "must be between 5 and 300"}
	}
	if s.Terminal.Scrollback < 500 || s.Terminal.Scrollback > 50000 {
		return &ValidationError{Path: "terminal.scrollback", Code: "out_of_range", Message: "must be between 500 and 50000"}
	}
	for field, colorVal := range map[string]string{
		"terminal.palette.background":          s.Terminal.Palette.Background,
		"terminal.palette.foreground":          s.Terminal.Palette.Foreground,
		"terminal.palette.cursor":              s.Terminal.Palette.Cursor,
		"terminal.palette.selectionBackground": s.Terminal.Palette.SelectionBackground,
	} {
		if colorVal != "" && !IsValidCSSColor(colorVal) {
			return &ValidationError{Path: field, Code: "invalid_color", Message: "invalid CSS color"}
		}
	}

	if strings.TrimSpace(s.UI.Locale) == "" {
		return &ValidationError{Path: "ui.locale", Code: "required", Message: "locale cannot be empty"}
	}
	if strings.TrimSpace(s.Export.RefundTicketLocale) == "" {
		return &ValidationError{Path: "export.refundTicketLocale", Code: "required", Message: "refundTicketLocale cannot be empty"}
	}

	switch s.Agent.Autonomy {
	case "controlled", "hot-preview":
	default:
		return &ValidationError{Path: "agent.autonomy", Code: "invalid_enum", Message: "must be controlled or hot-preview"}
	}
	if strings.TrimSpace(s.Agent.ReplyLanguage) == "" {
		return &ValidationError{Path: "agent.replyLanguage", Code: "required", Message: "replyLanguage cannot be empty"}
	}
	for id, p := range s.Agent.Providers {
		if strings.TrimSpace(id) == "" {
			return &ValidationError{Path: "agent.providers", Code: "invalid_key", Message: "provider id cannot be empty"}
		}
		switch p.Kind {
		case "magpie", "opencode-go", "ollama-cloud", "openai-compat", "anthropic-compat":
		default:
			return &ValidationError{Path: "agent.providers." + id + ".kind", Code: "invalid_enum", Message: "unsupported provider kind"}
		}
		if strings.TrimSpace(p.Endpoint) != "" {
			if err := validateHTTPURL(p.Endpoint); err != nil {
				return &ValidationError{Path: "agent.providers." + id + ".endpoint", Code: "invalid_url", Message: err.Error()}
			}
		}
		if strings.TrimSpace(p.SecretRef) != "" && !vault.IsValidVaultRef(p.SecretRef) {
			return &ValidationError{
				Path:    "agent.providers." + id + ".secretRef",
				Code:    "plaintext_secret_forbidden",
				Message: "secretRef must be an opaque vault://<scope>/<id> handle; plaintext keys are forbidden",
			}
		}
	}

	switch s.Workflow.DefaultMode {
	case "parallel", "serial", "canary":
	default:
		return &ValidationError{Path: "workflow.defaultMode", Code: "invalid_enum", Message: "must be parallel, serial, or canary"}
	}
	switch s.Workflow.DefaultFailPolicy {
	case "stop_on_error", "continue_on_error":
	default:
		return &ValidationError{Path: "workflow.defaultFailPolicy", Code: "invalid_enum", Message: "must be stop_on_error or continue_on_error"}
	}

	switch s.Updater.Channel {
	case "stable", "beta":
	default:
		return &ValidationError{Path: "updater.channel", Code: "invalid_enum", Message: "must be stable or beta"}
	}
	switch s.Updater.CheckInterval {
	case "daily", "weekly", "startup", "manual":
	default:
		return &ValidationError{Path: "updater.checkInterval", Code: "invalid_enum", Message: "must be daily, weekly, startup, or manual"}
	}
	switch s.Updater.DownloadPolicy {
	case "notify-only", "auto-download":
	default:
		return &ValidationError{Path: "updater.downloadPolicy", Code: "invalid_enum", Message: "must be notify-only or auto-download"}
	}
	switch s.Updater.ProxyMode {
	case "system", "direct", "custom":
	default:
		return &ValidationError{Path: "updater.proxyMode", Code: "invalid_enum", Message: "must be system, direct, or custom"}
	}
	if strings.TrimSpace(s.Updater.CustomProxyURL) != "" {
		if err := validateProxyURL(s.Updater.CustomProxyURL); err != nil {
			return &ValidationError{Path: "updater.customProxyUrl", Code: "invalid_url", Message: err.Error()}
		}
	}
	if strings.TrimSpace(s.Updater.MirrorURL) != "" {
		if err := validateHTTPURL(s.Updater.MirrorURL); err != nil {
			return &ValidationError{Path: "updater.mirrorUrl", Code: "invalid_url", Message: err.Error()}
		}
	}
	return nil
}

func IsValidCSSColor(v string) bool {
	s := strings.TrimSpace(v)
	return reHexColor.MatchString(s) || reRGBAColor.MatchString(s)
}

func validateSafeThemeText(fieldPath, val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return nil
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "vault://") {
		return &ValidationError{
			Path:    fieldPath,
			Code:    "forbidden_theme_content",
			Message: "theme metadata cannot contain vault:// references",
		}
	}
	if reWinDrivePath.MatchString(trimmed) || reUNCPath.MatchString(trimmed) || reUnixHomePath.MatchString(trimmed) || strings.HasPrefix(trimmed, "~/") {
		return &ValidationError{
			Path:    fieldPath,
			Code:    "forbidden_theme_content",
			Message: "theme metadata cannot contain personal filesystem paths",
		}
	}
	if (&vault.Vault{}).ScrubText(trimmed) != trimmed {
		return &ValidationError{
			Path:    fieldPath,
			Code:    "forbidden_theme_content",
			Message: "theme metadata cannot contain secret patterns",
		}
	}
	return nil
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("URL scheme must be http or https")
	}
	if u.Host == "" {
		return errors.New("URL host cannot be empty")
	}
	return nil
}

func validateProxyURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return errors.New("proxy URL scheme must be http, https, socks5, or socks5h")
	}
	if strings.TrimSpace(u.Host) == "" {
		return errors.New("proxy URL host cannot be empty")
	}
	return nil
}
