//go:build linux

package proxyservice

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	linuxSystemdUnitName = "routehelm-service.service"
	linuxSystemdUnitPath = "/etc/systemd/system/routehelm-service.service"
)

func queryPlatformServiceState() (installed bool, running bool) {
	installed = isRegularLocalFile(linuxSystemdUnitPath)
	if !installed {
		return false, false
	}
	err := exec.Command("systemctl", "is-active", "--quiet", linuxSystemdUnitName).Run()
	return true, err == nil
}

func renderSystemdUnit(binPath string) string {
	return fmt.Sprintf(`[Unit]
Description=RouteHelm Core Service
After=network.target

[Service]
Type=simple
ExecStart=%s run
Restart=on-failure
RestartSec=2
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW

[Install]
WantedBy=multi-user.target
`, binPath)
}

// InstallSelf installs the Linux systemd service unit and enables it (must run as root).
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
		return err
	}
	dst := DefaultInstalledBinaryPath()
	_ = exec.Command("systemctl", "stop", linuxSystemdUnitName).Run()
	if filepath.Clean(srcAbs) != filepath.Clean(dst) {
		if err := copyBinaryAtomic(srcAbs, dst); err != nil {
			return err
		}
	}
	if _, err := EnsureToken(DefaultTokenPath()); err != nil {
		return err
	}
	if err := writeFileAtomic(linuxSystemdUnitPath, []byte(renderSystemdUnit(dst)), 0o755, 0o644); err != nil {
		return fmt.Errorf("write systemd unit: %w", err)
	}
	if out, err := exec.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl daemon-reload failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command("systemctl", "enable", "--now", linuxSystemdUnitName).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl enable failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// UninstallSelf disables and removes the Linux systemd service unit and files (must run as root).
func UninstallSelf() error {
	_ = exec.Command("systemctl", "disable", "--now", linuxSystemdUnitName).Run()
	_ = os.Remove(linuxSystemdUnitPath)
	_ = exec.Command("systemctl", "daemon-reload").Run()
	_ = os.Remove(DefaultIPCAddr())
	_ = os.Remove(DefaultTokenPath())
	_ = os.Remove(DefaultInstalledBinaryPath())
	return nil
}

// RestartSelf restarts the Linux systemd service (must run as root).
func RestartSelf() error {
	if out, err := exec.Command("systemctl", "restart", linuxSystemdUnitName).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl restart failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// InstallElevated elevates installation via pkexec or runs directly when euid == 0.
func InstallElevated(ctx context.Context, sourceBin string) error {
	if os.Geteuid() == 0 {
		return InstallSelf(sourceBin)
	}
	return runPkexec(ctx, sourceBin, "install", "--source", sourceBin)
}

// UninstallElevated elevates uninstallation via pkexec or runs directly when euid == 0.
func UninstallElevated(ctx context.Context, helperBin string) error {
	if os.Geteuid() == 0 {
		return UninstallSelf()
	}
	return runPkexec(ctx, helperBin, "uninstall")
}

// RestartElevated elevates restart via pkexec or runs directly when euid == 0.
func RestartElevated(ctx context.Context, helperBin string) error {
	if os.Geteuid() == 0 {
		return RestartSelf()
	}
	return runPkexec(ctx, helperBin, "restart")
}

func runPkexec(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "pkexec", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 126 {
			return ErrElevationCanceled
		}
		return fmt.Errorf("pkexec elevation failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
