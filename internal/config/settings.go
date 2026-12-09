package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"routehelm/internal/vault"
)

var (
	ErrConnectorNotFound = errors.New("connector not found")
	ErrSnippetNotFound   = errors.New("terminal snippet not found")
)

const (
	MaxTerminalSnippets      = 64
	MaxTerminalSnippetCmdLen = 1024
)

const (
	SettingsSchemaID      = "routehelm://schemas/settings.v1.json"
	DefaultMagpieEndpoint = "http://127.0.0.1:3425/v1"
)

type Settings struct {
	Schema     string             `json:"$schema"`
	Appearance AppearanceSettings `json:"appearance"`
	Terminal   TerminalSettings   `json:"terminal"`
	UI         UISettings         `json:"ui"`
	Export     *ExportSettings    `json:"export,omitempty"`
	Agent      AgentSettings      `json:"agent"`
	Connectors []ConnectorConfig  `json:"connectors,omitempty"`
	Workflow   WorkflowSettings   `json:"workflow"`
	Updater    UpdaterSettings    `json:"updater"`
	ProbeHub   ProbeHubSettings   `json:"probeHub"`
	LocalProxy LocalProxySettings `json:"localProxy"`
}

const (
	DefaultLocalProxyBypassList = "localhost;127.*;10.*;172.16.*;192.168.*;[::1];<local>"
	DefaultTunStack             = "mixed"
	DefaultTunMTU               = 9000
	DefaultTunAddress           = "172.19.0.1/30"
)

type LocalProxySettings struct {
	MixedHost           string   `json:"mixedHost"`
	MixedPort           int      `json:"mixedPort"`
	AllowLAN            bool     `json:"allowLan"`
	AutoRestore         bool     `json:"autoRestore"`
	LastRunning         bool     `json:"lastRunning"`
	LastSystemProxy     bool     `json:"lastSystemProxy"`
	LastMode            string   `json:"lastMode"`
	BypassList          string   `json:"bypassList"`
	CustomBinPath       string   `json:"customBinPath"`
	MirrorURL           string   `json:"mirrorUrl"`
	TunMode             string   `json:"tunMode"`
	TunStack            string   `json:"tunStack"`
	TunMTU              int      `json:"tunMtu"`
	TunStrictRoute      bool     `json:"tunStrictRoute"`
	TunAutoRoute        bool     `json:"tunAutoRoute"`
	TunInterfaceName    string   `json:"tunInterfaceName"`
	TunAddress          string   `json:"tunAddress"`
	TunEnableIPv6       bool     `json:"tunEnableIpv6"`
	TunServiceMode      bool     `json:"tunServiceMode"`
	TunExcludeProcesses []string `json:"tunExcludeProcesses,omitempty"`
	ActiveSourceKind    string   `json:"activeSourceKind"`
	ActiveProfileID     string   `json:"activeProfileId"`
}

func DefaultLocalProxySettings() LocalProxySettings {
	return LocalProxySettings{
		MixedHost:        "127.0.0.1",
		MixedPort:        7897,
		AllowLAN:         false,
		AutoRestore:      false,
		LastRunning:      false,
		LastSystemProxy:  false,
		LastMode:         "rule",
		BypassList:       DefaultLocalProxyBypassList,
		CustomBinPath:    "",
		MirrorURL:        "",
		TunMode:          "disabled",
		TunStack:         DefaultTunStack,
		TunMTU:           DefaultTunMTU,
		TunStrictRoute:   false,
		TunAutoRoute:     true,
		TunInterfaceName: "",
		TunAddress:       DefaultTunAddress,
		TunEnableIPv6:    false,
		TunServiceMode:   true,
		ActiveSourceKind: "subscription_profile",
		ActiveProfileID:  "",
	}
}

type ProbeHubSettings struct {
	Mode                  string `json:"mode"` // "auto" | "cloudflare" | "cfsm" | "host" | "disabled"
	Endpoint              string `json:"endpoint,omitempty"`
	APISecretRef          string `json:"apiSecretRef,omitempty"`
	AppPasswordRef        string `json:"appPasswordRef,omitempty"`
	D1DatabaseID          string `json:"d1DatabaseId,omitempty"`
	CFAccountID           string `json:"cfAccountId,omitempty"`
	CFTokenSecretRef      string `json:"cfTokenSecretRef,omitempty"`
	CFWorkerName          string `json:"cfWorkerName,omitempty"`
	CFWorkerURL           string `json:"cfWorkerUrl,omitempty"`
	CFCustomDomain        string `json:"cfCustomDomain,omitempty"`
	FallbackHostID        string `json:"fallbackHostId,omitempty"`
	FallbackPublicBaseURL string `json:"fallbackPublicBaseUrl,omitempty"`
	FallbackPort          int    `json:"fallbackPort"`
	WriteSecretRef        string `json:"writeSecretRef,omitempty"`
	ReadSecretRef         string `json:"readSecretRef,omitempty"`
	AutoLinkSubscriptions bool   `json:"autoLinkSubscriptions"`
	MonthlyQuotaWarnPct   int    `json:"monthlyQuotaWarnPct"`
	DefaultThemeURL       string `json:"defaultThemeUrl,omitempty"`
	DashboardLayout       string `json:"dashboardLayout,omitempty"`
	DashboardTheme        string `json:"dashboardTheme,omitempty"`
	LocalThemeURL         string `json:"localThemeUrl,omitempty"`
}

const DefaultProbeHubDashboardTheme = "sao"

func DefaultProbeHubSettings() ProbeHubSettings {
	return ProbeHubSettings{
		Mode:                  "auto",
		CFWorkerName:          "cf-server-monitor",
		FallbackPort:          19080,
		AutoLinkSubscriptions: true,
		MonthlyQuotaWarnPct:   95,
		DashboardTheme:        DefaultProbeHubDashboardTheme,
	}
}

const MaxConnectorEndpoints = 64

type ConnectorEndpoint struct {
	Method       string `json:"method"`
	Path         string `json:"path"`
	Summary      string `json:"summary,omitempty"`
	ParamsHint   string `json:"paramsHint,omitempty"`
	ResponseHint string `json:"responseHint,omitempty"`
}

type ConnectorConfig struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Builtin         bool                `json:"builtin,omitempty"`
	BaseURL         string              `json:"baseUrl"`
	AllowedHosts    []string            `json:"allowedHosts"`
	AuthType        string              `json:"authType"` // "bearer" | "header" | "query" | "basic" | "custom" | "none"
	AuthDescription string              `json:"authDescription,omitempty"`
	DefaultHeaders  map[string]string   `json:"defaultHeaders,omitempty"`
	SecretRef       string              `json:"secretRef,omitempty"`
	SecretPaths     []string            `json:"secretPaths,omitempty"`
	DocURL          string              `json:"docUrl,omitempty"`
	PlaybookSkill   string              `json:"playbookSkill,omitempty"`
	Endpoints       []ConnectorEndpoint `json:"endpoints,omitempty"`
	Enabled         bool                `json:"enabled"`
	Notes           string              `json:"notes,omitempty"`
	HealthStatus    string              `json:"healthStatus,omitempty"` // "ready" | "partial" | "expired" | "unreachable" | "unconfigured"
	AccountLabel    string              `json:"accountLabel,omitempty"`
	Scopes          []string            `json:"scopes,omitempty"`
	MissingScopes   []string            `json:"missingScopes,omitempty"`
	ExpiresOn       string              `json:"expiresOn,omitempty"`
	LastVerifiedAt  string              `json:"lastVerifiedAt,omitempty"`
	LastError       string              `json:"lastError,omitempty"`
	KeyFingerprint  string              `json:"keyFingerprint,omitempty"` // first 16 hex chars of sha256 only, NEVER plaintext
	KeyVersion      int                 `json:"keyVersion,omitempty"`
	CreatedAt       string              `json:"createdAt,omitempty"`
	UpdatedAt       string              `json:"updatedAt,omitempty"`
}

// ConnectorHealthUpdate carries non-secret health metadata fields for atomic health-only updates.
type ConnectorHealthUpdate struct {
	HealthStatus   string
	AccountLabel   *string
	Scopes         *[]string
	MissingScopes  *[]string
	ExpiresOn      *string
	LastVerifiedAt *string
	LastError      *string
	KeyFingerprint *string
}

func NormalizeConnectorHealthStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ready", "partial", "expired", "unreachable", "unconfigured":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func sanitizeKeyFingerprint(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	var sb strings.Builder
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') {
			sb.WriteRune(r)
			if sb.Len() >= 16 {
				break
			}
		}
	}
	return sb.String()
}

type AppearanceSettings struct {
	Mode      string            `json:"mode"`
	Theme     string            `json:"theme"`
	Density   string            `json:"density"`
	Radius    int               `json:"radius"`
	Overrides map[string]string `json:"overrides,omitempty"`
}

type TerminalSnippet struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Command  string `json:"command"`
	Category string `json:"category,omitempty"`
	AutoRun  bool   `json:"autoRun"`
}

func DefaultTerminalSnippets() []TerminalSnippet {
	return []TerminalSnippet{
		{
			ID:       "snip-ports",
			Label:    "Listening Ports",
			Command:  "ss -tulnp",
			Category: "network",
			AutoRun:  false,
		},
		{
			ID:       "snip-singbox-logs",
			Label:    "sing-box Recent Logs",
			Command:  "journalctl -u sing-box -n 30",
			Category: "proxy",
			AutoRun:  false,
		},
		{
			ID:       "snip-disk",
			Label:    "Disk Usage",
			Command:  "df -h",
			Category: "system",
			AutoRun:  false,
		},
		{
			ID:       "snip-sysinfo",
			Label:    "Kernel & User",
			Command:  "uname -r && echo $USER",
			Category: "system",
			AutoRun:  false,
		},
	}
}

type TerminalSettings struct {
	FontSize     int               `json:"fontSize"`
	HeartbeatSec int               `json:"heartbeatSec"`
	Scrollback   int               `json:"scrollback"`
	Palette      TerminalPalette   `json:"palette"`
	Snippets     []TerminalSnippet `json:"snippets"`
}

type TerminalPalette struct {
	Background          string `json:"background"`
	Foreground          string `json:"foreground"`
	Cursor              string `json:"cursor"`
	SelectionBackground string `json:"selectionBackground"`
}

type UISettings struct {
	Locale         string `json:"locale"`
	RailExpanded   bool   `json:"railExpanded"`
	LogBarExpanded bool   `json:"logBarExpanded"`
	CloseToTray    bool   `json:"closeToTray"`
}

// ExportSettings is preserved as an optional legacy compatibility struct so existing
// settings.json files containing export.refundTicketLocale remain valid.
type ExportSettings struct {
	RefundTicketLocale string `json:"refundTicketLocale,omitempty"`
}

type AgentCapabilities struct {
	UINav              bool `json:"uiNav"`
	SettingsPatch      bool `json:"settingsPatch"`
	VPSRead            bool `json:"vpsRead"`
	VPSManage          bool `json:"vpsManage"`
	VaultInput         bool `json:"vaultInput"`
	LogSearch          bool `json:"logSearch"`
	WorkflowEdit       bool `json:"workflowEdit"`
	WorkflowDispatch   bool `json:"workflowDispatch"`
	SSHExec            bool `json:"sshExec"`
	SFTPTransfer       bool `json:"sftpTransfer"`
	APIConnectors      bool `json:"apiConnectors"`
	SubscriptionRead   bool `json:"subscriptionRead"`
	SubscriptionManage bool `json:"subscriptionManage"`
}

type ProviderConfig struct {
	Kind      string   `json:"kind"`
	Endpoint  string   `json:"endpoint"`
	SecretRef string   `json:"secretRef,omitempty"`
	Enabled   bool     `json:"enabled"`
	Priority  int      `json:"priority"`
	Models    []string `json:"models,omitempty"`
}

type AgentRouting struct {
	Primary     string `json:"primary"`
	Fallback    string `json:"fallback,omitempty"`
	PatrolModel string `json:"patrolModel,omitempty"`
}

type AgentSettings struct {
	Autonomy      string                    `json:"autonomy"`
	ReplyLanguage string                    `json:"replyLanguage"`
	MaxToolRounds int                       `json:"maxToolRounds"`
	Capabilities  AgentCapabilities         `json:"capabilities"`
	Providers     map[string]ProviderConfig `json:"providers"`
	Routing       AgentRouting              `json:"routing"`
}

type WorkflowSettings struct {
	AutoBackup        bool   `json:"autoBackup"`
	DefaultMode       string `json:"defaultMode"`
	DefaultFailPolicy string `json:"defaultFailPolicy"`
}

type UpdaterSettings struct {
	Channel          string `json:"channel"`
	CheckInterval    string `json:"checkInterval"`
	DownloadPolicy   string `json:"downloadPolicy"`
	ProxyMode        string `json:"proxyMode"`
	CustomProxyURL   string `json:"customProxyUrl,omitempty"`
	MirrorURL        string `json:"mirrorUrl,omitempty"`
	AutoBackupConfig bool   `json:"autoBackupConfig"`
	SkippedVersion   string `json:"skippedVersion,omitempty"`
	InstallOnQuit    bool   `json:"installOnQuit"`
}

// NormalizeAutonomy maps current and legacy Agent autonomy values onto the canonical
// Wave 25 D8 tiers: "smart" (default), "auto_ops", or "strict".
// Legacy mappings: "controlled" -> "strict", "hot-preview" -> "smart".
func NormalizeAutonomy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "strict", "controlled":
		return "strict"
	case "auto_ops", "auto-ops":
		return "auto_ops"
	case "smart", "hot-preview", "hot_preview", "":
		return "smart"
	default:
		return "smart"
	}
}

func DefaultSettings() Settings {
	return Settings{
		Schema: SettingsSchemaID,
		Appearance: AppearanceSettings{
			Mode:    "light",
			Theme:   "routehelm-daylight",
			Density: "balanced",
			Radius:  8,
		},
		Terminal: TerminalSettings{
			FontSize:     12,
			HeartbeatSec: 30,
			Scrollback:   5000,
			Palette: TerminalPalette{
				Background:          "#0b1220",
				Foreground:          "#e2e8f0",
				Cursor:              "#38bdf8",
				SelectionBackground: "#1e3a5f",
			},
			Snippets: DefaultTerminalSnippets(),
		},
		UI: UISettings{
			Locale:         "zh-CN",
			RailExpanded:   false,
			LogBarExpanded: false,
			CloseToTray:    false,
		},
		Agent: AgentSettings{
			Autonomy:      "smart",
			ReplyLanguage: "follow-prompt",
			MaxToolRounds: 0,
			Capabilities: AgentCapabilities{
				UINav:              true,
				SettingsPatch:      true,
				VPSRead:            true,
				VPSManage:          true,
				VaultInput:         true,
				LogSearch:          true,
				WorkflowEdit:       true,
				WorkflowDispatch:   true,
				SSHExec:            true,
				SFTPTransfer:       false,
				APIConnectors:      false,
				SubscriptionRead:   true,
				SubscriptionManage: true,
			},
			Providers: map[string]ProviderConfig{
				"magpie-local": {
					Kind:     "magpie",
					Endpoint: DefaultMagpieEndpoint,
					Enabled:  true,
					Priority: 1,
					Models:   []string{"magpie-default"},
				},
				"opencode-go": {
					Kind:     "opencode-go",
					Endpoint: "https://opencode.ai/zen/v1",
					Enabled:  false,
					Priority: 2,
					Models:   []string{"glm-5", "kimi-k2.5"},
				},
			},
			Routing: AgentRouting{
				Primary:     "magpie-local",
				Fallback:    "opencode-go",
				PatrolModel: "magpie-local",
			},
		},
		Workflow: WorkflowSettings{
			AutoBackup:        true,
			DefaultMode:       "canary",
			DefaultFailPolicy: "stop_on_error",
		},
		Updater: UpdaterSettings{
			Channel:          "stable",
			CheckInterval:    "daily",
			DownloadPolicy:   "notify-only",
			ProxyMode:        "system",
			AutoBackupConfig: true,
			InstallOnQuit:    false,
		},
		ProbeHub:   DefaultProbeHubSettings(),
		LocalProxy: DefaultLocalProxySettings(),
	}
}

type Manager struct {
	mu             sync.RWMutex
	settingsPath   string
	current        Settings
	rev            uint64
	undoStack      []Settings
	pendingHITL    map[string]pendingApproval
	secretExistsFn func(ctx context.Context, ref string) bool
}

// SetSecretExistsChecker registers a callback used by UndoLast to reject resurrecting
// dangling vault:// secretRefs whose credentials were deleted from Vault.
func (m *Manager) SetSecretExistsChecker(fn func(ctx context.Context, ref string) bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.secretExistsFn = fn
}

func NewManager(settingsPath string) (*Manager, error) {
	m := &Manager{
		settingsPath: settingsPath,
		current:      DefaultSettings(),
		rev:          1,
		pendingHITL:  make(map[string]pendingApproval),
	}
	if _, err := os.Stat(settingsPath); errors.Is(err, os.ErrNotExist) {
		if err := m.persistLocked(m.current); err != nil {
			return nil, fmt.Errorf("write initial settings: %w", err)
		}
		return m, nil
	} else if err != nil {
		return nil, fmt.Errorf("stat settings %s: %w", settingsPath, err)
	}

	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil, fmt.Errorf("read settings %s: %w", settingsPath, err)
	}
	parsed, err := ParseAndValidateJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("validate settings %s: %w", settingsPath, err)
	}
	m.current = parsed
	return m, nil
}

func (m *Manager) Get() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneSettings(m.current)
}

func (m *Manager) GetWithRev() (Settings, uint64) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneSettings(m.current), m.rev
}

func (m *Manager) Revision() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rev
}

// ReloadFromDisk reloads settings.json from disk after a backup/snapshot restore.
func (m *Manager) ReloadFromDisk() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := os.ReadFile(m.settingsPath)
	if err != nil {
		return fmt.Errorf("read settings %s: %w", m.settingsPath, err)
	}
	parsed, err := ParseAndValidateJSON(raw)
	if err != nil {
		return fmt.Errorf("validate settings %s: %w", m.settingsPath, err)
	}
	m.current = parsed
	m.rev++
	m.undoStack = nil
	m.pendingHITL = make(map[string]pendingApproval)
	return nil
}

// RestoreFromFile validates a backup settings.json file, atomically replaces m.settingsPath
// via a unique temp file, and updates in-memory state while holding m.mu.Lock().
func (m *Manager) RestoreFromFile(srcPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return fmt.Errorf("read settings %s: %w", srcPath, err)
	}
	parsed, err := ParseAndValidateJSON(raw)
	if err != nil {
		return fmt.Errorf("validate settings %s: %w", srcPath, err)
	}
	if err := writeFileAtomic(m.settingsPath, raw, 0o600); err != nil {
		return fmt.Errorf("write settings %s: %w", m.settingsPath, err)
	}
	m.current = parsed
	m.rev++
	m.undoStack = nil
	m.pendingHITL = make(map[string]pendingApproval)
	return nil
}

// SnapshotTo atomically copies m.settingsPath to dstPath while holding m.mu.RLock()
// so concurrent persistLocked/RestoreFromFile renames cannot collide with reading m.settingsPath.
func (m *Manager) SnapshotTo(dstPath string) error {
	m.mu.RLock()
	raw, err := os.ReadFile(m.settingsPath)
	m.mu.RUnlock()
	if err != nil {
		return err
	}
	return writeFileAtomic(dstPath, raw, 0o600)
}

// SetUpdaterLocalFlags updates skippedVersion / installOnQuit directly for explicit user UI actions
// while keeping Patch()/SaveRawJSON() RiskHigh HITL gating intact for all updater.* writes.
func (m *Manager) SetUpdaterLocalFlags(skippedVersion *string, installOnQuit *bool) (Settings, error) {
	s, _, err := m.SetUpdaterLocalFlagsWithRev(skippedVersion, installOnQuit)
	return s, err
}

func (m *Manager) SetUpdaterLocalFlagsWithRev(skippedVersion *string, installOnQuit *bool) (Settings, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := cloneSettings(m.current)
	if skippedVersion != nil {
		next.Updater.SkippedVersion = *skippedVersion
	}
	if installOnQuit != nil {
		next.Updater.InstallOnQuit = *installOnQuit
	}
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), m.rev, nil
}

// ToggleThemeMode atomically toggles light <-> dark theme mode under m.mu.Lock(),
// keeping Teal accent overrides WCAG-compliant across modes.
func (m *Manager) ToggleThemeMode() (Settings, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	nextMode := "dark"
	nextTheme := "obsidian-charcoal-v2"
	if m.current.Appearance.Mode == "dark" {
		nextMode = "light"
		nextTheme = "routehelm-daylight"
	}
	ops := []PatchOp{
		{Path: "appearance.mode", Value: nextMode},
		{Path: "appearance.theme", Value: nextTheme},
	}
	if m.current.Appearance.Overrides["--rh-primary"] == "#0f766e" {
		brand := m.current.Appearance.Overrides["--rh-brand-text"]
		if brand == "#0f766e" || brand == "#2dd4bf" {
			nextOverrides := make(map[string]string, len(m.current.Appearance.Overrides)+2)
			for k, v := range m.current.Appearance.Overrides {
				nextOverrides[k] = v
			}
			if nextMode == "dark" {
				nextOverrides["--rh-brand-text"] = "#2dd4bf"
				nextOverrides["--rh-primary-soft"] = "rgba(20, 184, 166, 0.14)"
				nextOverrides["--rh-primary-border"] = "rgba(45, 212, 191, 0.30)"
			} else {
				nextOverrides["--rh-brand-text"] = "#0f766e"
				nextOverrides["--rh-primary-soft"] = "rgba(15, 118, 110, 0.10)"
				nextOverrides["--rh-primary-border"] = "rgba(15, 118, 110, 0.28)"
			}
			ops = append(ops, PatchOp{Path: "appearance.overrides", Value: nextOverrides})
		}
	}
	out, rev, err := m.patchLocked(PatchRequest{Caller: "user", Ops: ops})
	if err != nil {
		return cloneSettings(m.current), rev, err
	}
	return out.Settings, rev, nil
}

func (m *Manager) GetRawJSON() (string, error) {
	m.mu.RLock()
	cur := cloneSettings(m.current)
	m.mu.RUnlock()
	b, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b) + "\n", nil
}

func (m *Manager) VaultRefScanner() vault.SettingsRefScanner {
	return func(_ context.Context) (map[string][]vault.CredentialRefUsage, error) {
		s := m.Get()
		refs := make(map[string][]vault.CredentialRefUsage)
		keys := make([]string, 0, len(s.Agent.Providers))
		for k := range s.Agent.Providers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := s.Agent.Providers[k]
			if p.SecretRef != "" {
				refs[p.SecretRef] = append(refs[p.SecretRef], vault.CredentialRefUsage{
					CredRef:   p.SecretRef,
					OwnerType: "settings.provider",
					OwnerID:   k,
					Field:     "agent.providers." + k + ".secretRef",
				})
			}
		}
		for _, c := range s.Connectors {
			if c.SecretRef != "" {
				refs[c.SecretRef] = append(refs[c.SecretRef], vault.CredentialRefUsage{
					CredRef:   c.SecretRef,
					OwnerType: "settings.connector",
					OwnerID:   c.ID,
					Field:     "connectors." + c.ID + ".secretRef",
				})
			}
		}
		for _, pair := range []struct {
			field string
			ref   string
		}{
			{"probeHub.apiSecretRef", strings.TrimSpace(s.ProbeHub.APISecretRef)},
			{"probeHub.appPasswordRef", strings.TrimSpace(s.ProbeHub.AppPasswordRef)},
			{"probeHub.cfTokenSecretRef", strings.TrimSpace(s.ProbeHub.CFTokenSecretRef)},
			{"probeHub.writeSecretRef", strings.TrimSpace(s.ProbeHub.WriteSecretRef)},
			{"probeHub.readSecretRef", strings.TrimSpace(s.ProbeHub.ReadSecretRef)},
		} {
			if pair.ref != "" {
				refs[pair.ref] = append(refs[pair.ref], vault.CredentialRefUsage{
					CredRef:   pair.ref,
					OwnerType: "settings.probeHub",
					OwnerID:   "probeHub",
					Field:     pair.field,
				})
			}
		}
		return refs, nil
	}
}

// UpdateProbeHubWithRev atomically validates and persists ProbeHub settings under m.mu.Lock().
func (m *Manager) UpdateProbeHubWithRev(cfg ProbeHubSettings) (Settings, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := cloneSettings(m.current)
	cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	if cfg.Mode == "" {
		cfg.Mode = "auto"
	}
	cfg.Endpoint = strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	cfg.APISecretRef = strings.TrimSpace(cfg.APISecretRef)
	cfg.AppPasswordRef = strings.TrimSpace(cfg.AppPasswordRef)
	cfg.D1DatabaseID = strings.TrimSpace(cfg.D1DatabaseID)
	cfg.CFAccountID = strings.TrimSpace(cfg.CFAccountID)
	cfg.CFTokenSecretRef = strings.TrimSpace(cfg.CFTokenSecretRef)
	cfg.CFWorkerName = strings.ToLower(strings.TrimSpace(cfg.CFWorkerName))
	if cfg.CFWorkerName == "" {
		cfg.CFWorkerName = "cf-server-monitor"
	}
	cfg.CFWorkerURL = strings.TrimRight(strings.TrimSpace(cfg.CFWorkerURL), "/")
	cfg.CFCustomDomain = strings.TrimRight(strings.TrimSpace(cfg.CFCustomDomain), "/")
	cfg.FallbackHostID = strings.TrimSpace(cfg.FallbackHostID)
	cfg.FallbackPublicBaseURL = strings.TrimRight(strings.TrimSpace(cfg.FallbackPublicBaseURL), "/")
	if cfg.FallbackPort == 0 {
		cfg.FallbackPort = 19080
	}
	cfg.WriteSecretRef = strings.TrimSpace(cfg.WriteSecretRef)
	cfg.ReadSecretRef = strings.TrimSpace(cfg.ReadSecretRef)
	if cfg.MonthlyQuotaWarnPct == 0 {
		cfg.MonthlyQuotaWarnPct = 95
	}
	cfg.DashboardLayout = strings.ToLower(strings.TrimSpace(cfg.DashboardLayout))
	cfg.DashboardTheme = strings.ToLower(strings.TrimSpace(cfg.DashboardTheme))
	cfg.LocalThemeURL = strings.TrimRight(strings.TrimSpace(cfg.LocalThemeURL), "/")
	next.ProbeHub = cfg
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), m.rev, nil
}

// UpdateLocalProxyWithRev atomically normalizes, validates, and persists LocalProxy settings under m.mu.Lock().
func (m *Manager) UpdateLocalProxyWithRev(cfg LocalProxySettings) (Settings, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := cloneSettings(m.current)
	cfg.MixedHost = strings.TrimSpace(cfg.MixedHost)
	if cfg.MixedHost == "" {
		cfg.MixedHost = "127.0.0.1"
	}
	if !cfg.AllowLAN {
		trimmedHost := strings.Trim(cfg.MixedHost, "[]")
		if addr, err := netip.ParseAddr(trimmedHost); err == nil {
			if !addr.IsLoopback() {
				cfg.MixedHost = "127.0.0.1"
			}
		} else if !strings.EqualFold(trimmedHost, "localhost") {
			cfg.MixedHost = "127.0.0.1"
		}
	}
	if cfg.MixedPort == 0 {
		cfg.MixedPort = 7897
	}
	cfg.LastMode = strings.ToLower(strings.TrimSpace(cfg.LastMode))
	if cfg.LastMode == "" {
		cfg.LastMode = "rule"
	}
	cfg.BypassList = strings.TrimSpace(cfg.BypassList)
	cfg.CustomBinPath = strings.TrimSpace(cfg.CustomBinPath)
	cfg.MirrorURL = strings.TrimSpace(cfg.MirrorURL)
	cfg.TunMode = strings.ToLower(strings.TrimSpace(cfg.TunMode))
	if cfg.TunMode == "" || cfg.TunMode == "reserved" {
		cfg.TunMode = "disabled"
	}
	cfg.TunStack = strings.ToLower(strings.TrimSpace(cfg.TunStack))
	if cfg.TunStack == "" {
		cfg.TunStack = DefaultTunStack
	}
	cfg.TunInterfaceName = strings.TrimSpace(cfg.TunInterfaceName)
	cfg.TunAddress = strings.TrimSpace(cfg.TunAddress)
	if cfg.TunAddress == "" {
		cfg.TunAddress = DefaultTunAddress
	}
	cfg.TunExcludeProcesses = normalizeStringList(cfg.TunExcludeProcesses)
	cfg.ActiveSourceKind = strings.ToLower(strings.TrimSpace(cfg.ActiveSourceKind))
	if cfg.ActiveSourceKind == "" {
		cfg.ActiveSourceKind = "subscription_profile"
	}
	cfg.ActiveProfileID = strings.TrimSpace(cfg.ActiveProfileID)

	next.LocalProxy = cfg
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), m.rev, nil
}

func (m *Manager) ListConnectors() []ConnectorConfig {
	s := m.Get()
	if len(s.Connectors) == 0 {
		return []ConnectorConfig{}
	}
	return s.Connectors
}

func (m *Manager) GetConnector(id string) (ConnectorConfig, bool) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return ConnectorConfig{}, false
	}
	for _, c := range m.Get().Connectors {
		if strings.EqualFold(c.ID, cleanID) {
			return c, true
		}
	}
	return ConnectorConfig{}, false
}

func (m *Manager) UpsertConnectorWithRev(c ConnectorConfig) (Settings, ConnectorConfig, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := cloneSettings(m.current)
	now := time.Now().UTC().Format(time.RFC3339)
	c.ID = strings.ToLower(strings.TrimSpace(c.ID))
	c.Name = strings.TrimSpace(c.Name)
	c.BaseURL = strings.TrimSpace(c.BaseURL)
	c.AuthType = strings.ToLower(strings.TrimSpace(c.AuthType))
	if c.AuthType == "" {
		c.AuthType = "bearer"
	}
	c.AuthDescription = strings.TrimSpace(c.AuthDescription)
	c.SecretRef = strings.TrimSpace(c.SecretRef)
	c.Notes = strings.TrimSpace(c.Notes)
	c.DocURL = strings.TrimSpace(c.DocURL)
	c.PlaybookSkill = strings.ToLower(strings.TrimSpace(c.PlaybookSkill))
	c.AllowedHosts = NormalizeAllowedHosts(c.AllowedHosts)
	c.SecretPaths = normalizeStringList(c.SecretPaths)
	c.Endpoints = NormalizeConnectorEndpoints(c.Endpoints)
	c.HealthStatus = NormalizeConnectorHealthStatus(c.HealthStatus)
	c.AccountLabel = strings.TrimSpace(c.AccountLabel)
	c.Scopes = normalizeStringList(c.Scopes)
	c.MissingScopes = normalizeStringList(c.MissingScopes)
	c.ExpiresOn = strings.TrimSpace(c.ExpiresOn)
	c.LastVerifiedAt = strings.TrimSpace(c.LastVerifiedAt)
	c.LastError = strings.TrimSpace(c.LastError)
	c.KeyFingerprint = sanitizeKeyFingerprint(c.KeyFingerprint)
	if c.KeyVersion < 0 {
		c.KeyVersion = 0
	}

	idx := -1
	for i, existing := range next.Connectors {
		if existing.ID == c.ID {
			idx = i
			if c.CreatedAt == "" {
				c.CreatedAt = existing.CreatedAt
			}
			break
		}
	}
	if c.CreatedAt == "" {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	if idx >= 0 {
		next.Connectors[idx] = c
	} else {
		next.Connectors = append(next.Connectors, c)
	}
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), ConnectorConfig{}, m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), c, m.rev, nil
}

// UpdateConnectorMetadataWithRev updates ONLY low-risk documentation/catalog metadata
// (docUrl, playbookSkill, endpoints) on an already-registered connector without touching
// baseUrl, allowedHosts, authType, defaultHeaders, secretRef, secretPaths, or enabled.
func (m *Manager) UpdateConnectorMetadataWithRev(
	id, docURL, playbookSkill string,
	endpoints []ConnectorEndpoint,
	replaceEndpoints bool,
) (Settings, ConnectorConfig, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cleanID := strings.ToLower(strings.TrimSpace(id))
	next := cloneSettings(m.current)
	idx := -1
	for i, c := range next.Connectors {
		if strings.EqualFold(c.ID, cleanID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return cloneSettings(m.current), ConnectorConfig{}, m.rev, fmt.Errorf("%w: %s", ErrConnectorNotFound, id)
	}
	cur := next.Connectors[idx]
	if d := strings.TrimSpace(docURL); d != "" {
		cur.DocURL = d
	}
	if sk := strings.ToLower(strings.TrimSpace(playbookSkill)); sk != "" {
		cur.PlaybookSkill = sk
	}
	if replaceEndpoints {
		cur.Endpoints = NormalizeConnectorEndpoints(endpoints)
	} else if len(endpoints) > 0 {
		merged := make([]ConnectorEndpoint, 0, len(cur.Endpoints)+len(endpoints))
		merged = append(merged, cur.Endpoints...)
		merged = append(merged, endpoints...)
		cur.Endpoints = NormalizeConnectorEndpoints(merged)
	}
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	next.Connectors[idx] = cur
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), ConnectorConfig{}, m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), cur, m.rev, nil
}

// UpdateConnectorHealthWithRev atomically updates ONLY non-secret health metadata on an existing
// connector without ever modifying baseUrl, allowedHosts, secretRef, endpoints, or authType.
func (m *Manager) UpdateConnectorHealthWithRev(id string, upd ConnectorHealthUpdate) (Settings, ConnectorConfig, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cleanID := strings.ToLower(strings.TrimSpace(id))
	next := cloneSettings(m.current)
	idx := -1
	for i, c := range next.Connectors {
		if strings.EqualFold(c.ID, cleanID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return cloneSettings(m.current), ConnectorConfig{}, m.rev, fmt.Errorf("%w: %s", ErrConnectorNotFound, id)
	}
	cur := next.Connectors[idx]
	if st := NormalizeConnectorHealthStatus(upd.HealthStatus); st != "" {
		cur.HealthStatus = st
	}
	if upd.AccountLabel != nil {
		cur.AccountLabel = strings.TrimSpace(*upd.AccountLabel)
	}
	if upd.Scopes != nil {
		cur.Scopes = normalizeStringList(*upd.Scopes)
	}
	if upd.MissingScopes != nil {
		cur.MissingScopes = normalizeStringList(*upd.MissingScopes)
	}
	if upd.ExpiresOn != nil {
		cur.ExpiresOn = strings.TrimSpace(*upd.ExpiresOn)
	}
	if upd.LastVerifiedAt != nil {
		cur.LastVerifiedAt = strings.TrimSpace(*upd.LastVerifiedAt)
	}
	if upd.LastError != nil {
		cur.LastError = strings.TrimSpace(*upd.LastError)
	}
	if upd.KeyFingerprint != nil {
		cur.KeyFingerprint = sanitizeKeyFingerprint(*upd.KeyFingerprint)
	}
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	next.Connectors[idx] = cur
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), ConnectorConfig{}, m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), cur, m.rev, nil
}

// NormalizeConnectorEndpoints trims, uppercases HTTP methods, deduplicates by METHOD+path
// (keeping the latest metadata), and caps entries at MaxConnectorEndpoints.
func NormalizeConnectorEndpoints(in []ConnectorEndpoint) []ConnectorEndpoint {
	if len(in) == 0 {
		return nil
	}
	trimMax := func(s string, maxLen int) string {
		// Collapse newlines, tabs, and ASCII control chars so endpoint metadata stays single-line
		// and cannot break out of bullet framing when injected into system prompts.
		var sb strings.Builder
		sb.Grow(len(s))
		prevSpace := false
		for _, r := range strings.TrimSpace(s) {
			if r == '\r' || r == '\n' || r == '\t' || r < 0x20 || r == 0x7f {
				if !prevSpace {
					sb.WriteByte(' ')
					prevSpace = true
				}
				continue
			}
			sb.WriteRune(r)
			prevSpace = r == ' '
		}
		clean := strings.TrimSpace(sb.String())
		if utf8.RuneCountInString(clean) <= maxLen {
			return clean
		}
		runes := []rune(clean)
		return strings.TrimSpace(string(runes[:maxLen]))
	}
	indexByKey := make(map[string]int, len(in))
	out := make([]ConnectorEndpoint, 0, len(in))
	for _, ep := range in {
		method := strings.ToUpper(strings.TrimSpace(ep.Method))
		path := strings.TrimSpace(ep.Path)
		if method == "" || path == "" {
			continue
		}
		clean := ConnectorEndpoint{
			Method:       method,
			Path:         path,
			Summary:      trimMax(ep.Summary, 240),
			ParamsHint:   trimMax(ep.ParamsHint, 240),
			ResponseHint: trimMax(ep.ResponseHint, 240),
		}
		key := method + " " + path
		if prevIdx, exists := indexByKey[key]; exists {
			prev := out[prevIdx]
			if clean.Summary == "" {
				clean.Summary = prev.Summary
			}
			if clean.ParamsHint == "" {
				clean.ParamsHint = prev.ParamsHint
			}
			if clean.ResponseHint == "" {
				clean.ResponseHint = prev.ResponseHint
			}
			out[prevIdx] = clean
			continue
		}
		if len(out) >= MaxConnectorEndpoints {
			continue
		}
		indexByKey[key] = len(out)
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (m *Manager) SetConnectorEnabledWithRev(id string, enabled bool) (Settings, ConnectorConfig, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cleanID := strings.ToLower(strings.TrimSpace(id))
	next := cloneSettings(m.current)
	idx := -1
	for i, c := range next.Connectors {
		if strings.EqualFold(c.ID, cleanID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		if spec, ok := FindBuiltinConnectorSpec(cleanID); ok {
			preset := BuildConnectorConfigFromBuiltin(spec, spec.ID, spec.Name, "", nil)
			preset.Builtin = true
			preset.HealthStatus = "unconfigured"
			preset.Enabled = enabled
			preset.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			next.Connectors = append(next.Connectors, preset)
			idx = len(next.Connectors) - 1
		} else {
			return cloneSettings(m.current), ConnectorConfig{}, m.rev, fmt.Errorf("%w: %s", ErrConnectorNotFound, id)
		}
	} else {
		next.Connectors[idx].Enabled = enabled
		next.Connectors[idx].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), ConnectorConfig{}, m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), next.Connectors[idx], m.rev, nil
}

func (m *Manager) DeleteConnectorWithRev(id string) (Settings, ConnectorConfig, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cleanID := strings.ToLower(strings.TrimSpace(id))
	next := cloneSettings(m.current)
	idx := -1
	for i, c := range next.Connectors {
		if strings.EqualFold(c.ID, cleanID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return cloneSettings(m.current), ConnectorConfig{}, m.rev, fmt.Errorf("%w: %s", ErrConnectorNotFound, id)
	}
	removed := next.Connectors[idx]
	next.Connectors = append(next.Connectors[:idx], next.Connectors[idx+1:]...)
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), ConnectorConfig{}, m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), removed, m.rev, nil
}

func (m *Manager) ListTerminalSnippets() []TerminalSnippet {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TerminalSnippet, len(m.current.Terminal.Snippets))
	copy(out, m.current.Terminal.Snippets)
	return out
}

func (m *Manager) SaveTerminalSnippetsWithRev(snippets []TerminalSnippet) (Settings, []TerminalSnippet, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := cloneSettings(m.current)
	clean := make([]TerminalSnippet, 0, len(snippets))
	for _, sn := range snippets {
		clean = append(clean, TerminalSnippet{
			ID:       strings.TrimSpace(sn.ID),
			Label:    strings.TrimSpace(sn.Label),
			Command:  strings.TrimSpace(sn.Command),
			Category: strings.TrimSpace(sn.Category),
			AutoRun:  sn.AutoRun,
		})
	}
	next.Terminal.Snippets = clean
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), nil, m.rev, err
	}
	m.current = next
	m.rev++
	res := make([]TerminalSnippet, len(next.Terminal.Snippets))
	copy(res, next.Terminal.Snippets)
	return cloneSettings(next), res, m.rev, nil
}

func (m *Manager) UpsertTerminalSnippetWithRev(in TerminalSnippet) (Settings, TerminalSnippet, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	clean := TerminalSnippet{
		ID:       strings.TrimSpace(in.ID),
		Label:    strings.TrimSpace(in.Label),
		Command:  strings.TrimSpace(in.Command),
		Category: strings.TrimSpace(in.Category),
		AutoRun:  in.AutoRun,
	}
	next := cloneSettings(m.current)
	if next.Terminal.Snippets == nil {
		next.Terminal.Snippets = []TerminalSnippet{}
	}
	idx := -1
	for i, sn := range next.Terminal.Snippets {
		if strings.EqualFold(sn.ID, clean.ID) {
			idx = i
			break
		}
	}
	if idx >= 0 {
		next.Terminal.Snippets[idx] = clean
	} else {
		next.Terminal.Snippets = append(next.Terminal.Snippets, clean)
	}
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), TerminalSnippet{}, m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), clean, m.rev, nil
}

func (m *Manager) DeleteTerminalSnippetWithRev(id string) (Settings, TerminalSnippet, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cleanID := strings.TrimSpace(id)
	next := cloneSettings(m.current)
	idx := -1
	for i, sn := range next.Terminal.Snippets {
		if strings.EqualFold(sn.ID, cleanID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return cloneSettings(m.current), TerminalSnippet{}, m.rev, fmt.Errorf("%w: %s", ErrSnippetNotFound, id)
	}
	removed := next.Terminal.Snippets[idx]
	next.Terminal.Snippets = append(next.Terminal.Snippets[:idx], next.Terminal.Snippets[idx+1:]...)
	if next.Terminal.Snippets == nil {
		next.Terminal.Snippets = []TerminalSnippet{}
	}
	if err := m.persistLocked(next); err != nil {
		return cloneSettings(m.current), TerminalSnippet{}, m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(next), removed, m.rev, nil
}

func normalizeStringList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		clean := strings.TrimSpace(s)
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

func (m *Manager) persistLocked(s Settings) error {
	if s.Schema == "" {
		s.Schema = SettingsSchemaID
	}
	if err := ValidateSettings(s); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(m.settingsPath, data, 0o600)
}

func writeFileAtomic(dstPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(dstPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dstPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func cloneSettings(s Settings) Settings {
	out := s
	out.Appearance.Overrides = maps.Clone(s.Appearance.Overrides)
	out.Terminal.Snippets = slices.Clone(s.Terminal.Snippets)
	if s.Export != nil {
		cp := *s.Export
		out.Export = &cp
	}
	if s.Agent.Providers != nil {
		out.Agent.Providers = make(map[string]ProviderConfig, len(s.Agent.Providers))
		for k, p := range s.Agent.Providers {
			p.Models = slices.Clone(p.Models)
			out.Agent.Providers[k] = p
		}
	}
	if s.Connectors != nil {
		out.Connectors = make([]ConnectorConfig, len(s.Connectors))
		for i, c := range s.Connectors {
			c.AllowedHosts = slices.Clone(c.AllowedHosts)
			c.DefaultHeaders = maps.Clone(c.DefaultHeaders)
			c.SecretPaths = slices.Clone(c.SecretPaths)
			c.Endpoints = slices.Clone(c.Endpoints)
			c.Scopes = slices.Clone(c.Scopes)
			c.MissingScopes = slices.Clone(c.MissingScopes)
			out.Connectors[i] = c
		}
	}
	out.LocalProxy.TunExcludeProcesses = slices.Clone(s.LocalProxy.TunExcludeProcesses)
	return out
}
