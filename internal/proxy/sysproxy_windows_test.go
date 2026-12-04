//go:build windows

package proxy

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

type fakeWinInetKey struct {
	dwords  map[string]uint32
	strings map[string]string
}

func newFakeWinInetKey() *fakeWinInetKey {
	return &fakeWinInetKey{
		dwords:  make(map[string]uint32),
		strings: make(map[string]string),
	}
}

func (f *fakeWinInetKey) GetIntegerValue(name string) (uint64, uint32, error) {
	v, ok := f.dwords[name]
	if !ok {
		return 0, 0, registry.ErrNotExist
	}
	return uint64(v), registry.DWORD, nil
}

func (f *fakeWinInetKey) GetStringValue(name string) (string, uint32, error) {
	v, ok := f.strings[name]
	if !ok {
		return "", 0, registry.ErrNotExist
	}
	return v, registry.SZ, nil
}

func (f *fakeWinInetKey) SetDWordValue(name string, value uint32) error {
	f.dwords[name] = value
	return nil
}

func (f *fakeWinInetKey) SetStringValue(name, value string) error {
	f.strings[name] = value
	return nil
}

func (f *fakeWinInetKey) DeleteValue(name string) error {
	delete(f.dwords, name)
	delete(f.strings, name)
	return nil
}

func (f *fakeWinInetKey) Close() error { return nil }

func TestWindowsSysProxyBackend_PACAndVerbatimRestore(t *testing.T) {
	// Hermetic fake HKCU key — never touches the live Windows registry.
	fakeKey := newFakeWinInetKey()
	fakeKey.dwords["ProxyEnable"] = 1
	fakeKey.strings["ProxyServer"] = "corp-proxy.internal:8080"
	fakeKey.strings["ProxyOverride"] = "*.corp.internal"
	fakeKey.strings["AutoConfigURL"] = "http://pac.corp.internal/proxy.pac"

	notifyCount := 0
	backend := &windowsSysProxyBackend{
		openReadFn:  func() (winInetKey, error) { return fakeKey, nil },
		openWriteFn: func() (winInetKey, error) { return fakeKey, nil },
		notifyFn:    func() { notifyCount++ },
	}
	ctrl := NewSysProxyController(t.TempDir(), backend, &mockGuardSpawner{})

	// 1. Enable clears AutoConfigURL, sets 127.0.0.1:7897, and merges loopback bypass.
	if err := ctrl.Enable("0.0.0.0", 7897, "*.dev.local"); err != nil {
		t.Fatalf("Enable failed: %v", err)
	}
	if fakeKey.dwords["ProxyEnable"] != 1 || fakeKey.strings["ProxyServer"] != "127.0.0.1:7897" {
		t.Fatalf("unexpected enabled registry values: dwords=%v strings=%v", fakeKey.dwords, fakeKey.strings)
	}
	if _, hasPAC := fakeKey.strings["AutoConfigURL"]; hasPAC {
		t.Fatalf("expected AutoConfigURL cleared while manual proxy is active, got %q", fakeKey.strings["AutoConfigURL"])
	}

	// 2. Restore restores ProxyEnable=1, ProxyServer, ProxyOverride, AND AutoConfigURL VERBATIM (no MergeBypassList mutation!).
	if err := ctrl.Restore(); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if fakeKey.dwords["ProxyEnable"] != 1 {
		t.Fatalf("expected ProxyEnable=1 restored, got %d", fakeKey.dwords["ProxyEnable"])
	}
	if fakeKey.strings["ProxyServer"] != "corp-proxy.internal:8080" {
		t.Fatalf("expected ProxyServer restored verbatim, got %q", fakeKey.strings["ProxyServer"])
	}
	if fakeKey.strings["ProxyOverride"] != "*.corp.internal" {
		t.Fatalf("expected ProxyOverride restored verbatim without MergeBypassList, got %q", fakeKey.strings["ProxyOverride"])
	}
	if fakeKey.strings["AutoConfigURL"] != "http://pac.corp.internal/proxy.pac" {
		t.Fatalf("expected AutoConfigURL restored verbatim, got %q", fakeKey.strings["AutoConfigURL"])
	}
	if notifyCount != 2 {
		t.Fatalf("expected 2 WinINet notifications (enable + restore), got %d", notifyCount)
	}

	// 3. Originally enabled proxy with NO ProxyOverride (HasBypass=false) must delete ProxyOverride on Restore.
	delete(fakeKey.strings, "ProxyOverride")
	if err := ctrl.Enable("127.0.0.1", 7897, ""); err != nil {
		t.Fatalf("second Enable failed: %v", err)
	}
	if err := ctrl.Restore(); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	if _, hasOverride := fakeKey.strings["ProxyOverride"]; hasOverride {
		t.Fatalf("expected ProxyOverride deleted on verbatim restore when originally absent, got %q", fakeKey.strings["ProxyOverride"])
	}
}
