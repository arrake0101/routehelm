package proxy

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sidecarSubdirName  = "singbox"
	sidecarPIDFileName = "sidecar.pid"
	runtimeCfgFileName = "runtime-config.json"
)

// SidecarPIDPath returns the runtime PID marker path under <CacheDir>/singbox/sidecar.pid.
func SidecarPIDPath(cacheDir string) string {
	return filepath.Join(cacheDir, sidecarSubdirName, sidecarPIDFileName)
}

// RuntimeConfigPath returns the ephemeral runtime config path under <CacheDir>/singbox/runtime-config.json.
func RuntimeConfigPath(cacheDir string) string {
	return filepath.Join(cacheDir, sidecarSubdirName, runtimeCfgFileName)
}

type sidecarPIDRecord struct {
	PID       int    `json:"pid"`
	OwnerPID  int    `json:"ownerPid,omitempty"`
	Binary    string `json:"binary,omitempty"`
	StartedAt string `json:"startedAt,omitempty"`
}

func writeSidecarPIDFile(pidPath string, pid int, binary string) error {
	if strings.TrimSpace(pidPath) == "" || pid <= 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(pidPath), 0o700); err != nil {
		return fmt.Errorf("mkdir sidecar pid dir: %w", err)
	}
	rec := sidecarPIDRecord{
		PID:       pid,
		OwnerPID:  os.Getpid(),
		Binary:    binary,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(pidPath, raw, 0o600)
}

func readSidecarPIDRecord(pidPath string) (sidecarPIDRecord, error) {
	raw, err := os.ReadFile(pidPath)
	if err != nil {
		return sidecarPIDRecord{}, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return sidecarPIDRecord{}, os.ErrNotExist
	}
	if strings.HasPrefix(trimmed, "{") {
		var rec sidecarPIDRecord
		if err := json.Unmarshal([]byte(trimmed), &rec); err == nil && rec.PID > 0 {
			return rec, nil
		}
	}
	pid, err := strconv.Atoi(trimmed)
	if err != nil || pid <= 0 {
		return sidecarPIDRecord{}, fmt.Errorf("invalid pid file content")
	}
	return sidecarPIDRecord{PID: pid}, nil
}

func readSidecarPIDFile(pidPath string) (int, error) {
	rec, err := readSidecarPIDRecord(pidPath)
	if err != nil {
		return 0, err
	}
	return rec.PID, nil
}

// CleanupStaleSidecarPID checks <CacheDir>/singbox/sidecar.pid, skips cleanup if the owning
// RouteHelm instance (OwnerPID) is still alive, verifies that the referenced process image name
// contains "sing-box" before terminating it, and removes the stale PID marker.
func CleanupStaleSidecarPID(cacheDir string) error {
	if strings.TrimSpace(cacheDir) == "" {
		return nil
	}
	pidPath := SidecarPIDPath(cacheDir)
	rec, err := readSidecarPIDRecord(pidPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		_ = os.Remove(pidPath)
		return nil
	}
	if rec.OwnerPID > 0 && isProcessAlive(rec.OwnerPID) {
		return nil
	}
	defer func() { _ = os.Remove(pidPath) }()

	if rec.PID <= 0 || rec.PID == os.Getpid() {
		return nil
	}
	imgName, ok := lookupProcessImageName(rec.PID)
	if !ok || !isSingBoxImageName(imgName) {
		return nil
	}
	return terminateProcessByPID(rec.PID, 2*time.Second)
}

func isSingBoxImageName(name string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(name)))
	return strings.Contains(base, "sing-box")
}

// sidecarProcess wraps a running child process with OS-specific lifecycle controls.
type sidecarProcess struct {
	cmd     *exec.Cmd
	pid     int
	pidFile string

	mu     sync.Mutex
	closed bool
	handle procPlatformHandle

	waitOnce sync.Once
	waitErr  error
	doneCh   chan struct{}
}

func startSidecarProcess(cmd *exec.Cmd, pidFile string, binaryPath string) (*sidecarProcess, error) {
	configureSidecarCmd(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}

	p := &sidecarProcess{
		cmd:     cmd,
		pid:     pid,
		pidFile: pidFile,
		doneCh:  make(chan struct{}),
	}

	if pid > 0 {
		handle, err := attachSidecarLifecycle(pid)
		if err == nil {
			p.handle = handle
		}
		_ = writeSidecarPIDFile(pidFile, pid, binaryPath)
	}

	go func() {
		err := cmd.Wait()
		p.waitOnce.Do(func() {
			p.waitErr = err
			close(p.doneCh)
		})
	}()

	return p, nil
}

func (p *sidecarProcess) PID() int {
	if p == nil {
		return 0
	}
	return p.pid
}

func (p *sidecarProcess) Done() <-chan struct{} {
	return p.doneCh
}

func (p *sidecarProcess) WaitErr() error {
	<-p.doneCh
	return p.waitErr
}

// Stop terminates the sidecar process cleanly (SIGTERM -> grace -> SIGKILL on Unix;
// Job Object termination + handle close on Windows) and removes the PID file.
func (p *sidecarProcess) Stop(grace time.Duration) error {
	if p == nil {
		return nil
	}
	if grace <= 0 {
		grace = 2 * time.Second
	}
	p.mu.Lock()
	alreadyClosed := p.closed
	p.closed = true
	handle := p.handle
	p.handle = procPlatformHandle{}
	p.mu.Unlock()

	if !alreadyClosed {
		_ = stopSidecarPlatform(p.cmd, handle, p.doneCh, grace)
	}
	select {
	case <-p.doneCh:
	case <-time.After(grace + time.Second):
	}
	if p.pidFile != "" {
		_ = os.Remove(p.pidFile)
	}
	return nil
}

// CleanupAfterExit releases OS handles and removes the PID file after an unexpected exit.
func (p *sidecarProcess) CleanupAfterExit() {
	if p == nil {
		return
	}
	p.mu.Lock()
	handle := p.handle
	p.handle = procPlatformHandle{}
	p.closed = true
	p.mu.Unlock()

	releaseSidecarPlatformHandle(handle)
	if p.pidFile != "" {
		_ = os.Remove(p.pidFile)
	}
}

// writeFileAtomic writes content to path via temp file + sync + chmod + rename.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// secureDeleteFile overwrites a sensitive ephemeral file with zeros before removing it.
func secureDeleteFile(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return
	}
	if st.Size() > 0 && st.Size() <= 8*1024*1024 {
		if f, err := os.OpenFile(path, os.O_WRONLY, 0o600); err == nil {
			zeros := make([]byte, st.Size())
			_, _ = f.WriteAt(zeros, 0)
			_ = f.Sync()
			_ = f.Close()
		}
	}
	_ = os.Remove(path)
}
