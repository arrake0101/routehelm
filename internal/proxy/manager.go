package proxy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultPollInterval = 1 * time.Second
	defaultReadyTimeout = 8 * time.Second
	defaultEmitThrottle = 500 * time.Millisecond
)

// KernelInfo describes the resolved sing-box binary supplied by ResolveKernelFunc.
type KernelInfo struct {
	Installed bool
	Path      string
	Source    string
	Version   string
}

// CompileRequest supplies runtime parameters to CompileFunc when starting/reloading the Sidecar.
type CompileRequest struct {
	SourceKind       string
	ProfileID        string
	ExternalFilePath string
	MixedListenHost  string
	MixedPort        int
	AllowLAN         bool
	ClashAPIAddr     string
	ClashAPISecret   string
	DefaultMode      string
	CacheFilePath    string
}

// CompileResult holds the compiled sing-box configuration JSON and metadata.
type CompileResult struct {
	ConfigJSON          []byte
	ExtraSecrets        []string
	AntiLoopHostCount   int
	AntiLoopProbeDomain string
	AntiLoopCIDRs       []string
	AntiLoopDomains     []string
	ProfileName         string
}

// StartOptions configures a Sidecar Start or Reload operation.
type StartOptions struct {
	SourceKind        string
	ProfileID         string
	ExternalFilePath  string
	MixedListenHost   string
	MixedPort         int
	AllowLAN          bool
	Mode              string
	EnableSystemProxy bool
	SystemProxyBypass string
	CustomBinPath     string
}

// ManagerConfig injects dependencies into Manager.
type ManagerConfig struct {
	DataDir            string
	CacheDir           string
	CompileFunc        func(ctx context.Context, req CompileRequest) (CompileResult, error)
	ResolveKernelFunc  func(customPath string) KernelInfo
	ScrubFunc          func(string) string
	EmitFunc           func(event string, data any)
	SysProxyBackend    SysProxyBackend
	GuardSpawner       GuardSpawner
	EnrichNodesFunc    func(groups []ProxyGroupDTO) []ProxyGroupDTO
	SidecarCommandFunc func(ctx context.Context, binPath, configPath string) *exec.Cmd
	PollInterval       time.Duration
	ReadyTimeout       time.Duration
	EmitThrottle       time.Duration
}

// Manager orchestrates the sing-box Sidecar lifecycle, Clash API client,
// system proxy controller, log/connection buffers, and external profiles.
type Manager struct {
	dataDir           string
	cacheDir          string
	compileFn         func(ctx context.Context, req CompileRequest) (CompileResult, error)
	resolveKernelFn   func(customPath string) KernelInfo
	scrubFn           func(string) string
	emitFn            func(event string, data any)
	enrichNodesFn     func(groups []ProxyGroupDTO) []ProxyGroupDTO
	sidecarCmdFn      func(ctx context.Context, binPath, configPath string) *exec.Cmd
	pollInterval      time.Duration
	readyTimeout      time.Duration
	emitThrottle      time.Duration
	sysProxy          *SysProxyController
	profilesMu        sync.Mutex
	opMu              sync.Mutex
	windowHidden      atomic.Bool
	wakePollCh        chan struct{}

	mu                  sync.RWMutex
	status              ProxyRuntimeStatus
	startedAt           time.Time
	proc                *sidecarProcess
	clash               *ClashClient
	streamCancel        context.CancelFunc
	streamWG            sync.WaitGroup
	intentionalStop     bool
	activeSecrets       []string
	antiLoopCIDRs       map[string]struct{}
	antiLoopDomains     map[string]struct{}
	lastCustomBinPath   string
	lastSystemBypass    string
	lastTrafficEmitTime time.Time
	lastMemoryEmitTime  time.Time
	lastLogBuf          *logRingBuffer
}

// NewManager creates a new Sidecar runtime Manager.
func NewManager(cfg ManagerConfig) *Manager {
	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPollInterval
	}
	readyTimeout := cfg.ReadyTimeout
	if readyTimeout <= 0 {
		readyTimeout = defaultReadyTimeout
	}
	emitThrottle := cfg.EmitThrottle
	if emitThrottle <= 0 {
		emitThrottle = defaultEmitThrottle
	}

	m := &Manager{
		dataDir:         cfg.DataDir,
		cacheDir:        cfg.CacheDir,
		compileFn:       cfg.CompileFunc,
		resolveKernelFn: cfg.ResolveKernelFunc,
		scrubFn:         cfg.ScrubFunc,
		emitFn:          cfg.EmitFunc,
		enrichNodesFn:   cfg.EnrichNodesFunc,
		sidecarCmdFn:    cfg.SidecarCommandFunc,
		pollInterval:    pollInterval,
		readyTimeout:    readyTimeout,
		emitThrottle:    emitThrottle,
		sysProxy:        NewSysProxyController(cfg.CacheDir, cfg.SysProxyBackend, cfg.GuardSpawner),
		wakePollCh:      make(chan struct{}, 1),
		antiLoopCIDRs:   make(map[string]struct{}),
		antiLoopDomains: make(map[string]struct{}),
		lastLogBuf:      newLogRingBuffer(defaultLogBufferCap),
		status: ProxyRuntimeStatus{
			State:       StateStopped,
			Mode:        ModeRule,
			MixedListen: fmt.Sprintf("%s:%d", DefaultMixedHost, DefaultMixedPort),
			MixedPort:   DefaultMixedPort,
			TunMode:     TunModeDisabled,
		},
	}

	if m.resolveKernelFn != nil {
		m.refreshKernelInfoLocked(m.resolveKernelFn(""))
	}
	return m
}

// RecoverOnStartup cleans any stale runtime-config.json and leftover sing-box PID,
// and restores OS system proxy settings if sysproxy-backup.json was left behind by a crash.
func (m *Manager) RecoverOnStartup() (bool, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	if m.cacheDir != "" {
		secureDeleteFile(RuntimeConfigPath(m.cacheDir))
		_ = CleanupStaleSidecarPID(m.cacheDir)
	}
	return RecoverStaleSystemProxyWithBackend(m.cacheDir, m.sysProxy.backend)
}

// Status returns a consistent snapshot of the current ProxyRuntimeStatus.
func (m *Manager) Status() ProxyRuntimeStatus {
	m.mu.RLock()
	st := m.status
	started := m.startedAt
	resolveFn := m.resolveKernelFn
	customBin := m.lastCustomBinPath
	m.mu.RUnlock()

	if st.Running && !started.IsZero() {
		sec := int64(time.Since(started).Seconds())
		if sec < 0 {
			sec = 0
		}
		st.UptimeSec = sec
	} else {
		st.UptimeSec = 0
	}
	if !st.Running && resolveFn != nil {
		ki := resolveFn(customBin)
		st.KernelInstalled = ki.Installed
		st.KernelPath = ki.Path
		st.KernelSource = ki.Source
		st.KernelVersion = ki.Version
	}
	st.SystemProxyEnabled = m.sysProxy.Enabled()
	st.SysProxyGuardActive = m.sysProxy.GuardActive()
	return st
}

// Start compiles the sing-box config, checks port availability, spawns the sing-box sidecar
// attached to OS lifecycle controls, waits for Clash API readiness, and optionally enables system proxy.
func (m *Manager) Start(ctx context.Context, opts StartOptions) (ProxyRuntimeStatus, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	return m.startLocked(ctx, opts)
}

func (m *Manager) startLocked(ctx context.Context, opts StartOptions) (ProxyRuntimeStatus, error) {
	m.mu.RLock()
	alreadyRunning := m.proc != nil
	m.mu.RUnlock()
	if alreadyRunning {
		return m.Status(), ErrAlreadyRunning
	}

	mode, err := NormalizeMode(opts.Mode)
	if err != nil {
		return m.Status(), err
	}

	mixedHost := strings.TrimSpace(opts.MixedListenHost)
	if mixedHost == "" {
		if opts.AllowLAN {
			mixedHost = "0.0.0.0"
		} else {
			mixedHost = DefaultMixedHost
		}
	}
	mixedPort := opts.MixedPort
	if mixedPort <= 0 {
		mixedPort = DefaultMixedPort
	}
	mixedListen := net.JoinHostPort(mixedHost, strconv.Itoa(mixedPort))

	if m.resolveKernelFn == nil && m.sidecarCmdFn == nil {
		return m.Status(), ErrKernelMissing
	}
	var kernel KernelInfo
	if m.resolveKernelFn != nil {
		kernel = m.resolveKernelFn(opts.CustomBinPath)
	}
	if m.sidecarCmdFn == nil && (!kernel.Installed || strings.TrimSpace(kernel.Path) == "") {
		m.mu.Lock()
		m.refreshKernelInfoLocked(kernel)
		m.status.LastError = ErrKernelMissing.Error()
		m.mu.Unlock()
		st := m.Status()
		m.emit(EventProxyStatus, st)
		return st, ErrKernelMissing
	}

	if m.compileFn == nil {
		return m.Status(), errors.New("proxy compile callback is not configured")
	}

	// Pre-flight TCP port conflict check BEFORE starting sing-box.
	if err := checkPortAvailable(mixedHost, mixedPort); err != nil {
		m.mu.Lock()
		m.refreshKernelInfoLocked(kernel)
		m.status.State = StateError
		m.status.Running = false
		m.status.MixedListen = mixedListen
		m.status.MixedPort = mixedPort
		m.status.AllowLAN = opts.AllowLAN
		m.status.LastError = err.Error()
		m.mu.Unlock()
		st := m.Status()
		m.emit(EventProxyStatus, st)
		return st, err
	}

	clashPort, err := allocateLoopbackPort()
	if err != nil {
		return m.Status(), fmt.Errorf("allocate clash api port: %w", err)
	}
	clashAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(clashPort))
	secret, err := GenerateClashSecret()
	if err != nil {
		return m.Status(), err
	}

	m.mu.Lock()
	m.refreshKernelInfoLocked(kernel)
	m.lastCustomBinPath = opts.CustomBinPath
	m.lastSystemBypass = opts.SystemProxyBypass
	m.status.State = StateStarting
	m.status.Running = false
	m.status.Mode = mode
	m.status.MixedListen = mixedListen
	m.status.MixedPort = mixedPort
	m.status.AllowLAN = opts.AllowLAN
	m.status.ActiveSourceKind = opts.SourceKind
	m.status.ActiveProfileID = opts.ProfileID
	m.status.LastError = ""
	m.mu.Unlock()
	m.emit(EventProxyStatus, m.Status())

	cacheFilePath := ""
	if m.cacheDir != "" {
		cacheFilePath = RuntimeConfigPath(m.cacheDir)
		cacheFilePath = strings.TrimSuffix(cacheFilePath, runtimeCfgFileName) + "cache.db"
	}

	compileRes, err := m.compileFn(ctx, CompileRequest{
		SourceKind:       opts.SourceKind,
		ProfileID:        opts.ProfileID,
		ExternalFilePath: opts.ExternalFilePath,
		MixedListenHost:  mixedHost,
		MixedPort:        mixedPort,
		AllowLAN:         opts.AllowLAN,
		ClashAPIAddr:     clashAddr,
		ClashAPISecret:   secret,
		DefaultMode:      mode,
		CacheFilePath:    cacheFilePath,
	})
	if err != nil {
		m.markStartError(err)
		return m.Status(), err
	}

	// Write ephemeral runtime config with 0600 inside <CacheDir>/singbox/runtime-config.json.
	cfgPath := RuntimeConfigPath(m.cacheDir)
	if err := writeFileAtomic(cfgPath, compileRes.ConfigJSON, 0o600); err != nil {
		m.markStartError(fmt.Errorf("write runtime config: %w", err))
		return m.Status(), err
	}

	// Build secrets list for scrubbing (Clash secret, Clash API address, and any node secrets from compiler).
	secrets := make([]string, 0, 3+len(compileRes.ExtraSecrets))
	secrets = append(secrets, secret, "http://"+clashAddr, clashAddr)
	for _, s := range compileRes.ExtraSecrets {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			secrets = append(secrets, trimmed)
		}
	}
	scrubber := m.buildScrubber(secrets)

	clashClient := NewClashClient(ClashClientOptions{
		BaseURL:   "http://" + clashAddr,
		Secret:    secret,
		ScrubFunc: scrubber,
	})
	clashClient.SetWindowHidden(m.windowHidden.Load())

	// Build sidecar exec.Cmd.
	var cmd *exec.Cmd
	if m.sidecarCmdFn != nil {
		cmd = m.sidecarCmdFn(context.Background(), kernel.Path, cfgPath)
	} else {
		cmd = exec.Command(kernel.Path, "run", "-c", cfgPath)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		secureDeleteFile(cfgPath)
		m.markStartError(err)
		return m.Status(), err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		secureDeleteFile(cfgPath)
		m.markStartError(err)
		return m.Status(), err
	}

	proc, err := startSidecarProcess(cmd, SidecarPIDPath(m.cacheDir), kernel.Path)
	if err != nil {
		secureDeleteFile(cfgPath)
		m.markStartError(fmt.Errorf("start sing-box process: %w", err))
		return m.Status(), err
	}

	// Pump stdout/stderr lines into scrubbed log ring buffer.
	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	go func() {
		defer pipeWG.Done()
		m.pipeProcessLogs(clashClient, stdoutPipe, "INFO")
	}()
	go func() {
		defer pipeWG.Done()
		m.pipeProcessLogs(clashClient, stderrPipe, "WARN")
	}()

	// Wait until Clash API responds or child process exits early.
	if err := m.waitForClashReady(ctx, clashClient, proc); err != nil {
		_ = proc.Stop(2 * time.Second)
		pipesDone := make(chan struct{})
		go func() {
			pipeWG.Wait()
			close(pipesDone)
		}()
		select {
		case <-pipesDone:
		case <-time.After(300 * time.Millisecond):
		}
		m.mu.Lock()
		m.copyLogsToFallbackLocked(clashClient)
		m.mu.Unlock()
		secureDeleteFile(cfgPath)
		scrubbedErr := errors.New(scrubber(err.Error()))
		m.markStartError(scrubbedErr)
		return m.Status(), scrubbedErr
	}

	streamCtx, streamCancel := context.WithCancel(context.Background())

	m.mu.Lock()
	m.proc = proc
	m.clash = clashClient
	m.streamCancel = streamCancel
	m.intentionalStop = false
	m.activeSecrets = secrets
	m.startedAt = time.Now().UTC()
	m.antiLoopCIDRs = toLowerSet(compileRes.AntiLoopCIDRs)
	m.antiLoopDomains = toLowerSet(compileRes.AntiLoopDomains)
	m.status.Running = true
	m.status.State = StateRunning
	m.status.PID = proc.PID()
	m.status.StartedAt = m.startedAt.Format(time.RFC3339)
	m.status.UptimeSec = 0
	m.status.ActiveProfileName = compileRes.ProfileName
	m.status.AntiLoopHostCount = compileRes.AntiLoopHostCount
	m.status.AntiLoopProbeDomain = compileRes.AntiLoopProbeDomain
	m.status.UpRateBps = 0
	m.status.DownRateBps = 0
	m.status.UpTotalBytes = 0
	m.status.DownTotalBytes = 0
	m.status.MemoryBytes = 0
	m.status.ActiveConnections = 0
	m.status.LastError = ""
	m.mu.Unlock()

	if opts.EnableSystemProxy {
		if err := m.sysProxy.Enable(mixedHost, mixedPort, opts.SystemProxyBypass); err != nil {
			// Roll back sidecar if enabling system proxy fails.
			_ = m.stopLocked(context.Background())
			m.markStartError(err)
			return m.Status(), err
		}
	}

	// Start background Clash API streams + connections poller + unexpected exit watcher.
	m.startBackgroundLoops(streamCtx, clashClient, proc)

	st := m.Status()
	m.emit(EventProxyStatus, st)
	return st, nil
}

// Stop gracefully stops the sing-box sidecar, restores system proxy, cancels streams,
// and securely deletes ephemeral runtime-config.json.
func (m *Manager) Stop(ctx context.Context) (ProxyRuntimeStatus, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	err := m.stopLocked(ctx)
	return m.Status(), err
}

func (m *Manager) stopLocked(_ context.Context) error {
	m.mu.Lock()
	proc := m.proc
	cancel := m.streamCancel
	clash := m.clash
	if proc == nil && !m.sysProxy.Enabled() {
		m.status.Running = false
		m.status.State = StateStopped
		m.status.PID = 0
		m.mu.Unlock()
		return nil
	}
	m.intentionalStop = true
	m.status.State = StateStopping
	m.proc = nil
	m.clash = nil
	m.streamCancel = nil
	m.activeSecrets = nil
	if clash != nil {
		m.copyLogsToFallbackLocked(clash)
	}
	m.mu.Unlock()

	m.emit(EventProxyStatus, m.Status())

	// Restore OS system proxy BEFORE killing sing-box so apps never hit a dead proxy port.
	sysErr := m.sysProxy.Restore()

	if cancel != nil {
		cancel()
	}
	if proc != nil {
		_ = proc.Stop(2 * time.Second)
	}
	m.streamWG.Wait()

	if m.cacheDir != "" {
		secureDeleteFile(RuntimeConfigPath(m.cacheDir))
	}

	m.mu.Lock()
	m.status.Running = false
	m.status.State = StateStopped
	m.status.PID = 0
	m.status.StartedAt = ""
	m.status.UptimeSec = 0
	m.status.UpRateBps = 0
	m.status.DownRateBps = 0
	m.status.MemoryBytes = 0
	m.status.ActiveConnections = 0
	m.startedAt = time.Time{}
	if sysErr != nil {
		m.status.LastError = sysErr.Error()
	}
	m.mu.Unlock()

	m.emit(EventProxyStatus, m.Status())
	return sysErr
}

// Reload restarts the Sidecar with updated options while cleanly restoring/re-enabling system proxy.
func (m *Manager) Reload(ctx context.Context, opts StartOptions) (ProxyRuntimeStatus, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	wasSysProxy := m.sysProxy.Enabled()
	if err := m.stopLocked(ctx); err != nil {
		return m.Status(), err
	}
	if !opts.EnableSystemProxy && wasSysProxy {
		opts.EnableSystemProxy = true
	}
	return m.startLocked(ctx, opts)
}

// Shutdown cleanly restores system proxy and terminates the Sidecar on application exit.
func (m *Manager) Shutdown(ctx context.Context) error {
	_, err := m.Stop(ctx)
	return err
}

// SetSystemProxy enables or disables the OS system proxy pointing to the active Sidecar inbound.
func (m *Manager) SetSystemProxy(enabled bool, bypass string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	if !enabled {
		err := m.sysProxy.Restore()
		m.emit(EventProxyStatus, m.Status())
		return err
	}

	m.mu.RLock()
	running := m.proc != nil
	mixedListen := m.status.MixedListen
	mixedPort := m.status.MixedPort
	fallbackBypass := m.lastSystemBypass
	m.mu.RUnlock()

	if !running {
		return ErrNotRunning
	}
	if strings.TrimSpace(bypass) == "" {
		bypass = fallbackBypass
	} else {
		m.mu.Lock()
		m.lastSystemBypass = bypass
		m.mu.Unlock()
	}

	host := DefaultMixedHost
	if h, _, err := net.SplitHostPort(mixedListen); err == nil && h != "" {
		host = h
	}
	if err := m.sysProxy.Enable(host, mixedPort, bypass); err != nil {
		return err
	}
	m.emit(EventProxyStatus, m.Status())
	return nil
}

// SetMode hot-switches routing mode ("rule" | "global" | "direct") via Clash API PATCH /configs.
func (m *Manager) SetMode(ctx context.Context, mode string) error {
	norm, err := NormalizeMode(mode)
	if err != nil {
		return err
	}
	clash, err := m.requireClash()
	if err != nil {
		return err
	}
	if err := clash.PatchMode(ctx, norm); err != nil {
		return err
	}
	m.mu.Lock()
	m.status.Mode = norm
	m.mu.Unlock()
	m.emit(EventProxyStatus, m.Status())
	return nil
}

// GetGroups fetches outbound groups via Clash API and applies EnrichNodesFunc if configured.
func (m *Manager) GetGroups(ctx context.Context) ([]ProxyGroupDTO, error) {
	clash, err := m.requireClash()
	if err != nil {
		return nil, err
	}
	groups, err := clash.GetProxies(ctx)
	if err != nil {
		return nil, err
	}
	if m.enrichNodesFn != nil {
		groups = m.enrichNodesFn(groups)
	}
	return groups, nil
}

// SelectOutbound switches the selected outbound node inside a selector group.
func (m *Manager) SelectOutbound(ctx context.Context, group, node string) error {
	clash, err := m.requireClash()
	if err != nil {
		return err
	}
	return clash.SelectOutbound(ctx, group, node)
}

// TestNodeDelay tests RTT for a single proxy node via Clash API.
func (m *Manager) TestNodeDelay(ctx context.Context, node, testURL string, timeoutMs int) (int, error) {
	clash, err := m.requireClash()
	if err != nil {
		return 0, err
	}
	return clash.TestNodeDelay(ctx, node, testURL, timeoutMs)
}

// TestGroupDelay tests RTT for all members of a proxy group via Clash API.
func (m *Manager) TestGroupDelay(ctx context.Context, group, testURL string, timeoutMs int) (map[string]int, error) {
	clash, err := m.requireClash()
	if err != nil {
		return nil, err
	}
	return clash.TestGroupDelay(ctx, group, testURL, timeoutMs)
}

// GetConnections fetches the active + closed connections snapshot.
func (m *Manager) GetConnections(ctx context.Context) (ConnectionsSnapshotDTO, error) {
	clash, err := m.requireClash()
	if err != nil {
		return ConnectionsSnapshotDTO{}, err
	}
	snap, err := clash.GetConnections(ctx)
	if err != nil {
		return ConnectionsSnapshotDTO{}, err
	}
	m.mu.Lock()
	m.status.ActiveConnections = len(snap.Active)
	m.status.UpTotalBytes = snap.UploadTotal
	m.status.DownTotalBytes = snap.DownloadTotal
	m.mu.Unlock()
	return snap, nil
}

// CloseConnection closes a single active connection by ID.
func (m *Manager) CloseConnection(ctx context.Context, id string) error {
	clash, err := m.requireClash()
	if err != nil {
		return err
	}
	return clash.CloseConnection(ctx, id)
}

// CloseAllConnections closes all active connections.
func (m *Manager) CloseAllConnections(ctx context.Context) error {
	clash, err := m.requireClash()
	if err != nil {
		return err
	}
	return clash.CloseAllConnections(ctx)
}

// GetRules fetches active routing rules and annotates RouteHelm Anti-Loop exemptions.
func (m *Manager) GetRules(ctx context.Context) ([]ProxyRuleDTO, error) {
	clash, err := m.requireClash()
	if err != nil {
		return nil, err
	}
	rules, err := clash.GetRules(ctx)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	cidrs := m.antiLoopCIDRs
	domains := m.antiLoopDomains
	m.mu.RUnlock()

	for i := range rules {
		if m.isAntiLoopRule(rules[i], cidrs, domains) {
			rules[i].AntiLoop = true
		}
	}
	return rules, nil
}

// GetLogs returns up to limit scrubbed log entries (all buffered entries if limit <= 0).
func (m *Manager) GetLogs(limit int) []ProxyLogEntry {
	m.mu.RLock()
	clash := m.clash
	m.mu.RUnlock()
	if clash != nil {
		return clash.Logs(limit)
	}
	return m.lastLogBuf.List(limit)
}

// ClearLogs empties the log buffer.
func (m *Manager) ClearLogs() {
	m.mu.RLock()
	clash := m.clash
	m.mu.RUnlock()
	if clash != nil {
		clash.ClearLogs()
	}
	m.lastLogBuf.Clear()
}

// SetWindowHidden toggles Tray Silent Energy-Saving mode:
//   - hidden == true: pauses high-frequency UI event emissions and /connections polling.
//   - hidden == false: immediately syncs current status & connections and emits to UI.
func (m *Manager) SetWindowHidden(hidden bool) {
	prev := m.windowHidden.Swap(hidden)
	m.mu.RLock()
	clash := m.clash
	running := m.proc != nil
	m.mu.RUnlock()

	if clash != nil {
		clash.SetWindowHidden(hidden)
	}
	if prev && !hidden {
		select {
		case m.wakePollCh <- struct{}{}:
		default:
		}
		if running && clash != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if snap, err := m.GetConnections(ctx); err == nil {
					m.emit(EventProxyConnections, snap)
				}
				st := m.Status()
				m.emit(EventProxyStatus, st)
				m.emit(EventProxyTraffic, TrafficSample{
					UpRateBps:      st.UpRateBps,
					DownRateBps:    st.DownRateBps,
					UpTotalBytes:   st.UpTotalBytes,
					DownTotalBytes: st.DownTotalBytes,
				})
				m.emit(EventProxyMemory, MemorySample{MemoryBytes: st.MemoryBytes})
			}()
		} else {
			m.emit(EventProxyStatus, m.Status())
		}
	}
}

// RunConnectivityChecks dials each target through the active local 127.0.0.1:<mixedPort>
// proxy to measure real RTT. When targets is empty, DefaultConnectivityTargets() is used.
func (m *Manager) RunConnectivityChecks(ctx context.Context, targets []ConnectivityTarget) []ConnectivityCheckResult {
	if len(targets) == 0 {
		targets = DefaultConnectivityTargets()
	}

	m.mu.RLock()
	running := m.proc != nil
	port := m.status.MixedPort
	m.mu.RUnlock()

	results := make([]ConnectivityCheckResult, len(targets))
	if !running || port <= 0 {
		for i, t := range targets {
			results[i] = ConnectivityCheckResult{
				Target:    t.Target,
				URL:       t.URL,
				Reachable: false,
				Error:     ErrNotRunning.Error(),
			}
		}
		return results
	}

	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	transport := &http.Transport{
		Proxy: http.ProxyURL(proxyURL),
		DialContext: (&net.Dialer{
			Timeout: 5 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		DisableKeepAlives:   true,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   6 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, tgt ConnectivityTarget) {
			defer wg.Done()
			res := ConnectivityCheckResult{
				Target: tgt.Target,
				URL:    tgt.URL,
			}
			reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()

			req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, tgt.URL, nil)
			if err != nil {
				res.Error = err.Error()
				results[idx] = res
				return
			}
			req.Header.Set("User-Agent", "RouteHelm-ProxyCheck/1.0")

			start := time.Now()
			resp, err := client.Do(req)
			if err != nil {
				// Retry once with GET if HEAD was rejected at transport/server layer cleanly.
				res.Error = err.Error()
				results[idx] = res
				return
			}
			latency := int(time.Since(start).Milliseconds())
			if latency < 1 {
				latency = 1
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
			_ = resp.Body.Close()

			res.Reachable = true
			res.LatencyMs = latency
			results[idx] = res
		}(i, target)
	}
	wg.Wait()
	return results
}

func (m *Manager) startBackgroundLoops(ctx context.Context, clash *ClashClient, proc *sidecarProcess) {
	// 1. Traffic stream
	m.streamWG.Add(1)
	go func() {
		defer m.streamWG.Done()
		m.runStreamLoop(ctx, func(sctx context.Context) error {
			return clash.StreamTraffic(sctx, func(upBps, downBps int64) {
				m.mu.Lock()
				m.status.UpRateBps = upBps
				m.status.DownRateBps = downBps
				m.status.UpTotalBytes += upBps
				m.status.DownTotalBytes += downBps
				sample := TrafficSample{
					UpRateBps:      upBps,
					DownRateBps:    downBps,
					UpTotalBytes:   m.status.UpTotalBytes,
					DownTotalBytes: m.status.DownTotalBytes,
				}
				shouldEmit := !m.windowHidden.Load() && time.Since(m.lastTrafficEmitTime) >= m.emitThrottle
				if shouldEmit {
					m.lastTrafficEmitTime = time.Now()
				}
				m.mu.Unlock()
				if shouldEmit {
					m.emit(EventProxyTraffic, sample)
				}
			})
		})
	}()

	// 2. Memory stream
	m.streamWG.Add(1)
	go func() {
		defer m.streamWG.Done()
		m.runStreamLoop(ctx, func(sctx context.Context) error {
			return clash.StreamMemory(sctx, func(inuseBytes int64) {
				m.mu.Lock()
				m.status.MemoryBytes = inuseBytes
				shouldEmit := !m.windowHidden.Load() && time.Since(m.lastMemoryEmitTime) >= m.emitThrottle
				if shouldEmit {
					m.lastMemoryEmitTime = time.Now()
				}
				m.mu.Unlock()
				if shouldEmit {
					m.emit(EventProxyMemory, MemorySample{MemoryBytes: inuseBytes})
				}
			})
		})
	}()

	// 3. Log stream
	m.streamWG.Add(1)
	go func() {
		defer m.streamWG.Done()
		m.runStreamLoop(ctx, func(sctx context.Context) error {
			return clash.StreamLogs(sctx, "info", func(entry ProxyLogEntry) {
				if !m.windowHidden.Load() {
					m.emit(EventProxyLog, entry)
				}
			})
		})
	}()

	// 4. Connections poller (paused when windowHidden == true for Tray Silent Energy-Saving)
	m.streamWG.Add(1)
	go func() {
		defer m.streamWG.Done()
		ticker := time.NewTicker(m.pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.wakePollCh:
				if m.windowHidden.Load() {
					continue
				}
				m.pollConnectionsOnce(ctx, clash)
			case <-ticker.C:
				if m.windowHidden.Load() {
					continue
				}
				m.pollConnectionsOnce(ctx, clash)
			}
		}
	}()

	// 5. Unexpected child exit watcher (Layer 2 anti-disconnect recovery)
	go m.watchUnexpectedExit(proc, clash)
}

func (m *Manager) pollConnectionsOnce(ctx context.Context, clash *ClashClient) {
	pollCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	snap, err := clash.GetConnections(pollCtx)
	if err != nil {
		return
	}
	m.mu.Lock()
	m.status.ActiveConnections = len(snap.Active)
	if snap.UploadTotal > m.status.UpTotalBytes {
		m.status.UpTotalBytes = snap.UploadTotal
	}
	if snap.DownloadTotal > m.status.DownTotalBytes {
		m.status.DownTotalBytes = snap.DownloadTotal
	}
	m.mu.Unlock()
	if !m.windowHidden.Load() {
		m.emit(EventProxyConnections, snap)
	}
}

func (m *Manager) runStreamLoop(ctx context.Context, fn func(context.Context) error) {
	backoff := 200 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		err := fn(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 2*time.Second {
			backoff *= 2
		}
	}
}

func (m *Manager) watchUnexpectedExit(proc *sidecarProcess, clash *ClashClient) {
	<-proc.Done()
	waitErr := proc.WaitErr()

	m.mu.Lock()
	if m.intentionalStop || m.proc != proc {
		m.mu.Unlock()
		return
	}
	cancel := m.streamCancel
	m.proc = nil
	m.clash = nil
	m.streamCancel = nil
	m.activeSecrets = nil
	m.copyLogsToFallbackLocked(clash)
	m.mu.Unlock()

	// Layer 2 anti-disconnect recovery: immediately restore OS system proxy if enabled!
	if m.sysProxy.Enabled() {
		_ = m.sysProxy.Restore()
	}

	if cancel != nil {
		cancel()
	}
	m.streamWG.Wait()
	proc.CleanupAfterExit()
	if m.cacheDir != "" {
		secureDeleteFile(RuntimeConfigPath(m.cacheDir))
	}

	errMsg := "sing-box sidecar exited unexpectedly"
	if waitErr != nil {
		errMsg = fmt.Sprintf("sing-box sidecar exited unexpectedly: %v", waitErr)
	}

	m.mu.Lock()
	m.status.Running = false
	m.status.State = StateError
	m.status.PID = 0
	m.status.StartedAt = ""
	m.status.UptimeSec = 0
	m.status.UpRateBps = 0
	m.status.DownRateBps = 0
	m.status.MemoryBytes = 0
	m.status.ActiveConnections = 0
	m.status.LastError = errMsg
	m.startedAt = time.Time{}
	m.mu.Unlock()

	m.emit(EventProxyStatus, m.Status())
}

func (m *Manager) waitForClashReady(ctx context.Context, clash *ClashClient, proc *sidecarProcess) error {
	deadline := time.NewTimer(m.readyTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	for {
		checkCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		_, err := clash.GetConfigs(checkCtx)
		cancel()
		if err == nil {
			return nil
		}

		select {
		case <-proc.Done():
			werr := proc.WaitErr()
			if werr != nil {
				return fmt.Errorf("sing-box exited during startup: %w", werr)
			}
			return errors.New("sing-box exited immediately during startup")
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("timed out waiting for sing-box Clash API readiness: %w", err)
		case <-ticker.C:
		}
	}
}

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func stripANSI(s string) string {
	return ansiEscapeRe.ReplaceAllString(s, "")
}

// parseProcessLogLevel detects an explicit sing-box/slog level token (e.g.
// "INFO[0000] ...", "WARN[0001] ...", "+0800 2026-12-04 07:45:00 ERROR ...")
// and falls back to defaultLevel when none is present.
func parseProcessLogLevel(cleanLine, defaultLevel string) string {
	upper := strings.ToUpper(strings.TrimSpace(cleanLine))
	checkPrefix := func(s string) (string, bool) {
		for _, pair := range []struct {
			prefix string
			level  string
		}{
			{"TRACE", "DEBUG"},
			{"DEBUG", "DEBUG"},
			{"INFO", "INFO"},
			{"WARNING", "WARN"},
			{"WARN", "WARN"},
			{"ERROR", "ERROR"},
			{"FATAL", "ERROR"},
			{"PANIC", "ERROR"},
		} {
			if strings.HasPrefix(s, pair.prefix) {
				rest := s[len(pair.prefix):]
				if rest == "" || rest[0] == '[' || rest[0] == ' ' || rest[0] == ':' || rest[0] == '\t' {
					return pair.level, true
				}
			}
		}
		return "", false
	}

	if lvl, ok := checkPrefix(upper); ok {
		return lvl
	}
	// Handle timestamp-prefixed formats such as "+0800 2026-12-04 07:45:00 INFO ...".
	fields := strings.Fields(upper)
	maxScan := len(fields)
	if maxScan > 4 {
		maxScan = 4
	}
	for i := 1; i < maxScan; i++ {
		if lvl, ok := checkPrefix(fields[i]); ok {
			return lvl
		}
	}
	return normalizeLogLevel(defaultLevel)
}

func (m *Manager) pipeProcessLogs(clash *ClashClient, r io.Reader, defaultLevel string) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 256*1024)
	for scanner.Scan() {
		clean := strings.TrimSpace(stripANSI(scanner.Text()))
		if clean == "" {
			continue
		}
		level := parseProcessLogLevel(clean, defaultLevel)
		entry := clash.AppendLog(level, clean)
		if !m.windowHidden.Load() {
			m.emit(EventProxyLog, entry)
		}
	}
}

func (m *Manager) buildScrubber(secrets []string) func(string) string {
	baseFn := m.scrubFn
	secretCopy := make([]string, len(secrets))
	copy(secretCopy, secrets)
	return func(s string) string {
		out := s
		for _, sec := range secretCopy {
			if sec != "" {
				out = strings.ReplaceAll(out, sec, "[REDACTED]")
			}
		}
		if baseFn != nil {
			out = baseFn(out)
		}
		return out
	}
}

func (m *Manager) requireClash() (*ClashClient, error) {
	m.mu.RLock()
	clash := m.clash
	running := m.proc != nil
	m.mu.RUnlock()
	if !running || clash == nil {
		return nil, ErrNotRunning
	}
	return clash, nil
}

func (m *Manager) markStartError(err error) {
	m.mu.Lock()
	m.status.Running = false
	m.status.State = StateError
	m.status.PID = 0
	m.status.LastError = err.Error()
	m.mu.Unlock()
	m.emit(EventProxyStatus, m.Status())
}

func (m *Manager) refreshKernelInfoLocked(ki KernelInfo) {
	m.status.KernelInstalled = ki.Installed
	m.status.KernelPath = ki.Path
	m.status.KernelSource = ki.Source
	m.status.KernelVersion = ki.Version
}

func (m *Manager) copyLogsToFallbackLocked(clash *ClashClient) {
	if clash == nil {
		return
	}
	for _, entry := range clash.Logs(0) {
		m.lastLogBuf.Append(entry)
	}
}

func (m *Manager) emit(event string, data any) {
	if m.emitFn != nil {
		m.emitFn(event, data)
	}
}

func unwrapRuleProxy(proxy string) string {
	p := strings.ToLower(strings.TrimSpace(proxy))
	if strings.HasPrefix(p, "route(") && strings.HasSuffix(p, ")") {
		p = strings.TrimSpace(p[len("route(") : len(p)-1])
	}
	return p
}

// extractRulePayloadValues extracts normalized lowercase matcher values from both
// classic Clash rule payloads (e.g. "203.0.113.10/32") and sing-box 1.12+/1.14+
// rule payloads (e.g. "ip_cidr=203.0.113.42/32", "ip_cidr=[203.0.113.42/32 198.51.100.7/32]",
// "domain=[probe.example.org ssh.example.org]").
func extractRulePayloadValues(payload string) []string {
	raw := strings.ToLower(strings.TrimSpace(payload))
	if raw == "" {
		return nil
	}

	var out []string
	seen := make(map[string]struct{})
	add := func(tok string) {
		t := strings.Trim(strings.TrimSpace(tok), "[]\"'")
		if t == "" {
			return
		}
		if _, ok := seen[t]; ok {
			return
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}

	// Split into whitespace/comma tokens while preserving key=[...] segments.
	var segments []string
	var cur strings.Builder
	depth := 0
	for _, r := range raw {
		switch r {
		case '[':
			depth++
			cur.WriteRune(r)
		case ']':
			if depth > 0 {
				depth--
			}
			cur.WriteRune(r)
		case ',', ' ', '\t':
			if depth == 0 {
				if cur.Len() > 0 {
					segments = append(segments, cur.String())
					cur.Reset()
				}
			} else {
				cur.WriteRune(r)
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		segments = append(segments, cur.String())
	}

	for _, seg := range segments {
		val := seg
		if _, rhs, hasEq := strings.Cut(seg, "="); hasEq {
			val = strings.TrimSpace(rhs)
		}
		val = strings.TrimPrefix(val, "[")
		val = strings.TrimSuffix(val, "]")
		for _, item := range strings.FieldsFunc(val, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		}) {
			add(item)
		}
	}
	return out
}

func (m *Manager) isAntiLoopRule(rule ProxyRuleDTO, cidrs, domains map[string]struct{}) bool {
	if unwrapRuleProxy(rule.Proxy) != "direct" {
		return false
	}
	payload := strings.ToLower(strings.TrimSpace(rule.Payload))
	ruleType := strings.ToLower(strings.TrimSpace(rule.Type))
	if strings.Contains(ruleType, "private") ||
		payload == "ip_is_private" ||
		strings.Contains(payload, "ip_is_private=true") {
		return true
	}
	for _, tok := range extractRulePayloadValues(payload) {
		if _, ok := cidrs[tok]; ok {
			return true
		}
		if _, ok := domains[tok]; ok {
			return true
		}
	}
	return false
}

func toLowerSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		trimmed := strings.ToLower(strings.TrimSpace(item))
		if trimmed != "" {
			set[trimmed] = struct{}{}
		}
	}
	return set
}

func checkPortAvailable(host string, port int) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return &PortInUseError{Addr: addr, Port: port, Err: err}
	}
	_ = ln.Close()
	return nil
}

func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address type")
	}
	return tcpAddr.Port, nil
}
