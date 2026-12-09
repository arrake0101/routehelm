package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/proxyservice"
)

func TestManagerNeedsKernelDownloadSlimStates(t *testing.T) {
	t.Run("slim_missing_no_custom_path", func(t *testing.T) {
		mgr := NewManager(ManagerConfig{
			DataDir:  t.TempDir(),
			CacheDir: t.TempDir(),
			ResolveKernelFunc: func(_ string) KernelInfo {
				return KernelInfo{Installed: false, Source: "missing"}
			},
			SysProxyBackend: noopSysProxyBackend{},
			GuardSpawner:    noopGuardSpawner{},
		})
		if !mgr.NeedsKernelDownload("") {
			t.Fatalf("expected NeedsKernelDownload=true on slim install without sing-box")
		}
		if mgr.NeedsKernelDownload("/custom/path/sing-box") {
			t.Fatalf("expected NeedsKernelDownload=false when explicit customPath is configured")
		}
	})

	t.Run("installed_or_sidecar_override", func(t *testing.T) {
		mgrInstalled := NewManager(ManagerConfig{
			DataDir:  t.TempDir(),
			CacheDir: t.TempDir(),
			ResolveKernelFunc: func(_ string) KernelInfo {
				return KernelInfo{Installed: true, Path: "/managed/sing-box", Source: "managed", Version: "1.14.3"}
			},
			SysProxyBackend: noopSysProxyBackend{},
			GuardSpawner:    noopGuardSpawner{},
		})
		if mgrInstalled.NeedsKernelDownload("") {
			t.Fatalf("expected NeedsKernelDownload=false when kernel is installed")
		}

		mgrTestSidecar := NewManager(ManagerConfig{
			DataDir:  t.TempDir(),
			CacheDir: t.TempDir(),
			ResolveKernelFunc: func(_ string) KernelInfo {
				return KernelInfo{Installed: false, Source: "missing"}
			},
			SidecarCommandFunc: func(ctx context.Context, binPath, cfgPath string) *exec.Cmd {
				return exec.CommandContext(ctx, binPath, "run", "-c", cfgPath)
			},
			SysProxyBackend: noopSysProxyBackend{},
			GuardSpawner:    noopGuardSpawner{},
		})
		if mgrTestSidecar.NeedsKernelDownload("") {
			t.Fatalf("expected NeedsKernelDownload=false when SidecarCommandFunc test override is set")
		}
	})
}

func TestSlimMixedWorksWithoutWintunAndTunReportsActionableError(t *testing.T) {
	dataDir := t.TempDir()
	cacheDir := t.TempDir()
	fakeKernel := filepath.Join(dataDir, "workspace", "bin", "sing-box.exe")
	if err := os.MkdirAll(filepath.Dir(fakeKernel), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(fakeKernel, []byte("stub"), 0o700); err != nil {
		t.Fatalf("write fakeKernel: %v", err)
	}

	var wintunCalls atomic.Int32
	mockSvc := &mockCoreService{
		healthy: true,
		startFn: func(req proxyservice.StartRequest) (*exec.Cmd, error) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperFakeSidecarProcess$", "--", "run", "-c", req.ConfigPath)
			cmd.Env = append(os.Environ(), "ROUTEHELM_TEST_FAKE_SIDECAR=1")
			return cmd, nil
		},
	}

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
				ConfigJSON:  raw,
				DirectTag:   "Direct",
				ProfileName: "Slim Test",
			}, nil
		},
		SidecarCommandFunc: func(ctx context.Context, _ string, cfgPath string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperFakeSidecarProcess$", "--", "run", "-c", cfgPath)
			cmd.Env = append(os.Environ(), "ROUTEHELM_TEST_FAKE_SIDECAR=1")
			return cmd
		},
		CoreServiceClient: mockSvc,
		EnsureWintunFunc: func(_ context.Context, _, _ string) error {
			wintunCalls.Add(1)
			return errors.New("offline: cannot download wintun-0.14.1.zip")
		},
		SysProxyBackend: noopSysProxyBackend{},
		GuardSpawner:    noopGuardSpawner{},
		IsElevatedFunc:  func() bool { return true },
		ReadyTimeout:    8 * time.Second,
	})

	mixedPort, err := allocateLoopbackPort()
	if err != nil {
		t.Fatalf("allocate port: %v", err)
	}

	// 1. Mixed + System Proxy mode MUST succeed cleanly without requiring wintun.dll.
	st, err := mgr.Start(context.Background(), StartOptions{
		SourceKind:        SourceSubscriptionProfile,
		ProfileID:         "p1",
		MixedPort:         mixedPort,
		Mode:              ModeRule,
		EnableSystemProxy: true,
		TunEnabled:        false,
	})
	if err != nil {
		t.Fatalf("Start mixed/sysproxy mode without wintun: %v", err)
	}
	if !st.Running || !st.SystemProxyEnabled || st.TunEnabled {
		t.Fatalf("unexpected mixed/sysproxy status: %+v", st)
	}
	if wintunCalls.Load() != 0 {
		t.Fatalf("expected 0 EnsureWintunFunc calls when TUN is disabled, got %d", wintunCalls.Load())
	}
	if _, err := mgr.Stop(context.Background()); err != nil {
		t.Fatalf("Stop mixed mode: %v", err)
	}

	// 2. TUN mode when wintun.dll cannot be prepared MUST return a clear actionable error.
	_, err = mgr.Start(context.Background(), StartOptions{
		SourceKind:     SourceSubscriptionProfile,
		ProfileID:      "p1",
		MixedPort:      mixedPort,
		Mode:           ModeRule,
		TunEnabled:     true,
		TunServiceMode: true,
	})
	if err == nil || !strings.Contains(err.Error(), "prepare wintun.dll") || !strings.Contains(err.Error(), "mixed/system-proxy mode") {
		t.Fatalf("expected clear actionable wintun.dll error for TUN mode, got %v", err)
	}
	if wintunCalls.Load() != 1 {
		t.Fatalf("expected 1 EnsureWintunFunc call when TUN is enabled, got %d", wintunCalls.Load())
	}
}
