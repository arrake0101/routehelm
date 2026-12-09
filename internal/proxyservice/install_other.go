//go:build !windows && !darwin && !linux

package proxyservice

import "context"

func queryPlatformServiceState() (installed bool, running bool) {
	return false, false
}

// InstallSelf returns ErrUnsupportedPlatform on unsupported operating systems.
func InstallSelf(_ string) error {
	return ErrUnsupportedPlatform
}

// UninstallSelf returns ErrUnsupportedPlatform on unsupported operating systems.
func UninstallSelf() error {
	return ErrUnsupportedPlatform
}

// RestartSelf returns ErrUnsupportedPlatform on unsupported operating systems.
func RestartSelf() error {
	return ErrUnsupportedPlatform
}

// InstallElevated returns ErrUnsupportedPlatform on unsupported operating systems.
func InstallElevated(_ context.Context, _ string) error {
	return ErrUnsupportedPlatform
}

// UninstallElevated returns ErrUnsupportedPlatform on unsupported operating systems.
func UninstallElevated(_ context.Context, _ string) error {
	return ErrUnsupportedPlatform
}

// RestartElevated returns ErrUnsupportedPlatform on unsupported operating systems.
func RestartElevated(_ context.Context, _ string) error {
	return ErrUnsupportedPlatform
}
