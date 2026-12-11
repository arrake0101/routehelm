package proxyservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func buildFakeSingBoxBinary(t *testing.T, name string, validVersion bool) string {
	t.Helper()
	dir := t.TempDir()
	versionOut := "sing-box version 1.14.3"
	if !validVersion {
		versionOut = "not-sing-box 0.1"
	}
	src := fmt.Sprintf(`package main
import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)
func main() {
	if len(os.Args) >= 2 && os.Args[1] == "version" {
		fmt.Println(%q)
		return
	}
	if len(os.Args) >= 4 && os.Args[1] == "run" && os.Args[2] == "-c" {
		fmt.Println("INFO[0000] started with password=SuperSecret123 Authorization: Bearer tok_abcdef123456")
		fmt.Fprintln(os.Stderr, "WARN[0001] runtime check secret=HiddenVal999")
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		select {
		case <-sigCh:
			fmt.Println("INFO[0002] graceful shutdown complete")
		case <-time.After(30 * time.Second):
		}
		return
	}
	os.Exit(2)
}
`, versionOut)
	srcFile := filepath.Join(dir, "main.go")
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatalf("write fake sing-box source: %v", err)
	}
	outPath := filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", outPath, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build fake sing-box failed: %v\n%s", err, string(out))
	}
	return outPath
}

func testIPCAddr(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\routehelm-test-svc-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	return filepath.Join(t.TempDir(), "svc.sock")
}

func testSingBoxName() string {
	if runtime.GOOS == "windows" {
		return "sing-box.exe"
	}
	return "sing-box"
}

func TestServerClientIPCLifecycleAndSecurity(t *testing.T) {
	ctx := context.Background()
	ipcAddr := testIPCAddr(t)
	tokenPath := filepath.Join(t.TempDir(), "service.token")

	var ownerAlive atomic.Bool
	ownerAlive.Store(true)

	srv, err := NewServer(ServerConfig{
		IPCAddr:          ipcAddr,
		TokenPath:        tokenPath,
		WatchdogInterval: 100 * time.Millisecond,
		IsOwnerAliveFn: func(_ int) bool {
			return ownerAlive.Load()
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	badClient := NewClientWithConfig(ipcAddr, tokenPath, "")
	badClient.SetToken("wrong-token-0000000000000000000000000000")
	if _, err := badClient.Health(ctx); !errors.Is(err, ErrServiceUnauthorized) {
		t.Fatalf("expected ErrServiceUnauthorized for invalid token, got %v", err)
	}

	client := NewClientWithConfig(ipcAddr, tokenPath, "")
	health, err := client.Health(ctx)
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if !health.OK || health.Version != ServiceVersion || health.Running {
		t.Fatalf("unexpected initial health: %+v", health)
	}

	validBin := buildFakeSingBoxBinary(t, testSingBoxName(), true)
	badNameBin := buildFakeSingBoxBinary(t, "other-tool.exe", true)
	if runtime.GOOS != "windows" {
		badNameBin = buildFakeSingBoxBinary(t, "other-tool", true)
	}
	badVerBin := buildFakeSingBoxBinary(t, testSingBoxName(), false)

	cfgDir := t.TempDir()
	validCfg := filepath.Join(cfgDir, "runtime-config.json")
	if err := os.WriteFile(validCfg, []byte(`{"inbounds":[],"outbounds":[{"type":"direct","tag":"Direct"}]}`), 0o600); err != nil {
		t.Fatalf("write valid config: %v", err)
	}
	badCfgName := filepath.Join(cfgDir, "other.json")
	_ = os.WriteFile(badCfgName, []byte(`{"ok":true}`), 0o600)
	badCfgJSON := filepath.Join(t.TempDir(), "runtime-config.json")
	_ = os.WriteFile(badCfgJSON, []byte(`["not-an-object"]`), 0o600)

	for _, tc := range []struct {
		name string
		req  StartRequest
		want error
	}{
		{"unc_bin", StartRequest{BinaryPath: `\\server\share\sing-box.exe`, ConfigPath: validCfg}, ErrInvalidBinary},
		{"bad_bin_name", StartRequest{BinaryPath: badNameBin, ConfigPath: validCfg}, ErrInvalidBinary},
		{"bad_bin_version", StartRequest{BinaryPath: badVerBin, ConfigPath: validCfg}, ErrInvalidBinary},
		{"bad_cfg_name", StartRequest{BinaryPath: validBin, ConfigPath: badCfgName}, ErrInvalidConfig},
		{"bad_cfg_json", StartRequest{BinaryPath: validBin, ConfigPath: badCfgJSON}, ErrInvalidConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.Start(ctx, tc.req)
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}

	startResp, err := client.Start(ctx, StartRequest{
		BinaryPath: validBin,
		ConfigPath: validCfg,
		OwnerPID:   os.Getpid(),
		GraceMs:    1500,
	})
	if err != nil {
		t.Fatalf("Start valid sing-box: %v", err)
	}
	if !startResp.OK || startResp.ChildPID <= 0 {
		t.Fatalf("unexpected start response: %+v", startResp)
	}

	var logsResp LogsResponse
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		logsResp, err = client.Logs(ctx, 0)
		if err == nil && len(logsResp.Entries) >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(logsResp.Entries) < 2 {
		t.Fatalf("expected captured logs, got %+v", logsResp)
	}
	joined := ""
	for _, e := range logsResp.Entries {
		joined += e.Payload + "\n"
	}
	if strings.Contains(joined, "SuperSecret123") || strings.Contains(joined, "tok_abcdef123456") || strings.Contains(joined, "HiddenVal999") {
		t.Fatalf("log scrubbing leaked secret: %q", joined)
	}
	if !strings.Contains(joined, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in scrubbed logs: %q", joined)
	}

	deltaLogs, err := client.Logs(ctx, logsResp.LastSeq)
	if err != nil {
		t.Fatalf("Logs(since): %v", err)
	}
	if len(deltaLogs.Entries) != 0 {
		t.Fatalf("expected 0 new logs after LastSeq=%d, got %d", logsResp.LastSeq, len(deltaLogs.Entries))
	}

	hRunning, err := client.Health(ctx)
	if err != nil || !hRunning.Running || hRunning.ChildPID != startResp.ChildPID {
		t.Fatalf("expected running health matching childPid=%d, got %+v err=%v", startResp.ChildPID, hRunning, err)
	}

	ownerAlive.Store(false)
	stopDeadline := time.Now().Add(4 * time.Second)
	stoppedByWatchdog := false
	for time.Now().Before(stopDeadline) {
		h, herr := client.Health(ctx)
		if herr == nil && !h.Running {
			stoppedByWatchdog = true
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if !stoppedByWatchdog {
		t.Fatalf("expected owner PID watchdog to stop child process automatically")
	}

	ownerAlive.Store(true)
	if _, err := client.Start(ctx, StartRequest{
		BinaryPath: validBin,
		ConfigPath: validCfg,
		OwnerPID:   os.Getpid(),
		GraceMs:    1500,
	}); err != nil {
		t.Fatalf("restart valid sing-box: %v", err)
	}
	if err := client.Stop(ctx, 1500); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	hAfterStop, err := client.Health(ctx)
	if err != nil || hAfterStop.Running {
		t.Fatalf("expected stopped health after Stop, got %+v err=%v", hAfterStop, err)
	}
}

func TestResolveServiceBinary(t *testing.T) {
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	exePath := filepath.Join(tmp, "routehelm")
	svcBin := filepath.Join(binDir, ServiceBinaryName())
	if err := os.WriteFile(svcBin, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write stub service binary: %v", err)
	}

	execPathMu.Lock()
	orig := execPathFn
	execPathFn = func() (string, error) { return exePath, nil }
	execPathMu.Unlock()
	defer func() {
		execPathMu.Lock()
		execPathFn = orig
		execPathMu.Unlock()
	}()

	got := ResolveServiceBinary(t.TempDir())
	if got != svcBin {
		t.Fatalf("expected %q, got %q", svcBin, got)
	}
}

func TestServerConnPanicRecovery(t *testing.T) {
	ctx := context.Background()
	ipcAddr := testIPCAddr(t)
	tokenPath := filepath.Join(t.TempDir(), "service.token")

	var shouldPanic atomic.Bool
	srv, err := NewServer(ServerConfig{
		IPCAddr:   ipcAddr,
		TokenPath: tokenPath,
		VerifyBinaryFn: func(_ context.Context, _ string) error {
			if shouldPanic.Load() {
				panic("simulated ipc handler panic secret=PanicSecret999")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			t.Errorf("Shutdown after panic recovery: %v", err)
		}
	}()

	client := NewClientWithConfig(ipcAddr, tokenPath, "")
	validBin := buildFakeSingBoxBinary(t, testSingBoxName(), true)
	validCfg := filepath.Join(t.TempDir(), "runtime-config.json")
	if err := os.WriteFile(validCfg, []byte(`{"inbounds":[],"outbounds":[{"type":"direct","tag":"Direct"}]}`), 0o600); err != nil {
		t.Fatalf("write valid config: %v", err)
	}

	// Start a live sing-box child first to prove a recovered panic never kills the child or daemon.
	startResp, err := client.Start(ctx, StartRequest{
		BinaryPath: validBin,
		ConfigPath: validCfg,
		OwnerPID:   os.Getpid(),
		GraceMs:    1500,
	})
	if err != nil || !startResp.OK || startResp.ChildPID <= 0 {
		t.Fatalf("initial Start failed: resp=%+v err=%v", startResp, err)
	}

	// Trigger panicking requests concurrently with normal health probes under -race.
	shouldPanic.Store(true)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = client.Start(ctx, StartRequest{
				BinaryPath: validBin,
				ConfigPath: validCfg,
				OwnerPID:   os.Getpid(),
			})
		}()
		go func() {
			defer wg.Done()
			h, herr := client.Health(ctx)
			if herr != nil || !h.OK {
				t.Errorf("concurrent Health failed during panic recovery: h=%+v err=%v", h, herr)
			}
		}()
	}
	wg.Wait()

	// Daemon and running sing-box child must both remain alive and healthy after recovery.
	h, err := client.Health(ctx)
	if err != nil || !h.OK || !h.Running || h.ChildPID != startResp.ChildPID {
		t.Fatalf("expected daemon and child pid=%d alive after panic recovery, got h=%+v err=%v", startResp.ChildPID, h, err)
	}

	// Verify panic was logged and scrubbed (no leaked secret).
	logsResp, err := client.Logs(ctx, 0)
	if err != nil {
		t.Fatalf("Logs after panic: %v", err)
	}
	sawRecovered := false
	for _, entry := range logsResp.Entries {
		if strings.Contains(entry.Payload, "PanicSecret999") {
			t.Fatalf("recovered panic log leaked secret: %q", entry.Payload)
		}
		if entry.Level == "ERROR" && strings.Contains(entry.Payload, "panic recovered") && strings.Contains(entry.Payload, "[REDACTED]") {
			sawRecovered = true
		}
	}
	if !sawRecovered {
		t.Fatalf("expected scrubbed ERROR panic recovery log entry, got %+v", logsResp.Entries)
	}

	// Disable panic injection and verify subsequent Start & Stop succeed cleanly.
	shouldPanic.Store(false)
	if err := client.Stop(ctx, 1500); err != nil {
		t.Fatalf("Stop after panic recovery: %v", err)
	}
	hStopped, err := client.Health(ctx)
	if err != nil || hStopped.Running {
		t.Fatalf("expected stopped state after Stop, got h=%+v err=%v", hStopped, err)
	}
}
