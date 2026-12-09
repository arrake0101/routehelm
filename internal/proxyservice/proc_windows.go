//go:build windows

package proxyservice

import (
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const winProcessStillActive = 259

func configureChildCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP
}

func gracefulStopProcess(cmd *exec.Cmd, doneCh <-chan struct{}, grace time.Duration) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if grace <= 0 {
		grace = 2 * time.Second
	}
	pid := uint32(cmd.Process.Pid)
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, pid); err == nil {
		select {
		case <-doneCh:
			return
		case <-time.After(grace):
		}
	}
	_ = cmd.Process.Kill()
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
	}
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }()

	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == winProcessStillActive
}

// IsCurrentProcessElevated reports whether the current process token is elevated on Windows.
func IsCurrentProcessElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
