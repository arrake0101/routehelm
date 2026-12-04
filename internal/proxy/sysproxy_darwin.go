//go:build darwin

package proxy

import (
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
)

type darwinSysProxyBackend struct{}

// DefaultSysProxyBackend returns the macOS networksetup system proxy backend.
func DefaultSysProxyBackend() SysProxyBackend {
	return &darwinSysProxyBackend{}
}

func (d *darwinSysProxyBackend) Read() (SysProxyState, error) {
	services, err := listActiveDarwinServices()
	if err != nil {
		return SysProxyState{Platform: "darwin"}, err
	}
	state := SysProxyState{
		Platform: "darwin",
		Services: make([]DarwinServiceProxyState, 0, len(services)),
	}
	for _, svc := range services {
		sp := DarwinServiceProxyState{Service: svc}
		sp.HTTPEnabled, sp.HTTPServer, sp.HTTPPort = readDarwinProxyTuple("-getwebproxy", svc)
		sp.HTTPSEnabled, sp.HTTPSServer, sp.HTTPSPort = readDarwinProxyTuple("-getsecurewebproxy", svc)
		sp.SOCKSEnabled, sp.SOCKSServer, sp.SOCKSPort = readDarwinProxyTuple("-getsocksfirewallproxy", svc)
		sp.AutoProxyEnabled, sp.AutoProxyURL = readDarwinAutoProxy(svc)
		sp.BypassDomains = readDarwinBypassDomains(svc)
		if sp.HTTPEnabled || sp.HTTPSEnabled || sp.SOCKSEnabled {
			state.Enabled = true
			if state.Server == "" && sp.HTTPServer != "" && sp.HTTPPort > 0 {
				state.Server = net.JoinHostPort(sp.HTTPServer, strconv.Itoa(sp.HTTPPort))
			}
		}
		if sp.AutoProxyEnabled && state.AutoConfigURL == "" && sp.AutoProxyURL != "" {
			state.AutoConfigURL = sp.AutoProxyURL
			state.HasAutoConfigURL = true
		}
		state.Services = append(state.Services, sp)
	}
	return state, nil
}

func (d *darwinSysProxyBackend) Apply(state SysProxyState) error {
	// Verbatim restore whenever per-service backup snapshots exist (even if original proxy was enabled).
	if len(state.Services) > 0 && (state.IsRestore || !state.Enabled || state.CapturedAt != "") {
		for _, sp := range state.Services {
			restoreDarwinService(sp)
		}
		return nil
	}

	services, err := listActiveDarwinServices()
	if err != nil {
		return err
	}

	if !state.Enabled || state.IsRestore {
		for _, svc := range services {
			_ = exec.Command("networksetup", "-setwebproxystate", svc, "off").Run()
			_ = exec.Command("networksetup", "-setsecurewebproxystate", svc, "off").Run()
			_ = exec.Command("networksetup", "-setsocksfirewallproxystate", svc, "off").Run()
			_ = exec.Command("networksetup", "-setautoproxystate", svc, "off").Run()
		}
		return nil
	}

	host, portStr, err := net.SplitHostPort(strings.TrimSpace(state.Server))
	if err != nil {
		return fmt.Errorf("invalid darwin proxy server %q: %w", state.Server, err)
	}
	bypass := ParseBypassEntries(MergeBypassList(state.Bypass, "darwin"))
	for _, svc := range services {
		_ = exec.Command("networksetup", "-setautoproxystate", svc, "off").Run()
		_ = exec.Command("networksetup", "-setwebproxy", svc, host, portStr).Run()
		_ = exec.Command("networksetup", "-setsecurewebproxy", svc, host, portStr).Run()
		_ = exec.Command("networksetup", "-setsocksfirewallproxy", svc, host, portStr).Run()
		_ = exec.Command("networksetup", "-setwebproxystate", svc, "on").Run()
		_ = exec.Command("networksetup", "-setsecurewebproxystate", svc, "on").Run()
		_ = exec.Command("networksetup", "-setsocksfirewallproxystate", svc, "on").Run()
		if len(bypass) > 0 {
			args := append([]string{"-setproxybypassdomains", svc}, bypass...)
			_ = exec.Command("networksetup", args...).Run()
		}
	}
	return nil
}

func restoreDarwinService(sp DarwinServiceProxyState) {
	if sp.HTTPEnabled && sp.HTTPServer != "" && sp.HTTPPort > 0 {
		_ = exec.Command("networksetup", "-setwebproxy", sp.Service, sp.HTTPServer, strconv.Itoa(sp.HTTPPort)).Run()
		_ = exec.Command("networksetup", "-setwebproxystate", sp.Service, "on").Run()
	} else {
		_ = exec.Command("networksetup", "-setwebproxystate", sp.Service, "off").Run()
	}
	if sp.HTTPSEnabled && sp.HTTPSServer != "" && sp.HTTPSPort > 0 {
		_ = exec.Command("networksetup", "-setsecurewebproxy", sp.Service, sp.HTTPSServer, strconv.Itoa(sp.HTTPSPort)).Run()
		_ = exec.Command("networksetup", "-setsecurewebproxystate", sp.Service, "on").Run()
	} else {
		_ = exec.Command("networksetup", "-setsecurewebproxystate", sp.Service, "off").Run()
	}
	if sp.SOCKSEnabled && sp.SOCKSServer != "" && sp.SOCKSPort > 0 {
		_ = exec.Command("networksetup", "-setsocksfirewallproxy", sp.Service, sp.SOCKSServer, strconv.Itoa(sp.SOCKSPort)).Run()
		_ = exec.Command("networksetup", "-setsocksfirewallproxystate", sp.Service, "on").Run()
	} else {
		_ = exec.Command("networksetup", "-setsocksfirewallproxystate", sp.Service, "off").Run()
	}
	if sp.AutoProxyEnabled && sp.AutoProxyURL != "" {
		_ = exec.Command("networksetup", "-setautoproxyurl", sp.Service, sp.AutoProxyURL).Run()
		_ = exec.Command("networksetup", "-setautoproxystate", sp.Service, "on").Run()
	} else {
		_ = exec.Command("networksetup", "-setautoproxystate", sp.Service, "off").Run()
	}
	if len(sp.BypassDomains) > 0 {
		args := append([]string{"-setproxybypassdomains", sp.Service}, sp.BypassDomains...)
		_ = exec.Command("networksetup", args...).Run()
	} else {
		_ = exec.Command("networksetup", "-setproxybypassdomains", sp.Service, "Empty").Run()
	}
}

func readDarwinAutoProxy(service string) (bool, string) {
	out, err := exec.Command("networksetup", "-getautoproxyurl", service).Output()
	if err != nil {
		return false, ""
	}
	var enabled bool
	var pacURL string
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		switch key {
		case "enabled":
			enabled = strings.EqualFold(val, "yes")
		case "url":
			if !strings.EqualFold(val, "(null)") {
				pacURL = val
			}
		}
	}
	return enabled, pacURL
}

func listActiveDarwinServices() ([]string, error) {
	out, err := exec.Command("networksetup", "-listallnetworkservices").Output()
	if err != nil {
		return nil, fmt.Errorf("list darwin network services: %w", err)
	}
	lines := strings.Split(string(out), "\n")
	services := make([]string, 0, len(lines))
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || i == 0 || strings.HasPrefix(trimmed, "*") {
			continue
		}
		services = append(services, trimmed)
	}
	return services, nil
}

func readDarwinProxyTuple(flag, service string) (bool, string, int) {
	out, err := exec.Command("networksetup", flag, service).Output()
	if err != nil {
		return false, "", 0
	}
	var enabled bool
	var server string
	var port int
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		switch key {
		case "enabled":
			enabled = strings.EqualFold(val, "yes")
		case "server":
			server = val
		case "port":
			port, _ = strconv.Atoi(val)
		}
	}
	return enabled, server, port
}

func readDarwinBypassDomains(service string) []string {
	out, err := exec.Command("networksetup", "-getproxybypassdomains", service).Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(string(out), "\n")
	domains := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.Contains(strings.ToLower(trimmed), "there aren't any bypass domains") {
			continue
		}
		domains = append(domains, trimmed)
	}
	return domains
}
