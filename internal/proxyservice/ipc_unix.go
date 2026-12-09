//go:build !windows

package proxyservice

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ListenIPC binds a local Unix domain socket at addr with 0666 permissions.
func ListenIPC(addr string) (net.Listener, error) {
	clean := strings.TrimSpace(addr)
	if clean == "" {
		clean = DefaultIPCAddr()
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(clean); err == nil {
		_ = os.Remove(clean)
	}
	ln, err := net.Listen("unix", clean)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(clean, 0o666); err != nil {
		_ = ln.Close()
		_ = os.Remove(clean)
		return nil, err
	}
	return ln, nil
}

// DialIPC connects to the local Unix domain socket at addr.
func DialIPC(ctx context.Context, addr string) (net.Conn, error) {
	clean := strings.TrimSpace(addr)
	if clean == "" {
		clean = DefaultIPCAddr()
	}
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	return dialer.DialContext(ctx, "unix", clean)
}
