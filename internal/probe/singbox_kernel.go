package probe

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"routehelm/internal/netsec"
)

const (
	defaultManagedSingBoxReleaseURL    = "https://github.com/SagerNet/sing-box/releases/download"
	defaultManagedSingBoxReleaseAPIURL = "https://api.github.com/repos/SagerNet/sing-box/releases/tags"
	maxManagedSingBoxArchiveBytes      = 80 << 20  // 80 MiB safety cap
	maxManagedSingBoxBinaryBytes       = 128 << 20 // 128 MiB safety cap
	maxGitHubReleaseAPIBytes           = 4 << 20   // 4 MiB safety cap for GitHub release JSON
	defaultOpportunisticWintunTimeout  = 8 * time.Second
	MinCompatibleSingBoxMajor          = 1
	MinCompatibleSingBoxMinor          = 12
)

var (
	// ErrManagedSingBoxMissing is returned by RunManagedSingBoxSpeedtest when no
	// executable sing-box binary is available via env, custom path, managed dir, bundled dir, or PATH.
	// Callers MUST surface an explicit actionable prompt (install or specify path) instead of faking 0 Mbps!
	ErrManagedSingBoxMissing = errors.New("managed sing-box binary not installed")

	errChecksumManifestNotFound    = errors.New("checksum manifest not found (HTTP 404)")
	errChecksumManifestUnreachable = errors.New("checksum manifest unreachable")
	errGitHubReleaseAPIUnreachable = errors.New("github release API unreachable")
	errSingBoxSHA256Mismatch       = errors.New("sing-box SHA-256 mismatch")
)

// pinnedOfficialSingBoxSHA256 holds verified SHA-256 archive digests from the official
// SagerNet/sing-box DefaultSingBoxVersion (1.14.3) GitHub release. Used ONLY when both
// sha256sums.txt (HTTP 404) and api.github.com (network/mirror/HTTP error) are unreachable.
var pinnedOfficialSingBoxSHA256 = map[string]map[string]string{
	"1.14.3": {
		"sing-box-1.14.3-darwin-amd64.tar.gz": "6d002b74d03b478547349cc10af89e007868596e5aa931816d45da9f544715a9",
		"sing-box-1.14.3-darwin-arm64.tar.gz": "0360ce634a04c26a6b4fd957517987bb4f6c8950f63435ce3c5af2fcae5860c5",
		"sing-box-1.14.3-linux-amd64.tar.gz":  "e2bdf179c15a3652955dc44867e33ca0965c9c9b91b34267dcc5a5d639a5feee",
		"sing-box-1.14.3-linux-arm64.tar.gz":  "29dae24d76bea3bc62d07dd3e60cfc12003de7debbd6b768df9be9c68360174e",
		"sing-box-1.14.3-windows-amd64.zip":   "d8b86ef58936dba9230ec6a57ffa4243933f3c14ef4809828b6c553440ed1518",
		"sing-box-1.14.3-windows-arm64.zip":   "195b35424c6e3f5913954c7f08c5d8ba2d2199f6d18eb27a3972a5a29cdaa78c",
	},
}

type singBoxMetaCacheKey struct {
	cleanPath       string
	fileSize        int64
	modTimeUnixNano int64
}

type singBoxMetaCacheEntry struct {
	version    string
	versionSet bool
	sha256     string
	sha256Set  bool
}

var (
	managedSingBoxReleaseMu      sync.RWMutex
	managedSingBoxReleaseBase    string
	managedSingBoxReleaseAPIBase string
	managedSingBoxHTTPClient     *http.Client
	managedSingBoxExecPathFn     = os.Executable
	pinnedSingBoxDigestOverride  map[string]map[string]string
	opportunisticWintunTimeout   = defaultOpportunisticWintunTimeout

	singBoxMetaCacheMu     sync.RWMutex
	singBoxMetaCache       = make(map[singBoxMetaCacheKey]singBoxMetaCacheEntry)
	singBoxMetaCacheMisses atomic.Int64
)

// SetManagedSingBoxDownloadOverrideForTest configures a test release base URL and optional HTTP client.
func SetManagedSingBoxDownloadOverrideForTest(baseURL string, hc *http.Client) {
	managedSingBoxReleaseMu.Lock()
	managedSingBoxReleaseBase = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	managedSingBoxHTTPClient = hc
	managedSingBoxReleaseMu.Unlock()
}

func setSingBoxReleaseAPIBaseForTest(apiBaseURL string) {
	managedSingBoxReleaseMu.Lock()
	managedSingBoxReleaseAPIBase = strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	managedSingBoxReleaseMu.Unlock()
}

func setSingBoxExecutablePathFnForTest(fn func() (string, error)) {
	managedSingBoxReleaseMu.Lock()
	if fn == nil {
		managedSingBoxExecPathFn = os.Executable
	} else {
		managedSingBoxExecPathFn = fn
	}
	managedSingBoxReleaseMu.Unlock()
}

func setPinnedSingBoxDigestOverrideForTest(table map[string]map[string]string) {
	managedSingBoxReleaseMu.Lock()
	pinnedSingBoxDigestOverride = table
	managedSingBoxReleaseMu.Unlock()
}

func setOpportunisticWintunTimeoutForTest(d time.Duration) {
	managedSingBoxReleaseMu.Lock()
	if d <= 0 {
		opportunisticWintunTimeout = defaultOpportunisticWintunTimeout
	} else {
		opportunisticWintunTimeout = d
	}
	managedSingBoxReleaseMu.Unlock()
}

func lookupPinnedSingBoxSHA256(ver, assetName string) (string, bool) {
	managedSingBoxReleaseMu.RLock()
	override := pinnedSingBoxDigestOverride
	managedSingBoxReleaseMu.RUnlock()
	if override != nil {
		if assets, ok := override[ver]; ok {
			if sum, ok := assets[assetName]; ok && isValidSHA256Hex(sum) {
				return strings.ToLower(sum), true
			}
		}
		return "", false
	}
	if ver != DefaultSingBoxVersion {
		return "", false
	}
	assets, ok := pinnedOfficialSingBoxSHA256[ver]
	if !ok {
		return "", false
	}
	sum, ok := assets[assetName]
	if !ok || !isValidSHA256Hex(sum) {
		return "", false
	}
	return strings.ToLower(sum), true
}

func cachedSingBoxBinaryMetadata(binPath string) (version, sha256Hex string) {
	return cachedSingBoxBinaryMetadataOpts(binPath, true, true)
}

func cachedSingBoxBinaryMetadataOpts(binPath string, needVersion, needSHA bool) (version, sha256Hex string) {
	cleanPath := filepath.Clean(strings.TrimSpace(binPath))
	if cleanPath == "" || cleanPath == "." {
		return "", ""
	}
	st, err := os.Stat(cleanPath)
	if err != nil || st.IsDir() {
		return "", ""
	}
	key := singBoxMetaCacheKey{
		cleanPath:       cleanPath,
		fileSize:        st.Size(),
		modTimeUnixNano: st.ModTime().UnixNano(),
	}
	singBoxMetaCacheMu.RLock()
	entry, ok := singBoxMetaCache[key]
	singBoxMetaCacheMu.RUnlock()

	if !needVersion && !needSHA {
		if ok {
			return entry.version, entry.sha256
		}
		return "", ""
	}
	haveVer := ok && entry.versionSet
	haveSHA := ok && entry.sha256Set
	if (!needVersion || haveVer) && (!needSHA || haveSHA) {
		return entry.version, entry.sha256
	}

	singBoxMetaCacheMisses.Add(1)
	ver := entry.version
	verSet := haveVer
	if needVersion && !verSet {
		ver = detectSingBoxBinaryVersion(cleanPath)
		verSet = true
	}
	sum := entry.sha256
	shaSet := haveSHA
	if needSHA && !shaSet {
		sum = computeFileSHA256(cleanPath)
		shaSet = true
	}

	singBoxMetaCacheMu.Lock()
	existing, existsSame := singBoxMetaCache[key]
	for k := range singBoxMetaCache {
		if k.cleanPath == cleanPath && k != key {
			delete(singBoxMetaCache, k)
		}
	}
	if len(singBoxMetaCache) >= 64 {
		clear(singBoxMetaCache)
		existsSame = false
	}
	merged := singBoxMetaCacheEntry{
		version:    ver,
		versionSet: verSet,
		sha256:     sum,
		sha256Set:  shaSet,
	}
	if existsSame {
		if !merged.versionSet && existing.versionSet {
			merged.version = existing.version
			merged.versionSet = true
		}
		if !merged.sha256Set && existing.sha256Set {
			merged.sha256 = existing.sha256
			merged.sha256Set = true
		}
	}
	singBoxMetaCache[key] = merged
	singBoxMetaCacheMu.Unlock()
	return merged.version, merged.sha256
}

func storeSingBoxBinaryMetadataCache(binPath, ver, sum string) {
	cleanPath := filepath.Clean(strings.TrimSpace(binPath))
	if cleanPath == "" || cleanPath == "." {
		return
	}
	singBoxMetaCacheMu.Lock()
	defer singBoxMetaCacheMu.Unlock()
	for k := range singBoxMetaCache {
		if k.cleanPath == cleanPath {
			delete(singBoxMetaCache, k)
		}
	}
	st, err := os.Stat(cleanPath)
	if err != nil || st.IsDir() {
		return
	}
	if len(singBoxMetaCache) >= 64 {
		clear(singBoxMetaCache)
	}
	singBoxMetaCache[singBoxMetaCacheKey{
		cleanPath:       cleanPath,
		fileSize:        st.Size(),
		modTimeUnixNano: st.ModTime().UnixNano(),
	}] = singBoxMetaCacheEntry{
		version:    ver,
		versionSet: ver != "",
		sha256:     sum,
		sha256Set:  sum != "",
	}
}

// ManagedSingBoxInfo describes the managed local sing-box binary state.
type ManagedSingBoxInfo struct {
	Installed    bool   `json:"installed"`
	Path         string `json:"path,omitempty"`
	ExpectedPath string `json:"expectedPath"`
	Source       string `json:"source,omitempty"` // "env" | "custom" | "managed" | "bundled" | "path" | "missing"
	Version      string `json:"version,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
}

// DownloadManagedSingBoxOptions configures managed sing-box download, mirror proxy, and progress reporting.
type DownloadManagedSingBoxOptions struct {
	DataDir            string
	Version            string
	MirrorURL          string
	FallbackMirrorURLs []string
	ProgressFn         func(downloaded, total int64)
}

// EnsureManagedSingBoxOptions configures Slim-install on-demand sing-box detection and download.
type EnsureManagedSingBoxOptions struct {
	DataDir            string
	CustomPath         string
	Version            string
	MirrorURL          string
	FallbackMirrorURLs []string
	ProgressFn         func(downloaded, total int64)
}

func parseSingBoxMajorMinor(raw string) (major, minor int, ok bool) {
	s := strings.TrimSpace(raw)
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	if idx := strings.IndexAny(s, " -+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return 0, 0, false
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return 0, 0, false
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return 0, 0, false
	}
	return maj, min, true
}

// IsCompatibleSingBoxVersion reports whether ver is a sing-box >= 1.12.0 release
// compatible with RouteHelm's strict sing-box 1.12+ / 1.14+ schema.
func IsCompatibleSingBoxVersion(version string) bool {
	major, minor, ok := parseSingBoxMajorMinor(version)
	if !ok {
		return false
	}
	return major > MinCompatibleSingBoxMajor || (major == MinCompatibleSingBoxMajor && minor >= MinCompatibleSingBoxMinor)
}

func singBoxBinaryName() string {
	if runtime.GOOS == "windows" {
		return "sing-box.exe"
	}
	return "sing-box"
}

// ManagedSingBoxPath returns the canonical managed sing-box path under <DataDir>/workspace/bin.
func ManagedSingBoxPath(dataDir string) string {
	binName := singBoxBinaryName()
	clean := strings.TrimSpace(dataDir)
	if clean == "" {
		return binName
	}
	return filepath.Join(clean, "workspace", "bin", binName)
}

func isSafeExistingLocalBinary(p string) bool {
	if p == "" || strings.ContainsRune(p, 0) {
		return false
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func resolveSingBoxBinaryRaw(dataDir, customPath string) (binPath, source string) {
	if envPath := strings.TrimSpace(os.Getenv("ROUTEHELM_SINGBOX_BIN")); envPath != "" {
		if isSafeExistingLocalBinary(envPath) {
			return envPath, "env"
		}
	}
	if cp := strings.TrimSpace(customPath); cp != "" {
		if isSafeExistingLocalBinary(cp) {
			return cp, "custom"
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		managed := ManagedSingBoxPath(dataDir)
		if isSafeExistingLocalBinary(managed) {
			return managed, "managed"
		}
	}
	managedSingBoxReleaseMu.RLock()
	exeFn := managedSingBoxExecPathFn
	managedSingBoxReleaseMu.RUnlock()
	if exeFn != nil {
		if exePath, err := exeFn(); err == nil && strings.TrimSpace(exePath) != "" {
			exeDir := filepath.Dir(exePath)
			for _, bundled := range []string{
				filepath.Join(exeDir, "bin", singBoxBinaryName()),
				filepath.Join(exeDir, "..", "lib", "routehelm", "bin", singBoxBinaryName()),
			} {
				if isSafeExistingLocalBinary(bundled) {
					return bundled, "bundled"
				}
			}
		}
	}
	if runtime.GOOS == "linux" {
		if sysBundled := "/usr/local/lib/routehelm/bin/sing-box"; isSafeExistingLocalBinary(sysBundled) {
			return sysBundled, "bundled"
		}
	}
	if p, err := exec.LookPath("sing-box"); err == nil && strings.TrimSpace(p) != "" {
		return p, "path"
	}
	return "", "missing"
}

// ResolveSingBoxBinary resolves the active sing-box executable with strict priority:
//  1. ROUTEHELM_SINGBOX_BIN environment variable (source="env")
//  2. customPath user setting (source="custom")
//  3. <DataDir>/workspace/bin/sing-box(.exe) (source="managed")
//     and <exeDir>/bin/sing-box(.exe) (source="bundled")
//  4. exec.LookPath("sing-box") (source="path", rejected if reported version < 1.12.0)
//  5. missing ("", "missing")
func ResolveSingBoxBinary(dataDir, customPath string) (binPath, source string) {
	binPath, source = resolveSingBoxBinaryRaw(dataDir, customPath)
	if source == "path" && binPath != "" {
		ver, _ := cachedSingBoxBinaryMetadataOpts(binPath, true, false)
		if ver != "" && !IsCompatibleSingBoxVersion(ver) {
			return "", "missing"
		}
	}
	return binPath, source
}

// ManagedSingBoxStatusWithCustom resolves sing-box status honoring an optional user-configured custom binary path.
func ManagedSingBoxStatusWithCustom(dataDir, customPath string) ManagedSingBoxInfo {
	return managedSingBoxStatusOpts(dataDir, customPath, true, true)
}

// ManagedSingBoxFastStatusWithCustom resolves the sing-box binary path via os.Stat only,
// populating Version/SHA256 solely from an existing metadata cache hit without spawning
// a subprocess or hashing the binary.
func ManagedSingBoxFastStatusWithCustom(dataDir, customPath string) ManagedSingBoxInfo {
	return managedSingBoxStatusOpts(dataDir, customPath, false, false)
}

// ManagedSingBoxVersionStatusWithCustom resolves sing-box path and version without
// computing the full binary SHA-256 (for callers that do not use the digest).
func ManagedSingBoxVersionStatusWithCustom(dataDir, customPath string) ManagedSingBoxInfo {
	return managedSingBoxStatusOpts(dataDir, customPath, true, false)
}

func managedSingBoxStatusOpts(dataDir, customPath string, needVersion, needSHA bool) ManagedSingBoxInfo {
	expected := ManagedSingBoxPath(dataDir)
	binPath, src := resolveSingBoxBinaryRaw(dataDir, customPath)
	if binPath == "" {
		return ManagedSingBoxInfo{
			Installed:    false,
			ExpectedPath: expected,
			Source:       "missing",
		}
	}
	ver, sum := cachedSingBoxBinaryMetadataOpts(binPath, needVersion, needSHA)
	if src == "path" && ver != "" && !IsCompatibleSingBoxVersion(ver) {
		return ManagedSingBoxInfo{
			Installed:    false,
			ExpectedPath: expected,
			Source:       "missing",
		}
	}
	return ManagedSingBoxInfo{
		Installed:    true,
		Path:         binPath,
		ExpectedPath: expected,
		Source:       src,
		Version:      ver,
		SHA256:       sum,
	}
}

// ManagedSingBoxStatus checks ROUTEHELM_SINGBOX_BIN, <DataDir>/workspace/bin/sing-box(.exe), bundled bin, and PATH.
func ManagedSingBoxStatus(dataDir string) ManagedSingBoxInfo {
	return ManagedSingBoxStatusWithCustom(dataDir, "")
}

func findLocalSingBoxBinary(dataDir string) string {
	p, _ := ResolveSingBoxBinary(dataDir, "")
	return p
}

func findLocalSingBoxBinaryWithSource(dataDir string) (string, string) {
	return ResolveSingBoxBinary(dataDir, "")
}

func applyHideWindow(cmd *exec.Cmd) {
	if cmd == nil || runtime.GOOS != "windows" {
		return
	}
	attr := &syscall.SysProcAttr{}
	v := reflect.ValueOf(attr).Elem()
	if f := v.FieldByName("HideWindow"); f.IsValid() && f.CanSet() && f.Kind() == reflect.Bool {
		f.SetBool(true)
	}
	if f := v.FieldByName("CreationFlags"); f.IsValid() && f.CanSet() && f.Kind() == reflect.Uint32 {
		f.SetUint(0x08000000) // CREATE_NO_WINDOW
	}
	cmd.SysProcAttr = attr
}

func detectSingBoxBinaryVersion(binPath string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ver, err := detectSingBoxBinaryVersionCtx(ctx, binPath)
	if err != nil {
		return ""
	}
	return ver
}

func detectSingBoxBinaryVersionCtx(ctx context.Context, binPath string) (string, error) {
	cmd := exec.CommandContext(ctx, binPath, "version")
	cmd.WaitDelay = 3 * time.Second
	applyHideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("execute sing-box version: %w", err)
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), "sing-box version ") {
			ver := strings.TrimSpace(line[len("sing-box version "):])
			if ver != "" {
				return ver, nil
			}
		}
	}
	return "", errors.New("binary output did not report a valid sing-box version")
}

func computeFileSHA256(filePath string) string {
	f, err := os.Open(filePath)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxManagedSingBoxBinaryBytes+1)); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// EnsureManagedSingBox resolves an existing usable sing-box binary or, on Slim installs
// lacking a bundled/managed binary (or when PATH only has an incompatible < 1.12 binary),
// downloads the official SHA-256 verified release into <DataDir>/workspace/bin/.
func EnsureManagedSingBox(ctx context.Context, opts EnsureManagedSingBoxOptions) (ManagedSingBoxInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	expected := ManagedSingBoxPath(opts.DataDir)
	binPath, src := ResolveSingBoxBinary(opts.DataDir, opts.CustomPath)
	if binPath != "" {
		switch src {
		case "env", "custom", "managed", "bundled":
			ver, sum := cachedSingBoxBinaryMetadataOpts(binPath, true, true)
			return ManagedSingBoxInfo{
				Installed:    true,
				Path:         binPath,
				ExpectedPath: expected,
				Source:       src,
				Version:      ver,
				SHA256:       sum,
			}, nil
		case "path":
			ver, sum := cachedSingBoxBinaryMetadataOpts(binPath, true, true)
			if ver != "" && IsCompatibleSingBoxVersion(ver) {
				return ManagedSingBoxInfo{
					Installed:    true,
					Path:         binPath,
					ExpectedPath: expected,
					Source:       "path",
					Version:      ver,
					SHA256:       sum,
				}, nil
			}
		}
	}
	return DownloadManagedSingBoxWithOptions(ctx, DownloadManagedSingBoxOptions{
		DataDir:            opts.DataDir,
		Version:            opts.Version,
		MirrorURL:          opts.MirrorURL,
		FallbackMirrorURLs: opts.FallbackMirrorURLs,
		ProgressFn:         opts.ProgressFn,
	})
}

// DownloadManagedSingBox downloads the official SagerNet/sing-box release archive for the current OS/arch,
// verifies its SHA-256 digest against the release checksums asset, and atomically installs it into
// <dataDir>/workspace/bin/sing-box(.exe).
func DownloadManagedSingBox(ctx context.Context, dataDir, version string) (ManagedSingBoxInfo, error) {
	return DownloadManagedSingBoxWithOptions(ctx, DownloadManagedSingBoxOptions{
		DataDir: dataDir,
		Version: version,
	})
}

type singBoxDownloadCandidate struct {
	mirrorURL     string
	archiveURL    string
	checksumURL   string
	releaseAPIURL string
}

func buildSingBoxDownloadCandidates(baseURL, apiBaseURL, primaryMirror string, fallbacks []string, ver, assetName, checksumAsset string, allowLoop bool) ([]singBoxDownloadCandidate, error) {
	seen := make(map[string]struct{}, 1+len(fallbacks))
	rawMirrors := make([]string, 0, 1+len(fallbacks))
	addMirror := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if _, dup := seen[trimmed]; dup {
			return
		}
		seen[trimmed] = struct{}{}
		rawMirrors = append(rawMirrors, trimmed)
	}
	addMirror(primaryMirror)
	for _, fb := range fallbacks {
		if strings.TrimSpace(fb) != "" {
			addMirror(fb)
		}
	}

	candidates := make([]singBoxDownloadCandidate, 0, len(rawMirrors))
	for _, m := range rawMirrors {
		archiveURL, err := buildSingBoxDownloadURL(baseURL, m, ver, assetName, allowLoop)
		if err != nil {
			return nil, fmt.Errorf("validate sing-box release URL: %w", err)
		}
		checksumURL, err := buildSingBoxDownloadURL(baseURL, m, ver, checksumAsset, allowLoop)
		if err != nil {
			return nil, fmt.Errorf("validate sing-box checksum URL: %w", err)
		}
		releaseAPIURL, err := buildSingBoxReleaseAPIURLWithMirror(apiBaseURL, m, ver, allowLoop)
		if err != nil {
			return nil, fmt.Errorf("validate sing-box release API URL: %w", err)
		}
		candidates = append(candidates, singBoxDownloadCandidate{
			mirrorURL:     m,
			archiveURL:    archiveURL,
			checksumURL:   checksumURL,
			releaseAPIURL: releaseAPIURL,
		})
	}
	return candidates, nil
}

// DownloadManagedSingBoxWithOptions downloads a managed sing-box release with optional mirror URL prefix,
// streaming progress callback, context cancellation, mandatory SHA-256 verification, and atomic install.
func DownloadManagedSingBoxWithOptions(ctx context.Context, opts DownloadManagedSingBoxOptions) (ManagedSingBoxInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanDir := strings.TrimSpace(opts.DataDir)
	if cleanDir == "" {
		return ManagedSingBoxInfo{}, errors.New("dataDir is required to install managed sing-box")
	}
	ver := strings.TrimPrefix(strings.TrimSpace(opts.Version), "v")
	if ver == "" {
		ver = DefaultSingBoxVersion
	}
	for _, r := range ver {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_') {
			return ManagedSingBoxInfo{}, fmt.Errorf("invalid sing-box version %q", ver)
		}
	}

	osName, archName, archiveExt, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return ManagedSingBoxInfo{}, err
	}
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, archiveExt)
	checksumAsset := fmt.Sprintf("sing-box-%s-sha256sums.txt", ver)

	managedSingBoxReleaseMu.RLock()
	baseURL := managedSingBoxReleaseBase
	apiBaseURL := managedSingBoxReleaseAPIBase
	hc := managedSingBoxHTTPClient
	managedSingBoxReleaseMu.RUnlock()

	allowLoop := allowLoopbackCFSMForTest.Load()
	candidates, err := buildSingBoxDownloadCandidates(baseURL, apiBaseURL, opts.MirrorURL, opts.FallbackMirrorURLs, ver, assetName, checksumAsset, allowLoop)
	if err != nil {
		return ManagedSingBoxInfo{}, err
	}

	if hc == nil {
		hc = netsec.NewSafeHTTPClient(5*time.Minute, allowLoop, nil, nil)
		defer hc.CloseIdleConnections()
	}

	archiveTmp, err := os.CreateTemp("", "rh-singbox-archive-*.tmp")
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("create temp archive file: %w", err)
	}
	archiveTmpPath := archiveTmp.Name()
	_ = archiveTmp.Close()
	defer func() {
		_ = os.Remove(archiveTmpPath)
	}()

	var (
		downloadedOk bool
		usedMirror   string
		lastErr      error
	)
	for idx, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return ManagedSingBoxInfo{}, fmt.Errorf("download sing-box canceled: %w", err)
		}

		// 1. Fetch official SHA-256 checksum:
		//    (a) sha256sums.txt first
		//    (b) on HTTP 404 or unreachable checksum manifest, fall back to GitHub Releases API assets[].digest
		//    (c) ONLY if api.github.com is also unreachable (network/mirror/non-200 error), fall back to verified pinned digest
		//        for official DefaultSingBoxVersion (1.14.3); still fails closed on any unknown version or SHA-256 mismatch!
		expectedSHA, cerr := fetchSingBoxExpectedSHA256(ctx, hc, cand.checksumURL, assetName)
		if errors.Is(cerr, errChecksumManifestNotFound) || (ctx.Err() == nil && errors.Is(cerr, errChecksumManifestUnreachable)) {
			expectedSHA, cerr = fetchSingBoxGitHubReleaseDigest(ctx, hc, cand.releaseAPIURL, assetName)
			if cerr != nil && ctx.Err() == nil && errors.Is(cerr, errGitHubReleaseAPIUnreachable) {
				if pinnedSHA, ok := lookupPinnedSingBoxSHA256(ver, assetName); ok {
					expectedSHA = pinnedSHA
					cerr = nil
				}
			}
		}
		if cerr != nil {
			lastErr = fmt.Errorf("fetch sing-box checksums: %w", cerr)
			if ctx.Err() != nil || idx+1 >= len(candidates) || (!errors.Is(cerr, errGitHubReleaseAPIUnreachable) && !errors.Is(cerr, errChecksumManifestUnreachable)) {
				return ManagedSingBoxInfo{}, lastErr
			}
			continue
		}

		// 2. Stream release archive into a temp file with progress callbacks and mandatory SHA-256 verification
		gotSHA, derr := downloadSingBoxArchiveToFile(ctx, hc, cand.archiveURL, archiveTmpPath, opts.ProgressFn)
		if derr != nil {
			lastErr = derr
			if ctx.Err() != nil || idx+1 >= len(candidates) {
				return ManagedSingBoxInfo{}, lastErr
			}
			continue
		}
		if !strings.EqualFold(gotSHA, expectedSHA) {
			return ManagedSingBoxInfo{}, fmt.Errorf("%w: got %s, expected %s", errSingBoxSHA256Mismatch, gotSHA, expectedSHA)
		}
		downloadedOk = true
		usedMirror = cand.mirrorURL
		break
	}
	if !downloadedOk {
		if lastErr != nil {
			return ManagedSingBoxInfo{}, lastErr
		}
		return ManagedSingBoxInfo{}, errors.New("download sing-box archive failed")
	}

	// 3. Extract sing-box binary safely into a .tmp file under <dataDir>/workspace/bin/ and rename atomically
	dstPath := ManagedSingBoxPath(cleanDir)
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("create managed bin dir: %w", err)
	}
	tmpBin, err := os.CreateTemp(filepath.Dir(dstPath), "sing-box-*.tmp")
	if err != nil {
		return ManagedSingBoxInfo{}, err
	}
	tmpBinPath := tmpBin.Name()
	keepTmp := false
	defer func() {
		if !keepTmp {
			_ = tmpBin.Close()
			_ = os.Remove(tmpBinPath)
		}
	}()

	binSHA, err := extractSingBoxFromArchiveFile(ctx, archiveTmpPath, archiveExt, tmpBin)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("extract sing-box binary: %w", err)
	}
	if err := tmpBin.Sync(); err != nil {
		return ManagedSingBoxInfo{}, err
	}
	if err := tmpBin.Close(); err != nil {
		return ManagedSingBoxInfo{}, err
	}
	if err := os.Chmod(tmpBinPath, 0o755); err != nil {
		return ManagedSingBoxInfo{}, err
	}
	if err := replaceBinaryAtomically(tmpBinPath, dstPath); err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("install managed sing-box: %w", err)
	}
	keepTmp = true
	storeSingBoxBinaryMetadataCache(dstPath, ver, binSHA)
	if runtime.GOOS == "windows" && (baseURL == "" || hasWintunOverrideForTest()) {
		managedSingBoxReleaseMu.RLock()
		wintunTimeout := opportunisticWintunTimeout
		managedSingBoxReleaseMu.RUnlock()
		if wintunTimeout <= 0 {
			wintunTimeout = defaultOpportunisticWintunTimeout
		}
		wintunCtx, wintunCancel := context.WithTimeout(ctx, wintunTimeout)
		_ = EnsureWintunDLL(wintunCtx, filepath.Dir(dstPath), usedMirror)
		wintunCancel()
	}

	return ManagedSingBoxInfo{
		Installed:    true,
		Path:         dstPath,
		ExpectedPath: dstPath,
		Source:       "managed",
		Version:      ver,
		SHA256:       binSHA,
	}, nil
}

func downloadSingBoxArchiveToFile(ctx context.Context, hc *http.Client, archiveURL, dstFilePath string, progressFn func(downloaded, total int64)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archiveURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("download sing-box canceled: %w", ctx.Err())
		}
		return "", fmt.Errorf("download sing-box archive: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download sing-box archive returned HTTP %d", resp.StatusCode)
	}

	archiveFile, err := os.OpenFile(dstFilePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("open temp archive file: %w", err)
	}
	defer func() { _ = archiveFile.Close() }()

	totalBytes := resp.ContentLength
	hasher := sha256.New()
	var downloaded int64
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("download sing-box canceled: %w", err)
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			downloaded += int64(n)
			if downloaded > maxManagedSingBoxArchiveBytes {
				return "", fmt.Errorf("sing-box archive exceeds %d MiB safety limit", maxManagedSingBoxArchiveBytes>>20)
			}
			if _, werr := archiveFile.Write(buf[:n]); werr != nil {
				return "", fmt.Errorf("write temp sing-box archive: %w", werr)
			}
			_, _ = hasher.Write(buf[:n])
			if progressFn != nil {
				progressFn(downloaded, totalBytes)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return "", fmt.Errorf("download sing-box canceled: %w", ctx.Err())
			}
			return "", fmt.Errorf("read sing-box archive: %w", rerr)
		}
	}
	if err := archiveFile.Close(); err != nil {
		return "", fmt.Errorf("close temp sing-box archive: %w", err)
	}
	if progressFn != nil && totalBytes <= 0 {
		progressFn(downloaded, downloaded)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func buildSingBoxDownloadURL(overrideBase, mirrorURL, ver, fileName string, allowLoop bool) (string, error) {
	canonicalBase := defaultManagedSingBoxReleaseURL
	if strings.TrimSpace(overrideBase) != "" && strings.TrimSpace(mirrorURL) == "" {
		canonicalBase = strings.TrimRight(strings.TrimSpace(overrideBase), "/")
	}
	canonicalURL := fmt.Sprintf("%s/v%s/%s", canonicalBase, ver, fileName)

	mirror := strings.TrimSpace(mirrorURL)
	var finalURL string
	if mirror == "" {
		finalURL = canonicalURL
	} else {
		if strings.ContainsAny(mirror, "\r\n\x00 \t") {
			return "", errors.New("mirrorURL contains invalid whitespace or control characters")
		}
		trimmed := strings.TrimRight(mirror, "/")
		switch {
		case strings.Contains(trimmed, "{url}"):
			finalURL = strings.ReplaceAll(trimmed, "{url}", canonicalURL)
		case strings.HasSuffix(strings.ToLower(trimmed), "/releases/download"):
			finalURL = fmt.Sprintf("%s/v%s/%s", trimmed, ver, fileName)
		default:
			// Standard GitHub mirror proxy prefix (e.g. https://gh-proxy.example/https://github.com/...)
			finalURL = trimmed + "/" + canonicalURL
		}
	}

	if _, err := netsec.ValidatePublicURL(finalURL, allowLoop); err != nil {
		return "", err
	}
	return finalURL, nil
}

// ImportLocalSingBoxBinary validates a user-supplied local sing-box binary, copies it to a temp file
// inside <dataDir>/workspace/bin/, verifies it executes `<tmp> version` as a real sing-box binary,
// computes its SHA-256 digest, and atomically renames it into ManagedSingBoxPath(dataDir).
func ImportLocalSingBoxBinary(ctx context.Context, dataDir, srcPath string) (ManagedSingBoxInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanDir := strings.TrimSpace(dataDir)
	if cleanDir == "" {
		return ManagedSingBoxInfo{}, errors.New("dataDir is required to import sing-box binary")
	}
	rawSrc := strings.TrimSpace(srcPath)
	if rawSrc == "" || strings.ContainsRune(rawSrc, 0) || strings.HasPrefix(rawSrc, `\\`) || strings.HasPrefix(rawSrc, "//") {
		return ManagedSingBoxInfo{}, errors.New("source path must be a local file path (non-UNC)")
	}
	absSrc, err := filepath.Abs(rawSrc)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("invalid source path: %w", err)
	}
	info, err := os.Stat(absSrc)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("stat source binary: %w", err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return ManagedSingBoxInfo{}, errors.New("source path must be a regular file")
	}
	if info.Size() <= 0 {
		return ManagedSingBoxInfo{}, errors.New("source binary file is empty")
	}
	if info.Size() > maxManagedSingBoxBinaryBytes {
		return ManagedSingBoxInfo{}, fmt.Errorf("source binary exceeds %d MiB safety limit", maxManagedSingBoxBinaryBytes>>20)
	}

	dstPath := ManagedSingBoxPath(cleanDir)
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("create managed bin dir: %w", err)
	}

	tmpPattern := "sing-box-import-*.tmp"
	if runtime.GOOS == "windows" {
		// Windows CreateProcess requires a valid executable extension to run the staged binary for version check.
		tmpPattern = "sing-box-import-*.tmp.exe"
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), tmpPattern)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("create temp binary file: %w", err)
	}
	tmpPath := tmpFile.Name()
	keepTmp := false
	defer func() {
		if !keepTmp {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	srcFile, err := os.Open(absSrc)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("open source binary: %w", err)
	}
	defer srcFile.Close()

	hasher := sha256.New()
	written, err := copyWithContext(ctx, io.MultiWriter(tmpFile, hasher), io.LimitReader(srcFile, maxManagedSingBoxBinaryBytes+1))
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("copy source binary: %w", err)
	}
	if written == 0 {
		return ManagedSingBoxInfo{}, errors.New("source binary file is empty")
	}
	if written > maxManagedSingBoxBinaryBytes {
		return ManagedSingBoxInfo{}, fmt.Errorf("source binary exceeds %d MiB safety limit", maxManagedSingBoxBinaryBytes>>20)
	}
	if err := tmpFile.Sync(); err != nil {
		return ManagedSingBoxInfo{}, err
	}
	if err := tmpFile.Close(); err != nil {
		return ManagedSingBoxInfo{}, err
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return ManagedSingBoxInfo{}, err
	}

	verCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ver, err := detectSingBoxBinaryVersionCtx(verCtx, tmpPath)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("verify imported sing-box binary: %w", err)
	}

	if err := replaceBinaryAtomically(tmpPath, dstPath); err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("install imported sing-box binary: %w", err)
	}
	keepTmp = true
	binSHA := hex.EncodeToString(hasher.Sum(nil))
	storeSingBoxBinaryMetadataCache(dstPath, ver, binSHA)

	return ManagedSingBoxInfo{
		Installed:    true,
		Path:         dstPath,
		ExpectedPath: dstPath,
		Source:       "managed",
		Version:      ver,
		SHA256:       binSHA,
	}, nil
}

// ClearSingBoxCache safely removes <cacheDir>/singbox/cache.db (and SQLite WAL/SHM sidecars)
// and any cached .srs rule-set files under <cacheDir>/singbox/ without touching runtime PID
// markers or system-proxy crash-recovery backups.
func ClearSingBoxCache(cacheDir string) error {
	clean := strings.TrimSpace(cacheDir)
	if clean == "" || strings.ContainsRune(clean, 0) || strings.HasPrefix(clean, `\\`) || strings.HasPrefix(clean, "//") {
		return errors.New("valid local cacheDir is required")
	}
	sbDir := filepath.Join(clean, "singbox")
	st, err := os.Stat(sbDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%q is not a directory", sbDir)
	}

	var firstErr error
	for _, name := range []string{"cache.db", "cache.db-wal", "cache.db-shm"} {
		target := filepath.Join(sbDir, name)
		if rerr := os.Remove(target); rerr != nil && !errors.Is(rerr, os.ErrNotExist) && firstErr == nil {
			firstErr = rerr
		}
	}

	walkErr := filepath.WalkDir(sbDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			if errors.Is(werr, os.ErrNotExist) {
				return nil
			}
			return werr
		}
		if d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".srs") {
			if rerr := os.Remove(p); rerr != nil && !errors.Is(rerr, os.ErrNotExist) && firstErr == nil {
				firstErr = rerr
			}
		}
		return nil
	})
	if firstErr != nil {
		return firstErr
	}
	return walkErr
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			wn, werr := dst.Write(buf[:n])
			total += int64(wn)
			if werr != nil {
				return total, werr
			}
			if wn != n {
				return total, io.ErrShortWrite
			}
		}
		if errors.Is(rerr, io.EOF) {
			return total, nil
		}
		if rerr != nil {
			return total, rerr
		}
	}
}

func singBoxPlatformAssetSpec(goos, goarch string) (osName, archName, ext string, err error) {
	switch goos {
	case "windows":
		osName = "windows"
		ext = "zip"
	case "linux":
		osName = "linux"
		ext = "tar.gz"
	case "darwin":
		osName = "darwin"
		ext = "tar.gz"
	default:
		return "", "", "", fmt.Errorf("unsupported OS %q for managed sing-box", goos)
	}
	switch goarch {
	case "amd64", "arm64":
		archName = goarch
	default:
		return "", "", "", fmt.Errorf("unsupported architecture %q for managed sing-box", goarch)
	}
	return osName, archName, ext, nil
}

func buildSingBoxReleaseAPIURLWithMirror(overrideAPIBase, mirrorURL, ver string, allowLoop bool) (string, error) {
	canonicalBase := defaultManagedSingBoxReleaseAPIURL
	if strings.TrimSpace(overrideAPIBase) != "" && strings.TrimSpace(mirrorURL) == "" {
		canonicalBase = strings.TrimRight(strings.TrimSpace(overrideAPIBase), "/")
	}
	canonicalURL := fmt.Sprintf("%s/v%s", canonicalBase, ver)

	mirror := strings.TrimSpace(mirrorURL)
	var finalURL string
	if mirror == "" {
		finalURL = canonicalURL
	} else {
		if strings.ContainsAny(mirror, "\r\n\x00 \t") {
			return "", errors.New("mirrorURL contains invalid whitespace or control characters")
		}
		trimmed := strings.TrimRight(mirror, "/")
		switch {
		case strings.Contains(trimmed, "{url}"):
			finalURL = strings.ReplaceAll(trimmed, "{url}", canonicalURL)
		case strings.HasSuffix(strings.ToLower(trimmed), "/releases/download"):
			// Release-assets-only mirror cannot proxy api.github.com; keep canonical API URL.
			finalURL = canonicalURL
		default:
			// Full URL mirror proxy prefix (e.g. https://gh-proxy.example/https://api.github.com/...)
			finalURL = trimmed + "/" + canonicalURL
		}
	}
	if _, err := netsec.ValidatePublicURL(finalURL, allowLoop); err != nil {
		return "", err
	}
	return finalURL, nil
}

// replaceBinaryAtomically moves tmpPath onto dstPath. On Windows, if direct os.Rename fails
// while dstPath exists (e.g., transient antivirus/process handle), it renames dstPath aside
// to dstPath+".old", moves tmpPath into place, best-effort removes ".old", and rolls back
// ".old" -> dstPath if the second rename fails.
func replaceBinaryAtomically(tmpPath, dstPath string) error {
	return replaceBinaryAtomicallyWithOps(tmpPath, dstPath, runtime.GOOS == "windows", os.Rename, os.Remove)
}

func replaceBinaryAtomicallyWithOps(
	tmpPath, dstPath string,
	allowRenameAside bool,
	renameFn func(oldpath, newpath string) error,
	removeFn func(name string) error,
) error {
	err := renameFn(tmpPath, dstPath)
	if err == nil {
		return nil
	}
	if !allowRenameAside {
		return err
	}
	if _, statErr := os.Stat(dstPath); statErr != nil {
		return err
	}
	oldPath := dstPath + ".old"
	_ = removeFn(oldPath)
	if rerr := renameFn(dstPath, oldPath); rerr != nil {
		return fmt.Errorf("%w (rename-aside failed: %v)", err, rerr)
	}
	if rerr := renameFn(tmpPath, dstPath); rerr != nil {
		_ = renameFn(oldPath, dstPath)
		return fmt.Errorf("install replacement binary: %w", rerr)
	}
	_ = removeFn(oldPath)
	return nil
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func fetchSingBoxExpectedSHA256(ctx context.Context, hc *http.Client, checksumURL, assetName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", err
		}
		return "", fmt.Errorf("%w: %v", errChecksumManifestUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", errChecksumManifestNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: checksum manifest returned HTTP %d", errChecksumManifestUnreachable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		file := strings.TrimPrefix(fields[1], "*")
		if file == assetName || path.Base(file) == assetName {
			hash := strings.TrimSpace(fields[0])
			if isValidSHA256Hex(hash) {
				return strings.ToLower(hash), nil
			}
		}
	}
	return "", fmt.Errorf("checksum entry for %s not found", assetName)
}

func fetchSingBoxGitHubReleaseDigest(ctx context.Context, hc *http.Client, releaseAPIURL, assetName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseAPIURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "RouteHelm")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", err
		}
		return "", fmt.Errorf("%w: %v", errGitHubReleaseAPIUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: github release API returned HTTP %d", errGitHubReleaseAPIUnreachable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGitHubReleaseAPIBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return "", err
		}
		return "", fmt.Errorf("%w: %v", errGitHubReleaseAPIUnreachable, err)
	}
	if int64(len(body)) > maxGitHubReleaseAPIBytes {
		return "", fmt.Errorf("github release API payload exceeds %d MiB safety limit", maxGitHubReleaseAPIBytes>>20)
	}

	var release struct {
		Assets []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return "", fmt.Errorf("%w: parse github release API JSON: %v", errGitHubReleaseAPIUnreachable, err)
	}
	for _, asset := range release.Assets {
		if asset.Name != assetName {
			continue
		}
		digest := strings.TrimSpace(asset.Digest)
		if !strings.HasPrefix(strings.ToLower(digest), "sha256:") {
			return "", fmt.Errorf("github release asset %s has unsupported digest %q", assetName, digest)
		}
		hash := strings.TrimSpace(digest[len("sha256:"):])
		if !isValidSHA256Hex(hash) {
			return "", fmt.Errorf("github release asset %s has invalid sha256 digest", assetName)
		}
		return strings.ToLower(hash), nil
	}
	return "", fmt.Errorf("github release asset %s digest not found", assetName)
}

func extractSingBoxFromArchiveFile(ctx context.Context, archivePath, ext string, dst io.Writer) (string, error) {
	wantName := singBoxBinaryName()
	hasher := sha256.New()
	multi := io.MultiWriter(dst, hasher)

	if ext == "zip" {
		zr, err := zip.OpenReader(archivePath)
		if err != nil {
			return "", err
		}
		defer zr.Close()
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			if strings.EqualFold(path.Base(strings.ReplaceAll(f.Name, "\\", "/")), wantName) {
				rc, err := f.Open()
				if err != nil {
					return "", err
				}
				defer rc.Close()
				n, err := copyWithContext(ctx, multi, io.LimitReader(rc, maxManagedSingBoxBinaryBytes+1))
				if err != nil {
					return "", err
				}
				if n > maxManagedSingBoxBinaryBytes {
					return "", errors.New("extracted sing-box binary exceeds safety limit")
				}
				if n == 0 {
					return "", errors.New("extracted sing-box binary is empty")
				}
				return hex.EncodeToString(hasher.Sum(nil)), nil
			}
		}
		return "", fmt.Errorf("%s not found in zip archive", wantName)
	}

	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if strings.EqualFold(path.Base(strings.ReplaceAll(hdr.Name, "\\", "/")), wantName) {
			n, err := copyWithContext(ctx, multi, io.LimitReader(tr, maxManagedSingBoxBinaryBytes+1))
			if err != nil {
				return "", err
			}
			if n > maxManagedSingBoxBinaryBytes {
				return "", errors.New("extracted sing-box binary exceeds safety limit")
			}
			if n == 0 {
				return "", errors.New("extracted sing-box binary is empty")
			}
			return hex.EncodeToString(hasher.Sum(nil)), nil
		}
	}
	return "", fmt.Errorf("%s not found in tar.gz archive", wantName)
}
