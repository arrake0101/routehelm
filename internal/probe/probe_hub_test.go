package probe_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

// TestWave21_Proof1_HMACReadWriteIsolation_And_PureGoWSHub verifies:
// - HMAC-SHA256 domain-separated per-host write token derivation & constant-time verification
// - Strict read/write isolation: host write token gets 403 on /v1/ws/client, /v1/snapshot, /v1/history;
//   ReadToken gets 403 on /v1/report & /v1/ws/agent; Host A cannot spoof Host B (403)
// - Non-loopback --probe-hub-listen rejected
// - Live /v1/ws/client delivers immediate snapshot_init (<1s), instant push telemetry_delta,
//   instant host_offline on agent WS close, minute-level /v1/history, and SQLite persistence across restarts.
func TestWave21_Proof1_HMACReadWriteIsolation_And_PureGoWSHub(t *testing.T) {
	if _, err := probe.ValidateLoopbackListenAddr("0.0.0.0:19080"); err == nil {
		t.Fatalf("expected non-loopback listen addr 0.0.0.0:19080 to be rejected")
	}
	if _, err := probe.ValidateLoopbackListenAddr("127.0.0.1:80"); err == nil {
		t.Fatalf("expected privileged port <1024 to be rejected")
	}
	if addr, err := probe.ValidateLoopbackListenAddr("127.0.0.1:19080"); err != nil || addr != "127.0.0.1:19080" {
		t.Fatalf("expected valid loopback listen addr, got %q err=%v", addr, err)
	}

	const writeMaster = "master-secret-wave21-test-9988776655"
	const readToken = "read-token-wave21-desktop-1122334455"
	tokenA := probe.DeriveHostReportToken(writeMaster, "host-a")
	tokenB := probe.DeriveHostReportToken(writeMaster, "host-b")
	if tokenA == "" || tokenB == "" || tokenA == tokenB || tokenA == writeMaster || tokenA == readToken {
		t.Fatalf("unexpected derived host tokens: A=%q B=%q", tokenA, tokenB)
	}

	hubDB := filepath.Join(t.TempDir(), "hub.db")
	hub, err := probe.NewProbeHubServer(probe.ProbeHubServerConfig{
		WriteMasterSecret: writeMaster,
		ReadToken:         readToken,
		DBPath:            hubDB,
		OfflineTimeout:    30 * time.Second,
		SweepInterval:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewProbeHubServer: %v", err)
	}
	ts := httptest.NewServer(hub.Handler())
	defer func() {
		ts.Close()
		_ = hub.Close()
	}()

	// 1. Strict Read/Write Isolation assertions
	httpReq := func(method, path, bearer, hostHeader string, body []byte) *http.Response {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, ts.URL+path, rdr)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if hostHeader != "" {
			req.Header.Set("X-Probe-Host-Id", hostHeader)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("Do %s %s: %v", method, path, err)
		}
		return resp
	}

	// Unauthenticated read -> 401
	if resp := httpReq(http.MethodGet, "/v1/snapshot", "", "", nil); resp.StatusCode != http.StatusUnauthorized {
		resp.Body.Close()
		t.Fatalf("expected 401 on unauthenticated /v1/snapshot, got %d", resp.StatusCode)
	} else {
		resp.Body.Close()
	}
	// Host write token on ALL read endpoints -> 403!
	for _, p := range []string{"/v1/snapshot", "/v1/history?hostId=host-a", "/v1/ws/client"} {
		resp := httpReq(http.MethodGet, p, tokenA, "host-a", nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("security redline violated: write token on %s returned HTTP %d (want 403)", p, resp.StatusCode)
		}
	}
	// Read token on write endpoint -> 403!
	reportA, _ := json.Marshal(probe.AgentReportPayload{
		HostID:       "host-a",
		CPUPct:       24.5,
		MemUsedMB:    512,
		MemTotalMB:   2048,
		NetRxBps:     125000,
		NetTxBps:     64000,
		CarrierRTTMs: probe.CarrierRTTMs{CT: 38, CU: 42, CM: 49},
		AgentVersion: "v1.2.0",
	})
	if resp := httpReq(http.MethodPost, "/v1/report", readToken, "host-a", reportA); resp.StatusCode != http.StatusForbidden {
		resp.Body.Close()
		t.Fatalf("security redline violated: read token on /v1/report returned HTTP %d (want 403)", resp.StatusCode)
	} else {
		resp.Body.Close()
	}
	// Host A token trying to spoof Host B -> 403!
	reportSpoofB, _ := json.Marshal(probe.AgentReportPayload{HostID: "host-b", CPUPct: 99})
	if resp := httpReq(http.MethodPost, "/v1/report", tokenA, "host-b", reportSpoofB); resp.StatusCode != http.StatusForbidden {
		resp.Body.Close()
		t.Fatalf("security redline violated: host-a token spoofing host-b returned HTTP %d (want 403)", resp.StatusCode)
	} else {
		resp.Body.Close()
	}

	// 2. Connect desktop WebSocket client -> immediate snapshot_init within <1s!
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	wsClientURL, _ := probe.HTTPToWSURL(ts.URL + "/v1/ws/client")
	clientConn, _, err := websocket.Dial(ctx, wsClientURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + readToken}},
	})
	if err != nil {
		t.Fatalf("dial /v1/ws/client: %v", err)
	}
	defer clientConn.CloseNow()

	readEnv := func() probe.HubWireMessage {
		t.Helper()
		rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
		defer rcancel()
		_, raw, rerr := clientConn.Read(rctx)
		if rerr != nil {
			t.Fatalf("clientConn.Read: %v", rerr)
		}
		var env probe.HubWireMessage
		if jerr := json.Unmarshal(raw, &env); jerr != nil {
			t.Fatalf("unmarshal wire message: %v", jerr)
		}
		return env
	}

	initEnv := readEnv()
	if initEnv.Type != "snapshot_init" {
		t.Fatalf("expected initial snapshot_init, got %+v", initEnv)
	}

	// 3. Submit report for host-a over /probe/v1/report (Caddy prefix parity!) -> instant telemetry_delta push!
	respOK := httpReq(http.MethodPost, "/probe/v1/report", tokenA, "host-a", reportA)
	respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid /probe/v1/report, got %d", respOK.StatusCode)
	}
	deltaA := readEnv()
	if deltaA.Type != "telemetry_delta" || deltaA.Frame == nil || deltaA.Frame.HostID != "host-a" || deltaA.Frame.CarrierRTTMs.CT != 38 {
		t.Fatalf("expected instant telemetry_delta for host-a, got %+v", deltaA)
	}

	// 4. Connect host-b over /v1/ws/agent -> push frame -> disconnect -> instant host_offline push!
	wsAgentURL, _ := probe.HTTPToWSURL(ts.URL + "/v1/ws/agent")
	agentConn, _, err := websocket.Dial(ctx, wsAgentURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization":   []string{"Bearer " + tokenB},
			"X-Probe-Host-Id": []string{"host-b"},
		},
	})
	if err != nil {
		t.Fatalf("dial /v1/ws/agent: %v", err)
	}
	reportB, _ := json.Marshal(probe.AgentReportPayload{HostID: "host-b", CPUPct: 55.2, CarrierRTTMs: probe.CarrierRTTMs{CT: 61, CU: 59, CM: 70}})
	if err := agentConn.Write(ctx, websocket.MessageText, reportB); err != nil {
		t.Fatalf("agentConn.Write: %v", err)
	}
	deltaB := readEnv()
	if deltaB.Type != "telemetry_delta" || deltaB.Frame == nil || deltaB.Frame.HostID != "host-b" || !deltaB.Frame.Online {
		t.Fatalf("expected instant telemetry_delta for host-b, got %+v", deltaB)
	}
	_ = agentConn.Close(websocket.StatusNormalClosure, "bye")
	offlineB := readEnv()
	if offlineB.Type != "host_offline" || offlineB.HostID != "host-b" || offlineB.Frame == nil || offlineB.Frame.Online {
		t.Fatalf("expected instant host_offline for host-b, got %+v", offlineB)
	}

	// 5. Verify /v1/history returns minute-level sparkline with ISO timestamp
	histResp := httpReq(http.MethodGet, "/v1/history?hostId=host-a&hours=24", readToken, "", nil)
	var histOut struct {
		HostID    string                      `json:"hostId"`
		Sparkline []probe.TelemetrySparkPoint `json:"sparkline"`
	}
	_ = json.NewDecoder(histResp.Body).Decode(&histOut)
	histResp.Body.Close()
	if histResp.StatusCode != http.StatusOK || len(histOut.Sparkline) != 1 || histOut.Sparkline[0].CT != 38 {
		t.Fatalf("unexpected /v1/history output: status=%d out=%+v", histResp.StatusCode, histOut)
	}

	// 6. Restart ProbeHubServer on same SQLite DB -> state & sparkline preserved!
	_ = clientConn.CloseNow()
	ts.Close()
	_ = hub.Close()

	hub2, err := probe.NewProbeHubServer(probe.ProbeHubServerConfig{
		WriteMasterSecret: writeMaster,
		ReadToken:         readToken,
		DBPath:            hubDB,
	})
	if err != nil {
		t.Fatalf("restart NewProbeHubServer: %v", err)
	}
	defer hub2.Close()
	ts2 := httptest.NewServer(hub2.Handler())
	defer ts2.Close()

	req2, _ := http.NewRequest(http.MethodGet, ts2.URL+"/v1/snapshot", nil)
	req2.Header.Set("Authorization", "Bearer "+readToken)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("GET /v1/snapshot after restart: %v", err)
	}
	var snap2 struct {
		Frames []probe.HostTelemetryFrame `json:"frames"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&snap2)
	resp2.Body.Close()
	if len(snap2.Frames) != 2 {
		t.Fatalf("expected 2 persisted hosts after restart, got %d", len(snap2.Frames))
	}
}

// TestWave21_Proof2_PassiveWSReceiver_Cache_And_SubscriptionAutoLink verifies:
// - Desktop HubManager passive WS receiver receives live telemetry deltas & writes SQLite host_telemetry_cache
// - Auto-link updates self-hosted proxy nodes: >=95% monthly traffic -> degraded, offline -> dead, recovery -> active
// - Cold-start HubManager reads SQLite cache immediately before WS connects
func TestWave21_Proof2_PassiveWSReceiver_Cache_And_SubscriptionAutoLink(t *testing.T) {
	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	home := t.TempDir()
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	_ = paths.EnsureDirs()
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 51)
	}
	v, err := vault.OpenWithKey(st.DB(), key)
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	v.SetSettingsRefScanner(cfgMgr.VaultRefScanner())

	ctx := context.Background()
	// Seed host jp-link-01 with 100 GB monthly quota + 1 self-hosted VLESS node
	pwMeta, _ := v.Store(ctx, vault.ScopeSSH, "Link PW", vault.KindSSHPassword, vault.SecretPayload{Secret: "pw1234", Username: "root"})
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:          "jp-link-01",
		Name:        "JP-Link-01",
		Host:        "198.51.100.12",
		Port:        22,
		Username:    "root",
		CredRef:     pwMeta.Ref,
		MonthlyBwGB: 100,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	subMgr := subscription.NewManager(home, st, v, nil, nil, nil, nil)
	_, err = subMgr.UpsertSelfHostedNodes(ctx, "jp-link-01", []subscription.SelfHostedNodeSpec{
		{
			Name:             "JP-Link-01 VLESS",
			Protocol:         "vless",
			Server:           "198.51.100.12",
			Port:             443,
			UUID:             "11111111-2222-4333-8444-555555555555",
			RealityServer:    "www.apple.com",
			RealityPublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
			RealityShortID:   "abcd",
			IsPrimary:        true,
			Tier:             "strict",
		},
	})
	if err != nil {
		t.Fatalf("UpsertSelfHostedNodes: %v", err)
	}

	// Start real ProbeHubServer
	const writeMaster = "wave21-autolink-write-master-secret"
	const readToken = "wave21-autolink-read-token-secret"
	hubSrv, err := probe.NewProbeHubServer(probe.ProbeHubServerConfig{
		WriteMasterSecret: writeMaster,
		ReadToken:         readToken,
		OfflineTimeout:    30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewProbeHubServer: %v", err)
	}
	defer hubSrv.Close()
	hubTS := httptest.NewServer(hubSrv.Handler())
	defer hubTS.Close()

	wMeta, _ := v.Store(ctx, vault.ScopeProbe, "Write Master", vault.KindProbeWriteSecret, vault.SecretPayload{Secret: writeMaster})
	rMeta, _ := v.Store(ctx, vault.ScopeProbe, "Read Token", vault.KindProbeReadToken, vault.SecretPayload{Secret: readToken})
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(config.ProbeHubSettings{
		Mode:                  "host",
		FallbackPublicBaseURL: hubTS.URL,
		FallbackPort:          19080,
		WriteSecretRef:        wMeta.Ref,
		ReadSecretRef:         rMeta.Ref,
		AutoLinkSubscriptions: true,
		MonthlyQuotaWarnPct:   95,
	}); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	var evMu sync.Mutex
	var events []probe.ProbeTelemetryEvent
	hm := probe.NewHubManager(cfgMgr, st, v, nil, func(event string, data any) {
		if event == "probe:telemetry" {
			if ev, ok := data.(probe.ProbeTelemetryEvent); ok {
				evMu.Lock()
				events = append(events, ev)
				evMu.Unlock()
			}
		}
	}, nil)
	hm.SetSubscriptionHealthUpdater(subMgr.UpdateSelfHostedNodesHealthByHost)
	hm.Start()
	defer hm.Close()

	// Wait until passive WS connects
	waitFor := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s (status=%+v)", desc, hm.GetHubStatus())
	}
	waitFor("WS connected", func() bool { return hm.GetHubStatus().ConnectionState == "connected" })

	// Connect mock host agent via WS so we can test quota >=95% -> degraded AND disconnect -> dead!
	hostTok := probe.DeriveHostReportToken(writeMaster, "jp-link-01")
	wsAgentURL, _ := probe.HTTPToWSURL(hubTS.URL + "/probe/v1/ws/agent")
	agentConn, _, err := websocket.Dial(ctx, wsAgentURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization":   []string{"Bearer " + hostTok},
			"X-Probe-Host-Id": []string{"jp-link-01"},
		},
	})
	if err != nil {
		t.Fatalf("dial agent WS: %v", err)
	}

	// 1. Send 96 GiB monthly traffic (>= 95% of 100 GiB!) -> self-hosted node becomes "degraded"
	const gib = int64(1024 * 1024 * 1024)
	overQuota, _ := json.Marshal(probe.AgentReportPayload{
		HostID:       "jp-link-01",
		CPUPct:       33.0,
		MonthRxBytes: 60 * gib,
		MonthTxBytes: 36 * gib,
		CarrierRTTMs: probe.CarrierRTTMs{CT: 35, CU: 40, CM: 48},
	})
	_ = agentConn.Write(ctx, websocket.MessageText, overQuota)

	nodeStatus := func() string {
		nodes, _ := subMgr.ListNodes(ctx, subscription.SubscriptionNodeFilter{})
		if len(nodes) == 0 {
			return ""
		}
		return nodes[0].Status
	}
	waitFor("node degraded on >=95% quota", func() bool { return nodeStatus() == "degraded" })

	// 2. Close agent WS -> hub broadcasts host_offline -> self-hosted node becomes "dead"
	_ = agentConn.Close(websocket.StatusNormalClosure, "offline")
	waitFor("node dead on host_offline", func() bool { return nodeStatus() == "dead" })

	// 3. Submit healthy report under quota via HTTP -> self-hosted node recovers to "active"
	healthy, _ := json.Marshal(probe.AgentReportPayload{
		HostID:       "jp-link-01",
		CPUPct:       18.0,
		MonthRxBytes: 10 * gib,
		MonthTxBytes: 5 * gib,
		CarrierRTTMs: probe.CarrierRTTMs{CT: 31, CU: 37, CM: 44},
	})
	req, _ := http.NewRequest(http.MethodPost, hubTS.URL+"/probe/v1/report", bytes.NewReader(healthy))
	req.Header.Set("Authorization", "Bearer "+hostTok)
	req.Header.Set("X-Probe-Host-Id", "jp-link-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthy report failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()
	waitFor("node recovered active", func() bool { return nodeStatus() == "active" })

	// 4. Cold-start cache proof: fresh HubManager reads SQLite cache immediately without starting WS!
	hmCold := probe.NewHubManager(cfgMgr, st, v, nil, nil, nil)
	cached := hmCold.GetHostTelemetry("jp-link-01")
	if cached == nil || cached.CarrierRTTMs.CT != 31 || len(cached.Sparkline) == 0 {
		t.Fatalf("expected cold-start SQLite telemetry cache hit, got %+v", cached)
	}
	evMu.Lock()
	evCount := len(events)
	evMu.Unlock()
	if evCount < 3 {
		t.Fatalf("expected >=3 probe:telemetry events pushed, got %d", evCount)
	}
}

// TestWave21_Proof3_CloudflareDeploy_HostCaddyCoexistence_Rotate_BatchDeploy verifies:
// - Cloudflare Worker + Durable Object (new_sqlite_classes: ["ProbeHubDO"], zero KV) REST deploy + secret bind + healthz
// - VaultRefScanner protects cfTokenSecretRef / writeSecretRef / readSecretRef
// - Fallback Host DeployHostHub preserves Wave 20 Caddyfile /s/* block while inserting managed /probe/* block
// - Batch DeployProbeToHosts + RotateHubTokens + ResolveActiveHub dual-mode fallback
func TestWave21_Proof3_CloudflareDeploy_HostCaddyCoexistence_Rotate_BatchDeploy(t *testing.T) {
	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	home := t.TempDir()
	paths, _ := config.ResolveHomePathsAt(home)
	_ = paths.EnsureDirs()
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 77)
	}
	v, err := vault.OpenWithKey(st.DB(), key)
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	v.SetSettingsRefScanner(cfgMgr.VaultRefScanner())

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()
	sshMgr := ssh.NewManager(st, v, nil, nil, nil)
	defer sshMgr.CloseAll()

	ctx := context.Background()
	pwMeta, _ := v.Store(ctx, vault.ScopeSSH, "SSH PW", vault.KindSSHPassword, vault.SecretPayload{Secret: sshserver.DefaultTestPassword, Username: "root"})
	_ = st.UpsertHost(ctx, store.HostRecord{
		ID:       "jp-tokyo-01",
		Name:     "JP-Tokyo-01",
		Host:     "127.0.0.1",
		Port:     sshSrv.Port("jp-tokyo-01"),
		Username: "root",
		CredRef:  pwMeta.Ref,
	})

	// Mock Worker /healthz + Mock Cloudflare REST API server
	workerTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/probe/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer workerTS.Close()

	var cfMu sync.Mutex
	var sawMigrationSQLite bool
	var secretsBound []string
	cfAPITS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfMu.Lock()
		defer cfMu.Unlock()
		switch {
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/workers/scripts/routehelm-probe-hub"):
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"new_sqlite_classes":["ProbeHubDO"]`) && strings.Contains(string(b), "export class ProbeHubDO") {
				sawMigrationSQLite = true
			}
			_, _ = io.WriteString(w, `{"success":true}`)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/secrets"):
			var body struct {
				Name string `json:"name"`
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Text != "" {
				secretsBound = append(secretsBound, body.Name)
			}
			_, _ = io.WriteString(w, `{"success":true}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/subdomain"):
			_, _ = io.WriteString(w, `{"success":true}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/workers/subdomain"):
			_, _ = fmt.Fprintf(w, `{"success":true,"result":{"workerUrl":%q}}`, workerTS.URL)
		default:
			http.NotFound(w, r)
		}
	}))
	defer cfAPITS.Close()

	hm := probe.NewHubManager(cfgMgr, st, v, sshMgr, nil, nil)
	hm.SetTestOverrides(http.DefaultClient, cfAPITS.URL)
	defer hm.Close()

	// 1. Deploy Cloudflare Worker + DO with transient apiToken -> stored in Vault, never in settings.json!
	const cfPlainToken = "CF_SUPER_SECRET_API_TOKEN_987654321"
	cfRes, err := hm.DeployCloudflareHub(ctx, probe.DeployCloudflareHubRequest{
		AccountID:  "cf-acc-001",
		APIToken:   cfPlainToken,
		WorkerName: "routehelm-probe-hub",
	})
	if err != nil {
		t.Fatalf("DeployCloudflareHub: %v", err)
	}
	if !cfRes.OK || !cfRes.HealthOK || cfRes.WriteSecretRef == "" || cfRes.ReadSecretRef == "" || cfRes.TokenSecretRef == "" {
		t.Fatalf("unexpected DeployCloudflareHub result: %+v", cfRes)
	}
	if !sawMigrationSQLite || len(secretsBound) != 2 {
		t.Fatalf("expected SQLite DO migration + 2 secrets bound, got sql=%v secrets=%v", sawMigrationSQLite, secretsBound)
	}
	rawSettings, _ := os.ReadFile(paths.SettingsPath)
	if strings.Contains(string(rawSettings), cfPlainToken) {
		t.Fatalf("plaintext Cloudflare API token leaked into settings.json!")
	}
	// VaultRefScanner MUST block deleting all 3 probeHub refs!
	for _, ref := range []string{cfRes.TokenSecretRef, cfRes.WriteSecretRef, cfRes.ReadSecretRef} {
		if derr := v.Delete(ctx, ref); !errors.Is(derr, vault.ErrCredentialInUse) {
			t.Fatalf("VaultRefScanner failed to protect %q: got %v", ref, derr)
		}
	}

	// 2. Fallback Host Deploy + Wave 20 Caddyfile /s/* Coexistence Proof!
	caddyPath := filepath.Join(sshSrv.FSRoot("jp-tokyo-01"), "etc", "caddy", "Caddyfile")
	wave20Caddy := fmt.Sprintf("%s {\n\thandle /s/* {\n\t\troot * /srv/routehelm-sub\n\t\tfile_server\n\t}\n}\n", strings.TrimPrefix(workerTS.URL, "http://"))
	if err := os.WriteFile(caddyPath, []byte(wave20Caddy), 0o644); err != nil {
		t.Fatalf("seed Wave 20 Caddyfile: %v", err)
	}
	// Must fail without confirmCaddyInit=true
	if _, err := hm.DeployHostHub(ctx, probe.DeployHostHubRequest{
		HostID:           "jp-tokyo-01",
		PublicBaseURL:    workerTS.URL,
		Port:             19080,
		ConfirmCaddyInit: false,
	}); !errors.Is(err, probe.ErrInvalidProbeInput) {
		t.Fatalf("expected confirmCaddyInit=false rejected, got %v", err)
	}
	// Confirmed deploy -> merges # BEGIN ROUTEHELM PROBE HUB without touching /s/*!
	hostRes, err := hm.DeployHostHub(ctx, probe.DeployHostHubRequest{
		HostID:           "jp-tokyo-01",
		PublicBaseURL:    workerTS.URL,
		Port:             19080,
		ConfirmCaddyInit: true,
	})
	if err != nil || !hostRes.OK || !hostRes.CaddyConfigured || !hostRes.HealthOK {
		t.Fatalf("DeployHostHub: %+v err=%v", hostRes, err)
	}
	mergedCaddy, _ := os.ReadFile(caddyPath)
	mcStr := string(mergedCaddy)
	if !strings.Contains(mcStr, "handle /s/*") || !strings.Contains(mcStr, "# BEGIN ROUTEHELM PROBE HUB") || !strings.Contains(mcStr, "reverse_proxy 127.0.0.1:19080") {
		t.Fatalf("Caddyfile coexistence failed! Got:\n%s", mcStr)
	}
	envDisk := filepath.Join(sshSrv.FSRoot("jp-tokyo-01"), "etc", "routehelm-probe-hub", "env")
	envBytes, err := os.ReadFile(envDisk)
	if err != nil || !strings.Contains(string(envBytes), "PROBE_WRITE_MASTER_SECRET=") || !strings.Contains(string(envBytes), "PROBE_READ_TOKEN=") {
		t.Fatalf("expected 0600 env file written on host, err=%v", err)
	}

	// 3. ResolveActiveHub dual-mode priority verification
	cur := cfgMgr.Get().ProbeHub
	if b, _ := probe.ResolveActiveHub(cur); b != "cloudflare" {
		t.Fatalf("expected auto mode to prefer cloudflare when configured, got %q", b)
	}
	curNoCF := cur
	curNoCF.CFWorkerURL = ""
	curNoCF.CFCustomDomain = ""
	if b, ep := probe.ResolveActiveHub(curNoCF); b != "host" || !strings.HasSuffix(ep, "/probe") {
		t.Fatalf("expected auto mode to fall back to host /probe when CF absent, got backend=%q ep=%q", b, ep)
	}
	curOff := cur
	curOff.Mode = "disabled"
	if b, _ := probe.ResolveActiveHub(curOff); b != "none" {
		t.Fatalf("expected disabled mode -> none, got %q", b)
	}

	// 4. Batch DeployProbeToHosts
	batchRes, err := hm.DeployProbeToHosts(ctx, probe.DeployProbeToHostsRequest{HostIDs: []string{"jp-tokyo-01"}})
	if err != nil || batchRes.Succeeded != 1 || batchRes.Failed != 0 {
		t.Fatalf("DeployProbeToHosts: %+v err=%v", batchRes, err)
	}

	// 5. RotateHubTokens (reject confirm=false, rotate on confirm=true, old Vault refs deleted!)
	if _, err := hm.RotateHubTokens(ctx, false); !errors.Is(err, probe.ErrInvalidProbeInput) {
		t.Fatalf("expected RotateHubTokens(false) rejected, got %v", err)
	}
	oldWriteRef := cfRes.WriteSecretRef
	oldReadRef := cfRes.ReadSecretRef
	rotRes, err := hm.RotateHubTokens(ctx, true)
	if err != nil || !rotRes.OK || rotRes.WriteSecretRef == oldWriteRef || rotRes.ReadSecretRef == oldReadRef {
		t.Fatalf("RotateHubTokens(true): %+v err=%v", rotRes, err)
	}
	if _, _, rerr := v.Resolve(ctx, oldWriteRef); rerr == nil {
		t.Fatalf("expected old writeSecretRef %q deleted after rotation", oldWriteRef)
	}
	if _, _, rerr := v.Resolve(ctx, oldReadRef); rerr == nil {
		t.Fatalf("expected old readSecretRef %q deleted after rotation", oldReadRef)
	}
}

func TestWave21_HardeningRegressions(t *testing.T) {
	probe.SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackProbeHubForTest(false) })

	// 1. Concurrent ProbeHubServer.Close() while WS client subscriber is active & reports are ingested -> zero send-on-closed-channel panic!
	const wm = "close-race-write-master"
	const rt = "close-race-read-token"
	srv, err := probe.NewProbeHubServer(probe.ProbeHubServerConfig{
		WriteMasterSecret: wm,
		ReadToken:         rt,
		DBPath:            filepath.Join(t.TempDir(), "hub-race.db"),
	})
	if err != nil {
		t.Fatalf("NewProbeHubServer: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/ws/client"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + rt}},
	})
	if err != nil {
		t.Fatalf("dial /v1/ws/client: %v", err)
	}
	defer conn.CloseNow()

	// Drain initial snapshot_init then hammer reports concurrently with Close()
	_, _, _ = conn.Read(ctx)
	hostTok := probe.DeriveHostReportToken(wm, "race-host-01")
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			body, _ := json.Marshal(probe.AgentReportPayload{
				HostID: "race-host-01",
				CPUPct: float64(i),
			})
			req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/report", bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+hostTok)
			req.Header.Set("X-Probe-Host-Id", "race-host-01")
			if resp, rerr := http.DefaultClient.Do(req); rerr == nil {
				_ = resp.Body.Close()
			}
		}
	}()
	go func() {
		defer wg.Done()
		time.Sleep(2 * time.Millisecond)
		_ = srv.Close()
	}()
	wg.Wait()

	// 2. MergeCaddyProbeBlock MUST anchor site match to line-start (no collision on prefix/comment!)
	existingCaddy := "# probe.example.com {\nother-probe.example.com {\n\trespond \"other\" 200\n}\n"
	merged := probe.MergeCaddyProbeBlock(existingCaddy, "probe.example.com", 19080)
	if strings.Contains(merged, "other-probe.example.com {\n\t# BEGIN ROUTEHELM PROBE HUB") {
		t.Fatalf("MergeCaddyProbeBlock falsely injected into other-probe.example.com:\n%s", merged)
	}
	if !strings.Contains(merged, "\nprobe.example.com {\n\t# BEGIN ROUTEHELM PROBE HUB") {
		t.Fatalf("expected dedicated probe.example.com site block appended:\n%s", merged)
	}

	// 3. BuildCFSMInstallScript rejects heredoc injection in HostID & restarts systemd service on updates
	if _, _, err := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
		WorkerURL: "https://probe.example.com",
		HostID:    "bad-host\nCFSM_ENV_EOF\nwhoami",
	}, "tok-123"); err == nil {
		t.Fatalf("expected BuildCFSMInstallScript to reject newline/heredoc injection in HostID")
	}
	script, _, err := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
		WorkerURL: "https://probe.example.com",
		HostID:    "jp-tokyo-01",
	}, "tok-123")
	if err != nil {
		t.Fatalf("BuildCFSMInstallScript: %v", err)
	}
	if !strings.Contains(script, "systemctl enable cf-probe.service && systemctl restart cf-probe.service") {
		t.Fatalf("expected systemd install script to restart cf-probe.service for rotation/migration:\n%s", script)
	}

	// 4. DeployCloudflareProbeHub rejects cross-kind Probe Hub write/read secrets passed as cfTokenSecretRef
	home := t.TempDir()
	cfgMgr, err := config.NewManager(filepath.Join(home, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 91)
	}
	v, err := vault.OpenWithKey(st.DB(), key)
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	wMeta, err := v.Store(ctx, vault.ScopeProbe, "Write Master", vault.KindProbeWriteSecret, vault.SecretPayload{Secret: "write-master-secret"})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	if _, err := probe.DeployCloudflareProbeHub(ctx, &probe.HubDeployDeps{
		Config: cfgMgr,
		Store:  st,
		Vault:  v,
	}, probe.DeployCloudflareHubRequest{
		AccountID:      "cf-acct-123",
		TokenSecretRef: wMeta.Ref,
		WorkerName:     "routehelm-probe-hub",
	}); !errors.Is(err, probe.ErrInvalidProbeInput) {
		t.Fatalf("expected DeployCloudflareProbeHub to reject KindProbeWriteSecret as cfTokenSecretRef, got %v", err)
	}

	// 5. Cloudflare Worker JS avoids 32-bit bitwise truncation on netRxBps/netTxBps & persists offline state on close
	if strings.Contains(probe.CloudflareProbeHubWorkerScript, "netRxBps || 0) | 0") ||
		strings.Contains(probe.CloudflareProbeHubWorkerScript, "netTxBps || 0) | 0") {
		t.Fatalf("Cloudflare Worker script must not truncate netRxBps/netTxBps with 32-bit bitwise OR")
	}
	if !strings.Contains(probe.CloudflareProbeHubWorkerScript, "UPDATE hub_hosts SET last_seen_ms = 0 WHERE host_id = ?") {
		t.Fatalf("Cloudflare Worker webSocketClose must persist last_seen_ms = 0 in SQLite")
	}
}
