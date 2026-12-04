//go:build !windows

package proxy

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

func configureGuardCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
}

func waitForParentProcessExit(parentPID int) error {
	for {
		if os.Getppid() != parentPID {
			// Also double-check PID liveness in case parentPID was not direct ppid.
			if err := syscall.Kill(parentPID, 0); err != nil {
				return nil
			}
		}
		if err := syscall.Kill(parentPID, 0); err != nil {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
}
