package probe

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func setupWave30BTestEnv(t *testing.T) (*config.Manager, *store.Store, *vault.Vault) {
	t.Helper()
	SetAllowLoopbackProbeHubForTest(true)
	t.Cleanup(func() { SetAllowLoopbackProbeHubForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "w30b.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	return cfgMgr, st, v
}

func TestWave30BThemeCatalogFallbackAndNormalize(t *testing.T) {
	cfgMgr, st, v := setupWave30BTestEnv(t)
	ctx := context.Background()
	const apiSecret = "0123456789abcdef0123456789abcdef"
	const jwtTok = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.sig"

	if _, err := v.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CFSM Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: apiSecret}); err != nil {
		t.Fatalf("store secret: %v", err)
	}

	var mu sync.Mutex
	panelThemeStatus := http.StatusOK
	githubThemeStatus := http.StatusOK

	panelMux := http.NewServeMux()
	panelMux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"site_title":    "Edge Fleet",
			"theme_options": map[string]any{"accent": "teal"},
		})
	})
	panelMux.HandleFunc("/admin/api", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["action"] {
		case "login":
			if body["username"] == "admin" && body["password"] == apiSecret {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "token": jwtTok})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "get_settings":
			if r.Header.Get("Authorization") != "Bearer "+jwtTok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"settings": map[string]any{
					"theme_url":           "https://github.com/example-org/theme-lumina/tree/dist",
					"site_title":          "Edge Fleet Admin",
					"theme_options":       `{"density":"compact"}`,
					"auto_discovery":      "true",
					"is_public":           "true",
					"password_configured": true,
				},
			})
		}
	})
	panelMux.HandleFunc("/theme", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		stCode := panelThemeStatus
		mu.Unlock()
		if stCode != http.StatusOK {
			w.WriteHeader(stCode)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema": 1,
			"themes": []map[string]any{
				{
					"id":     "lumina-sample",
					"title":  "LuminaSample",
					"author": "example-org",
					"url":    "https://github.com/example-org/theme-lumina",
					"branch": "dist",
					"tags":   []string{"Cards", "Realtime"},
					"description": map[string]any{
						"zh-CN": "清爽卡片主题",
						"en":    "Clean card theme",
					},
				},
			},
		})
	})
	panelSrv := httptest.NewServer(panelMux)
	defer panelSrv.Close()

	ghMux := http.NewServeMux()
	ghMux.HandleFunc("/themes.json", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		stCode := githubThemeStatus
		mu.Unlock()
		if stCode != http.StatusOK {
			w.WriteHeader(stCode)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema": 1,
			"themes": []map[string]any{
				{
					"id":          "gh-crt",
					"title":       "CRT-Mirror",
					"author":      "example-org",
					"url":         "https://github.com/example-org/theme-crt",
					"branch":      "build",
					"description": "Terminal theme",
				},
			},
		})
	})
	ghSrv := httptest.NewServer(ghMux)
	defer ghSrv.Close()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = panelSrv.URL
	hubCfg.APISecretRef = VaultRefCFSMAPISecret
	hubCfg.DefaultThemeURL = "https://github.com/example-org/theme-lumina/tree/dist"
	hubCfg.DashboardLayout = "atlas"
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	deps := &HubDeployDeps{
		Config:          cfgMgr,
		Store:           st,
		Vault:           v,
		ThemeCatalogURL: ghSrv.URL + "/themes.json",
	}

	// 1. Primary: Panel /theme proxy succeeds
	st1, err := ListCFSMThemes(ctx, deps)
	if err != nil {
		t.Fatalf("ListCFSMThemes(panel): %v", err)
	}
	if st1.CatalogSource != "panel" || !st1.CanManage || st1.SiteTitle != "Edge Fleet Admin" {
		t.Fatalf("unexpected panel theme state: %+v", st1)
	}
	if len(st1.Themes) != 2 || !st1.Themes[0].Official || st1.Themes[0].ThemeURL != "" {
		t.Fatalf("expected Official Default prepended, got: %+v", st1.Themes)
	}
	if st1.Themes[1].ThemeURL != "https://github.com/example-org/theme-lumina/tree/dist" || st1.Themes[1].Description != "清爽卡片主题" {
		t.Fatalf("expected normalized GitHub tree themeUrl + localized desc, got: %+v", st1.Themes[1])
	}
	if st1.ActiveThemeName != "LuminaSample" || st1.ThemeOptions["density"] != "compact" {
		t.Fatalf("expected activeThemeName=LuminaSample & themeOptions parsed, got name=%q opts=%+v", st1.ActiveThemeName, st1.ThemeOptions)
	}

	// 2. Fallback 1: Panel /theme returns 502 -> GitHub raw themes.json
	mu.Lock()
	panelThemeStatus = http.StatusBadGateway
	mu.Unlock()
	st2, err := ListCFSMThemes(ctx, deps)
	if err != nil {
		t.Fatalf("ListCFSMThemes(github fallback): %v", err)
	}
	if st2.CatalogSource != "github" || len(st2.Themes) != 2 || st2.Themes[1].ThemeURL != "https://github.com/example-org/theme-crt/tree/build" {
		t.Fatalf("expected github fallback catalog, got: %+v", st2)
	}

	// 3. Fallback 2: Both panel /theme and GitHub fail -> curated offline builtin catalog (5 templates)
	mu.Lock()
	githubThemeStatus = http.StatusServiceUnavailable
	mu.Unlock()
	st3, err := ListCFSMThemes(ctx, deps)
	if err != nil {
		t.Fatalf("ListCFSMThemes(builtin fallback): %v", err)
	}
	if st3.CatalogSource != "builtin" || len(st3.Themes) < 5 || !st3.Themes[0].Official || st3.Warning == "" {
		t.Fatalf("expected curated offline builtin catalog (>=5) + warning, got: %+v", st3)
	}
}

func TestWave30BApplyAndPreviewThemePreservesSettings(t *testing.T) {
	cfgMgr, st, v := setupWave30BTestEnv(t)
	ctx := context.Background()
	const apiSecret = "fedcba9876543210fedcba9876543210"
	const jwtTok = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.sig2"

	if _, err := v.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CFSM Secret", vault.KindProbeSecret, "", vault.SecretPayload{Secret: apiSecret}); err != nil {
		t.Fatalf("store secret: %v", err)
	}

	var mu sync.Mutex
	var lastSaveSettings map[string]any
	var lastSaveThemeOpts map[string]any
	previewEnabled := true

	panelMux := http.NewServeMux()
	panelMux.HandleFunc("/admin/api", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body["action"] {
		case "login":
			if body["username"] == "admin" && body["password"] == apiSecret {
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "token": jwtTok})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "get_settings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"settings": map[string]any{
					"auto_discovery":      "true",
					"is_public":           "true",
					"display_mode":        "ring",
					"custom_css":          ".keep-me{color:teal}",
					"preferred_theme":     "dark",
					"password_configured": true,
				},
			})
		case "save_settings":
			mu.Lock()
			lastSaveSettings, _ = body["settings"].(map[string]any)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		case "save_theme_options":
			mu.Lock()
			lastSaveThemeOpts, _ = body["theme_options"].(map[string]any)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		case "start_theme_preview":
			mu.Lock()
			en := previewEnabled
			mu.Unlock()
			if !en {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success":     true,
				"preview_url": "https://panel.example.org/?theme_url=https%3A%2F%2Fgithub.com%2Fexample-org%2Ftheme-atlas%2Ftree%2Fdist",
			})
		}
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
	deps := &HubDeployDeps{Config: cfgMgr, Store: st, Vault: v}

	// Reject malformed / embedded-credential theme URLs
	for _, bad := range []string{"ftp://example.org/theme", "https://user:pass@example.org/theme", "javascript:alert(1)"} {
		if _, err := ApplyCFSMTheme(ctx, deps, ApplyCFSMThemeRequest{ThemeURL: bad}); err == nil {
			t.Fatalf("expected ApplyCFSMTheme to reject %q", bad)
		}
	}

	const themeURL = "https://github.com/example-org/theme-atlas/tree/dist"
	res, err := ApplyCFSMTheme(ctx, deps, ApplyCFSMThemeRequest{
		ThemeURL:      themeURL,
		SiteTitle:     "My Fleet Status",
		ThemeOptions:  map[string]any{"showGlobe": false, "refreshSec": float64(2)},
		SaveAsDefault: true,
	})
	if err != nil {
		t.Fatalf("ApplyCFSMTheme: %v", err)
	}
	if !res.OK || res.ActiveThemeURL != themeURL || !res.DefaultSaved {
		t.Fatalf("unexpected ApplyCFSMTheme result: %+v", res)
	}
	if got := cfgMgr.Get().ProbeHub.DefaultThemeURL; got != themeURL {
		t.Fatalf("expected persisted DefaultThemeURL=%q, got %q", themeURL, got)
	}

	mu.Lock()
	saved := lastSaveSettings
	savedOpts := lastSaveThemeOpts
	mu.Unlock()
	if saved["theme_url"] != themeURL || saved["site_title"] != "My Fleet Status" {
		t.Fatalf("expected theme_url and site_title saved, got: %+v", saved)
	}
	// Verify existing appearance & site fields were merged and NOT wiped!
	if saved["auto_discovery"] != "true" || saved["custom_css"] != ".keep-me{color:teal}" || saved["display_mode"] != "ring" {
		t.Fatalf("expected existing settings preserved on save_settings, got: %+v", saved)
	}
	if savedOpts["showGlobe"] != false {
		t.Fatalf("expected save_theme_options called with themeOptions, got: %+v", savedOpts)
	}

	// Preview via admin start_theme_preview
	prev1, err := PreviewCFSMTheme(ctx, deps, themeURL)
	if err != nil || !prev1.OK || !strings.Contains(prev1.PreviewURL, "panel.example.org/?theme_url=") {
		t.Fatalf("unexpected PreviewCFSMTheme(admin): res=%+v err=%v", prev1, err)
	}

	// Preview fallback when start_theme_preview returns 400
	mu.Lock()
	previewEnabled = false
	mu.Unlock()
	prev2, err := PreviewCFSMTheme(ctx, deps, themeURL)
	if err != nil || !prev2.OK || !strings.HasPrefix(prev2.PreviewURL, panelSrv.URL+"/?theme_url=") {
		t.Fatalf("unexpected PreviewCFSMTheme(fallback): res=%+v err=%v", prev2, err)
	}

	// Restore Official Default (empty themeUrl)
	resetRes, err := ApplyCFSMTheme(ctx, deps, ApplyCFSMThemeRequest{ThemeURL: ""})
	if err != nil || !resetRes.OK || resetRes.ActiveThemeName != cfsmOfficialDefaultName {
		t.Fatalf("unexpected reset to Official Default: res=%+v err=%v", resetRes, err)
	}
}

func TestWave30BAdoptPanelServerAndEnrichedListPanelServers(t *testing.T) {
	cfgMgr, st, v := setupWave30BTestEnv(t)
	ctx := context.Background()

	// Seed 1 existing RouteHelm host with a different name/IP so deterministic cfsm:<id> linking is proven!
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "existing-jp-01",
		Name:     "Tokyo Relay",
		Host:     "198.51.100.10",
		Port:     22,
		Username: "root",
		Provider: "ExampleCloud",
		Region:   "JP",
		TagsJSON: `["prod","edge"]`,
		Status:   "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	// Attach 2 proxy nodes to existing-jp-01 so ListPanelServers enriches nodeCount=2
	for _, nid := range []string{"node-vless-1", "node-anytls-2"} {
		if _, err := st.UpsertProxyNode(ctx, v, store.ProxyNodeRecord{
			ID:         nid,
			Name:       nid,
			SourceType: "host",
			HostID:     "existing-jp-01",
			Protocol:   "vless",
			Server:     "198.51.100.10",
			Port:       443,
			Tier:       "standard",
			Status:     "online",
		}); err != nil {
			t.Fatalf("UpsertProxyNode(%s): %v", nid, err)
		}
	}

	nowMs := time.Now().UnixMilli()
	bootMs := time.Now().Add(-3600 * time.Second).UnixMilli()
	panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/servers" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"servers": []map[string]any{
				{
					"id":             "srv-uuid-alpha",
					"name":           "Panel-Alias-Alpha",
					"ip":             "203.0.113.11",
					"os":             "Debian GNU/Linux 13",
					"arch":           "amd64",
					"agent_version":  "v1.1.4",
					"region":         "JP",
					"tags":           "cf-edge,bgp",
					"cpu":            24.5,
					"cpu_cores":      2,
					"ram_used":       128,
					"ram_total":      512,
					"disk_used":      2560,  // 2.50 GB
					"disk_total":     10240, // 10.00 GB
					"net_in_speed":   50000,
					"net_out_speed":  80000,
					"net_rx_monthly": int64(1200000000),
					"net_tx_monthly": int64(2400000000),
					"ping_ct":        32.4,
					"ping_cu":        41.1,
					"ping_cm":        49.8,
					"loss_ct":        0.5,
					"loss_cu":        0.5,
					"boot_time":      bootMs,
					"last_updated":   nowMs,
				},
				{
					"id":            "srv-uuid-beta",
					"name":          "Singapore Probe",
					"ip":            "203.0.113.22",
					"os":            "Alpine Linux 3.21",
					"arch":          "arm64",
					"agent_version": "v1.1.4",
					"region":        "SG",
					"cpu":           8.0,
					"cpu_cores":     1,
					"ram_used":      64,
					"ram_total":     256,
					"disk_used":     512,
					"disk_total":    2048,
					"last_updated":  nowMs,
				},
			},
			"stats": map[string]any{"total": 2, "online": 2, "offline": 0},
		})
	}))
	defer panelSrv.Close()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = panelSrv.URL
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}
	deps := &HubDeployDeps{Config: cfgMgr, Store: st, Vault: v}

	// 1. Link srv-uuid-alpha -> existing-jp-01
	linkRes, err := AdoptPanelServer(ctx, deps, AdoptPanelServerRequest{
		ServerID: "srv-uuid-alpha",
		HostID:   "existing-jp-01",
	})
	if err != nil || !linkRes.OK || linkRes.Action != "linked" || linkRes.HostID != "existing-jp-01" {
		t.Fatalf("AdoptPanelServer(link) failed: res=%+v err=%v", linkRes, err)
	}

	// 2. Adopt srv-uuid-beta as a brand-new lightweight monitored host (auto-enriching name/ip/os from panel)
	adoptRes, err := AdoptPanelServer(ctx, deps, AdoptPanelServerRequest{
		ServerID: "srv-uuid-beta",
	})
	if err != nil || !adoptRes.OK || adoptRes.Action != "adopted" || adoptRes.HostName != "Singapore Probe" {
		t.Fatalf("AdoptPanelServer(adopt) failed: res=%+v err=%v", adoptRes, err)
	}
	// Idempotent second call must NOT create a duplicate host
	adoptAgain, err := AdoptPanelServer(ctx, deps, AdoptPanelServerRequest{
		ServerID: "srv-uuid-beta",
	})
	if err != nil || adoptAgain.Action != "linked" || adoptAgain.HostID != adoptRes.HostID {
		t.Fatalf("expected idempotent AdoptPanelServer to link existing adopted host, got res=%+v err=%v", adoptAgain, err)
	}

	// 3. Verify ListPanelServers returns enriched telemetry + bindings + nodeCount + clean tags (no internal cfsm:* leak)
	servers, err := ListPanelServers(ctx, deps)
	if err != nil || len(servers) != 2 {
		t.Fatalf("ListPanelServers failed: len=%d err=%v", len(servers), err)
	}
	alpha := servers[0]
	if alpha.BoundHostID != "existing-jp-01" || alpha.Provider != "ExampleCloud" || alpha.NodeCount != 2 {
		t.Fatalf("expected enriched bound host metadata on alpha, got: %+v", alpha)
	}
	if alpha.CPUCores != 2 || alpha.DiskUsedGB != 2.5 || alpha.DiskTotalGB != 10 || alpha.MonthRxBytes != 1200000000 || alpha.UptimeSec < 3500 {
		t.Fatalf("expected enriched disk/cpu/traffic/uptime metrics on alpha, got: %+v", alpha)
	}
	if alpha.CarrierRTTMs == nil || alpha.CarrierRTTMs.CT != 32 || alpha.CarrierRTTMs.CU != 41 || alpha.CarrierRTTMs.CM != 50 || alpha.LossPct != 0.5 {
		t.Fatalf("expected enriched carrierRttMs & lossPct on alpha, got: %+v", alpha)
	}
	for _, tg := range alpha.Tags {
		if strings.HasPrefix(strings.ToLower(tg), "cfsm:") {
			t.Fatalf("internal cfsm:* binding tag must not leak in CFPanelServerDTO.Tags: %+v", alpha.Tags)
		}
	}

	beta := servers[1]
	if beta.BoundHostID != adoptRes.HostID || beta.Region != "SG" {
		t.Fatalf("expected beta bound to newly adopted host %q, got: %+v", adoptRes.HostID, beta)
	}
}

func TestGetMonitorSnapshotIncludesThemeURLAndSiteTitle(t *testing.T) {
	cfgMgr, st, v := setupWave30BTestEnv(t)
	ctx := context.Background()

	hubCfg := config.DefaultProbeHubSettings()
	hubCfg.Mode = "cfsm"
	hubCfg.Endpoint = "https://panel.example.org"
	hubCfg.DefaultThemeURL = "https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist"
	if _, _, err := cfgMgr.UpdateProbeHubWithRev(hubCfg); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	hm := NewHubManager(cfgMgr, st, v, nil, nil, nil)
	snapFallback := hm.GetMonitorSnapshot(ctx)
	if snapFallback.ActiveThemeURL != hubCfg.DefaultThemeURL || snapFallback.ActiveThemeName != "LuminaPlus" {
		t.Fatalf("expected defaultThemeUrl fallback in snapshot, got url=%q name=%q", snapFallback.ActiveThemeURL, snapFallback.ActiveThemeName)
	}

	_, _, _, cacheEP := hm.activePanelCacheEndpoint()
	hm.mu.Lock()
	hm.cachedThemesEP = cacheEP
	hm.cachedThemesAt = time.Now()
	hm.cachedThemes = &CFSMThemeState{
		PanelURL:        "https://panel.example.org",
		ActiveThemeURL:  "https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build",
		ActiveThemeName: "Horizon",
		SiteTitle:       "Edge Fleet Status",
	}
	hm.mu.Unlock()

	snapCached := hm.GetMonitorSnapshot(ctx)
	if snapCached.ActiveThemeName != "Horizon" || snapCached.ActiveThemeURL != "https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build" || snapCached.SiteTitle != "Edge Fleet Status" {
		t.Fatalf("expected cached theme metadata in snapshot, got %+v", snapCached)
	}

	hm.mu.Lock()
	hm.cachedThemes = &CFSMThemeState{
		PanelURL:        "https://panel.example.org",
		ActiveThemeURL:  "",
		ActiveThemeName: "Official Default",
		SiteTitle:       "",
	}
	hm.mu.Unlock()

	snapReset := hm.GetMonitorSnapshot(ctx)
	if snapReset.ActiveThemeURL != "" || snapReset.ActiveThemeName != "Official Default" || snapReset.SiteTitle != "" {
		t.Fatalf("expected explicit Official Default reset not to fall back to defaultThemeUrl, got %+v", snapReset)
	}
	rawJSON, err := json.Marshal(snapReset)
	if err != nil {
		t.Fatalf("marshal reset snapshot: %v", err)
	}
	if !strings.Contains(string(rawJSON), `"activeThemeUrl":""`) || !strings.Contains(string(rawJSON), `"siteTitle":""`) {
		t.Fatalf("expected empty activeThemeUrl and siteTitle fields serialized to clear stale client meta, got %s", string(rawJSON))
	}
}

func TestCuratedCFSMThemesManifestAndAliases(t *testing.T) {
	themes := curatedBuiltinCFSMThemes()
	if len(themes) != 19 {
		t.Fatalf("expected 19 real CFSM themes from cfsmassets manifest, got %d", len(themes))
	}
	bundledCount := 0
	unbundledCount := 0
	for _, th := range themes {
		if th.Bundled {
			bundledCount++
		} else {
			unbundledCount++
		}
	}
	if bundledCount != 15 || unbundledCount != 4 {
		t.Fatalf("expected 15 bundled + 4 on-demand themes, got bundled=%d unbundled=%d", bundledCount, unbundledCount)
	}

	aliasCases := map[string]string{
		"":                 "official-default",
		"routehelm":        "official-default",
		"default":          "official-default",
		"lumina":           "luminaplus",
		"atlas":            "emerald",
		"sync":             "sync",
		"custom":           "custom",
		"LuminaPlus":       "luminaplus",
		"stardew-monitor":  "stardew-monitor",
	}
	for in, want := range aliasCases {
		if got := NormalizeCFSMThemeID(in); got != want {
			t.Fatalf("NormalizeCFSMThemeID(%q) = %q, want %q", in, got, want)
		}
	}

	cacheDir := t.TempDir()
	pulseURL := ""
	for _, th := range themes {
		if th.ID == "pulse" {
			pulseURL = th.ThemeURL
			break
		}
	}
	if pulseURL == "" {
		t.Fatalf("expected pulse themeUrl in manifest")
	}
	themeDir, _, err := themeCacheDirForURL(cacheDir, pulseURL)
	if err != nil {
		t.Fatalf("themeCacheDirForURL: %v", err)
	}
	targetFile, _, ok := resolveSafeCacheFilePath(themeDir, "index.html")
	if !ok {
		t.Fatalf("resolveSafeCacheFilePath failed")
	}
	if err := writeAtomicCacheFile(targetFile, []byte("<html>pulse</html>")); err != nil {
		t.Fatalf("writeAtomicCacheFile: %v", err)
	}
	enriched := enrichCFSMThemesWithLocalStatus(themes, cacheDir)
	var pulseCached bool
	for _, th := range enriched {
		if th.ID == "pulse" {
			pulseCached = th.Cached
		}
	}
	if !pulseCached {
		t.Fatalf("expected pulse theme to report Cached=true once index.html is present in disk cache")
	}
}
