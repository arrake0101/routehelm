package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/flow"
	"routehelm/internal/i18n"
	"routehelm/internal/probe"
	"routehelm/internal/proxy"
	"routehelm/internal/proxyservice"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/updater"
	"routehelm/internal/vault"
)

var ErrInvalidInput = errors.New("invalid input parameters")

type SSEEvent struct {
	Event   string `json:"event"`
	Data    any    `json:"data"`
	ID      string `json:"-"`
	RawJSON []byte `json:"-"`
}

const (
	sseSubscriberBufferSize = 512
	sseTerminalSendGrace    = 50 * time.Millisecond
)

type sseSubscriber struct {
	evictMu   sync.Mutex
	sendMu    sync.RWMutex
	closed    bool
	ch        chan SSEEvent
	done      chan struct{}
	closeOnce sync.Once
}

func (s *sseSubscriber) signalDone() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		if s.done != nil {
			close(s.done)
		}
	})
}

func (s *sseSubscriber) close() {
	if s == nil {
		return
	}
	// Close done FIRST to wake any grace-waiting terminal send holding sendMu.RLock(),
	// then acquire sendMu.Lock() so ch is never closed concurrently with a channel send.
	s.signalDone()
	s.sendMu.Lock()
	if !s.closed {
		s.closed = true
		if s.ch != nil {
			close(s.ch)
		}
	}
	s.sendMu.Unlock()
}

func isTerminalAgentStreamEvent(ev SSEEvent) bool {
	if ev.Event != "agent:stream" || ev.Data == nil {
		return false
	}
	var et string
	switch d := ev.Data.(type) {
	case agent.StreamEvent:
		et = d.EventType
	case *agent.StreamEvent:
		if d != nil {
			et = d.EventType
		}
	case map[string]any:
		if s, ok := d["eventType"].(string); ok {
			et = s
		}
	case map[string]string:
		et = d["eventType"]
	}
	switch strings.ToLower(strings.TrimSpace(et)) {
	case "finish", "aborted", "error":
		return true
	default:
		return false
	}
}

func deliverSSEEvent(sub *sseSubscriber, ev SSEEvent, terminal bool, appDone <-chan struct{}) {
	if sub == nil || sub.ch == nil {
		return
	}
	// Fast non-blocking path under per-subscriber sendMu.RLock() (never holds Deps.mu).
	sub.sendMu.RLock()
	if sub.closed {
		sub.sendMu.RUnlock()
		return
	}
	select {
	case sub.ch <- ev:
		sub.sendMu.RUnlock()
		return
	default:
	}
	sub.sendMu.RUnlock()
	if !terminal {
		return
	}

	// Terminal agent:stream protection: evict 1 oldest non-terminal head entry atomically
	// under sendMu.Lock() so concurrent non-terminal floods cannot steal the freed slot.
	sub.evictMu.Lock()
	defer sub.evictMu.Unlock()

	sub.sendMu.Lock()
	if sub.closed {
		sub.sendMu.Unlock()
		return
	}
	select {
	case sub.ch <- ev:
		sub.sendMu.Unlock()
		return
	default:
	}

	var poppedTerminals []SSEEvent
	evictedNonTerminal := false
	for i := 0; i < 8; i++ {
		select {
		case old, ok := <-sub.ch:
			if !ok {
				sub.sendMu.Unlock()
				return
			}
			if !isTerminalAgentStreamEvent(old) {
				evictedNonTerminal = true
			} else {
				poppedTerminals = append(poppedTerminals, old)
			}
		default:
			i = 8
		}
		if evictedNonTerminal {
			break
		}
	}

	toDeliver := append(poppedTerminals, ev)
	var remaining []SSEEvent
	for _, item := range toDeliver {
		select {
		case sub.ch <- item:
		default:
			remaining = append(remaining, item)
		}
	}
	sub.sendMu.Unlock()

	if len(remaining) == 0 {
		return
	}

	// Only reached if all 8 popped head items were already terminal events: wait up to
	// sseTerminalSendGrace under sendMu.RLock() (woken immediately by sub.done / appDone).
	sub.sendMu.RLock()
	defer sub.sendMu.RUnlock()
	if sub.closed {
		return
	}
	for _, item := range remaining {
		select {
		case sub.ch <- item:
			continue
		default:
		}
		timer := time.NewTimer(sseTerminalSendGrace)
		select {
		case sub.ch <- item:
			timer.Stop()
		case <-sub.done:
			timer.Stop()
			return
		case <-appDone:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

type Deps struct {
	Paths  config.HomePaths
	Store  *store.Store
	Vault  *vault.Vault
	I18n   *i18n.Engine
	Config *config.Manager
	Logs   *LogBus
	SSH          *ssh.Manager
	Agent        *agent.Manager
	FlowRepo     *flow.Repo
	FlowRunner   *flow.Runner
	FlowSched    *flow.Scheduler
	Subscription *subscription.Manager
	CoreService  *proxyservice.Client
	Proxy        *proxy.Manager
	Updater      *updater.Manager

	Shell           *ShellService
	Settings        *SettingsService
	VaultSvc        *VaultService
	I18nSvc         *I18nService
	LogSvc          *LogService
	HostSvc         *HostService
	SSHSvc          *SSHService
	SFTPSvc         *SFTPService
	AgentSvc        *AgentService
	FlowSvc         *FlowService
	SubscriptionSvc *SubscriptionService
	ProxySvc        *ProxyService
	ProbeHub        *probe.HubManager
	CFSMLocal       *probe.CFSMLocalServer
	ProbeSvc        *ProbeService
	SpeedtestSvc    *SpeedtestService
	UpdaterSvc      *UpdaterService

	mu                    sync.RWMutex
	emitFns               atomic.Pointer[[]func(event string, data any)]
	pathPickerFn          func(mode string) (string, error)
	pathPickerWithTitleFn func(mode, title string) (string, error)
	minimizeToTrayFn      func() error
	openMainWindowFn      func(route string) error
	hideTrayPopoverFn     func() error
	quitAppFn             func() error
	sseSubs               map[uint64]*sseSubscriber
	sseClosed             bool
	sseDone               chan struct{}
	sseCloseOnce          sync.Once
	nextSub               uint64
	settingsEmitMu        sync.Mutex
	lastSettingsEmitRev   uint64

	hostCountMu          sync.Mutex
	cachedHostCountVal   int
	cachedHostCountAt    time.Time
	cachedHostCountValid bool

	bgMu     sync.Mutex
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgClosed bool
	bgWG     sync.WaitGroup
}

func NewDeps(paths config.HomePaths) (*Deps, error) {
	// One-time read-only auto-seed from legacy ~/.routehelm into a fresh visible DataDir BEFORE opening SQLite.
	_, _ = config.SeedFromLegacyDirIfEmpty(paths)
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
	v.AddRefScanner(st.FlowVaultRefScanner())
	_, _ = st.ReconcileOrphanedFlowRuns(context.Background())
	cfgMgr.SetSecretExistsChecker(func(ctx context.Context, ref string) bool {
		_, _, err := v.Resolve(ctx, ref)
		return err == nil
	})

	bgCtx, bgCancel := context.WithCancel(context.Background())
	d := &Deps{
		Paths:    paths,
		Store:    st,
		Vault:    v,
		Config:   cfgMgr,
		sseSubs:  make(map[uint64]*sseSubscriber),
		sseDone:  make(chan struct{}),
		bgCtx:    bgCtx,
		bgCancel: bgCancel,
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

	d.Subscription = subscription.NewManager(
		paths.HomeDir,
		st,
		v,
		d.SSH,
		nil,
		d.Emit,
		func(cat, level, source, msg string, meta map[string]any) {
			d.Logs.Publish(LogCategory(cat), level, source, msg, meta)
		},
	)
	d.Subscription.SetCloudflareDeps(subscription.CloudflarePublishDeps{
		ResolveConnector: func(ctx context.Context, connectorID string) (string, string, string, error) {
			cleanID := strings.TrimSpace(connectorID)
			if cleanID == "" {
				cleanID = subscription.DefaultCloudflareConnectorID
			}
			cfg := d.Config.Get()
			merged := config.MergeBuiltinConnectors(cfg.Connectors)
			secretRef := "vault://connector/" + cleanID
			apiBase := ""
			for _, c := range merged {
				if strings.EqualFold(strings.TrimSpace(c.ID), cleanID) {
					if strings.TrimSpace(c.SecretRef) != "" {
						secretRef = strings.TrimSpace(c.SecretRef)
					}
					if strings.TrimSpace(c.BaseURL) != "" {
						apiBase = strings.TrimSpace(c.BaseURL)
					}
					break
				}
			}
			accountIDHint := ""
			if cleanID == subscription.DefaultCloudflareConnectorID {
				accountIDHint = strings.TrimSpace(cfg.ProbeHub.CFAccountID)
			}
			return secretRef, apiBase, accountIDHint, nil
		},
	})

	d.ProbeHub = probe.NewHubManager(
		cfgMgr,
		st,
		v,
		d.SSH,
		d.Emit,
		func(cat, level, source, msg string, meta map[string]any) {
			d.Logs.Publish(LogCategory(cat), level, source, msg, meta)
		},
	)
	d.ProbeHub.SetSubscriptionHealthUpdater(d.Subscription.UpdateSelfHostedNodesHealthByHost)
	d.ProbeHub.SetHostUpdatedHook(func(rec store.HostRecord) {
		d.Emit("vps:updated", rec)
	})
	d.ProbeHub.Start()

	flowDataDir := strings.TrimSpace(paths.DataDir)
	if flowDataDir == "" {
		flowDataDir = paths.HomeDir
	}
	flowRepo, err := flow.NewRepo(flowDataDir)
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("init flow repo: %w", err)
	}
	d.FlowRepo = flowRepo
	legacyMigratedMarker := filepath.Join(flowRepo.FlowsDir(), ".legacy_migrated")
	if _, lerr := os.Stat(legacyMigratedMarker); os.IsNotExist(lerr) {
		if rep, merr := flow.MigrateLegacyWorkflows(context.Background(), flowLegacyWorkflowAdapter{store: st}, flowRepo); merr == nil {
			if len(rep.Migrated) > 0 {
				d.Logs.Publish(CategoryWorkflow, "info", "flow.migrate", fmt.Sprintf("Migrated %d legacy workflow(s) to Flow v2 folder format", len(rep.Migrated)), map[string]any{
					"migrated": rep.Migrated,
				})
			}
			_ = os.WriteFile(legacyMigratedMarker, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
		}
	}
	flowStorePort := flowStoreAdapter{store: st, vault: v}
	flowConnRt := agent.NewConnectorRuntimeWithCacheDir(paths.CacheDir)
	d.FlowRunner = flow.NewRunner(flow.RunnerDeps{
		Repo:       flowRepo,
		Store:      flowStorePort,
		SSH:        flowSSHAdapter{ssh: d.SSH},
		Vault:      flowVaultAdapter{vault: v},
		Hosts:      flowHostAdapter{deps: d},
		Subs:       flowSubscriptionAdapter{deps: d},
		Probes:     flowProbeAdapter{deps: d},
		AgentJudge: flowAgentJudgeAdapter{deps: d},
		Connectors: flowConnectorAdapter{deps: d, rt: flowConnRt},
		Emit:       makeFlowEventEmitter(d),
		ResolvePhysicalLocalIPFn: func(targetHost string) net.IP {
			_, localIP, err := ssh.ResolvePhysicalNICIP("", targetHost)
			if err != nil {
				return nil
			}
			return localIP
		},
	})
	d.FlowSched = flow.NewScheduler(d.FlowRunner, flowStorePort)

	// On real desktop launches (non-test/non-override), auto-seed default official Flow v2 templates
	// once on a fresh <DataDir>/flows/ directory and pre-sign them as builtin_template so users
	// get 0-modal first-run UX while Agent mutating dispatch still passes through PolicyEngine.
	if paths.Mode != "explicit" && paths.Mode != "env" && paths.Mode != "flag" {
		seedMarker := filepath.Join(flowRepo.FlowsDir(), ".defaults_seeded")
		if _, serr := os.Stat(seedMarker); os.IsNotExist(serr) {
			if det, merr := flowRepo.MaterializeTemplate(flow.TemplateVPSOnboarding, "vps-onboarding", "", false); merr == nil {
				_, _ = d.FlowRunner.TrustFlowWithMeta(context.Background(), det.Summary.Slug, det.Summary.CodeDigest, flow.TrustedByBuiltinTemplate, flow.TrustModeDigest, flow.AppActorTemplate)
			}
			if det, merr := flowRepo.MaterializeTemplate(flow.TemplateReadOnlyInspect, "read-only-inspect", "", false); merr == nil {
				_, _ = d.FlowRunner.TrustFlowWithMeta(context.Background(), det.Summary.Slug, det.Summary.CodeDigest, flow.TrustedByBuiltinTemplate, flow.TrustModeDigest, flow.AppActorTemplate)
			}
			if det, merr := flowRepo.MaterializeTemplate(flow.TemplateNodeSpeedtestScheduled, BuiltinSpeedtestScheduleFlowSlug, "", false); merr == nil {
				_, _ = d.FlowRunner.TrustFlowWithMeta(context.Background(), det.Summary.Slug, det.Summary.CodeDigest, flow.TrustedByBuiltinTemplate, flow.TrustModeDigest, flow.AppActorTemplate)
			}
			_ = os.WriteFile(seedMarker, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
		} else if cur, gerr := flowRepo.GetFlow("vps-onboarding"); errors.Is(gerr, flow.ErrFlowNotFound) {
			// Upgrade path for existing workspaces created before vps-onboarding existed.
			if det, merr := flowRepo.MaterializeTemplate(flow.TemplateVPSOnboarding, "vps-onboarding", "", false); merr == nil {
				_, _ = d.FlowRunner.TrustFlowWithMeta(context.Background(), det.Summary.Slug, det.Summary.CodeDigest, flow.TrustedByBuiltinTemplate, flow.TrustModeDigest, flow.AppActorTemplate)
			}
		} else if gerr == nil && cur.Summary.Origin == "template" {
			// Refresh untouched built-in vps-onboarding when the official template upgrades
			// (strictly skipped if the user edited the flow on disk).
			if tr, ok, terr := flowStorePort.GetTrust(context.Background(), "vps-onboarding"); terr == nil && ok &&
				tr.TrustedBy == flow.TrustedByBuiltinTemplate && tr.CodeDigest == cur.Summary.CodeDigest {
				if det, merr := flowRepo.MaterializeTemplate(flow.TemplateVPSOnboarding, "vps-onboarding", "", true); merr == nil && det.Summary.CodeDigest != cur.Summary.CodeDigest {
					_, _ = d.FlowRunner.TrustFlowWithMeta(context.Background(), det.Summary.Slug, det.Summary.CodeDigest, flow.TrustedByBuiltinTemplate, flow.TrustModeDigest, flow.AppActorTemplate)
				}
			}
		}
	}

	d.Shell = NewShellService(d)
	d.Settings = NewSettingsService(d)
	d.VaultSvc = NewVaultService(d)
	d.I18nSvc = NewI18nService(d)
	d.LogSvc = NewLogService(d)
	d.HostSvc = NewHostService(d)
	d.Agent.SetHostCreatorPort(agentHostCreatorBridge{deps: d})
	d.SSHSvc = NewSSHService(d)
	d.SFTPSvc = NewSFTPService(d)
	d.AgentSvc = NewAgentService(d)
	d.FlowSvc = NewFlowService(d)
	d.SubscriptionSvc = NewSubscriptionService(d)
	coreDataDir := strings.TrimSpace(paths.DataDir)
	if coreDataDir == "" {
		coreDataDir = paths.HomeDir
	}
	d.CoreService = proxyservice.NewClient(coreDataDir)
	d.Proxy = newAppProxyManager(d)
	d.ProxySvc = NewProxyService(d)
	v.AddRefScanner(d.ProxySvc.vaultRefScanner())
	d.AddEmitter(func(event string, _ any) {
		if event == "vps:updated" {
			d.invalidateHostCountCache()
			if d.ProxySvc != nil {
				d.ProxySvc.scheduleAntiLoopReload()
			}
		}
	})
	d.ProbeHub.SetCacheDir(paths.CacheDir)
	d.CFSMLocal = probe.NewCFSMLocalServer(probe.CFSMLocalServerConfig{
		Hub:      d.ProbeHub,
		Config:   cfgMgr,
		Store:    st,
		HomeDir:  paths.HomeDir,
		CacheDir: paths.CacheDir,
	})
	d.ProbeSvc = NewProbeService(d)
	d.SpeedtestSvc = NewSpeedtestService(d)
	d.Agent.SetSubscriptionPort(agentSubscriptionPortBridge{deps: d})
	d.Agent.SetSubscriptionRouteTestPort(agentSubscriptionPortBridge{deps: d})
	d.Agent.SetSFTPChmodPort(sshPortBridge{deps: d})
	d.Agent.SetTerminalSnippetPort(agentTerminalSnippetPortBridge{deps: d})
	d.Agent.SetProbeHubPort(agentProbeHubPortBridge{deps: d})
	d.Agent.SetDirectNICPort(agentDirectNICPortBridge{deps: d})
	d.Agent.SetProxyStatusPort(agentProxyStatusPortBridge{deps: d})
	d.Agent.SetSpeedtestPort(agentSpeedtestPortBridge{deps: d})
	d.Agent.SetFlowAgentPort(flowAgentPortAdapter{deps: d})
	d.Agent.SetInitStatusPort(agentInitStatusPortBridge{deps: d})
	onConnAuthExpired := func(connectorID string, _ int, reason string) {
		if d.Settings != nil {
			d.Settings.MarkConnectorExpired(connectorID, reason)
		}
	}
	d.Agent.SetConnectorAuthExpiredCallback(onConnAuthExpired)
	flowConnRt.SetOnAuthExpired(onConnAuthExpired)
	d.FlowSched.Start(d.bgCtx)

	d.Updater = updater.NewManager(updater.ManagerConfig{
		Paths:  paths,
		Store:  st,
		Vault:  v,
		Config: cfgMgr,
		Emit:   d.Emit,
		Log: func(cat, level, source, msg string, meta map[string]any) {
			d.Logs.Publish(LogCategory(cat), level, source, msg, meta)
		},
		InspectGuard: func(ctx context.Context) updater.RestartGuardStatus {
			return d.inspectActiveTasks(ctx, false)
		},
		TerminateTasks: func(_ context.Context) error {
			if d.ProxySvc != nil {
				d.ProxySvc.cancelBackgroundTimers()
			}
			if d.Proxy != nil {
				shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = d.Proxy.Shutdown(shutCtx)
				cancel()
			}
			if d.CFSMLocal != nil {
				_ = d.CFSMLocal.Close()
			}
			if d.ProbeHub != nil {
				d.ProbeHub.Close()
			}
			if d.SpeedtestSvc != nil {
				d.SpeedtestSvc.Close()
			}
			if d.FlowSched != nil {
				d.FlowSched.Stop()
			}
			if d.FlowSvc != nil {
				d.FlowSvc.CancelAllActiveRuns()
			}
			if d.Agent != nil {
				_ = d.Agent.Close()
			}
			if d.SSH != nil {
				_ = d.SSH.CloseAll()
			}
			return nil
		},
		OnRollback: func(ctx context.Context) {
			if d.SSH != nil {
				_ = d.SSH.CloseAll()
			}
			if d.ProbeHub != nil {
				_ = d.ProbeHub.Reconnect()
			}
			d.Emit("flow:updated", map[string]any{"action": "rollback"})
		},
	})
	d.UpdaterSvc = NewUpdaterService(d)
	d.Agent.SetUpdaterPort(agentUpdaterBridge{deps: d})
	d.Updater.StartScheduleLoop()
	d.ProxySvc.startAutoRestoreIfConfigured()
	d.ProxySvc.startRemoteProfileAutoUpdater()

	// Defer bounded SQLite retention pruning past cold startup (45s) so it never competes
	// with initial UI reads or smoke-exit, and gate by a 24h app_kv timestamp.
	d.goBackground(func(bgCtx context.Context) {
		const pruneKVKey = "retention_last_pruned_at"
		runIfDue := func() {
			if d.Store == nil {
				return
			}
			if raw, err := d.Store.GetKV(bgCtx, pruneKVKey); err == nil && raw != "" {
				if ts, perr := time.Parse(time.RFC3339, strings.TrimSpace(raw)); perr == nil && time.Since(ts) < 24*time.Hour {
					return
				}
			}
			if _, err := d.Store.PruneRetention(bgCtx); err == nil {
				_ = d.Store.SetKV(bgCtx, pruneKVKey, time.Now().UTC().Format(time.RFC3339))
			}
		}
		startupDelay := time.NewTimer(45 * time.Second)
		select {
		case <-bgCtx.Done():
			startupDelay.Stop()
			return
		case <-startupDelay.C:
		}
		runIfDue()
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-bgCtx.Done():
				return
			case <-ticker.C:
				runIfDue()
			}
		}
	})

	d.Logs.Publish(CategorySystem, "info", "app.bootstrap", "RouteHelm v1 runtime initialized", map[string]any{
		"homeDir": paths.HomeDir,
	})
	return d, nil
}

func (d *Deps) isClosing() bool {
	if d == nil {
		return true
	}
	d.bgMu.Lock()
	closed := d.bgClosed
	d.bgMu.Unlock()
	return closed
}

func (d *Deps) invalidateHostCountCache() {
	if d == nil {
		return
	}
	d.hostCountMu.Lock()
	d.cachedHostCountValid = false
	d.hostCountMu.Unlock()
}

func (d *Deps) cachedHostCount(ctx context.Context) int {
	if d == nil || d.Store == nil {
		return 0
	}
	d.hostCountMu.Lock()
	if d.cachedHostCountValid && time.Since(d.cachedHostCountAt) < 2*time.Second {
		n := d.cachedHostCountVal
		d.hostCountMu.Unlock()
		return n
	}
	d.hostCountMu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	n := 0
	if count, err := d.Store.CountHosts(ctx); err == nil {
		n = count
	}
	d.hostCountMu.Lock()
	d.cachedHostCountVal = n
	d.cachedHostCountAt = time.Now()
	d.cachedHostCountValid = true
	d.hostCountMu.Unlock()
	return n
}

func (d *Deps) goBackground(fn func(ctx context.Context)) bool {
	if d == nil || fn == nil {
		return false
	}
	d.bgMu.Lock()
	if d.bgClosed || d.bgCtx == nil {
		d.bgMu.Unlock()
		return false
	}
	ctx := d.bgCtx
	d.bgWG.Add(1)
	d.bgMu.Unlock()
	go func() {
		defer d.bgWG.Done()
		fn(ctx)
	}()
	return true
}

func (d *Deps) Close() error {
	if d == nil {
		return nil
	}
	// Signal any grace-waiting terminal sends immediately, detach subscribers under d.mu.Lock(),
	// then close each subscriber outside d.mu so Close() never nests d.mu with per-subscriber locks.
	d.sseCloseOnce.Do(func() {
		if d.sseDone != nil {
			close(d.sseDone)
		}
	})
	d.mu.Lock()
	d.sseClosed = true
	toClose := make([]*sseSubscriber, 0, len(d.sseSubs))
	for id, sub := range d.sseSubs {
		delete(d.sseSubs, id)
		toClose = append(toClose, sub)
	}
	d.mu.Unlock()
	for _, sub := range toClose {
		sub.close()
	}

	d.bgMu.Lock()
	d.bgClosed = true
	cancel := d.bgCancel
	d.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if d.ProxySvc != nil {
		d.ProxySvc.cancelBackgroundTimers()
	}
	if d.SpeedtestSvc != nil {
		d.SpeedtestSvc.Close()
	}
	// Wait for all tracked background goroutines (AutoRestore, debounced Anti-Loop reload, probes)
	// to exit BEFORE Proxy.Shutdown() so no in-flight background task can resurrect Sidecar after shutdown!
	d.bgWG.Wait()
	if d.Proxy != nil {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = d.Proxy.Shutdown(shutCtx)
		shutCancel()
	}
	if d.CFSMLocal != nil {
		_ = d.CFSMLocal.Close()
	}
	if d.ProbeHub != nil {
		d.ProbeHub.Close()
	}
	if d.Subscription != nil {
		d.Subscription.Close()
	}
	if d.FlowSched != nil {
		d.FlowSched.Stop()
	}
	if d.FlowSvc != nil {
		d.FlowSvc.CancelAllActiveRuns()
	}
	if d.Agent != nil {
		_ = d.Agent.Close()
	}
	if d.SSH != nil {
		_ = d.SSH.CloseAll()
	}
	if d.Updater != nil {
		d.Updater.StopBackground()
		_ = d.Updater.ApplyStagedOnQuit(context.Background())
		_ = d.Updater.Close()
	}
	if d.Vault != nil {
		_ = d.Vault.Close()
	}
	if d.Store == nil {
		return nil
	}
	return d.Store.Close()
}

// Shutdown gracefully stops the local proxy Sidecar and closes all runtime resources.
func (d *Deps) Shutdown(ctx context.Context) error {
	if d == nil {
		return nil
	}
	if d.ProxySvc != nil {
		d.ProxySvc.cancelBackgroundTimers()
	}
	if d.Proxy != nil {
		if ctx == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		_ = d.Proxy.Shutdown(ctx)
	}
	return d.Close()
}

func (d *Deps) AddEmitter(fn func(event string, data any)) {
	if fn == nil {
		return
	}
	d.mu.Lock()
	var prev []func(event string, data any)
	if p := d.emitFns.Load(); p != nil {
		prev = *p
	}
	next := make([]func(event string, data any), len(prev)+1)
	copy(next, prev)
	next[len(prev)] = fn
	d.emitFns.Store(&next)
	d.mu.Unlock()
}

func (d *Deps) SetLocalPathPicker(fn func(mode string) (string, error)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pathPickerFn = fn
}

func (d *Deps) SetLocalPathPickerWithTitle(fn func(mode, title string) (string, error)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pathPickerWithTitleFn = fn
}

func (d *Deps) SetMinimizeToTray(fn func() error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.minimizeToTrayFn = fn
}

func (d *Deps) SetOpenMainWindow(fn func(route string) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.openMainWindowFn = fn
}

func (d *Deps) SetHideTrayPopover(fn func() error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hideTrayPopoverFn = fn
}

func (d *Deps) SetQuitApp(fn func() error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.quitAppFn = fn
}

func (d *Deps) MinimizeToTray() error {
	if d == nil {
		return nil
	}
	d.mu.RLock()
	fn := d.minimizeToTrayFn
	d.mu.RUnlock()
	if fn != nil {
		if err := fn(); err != nil {
			return err
		}
	}
	d.Emit("shell:minimized_to_tray", map[string]bool{"ok": true})
	return nil
}

func (d *Deps) OpenMainWindow(route string) error {
	if d == nil {
		return nil
	}
	cleanRoute := strings.TrimSpace(route)
	d.mu.RLock()
	hideFn := d.hideTrayPopoverFn
	openFn := d.openMainWindowFn
	d.mu.RUnlock()
	if hideFn != nil {
		if err := hideFn(); err != nil {
			return err
		}
	}
	if openFn != nil {
		if err := openFn(cleanRoute); err != nil {
			return err
		}
	}
	if cleanRoute != "" {
		d.Emit("agent:ui_nav", map[string]any{"route": cleanRoute})
	}
	return nil
}

func (d *Deps) HideTrayPopover() error {
	if d == nil {
		return nil
	}
	d.mu.RLock()
	hideFn := d.hideTrayPopoverFn
	d.mu.RUnlock()
	if hideFn != nil {
		return hideFn()
	}
	return nil
}

func (d *Deps) QuitApp() error {
	if d == nil {
		return nil
	}
	d.mu.RLock()
	hideFn := d.hideTrayPopoverFn
	openFn := d.openMainWindowFn
	quitFn := d.quitAppFn
	d.mu.RUnlock()
	if hideFn != nil {
		_ = hideFn()
	}
	if d.Shell != nil {
		st := d.Shell.CanQuit()
		if !st.Allowed {
			if openFn != nil {
				_ = openFn("")
			}
			d.Emit("shell:quit_blocked", st)
			return nil
		}
	}
	if quitFn != nil {
		return quitFn()
	}
	return nil
}

func (d *Deps) PromptTunPrivilege(errMsg string, startProxy bool) error {
	if d == nil {
		return nil
	}
	d.mu.RLock()
	hideFn := d.hideTrayPopoverFn
	openFn := d.openMainWindowFn
	d.mu.RUnlock()
	if hideFn != nil {
		_ = hideFn()
	}
	if openFn != nil {
		if err := openFn("proxy"); err != nil {
			return err
		}
	}
	d.Emit("agent:ui_nav", map[string]any{"route": "proxy", "tab": "overview"})
	d.Emit("proxy:tun_privilege_required", map[string]any{
		"source":     "tray",
		"startProxy": startProxy,
		"error":      strings.TrimSpace(errMsg),
	})
	return nil
}

func (d *Deps) PickLocalPath(mode string) (string, error) {
	return d.PickLocalPathWithTitle(mode, "")
}

func (d *Deps) PickLocalPathWithTitle(mode, title string) (string, error) {
	d.mu.RLock()
	fnWithTitle := d.pathPickerWithTitleFn
	fn := d.pathPickerFn
	d.mu.RUnlock()
	cleanMode := strings.ToLower(strings.TrimSpace(mode))
	cleanTitle := strings.TrimSpace(title)
	if fnWithTitle != nil {
		return fnWithTitle(cleanMode, cleanTitle)
	}
	if fn == nil {
		// Graceful fallback in headless HTTP mode: empty string tells UI to use manual path input
		return "", nil
	}
	return fn(cleanMode)
}

func (d *Deps) SubscribeEvents() (<-chan SSEEvent, func()) {
	sub := &sseSubscriber{
		ch:   make(chan SSEEvent, sseSubscriberBufferSize),
		done: make(chan struct{}),
	}
	d.mu.Lock()
	if d.sseClosed {
		d.mu.Unlock()
		sub.close()
		return sub.ch, func() {}
	}
	if d.sseSubs == nil {
		d.sseSubs = make(map[uint64]*sseSubscriber)
	}
	id := d.nextSub
	d.nextSub++
	d.sseSubs[id] = sub
	d.mu.Unlock()
	return sub.ch, func() {
		var toClose *sseSubscriber
		d.mu.Lock()
		if existing, ok := d.sseSubs[id]; ok {
			delete(d.sseSubs, id)
			toClose = existing
		}
		d.mu.Unlock()
		if toClose != nil {
			toClose.close()
		} else {
			sub.close()
		}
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
	if event == "settings:updated" {
		if s, ok := data.(config.Settings); ok {
			d.emitSettingsUpdated(0, s)
			return
		}
		if d.Config != nil {
			cur, rev := d.Config.GetWithRev()
			d.emitSettingsUpdated(rev, cur)
			return
		}
	}
	d.emitInternal(event, data, "")
}

func (d *Deps) emitSettingsUpdated(rev uint64, s config.Settings) {
	if d == nil {
		return
	}
	d.settingsEmitMu.Lock()
	defer d.settingsEmitMu.Unlock()
	if rev == 0 && d.Config != nil {
		s, rev = d.Config.GetWithRev()
	}
	if rev > 0 && rev <= d.lastSettingsEmitRev {
		return
	}
	if rev > 0 {
		d.lastSettingsEmitRev = rev
	}
	var evID string
	if rev > 0 {
		evID = strconv.FormatUint(rev, 10)
	}
	d.emitInternal("settings:updated", s, evID)
}

func (d *Deps) emitInternal(event string, data any, evID string) {
	scrubbed := data
	if d.Vault != nil {
		switch typed := data.(type) {
		case LogEntry:
			// Only skip re-scrubbing when the entry was explicitly produced and scrubbed by LogBus.Publish.
			if event != "logs:entry" || !typed.preScrubbed {
				scrubbed = d.Vault.ScrubAny(data)
			}
		case proxy.ProxyLogEntry:
			// Fast typed path: ClashClient.scrub already scrubbed proxy log entries via d.Vault.ScrubText.
			if event != proxy.EventProxyLog {
				if typed.Payload != "" {
					typed.Payload = d.Vault.ScrubText(typed.Payload)
				}
			}
			scrubbed = typed
		case proxy.TrafficSample, *proxy.TrafficSample, proxy.MemorySample, *proxy.MemorySample:
			// Pure numeric telemetry structs (int64 fields only); provably cannot carry secret strings.
			scrubbed = typed
		case ssh.StreamChunk:
			// Fast typed path for high-frequency PTY chunks without reflection overhead.
			if typed.Data != "" {
				typed.Data = d.Vault.ScrubText(typed.Data)
			}
			if typed.Error != "" {
				typed.Error = d.Vault.ScrubText(typed.Error)
			}
			if typed.State != "" {
				typed.State = d.Vault.ScrubText(typed.State)
			}
			scrubbed = typed
		default:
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
	}

	if fnsPtr := d.emitFns.Load(); fnsPtr != nil {
		for _, fn := range *fnsPtr {
			fn(event, scrubbed)
		}
	}
	// In HTTP headless mode, PTY bytes stream over dedicated /api/ws/ssh/* WebSockets;
	// do not flood the 512-slot SSE bus with ssh:data and starve agent:stream / hitl / settings events!
	if event == "ssh:data" {
		return
	}
	ev := SSEEvent{Event: event, Data: scrubbed, ID: evID}
	terminal := isTerminalAgentStreamEvent(ev)
	d.mu.RLock()
	appDone := d.sseDone
	var subs []*sseSubscriber
	if len(d.sseSubs) > 0 {
		subs = make([]*sseSubscriber, 0, len(d.sseSubs))
		for _, sub := range d.sseSubs {
			subs = append(subs, sub)
		}
	}
	d.mu.RUnlock()
	if len(subs) == 0 {
		return
	}
	if raw, merr := json.Marshal(ev.Data); merr == nil {
		ev.RawJSON = raw
	}
	for _, sub := range subs {
		deliverSSEEvent(sub, ev, terminal, appDone)
	}
}

// --- ShellService ---

type ShellService struct{ deps *Deps }

func NewShellService(deps *Deps) *ShellService { return &ShellService{deps: deps} }

type BootstrapCronSession struct {
	ScheduleID string `json:"scheduleId"`
	Slug       string `json:"slug"`
	Name       string `json:"name"`
	CronExpr   string `json:"cronExpr"`
	Kind       string `json:"kind"`
}

type BootstrapState struct {
	Settings            config.Settings           `json:"settings"`
	EffectiveLocale     string                    `json:"effectiveLocale"`
	Catalog             map[string]string         `json:"catalog,omitempty"`
	Locales             []i18n.LocaleInfo         `json:"locales"`
	RecentLogs          []LogEntry                `json:"recentLogs"`
	ThemePresets        []config.ThemePreset      `json:"themePresets"`
	Credentials         []vault.CredentialMeta    `json:"credentials"`
	UnreadCronCount     int                       `json:"unreadCronCount"`
	CronSessions        []BootstrapCronSession    `json:"cronSessions"`
	UpdaterStatus       *updater.StatusDTO        `json:"updaterStatus,omitempty"`
	SetupInbox          *SetupInboxStatus         `json:"setupInbox,omitempty"`
	ProxyStatus         *ProxyRuntimeStatusDTO    `json:"proxyStatus,omitempty"`
	MonitorSnapshot     *probe.MonitorSnapshotDTO `json:"monitorSnapshot,omitempty"`
	HomeDir             string                    `json:"homeDir"`
	DataDir             string                    `json:"dataDir"`
	CacheDir            string                    `json:"cacheDir"`
	DataDirMode         string                    `json:"dataDirMode,omitempty"`
	NeedsDataDirConfirm bool                      `json:"needsDataDirConfirm,omitempty"`
	LegacyDir           string                    `json:"legacyDir,omitempty"`
	LegacyDetected      bool                      `json:"legacyDetected,omitempty"`
}

func (s *ShellService) GetBootstrapState() BootstrapState {
	return s.getBootstrapState(false)
}

func (s *ShellService) getBootstrapState(includeCatalog bool) BootstrapState {
	if s == nil || s.deps == nil {
		return BootstrapState{
			Locales:      []i18n.LocaleInfo{},
			RecentLogs:   []LogEntry{},
			ThemePresets: config.GetBuiltinPresets(),
			Credentials:  []vault.CredentialMeta{},
			CronSessions: []BootstrapCronSession{},
		}
	}
	ctx := context.Background()
	cfg := config.DefaultSettings()
	if s.deps.Config != nil {
		cfg = s.deps.Config.Get()
	}
	loc := "zh-CN"
	locales := []i18n.LocaleInfo{}
	var catalog map[string]string
	if s.deps.I18n != nil {
		loc = s.deps.I18n.ResolveEffectiveUILocale(cfg.UI.Locale, "zh-CN")
		if includeCatalog {
			catalog = s.deps.I18n.Catalog(loc)
		}
		if list := s.deps.I18n.ListLocales(); list != nil {
			locales = list
		}
	}
	recentLogs := []LogEntry{}
	if s.deps.Logs != nil {
		if list := s.deps.Logs.List("all", "", 100); list != nil {
			recentLogs = list
		}
	}
	creds := []vault.CredentialMeta{}
	if s.deps.Vault != nil {
		if list, err := s.deps.Vault.ListMeta(ctx, ""); err == nil && list != nil {
			creds = list
		}
	}
	unreadCron := 0
	if s.deps.Agent != nil {
		unreadCron = s.deps.Agent.UnreadCronCount(ctx)
	}
	cronSessions := []BootstrapCronSession{}
	if s.deps.Store != nil {
		if scheds, err := s.deps.Store.ListEnabledFlowSchedules(ctx); err == nil && len(scheds) > 0 {
			cronSessions = make([]BootstrapCronSession, 0, len(scheds))
			for idx, sch := range scheds {
				schedID := strings.TrimSpace(sch.ID)
				if schedID == "" {
					schedID = strconv.Itoa(idx)
				}
				name := strings.TrimSpace(sch.Name)
				if name == "" {
					name = sch.Slug
				}
				cronSessions = append(cronSessions, BootstrapCronSession{
					ScheduleID: schedID,
					Slug:       sch.Slug,
					Name:       name,
					CronExpr:   sch.CronExpr,
					Kind:       "CRON",
				})
			}
		}
	}
	var updSt *updater.StatusDTO
	if s.deps.Updater != nil {
		st := s.deps.Updater.GetStatus()
		updSt = &st
	}
	var setupInbox *SetupInboxStatus
	if s.deps.Settings != nil {
		inbox := s.deps.Settings.GetSetupInboxStatus()
		setupInbox = &inbox
	}
	var proxyStatus *ProxyRuntimeStatusDTO
	if s.deps.ProxySvc != nil && s.deps.Proxy != nil {
		if st, err := s.deps.ProxySvc.GetStatus(); err == nil {
			proxyStatus = &st
		}
	}
	var monitorSnap *probe.MonitorSnapshotDTO
	if s.deps.ProbeSvc != nil && s.deps.ProbeHub != nil {
		snap := s.deps.ProbeSvc.GetMonitorSnapshot()
		monitorSnap = &snap
	}
	return BootstrapState{
		Settings:            cfg,
		EffectiveLocale:     loc,
		Catalog:             catalog,
		Locales:             locales,
		RecentLogs:          recentLogs,
		ThemePresets:        config.GetBuiltinPresets(),
		Credentials:         creds,
		UnreadCronCount:     unreadCron,
		CronSessions:        cronSessions,
		UpdaterStatus:       updSt,
		SetupInbox:          setupInbox,
		ProxyStatus:         proxyStatus,
		MonitorSnapshot:     monitorSnap,
		HomeDir:             s.deps.Paths.HomeDir,
		DataDir:             s.deps.Paths.DataDir,
		CacheDir:            s.deps.Paths.CacheDir,
		DataDirMode:         s.deps.Paths.Mode,
		NeedsDataDirConfirm: s.deps.Paths.NeedsConfirm,
		LegacyDir:           s.deps.Paths.LegacyDir,
		LegacyDetected:      s.deps.Paths.LegacyDetected,
	}
}

func (s *ShellService) SetRailExpanded(expanded bool) (config.Settings, error) {
	out, _, err := s.setRailExpandedWithRev(expanded)
	return out, err
}

func (s *ShellService) setRailExpandedWithRev(expanded bool) (config.Settings, uint64, error) {
	out, rev, err := s.deps.Config.PatchWithRev(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "ui.railExpanded", Value: expanded}},
	})
	if err != nil {
		cur, curRev := s.deps.Config.GetWithRev()
		return cur, curRev, err
	}
	s.deps.Emit("shell:updated", out.Settings)
	return out.Settings, rev, nil
}

func (s *ShellService) ToggleThemeMode() (config.Settings, error) {
	out, _, err := s.toggleThemeModeWithRev()
	return out, err
}

func (s *ShellService) toggleThemeModeWithRev() (config.Settings, uint64, error) {
	next, rev, err := s.deps.Config.ToggleThemeMode()
	if err != nil {
		return next, rev, err
	}
	s.deps.emitSettingsUpdated(rev, next)
	return next, rev, nil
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
	loc := "zh-CN"
	if s.deps != nil && s.deps.I18n != nil && s.deps.Config != nil {
		loc = s.deps.I18n.ResolveEffectiveUILocale(s.deps.Config.Get().UI.Locale, "zh-CN")
	}
	isZh := strings.HasPrefix(strings.ToLower(loc), "zh")

	var items []PaletteItem
	if isZh {
		items = []PaletteItem{
			{ID: "nav-agent", Group: "navigation", Title: "对话", Subtitle: "打开全屏对话工作区，执行主机建档、流程运行与智能排障", Action: "route:agent"},
			{ID: "nav-hosts", Group: "navigation", Title: "主机与运维工作台", Subtitle: "切换至主机列表、SSH 终端与 SFTP 文件工作区", Action: "route:hosts"},
			{ID: "act-add-host", Group: "action", Title: "添加主机", Subtitle: "添加新主机并在凭据保险箱中加密绑定 SSH 凭据", Action: "action:add-host"},
			{ID: "nav-workflows", Group: "navigation", Title: "运维流程", Subtitle: "打开内置标准化上线 Runbook、自建脚本流程与定时调度", Action: "route:workflows"},
			{ID: "nav-subscriptions", Group: "navigation", Title: "节点与订阅", Subtitle: "管理自建与外部节点池、分级路由与订阅发布", Action: "route:subscriptions"},
			{ID: "nav-proxy", Group: "navigation", Title: "本机代理", Subtitle: "控制本机 sing-box 代理内核、切换节点、查看连接与路由规则", Action: "route:proxy"},
			{ID: "act-workflow-generate", Group: "workflow", Title: "AI 生成运维流程", Subtitle: "打开对话工作区并开始生成标准化脚本流程草案", Action: "workflow:generate"},
			{ID: "nav-settings-appearance", Group: "settings", Title: "设置：外观与主题", Subtitle: "主题风格、界面密度、圆角与对比度检查", Action: "settings:appearance"},
			{ID: "nav-settings-agent", Group: "settings", Title: "设置：模型与 AI 助手", Subtitle: "模型服务商、权限开关与默认模型路由", Action: "settings:agent"},
			{ID: "nav-settings-vault", Group: "settings", Title: "设置：凭据保险箱", Subtitle: "管理本地加密凭据与安全句柄引用", Action: "settings:vault"},
			{ID: "nav-settings-probe-hub", Group: "settings", Title: "设置：探针中枢", Subtitle: "配置双模探针中枢（Cloudflare 优先 / 主机兜底）与实时遥测推送", Action: "settings:probeHub"},
			{ID: "nav-settings-local-proxy", Group: "settings", Title: "设置：本机代理与内核", Subtitle: "管理 sing-box 内核、端口、局域网共享与绕过列表", Action: "settings:localProxy"},
			{ID: "nav-settings-general", Group: "settings", Title: "设置：通用与语言", Subtitle: "界面语言与软件更新策略", Action: "settings:general"},
			{ID: "act-theme-toggle", Group: "action", Title: "切换浅色 / 暗色主题", Subtitle: "在 航舵晨光 与 深空炭黑 主题之间切换", Action: "action:toggle-theme"},
			{ID: "act-locale-en-us", Group: "settings", Title: "切换界面语言：English (en-US)", Subtitle: "将界面语言切换为 English (en-US)", Action: "locale:set:en-US"},
			{ID: "act-locale-zh-cn", Group: "settings", Title: "切换界面语言：简体中文 (zh-CN)", Subtitle: "将界面语言切换为 简体中文 (zh-CN)", Action: "locale:set:zh-CN"},
			{ID: "act-check-updates", Group: "action", Title: "检查软件更新", Subtitle: "按当前更新通道与网络代理检查最新签名版本", Action: "action:check-updates"},
			{ID: "act-agent-drawer", Group: "action", Title: "切换 AI 助手面板", Subtitle: "展开或收起右侧 AI 助手面板", Action: "action:toggle-agent", Shortcut: "Ctrl+J"},
			{ID: "act-log-toggle", Group: "action", Title: "切换实时运行日志", Subtitle: "展开或收起底部实时日志流", Action: "action:toggle-logs"},
		}
	} else {
		items = []PaletteItem{
			{ID: "nav-agent", Group: "navigation", Title: "Chat", Subtitle: "Open the full-screen Chat workspace for host onboarding, runbooks, and troubleshooting", Action: "route:agent"},
			{ID: "nav-hosts", Group: "navigation", Title: "Hosts Workbench", Subtitle: "Switch to hosts list, SSH terminal & SFTP workspace", Action: "route:hosts"},
			{ID: "act-add-host", Group: "action", Title: "Add Host", Subtitle: "Add a new host and bind encrypted SSH credentials in Credential Vault", Action: "action:add-host"},
			{ID: "nav-workflows", Group: "navigation", Title: "Flow Runbooks", Subtitle: "Open built-in onboarding runbooks, custom script flows & schedules", Action: "route:workflows"},
			{ID: "nav-subscriptions", Group: "navigation", Title: "Nodes & Subscriptions", Subtitle: "Manage proxy node pools, tiered routing & subscription publishing", Action: "route:subscriptions"},
			{ID: "nav-proxy", Group: "navigation", Title: "Local Proxy", Subtitle: "Control local sing-box proxy runtime, switch nodes, inspect connections & rules", Action: "route:proxy"},
			{ID: "act-workflow-generate", Group: "workflow", Title: "Generate Flow Runbook with AI", Subtitle: "Open Chat workspace with runbook authoring context", Action: "workflow:generate"},
			{ID: "nav-settings-appearance", Group: "settings", Title: "Settings: Appearance & Theme", Subtitle: "Theme presets, density, corner radius & contrast checks", Action: "settings:appearance"},
			{ID: "nav-settings-agent", Group: "settings", Title: "Settings: Models & AI", Subtitle: "Model providers, permissions & default routing", Action: "settings:agent"},
			{ID: "nav-settings-vault", Group: "settings", Title: "Settings: Credential Vault", Subtitle: "Manage locally encrypted vault:// credentials", Action: "settings:vault"},
			{ID: "nav-settings-probe-hub", Group: "settings", Title: "Settings: Probe Hub", Subtitle: "Configure dual-mode Probe Hub (Cloudflare priority / fallback host) & live telemetry push", Action: "settings:probeHub"},
			{ID: "nav-settings-local-proxy", Group: "settings", Title: "Settings: Local Proxy & Kernel", Subtitle: "Manage sing-box kernel, listen port, LAN sharing & bypass list", Action: "settings:localProxy"},
			{ID: "nav-settings-general", Group: "settings", Title: "Settings: General & Language", Subtitle: "Interface language & update policy", Action: "settings:general"},
			{ID: "act-theme-toggle", Group: "action", Title: "Toggle Light / Dark Theme", Subtitle: "Switch between RouteHelm Daylight and Obsidian Charcoal", Action: "action:toggle-theme"},
			{ID: "act-locale-en-us", Group: "settings", Title: "Switch UI Language: English (en-US)", Subtitle: "Set interface language to English (en-US)", Action: "locale:set:en-US"},
			{ID: "act-locale-zh-cn", Group: "settings", Title: "Switch UI Language: Simplified Chinese (zh-CN)", Subtitle: "Set interface language to Simplified Chinese (zh-CN)", Action: "locale:set:zh-CN"},
			{ID: "act-check-updates", Group: "action", Title: "Check for Updates", Subtitle: "Check signed releases using current channel and proxy", Action: "action:check-updates"},
			{ID: "act-agent-drawer", Group: "action", Title: "Toggle AI Assistant Drawer", Subtitle: "Open or close the right-side AI Assistant panel", Action: "action:toggle-agent", Shortcut: "Ctrl+J"},
			{ID: "act-log-toggle", Group: "action", Title: "Toggle Live Log Bar", Subtitle: "Expand or collapse the bottom live log stream", Action: "action:toggle-logs"},
		}
	}

	if s.deps != nil && s.deps.I18n != nil {
		for _, l := range s.deps.I18n.ListLocales() {
			if l.BuiltIn || !l.Valid {
				continue
			}
			if isZh {
				items = append(items, PaletteItem{
					ID:       "act-locale-" + strings.ToLower(l.Code),
					Group:    "settings",
					Title:    fmt.Sprintf("切换界面语言：%s (%s)", l.Name, l.Code),
					Subtitle: fmt.Sprintf("将界面语言切换为 %s (%s)", l.Name, l.Code),
					Action:   "locale:set:" + l.Code,
				})
			} else {
				displayName := strings.TrimSpace(l.Name)
				if displayName == "" || hasCJKRunes(displayName) {
					displayName = l.Code
				}
				title := fmt.Sprintf("Switch UI Language: %s (%s)", displayName, l.Code)
				if displayName == l.Code {
					title = fmt.Sprintf("Switch UI Language: %s", l.Code)
				}
				items = append(items, PaletteItem{
					ID:       "act-locale-" + strings.ToLower(l.Code),
					Group:    "settings",
					Title:    title,
					Subtitle: fmt.Sprintf("Set interface language to %s", l.Code),
					Action:   "locale:set:" + l.Code,
				})
			}
		}
	}

	if s.deps != nil && s.deps.Store != nil {
		if hosts, err := s.deps.Store.ListHosts(context.Background()); err == nil {
			for _, h := range hosts {
				addr := net.JoinHostPort(h.Host, strconv.Itoa(h.Port))
				if isZh {
					items = append(items,
						PaletteItem{
							ID:       "host-" + h.ID + "-ssh",
							Group:    "host",
							Title:    fmt.Sprintf("%s · SSH 终端", h.Name),
							Subtitle: fmt.Sprintf("打开 %s 交互式终端 (%s)", addr, h.CredRef),
							Action:   "host:" + h.ID + ":ssh",
						},
						PaletteItem{
							ID:       "host-" + h.ID + "-overview",
							Group:    "host",
							Title:    fmt.Sprintf("%s · 主机概览", h.Name),
							Subtitle: fmt.Sprintf("查看系统与硬件信息及流媒体解锁状态 (%s)", addr),
							Action:   "host:" + h.ID + ":overview",
						},
						PaletteItem{
							ID:       "host-" + h.ID + "-sftp",
							Group:    "host",
							Title:    fmt.Sprintf("%s · SFTP 文件", h.Name),
							Subtitle: fmt.Sprintf("浏览与在线编辑 %s 远端文件", addr),
							Action:   "host:" + h.ID + ":sftp",
						},
					)
				} else {
					items = append(items,
						PaletteItem{
							ID:       "host-" + h.ID + "-ssh",
							Group:    "host",
							Title:    fmt.Sprintf("%s · SSH Terminal", h.Name),
							Subtitle: fmt.Sprintf("Open interactive SSH terminal on %s (%s)", addr, h.CredRef),
							Action:   "host:" + h.ID + ":ssh",
						},
						PaletteItem{
							ID:       "host-" + h.ID + "-overview",
							Group:    "host",
							Title:    fmt.Sprintf("%s · Overview", h.Name),
							Subtitle: fmt.Sprintf("Inspect system, hardware & unlock status (%s)", addr),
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
	}

	if s.deps != nil && s.deps.FlowRepo != nil {
		for _, tpl := range flow.ListTemplates() {
			title, sub := localizeFlowTemplatePaletteItem(tpl, isZh)
			items = append(items, PaletteItem{
				ID:       "tpl-" + tpl.ID,
				Group:    "workflow",
				Title:    title,
				Subtitle: sub,
				Action:   "flow:template:" + tpl.ID,
			})
		}
		if flows, err := s.deps.FlowRepo.ListFlows(); err == nil {
			for _, f := range flows {
				items = append(items, PaletteItem{
					ID:       "flow-" + f.Slug,
					Group:    "workflow",
					Title:    f.Name,
					Subtitle: f.Description,
					Action:   "flow:open:" + f.Slug,
				})
			}
		}
	}

	q := strings.TrimSpace(strings.ToLower(query))
	if q == "" {
		return items
	}
	titleMatches := make([]PaletteItem, 0, len(items))
	otherMatches := make([]PaletteItem, 0, len(items))
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.Title), q) {
			titleMatches = append(titleMatches, it)
			continue
		}
		hay := strings.ToLower(it.Subtitle + " " + it.Group + " " + it.Action)
		if strings.Contains(hay, q) {
			otherMatches = append(otherMatches, it)
		}
	}
	return append(titleMatches, otherMatches...)
}

func localizeFlowTemplatePaletteItem(tpl flow.TemplateMeta, isZh bool) (string, string) {
	switch tpl.ID {
	case flow.TemplateVPSOnboarding:
		if isZh {
			return "节点上线与测速（采集环境 · 评估 IP · 部署 sing-box · 本机测速）", "四步标准上线流程：采集主机环境、评估 IP 风险与解锁、调用 singbox-deploy（默认 AnyTLS+REALITY，可选 VLESS / Hysteria2 自签 TLS）并做本机直连测速入池"
		}
		return "Host Onboarding & Speedtest (Inspect · IP Check · sing-box · Speedtest)", "4-step host onboarding playbook: inspect environment, evaluate IP quality & unlock, reconcile/deploy singbox-deploy (default AnyTLS+REALITY, optional VLESS/Hysteria2), and run local direct speedtest"
	case flow.TemplateVPS5StepOnboarding:
		if isZh {
			return "主机五步上线（巡检 · 验 IP · sing-box · 测速入池 · 装探针）", "可自由编辑的标准五步上线流程：环境巡检、隐私验 IP、部署 sing-box 双协议、本地直连测速入池与实时探针核验"
		}
		return "5-Step Host Onboarding (Inspect · IP Check · sing-box · Speedtest · Probe)", "Editable 5-step onboarding playbook: host inspection, IP quality, sing-box dual-protocol deploy, local speedtest & probe heartbeat verify"
	case flow.TemplateReadOnlyInspect:
		if isZh {
			return "主机只读巡检（硬件环境 · IP 质量与流媒体解锁）", "零写入、免确认的只读巡检流程，采集系统硬件与 IP 解锁并自动更新标签"
		}
		return "Read-Only Host Inspection (Hardware · IP Quality & Unlock)", "Zero-write read-only inspection playbook collecting system facts, IP quality, and automatic host tags"
	default:
		if !isZh && (hasCJKRunes(tpl.Name) || hasCJKRunes(tpl.Description)) {
			return tpl.ID, "Flow template"
		}
		return tpl.Name, tpl.Description
	}
}

func hasCJKRunes(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) ||
			(r >= 0x3400 && r <= 0x4DBF) ||
			(r >= 0xF900 && r <= 0xFAFF) ||
			(r >= 0x3040 && r <= 0x30FF) ||
			(r >= 0xAC00 && r <= 0xD7AF) {
			return true
		}
	}
	return false
}

type QuitGuardStatus struct {
	Allowed bool                     `json:"allowed"`
	Reasons []string                 `json:"reasons,omitempty"`
	Counts  updater.ActiveTaskCounts `json:"counts"`
}

func (d *Deps) inspectActiveTasks(ctx context.Context, includeUpdater bool) updater.RestartGuardStatus {
	var counts updater.ActiveTaskCounts
	var reasons []string
	if d != nil && d.SSH != nil {
		if n := d.SSH.ActiveSSHSessions(); n > 0 {
			counts.SSHSessions = n
			reasons = append(reasons, fmt.Sprintf("%d active SSH terminal session(s)", n))
		}
		if n := d.SSH.ActiveSFTPTransfers(); n > 0 {
			counts.SFTPTransfers = n
			reasons = append(reasons, fmt.Sprintf("%d active SFTP transfer(s)", n))
		}
	}
	if d != nil && d.Agent != nil {
		if n := d.Agent.ActiveRunsCount(); n > 0 {
			counts.AgentRuns = n
			reasons = append(reasons, fmt.Sprintf("%d active AI Assistant run(s)", n))
		}
		nonSettingsHITL := d.Agent.PendingNonSettingsHITLCount(ctx)
		if nonSettingsHITL > 0 {
			counts.PendingHITL += nonSettingsHITL
			reasons = append(reasons, fmt.Sprintf("%d pending AI Assistant approval(s)", nonSettingsHITL))
		}
		if sp := d.Agent.PendingSecretPromptsCount(ctx); sp > 0 {
			counts.PendingHITL += sp
			reasons = append(reasons, fmt.Sprintf("%d pending Credential Vault input(s)", sp))
		}
		// Deduplicate Agent-created settings_patch HITL against Config.PendingHITLCount().
		agentSettingsHITL := d.Agent.PendingHITLCount(ctx) - nonSettingsHITL
		if agentSettingsHITL < 0 {
			agentSettingsHITL = 0
		}
		cfgPending := 0
		if d.Config != nil {
			cfgPending = d.Config.PendingHITLCount()
		}
		settingsHITL := cfgPending
		if agentSettingsHITL > settingsHITL {
			settingsHITL = agentSettingsHITL
		}
		if settingsHITL > 0 {
			counts.PendingHITL += settingsHITL
			reasons = append(reasons, fmt.Sprintf("%d pending settings approval(s)", settingsHITL))
		}
	} else if d != nil && d.Config != nil {
		if n := d.Config.PendingHITLCount(); n > 0 {
			counts.PendingHITL += n
			reasons = append(reasons, fmt.Sprintf("%d pending settings approval(s)", n))
		}
	}
	if d != nil {
		activeFlows := 0
		if d.FlowSvc != nil {
			activeFlows = d.FlowSvc.ActiveRunsCount()
		}
		if d.Store != nil {
			if dbActive, err := d.Store.CountActiveFlowRuns(ctx); err == nil && dbActive > activeFlows {
				activeFlows = dbActive
			}
		}
		if activeFlows > 0 {
			counts.WorkflowRuns = activeFlows
			reasons = append(reasons, fmt.Sprintf("%d active flow run(s)", activeFlows))
		}
	}
	counts.TotalBlocking = counts.SSHSessions + counts.SFTPTransfers + counts.WorkflowRuns + counts.AgentRuns + counts.PendingHITL
	if includeUpdater && d != nil && d.Updater != nil && d.Updater.IsDownloading() {
		counts.UpdaterDownloading = true
		counts.TotalBlocking++
		reasons = append(reasons, "1 active update download in progress")
	}
	return updater.RestartGuardStatus{
		Allowed: counts.TotalBlocking == 0 && len(reasons) == 0,
		Reasons: reasons,
		Counts:  counts,
	}
}

func (s *ShellService) CanQuit() QuitGuardStatus {
	st := s.deps.inspectActiveTasks(context.Background(), true)
	return QuitGuardStatus{
		Allowed: st.Allowed,
		Reasons: st.Reasons,
		Counts:  st.Counts,
	}
}

func (s *ShellService) RequestQuit() QuitGuardStatus {
	st := s.CanQuit()
	if !st.Allowed && s.deps != nil {
		s.deps.Emit("shell:quit_blocked", st)
	}
	return st
}

func (s *ShellService) MinimizeToTray() error {
	if s == nil || s.deps == nil {
		return nil
	}
	return s.deps.scrubErr(s.deps.MinimizeToTray())
}

func (s *ShellService) OpenMainWindow(route string) error {
	if s == nil || s.deps == nil {
		return nil
	}
	return s.deps.scrubErr(s.deps.OpenMainWindow(route))
}

func (s *ShellService) HideTrayPopover() error {
	if s == nil || s.deps == nil {
		return nil
	}
	return s.deps.scrubErr(s.deps.HideTrayPopover())
}

func (s *ShellService) QuitApp() error {
	if s == nil || s.deps == nil {
		return nil
	}
	return s.deps.scrubErr(s.deps.QuitApp())
}

func (s *ShellService) PromptTunPrivilege(errMsg string, startProxy bool) error {
	if s == nil || s.deps == nil {
		return nil
	}
	return s.deps.scrubErr(s.deps.PromptTunPrivilege(errMsg, startProxy))
}

// --- SettingsService ---

type SettingsService struct {
	deps                       *Deps
	setupMu                    sync.Mutex
	verifyTimeout              time.Duration
	allowLoopbackVerifyForTest bool
	builtinBaseURLOverrides    map[string]string
	localProxyStatusOverride   func() (bool, string)
}

func NewSettingsService(deps *Deps) *SettingsService { return &SettingsService{deps: deps} }

func (s *SettingsService) GetSettings() config.Settings {
	cur, _ := s.getSettingsWithRev()
	return cur
}

func (s *SettingsService) getSettingsWithRev() (config.Settings, uint64) {
	return s.deps.Config.GetWithRev()
}

func (s *SettingsService) GetRawJSON() (string, error) {
	return s.deps.Config.GetRawJSON()
}

func (s *SettingsService) SaveRawJSON(raw, caller, approvalToken string) (config.PatchOutcome, error) {
	out, _, err := s.saveRawJSONWithRev(raw, caller, approvalToken)
	return out, err
}

func (s *SettingsService) saveRawJSONWithRev(raw, caller, approvalToken string) (config.PatchOutcome, uint64, error) {
	if strings.TrimSpace(caller) == "" {
		caller = "user"
	}
	prev := s.deps.Config.Get()
	out, rev, err := s.deps.Config.SaveRawJSONWithRev(raw, caller, approvalToken)
	if errors.Is(err, config.ErrHITLRequired) {
		out.HITLCard = scrubHITLCardPreserveToken(s.deps.Vault, out.HITLCard)
		s.deps.Emit("settings:hitl_required", out.HITLCard)
		s.deps.Logs.Publish(CategoryConfig, "warn", "settings.raw", "HITL approval required for raw settings.json write", nil)
		return out, rev, nil
	}
	if err != nil {
		return out, rev, s.deps.scrubErr(err)
	}
	if out.Applied {
		if s.deps.Updater != nil {
			s.deps.Updater.OnSettingsUpdated()
		}
		if s.deps.ProxySvc != nil {
			s.deps.ProxySvc.OnSettingsUpdated(prev, out.Settings)
		}
		s.deps.emitSettingsUpdated(rev, out.Settings)
		s.deps.Logs.Publish(CategoryConfig, "info", "settings.raw", "settings.json saved after schema validation", nil)
	}
	return out, rev, nil
}

func (s *SettingsService) Patch(req config.PatchRequest) (config.PatchOutcome, error) {
	out, _, err := s.patchWithRev(req)
	return out, err
}

func (s *SettingsService) patchWithRev(req config.PatchRequest) (config.PatchOutcome, uint64, error) {
	prev := s.deps.Config.Get()
	out, rev, err := s.deps.Config.PatchWithRev(req)
	if errors.Is(err, config.ErrHITLRequired) {
		out.HITLCard = scrubHITLCardPreserveToken(s.deps.Vault, out.HITLCard)
		s.deps.Emit("settings:hitl_required", out.HITLCard)
		s.deps.Logs.Publish(CategoryConfig, "warn", "settings.patch", "Blocked silent high-risk patch; HITL card generated", map[string]any{
			"caller": req.Caller,
			"token":  out.HITLCard.Token,
		})
		return out, rev, nil
	}
	if err != nil {
		return out, rev, s.deps.scrubErr(err)
	}
	if out.Applied {
		if s.deps.Updater != nil {
			s.deps.Updater.OnSettingsUpdated()
		}
		if s.deps.ProxySvc != nil {
			s.deps.ProxySvc.OnSettingsUpdated(prev, out.Settings)
		}
		s.deps.emitSettingsUpdated(rev, out.Settings)
		s.deps.Logs.Publish(CategoryConfig, "info", "settings.patch", "Applied settings patch", map[string]any{
			"caller": req.Caller,
			"count":  len(out.Diffs),
		})
	}
	return out, rev, nil
}

func (s *SettingsService) ApprovePatch(token string) (config.Settings, error) {
	next, _, err := s.approvePatchWithRev(token)
	return next, err
}

func (s *SettingsService) approvePatchWithRev(token string) (config.Settings, uint64, error) {
	prev := s.deps.Config.Get()
	next, rev, err := s.deps.Config.ApprovePatchWithRev(token)
	if err != nil {
		return next, rev, s.deps.scrubErr(err)
	}
	if s.deps.Updater != nil {
		s.deps.Updater.OnSettingsUpdated()
	}
	if s.deps.ProxySvc != nil {
		s.deps.ProxySvc.OnSettingsUpdated(prev, next)
	}
	s.deps.emitSettingsUpdated(rev, next)
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.hitl", "Approved HITL patch and persisted settings.json", nil)
	return next, rev, nil
}

func (s *SettingsService) RejectPatch(token string) error {
	if err := s.deps.Config.RejectPatch(token); err != nil {
		return s.deps.scrubErr(err)
	}
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.hitl", "Rejected pending HITL settings patch", nil)
	return nil
}

func (s *SettingsService) UndoLast() (config.Settings, error) {
	prev, _, err := s.undoLastWithRev()
	return prev, err
}

func (s *SettingsService) undoLastWithRev() (config.Settings, uint64, error) {
	before := s.deps.Config.Get()
	prev, rev, err := s.deps.Config.UndoLastWithRev()
	if err != nil {
		return prev, rev, s.deps.scrubErr(err)
	}
	if s.deps.Updater != nil {
		s.deps.Updater.OnSettingsUpdated()
	}
	if s.deps.ProxySvc != nil {
		s.deps.ProxySvc.OnSettingsUpdated(before, prev)
	}
	s.deps.emitSettingsUpdated(rev, prev)
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.undo", "Reverted last settings.json change", nil)
	return prev, rev, nil
}

func (s *SettingsService) GetThemePresets() []config.ThemePreset {
	return config.GetBuiltinPresets()
}

func (s *SettingsService) ExportThemeSlice() (config.ThemeSlice, error) {
	return config.ExportThemeSlice(s.deps.Config.Get(), s.deps.Vault)
}

func (s *SettingsService) ImportThemeSlice(rawJSON string) (config.ThemeImportResult, error) {
	res, _, err := s.importThemeSliceWithRev(rawJSON)
	return res, err
}

func (s *SettingsService) importThemeSliceWithRev(rawJSON string) (config.ThemeImportResult, uint64, error) {
	res, err := config.ImportThemeSlice([]byte(rawJSON))
	if err != nil {
		return res, 0, s.deps.scrubErr(err)
	}
	ops := []config.PatchOp{
		{Path: "appearance", Value: res.Slice.Appearance},
		{Path: "terminal.palette", Value: res.Slice.TerminalPalette},
	}
	out, rev, perr := s.deps.Config.PatchWithRev(config.PatchRequest{Caller: "user", Ops: ops})
	if perr != nil {
		return res, rev, s.deps.scrubErr(perr)
	}
	s.deps.emitSettingsUpdated(rev, out.Settings)
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.theme", "Imported sanitized theme slice", map[string]any{
		"theme":        res.Slice.Name,
		"strippedKeys": res.StrippedKeys,
	})
	return res, rev, nil
}

func (s *SettingsService) AuditThemeWCAG(tokens map[string]string) config.WCAGReport {
	if len(tokens) == 0 {
		tokens = config.EffectiveTokensFor(s.deps.Config.Get().Appearance)
	}
	return config.AuditWCAG(tokens)
}

type UpsertConnectorInput struct {
	ID              string                     `json:"id,omitempty"`
	Name            string                     `json:"name"`
	BaseURL         string                     `json:"baseUrl"`
	AllowedHosts    []string                   `json:"allowedHosts"`
	AuthType        string                     `json:"authType,omitempty"`
	AuthDescription string                     `json:"authDescription,omitempty"`
	DefaultHeaders  map[string]string          `json:"defaultHeaders,omitempty"`
	SecretMode      string                     `json:"secretMode,omitempty"` // "keep" | "new" | "existing" | "none"
	Secret          string                     `json:"secret,omitempty"`
	SecretRef       string                     `json:"secretRef,omitempty"`
	SecretPaths     []string                   `json:"secretPaths,omitempty"`
	DocURL          string                     `json:"docUrl,omitempty"`
	PlaybookSkill   string                     `json:"playbookSkill,omitempty"`
	Endpoints       []config.ConnectorEndpoint `json:"endpoints,omitempty"`
	Enabled         bool                       `json:"enabled"`
	Notes           string                     `json:"notes,omitempty"`
}

func (s *SettingsService) ListConnectors() []config.ConnectorConfig {
	merged := config.MergeBuiltinConnectors(s.deps.Config.ListConnectors())
	ctx := context.Background()
	for i := range merged {
		if strings.EqualFold(strings.TrimSpace(merged[i].AuthType), "none") {
			if merged[i].HealthStatus == "" && merged[i].Enabled {
				merged[i].HealthStatus = "ready"
			}
			continue
		}
		if s.hasResolvedVaultSecret(ctx, merged[i].SecretRef) {
			if merged[i].HealthStatus == "" || merged[i].HealthStatus == "unconfigured" {
				merged[i].HealthStatus = "ready"
			}
		} else {
			merged[i].HealthStatus = "unconfigured"
			merged[i].SecretRef = ""
			merged[i].Enabled = false
		}
	}
	return merged
}

func (s *SettingsService) UpsertConnector(in UpsertConnectorInput) (config.ConnectorConfig, error) {
	c, _, err := s.upsertConnectorWithRev(in)
	return c, err
}

func (s *SettingsService) upsertConnectorWithRev(in UpsertConnectorInput) (config.ConnectorConfig, uint64, error) {
	defer func() {
		in.Secret = ""
	}()
	ctx := context.Background()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return config.ConnectorConfig{}, 0, fmt.Errorf("%w: connector name is required", ErrInvalidInput)
	}
	connID := strings.ToLower(strings.TrimSpace(in.ID))
	if connID == "" {
		connID = makeHostSlug(name)
	}
	if !config.IsValidConnectorID(connID) {
		return config.ConnectorConfig{}, 0, fmt.Errorf("%w: invalid connector id %q", ErrInvalidInput, connID)
	}
	allowedHosts := config.NormalizeAllowedHosts(in.AllowedHosts)
	if s.deps.Agent != nil {
		if err := s.deps.Agent.ValidateConnectorNetworkPolicy(in.BaseURL, allowedHosts); err != nil {
			return config.ConnectorConfig{}, 0, s.deps.scrubErr(err)
		}
	}

	existing, hasExisting := s.deps.Config.GetConnector(connID)
	secretRef := ""
	if hasExisting {
		secretRef = existing.SecretRef
	}

	mode := strings.ToLower(strings.TrimSpace(in.SecretMode))
	if mode == "" {
		if strings.TrimSpace(in.Secret) != "" {
			mode = "new"
		} else if strings.TrimSpace(in.SecretRef) != "" {
			mode = "existing"
		} else {
			mode = "keep"
		}
	}

	// Validate authType and preview candidate connector config BEFORE mutating Vault!
	authType := strings.ToLower(strings.TrimSpace(in.AuthType))
	if authType == "" {
		if mode == "none" || (mode == "keep" && secretRef == "") {
			authType = "none"
		} else {
			authType = "bearer"
		}
	}
	switch authType {
	case "bearer", "header", "query", "basic", "custom", "none":
	default:
		return config.ConnectorConfig{}, 0, fmt.Errorf("%w: unsupported authType %q", ErrInvalidInput, in.AuthType)
	}

	docURL := strings.TrimSpace(in.DocURL)
	playbookSkill := strings.ToLower(strings.TrimSpace(in.PlaybookSkill))
	endpoints := in.Endpoints
	if hasExisting {
		// Preserve learned metadata/endpoints when partial UI edits omit them.
		if endpoints == nil {
			endpoints = existing.Endpoints
		}
		if playbookSkill == "" {
			playbookSkill = existing.PlaybookSkill
		}
		if docURL == "" && in.PlaybookSkill == "" && in.Endpoints == nil {
			docURL = existing.DocURL
		}
	}

	vaultChanged := false
	createdNewSecret := false
	switch mode {
	case "keep":
		// keep existing secretRef
	case "none":
		secretRef = ""
	case "existing":
		ref := strings.TrimSpace(in.SecretRef)
		if ref == "" {
			return config.ConnectorConfig{}, 0, fmt.Errorf("%w: existing secretRef is required", ErrInvalidInput)
		}
		if !vault.HasScopePrefix(ref, vault.ScopeConnector) {
			return config.ConnectorConfig{}, 0, fmt.Errorf("%w: connector secretRef %q must be under vault://connector/", ErrInvalidInput, ref)
		}
		if _, _, err := s.deps.Vault.Resolve(ctx, ref); err != nil {
			return config.ConnectorConfig{}, 0, s.deps.scrubErr(fmt.Errorf("invalid vault secretRef %s: %w", ref, err))
		}
		secretRef = ref
	case "new":
		if strings.TrimSpace(in.Secret) == "" {
			return config.ConnectorConfig{}, 0, fmt.Errorf("%w: secret is required when secretMode=new", ErrInvalidInput)
		}
		targetRef := "vault://connector/" + connID
		// Pre-validate candidate settings (including defaultHeaders secret scanning) before touching Vault!
		preCandidate := s.deps.Config.Get()
		candConn := config.ConnectorConfig{
			ID:              connID,
			Name:            name,
			BaseURL:         strings.TrimSpace(in.BaseURL),
			AllowedHosts:    allowedHosts,
			AuthType:        authType,
			AuthDescription: strings.TrimSpace(in.AuthDescription),
			DefaultHeaders:  in.DefaultHeaders,
			SecretRef:       targetRef,
			SecretPaths:     in.SecretPaths,
			DocURL:          docURL,
			PlaybookSkill:   playbookSkill,
			Endpoints:       endpoints,
			Enabled:         in.Enabled,
			Notes:           strings.TrimSpace(in.Notes),
		}
		replaced := false
		nextConns := make([]config.ConnectorConfig, 0, len(preCandidate.Connectors)+1)
		for _, c := range preCandidate.Connectors {
			if c.ID == connID {
				nextConns = append(nextConns, candConn)
				replaced = true
			} else {
				nextConns = append(nextConns, c)
			}
		}
		if !replaced {
			nextConns = append(nextConns, candConn)
		}
		preCandidate.Connectors = nextConns
		if verr := config.ValidateSettings(preCandidate); verr != nil {
			return config.ConnectorConfig{}, 0, s.deps.scrubErr(verr)
		}
		_, _, existedErr := s.deps.Vault.Resolve(ctx, targetRef)
		existedBefore := existedErr == nil
		meta, verr := s.deps.Vault.StoreWithRef(ctx, targetRef, agent.FormatConnectorSecretLabel(name), vault.KindConnectorSecret, "", vault.SecretPayload{
			Secret: in.Secret,
		})
		in.Secret = ""
		if verr != nil {
			return config.ConnectorConfig{}, 0, s.deps.scrubErr(verr)
		}
		secretRef = meta.Ref
		vaultChanged = true
		createdNewSecret = !existedBefore
	default:
		return config.ConnectorConfig{}, 0, fmt.Errorf("%w: unsupported secretMode %q", ErrInvalidInput, in.SecretMode)
	}

	upsertConn := config.ConnectorConfig{
		ID:              connID,
		Name:            name,
		BaseURL:         strings.TrimSpace(in.BaseURL),
		AllowedHosts:    allowedHosts,
		AuthType:        authType,
		AuthDescription: strings.TrimSpace(in.AuthDescription),
		DefaultHeaders:  in.DefaultHeaders,
		SecretRef:       secretRef,
		SecretPaths:     in.SecretPaths,
		DocURL:          docURL,
		PlaybookSkill:   playbookSkill,
		Endpoints:       endpoints,
		Enabled:         in.Enabled,
		Notes:           strings.TrimSpace(in.Notes),
	}
	if hasExisting && mode == "keep" {
		upsertConn.HealthStatus = existing.HealthStatus
		upsertConn.AccountLabel = existing.AccountLabel
		upsertConn.Scopes = existing.Scopes
		upsertConn.MissingScopes = existing.MissingScopes
		upsertConn.ExpiresOn = existing.ExpiresOn
		upsertConn.LastVerifiedAt = existing.LastVerifiedAt
		upsertConn.LastError = existing.LastError
		upsertConn.KeyFingerprint = existing.KeyFingerprint
		upsertConn.KeyVersion = existing.KeyVersion
	}
	nextSettings, saved, rev, err := s.deps.Config.UpsertConnectorWithRev(upsertConn)
	if err != nil {
		if createdNewSecret && secretRef != "" {
			_ = s.deps.Vault.Delete(ctx, secretRef)
		}
		return config.ConnectorConfig{}, rev, s.deps.scrubErr(err)
	}
	if vaultChanged {
		s.deps.Emit("vault:updated", map[string]string{"credRef": saved.SecretRef, "connectorId": saved.ID})
	}
	s.deps.emitSettingsUpdated(rev, nextSettings)
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.connector", fmt.Sprintf("Saved external API connector %s (%s)", saved.Name, saved.ID), map[string]any{
		"connectorId": saved.ID,
		"secretRef":   saved.SecretRef,
	})
	return saved, rev, nil
}

func (s *SettingsService) SetConnectorEnabled(id string, enabled bool) (config.ConnectorConfig, error) {
	c, _, err := s.setConnectorEnabledWithRev(id, enabled)
	return c, err
}

func (s *SettingsService) setConnectorEnabledWithRev(id string, enabled bool) (config.ConnectorConfig, uint64, error) {
	nextSettings, saved, rev, err := s.deps.Config.SetConnectorEnabledWithRev(id, enabled)
	if err != nil {
		return config.ConnectorConfig{}, rev, s.deps.scrubErr(err)
	}
	s.deps.emitSettingsUpdated(rev, nextSettings)
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.connector", fmt.Sprintf("Set connector %s enabled=%v", saved.ID, saved.Enabled), map[string]any{
		"connectorId": saved.ID,
		"enabled":     saved.Enabled,
	})
	return saved, rev, nil
}

func (s *SettingsService) DeleteConnector(id string) error {
	_, err := s.deleteConnectorWithRev(id)
	return err
}

func (s *SettingsService) deleteConnectorWithRev(id string) (uint64, error) {
	cleanID := strings.ToLower(strings.TrimSpace(id))
	if config.IsBuiltinConnectorID(cleanID) {
		// Built-in connectors reset cleanly back to their unconfigured preset instead of disappearing.
		ctx := context.Background()
		vaultRef := "vault://connector/" + cleanID
		var rev uint64
		if existing, ok := s.deps.Config.GetConnector(cleanID); ok {
			if strings.HasPrefix(strings.TrimSpace(existing.SecretRef), "vault://connector/") {
				vaultRef = strings.TrimSpace(existing.SecretRef)
			}
			nextSettings, _, nextRev, err := s.deps.Config.DeleteConnectorWithRev(cleanID)
			if err != nil {
				return nextRev, s.deps.scrubErr(err)
			}
			rev = nextRev
			s.deps.emitSettingsUpdated(rev, nextSettings)
		}
		if derr := s.deps.Vault.Delete(ctx, vaultRef); derr == nil {
			s.deps.Emit("vault:updated", map[string]string{"deleted": vaultRef, "connectorId": cleanID})
		}
		s.deps.Emit("setup:updated", s.buildSetupInboxStatus(ctx))
		s.deps.Logs.Publish(CategoryConfig, "info", "settings.connector", fmt.Sprintf("Reset built-in connector %s to unconfigured preset", cleanID), map[string]any{
			"connectorId": cleanID,
		})
		return rev, nil
	}

	nextSettings, removed, rev, err := s.deps.Config.DeleteConnectorWithRev(id)
	if err != nil {
		return rev, s.deps.scrubErr(err)
	}
	s.deps.emitSettingsUpdated(rev, nextSettings)
	if strings.HasPrefix(removed.SecretRef, "vault://connector/") {
		if derr := s.deps.Vault.Delete(context.Background(), removed.SecretRef); derr == nil {
			s.deps.Emit("vault:updated", map[string]string{"deleted": removed.SecretRef, "connectorId": removed.ID})
		}
	}
	s.deps.Emit("setup:updated", s.buildSetupInboxStatus(context.Background()))
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.connector", fmt.Sprintf("Deleted connector %s", removed.ID), map[string]any{
		"connectorId": removed.ID,
	})
	return rev, nil
}

// --- Wave 29 DataDir & Managed sing-box RPCs on SettingsService ---

type DataDirInfoDTO struct {
	DataDir          string `json:"dataDir"`
	CacheDir         string `json:"cacheDir"`
	FlowsDir         string `json:"flowsDir"`
	SkillsDir        string `json:"skillsDir"`
	WorkspaceBinDir  string `json:"workspaceBinDir"`
	WorkspaceRunsDir string `json:"workspaceRunsDir"`
	WebView2Dir      string `json:"webView2Dir"`
	BootstrapPath    string `json:"bootstrapPath,omitempty"`
	Mode             string `json:"mode"`
	Portable         bool   `json:"portable"`
	NeedsConfirm     bool   `json:"needsConfirm"`
	LegacyDir        string `json:"legacyDir,omitempty"`
	LegacyDetected   bool   `json:"legacyDetected"`
}

func (s *SettingsService) GetDataDirInfo() DataDirInfoDTO {
	p := s.deps.Paths
	return DataDirInfoDTO{
		DataDir:          p.DataDir,
		CacheDir:         p.CacheDir,
		FlowsDir:         p.FlowsDir,
		SkillsDir:        p.SkillsDir,
		WorkspaceBinDir:  p.WorkspaceBinDir,
		WorkspaceRunsDir: p.WorkspaceRunsDir,
		WebView2Dir:      p.WebView2Dir,
		BootstrapPath:    p.BootstrapPath,
		Mode:             p.Mode,
		Portable:         p.Portable,
		NeedsConfirm:     p.NeedsConfirm,
		LegacyDir:        p.LegacyDir,
		LegacyDetected:   p.LegacyDetected,
	}
}

func (s *SettingsService) ConfirmDataDir(targetDir string) (DataDirInfoDTO, error) {
	chosen := strings.TrimSpace(targetDir)
	if chosen == "" {
		chosen = s.deps.Paths.DataDir
	}
	absChosen, err := filepath.Abs(chosen)
	if err != nil {
		return s.GetDataDirInfo(), s.deps.scrubErr(err)
	}
	if err := os.MkdirAll(absChosen, 0o700); err != nil {
		return s.GetDataDirInfo(), s.deps.scrubErr(err)
	}
	bp := strings.TrimSpace(s.deps.Paths.BootstrapPath)
	if bp != "" {
		if err := config.SaveBootstrapDataDir(bp, absChosen); err != nil {
			return s.GetDataDirInfo(), s.deps.scrubErr(err)
		}
	}
	s.deps.Paths.NeedsConfirm = false
	if absChosen == s.deps.Paths.DataDir {
		s.deps.Paths.Mode = "bootstrap"
	}
	info := s.GetDataDirInfo()
	s.deps.Emit("settings:updated", s.deps.Config.Get())
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.datadir", "Confirmed DataDir "+absChosen, map[string]any{"dataDir": absChosen})
	return info, nil
}

func (s *SettingsService) MigrateDataDir(targetDir string) (config.MigrateDataDirResult, error) {
	dst := strings.TrimSpace(targetDir)
	if dst == "" {
		return config.MigrateDataDirResult{}, fmt.Errorf("%w: targetDir is required", ErrInvalidInput)
	}
	if s.deps != nil {
		if guard := s.deps.inspectActiveTasks(context.Background(), true); !guard.Allowed {
			return config.MigrateDataDirResult{}, fmt.Errorf("%w: cannot migrate data directory while active tasks are running (%s)", updater.ErrGuardBlocked, strings.Join(guard.Reasons, "; "))
		}
	}
	if s.deps.Store != nil {
		_ = s.deps.Store.CheckpointWAL(context.Background())
	}
	res, err := config.MigrateDataDir(s.deps.Paths.DataDir, dst, s.deps.Paths.BootstrapPath)
	if err != nil {
		return config.MigrateDataDirResult{}, s.deps.scrubErr(err)
	}
	s.deps.Paths.NeedsConfirm = false
	s.deps.Logs.Publish(CategoryConfig, "info", "settings.datadir", "Migrated DataDir to "+res.TargetDir, map[string]any{
		"sourceDir":   res.SourceDir,
		"targetDir":   res.TargetDir,
		"filesCopied": res.FilesCopied,
	})
	return res, nil
}

func (s *SettingsService) ImportLegacyDataDir(legacyDir string) (store.LegacyImportReport, error) {
	src := strings.TrimSpace(legacyDir)
	if src == "" {
		src = strings.TrimSpace(s.deps.Paths.LegacyDir)
	}
	if src == "" {
		src = config.LegacyDotRouteHelmDir()
	}
	if src == "" {
		return store.LegacyImportReport{}, fmt.Errorf("%w: legacy data directory not found", ErrInvalidInput)
	}
	return s.deps.VaultSvc.ImportLegacyFromDataDir(src)
}

func (s *SettingsService) OpenDataDir() (string, error) {
	dir := strings.TrimSpace(s.deps.Paths.DataDir)
	if dir == "" {
		dir = s.deps.Paths.HomeDir
	}
	if err := openDirInOSExplorer(dir); err != nil {
		return dir, s.deps.scrubErr(err)
	}
	return dir, nil
}

func (s *SettingsService) GetManagedSingBoxStatus() probe.ManagedSingBoxInfo {
	customBin := ""
	if s != nil && s.deps != nil && s.deps.Config != nil {
		customBin = strings.TrimSpace(s.deps.Config.Get().LocalProxy.CustomBinPath)
	}
	return probe.ManagedSingBoxStatusWithCustom(s.deps.Paths.DataDir, customBin)
}

func (s *SettingsService) DownloadManagedSingBox(version string) (probe.ManagedSingBoxInfo, error) {
	// Route through ProxyService.DownloadKernel so downloads share kernelMu, staging,
	// safe Sidecar stop/swap/restart, progress events, and proxy:status updates.
	if s != nil && s.deps != nil && s.deps.ProxySvc != nil && s.deps.Proxy != nil {
		if _, err := s.deps.ProxySvc.DownloadKernel(strings.TrimSpace(version), ""); err != nil {
			return probe.ManagedSingBoxInfo{}, s.deps.scrubErr(err)
		}
		info := s.GetManagedSingBoxStatus()
		s.deps.Logs.Publish(CategorySystem, "info", "settings.singbox", "Installed managed sing-box binary at "+info.Path, map[string]any{
			"path":    info.Path,
			"version": info.Version,
		})
		return info, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	mirrorURL := ""
	if s != nil && s.deps != nil && s.deps.Config != nil {
		mirrorURL = strings.TrimSpace(s.deps.Config.Get().LocalProxy.MirrorURL)
	}
	info, err := probe.DownloadManagedSingBoxWithOptions(ctx, probe.DownloadManagedSingBoxOptions{
		DataDir:   s.deps.Paths.DataDir,
		Version:   strings.TrimSpace(version),
		MirrorURL: mirrorURL,
	})
	if err != nil {
		return probe.ManagedSingBoxInfo{}, s.deps.scrubErr(err)
	}
	s.deps.Logs.Publish(CategorySystem, "info", "settings.singbox", "Installed managed sing-box binary at "+info.Path, map[string]any{
		"path":    info.Path,
		"version": info.Version,
	})
	return info, nil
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
	res, err := v.deps.Vault.ListMeta(context.Background(), kindFilter)
	return res, v.deps.scrubErr(err)
}

func (v *VaultService) StoreCredential(input StoreCredentialInput) (vault.CredentialMeta, error) {
	defer func() {
		input.Secret = ""
		input.Passphrase = ""
	}()
	meta, err := v.deps.Vault.Store(context.Background(), input.Scope, input.Label, input.Kind, vault.SecretPayload{
		Secret:     input.Secret,
		Passphrase: input.Passphrase,
		Username:   input.Username,
	})
	if err != nil {
		return vault.CredentialMeta{}, v.deps.scrubErr(err)
	}
	v.deps.Emit("vault:updated", meta)
	v.deps.Logs.Publish(CategoryVault, "info", "vault.store", "Stored encrypted credential "+meta.Ref, map[string]any{
		"ref":  meta.Ref,
		"kind": meta.Kind,
	})
	return meta, nil
}

func (v *VaultService) RotateCredential(ref string, input StoreCredentialInput) (vault.CredentialMeta, error) {
	defer func() {
		input.Secret = ""
		input.Passphrase = ""
	}()
	ctx := context.Background()
	meta, err := v.deps.Vault.RotateCredential(ctx, ref, vault.SecretPayload{
		Secret:     input.Secret,
		Passphrase: input.Passphrase,
		Username:   input.Username,
	})
	if err != nil {
		return vault.CredentialMeta{}, v.deps.scrubErr(err)
	}
	// Evict pooled SSH clients bound to this credential so rotated auth takes effect immediately.
	if v.deps.SSH != nil {
		if refs, rerr := v.deps.Vault.ListReferences(ctx, ref); rerr == nil {
			for _, usage := range refs {
				if usage.OwnerType == "host" && usage.OwnerID != "" {
					v.deps.SSH.CloseHostClient(usage.OwnerID)
				}
			}
		}
	}
	v.deps.Emit("vault:updated", meta)
	v.deps.Logs.Publish(CategoryVault, "info", "vault.rotate", "Rotated credential "+ref, nil)
	return meta, nil
}

func (v *VaultService) DeleteCredential(ref string) error {
	if err := v.deps.Vault.Delete(context.Background(), ref); err != nil {
		return v.deps.scrubErr(err)
	}
	v.deps.Emit("vault:updated", map[string]string{"deleted": ref})
	v.deps.Logs.Publish(CategoryVault, "info", "vault.delete", "Deleted unreferenced credential "+ref, nil)
	return nil
}

func (v *VaultService) ListReferences(ref string) ([]vault.CredentialRefUsage, error) {
	res, err := v.deps.Vault.ListReferences(context.Background(), ref)
	return res, v.deps.scrubErr(err)
}

func (v *VaultService) CleanupOrphans() ([]string, error) {
	deleted, err := v.deps.Vault.CleanupOrphans(context.Background())
	if err != nil {
		return nil, v.deps.scrubErr(err)
	}
	v.deps.Emit("vault:updated", map[string]any{"cleaned": deleted})
	v.deps.Logs.Publish(CategoryVault, "info", "vault.cleanup", fmt.Sprintf("Cleaned up %d orphan credentials", len(deleted)), nil)
	return deleted, nil
}

func (v *VaultService) ExportEncryptedBackup(passphrase string) (string, error) {
	res, err := v.deps.Vault.ExportEncryptedBackupBase64(context.Background(), passphrase)
	return res, v.deps.scrubErr(err)
}

func (v *VaultService) ImportEncryptedBackup(base64Blob, passphrase string) (int, error) {
	n, err := v.deps.Vault.ImportEncryptedBackupBase64(context.Background(), base64Blob, passphrase)
	if err != nil {
		return 0, v.deps.scrubErr(err)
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
		return store.LegacyImportReport{}, fmt.Errorf("%w: dataDir cannot be empty", ErrInvalidInput)
	}
	dbPath := filepath.Join(dir, "routehelm.db")
	dpapiPath := filepath.Join(dir, "vault.key.dpapi")
	if _, err := os.Stat(dpapiPath); errors.Is(err, os.ErrNotExist) {
		dpapiPath = ""
	}
	rep, err := store.ImportLegacyReadOnly(context.Background(), dbPath, dpapiPath, v.deps.Store, v.deps.Vault)
	if err != nil {
		return rep, v.deps.scrubErr(err)
	}
	v.deps.Emit("vault:updated", rep)
	if rep.HostsImported > 0 {
		v.deps.Emit("vps:updated", map[string]any{"action": "legacy_imported", "count": rep.HostsImported})
	}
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
	out, _, err := i.setUILocaleWithRev(locale)
	return out, err
}

func (i *I18nService) setUILocaleWithRev(locale string) (config.Settings, uint64, error) {
	out, rev, err := i.deps.Config.PatchWithRev(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "ui.locale", Value: locale}},
	})
	if err != nil {
		cur, curRev := i.deps.Config.GetWithRev()
		return cur, curRev, err
	}
	i.deps.emitSettingsUpdated(rev, out.Settings)
	i.deps.Emit("i18n:updated", i.deps.I18n.ListLocales())
	return out.Settings, rev, nil
}

func (i *I18nService) SetAgentReplyLanguage(policy string) (config.Settings, error) {
	out, _, err := i.setAgentReplyLanguageWithRev(policy)
	return out, err
}

func (i *I18nService) setAgentReplyLanguageWithRev(policy string) (config.Settings, uint64, error) {
	out, rev, err := i.deps.Config.PatchWithRev(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "agent.replyLanguage", Value: policy}},
	})
	if err != nil {
		cur, curRev := i.deps.Config.GetWithRev()
		return cur, curRev, err
	}
	i.deps.emitSettingsUpdated(rev, out.Settings)
	return out.Settings, rev, nil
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

// --- UpdaterService & Agent Bridge ---

// GuardBlockedError carries structured StatusDTO details in its JSON Error() string for Wails v3 JS parity
// while still unwrapping to updater.ErrGuardBlocked for Go/HTTP callers.
type GuardBlockedError struct {
	Message string            `json:"message"`
	Details updater.StatusDTO `json:"details"`
	cause   error
}

func (e *GuardBlockedError) Error() string {
	b, _ := json.Marshal(map[string]any{
		"code":    "guard_blocked",
		"message": e.Message,
		"details": e.Details,
	})
	return string(b)
}

func (e *GuardBlockedError) Unwrap() error { return e.cause }

type UpdaterService struct{ deps *Deps }

func NewUpdaterService(deps *Deps) *UpdaterService { return &UpdaterService{deps: deps} }

func (u *UpdaterService) GetStatus() updater.StatusDTO {
	return u.deps.Updater.GetStatus()
}

func (u *UpdaterService) CheckNow() (updater.StatusDTO, error) {
	st, err := u.deps.Updater.CheckNow(context.Background())
	return st, u.deps.scrubErr(err)
}

func (u *UpdaterService) StartDownload() (updater.StatusDTO, error) {
	st, err := u.deps.Updater.StartDownload(context.Background())
	return st, u.deps.scrubErr(err)
}

func (u *UpdaterService) CancelDownload() updater.StatusDTO {
	return u.deps.Updater.CancelDownload()
}

func (u *UpdaterService) SkipVersion(version string) (updater.StatusDTO, error) {
	st, err := u.deps.Updater.SkipVersion(version)
	if err == nil {
		cur, rev := u.deps.Config.GetWithRev()
		u.deps.emitSettingsUpdated(rev, cur)
	}
	return st, u.deps.scrubErr(err)
}

func (u *UpdaterService) SetInstallOnQuit(enabled bool) (updater.StatusDTO, error) {
	st, err := u.deps.Updater.SetInstallOnQuit(enabled)
	if err == nil {
		cur, rev := u.deps.Config.GetWithRev()
		u.deps.emitSettingsUpdated(rev, cur)
	}
	return st, u.deps.scrubErr(err)
}

func (u *UpdaterService) CheckRestartGuard() updater.RestartGuardStatus {
	return u.deps.Updater.CheckRestartGuard(context.Background())
}

func (u *UpdaterService) PrepareInstall(choice string) (updater.StatusDTO, error) {
	st, err := u.deps.Updater.PrepareInstall(context.Background(), updater.GuardChoice(strings.TrimSpace(choice)))
	if errors.Is(err, updater.ErrGuardBlocked) {
		msg := err.Error()
		if u.deps != nil && u.deps.Vault != nil {
			msg = u.deps.Vault.ScrubText(msg)
		}
		return st, &GuardBlockedError{
			Message: msg,
			Details: st,
			cause:   err,
		}
	}
	return st, u.deps.scrubErr(err)
}

func (u *UpdaterService) CancelWait() updater.StatusDTO {
	return u.deps.Updater.CancelWait()
}

func (u *UpdaterService) CreateSnapshot(reason string) (updater.SnapshotInfo, error) {
	if strings.TrimSpace(reason) == "" {
		reason = "manual"
	}
	info, err := u.deps.Updater.CreateSnapshot(context.Background(), updater.CurrentAppVersion(), reason)
	return info, u.deps.scrubErr(err)
}

func (u *UpdaterService) ListSnapshots() ([]updater.SnapshotInfo, error) {
	res, err := u.deps.Updater.ListSnapshots()
	return res, u.deps.scrubErr(err)
}

func (u *UpdaterService) RollbackSnapshot(snapshotID string) (updater.SnapshotInfo, error) {
	info, err := u.deps.Updater.RollbackSnapshot(context.Background(), snapshotID)
	return info, u.deps.scrubErr(err)
}

type agentUpdaterBridge struct{ deps *Deps }

func (b agentUpdaterBridge) CheckNowReadOnly(ctx context.Context) (any, error) {
	if b.deps == nil || b.deps.Updater == nil {
		return map[string]any{}, nil
	}
	return b.deps.Updater.CheckManifestOnly(ctx)
}
