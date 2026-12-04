//go:build windows

package proxy

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func configureGuardCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
}

// waitForParentProcessExit opens the parent process with SYNCHRONIZE access and
// blocks in the Windows kernel until the parent terminates (normal or crash).
func waitForParentProcessExit(parentPID int) error {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(parentPID))
	if err != nil {
		// Parent has already exited or cannot be opened; proceed directly to backup check.
		return nil
	}
	defer func() { _ = windows.CloseHandle(h) }()
	_, _ = windows.WaitForSingleObject(h, windows.INFINITE)
	return nil
}
