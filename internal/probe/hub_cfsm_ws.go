package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/config"
	"routehelm/internal/netsec"
	"routehelm/internal/store"
)

var cfsmReconcileIntervalNanos atomic.Int64

func init() {
	cfsmReconcileIntervalNanos.Store(int64(45 * time.Second))
}

func getCFSMReconcileInterval() time.Duration {
	d := time.Duration(cfsmReconcileIntervalNanos.Load())
	if d <= 0 {
		return 45 * time.Second
	}
	return d
}

func setCFSMReconcileIntervalForTest(d time.Duration) func() {
	prev := cfsmReconcileIntervalNanos.Swap(int64(d))
	return func() { cfsmReconcileIntervalNanos.Store(prev) }
}

// SetCacheDir configures the local OS cache directory used for staging upstream CF-Server-Monitor builds.
func (m *HubManager) SetCacheDir(cacheDir string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.cacheDir = strings.TrimSpace(cacheDir)
	m.mu.Unlock()
}

func (m *HubManager) GetCloudflareTokenTemplate(includeCustomDomain bool) CloudflareTokenTemplate {
	return GetCloudflareTokenTemplate(includeCustomDomain)
}

func (m *HubManager) VerifyCloudflareToken(ctx context.Context, apiToken string) (VerifyCloudflareTokenResult, error) {
	return VerifyCloudflareToken(ctx, m.deployDeps(), apiToken)
}

func (m *HubManager) DeployCFServerMonitor(ctx context.Context, req DeployCFServerMonitorRequest) (DeployCFServerMonitorResult, error) {
	m.mu.RLock()
	cacheDir := m.cacheDir
	m.mu.RUnlock()

	res, err := DeployCFServerMonitor(ctx, m.deployDeps(), cacheDir, req)
	if err != nil {
		return DeployCFServerMonitorResult{}, err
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
		Seq:       m.telemetrySeq.Add(1),
	})
	return res, nil
}

func (m *HubManager) ConnectCFServerMonitor(ctx context.Context, req ConnectCFServerMonitorRequest) (ConnectCFServerMonitorResult, error) {
	res, servers, authMode, jwtTok, err := connectCFServerMonitorWithServers(ctx, m.deployDeps(), req)
	if err != nil {
		return ConnectCFServerMonitorResult{}, err
	}
	if m.cfgMgr != nil {
		m.emit("settings:updated", m.cfgMgr.Get())
	}
	st := m.Reconnect()
	m.triggerCloudThemeSyncAsync(true)
	cacheEP := RedactEndpointForDisplay(normalizeCFSMPanelBaseURL(res.PanelURL))
	if cacheEP != "" {
		now := time.Now().UTC()
		m.mu.Lock()
		m.panelServers = clonePanelServers(servers)
		m.panelServersAt = now
		m.panelServersEP = cacheEP
		m.panelServersSynced = true
		m.mu.Unlock()
		m.updateCachedCFSMAuth(cacheEP, authMode, jwtTok, false)
		m.persistPanelServersCache(ctx, cacheEP, servers)
	}
	res.Status = &st
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:                st,
		Frames:                []HostTelemetryFrame{},
		EventType:             "status_change",
		Seq:                   m.telemetrySeq.Add(1),
		PanelServers:          enrichPanelServersWithLocalStore(ctx, m.store, servers),
		PanelServersUpdatedAt: time.Now().UTC().Format(time.RFC3339),
	})
	return res, nil
}

func (m *HubManager) ClearDeployCFToken(ctx context.Context) (ClearDeployCFTokenResult, error) {
	res, err := ClearDeployCFToken(ctx, m.deployDeps())
	if err != nil {
		return ClearDeployCFTokenResult{}, err
	}
	if m.cfgMgr != nil {
		m.emit("settings:updated", m.cfgMgr.Get())
	}
	st := m.GetHubStatus()
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    st,
		Frames:    []HostTelemetryFrame{},
		EventType: "status_change",
		Seq:       m.telemetrySeq.Add(1),
	})
	return res, nil
}

func (m *HubManager) ListPanelServers(ctx context.Context) ([]CFPanelServerDTO, error) {
	if m == nil {
		return []CFPanelServerDTO{}, ErrProbeHubDisabled
	}
	cfg, backend, rawEndpoint, cacheEP := m.activePanelCacheEndpoint()
	if backend == "none" || rawEndpoint == "" {
		return []CFPanelServerDTO{}, ErrProbeHubDisabled
	}

	m.mu.RLock()
	var cached []CFPanelServerDTO
	isFresh := false
	if cacheEP != "" && m.panelServersEP == cacheEP && len(m.panelServers) > 0 {
		cached = clonePanelServers(m.panelServers)
		isFresh = m.panelServersSynced && !m.panelServersAt.IsZero() && time.Since(m.panelServersAt) < 15*time.Second
	}
	m.mu.RUnlock()

	if len(cached) > 0 {
		if !isFresh {
			m.triggerPanelServersRefreshAsync(IsNativeCFSMHub(cfg))
		}
		return enrichPanelServersWithLocalStore(ctx, m.store, cached), nil
	}

	// Cold cache miss: perform live fetch once, seed in-memory + SQLite cache, and return enriched list.
	apiSecret, appPass := m.resolveCFSMSecrets(ctx, cfg)
	defer func() { apiSecret = ""; appPass = "" }()
	authHint, cachedJWT := m.getCachedCFSMAuth(cacheEP)
	liveItems, sysCfg, authMode, jwtTok, authInvalidated, err := fetchCFSMServersLiveFullWithAuthHint(
		ctx, m.deployDeps().httpClient(), rawEndpoint, apiSecret, appPass, authHint, cachedJWT,
	)
	if err != nil {
		if authInvalidated {
			m.updateCachedCFSMAuth(cacheEP, "", "", true)
		}
		return []CFPanelServerDTO{}, fmt.Errorf("list panel servers: %s", scrubCFSMVerifyErr(m.vault, err.Error(), apiSecret))
	}
	m.updateCachedCFSMAuth(cacheEP, authMode, jwtTok, authInvalidated)

	rawDTOs := make([]CFPanelServerDTO, 0, len(liveItems))
	rawMap := make(map[string]map[string]any, len(liveItems))
	for _, it := range liveItems {
		rawDTOs = append(rawDTOs, it.DTO)
		if sid := strings.ToLower(strings.TrimSpace(it.DTO.ServerID)); sid != "" && it.Raw != nil {
			rawMap[sid] = it.Raw
		}
	}
	if cacheEP != "" {
		m.mu.Lock()
		m.panelServers = clonePanelServers(rawDTOs)
		m.panelServersAt = time.Now().UTC()
		m.panelServersEP = cacheEP
		m.panelServersSynced = true
		m.rawPanelServers = rawMap
		if sysCfg != nil {
			m.rawPanelSysConfig = cloneAnyMap(sysCfg)
		}
		m.rawPanelEP = cacheEP
		m.mu.Unlock()
		m.persistPanelServersCache(ctx, cacheEP, rawDTOs)
	}
	return enrichPanelServersWithLocalStore(ctx, m.store, rawDTOs), nil
}

func (m *HubManager) resolveCFSMSecrets(ctx context.Context, cfg config.ProbeHubSettings) (apiSecret, appPassword string) {
	if m == nil || m.vault == nil {
		return "", ""
	}
	if s, err := resolveTokenOrRef(ctx, m.vault, cfg.APISecretRef); err == nil {
		apiSecret = s
	}
	if p, err := resolveTokenOrRef(ctx, m.vault, cfg.AppPasswordRef); err == nil {
		appPassword = p
	}
	return apiSecret, appPassword
}

func (m *HubManager) testCFSMConnection(ctx context.Context, backend, endpoint string, cfg config.ProbeHubSettings) (TestHubConnectionResult, error) {
	apiSecret, appPass := m.resolveCFSMSecrets(ctx, cfg)
	defer func() { apiSecret = ""; appPass = "" }()

	client := m.deployDeps().httpClient()
	start := time.Now()
	servers, authMode, _, err := fetchCFSMServersLive(ctx, client, endpoint, apiSecret, appPass)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		clean := err.Error()
		if m.vault != nil {
			clean = m.vault.ScrubText(clean, apiSecret, appPass)
		}
		return TestHubConnectionResult{
			OK:            false,
			ActiveBackend: backend,
			Endpoint:      RedactEndpointForDisplay(endpoint),
			LatencyMs:     lat,
			Message:       "CF-Server-Monitor connection check failed",
			Error:         clean,
		}, nil
	}
	online := 0
	for _, s := range servers {
		if s.Online {
			online++
		}
	}
	return TestHubConnectionResult{
		OK:            true,
		ActiveBackend: backend,
		Endpoint:      RedactEndpointForDisplay(endpoint),
		LatencyMs:     lat,
		OnlineHosts:   online,
		Message:       fmt.Sprintf("Connected to CF-Server-Monitor (%dms, %d/%d servers online, auth=%s)", lat, online, len(servers), authMode),
	}, nil
}

func (m *HubManager) fetchCFSMSnapshotFrames(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	apiSecret string,
	appPass string,
) ([]HostTelemetryFrame, map[string]string, []string, string, error) {
	cacheEP := RedactEndpointForDisplay(normalizeCFSMPanelBaseURL(endpoint))
	authHint, cachedJWT := m.getCachedCFSMAuth(cacheEP)
	liveItems, sysCfg, authMode, jwtTok, authInvalidated, err := fetchCFSMServersLiveFullWithAuthHint(
		ctx, client, endpoint, apiSecret, appPass, authHint, cachedJWT,
	)
	if err != nil {
		if authInvalidated {
			m.updateCachedCFSMAuth(cacheEP, "", "", true)
		}
		return nil, nil, nil, "", err
	}
	m.updateCachedCFSMAuth(cacheEP, authMode, jwtTok, authInvalidated)

	rawDTOs := make([]CFPanelServerDTO, 0, len(liveItems))
	rawMap := make(map[string]map[string]any, len(liveItems))
	for _, item := range liveItems {
		rawDTOs = append(rawDTOs, item.DTO)
		if sid := strings.ToLower(strings.TrimSpace(item.DTO.ServerID)); sid != "" && item.Raw != nil {
			rawMap[sid] = item.Raw
		}
	}
	if cacheEP != "" {
		m.mu.Lock()
		m.panelServers = clonePanelServers(rawDTOs)
		m.panelServersAt = time.Now().UTC()
		m.panelServersEP = cacheEP
		m.panelServersSynced = true
		m.rawPanelServers = rawMap
		if sysCfg != nil {
			m.rawPanelSysConfig = cloneAnyMap(sysCfg)
		}
		m.rawPanelEP = cacheEP
		m.mu.Unlock()
		m.persistPanelServersCache(ctx, cacheEP, rawDTOs)
	}

	var hosts []store.HostRecord
	if m.store != nil {
		hosts, _ = m.store.ListHosts(ctx)
	}

	srvIDToHostID := make(map[string]string, len(liveItems))
	subIDs := make([]string, 0, len(liveItems))
	frames := make([]HostTelemetryFrame, 0, len(liveItems))
	nowSec := time.Now().UTC().Truncate(time.Second)
	nowISO := nowSec.Format(time.RFC3339)

	for _, item := range liveItems {
		s := item.DTO
		if s.ServerID != "" {
			subIDs = append(subIDs, s.ServerID)
		}
		targetHostID := s.ServerID
		if matched := matchRouteHelmHostForCFSM(hosts, s.ServerID, s.Name, s.IP); matched != nil {
			targetHostID = matched.ID
		}
		if targetHostID == "" {
			targetHostID = s.Name
		}
		if targetHostID == "" {
			continue
		}
		if s.ServerID != "" {
			srvIDToHostID[strings.ToLower(s.ServerID)] = targetHostID
		}
		repAt := s.LastUpdated
		if repAt == "" {
			repAt = nowISO
		}

		var carrier CarrierRTTMs
		if s.CarrierRTTMs != nil {
			carrier = *s.CarrierRTTMs
		}

		spark := make([]TelemetrySparkPoint, 0, len(item.PingHistory)+1)
		if len(item.PingHistory) > 0 {
			spark = append(spark, item.PingHistory...)
		}
		if s.Online {
			cpuVal := s.CPUPct
			rxVal := s.NetInSpeed
			txVal := s.NetOutSpeed
			livePt := TelemetrySparkPoint{
				TS:     nowISO,
				CT:     carrier.CT,
				CU:     carrier.CU,
				CM:     carrier.CM,
				CPUPct: &cpuVal,
				RxBps:  &rxVal,
				TxBps:  &txVal,
			}
			if n := len(spark); n > 0 && spark[n-1].TS == livePt.TS {
				spark[n-1] = livePt
			} else {
				spark = append(spark, livePt)
			}
		}

		frames = append(frames, HostTelemetryFrame{
			HostID:       targetHostID,
			ReportedAt:   repAt,
			Online:       s.Online,
			CPUPct:       s.CPUPct,
			MemUsedMB:    s.MemUsedMB,
			MemTotalMB:   s.MemTotalMB,
			DiskUsedPct:  s.DiskUsedPct,
			NetRxBps:     s.NetInSpeed,
			NetTxBps:     s.NetOutSpeed,
			MonthRxBytes: s.MonthRxBytes,
			MonthTxBytes: s.MonthTxBytes,
			UptimeSec:    s.UptimeSec,
			CarrierRTTMs: carrier,
			LossPct:      s.LossPct,
			AgentVersion: s.AgentVersion,
			Sparkline:    spark,
		})
	}
	return frames, srvIDToHostID, subIDs, jwtTok, nil
}

// runSingleCFSMWSConnection connects natively to upstream CF-Server-Monitor /api/servers + /api/ws?subscribe=all,
// handles batchUpdate streaming deltas, reconciles server additions/offline states periodically, and emits
// exact Wave 27 probe:telemetry events so all desktop UI components stay live.
func (m *HubManager) runSingleCFSMWSConnection(ctx context.Context, endpoint, apiSecret, appPass string) error {
	cleanBase := normalizeCFSMPanelBaseURL(endpoint)
	if _, err := netsec.ValidatePublicURL(cleanBase+"/api/servers", allowLoopbackProbeHub()); err != nil {
		return err
	}

	hc := m.deployDeps().httpClient()
	// 1. Initial REST snapshot via GET /api/servers (handles public / X-App-Password / cached admin JWT)
	frames, srvIDMap, subIDs, jwtTok, err := m.fetchCFSMSnapshotFrames(ctx, hc, cleanBase, apiSecret, appPass)
	if err != nil {
		return err
	}

	// Publish authoritative REST frames + serverId->hostId map IMMEDIATELY before dialing WS so
	// slow/hanging WS upgrades never stall Monitor Wall data!
	m.mu.Lock()
	m.serverToHost = srvIDMap
	m.mu.Unlock()
	prunedInit := m.pruneStaleFrames(ctx, frames)
	if len(frames) > 0 || len(prunedInit) > 0 {
		m.applySnapshotFramesWithPrune(ctx, frames, "snapshot_init", prunedInit)
	}
	// Non-blocking initial cloud theme sync (zero added latency to telemetry or iframe startup).
	m.triggerCloudThemeSyncAsync(true)

	// 2. Dial upstream /api/ws?subscribe=all (tight 6s handshake budget; REST snapshot is already live)
	wsPath := "/api/ws?subscribe=all"
	if jwtTok != "" {
		wsPath += "&token=" + url.QueryEscape(jwtTok)
	}
	wsURL, err := HTTPToWSURL(cleanBase + wsPath)
	if err != nil {
		return err
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 6*time.Second)
	defer dialCancel()
	hdr := http.Header{}
	if jwtTok != "" {
		hdr.Set("Authorization", "Bearer "+jwtTok)
	} else if appPass != "" {
		hdr.Set("X-App-Password", appPass)
	}
	conn, resp, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: hdr,
	})
	if err != nil {
		if resp != nil && resp.StatusCode > 0 {
			return fmt.Errorf("cfsm ws HTTP %d: %w", resp.StatusCode, err)
		}
		return err
	}
	conn.SetReadLimit(4 << 20)
	defer conn.CloseNow()

	m.mu.Lock()
	m.connectedEndpoint = cleanBase
	m.mu.Unlock()
	m.setConnState("connected", "")

	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()

	var writeMu sync.Mutex
	sendSubscribe := func(ids []string) {
		msg := map[string]any{"type": "subscribe", "scope": "all"}
		if len(ids) > 0 {
			if len(ids) > 500 {
				ids = ids[:500]
			}
			msg["ids"] = ids
		}
		if raw, merr := json.Marshal(msg); merr == nil {
			writeMu.Lock()
			_ = conn.Write(connCtx, websocket.MessageText, raw)
			writeMu.Unlock()
		}
	}
	sendSubscribe(subIDs)

	// One-time best-effort historical CPU/Net/RTT hydration from GET /api/history/all?id=<sid>&hours=0.5
	// (up to first 16 online servers, max 4 concurrent workers; NEVER re-called on 45s reconcile).
	histDone := make(chan struct{})
	go func() {
		defer close(histDone)
		m.hydrateCFSMHistoryOnce(connCtx, hc, cleanBase, frames, subIDs, srvIDMap, apiSecret, appPass, jwtTok)
	}()

	// Interrupt active WS read immediately when Reconnect() is triggered + periodic 45s REST reconciliation
	reconnTriggered := false
	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		reconcileTicker := time.NewTicker(getCFSMReconcileInterval())
		pingTicker := time.NewTicker(25 * time.Second)
		defer reconcileTicker.Stop()
		defer pingTicker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-m.reconnect:
				reconnTriggered = true
				connCancel()
				_ = conn.Close(websocket.StatusNormalClosure, "reconnect")
				return
			case <-pingTicker.C:
				writeMu.Lock()
				_ = conn.Write(connCtx, websocket.MessageText, []byte(`{"type":"ping"}`))
				writeMu.Unlock()
			case <-reconcileTicker.C:
				newFrames, newMap, newIDs, _, rerr := m.fetchCFSMSnapshotFrames(connCtx, hc, cleanBase, apiSecret, appPass)
				if rerr == nil {
					m.mu.Lock()
					m.serverToHost = newMap
					m.mu.Unlock()
					pruned := m.pruneStaleFrames(connCtx, newFrames)
					if len(newFrames) > 0 || len(pruned) > 0 {
						// Emit telemetry_delta (not snapshot_init) so 45s REST reconciliation never resets live WSS sparklines!
						m.applySnapshotFramesWithPrune(connCtx, newFrames, "telemetry_delta", pruned)
					}
					if len(newIDs) > 0 {
						sendSubscribe(newIDs)
					}
					m.triggerCloudThemeSyncAsync(false)
				}
			}
		}
	}()

	for {
		_, data, rerr := conn.Read(connCtx)
		if rerr != nil {
			connCancel()
			<-bgDone
			<-histDone
			if reconnTriggered {
				return nil
			}
			return rerr
		}

		var parsed map[string]any
		if jerr := json.Unmarshal(data, &parsed); jerr != nil {
			continue
		}
		msgType := strings.ToLower(firstCFSMString(parsed, "type"))
		switch msgType {
		case "hello", "subscribed", "pong":
			continue
		case "ping":
			writeMu.Lock()
			_ = conn.Write(connCtx, websocket.MessageText, []byte(`{"type":"pong"}`))
			writeMu.Unlock()
			continue
		case "batchupdate":
			updates, _ := parsed["updates"].([]any)
			batchFrames := make([]HostTelemetryFrame, 0, len(updates))
			for _, rawUpd := range updates {
				u, ok := rawUpd.(map[string]any)
				if !ok {
					continue
				}
				sid := firstCFSMString(u, "serverId", "server_id", "id")
				if sid == "" {
					continue
				}
				m.mu.RLock()
				hostID := m.serverToHost[strings.ToLower(sid)]
				m.mu.RUnlock()
				if hostID == "" {
					hostID = sid
				}
				if frame, ok := m.mergeCFSMBatchUpdateIntoFrame(hostID, u); ok {
					batchFrames = append(batchFrames, frame)
				}
			}
			if len(batchFrames) > 0 {
				m.applyDeltaFramesBatch(ctx, batchFrames, "telemetry_delta")
			}
		case "reportupdate", "update":
			u := parsed
			if nested, ok := parsed["update"].(map[string]any); ok {
				u = nested
			}
			sid := firstCFSMString(u, "serverId", "server_id", "id")
			if sid == "" {
				if p, ok := u["payload"].(map[string]any); ok {
					sid = firstCFSMString(p, "serverId", "server_id", "id")
				} else if d, ok := u["data"].(map[string]any); ok {
					sid = firstCFSMString(d, "serverId", "server_id", "id")
				}
			}
			if sid != "" {
				m.mu.RLock()
				hostID := m.serverToHost[strings.ToLower(sid)]
				m.mu.RUnlock()
				if hostID == "" {
					hostID = sid
				}
				if frame, ok := m.mergeCFSMBatchUpdateIntoFrame(hostID, u); ok {
					m.applyDeltaFrame(ctx, frame, "telemetry_delta")
				}
			}
		}
	}
}

func extractCFSMMetricSubMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	// Upstream CF-Server-Monitor toBroadcastSamples uses `payload`, while DO / older variants use `data` or `metrics`.
	for _, key := range []string{"payload", "data", "metrics"} {
		if sub, ok := m[key].(map[string]any); ok && len(sub) > 0 {
			return sub
		}
	}
	// Fallback: flat metric fields directly on the object itself
	for _, probeKey := range []string{"cpu", "cpuPct", "cpu_usage", "ram_used", "mem_used", "net_in_speed", "net_out_speed", "ping_ct", "disk_used"} {
		if _, exists := m[probeKey]; exists {
			return m
		}
	}
	return nil
}

func (m *HubManager) mergeCFSMBatchUpdateIntoFrame(hostID string, upd map[string]any) (HostTelemetryFrame, bool) {
	var mergedData map[string]any
	var bestTS time.Time

	mergeInto := func(d map[string]any) {
		if len(d) == 0 {
			return
		}
		if mergedData == nil {
			mergedData = make(map[string]any, len(d))
		}
		for k, v := range d {
			mergedData[k] = v
		}
		if dt := parseFlexibleCFSMTime(firstNonNil(d["last_updated"], d["timestamp"], d["ts"])); !dt.IsZero() && (bestTS.IsZero() || dt.After(bestTS)) {
			bestTS = dt
		}
	}

	if ut := parseFlexibleCFSMTime(firstNonNil(upd["ts"], upd["timestamp"], upd["reportTs"])); !ut.IsZero() {
		bestTS = ut
	}

	if samples, ok := upd["samples"].([]any); ok && len(samples) > 0 {
		for _, sr := range samples {
			sm, ok := sr.(map[string]any)
			if !ok {
				continue
			}
			if st := parseFlexibleCFSMTime(firstNonNil(sm["ts"], sm["timestamp"])); !st.IsZero() && (bestTS.IsZero() || st.After(bestTS)) {
				bestTS = st
			}
			if d := extractCFSMMetricSubMap(sm); d != nil {
				mergeInto(d)
			}
		}
	} else if d := extractCFSMMetricSubMap(upd); d != nil {
		mergeInto(d)
	}

	if mergedData == nil {
		return HostTelemetryFrame{}, false
	}

	if sid := strings.ToLower(strings.TrimSpace(firstCFSMString(upd, "serverId", "server_id", "id"))); sid != "" {
		m.mu.Lock()
		if raw, ok := m.rawPanelServers[sid]; ok && raw != nil {
			for k, v := range mergedData {
				raw[k] = cloneAnyValue(v)
			}
			nowMs := time.Now().UTC().UnixMilli()
			if !bestTS.IsZero() {
				nowMs = bestTS.UTC().UnixMilli()
			}
			raw["last_updated"] = nowMs
			raw["timestamp"] = nowMs
		}
		m.mu.Unlock()
	}

	m.mu.RLock()
	prev := m.frames[hostID]
	m.mu.RUnlock()

	f := prev
	f.HostID = hostID
	f.Online = true
	nowUTC := time.Now().UTC()
	if !bestTS.IsZero() {
		f.ReportedAt = bestTS.UTC().Format(time.RFC3339)
	} else {
		f.ReportedAt = nowUTC.Format(time.RFC3339)
	}

	if v, ok := cfsmFloat(firstNonNil(mergedData["cpu"], mergedData["cpuPct"], mergedData["cpu_usage"])); ok {
		f.CPUPct = math.Round(v*10) / 10
	}
	if v, ok := cfsmFloat(firstNonNil(mergedData["ram_used"], mergedData["mem_used"], mergedData["ramUsed"])); ok {
		f.MemUsedMB = int64(math.Round(v))
	}
	if v, ok := cfsmFloat(firstNonNil(mergedData["ram_total"], mergedData["mem_total"], mergedData["ramTotal"])); ok && v > 0 {
		f.MemTotalMB = int64(math.Round(v))
	}
	if v, ok := cfsmFloat(firstNonNil(mergedData["swap_used"], mergedData["swapUsed"])); ok {
		f.SwapUsedMB = int64(math.Round(v))
	}
	if du, okU := cfsmFloat(firstNonNil(mergedData["disk_used"], mergedData["diskUsed"])); okU {
		if dt, okT := cfsmFloat(firstNonNil(mergedData["disk_total"], mergedData["diskTotal"])); okT && dt > 0 {
			f.DiskUsedPct = math.Round((du*100.0/dt)*10) / 10
		}
	}
	if v, ok := cfsmFloat(firstNonNil(mergedData["net_in_speed"], mergedData["netInSpeed"], mergedData["netRxBps"])); ok {
		f.NetRxBps = int64(math.Round(v))
	}
	if v, ok := cfsmFloat(firstNonNil(mergedData["net_out_speed"], mergedData["netOutSpeed"], mergedData["netTxBps"])); ok {
		f.NetTxBps = int64(math.Round(v))
	}
	if v, ok := cfsmFloat(firstNonNil(mergedData["net_rx_monthly"], mergedData["monthRxBytes"])); ok {
		f.MonthRxBytes = int64(math.Round(v))
	}
	if v, ok := cfsmFloat(firstNonNil(mergedData["net_tx_monthly"], mergedData["monthTxBytes"])); ok {
		f.MonthTxBytes = int64(math.Round(v))
	}
	if v, ok := cfsmFloat(mergedData["ping_ct"]); ok && v > 0 {
		f.CarrierRTTMs.CT = int(math.Round(v))
	}
	if v, ok := cfsmFloat(mergedData["ping_cu"]); ok && v > 0 {
		f.CarrierRTTMs.CU = int(math.Round(v))
	}
	if v, ok := cfsmFloat(mergedData["ping_cm"]); ok && v > 0 {
		f.CarrierRTTMs.CM = int(math.Round(v))
	}
	lossSum := 0.0
	lossCount := 0
	for _, lk := range []string{"loss_ct", "loss_cu", "loss_cm"} {
		if lv, ok := cfsmFloat(mergedData[lk]); ok && lv >= 0 {
			lossSum += lv
			lossCount++
		}
	}
	if lossCount > 0 {
		f.LossPct = math.Round((lossSum/float64(lossCount))*10) / 10
	}
	if av := firstCFSMString(mergedData, "agent_version", "agentVersion"); av != "" {
		f.AgentVersion = av
	}
	if upF, ok := cfsmFloat(mergedData["uptime"]); ok && upF > 0 {
		f.UptimeSec = int64(math.Round(upF))
	} else if bt, ok := cfsmFloat(mergedData["boot_time"]); ok && bt > 1e9 {
		bootSec := int64(bt)
		if bt > 1e12 {
			bootSec = int64(bt / 1000)
		}
		if up := time.Now().Unix() - bootSec; up > 0 {
			f.UptimeSec = up
		}
	}

	sparkTime := bestTS
	if sparkTime.IsZero() {
		sparkTime = nowUTC
	}
	cpuVal := f.CPUPct
	rxVal := f.NetRxBps
	txVal := f.NetTxBps
	f.Sparkline = []TelemetrySparkPoint{
		{
			TS:     sparkTime.UTC().Truncate(time.Second).Format(time.RFC3339),
			CT:     f.CarrierRTTMs.CT,
			CU:     f.CarrierRTTMs.CU,
			CM:     f.CarrierRTTMs.CM,
			CPUPct: &cpuVal,
			RxBps:  &rxVal,
			TxBps:  &txVal,
		},
	}
	return f, true
}

type cfsmHistoryTarget struct {
	serverID string
	hostID   string
}

func (m *HubManager) hydrateCFSMHistoryOnce(
	ctx context.Context,
	hc *http.Client,
	cleanBase string,
	initialFrames []HostTelemetryFrame,
	subIDs []string,
	srvIDToHostID map[string]string,
	apiSecret string,
	appPass string,
	jwtTok string,
) {
	if ctx.Err() != nil || len(initialFrames) == 0 || len(subIDs) == 0 {
		return
	}
	onlineHosts := make(map[string]bool, len(initialFrames))
	for _, f := range initialFrames {
		if f.Online && strings.TrimSpace(f.HostID) != "" {
			onlineHosts[f.HostID] = true
		}
	}
	targets := make([]cfsmHistoryTarget, 0, 16)
	seenHosts := make(map[string]struct{}, 16)
	for _, origSID := range subIDs {
		hid := srvIDToHostID[strings.ToLower(origSID)]
		if hid == "" || !onlineHosts[hid] || isBogusCFSMCacheKey(hid) {
			continue
		}
		if _, dup := seenHosts[hid]; dup {
			continue
		}
		seenHosts[hid] = struct{}{}
		targets = append(targets, cfsmHistoryTarget{serverID: origSID, hostID: hid})
		if len(targets) >= 16 {
			break
		}
	}
	if len(targets) == 0 {
		return
	}

	const maxWorkers = 4
	jobs := make(chan cfsmHistoryTarget, len(targets))
	for _, t := range targets {
		jobs <- t
	}
	close(jobs)

	var resMu sync.Mutex
	histByHost := make(map[string][]TelemetrySparkPoint, len(targets))
	workers := maxWorkers
	if len(targets) < workers {
		workers = len(targets)
	}
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for t := range jobs {
				if ctx.Err() != nil {
					return
				}
				pts, err := fetchCFSMServerHistory(ctx, hc, cleanBase, t.serverID, apiSecret, appPass, jwtTok)
				if err != nil || len(pts) == 0 {
					continue
				}
				resMu.Lock()
				histByHost[t.hostID] = pts
				resMu.Unlock()
			}
		}()
	}
	wg.Wait()

	if ctx.Err() != nil || len(histByHost) == 0 {
		return
	}
	m.mergeHistorySparklines(ctx, histByHost)
}

// mergeHistorySparklines merges historical /api/history/all points chronologically into the current
// live frames WITHOUT overwriting fresher scalar metrics or fresher 1s WSS points!
func (m *HubManager) mergeHistorySparklines(ctx context.Context, histByHost map[string][]TelemetrySparkPoint) {
	if len(histByHost) == 0 {
		return
	}
	var updated []HostTelemetryFrame
	var seq uint64
	m.mu.Lock()
	for hid, pts := range histByHost {
		cur, exists := m.frames[hid]
		if !exists || len(pts) == 0 {
			continue
		}
		cur.Sparkline = mergeSparklineChronological(pts, cur.Sparkline)
		m.frames[hid] = cur
		delete(m.dirtyCacheHosts, hid)
		cp := cur
		if len(cur.Sparkline) > 0 {
			cp.Sparkline = append([]TelemetrySparkPoint(nil), cur.Sparkline...)
		}
		updated = append(updated, cp)
	}
	if len(updated) > 0 {
		seq = m.telemetrySeq.Add(1)
	}
	m.mu.Unlock()

	if len(updated) == 0 {
		return
	}
	m.persistFramesBatch(ctx, updated)
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    m.getHubStatus(true),
		Frames:    updated,
		EventType: "history_backfill",
		Seq:       seq,
	})
}
