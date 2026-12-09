package proxyservice

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var (
	execPathMu sync.RWMutex
	execPathFn = os.Executable
)

// ServiceBinaryName returns the platform-specific executable name for the core service.
func ServiceBinaryName() string {
	if runtime.GOOS == "windows" {
		return "routehelm-service.exe"
	}
	return "routehelm-service"
}

// ResolveServiceBinary searches bundled, adjacent, workspace, and system paths for routehelm-service.
func ResolveServiceBinary(dataDir string) string {
	binName := ServiceBinaryName()
	var candidates []string

	execPathMu.RLock()
	fn := execPathFn
	execPathMu.RUnlock()
	if fn != nil {
		if exePath, err := fn(); err == nil && strings.TrimSpace(exePath) != "" {
			exeDir := filepath.Dir(exePath)
			candidates = append(candidates,
				filepath.Join(exeDir, "bin", binName),
				filepath.Join(exeDir, binName),
			)
		}
	}
	if cleanData := strings.TrimSpace(dataDir); cleanData != "" {
		candidates = append(candidates, filepath.Join(cleanData, "workspace", "bin", binName))
	}
	if runtime.GOOS != "windows" {
		candidates = append(candidates, filepath.Join("/usr/local/lib/routehelm/bin", binName))
	}
	if installed := DefaultInstalledBinaryPath(); installed != "" {
		candidates = append(candidates, installed)
	}

	for _, cand := range candidates {
		if isRegularLocalFile(cand) {
			return cand
		}
	}
	return ""
}

func isRegularLocalFile(p string) bool {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return false
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return false
	}
	st, err := os.Stat(trimmed)
	return err == nil && !st.IsDir() && st.Mode().IsRegular()
}
