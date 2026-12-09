//go:build !windows && !darwin && !linux

package proxyservice

// DefaultIPCAddr returns a fallback Unix domain socket path.
func DefaultIPCAddr() string {
	return "/tmp/routehelm-service.sock"
}

// DefaultTokenPath returns a fallback token path.
func DefaultTokenPath() string {
	return "/tmp/routehelm-service.token"
}

// DefaultInstalledBinaryPath returns an empty string on unsupported platforms.
func DefaultInstalledBinaryPath() string {
	return ""
}

func platformSupported() bool {
	return false
}

func platformElevationMethod() string {
	return ""
}
