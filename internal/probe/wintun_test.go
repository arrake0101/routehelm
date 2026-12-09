//go:build windows

package probe

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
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
