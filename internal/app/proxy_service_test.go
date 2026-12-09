package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/proxy"
	"routehelm/internal/proxyservice"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
)

// TestHelperAppFakeSidecar emulates sing-box inside internal/app integration tests
// (authenticated Clash API + runtime-config inspection) without touching real OS proxy settings.
func TestHelperAppFakeSidecar(t *testing.T) {
	if os.Getenv("ROUTEHELM_APP_TEST_FAKE_SIDECAR") != "1" {
		return
	}
	var configPath string
	for i := 0; i < len(os.Args); i++ {
		if os.Args[i] == "-c" && i+1 < len(os.Args) {
			configPath = os.Args[i+1]
			break
		}
	}
	if configPath == "" {
		os.Exit(2)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		os.Exit(3)
	}
	var doc struct {
		Experimental struct {
			ClashAPI struct {
				ExternalController string `json:"external_controller"`
				Secret             string `json:"secret"`
				DefaultMode        string `json:"default_mode"`
			} `json:"clash_api"`
		} `json:"experimental"`
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		os.Exit(4)
	}
	clashAddr := doc.Experimental.ClashAPI.ExternalController
	secret := doc.Experimental.ClashAPI.Secret
	mode := doc.Experimental.ClashAPI.DefaultMode
	if mode == "" {
		mode = "rule"
	}

	// Print a warning line with the Clash secret to verify scrubbing on stdout/stderr.
	fmt.Fprintf(os.Stderr, "fake-singbox warn secret=%s ready\n", secret)

	var mu sync.Mutex
	selected := "VPS-Node-1"

	mux := http.NewServeMux()
	auth := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("/configs", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		if r.Method == http.MethodPatch {
			var body struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if body.Mode != "" {
				mode = body.Mode
			}
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mu.Lock()
		m := mode
		mu.Unlock()
		resp := map[string]any{"mode": m}
		if rawList := strings.TrimSpace(os.Getenv("ROUTEHELM_APP_TEST_MODE_LIST")); rawList != "" {
			resp["mode-list"] = strings.Split(rawList, ",")
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("/proxies", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		mu.Lock()
		sel := selected
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"proxies": map[string]any{
				"Proxy": map[string]any{
					"name": "Proxy",
					"type": "Selector",
					"now":  sel,
					"all":  []string{"VPS-Node-1", "Direct"},
				},
				"VPS-Node-1": map[string]any{
					"name":    "VPS-Node-1",
					"type":    "VLESS",
					"history": []map[string]any{{"delay": 42}},
				},
			},
		})
	})
	mux.HandleFunc("/proxies/", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		if r.Method == http.MethodPut {
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if body.Name != "" {
				selected = body.Name
			}
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/delay") {
			_ = json.NewEncoder(w).Encode(map[string]any{"delay": 37})
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/connections", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"uploadTotal":   1024,
			"downloadTotal": 2048,
			"connections":   []any{},
		})
	})
	mux.HandleFunc("/rules", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		outRules := make([]map[string]any, 0, len(doc.Route.Rules))
		for _, rule := range doc.Route.Rules {
			if cidrs, ok := rule["ip_cidr"].([]any); ok {
				for _, c := range cidrs {
					outRules = append(outRules, map[string]any{
						"type":    "IPCIDR",
						"payload": fmt.Sprint(c),
						"proxy":   fmt.Sprint(rule["outbound"]),
					})
				}
			}
			if doms, ok := rule["domain"].([]any); ok {
				for _, dm := range doms {
					outRules = append(outRules, map[string]any{
						"type":    "Domain",
						"payload": fmt.Sprint(dm),
						"proxy":   fmt.Sprint(rule["outbound"]),
					})
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"rules": outRules})
	})
	mux.HandleFunc("/traffic", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte(`{"up":128,"down":512}` + "\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/memory", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte(`{"inuse":12345678}` + "\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/logs", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		<-r.Context().Done()
	})

	ln, err := net.Listen("tcp", clashAddr)
	if err != nil {
		os.Exit(6)
	}
	_ = http.Serve(ln, mux)
	os.Exit(0)
}

type fakeAppSysProxyBackend struct {
	mu    sync.Mutex
	state proxy.SysProxyState
}

func (b *fakeAppSysProxyBackend) Read() (proxy.SysProxyState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state, nil
}

func (b *fakeAppSysProxyBackend) Apply(st proxy.SysProxyState) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = st
	return nil
}

type noopGuardProc struct{}

func (noopGuardProc) Stop() error { return nil }

type noopGuardSpawner struct{}

func (noopGuardSpawner) Spawn(string, int) (proxy.GuardProcess, error) { return noopGuardProc{}, nil }

func newTestProxyDeps(t *testing.T) *Deps {
	t.Helper()
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	t.Cleanup(func() {
		_ = deps.Close()
	})
	return deps
}

func callProxyRPC(t *testing.T, handler http.Handler, method string, payload any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
	} else {
		body = []byte("{}")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/rpc/"+method, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+BridgeTokenOf(handler))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestProxyServiceStoppedStatusAndAntiLoopEnrichment(t *testing.T) {
	deps := newTestProxyDeps(t)
	ctx := context.Background()

	// Seed 2 managed VPS hosts + ProbeHub custom domain.
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "h1", Name: "Tokyo-1", Host: "203.0.113.10", Port: 22, Username: "root", CredRef: "vault://ssh/h1",
	}); err != nil {
		t.Fatalf("UpsertHost h1: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "h2", Name: "Edge-2", Host: "edge.example.com", Port: 2222, Username: "root", CredRef: "vault://ssh/h2",
	}); err != nil {
		t.Fatalf("UpsertHost h2: %v", err)
	}
	ph := deps.Config.Get().ProbeHub
	ph.CFCustomDomain = "https://probe.example.com"
	if _, _, err := deps.Config.UpdateProbeHubWithRev(ph); err != nil {
		t.Fatalf("UpdateProbeHubWithRev: %v", err)
	}

	st, err := deps.ProxySvc.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if st.Running || st.State != proxy.StateStopped {
		t.Fatalf("expected stopped status, got running=%v state=%s", st.Running, st.State)
	}
	if st.AntiLoopHostCount != 2 {
		t.Fatalf("expected antiLoopHostCount=2, got %d", st.AntiLoopHostCount)
	}
	if st.AntiLoopProbeDomain != "probe.example.com" {
		t.Fatalf("expected antiLoopProbeDomain=probe.example.com, got %q", st.AntiLoopProbeDomain)
	}
	if st.MixedListen != "127.0.0.1:7897" || st.MixedPort != 7897 || st.Mode != "rule" {
		t.Fatalf("unexpected default stopped runtime config: %+v", st)
	}

	// Read-only runtime queries while stopped must return empty slices cleanly.
	groups, err := deps.ProxySvc.GetGroups()
	if err != nil || len(groups) != 0 {
		t.Fatalf("expected empty groups when stopped, got len=%d err=%v", len(groups), err)
	}
	conns, err := deps.ProxySvc.GetConnections()
	if err != nil || len(conns.Active) != 0 || len(conns.Closed) != 0 {
		t.Fatalf("expected empty connections when stopped, got %+v err=%v", conns, err)
	}
	rules, err := deps.ProxySvc.GetRules()
	if err != nil || len(rules) != 0 {
		t.Fatalf("expected empty rules when stopped, got len=%d err=%v", len(rules), err)
	}
}

func TestProxyServiceHTTPBridgeAndErrorMapping(t *testing.T) {
	deps := newTestProxyDeps(t)
	handler := NewHTTPHandler(deps, nil)

	// 1. GetStatus over HTTP RPC
	rec, body := callProxyRPC(t, handler, "ProxyService.GetStatus", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for GetStatus, got %d: %s", rec.Code, rec.Body.String())
	}
	resMap, _ := body["result"].(map[string]any)
	if resMap["mixedListen"] != "127.0.0.1:7897" {
		t.Fatalf("unexpected GetStatus result: %+v", resMap)
	}

	// 2. SaveSettings + GetSettings (preserving mode & validating port)
	rec, _ = callProxyRPC(t, handler, "ProxyService.SetMode", map[string]any{"mode": "global"})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for SetMode(global), got %d: %s", rec.Code, rec.Body.String())
	}
	rec, _ = callProxyRPC(t, handler, "ProxyService.SetMode", map[string]any{"mode": "bad\nmode"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid mode with control char, got %d: %s", rec.Code, rec.Body.String())
	}

	rec, body = callProxyRPC(t, handler, "ProxyService.SaveSettings", map[string]any{
		"mixedHost":        "127.0.0.1",
		"mixedPort":        17897,
		"allowLan":         false,
		"autoRestore":      true,
		"bypassList":       "localhost;127.*;<local>",
		"customBinPath":    "",
		"mirrorUrl":        "https://mirror.example.com/{url}",
		"tunMode":          "disabled",
		"activeSourceKind": "subscription_profile",
		"activeProfileId":  "",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for SaveSettings, got %d: %s", rec.Code, rec.Body.String())
	}
	savedSettings := deps.Config.Get().LocalProxy
	if savedSettings.MixedPort != 17897 || !savedSettings.AutoRestore || savedSettings.LastMode != "global" {
		t.Fatalf("expected SaveSettings to persist port/autoRestore and preserve LastMode=global, got %+v", savedSettings)
	}

	// Invalid port -> 400
	rec, _ = callProxyRPC(t, handler, "ProxyService.SaveSettings", map[string]any{
		"mixedHost": "127.0.0.1",
		"mixedPort": 99999,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid port, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. External profile import / list / select / reject internal file / delete
	extPath := filepath.Join(t.TempDir(), "custom-client.jsonc")
	if err := os.WriteFile(extPath, []byte("// comment\n{\"outbounds\":[{\"type\":\"direct\",\"tag\":\"Direct\"}]}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile extPath: %v", err)
	}
	rec, body = callProxyRPC(t, handler, "ProxyService.ImportExternalProfile", map[string]any{
		"name": "My External Profile",
		"path": extPath,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for ImportExternalProfile, got %d: %s", rec.Code, rec.Body.String())
	}
	profMap, _ := body["result"].(map[string]any)
	profID, _ := profMap["id"].(string)
	if profID == "" {
		t.Fatalf("expected non-empty imported profile id: %+v", profMap)
	}

	// Reject internal settings.json with 400 invalid_profile_path
	rec, body = callProxyRPC(t, handler, "ProxyService.ImportExternalProfile", map[string]any{
		"name": "Bad",
		"path": deps.Paths.SettingsPath,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting settings.json, got %d: %s", rec.Code, rec.Body.String())
	}
	if errObj, _ := body["error"].(map[string]any); errObj["code"] != "invalid_profile_path" {
		t.Fatalf("expected error.code=invalid_profile_path, got %+v", errObj)
	}

	rec, _ = callProxyRPC(t, handler, "ProxyService.SelectProfile", map[string]any{
		"sourceKind": "external_file",
		"profileId":  profID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for SelectProfile, got %d: %s", rec.Code, rec.Body.String())
	}
	if deps.Config.Get().LocalProxy.ActiveProfileID != profID {
		t.Fatalf("expected ActiveProfileID=%s persisted", profID)
	}

	rec, _ = callProxyRPC(t, handler, "ProxyService.DeleteExternalProfile", map[string]any{"id": profID})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for DeleteExternalProfile, got %d: %s", rec.Code, rec.Body.String())
	}
	if deps.Config.Get().LocalProxy.ActiveProfileID != "" {
		t.Fatalf("expected ActiveProfileID cleared after deleting active external profile")
	}

	// 4. ClearKernelCache & PickLocalFile
	rec, _ = callProxyRPC(t, handler, "ProxyService.ClearKernelCache", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for ClearKernelCache, got %d", rec.Code)
	}
	rec, _ = callProxyRPC(t, handler, "ProxyService.PickLocalFile", map[string]any{"title": "Pick"})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for PickLocalFile, got %d", rec.Code)
	}
}

func TestProxyServiceFullLifecyclePortConflictAndAgentTool(t *testing.T) {
	deps := newTestProxyDeps(t)
	ctx := context.Background()

	// Seed managed host + self-hosted proxy node for Anti-Loop & group enrichment.
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:          "host-jp",
		Name:        "JP-Main",
		Host:        "198.51.100.25",
		Port:        22,
		Username:    "root",
		CredRef:     "vault://ssh/host-jp",
		MonthlyBwGB: 500,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if _, err := deps.Store.UpsertProxyNode(ctx, deps.Vault, store.ProxyNodeRecord{
		ID:                "node-jp-1",
		Name:              "VPS-Node-1",
		SourceType:        "self_hosted",
		HostID:            "host-jp",
		StableFingerprint: "fp-jp-1",
		Protocol:          "vless",
		Server:            "198.51.100.25",
		Port:              443,
		Tier:              "quality",
		Status:            "active",
	}); err != nil {
		t.Fatalf("UpsertProxyNode: %v", err)
	}

	// Prepare a valid external sing-box config with a tun inbound + legacy detour: direct to prove CompileForSidecar strips both.
	extPath := filepath.Join(t.TempDir(), "sidecar-test.jsonc")
	extCfg := `{
  // external sing-box test profile
  "inbounds": [
    {"type": "tun", "tag": "tun-in", "address": ["172.19.0.1/30"]},
    {"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 7890}
  ],
  "outbounds": [
    {"type": "selector", "tag": "Proxy", "outbounds": ["Direct"]},
    {"type": "direct", "tag": "Direct", "detour": "direct"}
  ],
  "route": {
    "rules": [
      {"action": "sniff"}
    ],
    "final": "Proxy"
  }
}`
	if err := os.WriteFile(extPath, []byte(extCfg), 0o600); err != nil {
		t.Fatalf("WriteFile extCfg: %v", err)
	}

	fakeSys := &fakeAppSysProxyBackend{}
	exePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	// Inject hermetic mock sidecar + fake sysproxy backend while reusing real CompileForSidecar & EnrichNodesFunc.
	deps.Proxy = proxy.NewManager(proxy.ManagerConfig{
		DataDir:         deps.Paths.DataDir,
		CacheDir:        deps.Paths.CacheDir,
		SysProxyBackend: fakeSys,
		GuardSpawner:    noopGuardSpawner{},
		ResolveKernelFunc: func(_ string) proxy.KernelInfo {
			return proxy.KernelInfo{Installed: true, Path: exePath, Source: "managed", Version: "1.14.3"}
		},
		CompileFunc: func(cctx context.Context, req proxy.CompileRequest) (proxy.CompileResult, error) {
			anti := collectAntiLoopTargets(cctx, deps)
			compiled, cerr := deps.Subscription.CompileForSidecar(cctx, subscription.SidecarCompileOptions{
				SourceKind:          req.SourceKind,
				ProfileID:           req.ProfileID,
				ExternalFilePath:    req.ExternalFilePath,
				MixedListenHost:     req.MixedListenHost,
				MixedPort:           req.MixedPort,
				AllowLAN:            req.AllowLAN,
				ClashAPIAddr:        req.ClashAPIAddr,
				ClashAPISecret:      req.ClashAPISecret,
				DefaultMode:         req.DefaultMode,
				CacheFilePath:       req.CacheFilePath,
				DirectBypassIPs:     anti.RawIPs,
				DirectBypassDomains: anti.RawDomains,
			})
			if cerr != nil {
				return proxy.CompileResult{}, cerr
			}
			return proxy.CompileResult{
				ConfigJSON:          compiled.ConfigJSON,
				ExtraSecrets:        compiled.ExtraSecrets,
				AntiLoopHostCount:   anti.HostCount,
				AntiLoopProbeDomain: anti.ProbeDomain,
				AntiLoopCIDRs:       anti.CIDRs,
				AntiLoopDomains:     anti.Domains,
				ProfileName:         compiled.ProfileName,
			}, nil
		},
		ScrubFunc: func(s string) string { return deps.Vault.ScrubText(s) },
		EmitFunc:  deps.Emit,
		EnrichNodesFunc: func(groups []proxy.ProxyGroupDTO) []proxy.ProxyGroupDTO {
			return enrichProxyGroupsWithTelemetry(context.Background(), deps, groups)
		},
		SidecarCommandFunc: func(cctx context.Context, _ string, configPath string) *exec.Cmd {
			cmd := exec.CommandContext(cctx, exePath, "-test.run=^TestHelperAppFakeSidecar$", "--", "-c", configPath)
			cmd.Env = append(os.Environ(), "ROUTEHELM_APP_TEST_FAKE_SIDECAR=1")
			return cmd
		},
	})

	prof, err := deps.ProxySvc.ImportExternalProfile(ProxyImportExternalRequest{Name: "Test External", Path: extPath})
	if err != nil {
		t.Fatalf("ImportExternalProfile: %v", err)
	}

	// Pick a free port, occupy it temporarily to test HTTP 409 port_in_use mapping.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	occupiedPort := ln.Addr().(*net.TCPAddr).Port
	lp := deps.Config.Get().LocalProxy
	lp.MixedPort = occupiedPort
	if _, err := deps.ProxySvc.SaveSettings(lp); err != nil {
		t.Fatalf("SaveSettings(occupiedPort): %v", err)
	}

	handler := NewHTTPHandler(deps, nil)
	rec, body := callProxyRPC(t, handler, "ProxyService.Start", map[string]any{
		"sourceKind": "external_file",
		"profileId":  prof.ID,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409 on occupied port, got %d: %s", rec.Code, rec.Body.String())
	}
	if errObj, _ := body["error"].(map[string]any); errObj["code"] != "port_in_use" {
		t.Fatalf("expected error.code=port_in_use, got %+v", errObj)
	}

	// Free the port and start cleanly with System Proxy enabled.
	_ = ln.Close()
	enableSys := true
	st, err := deps.ProxySvc.Start(ProxyStartRequest{
		SourceKind:  proxy.SourceExternalFile,
		ProfileID:   prof.ID,
		Mode:        "rule",
		SystemProxy: &enableSys,
	})
	if err != nil {
		t.Fatalf("ProxySvc.Start: %v", err)
	}
	if !st.Running || !st.SystemProxyEnabled || st.AntiLoopHostCount != 1 {
		t.Fatalf("unexpected running status: %+v", st)
	}
	if !fakeSys.state.Enabled || !strings.Contains(fakeSys.state.Server, strconv.Itoa(occupiedPort)) {
		t.Fatalf("expected fake sysproxy enabled on port %d, got %+v", occupiedPort, fakeSys.state)
	}

	// Verify groups include selfHosted & hostId enrichment!
	groups, err := deps.ProxySvc.GetGroups()
	if err != nil || len(groups) == 0 {
		t.Fatalf("GetGroups: err=%v groups=%+v", err, groups)
	}
	foundSelfHosted := false
	for _, g := range groups {
		for _, n := range g.Nodes {
			if n.Name == "VPS-Node-1" && n.SelfHosted && n.HostID == "host-jp" {
				foundSelfHosted = true
			}
		}
	}
	if !foundSelfHosted {
		t.Fatalf("expected VPS-Node-1 enriched with selfHosted=true hostId=host-jp, got %+v", groups)
	}

	// Verify Anti-Loop rules are annotated on GetRules()!
	rules, err := deps.ProxySvc.GetRules()
	if err != nil {
		t.Fatalf("GetRules: %v", err)
	}
	foundAntiLoop := false
	for _, r := range rules {
		if r.AntiLoop && strings.Contains(r.Payload, "198.51.100.25") {
			foundAntiLoop = true
		}
	}
	if !foundAntiLoop {
		t.Fatalf("expected Anti-Loop rule for 198.51.100.25 annotated with antiLoop=true, got %+v", rules)
	}

	// Verify SetMode hot-switches via Clash API and persists LastMode.
	st, err = deps.ProxySvc.SetMode("direct")
	if err != nil || st.Mode != "direct" || deps.Config.Get().LocalProxy.LastMode != "direct" {
		t.Fatalf("SetMode(direct) failed: st=%+v err=%v cfg=%+v", st, err, deps.Config.Get().LocalProxy)
	}

	// Verify Agent read-only diagnostic bridge returns safe snapshot and NEVER exposes Clash API port/secret.
	diag, err := (agentProxyStatusPortBridge{deps: deps}).GetDiagnosticSnapshot(ctx, 20)
	if err != nil {
		t.Fatalf("GetDiagnosticSnapshot: %v", err)
	}
	diagBytes, _ := json.Marshal(diag)
	diagText := string(diagBytes)
	if strings.Contains(diagText, "clashApi") || strings.Contains(diagText, "external_controller") || strings.Contains(diagText, "Bearer ") {
		t.Fatalf("diagnostic snapshot leaked forbidden Clash API fields: %s", diagText)
	}
	if diag["running"] != true || diag["antiLoopHostCount"] != 1 {
		t.Fatalf("unexpected diagnostic snapshot: %+v", diag)
	}

	// Verify Shutdown/Stop cleanly restores fake sysproxy and marks lastRunning=false.
	st, err = deps.ProxySvc.Stop()
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if st.Running || st.SystemProxyEnabled || fakeSys.state.Enabled {
		t.Fatalf("expected stopped & system proxy restored, got st=%+v fakeSys=%+v", st, fakeSys.state)
	}
	if deps.Config.Get().LocalProxy.LastRunning {
		t.Fatalf("expected LastRunning=false after Stop")
	}
}

func TestProxyServiceDownloadKernelEmitsProgressAndSHA256(t *testing.T) {
	deps := newTestProxyDeps(t)

	// Build a valid platform archive containing a stub sing-box binary.
	const testVer = "1.14.3"
	var osName, archiveExt, binName string
	switch runtime.GOOS {
	case "windows":
		osName, archiveExt, binName = "windows", "zip", "sing-box.exe"
	case "darwin":
		osName, archiveExt, binName = "darwin", "tar.gz", "sing-box"
	default:
		osName, archiveExt, binName = "linux", "tar.gz", "sing-box"
	}
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", testVer, osName, runtime.GOARCH, archiveExt)
	checksumAsset := fmt.Sprintf("sing-box-%s-sha256sums.txt", testVer)
	fakeBinBytes := []byte("stub-sing-box-binary-payload-for-sha256-check")

	var archiveBuf bytes.Buffer
	if archiveExt == "zip" {
		zw := zip.NewWriter(&archiveBuf)
		fw, err := zw.Create("sing-box-" + testVer + "/" + binName)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		_, _ = fw.Write(fakeBinBytes)
		_ = zw.Close()
	} else {
		gw := gzip.NewWriter(&archiveBuf)
		tw := tar.NewWriter(gw)
		_ = tw.WriteHeader(&tar.Header{
			Name: "sing-box-" + testVer + "/" + binName,
			Mode: 0o755,
			Size: int64(len(fakeBinBytes)),
		})
		_, _ = tw.Write(fakeBinBytes)
		_ = tw.Close()
		_ = gw.Close()
	}
	archiveBytes := archiveBuf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	checksumLine := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), assetName)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, checksumAsset):
			_, _ = w.Write([]byte(checksumLine))
		case strings.HasSuffix(r.URL.Path, assetName):
			w.Header().Set("Content-Length", strconv.Itoa(len(archiveBytes)))
			_, _ = w.Write(archiveBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	probe.SetAllowLoopbackCFSMForTest(true)
	probe.SetManagedSingBoxDownloadOverrideForTest(srv.URL, srv.Client())
	t.Cleanup(func() {
		probe.SetManagedSingBoxDownloadOverrideForTest("", nil)
		probe.SetAllowLoopbackCFSMForTest(false)
	})

	var eventsMu sync.Mutex
	var progressStages []string
	deps.AddEmitter(func(event string, data any) {
		if event == EventProxyKernelProgress {
			if p, ok := data.(KernelDownloadProgressDTO); ok {
				eventsMu.Lock()
				progressStages = append(progressStages, p.Stage)
				eventsMu.Unlock()
			}
		}
	})

	st, err := deps.ProxySvc.DownloadKernel(testVer, "")
	if err != nil {
		t.Fatalf("DownloadKernel: %v", err)
	}
	if !st.KernelInstalled || st.KernelSource != "managed" || st.KernelSHA256 == "" {
		t.Fatalf("expected managed kernel installed with sha256, got %+v", st)
	}
	expectedBinSHA := sha256.Sum256(fakeBinBytes)
	if st.KernelSHA256 != hex.EncodeToString(expectedBinSHA[:]) {
		t.Fatalf("kernelSha256 mismatch: got %s want %s", st.KernelSHA256, hex.EncodeToString(expectedBinSHA[:]))
	}
	eventsMu.Lock()
	stages := append([]string(nil), progressStages...)
	eventsMu.Unlock()
	if len(stages) < 2 || stages[0] != "downloading" || stages[len(stages)-1] != "done" {
		t.Fatalf("expected downloading -> done progress events, got %v", stages)
	}
}

func TestWailsTrayLabelsAndTooltipIncludeProxy(t *testing.T) {
	deps := newTestProxyDeps(t)

	hasCJK := func(s string) bool {
		for _, r := range s {
			if unicode.Is(unicode.Han, r) {
				return true
			}
		}
		return false
	}

	_, zhLabels := resolveTrayMenuLabels(deps)
	if zhLabels.OpenWindow == "" || zhLabels.ModeRule == "" || zhLabels.SystemProxyOff == "" ||
		zhLabels.SystemProxyOn == "" || zhLabels.TunOn == "" || zhLabels.TunOff == "" ||
		zhLabels.TunPending == "" || zhLabels.ProxyStart == "" || zhLabels.ProxyStop == "" ||
		zhLabels.ServiceReady == "" || zhLabels.ServiceTag == "" || zhLabels.RoutingMode == "" {
		t.Fatalf("missing zh tray proxy labels: %+v", zhLabels)
	}
	if zhLabels.TunOn != "TUN 模式：已开启" || zhLabels.TunOff != "TUN 模式：已关闭" ||
		zhLabels.ProxyStart != "启动本机代理" || zhLabels.ProxyStop != "停止本机代理" {
		t.Fatalf("unexpected zh tray labels: %+v", zhLabels)
	}

	zhStoppedTip := buildTrayTooltip(deps)
	if !strings.Contains(zhStoppedTip, "RouteHelm") || strings.Contains(zhStoppedTip, "代理") {
		t.Fatalf("unexpected zh stopped tooltip: %q", zhStoppedTip)
	}
	if n := len(utf16.Encode([]rune(zhStoppedTip))); n >= 128 {
		t.Fatalf("zh stopped tooltip exceeded 128 UTF-16 units: %d (%q)", n, zhStoppedTip)
	}

	zhCases := []struct {
		name string
		snap trayProxySnapshot
		want string
	}{
		{
			name: "zh-mixed-only",
			snap: trayProxySnapshot{Running: true, Mode: "rule"},
			want: " · 代理 RULE",
		},
		{
			name: "zh-sysproxy-only",
			snap: trayProxySnapshot{Running: true, Mode: "rule", SystemProxyEnabled: true},
			want: " · 代理 RULE (系统代理)",
		},
		{
			name: "zh-tun-only",
			snap: trayProxySnapshot{Running: true, Mode: "rule", TunEnabled: true},
			want: " · 代理 RULE (TUN)",
		},
		{
			name: "zh-tun-and-sysproxy",
			snap: trayProxySnapshot{Running: true, Mode: "global", TunEnabled: true, SystemProxyEnabled: true},
			want: " · 代理 GLOBAL (TUN·系统代理)",
		},
	}
	for _, tc := range zhCases {
		tip := buildTrayTooltipWithSnapshot(deps, tc.snap)
		if !strings.HasSuffix(tip, tc.want) {
			t.Fatalf("%s: expected suffix %q, got %q", tc.name, tc.want, tip)
		}
		if n := len(utf16.Encode([]rune(tip))); n >= 128 {
			t.Fatalf("%s: tooltip exceeded 128 UTF-16 units: %d (%q)", tc.name, n, tip)
		}
	}

	if _, err := deps.I18nSvc.SetUILocale("en-US"); err != nil {
		t.Fatalf("SetUILocale: %v", err)
	}
	_, enLabels := resolveTrayMenuLabels(deps)
	for name, val := range map[string]string{
		"OpenWindow":     enLabels.OpenWindow,
		"ProxyRunning":   enLabels.ProxyRunning,
		"ProxyStopped":   enLabels.ProxyStopped,
		"ProxyStart":     enLabels.ProxyStart,
		"ProxyStop":      enLabels.ProxyStop,
		"SystemProxy":    enLabels.SystemProxy,
		"SystemProxyOn":  enLabels.SystemProxyOn,
		"SystemProxyOff": enLabels.SystemProxyOff,
		"TunMode":        enLabels.TunMode,
		"TunOn":          enLabels.TunOn,
		"TunOff":         enLabels.TunOff,
		"TunPending":     enLabels.TunPending,
		"ServiceReady":   enLabels.ServiceReady,
		"ServiceTag":     enLabels.ServiceTag,
		"RoutingMode":    enLabels.RoutingMode,
		"ModeRule":       enLabels.ModeRule,
		"ModeGlobal":     enLabels.ModeGlobal,
		"ModeDirect":     enLabels.ModeDirect,
		"Quit":           enLabels.Quit,
	} {
		if strings.TrimSpace(val) == "" {
			t.Fatalf("empty en tray label %s", name)
		}
		if hasCJK(val) {
			t.Fatalf("en tray label %s contains CJK: %q", name, val)
		}
	}
	if enLabels.TunOn != "TUN Mode: ON" || enLabels.TunOff != "TUN Mode: OFF" ||
		enLabels.ProxyStart != "Start Local Proxy" || enLabels.ProxyStop != "Stop Local Proxy" {
		t.Fatalf("unexpected en tray labels: %+v", enLabels)
	}

	enCases := []struct {
		name string
		snap trayProxySnapshot
		want string
	}{
		{
			name: "en-mixed-only",
			snap: trayProxySnapshot{Running: true, Mode: "rule"},
			want: " · Proxy RULE",
		},
		{
			name: "en-sysproxy-only",
			snap: trayProxySnapshot{Running: true, Mode: "rule", SystemProxyEnabled: true},
			want: " · Proxy RULE (SysProxy)",
		},
		{
			name: "en-tun-only",
			snap: trayProxySnapshot{Running: true, Mode: "rule", TunEnabled: true},
			want: " · Proxy RULE (TUN)",
		},
		{
			name: "en-tun-and-sysproxy",
			snap: trayProxySnapshot{Running: true, Mode: "global", TunEnabled: true, SystemProxyEnabled: true},
			want: " · Proxy GLOBAL (TUN·SysProxy)",
		},
	}
	for _, tc := range enCases {
		tip := buildTrayTooltipWithSnapshot(deps, tc.snap)
		if !strings.HasSuffix(tip, tc.want) {
			t.Fatalf("%s: expected suffix %q, got %q", tc.name, tc.want, tip)
		}
		if hasCJK(tip) {
			t.Fatalf("%s: en tooltip contains CJK: %q", tc.name, tip)
		}
		if n := len(utf16.Encode([]rune(tip))); n >= 128 {
			t.Fatalf("%s: tooltip exceeded 128 UTF-16 units: %d (%q)", tc.name, n, tip)
		}
	}

	longTip := buildTrayTooltipWithSnapshot(deps, trayProxySnapshot{
		Running:            true,
		Mode:               strings.Repeat("CUSTOMMODE", 20),
		TunEnabled:         true,
		SystemProxyEnabled: true,
	})
	if n := len(utf16.Encode([]rune(longTip))); n >= 128 {
		t.Fatalf("clamped tooltip exceeded 128 UTF-16 units: %d (%q)", n, longTip)
	}

	// Verify status line, TUN menu label, and signature reactivity across all key transitions.
	baseSnap := trayProxySnapshot{
		Running:     false,
		TunMode:     proxy.TunModeDisabled,
		TunStack:    "mixed",
		Mode:        "rule",
		MixedListen: "127.0.0.1:7897",
	}
	if got := buildTrayProxyStatusLabel(baseSnap, zhLabels); got != "○ 代理已停止" {
		t.Fatalf("unexpected zh stopped status label: %q", got)
	}
	if got := buildTrayTunLabel(baseSnap, zhLabels); got != "TUN 模式：已关闭" {
		t.Fatalf("unexpected zh stopped tun off label: %q", got)
	}

	pendingSnap := baseSnap
	pendingSnap.TunMode = proxy.TunModeEnabled
	pendingSnap.ServiceRunning = true
	if got := buildTrayProxyStatusLabel(pendingSnap, zhLabels); got != "○ 代理已停止 · 核心服务已就绪" {
		t.Fatalf("unexpected zh stopped+service status label: %q", got)
	}
	if got := buildTrayTunLabel(pendingSnap, zhLabels); got != "TUN 模式：待启动" {
		t.Fatalf("unexpected zh stopped tun pending label: %q", got)
	}
	if got := buildTrayProxyStatusLabel(pendingSnap, enLabels); got != "○ Proxy Stopped · Core Service Ready" {
		t.Fatalf("unexpected en stopped+service status label: %q", got)
	}
	if got := buildTrayTunLabel(pendingSnap, enLabels); got != "TUN Mode: Pending" {
		t.Fatalf("unexpected en stopped tun pending label: %q", got)
	}

	runningTunSvcSnap := trayProxySnapshot{
		Running:           true,
		TunEnabled:        true,
		TunMode:           proxy.TunModeEnabled,
		TunStack:          "mixed",
		RunningViaService: true,
		ServiceInstalled:  true,
		ServiceRunning:    true,
		Mode:              "rule",
		MixedListen:       "127.0.0.1:7897",
		ActiveProfileName: "Office",
	}
	if got := buildTrayProxyStatusLabel(runningTunSvcSnap, zhLabels); got != "● 代理运行中 (127.0.0.1:7897 · TUN·服务) · Office" {
		t.Fatalf("unexpected zh running TUN+service status label: %q", got)
	}
	if got := buildTrayTunLabel(runningTunSvcSnap, zhLabels); got != "✓ TUN 模式：已开启 (mixed)" {
		t.Fatalf("unexpected zh running TUN label: %q", got)
	}
	if got := buildTrayProxyStatusLabel(runningTunSvcSnap, enLabels); got != "● Proxy Running (127.0.0.1:7897 · TUN·Service) · Office" {
		t.Fatalf("unexpected en running TUN+service status label: %q", got)
	}
	if got := buildTrayTunLabel(runningTunSvcSnap, enLabels); got != "✓ TUN Mode: ON (mixed)" {
		t.Fatalf("unexpected en running TUN label: %q", got)
	}

	sigBase := buildTrayMenuSignature("zh-CN", zhLabels, baseSnap)
	variants := []struct {
		name string
		snap trayProxySnapshot
	}{
		{"running", trayProxySnapshot{Running: true, TunMode: proxy.TunModeDisabled, TunStack: "mixed", Mode: "rule", MixedListen: "127.0.0.1:7897"}},
		{"sysproxy", trayProxySnapshot{Running: false, SystemProxyEnabled: true, TunMode: proxy.TunModeDisabled, TunStack: "mixed", Mode: "rule", MixedListen: "127.0.0.1:7897"}},
		{"tunEnabled", trayProxySnapshot{Running: false, TunEnabled: true, TunMode: proxy.TunModeDisabled, TunStack: "mixed", Mode: "rule", MixedListen: "127.0.0.1:7897"}},
		{"tunMode", trayProxySnapshot{Running: false, TunMode: proxy.TunModeEnabled, TunStack: "mixed", Mode: "rule", MixedListen: "127.0.0.1:7897"}},
		{"tunStack", trayProxySnapshot{Running: false, TunMode: proxy.TunModeDisabled, TunStack: "system", Mode: "rule", MixedListen: "127.0.0.1:7897"}},
		{"serviceRunning", trayProxySnapshot{Running: false, TunMode: proxy.TunModeDisabled, TunStack: "mixed", ServiceRunning: true, Mode: "rule", MixedListen: "127.0.0.1:7897"}},
		{"runningViaService", trayProxySnapshot{Running: false, TunMode: proxy.TunModeDisabled, TunStack: "mixed", RunningViaService: true, Mode: "rule", MixedListen: "127.0.0.1:7897"}},
		{"profile", trayProxySnapshot{Running: false, TunMode: proxy.TunModeDisabled, TunStack: "mixed", Mode: "rule", MixedListen: "127.0.0.1:7897", ActiveProfileName: "Work"}},
	}
	for _, v := range variants {
		if sig := buildTrayMenuSignature("zh-CN", zhLabels, v.snap); sig == sigBase {
			t.Fatalf("expected tray menu signature to change for %s", v.name)
		}
	}

	// Verify SetTunMode (stopped) emits proxy:status and updates resolveTrayProxySnapshot.
	var statusEvents int32
	deps.AddEmitter(func(event string, _ any) {
		if event == proxy.EventProxyStatus {
			atomic.AddInt32(&statusEvents, 1)
		}
	})
	if _, err := deps.ProxySvc.SetTunMode(true); err != nil {
		t.Fatalf("SetTunMode(true): %v", err)
	}
	if atomic.LoadInt32(&statusEvents) == 0 {
		t.Fatalf("expected SetTunMode(true) to emit proxy:status")
	}
	if snap := resolveTrayProxySnapshot(deps); snap.TunMode != proxy.TunModeEnabled || snap.TunEnabled {
		t.Fatalf("expected stopped TunMode=enabled and TunEnabled=false, got %+v", snap)
	}

	// Verify core service status cache change notifies tray sync hook and reflects in snapshot.
	deps.ProxySvc.updateCachedCoreServiceStatus(proxyservice.ServiceStatus{Installed: false, Running: false})
	var svcSyncCalls int32
	deps.ProxySvc.setOnCoreServiceStatusChange(func() {
		atomic.AddInt32(&svcSyncCalls, 1)
	})
	deps.ProxySvc.updateCachedCoreServiceStatus(proxyservice.ServiceStatus{Installed: true, Running: true})
	if atomic.LoadInt32(&svcSyncCalls) != 1 {
		t.Fatalf("expected core service status change hook to fire once, got %d", svcSyncCalls)
	}
	if snap := resolveTrayProxySnapshot(deps); !snap.ServiceInstalled || !snap.ServiceRunning {
		t.Fatalf("expected tray snapshot to reflect cached core service running, got %+v", snap)
	}

	// Verify TUN privilege error detection covers sentinel, wrapped, and scrubbed text.
	if !isTunPrivilegeRequiredErr(proxy.ErrTunPrivilegeRequired) {
		t.Fatalf("expected sentinel ErrTunPrivilegeRequired to match")
	}
	if !isTunPrivilegeRequiredErr(fmt.Errorf("wrapped: %w", proxy.ErrTunPrivilegeRequired)) {
		t.Fatalf("expected wrapped ErrTunPrivilegeRequired to match")
	}
	if !isTunPrivilegeRequiredErr(errors.New("tun_privilege_required: core service not installed")) {
		t.Fatalf("expected tun_privilege_required string to match")
	}
	if isTunPrivilegeRequiredErr(proxy.ErrPortInUse) {
		t.Fatalf("expected unrelated ErrPortInUse not to match")
	}
}

func TestProxyService_HardeningSettingsRevValidationPickTitleAndClearCache(t *testing.T) {
	deps := newTestProxyDeps(t)
	handler := NewHTTPHandler(deps, nil)

	// 1. Settings-mutating ProxyService & ProbeService RPCs return X-RouteHelm-Settings-Rev header.
	rec, _ := callProxyRPC(t, handler, "ProxyService.SetMode", map[string]any{"mode": "global"})
	if rec.Code != http.StatusOK {
		t.Fatalf("SetMode failed: %d %s", rec.Code, rec.Body.String())
	}
	rev1, err := strconv.ParseUint(rec.Header().Get("X-RouteHelm-Settings-Rev"), 10, 64)
	if err != nil || rev1 == 0 {
		t.Fatalf("expected positive X-RouteHelm-Settings-Rev on ProxyService.SetMode, got %q", rec.Header().Get("X-RouteHelm-Settings-Rev"))
	}

	// 2. SaveSettings enforces 127.0.0.1 when AllowLAN=false and returns newer X-RouteHelm-Settings-Rev.
	rec, _ = callProxyRPC(t, handler, "ProxyService.SaveSettings", map[string]any{
		"mixedHost": "0.0.0.0",
		"mixedPort": 17901,
		"allowLan":  false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("SaveSettings failed: %d %s", rec.Code, rec.Body.String())
	}
	rev2, err := strconv.ParseUint(rec.Header().Get("X-RouteHelm-Settings-Rev"), 10, 64)
	if err != nil || rev2 <= rev1 {
		t.Fatalf("expected X-RouteHelm-Settings-Rev > %d on ProxyService.SaveSettings, got %q", rev1, rec.Header().Get("X-RouteHelm-Settings-Rev"))
	}
	if deps.Config.Get().LocalProxy.MixedHost != "127.0.0.1" {
		t.Fatalf("expected SaveSettings to enforce 127.0.0.1 when !AllowLAN, got %q", deps.Config.Get().LocalProxy.MixedHost)
	}

	// 3. SelectProfile validates existence BEFORE persisting to settings.json.
	rec, _ = callProxyRPC(t, handler, "ProxyService.SelectProfile", map[string]any{
		"sourceKind": "subscription_profile",
		"profileId":  "nonexistent-sub-id",
	})
	if rec.Code == http.StatusOK {
		t.Fatalf("expected SelectProfile to reject nonexistent subscription profile")
	}
	if deps.Config.Get().LocalProxy.ActiveProfileID == "nonexistent-sub-id" {
		t.Fatalf("SelectProfile must not persist nonexistent subscription profile ID")
	}
	rec, _ = callProxyRPC(t, handler, "ProxyService.SelectProfile", map[string]any{
		"sourceKind": "external_file",
		"profileId":  "nonexistent-ext-id",
	})
	if rec.Code == http.StatusOK {
		t.Fatalf("expected SelectProfile to reject nonexistent external profile")
	}
	if deps.Config.Get().LocalProxy.ActiveProfileID == "nonexistent-ext-id" {
		t.Fatalf("SelectProfile must not persist nonexistent external profile ID")
	}

	// Valid external profile select succeeds and SaveSettings with empty ActiveProfileID preserves it.
	extPath := filepath.Join(t.TempDir(), "valid-ext.jsonc")
	if err := os.WriteFile(extPath, []byte(`{"outbounds":[{"type":"direct","tag":"Direct"}]}`), 0o600); err != nil {
		t.Fatalf("write ext: %v", err)
	}
	prof, err := deps.ProxySvc.ImportExternalProfile(ProxyImportExternalRequest{Name: "Valid Ext", Path: extPath})
	if err != nil {
		t.Fatalf("ImportExternalProfile: %v", err)
	}
	rec, _ = callProxyRPC(t, handler, "ProxyService.SelectProfile", map[string]any{
		"sourceKind": "external_file",
		"profileId":  prof.ID,
	})
	if rec.Code != http.StatusOK || rec.Header().Get("X-RouteHelm-Settings-Rev") == "" {
		t.Fatalf("SelectProfile(valid) failed or missing rev: %d hdr=%q", rec.Code, rec.Header().Get("X-RouteHelm-Settings-Rev"))
	}
	savedAfter, err := deps.ProxySvc.SaveSettings(config.LocalProxySettings{
		MixedHost:        "127.0.0.1",
		MixedPort:        17902,
		AllowLAN:         false,
		BypassList:       "localhost;<local>",
		ActiveSourceKind: "",
		ActiveProfileID:  "",
	})
	if err != nil {
		t.Fatalf("SaveSettings preserving active profile failed: %v", err)
	}
	if savedAfter.ActiveSourceKind != proxy.SourceExternalFile || savedAfter.ActiveProfileID != prof.ID {
		t.Fatalf("expected SaveSettings to preserve active external profile (%s), got %+v", prof.ID, savedAfter)
	}

	// 4. PickLocalFile passes title through to desktop file picker callback.
	var pickedMode, pickedTitle string
	deps.SetLocalPathPickerWithTitle(func(mode, title string) (string, error) {
		pickedMode = mode
		pickedTitle = title
		return extPath, nil
	})
	gotPath, err := deps.ProxySvc.PickLocalFile("Choose sing-box Config")
	if err != nil || gotPath != extPath || pickedMode != "file" || pickedTitle != "Choose sing-box Config" {
		t.Fatalf("PickLocalFile title forwarding failed: path=%q mode=%q title=%q err=%v", gotPath, pickedMode, pickedTitle, err)
	}

	// 5. ProbeService.SaveHubConfig also returns X-RouteHelm-Settings-Rev.
	rec, _ = callProxyRPC(t, handler, "ProbeService.SaveHubConfig", map[string]any{
		"mode":         "disabled",
		"fallbackPort": 19080,
	})
	if rec.Code != http.StatusOK || rec.Header().Get("X-RouteHelm-Settings-Rev") == "" {
		t.Fatalf("ProbeService.SaveHubConfig missing rev: code=%d rev=%q body=%s", rec.Code, rec.Header().Get("X-RouteHelm-Settings-Rev"), rec.Body.String())
	}
}

func TestProxyService_AntiLoopDiffAndClearCacheRestartsSidecar(t *testing.T) {
	deps := newTestProxyDeps(t)
	ctx := context.Background()

	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "h1", Name: "VPS-1", Host: "203.0.113.50", Port: 22, Username: "root", CredRef: "vault://ssh/h1",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	extPath := filepath.Join(t.TempDir(), "antiloop-ext.jsonc")
	if err := os.WriteFile(extPath, []byte(`{
		"outbounds": [
			{"type": "selector", "tag": "Proxy", "outbounds": ["Direct"]},
			{"type": "direct", "tag": "Direct"}
		],
		"route": {
			"rules": [
				{"action": "sniff"},
				{"clash_mode": "direct", "outbound": "Direct"},
				{"clash_mode": "global", "outbound": "Proxy"}
			],
			"final": "Proxy"
		}
	}`), 0o600); err != nil {
		t.Fatalf("write ext: %v", err)
	}

	fakeSys := &fakeAppSysProxyBackend{}
	exePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	deps.Proxy = proxy.NewManager(proxy.ManagerConfig{
		DataDir:         deps.Paths.DataDir,
		CacheDir:        deps.Paths.CacheDir,
		SysProxyBackend: fakeSys,
		GuardSpawner:    noopGuardSpawner{},
		ResolveKernelFunc: func(_ string) proxy.KernelInfo {
			return proxy.KernelInfo{Installed: true, Path: exePath, Source: "managed", Version: "1.14.3"}
		},
		CompileFunc: func(cctx context.Context, req proxy.CompileRequest) (proxy.CompileResult, error) {
			anti := collectAntiLoopTargets(cctx, deps)
			compiled, cerr := deps.Subscription.CompileForSidecar(cctx, subscription.SidecarCompileOptions{
				SourceKind:          req.SourceKind,
				ProfileID:           req.ProfileID,
				ExternalFilePath:    req.ExternalFilePath,
				MixedListenHost:     req.MixedListenHost,
				MixedPort:           req.MixedPort,
				AllowLAN:            req.AllowLAN,
				ClashAPIAddr:        req.ClashAPIAddr,
				ClashAPISecret:      req.ClashAPISecret,
				DefaultMode:         req.DefaultMode,
				CacheFilePath:       req.CacheFilePath,
				DirectBypassIPs:     anti.RawIPs,
				DirectBypassDomains: anti.RawDomains,
			})
			if cerr != nil {
				return proxy.CompileResult{}, cerr
			}
			deps.ProxySvc.recordAppliedAntiLoop(anti)
			return proxy.CompileResult{
				ConfigJSON:          compiled.ConfigJSON,
				ExtraSecrets:        compiled.ExtraSecrets,
				AntiLoopHostCount:   anti.HostCount,
				AntiLoopProbeDomain: anti.ProbeDomain,
				AntiLoopCIDRs:       anti.CIDRs,
				AntiLoopDomains:     anti.Domains,
				DirectTag:           compiled.DirectTag,
				ProfileName:         compiled.ProfileName,
			}, nil
		},
		ScrubFunc: func(s string) string { return deps.Vault.ScrubText(s) },
		EmitFunc:  deps.Emit,
		SidecarCommandFunc: func(cctx context.Context, _ string, configPath string) *exec.Cmd {
			cmd := exec.CommandContext(cctx, exePath, "-test.run=^TestHelperAppFakeSidecar$", "--", "-c", configPath)
			cmd.Env = append(os.Environ(), "ROUTEHELM_APP_TEST_FAKE_SIDECAR=1")
			return cmd
		},
	})

	prof, err := deps.ProxySvc.ImportExternalProfile(ProxyImportExternalRequest{Name: "AntiLoop Ext", Path: extPath})
	if err != nil {
		t.Fatalf("ImportExternalProfile: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	freePort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	lp := deps.Config.Get().LocalProxy
	lp.MixedPort = freePort
	if _, err := deps.ProxySvc.SaveSettings(lp); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	enableSys := true
	st, err := deps.ProxySvc.Start(ProxyStartRequest{
		SourceKind:  proxy.SourceExternalFile,
		ProfileID:   prof.ID,
		Mode:        "global",
		SystemProxy: &enableSys,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _, _ = deps.ProxySvc.Stop() }()

	// 1. Anti-loop diff: unchanged hosts -> antiLoopTargetsChanged must be false!
	if deps.ProxySvc.antiLoopTargetsChanged(collectAntiLoopTargets(ctx, deps)) {
		t.Fatalf("expected antiLoopTargetsChanged=false when hosts unchanged")
	}
	// Adding a new VPS IP -> antiLoopTargetsChanged must become true!
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "h2", Name: "VPS-2", Host: "198.51.100.88", Port: 22, Username: "root", CredRef: "vault://ssh/h2",
	}); err != nil {
		t.Fatalf("UpsertHost h2: %v", err)
	}
	if !deps.ProxySvc.antiLoopTargetsChanged(collectAntiLoopTargets(ctx, deps)) {
		t.Fatalf("expected antiLoopTargetsChanged=true after adding new host IP")
	}

	// 2. ClearKernelCache while running stops Sidecar, removes cache.db, and restarts preserving Mode=global & SystemProxy=true!
	cacheDBPath := filepath.Join(deps.Paths.CacheDir, "singbox", "cache.db")
	if err := os.MkdirAll(filepath.Dir(cacheDBPath), 0o700); err != nil {
		t.Fatalf("mkdir cache: %v", err)
	}
	if err := os.WriteFile(cacheDBPath, []byte("fake-bbolt-cache"), 0o600); err != nil {
		t.Fatalf("write fake cache.db: %v", err)
	}
	origPID := st.PID
	if err := deps.ProxySvc.ClearKernelCache(); err != nil {
		t.Fatalf("ClearKernelCache while running failed: %v", err)
	}
	if _, err := os.Stat(cacheDBPath); !os.IsNotExist(err) {
		t.Fatalf("expected cache.db deleted by ClearKernelCache, stat err=%v", err)
	}
	afterClear, err := deps.ProxySvc.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus after ClearKernelCache: %v", err)
	}
	if !afterClear.Running || afterClear.PID == origPID || afterClear.Mode != "global" || !afterClear.SystemProxyEnabled {
		t.Fatalf("expected Sidecar restarted after ClearKernelCache preserving Mode=global & SystemProxy=true, got %+v (origPID=%d)", afterClear, origPID)
	}
}

func TestProxyService_ManagedRemoteLocalProfilesVaultAndAutoUpdate(t *testing.T) {
	defer proxy.SetRemoteProfileAllowLoopbackForTest(true)()

	deps := newTestProxyDeps(t)
	handler := NewHTTPHandler(deps, nil)

	const (
		validConfigV1 = `{"outbounds":[{"type":"selector","tag":"Proxy","outbounds":["Direct"]},{"type":"direct","tag":"Direct"}],"route":{"rules":[{"action":"sniff"},{"clash_mode":"Direct","outbound":"Direct"},{"clash_mode":"Global","outbound":"Proxy"}],"final":"Proxy"}}`
		validConfigV2 = `{"outbounds":[{"type":"selector","tag":"Proxy","outbounds":["Direct"]},{"type":"direct","tag":"Direct"}],"route":{"rules":[{"action":"sniff"},{"clash_mode":"Direct","outbound":"Direct"},{"clash_mode":"Global","outbound":"Proxy"},{"domain":["example.org"],"outbound":"Direct"}],"final":"Proxy"}}`
		invalidConfig = `{"outbounds": "not-an-array"`
	)

	var (
		mu             sync.Mutex
		servedBody     = validConfigV1
		fetchCount     int
		lastAuthHeader string
		lastUA         string
	)
	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fetchCount++
		lastAuthHeader = r.Header.Get("Authorization")
		lastUA = r.Header.Get("User-Agent")
		body := servedBody
		mu.Unlock()
		if r.URL.Path == "/bad.json" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(invalidConfig))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	defer remoteSrv.Close()

	// Wire fake Sidecar so we can test diff-based hot-reload cleanly.
	exePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	deps.Proxy = proxy.NewManager(proxy.ManagerConfig{
		DataDir:         deps.Paths.DataDir,
		CacheDir:        deps.Paths.CacheDir,
		SysProxyBackend: &fakeAppSysProxyBackend{},
		GuardSpawner:    noopGuardSpawner{},
		ResolveKernelFunc: func(_ string) proxy.KernelInfo {
			return proxy.KernelInfo{Installed: true, Path: exePath, Source: "managed", Version: "1.14.3"}
		},
		CompileFunc: func(cctx context.Context, req proxy.CompileRequest) (proxy.CompileResult, error) {
			compiled, cerr := deps.Subscription.CompileForSidecar(cctx, subscription.SidecarCompileOptions{
				SourceKind:       req.SourceKind,
				ProfileID:        req.ProfileID,
				ExternalFilePath: req.ExternalFilePath,
				MixedListenHost:  req.MixedListenHost,
				MixedPort:        req.MixedPort,
				AllowLAN:         req.AllowLAN,
				ClashAPIAddr:     req.ClashAPIAddr,
				ClashAPISecret:   req.ClashAPISecret,
				DefaultMode:      req.DefaultMode,
				CacheFilePath:    req.CacheFilePath,
			})
			if cerr != nil {
				return proxy.CompileResult{}, cerr
			}
			return proxy.CompileResult{
				ConfigJSON:   compiled.ConfigJSON,
				ExtraSecrets: compiled.ExtraSecrets,
				DirectTag:    compiled.DirectTag,
				ProfileName:  compiled.ProfileName,
			}, nil
		},
		ScrubFunc: func(s string) string { return deps.Vault.ScrubText(s) },
		EmitFunc:  deps.Emit,
		SidecarCommandFunc: func(cctx context.Context, _ string, configPath string) *exec.Cmd {
			cmd := exec.CommandContext(cctx, exePath, "-test.run=^TestHelperAppFakeSidecar$", "--", "-c", configPath)
			cmd.Env = append(os.Environ(), "ROUTEHELM_APP_TEST_FAKE_SIDECAR=1", "ROUTEHELM_APP_TEST_MODE_LIST=Rule,Global,Direct")
			return cmd
		},
	})

	// 1. Invalid remote JSON MUST be rejected BEFORE saving.
	rec, _ := callProxyRPC(t, handler, "ProxyService.CreateManagedProfile", map[string]any{
		"name":      "Broken Remote",
		"type":      "remote",
		"remoteUrl": remoteSrv.URL + "/bad.json",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting invalid remote config, got %d: %s", rec.Code, rec.Body.String())
	}
	if list, _ := deps.ProxySvc.ListExternalProfiles(); len(list) != 0 {
		t.Fatalf("expected 0 saved profiles after failed validation, got %d", len(list))
	}

	// 2. Create valid remote profile with Basic-Auth credentials embedded in URL.
	authRemoteURL := strings.Replace(remoteSrv.URL, "http://", "http://subuser:UltraSecretPass42@", 1) + "/sub.json"
	rec, body := callProxyRPC(t, handler, "ProxyService.CreateManagedProfile", map[string]any{
		"name":                      "My Sub",
		"type":                      "remote",
		"remoteUrl":                 authRemoteURL,
		"autoUpdate":                true,
		"autoUpdateIntervalMinutes": 5, // clamped to 15
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("CreateManagedProfile(remote) failed: %d %s", rec.Code, rec.Body.String())
	}
	resMap, _ := body["result"].(map[string]any)
	remoteID, _ := resMap["id"].(string)
	remoteURLOut, _ := resMap["remoteUrl"].(string)
	if remoteID == "" || resMap["type"] != "remote" || strings.Contains(remoteURLOut, "UltraSecretPass42") {
		t.Fatalf("unexpected remote profile DTO: %+v", resMap)
	}
	if int(resMap["autoUpdateIntervalMinutes"].(float64)) != 15 {
		t.Fatalf("expected interval clamped to 15, got %v", resMap["autoUpdateIntervalMinutes"])
	}

	// Verify User-Agent and Basic Auth header were sent, and index.json contains NO plaintext password.
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("subuser:UltraSecretPass42"))
	mu.Lock()
	gotUA, gotAuth := lastUA, lastAuthHeader
	mu.Unlock()
	if gotUA != proxy.RemoteProfileUserAgent || gotAuth != wantAuth {
		t.Fatalf("expected UA=%q Auth=%q, got UA=%q Auth=%q", proxy.RemoteProfileUserAgent, wantAuth, gotUA, gotAuth)
	}
	indexBytes, err := os.ReadFile(proxy.ExternalProfilesIndexPath(deps.Paths.DataDir))
	if err != nil {
		t.Fatalf("read index.json: %v", err)
	}
	if strings.Contains(string(indexBytes), "UltraSecretPass42") {
		t.Fatalf("plaintext password leaked into index.json!")
	}
	if !strings.Contains(string(indexBytes), "vault://proxy/") {
		t.Fatalf("expected vault://proxy/ authSecretRef stored in index.json, got %s", string(indexBytes))
	}

	// 3. GetProfileContent reads cached offline JSON.
	rec, body = callProxyRPC(t, handler, "ProxyService.GetProfileContent", map[string]any{"id": remoteID})
	if rec.Code != http.StatusOK || body["result"] != validConfigV1 {
		t.Fatalf("unexpected GetProfileContent: code=%d body=%+v", rec.Code, body)
	}

	// 4. Create local profile with same name -> deduplicated to "My Sub (1)".
	rec, body = callProxyRPC(t, handler, "ProxyService.CreateManagedProfile", map[string]any{
		"name":    "My Sub",
		"type":    "local",
		"content": validConfigV1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("CreateManagedProfile(local) failed: %d %s", rec.Code, rec.Body.String())
	}
	localMap, _ := body["result"].(map[string]any)
	localID, _ := localMap["id"].(string)
	if localMap["name"] != "My Sub (1)" || localMap["type"] != "local" {
		t.Fatalf("expected deduplicated local profile 'My Sub (1)', got %+v", localMap)
	}

	// 5. Start Sidecar with active remote profile, then test unchanged vs changed RefreshRemoteProfile!
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	freePort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	lp := deps.Config.Get().LocalProxy
	lp.MixedPort = freePort
	_, _ = deps.ProxySvc.SaveSettings(lp)

	st, err := deps.ProxySvc.Start(ProxyStartRequest{
		SourceKind: proxy.SourceExternalFile,
		ProfileID:  remoteID,
	})
	if err != nil {
		t.Fatalf("Start remote profile: %v", err)
	}
	defer func() { _, _ = deps.ProxySvc.Stop() }()
	origPID := st.PID

	// Refresh with UNCHANGED content -> Vault Basic-Auth sent, NO reload (same PID).
	mu.Lock()
	lastAuthHeader = ""
	mu.Unlock()
	rec, _ = callProxyRPC(t, handler, "ProxyService.RefreshRemoteProfile", map[string]any{"id": remoteID})
	if rec.Code != http.StatusOK {
		t.Fatalf("RefreshRemoteProfile(unchanged) failed: %d %s", rec.Code, rec.Body.String())
	}
	mu.Lock()
	gotAuthAfterRefresh := lastAuthHeader
	mu.Unlock()
	if gotAuthAfterRefresh != wantAuth {
		t.Fatalf("expected Vault-resolved Basic Auth header on refresh, got %q", gotAuthAfterRefresh)
	}
	if curSt, _ := deps.ProxySvc.GetStatus(); curSt.PID != origPID {
		t.Fatalf("expected NO hot-reload when remote content unchanged, origPID=%d curPID=%d", origPID, curSt.PID)
	}

	// Refresh with CHANGED content -> updates offline cache & hot-reloads Sidecar (new PID)!
	mu.Lock()
	servedBody = validConfigV2
	mu.Unlock()
	rec, _ = callProxyRPC(t, handler, "ProxyService.RefreshRemoteProfile", map[string]any{"id": remoteID})
	if rec.Code != http.StatusOK {
		t.Fatalf("RefreshRemoteProfile(changed) failed: %d %s", rec.Code, rec.Body.String())
	}
	curSt, _ := deps.ProxySvc.GetStatus()
	if !curSt.Running || curSt.PID == origPID {
		t.Fatalf("expected Sidecar hot-reloaded after remote content changed, origPID=%d cur=%+v", origPID, curSt)
	}
	updatedContent, err := deps.ProxySvc.GetProfileContent(remoteID)
	if err != nil || updatedContent != validConfigV2 {
		t.Fatalf("expected updated cached content V2, got err=%v content=%q", err, updatedContent)
	}

	// 6. UpdateManagedProfile on local profile updates content cleanly.
	rec, _ = callProxyRPC(t, handler, "ProxyService.UpdateManagedProfile", map[string]any{
		"id":      localID,
		"name":    "Local Edited",
		"content": validConfigV2,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("UpdateManagedProfile(local) failed: %d %s", rec.Code, rec.Body.String())
	}
	localContent, _ := deps.ProxySvc.GetProfileContent(localID)
	if localContent != validConfigV2 {
		t.Fatalf("expected local edited content persisted")
	}

	// 7. Auto-update scheduler: backdate LastUpdated > interval -> runDueRemoteProfileUpdates fetches it!
	profRec, authRef, _, _ := deps.Proxy.GetExternalProfileRecord(remoteID)
	profRec.LastUpdated = time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	_, _ = deps.Proxy.UpsertManagedProfile(profRec, authRef, false)

	mu.Lock()
	beforeAutoFetches := fetchCount
	mu.Unlock()
	if n := deps.ProxySvc.runDueRemoteProfileUpdates(context.Background()); n != 1 {
		t.Fatalf("expected runDueRemoteProfileUpdates to refresh 1 due remote profile, got %d", n)
	}
	mu.Lock()
	afterAutoFetches := fetchCount
	mu.Unlock()
	if afterAutoFetches != beforeAutoFetches+1 {
		t.Fatalf("expected 1 fetch from auto-updater, got %d -> %d", beforeAutoFetches, afterAutoFetches)
	}

	// 8. Deleting active remote profile removes its managed file, Vault credential, and falls back ActiveProfileID to localID.
	managedPath := profRec.Path
	rec, _ = callProxyRPC(t, handler, "ProxyService.DeleteExternalProfile", map[string]any{"id": remoteID})
	if rec.Code != http.StatusOK {
		t.Fatalf("DeleteExternalProfile(remote) failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, statErr := os.Stat(managedPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected managed remote profile file deleted on delete, stat err=%v", statErr)
	}
	if _, _, verr := deps.Vault.Resolve(context.Background(), authRef); verr == nil {
		t.Fatalf("expected Vault authSecretRef %q deleted after profile deletion", authRef)
	}
	if gotActive := deps.Config.Get().LocalProxy.ActiveProfileID; gotActive != localID {
		t.Fatalf("expected ActiveProfileID fallback to remaining profile %q, got %q", localID, gotActive)
	}
}

func TestProxyService_DynamicModeListAndSTUNRPC(t *testing.T) {
	deps := newTestProxyDeps(t)
	handler := NewHTTPHandler(deps, nil)

	// Start local UDP mock STUN responder returning XOR-MAPPED-ADDRESS 198.51.100.25:43210.
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp4 mock stun: %v", err)
	}
	defer func() { _ = pc.Close() }()
	go func() {
		buf := make([]byte, 1500)
		for {
			n, addr, rerr := pc.ReadFrom(buf)
			if rerr != nil {
				return
			}
			if n < 20 {
				continue
			}
			const magic uint32 = 0x2112A442
			pkt := make([]byte, 32)
			binary.BigEndian.PutUint16(pkt[0:2], 0x0101)
			binary.BigEndian.PutUint16(pkt[2:4], 12)
			binary.BigEndian.PutUint32(pkt[4:8], magic)
			copy(pkt[8:20], buf[8:20])
			binary.BigEndian.PutUint16(pkt[20:22], 0x0020)
			binary.BigEndian.PutUint16(pkt[22:24], 8)
			pkt[25] = 0x01
			binary.BigEndian.PutUint16(pkt[26:28], uint16(43210)^uint16(magic>>16))
			ip4 := net.ParseIP("198.51.100.25").To4()
			var cookie [4]byte
			binary.BigEndian.PutUint32(cookie[:], magic)
			for i := 0; i < 4; i++ {
				pkt[28+i] = ip4[i] ^ cookie[i]
			}
			_, _ = pc.WriteTo(pkt, addr)
		}
	}()

	// 1. RunSTUNTest over HTTP RPC succeeds against local UDP mock responder.
	rec, body := callProxyRPC(t, handler, "ProxyService.RunSTUNTest", map[string]any{
		"server": pc.LocalAddr().String(),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("RunSTUNTest failed: %d %s", rec.Code, rec.Body.String())
	}
	stunRes, _ := body["result"].(map[string]any)
	if stunRes["reachable"] != true || stunRes["mappedAddress"] != "198.51.100.25:43210" {
		t.Fatalf("unexpected STUN RPC result: %+v", stunRes)
	}

	// Invalid server syntax -> 400.
	rec, _ = callProxyRPC(t, handler, "ProxyService.RunSTUNTest", map[string]any{
		"server": "bad\nserver",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid STUN server, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Dynamic custom ModeList via HTTP RPC SetMode.
	exePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	var started atomic.Bool
	deps.Proxy = proxy.NewManager(proxy.ManagerConfig{
		DataDir:         deps.Paths.DataDir,
		CacheDir:        deps.Paths.CacheDir,
		SysProxyBackend: &fakeAppSysProxyBackend{},
		GuardSpawner:    noopGuardSpawner{},
		ResolveKernelFunc: func(_ string) proxy.KernelInfo {
			return proxy.KernelInfo{Installed: true, Path: exePath, Source: "managed", Version: "1.14.3"}
		},
		CompileFunc: func(_ context.Context, req proxy.CompileRequest) (proxy.CompileResult, error) {
			started.Store(true)
			raw, _ := json.Marshal(map[string]any{
				"experimental": map[string]any{
					"clash_api": map[string]any{
						"external_controller": req.ClashAPIAddr,
						"secret":              req.ClashAPISecret,
						"default_mode":        "Rule",
					},
				},
			})
			return proxy.CompileResult{ConfigJSON: raw, ProfileName: "CustomModes"}, nil
		},
		EmitFunc: deps.Emit,
		SidecarCommandFunc: func(cctx context.Context, _ string, configPath string) *exec.Cmd {
			cmd := exec.CommandContext(cctx, exePath, "-test.run=^TestHelperAppFakeSidecar$", "--", "-c", configPath)
			cmd.Env = append(os.Environ(), "ROUTEHELM_APP_TEST_FAKE_SIDECAR=1", "ROUTEHELM_APP_TEST_MODE_LIST=CN,Gaming,Rule")
			return cmd
		},
	})

	extPath := filepath.Join(t.TempDir(), "custom-modes.json")
	_ = os.WriteFile(extPath, []byte(`{"outbounds":[{"type":"direct","tag":"Direct"}]}`), 0o600)
	prof, err := deps.ProxySvc.ImportExternalProfile(ProxyImportExternalRequest{Name: "Custom", Path: extPath})
	if err != nil {
		t.Fatalf("ImportExternalProfile: %v", err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	freePort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	lp := deps.Config.Get().LocalProxy
	lp.MixedPort = freePort
	_, _ = deps.ProxySvc.SaveSettings(lp)

	st, err := deps.ProxySvc.Start(ProxyStartRequest{
		SourceKind: proxy.SourceExternalFile,
		ProfileID:  prof.ID,
	})
	if err != nil || !started.Load() {
		t.Fatalf("Start custom modes failed: %v", err)
	}
	defer func() { _, _ = deps.ProxySvc.Stop() }()
	if len(st.ModeList) != 3 || st.ModeList[1] != "Gaming" || !st.HasGroups || st.GroupCount != 1 {
		t.Fatalf("unexpected custom ModeList/HasGroups on Start: %+v", st)
	}

	// Lowercase "gaming" -> matches canonical "Gaming" -> 200 OK.
	rec, body = callProxyRPC(t, handler, "ProxyService.SetMode", map[string]any{"mode": "gaming"})
	if rec.Code != http.StatusOK {
		t.Fatalf("SetMode(gaming) failed: %d %s", rec.Code, rec.Body.String())
	}
	if mRes, _ := body["result"].(map[string]any); mRes["mode"] != "Gaming" {
		t.Fatalf("expected canonical mode Gaming, got %+v", mRes)
	}

	// Unknown mode while running -> 400 invalid_mode.
	rec, body = callProxyRPC(t, handler, "ProxyService.SetMode", map[string]any{"mode": "not_in_list"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for mode not in ModeList, got %d: %s", rec.Code, rec.Body.String())
	}
	if errObj, _ := body["error"].(map[string]any); errObj["code"] != "invalid_mode" {
		t.Fatalf("expected error.code=invalid_mode, got %+v", errObj)
	}

	// Switching from custom external mode ("Gaming") to subscription_profile must fall back to standard mode
	// instead of passing "Gaming" into CompileForSidecar(subscription_profile).
	if _, err := deps.Store.UpsertSubscriptionProfile(context.Background(), deps.Vault, store.SubscriptionProfileRecord{
		ID:               "sub-fallback-1",
		Name:             "Built-in Sub",
		TargetFormat:     "singbox_desktop",
		RoutingProfileID: subscription.OfficialRoutingProfileID,
	}); err != nil {
		t.Fatalf("UpsertSubscriptionProfile: %v", err)
	}
	subOpts, _, err := deps.ProxySvc.buildStartOptions(context.Background(), ProxyStartRequest{
		SourceKind: proxy.SourceSubscriptionProfile,
		ProfileID:  "sub-fallback-1",
		Mode:       "Gaming",
	})
	if err != nil {
		t.Fatalf("buildStartOptions(subscription_profile) after custom mode failed: %v", err)
	}
	if subOpts.Mode != proxy.ModeRule && subOpts.Mode != proxy.ModeGlobal && subOpts.Mode != proxy.ModeDirect {
		t.Fatalf("expected standard fallback mode for subscription_profile, got %q", subOpts.Mode)
	}
}
