package probe

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestWave30CFSMTokenTemplateAndWranglerPatch(t *testing.T) {
	// 1. Workers.dev-only template (4 permissions, no zoneId)
	baseTpl := GetCloudflareTokenTemplate(false)
	if baseTpl.IncludeCustomDomain {
		t.Fatalf("expected IncludeCustomDomain=false")
	}
	if len(baseTpl.Permissions) != 4 {
		t.Fatalf("expected 4 base permissions, got %d", len(baseTpl.Permissions))
	}
	parsedBase, err := url.Parse(baseTpl.URL)
	if err != nil {
		t.Fatalf("parse base URL: %v", err)
	}
	if parsedBase.Host != "dash.cloudflare.com" || parsedBase.Path != "/profile/api-tokens" {
		t.Fatalf("unexpected template URL: %s", baseTpl.URL)
	}
	if parsedBase.Query().Get("accountId") != "*" || parsedBase.Query().Get("zoneId") != "" {
		t.Fatalf("unexpected query params for base template: %s", parsedBase.RawQuery)
	}

	// 2. Custom-domain template (+zone:read +dns:edit, zoneId=all)
	domTpl := GetCloudflareTokenTemplate(true)
	if !domTpl.IncludeCustomDomain || len(domTpl.Permissions) != 6 {
		t.Fatalf("expected 6 custom-domain permissions, got include=%v len=%d", domTpl.IncludeCustomDomain, len(domTpl.Permissions))
	}
	parsedDom, err := url.Parse(domTpl.URL)
	if err != nil {
		t.Fatalf("parse dom URL: %v", err)
	}
	if parsedDom.Query().Get("zoneId") != "all" {
		t.Fatalf("expected zoneId=all, got %q", parsedDom.Query().Get("zoneId"))
	}
	var rawKeys []map[string]string
	if err := json.Unmarshal([]byte(parsedDom.Query().Get("permissionGroupKeys")), &rawKeys); err != nil {
		t.Fatalf("permissionGroupKeys must be valid JSON: %v", err)
	}
	if len(rawKeys) != 6 {
		t.Fatalf("expected 6 permissionGroupKeys, got %d", len(rawKeys))
	}

	// 3. patchCFSMWranglerToml on realistic upstream wrangler.toml ending in [dev]
	tmpDir := t.TempDir()
	tomlPath := filepath.Join(tmpDir, "wrangler.toml")
	sampleToml := `name = "cf-server-monitor"
main = "src/index.js"
compatibility_date = "2024-09-23"

[[d1_databases]]
binding = "DB"
database_name = "server-monitor-db"

[[durable_objects.bindings]]
name = "METRICS_BROADCASTER"
class_name = "MetricsBroadcaster"

[dev]
port = 8787
`
	if err := os.WriteFile(tomlPath, []byte(sampleToml), 0o600); err != nil {
		t.Fatalf("write sample wrangler.toml: %v", err)
	}
	if err := patchCFSMWranglerToml(tomlPath, "my-monitor", "server-monitor-db", "d1-uuid-1234", "status.example.test", true); err != nil {
		t.Fatalf("patchCFSMWranglerToml(bind=true): %v", err)
	}
	patchedRaw, _ := os.ReadFile(tomlPath)
	patched := string(patchedRaw)
	if !strings.Contains(patched, `name = "my-monitor"`) {
		t.Fatalf("expected patched worker name, got:\n%s", patched)
	}
	if !strings.Contains(patched, `name = "METRICS_BROADCASTER"`) {
		t.Fatalf("CRITICAL: Durable Object binding name = \"METRICS_BROADCASTER\" must NEVER be overwritten! got:\n%s", patched)
	}
	if !strings.Contains(patched, `database_id = "d1-uuid-1234"`) {
		t.Fatalf("expected patched D1 database_id, got:\n%s", patched)
	}
	if !strings.Contains(patched, "[[routes]]\npattern = \"status.example.test\"\ncustom_domain = true") {
		t.Fatalf("expected TOML [[routes]] table-array outside [dev], got:\n%s", patched)
	}

	// Verify empty upstream /api/servers envelope {"servers":[],"stats":{},"sysConfig":{},"regionStats":{}} returns 0 servers (NOT 3!)
	var emptyEnv any
	_ = json.Unmarshal([]byte(`{"servers":[],"latestReportUpdates":[],"stats":{"total":0},"regionStats":{},"sysConfig":{"display_mode":"bar"}}`), &emptyEnv)
	if list := extractCFSMServerList(emptyEnv); len(list) != 0 {
		t.Fatalf("expected 0 servers for empty upstream envelope, got %d: %+v", len(list), list)
	}

	// Idempotent removal when custom domain disabled
	if err := patchCFSMWranglerToml(tomlPath, "my-monitor", "server-monitor-db", "d1-uuid-1234", "", false); err != nil {
		t.Fatalf("patchCFSMWranglerToml(bind=false): %v", err)
	}
	unpatchedRaw, _ := os.ReadFile(tomlPath)
	if strings.Contains(string(unpatchedRaw), "status.example.test") || strings.Contains(string(unpatchedRaw), "[[routes]]") {
		t.Fatalf("expected custom domain route block removed cleanly, got:\n%s", string(unpatchedRaw))
	}
}

func TestWave30CFSMVerifyConnectClearAndNativeHubWS(t *testing.T) {
	SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w30.db"))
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

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Seed a RouteHelm host so ListPanelServers & HubManager bind CFSM server -> host ID
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "jp-node-01",
		Name:     "jp-node-01",
		Host:     "198.51.100.42",
		Port:     22,
		Username: "root",
		Status:   "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	// 1. Mock Cloudflare v4 API returning standard {success,result} envelopes
	const testCFToken = "cf-test-deploy-token-99887766"
	cfMux := http.NewServeMux()
	cfMux.HandleFunc("/user/tokens/verify", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testCFToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":1000,"message":"Invalid token"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"result":{"id":"tok-1","status":"active"}}`))
	})
	cfMux.HandleFunc("/accounts", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"acc-123456","name":"Test Account"}]}`))
	})
	cfMux.HandleFunc("/accounts/acc-123456/workers/subdomain", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":{"subdomain":"test-sub"}}`))
	})
	cfMux.HandleFunc("/zones", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"zone-1","name":"example.test","status":"active"}]}`))
	})
	cfSrv := httptest.NewServer(cfMux)
	defer cfSrv.Close()

	// Store transient deploy token in Vault and verify VerifyCloudflareToken resolves vault://probe/*
	if _, err := v.StoreWithRef(ctx, VaultRefCFDeployToken, "Temp CF Token", vault.KindAPIKey, "", vault.SecretPayload{Secret: testCFToken}); err != nil {
		t.Fatalf("store deploy token: %v", err)
	}
	deps := &HubDeployDeps{
		Config:       cfgMgr,
		Vault:        v,
		Store:        st,
		CFAPIBaseURL: cfSrv.URL,
	}
	vres, err := VerifyCloudflareToken(ctx, deps, VaultRefCFDeployToken)
	if err != nil {
		t.Fatalf("VerifyCloudflareToken err: %v", err)
	}
	if !vres.Valid || vres.Status != "active" || len(vres.Accounts) != 1 || vres.Accounts[0].WorkersSubdomain != "test-sub" || !vres.HasCustomDomainPerm || len(vres.Zones) != 1 {
		t.Fatalf("unexpected VerifyCloudflareToken result: %+v", vres)
	}
	for _, badRef := range []string{"vault://hosts/not-allowed", "vault://host/not-allowed"} {
		badScope, err := VerifyCloudflareToken(ctx, deps, badRef)
		if err != nil || badScope.Valid || !strings.Contains(badScope.Error, "vault://probe/") {
			t.Fatalf("expected scope rejection for %s, got res=%+v err=%v", badRef, badScope, err)
		}
	}
	if _, err := v.StoreWithRef(ctx, "vault://connector/cloudflare", "Built-in CF Token", vault.KindAPIKey, "", vault.SecretPayload{Secret: testCFToken}); err != nil {
		t.Fatalf("store connector cf token: %v", err)
	}
	connRes, err := VerifyCloudflareToken(ctx, deps, "vault://connector/cloudflare")
	if err != nil || !connRes.Valid {
		t.Fatalf("expected vault://connector/cloudflare to verify cleanly, got res=%+v err=%v", connRes, err)
	}

	// 2. Mock native CF-Server-Monitor panel (private -> admin JWT auth + /api/servers + /api/ws batchUpdate)
	const testAPISecret = "abcdef0123456789abcdef0123456789"
	const testJWT = "eyJhbGciOiJIUzI1NiJ9.eyJyb2xlIjoiYWRtaW4ifQ.sig"

	cfsmMux := http.NewServeMux()
	cfsmMux.HandleFunc("/admin/api", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["action"] == "login" && body["username"] == "admin" && body["password"] == testAPISecret {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "token": testJWT})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
	cfsmMux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testJWT {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{
					"id":            "jp-node-01",
					"name":          "jp-node-01",
					"ip":            "198.51.100.42",
					"os":            "debian 13",
					"arch":          "x86_64",
					"agent_version": "v1.1.4",
					"last_updated":  time.Now().UnixMilli(),
					"cpu":           12.5,
					"ram_used":      128,
					"ram_total":     256,
					"disk_used":     342,
					"disk_total":    1000,
					"net_in_speed":  102400,
					"net_out_speed": 204800,
				},
			},
			"latestReportUpdates": []any{},
			"stats":               map[string]any{"total": 1, "online": 1, "offline": 0},
			"regionStats":         map[string]any{"JP": 1},
			"sysConfig":           map[string]any{"display_mode": "bar"},
		})
	})
	cfsmMux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != testJWT && r.Header.Get("Authorization") != "Bearer "+testJWT {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		// Read subscribe message
		_, _, err = c.Read(r.Context())
		if err != nil {
			return
		}
		// Push real upstream CF-Server-Monitor batchUpdate delta
		delta, _ := json.Marshal(map[string]any{
			"type": "batchUpdate",
			"ts":   time.Now().UnixMilli(),
			"updates": []map[string]any{
				{
					"serverId": "jp-node-01",
					"samples": []map[string]any{
						{
							"ts": time.Now().UnixMilli(),
							"data": map[string]any{
								"cpu":           27.5,
								"ram_used":      140,
								"ram_total":     256,
								"disk_used":     350,
								"disk_total":    1000,
								"net_in_speed":  512000,
								"net_out_speed": 256000,
							},
						},
					},
				},
			},
		})
		_ = c.Write(r.Context(), websocket.MessageText, delta)
		<-r.Context().Done()
	})
	cfsmSrv := httptest.NewServer(cfsmMux)
	defer cfsmSrv.Close()

	// Seed API secret via Vault ref to verify Agent-compatible ConnectCFServerMonitorRequest.APISecretRef
	if _, err := v.StoreWithRef(ctx, "vault://probe/agent_supplied_secret", "Agent Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: testAPISecret}); err != nil {
		t.Fatalf("store agent secret: %v", err)
	}

	var mu sync.Mutex
	var deltaEvents []ProbeTelemetryEvent
	mgr := NewHubManager(cfgMgr, st, v, nil, func(eventName string, payload any) {
		if eventName != "probe:telemetry" {
			return
		}
		if ev, ok := payload.(ProbeTelemetryEvent); ok && ev.EventType == "telemetry_delta" {
			mu.Lock()
			deltaEvents = append(deltaEvents, ev)
			mu.Unlock()
		}
	}, nil)
	mgr.Start()
	defer mgr.Close()

	cres, err := mgr.ConnectCFServerMonitor(ctx, ConnectCFServerMonitorRequest{
		PanelURL:     cfsmSrv.URL,
		APISecretRef: "vault://probe/agent_supplied_secret",
	})
	if err != nil {
		t.Fatalf("ConnectCFServerMonitor failed: %v", err)
	}
	if !cres.OK || cres.AuthMode != "admin_jwt" || cres.OnlineCount != 1 || cres.ServerCount != 1 || cres.APISecretRef != VaultRefCFSMAPISecret {
		t.Fatalf("unexpected ConnectCFServerMonitor result: %+v", cres)
	}

	// Verify ListPanelServers returns enriched BoundHostID
	servers, err := mgr.ListPanelServers(ctx)
	if err != nil {
		t.Fatalf("ListPanelServers failed: %v", err)
	}
	if len(servers) != 1 || servers[0].BoundHostID != "jp-node-01" || !servers[0].Online || servers[0].MemTotalMB != 256 {
		t.Fatalf("unexpected ListPanelServers result: %+v", servers)
	}

	// Wait for native HubManager WS batchUpdate delta (CPU=27.5)
	deadline := time.Now().Add(5 * time.Second)
	gotDelta := false
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, ev := range deltaEvents {
			for _, f := range ev.Frames {
				if f.HostID == "jp-node-01" && f.CPUPct == 27.5 && f.MemUsedMB == 140 {
					gotDelta = true
				}
			}
		}
		mu.Unlock()
		if gotDelta {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !gotDelta {
		t.Fatalf("expected HubManager to emit Wave 27 telemetry_delta from native CFSM WS batchUpdate (status=%+v)", mgr.GetHubStatus())
	}

	// Simulate a persisted temporary CF deploy token (KeepDeployToken=true) so ClearDeployCFToken cleans both settings + Vault
	curHub := cfgMgr.Get().ProbeHub
	curHub.CFTokenSecretRef = VaultRefCFDeployToken
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(curHub); err != nil {
		t.Fatalf("seed CFTokenSecretRef: %v", err)
	}

	hubSt := mgr.GetHubStatus()
	if hubSt.Protocol != "cfsm" || !hubSt.HasAPISecret || !hubSt.HasDeployToken || hubSt.ConnectionState != "connected" {
		t.Fatalf("unexpected HubStatus before ClearDeployCFToken: %+v", hubSt)
	}

	// Verify ClearDeployCFToken removes temporary deploy token while keeping API_SECRET intact
	clearRes, err := mgr.ClearDeployCFToken(ctx)
	if err != nil || !clearRes.OK || clearRes.ClearedCount < 1 {
		t.Fatalf("ClearDeployCFToken failed: res=%+v err=%v", clearRes, err)
	}
	hubStAfter := mgr.GetHubStatus()
	if hubStAfter.HasDeployToken || !hubStAfter.HasAPISecret {
		t.Fatalf("expected HasDeployToken=false and HasAPISecret=true after clear, got %+v", hubStAfter)
	}
}

func TestWave30CRealtimePayloadPingHistoryAndFallbackHTTP(t *testing.T) {
	SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	// (a) Verify batchUpdate with upstream `samples[].payload`, stringified `boot_time`, loss averaging,
	//     single `reportUpdate`, AND 1-second sparkline resolution (two ticks 2s apart stay distinct!).
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w30c.db"))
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "tokyo-w30c",
		Name:     "tokyo-w30c",
		Host:     "198.51.100.77",
		Port:     22,
		Username: "root",
		Status:   "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	bootStr := strconv.FormatInt(now.Add(-7200*time.Second).UnixMilli(), 10)
	t1Ms := now.Add(-6 * time.Second).UnixMilli()
	t2Ms := now.Add(-4 * time.Second).UnixMilli()
	t3Ms := now.Add(-2 * time.Second).UnixMilli()

	wsMux := http.NewServeMux()
	wsMux.HandleFunc("/__do/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	wsMux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{
					"id":             "srv-w30c-1",
					"name":           "tokyo-w30c",
					"ip":             "198.51.100.77",
					"os":             "Debian 13",
					"arch":           "amd64",
					"agent_version":  "v1.1.4",
					"cpu":            15.0,
					"ram_used":       64,
					"ram_total":      256,
					"disk_used":      512,
					"disk_total":     2048,
					"net_in_speed":   25000,
					"net_out_speed":  12000,
					"net_rx_monthly": int64(500000000),
					"net_tx_monthly": int64(300000000),
					"ping_ct":        31.2,
					"ping_cu":        42.6,
					"ping_cm":        54.8,
					"loss_ct":        1.0,
					"loss_cu":        2.0,
					"loss_cm":        0.0,
					"boot_time":      bootStr,
					"last_updated":   now.UnixMilli(),
					"ping": []map[string]any{
						{"ts": now.Add(-120 * time.Second).UnixMilli(), "ct": 30.0, "cu": 40.0, "cm": 50.0},
						{"ts": now.Add(-60 * time.Second).UnixMilli(), "ct": 32.0, "cu": 41.0, "cm": 52.0},
						{"ts": now.Add(-30 * time.Second).UnixMilli(), "ct": false, "cu": false, "cm": false},
					},
				},
			},
		})
	})
	wsMux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, _, err = c.Read(r.Context())
		if err != nil {
			return
		}
		// Tick 1: Upstream `samples[].payload` format with stringified boot_time & loss avg (1.0 + 3.0) / 2 = 2.0
		msg1, _ := json.Marshal(map[string]any{
			"type": "batchUpdate",
			"ts":   t1Ms,
			"updates": []map[string]any{
				{
					"serverId": "srv-w30c-1",
					"samples": []map[string]any{
						{
							"ts": t1Ms,
							"payload": map[string]any{
								"cpu":            41.5,
								"ram_used":       110,
								"ram_total":      256,
								"net_in_speed":   99000,
								"net_out_speed":  88000,
								"ping_ct":        28.4,
								"ping_cu":        39.2,
								"ping_cm":        48.7,
								"loss_ct":        1.0,
								"loss_cu":        3.0,
								"boot_time":      bootStr,
								"net_rx_monthly": int64(510000000),
							},
						},
					},
				},
			},
		})
		_ = c.Write(r.Context(), websocket.MessageText, msg1)

		// Tick 2: 2 seconds later via `samples[].payload` -> must advance 1-second sparkline!
		msg2, _ := json.Marshal(map[string]any{
			"type": "batchUpdate",
			"ts":   t2Ms,
			"updates": []map[string]any{
				{
					"serverId": "srv-w30c-1",
					"samples": []map[string]any{
						{
							"ts": t2Ms,
							"payload": map[string]any{
								"cpu":           53.2,
								"ram_used":      122,
								"net_in_speed":  140000,
								"net_out_speed": 120000,
								"ping_ct":       29.0,
							},
						},
					},
				},
			},
		})
		_ = c.Write(r.Context(), websocket.MessageText, msg2)

		// Tick 3: Single `reportUpdate` message with flat fields 2s later!
		msg3, _ := json.Marshal(map[string]any{
			"type":          "reportUpdate",
			"serverId":      "srv-w30c-1",
			"ts":            t3Ms,
			"cpu":           62.8,
			"ram_used":      136,
			"net_in_speed":  200000,
			"net_out_speed": 150000,
		})
		_ = c.Write(r.Context(), websocket.MessageText, msg3)
		<-r.Context().Done()
	})
	wsSrv := httptest.NewServer(wsMux)
	defer wsSrv.Close()

	// Verify /__do/health helper (ok=true)
	if ok, reason := checkCFSMDOHealth(ctx, wsSrv.Client(), wsSrv.URL); !ok || reason != "" {
		t.Fatalf("expected /__do/health ok=true, got ok=%v reason=%q", ok, reason)
	}

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = wsSrv.URL
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	mgr := NewHubManager(cfgMgr, st, v, nil, nil, nil)
	mgr.Start()
	defer mgr.Close()

	deadline := time.Now().Add(5 * time.Second)
	var finalFrame *HostTelemetryFrame
	for time.Now().Before(deadline) {
		f := mgr.GetHostTelemetry("tokyo-w30c")
		if f != nil && f.CPUPct == 62.8 && f.MemUsedMB == 136 {
			finalFrame = f
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if finalFrame == nil {
		t.Fatalf("expected live WS payload + reportUpdate to reach cpu=62.8, got frame=%+v status=%+v", mgr.GetHostTelemetry("tokyo-w30c"), mgr.GetHubStatus())
	}
	// Verify snapshot enrichment (ping[] history + CarrierRTTMs + UptimeSec + MonthRxBytes + LossPct average)
	// AND 1-second sparkline resolution (2 real ping[] points + current snapshot pt + 3 distinct 2s WS ticks => >=5 distinct points!)
	if finalFrame.UptimeSec < 7000 || finalFrame.MonthRxBytes != 510000000 || finalFrame.MonthTxBytes != 300000000 {
		t.Fatalf("expected enriched uptime/monthly bytes from snapshot+payload, got %+v", finalFrame)
	}
	if finalFrame.CarrierRTTMs.CT != 29 || finalFrame.CarrierRTTMs.CU != 39 || finalFrame.CarrierRTTMs.CM != 49 || finalFrame.LossPct != 2.0 {
		t.Fatalf("expected RTT(29/39/49) & averaged LossPct(2.0), got rtt=%+v loss=%.1f", finalFrame.CarrierRTTMs, finalFrame.LossPct)
	}
	if len(finalFrame.Sparkline) < 5 {
		t.Fatalf("expected >=5 distinct second-resolution sparkline points (2 ping[] history + snapshot + 3 WS ticks), got %d: %+v", len(finalFrame.Sparkline), finalFrame.Sparkline)
	}

	// (c) Verify snappy `fallback_http` polling when /api/ws returns 503 (DO not bound) without waiting 30s!
	restoreTimings := setFallbackTimingsForTest(120*time.Millisecond, 5*time.Second, 80*time.Millisecond)
	defer restoreTimings()

	var pollCount atomic.Int32
	fbMux := http.NewServeMux()
	fbMux.HandleFunc("/__do/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "reason": "DO not bound"})
	})
	fbMux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"WebSocket not enabled","code":503}`))
	})
	fbMux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		n := pollCount.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{
					"id":           "srv-fb-1",
					"name":         "tokyo-w30c",
					"cpu":          float64(10 + n*5),
					"ram_used":     80 + n,
					"ram_total":    256,
					"net_in_speed": 10000 * n,
					"last_updated": time.Now().UnixMilli(),
				},
			},
		})
	})
	fbSrv := httptest.NewServer(fbMux)
	defer fbSrv.Close()

	// Verify /__do/health helper reports DO not bound cleanly
	if ok, reason := checkCFSMDOHealth(ctx, fbSrv.Client(), fbSrv.URL); ok || reason != "DO not bound" {
		t.Fatalf("expected /__do/health ok=false reason='DO not bound', got ok=%v reason=%q", ok, reason)
	}

	hubCfg.Endpoint = fbSrv.URL
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev(fallback): %v", err)
	}
	mgr.Reconnect()

	fbDeadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(fbDeadline) {
		stNow := mgr.GetHubStatus()
		if stNow.ConnectionState == "fallback_http" && pollCount.Load() >= 4 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	stNow := mgr.GetHubStatus()
	if stNow.ConnectionState != "fallback_http" || pollCount.Load() < 4 {
		t.Fatalf("expected snappy fallback_http polling (>=4 polls quickly), got state=%s polls=%d lastErr=%s", stNow.ConnectionState, pollCount.Load(), stNow.LastError)
	}
	fbFrame := mgr.GetHostTelemetry("tokyo-w30c")
	if fbFrame == nil || !fbFrame.Online || fbFrame.CPUPct < 25 {
		t.Fatalf("expected fresh live CPU metrics during fallback_http polling, got %+v", fbFrame)
	}
}

func TestWave30EPhantomCacheSelfHealExactCFSMCountAndReconcileSparkline(t *testing.T) {
	SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })
	restoreReconcile := setCFSMReconcileIntervalForTest(150 * time.Millisecond)
	defer restoreReconcile()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w30e.db"))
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Seed 6 RouteHelm SSH hosts (only 1 of them has a probe on the panel!)
	for i := 1; i <= 6; i++ {
		hid := "ssh-host-" + strconv.Itoa(i)
		if err := st.UpsertHost(ctx, store.HostRecord{
			ID:       hid,
			Name:     hid,
			Host:     "198.51.100." + strconv.Itoa(10+i),
			Port:     22,
			Username: "root",
			Status:   "online",
		}); err != nil {
			t.Fatalf("UpsertHost(%s): %v", hid, err)
		}
	}

	// Pre-seed 3 phantom CFSM cache rows + 1 stale removed-server cache row in SQLite host_telemetry_cache
	for _, bogusID := range []string{"stats", "regionStats", "sysConfig", "latestReportUpdates", "removed-stale-node"} {
		frameBytes, _ := json.Marshal(HostTelemetryFrame{HostID: bogusID, Online: false})
		if err := st.UpsertHostTelemetryCache(ctx, v, store.HostTelemetryCacheRecord{
			HostID:        bogusID,
			FrameJSON:     string(frameBytes),
			SparklineJSON: "[]",
			Online:        false,
			ReportedAt:    time.Now().UTC().Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("seed cache(%s): %v", bogusID, err)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	freshWS1 := now.Add(2 * time.Second)
	freshWS2 := now.Add(4 * time.Second)
	var apiHits atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		apiHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{
					"id":           "srv-only-1",
					"name":         "ssh-host-1",
					"cpu":          20.0,
					"ram_used":     64,
					"ram_total":    256,
					"net_in_speed": 10000,
					"last_updated": now.UnixMilli(),
					"ping": []map[string]any{
						{"ts": now.Add(-120 * time.Second).UnixMilli(), "ct": 30.0, "cu": 40.0, "cm": 50.0},
						{"ts": now.Add(-60 * time.Second).UnixMilli(), "ct": 32.0, "cu": 42.0, "cm": 52.0},
						{"ts": now.Add(-30 * time.Second).UnixMilli(), "ct": 31.0, "cu": 41.0, "cm": 51.0},
					},
				},
			},
		})
	})
	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, _, err = c.Read(r.Context())
		if err != nil {
			return
		}
		// Immediately push 2 fresher 1-second WSS points ahead of the older /api/servers ping[] history
		for idx, tsVal := range []time.Time{freshWS1, freshWS2} {
			msg, _ := json.Marshal(map[string]any{
				"type": "batchUpdate",
				"ts":   tsVal.UnixMilli(),
				"updates": []map[string]any{
					{
						"serverId": "srv-only-1",
						"samples": []map[string]any{
							{
								"ts": tsVal.UnixMilli(),
								"payload": map[string]any{
									"cpu":          35.0 + float64(idx*10),
									"ram_used":     90 + idx*5,
									"ram_total":    256,
									"net_in_speed": 45000 + idx*5000,
								},
							},
						},
					},
				},
			})
			_ = c.Write(r.Context(), websocket.MessageText, msg)
		}
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = srv.URL
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	var evMu sync.Mutex
	var snapshotInitCount int
	var deltaCount int
	mgr := NewHubManager(cfgMgr, st, v, nil, func(event string, data any) {
		if event != "probe:telemetry" {
			return
		}
		ev, ok := data.(ProbeTelemetryEvent)
		if !ok {
			return
		}
		evMu.Lock()
		if ev.EventType == "snapshot_init" {
			snapshotInitCount++
		} else if ev.EventType == "telemetry_delta" {
			deltaCount++
		}
		evMu.Unlock()
	}, nil)
	mgr.Start()
	defer mgr.Close()

	// Wait until connected, both fresher WSS points arrived, AND >=2 REST reconciliations have completed!
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f := mgr.GetHostTelemetry("ssh-host-1")
		if mgr.GetHubStatus().ConnectionState == "connected" && apiHits.Load() >= 3 && f != nil && len(f.Sparkline) >= 5 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	// 1. Verify exact 1:1 CFSM HubStatus count (1/1, NOT inflated to 1/6 by unmonitored SSH hosts!)
	hubSt := mgr.GetHubStatus()
	if hubSt.ConnectionState != "connected" || hubSt.OnlineHosts != 1 || hubSt.TotalHosts != 1 {
		t.Fatalf("expected exact 1/1 CFSM HubStatus count, got %d/%d (state=%s)", hubSt.OnlineHosts, hubSt.TotalHosts, hubSt.ConnectionState)
	}
	allFrames := mgr.GetAllTelemetry()
	if len(allFrames) != 1 || allFrames[0].HostID != "ssh-host-1" {
		t.Fatalf("expected exactly 1 real telemetry frame (phantom/stale pruned), got %+v", allFrames)
	}

	// 2. Verify phantom & stale cache rows were self-healed (deleted) from SQLite host_telemetry_cache!
	cachedRows, err := st.ListHostTelemetryCache(ctx)
	if err != nil {
		t.Fatalf("ListHostTelemetryCache: %v", err)
	}
	if len(cachedRows) != 1 || cachedRows[0].HostID != "ssh-host-1" {
		t.Fatalf("expected SQLite host_telemetry_cache self-healed to 1 row (ssh-host-1), got %d: %+v", len(cachedRows), cachedRows)
	}

	// 3. Verify 45s REST reconciliation emitted telemetry_delta (NOT extra snapshot_init) AND preserved fresher WSS sparkline points!
	evMu.Lock()
	snaps := snapshotInitCount
	deltas := deltaCount
	evMu.Unlock()
	if snaps != 1 {
		t.Fatalf("expected exactly 1 initial snapshot_init (reconciliations must emit telemetry_delta), got %d (deltas=%d)", snaps, deltas)
	}
	f := mgr.GetHostTelemetry("ssh-host-1")
	if f == nil {
		t.Fatalf("missing frame for ssh-host-1")
	}
	wantTS1 := freshWS1.Format(time.RFC3339)
	wantTS2 := freshWS2.Format(time.RFC3339)
	hasTS1, hasTS2 := false, false
	for _, pt := range f.Sparkline {
		if pt.TS == wantTS1 {
			hasTS1 = true
		}
		if pt.TS == wantTS2 {
			hasTS2 = true
		}
	}
	if !hasTS1 || !hasTS2 {
		t.Fatalf("expected fresher WSS sparkline timestamps (%s, %s) preserved across REST reconciliations, got %+v", wantTS1, wantTS2, f.Sparkline)
	}
}

func TestWave30FHistoryHydrationAndLiveWSSMerge(t *testing.T) {
	SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })
	restoreReconcile := setCFSMReconcileIntervalForTest(180 * time.Millisecond)
	defer restoreReconcile()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w30f.db"))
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "tokyo-hist-01",
		Name:     "tokyo-hist-01",
		Host:     "198.51.100.88",
		Port:     22,
		Username: "root",
		Status:   "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	histBase := now.Add(-10 * time.Minute)
	wsTickTS := now.Add(2 * time.Second)
	var historyCalls atomic.Int32
	var reconcileHits atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		reconcileHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{
					"id":           "srv-hist-1",
					"name":         "tokyo-hist-01",
					"cpu":          22.0,
					"ram_used":     52,
					"ram_total":    256,
					"net_in_speed": 15000,
					"last_updated": now.UnixMilli(),
					// Notice: ping[] has NO cpu/rx fields — only RTT!
					"ping": []map[string]any{
						{"ts": histBase.UnixMilli(), "ct": 340.0, "cu": 295.0, "cm": 90.0},
					},
				},
			},
		})
	})
	mux.HandleFunc("/api/history/all", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") != "srv-hist-1" || r.URL.Query().Get("hours") != "0.5" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		historyCalls.Add(1)
		rows := make([]map[string]any, 0, 5)
		for i := 0; i < 5; i++ {
			ts := histBase.Add(time.Duration(i) * time.Minute)
			rows = append(rows, map[string]any{
				"timestamp":     ts.UnixMilli(),
				"cpu":           12.5 + float64(i*4),
				"net_in_speed":  10000 + i*2500,
				"net_out_speed": 8000 + i*1500,
				"ping_ct":       340 + i,
				"ping_cu":       295 + i,
				"ping_cm":       90 + i,
			})
		}
		_ = json.NewEncoder(w).Encode(rows)
	})
	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, _, err = c.Read(r.Context())
		if err != nil {
			return
		}
		msg, _ := json.Marshal(map[string]any{
			"type": "batchUpdate",
			"ts":   wsTickTS.UnixMilli(),
			"updates": []map[string]any{
				{
					"serverId": "srv-hist-1",
					"samples": []map[string]any{
						{
							"ts": wsTickTS.UnixMilli(),
							"payload": map[string]any{
								"cpu":           37.4,
								"ram_used":      60,
								"ram_total":     256,
								"net_in_speed":  88000,
								"net_out_speed": 44000,
								"ping_ct":       335,
								"ping_cu":       290,
								"ping_cm":       88,
							},
						},
					},
				},
			},
		})
		_ = c.Write(r.Context(), websocket.MessageText, msg)
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = srv.URL
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	mgr := NewHubManager(cfgMgr, st, v, nil, nil, nil)
	mgr.Start()
	defer mgr.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f := mgr.GetHostTelemetry("tokyo-hist-01")
		if f != nil && historyCalls.Load() >= 1 && reconcileHits.Load() >= 3 && len(f.Sparkline) >= 6 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	// 1. /api/history/all MUST be called ONLY ONCE per WS connect (NEVER repeated on 45s reconciles!)
	if got := historyCalls.Load(); got != 1 {
		t.Fatalf("expected /api/history/all called exactly once per WS connect, got %d (reconciles=%d)", got, reconcileHits.Load())
	}

	// 2. Frame must retain live WSS scalar CPU=37.4 AND contain >=6 chronological points with real CPUPct/RxBps/TxBps!
	f := mgr.GetHostTelemetry("tokyo-hist-01")
	if f == nil {
		t.Fatalf("missing frame for tokyo-hist-01")
	}
	if f.CPUPct != 37.4 || f.MemUsedMB != 60 {
		t.Fatalf("expected live WSS scalar metrics preserved (cpu=37.4, mem=60), got cpu=%.1f mem=%d", f.CPUPct, f.MemUsedMB)
	}
	cpuPts := 0
	hasHistFirst := false
	hasWSTick := false
	wantHistFirst := histBase.Format(time.RFC3339)
	wantWSTick := wsTickTS.Format(time.RFC3339)
	prevTS := ""
	for _, pt := range f.Sparkline {
		if prevTS != "" && pt.TS < prevTS {
			t.Fatalf("sparkline timestamps out of chronological order: %s after %s", pt.TS, prevTS)
		}
		prevTS = pt.TS
		if pt.CPUPct != nil && pt.RxBps != nil && pt.TxBps != nil {
			cpuPts++
		}
		if pt.TS == wantHistFirst && pt.CPUPct != nil && *pt.CPUPct == 12.5 {
			hasHistFirst = true
		}
		if pt.TS == wantWSTick && pt.CPUPct != nil && *pt.CPUPct == 37.4 {
			hasWSTick = true
		}
	}
	if cpuPts < 6 || !hasHistFirst || !hasWSTick {
		t.Fatalf("expected >=6 historical+live CPU/Net sparkline points (hasHistFirst=%v hasWSTick=%v cpuPts=%d), got %+v", hasHistFirst, hasWSTick, cpuPts, f.Sparkline)
	}
}
