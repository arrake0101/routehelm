package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/proxyservice"
)

type mockCoreService struct {
	mu      sync.Mutex
	healthy bool
	running bool
	cmd     *exec.Cmd
	logs    []proxyservice.LogEntry
	nextSeq uint64
	startFn func(req proxyservice.StartRequest) (*exec.Cmd, error)
}

func (m *mockCoreService) Health(_ context.Context) (proxyservice.HealthResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.healthy {
		return proxyservice.HealthResponse{}, proxyservice.ErrServiceUnavailable
	}
	pid := 0
	if m.cmd != nil && m.cmd.Process != nil {
		pid = m.cmd.Process.Pid
	}
	return proxyservice.HealthResponse{
		OK:       true,
		Version:  proxyservice.ServiceVersion,
		Running:  m.running,
		ChildPID: pid,
	}, nil
}

func (m *mockCoreService) Start(_ context.Context, req proxyservice.StartRequest) (proxyservice.StartResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.healthy {
		return proxyservice.StartResponse{}, proxyservice.ErrServiceUnavailable
	}
	cmd, err := m.startFn(req)
	if err != nil {
		return proxyservice.StartResponse{}, err
	}
	if err := cmd.Start(); err != nil {
		return proxyservice.StartResponse{}, err
	}
	m.cmd = cmd
	m.running = true
	m.nextSeq++
	m.logs = append(m.logs, proxyservice.LogEntry{
		Seq:       m.nextSeq,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Level:     "INFO",
		Payload:   "core-service started sing-box tun",
	})
	go func(c *exec.Cmd) {
		_ = c.Wait()
		m.mu.Lock()
		if m.cmd == c {
			m.running = false
			m.cmd = nil
		}
		m.mu.Unlock()
	}(cmd)
	return proxyservice.StartResponse{OK: true, ChildPID: cmd.Process.Pid}, nil
}

func (m *mockCoreService) Stop(_ context.Context, _ int) error {
	m.mu.Lock()
	cmd := m.cmd
	m.cmd = nil
	m.running = false
	m.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	return nil
}

func (m *mockCoreService) Logs(_ context.Context, since uint64) (proxyservice.LogsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []proxyservice.LogEntry
	for _, e := range m.logs {
		if e.Seq > since {
			out = append(out, e)
		}
	}
	return proxyservice.LogsResponse{Entries: out, LastSeq: m.nextSeq}, nil
}

func (m *mockCoreService) Status(_ context.Context) proxyservice.ServiceStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return proxyservice.ServiceStatus{
		Supported: true,
		Installed: m.healthy,
		Running:   m.healthy,
		Healthy:   m.healthy,
		Version:   proxyservice.ServiceVersion,
		Platform:  runtime.GOOS,
	}
}

type noopSysProxyBackend struct{}

func (noopSysProxyBackend) Read() (SysProxyState, error) { return SysProxyState{}, nil }
func (noopSysProxyBackend) Apply(SysProxyState) error    { return nil }

type noopGuardSpawner struct{}

func (noopGuardSpawner) Spawn(string, int) (GuardProcess, error) { return nil, nil }

func TestManagerTunPrivilegeRequiredAndCoreServiceLifecycle(t *testing.T) {
	SetAllowLoopbackRuleSetCacheForTest(true)
	defer SetAllowLoopbackRuleSetCacheForTest(false)

	rsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("SRS-WARMUP-CONTENT"))
	}))
	defer rsSrv.Close()

	cacheDir := t.TempDir()
	dataDir := t.TempDir()
	fakeKernel := filepath.Join(t.TempDir(), "sing-box.exe")
	_ = os.WriteFile(fakeKernel, []byte("stub"), 0o755)

	mockSvc := &mockCoreService{
		healthy: false,
		startFn: func(req proxyservice.StartRequest) (*exec.Cmd, error) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperFakeSidecarProcess$", "--", "run", "-c", req.ConfigPath)
			cmd.Env = append(os.Environ(), "ROUTEHELM_TEST_FAKE_SIDECAR=1")
			return cmd, nil
		},
	}

	var wintunCalled atomic.Int32
	mgr := NewManager(ManagerConfig{
		DataDir:  dataDir,
		CacheDir: cacheDir,
		ResolveKernelFunc: func(_ string) KernelInfo {
			return KernelInfo{Installed: true, Path: fakeKernel, Source: "managed", Version: "1.14.3"}
		},
		CompileFunc: func(_ context.Context, req CompileRequest) (CompileResult, error) {
			cfg := map[string]any{
				"inbounds": []any{
					map[string]any{"type": "mixed", "tag": "mixed-in", "listen": req.MixedListenHost, "listen_port": req.MixedPort},
				},
				"experimental": map[string]any{
					"clash_api": map[string]any{
						"external_controller": req.ClashAPIAddr,
						"secret":              req.ClashAPISecret,
						"default_mode":        req.DefaultMode,
					},
				},
			}
			raw, _ := json.Marshal(cfg)
			return CompileResult{
				ConfigJSON:        raw,
				DirectTag:         "Direct",
				ProfileName:       "TUN Test",
				RemoteRuleSetURLs: []string{rsSrv.URL + "/geoip-cn.srs"},
				TunInterface:      "RouteHelmTun",
				TunStack:          "mixed",
			}, nil
		},
		SysProxyBackend:   noopSysProxyBackend{},
		GuardSpawner:      noopGuardSpawner{},
		CoreServiceClient: mockSvc,
		EnsureWintunFunc: func(_ context.Context, _, _ string) error {
			wintunCalled.Add(1)
			return nil
		},
		IsElevatedFunc: func() bool { return false },
		ReadyTimeout:   8 * time.Second,
	})

	mixedPort, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocate port: %v", err)
	}

	_, err = mgr.Start(context.Background(), StartOptions{
		SourceKind:     SourceSubscriptionProfile,
		ProfileID:      "p1",
		MixedPort:      mixedPort,
		Mode:           ModeRule,
		TunEnabled:     true,
		TunServiceMode: true,
	})
	if !errors.Is(err, ErrTunPrivilegeRequired) {
		t.Fatalf("expected ErrTunPrivilegeRequired when service down & unprivileged, got %v", err)
	}

	mockSvc.mu.Lock()
	mockSvc.healthy = true
	mockSvc.mu.Unlock()

	st, err := mgr.Start(context.Background(), StartOptions{
		SourceKind:     SourceSubscriptionProfile,
		ProfileID:      "p1",
		MixedPort:      mixedPort,
		Mode:           ModeRule,
		TunEnabled:     true,
		TunStack:       "mixed",
		TunAutoRoute:   true,
		TunServiceMode: true,
	})
	if err != nil {
		t.Fatalf("Start TUN via Core Service: %v", err)
	}
	defer func() { _, _ = mgr.Stop(context.Background()) }()

	if !st.Running || !st.TunEnabled || st.TunMode != TunModeEnabled || !st.RunningViaService {
		t.Fatalf("unexpected TUN service status: %+v", st)
	}
	if st.TunInterface != "RouteHelmTun" || st.TunStack != "mixed" || st.StartupMs <= 0 {
		t.Fatalf("expected TUN metadata and StartupMs>0, got %+v", st)
	}
	if wintunCalled.Load() != 1 {
		t.Fatalf("expected EnsureWintunFunc called once, got %d", wintunCalled.Load())
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if CountCachedRuleSets(cacheDir) >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if CountCachedRuleSets(cacheDir) < 1 {
		t.Fatalf("expected async ruleset warmup to populate cacheDir")
	}

	stopSt, err := mgr.Stop(context.Background())
	if err != nil {
		t.Fatalf("Stop TUN via service: %v", err)
	}
	if stopSt.Running || stopSt.RunningViaService || stopSt.TunEnabled {
		t.Fatalf("expected stopped status after Stop, got %+v", stopSt)
	}
}
