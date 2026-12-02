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
