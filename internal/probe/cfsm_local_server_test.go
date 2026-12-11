package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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

func seedCachedManifestTheme(t *testing.T, cacheDir, themeID string, extraFiles map[string][]byte) {
	t.Helper()
	if strings.EqualFold(themeID, cfsmOfficialDefaultThemeID) {
		dir, err := officialDefaultCacheDir(cacheDir)
		if err != nil {
			t.Fatalf("officialDefaultCacheDir: %v", err)
		}
		files := map[string][]byte{
			"index.html":               []byte(`<!doctype html><html><head><title>Official</title><link rel="stylesheet" href="/static/index-bpukd00e.css"><script type="module" src="/static/index-Be3Uayyy.js"></script></head><body><div id="app"></div></body></html>`),
			"static/index-bpukd00e.css": []byte(`@import"https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;600;700&display=swap";@property --ring-value{syntax:"<number>";}body{color:#fff}`),
			"static/index-Be3Uayyy.js": []byte(`console.log("official");`),
		}
		for k, v := range extraFiles {
			files[k] = v
		}
		relList := make([]string, 0, len(files))
		for rel, body := range files {
			absPath, cleanRel, ok := resolveSafeCacheFilePath(dir, rel)
			if !ok {
				t.Fatalf("resolveSafeCacheFilePath(%s): invalid", rel)
			}
			if err := writeAtomicCacheFile(absPath, body); err != nil {
				t.Fatalf("writeAtomicCacheFile(%s): %v", rel, err)
			}
			relList = append(relList, cleanRel)
		}
		recordOfficialDefaultMetaFiles(cacheDir, "https://official.example.test", relList)
		return
	}

	m, ok := findManifestThemeByIDOrURL(themeID, "")
	if !ok || strings.TrimSpace(m.ThemeURL) == "" {
		t.Fatalf("seedCachedManifestTheme: unknown manifest theme %q", themeID)
	}
	dir, rawBase, err := themeCacheDirForURL(cacheDir, m.ThemeURL)
	if err != nil {
		t.Fatalf("themeCacheDirForURL(%s): %v", themeID, err)
	}
	files := map[string][]byte{
		"index.html":    []byte(fmt.Sprintf(`<!doctype html><html><head><title>%s</title><link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Inter:wght@400;600&display=swap"><script src="./assets/app.js"></script></head><body><div id="app">%s</div></body></html>`, m.Name, m.ID)),
		"assets/app.js": []byte(fmt.Sprintf(`window.__CFSM_THEME=%q;`, m.ID)),
	}
	for k, v := range extraFiles {
		files[k] = v
	}
	relList := make([]string, 0, len(files))
	for rel, body := range files {
		absPath, cleanRel, ok := resolveSafeCacheFilePath(dir, rel)
		if !ok {
			t.Fatalf("resolveSafeCacheFilePath(%s): invalid", rel)
		}
		if err := writeAtomicCacheFile(absPath, body); err != nil {
			t.Fatalf("writeAtomicCacheFile(%s): %v", rel, err)
		}
		relList = append(relList, cleanRel)
	}
	recordCachedThemeMetaFiles(cacheDir, m.ID, m.ThemeURL, rawBase, relList)
}

func TestCFSMLocalServer_BundledThemes_And_Security(t *testing.T) {
	srv, _, cfgMgr, _, _, _, cacheDir := newTestLocalServer(t)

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
	if info.ActiveThemeID != "sao" || info.ThemeSource != "bundled" {
		t.Fatalf("expected sao/bundled default, got id=%q src=%q", info.ActiveThemeID, info.ThemeSource)
	}
	if len(info.BundledThemes) != 1 || info.BundledThemes[0] != "sao" {
		t.Fatalf("expected only sao bundled, got %d (%+v)", len(info.BundledThemes), info.BundledThemes)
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
	if !strings.Contains(string(adminBody), "__rh_cfsm_user_gesture_at") || !strings.Contains(string(adminBody), "rh-cfsm-admin-redirect-blocked") {
		t.Fatalf("GET /admin must gate settings jump behind in-iframe user gesture and report blocked auto-redirects: %s", string(adminBody))
	}
	if strings.Contains(string(adminBody), info.Token) || strings.Contains(string(adminBody), cfsmTokenQueryName) {
		t.Fatalf("unauthenticated /admin leaked session token: %s", string(adminBody))
	}
	if !strings.Contains(html, "input instanceof URL") || !strings.Contains(html, "XMLHttpRequest") || !strings.Contains(html, "ensureStorage") {
		t.Fatalf("head shim missing URL/XHR/storage hardening to prevent spurious 401 -> /admin redirects")
	}

	// Switch across bundled default (sao), cached on-demand themes, and legacy aliases.
	for _, id := range []string{"luminaplus", "emerald", "crt", "horizon", "official-default"} {
		seedCachedManifestTheme(t, cacheDir, id, nil)
	}
	ctx := context.Background()
	assetRe := regexp.MustCompile(`(?:src|href)=["'](/assets/[^"']+)["']`)

	for _, tc := range []struct {
		reqID      string
		wantID     string
		wantSource string
	}{
		{"sao", "sao", "bundled"},
		{"routehelm", "sao", "bundled"},
		{"luminaplus", "luminaplus", "cached"},
		{"atlas", "emerald", "cached"},
		{"crt", "crt", "cached"},
		{"horizon", "horizon", "cached"},
		{"official", "official-default", "cached"},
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

func TestCFSMLocalServer_LoadOptimizations_FontStrip_Prefetch_And_CacheHeaders(t *testing.T) {
	srv, hm, _, _, _, _, cacheDir := newTestLocalServer(t)
	ctx := context.Background()
	seedCachedManifestTheme(t, cacheDir, "horizon", nil)
	seedCachedManifestTheme(t, cacheDir, "official-default", nil)

	// 1. Switch to horizon (whose cached HTML contains Google Fonts <link> tags + unhashed /assets/app.js).
	res, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "horizon"})
	if err != nil {
		t.Fatalf("SetLocalCFSMTheme(horizon): %v", err)
	}
	rIdx, idxBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.IframeURL, "", nil)
	if rIdx.StatusCode != http.StatusOK {
		t.Fatalf("GET horizon index status=%d", rIdx.StatusCode)
	}
	htmlStr := string(idxBody)
	if strings.Contains(strings.ToLower(htmlStr), "fonts.googleapis.com") || strings.Contains(strings.ToLower(htmlStr), "fonts.gstatic.com") {
		t.Fatalf("expected external Google Fonts <link> tags to be stripped from horizon HTML")
	}
	if strings.Contains(htmlStr, "--rh-") {
		t.Fatalf("RouteHelm global CSS variables must never be injected into CFSM HTML")
	}
	if !strings.Contains(htmlStr, "'/api/config'") || !strings.Contains(htmlStr, "'/api/servers'") {
		t.Fatalf("expected non-blocking in-head prefetch shim for /api/config and /api/servers")
	}

	// 2. Shared CSS used by official-default must cleanly strip the full CSS2 @import (including
	// semicolons in wght@400;500;600;700) without leaving stray quotes or truncating tokens.
	rCSS, cssBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/static/index-bpukd00e.css", "", nil)
	if rCSS.StatusCode != http.StatusOK || len(cssBody) == 0 {
		t.Fatalf("GET /static/index-bpukd00e.css status=%d len=%d", rCSS.StatusCode, len(cssBody))
	}
	cssStr := string(cssBody)
	if strings.Contains(strings.ToLower(cssStr), "fonts.googleapis.com") ||
		strings.Contains(cssStr, "display=swap") ||
		strings.Contains(cssStr, "500;600") {
		t.Fatalf("expected full Google Fonts CSS2 @import to be cleanly stripped, got prefix: %q", cssStr[:min(120, len(cssStr))])
	}
	if !strings.HasPrefix(cssStr, "@property --ring-value") {
		t.Fatalf("expected sanitized official-default CSS to start cleanly with @property --ring-value, got prefix: %q", cssStr[:min(120, len(cssStr))])
	}

	// Verify all CSS @import syntax variants (quoted, single-quoted, url("..."), url('...'), unquoted url(...) with ';').
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{
			name: "minified double-quoted css2 with semicolons",
			in:   `@import"https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;600;700&display=swap";@property --ring-value{syntax:"<number>";}`,
			want: `@property --ring-value{syntax:"<number>";}`,
		},
		{
			name: "url double-quoted with semicolons",
			in:   `@import url("https://fonts.googleapis.com/css2?family=Inter:wght@400;600;700&display=swap");body{color:#111}`,
			want: `body{color:#111}`,
		},
		{
			name: "url single-quoted with semicolons",
			in:   `@import url('https://fonts.googleapis.com/css2?family=Inter:wght@400;600&display=swap');body{color:#222}`,
			want: `body{color:#222}`,
		},
		{
			name: "url unquoted with semicolons",
			in:   `@import url(https://fonts.googleapis.com/css2?family=Inter:wght@400;600&display=swap);body{color:#333}`,
			want: `body{color:#333}`,
		},
		{
			name: "single-quoted gstatic preserves local import",
			in:   `@import 'https://fonts.gstatic.com/s/test.css';@import url("/assets/local.css");body{margin:0}`,
			want: `@import url("/assets/local.css");body{margin:0}`,
		},
	} {
		got := string(sanitizeLocalCSSBytes("", []byte(tc.in), "text/css; charset=utf-8"))
		if got != tc.want {
			t.Fatalf("sanitizeLocalCSSBytes(%s): got %q, want %q", tc.name, got, tc.want)
		}
	}

	// 3. Unhashed theme assets (/assets/app.js) must return Cache-Control: no-cache + strong ETag
	// and support 304 Not Modified; hashed assets must keep long-lived public cache.
	rApp, appBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/assets/app.js", "", nil)
	if rApp.StatusCode != http.StatusOK || len(appBody) == 0 {
		t.Fatalf("GET /assets/app.js status=%d len=%d", rApp.StatusCode, len(appBody))
	}
	if gotCC := rApp.Header.Get("Cache-Control"); gotCC != "no-cache" {
		t.Fatalf("expected Cache-Control: no-cache for unhashed /assets/app.js, got %q", gotCC)
	}
	etag1 := rApp.Header.Get("ETag")
	if etag1 == "" {
		t.Fatalf("expected ETag header on unhashed /assets/app.js")
	}
	req304, _ := http.NewRequest(http.MethodGet, res.Info.BaseURL+"/assets/app.js", nil)
	req304.Header.Set("If-None-Match", etag1)
	resp304, err := http.DefaultClient.Do(req304)
	if err != nil {
		t.Fatalf("If-None-Match request failed: %v", err)
	}
	resp304.Body.Close()
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified when ETag matches, got %d", resp304.StatusCode)
	}

	// Switch to bundled sao and verify a content-hashed asset preserves public max-age=3600.
	resSao, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "sao"})
	if err != nil {
		t.Fatalf("SetLocalCFSMTheme(sao): %v", err)
	}
	rHashed, _ := doCFSMJSONRequest(t, http.MethodGet, resSao.Info.BaseURL+"/assets/charts-CnsZ1jie.css", "", nil)
	if rHashed.StatusCode != http.StatusOK {
		t.Fatalf("GET hashed sao CSS status=%d", rHashed.StatusCode)
	}
	if gotCC := rHashed.Header.Get("Cache-Control"); gotCC != "public, max-age=3600" {
		t.Fatalf("expected public max-age=3600 for hashed asset, got %q", gotCC)
	}

	// 4. Switching between two custom themes sharing unhashed /assets/app.js must bust ETag and
	// never serve Theme A's script when Theme B is active.
	mux := http.NewServeMux()
	mux.HandleFunc("/theme-a/index.html", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!doctype html><html><head><script src="assets/app.js"></script></head><body>A</body></html>`))
	})
	mux.HandleFunc("/theme-a/assets/app.js", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`window.__THEME="A";`))
	})
	mux.HandleFunc("/theme-b/index.html", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!doctype html><html><head><script src="assets/app.js"></script></head><body>B</body></html>`))
	})
	mux.HandleFunc("/theme-b/assets/app.js", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`window.__THEME="B";`))
	})
	mockSrv := httptest.NewServer(mux)
	defer mockSrv.Close()

	resA, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "custom", ThemeURL: mockSrv.URL + "/theme-a"})
	if err != nil {
		t.Fatalf("SetLocalCFSMTheme(theme-a): %v", err)
	}
	rA, bodyA := doCFSMJSONRequest(t, http.MethodGet, resA.Info.BaseURL+"/assets/app.js", "", nil)
	if rA.StatusCode != http.StatusOK || !strings.Contains(string(bodyA), `window.__THEME="A"`) {
		t.Fatalf("unexpected theme-a app.js: status=%d body=%s", rA.StatusCode, string(bodyA))
	}
	etagA := rA.Header.Get("ETag")

	resB, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "custom", ThemeURL: mockSrv.URL + "/theme-b"})
	if err != nil {
		t.Fatalf("SetLocalCFSMTheme(theme-b): %v", err)
	}
	if resB.Info.Revision <= resA.Info.Revision {
		t.Fatalf("expected revision to increment across custom theme switches (%d -> %d)", resA.Info.Revision, resB.Info.Revision)
	}
	reqB, _ := http.NewRequest(http.MethodGet, resB.Info.BaseURL+"/assets/app.js", nil)
	reqB.Header.Set("If-None-Match", etagA)
	respB, err := http.DefaultClient.Do(reqB)
	if err != nil {
		t.Fatalf("GET theme-b app.js: %v", err)
	}
	bodyB, _ := io.ReadAll(respB.Body)
	respB.Body.Close()
	if respB.StatusCode != http.StatusOK || !strings.Contains(string(bodyB), `window.__THEME="B"`) {
		t.Fatalf("expected fresh 200 Theme B app.js despite Theme A ETag, got status=%d body=%s", respB.StatusCode, string(bodyB))
	}
	if respB.Header.Get("ETag") == etagA {
		t.Fatalf("expected distinct ETag for Theme B app.js")
	}

	// 5. GetThemeMetaSnapshot matches GetMonitorSnapshot without hitting SQLite.
	metaURL, metaTitle := hm.GetThemeMetaSnapshot()
	snap := hm.GetMonitorSnapshot(ctx)
	if metaURL != snap.ActiveThemeURL || metaTitle != snap.SiteTitle {
		t.Fatalf("GetThemeMetaSnapshot (%q, %q) != GetMonitorSnapshot (%q, %q)", metaURL, metaTitle, snap.ActiveThemeURL, snap.SiteTitle)
	}
}

func TestPrefetchRemoteTheme_ParallelDownload_And_BatchedMeta(t *testing.T) {
	_, _, _, _, _, _, cacheDir := newTestLocalServer(t)
	ctx := context.Background()

	const assetCount = 8
	var active atomic.Int32
	var maxConcurrent atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("/parallel-theme/index.html", func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		b.WriteString("<!doctype html><html><head>")
		for i := 0; i < assetCount; i++ {
			fmt.Fprintf(&b, `<script type="module" src="./assets/chunk-%d.js"></script>`, i)
		}
		b.WriteString("</head><body>OK</body></html>")
		_, _ = w.Write([]byte(b.String()))
	})
	for i := 0; i < assetCount; i++ {
		idx := i
		mux.HandleFunc(fmt.Sprintf("/parallel-theme/assets/chunk-%d.js", idx), func(w http.ResponseWriter, r *http.Request) {
			cur := active.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(50 * time.Millisecond)
			active.Add(-1)
			_, _ = fmt.Fprintf(w, "export const chunk = %d;", idx)
		})
	}
	mockSrv := httptest.NewServer(mux)
	defer mockSrv.Close()

	themeURL := mockSrv.URL + "/parallel-theme"
	count, err := prefetchRemoteTheme(ctx, mockSrv.Client(), cacheDir, "parallel-theme", themeURL)
	if err != nil {
		t.Fatalf("prefetchRemoteTheme: %v", err)
	}
	if count != assetCount+1 {
		t.Fatalf("expected %d downloaded files, got %d", assetCount+1, count)
	}
	if maxConcurrent.Load() < 2 {
		t.Fatalf("expected concurrent asset prefetching (peak concurrency >= 2), got %d", maxConcurrent.Load())
	}

	dir, _, err := themeCacheDirForURL(cacheDir, themeURL)
	if err != nil {
		t.Fatalf("themeCacheDirForURL: %v", err)
	}
	rawMeta, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatalf("read meta.json: %v", err)
	}
	var meta cachedThemeMeta
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		t.Fatalf("unmarshal meta.json: %v", err)
	}
	if len(meta.Files) != assetCount+1 {
		t.Fatalf("expected %d recorded files in batched meta.json, got %d (%v)", assetCount+1, len(meta.Files), meta.Files)
	}
}

func TestCFSMLocalServer_ConcurrentThemeSwitch_LatestWins(t *testing.T) {
	srv, _, cfgMgr, _, _, _, _ := newTestLocalServer(t)
	ctx := context.Background()

	fetchStarted := make(chan struct{})
	releaseFetch := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/slow-theme/index.html", func(w http.ResponseWriter, r *http.Request) {
		close(fetchStarted)
		<-releaseFetch
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Slow</title></head><body>Slow</body></html>`))
	})
	mockSrv := httptest.NewServer(mux)
	defer mockSrv.Close()

	slowURL := mockSrv.URL + "/slow-theme"
	type switchOutcome struct {
		res SetLocalCFSMThemeResult
		rev uint64
		err error
	}
	slowDone := make(chan switchOutcome, 1)

	// Click #1: slow remote theme switch starts prefetching.
	go func() {
		res, rev, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{
			ThemeID:  "custom",
			ThemeURL: slowURL,
		})
		slowDone <- switchOutcome{res: res, rev: rev, err: err}
	}()

	select {
	case <-fetchStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for slow remote theme prefetch to start")
	}

	// Click #2: user quickly switches to bundled 'sao' while Click #1 is still downloading.
	saoRes, saoRev, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{
		ThemeID: "sao",
	})
	if err != nil {
		close(releaseFetch)
		t.Fatalf("SetLocalCFSMTheme(sao): %v", err)
	}
	if !saoRes.Applied || saoRev == 0 || saoRes.Info.ActiveThemeID != "sao" {
		close(releaseFetch)
		t.Fatalf("expected sao switch to succeed immediately, got res=%+v rev=%d", saoRes, saoRev)
	}

	// Now let Click #1 finish downloading. It must NOT overwrite config, overrides, or revision.
	close(releaseFetch)
	stale := <-slowDone
	if stale.err != nil {
		t.Fatalf("slow switch unexpected error: %v", stale.err)
	}
	if stale.res.Applied || stale.rev != 0 {
		t.Fatalf("expected superseded slow switch to return Applied=false rev=0, got res=%+v rev=%d", stale.res, stale.rev)
	}
	if stale.res.Info.ActiveThemeID != "sao" {
		t.Fatalf("expected superseded switch info to reflect active sao theme, got %+v", stale.res.Info)
	}

	// Verify persisted config and server state remain on 'sao'.
	ph := cfgMgr.Get().ProbeHub
	if ph.DashboardTheme != "sao" || strings.Contains(ph.LocalThemeURL, "slow-theme") {
		t.Fatalf("persisted config was overwritten by stale theme switch: %+v", ph)
	}
	info, err := srv.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo: %v", err)
	}
	if info.ActiveThemeID != "sao" || info.Revision != saoRes.Info.Revision {
		t.Fatalf("server active theme/revision drifted after superseded switch: got (%s, rev=%d), want (sao, rev=%d)",
			info.ActiveThemeID, info.Revision, saoRes.Info.Revision)
	}
}

func TestCFSMLocalServer_ExcludesUnprobedHosts_KeepsOnlineOfflineAndRemote(t *testing.T) {
	srv, hm, cfgMgr, st, v, _, _ := newTestLocalServer(t)
	ctx := context.Background()

	// Seed 4 SQLite hosts:
	// 1) ssh-only-online: SSH status="online" but NO probe installed -> MUST be excluded!
	// 2) ssh-only-unknown: SSH status="unknown" and NO probe installed -> MUST be excluded!
	// 3) probed-online-01: probe installed & online -> MUST appear (online).
	// 4) probed-offline-01: probe installed & offline -> MUST appear (offline).
	for _, h := range []store.HostRecord{
		{
			ID:       "ssh-only-online",
			Name:     "SSH Only Online",
			Host:     "198.51.100.11",
			Port:     22,
			Username: "root",
			Region:   "Frankfurt, DE",
			Status:   "online",
		},
		{
			ID:       "ssh-only-unknown",
			Name:     "SSH Only Unknown",
			Host:     "198.51.100.12",
			Port:     22,
			Username: "root",
			Region:   "Paris, FR",
			Status:   "unknown",
		},
		{
			ID:       "probed-online-01",
			Name:     "Tokyo Probed Online",
			Host:     "203.0.113.21",
			Port:     22,
			Username: "root",
			Region:   "Tokyo, JP",
			Status:   "online",
		},
		{
			ID:       "probed-offline-01",
			Name:     "Singapore Probed Offline",
			Host:     "203.0.113.22",
			Port:     22,
			Username: "root",
			Region:   "Singapore, SG",
			Status:   "offline",
		},
	} {
		if err := st.UpsertHost(ctx, h); err != nil {
			t.Fatalf("UpsertHost(%s): %v", h.ID, err)
		}
	}

	nowUTC := time.Now().UTC()
	// Seed live online frame for probed-online-01 and cached offline frame for probed-offline-01.
	hm.applyDeltaFrame(ctx, HostTelemetryFrame{
		HostID:     "probed-online-01",
		Online:     true,
		CPUPct:     24.5,
		MemUsedMB:  1024,
		MemTotalMB: 4096,
		NetRxBps:   512000,
		NetTxBps:   256000,
		ReportedAt: nowUTC.Format(time.RFC3339),
	}, "host_update")
	hm.applyDeltaFrame(ctx, HostTelemetryFrame{
		HostID:     "probed-offline-01",
		Online:     false,
		CPUPct:     0,
		MemUsedMB:  512,
		MemTotalMB: 2048,
		// Deliberately use a recent ReportedAt to verify offline timestamp clamping for CFSM themes.
		ReportedAt: nowUTC.Format(time.RFC3339),
	}, "host_offline")

	// Even with remote hub disabled, HubStatus must only count probed hosts (1/2), NEVER unprobed SSH hosts (1/4).
	hubSt := hm.GetHubStatus()
	if hubSt.OnlineHosts != 1 || hubSt.TotalHosts != 2 {
		t.Fatalf("expected HubStatus 1/2 (probed hosts only), got %d/%d", hubSt.OnlineHosts, hubSt.TotalHosts)
	}

	info, err := srv.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo: %v", err)
	}

	// Part A: Local/cached mode (no remote CFSM hub).
	rSrvs, srvsBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/servers", info.Token, nil)
	if rSrvs.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/servers status=%d body=%s", rSrvs.StatusCode, string(srvsBody))
	}
	var docA struct {
		Servers             []map[string]any `json:"servers"`
		LatestReportUpdates []map[string]any `json:"latestReportUpdates"`
		Stats               map[string]any   `json:"stats"`
		RegionStats         map[string]int   `json:"regionStats"`
	}
	if err := json.Unmarshal(srvsBody, &docA); err != nil {
		t.Fatalf("unmarshal /api/servers (Part A): %v", err)
	}
	if len(docA.Servers) != 2 {
		t.Fatalf("Part A: expected exactly 2 monitored servers (excluding unprobed SSH hosts), got %d: %+v", len(docA.Servers), docA.Servers)
	}
	byIDA := make(map[string]map[string]any, len(docA.Servers))
	for _, s := range docA.Servers {
		byIDA[firstCFSMString(s, "id")] = s
	}
	if _, leaked := byIDA["ssh-only-online"]; leaked {
		t.Fatalf("Part A: unprobed host ssh-only-online leaked into /api/servers")
	}
	if _, leaked := byIDA["ssh-only-unknown"]; leaked {
		t.Fatalf("Part A: unprobed host ssh-only-unknown leaked into /api/servers")
	}
	onA := byIDA["probed-online-01"]
	offA := byIDA["probed-offline-01"]
	if onA == nil || onA["is_online"] != true {
		t.Fatalf("Part A: expected probed-online-01 online, got %+v", onA)
	}
	if offA == nil || offA["is_online"] != false {
		t.Fatalf("Part A: expected probed-offline-01 offline, got %+v", offA)
	}
	if lu, ok := cfsmFloat(offA["last_updated"]); !ok || (time.Now().UTC().UnixMilli()-int64(lu)) < cfsmOnlineWindowMs {
		t.Fatalf("Part A: expected offline host last_updated clamped outside online window, got %v", offA["last_updated"])
	}
	if docA.Stats["total"].(float64) != 2 || docA.Stats["online"].(float64) != 1 || docA.Stats["offline"].(float64) != 1 {
		t.Fatalf("Part A: unexpected stats %+v", docA.Stats)
	}
	if docA.RegionStats["JP"] != 1 || docA.RegionStats["SG"] != 1 || docA.RegionStats["DE"] != 0 || docA.RegionStats["FR"] != 0 {
		t.Fatalf("Part A: unexpected regionStats %+v", docA.RegionStats)
	}
	if len(docA.LatestReportUpdates) != 1 || firstCFSMString(docA.LatestReportUpdates[0], "serverId") != "probed-online-01" {
		t.Fatalf("Part A: expected latestReportUpdates for probed-online-01 only, got %+v", docA.LatestReportUpdates)
	}

	// /api/server must return 404 for unprobed SSH hosts and 200 for both online and offline probed hosts.
	for _, unprobedID := range []string{"ssh-only-online", "ssh-only-unknown"} {
		r404, _ := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/server?id="+unprobedID, info.Token, nil)
		if r404.StatusCode != http.StatusNotFound {
			t.Fatalf("Part A: expected 404 for unprobed host %s, got %d", unprobedID, r404.StatusCode)
		}
		rHist, histBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/history/all?id="+unprobedID+"&hours=24", info.Token, nil)
		var rows []map[string]any
		if rHist.StatusCode != http.StatusOK || json.Unmarshal(histBody, &rows) != nil || len(rows) != 0 {
			t.Fatalf("Part A: expected empty history [] for unprobed host %s, got status=%d body=%s", unprobedID, rHist.StatusCode, string(histBody))
		}
	}
	rOffOne, offOneBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/server?id=probed-offline-01", info.Token, nil)
	var offOneDoc map[string]any
	if rOffOne.StatusCode != http.StatusOK || json.Unmarshal(offOneBody, &offOneDoc) != nil || offOneDoc["is_online"] != false {
		t.Fatalf("Part A: expected 200 offline detail for probed-offline-01, got status=%d body=%s", rOffOne.StatusCode, string(offOneBody))
	}

	// Part B: Remote CFSM Hub mode with local probed online, local probed offline, unprobed SSH hosts,
	// plus unbound remote online AND remote offline CFSM servers.
	const apiSecret = "fedcba9876543210fedcba9876543210"
	if _, err := v.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CFSM Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: apiSecret}); err != nil {
		t.Fatalf("store secret: %v", err)
	}
	nowMs := time.Now().UTC().UnixMilli()
	staleMs := nowMs - 10*60*1000
	panelMux := http.NewServeMux()
	panelMux.HandleFunc("/api/servers", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{
					"id":           "srv-probed-on",
					"name":         "Tokyo Probed Online",
					"ip":           "203.0.113.21",
					"region":       "JP",
					"cpu":          31.2,
					"ram_used":     1024,
					"ram_total":    4096,
					"last_updated": nowMs,
				},
				{
					"id":           "srv-probed-off",
					"name":         "Singapore Probed Offline",
					"ip":           "203.0.113.22",
					"region":       "SG",
					"cpu":          0,
					"ram_used":     0,
					"ram_total":    2048,
					"last_updated": staleMs,
				},
				{
					"id":           "srv-remote-on",
					"name":         "Remote Edge HK",
					"ip":           "198.51.100.88",
					"region":       "HK",
					"cpu":          17.5,
					"ram_used":     512,
					"ram_total":    2048,
					"last_updated": nowMs,
				},
				{
					"id":           "srv-remote-off",
					"name":         "Remote Edge US Offline",
					"ip":           "198.51.100.89",
					"region":       "US",
					"cpu":          0,
					"ram_used":     0,
					"ram_total":    1024,
					"last_updated": staleMs,
				},
			},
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

	rSrvsB, srvsBodyB := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/servers", info.Token, nil)
	if rSrvsB.StatusCode != http.StatusOK {
		t.Fatalf("Part B GET /api/servers status=%d body=%s", rSrvsB.StatusCode, string(srvsBodyB))
	}
	var docB struct {
		Servers     []map[string]any `json:"servers"`
		Stats       map[string]any   `json:"stats"`
		RegionStats map[string]int   `json:"regionStats"`
	}
	if err := json.Unmarshal(srvsBodyB, &docB); err != nil {
		t.Fatalf("unmarshal /api/servers (Part B): %v", err)
	}
	if len(docB.Servers) != 4 {
		t.Fatalf("Part B: expected 4 servers (2 local probed + 2 remote CFSM, 0 unprobed SSH), got %d: %+v", len(docB.Servers), docB.Servers)
	}
	byIDB := make(map[string]map[string]any, len(docB.Servers))
	for _, s := range docB.Servers {
		byIDB[firstCFSMString(s, "id")] = s
	}
	if _, leaked := byIDB["ssh-only-online"]; leaked {
		t.Fatalf("Part B: unprobed host ssh-only-online leaked into /api/servers")
	}
	if _, leaked := byIDB["ssh-only-unknown"]; leaked {
		t.Fatalf("Part B: unprobed host ssh-only-unknown leaked into /api/servers")
	}
	for _, tc := range []struct {
		id     string
		online bool
	}{
		{"probed-online-01", true},
		{"probed-offline-01", false},
		{"srv-remote-on", true},
		{"srv-remote-off", false},
	} {
		got := byIDB[tc.id]
		if got == nil || got["is_online"] != tc.online {
			t.Fatalf("Part B: server %s expected is_online=%v, got %+v", tc.id, tc.online, got)
		}
	}
	if docB.Stats["total"].(float64) != 4 || docB.Stats["online"].(float64) != 2 || docB.Stats["offline"].(float64) != 2 {
		t.Fatalf("Part B: unexpected stats %+v", docB.Stats)
	}
	if docB.RegionStats["JP"] != 1 || docB.RegionStats["SG"] != 1 || docB.RegionStats["HK"] != 1 || docB.RegionStats["US"] != 1 || docB.RegionStats["DE"] != 0 || docB.RegionStats["FR"] != 0 {
		t.Fatalf("Part B: unexpected regionStats %+v", docB.RegionStats)
	}

	rUnprobedB, _ := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/server?id=ssh-only-online", info.Token, nil)
	if rUnprobedB.StatusCode != http.StatusNotFound {
		t.Fatalf("Part B: expected 404 for unprobed host ssh-only-online, got %d", rUnprobedB.StatusCode)
	}
	rRemOff, remOffBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/api/server?id=srv-remote-off", info.Token, nil)
	var remOffDoc map[string]any
	if rRemOff.StatusCode != http.StatusOK || json.Unmarshal(remOffBody, &remOffDoc) != nil || remOffDoc["is_online"] != false {
		t.Fatalf("Part B: expected 200 offline detail for srv-remote-off, got status=%d body=%s", rRemOff.StatusCode, string(remOffBody))
	}
}

func newTestLocalServerWithEmitter(t *testing.T, emitFn func(event string, data any)) (*CFSMLocalServer, *HubManager, *config.Manager, *store.Store, *vault.Vault) {
	t.Helper()
	cfgMgr, st, v := setupWave30BTestEnv(t)
	homeDir := t.TempDir()
	cacheDir := filepath.Join(homeDir, "cache")

	hm := NewHubManager(cfgMgr, st, v, nil, emitFn, nil)
	hm.SetCacheDir(cacheDir)
	t.Cleanup(func() { hm.Close() })

	// Pre-seed on-demand themes used by cloud <-> local sync tests so tests run deterministically offline.
	for _, id := range []string{"horizon", "emerald", "crt", "luminaplus", "official-default"} {
		seedCachedManifestTheme(t, cacheDir, id, nil)
	}

	srv := NewCFSMLocalServer(CFSMLocalServerConfig{
		Hub:      hm,
		Config:   cfgMgr,
		Store:    st,
		HomeDir:  homeDir,
		CacheDir: cacheDir,
	})
	t.Cleanup(func() { _ = srv.Close() })
	return srv, hm, cfgMgr, st, v
}

func TestCFSMLocalServer_CloudToLocal_AutoSync_PollApplyAndReset(t *testing.T) {
	var (
		evMu             sync.Mutex
		themeSyncedCount int
		settingsUpdates  int
	)
	srv, hm, cfgMgr, _, v := newTestLocalServerWithEmitter(t, func(event string, data any) {
		evMu.Lock()
		defer evMu.Unlock()
		if event == "probe:telemetry" {
			if ev, ok := data.(ProbeTelemetryEvent); ok && ev.EventType == "theme_synced" {
				themeSyncedCount++
			}
		} else if event == "settings:updated" {
			settingsUpdates++
		}
	})
	ctx := context.Background()

	const (
		apiSecret  = "11223344556677881122334455667788"
		jwtTok     = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.sync1"
		horizonURL = "https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build"
		crtURL     = "https://github.com/huilang-me/CFSM-CRT/tree/dist"
		luminaURL  = "https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist"
	)
	if _, err := v.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CFSM Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: apiSecret}); err != nil {
		t.Fatalf("store secret: %v", err)
	}

	var cloudMu sync.Mutex
	cloudThemeURL := horizonURL
	cloudSiteTitle := "Cloud Grid"
	cloudThemeOpts := map[string]any{"layout": "grid"}

	mux := http.NewServeMux()
	mux.HandleFunc("/admin/api", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["action"] {
		case "login":
			if body["password"] == apiSecret {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "token": jwtTok})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "get_settings":
			if r.Header.Get("Authorization") != "Bearer "+jwtTok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			cloudMu.Lock()
			resp := map[string]any{
				"success": true,
				"settings": map[string]any{
					"theme_url":           cloudThemeURL,
					"site_title":          cloudSiteTitle,
					"theme_options":       cloneAnyMap(cloudThemeOpts),
					"auto_discovery":      "true",
					"is_public":           "true",
					"password_configured": true,
				},
			}
			cloudMu.Unlock()
			_ = json.NewEncoder(w).Encode(resp)
		case "save_settings":
			if r.Header.Get("Authorization") != "Bearer "+jwtTok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if stMap, ok := body["settings"].(map[string]any); ok {
				cloudMu.Lock()
				if u, exists := stMap["theme_url"].(string); exists {
					cloudThemeURL = u
				}
				if title, exists := stMap["site_title"].(string); exists && title != "" {
					cloudSiteTitle = title
				}
				cloudMu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		case "save_theme_options":
			if opts, ok := body["theme_options"].(map[string]any); ok {
				cloudMu.Lock()
				cloudThemeOpts = cloneAnyMap(opts)
				cloudMu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		}
	})
	panelSrv := httptest.NewServer(mux)
	defer panelSrv.Close()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = panelSrv.URL
	hubCfg.APISecretRef = VaultRefCFSMAPISecret
	hubCfg.DefaultThemeURL = luminaURL
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	// Start local server so initial lastServed baseline is established.
	info0, err := srv.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo(0): %v", err)
	}
	rev0 := info0.Revision

	// 1. Cloud poll detects cloud is on Horizon -> local auto-syncs to Horizon + options + site_title.
	if _, ok := hm.syncCloudThemeFromPanel(ctx); !ok {
		t.Fatalf("syncCloudThemeFromPanel(1) returned ok=false")
	}
	info1, err := srv.GetLocalPanelInfo()
	if err != nil {
		t.Fatalf("GetLocalPanelInfo(1): %v", err)
	}
	if info1.ActiveThemeID != "horizon" || info1.SiteTitle != "Cloud Grid" || info1.Revision <= rev0 {
		t.Fatalf("expected Cloud->Local auto-sync to horizon (rev>%d), got %+v", rev0, info1)
	}
	_, cfgBody := doCFSMJSONRequest(t, http.MethodGet, info1.BaseURL+"/api/config", info1.Token, nil)
	var cfgDoc map[string]any
	_ = json.Unmarshal(cfgBody, &cfgDoc)
	if opts, _ := cfgDoc["theme_options"].(map[string]any); opts["layout"] != "grid" {
		t.Fatalf("expected cloud theme_options synced into local /api/config, got %+v", opts)
	}

	// Polling again when cloud hasn't changed must be an idempotent no-op (no revision churn!).
	if _, ok := hm.syncCloudThemeFromPanel(ctx); !ok {
		t.Fatalf("syncCloudThemeFromPanel(noop) returned ok=false")
	}
	infoNoop, _ := srv.GetLocalPanelInfo()
	if infoNoop.Revision != info1.Revision {
		t.Fatalf("expected unchanged cloud poll not to bump revision (%d -> %d)", info1.Revision, infoNoop.Revision)
	}

	// 2. Even when local persisted an explicit dashboardTheme (not "sync"), an external cloud change
	// still auto-syncs into local and persists the synchronized dashboardTheme.
	if _, _, err := cfgMgr.PatchWithRev(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "probeHub.dashboardTheme", Value: "horizon"},
			{Path: "probeHub.localThemeUrl", Value: horizonURL},
		},
	}); err != nil {
		t.Fatalf("patch explicit local theme: %v", err)
	}
	cloudMu.Lock()
	cloudThemeURL = crtURL
	cloudSiteTitle = "CRT Cloud"
	cloudMu.Unlock()

	if _, ok := hm.syncCloudThemeFromPanel(ctx); !ok {
		t.Fatalf("syncCloudThemeFromPanel(2) returned ok=false")
	}
	info2, _ := srv.GetLocalPanelInfo()
	if info2.ActiveThemeID != "crt" || info2.SiteTitle != "CRT Cloud" || info2.Revision <= info1.Revision {
		t.Fatalf("expected Cloud->Local auto-sync to crt, got %+v", info2)
	}
	if got := cfgMgr.Get().ProbeHub.DashboardTheme; got != "crt" {
		t.Fatalf("expected persisted probeHub.dashboardTheme synced to crt, got %q", got)
	}

	// 3. ApplyCFSMTheme resetting cloud to Official Default ("") must immediately sync local to
	// official-default (NOT falling back to DefaultThemeURL=luminaURL!).
	applyRes, err := hm.ApplyCFSMTheme(ctx, ApplyCFSMThemeRequest{
		ThemeURL:  "",
		SiteTitle: "Official Reset",
	})
	if err != nil || !applyRes.OK {
		t.Fatalf("ApplyCFSMTheme(reset): res=%+v err=%v", applyRes, err)
	}
	info3, _ := srv.GetLocalPanelInfo()
	if info3.ActiveThemeID != "official-default" || info3.ActiveThemeURL != "" || info3.SiteTitle != "Official Reset" || info3.Revision <= info2.Revision {
		t.Fatalf("expected immediate official-default sync after ApplyCFSMTheme reset, got %+v", info3)
	}

	// Even in "sync" mode, an explicit Official Default cloud reset must NOT fall back to DefaultThemeURL!
	if _, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "sync"}); err != nil {
		t.Fatalf("SetLocalCFSMTheme(sync): %v", err)
	}
	infoSync, _ := srv.GetLocalPanelInfo()
	if infoSync.ActiveThemeID != "official-default" || infoSync.ActiveThemeURL != "" {
		t.Fatalf("expected sync mode to honor explicit cloud Official Default reset instead of DefaultThemeURL, got %+v", infoSync)
	}

	evMu.Lock()
	gotSynced := themeSyncedCount
	gotSettings := settingsUpdates
	evMu.Unlock()
	if gotSynced < 3 || gotSettings < 1 {
		t.Fatalf("expected >=3 theme_synced events and >=1 settings:updated, got themeSynced=%d settings=%d", gotSynced, gotSettings)
	}
}

func TestCFSMLocalServer_LocalToCloud_AutoSync_RapidSwitchLatestWins_And_NoPingPong(t *testing.T) {
	defer setCFSMLocalPushDebounceForTest(25 * time.Millisecond)()
	defer setCFSMLocalPushGraceForTest(2 * time.Second)()

	srv, hm, cfgMgr, _, v := newTestLocalServerWithEmitter(t, nil)
	ctx := context.Background()

	const (
		apiSecret  = "22334455667788992233445566778899"
		jwtTok     = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.sync2"
		horizonURL = "https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build"
		crtURL     = "https://github.com/huilang-me/CFSM-CRT/tree/dist"
		luminaURL  = "https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist"
	)
	emeraldManifest, ok := findManifestThemeByIDOrURL("emerald", "")
	if !ok || emeraldManifest.ThemeURL == "" {
		t.Fatalf("expected emerald manifest entry with ThemeURL")
	}
	emeraldURL := emeraldManifest.ThemeURL
	if _, err := v.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CFSM Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: apiSecret}); err != nil {
		t.Fatalf("store secret: %v", err)
	}

	var (
		cloudMu          sync.Mutex
		cloudThemeURL    = horizonURL
		savedURLs        []string
		blockGetStarted  chan struct{}
		releaseGet       chan struct{}
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/admin/api", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["action"] {
		case "login":
			if body["password"] == apiSecret {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "token": jwtTok})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "get_settings":
			cloudMu.Lock()
			startedCh := blockGetStarted
			relCh := releaseGet
			blockGetStarted = nil
			curURL := cloudThemeURL
			cloudMu.Unlock()
			if startedCh != nil && relCh != nil {
				close(startedCh)
				<-relCh
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"settings": map[string]any{
					"theme_url":           curURL,
					"site_title":          "Fleet",
					"auto_discovery":      "true",
					"is_public":           "true",
					"password_configured": true,
				},
			})
		case "save_settings":
			if stMap, ok := body["settings"].(map[string]any); ok {
				if u, exists := stMap["theme_url"].(string); exists {
					cloudMu.Lock()
					cloudThemeURL = u
					savedURLs = append(savedURLs, u)
					cloudMu.Unlock()
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		}
	})
	panelSrv := httptest.NewServer(mux)
	defer panelSrv.Close()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = panelSrv.URL
	hubCfg.APISecretRef = VaultRefCFSMAPISecret
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	// 1. Rapid local clicks: horizon -> emerald -> crt. Local switches immediately; ONLY latest (crt) pushes to cloud!
	for _, id := range []string{"horizon", "emerald", "crt"} {
		res, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: id})
		if err != nil || !res.Applied || res.Info.ActiveThemeID != id {
			t.Fatalf("SetLocalCFSMTheme(%s): res=%+v err=%v", id, res, err)
		}
	}

	waitForCloudURL := func(want string) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			cloudMu.Lock()
			got := cloudThemeURL
			cloudMu.Unlock()
			if strings.EqualFold(got, want) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		cloudMu.Lock()
		got := cloudThemeURL
		history := append([]string(nil), savedURLs...)
		cloudMu.Unlock()
		t.Fatalf("timed out waiting for cloud theme_url=%q (got=%q history=%v)", want, got, history)
	}
	waitForCloudURL(crtURL)

	cloudMu.Lock()
	pushedCount := len(savedURLs)
	cloudMu.Unlock()
	if pushedCount != 1 {
		t.Fatalf("expected rapid local switches to coalesce into 1 cloud write (latest wins), got %d: %v", pushedCount, savedURLs)
	}
	// Cached monitor snapshot should also reflect the pushed CRT theme.
	deadlineSnap := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadlineSnap) {
		if strings.EqualFold(hm.GetMonitorSnapshot(ctx).ActiveThemeURL, crtURL) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := hm.GetMonitorSnapshot(ctx).ActiveThemeURL; !strings.EqualFold(got, crtURL) {
		t.Fatalf("expected MonitorSnapshot ActiveThemeURL=%q after local->cloud push, got %q", crtURL, got)
	}

	// Regression check #1: Once local and cloud match (same theme + title), a subsequent matching
	// cloud poll must NOT bump revision or force an unnecessary iframe reload!
	if _, ok := hm.syncCloudThemeFromPanel(ctx); !ok {
		t.Fatalf("syncCloudThemeFromPanel(initial title sync) returned ok=false")
	}
	infoMatchedBefore, _ := srv.GetLocalPanelInfo()
	if _, ok := hm.syncCloudThemeFromPanel(ctx); !ok {
		t.Fatalf("syncCloudThemeFromPanel(matching poll) returned ok=false")
	}
	infoMatchedAfter, _ := srv.GetLocalPanelInfo()
	if infoMatchedAfter.Revision != infoMatchedBefore.Revision {
		t.Fatalf("matching cloud poll spuriously bumped revision (%d -> %d)", infoMatchedBefore.Revision, infoMatchedAfter.Revision)
	}

	// 2. Stale in-flight cloud poll started BEFORE a local click must NEVER revert local!
	// Clear grace so the poll is allowed to start, then block it mid-flight.
	hm.mu.Lock()
	hm.lastLocalPushAt = time.Time{}
	hm.mu.Unlock()

	startedCh := make(chan struct{})
	relCh := make(chan struct{})
	cloudMu.Lock()
	cloudThemeURL = horizonURL // stale theme value that the in-flight poll will return
	blockGetStarted = startedCh
	releaseGet = relCh
	cloudMu.Unlock()

	pollDone := make(chan bool, 1)
	go func() {
		_, ok := hm.syncCloudThemeFromPanel(ctx)
		pollDone <- ok
	}()

	select {
	case <-startedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for stale cloud poll to start")
	}

	// User switches locally to luminaplus while the stale poll is still in-flight!
	resLum, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "luminaplus"})
	if err != nil || !resLum.Applied || resLum.Info.ActiveThemeID != "luminaplus" {
		close(relCh)
		t.Fatalf("SetLocalCFSMTheme(luminaplus): res=%+v err=%v", resLum, err)
	}

	// Release the stale poll returning horizonURL -> must be discarded!
	close(relCh)
	if ok := <-pollDone; ok {
		t.Fatalf("expected superseded in-flight cloud poll to be discarded (ok=false)")
	}
	waitForCloudURL(luminaURL)

	infoAfter, _ := srv.GetLocalPanelInfo()
	if infoAfter.ActiveThemeID != "luminaplus" {
		t.Fatalf("stale in-flight cloud poll reverted local theme to %q (want luminaplus)", infoAfter.ActiveThemeID)
	}

	// 3. Stale poll immediately after push (inside grace window) must ALSO not revert local.
	cloudMu.Lock()
	cloudThemeURL = horizonURL
	cloudMu.Unlock()
	if ok := func() bool { _, ok := hm.syncCloudThemeFromPanel(ctx); return ok }(); ok {
		t.Fatalf("expected conflicting cloud poll during grace window to be suppressed")
	}
	infoGrace, _ := srv.GetLocalPanelInfo()
	if infoGrace.ActiveThemeID != "luminaplus" {
		t.Fatalf("grace-window poll reverted local theme to %q", infoGrace.ActiveThemeID)
	}

	// 4. Once grace expires, a genuine later cloud change (emerald) auto-syncs back into local!
	hm.mu.Lock()
	hm.lastLocalPushAt = time.Now().Add(-10 * time.Second)
	hm.mu.Unlock()
	cloudMu.Lock()
	cloudThemeURL = emeraldURL
	cloudMu.Unlock()
	if _, ok := hm.syncCloudThemeFromPanel(ctx); !ok {
		t.Fatalf("expected post-grace genuine cloud change to sync")
	}
	infoPostGrace, _ := srv.GetLocalPanelInfo()
	if infoPostGrace.ActiveThemeID != "emerald" {
		t.Fatalf("expected post-grace cloud change to auto-sync local to emerald, got %q", infoPostGrace.ActiveThemeID)
	}

	// 5. Regression check #3: Switching locally and then explicitly clicking "sync" within the
	// 2s grace window must clear local-push grace and immediately pull the cloud theme!
	resQuick, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "crt"})
	if err != nil || !resQuick.Applied {
		t.Fatalf("SetLocalCFSMTheme(crt before sync): res=%+v err=%v", resQuick, err)
	}
	cloudMu.Lock()
	cloudThemeURL = emeraldURL
	cloudMu.Unlock()
	if _, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "sync"}); err != nil {
		t.Fatalf("SetLocalCFSMTheme(sync within grace): %v", err)
	}
	deadlineSync := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadlineSync) {
		if infoNow, _ := srv.GetLocalPanelInfo(); infoNow.ActiveThemeID == "emerald" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if infoNow, _ := srv.GetLocalPanelInfo(); infoNow.ActiveThemeID != "emerald" {
		t.Fatalf("expected explicit sync within grace window to pull cloud emerald immediately, got %+v", infoNow)
	}
}

func TestCFSMLocalServer_LocalToCloud_InFlightSlowPushSerialized_LatestWins(t *testing.T) {
	defer setCFSMLocalPushDebounceForTest(5 * time.Millisecond)()
	defer setCFSMLocalPushGraceForTest(2 * time.Second)()

	srv, _, cfgMgr, _, v := newTestLocalServerWithEmitter(t, nil)
	ctx := context.Background()

	const (
		apiSecret  = "44556677889900114455667788990011"
		jwtTok     = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.sync4"
		horizonURL = "https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build"
		crtURL     = "https://github.com/huilang-me/CFSM-CRT/tree/dist"
	)
	if _, err := v.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CFSM Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: apiSecret}); err != nil {
		t.Fatalf("store secret: %v", err)
	}

	firstSaveEntered := make(chan struct{})
	releaseFirstSave := make(chan struct{})
	var (
		mu              sync.Mutex
		firstSaveHeld   bool
		cloudThemeURL   string
		saveOrder       []string
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/admin/api", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["action"] {
		case "login":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "token": jwtTok})
		case "get_settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "settings": map[string]any{"password_configured": true}})
		case "save_settings":
			u := ""
			if stMap, ok := body["settings"].(map[string]any); ok {
				u, _ = stMap["theme_url"].(string)
			}
			hold := false
			mu.Lock()
			if !firstSaveHeld && strings.EqualFold(u, horizonURL) {
				firstSaveHeld = true
				hold = true
			}
			mu.Unlock()
			if hold {
				close(firstSaveEntered)
				// Simulate a remote server that takes time to commit Click #1 even if client cancels.
				<-releaseFirstSave
			}
			mu.Lock()
			cloudThemeURL = u
			saveOrder = append(saveOrder, u)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		}
	})
	panelSrv := httptest.NewServer(mux)
	defer panelSrv.Close()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = panelSrv.URL
	hubCfg.APISecretRef = VaultRefCFSMAPISecret
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	// Click #1: Horizon gets past the 5ms debounce and enters remote save_settings.
	if _, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "horizon"}); err != nil {
		t.Fatalf("SetLocalCFSMTheme(horizon): %v", err)
	}
	select {
	case <-firstSaveEntered:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for Click #1 save_settings to start")
	}

	// Click #2: User switches to CRT while Click #1 is already mid-HTTP on the remote panel.
	if _, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "crt"}); err != nil {
		close(releaseFirstSave)
		t.Fatalf("SetLocalCFSMTheme(crt): %v", err)
	}
	// Let Click #1's remote handler finish slowly after Click #2 was already queued.
	time.Sleep(40 * time.Millisecond)
	close(releaseFirstSave)

	// Because cloudPushExecMu serializes remote writes, Click #2 (crt) MUST land LAST and win!
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := cloudThemeURL
		mu.Unlock()
		if strings.EqualFold(got, crtURL) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	got := cloudThemeURL
	order := append([]string(nil), saveOrder...)
	mu.Unlock()
	t.Fatalf("expected Click #2 (crt) to land last on remote panel after serialized slow Click #1, got final=%q order=%v", got, order)
}

func TestCFSMLocalServer_LocalToCloud_OfflineReadOnlyFallback_And_OptionsSync(t *testing.T) {
	defer setCFSMLocalPushDebounceForTest(10 * time.Millisecond)()

	srv, hm, cfgMgr, _, v := newTestLocalServerWithEmitter(t, nil)
	ctx := context.Background()

	const (
		apiSecret = "33445566778899003344556677889900"
		jwtTok    = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.sync3"
	)

	var (
		mu             sync.Mutex
		failAdmin      = false
		adminHits      int
		themeCatalogHits int
		savedCloudOpts map[string]any
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/theme", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		themeCatalogHits++
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema": 1,
			"themes": []map[string]any{
				{
					"id":     "horizon",
					"title":  "Horizon",
					"author": "akasls",
					"url":    "https://github.com/akasls/Horizon-CF-Server-Monitor",
					"branch": "build",
				},
			},
		})
	})
	mux.HandleFunc("/admin/api", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		adminHits++
		shouldFail := failAdmin
		mu.Unlock()
		if shouldFail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["action"] {
		case "login":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "token": jwtTok})
		case "get_settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "settings": map[string]any{"password_configured": true}})
		case "save_settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		case "save_theme_options":
			if opts, ok := body["theme_options"].(map[string]any); ok {
				mu.Lock()
				savedCloudOpts = cloneAnyMap(opts)
				mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		}
	})
	panelSrv := httptest.NewServer(mux)
	defer panelSrv.Close()

	// 1. Read-only hub (no APISecretRef): local switch succeeds immediately with zero admin writes.
	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = panelSrv.URL
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev(readonly): %v", err)
	}
	resRO, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "crt"})
	if err != nil || !resRO.Applied || resRO.Info.ActiveThemeID != "crt" {
		t.Fatalf("readonly SetLocalCFSMTheme(crt): res=%+v err=%v", resRO, err)
	}
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	hitsRO := adminHits
	mu.Unlock()
	if hitsRO != 0 {
		t.Fatalf("expected 0 /admin/api calls when APISecretRef is unset, got %d", hitsRO)
	}

	// 2. Cloud offline/503 with APISecretRef configured: local switch still succeeds immediately and never reverts.
	if _, err := v.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CFSM Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: apiSecret}); err != nil {
		t.Fatalf("store secret: %v", err)
	}
	hubCfg.APISecretRef = VaultRefCFSMAPISecret
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev(writable): %v", err)
	}
	mu.Lock()
	failAdmin = true
	mu.Unlock()

	resOff, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "horizon"})
	if err != nil || !resOff.Applied || resOff.Info.ActiveThemeID != "horizon" {
		t.Fatalf("offline-cloud SetLocalCFSMTheme(horizon): res=%+v err=%v", resOff, err)
	}
	time.Sleep(50 * time.Millisecond)
	infoOff, _ := srv.GetLocalPanelInfo()
	if infoOff.ActiveThemeID != "horizon" {
		t.Fatalf("offline cloud push failure must not revert local theme, got %q", infoOff.ActiveThemeID)
	}

	// 3. When cloud recovers, saving local /api/theme_options auto-syncs options to cloud asynchronously.
	mu.Lock()
	failAdmin = false
	mu.Unlock()
	rOpt, _ := doCFSMJSONRequest(t, http.MethodPost, infoOff.BaseURL+"/api/theme_options", infoOff.Token, map[string]any{
		"theme_options": map[string]any{"compact": true, "accent": "emerald"},
	})
	if rOpt.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/theme_options status=%d", rOpt.StatusCode)
	}
	deadline := time.Now().Add(3 * time.Second)
	syncedOpts := false
	for time.Now().Before(deadline) {
		mu.Lock()
		got := savedCloudOpts
		mu.Unlock()
		if got != nil && got["compact"] == true && got["accent"] == "emerald" {
			syncedOpts = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !syncedOpts {
		mu.Lock()
		got := savedCloudOpts
		mu.Unlock()
		t.Fatalf("expected local POST /api/theme_options to auto-sync to cloud, got %+v", got)
	}

	// Regression check #4: pushing theme_options must NOT stamp cachedThemesAt and block
	// ListCFSMThemes from fetching the remote catalog!
	if _, err := hm.ListCFSMThemes(ctx); err != nil {
		t.Fatalf("ListCFSMThemes after options sync: %v", err)
	}
	mu.Lock()
	catHits := themeCatalogHits
	mu.Unlock()
	if catHits < 1 {
		t.Fatalf("expected ListCFSMThemes to fetch remote /theme catalog after options push (hits=%d)", catHits)
	}
}

type rewriteHostRoundTripper struct {
	targetBase *url.URL
	inner      http.RoundTripper
}

func (rt *rewriteHostRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	cp := req.Clone(req.Context())
	cp.URL.Scheme = rt.targetBase.Scheme
	cp.URL.Host = rt.targetBase.Host
	cp.Host = rt.targetBase.Host
	return rt.inner.RoundTrip(cp)
}

type alwaysFailRoundTripper struct{}

func (alwaysFailRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("simulated offline network failure")
}

func TestCFSMLocalServer_OfficialDefault_DynamicDownload_And_DiskCache(t *testing.T) {
	ctx := context.Background()

	t.Run("downloads built dashboard, lazy static chunks, and on-demand public files, then serves offline", func(t *testing.T) {
		cfgMgr, st, v := setupWave30BTestEnv(t)
		homeDir := t.TempDir()
		cacheDir := filepath.Join(homeDir, "cache")

		var htmlHits, jsHits, lazyHits, filesHits atomic.Int32
		mux := http.NewServeMux()
		mux.HandleFunc("/dashboard.html", func(w http.ResponseWriter, r *http.Request) {
			htmlHits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Official Panel</title><meta name="apiBase" content="https://mock.invalid"><script type="module" src="./static/index-abc12345.js"></script><link rel="stylesheet" href="./static/index-11223344.css"><style>body{background-image:url('https://cdn.nodeimage.com/demo.webp') !important;}</style></head><body><div id="app"></div><script>(function(){window.__CF$cv$params={r:'abc'};var u='/cdn-cgi/challenge-platform/scripts/jsd/main.js';})();</script></body></html>`))
		})
		mux.HandleFunc("/static/index-abc12345.js", func(w http.ResponseWriter, r *http.Request) {
			jsHits.Add(1)
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`import("./Dashboard-def67890.js");console.log("official-entry");`))
		})
		mux.HandleFunc("/static/index-11223344.css", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`@import"https://fonts.googleapis.com/css2?family=Inter:wght@400;600&display=swap";body{background:#111}`))
		})
		mux.HandleFunc("/static/Dashboard-def67890.js", func(w http.ResponseWriter, r *http.Request) {
			lazyHits.Add(1)
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`export const dashboardReady = true;`))
		})
		mux.HandleFunc("/files/world.zh.json", func(w http.ResponseWriter, r *http.Request) {
			filesHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"FeatureCollection","features":[]}`))
		})
		mockSrv := httptest.NewServer(mux)
		defer mockSrv.Close()

		hm := NewHubManager(cfgMgr, st, v, nil, nil, nil)
		hm.SetCacheDir(cacheDir)
		t.Cleanup(func() { hm.Close() })

		srv := NewCFSMLocalServer(CFSMLocalServerConfig{
			Hub:                    hm,
			Config:                 cfgMgr,
			Store:                  st,
			HomeDir:                homeDir,
			CacheDir:               cacheDir,
			HTTPClient:             mockSrv.Client(),
			OfficialDefaultBaseURL: mockSrv.URL,
			UpstreamPublicBaseURL:  mockSrv.URL,
		})
		t.Cleanup(func() { _ = srv.Close() })

		// Switching to official-default fetches index + static entry + lazy chunk into disk cache.
		res, rev, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "official-default"})
		if err != nil {
			t.Fatalf("SetLocalCFSMTheme(official-default): %v", err)
		}
		if !res.Applied || rev == 0 || res.Info.ActiveThemeID != "official-default" || res.Info.ThemeSource != "cached" {
			t.Fatalf("unexpected official-default switch result: res=%+v rev=%d", res, rev)
		}
		if res.DownloadedFiles < 4 {
			t.Fatalf("expected >=4 downloaded files (html + js + css + lazy chunk), got %d", res.DownloadedFiles)
		}
		if htmlHits.Load() != 1 || jsHits.Load() != 1 || lazyHits.Load() != 1 {
			t.Fatalf("expected single fetch of html/js/lazy chunk, got html=%d js=%d lazy=%d", htmlHits.Load(), jsHits.Load(), lazyHits.Load())
		}

		// Verify /files/world.zh.json fetches on demand and caches cleanly.
		rWorld, worldBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/files/world.zh.json", "", nil)
		if rWorld.StatusCode != http.StatusOK || !strings.Contains(string(worldBody), "FeatureCollection") || filesHits.Load() != 1 {
			t.Fatalf("GET /files/world.zh.json failed: status=%d hits=%d body=%s", rWorld.StatusCode, filesHits.Load(), string(worldBody))
		}

		// Close upstream completely — everything must now serve 100% offline from disk cache!
		mockSrv.Close()

		rIdx, idxBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.IframeURL, "", nil)
		if rIdx.StatusCode != http.StatusOK {
			t.Fatalf("offline GET official-default index failed: status=%d", rIdx.StatusCode)
		}
		htmlStr := string(idxBody)
		if strings.Contains(htmlStr, "__CF$cv$params") || strings.Contains(htmlStr, "cdn.nodeimage.com") {
			t.Fatalf("expected demo wallpaper CSS and Cloudflare challenge script to be stripped: %s", htmlStr)
		}
		if !strings.Contains(htmlStr, `src="/static/index-abc12345.js"`) || !strings.Contains(htmlStr, `<meta name="apiBase" content="">`) {
			t.Fatalf("expected rewritten /static/ asset path and empty apiBase meta: %s", htmlStr)
		}

		rLazy, lazyBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/static/Dashboard-def67890.js", "", nil)
		if rLazy.StatusCode != http.StatusOK || !strings.Contains(string(lazyBody), "dashboardReady") {
			t.Fatalf("offline GET /static/Dashboard-def67890.js failed: status=%d body=%s", rLazy.StatusCode, string(lazyBody))
		}
		rCSS, cssBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/static/index-11223344.css", "", nil)
		if rCSS.StatusCode != http.StatusOK || strings.Contains(string(cssBody), "fonts.googleapis.com") {
			t.Fatalf("offline GET sanitized /static/index-11223344.css failed: status=%d body=%s", rCSS.StatusCode, string(cssBody))
		}
		rWorldCached, _ := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/files/world.zh.json", "", nil)
		if rWorldCached.StatusCode != http.StatusOK {
			t.Fatalf("offline cached GET /files/world.zh.json failed: status=%d", rWorldCached.StatusCode)
		}
	})

	t.Run("rejects unbuilt Vite dev HTML source", func(t *testing.T) {
		if _, err := sanitizeOfficialDefaultRemoteHTML(`<!doctype html><html><body><div id="app"></div><script type="module" src="/src/frontend/main.js"></script></body></html>`); err == nil {
			t.Fatalf("expected Vite dev HTML to be rejected")
		}
	})
}

func TestCFSMLocalServer_CommunityTheme_DynamicDownload_ByManifestID_And_OfflineServe(t *testing.T) {
	cfgMgr, st, v := setupWave30BTestEnv(t)
	homeDir := t.TempDir()
	cacheDir := filepath.Join(homeDir, "cache")

	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/Tokinx/cf-server-monitor-theme-emerald/build/index.html", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Emerald</title><script type="module" src="./assets/emerald-main.js"></script></head><body><div id="app">Emerald Live</div></body></html>`))
	})
	mux.HandleFunc("/Tokinx/cf-server-monitor-theme-emerald/build/assets/emerald-main.js", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/javascript")
		_, _ = w.Write([]byte(`window.__EMERALD_DYNAMIC = true;`))
	})
	mockRawGH := httptest.NewServer(mux)
	defer mockRawGH.Close()

	parsedMock, err := url.Parse(mockRawGH.URL)
	if err != nil {
		t.Fatalf("parse mock URL: %v", err)
	}
	mockClient := &http.Client{
		Transport: &rewriteHostRoundTripper{
			targetBase: parsedMock,
			inner:      mockRawGH.Client().Transport,
		},
	}

	hm := NewHubManager(cfgMgr, st, v, nil, nil, nil)
	hm.SetCacheDir(cacheDir)
	t.Cleanup(func() { hm.Close() })

	srv := NewCFSMLocalServer(CFSMLocalServerConfig{
		Hub:        hm,
		Config:     cfgMgr,
		Store:      st,
		HomeDir:    homeDir,
		CacheDir:   cacheDir,
		HTTPClient: mockClient,
	})
	t.Cleanup(func() { _ = srv.Close() })

	ctx := context.Background()
	res, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "emerald"})
	if err != nil {
		t.Fatalf("SetLocalCFSMTheme(emerald): %v", err)
	}
	if !res.Applied || res.Info.ActiveThemeID != "emerald" || res.Info.ThemeSource != "cached" || res.DownloadedFiles != 2 {
		t.Fatalf("unexpected dynamic emerald switch result: %+v", res)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 upstream fetches, got %d", hits.Load())
	}

	// Shut down upstream mock — cached emerald must still serve cleanly offline.
	mockRawGH.Close()
	rIdx, idxBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.IframeURL, "", nil)
	if rIdx.StatusCode != http.StatusOK || !strings.Contains(string(idxBody), "Emerald Live") {
		t.Fatalf("offline emerald index failed: status=%d body=%s", rIdx.StatusCode, string(idxBody))
	}
	rJS, jsBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/assets/emerald-main.js", "", nil)
	if rJS.StatusCode != http.StatusOK || !strings.Contains(string(jsBody), "__EMERALD_DYNAMIC") {
		t.Fatalf("offline emerald JS failed: status=%d body=%s", rJS.StatusCode, string(jsBody))
	}
}

func TestCFSMLocalServer_OfflineMigrationFallbackToBundledSAO(t *testing.T) {
	assetRe := regexp.MustCompile(`(?:src|href)=["'](/assets/[^"']+)["']`)

	for _, savedTheme := range []string{"official-default", "emerald"} {
		t.Run("saved_"+savedTheme+"_offline_falls_back_to_sao", func(t *testing.T) {
			cfgMgr, st, v := setupWave30BTestEnv(t)
			homeDir := t.TempDir()
			cacheDir := filepath.Join(homeDir, "cache")

			if _, _, err := cfgMgr.PatchWithRev(config.PatchRequest{
				Caller: "user",
				Ops: []config.PatchOp{
					{Path: "probeHub.dashboardTheme", Value: savedTheme},
				},
			}); err != nil {
				t.Fatalf("patch saved theme %s: %v", savedTheme, err)
			}

			hm := NewHubManager(cfgMgr, st, v, nil, nil, nil)
			hm.SetCacheDir(cacheDir)
			t.Cleanup(func() { hm.Close() })

			srv := NewCFSMLocalServer(CFSMLocalServerConfig{
				Hub:                    hm,
				Config:                 cfgMgr,
				Store:                  st,
				HomeDir:                homeDir,
				CacheDir:               cacheDir,
				HTTPClient:             &http.Client{Transport: alwaysFailRoundTripper{}},
				OfficialDefaultBaseURL: "https://offline.example.test",
			})
			t.Cleanup(func() { _ = srv.Close() })

			info, err := srv.GetLocalPanelInfo()
			if err != nil {
				t.Fatalf("GetLocalPanelInfo: %v", err)
			}
			if info.ActiveThemeID != savedTheme || info.ThemeSource != "remote" {
				t.Fatalf("expected uncached saved theme %s/remote, got %s/%s", savedTheme, info.ActiveThemeID, info.ThemeSource)
			}

			// Loading iframe while offline must fall back cleanly to bundled SAO (no blank screen!).
			rIdx, idxBody := doCFSMJSONRequest(t, http.MethodGet, info.IframeURL, "", nil)
			if rIdx.StatusCode != http.StatusOK {
				t.Fatalf("expected 200 fallback index for %s offline, got %d", savedTheme, rIdx.StatusCode)
			}
			if gotFB := rIdx.Header.Get("X-RH-CFSM-Theme-Fallback"); gotFB != "sao" {
				t.Fatalf("expected X-RH-CFSM-Theme-Fallback=sao, got %q", gotFB)
			}
			if gotReq := rIdx.Header.Get("X-RH-CFSM-Requested-Theme"); gotReq != savedTheme {
				t.Fatalf("expected X-RH-CFSM-Requested-Theme=%s, got %q", savedTheme, gotReq)
			}
			htmlStr := string(idxBody)
			if !strings.Contains(htmlStr, "CFSM-Theme-SAO") || !strings.Contains(htmlStr, "rh-cfsm-theme-fallback") {
				t.Fatalf("expected bundled SAO HTML with rh-cfsm-theme-fallback shim")
			}

			// Every /assets/* referenced by fallback SAO HTML MUST load with 200 (zero 404s / blank screen).
			matches := assetRe.FindAllStringSubmatch(htmlStr, -1)
			if len(matches) == 0 {
				t.Fatalf("expected SAO fallback HTML to reference /assets/* files")
			}
			for _, m := range matches {
				assetPath := m[1]
				reqAsset, _ := http.NewRequest(http.MethodGet, info.BaseURL+assetPath, nil)
				reqAsset.Header.Set("Referer", info.IframeURL)
				respAsset, err := http.DefaultClient.Do(reqAsset)
				if err != nil {
					t.Fatalf("GET fallback asset %s: %v", assetPath, err)
				}
				body, _ := io.ReadAll(respAsset.Body)
				respAsset.Body.Close()
				if respAsset.StatusCode != http.StatusOK || len(body) == 0 {
					t.Fatalf("expected 200 non-empty fallback SAO asset %s for saved %s offline, got status=%d len=%d", assetPath, savedTheme, respAsset.StatusCode, len(body))
				}
			}

			// Shared flags & OS icons must also serve offline.
			rFlag, flagBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/flags/jp.svg", "", nil)
			if rFlag.StatusCode != http.StatusOK || len(flagBody) == 0 {
				t.Fatalf("GET /flags/jp.svg offline failed: status=%d", rFlag.StatusCode)
			}
			rOS, osBody := doCFSMJSONRequest(t, http.MethodGet, info.BaseURL+"/os-icons/os-debian.svg", "", nil)
			if rOS.StatusCode != http.StatusOK || len(osBody) == 0 {
				t.Fatalf("GET /os-icons/os-debian.svg offline failed: status=%d", rOS.StatusCode)
			}
		})
	}
}

func TestSanitizedCSSCacheBounded(t *testing.T) {
	css := []byte(`@import url("https://fonts.googleapis.com/css2?family=Inter"); body { color: #111; }`)
	for i := 0; i < maxSanitizedCSSCacheEntries+32; i++ {
		key := fmt.Sprintf("test-bounded-css-%d", i)
		out := sanitizeLocalCSSBytes(key, css, "text/css; charset=utf-8")
		if strings.Contains(string(out), "fonts.googleapis.com") || !strings.Contains(string(out), "body { color: #111; }") {
			t.Fatalf("unexpected sanitized CSS output: %q", string(out))
		}
	}
	sanitizedCSSCacheMu.RLock()
	gotLen := len(sanitizedCSSCache)
	gotOrder := len(sanitizedCSSCacheOrder)
	sanitizedCSSCacheMu.RUnlock()
	if gotLen > maxSanitizedCSSCacheEntries || gotOrder > maxSanitizedCSSCacheEntries {
		t.Fatalf("sanitizedCSSCache exceeded cap %d: map=%d order=%d", maxSanitizedCSSCacheEntries, gotLen, gotOrder)
	}
}

func TestCFSMLocalServer_RemoteCSSCachingAndAllowRemoteFetch(t *testing.T) {
	ctx := context.Background()
	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() { SetAllowLoopbackCFSMForTest(false) })

	cfgMgr, st, v := setupWave30BTestEnv(t)
	homeDir := t.TempDir()
	cacheDir := filepath.Join(homeDir, "cache")

	var staticRemoteHits, filesRemoteHits, mikusRemoteHits atomic.Int32
	rawCSS := []byte(`@import url("https://fonts.googleapis.com/css2?family=JetBrains+Mono"); body { color: #222; }`)
	mux := http.NewServeMux()
	mux.HandleFunc("/dashboard.html", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>Official</title><link rel="stylesheet" href="./static/remote-theme.css"></head><body><div id="app"></div></body></html>`))
	})
	mux.HandleFunc("/static/remote-theme.css", func(w http.ResponseWriter, _ *http.Request) {
		staticRemoteHits.Add(1)
		w.Header().Set("Content-Type", "text/css")
		_, _ = w.Write(rawCSS)
	})
	mux.HandleFunc("/static/uncached-only.css", func(w http.ResponseWriter, _ *http.Request) {
		staticRemoteHits.Add(1)
		w.Header().Set("Content-Type", "text/css")
		_, _ = w.Write(rawCSS)
	})
	mux.HandleFunc("/files/uncached-data.json", func(w http.ResponseWriter, _ *http.Request) {
		filesRemoteHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/mikus/uncached-style.css", func(w http.ResponseWriter, _ *http.Request) {
		mikusRemoteHits.Add(1)
		w.Header().Set("Content-Type", "text/css")
		_, _ = w.Write(rawCSS)
	})
	mockSrv := httptest.NewServer(mux)
	defer mockSrv.Close()

	hm := NewHubManager(cfgMgr, st, v, nil, nil, nil)
	hm.SetCacheDir(cacheDir)
	t.Cleanup(func() { hm.Close() })

	srv := NewCFSMLocalServer(CFSMLocalServerConfig{
		Hub:                    hm,
		Config:                 cfgMgr,
		Store:                  st,
		HomeDir:                homeDir,
		CacheDir:               cacheDir,
		HTTPClient:             mockSrv.Client(),
		OfficialDefaultBaseURL: mockSrv.URL,
		UpstreamPublicBaseURL:  mockSrv.URL,
	})
	t.Cleanup(func() { _ = srv.Close() })

	res, _, err := srv.SetLocalCFSMTheme(ctx, SetLocalCFSMThemeRequest{ThemeID: "official-default"})
	if err != nil {
		t.Fatalf("SetLocalCFSMTheme(official-default): %v", err)
	}

	// 1. Stale theme override (?theme=sao while active is official-default) MUST NOT trigger remote fetch
	// for uncached /static/*, /files/*, or /mikus/* paths.
	staticBefore := staticRemoteHits.Load()
	rStaleStatic, _ := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/static/uncached-only.css?theme=sao", "", nil)
	if rStaleStatic.StatusCode != http.StatusNotFound || staticRemoteHits.Load() != staticBefore {
		t.Fatalf("stale /static/ request triggered remote fetch: status=%d hitsDelta=%d", rStaleStatic.StatusCode, staticRemoteHits.Load()-staticBefore)
	}
	rStaleFiles, _ := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/files/uncached-data.json?theme=sao", "", nil)
	if rStaleFiles.StatusCode != http.StatusNotFound || filesRemoteHits.Load() != 0 {
		t.Fatalf("stale /files/ request triggered remote fetch: status=%d hits=%d", rStaleFiles.StatusCode, filesRemoteHits.Load())
	}
	rStaleMikus, _ := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/mikus/uncached-style.css?theme=sao", "", nil)
	if rStaleMikus.StatusCode != http.StatusNotFound || mikusRemoteHits.Load() != 0 {
		t.Fatalf("stale /mikus/ request triggered remote fetch: status=%d hits=%d", rStaleMikus.StatusCode, mikusRemoteHits.Load())
	}

	// 2. Active theme requests fetch remotely, sanitize external Google Fonts imports, and cache under "remote:..." keys.
	rCSS, cssBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/static/remote-theme.css", "", nil)
	if rCSS.StatusCode != http.StatusOK || strings.Contains(string(cssBody), "fonts.googleapis.com") || !strings.Contains(string(cssBody), "color: #222") {
		t.Fatalf("GET /static/remote-theme.css failed: status=%d body=%q", rCSS.StatusCode, string(cssBody))
	}
	rMiku, mikuBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/mikus/uncached-style.css", "", nil)
	if rMiku.StatusCode != http.StatusOK || strings.Contains(string(mikuBody), "fonts.googleapis.com") || mikusRemoteHits.Load() != 1 {
		t.Fatalf("GET /mikus/uncached-style.css failed: status=%d hits=%d body=%q", rMiku.StatusCode, mikusRemoteHits.Load(), string(mikuBody))
	}

	sanitizedCSSCacheMu.RLock()
	sawOfficialKey := false
	sawUpstreamKey := false
	cacheLen := len(sanitizedCSSCache)
	for k := range sanitizedCSSCache {
		if strings.HasPrefix(k, "remote:official-default:static/remote-theme.css:") {
			sawOfficialKey = true
		}
		if strings.HasPrefix(k, "remote:upstream-shared:mikus/uncached-style.css:") {
			sawUpstreamKey = true
		}
	}
	sanitizedCSSCacheMu.RUnlock()
	if !sawOfficialKey || !sawUpstreamKey {
		t.Fatalf("expected remote CSS cache keys populated: official=%v upstream=%v", sawOfficialKey, sawUpstreamKey)
	}
	if cacheLen > maxSanitizedCSSCacheEntries {
		t.Fatalf("sanitizedCSSCache exceeded cap %d: len=%d", maxSanitizedCSSCacheEntries, cacheLen)
	}

	// 3. Cached /mikus/* serves even with stale theme override & offline upstream (0 extra remote hits).
	mockSrv.Close()
	rMikuCached, mikuCachedBody := doCFSMJSONRequest(t, http.MethodGet, res.Info.BaseURL+"/mikus/uncached-style.css?theme=sao", "", nil)
	if rMikuCached.StatusCode != http.StatusOK || strings.Contains(string(mikuCachedBody), "fonts.googleapis.com") {
		t.Fatalf("cached /mikus/ offline serve failed: status=%d body=%q", rMikuCached.StatusCode, string(mikuCachedBody))
	}
}
