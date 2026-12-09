package probe

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func buildFakeSingBoxBinary(t *testing.T, versionOutput string) string {
	t.Helper()
	srcDir := t.TempDir()
	mainSrc := fmt.Sprintf(`package main
import (
	"fmt"
	"os"
)
func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(%q)
		return
	}
	fmt.Println("ok")
}
`, versionOutput)
	srcPath := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcPath, []byte(mainSrc), 0o600); err != nil {
		t.Fatalf("write fake sing-box main.go: %v", err)
	}
	outName := singBoxBinaryName()
	outPath := filepath.Join(srcDir, outName)
	cmd := exec.Command("go", "build", "-o", outPath, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build fake sing-box failed: %v\n%s", err, string(out))
	}
	return outPath
}

func makeFakeSingBoxArchive(t *testing.T, ver, osName, archName, ext string, payload []byte) []byte {
	t.Helper()
	binName := singBoxBinaryName()
	var buf bytes.Buffer
	if ext == "zip" {
		zw := zip.NewWriter(&buf)
		fw, err := zw.Create(fmt.Sprintf("sing-box-%s-%s-%s/%s", ver, osName, archName, binName))
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		if _, err := fw.Write(payload); err != nil {
			t.Fatalf("zip write: %v", err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("zip close: %v", err)
		}
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name:     fmt.Sprintf("sing-box-%s-%s-%s/%s", ver, osName, archName, binName),
		Typeflag: tar.TypeReg,
		Mode:     0o755,
		Size:     int64(len(payload)),
	}); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("tar write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestResolveSingBoxBinaryPriority(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	exeDir := filepath.Join(tmp, "exe")
	pathDir := filepath.Join(tmp, "pathbin")

	envBin := filepath.Join(tmp, "env-"+singBoxBinaryName())
	customBin := filepath.Join(tmp, "custom-"+singBoxBinaryName())
	managedBin := ManagedSingBoxPath(dataDir)
	bundledBin := filepath.Join(exeDir, "bin", singBoxBinaryName())
	pathBin := filepath.Join(pathDir, singBoxBinaryName())

	writeStub := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte("stub-bin-"+filepath.Base(p)), 0o755); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	setSingBoxExecutablePathFnForTest(func() (string, error) {
		return filepath.Join(exeDir, "routehelm"), nil
	})
	t.Cleanup(func() { setSingBoxExecutablePathFnForTest(nil) })

	// 5) Missing when nothing exists
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())
	if p, src := ResolveSingBoxBinary(dataDir, ""); p != "" || src != "missing" {
		t.Fatalf("expected missing, got (%q, %q)", p, src)
	}

	// 4) PATH fallback
	writeStub(pathBin)
	t.Setenv("PATH", pathDir)
	if p, src := ResolveSingBoxBinary(dataDir, ""); src != "path" || p == "" {
		t.Fatalf("expected path, got (%q, %q)", p, src)
	}

	// 3b) Bundled beats PATH
	writeStub(bundledBin)
	if p, src := ResolveSingBoxBinary(dataDir, ""); src != "bundled" || p != bundledBin {
		t.Fatalf("expected bundled (%q), got (%q, %q)", bundledBin, p, src)
	}

	// 3a) Managed beats Bundled and PATH
	writeStub(managedBin)
	if p, src := ResolveSingBoxBinary(dataDir, ""); src != "managed" || p != managedBin {
		t.Fatalf("expected managed (%q), got (%q, %q)", managedBin, p, src)
	}

	// UNC custom path must be ignored (falls back to managed)
	if p, src := ResolveSingBoxBinary(dataDir, `\\evil-host\share\sing-box.exe`); src != "managed" || p != managedBin {
		t.Fatalf("expected UNC custom path ignored -> managed, got (%q, %q)", p, src)
	}

	// 2) Custom beats Managed, Bundled, PATH
	writeStub(customBin)
	if p, src := ResolveSingBoxBinary(dataDir, customBin); src != "custom" || p != customBin {
		t.Fatalf("expected custom (%q), got (%q, %q)", customBin, p, src)
	}

	// 1) Env beats Custom, Managed, Bundled, PATH
	writeStub(envBin)
	t.Setenv("ROUTEHELM_SINGBOX_BIN", envBin)
	if p, src := ResolveSingBoxBinary(dataDir, customBin); src != "env" || p != envBin {
		t.Fatalf("expected env (%q), got (%q, %q)", envBin, p, src)
	}
}

func TestManagedSingBoxStatusWithCustomIncludesSHA256(t *testing.T) {
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())
	setSingBoxExecutablePathFnForTest(func() (string, error) {
		return filepath.Join(t.TempDir(), "routehelm"), nil
	})
	t.Cleanup(func() { setSingBoxExecutablePathFnForTest(nil) })

	dataDir := t.TempDir()
	customBin := filepath.Join(t.TempDir(), singBoxBinaryName())
	payload := []byte("deterministic-custom-singbox-payload")
	if err := os.WriteFile(customBin, payload, 0o755); err != nil {
		t.Fatalf("write customBin: %v", err)
	}
	wantSum := sha256.Sum256(payload)
	wantHex := hex.EncodeToString(wantSum[:])

	st := ManagedSingBoxStatusWithCustom(dataDir, customBin)
	if !st.Installed || st.Source != "custom" || st.Path != customBin {
		t.Fatalf("unexpected custom status: %+v", st)
	}
	if st.SHA256 != wantHex {
		t.Fatalf("expected SHA256 %s, got %s", wantHex, st.SHA256)
	}
	if st.ExpectedPath != ManagedSingBoxPath(dataDir) {
		t.Fatalf("unexpected ExpectedPath: %q", st.ExpectedPath)
	}
}

func TestDownloadManagedSingBoxWithOptionsMirrorProgressAndSHA256(t *testing.T) {
	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() {
		SetAllowLoopbackCFSMForTest(false)
		SetManagedSingBoxDownloadOverrideForTest("", nil)
	})
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	osName, archName, ext, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported platform %s/%s: %v", runtime.GOOS, runtime.GOARCH, err)
	}
	ver := "1.14.3"
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, ext)
	fakeBinary := bytes.Repeat([]byte("SINGBOX-WAVE31-PAYLOAD-"), 4096) // ~94 KiB for multi-chunk progress
	archiveBytes := makeFakeSingBoxArchive(t, ver, osName, archName, ext, fakeBinary)
	archiveSum := sha256.Sum256(archiveBytes)
	validArchiveSHA := hex.EncodeToString(archiveSum[:])
	binSum := sha256.Sum256(fakeBinary)
	wantBinSHA := hex.EncodeToString(binSum[:])

	var mu sync.Mutex
	serveSHA := validArchiveSHA
	var requestedPaths []string
	blockDownload := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestedPaths = append(requestedPaths, r.URL.Path)
		sha := serveSHA
		shouldBlock := blockDownload
		mu.Unlock()

		switch {
		case strings.HasSuffix(r.URL.Path, "sha256sums.txt"):
			fmt.Fprintf(w, "%s  %s\n", sha, assetName)
		case strings.HasSuffix(r.URL.Path, assetName):
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archiveBytes)))
			w.WriteHeader(http.StatusOK)
			if shouldBlock {
				// Write first small chunk then stall until client cancels context
				firstChunk := len(archiveBytes) / 2
				if firstChunk > 64 {
					firstChunk = 64
				}
				if firstChunk < 1 {
					firstChunk = 1
				}
				_, _ = w.Write(archiveBytes[:firstChunk])
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				<-r.Context().Done()
				return
			}
			_, _ = w.Write(archiveBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Mirror URL prefix rewrites GitHub download URL, streams progress, verifies SHA-256, installs atomically
	dataDir := t.TempDir()
	var progressUpdates [][2]int64
	info, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir:   dataDir,
		Version:   ver,
		MirrorURL: srv.URL + "/",
		ProgressFn: func(downloaded, total int64) {
			progressUpdates = append(progressUpdates, [2]int64{downloaded, total})
		},
	})
	if err != nil {
		t.Fatalf("DownloadManagedSingBoxWithOptions mirror: %v", err)
	}
	if !info.Installed || info.Source != "managed" || info.Version != ver || info.SHA256 != wantBinSHA {
		t.Fatalf("unexpected ManagedSingBoxInfo: %+v (want sha=%s)", info, wantBinSHA)
	}
	if len(progressUpdates) == 0 {
		t.Fatalf("expected streaming progress callbacks, got none")
	}
	lastProg := progressUpdates[len(progressUpdates)-1]
	if lastProg[0] != int64(len(archiveBytes)) || lastProg[1] != int64(len(archiveBytes)) {
		t.Fatalf("expected final progress (%d, %d), got (%d, %d)", len(archiveBytes), len(archiveBytes), lastProg[0], lastProg[1])
	}

	mu.Lock()
	sawMirroredGithubPath := false
	for _, p := range requestedPaths {
		if strings.Contains(p, "/https://github.com/SagerNet/sing-box/releases/download/v"+ver+"/"+assetName) {
			sawMirroredGithubPath = true
		}
	}
	mu.Unlock()
	if !sawMirroredGithubPath {
		t.Fatalf("expected mirrored GitHub release path in %v", requestedPaths)
	}

	// Verify no leftover .tmp files in <DataDir>/workspace/bin/
	entries, err := os.ReadDir(filepath.Dir(ManagedSingBoxPath(dataDir)))
	if err != nil {
		t.Fatalf("readdir managed bin: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("unexpected leftover temp file %q", e.Name())
		}
	}

	// 2. SHA-256 mismatch rejects download and leaves zero installed/temp files
	mu.Lock()
	serveSHA = strings.Repeat("f", 64)
	mu.Unlock()
	badDir := t.TempDir()
	if _, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir:   badDir,
		Version:   ver,
		MirrorURL: srv.URL,
	}); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	if _, err := os.Stat(ManagedSingBoxPath(badDir)); !os.IsNotExist(err) {
		t.Fatalf("tampered download must not install target binary")
	}

	// 3. Context cancellation mid-download aborts cleanly without leaving installed binary
	mu.Lock()
	serveSHA = validArchiveSHA
	blockDownload = true
	mu.Unlock()
	cancelDir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	_, cancelErr := DownloadManagedSingBoxWithOptions(ctx, DownloadManagedSingBoxOptions{
		DataDir:   cancelDir,
		Version:   ver,
		MirrorURL: srv.URL,
		ProgressFn: func(downloaded, _ int64) {
			if downloaded > 0 {
				cancel()
			}
		},
	})
	if cancelErr == nil || !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("expected context.Canceled error, got %v", cancelErr)
	}
	if _, err := os.Stat(ManagedSingBoxPath(cancelDir)); !os.IsNotExist(err) {
		t.Fatalf("canceled download must not install target binary")
	}

	// 4. SSRF guard blocks loopback mirror URL when allowLoopbackCFSMForTest is false
	SetAllowLoopbackCFSMForTest(false)
	if _, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir:   t.TempDir(),
		Version:   ver,
		MirrorURL: srv.URL,
	}); err == nil {
		t.Fatalf("expected SSRF guard to block loopback mirror URL when test override is disabled")
	}
}

func TestImportLocalSingBoxBinaryValidationAndInstall(t *testing.T) {
	dataDir := t.TempDir()

	// 1. Valid compiled mock sing-box binary succeeds
	goodBin := buildFakeSingBoxBinary(t, "sing-box version 1.14.3\n\nEnvironment: go1.24")
	rawGood, err := os.ReadFile(goodBin)
	if err != nil {
		t.Fatalf("read goodBin: %v", err)
	}
	wantSum := sha256.Sum256(rawGood)
	wantHex := hex.EncodeToString(wantSum[:])

	info, err := ImportLocalSingBoxBinary(context.Background(), dataDir, goodBin)
	if err != nil {
		t.Fatalf("ImportLocalSingBoxBinary valid: %v", err)
	}
	if !info.Installed || info.Source != "managed" || info.Version != "1.14.3" || info.SHA256 != wantHex {
		t.Fatalf("unexpected imported info: %+v (want sha=%s)", info, wantHex)
	}
	if info.Path != ManagedSingBoxPath(dataDir) {
		t.Fatalf("expected installed path %q, got %q", ManagedSingBoxPath(dataDir), info.Path)
	}

	// 2. Non-sing-box binary (wrong version output) is rejected and temp file deleted
	wrongBin := buildFakeSingBoxBinary(t, "not-a-proxy-tool 0.0.1")
	badDir := t.TempDir()
	if _, err := ImportLocalSingBoxBinary(context.Background(), badDir, wrongBin); err == nil {
		t.Fatalf("expected non-sing-box executable to be rejected")
	}
	if _, err := os.Stat(ManagedSingBoxPath(badDir)); !os.IsNotExist(err) {
		t.Fatalf("rejected import must not create target binary")
	}
	if entries, rerr := os.ReadDir(filepath.Dir(ManagedSingBoxPath(badDir))); rerr == nil && len(entries) != 0 {
		t.Fatalf("expected temp files cleaned up after failed import, found %d entries", len(entries))
	}

	// 3. Rejects UNC path, empty file, and directory
	if _, err := ImportLocalSingBoxBinary(context.Background(), badDir, `\\server\share\sing-box.exe`); err == nil {
		t.Fatalf("expected UNC path rejection")
	}
	emptyFile := filepath.Join(t.TempDir(), "empty.exe")
	_ = os.WriteFile(emptyFile, nil, 0o600)
	if _, err := ImportLocalSingBoxBinary(context.Background(), badDir, emptyFile); err == nil {
		t.Fatalf("expected empty file rejection")
	}
	if _, err := ImportLocalSingBoxBinary(context.Background(), badDir, t.TempDir()); err == nil {
		t.Fatalf("expected directory rejection")
	}
}

func TestClearSingBoxCachePreservesRuntimeGuardFiles(t *testing.T) {
	cacheDir := t.TempDir()
	// Idempotent on missing singbox dir
	if err := ClearSingBoxCache(cacheDir); err != nil {
		t.Fatalf("ClearSingBoxCache missing dir: %v", err)
	}

	sbDir := filepath.Join(cacheDir, "singbox")
	subDir := filepath.Join(sbDir, "rulesets")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	cacheDB := filepath.Join(sbDir, "cache.db")
	cacheWAL := filepath.Join(sbDir, "cache.db-wal")
	srs1 := filepath.Join(sbDir, "geosite-cn.srs")
	srs2 := filepath.Join(subDir, "geoip-cn.srs")
	guardBackup := filepath.Join(sbDir, "sysproxy-backup.json")
	pidMarker := filepath.Join(sbDir, "sidecar.pid")

	for _, f := range []string{cacheDB, cacheWAL, srs1, srs2, guardBackup, pidMarker} {
		if err := os.WriteFile(f, []byte("data"), 0o600); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
	}

	if err := ClearSingBoxCache(cacheDir); err != nil {
		t.Fatalf("ClearSingBoxCache: %v", err)
	}

	for _, deleted := range []string{cacheDB, cacheWAL, srs1, srs2} {
		if _, err := os.Stat(deleted); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted", deleted)
		}
	}
	for _, kept := range []string{guardBackup, pidMarker} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected runtime guard file %s to be preserved: %v", kept, err)
		}
	}
}

func TestSpeedtestCustomSingBoxPathAndFallback(t *testing.T) {
	// Build helper binary before clearing PATH so `go build` can find the Go toolchain.
	customBin := buildFakeSingBoxBinary(t, "sing-box version 1.14.3")

	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())
	setSingBoxExecutablePathFnForTest(func() (string, error) {
		return filepath.Join(t.TempDir(), "routehelm"), nil
	})
	t.Cleanup(func() {
		setSingBoxExecutablePathFnForTest(nil)
		SetSpeedtestRunnerForTest(nil)
	})

	// 1. RunManagedSingBoxSpeedtest uses CustomSingBoxPath when provided (reports source="custom")
	rep, err := RunManagedSingBoxSpeedtest(context.Background(), nil, ManagedSpeedtestRequest{
		HostID:            "h-custom",
		DataDir:           t.TempDir(),
		CustomSingBoxPath: customBin,
		TimeoutSec:        4,
		Protocols: []SpeedtestProtocolTarget{
			{
				Protocol: "anytls",
				Host:     "127.0.0.1",
				Port:     1,
				Password: "pw",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected custom binary lookup to succeed (not ErrManagedSingBoxMissing), got %v", err)
	}
	if rep.SingBoxSource != "custom" || rep.SingBoxPath != customBin || rep.RunnerMode != "sing-box-isolated" {
		t.Fatalf("expected custom sing-box source, got source=%q path=%q mode=%q", rep.SingBoxSource, rep.SingBoxPath, rep.RunnerMode)
	}

	// 2. RunProtocolQuickSpeedtest falls back to tcp-direct-fallback when all tiers miss
	fbRep, err := RunProtocolQuickSpeedtest(context.Background(), SpeedtestV1Request{
		HostID:     "h-fallback",
		DataDir:    t.TempDir(),
		TimeoutSec: 3,
		Protocols: []SpeedtestProtocolTarget{
			{
				Protocol: "vless",
				Host:     "127.0.0.1",
				Port:     1,
			},
		},
	})
	if err != nil {
		t.Fatalf("RunProtocolQuickSpeedtest fallback returned err: %v", err)
	}
	if fbRep.RunnerMode != "tcp-direct-fallback" || !fbRep.Degraded {
		t.Fatalf("expected tcp-direct-fallback + degraded=true when sing-box missing, got mode=%q degraded=%v", fbRep.RunnerMode, fbRep.Degraded)
	}
}

func TestDownloadManagedSingBoxFallbackToGitHubReleaseAPIDigestOn404(t *testing.T) {
	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() {
		SetAllowLoopbackCFSMForTest(false)
		SetManagedSingBoxDownloadOverrideForTest("", nil)
		setSingBoxReleaseAPIBaseForTest("")
	})
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	osName, archName, ext, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported platform %s/%s: %v", runtime.GOOS, runtime.GOARCH, err)
	}
	ver := "1.14.3"
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, ext)
	fakeBinary := []byte("REAL-GITHUB-API-DIGEST-FALLBACK-BINARY")
	archiveBytes := makeFakeSingBoxArchive(t, ver, osName, archName, ext, fakeBinary)
	archiveSum := sha256.Sum256(archiveBytes)
	validArchiveSHA := hex.EncodeToString(archiveSum[:])
	binSum := sha256.Sum256(fakeBinary)
	wantBinSHA := hex.EncodeToString(binSum[:])

	var mu sync.Mutex
	apiDigest := "sha256:" + validArchiveSHA
	apiHits := 0
	var gotUserAgent string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		curDigest := apiDigest
		mu.Unlock()

		switch {
		case strings.HasSuffix(r.URL.Path, "sha256sums.txt"):
			// Official SagerNet/sing-box v1.14.3 has no sha256sums.txt asset -> HTTP 404
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/api/releases/tags/v"+ver:
			mu.Lock()
			apiHits++
			gotUserAgent = r.Header.Get("User-Agent")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"tag_name":"v%s","assets":[{"name":"other.zip","digest":"sha256:%s"},{"name":%q,"digest":%q}]}`,
				ver, strings.Repeat("a", 64), assetName, curDigest)
		case strings.HasSuffix(r.URL.Path, assetName):
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(archiveBytes)))
			_, _ = w.Write(archiveBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	SetManagedSingBoxDownloadOverrideForTest(srv.URL+"/releases/download", srv.Client())
	setSingBoxReleaseAPIBaseForTest(srv.URL + "/api/releases/tags")

	// 1. Valid GitHub Releases API digest succeeds on sha256sums.txt 404
	dataDir := t.TempDir()
	info, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir: dataDir,
		Version: ver,
	})
	if err != nil {
		t.Fatalf("DownloadManagedSingBoxWithOptions API digest fallback: %v", err)
	}
	if !info.Installed || info.Source != "managed" || info.Version != ver || info.SHA256 != wantBinSHA {
		t.Fatalf("unexpected ManagedSingBoxInfo: %+v (want sha=%s)", info, wantBinSHA)
	}
	mu.Lock()
	hits := apiHits
	ua := gotUserAgent
	mu.Unlock()
	if hits != 1 || ua == "" {
		t.Fatalf("expected 1 GitHub API hit with User-Agent, got hits=%d ua=%q", hits, ua)
	}

	// 2. Missing/invalid digest in GitHub API MUST fail closed (never skip verification!)
	mu.Lock()
	apiDigest = ""
	mu.Unlock()
	failDir1 := t.TempDir()
	if _, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir: failDir1,
		Version: ver,
	}); err == nil {
		t.Fatalf("expected fail-closed error when GitHub API digest is empty")
	}
	if _, err := os.Stat(ManagedSingBoxPath(failDir1)); !os.IsNotExist(err) {
		t.Fatalf("fail-closed download must not install target binary")
	}

	// 3. Mismatched SHA-256 in GitHub API MUST reject with SHA-256 mismatch
	mu.Lock()
	apiDigest = "sha256:" + strings.Repeat("0", 64)
	mu.Unlock()
	failDir2 := t.TempDir()
	if _, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir: failDir2,
		Version: ver,
	}); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	if _, err := os.Stat(ManagedSingBoxPath(failDir2)); !os.IsNotExist(err) {
		t.Fatalf("tampered download must not install target binary")
	}
}

func TestManagedSingBoxStatusMetadataCacheAndInvalidation(t *testing.T) {
	bin1 := buildFakeSingBoxBinary(t, "sing-box version 1.14.3")
	bin2 := buildFakeSingBoxBinary(t, "sing-box version 1.14.4-extra-payload")

	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())
	setSingBoxExecutablePathFnForTest(func() (string, error) {
		return filepath.Join(t.TempDir(), "routehelm"), nil
	})
	t.Cleanup(func() { setSingBoxExecutablePathFnForTest(nil) })

	dataDir := t.TempDir()
	targetBin := ManagedSingBoxPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(targetBin), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	raw1, err := os.ReadFile(bin1)
	if err != nil {
		t.Fatalf("read bin1: %v", err)
	}
	if err := os.WriteFile(targetBin, raw1, 0o755); err != nil {
		t.Fatalf("write targetBin: %v", err)
	}
	wantSum1 := sha256.Sum256(raw1)
	wantHex1 := hex.EncodeToString(wantSum1[:])

	beforeMisses := singBoxMetaCacheMisses.Load()
	st1 := ManagedSingBoxStatusWithCustom(dataDir, "")
	afterFirst := singBoxMetaCacheMisses.Load()
	if afterFirst-beforeMisses != 1 {
		t.Fatalf("expected 1 cache miss on first status call, got %d", afterFirst-beforeMisses)
	}
	if !st1.Installed || st1.Version != "1.14.3" || st1.SHA256 != wantHex1 {
		t.Fatalf("unexpected st1: %+v", st1)
	}

	// Repeated calls (including concurrent readers) must hit cache with ZERO extra misses
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := ManagedSingBoxStatusWithCustom(dataDir, "")
			if !st.Installed || st.Version != "1.14.3" || st.SHA256 != wantHex1 {
				t.Errorf("unexpected cached status: %+v", st)
			}
		}()
	}
	wg.Wait()
	if got := singBoxMetaCacheMisses.Load(); got != afterFirst {
		t.Fatalf("expected 0 cache misses on repeated calls, got +%d", got-afterFirst)
	}

	// Changing mtime invalidates cache automatically
	newTime := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(targetBin, newTime, newTime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	_ = ManagedSingBoxStatusWithCustom(dataDir, "")
	afterMtime := singBoxMetaCacheMisses.Load()
	if afterMtime-afterFirst != 1 {
		t.Fatalf("expected cache invalidation on mtime change, misses delta=%d", afterMtime-afterFirst)
	}

	// Replacing binary with different content/size refreshes version & SHA256
	raw2, err := os.ReadFile(bin2)
	if err != nil {
		t.Fatalf("read bin2: %v", err)
	}
	if err := os.WriteFile(targetBin, raw2, 0o755); err != nil {
		t.Fatalf("overwrite targetBin: %v", err)
	}
	t2 := newTime.Add(5 * time.Second)
	_ = os.Chtimes(targetBin, t2, t2)
	wantSum2 := sha256.Sum256(raw2)
	wantHex2 := hex.EncodeToString(wantSum2[:])

	st2 := ManagedSingBoxStatusWithCustom(dataDir, "")
	if st2.Version != "1.14.4-extra-payload" || st2.SHA256 != wantHex2 {
		t.Fatalf("expected refreshed metadata (1.14.4-extra-payload / %s), got %+v", wantHex2, st2)
	}
	if singBoxMetaCacheMisses.Load()-afterMtime != 1 {
		t.Fatalf("expected 1 miss after binary replacement")
	}
}

func TestDownloadManagedSingBoxMirrorAPIFallbackAndPinnedDigest(t *testing.T) {
	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() {
		SetAllowLoopbackCFSMForTest(false)
		SetManagedSingBoxDownloadOverrideForTest("", nil)
		setSingBoxReleaseAPIBaseForTest("")
		setPinnedSingBoxDigestOverrideForTest(nil)
	})
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	// 0. Verify all 6 official pinned v1.14.3 digests are present and valid 64-char SHA-256 hex
	expectedOfficialAssets := []string{
		"sing-box-1.14.3-windows-amd64.zip",
		"sing-box-1.14.3-windows-arm64.zip",
		"sing-box-1.14.3-linux-amd64.tar.gz",
		"sing-box-1.14.3-linux-arm64.tar.gz",
		"sing-box-1.14.3-darwin-amd64.tar.gz",
		"sing-box-1.14.3-darwin-arm64.tar.gz",
	}
	for _, asset := range expectedOfficialAssets {
		sum, ok := lookupPinnedSingBoxSHA256(DefaultSingBoxVersion, asset)
		if !ok || !isValidSHA256Hex(sum) {
			t.Fatalf("missing or invalid official pinned digest for %s: ok=%v sum=%q", asset, ok, sum)
		}
	}

	osName, archName, ext, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported platform %s/%s: %v", runtime.GOOS, runtime.GOARCH, err)
	}
	ver := DefaultSingBoxVersion
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, ext)
	fakeBinary := []byte("MIRROR-API-AND-PINNED-FALLBACK-BINARY")
	archiveBytes := makeFakeSingBoxArchive(t, ver, osName, archName, ext, fakeBinary)
	archiveSum := sha256.Sum256(archiveBytes)
	validArchiveSHA := hex.EncodeToString(archiveSum[:])

	var mu sync.Mutex
	var requestedURIs []string
	apiStatus := http.StatusOK
	serveArchive := archiveBytes

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestedURIs = append(requestedURIs, r.RequestURI)
		st := apiStatus
		arch := serveArchive
		mu.Unlock()

		switch {
		case strings.Contains(r.RequestURI, "sha256sums.txt"):
			w.WriteHeader(http.StatusNotFound)
		case strings.Contains(r.RequestURI, "api.github.com/repos/SagerNet/sing-box/releases/tags/"):
			if st != http.StatusOK {
				w.WriteHeader(st)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"assets":[{"name":%q,"digest":"sha256:%s"}]}`, assetName, validArchiveSHA)
		case strings.Contains(r.RequestURI, assetName):
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(arch)))
			_, _ = w.Write(arch)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. MirrorURL full prefix rewrites GitHub API URL too
	info, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir:   t.TempDir(),
		Version:   ver,
		MirrorURL: srv.URL + "/",
	})
	if err != nil {
		t.Fatalf("DownloadManagedSingBoxWithOptions mirrored API: %v", err)
	}
	if !info.Installed || info.Version != ver {
		t.Fatalf("unexpected info: %+v", info)
	}
	mu.Lock()
	sawMirroredAPI := false
	for _, u := range requestedURIs {
		if strings.Contains(u, "/https://api.github.com/repos/SagerNet/sing-box/releases/tags/v"+ver) {
			sawMirroredAPI = true
		}
	}
	requestedURIs = nil
	mu.Unlock()
	if !sawMirroredAPI {
		t.Fatalf("expected MirrorURL to rewrite GitHub Releases API URL")
	}

	// 2. MirrorURL {url} template rewrites GitHub API URL too
	if _, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir:   t.TempDir(),
		Version:   ver,
		MirrorURL: srv.URL + "/proxy?u={url}",
	}); err != nil {
		t.Fatalf("DownloadManagedSingBoxWithOptions {url} mirrored API: %v", err)
	}
	mu.Lock()
	sawTemplateAPI := false
	for _, u := range requestedURIs {
		if strings.Contains(u, "/proxy?u=https://api.github.com/repos/SagerNet/sing-box/releases/tags/v"+ver) {
			sawTemplateAPI = true
		}
	}
	mu.Unlock()
	if !sawTemplateAPI {
		t.Fatalf("expected {url} MirrorURL to rewrite GitHub Releases API URL")
	}

	// 3. When BOTH sha256sums.txt (404) and api.github.com (403 rate-limited) fail,
	//    verified pinned digest fallback succeeds for matching official archive...
	mu.Lock()
	apiStatus = http.StatusForbidden
	mu.Unlock()
	setPinnedSingBoxDigestOverrideForTest(map[string]map[string]string{
		ver: {assetName: validArchiveSHA},
	})
	if _, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir:   t.TempDir(),
		Version:   ver,
		MirrorURL: srv.URL + "/",
	}); err != nil {
		t.Fatalf("expected pinned fallback digest to succeed when API returns 403, got %v", err)
	}

	// 4. ...but STILL fails closed on SHA-256 mismatch against pinned digest...
	mu.Lock()
	serveArchive = append(append([]byte(nil), archiveBytes...), byte('X'))
	mu.Unlock()
	if _, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir:   t.TempDir(),
		Version:   ver,
		MirrorURL: srv.URL + "/",
	}); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch against pinned digest, got %v", err)
	}

	// 5. ...and STILL fails closed for unknown version (no pinned digest)!
	mu.Lock()
	serveArchive = archiveBytes
	mu.Unlock()
	if _, err := DownloadManagedSingBoxWithOptions(context.Background(), DownloadManagedSingBoxOptions{
		DataDir:   t.TempDir(),
		Version:   "9.99.9",
		MirrorURL: srv.URL + "/",
	}); err == nil {
		t.Fatalf("expected fail-closed error for unknown version without pinned digest")
	}
}

func TestReplaceBinaryAtomicallyRenameAsideAndRollback(t *testing.T) {
	// 1. Rename-aside path succeeds when initial rename(tmp, dst) fails while dst exists
	dir1 := t.TempDir()
	dst1 := filepath.Join(dir1, "sing-box.exe")
	tmp1 := filepath.Join(dir1, "sing-box-new.tmp")
	if err := os.WriteFile(dst1, []byte("old-binary"), 0o755); err != nil {
		t.Fatalf("write dst1: %v", err)
	}
	if err := os.WriteFile(tmp1, []byte("new-binary"), 0o755); err != nil {
		t.Fatalf("write tmp1: %v", err)
	}
	firstRenameBlocked := false
	err := replaceBinaryAtomicallyWithOps(tmp1, dst1, true, func(oldpath, newpath string) error {
		if !firstRenameBlocked && oldpath == tmp1 && newpath == dst1 {
			firstRenameBlocked = true
			return errors.New("simulated windows sharing violation")
		}
		return os.Rename(oldpath, newpath)
	}, os.Remove)
	if err != nil {
		t.Fatalf("expected rename-aside to succeed, got %v", err)
	}
	got1, err := os.ReadFile(dst1)
	if err != nil || string(got1) != "new-binary" {
		t.Fatalf("expected dst1 to contain new-binary, got %q (err=%v)", string(got1), err)
	}
	if _, err := os.Stat(dst1 + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected .old file cleaned up after rename-aside")
	}

	// 2. Rollback path restores .old -> dst if second rename(tmp, dst) fails
	dir2 := t.TempDir()
	dst2 := filepath.Join(dir2, "sing-box.exe")
	tmp2 := filepath.Join(dir2, "sing-box-new.tmp")
	if err := os.WriteFile(dst2, []byte("original-good-binary"), 0o755); err != nil {
		t.Fatalf("write dst2: %v", err)
	}
	if err := os.WriteFile(tmp2, []byte("replacement-binary"), 0o755); err != nil {
		t.Fatalf("write tmp2: %v", err)
	}
	err = replaceBinaryAtomicallyWithOps(tmp2, dst2, true, func(oldpath, newpath string) error {
		if oldpath == tmp2 && newpath == dst2 {
			return errors.New("simulated persistent lock on tmp->dst")
		}
		return os.Rename(oldpath, newpath)
	}, os.Remove)
	if err == nil {
		t.Fatalf("expected error when second rename fails")
	}
	got2, err := os.ReadFile(dst2)
	if err != nil || string(got2) != "original-good-binary" {
		t.Fatalf("expected rollback to restore original-good-binary, got %q (err=%v)", string(got2), err)
	}
}

func TestLockedBufferConcurrentWriteReadRace(t *testing.T) {
	var lb lockedBuffer
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_, _ = fmt.Fprintf(&lb, "stderr line %d-%d\n", id, j)
			}
		}(i)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = lb.String()
			}
		}()
	}
	wg.Wait()
	if lb.String() == "" {
		t.Fatalf("expected non-empty captured output")
	}
}

func TestIsCompatibleSingBoxVersion(t *testing.T) {
	cases := []struct {
		ver  string
		want bool
	}{
		{"1.14.3", true},
		{"v1.14.3", true},
		{"1.12.0", true},
		{"1.12.0-rc.1", true},
		{"1.13.5+build1", true},
		{"2.0.0", true},
		{"1.11.15", false},
		{"1.10.7", false},
		{"0.9.0", false},
		{"", false},
		{"not-a-version", false},
	}
	for _, tc := range cases {
		if got := IsCompatibleSingBoxVersion(tc.ver); got != tc.want {
			t.Fatalf("IsCompatibleSingBoxVersion(%q) = %v, want %v", tc.ver, got, tc.want)
		}
	}
}

func TestEnsureManagedSingBoxSlimInstallDownloadVerifyCacheAndReuse(t *testing.T) {
	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() {
		SetAllowLoopbackCFSMForTest(false)
		SetManagedSingBoxDownloadOverrideForTest("", nil)
		setSingBoxReleaseAPIBaseForTest("")
		setPinnedSingBoxDigestOverrideForTest(nil)
		setSingBoxExecutablePathFnForTest(nil)
	})

	// Simulate fresh Slim install: no env, no bundled bin/sing-box, no PATH sing-box, empty DataDir.
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())
	slimExeDir := t.TempDir()
	setSingBoxExecutablePathFnForTest(func() (string, error) {
		return filepath.Join(slimExeDir, "routehelm"), nil
	})

	osName, archName, ext, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported platform %s/%s: %v", runtime.GOOS, runtime.GOARCH, err)
	}
	ver := DefaultSingBoxVersion
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, ext)
	fakeBinary := []byte("SLIM-ON-DEMAND-VERIFIED-SINGBOX-BINARY-1.14.3")
	archiveBytes := makeFakeSingBoxArchive(t, ver, osName, archName, ext, fakeBinary)
	archiveSum := sha256.Sum256(archiveBytes)
	validArchiveSHA := hex.EncodeToString(archiveSum[:])
	binSum := sha256.Sum256(fakeBinary)
	wantBinSHA := hex.EncodeToString(binSum[:])

	// Mirror 1 always returns 502 to prove mirror fallback works seamlessly.
	var mirror1Hits int
	var mu sync.Mutex
	badMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		mirror1Hits++
		mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer badMirror.Close()

	// Mirror 2 returns 404 for sha256sums.txt and 403 for API so strict pinned official SHA-256 is verified.
	var mirror2ArchiveHits int
	serveTampered := false
	goodMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tampered := serveTampered
		mu.Unlock()
		switch {
		case strings.Contains(r.RequestURI, "sha256sums.txt"):
			w.WriteHeader(http.StatusNotFound)
		case strings.Contains(r.RequestURI, "api.github.com/repos/SagerNet/sing-box/releases/tags/"):
			w.WriteHeader(http.StatusForbidden)
		case strings.Contains(r.RequestURI, assetName):
			mu.Lock()
			mirror2ArchiveHits++
			mu.Unlock()
			payload := archiveBytes
			if tampered {
				payload = append(append([]byte(nil), archiveBytes...), byte('!'))
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer goodMirror.Close()

	setPinnedSingBoxDigestOverrideForTest(map[string]map[string]string{
		ver: {assetName: validArchiveSHA},
	})

	dataDir := t.TempDir()
	if st := ManagedSingBoxStatus(dataDir); st.Installed || st.Source != "missing" {
		t.Fatalf("expected Slim fresh install status=missing, got %+v", st)
	}

	// 1. Tampered archive MUST fail closed on pinned SHA-256 mismatch and leave zero binary on disk.
	mu.Lock()
	serveTampered = true
	mu.Unlock()
	if _, err := EnsureManagedSingBox(context.Background(), EnsureManagedSingBoxOptions{
		DataDir:            dataDir,
		MirrorURL:          badMirror.URL + "/",
		FallbackMirrorURLs: []string{goodMirror.URL + "/"},
	}); err == nil || !errors.Is(err, errSingBoxSHA256Mismatch) {
		t.Fatalf("expected errSingBoxSHA256Mismatch on tampered slim download, got %v", err)
	}
	if _, err := os.Stat(ManagedSingBoxPath(dataDir)); !os.IsNotExist(err) {
		t.Fatalf("tampered download must not leave binary on disk")
	}

	// 2. Valid archive via mirror fallback downloads, verifies pinned SHA-256, installs, and caches.
	mu.Lock()
	serveTampered = false
	mirror1Hits = 0
	mirror2ArchiveHits = 0
	mu.Unlock()
	info, err := EnsureManagedSingBox(context.Background(), EnsureManagedSingBoxOptions{
		DataDir:            dataDir,
		MirrorURL:          badMirror.URL + "/",
		FallbackMirrorURLs: []string{goodMirror.URL + "/"},
	})
	if err != nil {
		t.Fatalf("EnsureManagedSingBox slim download: %v", err)
	}
	if !info.Installed || info.Source != "managed" || info.Version != ver || info.SHA256 != wantBinSHA {
		t.Fatalf("unexpected installed info: %+v (want sha=%s)", info, wantBinSHA)
	}
	if info.Path != ManagedSingBoxPath(dataDir) {
		t.Fatalf("expected installed path %q, got %q", ManagedSingBoxPath(dataDir), info.Path)
	}
	mu.Lock()
	m1, m2 := mirror1Hits, mirror2ArchiveHits
	mu.Unlock()
	if m1 == 0 || m2 != 1 {
		t.Fatalf("expected mirror1 fallback -> mirror2 archive hit=1, got m1=%d m2=%d", m1, m2)
	}

	// 3. Subsequent resolution and EnsureManagedSingBox reuse cached managed binary with ZERO HTTP requests.
	resolvedPath, resolvedSrc := ResolveSingBoxBinary(dataDir, "")
	if resolvedSrc != "managed" || resolvedPath != ManagedSingBoxPath(dataDir) {
		t.Fatalf("expected ResolveSingBoxBinary=managed (%q), got (%q, %q)", ManagedSingBoxPath(dataDir), resolvedPath, resolvedSrc)
	}
	info2, err := EnsureManagedSingBox(context.Background(), EnsureManagedSingBoxOptions{
		DataDir:            dataDir,
		MirrorURL:          badMirror.URL + "/",
		FallbackMirrorURLs: []string{goodMirror.URL + "/"},
	})
	if err != nil {
		t.Fatalf("second EnsureManagedSingBox cached reuse: %v", err)
	}
	if !info2.Installed || info2.Source != "managed" || info2.SHA256 != wantBinSHA {
		t.Fatalf("unexpected cached info2: %+v", info2)
	}
	mu.Lock()
	m2After := mirror2ArchiveHits
	mu.Unlock()
	if m2After != 1 {
		t.Fatalf("expected 0 extra downloads on cached reuse, got archive hits=%d", m2After)
	}
}

func TestEnsureManagedSingBoxPathVersionCompatibility(t *testing.T) {
	// Build helper binaries before overriding PATH so `go build` can find the Go toolchain.
	oldBin := buildFakeSingBoxBinary(t, "sing-box version 1.10.7")
	compatBin := buildFakeSingBoxBinary(t, "sing-box version 1.14.3")

	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() {
		SetAllowLoopbackCFSMForTest(false)
		SetManagedSingBoxDownloadOverrideForTest("", nil)
		setSingBoxReleaseAPIBaseForTest("")
		setPinnedSingBoxDigestOverrideForTest(nil)
		setSingBoxExecutablePathFnForTest(nil)
	})
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	setSingBoxExecutablePathFnForTest(func() (string, error) {
		return filepath.Join(t.TempDir(), "routehelm"), nil
	})

	osName, archName, ext, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported platform %s/%s: %v", runtime.GOOS, runtime.GOARCH, err)
	}
	ver := DefaultSingBoxVersion
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, ext)
	downloadedPayload := []byte("OFFICIAL-DOWNLOADED-1.14.3-REPLACEMENT")
	archiveBytes := makeFakeSingBoxArchive(t, ver, osName, archName, ext, downloadedPayload)
	archiveSum := sha256.Sum256(archiveBytes)
	validArchiveSHA := hex.EncodeToString(archiveSum[:])

	var dlHits int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.RequestURI, "sha256sums.txt"):
			w.WriteHeader(http.StatusNotFound)
		case strings.Contains(r.RequestURI, "api.github.com/"):
			w.WriteHeader(http.StatusForbidden)
		case strings.Contains(r.RequestURI, assetName):
			mu.Lock()
			dlHits++
			mu.Unlock()
			_, _ = w.Write(archiveBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	setPinnedSingBoxDigestOverrideForTest(map[string]map[string]string{
		ver: {assetName: validArchiveSHA},
	})

	// 1. Incompatible PATH sing-box (1.10.7 < 1.12.0) MUST be reported missing by status and ResolveSingBoxBinary, and replaced by managed download.
	t.Setenv("PATH", filepath.Dir(oldBin))
	dataDir1 := t.TempDir()
	if p, src := ResolveSingBoxBinary(dataDir1, ""); p != "" || src != "missing" {
		t.Fatalf("expected ResolveSingBoxBinary to reject incompatible PATH 1.10.7 as missing, got (%q, %q)", p, src)
	}
	if st := ManagedSingBoxStatus(dataDir1); st.Installed || st.Source != "missing" {
		t.Fatalf("expected incompatible PATH 1.10.7 to report missing, got %+v", st)
	}
	ensured1, err := EnsureManagedSingBox(context.Background(), EnsureManagedSingBoxOptions{
		DataDir:   dataDir1,
		MirrorURL: srv.URL + "/",
	})
	if err != nil {
		t.Fatalf("EnsureManagedSingBox with incompatible PATH: %v", err)
	}
	if !ensured1.Installed || ensured1.Source != "managed" || ensured1.Path != ManagedSingBoxPath(dataDir1) {
		t.Fatalf("expected managed download overriding incompatible PATH, got %+v", ensured1)
	}
	mu.Lock()
	hits1 := dlHits
	mu.Unlock()
	if hits1 != 1 {
		t.Fatalf("expected 1 download when PATH version was incompatible, got %d", hits1)
	}

	// 2. Compatible PATH sing-box (1.14.3 >= 1.12.0) MUST be reused with ZERO downloads.
	t.Setenv("PATH", filepath.Dir(compatBin))
	dataDir2 := t.TempDir()
	if p, src := ResolveSingBoxBinary(dataDir2, ""); src != "path" || p == "" {
		t.Fatalf("expected ResolveSingBoxBinary to accept compatible PATH 1.14.3, got (%q, %q)", p, src)
	}
	st2 := ManagedSingBoxStatus(dataDir2)
	if !st2.Installed || st2.Source != "path" || st2.Version != "1.14.3" {
		t.Fatalf("expected compatible PATH 1.14.3 to resolve as source=path, got %+v", st2)
	}
	ensured2, err := EnsureManagedSingBox(context.Background(), EnsureManagedSingBoxOptions{
		DataDir:   dataDir2,
		MirrorURL: srv.URL + "/",
	})
	if err != nil {
		t.Fatalf("EnsureManagedSingBox with compatible PATH: %v", err)
	}
	if !ensured2.Installed || ensured2.Source != "path" || ensured2.Version != "1.14.3" {
		t.Fatalf("expected PATH reuse for compatible 1.14.3, got %+v", ensured2)
	}
	mu.Lock()
	hits2 := dlHits
	mu.Unlock()
	if hits2 != 1 {
		t.Fatalf("expected 0 extra downloads when PATH has compatible 1.14.3, got total hits=%d", hits2)
	}
}



