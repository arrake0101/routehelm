package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"routehelm/internal/vault"
)

const SettingsSchemaID = "routehelm://schemas/settings.v1.json"

type Settings struct {
	Schema     string             `json:"$schema"`
	Appearance AppearanceSettings `json:"appearance"`
	Terminal   TerminalSettings   `json:"terminal"`
	UI         UISettings         `json:"ui"`
	Export     ExportSettings     `json:"export"`
	Agent      AgentSettings      `json:"agent"`
	Workflow   WorkflowSettings   `json:"workflow"`
	Updater    UpdaterSettings    `json:"updater"`
}

type AppearanceSettings struct {
	Mode      string            `json:"mode"`
	Theme     string            `json:"theme"`
	Density   string            `json:"density"`
	Radius    int               `json:"radius"`
	Overrides map[string]string `json:"overrides,omitempty"`
}

type TerminalSettings struct {
	FontSize     int             `json:"fontSize"`
	HeartbeatSec int             `json:"heartbeatSec"`
	Scrollback   int             `json:"scrollback"`
	Palette      TerminalPalette `json:"palette"`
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
}

type ExportSettings struct {
	RefundTicketLocale string `json:"refundTicketLocale"`
}

type AgentCapabilities struct {
	UINav            bool `json:"uiNav"`
	SettingsPatch    bool `json:"settingsPatch"`
	VPSRead          bool `json:"vpsRead"`
	LogSearch        bool `json:"logSearch"`
	WorkflowEdit     bool `json:"workflowEdit"`
	WorkflowDispatch bool `json:"workflowDispatch"`
	SSHExec          bool `json:"sshExec"`
	SFTPTransfer     bool `json:"sftpTransfer"`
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
	MirrorURL        string `json:"mirrorUrl,omitempty"`
	AutoBackupConfig bool   `json:"autoBackupConfig"`
	SkippedVersion   string `json:"skippedVersion,omitempty"`
	InstallOnQuit    bool   `json:"installOnQuit"`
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
		},
		UI: UISettings{
			Locale:         "zh-CN",
			RailExpanded:   false,
			LogBarExpanded: false,
		},
		Export: ExportSettings{
			RefundTicketLocale: "en-US",
		},
		Agent: AgentSettings{
			Autonomy:      "controlled",
			ReplyLanguage: "follow-prompt",
			Capabilities: AgentCapabilities{
				UINav:            true,
				SettingsPatch:    true,
				VPSRead:          true,
				LogSearch:        true,
				WorkflowEdit:     true,
				WorkflowDispatch: true,
				SSHExec:          true,
				SFTPTransfer:     false,
			},
			Providers: map[string]ProviderConfig{
				"magpie-local": {
					Kind:     "magpie",
					Endpoint: "http://127.0.0.1:11435/v1",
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
	}
}

type Manager struct {
	mu           sync.RWMutex
	settingsPath string
	current      Settings
	undoStack    []Settings
	pendingHITL  map[string]pendingApproval
}

func NewManager(settingsPath string) (*Manager, error) {
	m := &Manager{
		settingsPath: settingsPath,
		current:      DefaultSettings(),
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
		return refs, nil
	}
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
	if err := os.MkdirAll(filepath.Dir(m.settingsPath), 0o700); err != nil {
		return err
	}
	tmp := m.settingsPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.settingsPath)
}

func cloneSettings(s Settings) Settings {
	raw, _ := json.Marshal(s)
	var out Settings
	_ = json.Unmarshal(raw, &out)
	return out
}
