//go:build windows

package proxy

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	winInetSettingsPath          = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	internetOptionSettingsChange = 39
	internetOptionRefresh        = 37
)

var (
	modWininet            = windows.NewLazySystemDLL("wininet.dll")
	procInternetSetOption = modWininet.NewProc("InternetSetOptionW")
)

type windowsSysProxyBackend struct{}

// DefaultSysProxyBackend returns the pure-Go Windows HKCU + WinINet system proxy backend.
func DefaultSysProxyBackend() SysProxyBackend {
	return &windowsSysProxyBackend{}
}

func (w *windowsSysProxyBackend) Read() (SysProxyState, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, winInetSettingsPath, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return SysProxyState{Platform: "windows"}, nil
		}
		return SysProxyState{}, fmt.Errorf("open internet settings key: %w", err)
	}
	defer func() { _ = k.Close() }()

	state := SysProxyState{Platform: "windows"}
	if enabled, _, err := k.GetIntegerValue("ProxyEnable"); err == nil {
		state.Enabled = enabled != 0
	}
	if server, _, err := k.GetStringValue("ProxyServer"); err == nil {
		state.Server = server
		state.HasServer = true
	}
	if override, _, err := k.GetStringValue("ProxyOverride"); err == nil {
		state.Bypass = override
		state.HasBypass = true
	}
	return state, nil
}

func (w *windowsSysProxyBackend) Apply(state SysProxyState) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, winInetSettingsPath, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("open internet settings key for write: %w", err)
	}
	defer func() { _ = k.Close() }()

	var enableVal uint32
	if state.Enabled {
		enableVal = 1
	}
	if err := k.SetDWordValue("ProxyEnable", enableVal); err != nil {
		return fmt.Errorf("set ProxyEnable: %w", err)
	}

	if state.Enabled {
		if err := k.SetStringValue("ProxyServer", strings.TrimSpace(state.Server)); err != nil {
			return fmt.Errorf("set ProxyServer: %w", err)
		}
		bypass := MergeBypassList(state.Bypass, "windows")
		if err := k.SetStringValue("ProxyOverride", bypass); err != nil {
			return fmt.Errorf("set ProxyOverride: %w", err)
		}
	} else {
		if state.HasServer || state.Server != "" {
			if err := k.SetStringValue("ProxyServer", state.Server); err != nil {
				return fmt.Errorf("restore ProxyServer: %w", err)
			}
		} else {
			_ = k.DeleteValue("ProxyServer")
		}
		if state.HasBypass || state.Bypass != "" {
			if err := k.SetStringValue("ProxyOverride", state.Bypass); err != nil {
				return fmt.Errorf("restore ProxyOverride: %w", err)
			}
		} else {
			_ = k.DeleteValue("ProxyOverride")
		}
	}

	notifyWinInetProxyChanged()
	return nil
}

func notifyWinInetProxyChanged() {
	if procInternetSetOption.Find() != nil {
		return
	}
	_, _, _ = procInternetSetOption.Call(0, uintptr(internetOptionSettingsChange), 0, 0)
	_, _, _ = procInternetSetOption.Call(0, uintptr(internetOptionRefresh), 0, 0)
}
