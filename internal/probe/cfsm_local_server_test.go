package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func newTestLocalServer(t *testing.T) (*CFSMLocalServer, *HubManager, *config.Manager, *store.Store, *vault.Vault, string, string) {
	t.Helper()
	cfgMgr, st, v := setupWave30BTestEnv(t)
	homeDir := t.TempDir()
	cacheDir := filepath.Join(homeDir, "cache")

	hm := NewHubManager(cfgMgr, st, v, nil, nil, nil)
	hm.SetCacheDir(cacheDir)
	t.Cleanup(func() { hm.Close() })

	srv := NewCFSMLocalServer(CFSMLocalServerConfig{
		Hub:      hm,
		Config:   cfgMgr,
		Store:    st,
		HomeDir:  homeDir,
		CacheDir: cacheDir,
	})
	t.Cleanup(func() { _ = srv.Close() })
	return srv, hm, cfgMgr, st, v, homeDir, cacheDir
}

func doCFSMJSONRequest(t *testing.T, method, rawURL, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, rawURL, rdr)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(cfsmTokenHeaderName, token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do(%s %s): %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return resp, data
}

func TestCFSMLocalServer_BundledThemes_And_Security(t *testing.T) {
	srv, _, cfgMgr, _, _, _, _ := newTestLocalServer(t)

	info, err := srv.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo: %v", err)
	}
	if !strings.HasPrefix(info.BaseURL, "http://127.0.0.1:") {
		t.Fatalf("expected loopback BaseURL, got %q", info.BaseURL)
	}
	if len(info.Token) != 64 {
		t.Fatalf("expected 64-char session token, got len=%d", len(info.Token))
	}
	if !strings.Contains(info.IframeURL, "rh_tok="+info.Token) {
		t.Fatalf("expected rh_tok in IframeURL, got %q", info.IframeURL)
	}
	if info.ActiveThemeID != "official-default" || info.ThemeSource != "official" {
		t.Fatalf("expected official-default/official, got id=%q src=%q", info.ActiveThemeID, info.ThemeSource)
	}
	if len(info.BundledThemes) != 15 {
		t.Fatalf("expected 15 bundled themes, got %d (%+v)", len(info.BundledThemes), info.BundledThemes)
	}

	// Missing/invalid token must return 401 on protected routes.
	resp, _ := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for GET / without token, got %d", resp.StatusCode)
	}
	resp, _ = doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/servers", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for GET /api/servers without token, got %d", resp.StatusCode)
	}
	resp, _ = doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/config", "wrong-token", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid token, got %d", resp.StatusCode)
	}

	// Non-loopback Host header must be rejected with 403.
	rec := httptest.NewRecorder()
	badHostReq := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	badHostReq.Host = "evil.example.com"
	badHostReq.Header.Set(cfsmTokenHeaderName, info.Token)
	srv.Handler().ServeHTTP(rec, badHostReq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host, got %d", rec.Code)
	}

	// GET / with token serves authentic HTML with shim, no CSP meta, no X-Frame-Options: DENY, no --rh-* CSS overrides.
	resp, htmlBytes := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/?rh_tok="+info.Token, "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for GET /, got %d", resp.StatusCode)
	}
	if strings.EqualFold(resp.Header.Get("X-Frame-Options"), "DENY") {
		t.Fatalf("X-Frame-Options must not be DENY for iframe embedding")
	}
	html := string(htmlBytes)
	if !strings.Contains(html, `<meta name="apiBase" content="">`) {
		t.Fatalf("missing injected apiBase meta")
	}
	if strings.Contains(strings.ToLower(html), `http-equiv="content-security-policy"`) {
		t.Fatalf("CSP meta tag should have been stripped")
	}
	if !strings.Contains(html, "rh-cfsm-open-settings") || !strings.Contains(html, "rh-cfsm-open-external") {
		t.Fatalf("missing postMessage bridge shim in index.html")
	}
	if strings.Contains(html, "--rh-") {
		t.Fatalf("RouteHelm global CSS variables must never be injected into CFSM panel")
	}

	for _, tc := range []struct {
		path string
		ct   string
	}{
		{"/flags/jp.svg", "image/svg+xml"},
		{"/flags/tw.svg", "image/svg+xml"},
		{"/flags/nonexistent-zz.svg", "image/svg+xml"},
		{"/os-icons/debian.svg", "image/svg+xml"},
		{"/os-icons/os-openSUSE.svg", "image/svg+xml"},
		{"/os-icons/openSUSE.svg", "image/svg+xml"},
		{"/os-icons/unknown-distro.svg", "image/svg+xml"},
	} {
		r, body := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+tc.path, "", nil)
		if r.StatusCode != http.StatusOK || !strings.Contains(r.Header.Get("Content-Type"), tc.ct) || len(body) == 0 {
			t.Fatalf("GET %s failed: status=%d ct=%q len=%d", tc.path, r.StatusCode, r.Header.Get("Content-Type"), len(body))
		}
	}
	_, unknownSVG := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/os-icons/os-unknown.svg", "", nil)
	_, openSUSESVG := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/os-icons/os-openSUSE.svg", "", nil)
	if bytes.Equal(unknownSVG, openSUSESVG) {
		t.Fatalf("expected /os-icons/os-openSUSE.svg to resolve exact-case SVG, not os-unknown.svg fallback")
	}

	for _, badPath := range []string{
		"/flags/..%2f..%2fetc/passwd",
		"/os-icons/..%2fsecret",
		"/..%2fetc/passwd",
		"/assets/..%2fsecret.js",
	} {
		recBad := httptest.NewRecorder()
		reqBad := httptest.NewRequest(http.MethodGet, badPath, nil)
		reqBad.Host = "127.0.0.1:8080"
		srv.Handler().ServeHTTP(recBad, reqBad)
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on traversal path %q, got %d", badPath, recBad.Code)
		}
	}

	rTheme, themeBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/theme", "", nil)
	if rTheme.StatusCode != http.StatusOK {
		t.Fatalf("GET /theme status=%d", rTheme.StatusCode)
	}
	var cat struct {
		Schema int              `json:"schema"`
		Themes []map[string]any `json:"themes"`
	}
	if err := json.Unmarshal(themeBody, &cat); err != nil {
		t.Fatalf("unmarshal /theme: %v", err)
	}
	if cat.Schema != 1 || len(cat.Themes) != 18 {
		t.Fatalf("expected schema=1 and 18 community themes, got schema=%d len=%d", cat.Schema, len(cat.Themes))
	}

	rAdmin, adminBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/admin", "", nil)
	if rAdmin.StatusCode != http.StatusOK || !strings.Contains(string(adminBody), "rh-cfsm-open-settings") {
		t.Fatalf("GET /admin unexpected response: status=%d body=%s", rAdmin.StatusCode, string(adminBody))
	}
	if strings.Contains(string(adminBody), info.Token) || strings.Contains(string(adminBody), cfsmTokenQueryName) {
		t.Fatalf("unauthenticated /admin leaked session token: %s", string(adminBody))
	}

	// Switch across bundled themes and legacy aliases.
	ctx := context.Background()
	assetRe := regexp.MustCompile(`(?:src|href)=["'](/assets/[^"']+)["']`)

	for _, tc := range []struct {
		reqID      string
		wantID     string
		wantSource string
	}{
		{"luminaplus", "luminaplus", "bundled"},
		{"atlas", "emerald", "bundled"},
		{"crt", "crt", "bundled"},
		{"horizon", "horizon", "bundled"},
		{"routehelm", "official-default", "official"},
	} {
		res, rev, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: tc.reqID})
		if err != nil {
			t.Fatalf("SetLocalCFSMTheme(%s): %v", tc.reqID, err)
		}
		if !res.Applied || rev == 0 {
			t.Fatalf("expected applied=true rev>0 for %s, got %+v rev=%d", tc.reqID, res, rev)
		}
		if res.Info.ActiveThemeID != tc.wantID || res.Info.ThemeSource != tc.wantSource {
			t.Fatalf("theme %s: want (%s, %s), got (%s, %s)", tc.reqID, tc.wantID, tc.wantSource, res.Info.ActiveThemeID, res.Info.ThemeSource)
		}
		if gotCfg := cfgMgr.Get().ProbeHub.DashboardTheme; gotCfg != tc.wantID {
			t.Fatalf("expected persisted probeHub.dashboardTheme=%q, got %q", tc.wantID, gotCfg)
		}

		rIdx, idxBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.IframeURL, "", nil)
		if rIdx.StatusCode != http.StatusOK || len(idxBody) == 0 {
			t.Fatalf("GET iframeUrl for %s failed: status=%d", tc.wantID, rIdx.StatusCode)
		}
		if m := assetRe.FindSubmatch(idxBody); len(m) == 2 {
			rAsset, assetBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+string(m[1]), "", nil)
			if rAsset.StatusCode != http.StatusOK || len(assetBody) == 0 {
				t.Fatalf("GET %s for theme %s failed: status=%d", string(m[1]), tc.wantID, rAsset.StatusCode)
			}
		}
	}
}

func TestCFSMLocalServer_ThemeOptionsPersistence(t *testing.T) {
	srv, hm, cfgMgr, st, _, homeDir, cacheDir := newTestLocalServer(t)
	info, err := srv.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo: %v", err)
	}

	// Non-object theme_options returns 400 invalidThemeOptionsFormat.
	rBad, badBody := doCFSMJSONRequest(t, http.MethodPost, info.BaseURL+"/api/theme_options", info.Token, map[string]any{
		"theme_options": "not-an-object",
	})
	if rBad.StatusCode != http.StatusBadRequest || !strings.Contains(string(badBody), "invalidThemeOptionsFormat") {
		t.Fatalf("expected 400 invalidThemeOptionsFormat, got status=%d body=%s", rBad.StatusCode, string(badBody))
	}

	// Valid object persists and appears in GET /api/config.
	rOK, okBody := doCFSMJSONRequest(t, http.MethodPost, info.BaseURL+"/api/theme_options", info.Token, map[string]any{
		"theme_options": map[string]any{
			"cardStyle": "compact",
			"showFlags": true,
		},
	})
	if rOK.StatusCode != http.StatusOK || !strings.Contains(string(okBody), `"success":true`) {
		t.Fatalf("POST /api/theme_options failed: status=%d body=%s", rOK.StatusCode, string(okBody))
	}

	rCfg, cfgBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/config", info.Token, nil)
	if rCfg.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/config status=%d", rCfg.StatusCode)
	}
	var cfgDoc map[string]any
	if err := json.Unmarshal(cfgBody, &cfgDoc); err != nil {
		t.Fatalf("unmarshal /api/config: %v", err)
	}
	if cfgDoc["is_public"] != true || cfgDoc["authorization"] != true || cfgDoc["verified"] != true || cfgDoc["turnstile_enabled"] != false {
		t.Fatalf("unexpected /api/config flags: %+v", cfgDoc)
	}
	opts, _ := cfgDoc["theme_options"].(map[string]any)
	if opts["cardStyle"] != "compact" || opts["showFlags"] != true {
		t.Fatalf("expected saved theme_options in /api/config, got %+v", opts)
	}

	// Restart a fresh server on the same homeDir and verify theme_options persisted on disk.
	srv2 := NewCFSMLocalServer(CFSMLocalServerConfig{
		Hub:      hm,
		Config:   cfgMgr,
		Store:    st,
		HomeDir:  homeDir,
		CacheDir: cacheDir,
	})
	defer func() { _ = srv2.Close() }()
	info2, err := srv2.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("srv2.GetLocalPanelInfo: %v", err)
	}
	_, cfgBody2 := doCFSMJSONRequest(t, http.MethodGet, info2.BaseURL+"/api/config", info2.Token, nil)
	var cfgDoc2 map[string]any
	_ = json.Unmarshal(cfgBody2, &cfgDoc2)
	opts2, _ := cfgDoc2["theme_options"].(map[string]any)
	if opts2["cardStyle"] != "compact" {
		t.Fatalf("expected persisted theme_options after restart, got %+v", opts2)
	}

	rCrt, _ := doCFSMJSONRequest(t, http.MethodPost, info2.BaseURL+"/api/theme_options?theme=crt", info2.Token, map[string]any{
		"theme_options": map[string]any{"scanlines": false},
	})
	if rCrt.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/theme_options?theme=crt status=%d", rCrt.StatusCode)
	}
	_, crtCfgBody := doCFSMJSONRequest(t, http.MethodGet, info2.BaseURL+"/api/config?theme=crt", info2.Token, nil)
	var crtCfgDoc map[string]any
	_ = json.Unmarshal(crtCfgBody, &crtCfgDoc)
	crtOpts, _ := crtCfgDoc["theme_options"].(map[string]any)
	if crtOpts["scanlines"] != false || crtOpts["cardStyle"] != nil {
		t.Fatalf("expected theme_options scoped to ?theme=crt, got %+v", crtOpts)
	}
}

func TestCFSMLocalServer_LocalHostFusion_History_And_LiveWS(t *testing.T) {
	srv, hm, _, st, _, _, _ := newTestLocalServer(t)
	ctx := context.Background()

	// Seed a local managed host with zero remote Cloudflare Worker configured.
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:          "jp-local-01",
		Name:        "Tokyo Edge 01",
		Host:        "203.0.113.10",
		Port:        22,
		Username:    "root",
		Region:      "Tokyo, JP",
		Provider:    "Vultr",
		ExpireDate:  "2028-06-30",
		MonthlyBwGB: 1000,
		FactsJSON:   `{"os":"Ubuntu 24.04 LTS","cpuCores":4,"ramTotalMb":4096,"diskTotalGb":80,"diskUsedGb":20}`,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	cpu1, cpu2 := 20.0, 28.5
	rx1, tx1 := int64(500000), int64(250000)
	rx2, tx2 := int64(1048576), int64(524288)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	hm.applyDeltaFrame(ctx, HostTelemetryFrame{
		HostID:       "jp-local-01",
		Online:       true,
		CPUPct:       28.5,
		MemUsedMB:    1536,
		MemTotalMB:   4096,
		DiskUsedPct:  25.0,
		NetRxBps:     1048576,
		NetTxBps:     524288,
		MonthRxBytes: 12_000_000_000,
		MonthTxBytes: 8_000_000_000,
		CarrierRTTMs: CarrierRTTMs{CT: 31, CU: 38, CM: 44},
		LossPct:      0.2,
		ReportedAt:   nowStr,
		Sparkline: []TelemetrySparkPoint{
			{TS: time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339), CT: 30, CU: 37, CM: 43, CPUPct: &cpu1, RxBps: &rx1, TxBps: &tx1},
			{TS: time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339), CT: 31, CU: 38, CM: 44, CPUPct: &cpu2, RxBps: &rx2, TxBps: &tx2},
		},
	}, "host_update")

	info, err := srv.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo: %v", err)
	}

	// GET /api/servers returns fused local host telemetry + stats + regionStats + sysConfig.
	rSrvs, srvsBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/servers", info.Token, nil)
	if rSrvs.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/servers status=%d body=%s", rSrvs.StatusCode, string(srvsBody))
	}
	var srvsDoc struct {
		Servers     []map[string]any `json:"servers"`
		Stats       map[string]any   `json:"stats"`
		RegionStats map[string]int   `json:"regionStats"`
		SysConfig   map[string]any   `json:"sysConfig"`
	}
	if err := json.Unmarshal(srvsBody, &srvsDoc); err != nil {
		t.Fatalf("unmarshal /api/servers: %v", err)
	}
	if len(srvsDoc.Servers) != 1 {
		t.Fatalf("expected 1 fused server, got %d", len(srvsDoc.Servers))
	}
	s0 := srvsDoc.Servers[0]
	if s0["id"] != "jp-local-01" || s0["region"] != "JP" || s0["name"] != "Tokyo Edge 01" {
		t.Fatalf("unexpected fused server metadata: %+v", s0)
	}
	if s0["traffic_limit"] != "1000" {
		t.Fatalf("expected plain numeric GB traffic_limit \"1000\", got %#v", s0["traffic_limit"])
	}
	if srvsDoc.Stats["total"].(float64) != 1 || srvsDoc.Stats["online"].(float64) != 1 || srvsDoc.RegionStats["JP"] != 1 {
		t.Fatalf("unexpected stats/regionStats: stats=%+v reg=%+v", srvsDoc.Stats, srvsDoc.RegionStats)
	}

	// GET /api/server: 400 on missing id, 404 on unknown id, 200 on jp-local-01.
	rMiss, _ := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/server", info.Token, nil)
	if rMiss.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing id, got %d", rMiss.StatusCode)
	}
	r404, _ := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/server?id=unknown-node", info.Token, nil)
	if r404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown id, got %d", r404.StatusCode)
	}
	rOne, oneBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/server?id=jp-local-01", info.Token, nil)
	if rOne.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/server?id=jp-local-01 status=%d", rOne.StatusCode)
	}
	var oneDoc map[string]any
	_ = json.Unmarshal(oneBody, &oneDoc)
	if oneDoc["id"] != "jp-local-01" || oneDoc["latestReportUpdates"] == nil {
		t.Fatalf("unexpected /api/server payload: %+v", oneDoc)
	}

	// GET /api/history/all: local sparkline points + invalid hours rejection.
	rBadH, _ := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/history/all?id=jp-local-01&hours=999", info.Token, nil)
	if rBadH.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for hours=999, got %d", rBadH.StatusCode)
	}
	rHist, histBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/history/all?id=jp-local-01&hours=24", info.Token, nil)
	if rHist.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/history/all status=%d body=%s", rHist.StatusCode, string(histBody))
	}
	var histRows []map[string]any
	if err := json.Unmarshal(histBody, &histRows); err != nil || len(histRows) < 2 {
		t.Fatalf("expected >=2 local history points, err=%v rows=%+v", err, histRows)
	}

	// Real RFC 6455 WebSocket handshake -> hello -> ping/pong -> subscribe -> live batchUpdate push!
	wsURL := strings.Replace(info.BaseURL, "http://", "ws://", 1) + "/api/ws?subscribe=all&rh_tok=" + info.Token
	wsCtx, wsCancel := context.WithTimeout(ctx, 5*time.Second)
	defer wsCancel()
	conn, _, err := websocket.Dial(wsCtx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer conn.CloseNow()

	readWSJSON := func() map[string]any {
		t.Helper()
		_, raw, err := conn.Read(wsCtx)
		if err != nil {
			t.Fatalf("conn.Read: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal ws msg: %v", err)
		}
		return m
	}

	hello := readWSJSON()
	if hello["type"] != "hello" || hello["subscribed"] != "all" {
		t.Fatalf("expected hello frame, got %+v", hello)
	}

	if err := conn.Write(wsCtx, websocket.MessageText, []byte(`{"type":"ping"}`)); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	pong := readWSJSON()
	if pong["type"] != "pong" {
		t.Fatalf("expected pong frame, got %+v", pong)
	}

	if err := conn.Write(wsCtx, websocket.MessageText, []byte(`{"type":"subscribe","scope":"all","ids":["jp-local-01"]}`)); err != nil {
		t.Fatalf("write subscribe: %v", err)
	}
	subAck := readWSJSON()
	if subAck["type"] != "subscribed" || subAck["count"].(float64) != 1 {
		t.Fatalf("expected subscribed ack count=1, got %+v", subAck)
	}

	// Push fresh telemetry update through HubManager -> triggers live WS batchUpdate!
	hm.applyDeltaFrame(ctx, HostTelemetryFrame{
		HostID:       "jp-local-01",
		Online:       true,
		CPUPct:       63.7,
		MemUsedMB:    2048,
		MemTotalMB:   4096,
		NetRxBps:     2097152,
		NetTxBps:     1048576,
		CarrierRTTMs: CarrierRTTMs{CT: 29, CU: 35, CM: 41},
		ReportedAt:   time.Now().UTC().Format(time.RFC3339),
	}, "host_update")

	batch := readWSJSON()
	if batch["type"] != "batchUpdate" {
		t.Fatalf("expected batchUpdate frame, got %+v", batch)
	}
	updates, _ := batch["updates"].([]any)
	if len(updates) != 1 {
		t.Fatalf("expected 1 update in batchUpdate, got %+v", batch)
	}
	u0, _ := updates[0].(map[string]any)
	if u0["serverId"] != "jp-local-01" {
		t.Fatalf("expected serverId jp-local-01, got %+v", u0)
	}
	samples, _ := u0["samples"].([]any)
	sData := samples[0].(map[string]any)["data"].(map[string]any)
	if sData["cpu"].(float64) != 63.7 {
		t.Fatalf("expected cpu=63.7 in batchUpdate, got %+v", sData)
	}
}

func TestCFSMLocalServer_RemoteThemeDiskCache_And_OfflineServe(t *testing.T) {
	srv, _, _, _, _, _, _ := newTestLocalServer(t)
	ctx := context.Background()

	mux := http.NewServeMux()
	mux.HandleFunc("/custom-theme/index.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Remote Theme</title><link rel="stylesheet" href="./assets/theme.css"><script type="module" src="assets/main.js"></script></head><body><div id="app">RemoteOK</div></body></html>`))
	})
	mux.HandleFunc("/custom-theme/assets/theme.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write([]byte(`body{background:#101820;color:#fff}`))
	})
	mux.HandleFunc("/custom-theme/assets/main.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = w.Write([]byte(`console.log("remote-theme-loaded");`))
	})
	mux.HandleFunc("/custom-theme/assets/lazy-chunk.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = w.Write([]byte(`export const lazyChunk = 42;`))
	})
	mockThemeSrv := httptest.NewServer(mux)

	remoteURL := mockThemeSrv.URL + "/custom-theme"
	res, rev, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{
		ThemeID:  "custom",
		ThemeURL: remoteURL,
	})
	if err != nil {
		mockThemeSrv.Close()
		t.Fatalf("SetLocalCFSMTheme(remote): %v", err)
	}
	if !res.Applied || rev == 0 || res.DownloadedFiles < 3 {
		mockThemeSrv.Close()
		t.Fatalf("expected >=3 prefetched files, got res=%+v rev=%d", res, rev)
	}
	if res.Info.ActiveThemeID != "custom" || res.Info.ThemeSource != "cached" || res.Info.ActiveThemeURL != remoteURL {
		mockThemeSrv.Close()
		t.Fatalf("unexpected remote theme info: %+v", res.Info)
	}
	if len(res.Info.CachedThemes) == 0 {
		mockThemeSrv.Close()
		t.Fatalf("expected non-empty CachedThemes list")
	}

	// Trigger on-miss lazy fetch & cache for an asset not referenced in index.html.
	rLazy, lazyBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/assets/lazy-chunk.js", "", nil)
	if rLazy.StatusCode != http.StatusOK || !strings.Contains(string(lazyBody), "lazyChunk") {
		mockThemeSrv.Close()
		t.Fatalf("lazy asset fetch failed: status=%d body=%s", rLazy.StatusCode, string(lazyBody))
	}

	// Shut down upstream server completely -> everything must keep serving offline from disk cache!
	mockThemeSrv.Close()

	rIdx, idxBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.IframeURL, "", nil)
	if rIdx.StatusCode != http.StatusOK || !strings.Contains(string(idxBody), "RemoteOK") {
		t.Fatalf("offline cached index.html failed: status=%d body=%s", rIdx.StatusCode, string(idxBody))
	}
	if !strings.Contains(string(idxBody), `href="/assets/theme.css"`) || !strings.Contains(string(idxBody), `src="/assets/main.js"`) {
		t.Fatalf("expected relative assets/ rewritten to /assets/, got: %s", string(idxBody))
	}
	for _, assetPath := range []string{"/assets/theme.css", "/assets/main.js", "/assets/lazy-chunk.js"} {
		rA, aBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+assetPath, "", nil)
		if rA.StatusCode != http.StatusOK || len(aBody) == 0 {
			t.Fatalf("offline cached %s failed: status=%d", assetPath, rA.StatusCode)
		}
	}

	// Unauthenticated query override must not trigger outbound remote fetches for inactive themes.
	rProbe, _ := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/assets/unactivated.js?theme=pulse", "", nil)
	if rProbe.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unactivated remote theme asset override, got %d", rProbe.StatusCode)
	}
	if _, _, err := parseRemoteCFSMThemeSource("https://evil.example.com/theme"); err == nil {
		t.Fatalf("expected non-github/non-loopback remote theme host to be rejected even under loopback test mode")
	}
}

func TestCFSMLocalServer_RemoteCFSMRawFusion_And_HistoryPassthrough(t *testing.T) {
	srv, hm, cfgMgr, _, v, _, _ := newTestLocalServer(t)
	ctx := context.Background()
	const apiSecret = "0123456789abcdef0123456789abcdef"
	if _, err := v.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CFSM Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: apiSecret}); err != nil {
		t.Fatalf("store secret: %v", err)
	}

	nowMs := time.Now().UTC().UnixMilli()
	panelMux := http.NewServeMux()
	panelMux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{
					"id":             "srv-edge-1",
					"name":           "CF Edge HK",
					"region":         "HK",
					"os":             "Debian 12",
					"cpu":            19.4,
					"cpu_cores":      2,
					"ram_used":       512,
					"ram_total":      2048,
					"disk_used":      5120,
					"disk_total":     40960,
					"net_in_speed":   200000,
					"net_out_speed":  100000,
					"ping_ct":        24.37,
					"loss_ct":        0.12,
					"ping_cu":        33.85,
					"loss_cu":        1.45,
					"boot_time":      "1700000000000",
					"last_updated":   nowMs,
					"group_id":       "asia-hk",
					"custom_cfsm_ok": "preserved",
				},
			},
			"sysConfig": map[string]any{
				"custom_ct_name": "CN-CT",
				"display_mode":   "ring",
			},
		})
	})
	panelMux.HandleFunc("/api/history/all", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") != "srv-edge-1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"timestamp": nowMs - 60000, "cpu": 15.2, "ram_used": 480, "ping_ct": 22.5},
			{"timestamp": nowMs, "cpu": 19.4, "ram_used": 512, "ping_ct": 24.1},
		})
	})
	panelSrv := httptest.NewServer(panelMux)
	defer panelSrv.Close()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = panelSrv.URL
	hubCfg.APISecretRef = VaultRefCFSMAPISecret
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	if _, err := hm.ListPanelServers(ctx); err != nil {
		t.Fatalf("ListPanelServers: %v", err)
	}

	info, err := srv.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo: %v", err)
	}

	// Verify /api/servers preserves upstream native CFSM fields + sysConfig.
	rSrvs, srvsBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/servers", info.Token, nil)
	if rSrvs.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/servers status=%d", rSrvs.StatusCode)
	}
	var srvsDoc struct {
		Servers   []map[string]any `json:"servers"`
		SysConfig map[string]any   `json:"sysConfig"`
	}
	_ = json.Unmarshal(srvsBody, &srvsDoc)
	if len(srvsDoc.Servers) != 1 || srvsDoc.Servers[0]["custom_cfsm_ok"] != "preserved" || srvsDoc.Servers[0]["group_id"] != "asia-hk" {
		t.Fatalf("expected raw upstream CFSM server fields preserved, got %+v", srvsDoc.Servers)
	}
	if srvsDoc.Servers[0]["ping_ct"].(float64) != 24.37 || srvsDoc.Servers[0]["loss_ct"].(float64) != 0.12 || srvsDoc.Servers[0]["loss_cu"].(float64) != 1.45 || srvsDoc.Servers[0]["boot_time"] != "1700000000000" {
		t.Fatalf("expected exact upstream float ping/per-carrier loss/boot_time preserved, got %+v", srvsDoc.Servers[0])
	}
	if srvsDoc.SysConfig["custom_ct_name"] != "CN-CT" {
		t.Fatalf("expected upstream sysConfig merged, got %+v", srvsDoc.SysConfig)
	}

	rHist, histBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/history/all?id=srv-edge-1&hours=6", info.Token, nil)
	if rHist.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/history/all status=%d", rHist.StatusCode)
	}
	var histRows []map[string]any
	if err := json.Unmarshal(histBody, &histRows); err != nil || len(histRows) != 2 || histRows[0]["ping_ct"].(float64) != 22.5 {
		t.Fatalf("expected upstream history passthrough, err=%v rows=%+v", err, histRows)
	}

	// Disabling remote hub and reconnecting must evict ghost upstream servers and sysConfig.
	disabledCfg := config.DefaultProbeHubSettings()
	disabledCfg.Mode = "disabled"
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(disabledCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev(disabled): %v", err)
	}
	hm.Reconnect()

	_, afterSrvsBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/servers", info.Token, nil)
	var afterDoc struct {
		Servers   []map[string]any `json:"servers"`
		SysConfig map[string]any   `json:"sysConfig"`
	}
	_ = json.Unmarshal(afterSrvsBody, &afterDoc)
	if len(afterDoc.Servers) != 0 {
		t.Fatalf("expected 0 ghost servers after disabling remote hub, got %+v", afterDoc.Servers)
	}
	if afterDoc.SysConfig["custom_ct_name"] == "CN-CT" {
		t.Fatalf("expected stale upstream sysConfig cleared after disabling remote hub, got %+v", afterDoc.SysConfig)
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("srv.Close: %v", err)
	}
	if srv.registerWSClient(&cfsmLocalWSClient{sendCh: make(chan []byte, 1)}) {
		t.Fatalf("registerWSClient must reject new clients after Close()")
	}
}
