package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestHelperFakeSidecarProcess is invoked as a subprocess by manager tests to emulate
// a real sing-box sidecar (serving authenticated Clash API + local HTTP proxy).
func TestHelperFakeSidecarProcess(t *testing.T) {
	if os.Getenv("ROUTEHELM_TEST_FAKE_SIDECAR") != "1" {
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
		Inbounds []struct {
			Listen     string `json:"listen"`
			ListenPort int    `json:"listen_port"`
		} `json:"inbounds"`
		Experimental struct {
			ClashAPI struct {
				ExternalController string `json:"external_controller"`
				Secret             string `json:"secret"`
				DefaultMode        string `json:"default_mode"`
			} `json:"clash_api"`
		} `json:"experimental"`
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

	// Emit a stdout log line containing both a node secret and the Clash API secret to test scrubbing,
	// plus a realistic sing-box 1.14.3 ANSI-colored stderr line containing clashAddr.
	fmt.Printf("fake-sing-box booted secret=%s nodeSecret=NODE_ULTRA_SECRET_999\n", secret)
	fmt.Fprintf(os.Stderr, "\x1b[36mINFO\x1b[0m[0000] clash-api: restful api listening at %s\n", clashAddr)

	if os.Getenv("ROUTEHELM_TEST_FAIL_BOOT") == "1" {
		fmt.Fprintf(os.Stderr, "\x1b[31mFATAL\x1b[0m[0000] start failed on %s: invalid config\n", clashAddr)
		os.Exit(7)
	}

	// Start minimal local HTTP proxy inbound on MixedPort for RunConnectivityChecks tests.
	if len(doc.Inbounds) > 0 && doc.Inbounds[0].ListenPort > 0 {
		listenHost := doc.Inbounds[0].Listen
		if listenHost == "" {
			listenHost = "127.0.0.1"
		}
		proxyAddr := net.JoinHostPort(listenHost, strconv.Itoa(doc.Inbounds[0].ListenPort))
		proxyLn, perr := net.Listen("tcp", proxyAddr)
		if perr != nil {
			os.Exit(5)
		}
		go func() {
			_ = http.Serve(proxyLn, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodConnect {
					destConn, derr := net.DialTimeout("tcp", r.Host, 3*time.Second)
					if derr != nil {
						http.Error(w, derr.Error(), http.StatusBadGateway)
						return
					}
					hj, ok := w.(http.Hijacker)
					if !ok {
						_ = destConn.Close()
						return
					}
					clientConn, _, herr := hj.Hijack()
					if herr != nil {
						_ = destConn.Close()
						return
					}
					_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
					go func() {
						_, _ = io.Copy(destConn, clientConn)
						_ = destConn.Close()
					}()
					go func() {
						_, _ = io.Copy(clientConn, destConn)
						_ = clientConn.Close()
					}()
					return
				}
				// Plain HTTP proxy forwarding
				req, rerr := http.NewRequestWithContext(r.Context(), r.Method, r.RequestURI, r.Body)
				if rerr != nil {
					http.Error(w, rerr.Error(), http.StatusBadRequest)
					return
				}
				resp, rerr := http.DefaultTransport.RoundTrip(req)
				if rerr != nil {
					http.Error(w, rerr.Error(), http.StatusBadGateway)
					return
				}
				defer func() { _ = resp.Body.Close() }()
				for k, vals := range resp.Header {
					for _, v := range vals {
						w.Header().Add(k, v)
					}
				}
				w.WriteHeader(resp.StatusCode)
				_, _ = io.Copy(w, resp.Body)
			}))
		}()
	}

	var mu sync.Mutex
	selected := "Tokyo-01"
	var connPolls atomic.Int64

	clashLn, err := net.Listen("tcp", clashAddr)
	if err != nil {
		os.Exit(6)
	}
	mux := http.NewServeMux()
	authWrap := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+secret {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("/configs", authWrap(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPatch {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["mode"] != "" {
				mode = body["mode"]
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		resp := map[string]any{"mode": mode, "mixed-port": doc.Inbounds[0].ListenPort}
		if rawList := strings.TrimSpace(os.Getenv("ROUTEHELM_TEST_MODE_LIST")); rawList != "" {
			parts := strings.Split(rawList, ",")
			resp["mode-list"] = parts
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))

	mux.HandleFunc("/proxies", authWrap(func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("ROUTEHELM_TEST_NO_GROUPS") == "1" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxies": map[string]any{
					"Direct": map[string]any{"name": "Direct", "type": "Direct"},
				},
			})
			return
		}
		mu.Lock()
		curSel := selected
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"proxies": map[string]any{
				"Proxy": map[string]any{
					"name": "Proxy",
					"type": "Selector",
					"now":  curSel,
					"all":  []string{"Tokyo-01", "Direct"},
				},
				"Tokyo-01": map[string]any{
					"name":    "Tokyo-01",
					"type":    "VLESS",
					"history": []map[string]any{{"delay": 33}},
				},
				"Direct": map[string]any{
					"name": "Direct",
					"type": "Direct",
				},
			},
		})
	}))

	mux.HandleFunc("/proxies/", authWrap(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			selected = body["name"]
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]int{"delay": 33})
	}))

	mux.HandleFunc("/connections", authWrap(func(w http.ResponseWriter, r *http.Request) {
		n := connPolls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"uploadTotal":   n * 100,
			"downloadTotal": n * 250,
			"connections": []map[string]any{
				{
					"id":       "active-1",
					"upload":   100,
					"download": 250,
					"start":    "2026-12-03T10:00:00Z",
					"chains":   []string{"Proxy", "Tokyo-01"},
					"rule":     "DOMAIN-SUFFIX",
					"metadata": map[string]any{"host": "api.anthropic.com", "network": "tcp"},
				},
			},
		})
	}))

	mux.HandleFunc("/rules", authWrap(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"rules": []map[string]string{
				{"type": "IPCIDR", "payload": "203.0.113.10/32", "proxy": "Direct"},
				{"type": "DOMAIN", "payload": "probe.routehelm.test", "proxy": "Direct"},
				{"type": "DOMAIN-SUFFIX", "payload": "github.com", "proxy": "Proxy"},
			},
		})
	}))

	mux.HandleFunc("/traffic", authWrap(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				_, _ = w.Write([]byte("{\"up\":128,\"down\":512}\n"))
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}))

	mux.HandleFunc("/memory", authWrap(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				_, _ = w.Write([]byte("{\"inuse\":16777216}\n"))
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}))

	mux.HandleFunc("/logs", authWrap(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{\"type\":\"info\",\"payload\":\"clash-stream token=NODE_ULTRA_SECRET_999\"}\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))

	// Optional crash trigger for Layer 2 unexpected-exit testing.
	if crashMs, _ := strconv.Atoi(os.Getenv("ROUTEHELM_TEST_CRASH_AFTER_MS")); crashMs > 0 {
		go func() {
			time.Sleep(time.Duration(crashMs) * time.Millisecond)
			os.Exit(42)
		}()
	}

	_ = http.Serve(clashLn, mux)
	os.Exit(0)
}

func newFakeSidecarCmdFunc(crashAfterMs int) func(ctx context.Context, binPath, configPath string) *exec.Cmd {
	return func(ctx context.Context, _ string, configPath string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperFakeSidecarProcess", "--", "-c", configPath)
		cmd.Env = append(os.Environ(), "ROUTEHELM_TEST_FAKE_SIDECAR=1")
		if crashAfterMs > 0 {
			cmd.Env = append(cmd.Env, fmt.Sprintf("ROUTEHELM_TEST_CRASH_AFTER_MS=%d", crashAfterMs))
		}
		return cmd
	}
}

func makeFakeCompileFunc(t *testing.T, observedSecret *string, observedClashAddr *string) func(ctx context.Context, req CompileRequest) (CompileResult, error) {
	return func(_ context.Context, req CompileRequest) (CompileResult, error) {
		if observedSecret != nil {
			*observedSecret = req.ClashAPISecret
		}
		if observedClashAddr != nil {
			*observedClashAddr = req.ClashAPIAddr
		}
		doc := map[string]any{
			"inbounds": []map[string]any{
				{
					"type":        "mixed",
					"tag":         "mixed-in",
					"listen":      req.MixedListenHost,
					"listen_port": req.MixedPort,
				},
			},
			"experimental": map[string]any{
				"clash_api": map[string]any{
					"external_controller": req.ClashAPIAddr,
					"secret":              req.ClashAPISecret,
					"default_mode":        req.DefaultMode,
				},
			},
		}
		raw, err := json.Marshal(doc)
		if err != nil {
			return CompileResult{}, err
		}
		return CompileResult{
			ConfigJSON:          raw,
			ExtraSecrets:        []string{"NODE_ULTRA_SECRET_999"},
			AntiLoopHostCount:   1,
			AntiLoopProbeDomain: "probe.routehelm.test",
			AntiLoopCIDRs:       []string{"203.0.113.10/32"},
			AntiLoopDomains:     []string{"probe.routehelm.test"},
			ProfileName:         "Test Profile",
		}, nil
	}
}

func TestManager_PortConflictDetection(t *testing.T) {
	// Occupy a local port first.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	backend := &memorySysProxyBackend{}

	mgr := NewManager(ManagerConfig{
		DataDir:         dataDir,
		CacheDir:        cacheDir,
		SysProxyBackend: backend,
		GuardSpawner:    &mockGuardSpawner{},
		ResolveKernelFunc: func(string) KernelInfo {
			return KernelInfo{Installed: true, Path: "/fake/sing-box", Source: "managed", Version: "1.12.0"}
		},
		CompileFunc: makeFakeCompileFunc(t, nil, nil),
	})

	st, err := mgr.Start(context.Background(), StartOptions{
		SourceKind:        SourceSubscriptionProfile,
		ProfileID:         "p1",
		MixedListenHost:   "127.0.0.1",
		MixedPort:         busyPort,
		Mode:              ModeRule,
		EnableSystemProxy: true,
	})
	if !errors.Is(err, ErrPortInUse) {
		t.Fatalf("expected ErrPortInUse, got err=%v", err)
	}
	var portErr *PortInUseError
	if !errors.As(err, &portErr) || portErr.Port != busyPort {
		t.Fatalf("expected structured PortInUseError for port %d, got %v", busyPort, err)
	}
	if !strings.Contains(err.Error(), strconv.Itoa(busyPort)) {
		t.Fatalf("expected error message to mention port %d, got %q", busyPort, err.Error())
	}
	if st.Running || st.State != StateError {
		t.Fatalf("expected state=error running=false, got %+v", st)
	}
	if backend.Snapshot().Enabled {
		t.Fatalf("system proxy must NOT be enabled when port pre-check fails")
	}
}

func TestManager_StartStopLifecycleScrubbingAndConnectivity(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	origProxy := SysProxyState{Enabled: false, Bypass: "orig-bypass", HasBypass: true}
	backend := &memorySysProxyBackend{current: origProxy}
	spawner := &mockGuardSpawner{}

	// Target HTTP server to verify RunConnectivityChecks dials through the active local proxy.
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer targetSrv.Close()

	port, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocate port: %v", err)
	}

	var clashSecret string
	var clashAddr string
	mgr := NewManager(ManagerConfig{
		DataDir:            dataDir,
		CacheDir:           cacheDir,
		SysProxyBackend:    backend,
		GuardSpawner:       spawner,
		SidecarCommandFunc: newFakeSidecarCmdFunc(0),
		ResolveKernelFunc: func(string) KernelInfo {
			return KernelInfo{Installed: true, Path: "fake-sing-box", Source: "managed", Version: "1.12.1"}
		},
		CompileFunc:  makeFakeCompileFunc(t, &clashSecret, &clashAddr),
		PollInterval: 50 * time.Millisecond,
		EmitThrottle: 20 * time.Millisecond,
	})

	ctx := context.Background()
	st, err := mgr.Start(ctx, StartOptions{
		SourceKind:        SourceSubscriptionProfile,
		ProfileID:         "prof-1",
		MixedListenHost:   "127.0.0.1",
		MixedPort:         port,
		Mode:              ModeRule,
		EnableSystemProxy: true,
		SystemProxyBypass: "*.local-dev",
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _, _ = mgr.Stop(context.Background()) }()

	if !st.Running || st.State != StateRunning || st.PID <= 0 {
		t.Fatalf("unexpected running status: %+v", st)
	}
	if !st.SystemProxyEnabled || !st.SysProxyGuardActive {
		t.Fatalf("expected system proxy & guard active, got %+v", st)
	}
	if len(clashSecret) != 64 {
		t.Fatalf("expected random 64-char hex clash secret, got len=%d", len(clashSecret))
	}

	// Verify runtime-config.json is in CacheDir/singbox and NOT in DataDir.
	cfgPath := RuntimeConfigPath(cacheDir)
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("expected runtime-config.json in cacheDir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "runtime-config.json")); !os.IsNotExist(err) {
		t.Fatalf("runtime-config.json must never be written to DataDir")
	}

	// Verify mode hot-switch & groups & anti-loop rules tagging.
	if err := mgr.SetMode(ctx, ModeGlobal); err != nil {
		t.Fatalf("SetMode error: %v", err)
	}
	if mgr.Status().Mode != ModeGlobal {
		t.Fatalf("expected status mode global, got %s", mgr.Status().Mode)
	}

	groups, err := mgr.GetGroups(ctx)
	if err != nil || len(groups) != 1 || groups[0].Name != "Proxy" {
		t.Fatalf("unexpected GetGroups: %+v err=%v", groups, err)
	}

	rules, err := mgr.GetRules(ctx)
	if err != nil || len(rules) != 3 {
		t.Fatalf("unexpected GetRules: %+v err=%v", rules, err)
	}
	if !rules[0].AntiLoop || !rules[1].AntiLoop || rules[2].AntiLoop {
		t.Fatalf("expected first 2 rules flagged AntiLoop=true and 3rd false, got %+v", rules)
	}

	// Verify log scrubbing of Clash secret, Clash API address, ExtraSecrets, ANSI stripping, and stderr level parsing.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(mgr.GetLogs(0)) >= 3 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	logs := mgr.GetLogs(0)
	if len(logs) == 0 {
		t.Fatalf("expected scrubbed logs from fake sidecar")
	}
	foundClashAPIInfo := false
	for _, entry := range logs {
		if strings.Contains(entry.Payload, clashSecret) ||
			strings.Contains(entry.Payload, clashAddr) ||
			strings.Contains(entry.Payload, "NODE_ULTRA_SECRET_999") {
			t.Fatalf("secret or clashAddr leaked into manager logs: %q", entry.Payload)
		}
		if strings.Contains(entry.Payload, "\x1b[") {
			t.Fatalf("ANSI escape code leaked into manager logs: %q", entry.Payload)
		}
		if strings.Contains(entry.Payload, "restful api listening at [REDACTED]") {
			foundClashAPIInfo = true
			if entry.Level != "INFO" {
				t.Fatalf("expected stderr sing-box INFO line parsed as INFO, got %q (%q)", entry.Level, entry.Payload)
			}
		}
	}
	if !foundClashAPIInfo {
		t.Fatalf("expected scrubbed clash-api INFO stderr line in logs, got %+v", logs)
	}

	// Verify real connectivity check through active local mixed HTTP proxy.
	checks := mgr.RunConnectivityChecks(ctx, []ConnectivityTarget{
		{Target: "LocalTest", URL: targetSrv.URL},
	})
	if len(checks) != 1 || !checks[0].Reachable || checks[0].LatencyMs <= 0 {
		t.Fatalf("expected reachable connectivity check through local proxy, got %+v", checks)
	}

	// Stop cleanly and verify ephemeral config + PID + system proxy restoration.
	stopped, err := mgr.Stop(ctx)
	if err != nil {
		t.Fatalf("Stop error: %v", err)
	}
	if stopped.Running || stopped.State != StateStopped || stopped.SystemProxyEnabled {
		t.Fatalf("unexpected stopped status: %+v", stopped)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("expected runtime-config.json deleted after Stop")
	}
	if _, err := os.Stat(SidecarPIDPath(cacheDir)); !os.IsNotExist(err) {
		t.Fatalf("expected sidecar.pid deleted after Stop")
	}
	if backend.Snapshot().Enabled || backend.Snapshot().Bypass != "orig-bypass" {
		t.Fatalf("expected original system proxy restored after Stop, got %+v", backend.Snapshot())
	}
}

func TestManager_UnexpectedChildExitRestoresSystemProxy(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	origProxy := SysProxyState{Enabled: false, Bypass: "clean-before-crash", HasBypass: true}
	backend := &memorySysProxyBackend{current: origProxy}

	port, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocate port: %v", err)
	}

	mgr := NewManager(ManagerConfig{
		DataDir:            dataDir,
		CacheDir:           cacheDir,
		SysProxyBackend:    backend,
		GuardSpawner:       &mockGuardSpawner{},
		SidecarCommandFunc: newFakeSidecarCmdFunc(300), // crashes 300ms after boot
		ResolveKernelFunc: func(string) KernelInfo {
			return KernelInfo{Installed: true, Path: "fake-sing-box", Source: "managed", Version: "1.12.1"}
		},
		CompileFunc:  makeFakeCompileFunc(t, nil, nil),
		PollInterval: 50 * time.Millisecond,
	})

	if _, err := mgr.Start(context.Background(), StartOptions{
		SourceKind:        SourceSubscriptionProfile,
		ProfileID:         "crash-test",
		MixedListenHost:   "127.0.0.1",
		MixedPort:         port,
		Mode:              ModeRule,
		EnableSystemProxy: true,
	}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if !backend.Snapshot().Enabled {
		t.Fatalf("expected system proxy enabled before crash")
	}

	// Wait for unexpected exit watcher to fire and auto-restore system proxy.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.Status()
		if st.State == StateError && !st.Running && !st.SystemProxyEnabled {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	st := mgr.Status()
	if st.State != StateError || st.Running || st.SystemProxyEnabled {
		t.Fatalf("expected auto-recovery to state=error and systemProxyEnabled=false, got %+v", st)
	}
	if backend.Snapshot().Enabled || backend.Snapshot().Bypass != "clean-before-crash" {
		t.Fatalf("expected OS system proxy auto-restored on unexpected child exit, got %+v", backend.Snapshot())
	}
	if _, err := os.Stat(RuntimeConfigPath(cacheDir)); !os.IsNotExist(err) {
		t.Fatalf("expected runtime-config.json deleted after unexpected exit")
	}
	if _, err := os.Stat(SysProxyBackupPath(cacheDir)); !os.IsNotExist(err) {
		t.Fatalf("expected sysproxy-backup.json deleted after auto-restore")
	}
}

func TestManager_WindowHiddenStreamThrottling(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	port, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocate port: %v", err)
	}

	var trafficEmits atomic.Int64
	var connEmits atomic.Int64
	var statusEmits atomic.Int64

	mgr := NewManager(ManagerConfig{
		DataDir:            dataDir,
		CacheDir:           cacheDir,
		SysProxyBackend:    &memorySysProxyBackend{},
		GuardSpawner:       &mockGuardSpawner{},
		SidecarCommandFunc: newFakeSidecarCmdFunc(0),
		ResolveKernelFunc: func(string) KernelInfo {
			return KernelInfo{Installed: true, Path: "fake-sing-box", Source: "managed", Version: "1.12.1"}
		},
		CompileFunc:  makeFakeCompileFunc(t, nil, nil),
		PollInterval: 35 * time.Millisecond,
		EmitThrottle: 20 * time.Millisecond,
		EmitFunc: func(event string, _ any) {
			switch event {
			case EventProxyTraffic:
				trafficEmits.Add(1)
			case EventProxyConnections:
				connEmits.Add(1)
			case EventProxyStatus:
				statusEmits.Add(1)
			}
		},
	})

	if _, err := mgr.Start(context.Background(), StartOptions{
		SourceKind:      SourceSubscriptionProfile,
		ProfileID:       "throttle-test",
		MixedListenHost: "127.0.0.1",
		MixedPort:       port,
		Mode:            ModeRule,
	}); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _, _ = mgr.Stop(context.Background()) }()

	// Wait until visible emissions start flowing.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if trafficEmits.Load() >= 2 && connEmits.Load() >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if trafficEmits.Load() < 2 || connEmits.Load() < 2 {
		t.Fatalf("expected active traffic & connection emits while visible, got traffic=%d conn=%d",
			trafficEmits.Load(), connEmits.Load())
	}

	// Hide window -> pause emissions and /connections polling.
	mgr.SetWindowHidden(true)
	time.Sleep(40 * time.Millisecond) // let any in-flight tick settle
	tSnap := trafficEmits.Load()
	cSnap := connEmits.Load()

	time.Sleep(200 * time.Millisecond)
	if trafficEmits.Load() != tSnap || connEmits.Load() != cSnap {
		t.Fatalf("expected paused emits while window hidden: traffic %d->%d, conn %d->%d",
			tSnap, trafficEmits.Load(), cSnap, connEmits.Load())
	}

	// Show window again -> immediate sync + resumed emissions.
	sBefore := statusEmits.Load()
	mgr.SetWindowHidden(false)

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if trafficEmits.Load() > tSnap && connEmits.Load() > cSnap && statusEmits.Load() > sBefore {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if trafficEmits.Load() <= tSnap || connEmits.Load() <= cSnap || statusEmits.Load() <= sBefore {
		t.Fatalf("expected resumed emits after SetWindowHidden(false): traffic %d->%d conn %d->%d status %d->%d",
			tSnap, trafficEmits.Load(), cSnap, connEmits.Load(), sBefore, statusEmits.Load())
	}
}

func TestManager_ExternalProfilesCRUD(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	extDir := t.TempDir()

	validJSON := filepath.Join(extDir, "custom.jsonc")
	if err := os.WriteFile(validJSON, []byte("// comment\n{\"outbounds\":[]}\n"), 0o600); err != nil {
		t.Fatalf("write valid jsonc: %v", err)
	}
	badExt := filepath.Join(extDir, "notes.txt")
	_ = os.WriteFile(badExt, []byte("hello"), 0o600)
	internalSettings := filepath.Join(extDir, "settings.json")
	_ = os.WriteFile(internalSettings, []byte("{}"), 0o600)

	mgr := NewManager(ManagerConfig{
		DataDir:         dataDir,
		CacheDir:        cacheDir,
		SysProxyBackend: &memorySysProxyBackend{},
		GuardSpawner:    &mockGuardSpawner{},
	})

	// Reject invalid paths.
	for _, bad := range []string{"", `\\server\share\cfg.json`, badExt, internalSettings, filepath.Join(extDir, "missing.json")} {
		if _, err := mgr.RegisterExternalProfile("bad", bad); !errors.Is(err, ErrInvalidProfilePath) {
			t.Fatalf("expected ErrInvalidProfilePath for %q, got %v", bad, err)
		}
	}

	prof, err := mgr.RegisterExternalProfile("My External Config", validJSON)
	if err != nil {
		t.Fatalf("RegisterExternalProfile error: %v", err)
	}
	if prof.ID == "" || prof.Name != "My External Config" {
		t.Fatalf("unexpected profile: %+v", prof)
	}

	// Re-registering same path updates name without duplicating.
	prof2, err := mgr.RegisterExternalProfile("Renamed External", validJSON)
	if err != nil {
		t.Fatalf("re-register error: %v", err)
	}
	if prof2.ID != prof.ID || prof2.Name != "Renamed External" {
		t.Fatalf("expected updated existing profile, got %+v", prof2)
	}

	list, err := mgr.ListExternalProfiles()
	if err != nil || len(list) != 1 || list[0].Name != "Renamed External" {
		t.Fatalf("unexpected list: %+v err=%v", list, err)
	}

	if err := mgr.DeleteExternalProfile(prof.ID); err != nil {
		t.Fatalf("DeleteExternalProfile error: %v", err)
	}
	list, err = mgr.ListExternalProfiles()
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty list after delete, got %+v err=%v", list, err)
	}
	// Original user file on disk must remain intact.
	if _, err := os.Stat(validJSON); err != nil {
		t.Fatalf("deleting external profile registration must not delete user file: %v", err)
	}
}

func TestManager_StartupFailurePreservesScrubbedLogs(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	port, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocate port: %v", err)
	}

	var clashSecret, clashAddr string
	mgr := NewManager(ManagerConfig{
		DataDir:         dataDir,
		CacheDir:        cacheDir,
		SysProxyBackend: &memorySysProxyBackend{},
		GuardSpawner:    &mockGuardSpawner{},
		SidecarCommandFunc: func(ctx context.Context, _ string, configPath string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperFakeSidecarProcess", "--", "-c", configPath)
			cmd.Env = append(os.Environ(), "ROUTEHELM_TEST_FAKE_SIDECAR=1", "ROUTEHELM_TEST_FAIL_BOOT=1")
			return cmd
		},
		ResolveKernelFunc: func(string) KernelInfo {
			return KernelInfo{Installed: true, Path: "fake-sing-box", Source: "managed", Version: "1.14.3"}
		},
		CompileFunc: makeFakeCompileFunc(t, &clashSecret, &clashAddr),
	})

	st, err := mgr.Start(context.Background(), StartOptions{
		SourceKind:      SourceSubscriptionProfile,
		ProfileID:       "fail-boot",
		MixedListenHost: "127.0.0.1",
		MixedPort:       port,
		Mode:            ModeRule,
	})
	if err == nil {
		t.Fatalf("expected Start failure when child exits during startup")
	}
	if st.Running || st.State != StateError {
		t.Fatalf("expected error state, got %+v", st)
	}
	if strings.Contains(st.LastError, clashAddr) || strings.Contains(st.LastError, clashSecret) {
		t.Fatalf("clashAddr/secret leaked into LastError: %q", st.LastError)
	}

	logs := mgr.GetLogs(0)
	if len(logs) == 0 {
		t.Fatalf("expected startup failure logs preserved in fallback log buffer")
	}
	foundFatal := false
	for _, entry := range logs {
		if strings.Contains(entry.Payload, clashAddr) || strings.Contains(entry.Payload, clashSecret) {
			t.Fatalf("clashAddr/secret leaked into startup failure logs: %q", entry.Payload)
		}
		if strings.Contains(entry.Payload, "\x1b[") {
			t.Fatalf("ANSI escape leaked into startup failure logs: %q", entry.Payload)
		}
		if strings.Contains(entry.Payload, "start failed on [REDACTED]: invalid config") {
			foundFatal = true
			if entry.Level != "ERROR" {
				t.Fatalf("expected FATAL line mapped to ERROR level, got %q", entry.Level)
			}
		}
	}
	if !foundFatal {
		t.Fatalf("expected scrubbed fatal diagnostic in preserved startup logs, got %+v", logs)
	}
}

func TestManager_AntiLoopRulesSingBox114Format(t *testing.T) {
	mgr := NewManager(ManagerConfig{
		DataDir:         t.TempDir(),
		CacheDir:        t.TempDir(),
		SysProxyBackend: &memorySysProxyBackend{},
		GuardSpawner:    &mockGuardSpawner{},
	})

	cidrs := toLowerSet([]string{"203.0.113.42/32", "198.51.100.7/32"})
	domains := toLowerSet([]string{"probe.example.org", "ssh.example.org"})

	cases := []struct {
		name string
		rule ProxyRuleDTO
		want bool
	}{
		{
			name: "sing-box 1.14 single ip_cidr with route(Direct)",
			rule: ProxyRuleDTO{Type: "default", Payload: "ip_cidr=203.0.113.42/32", Proxy: "route(Direct)"},
			want: true,
		},
		{
			name: "sing-box 1.14 multi ip_cidr bracket list",
			rule: ProxyRuleDTO{Type: "default", Payload: "ip_cidr=[203.0.113.42/32 198.51.100.7/32]", Proxy: "route(Direct)"},
			want: true,
		},
		{
			name: "sing-box 1.14 single domain with route(Direct)",
			rule: ProxyRuleDTO{Type: "default", Payload: "domain=probe.example.org", Proxy: "route(Direct)"},
			want: true,
		},
		{
			name: "sing-box 1.14 multi domain bracket list",
			rule: ProxyRuleDTO{Type: "default", Payload: "domain=[other.test ssh.example.org]", Proxy: "route(Direct)"},
			want: true,
		},
		{
			name: "sing-box 1.14 ip_is_private=true",
			rule: ProxyRuleDTO{Type: "default", Payload: "ip_is_private=true", Proxy: "route(Direct)"},
			want: true,
		},
		{
			name: "classic Clash IPCIDR Direct",
			rule: ProxyRuleDTO{Type: "IPCIDR", Payload: "203.0.113.42/32", Proxy: "Direct"},
			want: true,
		},
		{
			name: "non-Direct proxy must not match",
			rule: ProxyRuleDTO{Type: "default", Payload: "domain=probe.example.org", Proxy: "route(Proxy)"},
			want: false,
		},
		{
			name: "unrelated user rule",
			rule: ProxyRuleDTO{Type: "default", Payload: "domain_suffix=github.com", Proxy: "route(Proxy)"},
			want: false,
		},
		{
			name: "ip_is_private=false must not match",
			rule: ProxyRuleDTO{Type: "default", Payload: "ip_is_private=false", Proxy: "route(Direct)"},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := mgr.isAntiLoopRule(tc.rule, cidrs, domains)
			if got != tc.want {
				t.Fatalf("isAntiLoopRule(%+v) = %v, want %v", tc.rule, got, tc.want)
			}
		})
	}
}

func TestManager_ReloadCompileBeforeStopGlitchFreeAndNoResolveOnStatus(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	backend := &memorySysProxyBackend{}
	spawner := &mockGuardSpawner{}

	port, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocate port: %v", err)
	}

	var resolveCalls atomic.Int32
	var failCompile atomic.Bool
	baseCompile := makeFakeCompileFunc(t, nil, nil)

	mgr := NewManager(ManagerConfig{
		DataDir:            dataDir,
		CacheDir:           cacheDir,
		SysProxyBackend:    backend,
		GuardSpawner:       spawner,
		SidecarCommandFunc: newFakeSidecarCmdFunc(0),
		ResolveKernelFunc: func(string) KernelInfo {
			resolveCalls.Add(1)
			return KernelInfo{Installed: true, Path: "fake-sing-box", Source: "managed", Version: "1.14.3"}
		},
		CompileFunc: func(ctx context.Context, req CompileRequest) (CompileResult, error) {
			if failCompile.Load() {
				return CompileResult{}, errors.New("broken external profile jsonc")
			}
			res, err := baseCompile(ctx, req)
			res.DirectTag = "direct-custom"
			return res, err
		},
		PollInterval: 50 * time.Millisecond,
	})

	// 1. Start with System Proxy enabled.
	ctx := context.Background()
	st, err := mgr.Start(ctx, StartOptions{
		SourceKind:        SourceSubscriptionProfile,
		ProfileID:         "p1",
		MixedListenHost:   "127.0.0.1",
		MixedPort:         port,
		Mode:              ModeRule,
		EnableSystemProxy: true,
		SystemProxyBypass: "*.corp.local",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _, _ = mgr.Stop(context.Background()) }()
	firstPID := st.PID
	if !mgr.IsRunning() {
		t.Fatalf("expected IsRunning()=true")
	}

	// Verify Status() does NOT invoke ResolveKernelFunc (neither when running nor when stopped).
	beforeStatusResolve := resolveCalls.Load()
	for i := 0; i < 5; i++ {
		_ = mgr.Status()
	}
	if resolveCalls.Load() != beforeStatusResolve {
		t.Fatalf("Manager.Status() must not invoke ResolveKernelFunc, calls %d->%d", beforeStatusResolve, resolveCalls.Load())
	}

	// 2. Compile failure during Reload MUST NOT stop the running Sidecar or disable System Proxy!
	failCompile.Store(true)
	_, err = mgr.Reload(ctx, StartOptions{
		SourceKind:        SourceExternalFile,
		ProfileID:         "bad-ext",
		MixedListenHost:   "127.0.0.1",
		MixedPort:         port,
		Mode:              ModeRule,
		EnableSystemProxy: true,
		SystemProxyBypass: "*.corp.local",
	})
	if err == nil {
		t.Fatalf("expected Reload with failing compileFn to return error")
	}
	afterFail := mgr.Status()
	if !afterFail.Running || afterFail.PID != firstPID || !afterFail.SystemProxyEnabled {
		t.Fatalf("compile failure must leave running Sidecar & System Proxy intact: got %+v want pid=%d", afterFail, firstPID)
	}

	// 3. Valid Reload with same host/port/bypass & EnableSystemProxy=true keeps System Proxy + guard glitch-free!
	failCompile.Store(false)
	backend.mu.Lock()
	appliesBeforeReload := len(backend.applyHistory)
	backend.mu.Unlock()
	spawner.mu.Lock()
	spawnsBeforeReload := spawner.spawnCount
	spawner.mu.Unlock()

	reloaded, err := mgr.Reload(ctx, StartOptions{
		SourceKind:        SourceSubscriptionProfile,
		ProfileID:         "p1",
		MixedListenHost:   "127.0.0.1",
		MixedPort:         port,
		Mode:              ModeRule,
		EnableSystemProxy: true,
		SystemProxyBypass: "*.corp.local",
	})
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if !reloaded.Running || reloaded.PID == firstPID || !reloaded.SystemProxyEnabled {
		t.Fatalf("expected new PID running with SystemProxyEnabled=true, got %+v", reloaded)
	}
	backend.mu.Lock()
	appliesAfterReload := len(backend.applyHistory)
	backend.mu.Unlock()
	if appliesAfterReload != appliesBeforeReload {
		t.Fatalf("expected glitch-free Reload with unchanged host/port/bypass to skip backend.Apply, got %d->%d", appliesBeforeReload, appliesAfterReload)
	}
	spawner.mu.Lock()
	spawnsAfterReload := spawner.spawnCount
	spawner.mu.Unlock()
	if spawnsAfterReload != spawnsBeforeReload {
		t.Fatalf("expected glitch-free Reload to keep existing guard running without respawn, got %d->%d", spawnsBeforeReload, spawnsAfterReload)
	}

	// Verify custom DirectTag matching in isAntiLoopRule.
	cidrs := toLowerSet([]string{"203.0.113.10/32"})
	domains := toLowerSet([]string{"probe.routehelm.test"})
	if !mgr.isAntiLoopRule(ProxyRuleDTO{Type: "default", Payload: "ip_cidr=203.0.113.10/32", Proxy: "route(direct-custom)"}, cidrs, domains) {
		t.Fatalf("expected custom DirectTag route(direct-custom) to match isAntiLoopRule")
	}

	// 4. Reload with explicit EnableSystemProxy=false must disable System Proxy (NOT override with wasSysProxy).
	reloadedNoSys, err := mgr.Reload(ctx, StartOptions{
		SourceKind:        SourceSubscriptionProfile,
		ProfileID:         "p1",
		MixedListenHost:   "127.0.0.1",
		MixedPort:         port,
		Mode:              ModeRule,
		EnableSystemProxy: false,
	})
	if err != nil {
		t.Fatalf("Reload(EnableSystemProxy=false): %v", err)
	}
	if !reloadedNoSys.Running || reloadedNoSys.SystemProxyEnabled || backend.Snapshot().Enabled {
		t.Fatalf("expected explicit EnableSystemProxy=false respected on Reload, got st=%+v backend=%+v", reloadedNoSys, backend.Snapshot())
	}

	// 5. Stop + verify Status() still does not call resolveKernelFn + ReloadIfRunning is a safe no-op!
	if _, err := mgr.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	beforeStoppedResolve := resolveCalls.Load()
	_ = mgr.Status()
	if resolveCalls.Load() != beforeStoppedResolve {
		t.Fatalf("stopped Manager.Status() must not invoke ResolveKernelFunc")
	}
	stNoOp, didReload, err := mgr.ReloadIfRunning(ctx, StartOptions{
		SourceKind: SourceSubscriptionProfile,
		ProfileID:  "p1",
		MixedPort:  port,
		Mode:       ModeRule,
	})
	if err != nil || didReload || stNoOp.Running {
		t.Fatalf("expected ReloadIfRunning when stopped to be no-op, got didReload=%v running=%v err=%v", didReload, stNoOp.Running, err)
	}
}

func TestManager_RunStreamLoopReconnectsOnCleanEOF(t *testing.T) {
	mgr := NewManager(ManagerConfig{
		DataDir:         t.TempDir(),
		CacheDir:        t.TempDir(),
		SysProxyBackend: &memorySysProxyBackend{},
		GuardSpawner:    &mockGuardSpawner{},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var attempts atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		mgr.runStreamLoop(ctx, func(_ context.Context) error {
			if attempts.Add(1) >= 2 {
				cancel()
			}
			// Simulate clean HTTP NDJSON EOF (returns nil even though ctx is not cancelled yet).
			return nil
		})
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatalf("runStreamLoop did not exit after cancel")
	}
	if attempts.Load() < 2 {
		t.Fatalf("expected runStreamLoop to reconnect after nil EOF while ctx live, got %d attempt(s)", attempts.Load())
	}
}

func TestManager_DynamicModeListAndHasGroups(t *testing.T) {
	ctx := context.Background()
	port, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocateLoopbackPort: %v", err)
	}
	exePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	var noGroups atomic.Bool
	mgr := NewManager(ManagerConfig{
		DataDir:         t.TempDir(),
		CacheDir:        t.TempDir(),
		SysProxyBackend: &memorySysProxyBackend{},
		GuardSpawner:    &mockGuardSpawner{},
		ResolveKernelFunc: func(string) KernelInfo {
			return KernelInfo{Installed: true, Path: exePath, Source: "managed", Version: "1.14.3"}
		},
		CompileFunc: func(_ context.Context, req CompileRequest) (CompileResult, error) {
			raw, _ := json.Marshal(map[string]any{
				"inbounds": []map[string]any{
					{"type": "mixed", "listen": req.MixedListenHost, "listen_port": req.MixedPort},
				},
				"experimental": map[string]any{
					"clash_api": map[string]any{
						"external_controller": req.ClashAPIAddr,
						"secret":              req.ClashAPISecret,
						"default_mode":        "Rule",
					},
				},
			})
			return CompileResult{ConfigJSON: raw, ProfileName: "CustomModes"}, nil
		},
		SidecarCommandFunc: func(cctx context.Context, _ string, configPath string) *exec.Cmd {
			cmd := exec.CommandContext(cctx, exePath, "-test.run=^TestHelperFakeSidecarProcess$", "--", "-c", configPath)
			env := append(os.Environ(),
				"ROUTEHELM_TEST_FAKE_SIDECAR=1",
				"ROUTEHELM_TEST_MODE_LIST=CN,Gaming,Rule",
			)
			if noGroups.Load() {
				env = append(env, "ROUTEHELM_TEST_NO_GROUPS=1")
			}
			cmd.Env = env
			return cmd
		},
	})

	st, err := mgr.Start(ctx, StartOptions{
		SourceKind:      SourceExternalFile,
		ProfileID:       "p-custom",
		MixedListenHost: "127.0.0.1",
		MixedPort:       port,
		Mode:            "Rule",
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if len(st.ModeList) != 3 || st.ModeList[0] != "CN" || st.ModeList[1] != "Gaming" || st.ModeList[2] != "Rule" {
		t.Fatalf("expected custom ModeList [CN Gaming Rule], got %+v", st.ModeList)
	}
	if st.GroupCount != 1 || !st.HasGroups {
		t.Fatalf("expected GroupCount=1 HasGroups=true, got count=%d hasGroups=%v", st.GroupCount, st.HasGroups)
	}

	// Case-insensitive match against ModeList patches canonical "Gaming".
	if err := mgr.SetMode(ctx, "gaming"); err != nil {
		t.Fatalf("SetMode(gaming) failed: %v", err)
	}
	if got := mgr.Status().Mode; got != "Gaming" {
		t.Fatalf("expected canonical mode Gaming, got %q", got)
	}

	// Unknown mode not in ModeList must return ErrInvalidMode.
	if err := mgr.SetMode(ctx, "nonexistent"); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("expected ErrInvalidMode for unknown mode, got %v", err)
	}

	// Stop resets ModeList, GroupCount, HasGroups.
	stopped, err := mgr.Stop(ctx)
	if err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if stopped.ModeList != nil || stopped.GroupCount != 0 || stopped.HasGroups {
		t.Fatalf("expected ModeList/GroupCount/HasGroups reset on Stop, got %+v", stopped)
	}

	// Restart with 0 groups -> GroupCount=0, HasGroups=false.
	noGroups.Store(true)
	stNoGrp, err := mgr.Start(ctx, StartOptions{
		SourceKind:      SourceExternalFile,
		ProfileID:       "p-custom",
		MixedListenHost: "127.0.0.1",
		MixedPort:       port,
		Mode:            "Rule",
	})
	if err != nil {
		t.Fatalf("Start(noGroups) failed: %v", err)
	}
	defer func() { _, _ = mgr.Stop(ctx) }()
	if stNoGrp.GroupCount != 0 || stNoGrp.HasGroups {
		t.Fatalf("expected GroupCount=0 HasGroups=false when 0 groups, got count=%d hasGroups=%v", stNoGrp.GroupCount, stNoGrp.HasGroups)
	}
}
