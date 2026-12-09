//go:build windows

package probe

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEnsureWintunDLLCopyBundledAndDownload(t *testing.T) {
	archDir, err := wintunArchDir(runtime.GOARCH)
	if err != nil {
		t.Fatalf("wintunArchDir: %v", err)
	}

	t.Run("copy_from_bundled_bin", func(t *testing.T) {
		fakeExeDir := t.TempDir()
		bundledDir := filepath.Join(fakeExeDir, "bin")
		if err := os.MkdirAll(bundledDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		bundledDLL := filepath.Join(bundledDir, "wintun.dll")
		if err := os.WriteFile(bundledDLL, []byte("BUNDLED-WINTUN-BYTES"), 0o644); err != nil {
			t.Fatalf("write bundled dll: %v", err)
		}
		setSingBoxExecutablePathFnForTest(func() (string, error) {
			return filepath.Join(fakeExeDir, "routehelm.exe"), nil
		})
		defer setSingBoxExecutablePathFnForTest(nil)

		targetDir := t.TempDir()
		if err := EnsureWintunDLL(context.Background(), targetDir, ""); err != nil {
			t.Fatalf("EnsureWintunDLL bundled: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(targetDir, "wintun.dll"))
		if err != nil || string(got) != "BUNDLED-WINTUN-BYTES" {
			t.Fatalf("unexpected copied dll: got=%q err=%v", string(got), err)
		}
	})

	t.Run("download_sha256_verified", func(t *testing.T) {
		fakeExeDir := t.TempDir()
		setSingBoxExecutablePathFnForTest(func() (string, error) {
			return filepath.Join(fakeExeDir, "routehelm.exe"), nil
		})
		defer setSingBoxExecutablePathFnForTest(nil)

		var zipBuf bytes.Buffer
		zw := zip.NewWriter(&zipBuf)
		w, err := zw.Create("wintun/bin/" + archDir + "/wintun.dll")
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		_, _ = w.Write([]byte("DOWNLOADED-WINTUN-DLL-0.14.1"))
		if err := zw.Close(); err != nil {
			t.Fatalf("zip close: %v", err)
		}
		zipBytes := zipBuf.Bytes()
		sum := sha256.Sum256(zipBytes)
		sumHex := hex.EncodeToString(sum[:])

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(zipBytes)
		}))
		defer srv.Close()

		allowLoopbackCFSMForTest.Store(true)
		defer allowLoopbackCFSMForTest.Store(false)
		setWintunDownloadOverrideForTest(srv.URL+"/wintun.zip", sumHex, srv.Client())
		defer setWintunDownloadOverrideForTest("", "", nil)

		targetDir := t.TempDir()
		if err := EnsureWintunDLL(context.Background(), targetDir, ""); err != nil {
			t.Fatalf("EnsureWintunDLL download: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(targetDir, "wintun.dll"))
		if err != nil || string(got) != "DOWNLOADED-WINTUN-DLL-0.14.1" {
			t.Fatalf("unexpected downloaded dll: got=%q err=%v", string(got), err)
		}

		setWintunDownloadOverrideForTest(srv.URL+"/wintun.zip", "0000000000000000000000000000000000000000000000000000000000000000", srv.Client())
		if err := EnsureWintunDLL(context.Background(), t.TempDir(), ""); err == nil {
			t.Fatalf("expected SHA-256 mismatch error")
		}
	})
}

func TestBuildWintunDownloadURLMirrors(t *testing.T) {
	cases := []struct {
		mirror string
		want   string
	}{
		{"", DefaultWintunURL},
		{"https://mirror.example/fetch?u={url}", "https://mirror.example/fetch?u=" + DefaultWintunURL},
		{"https://gh-proxy.example/", "https://gh-proxy.example/" + DefaultWintunURL},
		{"https://gh-proxy.example", "https://gh-proxy.example/" + DefaultWintunURL},
		{"https://mirror.example/SagerNet/sing-box/releases/download", DefaultWintunURL},
		{"https://bad mirror.example/", DefaultWintunURL},
	}
	for _, tc := range cases {
		if got := buildWintunDownloadURL(DefaultWintunURL, tc.mirror); got != tc.want {
			t.Fatalf("buildWintunDownloadURL(%q) = %q, want %q", tc.mirror, got, tc.want)
		}
	}
}

func TestEnsureWintunDLLPlainPrefixAndTemplateMirrors(t *testing.T) {
	archDir, err := wintunArchDir(runtime.GOARCH)
	if err != nil {
		t.Fatalf("wintunArchDir: %v", err)
	}
	fakeExeDir := t.TempDir()
	setSingBoxExecutablePathFnForTest(func() (string, error) {
		return filepath.Join(fakeExeDir, "routehelm.exe"), nil
	})
	t.Cleanup(func() { setSingBoxExecutablePathFnForTest(nil) })

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, err := zw.Create("wintun/bin/" + archDir + "/wintun.dll")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	_, _ = w.Write([]byte("MIRRORED-WINTUN-DLL-0.14.1"))
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	zipBytes := zipBuf.Bytes()
	sum := sha256.Sum256(zipBytes)
	sumHex := hex.EncodeToString(sum[:])

	var sawPrefix, sawTemplate atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.RequestURI, "/proxy?u="+DefaultWintunURL):
			sawTemplate.Store(true)
			_, _ = w.Write(zipBytes)
		case strings.Contains(r.RequestURI, "/"+DefaultWintunURL):
			sawPrefix.Store(true)
			_, _ = w.Write(zipBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	allowLoopbackCFSMForTest.Store(true)
	t.Cleanup(func() {
		allowLoopbackCFSMForTest.Store(false)
		setWintunDownloadOverrideForTest("", "", nil)
	})
	// Leave URL override empty so EnsureWintunDLL resolves DefaultWintunURL through mirrorURL.
	setWintunDownloadOverrideForTest("", sumHex, srv.Client())

	dirPrefix := t.TempDir()
	if err := EnsureWintunDLL(context.Background(), dirPrefix, srv.URL+"/"); err != nil {
		t.Fatalf("EnsureWintunDLL plain prefix mirror: %v", err)
	}
	if !sawPrefix.Load() {
		t.Fatalf("expected plain prefix mirror request for DefaultWintunURL")
	}
	if got, err := os.ReadFile(filepath.Join(dirPrefix, "wintun.dll")); err != nil || string(got) != "MIRRORED-WINTUN-DLL-0.14.1" {
		t.Fatalf("unexpected prefix-mirrored dll: got=%q err=%v", string(got), err)
	}

	dirTemplate := t.TempDir()
	if err := EnsureWintunDLL(context.Background(), dirTemplate, srv.URL+"/proxy?u={url}"); err != nil {
		t.Fatalf("EnsureWintunDLL template mirror: %v", err)
	}
	if !sawTemplate.Load() {
		t.Fatalf("expected {url} template mirror request for DefaultWintunURL")
	}
}

func TestDownloadManagedSingBoxBoundsOpportunisticWintunPrefetch(t *testing.T) {
	if defaultOpportunisticWintunTimeout != 8*time.Second {
		t.Fatalf("expected defaultOpportunisticWintunTimeout=8s, got %v", defaultOpportunisticWintunTimeout)
	}
	archDir, err := wintunArchDir(runtime.GOARCH)
	if err != nil {
		t.Fatalf("wintunArchDir: %v", err)
	}
	osName, archName, ext, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported platform %s/%s: %v", runtime.GOOS, runtime.GOARCH, err)
	}

	SetAllowLoopbackCFSMForTest(true)
	setSingBoxExecutablePathFnForTest(func() (string, error) {
		return filepath.Join(t.TempDir(), "routehelm.exe"), nil
	})
	setOpportunisticWintunTimeoutForTest(200 * time.Millisecond)
	t.Cleanup(func() {
		setOpportunisticWintunTimeoutForTest(0)
		SetManagedSingBoxDownloadOverrideForTest("", nil)
		setWintunDownloadOverrideForTest("", "", nil)
		setSingBoxExecutablePathFnForTest(nil)
		SetAllowLoopbackCFSMForTest(false)
	})
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	ver := DefaultSingBoxVersion
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, ext)
	checksumAsset := fmt.Sprintf("sing-box-%s-sha256sums.txt", ver)
	fakeBin := []byte("MIXED-MODE-SLIM-SINGBOX-BINARY")
	archiveBytes := makeFakeSingBoxArchive(t, ver, osName, archName, ext, fakeBin)
	archiveSum := sha256.Sum256(archiveBytes)
	checksumLine := fmt.Sprintf("%s  %s\n", hex.EncodeToString(archiveSum[:]), assetName)

	sbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, checksumAsset):
			_, _ = w.Write([]byte(checksumLine))
		case strings.HasSuffix(r.URL.Path, assetName):
			_, _ = w.Write(archiveBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sbSrv.Close()

	// Simulate a firewalled wintun.net endpoint that stalls until client context cancels.
	var stalledHits atomic.Int32
	stalledWintunSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stalledHits.Add(1)
		select {
		case <-r.Context().Done():
			return
		case <-time.After(15 * time.Second):
			w.WriteHeader(http.StatusGatewayTimeout)
		}
	}))
	defer stalledWintunSrv.Close()

	SetManagedSingBoxDownloadOverrideForTest(sbSrv.URL, sbSrv.Client())
	setWintunDownloadOverrideForTest(stalledWintunSrv.URL+"/wintun.zip", DefaultWintunSHA256, stalledWintunSrv.Client())

	dataDir := t.TempDir()
	start := time.Now()
	info, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir: dataDir,
		Version: ver,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DownloadManagedSingBoxWithOptions must succeed even when opportunistic wintun.net stalls: %v", err)
	}
	if !info.Installed || info.Source != "managed" {
		t.Fatalf("unexpected installed info: %+v", info)
	}
	if stalledHits.Load() != 1 {
		t.Fatalf("expected opportunistic wintun prefetch attempted once, got %d", stalledHits.Load())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("opportunistic wintun prefetch stalled too long (%v); expected bounded timeout", elapsed)
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(info.Path), "wintun.dll")); !os.IsNotExist(statErr) {
		t.Fatalf("expected no wintun.dll after stalled prefetch, got statErr=%v", statErr)
	}

	// Direct TUN-mode EnsureWintunDLL call MUST NOT be cut off at the 200ms opportunistic cap.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	zwf, err := zw.Create("wintun/bin/" + archDir + "/wintun.dll")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	_, _ = zwf.Write([]byte("DIRECT-TUN-WINTUN-DLL"))
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	slowZip := zipBuf.Bytes()
	slowSum := sha256.Sum256(slowZip)
	slowWintunSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(350 * time.Millisecond):
			_, _ = w.Write(slowZip)
		}
	}))
	defer slowWintunSrv.Close()

	setWintunDownloadOverrideForTest(slowWintunSrv.URL+"/wintun.zip", hex.EncodeToString(slowSum[:]), slowWintunSrv.Client())
	tunTargetDir := t.TempDir()
	if err := EnsureWintunDLL(context.Background(), tunTargetDir, ""); err != nil {
		t.Fatalf("direct TUN EnsureWintunDLL should keep full timeout (> opportunistic 200ms cap), got: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(tunTargetDir, "wintun.dll")); err != nil || string(got) != "DIRECT-TUN-WINTUN-DLL" {
		t.Fatalf("unexpected direct TUN wintun.dll: got=%q err=%v", string(got), err)
	}
}
