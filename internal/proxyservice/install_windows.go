//go:build windows

package proxyservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
)

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           windows.Handle
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       windows.Handle
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      windows.Handle
	dwHotKey       uint32
	hIconOrMonitor windows.Handle
	hProcess       windows.Handle
}

func queryPlatformServiceState() (installed bool, running bool) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return isRegularLocalFile(DefaultInstalledBinaryPath()), false
	}
	defer func() { _ = windows.CloseServiceHandle(scm) }()

	namePtr, err := windows.UTF16PtrFromString(WindowsServiceName)
	if err != nil {
		return false, false
	}
	hSvc, err := windows.OpenService(scm, namePtr, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false, false
	}
	defer func() { _ = windows.CloseServiceHandle(hSvc) }()

	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(hSvc, &st); err != nil {
		return true, false
	}
	return true, st.CurrentState == windows.SERVICE_RUNNING
}

// InstallSelf copies the service binary to ProgramData, registers the Windows SCM service, and starts it.
func InstallSelf(sourcePath string) error {
	src := strings.TrimSpace(sourcePath)
	if src == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable: %w", err)
		}
		src = exe
	}
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return fmt.Errorf("resolve source path: %w", err)
	}
	dst := DefaultInstalledBinaryPath()

	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect windows scm: %w", err)
	}
	defer func() { _ = m.Disconnect() }()

	if existing, oerr := m.OpenService(WindowsServiceName); oerr == nil {
		_ = stopWindowsService(existing, 5*time.Second)
		_ = existing.Close()
	}

	if !strings.EqualFold(filepath.Clean(srcAbs), filepath.Clean(dst)) {
		if err := copyBinaryAtomic(srcAbs, dst); err != nil {
			return fmt.Errorf("copy service binary: %w", err)
		}
	}
	if _, err := EnsureToken(DefaultTokenPath()); err != nil {
		return err
	}

	cfg := mgr.Config{
		StartType:   mgr.StartAutomatic,
		DisplayName: WindowsServiceDisplayName,
		Description: WindowsServiceDescription,
	}

	s, err := m.OpenService(WindowsServiceName)
	if err == nil {
		_ = stopWindowsService(s, 5*time.Second)
		_ = s.Delete()
		_ = s.Close()
		waitServiceDeleted(m, WindowsServiceName, 5*time.Second)
	}

	s, err = m.CreateService(WindowsServiceName, dst, cfg, "run")
	if err != nil {
		return fmt.Errorf("create windows service: %w", err)
	}
	defer func() { _ = s.Close() }()

	if err := s.Start(); err != nil {
		return fmt.Errorf("start windows service: %w", err)
	}
	client := NewClient("")
	return client.waitUntilHealthy(context.Background(), 10*time.Second)
}

// UninstallSelf stops and removes the Windows SCM service and installed helper files.
func UninstallSelf() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect windows scm: %w", err)
	}
	defer func() { _ = m.Disconnect() }()

	if s, oerr := m.OpenService(WindowsServiceName); oerr == nil {
		_ = stopWindowsService(s, 5*time.Second)
		derr := s.Delete()
		_ = s.Close()
		if derr != nil {
			return fmt.Errorf("delete windows service: %w", derr)
		}
		waitServiceDeleted(m, WindowsServiceName, 5*time.Second)
	}

	_ = os.Remove(DefaultTokenPath())
	_ = os.Remove(DefaultInstalledBinaryPath())
	return nil
}

// RestartSelf restarts the installed Windows SCM service.
func RestartSelf() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect windows scm: %w", err)
	}
	defer func() { _ = m.Disconnect() }()

	s, err := m.OpenService(WindowsServiceName)
	if err != nil {
		return fmt.Errorf("open windows service: %w", err)
	}
	defer func() { _ = s.Close() }()

	_ = stopWindowsService(s, 5*time.Second)
	if err := s.Start(); err != nil {
		return fmt.Errorf("start windows service: %w", err)
	}
	return nil
}

func stopWindowsService(s *mgr.Service, timeout time.Duration) error {
	st, err := s.Query()
	if err != nil || st.State == svc.Stopped {
		return nil
	}
	_, _ = s.Control(svc.Stop)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		cur, qerr := s.Query()
		if qerr != nil || cur.State == svc.Stopped {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("timed out waiting for windows service to stop")
}

func waitServiceDeleted(m *mgr.Mgr, name string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s, err := m.OpenService(name)
		if err != nil {
			return
		}
		_ = s.Close()
		time.Sleep(150 * time.Millisecond)
	}
}

// InstallElevated elevates routehelm-service.exe install once via Windows UAC.
func InstallElevated(ctx context.Context, sourceBin string) error {
	if IsCurrentProcessElevated() {
		return InstallSelf(sourceBin)
	}
	params := fmt.Sprintf(`install --source "%s"`, sourceBin)
	return runElevatedHelper(ctx, sourceBin, params)
}

// UninstallElevated elevates routehelm-service.exe uninstall via Windows UAC.
func UninstallElevated(ctx context.Context, helperBin string) error {
	if IsCurrentProcessElevated() {
		return UninstallSelf()
	}
	return runElevatedHelper(ctx, helperBin, "uninstall")
}

// RestartElevated elevates routehelm-service.exe restart via Windows UAC.
func RestartElevated(ctx context.Context, helperBin string) error {
	if IsCurrentProcessElevated() {
		return RestartSelf()
	}
	return runElevatedHelper(ctx, helperBin, "restart")
}

func runElevatedHelper(ctx context.Context, exePath, params string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	paramPtr, err := windows.UTF16PtrFromString(params)
	if err != nil {
		return err
	}
	dirPtr, err := windows.UTF16PtrFromString(filepath.Dir(exePath))
	if err != nil {
		return err
	}

	info := shellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:        seeMaskNoCloseProcess | seeMaskNoAsync,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramPtr,
		lpDirectory:  dirPtr,
		nShow:        windows.SW_HIDE,
	}

	r1, _, e1 := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		if errors.Is(e1, windows.ERROR_CANCELLED) {
			return ErrElevationCanceled
		}
		return fmt.Errorf("uac elevation failed: %w", e1)
	}
	if info.hProcess == 0 {
		return nil
	}
	defer func() { _ = windows.CloseHandle(info.hProcess) }()

	waitDone := make(chan error, 1)
	go func() {
		_, werr := windows.WaitForSingleObject(info.hProcess, 60000)
		if werr != nil {
			waitDone <- werr
			return
		}
		var code uint32
		if gerr := windows.GetExitCodeProcess(info.hProcess, &code); gerr != nil {
			waitDone <- gerr
			return
		}
		if code != 0 {
			waitDone <- fmt.Errorf("elevated service helper exited with code %d", code)
			return
		}
		waitDone <- nil
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-waitDone:
		return err
	}
}
