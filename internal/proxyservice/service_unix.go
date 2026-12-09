//go:build !windows

package proxyservice

import (
	"context"
	"fmt"
	"time"
)

// IsRunningAsWindowsService always returns false on non-Windows platforms.
func IsRunningAsWindowsService() bool {
	return false
}

// RunServiceDaemon runs the core service IPC HTTP daemon until ctx is canceled.
func RunServiceDaemon(ctx context.Context, cfg ServerConfig) error {
	srv, err := NewServer(cfg)
	if err != nil {
		return err
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start()
	}()
	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("core service server: %w", err)
		}
		return nil
	}
}
