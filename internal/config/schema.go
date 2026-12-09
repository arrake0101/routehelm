package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"

	"strings"
	"sync/atomic"
	"unicode/utf8"

	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/vault"
)

var allowLoopbackConnectors atomic.Bool

// SetAllowLoopbackConnectorsForTest enables loopback connector targets strictly for unit tests.
func SetAllowLoopbackConnectorsForTest(allow bool) {
	allowLoopbackConnectors.Store(allow)
}

type ValidationError struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("settings validation error [%s] at %s: %s", e.Code, e.Path, e.Message)
}

var (
	reHexColor           = lazyre.Regexp{Pattern: `^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`}
	reRGBAColor          = lazyre.Regexp{Pattern: `^rgba?\(\s*\d{1,3}\s*,\s*\d{1,3}\s*,\s*\d{1,3}(?:\s*,\s*(?:0|1|0?\.\d+))?\s*\)$`}
	reWinDrivePath       = lazyre.Regexp{Pattern: `(?i)(?:^|[\s"'=])[a-z]:[\\/]`}
	reUNCPath            = lazyre.Regexp{Pattern: `\\\\[a-zA-Z0-9_.-]+\\`}
	reUnixHomePath       = lazyre.Regexp{Pattern: `(?i)(?:^|[\s"'=])/(?:Users|home)/[^\s/]+`}
	reConnectorID        = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9_-]{0,63}$`}
	reConnectorSkillSlug = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9_-]{1,48}$`}
	reCFWorkerName       = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9-]{0,62}$`}
	reDashboardThemeSlug = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9_-]{0,63}$`}
)

func ParseAndValidateJSON(raw []byte) (Settings, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Settings{}, &ValidationError{Path: "$", Code: "empty_json", Message: "settings.json cannot be empty"}
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()

	s := Settings{}
	// Pre-seed newly added default-enabled capabilities & ProbeHub defaults so legacy settings.json
	// files remain valid on load while explicit user values (including false) are respected.
	s.Agent.Capabilities.VPSManage = true
	s.Agent.Capabilities.VaultInput = true
	s.Agent.Capabilities.SubscriptionRead = true
	s.Agent.Capabilities.SubscriptionManage = true
	s.ProbeHub = DefaultProbeHubSettings()
	s.LocalProxy = DefaultLocalProxySettings()
	if err := dec.Decode(&s); err != nil {
		return Settings{}, &ValidationError{Path: "$", Code: "invalid_json_schema", Message: err.Error()}
	}
	if dec.More() {
		return Settings{}, &ValidationError{Path: "$", Code: "trailing_json", Message: "unexpected trailing tokens"}
	}
	if s.Terminal.Snippets == nil {
		s.Terminal.Snippets = DefaultTerminalSnippets()
	}
	if strings.TrimSpace(s.ProbeHub.Mode) == "" {
		s.ProbeHub.Mode = "auto"
	}
	if strings.TrimSpace(s.ProbeHub.CFWorkerName) == "" {
		s.ProbeHub.CFWorkerName = "cf-server-monitor"
	}
	if s.ProbeHub.FallbackPort == 0 {
		s.ProbeHub.FallbackPort = 19080
	}
	if s.ProbeHub.MonthlyQuotaWarnPct == 0 {
		s.ProbeHub.MonthlyQuotaWarnPct = 95
	}
	s.LocalProxy.TunMode = strings.ToLower(strings.TrimSpace(s.LocalProxy.TunMode))
	if s.LocalProxy.TunMode == "" || s.LocalProxy.TunMode == "reserved" {
		s.LocalProxy.TunMode = "disabled"
	}
	s.LocalProxy.TunStack = strings.ToLower(strings.TrimSpace(s.LocalProxy.TunStack))
	if s.LocalProxy.TunStack == "" {
		s.LocalProxy.TunStack = DefaultTunStack
	}
	s.LocalProxy.TunInterfaceName = strings.TrimSpace(s.LocalProxy.TunInterfaceName)
	s.LocalProxy.TunAddress = strings.TrimSpace(s.LocalProxy.TunAddress)
	if s.LocalProxy.TunAddress == "" {
		s.LocalProxy.TunAddress = DefaultTunAddress
	}
	s.LocalProxy.TunExcludeProcesses = normalizeStringList(s.LocalProxy.TunExcludeProcesses)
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
	if err := validateTerminalSnippets(s.Terminal.Snippets); err != nil {
		return err
	}

	if strings.TrimSpace(s.UI.Locale) == "" {
		return &ValidationError{Path: "ui.locale", Code: "required", Message: "locale cannot be empty"}
	}

	switch s.Agent.Autonomy {
	case "smart", "auto_ops", "strict", "controlled", "hot-preview":
	default:
		return &ValidationError{Path: "agent.autonomy", Code: "invalid_enum", Message: "must be smart, auto_ops, strict, controlled, or hot-preview"}
	}
	if strings.TrimSpace(s.Agent.ReplyLanguage) == "" {
		return &ValidationError{Path: "agent.replyLanguage", Code: "required", Message: "replyLanguage cannot be empty"}
	}
	if s.Agent.MaxToolRounds < 0 || s.Agent.MaxToolRounds > 500 {
		return &ValidationError{Path: "agent.maxToolRounds", Code: "out_of_range", Message: "must be between 0 (unlimited) and 500"}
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
		if strings.TrimSpace(p.SecretRef) != "" {
			if !vault.IsValidVaultRef(p.SecretRef) {
				return &ValidationError{
					Path:    "agent.providers." + id + ".secretRef",
					Code:    "plaintext_secret_forbidden",
					Message: "secretRef must be an opaque vault://<scope>/<id> handle; plaintext keys are forbidden",
				}
			}
			if !vault.HasScopePrefix(p.SecretRef, vault.ScopeProviders, vault.ScopeAPI, vault.ScopeSecret, vault.ScopeGeneric) {
				return &ValidationError{
					Path:    "agent.providers." + id + ".secretRef",
					Code:    "invalid_vault_scope",
					Message: "provider secretRef must use vault://providers/, vault://api/, vault://secret/, or vault://generic/ scope",
				}
			}
		}
	}

	allowLoop := allowLoopbackConnectors.Load()
	seenConn := make(map[string]struct{}, len(s.Connectors))
	for i, c := range s.Connectors {
		prefix := fmt.Sprintf("connectors[%d]", i)
		id := strings.ToLower(strings.TrimSpace(c.ID))
		if !reConnectorID.MatchString(id) {
			return &ValidationError{Path: prefix + ".id", Code: "invalid_id", Message: "connector id must match ^[a-z0-9][a-z0-9_-]{0,63}$"}
		}
		if _, dup := seenConn[id]; dup {
			return &ValidationError{Path: prefix + ".id", Code: "duplicate_id", Message: "duplicate connector id: " + id}
		}
		seenConn[id] = struct{}{}
		if strings.TrimSpace(c.Name) == "" {
			return &ValidationError{Path: prefix + ".name", Code: "required", Message: "connector name cannot be empty"}
		}
		baseU, uerr := parseConnectorBaseURL(c.BaseURL)
		if uerr != nil {
			return &ValidationError{Path: prefix + ".baseUrl", Code: "invalid_url", Message: uerr.Error()}
		}
		if err := netsec.ValidatePublicHost(baseU.Hostname(), allowLoop); err != nil {
			return &ValidationError{Path: prefix + ".baseUrl", Code: "ssrf_blocked", Message: err.Error()}
		}
		if len(c.AllowedHosts) == 0 {
			return &ValidationError{Path: prefix + ".allowedHosts", Code: "required", Message: "allowedHosts cannot be empty"}
		}
		for j, ah := range c.AllowedHosts {
			if err := ValidateConnectorAllowedHost(ah); err != nil {
				return &ValidationError{Path: fmt.Sprintf("%s.allowedHosts[%d]", prefix, j), Code: "invalid_host", Message: err.Error()}
			}
			ahHost := strings.TrimSpace(ah)
			if h, _, serr := net.SplitHostPort(ahHost); serr == nil {
				ahHost = h
			}
			if err := netsec.ValidatePublicHost(ahHost, allowLoop); err != nil {
				return &ValidationError{Path: fmt.Sprintf("%s.allowedHosts[%d]", prefix, j), Code: "ssrf_blocked", Message: err.Error()}
			}
		}
		if !HostMatchesAllowed(baseU.Host, c.AllowedHosts) {
			return &ValidationError{Path: prefix + ".baseUrl", Code: "host_not_allowed", Message: "baseUrl host must be listed in allowedHosts"}
		}
		switch strings.ToLower(strings.TrimSpace(c.AuthType)) {
		case "", "bearer", "header", "query", "basic", "custom", "none":
		default:
			return &ValidationError{Path: prefix + ".authType", Code: "invalid_enum", Message: "unsupported connector authType"}
		}
		if strings.TrimSpace(c.SecretRef) != "" {
			if !vault.IsValidVaultRef(c.SecretRef) {
				return &ValidationError{
					Path:    prefix + ".secretRef",
					Code:    "plaintext_secret_forbidden",
					Message: "connector secretRef must be an opaque vault://<scope>/<id> handle; plaintext keys are forbidden",
				}
			}
			if !vault.HasScopePrefix(c.SecretRef, vault.ScopeConnector) {
				return &ValidationError{
					Path:    prefix + ".secretRef",
					Code:    "invalid_vault_scope",
					Message: "connector secretRef must use vault://connector/<id> scope",
				}
			}
		}
		for hk, hv := range c.DefaultHeaders {
			val := strings.TrimSpace(hv)
			if val == "" || strings.Contains(val, "{{vault://") || vault.IsValidVaultRef(val) {
				continue
			}
			if vault.IsSensitiveFieldName(hk) {
				return &ValidationError{
					Path:    prefix + ".defaultHeaders." + hk,
					Code:    "plaintext_secret_forbidden",
					Message: "sensitive connector default header must use {{vault://connector/<id>}} placeholder; plaintext secrets are forbidden",
				}
			}
			if (&vault.Vault{}).ScrubText(val) != val {
				return &ValidationError{
					Path:    prefix + ".defaultHeaders." + hk,
					Code:    "plaintext_secret_forbidden",
					Message: "connector default header appears to contain a plaintext secret",
				}
			}
		}
		if docRaw := strings.TrimSpace(c.DocURL); docRaw != "" {
			docU, derr := parseConnectorBaseURL(docRaw)
			if derr != nil {
				return &ValidationError{Path: prefix + ".docUrl", Code: "invalid_url", Message: derr.Error()}
			}
			if err := netsec.ValidatePublicHost(docU.Hostname(), allowLoop); err != nil {
				return &ValidationError{Path: prefix + ".docUrl", Code: "ssrf_blocked", Message: err.Error()}
			}
			if (&vault.Vault{}).ScrubText(docRaw) != docRaw || strings.Contains(docRaw, vault.RedactedPlaceholder) {
				return &ValidationError{Path: prefix + ".docUrl", Code: "plaintext_secret_forbidden", Message: "connector docUrl must not contain plaintext secrets"}
			}
		}
		if slug := strings.ToLower(strings.TrimSpace(c.PlaybookSkill)); slug != "" {
			if !reConnectorSkillSlug.MatchString(slug) {
				return &ValidationError{
					Path:    prefix + ".playbookSkill",
					Code:    "invalid_slug",
					Message: "playbookSkill must match ^[a-z0-9][a-z0-9_-]{1,48}$",
				}
			}
		}
		if len(c.Endpoints) > MaxConnectorEndpoints {
			return &ValidationError{
				Path:    prefix + ".endpoints",
				Code:    "too_many_items",
				Message: fmt.Sprintf("connector endpoints cannot exceed %d entries", MaxConnectorEndpoints),
			}
		}
		for j, ep := range c.Endpoints {
			epPrefix := fmt.Sprintf("%s.endpoints[%d]", prefix, j)
			method := strings.ToUpper(strings.TrimSpace(ep.Method))
			switch method {
			case "GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE":
			default:
				return &ValidationError{Path: epPrefix + ".method", Code: "invalid_enum", Message: "endpoint method must be GET, HEAD, OPTIONS, POST, PUT, PATCH, or DELETE"}
			}
			epPath := strings.TrimSpace(ep.Path)
			if epPath == "" || len(epPath) > 256 || strings.ContainsAny(epPath, " \t\r\n\x00") || strings.Contains(epPath, "://") {
				return &ValidationError{Path: epPrefix + ".path", Code: "invalid_path", Message: "endpoint path must be a non-empty relative path (<=256 chars, no whitespace or scheme)"}
			}
			for _, field := range []struct {
				name string
				val  string
			}{
				{"summary", ep.Summary},
				{"paramsHint", ep.ParamsHint},
				{"responseHint", ep.ResponseHint},
			} {
				if utf8.RuneCountInString(field.val) > 300 {
					return &ValidationError{Path: epPrefix + "." + field.name, Code: "too_long", Message: field.name + " cannot exceed 300 characters"}
				}
				if field.val != "" && (&vault.Vault{}).ScrubText(field.val) != field.val {
					return &ValidationError{Path: epPrefix + "." + field.name, Code: "plaintext_secret_forbidden", Message: field.name + " must not contain plaintext secrets"}
				}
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
	if err := validateProbeHubSettings(s.ProbeHub, allowLoop); err != nil {
		return err
	}
	if err := validateLocalProxySettings(s.LocalProxy); err != nil {
		return err
	}
	return nil
}

func validateLocalProxySettings(lp LocalProxySettings) error {
	host := strings.TrimSpace(lp.MixedHost)
	if host == "" || strings.ContainsAny(host, " \t\r\n\x00/?#") {
		return &ValidationError{Path: "localProxy.mixedHost", Code: "invalid_host", Message: "mixedHost must be a valid listen host (e.g. 127.0.0.1 or 0.0.0.0)"}
	}
	if !lp.AllowLAN {
		trimmedHost := strings.Trim(host, "[]")
		if addr, err := netip.ParseAddr(trimmedHost); err == nil {
			if !addr.IsLoopback() {
				return &ValidationError{Path: "localProxy.mixedHost", Code: "lan_disabled", Message: "mixedHost must be loopback (e.g. 127.0.0.1) when allowLan is false"}
			}
		} else if !strings.EqualFold(trimmedHost, "localhost") {
			return &ValidationError{Path: "localProxy.mixedHost", Code: "lan_disabled", Message: "mixedHost must be loopback (e.g. 127.0.0.1) when allowLan is false"}
		}
	}
	if lp.MixedPort < 1 || lp.MixedPort > 65535 {
		return &ValidationError{Path: "localProxy.mixedPort", Code: "out_of_range", Message: "mixedPort must be between 1 and 65535"}
	}
	switch strings.ToLower(strings.TrimSpace(lp.LastMode)) {
	case "rule", "global", "direct":
	default:
		return &ValidationError{Path: "localProxy.lastMode", Code: "invalid_enum", Message: "lastMode must be rule, global, or direct"}
	}
	switch strings.ToLower(strings.TrimSpace(lp.TunMode)) {
	case "disabled", "enabled":
	default:
		return &ValidationError{Path: "localProxy.tunMode", Code: "invalid_enum", Message: "tunMode must be disabled or enabled"}
	}
	switch strings.ToLower(strings.TrimSpace(lp.TunStack)) {
	case "", "mixed", "system", "gvisor":
	default:
		return &ValidationError{Path: "localProxy.tunStack", Code: "invalid_enum", Message: "tunStack must be mixed, system, or gvisor"}
	}
	if lp.TunMTU != 0 && (lp.TunMTU < 1280 || lp.TunMTU > 65535) {
		return &ValidationError{Path: "localProxy.tunMtu", Code: "out_of_range", Message: "tunMtu must be 0 or between 1280 and 65535"}
	}
	if iface := strings.TrimSpace(lp.TunInterfaceName); iface != "" {
		if len(iface) > 64 || strings.ContainsAny(iface, " \t\r\n\x00/\\") {
			return &ValidationError{Path: "localProxy.tunInterfaceName", Code: "invalid_value", Message: "tunInterfaceName must be <= 64 chars without whitespace or path separators"}
		}
	}
	if addr := strings.TrimSpace(lp.TunAddress); addr != "" {
		if _, err := netip.ParsePrefix(addr); err != nil {
			return &ValidationError{Path: "localProxy.tunAddress", Code: "invalid_cidr", Message: "tunAddress must be a valid CIDR prefix (e.g. 172.19.0.1/30)"}
		}
	}
	for i, proc := range lp.TunExcludeProcesses {
		p := strings.TrimSpace(proc)
		if p == "" || len(p) > 256 || strings.ContainsAny(p, "\r\n\x00") {
			return &ValidationError{Path: fmt.Sprintf("localProxy.tunExcludeProcesses[%d]", i), Code: "invalid_value", Message: "tunExcludeProcesses entries must be non-empty strings <= 256 chars without control characters"}
		}
	}
	switch strings.ToLower(strings.TrimSpace(lp.ActiveSourceKind)) {
	case "subscription_profile", "external_file":
	default:
		return &ValidationError{Path: "localProxy.activeSourceKind", Code: "invalid_enum", Message: "activeSourceKind must be subscription_profile or external_file"}
	}
	if strings.ContainsAny(lp.BypassList, "\r\n\x00") {
		return &ValidationError{Path: "localProxy.bypassList", Code: "invalid_value", Message: "bypassList must not contain newlines or NUL bytes"}
	}
	if cp := strings.TrimSpace(lp.CustomBinPath); cp != "" {
		if strings.ContainsAny(cp, "\r\n\x00") || strings.HasPrefix(cp, `\\`) || strings.HasPrefix(cp, "//") {
			return &ValidationError{Path: "localProxy.customBinPath", Code: "invalid_path", Message: "customBinPath must be a local file path (non-UNC)"}
		}
	}
	if mu := strings.TrimSpace(lp.MirrorURL); mu != "" {
		if strings.ContainsAny(mu, " \t\r\n\x00") {
			return &ValidationError{Path: "localProxy.mirrorUrl", Code: "invalid_url", Message: "mirrorUrl must not contain whitespace or control characters"}
		}
		if err := validateHTTPURL(strings.ReplaceAll(mu, "{url}", "https://github.com/")); err != nil {
			return &ValidationError{Path: "localProxy.mirrorUrl", Code: "invalid_url", Message: err.Error()}
		}
	}
	return nil
}

func validateProbeHubSettings(p ProbeHubSettings, allowLoop bool) error {
	mode := strings.ToLower(strings.TrimSpace(p.Mode))
	switch mode {
	case "", "auto", "cloudflare", "cfsm", "host", "disabled":
	default:
		return &ValidationError{Path: "probeHub.mode", Code: "invalid_enum", Message: "must be auto, cloudflare, cfsm, host, or disabled"}
	}
	if ep := strings.TrimSpace(p.Endpoint); ep != "" {
		u, err := parseProbeHubBaseURL(ep)
		if err != nil {
			return &ValidationError{Path: "probeHub.endpoint", Code: "invalid_url", Message: err.Error()}
		}
		if err := netsec.ValidatePublicHost(u.Hostname(), allowLoop); err != nil {
			return &ValidationError{Path: "probeHub.endpoint", Code: "ssrf_blocked", Message: err.Error()}
		}
	}
	if d1 := strings.TrimSpace(p.D1DatabaseID); d1 != "" {
		if len(d1) > 128 || strings.ContainsAny(d1, " \t\r\n\x00/?#") {
			return &ValidationError{Path: "probeHub.d1DatabaseId", Code: "invalid_id", Message: "d1DatabaseId must not contain whitespace or control characters"}
		}
	}
	if acc := strings.TrimSpace(p.CFAccountID); acc != "" {
		if len(acc) > 128 || strings.ContainsAny(acc, " \t\r\n\x00/?#") {
			return &ValidationError{Path: "probeHub.cfAccountId", Code: "invalid_id", Message: "cfAccountId must not contain whitespace or control characters"}
		}
	}
	if wn := strings.TrimSpace(p.CFWorkerName); wn != "" {
		if !reCFWorkerName.MatchString(strings.ToLower(wn)) {
			return &ValidationError{Path: "probeHub.cfWorkerName", Code: "invalid_name", Message: "cfWorkerName must match ^[a-z0-9][a-z0-9-]{0,62}$"}
		}
	}
	if rawURL := strings.TrimSpace(p.CFWorkerURL); rawURL != "" {
		u, err := parseProbeHubBaseURL(rawURL)
		if err != nil {
			return &ValidationError{Path: "probeHub.cfWorkerUrl", Code: "invalid_url", Message: err.Error()}
		}
		if err := netsec.ValidatePublicHost(u.Hostname(), allowLoop); err != nil {
			return &ValidationError{Path: "probeHub.cfWorkerUrl", Code: "ssrf_blocked", Message: err.Error()}
		}
	}
	if dom := strings.TrimSpace(p.CFCustomDomain); dom != "" {
		if strings.Contains(dom, "://") {
			u, err := parseProbeHubBaseURL(dom)
			if err != nil {
				return &ValidationError{Path: "probeHub.cfCustomDomain", Code: "invalid_url", Message: err.Error()}
			}
			if err := netsec.ValidatePublicHost(u.Hostname(), allowLoop); err != nil {
				return &ValidationError{Path: "probeHub.cfCustomDomain", Code: "ssrf_blocked", Message: err.Error()}
			}
		} else {
			if err := ValidateConnectorAllowedHost(dom); err != nil {
				return &ValidationError{Path: "probeHub.cfCustomDomain", Code: "invalid_host", Message: err.Error()}
			}
			host := dom
			if h, _, serr := net.SplitHostPort(dom); serr == nil {
				host = h
			}
			if err := netsec.ValidatePublicHost(host, allowLoop); err != nil {
				return &ValidationError{Path: "probeHub.cfCustomDomain", Code: "ssrf_blocked", Message: err.Error()}
			}
		}
	}
	if fbURL := strings.TrimSpace(p.FallbackPublicBaseURL); fbURL != "" {
		u, err := parseProbeHubBaseURL(fbURL)
		if err != nil {
			return &ValidationError{Path: "probeHub.fallbackPublicBaseUrl", Code: "invalid_url", Message: err.Error()}
		}
		if err := netsec.ValidatePublicHost(u.Hostname(), allowLoop); err != nil {
			return &ValidationError{Path: "probeHub.fallbackPublicBaseUrl", Code: "ssrf_blocked", Message: err.Error()}
		}
	}
	if p.FallbackPort != 0 && (p.FallbackPort < 1024 || p.FallbackPort > 65535) {
		return &ValidationError{Path: "probeHub.fallbackPort", Code: "out_of_range", Message: "fallbackPort must be between 1024 and 65535"}
	}
	if p.MonthlyQuotaWarnPct != 0 && (p.MonthlyQuotaWarnPct < 50 || p.MonthlyQuotaWarnPct > 100) {
		return &ValidationError{Path: "probeHub.monthlyQuotaWarnPct", Code: "out_of_range", Message: "monthlyQuotaWarnPct must be between 50 and 100"}
	}
	if themeURL := strings.TrimSpace(p.DefaultThemeURL); themeURL != "" {
		u, err := parseProbeHubBaseURL(themeURL)
		if err != nil {
			return &ValidationError{Path: "probeHub.defaultThemeUrl", Code: "invalid_url", Message: err.Error()}
		}
		if err := netsec.ValidatePublicHost(u.Hostname(), allowLoop); err != nil {
			return &ValidationError{Path: "probeHub.defaultThemeUrl", Code: "ssrf_blocked", Message: err.Error()}
		}
	}
	if layout := strings.ToLower(strings.TrimSpace(p.DashboardLayout)); layout != "" {
		switch layout {
		case "cards", "compact", "table", "atlas":
		default:
			return &ValidationError{Path: "probeHub.dashboardLayout", Code: "invalid_enum", Message: "dashboardLayout must be one of cards, compact, table, atlas"}
		}
	}
	if theme := strings.ToLower(strings.TrimSpace(p.DashboardTheme)); theme != "" {
		if !reDashboardThemeSlug.MatchString(theme) {
			return &ValidationError{Path: "probeHub.dashboardTheme", Code: "invalid_enum", Message: "dashboardTheme must be empty or match ^[a-z0-9][a-z0-9_-]{0,63}$"}
		}
	}
	if localThemeURL := strings.TrimSpace(p.LocalThemeURL); localThemeURL != "" {
		u, err := parseProbeHubBaseURL(localThemeURL)
		if err != nil {
			return &ValidationError{Path: "probeHub.localThemeUrl", Code: "invalid_url", Message: err.Error()}
		}
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
		isLoop := host == "127.0.0.1" || host == "localhost" || host == "::1"
		if !strings.EqualFold(u.Scheme, "https") && !(allowLoop && isLoop && strings.EqualFold(u.Scheme, "http")) {
			return &ValidationError{Path: "probeHub.localThemeUrl", Code: "invalid_url", Message: "localThemeUrl must use https"}
		}
		rawSegs := strings.Split(strings.Trim(u.Path, "/"), "/")
		segs := make([]string, 0, len(rawSegs))
		for _, seg := range rawSegs {
			if seg == "" {
				continue
			}
			if seg == "." || seg == ".." || strings.ContainsAny(seg, "%\\") {
				return &ValidationError{Path: "probeHub.localThemeUrl", Code: "invalid_url", Message: "localThemeUrl contains invalid path segment"}
			}
			segs = append(segs, seg)
		}
		switch host {
		case "github.com":
			if len(segs) < 4 || segs[2] != "tree" {
				return &ValidationError{Path: "probeHub.localThemeUrl", Code: "invalid_url", Message: "github localThemeUrl must match https://github.com/<owner>/<repo>/tree/<ref>"}
			}
		case "raw.githubusercontent.com":
			if len(segs) < 3 {
				return &ValidationError{Path: "probeHub.localThemeUrl", Code: "invalid_url", Message: "raw github localThemeUrl must include owner/repo/ref"}
			}
		default:
			if !(allowLoop && isLoop) {
				return &ValidationError{Path: "probeHub.localThemeUrl", Code: "invalid_url", Message: "localThemeUrl host must be github.com or raw.githubusercontent.com"}
			}
		}
		if err := netsec.ValidatePublicHost(u.Hostname(), allowLoop); err != nil {
			return &ValidationError{Path: "probeHub.localThemeUrl", Code: "ssrf_blocked", Message: err.Error()}
		}
	}
	if ref := strings.TrimSpace(p.CFTokenSecretRef); ref != "" {
		if !vault.IsValidVaultRef(ref) {
			return &ValidationError{Path: "probeHub.cfTokenSecretRef", Code: "plaintext_secret_forbidden", Message: "cfTokenSecretRef must be an opaque vault:// handle"}
		}
		if !vault.HasScopePrefix(ref, vault.ScopeProbe, vault.ScopeAPI, vault.ScopeSecret, vault.ScopeGeneric) {
			return &ValidationError{Path: "probeHub.cfTokenSecretRef", Code: "invalid_vault_scope", Message: "cfTokenSecretRef must use vault://probe/, vault://api/, vault://secret/, or vault://generic/ scope"}
		}
	}
	for _, pair := range []struct {
		path string
		ref  string
	}{
		{"probeHub.apiSecretRef", strings.TrimSpace(p.APISecretRef)},
		{"probeHub.appPasswordRef", strings.TrimSpace(p.AppPasswordRef)},
		{"probeHub.writeSecretRef", strings.TrimSpace(p.WriteSecretRef)},
		{"probeHub.readSecretRef", strings.TrimSpace(p.ReadSecretRef)},
	} {
		if pair.ref == "" {
			continue
		}
		if !vault.IsValidVaultRef(pair.ref) {
			return &ValidationError{Path: pair.path, Code: "plaintext_secret_forbidden", Message: pair.path + " must be an opaque vault://probe/<id> handle"}
		}
		if !vault.HasScopePrefix(pair.ref, vault.ScopeProbe) {
			return &ValidationError{Path: pair.path, Code: "invalid_vault_scope", Message: pair.path + " must use vault://probe/<id> scope"}
		}
	}
	return nil
}

func parseProbeHubBaseURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsAny(trimmed, " \t\r\n\x00{}|\"'<>`") {
		return nil, errors.New("URL contains forbidden characters")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("URL scheme must be http or https")
	}
	if u.User != nil {
		return nil, errors.New("URL cannot contain embedded credentials")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, errors.New("URL host cannot be empty")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("base URL must not include query string or fragment")
	}
	return u, nil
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
	if u.User != nil {
		return errors.New("URL cannot contain embedded credentials; store credentials in Vault")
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
	if u.User != nil {
		return errors.New("proxy URL cannot contain embedded credentials; store credentials in Vault")
	}
	if strings.TrimSpace(u.Host) == "" {
		return errors.New("proxy URL host cannot be empty")
	}
	return nil
}

func IsValidConnectorID(id string) bool {
	return reConnectorID.MatchString(strings.ToLower(strings.TrimSpace(id)))
}

func parseConnectorBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("baseUrl scheme must be http or https")
	}
	if u.User != nil {
		return nil, errors.New("baseUrl cannot contain embedded credentials")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, errors.New("baseUrl host cannot be empty")
	}
	return u, nil
}

// ValidateConnectorAllowedHost ensures an allowedHosts entry is a concrete hostname (optional :port)
// with zero wildcards, schemes, paths, or credentials.
func ValidateConnectorAllowedHost(raw string) error {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return errors.New("allowed host cannot be empty")
	}
	if strings.ContainsAny(s, " \t\r\n/@?*#\\") {
		return fmt.Errorf("invalid allowed host %q: wildcards, paths, and credentials are forbidden", raw)
	}
	host := s
	if strings.Contains(s, ":") {
		h, p, err := net.SplitHostPort(s)
		if err != nil {
			// Might be bare IPv6 without port
			if ip := net.ParseIP(strings.Trim(s, "[]")); ip != nil {
				host = ip.String()
			} else {
				return fmt.Errorf("invalid allowed host %q", raw)
			}
		} else {
			if strings.TrimSpace(h) == "" || strings.TrimSpace(p) == "" {
				return fmt.Errorf("invalid allowed host:port %q", raw)
			}
			host = h
		}
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" || strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
		return fmt.Errorf("invalid allowed hostname %q", raw)
	}
	return nil
}

func NormalizeAllowedHosts(hosts []string) []string {
	seen := make(map[string]struct{}, len(hosts))
	out := make([]string, 0, len(hosts))
	for _, raw := range hosts {
		clean := strings.ToLower(strings.TrimSpace(raw))
		clean = strings.TrimSuffix(clean, ".")
		if clean == "" {
			continue
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

// HostMatchesAllowed checks whether a URL's Host (hostname or hostname:port) strictly matches
// one of the connector's locked allowedHosts entries.
func HostMatchesAllowed(targetHostPort string, allowedHosts []string) bool {
	targetClean := strings.ToLower(strings.TrimSpace(targetHostPort))
	if targetClean == "" || len(allowedHosts) == 0 {
		return false
	}
	targetHost := targetClean
	targetPort := ""
	if h, p, err := net.SplitHostPort(targetClean); err == nil {
		targetHost = h
		targetPort = p
	} else {
		targetHost = strings.Trim(targetClean, "[]")
	}
	targetHost = strings.TrimSuffix(targetHost, ".")

	for _, raw := range allowedHosts {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry == "" {
			continue
		}
		if eh, ep, err := net.SplitHostPort(entry); err == nil {
			eh = strings.TrimSuffix(strings.Trim(eh, "[]"), ".")
			if eh == targetHost && ep == targetPort {
				return true
			}
			continue
		}
		entryHost := strings.TrimSuffix(strings.Trim(entry, "[]"), ".")
		if entryHost == targetHost {
			return true
		}
	}
	return false
}

var (
	reSnippetSecretCLI = lazyre.Regexp{Pattern: `(?i)(?:\bsshpass\s+-p\s*\S+|\bmysql\b[^\r\n]*\s-p[^\s-]+|\bPGPASSWORD\s*=\s*\S+)`}
)

func validateTerminalSnippets(snippets []TerminalSnippet) error {
	if len(snippets) > MaxTerminalSnippets {
		return &ValidationError{
			Path:    "terminal.snippets",
			Code:    "too_many_items",
			Message: fmt.Sprintf("terminal snippets cannot exceed %d entries", MaxTerminalSnippets),
		}
	}
	seen := make(map[string]struct{}, len(snippets))
	scrubber := &vault.Vault{}
	for i, sn := range snippets {
		prefix := fmt.Sprintf("terminal.snippets[%d]", i)
		id := strings.TrimSpace(sn.ID)
		if id == "" || utf8.RuneCountInString(id) > 64 || strings.ContainsAny(id, " \t\r\n\x00") {
			return &ValidationError{
				Path:    prefix + ".id",
				Code:    "invalid_id",
				Message: "snippet id must be non-empty, <=64 chars, and contain no whitespace or control characters",
			}
		}
		key := strings.ToLower(id)
		if _, dup := seen[key]; dup {
			return &ValidationError{
				Path:    prefix + ".id",
				Code:    "duplicate_id",
				Message: "duplicate snippet id: " + id,
			}
		}
		seen[key] = struct{}{}

		label := strings.TrimSpace(sn.Label)
		if label == "" || utf8.RuneCountInString(label) > 120 || strings.ContainsAny(sn.Label, "\r\n\x00") {
			return &ValidationError{
				Path:    prefix + ".label",
				Code:    "required",
				Message: "snippet label must be non-empty (<=120 chars, single-line)",
			}
		}

		cmd := strings.TrimSpace(sn.Command)
		if cmd == "" {
			return &ValidationError{
				Path:    prefix + ".command",
				Code:    "required",
				Message: "snippet command cannot be empty",
			}
		}
		if strings.ContainsRune(sn.Command, 0) {
			return &ValidationError{
				Path:    prefix + ".command",
				Code:    "invalid_command",
				Message: "snippet command cannot contain NUL bytes",
			}
		}
		if utf8.RuneCountInString(sn.Command) > MaxTerminalSnippetCmdLen {
			return &ValidationError{
				Path:    prefix + ".command",
				Code:    "too_long",
				Message: fmt.Sprintf("snippet command cannot exceed %d characters", MaxTerminalSnippetCmdLen),
			}
		}
		if scrubber.ScrubText(sn.Command) != sn.Command || reSnippetSecretCLI.MatchString(sn.Command) {
			return &ValidationError{
				Path:    prefix + ".command",
				Code:    "plaintext_secret_forbidden",
				Message: "terminal snippet command must not contain hardcoded plaintext secrets",
			}
		}
		if cat := strings.TrimSpace(sn.Category); cat != "" {
			if utf8.RuneCountInString(cat) > 64 || strings.ContainsAny(sn.Category, "\r\n\x00") {
				return &ValidationError{
					Path:    prefix + ".category",
					Code:    "invalid_category",
					Message: "snippet category must be <=64 chars and single-line",
				}
			}
		}
	}
	return nil
}
