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
	"sync/atomic"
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

type cachedCFSMHistoryEntry struct {
	rows []map[string]any
	at   time.Time
}

const (
	probeAutoTagCacheTTL = 30 * time.Second
	subHealthCacheTTL    = 60 * time.Second
	cfsmHistoryCacheTTL  = 30 * time.Second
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
	cacheDir      string

	mu                 sync.RWMutex
	pooledHTTP         *http.Client
	pooledHTTPLoopback bool
	frames             map[string]HostTelemetryFrame
	dirtyCacheHosts    map[string]struct{}
	syncedProbeOnline  map[string]syncedProbeEntry
	syncedSubHealth    map[string]syncedSubEntry
	cachedHostBw       map[string]cachedHostBwEntry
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

	telemetrySeq       atomic.Uint64
	panelServers       []CFPanelServerDTO
	panelServersAt     time.Time
	panelServersEP     string
	panelServersSynced bool
	panelRefreshFlight bool
	serverToHost       map[string]string
	cfsmAdminJWT       string
	cfsmAdminJWTExp    time.Time
	cfsmAdminJWTEP     string
	cfsmAuthMode       string
	cfsmAuthModeEP     string
	cachedThemes       *CFSMThemeState
	cachedThemesAt     time.Time
	cachedThemesEP     string
	rawPanelServers    map[string]map[string]any
	rawPanelSysConfig  map[string]any
	rawPanelEP         string
	historyCache       map[string]cachedCFSMHistoryEntry
	telemetrySubs        map[uint64]func(ProbeTelemetryEvent)
	nextTelemetrySub     uint64
	themeSyncGen         atomic.Uint64
	cloudThemeSubs       map[uint64]func(CloudThemeSnapshot)
	nextCloudThemeSub    uint64
	cloudThemePollFlight bool
	lastCloudThemePollAt time.Time
	lastCloudThemePollEP string
	localPushActiveCount int
	activeLocalPushGen   uint64
	lastLocalPushAt      time.Time
	lastLocalPushEP      string
	lastLocalPushURL     string
	closed               bool

	loopCtx    context.Context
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
		serverToHost:      make(map[string]string),
		rawPanelServers:   make(map[string]map[string]any),
		historyCache:      make(map[string]cachedCFSMHistoryEntry),
		telemetrySubs:     make(map[uint64]func(ProbeTelemetryEvent)),
		cloudThemeSubs:    make(map[uint64]func(CloudThemeSnapshot)),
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
	if IsNativeCFSMHub(cfg) {
		if strings.TrimSpace(cfg.APISecretRef) != "" {
			if s, err := resolveTokenOrRef(ctx, m.vault, cfg.APISecretRef); err == nil && s != "" {
				res.HasWriteSecret = true
				res.HasReadToken = true
			}
		}
	} else {
		if _, err := m.resolveWriteMasterSecret(ctx, cfg); err == nil {
			res.HasWriteSecret = true
		}
		if _, err := m.resolveReadToken(ctx, cfg); err == nil {
			res.HasReadToken = true
		}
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

	probeCtx, cancel := context.WithTimeout(ctx, 4000*time.Millisecond)
	defer cancel()
	client := m.deployDeps().httpClient()
	start := time.Now()
	var err error
	if IsNativeCFSMHub(cfg) {
		apiSec, appPass := m.resolveCFSMSecrets(probeCtx, cfg)
		_, _, _, err = fetchCFSMServersLive(probeCtx, client, endpoint, apiSec, appPass)
		apiSec, appPass = "", ""
	} else {
		err = checkHubHealthz(probeCtx, client, endpoint+"/healthz")
	}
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

func (m *HubManager) getCacheDir() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	dir := m.cacheDir
	m.mu.RUnlock()
	return dir
}

func (m *HubManager) SubscribeTelemetry(fn func(ProbeTelemetryEvent)) func() {
	if m == nil || fn == nil {
		return func() {}
	}
	m.mu.Lock()
	if m.telemetrySubs == nil {
		m.telemetrySubs = make(map[uint64]func(ProbeTelemetryEvent))
	}
	m.nextTelemetrySub++
	id := m.nextTelemetrySub
	m.telemetrySubs[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.telemetrySubs, id)
		m.mu.Unlock()
	}
}

func (m *HubManager) GetRawCFSMState() (map[string]map[string]any, map[string]any, map[string]string, string) {
	if m == nil {
		return nil, nil, nil, ""
	}
	_, backend, _, cacheEP := m.activePanelCacheEndpoint()
	m.mu.RLock()
	defer m.mu.RUnlock()
	if backend == "none" || cacheEP == "" || m.rawPanelEP != cacheEP {
		return map[string]map[string]any{}, map[string]any{}, map[string]string{}, ""
	}
	rawServers := make(map[string]map[string]any, len(m.rawPanelServers))
	for k, v := range m.rawPanelServers {
		rawServers[k] = cloneAnyMap(v)
	}
	sysCfg := cloneAnyMap(m.rawPanelSysConfig)
	srvMap := make(map[string]string, len(m.serverToHost))
	for k, v := range m.serverToHost {
		srvMap[k] = v
	}
	return rawServers, sysCfg, srvMap, m.rawPanelEP
}

func (m *HubManager) FetchCFSMHistoryRaw(ctx context.Context, serverID string, hours float64) ([]map[string]any, bool) {
	if m == nil || strings.TrimSpace(serverID) == "" {
		return nil, false
	}
	cfg, backend, rawEndpoint, cacheEP := m.activePanelCacheEndpoint()
	if backend == "none" || rawEndpoint == "" || !IsNativeCFSMHub(cfg) {
		return nil, false
	}
	cleanBase := normalizeCFSMPanelBaseURL(rawEndpoint)
	if cleanBase == "" {
		return nil, false
	}

	upstreamID := strings.TrimSpace(serverID)
	m.mu.RLock()
	matchedUpstream := false
	if m.rawPanelEP == cacheEP {
		if _, ok := m.rawPanelServers[strings.ToLower(upstreamID)]; ok {
			matchedUpstream = true
		} else {
			for sidLower, mappedHost := range m.serverToHost {
				if strings.EqualFold(mappedHost, upstreamID) {
					if raw, ok := m.rawPanelServers[sidLower]; ok {
						if origID := firstCFSMString(raw, "id", "server_id", "serverId"); origID != "" {
							upstreamID = origID
						} else {
							upstreamID = sidLower
						}
						matchedUpstream = true
					}
					break
				}
			}
		}
	}
	cacheKey := fmt.Sprintf("%s|%s|%g", cacheEP, strings.ToLower(upstreamID), hours)
	if entry, ok := m.historyCache[cacheKey]; ok && time.Since(entry.at) < cfsmHistoryCacheTTL {
		cp := make([]map[string]any, len(entry.rows))
		for i, r := range entry.rows {
			cp[i] = cloneAnyMap(r)
		}
		m.mu.RUnlock()
		return cp, true
	}
	m.mu.RUnlock()
	if !matchedUpstream {
		return nil, false
	}

	apiSecret, appPass := m.resolveCFSMSecrets(ctx, cfg)
	defer func() { apiSecret = ""; appPass = "" }()
	_, cachedJWT := m.getCachedCFSMAuth(cacheEP)
	rows, err := fetchCFSMServerHistoryRaw(ctx, m.deployDeps().httpClient(), cleanBase, upstreamID, hours, apiSecret, appPass, cachedJWT)
	if err != nil {
		return nil, false
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	cp := make([]map[string]any, len(rows))
	for i, r := range rows {
		cp[i] = cloneAnyMap(r)
	}
	m.mu.Lock()
	if m.historyCache == nil {
		m.historyCache = make(map[string]cachedCFSMHistoryEntry)
	}
	if len(m.historyCache) > 64 {
		clear(m.historyCache)
	}
	m.historyCache[cacheKey] = cachedCFSMHistoryEntry{rows: cp, at: time.Now()}
	m.mu.Unlock()
	return rows, true
}

func (m *HubManager) emit(event string, data any) {
	if m.emitFn != nil {
		m.emitFn(event, data)
	}
	if event == "probe:telemetry" {
		if ev, ok := data.(ProbeTelemetryEvent); ok {
			m.mu.RLock()
			subs := make([]func(ProbeTelemetryEvent), 0, len(m.telemetrySubs))
			for _, fn := range m.telemetrySubs {
				subs = append(subs, fn)
			}
			m.mu.RUnlock()
			for _, fn := range subs {
				fn(ev)
			}
		}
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

func isBogusCFSMCacheKey(hostID string) bool {
	switch strings.ToLower(strings.TrimSpace(hostID)) {
	case "stats", "regionstats", "sysconfig", "latestreportupdates":
		return true
	default:
		return false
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
	var bogusIDs []string
	m.mu.Lock()
	for _, r := range recs {
		if isBogusCFSMCacheKey(r.HostID) {
			bogusIDs = append(bogusIDs, r.HostID)
			continue
		}
		var frame HostTelemetryFrame
		if err := json.Unmarshal([]byte(r.FrameJSON), &frame); err != nil || strings.TrimSpace(frame.HostID) == "" {
			continue
		}
		if isBogusCFSMCacheKey(frame.HostID) {
			bogusIDs = append(bogusIDs, r.HostID)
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
	m.mu.Unlock()

	for _, id := range bogusIDs {
		_ = m.store.DeleteHostTelemetryCache(ctx, id)
	}

	// Hydrate persisted CF-Server-Monitor panel servers cache for instant cold-boot Monitor Wall first paint (<5ms).
	_, backend, rawEndpoint, cacheEP := m.activePanelCacheEndpoint()
	if backend != "none" && rawEndpoint != "" && cacheEP != "" {
		if rec, cerr := m.store.GetPanelServersCache(ctx, cacheEP); cerr == nil && strings.TrimSpace(rec.ServersJSON) != "" {
			var cached []CFPanelServerDTO
			if jerr := json.Unmarshal([]byte(rec.ServersJSON), &cached); jerr == nil && len(cached) > 0 {
				var updatedAt time.Time
				if t, terr := time.Parse(time.RFC3339, strings.TrimSpace(rec.UpdatedAt)); terr == nil {
					updatedAt = t.UTC()
				}
				m.mu.Lock()
				if len(m.panelServers) == 0 {
					m.panelServers = cached
					m.panelServersAt = updatedAt
					m.panelServersEP = cacheEP
					m.panelServersSynced = false
				}
				m.mu.Unlock()
			}
		}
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
	m.loopCtx = ctx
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
		m.closed = true
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		m.wg.Wait()
		m.flushDirtyCache(context.Background())
		m.mu.Lock()
		phc := m.pooledHTTP
		m.pooledHTTP = nil
		m.loopCtx = nil
		m.clearCFSMAuthStateLocked()
		m.mu.Unlock()
		if phc != nil {
			phc.CloseIdleConnections()
		}
	})
}

func (m *HubManager) clearCFSMAuthStateLocked() {
	m.cfsmAdminJWT = ""
	m.cfsmAdminJWTExp = time.Time{}
	m.cfsmAdminJWTEP = ""
	m.cfsmAuthMode = ""
	m.cfsmAuthModeEP = ""
}

func (m *HubManager) invalidateThemeCacheLocked() {
	m.cachedThemes = nil
	m.cachedThemesAt = time.Time{}
	m.cachedThemesEP = ""
}

const cfsmAdminJWTTTL = 5 * time.Minute

func (m *HubManager) getCachedCFSMAuth(cacheEP string) (authMode, jwtTok string) {
	if m == nil || cacheEP == "" {
		return "", ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cfsmAuthModeEP == cacheEP {
		authMode = m.cfsmAuthMode
	}
	if m.cfsmAdminJWTEP == cacheEP && m.cfsmAdminJWT != "" && time.Now().Before(m.cfsmAdminJWTExp) {
		jwtTok = m.cfsmAdminJWT
	}
	return authMode, jwtTok
}

func (m *HubManager) updateCachedCFSMAuth(cacheEP, authMode, jwtTok string, authInvalidated bool) {
	if m == nil || cacheEP == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if authInvalidated && jwtTok == "" {
		m.clearCFSMAuthStateLocked()
		return
	}
	if authMode != "" {
		m.cfsmAuthMode = authMode
		m.cfsmAuthModeEP = cacheEP
	}
	if jwtTok != "" {
		m.cfsmAdminJWT = jwtTok
		m.cfsmAdminJWTEP = cacheEP
		m.cfsmAdminJWTExp = time.Now().Add(cfsmAdminJWTTTL)
	}
}

func (m *HubManager) persistPanelServersCache(ctx context.Context, cacheEP string, servers []CFPanelServerDTO) {
	if m == nil || m.store == nil || cacheEP == "" {
		return
	}
	raw, err := json.Marshal(servers)
	if err != nil {
		return
	}
	_ = m.store.UpsertPanelServersCache(ctx, m.vault, store.PanelServersCacheRecord{
		Endpoint:    cacheEP,
		ServersJSON: string(raw),
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	})
}

func isPermanentWSUnavailableErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"status code 503",
		"status code 501",
		"status code 404",
		"status code 426",
		"but got 503",
		"but got 501",
		"but got 404",
		"but got 426",
		"http 503",
		"http 501",
		"http 404",
		"http 426",
		"service unavailable",
		"not implemented",
		"metrics_broadcaster",
		"websocket not enabled",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (m *HubManager) hasFreshFramesSince(maxAge time.Duration) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.frames) == 0 || m.lastPushAt == "" {
		return false
	}
	t := parseTelemetryReportedAt(m.lastPushAt)
	return !t.IsZero() && time.Since(t) <= maxAge
}

func (m *HubManager) activePanelCacheEndpoint() (cfg config.ProbeHubSettings, backend string, rawEndpoint string, cacheEP string) {
	cfg = config.DefaultProbeHubSettings()
	if m.cfgMgr != nil {
		cfg = m.cfgMgr.Get().ProbeHub
	}
	backend, rawEndpoint = ResolveActiveHub(cfg)
	if rawEndpoint != "" {
		cacheEP = RedactEndpointForDisplay(normalizeCFSMPanelBaseURL(rawEndpoint))
	}
	return cfg, backend, rawEndpoint, cacheEP
}

func clonePanelServers(in []CFPanelServerDTO) []CFPanelServerDTO {
	if len(in) == 0 {
		return []CFPanelServerDTO{}
	}
	out := make([]CFPanelServerDTO, len(in))
	for i, s := range in {
		cp := s
		if s.CarrierRTTMs != nil {
			rtt := *s.CarrierRTTMs
			cp.CarrierRTTMs = &rtt
		}
		if len(s.Tags) > 0 {
			cp.Tags = append([]string(nil), s.Tags...)
		}
		out[i] = cp
	}
	return out
}

func enrichPanelServersWithLocalStore(ctx context.Context, st *store.Store, servers []CFPanelServerDTO) []CFPanelServerDTO {
	if len(servers) == 0 {
		return []CFPanelServerDTO{}
	}
	out := clonePanelServers(servers)
	if st == nil {
		return out
	}
	hosts, _ := st.ListHosts(ctx)
	nodeCountByHost := map[string]int{}
	if nodes, nerr := st.ListProxyNodes(ctx); nerr == nil {
		for _, n := range nodes {
			if hid := strings.TrimSpace(n.HostID); hid != "" {
				nodeCountByHost[hid]++
			}
		}
	}
	for i := range out {
		out[i].BoundHostID = ""
		out[i].BoundHostName = ""
		out[i].NodeCount = 0
		if matched := matchRouteHelmHostForCFSM(hosts, out[i].ServerID, out[i].Name, out[i].IP); matched != nil {
			out[i].BoundHostID = matched.ID
			out[i].BoundHostName = matched.Name
			if out[i].Provider == "" {
				out[i].Provider = strings.TrimSpace(matched.Provider)
			}
			if out[i].Region == "" {
				out[i].Region = strings.TrimSpace(matched.Region)
			}
			out[i].NodeCount = nodeCountByHost[matched.ID]
			out[i].Tags = mergeCleanPanelTags(out[i].Tags, parseHostTagsJSON(matched.TagsJSON))
		}
	}
	return out
}

// GetMonitorSnapshot returns a complete, strictly local-only Monitor Wall snapshot (<5ms, 0 remote HTTP calls)
// assembled from Go memory + local SQLite host enrichment.
func (m *HubManager) GetMonitorSnapshot(ctx context.Context) MonitorSnapshotDTO {
	if m == nil {
		return MonitorSnapshotDTO{
			Frames:       []HostTelemetryFrame{},
			PanelServers: []CFPanelServerDTO{},
		}
	}
	cfg, backend, rawEndpoint, cacheEP := m.activePanelCacheEndpoint()
	st := m.getHubStatus(true)
	frames := m.GetAllTelemetry()
	seq := m.telemetrySeq.Load()

	m.mu.RLock()
	var cachedSrvs []CFPanelServerDTO
	var updatedAt time.Time
	synced := false
	syncing := m.panelRefreshFlight
	if cacheEP != "" && m.panelServersEP == cacheEP && len(m.panelServers) > 0 {
		cachedSrvs = clonePanelServers(m.panelServers)
		updatedAt = m.panelServersAt
		synced = m.panelServersSynced
	}
	hasCachedTheme := false
	themeName := ""
	themeURL := ""
	siteTitle := ""
	if m.cachedThemes != nil && m.cachedThemesEP == cacheEP {
		hasCachedTheme = true
		themeName = strings.TrimSpace(m.cachedThemes.ActiveThemeName)
		themeURL = strings.TrimSpace(m.cachedThemes.ActiveThemeURL)
		siteTitle = strings.TrimSpace(m.cachedThemes.SiteTitle)
		if themeName == "" && themeURL == "" {
			themeName = "Official Default"
		}
	}
	m.mu.RUnlock()

	if !hasCachedTheme && strings.TrimSpace(cfg.DefaultThemeURL) != "" {
		themeURL = strings.TrimSpace(cfg.DefaultThemeURL)
	}
	if themeName == "" && themeURL != "" {
		themeName = resolveThemeNameByURL(themeURL, curatedBuiltinCFSMThemes())
	}

	enriched := enrichPanelServersWithLocalStore(ctx, m.store, cachedSrvs)
	updatedAtStr := ""
	if !updatedAt.IsZero() {
		updatedAtStr = updatedAt.UTC().Format(time.RFC3339)
	}
	stale := false
	if backend != "none" && rawEndpoint != "" && IsNativeCFSMHub(cfg) {
		if !synced || len(enriched) == 0 || updatedAt.IsZero() || time.Since(updatedAt) > 30*time.Second {
			stale = true
		}
	}

	return MonitorSnapshotDTO{
		Status:                st,
		Frames:                frames,
		PanelServers:          enriched,
		PanelServersUpdatedAt: updatedAtStr,
		PanelServersStale:     stale,
		Syncing:               syncing || st.ConnectionState == "connecting",
		ActiveThemeName:       themeName,
		ActiveThemeURL:        themeURL,
		SiteTitle:             siteTitle,
		Seq:                   seq,
	}
}

// RefreshMonitor triggers a singleflight non-blocking remote sync and returns the current local snapshot immediately (<5ms).
func (m *HubManager) RefreshMonitor(ctx context.Context) MonitorSnapshotDTO {
	if m == nil {
		return MonitorSnapshotDTO{
			Frames:       []HostTelemetryFrame{},
			PanelServers: []CFPanelServerDTO{},
		}
	}
	cfg, backend, rawEndpoint, _ := m.activePanelCacheEndpoint()
	if backend != "none" && rawEndpoint != "" {
		native := IsNativeCFSMHub(cfg)
		m.triggerPanelServersRefreshAsync(native)
		if native {
			m.triggerCloudThemeSyncAsync(true)
		}
		m.mu.RLock()
		connState := m.connectionState
		running := m.running
		m.mu.RUnlock()
		if running && connState == "disconnected" {
			select {
			case m.reconnect <- struct{}{}:
			default:
			}
		}
	}
	return m.GetMonitorSnapshot(ctx)
}

func (m *HubManager) triggerPanelServersRefreshAsync(nativeCFSM bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.panelRefreshFlight {
		m.mu.Unlock()
		return
	}
	parentCtx := m.loopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if parentCtx.Err() != nil {
		m.mu.Unlock()
		return
	}
	m.panelRefreshFlight = true
	m.wg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.wg.Done()
		defer func() {
			m.mu.Lock()
			m.panelRefreshFlight = false
			m.mu.Unlock()
		}()
		reqCtx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
		defer cancel()

		cfg, backend, endpoint, _ := m.activePanelCacheEndpoint()
		if backend == "none" || endpoint == "" {
			return
		}
		if nativeCFSM || IsNativeCFSMHub(cfg) {
			apiSec, appPass := m.resolveCFSMSecrets(reqCtx, cfg)
			defer func() { apiSec = ""; appPass = "" }()
			frames, srvIDMap, _, _, err := m.fetchCFSMSnapshotFrames(reqCtx, m.deployDeps().httpClient(), endpoint, apiSec, appPass)
			if err != nil {
				return
			}
			m.mu.Lock()
			for k, v := range srvIDMap {
				m.serverToHost[k] = v
			}
			m.mu.Unlock()
			prunedIDs := m.pruneStaleFrames(reqCtx, frames)
			if len(frames) > 0 || len(prunedIDs) > 0 {
				m.applySnapshotFramesWithPrune(reqCtx, frames, "snapshot_init", prunedIDs)
			}
			return
		}
		tok, err := m.resolveReadToken(reqCtx, cfg)
		if err != nil || tok == "" {
			return
		}
		defer func() { tok = "" }()
		frames, ferr := m.fetchSnapshotHTTP(reqCtx, m.deployDeps().httpClient(), endpoint, tok)
		if ferr != nil || len(frames) == 0 {
			return
		}
		m.applySnapshotFrames(reqCtx, frames, "snapshot_init")
	}()
}

// Reconnect wakes the passive WS receiver to immediately connect/reconnect using current Settings.ProbeHub.
func (m *HubManager) Reconnect() ProbeHubStatus {
	m.themeSyncGen.Add(1)
	m.mu.Lock()
	m.cachedHealthAt = time.Time{}
	m.cachedHealthEP = ""
	m.connectedEndpoint = ""
	m.rawPanelServers = make(map[string]map[string]any)
	m.rawPanelSysConfig = nil
	m.rawPanelEP = ""
	m.historyCache = make(map[string]cachedCFSMHistoryEntry)
	m.lastCloudThemePollAt = time.Time{}
	m.lastCloudThemePollEP = ""
	m.lastLocalPushAt = time.Time{}
	m.lastLocalPushEP = ""
	m.lastLocalPushURL = ""
	m.clearCFSMAuthStateLocked()
	m.invalidateThemeCacheLocked()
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

func (m *HubManager) getHubStatus(_ bool) ProbeHubStatus {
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

	isNativeCFSM := IsNativeCFSMHub(cfg)
	// TotalHosts tracks monitored hosts with probe telemetry (never inflated by unprobed SSH hosts).
	totalHosts := frameCount
	if backend == "none" || endpoint == "" {
		connState = "disabled"
	}

	redactedEP := RedactEndpointForDisplay(endpoint)
	proto := "legacy"
	if isNativeCFSM {
		proto = "cfsm"
	}

	return ProbeHubStatus{
		ConfiguredMode:   mode,
		ActiveBackend:    backend,
		ActiveEndpoint:   redactedEP,
		PanelURL:         redactedEP,
		HasAPISecret:     strings.TrimSpace(cfg.APISecretRef) != "",
		HasDeployToken:   strings.TrimSpace(cfg.CFTokenSecretRef) != "",
		Protocol:         proto,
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

	if IsNativeCFSMHub(cfg) {
		return m.testCFSMConnection(ctx, backend, endpoint, cfg)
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
	nativeCFSM := IsNativeCFSMHub(cfg)
	var writeMaster string
	var cfsmAPISecret string
	if nativeCFSM {
		cfsmAPISecret, _ = m.resolveCFSMSecrets(ctx, cfg)
		defer func() { cfsmAPISecret = "" }()
		if cfsmAPISecret == "" {
			return DeployProbeToHostsResult{}, fmt.Errorf("%w: CF-Server-Monitor API_SECRET is not configured in Vault", ErrInvalidProbeInput)
		}
	} else {
		var err error
		writeMaster, err = m.resolveWriteMasterSecret(ctx, cfg)
		if err != nil {
			return DeployProbeToHostsResult{}, err
		}
		defer func() { writeMaster = "" }()
	}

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
		reportSecret := cfsmAPISecret
		installHostID := ""
		if !nativeCFSM {
			reportSecret = DeriveHostReportToken(writeMaster, h.ID)
			installHostID = h.ID
		}
		script, _, serr := BuildCFSMInstallScript(CFSMInstallConfig{
			WorkerURL:      endpoint,
			HostLabel:      h.Name,
			HostID:         installHostID,
			MirrorBase:     req.MirrorBase,
			Version:        req.Version,
			TCPPingTargets: req.TCPPingTargets,
		}, reportSecret)
		if serr != nil {
			out.Failed++
			out.Results = append(out.Results, HostProbeDeployItem{
				HostID:   h.ID,
				HostName: h.Name,
				OK:       false,
				Error:    m.vault.ScrubText(serr.Error(), reportSecret),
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
				Error:    m.vault.ScrubText(errMsg, reportSecret),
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

var (
	fallbackHTTPPollNanos atomic.Int64
	fallbackWSRetryNanos  atomic.Int64
	initialWSBackoffNanos atomic.Int64
)

func init() {
	fallbackHTTPPollNanos.Store(int64(5 * time.Second))
	fallbackWSRetryNanos.Store(int64(30 * time.Second))
	initialWSBackoffNanos.Store(int64(1 * time.Second))
}

func getFallbackTimings() (pollInterval, wsRetryInterval, initBackoff time.Duration) {
	pollInterval = time.Duration(fallbackHTTPPollNanos.Load())
	if pollInterval <= 0 {
		pollInterval = 5 * time.Second
	}
	wsRetryInterval = time.Duration(fallbackWSRetryNanos.Load())
	if wsRetryInterval <= 0 {
		wsRetryInterval = 30 * time.Second
	}
	initBackoff = time.Duration(initialWSBackoffNanos.Load())
	if initBackoff <= 0 {
		initBackoff = 1 * time.Second
	}
	return pollInterval, wsRetryInterval, initBackoff
}

func setFallbackTimingsForTest(pollInterval, wsRetryInterval, initBackoff time.Duration) func() {
	prevPoll := fallbackHTTPPollNanos.Swap(int64(pollInterval))
	prevRetry := fallbackWSRetryNanos.Swap(int64(wsRetryInterval))
	prevBackoff := initialWSBackoffNanos.Swap(int64(initBackoff))
	return func() {
		fallbackHTTPPollNanos.Store(prevPoll)
		fallbackWSRetryNanos.Store(prevRetry)
		initialWSBackoffNanos.Store(prevBackoff)
	}
}

func (m *HubManager) runLoop(ctx context.Context) {
	defer m.wg.Done()

	_, _, initBackoff := getFallbackTimings()
	backoff := initBackoff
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
				_, _, backoff = getFallbackTimings()
				consecutiveWSFailures = 0
			case <-time.After(15 * time.Second):
			}
			continue
		}

		nativeCFSM := IsNativeCFSMHub(cfg)
		var wsErr error
		if nativeCFSM {
			apiSec, appPass := m.resolveCFSMSecrets(ctx, cfg)
			m.setConnState("connecting", "")
			wsErr = m.runSingleCFSMWSConnection(ctx, endpoint, apiSec, appPass)
			apiSec, appPass = "", ""
		} else {
			readToken, err := m.resolveReadToken(ctx, cfg)
			if err != nil {
				m.setConnState("disconnected", "read token unavailable in Vault")
				select {
				case <-ctx.Done():
					return
				case <-m.reconnect:
					_, _, backoff = getFallbackTimings()
				case <-time.After(10 * time.Second):
				}
				continue
			}

			m.setConnState("connecting", "")
			wsErr = m.runSingleWSConnection(ctx, endpoint, readToken)
			readToken = ""
		}
		if ctx.Err() != nil {
			return
		}

		if wsErr == nil {
			// Clean reconnect signal
			_, _, backoff = getFallbackTimings()
			consecutiveWSFailures = 0
			continue
		}

		// If the session had previously connected cleanly before dropping, treat this as the first failure.
		m.mu.RLock()
		wasConnected := m.connectionState == "connected"
		m.mu.RUnlock()
		if wasConnected {
			consecutiveWSFailures = 1
			_, _, backoff = getFallbackTimings()
		} else {
			consecutiveWSFailures++
		}
		cleanErr := wsErr.Error()
		if m.vault != nil {
			cleanErr = m.vault.ScrubText(cleanErr)
		}

		m.mu.Lock()
		m.wsReconnectCount++
		m.mu.Unlock()

		// Snappy HTTP snapshot fallback after >=2 consecutive WS failures (e.g. cloud Worker DO not bound -> 503):
		// poll HTTP every 5s pushing live telemetry frames, and retry WS dial every 30s (or on m.reconnect).
		pollHTTPOnce := func(curCfg config.ProbeHubSettings, curEndpoint string, isNative bool) ([]HostTelemetryFrame, error) {
			if isNative {
				apiSec, appPass := m.resolveCFSMSecrets(ctx, curCfg)
				frames, _, _, _, herr := m.fetchCFSMSnapshotFrames(ctx, m.deployDeps().httpClient(), curEndpoint, apiSec, appPass)
				apiSec, appPass = "", ""
				return frames, herr
			}
			tok, terr := m.resolveReadToken(ctx, curCfg)
			if terr != nil {
				return nil, terr
			}
			return m.fetchSnapshotHTTP(ctx, m.deployDeps().httpClient(), curEndpoint, tok)
		}

		// Enter snappy fallback_http immediately on permanent WS unavailability (e.g. 503 DO not bound / 404 / 501)
		// or after >=2 consecutive transient WS failures.
		enterFallbackNow := consecutiveWSFailures >= 2 || (nativeCFSM && isPermanentWSUnavailableErr(wsErr))
		if enterFallbackNow {
			var frames []HostTelemetryFrame
			var herr error
			reusedInitialREST := nativeCFSM && consecutiveWSFailures == 1 && m.hasFreshFramesSince(15*time.Second)
			if !reusedInitialREST {
				frames, herr = pollHTTPOnce(cfg, endpoint, nativeCFSM)
			}
			if herr == nil {
				m.setConnState("fallback_http", cleanErr)
				if nativeCFSM {
					m.triggerCloudThemeSyncAsync(true)
				}
				if !reusedInitialREST {
					var pruned []string
					if nativeCFSM {
						pruned = m.pruneStaleFrames(ctx, frames)
					}
					m.applySnapshotFramesWithPrune(ctx, frames, "snapshot_init", pruned)
				}

				pollInterval, wsRetryInterval, _ := getFallbackTimings()
				pollTicker := time.NewTicker(pollInterval)
				wsRetryTimer := time.NewTimer(wsRetryInterval)
				reconnReset := false
				fallbackLoop := true
				for fallbackLoop {
					select {
					case <-ctx.Done():
						pollTicker.Stop()
						wsRetryTimer.Stop()
						return
					case <-m.reconnect:
						reconnReset = true
						fallbackLoop = false
					case <-wsRetryTimer.C:
						fallbackLoop = false
					case <-pollTicker.C:
						nextCfg := cfg
						if m.cfgMgr != nil {
							nextCfg = m.cfgMgr.Get().ProbeHub
						}
						nextBackend, nextEP := ResolveActiveHub(nextCfg)
						if nextBackend == "none" || nextEP == "" || nextEP != endpoint || IsNativeCFSMHub(nextCfg) != nativeCFSM {
							reconnReset = true
							fallbackLoop = false
							break
						}
						if nextFrames, perr := pollHTTPOnce(nextCfg, nextEP, nativeCFSM); perr == nil {
							var nextPruned []string
							if nativeCFSM {
								nextPruned = m.pruneStaleFrames(ctx, nextFrames)
								m.triggerCloudThemeSyncAsync(false)
							}
							m.applySnapshotFramesWithPrune(ctx, nextFrames, "telemetry_delta", nextPruned)
						} else {
							pErrStr := perr.Error()
							if m.vault != nil {
								pErrStr = m.vault.ScrubText(pErrStr)
							}
							m.setConnState("disconnected", pErrStr)
							fallbackLoop = false
						}
					}
				}
				pollTicker.Stop()
				wsRetryTimer.Stop()
				if reconnReset {
					_, _, backoff = getFallbackTimings()
					consecutiveWSFailures = 0
				}
				continue
			}
			m.setConnState("disconnected", cleanErr)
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
			_, _, backoff = getFallbackTimings()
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
	var seq uint64
	if changed {
		seq = m.telemetrySeq.Add(1)
	}
	m.mu.Unlock()
	if changed {
		m.emit("probe:telemetry", ProbeTelemetryEvent{
			Status:    m.getHubStatus(true),
			Frames:    []HostTelemetryFrame{},
			EventType: "status_change",
			Seq:       seq,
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

// mergeSparklineChronological merges prev and incoming sparkline points chronologically by TS,
// preserving fresher 1-second WSS points and non-nil CPU/Rx/Tx metrics across 45s REST reconciliations.
func mergeSparklineChronological(prev, incoming []TelemetrySparkPoint) []TelemetrySparkPoint {
	if len(prev) == 0 {
		if len(incoming) == 0 {
			return []TelemetrySparkPoint{}
		}
		if len(incoming) > MaxSparklinePoints {
			incoming = incoming[len(incoming)-MaxSparklinePoints:]
		}
		return append([]TelemetrySparkPoint(nil), incoming...)
	}
	if len(incoming) == 0 {
		return append([]TelemetrySparkPoint(nil), prev...)
	}
	byTS := make(map[string]TelemetrySparkPoint, len(prev)+len(incoming))
	var untimed []TelemetrySparkPoint
	for _, pt := range prev {
		if pt.TS == "" {
			untimed = append(untimed, pt)
			continue
		}
		byTS[pt.TS] = pt
	}
	for _, pt := range incoming {
		if pt.TS == "" {
			untimed = append(untimed, pt)
			continue
		}
		if old, exists := byTS[pt.TS]; exists {
			merged := old
			if pt.CT > 0 {
				merged.CT = pt.CT
			}
			if pt.CU > 0 {
				merged.CU = pt.CU
			}
			if pt.CM > 0 {
				merged.CM = pt.CM
			}
			if pt.CPUPct != nil {
				merged.CPUPct = pt.CPUPct
			}
			if pt.RxBps != nil {
				merged.RxBps = pt.RxBps
			}
			if pt.TxBps != nil {
				merged.TxBps = pt.TxBps
			}
			byTS[pt.TS] = merged
		} else {
			byTS[pt.TS] = pt
		}
	}
	keys := make([]string, 0, len(byTS))
	for k := range byTS {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]TelemetrySparkPoint, 0, len(keys)+len(untimed))
	for _, k := range keys {
		out = append(out, byTS[k])
	}
	out = append(out, untimed...)
	if len(out) > MaxSparklinePoints {
		out = append([]TelemetrySparkPoint(nil), out[len(out)-MaxSparklinePoints:]...)
	}
	return out
}

// pruneStaleFrames removes any cached frames (and their SQLite host_telemetry_cache rows)
// that are no longer present in an authoritative CF-Server-Monitor /api/servers snapshot,
// returning the pruned host IDs so callers can propagate atomic deletions to the frontend.
func (m *HubManager) pruneStaleFrames(ctx context.Context, authoritativeFrames []HostTelemetryFrame) []string {
	keep := make(map[string]struct{}, len(authoritativeFrames))
	for _, f := range authoritativeFrames {
		id := strings.TrimSpace(f.HostID)
		if id != "" && !isBogusCFSMCacheKey(id) {
			keep[id] = struct{}{}
		}
	}
	var removed []string
	m.mu.Lock()
	for id := range m.frames {
		if _, ok := keep[id]; !ok {
			delete(m.frames, id)
			delete(m.dirtyCacheHosts, id)
			removed = append(removed, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(removed)
	if m.store != nil {
		for _, id := range removed {
			_ = m.store.DeleteHostTelemetryCache(ctx, id)
		}
	}
	return removed
}

func (m *HubManager) applySnapshotFrames(ctx context.Context, frames []HostTelemetryFrame, eventType string) {
	m.applySnapshotFramesWithPrune(ctx, frames, eventType, nil)
}

func (m *HubManager) applySnapshotFramesWithPrune(ctx context.Context, frames []HostTelemetryFrame, eventType string, prunedHostIDs []string) {
	now := time.Now().UTC().Format(time.RFC3339)
	validFrames := make([]HostTelemetryFrame, 0, len(frames))
	_, _, _, cacheEP := m.activePanelCacheEndpoint()

	m.mu.Lock()
	for _, f := range frames {
		if strings.TrimSpace(f.HostID) == "" || isBogusCFSMCacheKey(f.HostID) {
			continue
		}
		if f.Sparkline == nil {
			f.Sparkline = []TelemetrySparkPoint{}
		}
		// Chronologically merge existing live sparkline points with incoming snapshot history so
		// fresher 1-second WSS points are NEVER wiped during 45s REST reconciliations or 5s polls!
		if prev, hasPrev := m.frames[f.HostID]; hasPrev {
			if len(prev.Sparkline) > 0 {
				f.Sparkline = mergeSparklineChronological(prev.Sparkline, f.Sparkline)
			}
			// Never regress fresher live WSS scalar metrics back to an older D1 REST snapshot
			// during 45s reconciliation while both frames agree the host is online!
			if prev.Online && f.Online && prev.ReportedAt != "" && f.ReportedAt != "" && prev.ReportedAt > f.ReportedAt {
				mergedSpark := f.Sparkline
				agentVer := prev.AgentVersion
				if agentVer == "" {
					agentVer = f.AgentVersion
				}
				f = prev
				f.Sparkline = mergedSpark
				f.AgentVersion = agentVer
			}
		}
		if len(f.Sparkline) > MaxSparklinePoints {
			f.Sparkline = append([]TelemetrySparkPoint(nil), f.Sparkline[len(f.Sparkline)-MaxSparklinePoints:]...)
		}
		m.frames[f.HostID] = f
		delete(m.dirtyCacheHosts, f.HostID)
		validFrames = append(validFrames, f)
	}
	m.lastPushAt = now
	seq := m.telemetrySeq.Add(1)

	var emitFrames []HostTelemetryFrame
	if eventType == "telemetry_delta" {
		// Lightweight delta payload on periodic 45s reconcile / 5s poll: emit 1-point sparklines instead of full 1440-pt rings!
		emitFrames = make([]HostTelemetryFrame, 0, len(validFrames))
		for _, f := range validFrames {
			ef := f
			if n := len(f.Sparkline); n > 0 {
				ef.Sparkline = []TelemetrySparkPoint{f.Sparkline[n-1]}
			} else {
				ef.Sparkline = []TelemetrySparkPoint{}
			}
			emitFrames = append(emitFrames, ef)
		}
	} else {
		emitFrames = make([]HostTelemetryFrame, 0, len(m.frames))
		for _, f := range m.frames {
			cp := f
			if len(f.Sparkline) > 0 {
				cp.Sparkline = append([]TelemetrySparkPoint(nil), f.Sparkline...)
			} else {
				cp.Sparkline = []TelemetrySparkPoint{}
			}
			emitFrames = append(emitFrames, cp)
		}
		sort.Slice(emitFrames, func(i, j int) bool { return emitFrames[i].HostID < emitFrames[j].HostID })
	}

	var cachedSrvs []CFPanelServerDTO
	var panelUpdatedAt string
	if cacheEP != "" && m.panelServersEP == cacheEP && len(m.panelServers) > 0 {
		cachedSrvs = clonePanelServers(m.panelServers)
		if !m.panelServersAt.IsZero() {
			panelUpdatedAt = m.panelServersAt.UTC().Format(time.RFC3339)
		}
	}
	m.mu.Unlock()

	m.persistFramesBatch(ctx, validFrames)
	for _, f := range validFrames {
		m.syncHostProbeAutoTag(ctx, f.HostID, f.Online)
		m.evaluateSubscriptionLink(ctx, f)
	}

	var enrichedSrvs []CFPanelServerDTO
	if len(cachedSrvs) > 0 {
		enrichedSrvs = enrichPanelServersWithLocalStore(ctx, m.store, cachedSrvs)
	}

	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:                m.getHubStatus(false),
		Frames:                emitFrames,
		EventType:             eventType,
		Seq:                   seq,
		PanelServers:          enrichedSrvs,
		PanelServersUpdatedAt: panelUpdatedAt,
		PrunedHostIDs:         prunedHostIDs,
	})
}

func (m *HubManager) applyDeltaFrame(ctx context.Context, frame HostTelemetryFrame, eventType string) {
	m.applyDeltaFramesBatch(ctx, []HostTelemetryFrame{frame}, eventType)
}

// applyDeltaFramesBatch merges 1..N incremental telemetry frames under a single lock acquire
// and emits ONE batched `probe:telemetry` IPC event carrying a monotonic sequence number.
func (m *HubManager) applyDeltaFramesBatch(ctx context.Context, frames []HostTelemetryFrame, eventType string) {
	if len(frames) == 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	emitFrames := make([]HostTelemetryFrame, 0, len(frames))
	persistFrames := make([]HostTelemetryFrame, 0, len(frames))
	sideEffectFrames := make([]HostTelemetryFrame, 0, len(frames))

	m.mu.Lock()
	for _, frame := range frames {
		if strings.TrimSpace(frame.HostID) == "" || isBogusCFSMCacheKey(frame.HostID) {
			continue
		}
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
			cp := merged
			if len(merged.Sparkline) > 0 {
				cp.Sparkline = append([]TelemetrySparkPoint(nil), merged.Sparkline...)
			}
			persistFrames = append(persistFrames, cp)
		}
		emitFrame := merged
		if eventType == "host_offline" {
			emitFrame.Sparkline = []TelemetrySparkPoint{}
		} else if n := len(merged.Sparkline); n > 0 {
			emitFrame.Sparkline = []TelemetrySparkPoint{merged.Sparkline[n-1]}
		} else {
			emitFrame.Sparkline = []TelemetrySparkPoint{}
		}
		emitFrames = append(emitFrames, emitFrame)
		sideEffectFrames = append(sideEffectFrames, merged)
	}
	if len(emitFrames) == 0 {
		m.mu.Unlock()
		return
	}
	m.lastPushAt = now
	seq := m.telemetrySeq.Add(1)
	m.mu.Unlock()

	if len(persistFrames) > 0 {
		m.persistFramesBatch(ctx, persistFrames)
	}
	for _, mf := range sideEffectFrames {
		m.syncHostProbeAutoTag(ctx, mf.HostID, mf.Online)
		m.evaluateSubscriptionLink(ctx, mf)
	}

	deltaHostID := ""
	if len(emitFrames) == 1 {
		deltaHostID = emitFrames[0].HostID
	}
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:      m.getHubStatus(true),
		Frames:      emitFrames,
		DeltaHostID: deltaHostID,
		EventType:   eventType,
		Seq:         seq,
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
		seq := m.telemetrySeq.Add(1)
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
			Seq:         seq,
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
