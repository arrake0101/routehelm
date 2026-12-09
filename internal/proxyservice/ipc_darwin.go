//go:build darwin

package proxyservice

// DefaultIPCAddr returns the macOS Unix domain socket path for routehelm-service.
func DefaultIPCAddr() string {
	return "/var/run/routehelm-service.sock"
}

// DefaultTokenPath returns the macOS local authentication token path.
func DefaultTokenPath() string {
	return "/Library/Application Support/RouteHelm/service.token"
}

// DefaultInstalledBinaryPath returns the macOS installed daemon binary path.
func DefaultInstalledBinaryPath() string {
	return "/Library/Application Support/RouteHelm/bin/routehelm-service"
}

func platformSupported() bool {
	return true
}

func platformElevationMethod() string {
	return "osascript"
}
