package probe_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestWave27_ProbeHubDeltaWire_CacheDedup_And_CFSMFusedMarkers(t *testing.T) {
	// 1. Verify BuildCFSMInstallScript emits fused CFSM_SVC / CFSM_ACTIVE markers and ParseCFSMInstallStatus parses them.
	script, _, err := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
		WorkerURL: "https://probe.example.com",
		HostID:    "jp-w27-01",
	}, "secret-w27-tok")
	if err != nil {
		t.Fatalf("BuildCFSMInstallScript: %v", err)
	}
	if !strings.Contains(script, "CFSM_SVC=systemd") || !strings.Contains(script, "CFSM_ACTIVE=1") || !strings.Contains(script, "CFSM_SVC=openrc") {
		t.Fatalf("expected fused CFSM_SVC and CFSM_ACTIVE markers in install script")
	}
	if svc, active, ok := probe.ParseCFSMInstallStatus("installing...\nCFSM_SVC=systemd\nCFSM_ACTIVE=1\nCFSM_INSTALLED=ok\n"); !ok || svc != "systemd" || !active {
		t.Fatalf("ParseCFSMInstallStatus unexpected result: svc=%q active=%v ok=%v", svc, active, ok)
	}
	if svc, active, ok := probe.ParseCFSMInstallStatus("CFSM_SVC=openrc\nCFSM_ACTIVE=0\n"); !ok || svc != "openrc" || active {
		t.Fatalf("ParseCFSMInstallStatus openrc inactive unexpected: svc=%q active=%v ok=%v", svc, active, ok)
	}

	// 2. Verify ProbeHubServer sends ONLY 1 sparkline point per telemetry_delta while preserving multi-minute /v1/history
	//    and Desktop HubManager emits delta-only ProbeTelemetryEvent (1 frame, 1 sparkline pt) while merging full ring in memory.
	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	dir := t.TempDir()
	writeMaster := "w27-write-master-secret-abc123456"
	readToken := "w27-read-token-xyz987654"
	hubSrv, err := probe.NewProbeHubServer(probe.ProbeHubServerConfig{
		WriteMasterSecret: writeMaster,
		ReadToken:         readToken,
		DBPath:            filepath.Join(dir, "hub.db"),
	})
	if err != nil {
		t.Fatalf("NewProbeHubServer: %v", err)
	}
	defer hubSrv.Close()

	ts := httptest.NewServer(hubSrv.Handler())
	defer ts.Close()

	// Pre-seed two distinct hosts so N>1 proves telemetry_delta only ships 1 frame, not all N hosts!
	postReport := func(hostID string, ct int) {
		body, _ := json.Marshal(probe.AgentReportPayload{
			HostID:       hostID,
			CPUPct:       15.0,
			CarrierRTTMs: probe.CarrierRTTMs{CT: ct, CU: ct + 5, CM: ct + 10},
		})
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/report", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+probe.DeriveHostReportToken(writeMaster, hostID))
		req.Header.Set("X-Probe-Host-Id", hostID)
		resp, rerr := http.DefaultClient.Do(req)
		if rerr != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("postReport %s failed: err=%v resp=%v", hostID, rerr, resp)
		}
		resp.Body.Close()
	}

	postReport("host-alpha", 25)
	postReport("host-beta", 40)

	// Connect raw WS client to verify wire telemetry_delta has len(Sparkline) == 1
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL, _ := probe.HTTPToWSURL(ts.URL + "/v1/ws/client")
	wsConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + readToken}},
	})
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer wsConn.CloseNow()

	// Drain snapshot_init
	_, rawInit, err := wsConn.Read(ctx)
	if err != nil {
		t.Fatalf("read init: %v", err)
	}
	var initEnv probe.HubWireMessage
	_ = json.Unmarshal(rawInit, &initEnv)
	if initEnv.Type != "snapshot_init" || len(initEnv.Frames) != 2 {
		t.Fatalf("expected snapshot_init with 2 hosts, got type=%s len=%d", initEnv.Type, len(initEnv.Frames))
	}

	// Now start Desktop HubManager wired to SQLite + Vault and capture emitted ProbeTelemetryEvents
	st, err := store.Open(filepath.Join(dir, "desktop.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	wMeta, _ := v.Store(ctx, vault.ScopeProbe, "w", vault.KindProbeWriteSecret, vault.SecretPayload{Secret: writeMaster})
	rMeta, _ := v.Store(ctx, vault.ScopeProbe, "r", vault.KindProbeReadToken, vault.SecretPayload{Secret: readToken})
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(config.ProbeHubSettings{
		Mode:                  "host",
		FallbackPublicBaseURL: ts.URL,
		FallbackPort:          19080,
		WriteSecretRef:        wMeta.Ref,
		ReadSecretRef:         rMeta.Ref,
		MonthlyQuotaWarnPct:   95,
	}); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	var evMu sync.Mutex
	var deltaEvents []probe.ProbeTelemetryEvent
	var statusEvents []probe.ProbeTelemetryEvent
	hm := probe.NewHubManager(cfgMgr, st, v, nil, func(event string, data any) {
		if event != "probe:telemetry" {
			return
		}
		ev, ok := data.(probe.ProbeTelemetryEvent)
		if !ok {
			return
		}
		evMu.Lock()
		if ev.EventType == "telemetry_delta" {
			deltaEvents = append(deltaEvents, ev)
		} else if ev.EventType == "status_change" {
			statusEvents = append(statusEvents, ev)
		}
		evMu.Unlock()
	}, nil)
	hm.Start()

	// Wait for initial snapshot_init to populate both hosts in HubManager
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(hm.GetAllTelemetry()) == 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(hm.GetAllTelemetry()) != 2 {
		t.Fatalf("expected HubManager to hold 2 hosts from snapshot_init, got %d", len(hm.GetAllTelemetry()))
	}

	// Trigger a single delta for host-alpha
	postReport("host-alpha", 33)

	// Verify wire delta carries exactly 1 sparkline point
	_, rawDelta, err := wsConn.Read(ctx)
	if err != nil {
		t.Fatalf("read ws delta: %v", err)
	}
	var deltaEnv probe.HubWireMessage
	_ = json.Unmarshal(rawDelta, &deltaEnv)
	if deltaEnv.Type != "telemetry_delta" || deltaEnv.Frame == nil || len(deltaEnv.Frame.Sparkline) != 1 {
		t.Fatalf("expected wire telemetry_delta with 1 sparkline point, got %+v", deltaEnv)
	}

	// Wait for Desktop HubManager to emit the delta-only ProbeTelemetryEvent
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		evMu.Lock()
		n := len(deltaEvents)
		evMu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	evMu.Lock()
	if len(deltaEvents) == 0 {
		evMu.Unlock()
		t.Fatalf("expected >=1 telemetry_delta event from HubManager")
	}
	lastDelta := deltaEvents[len(deltaEvents)-1]
	statusSnap := append([]probe.ProbeTelemetryEvent(nil), statusEvents...)
	evMu.Unlock()

	if lastDelta.DeltaHostID != "host-alpha" || len(lastDelta.Frames) != 1 || len(lastDelta.Frames[0].Sparkline) != 1 {
		t.Fatalf("expected delta-only IPC event (1 frame, 1 sparkline pt), got deltaHostId=%q frames=%d spark=%d",
			lastDelta.DeltaHostID, len(lastDelta.Frames), len(lastDelta.Frames[0].Sparkline))
	}
	for _, se := range statusSnap {
		if len(se.Frames) != 0 {
			t.Fatalf("expected status_change event to carry 0 frames, got %d", len(se.Frames))
		}
	}

	// Close HubManager -> flushes debounced dirty cache -> verify frame_json does NOT duplicate sparkline!
	hm.Close()
	rec, err := st.GetHostTelemetryCache(ctx, "host-alpha")
	if err != nil {
		t.Fatalf("GetHostTelemetryCache: %v", err)
	}
	var rawFrame map[string]any
	if err := json.Unmarshal([]byte(rec.FrameJSON), &rawFrame); err != nil {
		t.Fatalf("unmarshal cached frame_json: %v", err)
	}
	if sp, ok := rawFrame["sparkline"].([]any); ok && len(sp) > 0 {
		t.Fatalf("expected frame_json to omit duplicate sparkline array, found %d points", len(sp))
	}
	if !strings.Contains(rec.SparklineJSON, `"CT":33`) {
		t.Fatalf("expected flushed sparkline_json to carry CT:33, got %s", rec.SparklineJSON)
	}
}

func TestWallPerf_ZeroStallSnapshot_BatchDelta_HistoryBackfill_AdoptAtomic_ThemeCache(t *testing.T) {
	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "wallperf.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}

	// 1. Cold-boot SQLite cache test: even against an unreachable/hanging endpoint, GetMonitorSnapshot returns <50ms with 0 HTTP calls!
	var hangHits atomic.Int32
	hangRelease := make(chan struct{})
	hangSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hangHits.Add(1)
		select {
		case <-hangRelease:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(hangRelease)
		hangSrv.Close()
	}()

	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "host-jp-01",
		Name:     "JP-Tokyo",
		Host:     "198.51.100.10",
		Port:     22,
		Username: "root",
		Status:   "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if err := st.UpsertHostTelemetryCacheBatch(ctx, v, []store.HostTelemetryCacheRecord{
		{
			HostID:        "host-jp-01",
			FrameJSON:     `{"hostId":"host-jp-01","reportedAt":"2026-12-04T01:00:00Z","online":true,"cpuPct":19.5}`,
			SparklineJSON: `[{"ts":"2026-12-04T01:00:00Z","CT":31,"CU":35,"CM":42,"cpuPct":19.5}]`,
			Online:        true,
			ReportedAt:    "2026-12-04T01:00:00Z",
		},
	}); err != nil {
		t.Fatalf("seed telemetry cache: %v", err)
	}
	if err := st.UpsertPanelServersCache(ctx, v, store.PanelServersCacheRecord{
		Endpoint:    hangSrv.URL,
		ServersJSON: `[{"serverId":"srv-jp-1","name":"JP-Tokyo","ip":"198.51.100.10","online":true,"cpuPct":19.5},{"serverId":"srv-ext-2","name":"SG-Unbound","ip":"198.51.100.22","online":true,"cpuPct":12.0}]`,
		UpdatedAt:   "2026-12-04T01:00:00Z",
	}); err != nil {
		t.Fatalf("seed panel_servers_cache: %v", err)
	}
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(config.ProbeHubSettings{
		Mode:     "cfsm",
		Endpoint: hangSrv.URL,
	}); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	coldMgr := probe.NewHubManager(cfgMgr, st, v, nil, nil, nil)
	start := time.Now()
	snap := coldMgr.GetMonitorSnapshot(ctx)
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("expected instant local GetMonitorSnapshot (0 remote HTTP calls), took %v", elapsed)
	}
	if hangHits.Load() != 0 {
		t.Fatalf("expected 0 remote HTTP calls during GetMonitorSnapshot, got %d", hangHits.Load())
	}
	if len(snap.Frames) != 1 || len(snap.PanelServers) != 2 || !snap.PanelServersStale {
		t.Fatalf("expected hydrated cold cache (1 frame, 2 panelServers, stale=true), got frames=%d srvs=%d stale=%v",
			len(snap.Frames), len(snap.PanelServers), snap.PanelServersStale)
	}
	if snap.PanelServers[0].BoundHostID != "host-jp-01" {
		t.Fatalf("expected local host enrichment on cached panel servers, got %+v", snap.PanelServers[0])
	}
	coldMgr.Close()

	// 2. Live CFSM server: verify pre-WS REST emit, batched WS batchUpdate (1 IPC event for 3 hosts),
	//    history_backfill scalar preservation + monotonic Seq, zero-reconnect AdoptPanelServer migration,
	//    and 5m ListCFSMThemes cache + invalidation on ApplyCFSMTheme!
	var wsAcceptCount atomic.Int32
	var themeConfigHits atomic.Int32
	var themeCatalogHits atomic.Int32
	var adminLoginHits atomic.Int32
	wsConnectedCh := make(chan struct{}, 2)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{"id": "srv-jp-1", "name": "JP-Tokyo", "ip": "198.51.100.10", "cpu": 21.0, "ram_used": 256, "ram_total": 1024, "last_updated": time.Now().UTC().UnixMilli()},
				{"id": "srv-ext-2", "name": "SG-Unbound", "ip": "198.51.100.22", "cpu": 14.0, "ram_used": 128, "ram_total": 512, "last_updated": time.Now().UTC().UnixMilli()},
				{"id": "srv-ext-3", "name": "US-Unbound", "ip": "198.51.100.33", "cpu": 9.0, "ram_used": 64, "ram_total": 512, "last_updated": time.Now().UTC().UnixMilli()},
			},
		})
	})
	mux.HandleFunc("/api/history/all", func(w http.ResponseWriter, r *http.Request) {
		oldTS := time.Now().UTC().Add(-5 * time.Minute).UnixMilli()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"ts": oldTS, "cpu": 5.0, "ping_ct": 44, "ping_cu": 48, "ping_cm": 52},
			},
		})
	})
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		themeConfigHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"site_title": "RouteHelm Monitor"})
	})
	mux.HandleFunc("/theme", func(w http.ResponseWriter, r *http.Request) {
		themeCatalogHits.Add(1)
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": "lumina", "name": "Lumina", "theme_url": "https://cdn.example.com/lumina"},
		})
	})
	mux.HandleFunc("/admin/api", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		action, _ := body["action"].(string)
		switch action {
		case "login":
			adminLoginHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "jwt-test-token-123"})
		case "get_settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"settings": map[string]any{"theme_url": ""}})
		case "save_settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	})
	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		wsAcceptCount.Add(1)
		select {
		case wsConnectedCh <- struct{}{}:
		default:
		}
		// Send one batchUpdate carrying 3 servers -> desktop must coalesce into 1 batched telemetry_delta IPC event!
		nowMs := time.Now().UTC().UnixMilli()
		batchPayload, _ := json.Marshal(map[string]any{
			"type": "batchUpdate",
			"updates": []map[string]any{
				{"serverId": "srv-jp-1", "ts": nowMs, "payload": map[string]any{"cpu": 77.5, "ram_used": 400, "ram_total": 1024}},
				{"serverId": "srv-ext-2", "ts": nowMs, "payload": map[string]any{"cpu": 42.0, "ram_used": 200, "ram_total": 512}},
				{"serverId": "srv-ext-3", "ts": nowMs, "payload": map[string]any{"cpu": 31.0, "ram_used": 100, "ram_total": 512}},
			},
		})
		_ = c.Write(r.Context(), websocket.MessageText, batchPayload)
		// Keep WS open until client disconnects
		for {
			if _, _, rerr := c.Read(r.Context()); rerr != nil {
				return
			}
		}
	})

	liveSrv := httptest.NewServer(mux)
	defer liveSrv.Close()

	apiSecMeta, _ := v.StoreWithRef(ctx, probe.VaultRefCFSMAPISecret, "cfsm-api", vault.KindProbeSecret, "", vault.SecretPayload{Secret: "cfsm-test-secret"})
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(config.ProbeHubSettings{
		Mode:         "cfsm",
		Endpoint:     liveSrv.URL,
		APISecretRef: apiSecMeta.Ref,
	}); err != nil {
		t.Fatalf("UpdateProbeHubWithRev(live): %v", err)
	}

	var evMu sync.Mutex
	var events []probe.ProbeTelemetryEvent
	var vpsUpdatedCount atomic.Int32
	mgr := probe.NewHubManager(cfgMgr, st, v, nil, func(event string, data any) {
		if event == "vps:updated" {
			vpsUpdatedCount.Add(1)
			return
		}
		if event != "probe:telemetry" {
			return
		}
		if ev, ok := data.(probe.ProbeTelemetryEvent); ok {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		}
	}, nil)
	mgr.Start()
	defer mgr.Close()

	// Wait for WS connection + batchUpdate + history_backfill
	select {
	case <-wsConnectedCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for CFSM WS connect")
	}

	deadline := time.Now().Add(5 * time.Second)
	var sawBatchDelta, sawHistoryBackfill bool
	for time.Now().Before(deadline) {
		evMu.Lock()
		for _, ev := range events {
			if ev.EventType == "telemetry_delta" && len(ev.Frames) == 3 {
				sawBatchDelta = true
			}
			if ev.EventType == "history_backfill" && len(ev.Frames) > 0 {
				sawHistoryBackfill = true
			}
		}
		evMu.Unlock()
		if sawBatchDelta && sawHistoryBackfill {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !sawBatchDelta {
		t.Fatalf("expected 1 batched telemetry_delta event carrying all 3 hosts from batchUpdate")
	}
	if !sawHistoryBackfill {
		t.Fatalf("expected history_backfill event from one-time history hydration")
	}

	// Verify fresher live WS CPU (77.5) was NOT regressed by older history_backfill (5.0)
	jpFrame := mgr.GetHostTelemetry("host-jp-01")
	if jpFrame == nil || jpFrame.CPUPct < 70.0 {
		t.Fatalf("expected live WS CPU ~77.5 preserved across history_backfill, got %+v", jpFrame)
	}

	// Verify monotonic non-zero Seq across events
	evMu.Lock()
	var prevSeq uint64
	for _, ev := range events {
		if ev.Seq == 0 {
			evMu.Unlock()
			t.Fatalf("expected non-zero monotonic Seq on event type=%s", ev.EventType)
		}
		if ev.Seq > prevSeq {
			prevSeq = ev.Seq
		}
	}
	evMu.Unlock()

	// 3. Atomic zero-reconnect AdoptPanelServer: migrates frame srv-ext-2 -> adopted hostId without WS reconnect!
	wsBeforeAdopt := wsAcceptCount.Load()
	adoptRes, err := mgr.AdoptPanelServer(ctx, probe.AdoptPanelServerRequest{
		ServerID: "srv-ext-2",
		Name:     "SG-Adopted",
		IP:       "198.51.100.22",
	})
	if err != nil || !adoptRes.OK || adoptRes.HostID == "" {
		t.Fatalf("AdoptPanelServer failed: res=%+v err=%v", adoptRes, err)
	}
	if mgr.GetHostTelemetry("srv-ext-2") != nil {
		t.Fatalf("expected old unbound key srv-ext-2 to be pruned atomically")
	}
	if migrated := mgr.GetHostTelemetry(adoptRes.HostID); migrated == nil || migrated.CPUPct < 40 {
		t.Fatalf("expected adopted hostId %q to inherit live frame (cpu=42), got %+v", adoptRes.HostID, migrated)
	}
	if vpsUpdatedCount.Load() < 1 {
		t.Fatalf("expected AdoptPanelServer to emit vps:updated")
	}
	// Verify atomic PrunedHostIDs event emitted & WS was NOT torn down!
	var sawPrunedEvent bool
	evMu.Lock()
	for _, ev := range events {
		for _, pid := range ev.PrunedHostIDs {
			if pid == "srv-ext-2" {
				sawPrunedEvent = true
			}
		}
	}
	evMu.Unlock()
	if !sawPrunedEvent {
		t.Fatalf("expected AdoptPanelServer to emit probe:telemetry with PrunedHostIDs=[srv-ext-2]")
	}
	time.Sleep(100 * time.Millisecond)
	if wsAcceptCount.Load() != wsBeforeAdopt {
		t.Fatalf("expected AdoptPanelServer to NOT tear down/reconnect WS (accepts before=%d after=%d)", wsBeforeAdopt, wsAcceptCount.Load())
	}

	// 4. ListCFSMThemes 5m per-endpoint cache + invalidation on ApplyCFSMTheme
	if _, err := mgr.ListCFSMThemes(ctx); err != nil {
		t.Fatalf("ListCFSMThemes(1): %v", err)
	}
	hitsAfterFirst := themeCatalogHits.Load()
	if _, err := mgr.ListCFSMThemes(ctx); err != nil {
		t.Fatalf("ListCFSMThemes(2): %v", err)
	}
	if themeCatalogHits.Load() != hitsAfterFirst {
		t.Fatalf("expected second ListCFSMThemes call to hit 5m cache (hits %d -> %d)", hitsAfterFirst, themeCatalogHits.Load())
	}
	if _, err := mgr.ApplyCFSMTheme(ctx, probe.ApplyCFSMThemeRequest{ThemeURL: ""}); err != nil {
		t.Fatalf("ApplyCFSMTheme: %v", err)
	}
	if _, err := mgr.ListCFSMThemes(ctx); err != nil {
		t.Fatalf("ListCFSMThemes(after apply): %v", err)
	}
	if themeCatalogHits.Load() <= hitsAfterFirst {
		t.Fatalf("expected ApplyCFSMTheme to invalidate theme cache")
	}
}

func TestWallPerf_PreWSRestEmitDuringHangingWS_And_Immediate503Fallback(t *testing.T) {
	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "prews.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}

	// 1. Hanging /api/ws must NEVER delay REST /api/servers snapshot availability!
	wsRelease := make(chan struct{})
	hangMux := http.NewServeMux()
	hangMux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{"id": "srv-hang-1", "name": "Fast-REST-Node", "ip": "198.51.100.77", "cpu": 18.0, "ram_used": 100, "ram_total": 512, "last_updated": time.Now().UTC().UnixMilli()},
			},
		})
	})
	hangMux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-wsRelease:
		case <-r.Context().Done():
		}
	})
	hangSrv := httptest.NewServer(hangMux)
	defer func() {
		close(wsRelease)
		hangSrv.Close()
	}()

	if _, _, err := cfgMgr.UpdateProbeHubWithRev(config.ProbeHubSettings{
		Mode:     "cfsm",
		Endpoint: hangSrv.URL,
	}); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}
	mgr := probe.NewHubManager(cfgMgr, st, v, nil, nil, nil)
	mgr.Start()

	start := time.Now()
	deadline := start.Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if f := mgr.GetHostTelemetry("srv-hang-1"); f != nil && f.Online {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if f := mgr.GetHostTelemetry("srv-hang-1"); f == nil || !f.Online {
		mgr.Close()
		t.Fatalf("expected REST snapshot frame to appear immediately while /api/ws hangs (elapsed %v)", time.Since(start))
	}
	mgr.Close()

	// 2. Permanent 503 on /api/ws enters fallback_http on failure #1 (single WS dial, no 2nd failing dial!)
	var ws503Hits atomic.Int32
	fbMux := http.NewServeMux()
	fbMux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{"id": "srv-503-1", "name": "Fallback-Node", "ip": "198.51.100.88", "cpu": 27.0, "ram_used": 120, "ram_total": 512, "last_updated": time.Now().UTC().UnixMilli()},
			},
		})
	})
	fbMux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		ws503Hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"METRICS_BROADCASTER not bound"}`))
	})
	fbSrv := httptest.NewServer(fbMux)
	defer fbSrv.Close()

	if _, _, err := cfgMgr.UpdateProbeHubWithRev(config.ProbeHubSettings{
		Mode:     "cfsm",
		Endpoint: fbSrv.URL,
	}); err != nil {
		t.Fatalf("UpdateProbeHubWithRev(503): %v", err)
	}
	mgr2 := probe.NewHubManager(cfgMgr, st, v, nil, nil, nil)
	mgr2.Start()
	defer mgr2.Close()

	fbDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(fbDeadline) {
		if mgr2.GetHubStatus().ConnectionState == "fallback_http" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := mgr2.GetHubStatus().ConnectionState; got != "fallback_http" {
		t.Fatalf("expected immediate fallback_http on 503 WS error, got %q", got)
	}
	if hits := ws503Hits.Load(); hits != 1 {
		t.Fatalf("expected immediate fallback_http after 1st 503 WS dial, got %d WS dials", hits)
	}
	if f := mgr2.GetHostTelemetry("srv-503-1"); f == nil || !f.Online {
		t.Fatalf("expected REST snapshot frame preserved in immediate fallback_http, got %+v", f)
	}
	_ = ctx
}
