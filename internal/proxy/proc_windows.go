//go:build windows

package proxy

import (
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type procPlatformHandle struct {
	job windows.Handle
}

// configureSidecarCmd hides the child console window on Windows so sing-box.exe
// never flashes a black terminal window.
func configureSidecarCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP
}

// attachSidecarLifecycle creates a Windows Job Object with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE and assigns the child process to it.
// If routehelm.exe crashes or is force-killed, the Windows kernel immediately
// terminates sing-box.exe with zero zombie processes.
func attachSidecarLifecycle(pid int) (procPlatformHandle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return procPlatformHandle{}, err
	}

	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return procPlatformHandle{}, err
	}

	procHandle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(pid),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return procPlatformHandle{}, err
	}
	defer func() { _ = windows.CloseHandle(procHandle) }()

	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		_ = windows.CloseHandle(job)
		return procPlatformHandle{}, err
	}

	return procPlatformHandle{job: job}, nil
}

func stopSidecarPlatform(cmd *exec.Cmd, handle procPlatformHandle, doneCh <-chan struct{}, grace time.Duration) error {
	if grace <= 0 {
		grace = 2 * time.Second
	}
	if cmd != nil && cmd.Process != nil && cmd.Process.Pid > 0 {
		if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid)); err == nil {
			select {
			case <-doneCh:
				if handle.job != 0 {
					_ = windows.CloseHandle(handle.job)
				}
				return nil
			case <-time.After(grace):
			}
		}
	}
	if handle.job != 0 {
		_ = windows.TerminateJobObject(handle.job, 0)
		_ = windows.CloseHandle(handle.job)
	}
	select {
	case <-doneCh:
		return nil
	case <-time.After(grace):
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	return nil
}

func releaseSidecarPlatformHandle(handle procPlatformHandle) {
	if handle.job != 0 {
		_ = windows.CloseHandle(handle.job)
	}
}

func lookupProcessImageName(pid int) (string, bool) {
	if pid <= 0 {
		return "", false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer func() { _ = windows.CloseHandle(h) }()

	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return "", false
	}
	return windows.UTF16ToString(buf[:size]), true
}

func terminateProcessByPID(pid int, grace time.Duration) error {
	if pid <= 0 {
		return nil
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseHandle(h) }()

	if err := windows.TerminateProcess(h, 1); err != nil {
		return err
	}
	waitMs := uint32(grace.Milliseconds())
	if waitMs == 0 {
		waitMs = 2000
	}
	_, _ = windows.WaitForSingleObject(h, waitMs)
	return nil
}

const winProcessStillActive = 259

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
