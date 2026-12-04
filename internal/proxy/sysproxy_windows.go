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

type winInetKey interface {
	GetIntegerValue(name string) (uint64, uint32, error)
	GetStringValue(name string) (string, uint32, error)
	SetDWordValue(name string, value uint32) error
	SetStringValue(name, value string) error
	DeleteValue(name string) error
	Close() error
}

type windowsSysProxyBackend struct {
	openReadFn  func() (winInetKey, error)
	openWriteFn func() (winInetKey, error)
	notifyFn    func()
}

// DefaultSysProxyBackend returns the pure-Go Windows HKCU + WinINet system proxy backend.
func DefaultSysProxyBackend() SysProxyBackend {
	return &windowsSysProxyBackend{}
}

func (w *windowsSysProxyBackend) openRead() (winInetKey, error) {
	if w.openReadFn != nil {
		return w.openReadFn()
	}
	return registry.OpenKey(registry.CURRENT_USER, winInetSettingsPath, registry.QUERY_VALUE)
}

func (w *windowsSysProxyBackend) openWrite() (winInetKey, error) {
	if w.openWriteFn != nil {
		return w.openWriteFn()
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, winInetSettingsPath, registry.SET_VALUE|registry.QUERY_VALUE)
	return k, err
}

func (w *windowsSysProxyBackend) Read() (SysProxyState, error) {
	k, err := w.openRead()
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
	if pac, _, err := k.GetStringValue("AutoConfigURL"); err == nil {
		state.AutoConfigURL = pac
		state.HasAutoConfigURL = true
	}
	return state, nil
}

func (w *windowsSysProxyBackend) Apply(state SysProxyState) error {
	k, err := w.openWrite()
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

	if state.Enabled && !state.IsRestore {
		if err := k.SetStringValue("ProxyServer", strings.TrimSpace(state.Server)); err != nil {
			return fmt.Errorf("set ProxyServer: %w", err)
		}
		bypass := MergeBypassList(state.Bypass, "windows")
		if err := k.SetStringValue("ProxyOverride", bypass); err != nil {
			return fmt.Errorf("set ProxyOverride: %w", err)
		}
		// Clear PAC AutoConfigURL while manual local proxy is active so browsers/WinINet don't bypass ProxyServer.
		_ = k.DeleteValue("AutoConfigURL")
	} else {
		// Verbatim restore (regardless of whether backup had Enabled==true or Enabled==false).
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
		if state.HasAutoConfigURL || state.AutoConfigURL != "" {
			if err := k.SetStringValue("AutoConfigURL", state.AutoConfigURL); err != nil {
				return fmt.Errorf("restore AutoConfigURL: %w", err)
			}
		} else {
			_ = k.DeleteValue("AutoConfigURL")
		}
	}

	if w.notifyFn != nil {
		w.notifyFn()
	} else {
		notifyWinInetProxyChanged()
	}
	return nil
}

func notifyWinInetProxyChanged() {
	if procInternetSetOption.Find() != nil {
		return
	}
	_, _, _ = procInternetSetOption.Call(0, uintptr(internetOptionSettingsChange), 0, 0)
	_, _, _ = procInternetSetOption.Call(0, uintptr(internetOptionRefresh), 0, 0)
}
