//go:build windows

package proxyservice

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/sys/windows/svc"
)

const (
	// WindowsServiceName is the registered Windows SCM service identifier.
	WindowsServiceName = "RouteHelmService"
	// WindowsServiceDisplayName is the display name shown in services.msc.
	WindowsServiceDisplayName = "RouteHelm Core Service"
	// WindowsServiceDescription describes the service in Windows SCM.
	WindowsServiceDescription = "RouteHelm privileged core helper service for TUN mode"
)

type windowsServiceHandler struct {
	cfg ServerConfig
}

func (h *windowsServiceHandler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}

	srv, err := NewServer(h.cfg)
	if err != nil {
		status <- svc.Status{State: svc.Stopped}
		return false, 1
	}
	if err := srv.StartAsync(); err != nil {
		status <- svc.Status{State: svc.Stopped}
		return false, 2
	}

	status <- svc.Status{State: svc.Running, Accepts: accepted}

	for change := range req {
		switch change.Cmd {
		case svc.Interrogate:
			status <- change.CurrentStatus
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = srv.Shutdown(shutCtx)
			cancel()
			status <- svc.Status{State: svc.Stopped}
			return false, 0
		}
	}
	return false, 0
}

// IsRunningAsWindowsService reports whether the current process is hosted by Windows SCM.
func IsRunningAsWindowsService() bool {
	isSvc, err := svc.IsWindowsService()
	return err == nil && isSvc
}

// RunServiceDaemon runs the core service daemon under Windows SCM when hosted as a service,
// or in the foreground until ctx is canceled.
func RunServiceDaemon(ctx context.Context, cfg ServerConfig) error {
	if IsRunningAsWindowsService() {
		return svc.Run(WindowsServiceName, &windowsServiceHandler{cfg: cfg})
	}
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
