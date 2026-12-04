package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/proxy"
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
		_ = json.NewEncoder(w).Encode(map[string]any{"mode": m})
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
	rec, _ = callProxyRPC(t, handler, "ProxyService.SetMode", map[string]any{"mode": "invalid_mode"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid mode, got %d: %s", rec.Code, rec.Body.String())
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

	_, zhLabels := resolveTrayMenuLabels(deps)
	if zhLabels.LocalProxy == "" || zhLabels.ModeRule == "" || zhLabels.SystemProxyOff == "" {
		t.Fatalf("missing zh tray proxy labels: %+v", zhLabels)
	}
	if _, err := deps.I18nSvc.SetUILocale("en-US"); err != nil {
		t.Fatalf("SetUILocale: %v", err)
	}
	_, enLabels := resolveTrayMenuLabels(deps)
	if enLabels.LocalProxy == "" || enLabels.ModeGlobal == "" || enLabels.SystemProxyOn == "" {
		t.Fatalf("missing en tray proxy labels: %+v", enLabels)
	}
	if tip := buildTrayTooltip(deps); !strings.Contains(tip, "RouteHelm") {
		t.Fatalf("unexpected tray tooltip: %q", tip)
	}
}
