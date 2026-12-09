//go:build linux

package proxyservice

// DefaultIPCAddr returns the Linux Unix domain socket path for routehelm-service.
func DefaultIPCAddr() string {
	return "/run/routehelm-service.sock"
}

// DefaultTokenPath returns the Linux local authentication token path.
func DefaultTokenPath() string {
	return "/var/lib/routehelm/service.token"
}

// DefaultInstalledBinaryPath returns the Linux installed daemon binary path.
func DefaultInstalledBinaryPath() string {
	return "/usr/local/lib/routehelm/routehelm-service"
}

func platformSupported() bool {
	return true
}

func platformElevationMethod() string {
	return "pkexec"
}
