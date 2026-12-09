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
	"os"
	"os/exec"
	"path/filepath"
	"sort"

	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"routehelm/internal/lazyre"
	"routehelm/internal/proxyservice"
)

const (
	defaultPollInterval = 1 * time.Second
	defaultReadyTimeout = 25 * time.Second
	defaultEmitThrottle = 500 * time.Millisecond
)

// KernelInfo describes the resolved sing-box binary supplied by ResolveKernelFunc.
type KernelInfo struct {
	Installed bool
	Path      string
	Source    string
	Version   string
}

// CoreServiceClient abstracts local IPC communication with routehelm-service.
type CoreServiceClient interface {
	Health(ctx context.Context) (proxyservice.HealthResponse, error)
	Start(ctx context.Context, req proxyservice.StartRequest) (proxyservice.StartResponse, error)
	Stop(ctx context.Context, graceMs int) error
	Logs(ctx context.Context, since uint64) (proxyservice.LogsResponse, error)
	Status(ctx context.Context) proxyservice.ServiceStatus
}

// CompileRequest supplies runtime parameters to CompileFunc when starting/reloading the Sidecar.
type CompileRequest struct {
	SourceKind          string
	ProfileID           string
	ExternalFilePath    string
	MixedListenHost     string
	MixedPort           int
	AllowLAN            bool
	ClashAPIAddr        string
	ClashAPISecret      string
	DefaultMode         string
	CacheFilePath       string
	RuleSetCacheDir     string
	TunEnabled          bool
	TunStack            string
	TunMTU              int
	TunStrictRoute      bool
	TunAutoRoute        bool
	TunInterfaceName    string
	TunAddress          string
	TunEnableIPv6       bool
	TunExcludeProcesses []string
}

// CompileResult holds the compiled sing-box configuration JSON and metadata.
type CompileResult struct {
	ConfigJSON          []byte
	ExtraSecrets        []string
	AntiLoopHostCount   int
	AntiLoopProbeDomain string
	AntiLoopCIDRs       []string
	AntiLoopDomains     []string
	DirectTag           string
	ProfileName         string
	RemoteRuleSetURLs   []string
	TunInterface        string
	TunStack            string
}

// StartOptions configures a Sidecar Start or Reload operation.
type StartOptions struct {
	SourceKind          string
	ProfileID           string
	ExternalFilePath    string
	MixedListenHost     string
	MixedPort           int
	AllowLAN            bool
	Mode                string
	EnableSystemProxy   bool
	SystemProxyBypass   string
	CustomBinPath       string
	MirrorURL           string
	TunEnabled          bool
	TunStack            string
	TunMTU              int
	TunStrictRoute      bool
	TunAutoRoute        bool
	TunInterfaceName    string
	TunAddress          string
	TunEnableIPv6       bool
	TunServiceMode      bool
	TunExcludeProcesses []string
}

// ManagerConfig injects dependencies into Manager.
type ManagerConfig struct {
	DataDir               string
	CacheDir              string
	CompileFunc           func(ctx context.Context, req CompileRequest) (CompileResult, error)
	ResolveKernelFunc     func(customPath string) KernelInfo
	FastResolveKernelFunc func(customPath string) KernelInfo
	ScrubFunc             func(string) string
	EmitFunc              func(event string, data any)
	SysProxyBackend       SysProxyBackend
	GuardSpawner          GuardSpawner
	EnrichNodesFunc       func(groups []ProxyGroupDTO) []ProxyGroupDTO
	SidecarCommandFunc    func(ctx context.Context, binPath, configPath string) *exec.Cmd
	CoreServiceClient     CoreServiceClient
	EnsureWintunFunc      func(ctx context.Context, targetDir, mirrorURL string) error
	IsElevatedFunc        func() bool
	PollInterval          time.Duration
	ReadyTimeout          time.Duration
	EmitThrottle          time.Duration
}

// Manager orchestrates the sing-box Sidecar lifecycle, Clash API client,
// system proxy controller, log/connection buffers, and external profiles.
type Manager struct {
	dataDir         string
	cacheDir        string
	compileFn       func(ctx context.Context, req CompileRequest) (CompileResult, error)
	resolveKernelFn func(customPath string) KernelInfo
	scrubFn         func(string) string
	emitFn          func(event string, data any)
	enrichNodesFn   func(groups []ProxyGroupDTO) []ProxyGroupDTO
	sidecarCmdFn    func(ctx context.Context, binPath, configPath string) *exec.Cmd
	coreService     CoreServiceClient
	ensureWintunFn  func(ctx context.Context, targetDir, mirrorURL string) error
	isElevatedFn    func() bool
	pollInterval    time.Duration
	readyTimeout    time.Duration
	emitThrottle    time.Duration
	sysProxy        *SysProxyController
	profilesMu      sync.Mutex
	opMu            sync.Mutex
	windowHidden    atomic.Bool
	wakePollCh      chan struct{}
	wakeLogPollCh   chan struct{}

	mu                    sync.RWMutex
	status                ProxyRuntimeStatus
	startedAt             time.Time
	proc                  *sidecarProcess
	viaService            bool
	serviceSessionID      uint64
	clash                 *ClashClient
	streamCancel          context.CancelFunc
	streamWG              sync.WaitGroup
	intentionalStop       bool
	activeSecrets         []string
	antiLoopCIDRs         map[string]struct{}
	antiLoopDomains       map[string]struct{}
	antiLoopDirectTag     string
	lastCustomBinPath     string
	lastSystemBypass      string
	lastRemoteRuleSetURLs []string
	lastTrafficEmitTime   time.Time
	lastMemoryEmitTime    time.Time
	hasConnTotals         bool
	lastLogBuf            *logRingBuffer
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

	isElevatedFn := cfg.IsElevatedFunc
	if isElevatedFn == nil {
		isElevatedFn = proxyservice.IsCurrentProcessElevated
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
		coreService:     cfg.CoreServiceClient,
		ensureWintunFn:  cfg.EnsureWintunFunc,
		isElevatedFn:    isElevatedFn,
		pollInterval:    pollInterval,
		readyTimeout:    readyTimeout,
		emitThrottle:    emitThrottle,
		sysProxy:        NewSysProxyController(cfg.CacheDir, cfg.SysProxyBackend, cfg.GuardSpawner),
		wakePollCh:      make(chan struct{}, 1),
		wakeLogPollCh:   make(chan struct{}, 1),
		antiLoopCIDRs:   make(map[string]struct{}),
		antiLoopDomains: make(map[string]struct{}),
		lastLogBuf:      newLogRingBuffer(defaultLogBufferCap),
		status: ProxyRuntimeStatus{
			State:          StateStopped,
			Mode:           ModeRule,
			MixedListen:    fmt.Sprintf("%s:%d", DefaultMixedHost, DefaultMixedPort),
			MixedPort:      DefaultMixedPort,
			TunMode:        TunModeDisabled,
			CachedRuleSets: CountCachedRuleSets(cfg.CacheDir),
		},
	}

	if cfg.FastResolveKernelFunc != nil {
		m.refreshKernelInfoLocked(cfg.FastResolveKernelFunc(""))
	} else if m.resolveKernelFn != nil {
		m.refreshKernelInfoLocked(m.resolveKernelFn(""))
	}
	return m
}

// RecoverOnStartup cleans any stale runtime-config.json and leftover sing-box PID,
// and restores OS system proxy settings if sysproxy-backup.json was left behind by a crash
// (skipping cleanup if another live RouteHelm instance owns them).
func (m *Manager) RecoverOnStartup() (bool, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	return RecoverStaleRuntimeWithBackend(m.cacheDir, m.sysProxy.backend)
}

func (m *Manager) isActiveLocked() bool {
	return m.proc != nil || m.viaService
}

// LastRemoteRuleSetURLs returns the remote .srs rule-set URLs collected during the latest compile.
func (m *Manager) LastRemoteRuleSetURLs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.lastRemoteRuleSetURLs) == 0 {
		return nil
	}
	return append([]string(nil), m.lastRemoteRuleSetURLs...)
}

// IsRunning reports cheaply whether the sing-box Sidecar process is currently running.
func (m *Manager) IsRunning() bool {
	m.mu.RLock()
	running := m.isActiveLocked()
	m.mu.RUnlock()
	return running
}

// IsRunningOrStarting reports cheaply whether the sing-box Sidecar is currently running or starting.
func (m *Manager) IsRunningOrStarting() bool {
	m.mu.RLock()
	active := m.isActiveLocked() || m.status.State == StateStarting
	m.mu.RUnlock()
	return active
}

// NeedsKernelDownload reports whether starting with customPath requires downloading
// a managed sing-box binary (false when a custom path is configured, a test sidecar
// command override is installed, or a compatible kernel binary is already available).
func (m *Manager) NeedsKernelDownload(customPath string) bool {
	if m == nil || m.sidecarCmdFn != nil || strings.TrimSpace(customPath) != "" {
		return false
	}
	if m.resolveKernelFn == nil {
		return false
	}
	ki := m.resolveKernelFn("")
	return !ki.Installed || strings.TrimSpace(ki.Path) == ""
}

// SetKernelInfo updates the Manager's cached kernel metadata (used after install/import/settings change).
func (m *Manager) SetKernelInfo(ki KernelInfo, customBinPath string) {
	m.mu.Lock()
	m.lastCustomBinPath = strings.TrimSpace(customBinPath)
	if !m.isActiveLocked() {
		m.refreshKernelInfoLocked(ki)
	}
	m.mu.Unlock()
}

// Status returns a consistent snapshot of the current ProxyRuntimeStatus without spawning subprocesses.
func (m *Manager) Status() ProxyRuntimeStatus {
	m.mu.RLock()
	st := m.status
	if len(m.status.ModeList) > 0 {
		st.ModeList = append([]string(nil), m.status.ModeList...)
	} else {
		st.ModeList = nil
	}
	started := m.startedAt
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
	st.SystemProxyEnabled = m.sysProxy.Enabled()
	st.SysProxyGuardActive = m.sysProxy.GuardActive()
	return st
}

type preparedStart struct {
	opts        StartOptions
	mode        string
	mixedHost   string
	mixedPort   int
	mixedListen string
	kernel      KernelInfo
	clashAddr   string
	secret      string
	compileRes  CompileResult
}

func (m *Manager) resolveStartInputs(opts StartOptions) (mode, mixedHost string, mixedPort int, mixedListen string, kernel KernelInfo, err error) {
	mode, err = NormalizeMode(opts.Mode)
	if err != nil {
		return "", "", 0, "", KernelInfo{}, err
	}

	mixedHost = strings.TrimSpace(opts.MixedListenHost)
	if mixedHost == "" {
		if opts.AllowLAN {
			mixedHost = "0.0.0.0"
		} else {
			mixedHost = DefaultMixedHost
		}
	}
	mixedPort = opts.MixedPort
	if mixedPort <= 0 {
		mixedPort = DefaultMixedPort
	}
	mixedListen = net.JoinHostPort(mixedHost, strconv.Itoa(mixedPort))

	if m.resolveKernelFn == nil && m.sidecarCmdFn == nil {
		return "", "", 0, "", KernelInfo{}, ErrKernelMissing
	}
	if m.resolveKernelFn != nil {
		kernel = m.resolveKernelFn(opts.CustomBinPath)
	}
	if m.sidecarCmdFn == nil && (!kernel.Installed || strings.TrimSpace(kernel.Path) == "") {
		return mode, mixedHost, mixedPort, mixedListen, kernel, ErrKernelMissing
	}
	if m.compileFn == nil {
		return "", "", 0, "", kernel, errors.New("proxy compile callback is not configured")
	}
	return mode, mixedHost, mixedPort, mixedListen, kernel, nil
}

func (m *Manager) compilePrepared(ctx context.Context, opts StartOptions, mode, mixedHost string, mixedPort int, mixedListen string, kernel KernelInfo) (preparedStart, error) {
	clashPort, err := allocateLoopbackPort()
	if err != nil {
		return preparedStart{}, fmt.Errorf("allocate clash api port: %w", err)
	}
	clashAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(clashPort))
	secret, err := GenerateClashSecret()
	if err != nil {
		return preparedStart{}, err
	}

	cacheFilePath := ""
	if m.cacheDir != "" {
		cacheFilePath = RuntimeConfigPath(m.cacheDir)
		cacheFilePath = strings.TrimSuffix(cacheFilePath, runtimeCfgFileName) + "cache.db"
	}

	compileRes, err := m.compileFn(ctx, CompileRequest{
		SourceKind:          opts.SourceKind,
		ProfileID:           opts.ProfileID,
		ExternalFilePath:    opts.ExternalFilePath,
		MixedListenHost:     mixedHost,
		MixedPort:           mixedPort,
		AllowLAN:            opts.AllowLAN,
		ClashAPIAddr:        clashAddr,
		ClashAPISecret:      secret,
		DefaultMode:         mode,
		CacheFilePath:       cacheFilePath,
		RuleSetCacheDir:     m.cacheDir,
		TunEnabled:          opts.TunEnabled,
		TunStack:            opts.TunStack,
		TunMTU:              opts.TunMTU,
		TunStrictRoute:      opts.TunStrictRoute,
		TunAutoRoute:        opts.TunAutoRoute,
		TunInterfaceName:    opts.TunInterfaceName,
		TunAddress:          opts.TunAddress,
		TunEnableIPv6:       opts.TunEnableIPv6,
		TunExcludeProcesses: opts.TunExcludeProcesses,
	})
	if err != nil {
		return preparedStart{}, err
	}

	return preparedStart{
		opts:        opts,
		mode:        mode,
		mixedHost:   mixedHost,
		mixedPort:   mixedPort,
		mixedListen: mixedListen,
		kernel:      kernel,
		clashAddr:   clashAddr,
		secret:      secret,
		compileRes:  compileRes,
	}, nil
}

func (m *Manager) resolveTunLaunchMode(ctx context.Context, opts StartOptions) (bool, error) {
	if !opts.TunEnabled {
		return false, nil
	}
	if opts.TunServiceMode && m.coreService != nil {
		hCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		health, err := m.coreService.Health(hCtx)
		cancel()
		if err == nil && health.OK {
			return true, nil
		}
	}
	if m.isElevatedFn != nil && m.isElevatedFn() {
		return false, nil
	}
	return false, ErrTunPrivilegeRequired
}

// Start compiles the sing-box config, checks port availability, spawns the sing-box sidecar
// attached to OS lifecycle controls, waits for Clash API readiness, and optionally enables system proxy.
func (m *Manager) Start(ctx context.Context, opts StartOptions) (ProxyRuntimeStatus, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	return m.startLocked(ctx, opts)
}

func (m *Manager) startLocked(ctx context.Context, opts StartOptions) (ProxyRuntimeStatus, error) {
	startBegin := time.Now()
	m.mu.RLock()
	alreadyRunning := m.isActiveLocked()
	m.mu.RUnlock()
	if alreadyRunning {
		return m.Status(), ErrAlreadyRunning
	}

	mode, mixedHost, mixedPort, mixedListen, kernel, err := m.resolveStartInputs(opts)
	if err != nil {
		if errors.Is(err, ErrKernelMissing) {
			m.mu.Lock()
			m.refreshKernelInfoLocked(kernel)
			m.status.LastError = ErrKernelMissing.Error()
			m.mu.Unlock()
			st := m.Status()
			m.emit(EventProxyStatus, st)
			return st, ErrKernelMissing
		}
		return m.Status(), err
	}

	useService, err := m.resolveTunLaunchMode(ctx, opts)
	if err != nil {
		m.markStartError(err)
		return m.Status(), err
	}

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

	prep, err := m.compilePrepared(ctx, opts, mode, mixedHost, mixedPort, mixedListen, kernel)
	if err != nil {
		m.markStartError(err)
		return m.Status(), err
	}

	return m.launchPreparedLocked(ctx, prep, false, useService, startBegin)
}

func (m *Manager) launchPreparedLocked(ctx context.Context, prep preparedStart, keptSysProxy bool, useService bool, startBegin time.Time) (ProxyRuntimeStatus, error) {
	opts := prep.opts
	compileRes := prep.compileRes

	failAndCleanupSysProxy := func(err error) (ProxyRuntimeStatus, error) {
		if keptSysProxy && m.sysProxy.Enabled() {
			_ = m.sysProxy.Restore()
		}
		m.markStartError(err)
		return m.Status(), err
	}

	if opts.TunEnabled && m.ensureWintunFn != nil && strings.TrimSpace(prep.kernel.Path) != "" {
		if err := m.ensureWintunFn(ctx, filepath.Dir(prep.kernel.Path), opts.MirrorURL); err != nil {
			return failAndCleanupSysProxy(fmt.Errorf("prepare wintun.dll for Windows TUN mode (disable TUN to use mixed/system-proxy mode without wintun.dll): %w", err))
		}
	}

	cfgPath := RuntimeConfigPath(m.cacheDir)
	if err := writeFileAtomic(cfgPath, compileRes.ConfigJSON, 0o600); err != nil {
		return failAndCleanupSysProxy(fmt.Errorf("write runtime config: %w", err))
	}

	secrets := make([]string, 0, 3+len(compileRes.ExtraSecrets))
	secrets = append(secrets, prep.secret, "http://"+prep.clashAddr, prep.clashAddr)
	for _, s := range compileRes.ExtraSecrets {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			secrets = append(secrets, trimmed)
		}
	}
	scrubber := m.buildScrubber(secrets)

	clashClient := NewClashClient(ClashClientOptions{
		BaseURL:   "http://" + prep.clashAddr,
		Secret:    prep.secret,
		ScrubFunc: scrubber,
	})
	clashClient.SetWindowHidden(m.windowHidden.Load())

	var (
		proc      *sidecarProcess
		childPID  int
		clashCfg  ClashConfig
		svcLogSeq uint64
		err       error
	)

	if useService {
		if prevLogs, lerr := m.coreService.Logs(ctx, 0); lerr == nil {
			svcLogSeq = prevLogs.LastSeq
		}
		startResp, serr := m.coreService.Start(ctx, proxyservice.StartRequest{
			BinaryPath: prep.kernel.Path,
			ConfigPath: cfgPath,
			OwnerPID:   os.Getpid(),
			GraceMs:    2000,
		})
		if serr != nil {
			secureDeleteFile(cfgPath)
			return failAndCleanupSysProxy(fmt.Errorf("start sing-box via core service: %w", serr))
		}
		childPID = startResp.ChildPID

		clashCfg, svcLogSeq, err = m.waitForClashReadyService(ctx, clashClient, svcLogSeq)
		if err != nil {
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 4*time.Second)
			_ = m.coreService.Stop(stopCtx, 2000)
			if tailLogs, lerr := m.coreService.Logs(stopCtx, svcLogSeq); lerr == nil {
				for _, entry := range tailLogs.Entries {
					clashClient.AppendLog(entry.Level, entry.Payload)
				}
			}
			stopCancel()
			m.mu.Lock()
			m.copyLogsToFallbackLocked(clashClient)
			m.mu.Unlock()
			secureDeleteFile(cfgPath)
			scrubbedErr := errors.New(scrubber(err.Error()))
			return failAndCleanupSysProxy(scrubbedErr)
		}
	} else {
		var cmd *exec.Cmd
		if m.sidecarCmdFn != nil {
			cmd = m.sidecarCmdFn(context.Background(), prep.kernel.Path, cfgPath)
		} else {
			cmd = exec.Command(prep.kernel.Path, "run", "-c", cfgPath)
		}
		if cmd.Dir == "" && strings.TrimSpace(prep.kernel.Path) != "" {
			cmd.Dir = filepath.Dir(prep.kernel.Path)
		}
		stdoutPipe, perr := cmd.StdoutPipe()
		if perr != nil {
			secureDeleteFile(cfgPath)
			return failAndCleanupSysProxy(perr)
		}
		stderrPipe, perr := cmd.StderrPipe()
		if perr != nil {
			secureDeleteFile(cfgPath)
			return failAndCleanupSysProxy(perr)
		}

		proc, err = startSidecarProcess(cmd, SidecarPIDPath(m.cacheDir), prep.kernel.Path)
		if err != nil {
			secureDeleteFile(cfgPath)
			return failAndCleanupSysProxy(fmt.Errorf("start sing-box process: %w", err))
		}
		childPID = proc.PID()

		m.streamWG.Add(2)
		go func() {
			defer m.streamWG.Done()
			m.pipeProcessLogs(clashClient, stdoutPipe, "INFO")
		}()
		go func() {
			defer m.streamWG.Done()
			m.pipeProcessLogs(clashClient, stderrPipe, "WARN")
		}()

		clashCfg, err = m.waitForClashReady(ctx, clashClient, proc)
		if err != nil {
			_ = proc.Stop(2 * time.Second)
			m.streamWG.Wait()
			m.mu.Lock()
			m.copyLogsToFallbackLocked(clashClient)
			m.mu.Unlock()
			secureDeleteFile(cfgPath)
			scrubbedErr := errors.New(scrubber(err.Error()))
			return failAndCleanupSysProxy(scrubbedErr)
		}
	}

	startupMs := time.Since(startBegin).Milliseconds()
	if startupMs < 1 {
		startupMs = 1
	}

	activeMode := strings.TrimSpace(clashCfg.Mode)
	if activeMode == "" {
		activeMode = prep.mode
	}
	modeList := cloneNonEmptyStrings(clashCfg.ModeList)

	groupCount := 0
	probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Second)
	if groups, gerr := clashClient.GetProxies(probeCtx); gerr == nil {
		groupCount = len(groups)
	}
	probeCancel()

	streamCtx, streamCancel := context.WithCancel(context.Background())

	directTag := strings.ToLower(strings.TrimSpace(compileRes.DirectTag))
	if directTag == "" {
		directTag = "direct"
	}

	tunModeVal := TunModeDisabled
	if opts.TunEnabled {
		tunModeVal = TunModeEnabled
	}

	m.mu.Lock()
	m.refreshKernelInfoLocked(prep.kernel)
	m.lastCustomBinPath = opts.CustomBinPath
	m.lastSystemBypass = opts.SystemProxyBypass
	m.lastRemoteRuleSetURLs = append([]string(nil), compileRes.RemoteRuleSetURLs...)
	m.proc = proc
	m.viaService = useService
	var sessionID uint64
	if useService {
		m.serviceSessionID++
		sessionID = m.serviceSessionID
	}
	m.clash = clashClient
	m.streamCancel = streamCancel
	m.intentionalStop = false
	m.activeSecrets = secrets
	m.startedAt = time.Now().UTC()
	m.antiLoopCIDRs = toLowerSet(compileRes.AntiLoopCIDRs)
	m.antiLoopDomains = toLowerSet(compileRes.AntiLoopDomains)
	m.antiLoopDirectTag = directTag
	m.hasConnTotals = false
	m.status.Running = true
	m.status.State = StateRunning
	m.status.PID = childPID
	m.status.Mode = activeMode
	m.status.ModeList = modeList
	m.status.GroupCount = groupCount
	m.status.HasGroups = groupCount > 0
	m.status.MixedListen = prep.mixedListen
	m.status.MixedPort = prep.mixedPort
	m.status.AllowLAN = opts.AllowLAN
	m.status.TunEnabled = opts.TunEnabled
	m.status.TunMode = tunModeVal
	m.status.TunStack = compileRes.TunStack
	m.status.TunInterface = compileRes.TunInterface
	m.status.RunningViaService = useService
	m.status.StartupMs = startupMs
	m.status.CachedRuleSets = CountCachedRuleSets(m.cacheDir)
	m.status.ActiveSourceKind = opts.SourceKind
	m.status.ActiveProfileID = opts.ProfileID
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
		if err := m.sysProxy.SyncEnabled(prep.mixedHost, prep.mixedPort, opts.SystemProxyBypass); err != nil {
			_ = m.stopProcessLocked(context.Background(), false, true)
			m.markStartError(err)
			return m.Status(), err
		}
	}

	m.startBackgroundLoops(streamCtx, clashClient, proc, useService, sessionID, svcLogSeq)

	if len(compileRes.RemoteRuleSetURLs) > 0 && m.cacheDir != "" {
		urlsCopy := append([]string(nil), compileRes.RemoteRuleSetURLs...)
		mirrorCopy := strings.TrimSpace(opts.MirrorURL)
		proxyAddr := ""
		if dialServer, _, _, nerr := NormalizeSysProxyServer(prep.mixedHost, prep.mixedPort); nerr == nil {
			proxyAddr = dialServer
		}
		m.streamWG.Add(1)
		go func() {
			defer m.streamWG.Done()
			updated, _ := WarmupRuleSetCache(streamCtx, m.cacheDir, urlsCopy, mirrorCopy, proxyAddr)
			if updated > 0 {
				cachedCount := CountCachedRuleSets(m.cacheDir)
				m.mu.Lock()
				m.status.CachedRuleSets = cachedCount
				m.mu.Unlock()
			}
		}()
	}

	st := m.Status()
	m.emit(EventProxyStatus, st)
	return st, nil
}

// Stop gracefully stops the sing-box sidecar, restores system proxy, cancels streams,
// and securely deletes ephemeral runtime-config.json.
func (m *Manager) Stop(ctx context.Context) (ProxyRuntimeStatus, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	err := m.stopProcessLocked(ctx, false, true)
	return m.Status(), err
}

func (m *Manager) stopLocked(ctx context.Context) error {
	return m.stopProcessLocked(ctx, false, true)
}

func (m *Manager) stopProcessLocked(_ context.Context, keepSysProxy bool, emitStatus bool) error {
	m.mu.Lock()
	proc := m.proc
	viaService := m.viaService
	cancel := m.streamCancel
	clash := m.clash
	if proc == nil && !viaService && (keepSysProxy || !m.sysProxy.Enabled()) {
		m.status.Running = false
		m.status.State = StateStopped
		m.status.PID = 0
		m.status.ModeList = nil
		m.status.GroupCount = 0
		m.status.HasGroups = false
		m.status.RunningViaService = false
		m.status.TunEnabled = false
		m.status.TunStack = ""
		m.status.TunInterface = ""
		m.mu.Unlock()
		return nil
	}
	m.intentionalStop = true
	m.status.State = StateStopping
	m.proc = nil
	m.viaService = false
	m.clash = nil
	m.streamCancel = nil
	m.activeSecrets = nil
	m.hasConnTotals = false
	m.mu.Unlock()

	if emitStatus {
		m.emit(EventProxyStatus, m.Status())
	}

	var sysErr error
	if !keepSysProxy {
		sysErr = m.sysProxy.Restore()
	}

	if cancel != nil {
		cancel()
	}
	if viaService && m.coreService != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 4*time.Second)
		_ = m.coreService.Stop(stopCtx, 2000)
		stopCancel()
	}
	if proc != nil {
		_ = proc.Stop(2 * time.Second)
	}
	m.streamWG.Wait()

	if m.cacheDir != "" {
		secureDeleteFile(RuntimeConfigPath(m.cacheDir))
	}

	m.mu.Lock()
	if clash != nil {
		m.copyLogsToFallbackLocked(clash)
	}
	m.status.Running = false
	m.status.State = StateStopped
	m.status.PID = 0
	m.status.ModeList = nil
	m.status.GroupCount = 0
	m.status.HasGroups = false
	m.status.RunningViaService = false
	m.status.TunEnabled = false
	m.status.TunStack = ""
	m.status.TunInterface = ""
	m.status.StartupMs = 0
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

	if emitStatus {
		m.emit(EventProxyStatus, m.Status())
	}
	return sysErr
}

// Reload compiles the updated config BEFORE stopping the running Sidecar so compile errors
// never disrupt the running proxy, and keeps OS System Proxy + guard active across process swap
// when opts.EnableSystemProxy is true and System Proxy was already enabled.
func (m *Manager) Reload(ctx context.Context, opts StartOptions) (ProxyRuntimeStatus, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	return m.reloadLocked(ctx, opts)
}

// ReloadIfRunning atomically reloads the Sidecar only if it is currently running under m.opMu.
// Returns (status, reloaded, err); when not running, returns (status, false, nil) without starting it.
func (m *Manager) ReloadIfRunning(ctx context.Context, opts StartOptions) (ProxyRuntimeStatus, bool, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.RLock()
	running := m.isActiveLocked()
	m.mu.RUnlock()
	if !running {
		return m.Status(), false, nil
	}
	st, err := m.reloadLocked(ctx, opts)
	return st, true, err
}

func (m *Manager) reloadLocked(ctx context.Context, opts StartOptions) (ProxyRuntimeStatus, error) {
	startBegin := time.Now()
	mode, mixedHost, mixedPort, mixedListen, kernel, err := m.resolveStartInputs(opts)
	if err != nil {
		return m.Status(), err
	}

	useService, err := m.resolveTunLaunchMode(ctx, opts)
	if err != nil {
		return m.Status(), err
	}

	prep, err := m.compilePrepared(ctx, opts, mode, mixedHost, mixedPort, mixedListen, kernel)
	if err != nil {
		return m.Status(), err
	}

	wasSysProxy := m.sysProxy.Enabled()
	keepSysProxy := wasSysProxy && opts.EnableSystemProxy

	if err := m.stopProcessLocked(ctx, keepSysProxy, !keepSysProxy); err != nil {
		if keepSysProxy && m.sysProxy.Enabled() {
			_ = m.sysProxy.Restore()
		}
		return m.Status(), err
	}

	if err := checkPortAvailable(prep.mixedHost, prep.mixedPort); err != nil {
		if keepSysProxy && m.sysProxy.Enabled() {
			_ = m.sysProxy.Restore()
		}
		m.mu.Lock()
		m.refreshKernelInfoLocked(prep.kernel)
		m.status.State = StateError
		m.status.Running = false
		m.status.MixedListen = prep.mixedListen
		m.status.MixedPort = prep.mixedPort
		m.status.AllowLAN = opts.AllowLAN
		m.status.LastError = err.Error()
		m.mu.Unlock()
		st := m.Status()
		m.emit(EventProxyStatus, st)
		return st, err
	}

	m.mu.Lock()
	m.refreshKernelInfoLocked(prep.kernel)
	m.lastCustomBinPath = opts.CustomBinPath
	m.lastSystemBypass = opts.SystemProxyBypass
	m.status.State = StateStarting
	m.status.Running = false
	m.status.Mode = prep.mode
	m.status.MixedListen = prep.mixedListen
	m.status.MixedPort = prep.mixedPort
	m.status.AllowLAN = opts.AllowLAN
	m.status.ActiveSourceKind = opts.SourceKind
	m.status.ActiveProfileID = opts.ProfileID
	m.status.LastError = ""
	m.mu.Unlock()
	m.emit(EventProxyStatus, m.Status())

	return m.launchPreparedLocked(ctx, prep, keepSysProxy, useService, startBegin)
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
	running := m.isActiveLocked()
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

// SetSavedMode validates and stores a preferred routing mode while the sidecar is stopped.
func (m *Manager) SetSavedMode(mode string) (string, error) {
	validMode, err := ValidateMode(mode)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.status.Mode = validMode
	m.mu.Unlock()
	return validMode, nil
}

// SetMode hot-switches routing mode via Clash API PATCH /configs.
// When ModeList is populated from GET /configs, mode is matched case-insensitively
// against ModeList (rejecting unknown modes with ErrInvalidMode) and patched using
// the canonical casing from ModeList.
func (m *Manager) SetMode(ctx context.Context, mode string) error {
	clash, err := m.requireClash()
	if err != nil {
		return err
	}

	m.mu.RLock()
	modeList := append([]string(nil), m.status.ModeList...)
	m.mu.RUnlock()

	var targetMode string
	if len(modeList) > 0 {
		matched, ok := MatchModeInList(mode, modeList)
		if !ok {
			return fmt.Errorf("%w: %q is not in active mode list", ErrInvalidMode, mode)
		}
		targetMode = matched
	} else {
		validMode, verr := ValidateMode(mode)
		if verr != nil {
			return verr
		}
		targetMode = validMode
	}

	if err := clash.PatchMode(ctx, targetMode); err != nil {
		return err
	}

	activeMode := targetMode
	var refreshedList []string
	if cfg, cfgErr := clash.GetConfigs(ctx); cfgErr == nil {
		if mStr := strings.TrimSpace(cfg.Mode); mStr != "" {
			activeMode = mStr
		}
		if len(cfg.ModeList) > 0 {
			refreshedList = cloneNonEmptyStrings(cfg.ModeList)
		}
	}

	m.mu.Lock()
	m.status.Mode = activeMode
	if len(refreshedList) > 0 {
		m.status.ModeList = refreshedList
	}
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
	m.mu.Lock()
	if m.isActiveLocked() {
		m.status.GroupCount = len(groups)
		m.status.HasGroups = len(groups) > 0
	}
	m.mu.Unlock()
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
	if !m.hasConnTotals || snap.UploadTotal >= m.status.UpTotalBytes {
		m.status.UpTotalBytes = snap.UploadTotal
	}
	if !m.hasConnTotals || snap.DownloadTotal >= m.status.DownTotalBytes {
		m.status.DownTotalBytes = snap.DownloadTotal
	}
	m.hasConnTotals = true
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
	directTag := m.antiLoopDirectTag
	m.mu.RUnlock()

	for i := range rules {
		if m.isAntiLoopRuleWithDirectTag(rules[i], cidrs, domains, directTag) {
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
	running := m.isActiveLocked()
	m.mu.RUnlock()

	if clash != nil {
		clash.SetWindowHidden(hidden)
	}
	if prev && !hidden {
		select {
		case m.wakePollCh <- struct{}{}:
		default:
		}
		select {
		case m.wakeLogPollCh <- struct{}{}:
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
	running := m.isActiveLocked()
	mixedListen := m.status.MixedListen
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

	listenHost := DefaultMixedHost
	if h, _, err := net.SplitHostPort(mixedListen); err == nil && strings.TrimSpace(h) != "" {
		listenHost = h
	}
	dialServer, _, _, err := NormalizeSysProxyServer(listenHost, port)
	if err != nil {
		dialServer = net.JoinHostPort(DefaultMixedHost, strconv.Itoa(port))
	}
	proxyURL, _ := url.Parse("http://" + dialServer)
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

func (m *Manager) startBackgroundLoops(ctx context.Context, clash *ClashClient, proc *sidecarProcess, viaService bool, serviceSessionID uint64, initialLogSeq uint64) {
	// 1. Traffic stream
	m.streamWG.Add(1)
	go func() {
		defer m.streamWG.Done()
		m.runStreamLoop(ctx, func(sctx context.Context) error {
			return clash.StreamTraffic(sctx, func(upBps, downBps int64) {
				m.mu.Lock()
				m.status.UpRateBps = upBps
				m.status.DownRateBps = downBps
				// Keep /connections as the authoritative cumulative total baseline to avoid drift/backward jumps.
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

	// 3. Log stream (debug level so GetLogs("debug") and proxy:log include debug entries)
	m.streamWG.Add(1)
	go func() {
		defer m.streamWG.Done()
		m.runStreamLoop(ctx, func(sctx context.Context) error {
			return clash.StreamLogs(sctx, "debug", func(entry ProxyLogEntry) {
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
		if !m.windowHidden.Load() {
			m.pollConnectionsOnce(ctx, clash)
		}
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

	if viaService {
		m.streamWG.Add(1)
		go func() {
			defer m.streamWG.Done()
			m.pollServiceLogs(ctx, clash, initialLogSeq)
		}()
		go m.watchUnexpectedServiceExit(ctx, serviceSessionID, clash)
	} else {
		go m.watchUnexpectedExit(proc, clash)
	}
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
	if !m.hasConnTotals || snap.UploadTotal >= m.status.UpTotalBytes {
		m.status.UpTotalBytes = snap.UploadTotal
	}
	if !m.hasConnTotals || snap.DownloadTotal >= m.status.DownTotalBytes {
		m.status.DownTotalBytes = snap.DownloadTotal
	}
	m.hasConnTotals = true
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
		start := time.Now()
		err := fn(ctx)
		if ctx.Err() != nil {
			return
		}
		// Reconnect even on clean nil EOF while ctx is still live; reset backoff after healthy stream duration.
		if err == nil && time.Since(start) > 5*time.Second {
			backoff = 200 * time.Millisecond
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

	m.opMu.Lock()
	defer m.opMu.Unlock()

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
	m.hasConnTotals = false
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
	// Snapshot logs AFTER streamWG.Wait() so final crash lines from stdout/stderr pipes are preserved.
	m.copyLogsToFallbackLocked(clash)
	m.status.Running = false
	m.status.State = StateError
	m.status.PID = 0
	m.status.ModeList = nil
	m.status.GroupCount = 0
	m.status.HasGroups = false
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

func (m *Manager) pollServiceLogs(ctx context.Context, clash *ClashClient, since uint64) {
	if m.coreService == nil {
		return
	}
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	seq := since
	pollOnce := func() {
		reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		resp, err := m.coreService.Logs(reqCtx, seq)
		cancel()
		if err != nil {
			return
		}
		for _, item := range resp.Entries {
			entry := clash.AppendLog(item.Level, item.Payload)
			if !m.windowHidden.Load() {
				m.emit(EventProxyLog, entry)
			}
		}
		if resp.LastSeq > seq {
			seq = resp.LastSeq
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wakeLogPollCh:
			if !m.windowHidden.Load() {
				pollOnce()
			}
		case <-ticker.C:
			if m.windowHidden.Load() {
				continue
			}
			pollOnce()
		}
	}
}

func (m *Manager) watchUnexpectedServiceExit(ctx context.Context, sessionID uint64, clash *ClashClient) {
	if m.coreService == nil {
		return
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	consecutiveErrs := 0
	var exitDetail string

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			hCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			health, err := m.coreService.Health(hCtx)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				consecutiveErrs++
				if consecutiveErrs < 3 {
					continue
				}
				exitDetail = fmt.Sprintf("core service connection lost: %v", err)
			} else {
				consecutiveErrs = 0
				if health.Running {
					continue
				}
				if strings.TrimSpace(health.LastExitError) != "" {
					exitDetail = fmt.Sprintf("sing-box exited unexpectedly in core service: %s", health.LastExitError)
				} else {
					exitDetail = "sing-box exited unexpectedly in core service"
				}
			}

			m.opMu.Lock()
			m.mu.Lock()
			if m.intentionalStop || !m.viaService || m.serviceSessionID != sessionID {
				m.mu.Unlock()
				m.opMu.Unlock()
				return
			}
			cancelStreams := m.streamCancel
			m.viaService = false
			m.clash = nil
			m.streamCancel = nil
			m.activeSecrets = nil
			m.hasConnTotals = false
			m.mu.Unlock()

			if m.sysProxy.Enabled() {
				_ = m.sysProxy.Restore()
			}
			if cancelStreams != nil {
				cancelStreams()
			}
			m.streamWG.Wait()
			if m.cacheDir != "" {
				secureDeleteFile(RuntimeConfigPath(m.cacheDir))
			}

			m.mu.Lock()
			m.copyLogsToFallbackLocked(clash)
			m.status.Running = false
			m.status.State = StateError
			m.status.PID = 0
			m.status.ModeList = nil
			m.status.GroupCount = 0
			m.status.HasGroups = false
			m.status.RunningViaService = false
			m.status.TunEnabled = false
			m.status.TunStack = ""
			m.status.TunInterface = ""
			m.status.StartupMs = 0
			m.status.StartedAt = ""
			m.status.UptimeSec = 0
			m.status.UpRateBps = 0
			m.status.DownRateBps = 0
			m.status.MemoryBytes = 0
			m.status.ActiveConnections = 0
			m.status.LastError = exitDetail
			m.startedAt = time.Time{}
			m.mu.Unlock()
			m.opMu.Unlock()

			m.emit(EventProxyStatus, m.Status())
			return
		}
	}
}

func nextReadyPollBackoff(cur time.Duration) time.Duration {
	switch {
	case cur <= 40*time.Millisecond:
		return 80 * time.Millisecond
	default:
		return 150 * time.Millisecond
	}
}

func (m *Manager) waitForClashReady(ctx context.Context, clash *ClashClient, proc *sidecarProcess) (ClashConfig, error) {
	deadline := time.NewTimer(m.readyTimeout)
	defer deadline.Stop()
	backoff := 40 * time.Millisecond

	for {
		checkCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		cfg, err := clash.GetConfigs(checkCtx)
		cancel()
		if err == nil {
			return cfg, nil
		}

		waitTimer := time.NewTimer(backoff)
		select {
		case <-proc.Done():
			waitTimer.Stop()
			werr := proc.WaitErr()
			if werr != nil {
				return ClashConfig{}, fmt.Errorf("sing-box exited during startup: %w", werr)
			}
			return ClashConfig{}, errors.New("sing-box exited immediately during startup")
		case <-ctx.Done():
			waitTimer.Stop()
			return ClashConfig{}, ctx.Err()
		case <-deadline.C:
			waitTimer.Stop()
			return ClashConfig{}, fmt.Errorf("timed out waiting for sing-box Clash API readiness: %w", err)
		case <-waitTimer.C:
		}
		backoff = nextReadyPollBackoff(backoff)
	}
}

func (m *Manager) waitForClashReadyService(ctx context.Context, clash *ClashClient, initialSeq uint64) (ClashConfig, uint64, error) {
	deadline := time.NewTimer(m.readyTimeout)
	defer deadline.Stop()
	backoff := 40 * time.Millisecond
	seq := initialSeq
	checks := 0

	for {
		checkCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		cfg, err := clash.GetConfigs(checkCtx)
		cancel()
		if err == nil {
			return cfg, seq, nil
		}

		checks++
		if checks%3 == 0 && m.coreService != nil {
			hCtx, hCancel := context.WithTimeout(ctx, 1*time.Second)
			if logsResp, lerr := m.coreService.Logs(hCtx, seq); lerr == nil {
				for _, item := range logsResp.Entries {
					clash.AppendLog(item.Level, item.Payload)
				}
				if logsResp.LastSeq > seq {
					seq = logsResp.LastSeq
				}
			}
			health, herr := m.coreService.Health(hCtx)
			hCancel()
			if herr == nil && !health.Running {
				if strings.TrimSpace(health.LastExitError) != "" {
					return ClashConfig{}, seq, fmt.Errorf("sing-box exited during startup in core service: %s", health.LastExitError)
				}
				return ClashConfig{}, seq, errors.New("sing-box exited immediately during startup in core service")
			}
		}

		waitTimer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			waitTimer.Stop()
			return ClashConfig{}, seq, ctx.Err()
		case <-deadline.C:
			waitTimer.Stop()
			return ClashConfig{}, seq, fmt.Errorf("timed out waiting for sing-box Clash API readiness: %w", err)
		case <-waitTimer.C:
		}
		backoff = nextReadyPollBackoff(backoff)
	}
}

var ansiEscapeRe = lazyre.Regexp{Pattern: `\x1b\[[0-9;?]*[ -/]*[@-~]`}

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
			{"TRACE", "TRACE"},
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
	seen := make(map[string]struct{}, len(secrets))
	uniq := make([]string, 0, len(secrets))
	for _, sec := range secrets {
		if sec == "" {
			continue
		}
		if _, ok := seen[sec]; ok {
			continue
		}
		seen[sec] = struct{}{}
		uniq = append(uniq, sec)
	}
	if len(uniq) == 0 {
		if baseFn != nil {
			return baseFn
		}
		return func(s string) string { return s }
	}
	// Longest secrets first so a shorter prefix secret cannot partially expose a longer one.
	sort.Slice(uniq, func(i, j int) bool {
		if len(uniq[i]) != len(uniq[j]) {
			return len(uniq[i]) > len(uniq[j])
		}
		return uniq[i] < uniq[j]
	})
	pairs := make([]string, 0, len(uniq)*2)
	for _, sec := range uniq {
		pairs = append(pairs, sec, "[REDACTED]")
	}
	replacer := strings.NewReplacer(pairs...)
	return func(s string) string {
		out := replacer.Replace(s)
		if baseFn != nil {
			out = baseFn(out)
		}
		return out
	}
}

func (m *Manager) requireClash() (*ClashClient, error) {
	m.mu.RLock()
	clash := m.clash
	running := m.isActiveLocked()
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
	m.status.ModeList = nil
	m.status.GroupCount = 0
	m.status.HasGroups = false
	m.status.LastError = err.Error()
	m.mu.Unlock()
	m.emit(EventProxyStatus, m.Status())
}

func cloneNonEmptyStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, s := range items {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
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
	m.mu.RLock()
	directTag := m.antiLoopDirectTag
	m.mu.RUnlock()
	return m.isAntiLoopRuleWithDirectTag(rule, cidrs, domains, directTag)
}

func (m *Manager) isAntiLoopRuleWithDirectTag(rule ProxyRuleDTO, cidrs, domains map[string]struct{}, directTag string) bool {
	wantDirect := strings.ToLower(strings.TrimSpace(directTag))
	if wantDirect == "" {
		wantDirect = "direct"
	}
	gotProxy := unwrapRuleProxy(rule.Proxy)
	if gotProxy != wantDirect && gotProxy != "direct" {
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
