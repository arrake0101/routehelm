package proxy

import (
	"os"
	"strings"
	"sync"
	"testing"
)

type memorySysProxyBackend struct {
	mu           sync.Mutex
	current      SysProxyState
	applyHistory []SysProxyState
}

func (m *memorySysProxyBackend) Read() (SysProxyState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current, nil
}

func (m *memorySysProxyBackend) Apply(state SysProxyState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.current = state
	m.applyHistory = append(m.applyHistory, state)
	return nil
}

func (m *memorySysProxyBackend) Snapshot() SysProxyState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current
}

type mockGuardProcess struct {
	mu      sync.Mutex
	stopped bool
}

func (g *mockGuardProcess) Stop() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopped = true
	return nil
}

func (g *mockGuardProcess) IsStopped() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stopped
}

type mockGuardSpawner struct {
	mu          sync.Mutex
	spawnCount  int
	lastBackup  string
	lastPID     int
	lastProcess *mockGuardProcess
}

func (s *mockGuardSpawner) Spawn(backupPath string, parentPID int) (GuardProcess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spawnCount++
	s.lastBackup = backupPath
	s.lastPID = parentPID
	gp := &mockGuardProcess{}
	s.lastProcess = gp
	return gp, nil
}

func TestMergeBypassList_WindowsAndUnix(t *testing.T) {
	win := MergeBypassList("*.corp.local; localhost; 192.168.* ; internal.dev", "windows")
	for _, must := range WindowsLoopbackBypassEntries {
		if !strings.Contains(strings.ToLower(win), strings.ToLower(must)) {
			t.Fatalf("Windows bypass list missing mandatory entry %q: %q", must, win)
		}
	}
	if !strings.Contains(win, "*.corp.local") || !strings.Contains(win, "internal.dev") {
		t.Fatalf("Windows bypass list dropped user entries: %q", win)
	}
	// Ensure no duplicate localhost entry.
	if strings.Count(strings.ToLower(win), "localhost") != 1 {
		t.Fatalf("expected deduplicated localhost in %q", win)
	}

	unix := MergeBypassList("*.corp.internal, localhost", "darwin")
	for _, must := range UnixLoopbackBypassEntries {
		if !strings.Contains(strings.ToLower(unix), strings.ToLower(must)) {
			t.Fatalf("Unix bypass list missing mandatory entry %q: %q", must, unix)
		}
	}
	if !strings.Contains(unix, "*.corp.internal") {
		t.Fatalf("Unix bypass list dropped user entry: %q", unix)
	}
}

func TestSysProxyController_BackupEnableRestore(t *testing.T) {
	cacheDir := t.TempDir()
	orig := SysProxyState{
		Enabled:   true,
		Server:    "corp-proxy.local:8080",
		Bypass:    "*.corp.local;<local>",
		HasServer: true,
		HasBypass: true,
		Platform:  "windows",
	}
	backend := &memorySysProxyBackend{current: orig}
	spawner := &mockGuardSpawner{}
	ctrl := NewSysProxyController(cacheDir, backend, spawner)

	if err := ctrl.Enable("0.0.0.0", 7897, "*.example.internal"); err != nil {
		t.Fatalf("Enable error: %v", err)
	}
	if !ctrl.Enabled() || !ctrl.GuardActive() {
		t.Fatalf("expected enabled and guardActive true")
	}

	// Verify backup file exists with original state.
	backupPath := SysProxyBackupPath(cacheDir)
	backed, ok, err := readSysProxyBackup(backupPath)
	if err != nil || !ok {
		t.Fatalf("expected backup file at %s: ok=%v err=%v", backupPath, ok, err)
	}
	if backed.Server != orig.Server || backed.Bypass != orig.Bypass || !backed.Enabled {
		t.Fatalf("backup mismatch: got %+v want %+v", backed, orig)
	}

	// Verify active proxy rewrote 0.0.0.0 -> 127.0.0.1 and merged loopback bypass.
	cur := backend.Snapshot()
	if !cur.Enabled || cur.Server != "127.0.0.1:7897" {
		t.Fatalf("unexpected applied proxy state: %+v", cur)
	}
	if !strings.Contains(cur.Bypass, "localhost") || !strings.Contains(cur.Bypass, "*.example.internal") {
		t.Fatalf("expected loopback + user bypass merged, got %q", cur.Bypass)
	}

	// Calling Enable a second time must NOT clobber original backup!
	if err := ctrl.Enable("127.0.0.1", 7899, "*.other.internal"); err != nil {
		t.Fatalf("second Enable error: %v", err)
	}
	backed2, ok, _ := readSysProxyBackup(backupPath)
	if !ok || backed2.Server != orig.Server {
		t.Fatalf("second Enable clobbered backup: %+v", backed2)
	}

	// Restore must restore original user proxy state, remove backup file, and stop guard.
	if err := ctrl.Restore(); err != nil {
		t.Fatalf("Restore error: %v", err)
	}
	if ctrl.Enabled() || ctrl.GuardActive() {
		t.Fatalf("expected enabled=false and guardActive=false after Restore")
	}
	restored := backend.Snapshot()
	if restored.Server != orig.Server || restored.Bypass != orig.Bypass || restored.Enabled != orig.Enabled {
		t.Fatalf("restored proxy state mismatch: got %+v want %+v", restored, orig)
	}
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("expected backup file deleted after clean Restore, stat err=%v", err)
	}
	if !spawner.lastProcess.IsStopped() {
		t.Fatalf("expected guard helper process stopped on Restore")
	}
}

func TestRecoverStaleSystemProxy_Layer1(t *testing.T) {
	cacheDir := t.TempDir()
	orig := SysProxyState{
		Enabled:   false,
		Server:    "",
		Bypass:    "<local>",
		HasBypass: true,
		Platform:  "windows",
	}
	backupPath := SysProxyBackupPath(cacheDir)
	if err := writeSysProxyBackup(backupPath, orig); err != nil {
		t.Fatalf("write backup: %v", err)
	}

	// Simulate OS left pointing at crashed RouteHelm proxy.
	backend := &memorySysProxyBackend{
		current: SysProxyState{
			Enabled: true,
			Server:  "127.0.0.1:7897",
			Bypass:  "localhost;127.*",
		},
	}

	recovered, err := RecoverStaleSystemProxyWithBackend(cacheDir, backend)
	if err != nil {
		t.Fatalf("RecoverStaleSystemProxyWithBackend error: %v", err)
	}
	if !recovered {
		t.Fatalf("expected recovered=true")
	}
	cur := backend.Snapshot()
	if cur.Enabled || cur.Bypass != "<local>" {
		t.Fatalf("expected restored original state, got %+v", cur)
	}
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale backup file deleted after recovery")
	}

	// Second recovery call should be a clean no-op.
	recovered2, err := RecoverStaleSystemProxyWithBackend(cacheDir, backend)
	if err != nil || recovered2 {
		t.Fatalf("expected no-op on second recovery: recovered=%v err=%v", recovered2, err)
	}
}

func TestSysProxyGuard_Layer3CrashRecovery(t *testing.T) {
	// Verify CLI flag parser.
	if _, _, ok := parseSysProxyGuardArgs([]string{"routehelm.exe", "--data-dir", "/tmp"}); ok {
		t.Fatalf("expected unrelated args not to trigger guard")
	}
	bf, pid, ok := parseSysProxyGuardArgs([]string{"routehelm.exe", "--sysproxy-guard", "/tmp/backup.json", "--parent-pid", "4321"})
	if !ok || bf != "/tmp/backup.json" || pid != 4321 {
		t.Fatalf("unexpected parsed guard args: bf=%q pid=%d ok=%v", bf, pid, ok)
	}
	bf2, pid2, ok2 := parseSysProxyGuardArgs([]string{"routehelm.exe", "--sysproxy-guard=/tmp/b2.json", "--parent-pid=9876"})
	if !ok2 || bf2 != "/tmp/b2.json" || pid2 != 9876 {
		t.Fatalf("unexpected parsed equals guard args: bf=%q pid=%d ok=%v", bf2, pid2, ok2)
	}

	// Scenario A: Parent crashes while backup file still exists -> guard restores OS proxy!
	cacheDir := t.TempDir()
	backupPath := SysProxyBackupPath(cacheDir)
	orig := SysProxyState{Enabled: false, Bypass: "orig-bypass", HasBypass: true}
	if err := writeSysProxyBackup(backupPath, orig); err != nil {
		t.Fatalf("write backup: %v", err)
	}
	backend := &memorySysProxyBackend{
		current: SysProxyState{Enabled: true, Server: "127.0.0.1:7897"},
	}

	waitedPID := 0
	err := RunSysProxyGuardWithBackend(backupPath, 5555, func(p int) error {
		waitedPID = p
		return nil
	}, backend)
	if err != nil {
		t.Fatalf("RunSysProxyGuardWithBackend error: %v", err)
	}
	if waitedPID != 5555 {
		t.Fatalf("expected wait on parent PID 5555, got %d", waitedPID)
	}
	if backend.Snapshot().Enabled {
		t.Fatalf("expected guard to restore Enabled=false after parent crash")
	}
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("expected guard to delete backup file after restoring")
	}

	// Scenario B: Parent cleanly restored and deleted backup file before exiting -> guard is a no-op!
	backend2 := &memorySysProxyBackend{
		current: SysProxyState{Enabled: true, Server: "user-new-proxy:3128"},
	}
	if err := RunSysProxyGuardWithBackend(backupPath, 6666, func(int) error { return nil }, backend2); err != nil {
		t.Fatalf("guard clean-exit error: %v", err)
	}
	if backend2.Snapshot().Server != "user-new-proxy:3128" {
		t.Fatalf("guard should not touch proxy when backup file was already removed")
	}
}
