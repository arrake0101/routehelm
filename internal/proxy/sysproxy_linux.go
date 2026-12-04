//go:build linux

package proxy

import (
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
)

type linuxSysProxyBackend struct{}

// DefaultSysProxyBackend returns the best-effort GNOME gsettings proxy backend,
// falling back to a clean no-op when gsettings is absent.
func DefaultSysProxyBackend() SysProxyBackend {
	return &linuxSysProxyBackend{}
}

func (l *linuxSysProxyBackend) Read() (SysProxyState, error) {
	state := SysProxyState{Platform: "linux"}
	if _, err := exec.LookPath("gsettings"); err != nil {
		return state, nil
	}
	state.LinuxMode = gsettingsGet("org.gnome.system.proxy", "mode")
	state.LinuxIgnoreHosts = gsettingsGet("org.gnome.system.proxy", "ignore-hosts")
	state.AutoConfigURL = strings.Trim(gsettingsGet("org.gnome.system.proxy", "autoconfig-url"), "'\"")
	if state.AutoConfigURL != "" {
		state.HasAutoConfigURL = true
	}
	state.LinuxHTTPHost = gsettingsGet("org.gnome.system.proxy.http", "host")
	state.LinuxHTTPPort, _ = strconv.Atoi(gsettingsGet("org.gnome.system.proxy.http", "port"))
	state.LinuxHTTPSHost = gsettingsGet("org.gnome.system.proxy.https", "host")
	state.LinuxHTTPSPort, _ = strconv.Atoi(gsettingsGet("org.gnome.system.proxy.https", "port"))
	state.LinuxSOCKSHost = gsettingsGet("org.gnome.system.proxy.socks", "host")
	state.LinuxSOCKSPort, _ = strconv.Atoi(gsettingsGet("org.gnome.system.proxy.socks", "port"))
	state.Enabled = strings.Trim(state.LinuxMode, "'\" ") == "manual"
	if state.Enabled && state.LinuxHTTPHost != "" && state.LinuxHTTPPort > 0 {
		state.Server = net.JoinHostPort(strings.Trim(state.LinuxHTTPHost, "'\""), strconv.Itoa(state.LinuxHTTPPort))
	}
	return state, nil
}

func (l *linuxSysProxyBackend) Apply(state SysProxyState) error {
	if _, err := exec.LookPath("gsettings"); err != nil {
		// Best-effort no-op on headless/non-GNOME Linux environments.
		return nil
	}
	if state.IsRestore || !state.Enabled || state.LinuxMode != "" {
		mode := strings.Trim(state.LinuxMode, "'\" ")
		if mode == "" {
			mode = "none"
		}
		if state.LinuxIgnoreHosts != "" {
			_ = exec.Command("gsettings", "set", "org.gnome.system.proxy", "ignore-hosts", state.LinuxIgnoreHosts).Run()
		}
		if state.LinuxHTTPHost != "" {
			_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.http", "host", strings.Trim(state.LinuxHTTPHost, "'\"")).Run()
			_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.http", "port", strconv.Itoa(state.LinuxHTTPPort)).Run()
		}
		if state.LinuxHTTPSHost != "" {
			_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.https", "host", strings.Trim(state.LinuxHTTPSHost, "'\"")).Run()
			_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.https", "port", strconv.Itoa(state.LinuxHTTPSPort)).Run()
		}
		if state.LinuxSOCKSHost != "" {
			_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.socks", "host", strings.Trim(state.LinuxSOCKSHost, "'\"")).Run()
			_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.socks", "port", strconv.Itoa(state.LinuxSOCKSPort)).Run()
		}
		if state.HasAutoConfigURL || state.AutoConfigURL != "" {
			_ = exec.Command("gsettings", "set", "org.gnome.system.proxy", "autoconfig-url", strings.Trim(state.AutoConfigURL, "'\"")).Run()
		}
		_ = exec.Command("gsettings", "set", "org.gnome.system.proxy", "mode", mode).Run()
		return nil
	}

	host, portStr, err := net.SplitHostPort(strings.TrimSpace(state.Server))
	if err != nil {
		return fmt.Errorf("invalid linux proxy server %q: %w", state.Server, err)
	}
	entries := ParseBypassEntries(MergeBypassList(state.Bypass, "linux"))
	quoted := make([]string, 0, len(entries))
	for _, e := range entries {
		quoted = append(quoted, fmt.Sprintf("'%s'", strings.ReplaceAll(e, "'", "")))
	}
	ignoreList := "[" + strings.Join(quoted, ", ") + "]"

	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.http", "host", host).Run()
	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.http", "port", portStr).Run()
	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.https", "host", host).Run()
	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.https", "port", portStr).Run()
	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.socks", "host", host).Run()
	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy.socks", "port", portStr).Run()
	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy", "ignore-hosts", ignoreList).Run()
	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy", "mode", "manual").Run()
	return nil
}

func gsettingsGet(schema, key string) string {
	out, err := exec.Command("gsettings", "get", schema, key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
