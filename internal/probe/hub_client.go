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

// HostAutoTagUpdatedHook notifies app services (e.g. to emit vps:updated) whenever telemetry updates a host's auto-tags.
type HostAutoTagUpdatedHook func(host store.HostRecord)

// HubPreFlightHealth reports server-side probe hub readiness for Step ⑤ pre-flight lights.
type HubPreFlightHealth struct {
	Configured     bool
	Backend        string
	Endpoint       string
	HasWriteSecret bool
	HasReadToken   bool
	Healthy        bool
	LatencyMs      int64
	Error          string
}

type cachedHostBwEntry struct {
	bwGB float64
	at   time.Time
}

type syncedProbeEntry struct {
	online bool
	at     time.Time
}

type syncedSubEntry struct {
	health string
	at     time.Time
}

const (
	probeAutoTagCacheTTL = 30 * time.Second
	subHealthCacheTTL    = 60 * time.Second
)

// HubManager manages the desktop passive WebSocket receiver, SQLite telemetry cache,
// dual-mode deployment, token rotation, batch host probe rollout, and subscription health linkage.
type HubManager struct {
	cfgMgr        *config.Manager
	store         *store.Store
	vault         *vault.Vault
	sshMgr        *ssh.Manager
	emitFn        func(event string, data any)
	logFn         func(category, level, source, msg string, meta map[string]any)
	subLinkFn     SubscriptionHealthUpdater
	hostUpdatedFn HostAutoTagUpdatedHook
	httpClient    *http.Client
	cfAPIBase     string

	mu                 sync.RWMutex
	pooledHTTP         *http.Client
	pooledHTTPLoopback bool
	frames             map[string]HostTelemetryFrame
	dirtyCacheHosts    map[string]struct{}
	syncedProbeOnline  map[string]syncedProbeEntry
	syncedSubHealth    map[string]syncedSubEntry
	cachedHostBw       map[string]cachedHostBwEntry
	cachedHostCount    int
	cachedHostCountAt  time.Time
	connectionState    string
	connectedEndpoint  string
	lastPushAt         string
	lastError          string
	wsReconnectCount   int
	running            bool
	cachedHealthAt     time.Time
	cachedHealthEP     string
	cachedHealthOK     bool
	cachedHealthLatMs  int64
	cachedHealthErr    string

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
		cfgMgr:            cfgMgr,
		store:             st,
		vault:             v,
		sshMgr:            sshMgr,
		emitFn:            emitFn,
		logFn:             logFn,
		frames:            make(map[string]HostTelemetryFrame),
		dirtyCacheHosts:   make(map[string]struct{}),
		syncedProbeOnline: make(map[string]syncedProbeEntry),
		syncedSubHealth:   make(map[string]syncedSubEntry),
		cachedHostBw:      make(map[string]cachedHostBwEntry),
		connectionState:   "disabled",
		reconnect:         make(chan struct{}, 1),
	}
	hm.loadCacheFromStore(context.Background())
	hm.refreshInitialState()
	return hm
}

func (m *HubManager) SetSubscriptionHealthUpdater(fn SubscriptionHealthUpdater) {
	m.mu.Lock()
	m.subLinkFn = fn
	clear(m.syncedSubHealth)
	m.mu.Unlock()
}

func (m *HubManager) SetHostUpdatedHook(fn HostAutoTagUpdatedHook) {
	m.mu.Lock()
	m.hostUpdatedFn = fn
	m.mu.Unlock()
}

// CheckHubHealthForPreFlight inspects active Probe Hub configuration, Vault probe credentials,
// and cached/bounded `/healthz` reachability for Step ⑤ pre-flight lights without blocking UI renders.
func (m *HubManager) CheckHubHealthForPreFlight(ctx context.Context) HubPreFlightHealth {
	if m == nil || m.cfgMgr == nil {
		return HubPreFlightHealth{Backend: "none", Error: "probe hub manager unavailable"}
	}
	cfg := m.cfgMgr.Get().ProbeHub
	backend, endpoint := ResolveActiveHub(cfg)
	if backend == "none" || endpoint == "" {
		return HubPreFlightHealth{
			Configured: false,
			Backend:    "none",
			Error:      ErrProbeHubDisabled.Error(),
		}
	}
	res := HubPreFlightHealth{
		Configured: true,
		Backend:    backend,
		Endpoint:   RedactEndpointForDisplay(endpoint),
	}
	if _, err := m.resolveWriteMasterSecret(ctx, cfg); err == nil {
		res.HasWriteSecret = true
	}
	if _, err := m.resolveReadToken(ctx, cfg); err == nil {
		res.HasReadToken = true
	}
	if _, err := netsec.ValidatePublicURL(endpoint, allowLoopbackProbeHub()); err != nil {
		res.Error = err.Error()
		return res
	}

	// Fast path: if passive WS is currently connected to the SAME endpoint, hub is known healthy!
	m.mu.RLock()
	connState := m.connectionState
	connEP := m.connectedEndpoint
	cacheHit := m.cachedHealthEP == endpoint && time.Since(m.cachedHealthAt) < 15*time.Second
	cacheOK := m.cachedHealthOK
	cacheLat := m.cachedHealthLatMs
	cacheErr := m.cachedHealthErr
	m.mu.RUnlock()

	if connState == "connected" && connEP == endpoint {
		res.Healthy = true
		res.LatencyMs = cacheLat
		return res
	}
	if cacheHit {
		res.Healthy = cacheOK
		res.LatencyMs = cacheLat
		res.Error = cacheErr
		return res
	}

	probeCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	client := m.deployDeps().httpClient()
	start := time.Now()
	err := checkHubHealthz(probeCtx, client, endpoint+"/healthz")
	lat := time.Since(start).Milliseconds()

	errMsg := ""
	if err != nil {
		errMsg = err.Error()
		if m.vault != nil {
			errMsg = m.vault.ScrubText(errMsg)
		}
	}

	m.mu.Lock()
	m.cachedHealthAt = time.Now()
	m.cachedHealthEP = endpoint
	m.cachedHealthOK = err == nil
	m.cachedHealthLatMs = lat
	m.cachedHealthErr = errMsg
	m.mu.Unlock()

	res.Healthy = err == nil
	res.LatencyMs = lat
	res.Error = errMsg
	return res
}

// WaitForFreshHostTelemetry waits within `timeout` for a genuine fresh telemetry frame from hostID
// whose ReportedAt is strictly after `since` (checking live WS frames AND performing bounded
// HTTP /v1/snapshot polls if WS has not pushed yet). Never fakes online status!
func (m *HubManager) WaitForFreshHostTelemetry(ctx context.Context, hostID string, since time.Time, timeout time.Duration) (*HostTelemetryFrame, bool) {
	if m == nil {
		return nil, false
	}
	cleanID := strings.TrimSpace(hostID)
	if cleanID == "" {
		return nil, false
	}
	// Invalidate auto-tag memo so the first fresh post-deploy heartbeat immediately transitions
	// any externally-set pending_report / needs_probe tag back to online without waiting for TTL.
	m.mu.Lock()
	delete(m.syncedProbeOnline, cleanID)
	m.mu.Unlock()
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	deadline := time.Now().Add(timeout)

	isFresh := func(f *HostTelemetryFrame) bool {
		if f == nil || !f.Online {
			return false
		}
		ts := parseTelemetryReportedAt(f.ReportedAt)
		if ts.IsZero() {
			return false
		}
		return !ts.Before(since.Add(-1 * time.Second))
	}

	checkNow := func(pollHTTP bool) (*HostTelemetryFrame, bool) {
		if f := m.GetHostTelemetry(cleanID); isFresh(f) {
			return f, true
		}
		if !pollHTTP || m.cfgMgr == nil {
			return nil, false
		}
		cfg := m.cfgMgr.Get().ProbeHub
		backend, endpoint := ResolveActiveHub(cfg)
		if backend == "none" || endpoint == "" {
			return nil, false
		}
		tok, err := m.resolveReadToken(ctx, cfg)
		if err != nil || tok == "" {
			return nil, false
		}
		defer func() { tok = "" }()
		snapCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		defer cancel()
		frames, ferr := m.fetchSnapshotHTTP(snapCtx, m.deployDeps().httpClient(), endpoint, tok)
		if ferr != nil || len(frames) == 0 {
			return nil, false
		}
		// Never apply a stale frame for cleanID during post-install heartbeat wait, so stale
		// Hub frames cannot transiently flicker the host auto-tag to 探针在线 before timeout.
		filtered := make([]HostTelemetryFrame, 0, len(frames))
		for _, fr := range frames {
			if strings.TrimSpace(fr.HostID) == cleanID {
				cp := fr
				if !isFresh(&cp) {
					continue
				}
			}
			filtered = append(filtered, fr)
		}
		if len(filtered) > 0 {
			m.applySnapshotFrames(ctx, filtered, "snapshot_init")
		}
		if f := m.GetHostTelemetry(cleanID); isFresh(f) {
			return f, true
		}
		return nil, false
	}

	if f, ok := checkNow(true); ok {
		return f, true
	}

	pollInterval := 250 * time.Millisecond
	if timeout < 2*time.Second {
		pollInterval = 50 * time.Millisecond
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	ticks := 0
	for {
		if time.Now().After(deadline) {
			return nil, false
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-ticker.C:
			ticks++
			// Poll HTTP snapshot every 4 ticks (~1s in prod, ~200ms in fast tests) as WS fallback
			if f, ok := checkNow(ticks%4 == 0); ok {
				return f, true
			}
		}
	}
}

func parseTelemetryReportedAt(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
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

// Start launches the background passive WebSocket receiver and debounced cache flusher cleanly.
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

	m.wg.Add(2)
	go m.runLoop(ctx)
	go m.cacheFlushLoop(ctx)
}

func (m *HubManager) cacheFlushLoop(ctx context.Context) {
	defer m.wg.Done()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.flushDirtyCache(ctx)
		}
	}
}

// Close stops the passive WS receiver, flushes dirty telemetry cache to SQLite, and releases idle HTTP sockets.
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
		m.flushDirtyCache(context.Background())
		m.mu.Lock()
		phc := m.pooledHTTP
		m.pooledHTTP = nil
		m.mu.Unlock()
		if phc != nil {
			phc.CloseIdleConnections()
		}
	})
}

// Reconnect wakes the passive WS receiver to immediately connect/reconnect using current Settings.ProbeHub.
func (m *HubManager) Reconnect() ProbeHubStatus {
	m.mu.Lock()
	m.cachedHealthAt = time.Time{}
	m.cachedHealthEP = ""
	m.connectedEndpoint = ""
	m.cachedHostCountAt = time.Time{}
	m.mu.Unlock()
	m.Start()
	select {
	case m.reconnect <- struct{}{}:
	default:
	}
	return m.GetHubStatus()
}

func (m *HubManager) GetHubStatus() ProbeHubStatus {
	return m.getHubStatus(false)
}

func (m *HubManager) getHubStatus(allowCachedHostCount bool) ProbeHubStatus {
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
	cachedCount := m.cachedHostCount
	cachedAt := m.cachedHostCountAt
	m.mu.RUnlock()

	totalHosts := frameCount
	if m.store != nil {
		hostCount := cachedCount
		needQuery := !allowCachedHostCount || cachedAt.IsZero() || time.Since(cachedAt) >= 10*time.Second
		if needQuery {
			if n, err := m.store.CountHosts(context.Background()); err == nil {
				hostCount = n
				m.mu.Lock()
				m.cachedHostCount = n
				m.cachedHostCountAt = time.Now()
				m.mu.Unlock()
			}
		}
		if hostCount > totalHosts {
			totalHosts = hostCount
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
		if len(f.Sparkline) > 0 {
			f.Sparkline = append([]TelemetrySparkPoint(nil), f.Sparkline...)
		} else {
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
	if ok {
		if len(f.Sparkline) > 0 {
			f.Sparkline = append([]TelemetrySparkPoint(nil), f.Sparkline...)
		} else {
			f.Sparkline = []TelemetrySparkPoint{}
		}
	}
	m.mu.RUnlock()
	if !ok {
		return nil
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
		Frames:    []HostTelemetryFrame{},
		EventType: "status_change",
	})
	return saved.ProbeHub, nil
}

func (m *HubManager) pooledHTTPClient() *http.Client {
	allowLoopback := allowLoopbackProbeHub()
	m.mu.RLock()
	if m.httpClient != nil {
		hc := m.httpClient
		m.mu.RUnlock()
		return hc
	}
	if m.pooledHTTP != nil && m.pooledHTTPLoopback == allowLoopback {
		hc := m.pooledHTTP
		m.mu.RUnlock()
		return hc
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.httpClient != nil {
		return m.httpClient
	}
	if m.pooledHTTP != nil && m.pooledHTTPLoopback == allowLoopback {
		return m.pooledHTTP
	}
	if m.pooledHTTP != nil {
		m.pooledHTTP.CloseIdleConnections()
	}
	m.pooledHTTP = netsec.NewPooledSafeHTTPClient(45*time.Second, allowLoopback, nil, nil)
	m.pooledHTTPLoopback = allowLoopback
	return m.pooledHTTP
}

func (m *HubManager) deployDeps() *HubDeployDeps {
	hc := m.pooledHTTPClient()
	m.mu.RLock()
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
		Frames:    []HostTelemetryFrame{},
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
		Frames:    []HostTelemetryFrame{},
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
		Frames:    []HostTelemetryFrame{},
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

	m.mu.Lock()
	m.connectedEndpoint = endpoint
	m.mu.Unlock()
	m.setConnState("connected", "")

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
	if state != "connected" {
		m.connectedEndpoint = ""
	}
	m.lastError = lastErr
	m.mu.Unlock()
	if changed {
		m.emit("probe:telemetry", ProbeTelemetryEvent{
			Status:    m.getHubStatus(true),
			Frames:    []HostTelemetryFrame{},
			EventType: "status_change",
		})
	}
}

func mergeSparklineRing(prev, incoming []TelemetrySparkPoint) []TelemetrySparkPoint {
	if len(incoming) == 0 {
		if prev == nil {
			return []TelemetrySparkPoint{}
		}
		return prev
	}
	// Full snapshot replacement when incoming carries >2 points or no prior ring exists.
	if len(prev) == 0 || len(incoming) > 2 {
		if len(incoming) > MaxSparklinePoints {
			incoming = incoming[len(incoming)-MaxSparklinePoints:]
		}
		return append([]TelemetrySparkPoint(nil), incoming...)
	}
	// Copy-on-write delta merge for 1–2 points, preserving chronological order and deduplicating non-tail timestamps.
	ring := make([]TelemetrySparkPoint, len(prev), len(prev)+len(incoming))
	copy(ring, prev)
	for _, pt := range incoming {
		n := len(ring)
		if n > 0 && pt.TS != "" && ring[n-1].TS == pt.TS {
			ring[n-1] = pt
			continue
		}
		if n == 0 || pt.TS == "" || ring[n-1].TS == "" || pt.TS > ring[n-1].TS {
			ring = append(ring, pt)
			continue
		}
		// Out-of-order or duplicate non-tail timestamp: update matching TS or insert chronologically.
		replaced := false
		insertIdx := n
		for i := n - 1; i >= 0; i-- {
			curTS := ring[i].TS
			if curTS == pt.TS {
				ring[i] = pt
				replaced = true
				break
			}
			if curTS != "" && curTS < pt.TS {
				insertIdx = i + 1
				break
			}
			insertIdx = i
		}
		if !replaced {
			ring = append(ring, TelemetrySparkPoint{})
			copy(ring[insertIdx+1:], ring[insertIdx:])
			ring[insertIdx] = pt
		}
	}
	if len(ring) > MaxSparklinePoints {
		ring = append([]TelemetrySparkPoint(nil), ring[len(ring)-MaxSparklinePoints:]...)
	}
	return ring
}

func (m *HubManager) applySnapshotFrames(ctx context.Context, frames []HostTelemetryFrame, eventType string) {
	now := time.Now().UTC().Format(time.RFC3339)
	validFrames := make([]HostTelemetryFrame, 0, len(frames))
	m.mu.Lock()
	for _, f := range frames {
		if strings.TrimSpace(f.HostID) == "" {
			continue
		}
		if f.Sparkline == nil {
			f.Sparkline = []TelemetrySparkPoint{}
		}
		if len(f.Sparkline) > MaxSparklinePoints {
			f.Sparkline = append([]TelemetrySparkPoint(nil), f.Sparkline[len(f.Sparkline)-MaxSparklinePoints:]...)
		}
		m.frames[f.HostID] = f
		delete(m.dirtyCacheHosts, f.HostID)
		validFrames = append(validFrames, f)
	}
	m.lastPushAt = now
	m.mu.Unlock()

	m.persistFramesBatch(ctx, validFrames)
	for _, f := range validFrames {
		m.syncHostProbeAutoTag(ctx, f.HostID, f.Online)
		m.evaluateSubscriptionLink(ctx, f)
	}

	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    m.getHubStatus(false),
		Frames:    m.GetAllTelemetry(),
		EventType: eventType,
	})
}

func (m *HubManager) applyDeltaFrame(ctx context.Context, frame HostTelemetryFrame, eventType string) {
	if strings.TrimSpace(frame.HostID) == "" {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	m.mu.Lock()
	prev, hasPrev := m.frames[frame.HostID]
	merged := frame
	if eventType == "host_offline" && len(frame.Sparkline) == 0 && hasPrev {
		merged.Sparkline = prev.Sparkline
	} else {
		merged.Sparkline = mergeSparklineRing(prev.Sparkline, frame.Sparkline)
	}
	if merged.Sparkline == nil {
		merged.Sparkline = []TelemetrySparkPoint{}
	}
	m.frames[frame.HostID] = merged
	shouldPersistNow := !hasPrev || prev.Online != merged.Online
	if !shouldPersistNow {
		m.dirtyCacheHosts[frame.HostID] = struct{}{}
	} else {
		delete(m.dirtyCacheHosts, frame.HostID)
	}
	m.lastPushAt = now
	var immediatePersistFrame HostTelemetryFrame
	if shouldPersistNow {
		immediatePersistFrame = merged
		if len(merged.Sparkline) > 0 {
			immediatePersistFrame.Sparkline = append([]TelemetrySparkPoint(nil), merged.Sparkline...)
		}
	}
	emitFrame := merged
	if eventType == "host_offline" {
		emitFrame.Sparkline = []TelemetrySparkPoint{}
	} else if n := len(merged.Sparkline); n > 0 {
		emitFrame.Sparkline = []TelemetrySparkPoint{merged.Sparkline[n-1]}
	} else {
		emitFrame.Sparkline = []TelemetrySparkPoint{}
	}
	m.mu.Unlock()

	if shouldPersistNow {
		m.persistFramesBatch(ctx, []HostTelemetryFrame{immediatePersistFrame})
	}
	m.syncHostProbeAutoTag(ctx, merged.HostID, merged.Online)
	m.evaluateSubscriptionLink(ctx, merged)

	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:      m.getHubStatus(true),
		Frames:      []HostTelemetryFrame{emitFrame},
		DeltaHostID: merged.HostID,
		EventType:   eventType,
	})
}

func (m *HubManager) markLocalHostOffline(ctx context.Context, hostID string) {
	clean := strings.TrimSpace(hostID)
	var emitFrame HostTelemetryFrame
	m.mu.Lock()
	f, ok := m.frames[clean]
	if ok {
		var persistFrame HostTelemetryFrame
		persistNow := false
		if f.Online {
			f.Online = false
			m.frames[clean] = f
			delete(m.dirtyCacheHosts, clean)
			persistNow = true
			persistFrame = f
			if len(f.Sparkline) > 0 {
				persistFrame.Sparkline = append([]TelemetrySparkPoint(nil), f.Sparkline...)
			}
		} else {
			m.dirtyCacheHosts[clean] = struct{}{}
		}
		m.lastPushAt = time.Now().UTC().Format(time.RFC3339)
		emitFrame = f
		emitFrame.Sparkline = []TelemetrySparkPoint{}
		m.mu.Unlock()
		if persistNow {
			m.persistFramesBatch(ctx, []HostTelemetryFrame{persistFrame})
		}
		m.syncHostProbeAutoTag(ctx, clean, false)
		m.evaluateSubscriptionLink(ctx, f)
		m.emit("probe:telemetry", ProbeTelemetryEvent{
			Status:      m.getHubStatus(true),
			Frames:      []HostTelemetryFrame{emitFrame},
			DeltaHostID: clean,
			EventType:   "host_offline",
		})
		return
	}
	m.mu.Unlock()
}

func (m *HubManager) syncHostProbeAutoTag(ctx context.Context, hostID string, online bool) {
	if m == nil || m.store == nil || strings.TrimSpace(hostID) == "" {
		return
	}
	m.mu.RLock()
	if prev, seen := m.syncedProbeOnline[hostID]; seen && prev.online == online && time.Since(prev.at) < probeAutoTagCacheTTL {
		m.mu.RUnlock()
		return
	}
	m.mu.RUnlock()

	cur, err := m.store.GetHostAutoTags(ctx, hostID)
	if err != nil {
		return
	}
	curVal := strings.TrimSpace(cur.Dims[store.AutoTagDimProbe].Value)

	targetState := ""
	if online {
		if curVal != "online" {
			targetState = "online"
		}
	} else {
		// Only transition to "offline" if host was previously online (or untracked with a telemetry frame),
		// never stomping explicit "needs_probe" or "pending_report".
		if curVal == "online" || curVal == "" {
			targetState = "offline"
		}
	}
	if targetState == "" {
		m.mu.Lock()
		m.syncedProbeOnline[hostID] = syncedProbeEntry{online: online, at: time.Now()}
		m.mu.Unlock()
		return
	}
	updated, err := m.store.UpsertHostAutoTags(ctx, hostID, map[string]store.AutoTagEntry{
		store.AutoTagDimProbe: BuildProbeAutoTag(targetState, "probe.hub"),
	}, nil)
	if err != nil {
		return
	}
	m.mu.Lock()
	m.syncedProbeOnline[hostID] = syncedProbeEntry{online: online, at: time.Now()}
	hook := m.hostUpdatedFn
	m.mu.Unlock()
	if hook != nil {
		hook(updated)
	}
}

func buildTelemetryCacheRecord(f HostTelemetryFrame) (store.HostTelemetryCacheRecord, bool) {
	// Store Sparkline strictly once in sparkline_json (never duplicated inside frame_json!).
	frameNoSpark := f
	frameNoSpark.Sparkline = nil
	frameRaw, err := json.Marshal(frameNoSpark)
	if err != nil {
		return store.HostTelemetryCacheRecord{}, false
	}
	spark := f.Sparkline
	if spark == nil {
		spark = []TelemetrySparkPoint{}
	}
	sparkRaw, _ := json.Marshal(spark)
	return store.HostTelemetryCacheRecord{
		HostID:        f.HostID,
		FrameJSON:     string(frameRaw),
		SparklineJSON: string(sparkRaw),
		Online:        f.Online,
		ReportedAt:    f.ReportedAt,
	}, true
}

func (m *HubManager) persistFramesBatch(ctx context.Context, frames []HostTelemetryFrame) {
	if m.store == nil || len(frames) == 0 {
		return
	}
	recs := make([]store.HostTelemetryCacheRecord, 0, len(frames))
	for _, f := range frames {
		if rec, ok := buildTelemetryCacheRecord(f); ok {
			recs = append(recs, rec)
		}
	}
	if len(recs) > 0 {
		_ = m.store.UpsertHostTelemetryCacheBatch(ctx, m.vault, recs)
	}
}

func (m *HubManager) flushDirtyCache(ctx context.Context) {
	if m == nil || m.store == nil {
		return
	}
	m.mu.Lock()
	if len(m.dirtyCacheHosts) == 0 {
		m.mu.Unlock()
		return
	}
	batch := make([]HostTelemetryFrame, 0, len(m.dirtyCacheHosts))
	for hostID := range m.dirtyCacheHosts {
		if f, ok := m.frames[hostID]; ok {
			cp := f
			if len(f.Sparkline) > 0 {
				cp.Sparkline = append([]TelemetrySparkPoint(nil), f.Sparkline...)
			}
			batch = append(batch, cp)
		}
		delete(m.dirtyCacheHosts, hostID)
	}
	m.mu.Unlock()
	m.persistFramesBatch(ctx, batch)
}

// evaluateSubscriptionLink updates self-hosted proxy node health ("dead" on offline, "degraded" on monthly quota >= warnPct,
// "active" when healthy) whenever autoLinkSubscriptions is enabled, skipping DB work when state is unchanged.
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
	targetHealth := "active"
	reason := "probe hub heartbeat healthy"
	if !f.Online {
		targetHealth = "dead"
		reason = "probe hub reported host offline"
	} else {
		warnPct := cfg.MonthlyQuotaWarnPct
		if warnPct <= 0 {
			warnPct = 95
		}
		monthlyBwGB := m.getCachedHostMonthlyBwGB(ctx, f.HostID)
		if monthlyBwGB > 0 {
			usedBytes := float64(f.MonthRxBytes + f.MonthTxBytes)
			quotaBytes := monthlyBwGB * 1024 * 1024 * 1024
			if quotaBytes > 0 && (usedBytes/quotaBytes)*100.0 >= float64(warnPct) {
				targetHealth = "degraded"
				reason = fmt.Sprintf("monthly traffic reached %.1f%% (>= %d%%)", (usedBytes/quotaBytes)*100.0, warnPct)
			}
		}
	}

	m.mu.RLock()
	prevHealth, seen := m.syncedSubHealth[f.HostID]
	m.mu.RUnlock()
	if seen && prevHealth.health == targetHealth && time.Since(prevHealth.at) < subHealthCacheTTL {
		return
	}
	if _, err := fn(ctx, f.HostID, targetHealth, reason); err == nil {
		m.mu.Lock()
		m.syncedSubHealth[f.HostID] = syncedSubEntry{health: targetHealth, at: time.Now()}
		m.mu.Unlock()
	}
}

func (m *HubManager) getCachedHostMonthlyBwGB(ctx context.Context, hostID string) float64 {
	if m.store == nil {
		return 0
	}
	m.mu.RLock()
	entry, ok := m.cachedHostBw[hostID]
	m.mu.RUnlock()
	if ok && time.Since(entry.at) < 30*time.Second {
		return entry.bwGB
	}
	bw, err := m.store.GetHostMonthlyBwGB(ctx, hostID)
	if err != nil {
		return 0
	}
	m.mu.Lock()
	m.cachedHostBw[hostID] = cachedHostBwEntry{bwGB: bw, at: time.Now()}
	m.mu.Unlock()
	return bw
}
