//go:build windows

package probe

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"routehelm/internal/netsec"
)

const (
	// DefaultWintunURL is the official Wintun 0.14.1 release archive URL.
	DefaultWintunURL = "https://www.wintun.net/builds/wintun-0.14.1.zip"
	// DefaultWintunSHA256 is the verified SHA-256 digest of wintun-0.14.1.zip.
	DefaultWintunSHA256 = "07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51"

	maxWintunArchiveBytes = 10 << 20
	maxWintunDLLBytes     = 4 << 20
)

var (
	wintunTestMu      sync.RWMutex
	wintunURLOverride string
	wintunSHAOverride string
	wintunHTTPClient  *http.Client
)

func setWintunDownloadOverrideForTest(urlStr, sha256Hex string, hc *http.Client) {
	wintunTestMu.Lock()
	wintunURLOverride = strings.TrimSpace(urlStr)
	wintunSHAOverride = strings.ToLower(strings.TrimSpace(sha256Hex))
	wintunHTTPClient = hc
	wintunTestMu.Unlock()
}

func hasWintunOverrideForTest() bool {
	wintunTestMu.RLock()
	ok := wintunURLOverride != ""
	wintunTestMu.RUnlock()
	return ok
}

// EnsureWintunDLL guarantees an architecture-matching wintun.dll exists inside targetDir on Windows.
func EnsureWintunDLL(ctx context.Context, targetDir, mirrorURL string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanDir := strings.TrimSpace(targetDir)
	if cleanDir == "" {
		return errors.New("targetDir is required for wintun.dll")
	}
	dstPath := filepath.Join(cleanDir, "wintun.dll")
	if st, err := os.Stat(dstPath); err == nil && !st.IsDir() && st.Mode().IsRegular() && st.Size() > 0 {
		return nil
	}

	if err := os.MkdirAll(cleanDir, 0o700); err != nil {
		return fmt.Errorf("create wintun target dir: %w", err)
	}

	managedSingBoxReleaseMu.RLock()
	exeFn := managedSingBoxExecPathFn
	managedSingBoxReleaseMu.RUnlock()
	if exeFn != nil {
		if exePath, err := exeFn(); err == nil && strings.TrimSpace(exePath) != "" {
			exeDir := filepath.Dir(exePath)
			for _, cand := range []string{
				filepath.Join(exeDir, "bin", "wintun.dll"),
				filepath.Join(exeDir, "wintun.dll"),
			} {
				if st, serr := os.Stat(cand); serr == nil && !st.IsDir() && st.Mode().IsRegular() && st.Size() > 0 {
					if cerr := copyFileAtomic(cand, dstPath, 0o644); cerr == nil {
						return nil
					}
				}
			}
		}
	}

	archDir, err := wintunArchDir(runtime.GOARCH)
	if err != nil {
		return err
	}

	wintunTestMu.RLock()
	dlURL := wintunURLOverride
	expectedSHA := wintunSHAOverride
	hc := wintunHTTPClient
	wintunTestMu.RUnlock()

	if dlURL == "" {
		dlURL = buildWintunDownloadURL(DefaultWintunURL, mirrorURL)
	}
	if expectedSHA == "" {
		expectedSHA = DefaultWintunSHA256
	}

	allowLoop := allowLoopbackCFSMForTest.Load()
	if _, err := netsec.ValidatePublicURL(dlURL, allowLoop); err != nil {
		return fmt.Errorf("validate wintun download URL: %w", err)
	}
	if hc == nil {
		hc = netsec.NewSafeHTTPClient(60*time.Second, allowLoop, nil, nil)
		defer hc.CloseIdleConnections()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RouteHelm")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("download wintun archive: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download wintun archive returned HTTP %d", resp.StatusCode)
	}

	tmpZip, err := os.CreateTemp("", "rh-wintun-*.zip")
	if err != nil {
		return err
	}
	tmpZipPath := tmpZip.Name()
	defer func() {
		_ = tmpZip.Close()
		_ = os.Remove(tmpZipPath)
	}()

	hasher := sha256.New()
	written, err := copyWithContext(ctx, io.MultiWriter(tmpZip, hasher), io.LimitReader(resp.Body, maxWintunArchiveBytes+1))
	if err != nil {
		return fmt.Errorf("read wintun archive: %w", err)
	}
	if written == 0 {
		return errors.New("downloaded wintun archive is empty")
	}
	if written > maxWintunArchiveBytes {
		return fmt.Errorf("wintun archive exceeds %d MiB limit", maxWintunArchiveBytes>>20)
	}
	if err := tmpZip.Close(); err != nil {
		return err
	}

	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSHA, expectedSHA) {
		return fmt.Errorf("wintun SHA-256 mismatch: got %s, expected %s", gotSHA, expectedSHA)
	}

	return extractWintunDLLAtomic(ctx, tmpZipPath, archDir, dstPath)
}

func buildWintunDownloadURL(canonicalURL, mirrorURL string) string {
	m := strings.TrimSpace(mirrorURL)
	if m == "" || strings.ContainsAny(m, " \t\r\n\x00") {
		return canonicalURL
	}
	trimmed := strings.TrimRight(m, "/")
	switch {
	case strings.Contains(trimmed, "{url}"):
		return strings.ReplaceAll(trimmed, "{url}", canonicalURL)
	case strings.HasSuffix(strings.ToLower(trimmed), "/releases/download"):
		// GitHub-release-assets-only mirror cannot proxy wintun.net; keep canonical URL.
		return canonicalURL
	default:
		// Plain URL mirror prefix (e.g. https://mirror.example/https://www.wintun.net/...)
		return trimmed + "/" + canonicalURL
	}
}

func wintunArchDir(goarch string) (string, error) {
	switch goarch {
	case "amd64":
		return "amd64", nil
	case "arm64":
		return "arm64", nil
	case "386":
		return "x86", nil
	default:
		return "", fmt.Errorf("unsupported Windows architecture %q for wintun.dll", goarch)
	}
}

func extractWintunDLLAtomic(ctx context.Context, zipPath, archDir, dstPath string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open wintun zip: %w", err)
	}
	defer zr.Close()

	wantSuffix := strings.ToLower(path.Join("bin", archDir, "wintun.dll"))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		norm := strings.ToLower(strings.ReplaceAll(f.Name, "\\", "/"))
		if !strings.HasSuffix(norm, wantSuffix) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		tmpDLL, err := os.CreateTemp(filepath.Dir(dstPath), "wintun-*.dll.tmp")
		if err != nil {
			_ = rc.Close()
			return err
		}
		tmpDLLPath := tmpDLL.Name()
		n, cerr := copyWithContext(ctx, tmpDLL, io.LimitReader(rc, maxWintunDLLBytes+1))
		_ = rc.Close()
		syncErr := tmpDLL.Sync()
		closeErr := tmpDLL.Close()
		if cerr != nil || syncErr != nil || closeErr != nil || n <= 0 || n > maxWintunDLLBytes {
			_ = os.Remove(tmpDLLPath)
			if cerr != nil {
				return cerr
			}
			if syncErr != nil {
				return syncErr
			}
			if closeErr != nil {
				return closeErr
			}
			return errors.New("invalid wintun.dll size in archive")
		}
		_ = os.Chmod(tmpDLLPath, 0o644)
		if err := replaceBinaryAtomically(tmpDLLPath, dstPath); err != nil {
			_ = os.Remove(tmpDLLPath)
			return fmt.Errorf("install wintun.dll: %w", err)
		}
		return nil
	}
	return fmt.Errorf("wintun/bin/%s/wintun.dll not found in archive", archDir)
}

func copyFileAtomic(srcPath, dstPath string, perm os.FileMode) error {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), filepath.Base(dstPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := replaceBinaryAtomically(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
