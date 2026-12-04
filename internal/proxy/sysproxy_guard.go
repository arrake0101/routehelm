package proxy

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	flagSysProxyGuard = "--sysproxy-guard"
	flagParentPID     = "--parent-pid"
)

// MaybeRunSysProxyGuardCLI intercepts `routehelm --sysproxy-guard <backupFile> --parent-pid <pid>`
// at process startup (Layer 3 crash-proof recovery). If the flag is present, it blocks until
// parentPID exits and, if backupFile still exists, immediately restores OS proxy settings and
// removes backupFile.
func MaybeRunSysProxyGuardCLI(args []string) (handled bool, exitCode int) {
	backupFile, parentPID, ok := parseSysProxyGuardArgs(args)
	if !ok {
		return false, 0
	}
	if err := RunSysProxyGuardWithBackend(backupFile, parentPID, waitForParentProcessExit, DefaultSysProxyBackend()); err != nil {
		return true, 1
	}
	return true, 0
}

// RunSysProxyGuardWithBackend executes the guard wait-and-restore lifecycle with
// injectable wait and backend functions so tests can verify crash recovery hermetically.
func RunSysProxyGuardWithBackend(backupFile string, parentPID int, waitParent func(int) error, backend SysProxyBackend) error {
	if strings.TrimSpace(backupFile) == "" || parentPID <= 0 {
		return fmt.Errorf("invalid sysproxy guard arguments")
	}
	if waitParent != nil {
		_ = waitParent(parentPID)
	}
	if backend == nil {
		backend = DefaultSysProxyBackend()
	}
	// If the backup file still exists after the parent terminated, the parent died
	// before cleanly restoring system proxy settings. Restore immediately!
	_, err := restoreBackupFileWithBackend(backupPathClean(backupFile), backend)
	return err
}

func backupPathClean(p string) string {
	return strings.TrimSpace(p)
}

func parseSysProxyGuardArgs(args []string) (backupFile string, parentPID int, ok bool) {
	var foundGuard bool
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == flagSysProxyGuard && i+1 < len(args):
			foundGuard = true
			backupFile = strings.TrimSpace(args[i+1])
			i++
		case strings.HasPrefix(arg, flagSysProxyGuard+"="):
			foundGuard = true
			backupFile = strings.TrimSpace(strings.TrimPrefix(arg, flagSysProxyGuard+"="))
		case arg == flagParentPID && i+1 < len(args):
			parentPID, _ = strconv.Atoi(strings.TrimSpace(args[i+1]))
			i++
		case strings.HasPrefix(arg, flagParentPID+"="):
			parentPID, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(arg, flagParentPID+"=")))
		}
	}
	if !foundGuard || backupFile == "" || parentPID <= 0 {
		return "", 0, false
	}
	return backupFile, parentPID, true
}

type osGuardSpawner struct{}

// DefaultGuardSpawner launches the current executable with --sysproxy-guard.
func DefaultGuardSpawner() GuardSpawner {
	return &osGuardSpawner{}
}

type osGuardProcess struct {
	cmd    *exec.Cmd
	doneCh chan struct{}
}

func (p *osGuardProcess) Done() <-chan struct{} {
	if p == nil {
		return nil
	}
	return p.doneCh
}

func (p *osGuardProcess) Stop() error {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func (s *osGuardSpawner) Spawn(backupPath string, parentPID int) (GuardProcess, error) {
	exePath, err := os.Executable()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return nil, fmt.Errorf("resolve executable for sysproxy guard: %w", err)
	}
	// Avoid spawning recursive go-test binaries during `go test` runs when tests forgot to inject a mock spawner.
	lowerExe := strings.ToLower(exePath)
	if strings.HasSuffix(lowerExe, ".test") || strings.HasSuffix(lowerExe, ".test.exe") {
		return &noopGuardProcess{}, nil
	}
	cmd := exec.Command(exePath, flagSysProxyGuard, backupPath, flagParentPID, strconv.Itoa(parentPID))
	configureGuardCmd(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	doneCh := make(chan struct{})
	// Reap child asynchronously to avoid zombies on Unix and notify SysProxyController on exit.
	go func() {
		_ = cmd.Wait()
		close(doneCh)
	}()
	return &osGuardProcess{cmd: cmd, doneCh: doneCh}, nil
}

type noopGuardProcess struct{}

func (n *noopGuardProcess) Stop() error { return nil }
