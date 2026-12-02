package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	EnvRouteHelmDataDir       = "ROUTEHELM_DATA_DIR"
	EnvRouteHelmHome          = "ROUTEHELM_HOME"
	EnvRouteHelmCacheDir      = "ROUTEHELM_CACHE_DIR"
	EnvRouteHelmBootstrapPath = "ROUTEHELM_BOOTSTRAP_PATH"
	PortableFlagFileName      = "portable.flag"
	BootstrapFileName         = "bootstrap.json"
)

// BootstrapConfig is stored in the tiny OS config pointer file (<UserConfigDir>/RouteHelm/bootstrap.json)
// and records only the user-confirmed visible DataDir path so upgrades and restarts stay deterministic.
type BootstrapConfig struct {
	DataDir     string `json:"dataDir"`
	ConfirmedAt string `json:"confirmedAt,omitempty"`
}

// HomePaths holds all resolved runtime paths cleanly separating visible user data (DataDir)
// from disposable/locked OS caches (CacheDir, including WebView2 user data).
type HomePaths struct {
	HomeDir          string `json:"homeDir"` // canonical alias of DataDir for backward compatibility
	DataDir          string `json:"dataDir"`
	CacheDir         string `json:"cacheDir"`
	SettingsPath     string `json:"settingsPath"`
	DBPath           string `json:"dbPath"`
	VaultKeyPath     string `json:"vaultKeyPath"`
	LocalesDir       string `json:"localesDir"`
	BackupsDir       string `json:"backupsDir"`
	LogsDir          string `json:"logsDir"`
	NodesDir         string `json:"nodesDir"`
	FlowsDir         string `json:"flowsDir"`
	SkillsDir        string `json:"skillsDir"`
	WorkspaceDir     string `json:"workspaceDir"`
	WorkspaceBinDir  string `json:"workspaceBinDir"`
	WorkspaceRunsDir string `json:"workspaceRunsDir"`
	WebView2Dir      string `json:"webView2Dir"`
	BootstrapPath    string `json:"bootstrapPath,omitempty"`
	Mode             string `json:"mode"` // env | flag | portable | bootstrap | install_dir | user_dir | dev
	Portable         bool   `json:"portable"`
	NeedsConfirm     bool   `json:"needsConfirm"`
	LegacyDir        string `json:"legacyDir,omitempty"`
	LegacyDetected   bool   `json:"legacyDetected"`
}

// ResolveOptions allows tests and CLI startup to override OS probes deterministically.
type ResolveOptions struct {
	CLIDataDir    string
	EnvDataDir    string
	EnvCacheDir   string
	ExePath       string
	UserHomeDir   string
	UserConfigDir string
	UserCacheDir  string
	BootstrapPath string
}

// MigrateDataDirResult reports the outcome of a verified DataDir copy + bootstrap pointer switch.
type MigrateDataDirResult struct {
	SourceDir     string `json:"sourceDir"`
	TargetDir     string `json:"targetDir"`
	BootstrapPath string `json:"bootstrapPath"`
	FilesCopied   int    `json:"filesCopied"`
	BytesCopied   int64  `json:"bytesCopied"`
	RestartNeeded bool   `json:"restartNeeded"`
}

// ResolveHomePaths resolves runtime paths via the canonical Flow v2 priority chain:
//  1. ROUTEHELM_DATA_DIR / ROUTEHELM_HOME env override
//  2. <exeDir>/portable.flag -> <exeDir>/data + <exeDir>/cache
//  3. Dev-mode guard (go-build / .test / repo go.mod) -> never pollutes repo bin/data/
//  4. bootstrap.json user-confirmed pointer
//  5. First-launch recommendation: writable non-system <exeDir>/data or visible ~/RouteHelm
//     (never hiding new data in ~/.routehelm; detects legacy ~/.routehelm read-only for import)
func ResolveHomePaths() (HomePaths, error) {
	return ResolvePaths()
}

// ResolvePaths resolves runtime DataDir & CacheDir using the canonical Flow v2 priority order.
func ResolvePaths() (HomePaths, error) {
	return ResolvePathsWithOptions(ResolveOptions{})
}

// ResolveHomePathsWithOverride resolves runtime paths honoring an explicit CLI --data-dir / --home-dir flag first.
func ResolveHomePathsWithOverride(cliDataDir string) (HomePaths, error) {
	return ResolvePathsWithOptions(ResolveOptions{CLIDataDir: cliDataDir})
}

// DataDir returns the resolved visible user DataDir path.
func DataDir() (string, error) {
	p, err := ResolvePaths()
	if err != nil {
		return "", err
	}
	return p.DataDir, nil
}

// CacheDir returns the resolved isolated CacheDir path (WebView2 & transient caches).
func CacheDir() (string, error) {
	p, err := ResolvePaths()
	if err != nil {
		return "", err
	}
	return p.CacheDir, nil
}

// LegacyDotRouteHelmDir returns the legacy hidden ~/.routehelm path strictly for read-only detection & import.
func LegacyDotRouteHelmDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".routehelm")
}

// ResolvePathsWithOptions resolves HomePaths with optional deterministic overrides (used by CLI & tests).
func ResolvePathsWithOptions(opts ResolveOptions) (HomePaths, error) {
	homeDir := strings.TrimSpace(opts.UserHomeDir)
	if homeDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			homeDir = strings.TrimSpace(h)
		}
	}
	cfgDir := strings.TrimSpace(opts.UserConfigDir)
	if cfgDir == "" {
		if c, err := os.UserConfigDir(); err == nil {
			cfgDir = strings.TrimSpace(c)
		}
	}
	osCacheDir := strings.TrimSpace(opts.UserCacheDir)
	if osCacheDir == "" {
		if c, err := os.UserCacheDir(); err == nil {
			osCacheDir = strings.TrimSpace(c)
		}
	}
	exePath := strings.TrimSpace(opts.ExePath)
	if exePath == "" {
		if ep, err := os.Executable(); err == nil {
			exePath = strings.TrimSpace(ep)
		}
	}
	explicitBootstrap := strings.TrimSpace(opts.BootstrapPath)
	if explicitBootstrap == "" {
		explicitBootstrap = strings.TrimSpace(os.Getenv(EnvRouteHelmBootstrapPath))
	}
	bootstrapPath := explicitBootstrap
	if bootstrapPath == "" && cfgDir != "" {
		bootstrapPath = filepath.Join(cfgDir, "RouteHelm", BootstrapFileName)
	}

	envCache := strings.TrimSpace(opts.EnvCacheDir)
	if envCache == "" {
		envCache = strings.TrimSpace(os.Getenv(EnvRouteHelmCacheDir))
	}

	resolveSystemCache := func(fallbackDataDir string) string {
		if envCache != "" {
			if abs, err := filepath.Abs(envCache); err == nil {
				return abs
			}
			return envCache
		}
		if osCacheDir != "" {
			return filepath.Join(osCacheDir, "RouteHelm")
		}
		return filepath.Join(fallbackDataDir, "cache")
	}

	legacyDir := ""
	legacyDetected := false
	if homeDir != "" {
		legacyDir = filepath.Join(homeDir, ".routehelm")
		legacyDetected = hasLegacyRouteHelmData(legacyDir)
	}

	finalize := func(dataDir, cacheDir, mode string, portable, needsConfirm bool) (HomePaths, error) {
		p, err := buildHomePaths(dataDir, cacheDir)
		if err != nil {
			return HomePaths{}, err
		}
		p.BootstrapPath = bootstrapPath
		p.Mode = mode
		p.Portable = portable
		p.NeedsConfirm = needsConfirm
		p.LegacyDir = legacyDir
		p.LegacyDetected = legacyDetected && !samePath(p.DataDir, legacyDir)
		return p, nil
	}

	// 1a. Explicit CLI --data-dir / --home-dir override
	// Isolate bootstrap.json inside <dataDir> unless explicitly overridden so tests/audits NEVER pollute OS %APPDATA%.
	if cli := strings.TrimSpace(opts.CLIDataDir); cli != "" {
		cache := envCache
		absCLI, absErr := filepath.Abs(cli)
		if cache == "" && absErr == nil {
			cache = filepath.Join(absCLI, "cache")
		}
		if explicitBootstrap == "" && absErr == nil {
			bootstrapPath = filepath.Join(absCLI, BootstrapFileName)
		}
		return finalize(cli, cache, "flag", false, false)
	}

	// 1b. Environment variable override (ROUTEHELM_DATA_DIR takes precedence over ROUTEHELM_HOME)
	envData := strings.TrimSpace(opts.EnvDataDir)
	if envData == "" {
		envData = strings.TrimSpace(os.Getenv(EnvRouteHelmDataDir))
	}
	if envData == "" {
		envData = strings.TrimSpace(os.Getenv(EnvRouteHelmHome))
	}
	if envData != "" {
		cache := envCache
		absEnv, absErr := filepath.Abs(envData)
		if cache == "" && absErr == nil {
			cache = filepath.Join(absEnv, "cache")
		}
		if explicitBootstrap == "" && absErr == nil {
			bootstrapPath = filepath.Join(absEnv, BootstrapFileName)
		}
		return finalize(envData, cache, "env", false, false)
	}

	exeDir := ""
	if exePath != "" {
		exeDir = filepath.Dir(exePath)
	}

	// 2. Explicit portable mode (<exeDir>/portable.flag) -> aligns both data/ and cache/ next to exe.
	if exeDir != "" {
		if _, err := os.Stat(filepath.Join(exeDir, PortableFlagFileName)); err == nil {
			return finalize(filepath.Join(exeDir, "data"), filepath.Join(exeDir, "cache"), "portable", true, false)
		}
	}

	// 3. Dev-mode guard: avoid generating bin/data/ inside a Go source repo or go-build temp dir.
	isDev := isDevBuildExe(exePath)

	// 4. Tiny bootstrap.json pointer (user-confirmed visible DataDir); ignore deleted/non-existent dirs gracefully.
	if bootstrapPath != "" {
		if bc, ok := readBootstrapConfig(bootstrapPath); ok && strings.TrimSpace(bc.DataDir) != "" {
			dataDir := strings.TrimSpace(bc.DataDir)
			if st, serr := os.Stat(dataDir); serr == nil && st.IsDir() {
				return finalize(dataDir, resolveSystemCache(dataDir), "bootstrap", false, false)
			}
		}
	}

	// 5. First-launch recommendation:
	//    - Non-dev writable non-protected install directory -> <exeDir>/data
	//    - Otherwise visible ~/RouteHelm (NEVER hidden ~/.routehelm)
	if !isDev && exeDir != "" && !isProtectedSystemDir(exeDir) && isDirWritable(exeDir) {
		dataDir := filepath.Join(exeDir, "data")
		return finalize(dataDir, resolveSystemCache(dataDir), "install_dir", false, true)
	}

	if homeDir == "" {
		return HomePaths{}, errors.New("resolve user home dir: unavailable")
	}
	visibleUserDir := filepath.Join(homeDir, "RouteHelm")
	mode := "user_dir"
	if isDev {
		mode = "dev"
	}
	return finalize(visibleUserDir, resolveSystemCache(visibleUserDir), mode, false, true)
}

// ResolveHomePathsAt builds deterministic HomePaths rooted at the given directory
// (keeping isolated cache inside <root>/cache so tests and custom roots never touch OS caches).
func ResolveHomePathsAt(root string) (HomePaths, error) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return HomePaths{}, errors.New("home root cannot be empty")
	}
	absRoot, err := filepath.Abs(trimmed)
	if err != nil {
		return HomePaths{}, fmt.Errorf("resolve abs home path: %w", err)
	}
	p, err := buildHomePaths(absRoot, filepath.Join(absRoot, "cache"))
	if err != nil {
		return HomePaths{}, err
	}
	p.Mode = "explicit"
	return p, nil
}

func buildHomePaths(dataRoot, cacheRoot string) (HomePaths, error) {
	trimmedData := strings.TrimSpace(dataRoot)
	if trimmedData == "" {
		return HomePaths{}, errors.New("data root cannot be empty")
	}
	absData, err := filepath.Abs(trimmedData)
	if err != nil {
		return HomePaths{}, fmt.Errorf("resolve abs data path: %w", err)
	}
	trimmedCache := strings.TrimSpace(cacheRoot)
	if trimmedCache == "" {
		trimmedCache = filepath.Join(absData, "cache")
	}
	absCache, err := filepath.Abs(trimmedCache)
	if err != nil {
		return HomePaths{}, fmt.Errorf("resolve abs cache path: %w", err)
	}

	vaultKeyName := "vault.key.kdf"
	if runtime.GOOS == "windows" {
		vaultKeyName = "vault.key.dpapi"
	}

	wsDir := filepath.Join(absData, "workspace")
	return HomePaths{
		HomeDir:          absData,
		DataDir:          absData,
		CacheDir:         absCache,
		SettingsPath:     filepath.Join(absData, "settings.json"),
		DBPath:           filepath.Join(absData, "routehelm.db"),
		VaultKeyPath:     filepath.Join(absData, vaultKeyName),
		LocalesDir:       filepath.Join(absData, "locales"),
		BackupsDir:       filepath.Join(absData, "backups"),
		LogsDir:          filepath.Join(absData, "logs"),
		NodesDir:         filepath.Join(absData, "nodes"),
		FlowsDir:         filepath.Join(absData, "flows"),
		SkillsDir:        filepath.Join(absData, "skills"),
		WorkspaceDir:     wsDir,
		WorkspaceBinDir:  filepath.Join(wsDir, "bin"),
		WorkspaceRunsDir: filepath.Join(wsDir, "runs"),
		WebView2Dir:      filepath.Join(absCache, "webview2"),
	}, nil
}

func (p HomePaths) EnsureDirs() error {
	dirs := []string{
		p.DataDir,
		p.HomeDir,
		p.CacheDir,
		p.LocalesDir,
		p.BackupsDir,
		p.LogsDir,
		p.NodesDir,
		p.FlowsDir,
		p.SkillsDir,
		p.WorkspaceDir,
		p.WorkspaceBinDir,
		p.WorkspaceRunsDir,
		p.WebView2Dir,
	}
	seen := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		clean := strings.TrimSpace(dir)
		if clean == "" {
			continue
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		if err := os.MkdirAll(clean, 0o700); err != nil {
			return fmt.Errorf("ensure dir %s: %w", clean, err)
		}
	}
	return nil
}

// SaveBootstrapDataDir atomically records the user-confirmed DataDir into bootstrap.json.
func SaveBootstrapDataDir(bootstrapPath, dataDir string) error {
	bp := strings.TrimSpace(bootstrapPath)
	dd := strings.TrimSpace(dataDir)
	if bp == "" {
		return errors.New("bootstrap path cannot be empty")
	}
	if dd == "" {
		return errors.New("dataDir cannot be empty")
	}
	absDD, err := filepath.Abs(dd)
	if err != nil {
		return fmt.Errorf("resolve abs dataDir: %w", err)
	}
	if err := os.MkdirAll(absDD, 0o700); err != nil {
		return fmt.Errorf("mkdir dataDir: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(bp), 0o700); err != nil {
		return fmt.Errorf("mkdir bootstrap dir: %w", err)
	}
	raw, err := json.MarshalIndent(BootstrapConfig{
		DataDir:     absDD,
		ConfirmedAt: time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(bp), "bootstrap.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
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
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, bp); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// MigrateDataDir copies user data files (excluding disposable cache/webview2) from srcDataDir
// into dstDataDir, verifies file sizes, and updates bootstrap.json so the next restart uses dstDataDir.
func MigrateDataDir(srcDataDir, dstDataDir, bootstrapPath string) (MigrateDataDirResult, error) {
	srcAbs, err := filepath.Abs(strings.TrimSpace(srcDataDir))
	if err != nil {
		return MigrateDataDirResult{}, err
	}
	dstAbs, err := filepath.Abs(strings.TrimSpace(dstDataDir))
	if err != nil {
		return MigrateDataDirResult{}, err
	}
	if samePath(srcAbs, dstAbs) {
		return MigrateDataDirResult{}, errors.New("target dataDir matches current dataDir")
	}
	if isSubPath(dstAbs, srcAbs) {
		return MigrateDataDirResult{}, errors.New("target dataDir cannot be nested inside source dataDir")
	}
	if err := os.MkdirAll(dstAbs, 0o700); err != nil {
		return MigrateDataDirResult{}, fmt.Errorf("create target dataDir: %w", err)
	}

	skipTop := map[string]bool{
		"cache":    true,
		"webview2": true,
	}
	var filesCopied int
	var bytesCopied int64

	err = filepath.WalkDir(srcAbs, func(curPath string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, rerr := filepath.Rel(srcAbs, curPath)
		if rerr != nil || rel == "." {
			return rerr
		}
		firstSeg := strings.ToLower(strings.Split(filepath.ToSlash(rel), "/")[0])
		if skipTop[firstSeg] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		dstPath := filepath.Join(dstAbs, rel)
		if d.IsDir() {
			return os.MkdirAll(dstPath, 0o700)
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		// Skip transient SQLite SHM sidecars (always) and empty WAL sidecars; caller should checkpoint WAL before migrating.
		lowerBase := strings.ToLower(info.Name())
		if strings.HasSuffix(lowerBase, "-shm") || (strings.HasSuffix(lowerBase, "-wal") && info.Size() == 0) {
			return nil
		}
		n, cerr := copyFileVerified(curPath, dstPath, info.Mode().Perm())
		if cerr != nil {
			return cerr
		}
		filesCopied++
		bytesCopied += n
		return nil
	})
	if err != nil {
		return MigrateDataDirResult{}, fmt.Errorf("copy dataDir: %w", err)
	}
	if strings.TrimSpace(bootstrapPath) != "" {
		if err := SaveBootstrapDataDir(bootstrapPath, dstAbs); err != nil {
			return MigrateDataDirResult{}, fmt.Errorf("write bootstrap pointer: %w", err)
		}
	}
	return MigrateDataDirResult{
		SourceDir:     srcAbs,
		TargetDir:     dstAbs,
		BootstrapPath: bootstrapPath,
		FilesCopied:   filesCopied,
		BytesCopied:   bytesCopied,
		RestartNeeded: true,
	}, nil
}

// CopyFullLegacyDataDir performs a strictly READ-ONLY verified copy of all user data from a legacy
// ~/.routehelm directory (including routehelm.db, non-empty routehelm.db-wal, settings.json,
// vault.key*, skills/, connectors/, backups/, nodes/, locales/) into targetDir, skipping disposable
// webview2/ and cache/ directories as well as volatile -shm index files (which SQLite safely rebuilds
// from -wal on open without cross-process corruption). It NEVER mutates or deletes anything inside legacyDir.
func CopyFullLegacyDataDir(legacyDir, targetDir string) (MigrateDataDirResult, error) {
	return MigrateDataDir(legacyDir, targetDir, "")
}

// SeedFromLegacyDirIfEmpty performs an automatic, strictly read-only one-time migration from legacy
// ~/.routehelm into a brand-new visible <DataDir> BEFORE store.Open runs, preserving DB + non-empty WAL +
// settings.json + vault.key* + skills/ + connectors/ + backups/ + nodes/.
// Strictly skipped for explicit/env/flag/portable modes so automated tests and portable installs stay isolated.
func SeedFromLegacyDirIfEmpty(paths HomePaths) (bool, error) {
	if !paths.LegacyDetected || strings.TrimSpace(paths.LegacyDir) == "" || strings.TrimSpace(paths.DataDir) == "" {
		return false, nil
	}
	if samePath(paths.DataDir, paths.LegacyDir) {
		return false, nil
	}
	switch paths.Mode {
	case "bootstrap", "install_dir", "user_dir", "dev":
	default:
		return false, nil
	}
	markerPath := filepath.Join(paths.DataDir, ".legacy_seeded")
	if _, err := os.Stat(markerPath); err == nil {
		return false, nil
	}
	// Do not overwrite an existing populated DataDir
	if st, err := os.Stat(paths.DBPath); err == nil && st.Size() > 8192 {
		return false, nil
	}
	if _, err := os.Stat(paths.SettingsPath); err == nil {
		return false, nil
	}
	// Copy DB + WAL + SHM + settings + vault key + subdirs read-only from ~/.routehelm
	if _, err := CopyFullLegacyDataDir(paths.LegacyDir, paths.DataDir); err != nil {
		return false, err
	}
	_ = os.WriteFile(markerPath, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
	return true, nil
}

func copyFileVerified(src, dst string, perm os.FileMode) (int64, error) {
	if perm == 0 {
		perm = 0o600
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	srcInfo, err := in.Stat()
	if err != nil {
		return 0, err
	}
	out, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".*.tmp")
	if err != nil {
		return 0, err
	}
	tmpPath := out.Name()
	n, err := io.Copy(out, in)
	if err != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if n != srcInfo.Size() {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("copy size mismatch for %s: copied %d, want %d", src, n, srcInfo.Size())
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	return n, nil
}

func readBootstrapConfig(path string) (BootstrapConfig, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return BootstrapConfig{}, false
	}
	var bc BootstrapConfig
	if err := json.Unmarshal(raw, &bc); err != nil {
		return BootstrapConfig{}, false
	}
	return bc, strings.TrimSpace(bc.DataDir) != ""
}

func hasLegacyRouteHelmData(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	for _, name := range []string{"routehelm.db", "settings.json"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func isDevBuildExe(exePath string) bool {
	clean := filepath.ToSlash(strings.ToLower(strings.TrimSpace(exePath)))
	if clean == "" {
		return false
	}
	if strings.Contains(clean, "/go-build") || strings.HasSuffix(clean, ".test") || strings.HasSuffix(clean, ".test.exe") {
		return true
	}
	exeDir := filepath.Dir(exePath)
	// Detect binary sitting directly in repo root or repo/bin/ next to go.mod
	for _, candidate := range []string{
		filepath.Join(exeDir, "go.mod"),
		filepath.Join(filepath.Dir(exeDir), "go.mod"),
	} {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func isProtectedSystemDir(dir string) bool {
	norm := strings.ToLower(filepath.ToSlash(filepath.Clean(dir)))
	if norm == "" || norm == "/" {
		return true
	}
	if strings.Contains(norm, ".app/contents") {
		return true
	}
	protectedSubstrings := []string{
		"/program files",
		"/program files (x86)",
		"/windows/",
		"/windows",
	}
	for _, s := range protectedSubstrings {
		if strings.Contains(norm, s) {
			return true
		}
	}
	for _, prefix := range []string{"/usr", "/opt", "/bin", "/sbin", "/system", "/applications"} {
		if norm == prefix || strings.HasPrefix(norm, prefix+"/") {
			return true
		}
	}
	return false
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".rh-write-check-*.tmp")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func isSubPath(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
