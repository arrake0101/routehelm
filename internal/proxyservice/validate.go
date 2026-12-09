package proxyservice

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxSingBoxBinarySize = 128 << 20
	maxRuntimeConfigSize = 8 << 20
)

// ValidateSingBoxBinary resolves and validates a local sing-box executable strictly against the allowlist.
func ValidateSingBoxBinary(ctx context.Context, rawPath string, verifyFn func(context.Context, string) error) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" || strings.ContainsRune(p, 0) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return "", fmt.Errorf("%w: must be a local non-UNC file path", ErrInvalidBinary)
	}
	absPath, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBinary, err)
	}
	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBinary, err)
	}
	if strings.HasPrefix(resolved, `\\`) || strings.HasPrefix(resolved, "//") {
		return "", fmt.Errorf("%w: resolved path cannot be a UNC path", ErrInvalidBinary)
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBinary, err)
	}
	if st.IsDir() || !st.Mode().IsRegular() {
		return "", fmt.Errorf("%w: must be a regular file", ErrInvalidBinary)
	}
	if st.Size() <= 0 || st.Size() > maxSingBoxBinarySize {
		return "", fmt.Errorf("%w: file size out of allowed bounds", ErrInvalidBinary)
	}
	base := strings.ToLower(filepath.Base(resolved))
	if base != "sing-box" && base != "sing-box.exe" {
		return "", fmt.Errorf("%w: basename must be sing-box or sing-box.exe", ErrInvalidBinary)
	}
	if verifyFn == nil {
		verifyFn = verifySingBoxVersionExec
	}
	if err := verifyFn(ctx, resolved); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidBinary, err)
	}
	return resolved, nil
}

func verifySingBoxVersionExec(ctx context.Context, binPath string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, binPath, "version")
	cmd.Dir = filepath.Dir(binPath)
	configureChildCmd(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("sing-box version check failed: %w", err)
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "sing-box version ") {
			return nil
		}
	}
	return fmt.Errorf("binary did not output 'sing-box version '")
}

// ValidateRuntimeConfig resolves and validates that rawPath is a regular runtime-config.json object <= 8 MiB.
func ValidateRuntimeConfig(rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" || strings.ContainsRune(p, 0) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return "", fmt.Errorf("%w: must be a local non-UNC file path", ErrInvalidConfig)
	}
	absPath, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if strings.HasPrefix(resolved, `\\`) || strings.HasPrefix(resolved, "//") {
		return "", fmt.Errorf("%w: resolved path cannot be a UNC path", ErrInvalidConfig)
	}
	if !strings.EqualFold(filepath.Base(resolved), "runtime-config.json") {
		return "", fmt.Errorf("%w: filename must be runtime-config.json", ErrInvalidConfig)
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if st.IsDir() || !st.Mode().IsRegular() {
		return "", fmt.Errorf("%w: must be a regular file", ErrInvalidConfig)
	}
	if st.Size() <= 0 || st.Size() > maxRuntimeConfigSize {
		return "", fmt.Errorf("%w: file size must be between 1 byte and 8 MiB", ErrInvalidConfig)
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxRuntimeConfigSize+1))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if int64(len(data)) > maxRuntimeConfigSize {
		return "", fmt.Errorf("%w: exceeds 8 MiB limit", ErrInvalidConfig)
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return "", fmt.Errorf("%w: must be a valid JSON object", ErrInvalidConfig)
	}
	return resolved, nil
}
