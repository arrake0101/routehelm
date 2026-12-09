//go:build darwin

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
	darwinLaunchDaemonLabel = "com.routehelm.service"
	darwinLaunchDaemonPlist = "/Library/LaunchDaemons/com.routehelm.service.plist"
)

func queryPlatformServiceState() (installed bool, running bool) {
	installed = isRegularLocalFile(darwinLaunchDaemonPlist)
	if !installed {
		return false, false
	}
	cmd := exec.Command("launchctl", "print", "system/"+darwinLaunchDaemonLabel)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return true, false
	}
	return true, strings.Contains(string(out), "state = running")
}

func renderDarwinPlist(binPath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>run</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>/var/log/routehelm-service.log</string>
	<key>StandardErrorPath</key>
	<string>/var/log/routehelm-service.log</string>
</dict>
</plist>
`, darwinLaunchDaemonLabel, binPath)
}

// InstallSelf installs the macOS LaunchDaemon binary and plist (must run as root).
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
	_ = exec.Command("launchctl", "bootout", "system/"+darwinLaunchDaemonLabel).Run()
	if filepath.Clean(srcAbs) != filepath.Clean(dst) {
		if err := copyBinaryAtomic(srcAbs, dst); err != nil {
			return err
		}
	}
	if _, err := EnsureToken(DefaultTokenPath()); err != nil {
		return err
	}
	if err := writeFileAtomic(darwinLaunchDaemonPlist, []byte(renderDarwinPlist(dst)), 0o755, 0o644); err != nil {
		return fmt.Errorf("write launchd plist: %w", err)
	}
	if out, err := exec.Command("launchctl", "bootstrap", "system", darwinLaunchDaemonPlist).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl bootstrap failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// UninstallSelf stops and removes the macOS LaunchDaemon and files (must run as root).
func UninstallSelf() error {
	_ = exec.Command("launchctl", "bootout", "system/"+darwinLaunchDaemonLabel).Run()
	_ = os.Remove(darwinLaunchDaemonPlist)
	_ = os.Remove(DefaultIPCAddr())
	_ = os.Remove(DefaultTokenPath())
	_ = os.Remove(DefaultInstalledBinaryPath())
	return nil
}

// RestartSelf restarts the macOS LaunchDaemon (must run as root).
func RestartSelf() error {
	if err := exec.Command("launchctl", "kickstart", "-k", "system/"+darwinLaunchDaemonLabel).Run(); err == nil {
		return nil
	}
	_ = exec.Command("launchctl", "bootout", "system/"+darwinLaunchDaemonLabel).Run()
	if out, err := exec.Command("launchctl", "bootstrap", "system", darwinLaunchDaemonPlist).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl restart failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// InstallElevated elevates installation via macOS osascript administrator prompt.
func InstallElevated(ctx context.Context, sourceBin string) error {
	if os.Geteuid() == 0 {
		return InstallSelf(sourceBin)
	}
	shellCmd := fmt.Sprintf("%s install --source %s", shellQuote(sourceBin), shellQuote(sourceBin))
	return runOsascriptAdmin(ctx, shellCmd)
}

// UninstallElevated elevates uninstallation via macOS osascript administrator prompt.
func UninstallElevated(ctx context.Context, helperBin string) error {
	if os.Geteuid() == 0 {
		return UninstallSelf()
	}
	shellCmd := fmt.Sprintf("%s uninstall", shellQuote(helperBin))
	return runOsascriptAdmin(ctx, shellCmd)
}

// RestartElevated elevates service restart via macOS osascript administrator prompt.
func RestartElevated(ctx context.Context, helperBin string) error {
	if os.Geteuid() == 0 {
		return RestartSelf()
	}
	shellCmd := fmt.Sprintf("%s restart", shellQuote(helperBin))
	return runOsascriptAdmin(ctx, shellCmd)
}

func runOsascriptAdmin(ctx context.Context, shellCmd string) error {
	escaped := strings.ReplaceAll(shellCmd, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	script := fmt.Sprintf(`do shell script "%s" with administrator privileges`, escaped)
	cmd := exec.CommandContext(ctx, "osascript", "-e", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(strings.ToLower(msg), "user canceled") || strings.Contains(msg, "-128") {
			return ErrElevationCanceled
		}
		return fmt.Errorf("osascript elevation failed: %w (%s)", err, msg)
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
