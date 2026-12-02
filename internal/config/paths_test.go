package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func clearPathEnv(t *testing.T) {
	t.Helper()
	t.Setenv(EnvRouteHelmDataDir, "")
	t.Setenv(EnvRouteHelmHome, "")
	t.Setenv(EnvRouteHelmCacheDir, "")
	t.Setenv(EnvRouteHelmBootstrapPath, "")
}

func TestResolvePathsPriorityChain(t *testing.T) {
	clearPathEnv(t)

	root := t.TempDir()
	fakeHome := filepath.Join(root, "home")
	fakeCfg := filepath.Join(root, "cfg")
	fakeCache := filepath.Join(root, "oscache")
	installDir := filepath.Join(root, "RouteHelmInstall")
	if err := os.MkdirAll(installDir, 0o700); err != nil {
		t.Fatalf("mkdir installDir: %v", err)
	}
	fakeExe := filepath.Join(installDir, "routehelm.exe")

	// Seed legacy ~/.routehelm read-only marker so LegacyDetected is verified across modes
	legacyDir := filepath.Join(fakeHome, ".routehelm")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatalf("mkdir legacyDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "settings.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}

	baseOpts := ResolveOptions{
		ExePath:       fakeExe,
		UserHomeDir:   fakeHome,
		UserConfigDir: fakeCfg,
		UserCacheDir:  fakeCache,
		BootstrapPath: filepath.Join(fakeCfg, "RouteHelm", BootstrapFileName),
	}

	// 1. First-launch writable non-protected installDir -> recommends <exeDir>/data + isolated OS CacheDir
	p1, err := ResolvePathsWithOptions(baseOpts)
	if err != nil {
		t.Fatalf("first launch writable installDir: %v", err)
	}
	if p1.Mode != "install_dir" || !p1.NeedsConfirm || p1.Portable {
		t.Fatalf("unexpected first-launch mode: %+v", p1)
	}
	if !samePath(p1.DataDir, filepath.Join(installDir, "data")) {
		t.Fatalf("expected DataDir=%q, got %q", filepath.Join(installDir, "data"), p1.DataDir)
	}
	if !samePath(p1.CacheDir, filepath.Join(fakeCache, "RouteHelm")) {
		t.Fatalf("expected isolated CacheDir=%q, got %q", filepath.Join(fakeCache, "RouteHelm"), p1.CacheDir)
	}
	if !samePath(p1.WebView2Dir, filepath.Join(fakeCache, "RouteHelm", "webview2")) {
		t.Fatalf("unexpected WebView2Dir: %q", p1.WebView2Dir)
	}
	if !p1.LegacyDetected || !samePath(p1.LegacyDir, legacyDir) {
		t.Fatalf("expected LegacyDetected=true for %q, got detected=%v dir=%q", legacyDir, p1.LegacyDetected, p1.LegacyDir)
	}
	// Never recommends hidden ~/.routehelm
	if strings.Contains(strings.ToLower(p1.DataDir), ".routehelm") {
		t.Fatalf("DataDir must never default to hidden .routehelm: %q", p1.DataDir)
	}

	// 2. bootstrap.json overrides first-launch recommendation and clears NeedsConfirm
	chosenDir := filepath.Join(root, "MyVisibleRouteHelmData")
	if err := SaveBootstrapDataDir(baseOpts.BootstrapPath, chosenDir); err != nil {
		t.Fatalf("SaveBootstrapDataDir: %v", err)
	}
	p2, err := ResolvePathsWithOptions(baseOpts)
	if err != nil {
		t.Fatalf("bootstrap resolution: %v", err)
	}
	if p2.Mode != "bootstrap" || p2.NeedsConfirm {
		t.Fatalf("expected bootstrap mode with NeedsConfirm=false, got %+v", p2)
	}
	if !samePath(p2.DataDir, chosenDir) {
		t.Fatalf("expected bootstrap DataDir=%q, got %q", chosenDir, p2.DataDir)
	}
	if !samePath(p2.FlowsDir, filepath.Join(chosenDir, "flows")) ||
		!samePath(p2.WorkspaceBinDir, filepath.Join(chosenDir, "workspace", "bin")) ||
		!samePath(p2.WorkspaceRunsDir, filepath.Join(chosenDir, "workspace", "runs")) {
		t.Fatalf("unexpected subpaths: %+v", p2)
	}

	// 3. portable.flag overrides bootstrap.json and aligns BOTH data/ and cache/ next to exe
	if err := os.WriteFile(filepath.Join(installDir, PortableFlagFileName), []byte("portable\n"), 0o600); err != nil {
		t.Fatalf("write portable.flag: %v", err)
	}
	p3, err := ResolvePathsWithOptions(baseOpts)
	if err != nil {
		t.Fatalf("portable resolution: %v", err)
	}
	if p3.Mode != "portable" || !p3.Portable || p3.NeedsConfirm {
		t.Fatalf("expected portable mode, got %+v", p3)
	}
	if !samePath(p3.DataDir, filepath.Join(installDir, "data")) || !samePath(p3.CacheDir, filepath.Join(installDir, "cache")) {
		t.Fatalf("portable paths mismatch: data=%q cache=%q", p3.DataDir, p3.CacheDir)
	}

	// 4. EnvDataDir overrides portable.flag
	envDir := filepath.Join(root, "EnvData")
	envOpts := baseOpts
	envOpts.EnvDataDir = envDir
	p4, err := ResolvePathsWithOptions(envOpts)
	if err != nil {
		t.Fatalf("env resolution: %v", err)
	}
	if p4.Mode != "env" || !samePath(p4.DataDir, envDir) {
		t.Fatalf("expected env override %q, got %+v", envDir, p4)
	}

	// 5. CLIDataDir overrides EnvDataDir and portable.flag
	cliDir := filepath.Join(root, "CLIData")
	cliOpts := envOpts
	cliOpts.CLIDataDir = cliDir
	p5, err := ResolvePathsWithOptions(cliOpts)
	if err != nil {
		t.Fatalf("cli resolution: %v", err)
	}
	if p5.Mode != "flag" || !samePath(p5.DataDir, cliDir) {
		t.Fatalf("expected CLI flag override %q, got %+v", cliDir, p5)
	}
}

func TestResolvePathsDevModeAndProtectedInstallDirFallbackToVisibleHome(t *testing.T) {
	clearPathEnv(t)

	root := t.TempDir()
	fakeHome := filepath.Join(root, "UserProfile")
	fakeCfg := filepath.Join(root, "AppDataRoaming")
	fakeCache := filepath.Join(root, "AppDataLocal")

	// Simulate Go repo bin/ build where parent directory contains go.mod
	repoDir := filepath.Join(root, "repo")
	repoBin := filepath.Join(repoDir, "bin")
	if err := os.MkdirAll(repoBin, 0o700); err != nil {
		t.Fatalf("mkdir repoBin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "go.mod"), []byte("module routehelm\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	pDev, err := ResolvePathsWithOptions(ResolveOptions{
		ExePath:       filepath.Join(repoBin, "routehelm.exe"),
		UserHomeDir:   fakeHome,
		UserConfigDir: fakeCfg,
		UserCacheDir:  fakeCache,
		BootstrapPath: filepath.Join(fakeCfg, "RouteHelm", BootstrapFileName),
	})
	if err != nil {
		t.Fatalf("dev mode resolve: %v", err)
	}
	if pDev.Mode != "dev" {
		t.Fatalf("expected dev mode when exe is under repo go.mod, got %+v", pDev)
	}
	expectedVisible := filepath.Join(fakeHome, "RouteHelm")
	if !samePath(pDev.DataDir, expectedVisible) {
		t.Fatalf("dev mode must fall back to visible %q (not repo bin/data), got %q", expectedVisible, pDev.DataDir)
	}
	if strings.Contains(pDev.DataDir, ".routehelm") {
		t.Fatalf("dev mode must never fall back to hidden .routehelm: %q", pDev.DataDir)
	}

	// Simulate protected OS directory (Program Files on Windows, /usr/bin on Unix)
	protectedExe := "/usr/bin/routehelm"
	if runtime.GOOS == "windows" {
		protectedExe = `C:\Program Files\RouteHelm\routehelm.exe`
	}
	if !isProtectedSystemDir(filepath.Dir(protectedExe)) {
		t.Fatalf("expected %q to be classified as protected system dir", filepath.Dir(protectedExe))
	}
	pProt, err := ResolvePathsWithOptions(ResolveOptions{
		ExePath:       protectedExe,
		UserHomeDir:   fakeHome,
		UserConfigDir: fakeCfg,
		UserCacheDir:  fakeCache,
		BootstrapPath: filepath.Join(fakeCfg, "RouteHelm", BootstrapFileName),
	})
	if err != nil {
		t.Fatalf("protected dir resolve: %v", err)
	}
	if pProt.Mode != "user_dir" || !samePath(pProt.DataDir, expectedVisible) {
		t.Fatalf("protected install dir must fall back to visible ~/RouteHelm, got %+v", pProt)
	}
}

func TestEnsureDirsAndMigrateDataDir(t *testing.T) {
	clearPathEnv(t)

	root := t.TempDir()
	srcRoot := filepath.Join(root, "src")
	dstRoot := filepath.Join(root, "dst")
	bootstrapPath := filepath.Join(root, "cfg", "RouteHelm", BootstrapFileName)

	srcPaths, err := ResolveHomePathsAt(srcRoot)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	if err := srcPaths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	// Verify Flow v2 subdirectories exist
	for _, d := range []string{
		srcPaths.FlowsDir,
		srcPaths.SkillsDir,
		srcPaths.WorkspaceBinDir,
		srcPaths.WorkspaceRunsDir,
		srcPaths.WebView2Dir,
	} {
		st, err := os.Stat(d)
		if err != nil || !st.IsDir() {
			t.Fatalf("expected dir %q to exist: err=%v", d, err)
		}
	}

	// Seed user files + disposable cache/webview2 noise
	if err := os.WriteFile(srcPaths.SettingsPath, []byte(`{"locale":"zh-CN"}`), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	flowYAML := filepath.Join(srcPaths.FlowsDir, "vps-proxy-suite", "flow.yaml")
	if err := os.MkdirAll(filepath.Dir(flowYAML), 0o700); err != nil {
		t.Fatalf("mkdir flow dir: %v", err)
	}
	if err := os.WriteFile(flowYAML, []byte("slug: vps-proxy-suite\n"), 0o600); err != nil {
		t.Fatalf("write flow.yaml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcPaths.WebView2Dir, "lockfile"), []byte("disposable"), 0o600); err != nil {
		t.Fatalf("write webview2 lockfile: %v", err)
	}

	// Guard against migrating into a nested child directory
	if _, err := MigrateDataDir(srcRoot, filepath.Join(srcRoot, "nested"), bootstrapPath); err == nil {
		t.Fatalf("expected nested target migration to fail")
	}

	res, err := MigrateDataDir(srcRoot, dstRoot, bootstrapPath)
	if err != nil {
		t.Fatalf("MigrateDataDir: %v", err)
	}
	if res.FilesCopied < 2 || !res.RestartNeeded {
		t.Fatalf("unexpected migration result: %+v", res)
	}

	// User files copied cleanly
	rawFlow, err := os.ReadFile(filepath.Join(dstRoot, "flows", "vps-proxy-suite", "flow.yaml"))
	if err != nil || string(rawFlow) != "slug: vps-proxy-suite\n" {
		t.Fatalf("migrated flow.yaml mismatch: %q err=%v", string(rawFlow), err)
	}
	// Disposable cache/webview2 MUST NOT be copied into target DataDir
	if _, err := os.Stat(filepath.Join(dstRoot, "cache")); !os.IsNotExist(err) {
		t.Fatalf("disposable cache dir must be skipped during DataDir migration")
	}
	// bootstrap.json points to dstRoot
	resolved, err := ResolvePathsWithOptions(ResolveOptions{
		ExePath:       filepath.Join(root, "app", "routehelm.exe"),
		UserHomeDir:   filepath.Join(root, "home"),
		UserConfigDir: filepath.Join(root, "cfg"),
		UserCacheDir:  filepath.Join(root, "oscache"),
		BootstrapPath: bootstrapPath,
	})
	if err != nil {
		t.Fatalf("ResolvePathsWithOptions after migration: %v", err)
	}
	if resolved.Mode != "bootstrap" || !samePath(resolved.DataDir, dstRoot) {
		t.Fatalf("expected bootstrap to resolve migrated dstRoot %q, got %+v", dstRoot, resolved)
	}
}

func TestBootstrapIsolationFallbackAndReadOnlyLegacySeed(t *testing.T) {
	clearPathEnv(t)

	root := t.TempDir()
	fakeHome := filepath.Join(root, "home")
	fakeCfg := filepath.Join(root, "AppDataRoaming")
	fakeCache := filepath.Join(root, "AppDataLocal")
	osBootstrap := filepath.Join(fakeCfg, "RouteHelm", BootstrapFileName)

	// 1. CLI --data-dir and EnvDataDir MUST isolate BootstrapPath inside the override dir (never OS %APPDATA%)
	cliDir := filepath.Join(root, "cli-isolated")
	pCLI, err := ResolvePathsWithOptions(ResolveOptions{
		CLIDataDir:    cliDir,
		UserHomeDir:   fakeHome,
		UserConfigDir: fakeCfg,
		UserCacheDir:  fakeCache,
	})
	if err != nil {
		t.Fatalf("CLI override resolve: %v", err)
	}
	if samePath(pCLI.BootstrapPath, osBootstrap) || !samePath(pCLI.BootstrapPath, filepath.Join(cliDir, BootstrapFileName)) {
		t.Fatalf("CLI override leaked OS BootstrapPath: got %q, want %q", pCLI.BootstrapPath, filepath.Join(cliDir, BootstrapFileName))
	}

	envDir := filepath.Join(root, "env-isolated")
	pEnv, err := ResolvePathsWithOptions(ResolveOptions{
		EnvDataDir:    envDir,
		UserHomeDir:   fakeHome,
		UserConfigDir: fakeCfg,
		UserCacheDir:  fakeCache,
	})
	if err != nil {
		t.Fatalf("Env override resolve: %v", err)
	}
	if samePath(pEnv.BootstrapPath, osBootstrap) || !samePath(pEnv.BootstrapPath, filepath.Join(envDir, BootstrapFileName)) {
		t.Fatalf("Env override leaked OS BootstrapPath: got %q, want %q", pEnv.BootstrapPath, filepath.Join(envDir, BootstrapFileName))
	}

	// 2. Deleted/non-existent directory in bootstrap.json gracefully falls back instead of failing or sticking
	missingDir := filepath.Join(root, "deleted-data-dir")
	if err := SaveBootstrapDataDir(osBootstrap, missingDir); err != nil {
		t.Fatalf("SaveBootstrapDataDir: %v", err)
	}
	if err := os.RemoveAll(missingDir); err != nil {
		t.Fatalf("RemoveAll missingDir: %v", err)
	}
	pFallback, err := ResolvePathsWithOptions(ResolveOptions{
		ExePath:       filepath.Join(root, "repo", "bin", "routehelm.exe"),
		UserHomeDir:   fakeHome,
		UserConfigDir: fakeCfg,
		UserCacheDir:  fakeCache,
		BootstrapPath: osBootstrap,
	})
	if err != nil {
		t.Fatalf("non-existent bootstrap fallback: %v", err)
	}
	if pFallback.Mode == "bootstrap" || samePath(pFallback.DataDir, missingDir) {
		t.Fatalf("expected non-existent bootstrap target to fall back, got %+v", pFallback)
	}

	// 3. SeedFromLegacyDirIfEmpty copies DB + non-empty WAL + settings + vault key read-only without mutating legacyDir
	legacyDir := filepath.Join(fakeHome, ".routehelm")
	if err := os.MkdirAll(filepath.Join(legacyDir, "skills"), 0o700); err != nil {
		t.Fatalf("mkdir legacyDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "routehelm.db"), []byte("sqlite-main-bytes"), 0o600); err != nil {
		t.Fatalf("write legacy db: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "routehelm.db-wal"), []byte("uncommitted-wal-frames"), 0o600); err != nil {
		t.Fatalf("write legacy wal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "routehelm.db-shm"), []byte("volatile-shm"), 0o600); err != nil {
		t.Fatalf("write legacy shm: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "settings.json"), []byte(`{"locale":"zh-CN"}`), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}

	freshDataDir := filepath.Join(root, "FreshVisibleRouteHelm")
	seedPaths, err := buildHomePaths(freshDataDir, filepath.Join(fakeCache, "RouteHelm"))
	if err != nil {
		t.Fatalf("buildHomePaths: %v", err)
	}
	seedPaths.Mode = "user_dir"
	seedPaths.LegacyDir = legacyDir
	seedPaths.LegacyDetected = true

	// Must skip in flag/env/explicit/portable modes
	for _, skipMode := range []string{"flag", "env", "explicit", "portable"} {
		sp := seedPaths
		sp.Mode = skipMode
		seeded, serr := SeedFromLegacyDirIfEmpty(sp)
		if serr != nil || seeded {
			t.Fatalf("SeedFromLegacyDirIfEmpty must skip mode=%q, got seeded=%v err=%v", skipMode, seeded, serr)
		}
	}

	// Seeds once in user_dir mode, preserving DB + non-empty WAL + settings while omitting volatile -shm
	seeded, err := SeedFromLegacyDirIfEmpty(seedPaths)
	if err != nil || !seeded {
		t.Fatalf("SeedFromLegacyDirIfEmpty user_dir: seeded=%v err=%v", seeded, err)
	}
	if gotWAL, rerr := os.ReadFile(filepath.Join(freshDataDir, "routehelm.db-wal")); rerr != nil || string(gotWAL) != "uncommitted-wal-frames" {
		t.Fatalf("non-empty -wal must be preserved during read-only legacy seed: got=%q err=%v", string(gotWAL), rerr)
	}
	if _, serr := os.Stat(filepath.Join(freshDataDir, "routehelm.db-shm")); !os.IsNotExist(serr) {
		t.Fatalf("volatile -shm sidecar must be omitted so SQLite safely rebuilds WAL index on open")
	}
	if _, serr := os.Stat(filepath.Join(freshDataDir, ".legacy_seeded")); serr != nil {
		t.Fatalf("expected .legacy_seeded marker: %v", serr)
	}
	// Legacy source directory MUST remain untouched (read-only guarantee)
	if rawLegacy, rerr := os.ReadFile(filepath.Join(legacyDir, "routehelm.db-wal")); rerr != nil || string(rawLegacy) != "uncommitted-wal-frames" {
		t.Fatalf("legacyDir must never be mutated: got=%q err=%v", string(rawLegacy), rerr)
	}
	// Second invocation MUST be a no-op (idempotent marker guard)
	if seededAgain, serr := SeedFromLegacyDirIfEmpty(seedPaths); serr != nil || seededAgain {
		t.Fatalf("second SeedFromLegacyDirIfEmpty must be no-op: seeded=%v err=%v", seededAgain, serr)
	}
}
