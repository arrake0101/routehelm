package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type SSEEvent struct {
	Event string `json:"event"`
	Data  any    `json:"data"`
}

type Deps struct {
	Paths  config.HomePaths
	Store  *store.Store
	Vault  *vault.Vault
	I18n   *i18n.Engine
	Config *config.Manager
	Logs   *LogBus
	SSH    *ssh.Manager
	Agent  *agent.Manager

	Shell    *ShellService
	Settings *SettingsService
	VaultSvc *VaultService
	I18nSvc  *I18nService
	LogSvc   *LogService
	HostSvc  *HostService
	SSHSvc   *SSHService
	SFTPSvc  *SFTPService
	AgentSvc *AgentService

	mu      sync.RWMutex
	emitFns []func(event string, data any)
	sseSubs map[uint64]chan SSEEvent
	nextSub uint64
}

func NewDeps(paths config.HomePaths) (*Deps, error) {
	if err := paths.EnsureDirs(); err != nil {
		return nil, err
	}
	st, err := store.Open(paths.DBPath)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	v, err := vault.Open(st.DB(), paths.VaultKeyPath)
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("open vault: %w", err)
	}
	cfgMgr, err := config.NewManager(paths.SettingsPath)
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("init config manager: %w", err)
	}
	v.SetSettingsRefScanner(cfgMgr.VaultRefScanner())

	d := &Deps{
		Paths:   paths,
		Store:   st,
		Vault:   v,
		Config:  cfgMgr,
		sseSubs: make(map[uint64]chan SSEEvent),
	}

	d.Logs = NewLogBus(v, d.Emit)
	eng, err := i18n.NewEngine(paths.LocalesDir, func(msg string) {
		d.Logs.Publish(CategoryConfig, "warn", "i18n.loader", msg, nil)
	})
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("init i18n engine: %w", err)
	}
	d.I18n = eng

	d.SSH = ssh.NewManager(st, v, cfgMgr, d.Emit, func(cat, level, source, msg string, meta map[string]any) {
		d.Logs.Publish(LogCategory(cat), level, source, msg, meta)
	})
	d.Agent = agent.NewManager(
		paths.HomeDir,
		st,
		v,
		cfgMgr,
		eng,
		sshPortBridge{deps: d},
		func(category, query string, limit int) []agent.LogEntryView {
			entries := d.Logs.List(category, query, limit)
			out := make([]agent.LogEntryView, 0, len(entries))
			for _, e := range entries {
				out = append(out, agent.LogEntryView{
					ID:        e.ID,
					Timestamp: e.Timestamp,
					Category:  string(e.Category),
					Level:     e.Level,
					Source:    e.Source,
					Message:   e.Message,
				})
			}
			return out
		},
		d.Emit,
		func(cat, level, source, msg string, meta map[string]any) {
			d.Logs.Publish(LogCategory(cat), level, source, msg, meta)
		},
	)

	d.Shell = NewShellService(d)
	d.Settings = NewSettingsService(d)
	d.VaultSvc = NewVaultService(d)
	d.I18nSvc = NewI18nService(d)
	d.LogSvc = NewLogService(d)
	d.HostSvc = NewHostService(d)
	d.SSHSvc = NewSSHService(d)
	d.SFTPSvc = NewSFTPService(d)
	d.AgentSvc = NewAgentService(d)

	d.Logs.Publish(CategorySystem, "info", "app.bootstrap", "RouteHelm v1 runtime initialized", map[string]any{
		"homeDir": paths.HomeDir,
	})
	return d, nil
}

func (d *Deps) Close() error {
	if d == nil {
		return nil
	}
	if d.Agent != nil {
		_ = d.Agent.Close()
	}
	if d.SSH != nil {
		_ = d.SSH.CloseAll()
	}
	if d.Store == nil {
		return nil
	}
	return d.Store.Close()
}

func (d *Deps) AddEmitter(fn func(event string, data any)) {
	if fn == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.emitFns = append(d.emitFns, fn)
}

func (d *Deps) SubscribeEvents() (<-chan SSEEvent, func()) {
	ch := make(chan SSEEvent, 64)
	d.mu.Lock()
	id := d.nextSub
	d.nextSub++
	d.sseSubs[id] = ch
	d.mu.Unlock()
	return ch, func() {
		d.mu.Lock()
		if existing, ok := d.sseSubs[id]; ok {
			delete(d.sseSubs, id)
			close(existing)
		}
		d.mu.Unlock()
	}
}

func scrubHITLCardPreserveToken(v *vault.Vault, card *config.HITLApprovalCard) *config.HITLApprovalCard {
	if v == nil || card == nil {
		return card
	}
	scrubbed, _ := v.ScrubAny(card).(*config.HITLApprovalCard)
	if scrubbed == nil {
		return card
	}
	scrubbed.Token = card.Token
	return scrubbed
}

func (d *Deps) Emit(event string, data any) {
	scrubbed := data
	if d.Vault != nil {
		scrubbed = d.Vault.ScrubAny(data)
		if event == "settings:hitl_required" {
			switch orig := data.(type) {
			case *config.HITLApprovalCard:
				if orig != nil {
					if sc, ok := scrubbed.(*config.HITLApprovalCard); ok && sc != nil {
						sc.Token = orig.Token
					}
				}
			case config.HITLApprovalCard:
				if sc, ok := scrubbed.(config.HITLApprovalCard); ok {
					sc.Token = orig.Token
					scrubbed = sc
				}
			}
		}
	}

	d.mu.RLock()
	fns := append([]func(string, any){}, d.emitFns...)
	subs := make([]chan SSEEvent, 0, len(d.sseSubs))
	for _, ch := range d.sseSubs {
		subs = append(subs, ch)
	}
	d.mu.RUnlock()

	for _, fn := range fns {
		fn(event, scrubbed)
	}
	ev := SSEEvent{Event: event, Data: scrubbed}
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// --- ShellService ---

type ShellService struct{ deps *Deps }

func NewShellService(deps *Deps) *ShellService { return &ShellService{deps: deps} }

type BootstrapState struct {
	Settings        config.Settings      `json:"settings"`
	EffectiveLocale string               `json:"effectiveLocale"`
	Catalog         map[string]string    `json:"catalog"`
	Locales         []i18n.LocaleInfo    `json:"locales"`
	RecentLogs      []LogEntry           `json:"recentLogs"`
	ThemePresets    []config.ThemePreset `json:"themePresets"`
	HomeDir         string               `json:"homeDir"`
}

func (s *ShellService) GetBootstrapState() BootstrapState {
	cfg := s.deps.Config.Get()
	loc := s.deps.I18n.ResolveEffectiveUILocale(cfg.UI.Locale, "zh-CN")
	return BootstrapState{
		Settings:        cfg,
		EffectiveLocale: loc,
		Catalog:         s.deps.I18n.Catalog(loc),
		Locales:         s.deps.I18n.ListLocales(),
		RecentLogs:      s.deps.Logs.List("all", "", 100),
		ThemePresets:    config.GetBuiltinPresets(),
		HomeDir:         s.deps.Paths.HomeDir,
	}
}

func (s *ShellService) SetRailExpanded(expanded bool) (config.Settings, error) {
	out, err := s.deps.Config.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "ui.railExpanded", Value: expanded}},
	})
	if err != nil {
		return s.deps.Config.Get(), err
	}
	s.deps.Emit("shell:updated", out.Settings)
	return out.Settings, nil
}

func (s *ShellService) ToggleThemeMode() (config.Settings, error) {
	cur := s.deps.Config.Get()
	nextMode := "dark"
	nextTheme := "obsidian-charcoal-v2"
	if cur.Appearance.Mode == "dark" {
		nextMode = "light"
		nextTheme = "routehelm-daylight"
	}
	out, err := s.deps.Config.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "appearance.mode", Value: nextMode},
			{Path: "appearance.theme", Value: nextTheme},
		},
	})
	if err != nil {
		return cur, err
	}
	s.deps.Emit("settings:updated", out.Settings)
	return out.Settings, nil
}

type PaletteItem struct {
	ID       string `json:"id"`
	Group    string `json:"group"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Action   string `json:"action"`
	Shortcut string `json:"shortcut,omitempty"`
}

func (s *ShellService) SearchCommandPalette(query string) []PaletteItem {
	items := []PaletteItem{
		{ID: "nav-hosts", Group: "navigation", Title: "VPS Hosts Workbench", Subtitle: "Switch to VPS asset tree & SSH workspace", Action: "route:hosts"},
		{ID: "act-add-host", Group: "action", Title: "Add VPS Host", Subtitle: "Open merchant email parser or manual VPS form", Action: "action:add-host"},
		{ID: "nav-workflows", Group: "navigation", Title: "Visual Workflow Hub", Subtitle: "Open workflow templates & n8n canvas", Action: "route:workflows"},
		{ID: "nav-settings-appearance", Group: "settings", Title: "Settings: Appearance & Theme", Subtitle: "Theme presets, density, radius, WCAG audit", Action: "settings:appearance"},
		{ID: "nav-settings-agent", Group: "settings", Title: "Settings: Models & Agent", Subtitle: "Providers, capabilities & routing", Action: "settings:agent"},
		{ID: "nav-settings-vault", Group: "settings", Title: "Settings: Credential Vault", Subtitle: "Manage vault:// encrypted credentials", Action: "settings:vault"},
		{ID: "nav-settings-general", Group: "settings", Title: "Settings: General & Language", Subtitle: "ui.locale, refundTicketLocale & updater", Action: "settings:general"},
		{ID: "act-theme-toggle", Group: "action", Title: "Toggle Light / Dark Theme", Subtitle: "Switch between 航舵晨光 and obsidian-charcoal-v2", Action: "action:toggle-theme"},
		{ID: "act-agent-drawer", Group: "action", Title: "Toggle Agent Drawer", Subtitle: "Open/close 376px right Agent drawer", Action: "action:toggle-agent", Shortcut: "Ctrl+J"},
		{ID: "act-log-toggle", Group: "action", Title: "Toggle Global Live Log Bar", Subtitle: "Expand or collapse bottom log stream", Action: "action:toggle-logs"},
	}

	if s.deps != nil && s.deps.Store != nil {
		if hosts, err := s.deps.Store.ListHosts(context.Background()); err == nil {
			for _, h := range hosts {
				addr := fmt.Sprintf("%s:%d", h.Host, h.Port)
				items = append(items,
					PaletteItem{
						ID:       "host-" + h.ID + "-ssh",
						Group:    "host",
						Title:    fmt.Sprintf("%s · SSH Terminal", h.Name),
						Subtitle: fmt.Sprintf("Open interactive PTY on %s (%s)", addr, h.CredRef),
						Action:   "host:" + h.ID + ":ssh",
					},
					PaletteItem{
						ID:       "host-" + h.ID + "-overview",
						Group:    "host",
						Title:    fmt.Sprintf("%s · Overview & Profile", h.Name),
						Subtitle: fmt.Sprintf("Inspect HostFacts, unlock matrix & refund evidence (%s)", addr),
						Action:   "host:" + h.ID + ":overview",
					},
					PaletteItem{
						ID:       "host-" + h.ID + "-sftp",
						Group:    "host",
						Title:    fmt.Sprintf("%s · SFTP Files", h.Name),
						Subtitle: fmt.Sprintf("Browse & edit remote files on %s", addr),
						Action:   "host:" + h.ID + ":sftp",
					},
				)
			}
		}
	}

	q := strings.TrimSpace(strings.ToLower(query))
	if q == "" {
		return items
	}
	out := make([]PaletteItem, 0, len(items))
	for _, it := range items {
		hay := strings.ToLower(it.Title + " " + it.Subtitle + " " + it.Group + " " + it.Action)
		if strings.Contains(hay, q) {
			out = append(out, it)
		}
	}
	return out
}

type QuitGuardStatus struct {
	Allowed bool     `json:"allowed"`
	Reasons []string `json:"reasons,omitempty"`
}

func (s *ShellService) CanQuit() QuitGuardStatus {
	var reasons []string
	if s.deps != nil && s.deps.SSH != nil {
		if n := s.deps.SSH.ActiveSSHSessions(); n > 0 {
			reasons = append(reasons, fmt.Sprintf("%d active SSH PTY session(s)", n))
		}
		if n := s.deps.SSH.ActiveSFTPTransfers(); n > 0 {
			reasons = append(reasons, fmt.Sprintf("%d active SFTP transfer(s)", n))
		}
	}
	if s.deps != nil && s.deps.Agent != nil {
		if n := s.deps.Agent.ActiveRunsCount(); n > 0 {
			reasons = append(reasons, fmt.Sprintf("%d active Agent run(s)", n))
		}
		if n := s.deps.Agent.PendingHITLCount(context.Background()); n > 0 {
			reasons = append(reasons, fmt.Sprintf("%d pending Agent HITL approval(s)", n))
		}
	}
	if len(reasons) > 0 {
		return QuitGuardStatus{Allowed: false, Reasons: reasons}
	}
	return QuitGuardStatus{Allowed: true}
}

func (s *ShellService) RequestQuit() QuitGuardStatus {
	return s.CanQuit()
}

// --- SettingsService ---

type SettingsService struct{ deps *Deps }

func NewSettingsService(deps *Deps) *SettingsService { return &SettingsService{deps: deps} }

func (s *SettingsService) GetSettings() config.Settings {
	return s.deps.Config.Get()
}

func (s *SettingsService) GetRawJSON() (string, error) {
	return s.deps.Config.GetRawJSON()
}

func (s *SettingsService) SaveRawJSON(raw, caller, approvalToken string) (config.PatchOutcome, error) {
	if strings.TrimSpace(caller) == "" {
		caller = "user"
	}
	out, err := s.deps.Config.SaveRawJSON(raw, caller, approvalToken)
	if errors.Is(err, config.ErrHITLRequired) {
		out.HITLCard = scrubHITLCardPreserveToken(s.deps.Vault, out.HITLCard)
		s.deps.Emit("settings:hitl_required", out.HITLCard)
		s.deps.Logs.Publish(CategoryConfig, "warn", "settings.raw", "HITL approval required for raw settings.json write", nil)
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if out.Applied {
		s.deps.Emit("settings:updated", out.Settings)
		s.deps.Logs.Publish(CategoryConfig, "info", "settings.raw", "settings.json saved after schema validation", nil)
	}
	return out, nil
}

func (s *SettingsService) Patch(req config.PatchRequest) (config.PatchOutcome, error) {
	out, err := s.deps.Config.Patch(req)
	if errors.Is(err, config.ErrHITLRequired) {
		out.HITLCard = scrubHITLCardPreserveToken(s.deps.Vault, out.HITLCard)
		s.deps.Emit("settings:hitl_required", out.HITLCard)
		s.deps.Logs.Publish(CategoryConfig, "warn", "settings.patch", "Blocked silent high-risk patch; HITL card generated", map[string]any{
			"caller": req.Caller,
			"token":  out.HITLCard.Token,
		})
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if out.Applied {
		s.deps.Emit("settings:updated", out.Settings)
		s.deps.Logs.Publish(CategoryConfig, "info", "settings.patch", "Applied settings patch", map[string]any{
			"caller": req.Caller,
			"count":  len(out.Diffs),
		})
	}
	return out, nil
}

func (s *SettingsService) ApprovePatch(token string) (config.Settings, error) {
	next, err := s.deps.Config.ApprovePatch(token)
	if err != nil {
		return next, err
	}
	s.deps.Emit("settings:updated", next)
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.hitl", "Approved HITL patch and persisted settings.json", nil)
	return next, nil
}

func (s *SettingsService) RejectPatch(token string) error {
	if err := s.deps.Config.RejectPatch(token); err != nil {
		return err
	}
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.hitl", "Rejected pending HITL settings patch", nil)
	return nil
}

func (s *SettingsService) UndoLast() (config.Settings, error) {
	prev, err := s.deps.Config.UndoLast()
	if err != nil {
		return prev, err
	}
	s.deps.Emit("settings:updated", prev)
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.undo", "Reverted last settings.json change", nil)
	return prev, nil
}

func (s *SettingsService) GetThemePresets() []config.ThemePreset {
	return config.GetBuiltinPresets()
}

func (s *SettingsService) ExportThemeSlice() (config.ThemeSlice, error) {
	return config.ExportThemeSlice(s.deps.Config.Get(), s.deps.Vault)
}

func (s *SettingsService) ImportThemeSlice(rawJSON string) (config.ThemeImportResult, error) {
	res, err := config.ImportThemeSlice([]byte(rawJSON))
	if err != nil {
		return res, err
	}
	ops := []config.PatchOp{
		{Path: "appearance", Value: res.Slice.Appearance},
		{Path: "terminal.palette", Value: res.Slice.TerminalPalette},
	}
	if _, perr := s.deps.Config.Patch(config.PatchRequest{Caller: "user", Ops: ops}); perr != nil {
		return res, perr
	}
	s.deps.Emit("settings:updated", s.deps.Config.Get())
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.theme", "Imported sanitized theme slice", map[string]any{
		"theme":        res.Slice.Name,
		"strippedKeys": res.StrippedKeys,
	})
	return res, nil
}

func (s *SettingsService) AuditThemeWCAG(tokens map[string]string) config.WCAGReport {
	if len(tokens) == 0 {
		tokens = config.EffectiveTokensFor(s.deps.Config.Get().Appearance)
	}
	return config.AuditWCAG(tokens)
}

// --- VaultService ---

type VaultService struct{ deps *Deps }

func NewVaultService(deps *Deps) *VaultService { return &VaultService{deps: deps} }

type StoreCredentialInput struct {
	Scope      string `json:"scope"`
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	Secret     string `json:"secret"`
	Passphrase string `json:"passphrase,omitempty"`
	Username   string `json:"username,omitempty"`
}

func (v *VaultService) ListCredentials(kindFilter string) ([]vault.CredentialMeta, error) {
	return v.deps.Vault.ListMeta(context.Background(), kindFilter)
}

func (v *VaultService) StoreCredential(input StoreCredentialInput) (vault.CredentialMeta, error) {
	meta, err := v.deps.Vault.Store(context.Background(), input.Scope, input.Label, input.Kind, vault.SecretPayload{
		Secret:     input.Secret,
		Passphrase: input.Passphrase,
		Username:   input.Username,
	})
	if err != nil {
		return vault.CredentialMeta{}, err
	}
	v.deps.Emit("vault:updated", meta)
	v.deps.Logs.Publish(CategoryVault, "info", "vault.store", "Stored encrypted credential "+meta.Ref, map[string]any{
		"ref":  meta.Ref,
		"kind": meta.Kind,
	})
	return meta, nil
}

func (v *VaultService) RotateCredential(ref string, input StoreCredentialInput) (vault.CredentialMeta, error) {
	meta, err := v.deps.Vault.RotateCredential(context.Background(), ref, vault.SecretPayload{
		Secret:     input.Secret,
		Passphrase: input.Passphrase,
		Username:   input.Username,
	})
	if err != nil {
		return vault.CredentialMeta{}, err
	}
	v.deps.Emit("vault:updated", meta)
	v.deps.Logs.Publish(CategoryVault, "info", "vault.rotate", "Rotated credential "+ref, nil)
	return meta, nil
}

func (v *VaultService) DeleteCredential(ref string) error {
	if err := v.deps.Vault.Delete(context.Background(), ref); err != nil {
		return err
	}
	v.deps.Emit("vault:updated", map[string]string{"deleted": ref})
	v.deps.Logs.Publish(CategoryVault, "info", "vault.delete", "Deleted unreferenced credential "+ref, nil)
	return nil
}

func (v *VaultService) ListReferences(ref string) ([]vault.CredentialRefUsage, error) {
	return v.deps.Vault.ListReferences(context.Background(), ref)
}

func (v *VaultService) CleanupOrphans() ([]string, error) {
	deleted, err := v.deps.Vault.CleanupOrphans(context.Background())
	if err != nil {
		return nil, err
	}
	v.deps.Emit("vault:updated", map[string]any{"cleaned": deleted})
	v.deps.Logs.Publish(CategoryVault, "info", "vault.cleanup", fmt.Sprintf("Cleaned up %d orphan credentials", len(deleted)), nil)
	return deleted, nil
}

func (v *VaultService) ExportEncryptedBackup(passphrase string) (string, error) {
	return v.deps.Vault.ExportEncryptedBackupBase64(context.Background(), passphrase)
}

func (v *VaultService) ImportEncryptedBackup(base64Blob, passphrase string) (int, error) {
	n, err := v.deps.Vault.ImportEncryptedBackupBase64(context.Background(), base64Blob, passphrase)
	if err != nil {
		return 0, err
	}
	v.deps.Emit("vault:updated", map[string]int{"restored": n})
	v.deps.Logs.Publish(CategoryVault, "info", "vault.backup_import", fmt.Sprintf("Restored %d credentials from encrypted backup", n), nil)
	return n, nil
}

func (v *VaultService) ImportLegacyFromDataDir(dataDir string) (store.LegacyImportReport, error) {
	dir := strings.TrimSpace(dataDir)
	if envDir := strings.TrimSpace(os.Getenv("ROUTEHELM_LEGACY_DATA_DIR")); envDir != "" && (dir == "" || dir == "data") {
		dir = envDir
	}
	if dir == "" {
		return store.LegacyImportReport{}, errors.New("dataDir cannot be empty")
	}
	dbPath := filepath.Join(dir, "routehelm.db")
	dpapiPath := filepath.Join(dir, "vault.key.dpapi")
	if _, err := os.Stat(dpapiPath); errors.Is(err, os.ErrNotExist) {
		dpapiPath = ""
	}
	rep, err := store.ImportLegacyReadOnly(context.Background(), dbPath, dpapiPath, v.deps.Store, v.deps.Vault)
	if err != nil {
		return rep, err
	}
	v.deps.Emit("vault:updated", rep)
	v.deps.Logs.Publish(CategoryVault, "info", "vault.legacy_import", "Completed read-only legacy import", map[string]any{
		"hosts":       rep.HostsImported,
		"credentials": rep.CredentialsImported,
		"locked":      rep.CredentialsLocked,
		"sanitized":   rep.SanitizedHints,
	})
	return rep, nil
}

// --- I18nService ---

type I18nService struct{ deps *Deps }

func NewI18nService(deps *Deps) *I18nService { return &I18nService{deps: deps} }

func (i *I18nService) ListLocales() []i18n.LocaleInfo {
	return i.deps.I18n.ListLocales()
}

func (i *I18nService) GetCatalog(locale string) map[string]string {
	return i.deps.I18n.Catalog(locale)
}

func (i *I18nService) ReloadExternalLocales() ([]i18n.LocaleInfo, error) {
	err := i.deps.I18n.ReloadExternal()
	locales := i.deps.I18n.ListLocales()
	i.deps.Emit("i18n:updated", locales)
	return locales, err
}

func (i *I18nService) SetUILocale(locale string) (config.Settings, error) {
	out, err := i.deps.Config.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "ui.locale", Value: locale}},
	})
	if err != nil {
		return i.deps.Config.Get(), err
	}
	i.deps.Emit("settings:updated", out.Settings)
	i.deps.Emit("i18n:updated", i.deps.I18n.ListLocales())
	return out.Settings, nil
}

func (i *I18nService) SetAgentReplyLanguage(policy string) (config.Settings, error) {
	out, err := i.deps.Config.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "agent.replyLanguage", Value: policy}},
	})
	if err != nil {
		return i.deps.Config.Get(), err
	}
	i.deps.Emit("settings:updated", out.Settings)
	return out.Settings, nil
}

func (i *I18nService) SetRefundTicketLocale(locale string) (config.Settings, error) {
	out, err := i.deps.Config.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "export.refundTicketLocale", Value: locale}},
	})
	if err != nil {
		return i.deps.Config.Get(), err
	}
	i.deps.Emit("settings:updated", out.Settings)
	return out.Settings, nil
}

// --- LogService ---

type LogService struct{ deps *Deps }

func NewLogService(deps *Deps) *LogService { return &LogService{deps: deps} }

func (l *LogService) ListLogs(category, query string, limit int) []LogEntry {
	return l.deps.Logs.List(category, query, limit)
}

func (l *LogService) ClearLogs() error {
	l.deps.Logs.Clear()
	return nil
}

func (l *LogService) PublishClientAudit(category, level, source, message string) LogEntry {
	return l.deps.Logs.Publish(LogCategory(category), level, source, message, nil)
}

func marshalJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
