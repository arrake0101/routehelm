package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/config"
	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

// SubscriptionHealthUpdater links probe offline / monthly traffic quota alerts to self-hosted proxy nodes.
type SubscriptionHealthUpdater func(ctx context.Context, hostID, healthStatus, reason string) (int, error)

// HubManager manages the desktop passive WebSocket receiver, SQLite telemetry cache,
// dual-mode deployment, token rotation, batch host probe rollout, and subscription health linkage.
type HubManager struct {
	cfgMgr     *config.Manager
	store      *store.Store
	vault      *vault.Vault
	sshMgr     *ssh.Manager
	emitFn     func(event string, data any)
	logFn      func(category, level, source, msg string, meta map[string]any)
	subLinkFn  SubscriptionHealthUpdater
	httpClient *http.Client
	cfAPIBase  string

	mu               sync.RWMutex
	frames           map[string]HostTelemetryFrame
	connectionState  string
	lastPushAt       string
	lastError        string
	wsReconnectCount int
	running          bool

	loopCancel context.CancelFunc
	reconnect  chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup
}

func NewHubManager(
	cfgMgr *config.Manager,
	st *store.Store,
	v *vault.Vault,
	sshMgr *ssh.Manager,
	emitFn func(event string, data any),
	logFn func(category, level, source, msg string, meta map[string]any),
) *HubManager {
	hm := &HubManager{
		cfgMgr:          cfgMgr,
		store:           st,
		vault:           v,
		sshMgr:          sshMgr,
		emitFn:          emitFn,
		logFn:           logFn,
		frames:          make(map[string]HostTelemetryFrame),
		connectionState: "disabled",
		reconnect:       make(chan struct{}, 1),
	}
	hm.loadCacheFromStore(context.Background())
	hm.refreshInitialState()
	return hm
}

func (m *HubManager) SetSubscriptionHealthUpdater(fn SubscriptionHealthUpdater) {
	m.mu.Lock()
	m.subLinkFn = fn
	m.mu.Unlock()
}

// SetTestOverrides injects custom HTTP client / Cloudflare API base URL strictly for unit tests.
func (m *HubManager) SetTestOverrides(httpClient *http.Client, cfAPIBase string) {
	m.mu.Lock()
	m.httpClient = httpClient
	m.cfAPIBase = strings.TrimRight(strings.TrimSpace(cfAPIBase), "/")
	m.mu.Unlock()
}

func (m *HubManager) emit(event string, data any) {
	if m.emitFn != nil {
		m.emitFn(event, data)
	}
}

func (m *HubManager) logMsg(level, source, msg string, meta map[string]any) {
	if m.logFn != nil {
		if m.vault != nil {
			msg = m.vault.ScrubText(msg)
		}
		m.logFn("probe", level, source, msg, meta)
	}
}

func (m *HubManager) loadCacheFromStore(ctx context.Context) {
	if m.store == nil {
		return
	}
	recs, err := m.store.ListHostTelemetryCache(ctx)
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range recs {
		var frame HostTelemetryFrame
		if err := json.Unmarshal([]byte(r.FrameJSON), &frame); err != nil || strings.TrimSpace(frame.HostID) == "" {
			continue
		}
		if len(frame.Sparkline) == 0 && strings.TrimSpace(r.SparklineJSON) != "" {
			var pts []TelemetrySparkPoint
			if json.Unmarshal([]byte(r.SparklineJSON), &pts) == nil {
				frame.Sparkline = pts
			}
		}
		if frame.Sparkline == nil {
			frame.Sparkline = []TelemetrySparkPoint{}
		}
		m.frames[frame.HostID] = frame
	}
}

func (m *HubManager) refreshInitialState() {
	if m.cfgMgr == nil {
		return
	}
	cfg := m.cfgMgr.Get().ProbeHub
	backend, endpoint := ResolveActiveHub(cfg)
	m.mu.Lock()
	if backend == "none" || endpoint == "" {
		m.connectionState = "disabled"
	} else {
		m.connectionState = "disconnected"
	}
	m.mu.Unlock()
}

// Start launches the background passive WebSocket receiver goroutine cleanly.
func (m *HubManager) Start() {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.loopCancel = cancel
	m.running = true
	m.mu.Unlock()

	m.wg.Add(1)
	go m.runLoop(ctx)
}

// Close stops the passive WS receiver and waits cleanly for goroutine exit.
func (m *HubManager) Close() {
	m.stopOnce.Do(func() {
		m.mu.Lock()
		cancel := m.loopCancel
		m.running = false
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		m.wg.Wait()
	})
}

// Reconnect wakes the passive WS receiver to immediately connect/reconnect using current Settings.ProbeHub.
func (m *HubManager) Reconnect() ProbeHubStatus {
	m.Start()
	select {
	case m.reconnect <- struct{}{}:
	default:
	}
	return m.GetHubStatus()
}

func (m *HubManager) GetHubStatus() ProbeHubStatus {
	cfg := config.DefaultProbeHubSettings()
	if m.cfgMgr != nil {
		cfg = m.cfgMgr.Get().ProbeHub
	}
	backend, endpoint := ResolveActiveHub(cfg)
	mode := strings.TrimSpace(cfg.Mode)
	if mode == "" {
		mode = "auto"
	}

	m.mu.RLock()
	connState := m.connectionState
	lastPush := m.lastPushAt
	lastErr := m.lastError
	reconn := m.wsReconnectCount
	online := 0
	for _, f := range m.frames {
		if f.Online {
			online++
		}
	}
	frameCount := len(m.frames)
	m.mu.RUnlock()

	totalHosts := frameCount
	if m.store != nil {
		if hosts, err := m.store.ListHosts(context.Background()); err == nil && len(hosts) > totalHosts {
			totalHosts = len(hosts)
		}
	}
	if backend == "none" || endpoint == "" {
		connState = "disabled"
	}

	return ProbeHubStatus{
		ConfiguredMode:   mode,
		ActiveBackend:    backend,
		ActiveEndpoint:   RedactEndpointForDisplay(endpoint),
		ConnectionState:  connState,
		LastPushAt:       lastPush,
		OnlineHosts:      online,
		TotalHosts:       totalHosts,
		LastError:        lastErr,
		WSReconnectCount: reconn,
	}
}

func (m *HubManager) GetAllTelemetry() []HostTelemetryFrame {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := make([]string, 0, len(m.frames))
	for id := range m.frames {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]HostTelemetryFrame, 0, len(ids))
	for _, id := range ids {
		f := m.frames[id]
		if f.Sparkline == nil {
			f.Sparkline = []TelemetrySparkPoint{}
		}
		out = append(out, f)
	}
	return out
}

func (m *HubManager) GetHostTelemetry(hostID string) *HostTelemetryFrame {
	clean := strings.TrimSpace(hostID)
	if clean == "" {
		return nil
	}
	m.mu.RLock()
	f, ok := m.frames[clean]
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	if f.Sparkline == nil {
		f.Sparkline = []TelemetrySparkPoint{}
	}
	cp := f
	return &cp
}

func (m *HubManager) SaveHubConfig(ctx context.Context, cfg config.ProbeHubSettings) (config.ProbeHubSettings, error) {
	if m.cfgMgr == nil {
		return config.ProbeHubSettings{}, errors.New("config manager unavailable")
	}
	saved, _, err := m.cfgMgr.UpdateProbeHubWithRev(cfg)
	if err != nil {
		return config.ProbeHubSettings{}, err
	}
	m.emit("settings:updated", saved)
	st := m.Reconnect()
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    st,
		Frames:    m.GetAllTelemetry(),
		EventType: "status_change",
	})
	return saved.ProbeHub, nil
}

func (m *HubManager) deployDeps() *HubDeployDeps {
	m.mu.RLock()
	hc := m.httpClient
	cfBase := m.cfAPIBase
	m.mu.RUnlock()
	return &HubDeployDeps{
		Config:       m.cfgMgr,
		Store:        m.store,
		Vault:        m.vault,
		SSH:          m.sshMgr,
		HTTPClient:   hc,
		CFAPIBaseURL: cfBase,
		LogFn:        m.logFn,
	}
}

func (m *HubManager) DeployCloudflareHub(ctx context.Context, req DeployCloudflareHubRequest) (DeployCloudflareHubResult, error) {
	res, err := DeployCloudflareProbeHub(ctx, m.deployDeps(), req)
	if err != nil {
		return DeployCloudflareHubResult{}, err
	}
	if m.cfgMgr != nil {
		m.emit("settings:updated", m.cfgMgr.Get())
	}
	st := m.Reconnect()
	res.Status = &st
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    st,
		Frames:    m.GetAllTelemetry(),
		EventType: "status_change",
	})
	return res, nil
}

func (m *HubManager) DeployHostHub(ctx context.Context, req DeployHostHubRequest) (DeployHostHubResult, error) {
	res, err := DeployHostProbeHub(ctx, m.deployDeps(), req)
	if err != nil {
		return DeployHostHubResult{}, err
	}
	if m.cfgMgr != nil {
		m.emit("settings:updated", m.cfgMgr.Get())
	}
	st := m.Reconnect()
	res.Status = &st
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    st,
		Frames:    m.GetAllTelemetry(),
		EventType: "status_change",
	})
	return res, nil
}

func (m *HubManager) resolveReadToken(ctx context.Context, cfg config.ProbeHubSettings) (string, error) {
	ref := strings.TrimSpace(cfg.ReadSecretRef)
	if ref == "" {
		return "", fmt.Errorf("%w: readSecretRef is not configured", ErrProbeHubAuth)
	}
	if !vault.HasScopePrefix(ref, vault.ScopeProbe) {
		return "", fmt.Errorf("%w: readSecretRef must be in vault://probe/ scope", ErrProbeHubAuth)
	}
	if m.vault == nil {
		return "", errors.New("vault unavailable")
	}
	p, meta, err := m.vault.Resolve(ctx, ref)
	if err != nil {
		return "", err
	}
	if meta.Kind != "" && meta.Kind != vault.KindProbeReadToken {
		return "", fmt.Errorf("%w: readSecretRef has unexpected kind %q", ErrProbeHubAuth, meta.Kind)
	}
	tok := strings.TrimSpace(p.Secret)
	if tok == "" {
		return "", fmt.Errorf("%w: empty read token", ErrProbeHubAuth)
	}
	return tok, nil
}

func (m *HubManager) resolveWriteMasterSecret(ctx context.Context, cfg config.ProbeHubSettings) (string, error) {
	ref := strings.TrimSpace(cfg.WriteSecretRef)
	if ref == "" {
		return "", fmt.Errorf("%w: writeSecretRef is not configured", ErrProbeHubAuth)
	}
	if !vault.HasScopePrefix(ref, vault.ScopeProbe) {
		return "", fmt.Errorf("%w: writeSecretRef must be in vault://probe/ scope", ErrProbeHubAuth)
	}
	if m.vault == nil {
		return "", errors.New("vault unavailable")
	}
	p, meta, err := m.vault.Resolve(ctx, ref)
	if err != nil {
		return "", err
	}
	if meta.Kind != "" && meta.Kind != vault.KindProbeWriteSecret {
		return "", fmt.Errorf("%w: writeSecretRef has unexpected kind %q", ErrProbeHubAuth, meta.Kind)
	}
	sec := strings.TrimSpace(p.Secret)
	if sec == "" {
		return "", fmt.Errorf("%w: empty write master secret", ErrProbeHubAuth)
	}
	return sec, nil
}

// ResolveHostProbeInjection resolves the active Probe Hub endpoint and per-host HMAC write token
// strictly in memory for workflow `official.probe.cfsm` auto-injection.
func (m *HubManager) ResolveHostProbeInjection(ctx context.Context, hostID string) (endpoint, hostWriteToken string, ok bool) {
	if m == nil || m.cfgMgr == nil || m.vault == nil {
		return "", "", false
	}
	cfg := m.cfgMgr.Get().ProbeHub
	backend, ep := ResolveActiveHub(cfg)
	if backend == "none" || ep == "" {
		return "", "", false
	}
	master, err := m.resolveWriteMasterSecret(ctx, cfg)
	if err != nil || master == "" {
		return "", "", false
	}
	defer func() { master = "" }()
	tok := DeriveHostReportToken(master, hostID)
	if tok == "" {
		return "", "", false
	}
	return ep, tok, true
}

func (m *HubManager) TestHubConnection(ctx context.Context) (TestHubConnectionResult, error) {
	if m.cfgMgr == nil {
		return TestHubConnectionResult{}, errors.New("config manager unavailable")
	}
	cfg := m.cfgMgr.Get().ProbeHub
	backend, endpoint := ResolveActiveHub(cfg)
	if backend == "none" || endpoint == "" {
		return TestHubConnectionResult{
			OK:            false,
			ActiveBackend: "none",
			Message:       "Probe hub is disabled or not configured",
			Error:         ErrProbeHubDisabled.Error(),
		}, nil
	}
	if _, err := netsec.ValidatePublicURL(endpoint, allowLoopbackProbeHub()); err != nil {
		return TestHubConnectionResult{
			OK:            false,
			ActiveBackend: backend,
			Endpoint:      RedactEndpointForDisplay(endpoint),
			Message:       "Endpoint blocked by SSRF policy",
			Error:         err.Error(),
		}, nil
	}

	client := m.deployDeps().httpClient()
	start := time.Now()
	if err := checkHubHealthz(ctx, client, endpoint+"/healthz"); err != nil {
		clean := err.Error()
		if m.vault != nil {
			clean = m.vault.ScrubText(clean)
		}
		return TestHubConnectionResult{
			OK:            false,
			ActiveBackend: backend,
			Endpoint:      RedactEndpointForDisplay(endpoint),
			LatencyMs:     time.Since(start).Milliseconds(),
			Message:       "Health check failed",
			Error:         clean,
		}, nil
	}

	readToken, rerr := m.resolveReadToken(ctx, cfg)
	if rerr != nil {
		return TestHubConnectionResult{
			OK:            false,
			ActiveBackend: backend,
			Endpoint:      RedactEndpointForDisplay(endpoint),
			LatencyMs:     time.Since(start).Milliseconds(),
			Message:       "Read token missing or invalid in Vault",
			Error:         rerr.Error(),
		}, nil
	}
	defer func() { readToken = "" }()

	frames, serr := m.fetchSnapshotHTTP(ctx, client, endpoint, readToken)
	latency := time.Since(start).Milliseconds()
	if serr != nil {
		clean := serr.Error()
		if m.vault != nil {
			clean = m.vault.ScrubText(clean)
		}
		return TestHubConnectionResult{
			OK:            false,
			ActiveBackend: backend,
			Endpoint:      RedactEndpointForDisplay(endpoint),
			LatencyMs:     latency,
			Message:       "Authenticated snapshot check failed",
			Error:         clean,
		}, nil
	}

	online := 0
	for _, f := range frames {
		if f.Online {
			online++
		}
	}
	return TestHubConnectionResult{
		OK:            true,
		ActiveBackend: backend,
		Endpoint:      RedactEndpointForDisplay(endpoint),
		LatencyMs:     latency,
		OnlineHosts:   online,
		Message:       fmt.Sprintf("Connected to %s probe hub (%dms, %d/%d hosts online)", backend, latency, online, len(frames)),
	}, nil
}

// RotateHubTokens generates new 32-byte write master secret & read token in Vault, updates Settings,
// pushes new secrets to active Cloudflare Worker / Fallback Host, removes old Vault refs, and reconnects WS.
func (m *HubManager) RotateHubTokens(ctx context.Context, confirm bool) (RotateHubTokensResult, error) {
	if !confirm {
		return RotateHubTokensResult{}, fmt.Errorf("%w: confirm=true is required to rotate probe hub tokens", ErrInvalidProbeInput)
	}
	if m.cfgMgr == nil || m.vault == nil {
		return RotateHubTokensResult{}, errors.New("probe hub dependencies unavailable")
	}

	curCfg := m.cfgMgr.Get().ProbeHub
	oldWriteRef := strings.TrimSpace(curCfg.WriteSecretRef)
	oldReadRef := strings.TrimSpace(curCfg.ReadSecretRef)

	newWrite, err := GenerateRandomHubSecret()
	if err != nil {
		return RotateHubTokensResult{}, err
	}
	newRead, err := GenerateRandomHubSecret()
	if err != nil {
		return RotateHubTokensResult{}, err
	}
	defer func() { newWrite = ""; newRead = "" }()

	wMeta, err := m.vault.Store(ctx, vault.ScopeProbe, "Probe Hub Write Master Secret (Rotated)", vault.KindProbeWriteSecret, vault.SecretPayload{Secret: newWrite})
	if err != nil {
		return RotateHubTokensResult{}, err
	}
	rMeta, err := m.vault.Store(ctx, vault.ScopeProbe, "Probe Hub Desktop Read Token (Rotated)", vault.KindProbeReadToken, vault.SecretPayload{Secret: newRead})
	if err != nil {
		_ = m.vault.Delete(ctx, wMeta.Ref)
		return RotateHubTokensResult{}, err
	}

	nextCfg := curCfg
	nextCfg.WriteSecretRef = wMeta.Ref
	nextCfg.ReadSecretRef = rMeta.Ref

	saved, _, err := m.cfgMgr.UpdateProbeHubWithRev(nextCfg)
	if err != nil {
		_ = m.vault.Delete(ctx, wMeta.Ref)
		_ = m.vault.Delete(ctx, rMeta.Ref)
		return RotateHubTokensResult{}, err
	}

	// Clean up previous refs AFTER settings.json points to new refs (VaultRefScanner safe!)
	if oldWriteRef != "" && oldWriteRef != wMeta.Ref {
		_ = m.vault.Delete(ctx, oldWriteRef)
	}
	if oldReadRef != "" && oldReadRef != rMeta.Ref {
		_ = m.vault.Delete(ctx, oldReadRef)
	}

	var warnings []string
	deps := m.deployDeps()
	// Best-effort sync of rotated secrets to configured Cloudflare Worker
	if curCfg.CFAccountID != "" && curCfg.CFTokenSecretRef != "" {
		if _, derr := DeployCloudflareProbeHub(ctx, deps, DeployCloudflareHubRequest{
			AccountID:      curCfg.CFAccountID,
			TokenSecretRef: curCfg.CFTokenSecretRef,
			WorkerName:     curCfg.CFWorkerName,
			CustomDomain:   curCfg.CFCustomDomain,
		}); derr != nil {
			warnings = append(warnings, "Cloudflare secret sync warning: "+m.vault.ScrubText(derr.Error()))
		}
	}
	// Best-effort sync of rotated secrets to configured Fallback Host
	if curCfg.FallbackHostID != "" && curCfg.FallbackPublicBaseURL != "" && m.sshMgr != nil {
		if _, derr := DeployHostProbeHub(ctx, deps, DeployHostHubRequest{
			HostID:           curCfg.FallbackHostID,
			PublicBaseURL:    curCfg.FallbackPublicBaseURL,
			Port:             curCfg.FallbackPort,
			ConfirmCaddyInit: true,
		}); derr != nil {
			warnings = append(warnings, "Fallback host env sync warning: "+m.vault.ScrubText(derr.Error()))
		}
	}

	m.emit("settings:updated", saved)
	st := m.Reconnect()
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    st,
		Frames:    m.GetAllTelemetry(),
		EventType: "status_change",
	})
	return RotateHubTokensResult{
		OK:             true,
		WriteSecretRef: wMeta.Ref,
		ReadSecretRef:  rMeta.Ref,
		Warnings:       warnings,
		Message:        "Probe hub master write secret and read token rotated. Redeploy host probes to distribute newly derived per-host tokens.",
		Status:         &st,
	}, nil
}

// DeployProbeToHosts batch-installs or switches existing hosts to report into the active Probe Hub
// using unique per-host HMAC-derived write tokens (NEVER passing the master secret or read token!).
func (m *HubManager) DeployProbeToHosts(ctx context.Context, req DeployProbeToHostsRequest) (DeployProbeToHostsResult, error) {
	if m.cfgMgr == nil || m.store == nil || m.vault == nil || m.sshMgr == nil {
		return DeployProbeToHostsResult{}, errors.New("probe hub dependencies unavailable")
	}
	cfg := m.cfgMgr.Get().ProbeHub
	backend, endpoint := ResolveActiveHub(cfg)
	if backend == "none" || endpoint == "" {
		return DeployProbeToHostsResult{}, ErrProbeHubDisabled
	}
	writeMaster, err := m.resolveWriteMasterSecret(ctx, cfg)
	if err != nil {
		return DeployProbeToHostsResult{}, err
	}
	defer func() { writeMaster = "" }()

	allHosts, err := m.store.ListHosts(ctx)
	if err != nil {
		return DeployProbeToHostsResult{}, err
	}
	hostByID := make(map[string]store.HostRecord, len(allHosts))
	for _, h := range allHosts {
		hostByID[h.ID] = h
	}
	targetIDs := req.HostIDs
	if len(targetIDs) == 0 {
		targetIDs = make([]string, 0, len(allHosts))
		for _, h := range allHosts {
			targetIDs = append(targetIDs, h.ID)
		}
	}

	out := DeployProbeToHostsResult{
		Total:   len(targetIDs),
		Results: make([]HostProbeDeployItem, 0, len(targetIDs)),
	}
	for _, rawID := range targetIDs {
		hid := strings.TrimSpace(rawID)
		h, exists := hostByID[hid]
		if !exists {
			out.Failed++
			out.Results = append(out.Results, HostProbeDeployItem{
				HostID: hid,
				OK:     false,
				Error:  "host not found",
			})
			continue
		}
		perHostToken := DeriveHostReportToken(writeMaster, h.ID)
		script, _, serr := BuildCFSMInstallScript(CFSMInstallConfig{
			WorkerURL:      endpoint,
			HostLabel:      h.Name,
			HostID:         h.ID,
			MirrorBase:     req.MirrorBase,
			Version:        req.Version,
			TCPPingTargets: req.TCPPingTargets,
		}, perHostToken)
		if serr != nil {
			out.Failed++
			out.Results = append(out.Results, HostProbeDeployItem{
				HostID:   h.ID,
				HostName: h.Name,
				OK:       false,
				Error:    m.vault.ScrubText(serr.Error(), perHostToken),
			})
			continue
		}
		res, execErr := m.sshMgr.ExecCommand(ctx, h.ID, script, ssh.ExecOptions{Timeout: 90 * time.Second, Mutating: true})
		if execErr != nil || res.ExitCode != 0 {
			errMsg := ""
			if execErr != nil {
				errMsg = execErr.Error()
			} else {
				errMsg = strings.TrimSpace(res.Stderr)
				if errMsg == "" {
					errMsg = fmt.Sprintf("exit code %d", res.ExitCode)
				}
			}
			out.Failed++
			out.Results = append(out.Results, HostProbeDeployItem{
				HostID:   h.ID,
				HostName: h.Name,
				OK:       false,
				Error:    m.vault.ScrubText(errMsg, perHostToken),
			})
			continue
		}
		out.Succeeded++
		out.Results = append(out.Results, HostProbeDeployItem{
			HostID:   h.ID,
			HostName: h.Name,
			OK:       true,
			Message:  fmt.Sprintf("Probe configured for %s (%s)", RedactEndpointForDisplay(endpoint), backend),
		})
	}
	out.Message = fmt.Sprintf("Deployed probe to %d/%d host(s)", out.Succeeded, out.Total)
	return out, nil
}

// --- Passive WebSocket Receiver Loop ---

func (m *HubManager) runLoop(ctx context.Context) {
	defer m.wg.Done()

	backoff := 1 * time.Second
	consecutiveWSFailures := 0

	for {
		if ctx.Err() != nil {
			return
		}
		cfg := config.DefaultProbeHubSettings()
		if m.cfgMgr != nil {
			cfg = m.cfgMgr.Get().ProbeHub
		}
		backend, endpoint := ResolveActiveHub(cfg)
		if backend == "none" || endpoint == "" {
			m.setConnState("disabled", "")
			select {
			case <-ctx.Done():
				return
			case <-m.reconnect:
				backoff = 1 * time.Second
				consecutiveWSFailures = 0
			case <-time.After(15 * time.Second):
			}
			continue
		}

		readToken, err := m.resolveReadToken(ctx, cfg)
		if err != nil {
			m.setConnState("disconnected", "read token unavailable in Vault")
			select {
			case <-ctx.Done():
				return
			case <-m.reconnect:
				backoff = 1 * time.Second
			case <-time.After(10 * time.Second):
			}
			continue
		}

		m.setConnState("connecting", "")
		wsErr := m.runSingleWSConnection(ctx, endpoint, readToken)
		readToken = ""
		if ctx.Err() != nil {
			return
		}

		if wsErr == nil {
			// Clean reconnect signal
			backoff = 1 * time.Second
			consecutiveWSFailures = 0
			continue
		}

		consecutiveWSFailures++
		cleanErr := wsErr.Error()
		if m.vault != nil {
			cleanErr = m.vault.ScrubText(cleanErr)
		}

		m.mu.Lock()
		m.wsReconnectCount++
		m.mu.Unlock()

		// Ultra-low-frequency HTTP /v1/snapshot fallback ONLY after >=2 consecutive WS failures!
		if consecutiveWSFailures >= 2 {
			if tok, terr := m.resolveReadToken(ctx, cfg); terr == nil {
				if frames, herr := m.fetchSnapshotHTTP(ctx, m.deployDeps().httpClient(), endpoint, tok); herr == nil {
					m.setConnState("fallback_http", cleanErr)
					m.applySnapshotFrames(ctx, frames, "snapshot_init")
				} else {
					m.setConnState("disconnected", cleanErr)
				}
			} else {
				m.setConnState("disconnected", cleanErr)
			}
		} else {
			m.setConnState("disconnected", cleanErr)
		}

		wait := backoff
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-m.reconnect:
			backoff = 1 * time.Second
			consecutiveWSFailures = 0
		case <-time.After(wait):
		}
	}
}

func (m *HubManager) runSingleWSConnection(ctx context.Context, endpoint, readToken string) error {
	if _, err := netsec.ValidatePublicURL(endpoint, allowLoopbackProbeHub()); err != nil {
		return err
	}
	wsURL, err := HTTPToWSURL(endpoint + "/v1/ws/client")
	if err != nil {
		return err
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	defer dialCancel()

	hc := m.deployDeps().httpClient()
	conn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + readToken},
		},
	})
	if err != nil {
		return err
	}
	conn.SetReadLimit(4 << 20)
	defer conn.CloseNow()

	m.setConnState("connected", "")
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    m.GetHubStatus(),
		Frames:    m.GetAllTelemetry(),
		EventType: "status_change",
	})

	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()

	// Interrupt active WS read immediately when Reconnect() is triggered
	reconnTriggered := false
	reconnDone := make(chan struct{})
	go func() {
		defer close(reconnDone)
		select {
		case <-connCtx.Done():
		case <-m.reconnect:
			reconnTriggered = true
			connCancel()
			_ = conn.Close(websocket.StatusNormalClosure, "reconnect")
		}
	}()

	for {
		_, data, rerr := conn.Read(connCtx)
		if rerr != nil {
			connCancel()
			<-reconnDone
			if reconnTriggered {
				return nil
			}
			return rerr
		}
		var env HubWireMessage
		if jerr := json.Unmarshal(data, &env); jerr != nil {
			continue
		}
		switch env.Type {
		case "snapshot_init":
			m.applySnapshotFrames(ctx, env.Frames, "snapshot_init")
		case "telemetry_delta":
			if env.Frame != nil {
				m.applyDeltaFrame(ctx, *env.Frame, "telemetry_delta")
			}
		case "host_offline":
			if env.Frame != nil {
				f := *env.Frame
				f.Online = false
				m.applyDeltaFrame(ctx, f, "host_offline")
			} else if strings.TrimSpace(env.HostID) != "" {
				m.markLocalHostOffline(ctx, env.HostID)
			}
		case "ping":
			_ = writeWSJSON(connCtx, conn, HubWireMessage{Type: "pong", TS: time.Now().UTC().Unix()})
		}
	}
}

func (m *HubManager) fetchSnapshotHTTP(ctx context.Context, client *http.Client, endpoint, readToken string) ([]HostTelemetryFrame, error) {
	snapURL := endpoint + "/v1/snapshot"
	if _, err := netsec.ValidatePublicURL(snapURL, allowLoopbackProbeHub()); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, snapURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+readToken)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("snapshot HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Frames []HostTelemetryFrame `json:"frames"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	return parsed.Frames, nil
}

func (m *HubManager) setConnState(state, lastErr string) {
	m.mu.Lock()
	changed := m.connectionState != state || m.lastError != lastErr
	m.connectionState = state
	m.lastError = lastErr
	m.mu.Unlock()
	if changed {
		m.emit("probe:telemetry", ProbeTelemetryEvent{
			Status:    m.GetHubStatus(),
			Frames:    m.GetAllTelemetry(),
			EventType: "status_change",
		})
	}
}

func (m *HubManager) applySnapshotFrames(ctx context.Context, frames []HostTelemetryFrame, eventType string) {
	now := time.Now().UTC().Format(time.RFC3339)
	m.mu.Lock()
	for _, f := range frames {
		if strings.TrimSpace(f.HostID) == "" {
			continue
		}
		if f.Sparkline == nil {
			f.Sparkline = []TelemetrySparkPoint{}
		}
		m.frames[f.HostID] = f
	}
	m.lastPushAt = now
	m.mu.Unlock()

	for _, f := range frames {
		if strings.TrimSpace(f.HostID) == "" {
			continue
		}
		m.persistFrameToCache(ctx, f)
		m.evaluateSubscriptionLink(ctx, f)
	}

	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    m.GetHubStatus(),
		Frames:    m.GetAllTelemetry(),
		EventType: eventType,
	})
}

func (m *HubManager) applyDeltaFrame(ctx context.Context, frame HostTelemetryFrame, eventType string) {
	if strings.TrimSpace(frame.HostID) == "" {
		return
	}
	if frame.Sparkline == nil {
		frame.Sparkline = []TelemetrySparkPoint{}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	m.mu.Lock()
	m.frames[frame.HostID] = frame
	m.lastPushAt = now
	m.mu.Unlock()

	m.persistFrameToCache(ctx, frame)
	m.evaluateSubscriptionLink(ctx, frame)

	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:      m.GetHubStatus(),
		Frames:      m.GetAllTelemetry(),
		DeltaHostID: frame.HostID,
		EventType:   eventType,
	})
}

func (m *HubManager) markLocalHostOffline(ctx context.Context, hostID string) {
	clean := strings.TrimSpace(hostID)
	m.mu.Lock()
	f, ok := m.frames[clean]
	if ok {
		f.Online = false
		m.frames[clean] = f
		m.lastPushAt = time.Now().UTC().Format(time.RFC3339)
	}
	m.mu.Unlock()
	if ok {
		m.persistFrameToCache(ctx, f)
		m.evaluateSubscriptionLink(ctx, f)
		m.emit("probe:telemetry", ProbeTelemetryEvent{
			Status:      m.GetHubStatus(),
			Frames:      m.GetAllTelemetry(),
			DeltaHostID: clean,
			EventType:   "host_offline",
		})
	}
}

func (m *HubManager) persistFrameToCache(ctx context.Context, f HostTelemetryFrame) {
	if m.store == nil {
		return
	}
	frameRaw, err := json.Marshal(f)
	if err != nil {
		return
	}
	sparkRaw, _ := json.Marshal(f.Sparkline)
	_ = m.store.UpsertHostTelemetryCache(ctx, m.vault, store.HostTelemetryCacheRecord{
		HostID:        f.HostID,
		FrameJSON:     string(frameRaw),
		SparklineJSON: string(sparkRaw),
		Online:        f.Online,
		ReportedAt:    f.ReportedAt,
	})
}

// evaluateSubscriptionLink updates self-hosted proxy node health ("dead" on offline, "degraded" on monthly quota >= warnPct,
// "active" when healthy) whenever autoLinkSubscriptions is enabled.
func (m *HubManager) evaluateSubscriptionLink(ctx context.Context, f HostTelemetryFrame) {
	m.mu.RLock()
	fn := m.subLinkFn
	m.mu.RUnlock()
	if fn == nil || m.cfgMgr == nil {
		return
	}
	cfg := m.cfgMgr.Get().ProbeHub
	if !cfg.AutoLinkSubscriptions {
		return
	}
	if !f.Online {
		_, _ = fn(ctx, f.HostID, "dead", "probe hub reported host offline")
		return
	}
	warnPct := cfg.MonthlyQuotaWarnPct
	if warnPct <= 0 {
		warnPct = 95
	}
	if m.store != nil {
		if host, err := m.store.GetHost(ctx, f.HostID); err == nil && host.MonthlyBwGB > 0 {
			usedBytes := float64(f.MonthRxBytes + f.MonthTxBytes)
			quotaBytes := host.MonthlyBwGB * 1024 * 1024 * 1024
			if quotaBytes > 0 && (usedBytes/quotaBytes)*100.0 >= float64(warnPct) {
				_, _ = fn(ctx, f.HostID, "degraded", fmt.Sprintf("monthly traffic reached %.1f%% (>= %d%%)", (usedBytes/quotaBytes)*100.0, warnPct))
				return
			}
		}
	}
	_, _ = fn(ctx, f.HostID, "active", "probe hub heartbeat healthy")
}
