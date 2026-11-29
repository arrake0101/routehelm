package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/releaseserver"
	"routehelm/internal/vault"
)

type testEnv struct {
	paths     config.HomePaths
	store     *store.Store
	vault     *vault.Vault
	cfg       *config.Manager
	srv       *releaseserver.Server
	mgr       *Manager
	mu        sync.Mutex
	events    []StatusDTO
	logs      []string
	guard     RestartGuardStatus
	termCalls atomic.Int32
	applyErr  error
	applied   atomic.Int32
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		_ = st.Close()
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(paths.SettingsPath)
	if err != nil {
		_ = st.Close()
		t.Fatalf("config.NewManager: %v", err)
	}
	srv, err := releaseserver.NewServer()
	if err != nil {
		_ = st.Close()
		t.Fatalf("releaseserver.NewServer: %v", err)
	}

	t.Setenv("ROUTEHELM_UPDATER_URL", srv.ReleasesURL())
	t.Setenv("ROUTEHELM_UPDATER_PUBKEY", srv.PubKeyHex())
	t.Setenv("ROUTEHELM_APP_VERSION", "1.0.0")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")

	env := &testEnv{
		paths: paths,
		store: st,
		vault: v,
		cfg:   cfgMgr,
		srv:   srv,
		guard: RestartGuardStatus{Allowed: true},
	}

	mgr := NewManager(ManagerConfig{
		Paths:             paths,
		Store:             st,
		Vault:             v,
		Config:            cfgMgr,
		HTTPTimeout:       15 * time.Second,
		GuardPollInterval: 25 * time.Millisecond,
		Emit: func(event string, data any) {
			if event == "updater:event" {
				if stDTO, ok := data.(StatusDTO); ok {
					env.mu.Lock()
					env.events = append(env.events, stDTO)
					env.mu.Unlock()
				}
			}
		},
		Log: func(cat, level, source, msg string, _ map[string]any) {
			env.mu.Lock()
			env.logs = append(env.logs, cat+":"+level+":"+source+":"+msg)
			env.mu.Unlock()
		},
		InspectGuard: func(_ context.Context) RestartGuardStatus {
			env.mu.Lock()
			defer env.mu.Unlock()
			return env.guard
		},
		TerminateTasks: func(_ context.Context) error {
			env.termCalls.Add(1)
			env.mu.Lock()
			env.guard = RestartGuardStatus{Allowed: true}
			env.mu.Unlock()
			return nil
		},
		ApplyHook: func(_ context.Context, _ string, _ Manifest) error {
			env.applied.Add(1)
			env.mu.Lock()
			err := env.applyErr
			env.mu.Unlock()
			return err
		},
	})
	env.mgr = mgr

	t.Cleanup(func() {
		_ = mgr.Close()
		_ = srv.Close()
		_ = st.Close()
	})
	return env
}

func approveUpdaterPatch(t *testing.T, cfg *config.Manager, ops ...config.PatchOp) {
	t.Helper()
	out, err := cfg.Patch(config.PatchRequest{Caller: "user", Ops: ops})
	if !errors.Is(err, config.ErrHITLRequired) || out.HITLCard == nil {
		t.Fatalf("expected ErrHITLRequired for %+v, got (%v, %+v)", ops, err, out)
	}
	if _, err := cfg.ApprovePatch(out.HITLCard.Token); err != nil {
		t.Fatalf("ApprovePatch: %v", err)
	}
}

func TestUpdaterNotifyOnlyDefaultAndCheckInterval(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// T1-F19-01: Default notify-only MUST NOT download asset
	st, err := env.mgr.CheckNow(ctx)
	if err != nil {
		t.Fatalf("CheckNow: %v", err)
	}
	if !st.UpdateAvailable || st.LatestVersion != "v2.1.0" || st.Verified || st.State != "available" {
		t.Fatalf("unexpected status after notify-only check: %+v", st)
	}
	if st.LastCheckedAt == "" {
		t.Fatalf("expected lastCheckedAt populated")
	}

	reqs := env.srv.Requests()
	if len(reqs) != 1 || !strings.HasSuffix(reqs[0].Path, "/manifest.json") {
		t.Fatalf("expected exactly 1 manifest request and 0 asset requests, got %+v", reqs)
	}

	// T1-F19-02: manual checkInterval suppresses automatic startup check on restart
	approveUpdaterPatch(t, env.cfg, config.PatchOp{Path: "updater.checkInterval", Value: "manual"})
	env.srv.ClearRequests()
	mgr2 := NewManager(ManagerConfig{
		Paths:  env.paths,
		Store:  env.store,
		Vault:  env.vault,
		Config: env.cfg,
	})
	defer mgr2.Close()
	mgr2.StartScheduleLoop()
	time.Sleep(120 * time.Millisecond)
	if len(env.srv.Requests()) != 0 {
		t.Fatalf("expected 0 requests on startup when checkInterval=manual, got %+v", env.srv.Requests())
	}
	// LastCheckedAt survived restart in app_kv without dirtying settings.json
	if mgr2.GetStatus().LastCheckedAt == "" {
		t.Fatalf("expected lastCheckedAt hydrated from app_kv")
	}
}

func TestUpdaterChannelsAutoDownloadAndSkipVersion(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// T1-F19-05: Skip v2.1.0, then re-notify on v2.1.1, then Install on Quit
	st, err := env.mgr.CheckNow(ctx)
	if err != nil || !st.UpdateAvailable {
		t.Fatalf("CheckNow: %v %+v", err, st)
	}
	st, err = env.mgr.SkipVersion("v2.1.0")
	if err != nil {
		t.Fatalf("SkipVersion: %v", err)
	}
	if !st.Skipped || st.UpdateAvailable {
		t.Fatalf("expected v2.1.0 skipped and UpdateAvailable=false, got %+v", st)
	}
	st, err = env.mgr.CheckNow(ctx)
	if err != nil || st.UpdateAvailable {
		t.Fatalf("re-checking skipped v2.1.0 should suppress notification: %+v", st)
	}

	// Advertise v2.1.1 -> notification re-appears
	env.srv.SetChannelVersion("stable", "v2.1.1")
	st, err = env.mgr.CheckNow(ctx)
	if err != nil || !st.UpdateAvailable || st.LatestVersion != "v2.1.1" || st.Skipped {
		t.Fatalf("expected v2.1.1 to re-notify, got %+v", st)
	}

	// T1-F19-03: Switch to beta channel (HITL protected) -> v2.2.0-beta.1
	approveUpdaterPatch(t, env.cfg, config.PatchOp{Path: "updater.channel", Value: "beta"})
	env.mgr.OnSettingsUpdated()
	st, err = env.mgr.CheckNow(ctx)
	if err != nil || st.LatestVersion != "v2.2.0-beta.1" || st.Channel != "beta" {
		t.Fatalf("expected beta v2.2.0-beta.1, got %v %+v", err, st)
	}

	// T1-F19-04: Enable auto-download (HITL protected) -> automatically downloads & verifies
	approveUpdaterPatch(t, env.cfg, config.PatchOp{Path: "updater.downloadPolicy", Value: "auto-download"})
	env.mgr.OnSettingsUpdated()
	st, err = env.mgr.CheckNow(ctx)
	if err != nil {
		t.Fatalf("CheckNow auto-download: %v", err)
	}
	if !st.Verified || st.VerifyStatus != "pass" || st.State != "staged" || st.StagedPath == "" {
		t.Fatalf("expected verified staged beta update, got %+v", st)
	}

	// Install on Quit persistence + ApplyStagedOnQuit execution
	st, err = env.mgr.SetInstallOnQuit(true)
	if err != nil || !st.InstallOnQuit {
		t.Fatalf("SetInstallOnQuit: %v %+v", err, st)
	}
	if err := env.mgr.ApplyStagedOnQuit(ctx); err != nil {
		t.Fatalf("ApplyStagedOnQuit: %v", err)
	}
	if env.applied.Load() != 1 {
		t.Fatalf("expected ApplyHook called once on quit, got %d", env.applied.Load())
	}
}

func TestUpdaterNegativeChecksAndCryptoRejections(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// T2-F19-01: malformed_manifest
	env.srv.SetMode(releaseserver.ModeMalformedManifest)
	st, err := env.mgr.CheckNow(ctx)
	if !errors.Is(err, ErrInvalidManifest) || st.UpdateAvailable || st.State != "error" {
		t.Fatalf("expected ErrInvalidManifest, got (%v, %+v)", err, st)
	}

	// T2-F19-01: missing_sig
	env.srv.SetMode(releaseserver.ModeMissingSig)
	st, err = env.mgr.CheckNow(ctx)
	if !errors.Is(err, ErrMissingSignature) || st.UpdateAvailable || st.State != "error" {
		t.Fatalf("expected ErrMissingSignature, got (%v, %+v)", err, st)
	}

	// T2-F19-02: downgrade_version & same version
	env.srv.SetMode(releaseserver.ModeDowngradeVersion)
	st, err = env.mgr.CheckNow(ctx)
	if err != nil || st.UpdateAvailable || st.State != "up_to_date" {
		t.Fatalf("expected up_to_date on downgrade, got (%v, %+v)", err, st)
	}
	env.srv.SetMode(releaseserver.ModeNormal)
	t.Setenv("ROUTEHELM_APP_VERSION", "v2.1.0")
	st, err = env.mgr.CheckNow(ctx)
	if err != nil || st.UpdateAvailable || st.State != "up_to_date" {
		t.Fatalf("expected up_to_date on same version, got (%v, %+v)", err, st)
	}
	t.Setenv("ROUTEHELM_APP_VERSION", "1.0.0")

	// T2-F19-03: http_503 and network_timeout
	env.srv.SetMode(releaseserver.ModeHTTP503)
	if _, err := env.mgr.CheckNow(ctx); err == nil {
		t.Fatalf("expected error on http_503")
	}
	env.srv.SetMode(releaseserver.ModeNetworkTimeout)
	tCtx, tCancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, tErr := env.mgr.CheckNow(tCtx)
	tCancel()
	if tErr == nil {
		t.Fatalf("expected error on network_timeout")
	}

	// T2-F20-01: tampered_sha256 MUST discard partial/staged file and forbid install
	env.srv.SetMode(releaseserver.ModeTamperedSHA256)
	if _, err := env.mgr.CheckNow(ctx); err != nil {
		t.Fatalf("CheckNow: %v", err)
	}
	st, err = env.mgr.StartDownload(ctx)
	if !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch, got %v", err)
	}
	if st.Verified || st.VerifyStatus != "fail" || st.StagedPath != "" {
		t.Fatalf("expected failed verification and empty StagedPath, got %+v", st)
	}
	stagingDir := filepath.Join(env.paths.HomeDir, "updates", "staging", "v2.1.0")
	if entries, _ := os.ReadDir(stagingDir); len(entries) != 0 {
		t.Fatalf("expected tampered artifact deleted from staging dir, found %v", entries)
	}

	// T2-F20-02: tampered_ed25519_sig MUST discard file even when SHA-256 matches
	env.srv.SetMode(releaseserver.ModeTamperedEd25519Sig)
	if _, err := env.mgr.CheckNow(ctx); err != nil {
		t.Fatalf("CheckNow: %v", err)
	}
	st, err = env.mgr.StartDownload(ctx)
	if !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected ErrSignatureInvalid, got %v", err)
	}
	if st.Verified || st.VerifyStatus != "fail" || st.StagedPath != "" {
		t.Fatalf("expected failed Ed25519 verification, got %+v", st)
	}
	if entries, _ := os.ReadDir(stagingDir); len(entries) != 0 {
		t.Fatalf("expected Ed25519-failed artifact deleted from staging dir, found %v", entries)
	}
}

func TestUpdaterMirrorProxyRangeResumeAndCancel(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// T1-F20-02: system proxy with loopback HTTP_PROXY -> viaProxy: true
	t.Setenv("HTTP_PROXY", env.srv.ProxyURL())
	env.srv.ClearRequests()
	if _, err := env.mgr.CheckNow(ctx); err != nil {
		t.Fatalf("CheckNow via HTTP_PROXY: %v", err)
	}
	st, err := env.mgr.StartDownload(ctx)
	if err != nil || !st.Verified {
		t.Fatalf("StartDownload via HTTP_PROXY: %v %+v", err, st)
	}
	reqs := env.srv.Requests()
	if len(reqs) < 2 {
		t.Fatalf("expected manifest + asset requests, got %+v", reqs)
	}
	for _, r := range reqs {
		if !r.ViaProxy {
			t.Fatalf("expected ViaProxy=true for request %+v", r)
		}
	}
	t.Setenv("HTTP_PROXY", "")

	// Clean staged file for next download test
	_ = os.RemoveAll(filepath.Join(env.paths.HomeDir, "updates"))

	// T1-F20-01: custom mirrorUrl (HITL protected)
	approveUpdaterPatch(t, env.cfg,
		config.PatchOp{Path: "updater.proxyMode", Value: "direct"},
		config.PatchOp{Path: "updater.mirrorUrl", Value: env.srv.MirrorURL()},
	)
	env.mgr.OnSettingsUpdated()
	env.srv.ClearRequests()
	if _, err := env.mgr.CheckNow(ctx); err != nil {
		t.Fatalf("CheckNow mirror: %v", err)
	}
	st, err = env.mgr.StartDownload(ctx)
	if err != nil || !st.Verified {
		t.Fatalf("StartDownload mirror: %v %+v", err, st)
	}
	for _, r := range env.srv.Requests() {
		if !strings.HasPrefix(r.Path, "/mirror/") || r.ViaProxy {
			t.Fatalf("expected direct /mirror/ request, got %+v", r)
		}
	}

	// T1-F20-03: mid_stream_abort + Range 206 resume
	_ = os.RemoveAll(filepath.Join(env.paths.HomeDir, "updates"))
	approveUpdaterPatch(t, env.cfg, config.PatchOp{Path: "updater.mirrorUrl", Value: ""})
	env.mgr.OnSettingsUpdated()
	env.srv.SetMode(releaseserver.ModeMidStreamAbort)
	env.srv.ClearRequests()

	if _, err := env.mgr.CheckNow(ctx); err != nil {
		t.Fatalf("CheckNow: %v", err)
	}
	if _, err := env.mgr.StartDownload(ctx); err == nil {
		t.Fatalf("expected first download to fail mid-stream")
	}
	// Second download MUST resume using Range: bytes=131072-
	st, err = env.mgr.StartDownload(ctx)
	if err != nil || !st.Verified || st.VerifyStatus != "pass" {
		t.Fatalf("resumed StartDownload failed: %v %+v", err, st)
	}
	saw206 := false
	for _, r := range env.srv.Requests() {
		if r.StatusCode == 206 && strings.HasPrefix(r.RangeHeader, "bytes=131072-") {
			saw206 = true
		}
	}
	if !saw206 {
		t.Fatalf("expected 206 Partial Content Range resume request, got %+v", env.srv.Requests())
	}

	// T2-F20-05: Download cancellation mid-flight cleans partial staging
	_ = os.RemoveAll(filepath.Join(env.paths.HomeDir, "updates"))
	env.srv.SetMode(releaseserver.ModeNormal)
	env.srv.SetThrottle(40 * time.Millisecond)
	defer env.srv.SetThrottle(0)

	done := make(chan error, 1)
	go func() {
		_, derr := env.mgr.StartDownload(ctx)
		done <- derr
	}()
	time.Sleep(100 * time.Millisecond)
	env.mgr.CancelDownload()
	derr := <-done
	if !errors.Is(derr, ErrDownloadCanceled) {
		t.Fatalf("expected ErrDownloadCanceled, got %v", derr)
	}
	cur := env.mgr.GetStatus()
	if cur.Verified || cur.StagedPath != "" || cur.State != "available" {
		t.Fatalf("expected clean available state after cancel, got %+v", cur)
	}
}

func TestUpdaterAntiKillGuardAndSnapshotRollback(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// Seed a host and vault secret in DB before upgrade
	cred, err := env.vault.Store(ctx, vault.ScopeSSH, "Prod Host", vault.KindSSHPassword, vault.SecretPayload{Secret: "OriginalPass#2026"})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	if err := env.store.UpsertHost(ctx, store.HostRecord{
		ID:      "host-1",
		Name:    "JP-Tokyo-01",
		Host:    "127.0.0.1",
		Port:    2222,
		CredRef: cred.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	if _, err := env.mgr.CheckNow(ctx); err != nil {
		t.Fatalf("CheckNow: %v", err)
	}
	if _, err := env.mgr.StartDownload(ctx); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}

	// T2-F20-03: Block when SSH + pending HITL active
	env.mu.Lock()
	env.guard = RestartGuardStatus{
		Allowed: false,
		Reasons: []string{"1 active SSH PTY session(s)", "1 pending Agent HITL approval(s)"},
		Counts: ActiveTaskCounts{
			SSHSessions:   1,
			PendingHITL:   1,
			TotalBlocking: 2,
		},
	}
	env.mu.Unlock()

	st, err := env.mgr.PrepareInstall(ctx, "")
	if !errors.Is(err, ErrGuardBlocked) || st.State != "waiting_guard" || env.applied.Load() != 0 {
		t.Fatalf("expected ErrGuardBlocked without restarting, got (%v, %+v)", err, st)
	}

	// Choice 2: install_on_quit keeps tasks alive and sets installOnQuit=true
	st, err = env.mgr.PrepareInstall(ctx, GuardInstallOnQuit)
	if err != nil || !st.InstallOnQuit || env.applied.Load() != 0 {
		t.Fatalf("GuardInstallOnQuit failed: %v %+v", err, st)
	}

	// Choice 1: wait_completion auto-proceeds ONLY when tasks drop to 0
	st, err = env.mgr.PrepareInstall(ctx, GuardWaitCompletion)
	if err != nil || st.State != "waiting_guard" || env.applied.Load() != 0 {
		t.Fatalf("GuardWaitCompletion should wait while tasks active: %v %+v", err, st)
	}
	time.Sleep(80 * time.Millisecond)
	if env.applied.Load() != 0 {
		t.Fatalf("must not apply while guard is still blocked")
	}

	// Clear active tasks -> watcher automatically creates snapshot and applies
	env.mu.Lock()
	env.guard = RestartGuardStatus{Allowed: true}
	env.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if env.applied.Load() == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if env.applied.Load() != 1 {
		t.Fatalf("expected wait_completion watcher to auto-proceed once blockers cleared")
	}

	// T1-F20-05: Verify snapshot exists in backups/
	snaps, err := env.mgr.ListSnapshots()
	if err != nil || len(snaps) == 0 {
		t.Fatalf("expected snapshot in backups/, got (%v, %+v)", err, snaps)
	}
	snapID := snaps[0].ID

	// Mutate settings and DB after snapshot, then test Choice 3 + Rollback (T2-F20-06)
	if _, err := env.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "ui.locale", Value: "en-US"}},
	}); err != nil {
		t.Fatalf("Patch ui.locale: %v", err)
	}
	if err := env.store.DeleteHost(ctx, "host-1"); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}

	// Rollback restores settings.json + routehelm.db + Vault DB handle
	if _, err := env.mgr.RollbackSnapshot(ctx, snapID); err != nil {
		t.Fatalf("RollbackSnapshot: %v", err)
	}
	if gotLoc := env.cfg.Get().UI.Locale; gotLoc != "zh-CN" {
		t.Fatalf("expected ui.locale restored to zh-CN, got %s", gotLoc)
	}
	h, err := env.store.GetHost(ctx, "host-1")
	if err != nil || h.Name != "JP-Tokyo-01" {
		t.Fatalf("expected host-1 restored from DB snapshot, got (%v, %+v)", err, h)
	}
	payload, _, err := env.vault.Resolve(ctx, cred.Ref)
	if err != nil || payload.Secret != "OriginalPass#2026" {
		t.Fatalf("expected vault secret accessible after DB rollback, got (%v, %q)", err, payload.Secret)
	}

	// Choice 3: force_snapshot_restart creates snapshot, terminates tasks, and invokes ApplyHook
	env.mu.Lock()
	env.guard = RestartGuardStatus{
		Allowed: false,
		Reasons: []string{"1 active workflow run(s)"},
		Counts:  ActiveTaskCounts{WorkflowRuns: 1, TotalBlocking: 1},
	}
	env.applyErr = errors.New("simulated post-upgrade migration failure")
	env.mu.Unlock()

	_, err = env.mgr.PrepareInstall(ctx, GuardForceSnapshotRestart)
	if err == nil || env.termCalls.Load() != 1 {
		t.Fatalf("expected force_snapshot_restart to call TerminateTasks and surface applyErr, got err=%v termCalls=%d", err, env.termCalls.Load())
	}
}

func TestUpdaterConcurrentRollbackStoreAndVaultRace(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	cred, err := env.vault.Store(ctx, vault.ScopeSSH, "Race Host", vault.KindSSHPassword, vault.SecretPayload{Secret: "RaceSecret#2026"})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	if err := env.store.UpsertHost(ctx, store.HostRecord{
		ID:      "race-host-1",
		Name:    "Race-Host-01",
		Host:    "127.0.0.1",
		Port:    2222,
		CredRef: cred.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if err := env.vault.BindReference(ctx, cred.Ref, "host", "race-host-1", "credRef"); err != nil {
		t.Fatalf("BindReference: %v", err)
	}
	if err := env.store.SetKV(ctx, "race.key", "initial"); err != nil {
		t.Fatalf("SetKV: %v", err)
	}

	snap, err := env.mgr.CreateSnapshot(ctx, CurrentAppVersion(), "race_test")
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var unexpectedErrs []error
	recordErr := func(op string, e error) {
		if e == nil {
			return
		}
		errMu.Lock()
		unexpectedErrs = append(unexpectedErrs, errors.New(op+": "+e.Error()))
		errMu.Unlock()
	}

	// Concurrent Store readers/writers
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for {
				select {
				case <-stopCh:
					return
				default:
					if _, e := env.store.ListHosts(ctx); e != nil {
						recordErr("ListHosts", e)
					}
					if e := env.store.SetKV(ctx, "race.worker", "val"); e != nil {
						recordErr("SetKV", e)
					}
					if _, e := env.store.GetKV(ctx, "race.key"); e != nil {
						recordErr("GetKV", e)
					}
					_ = worker
				}
			}
		}(i)
	}

	// Concurrent Vault readers/binders
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopCh:
					return
				default:
					p, _, e := env.vault.Resolve(ctx, cred.Ref)
					if e != nil {
						recordErr("Vault.Resolve", e)
					} else if p.Secret != "RaceSecret#2026" {
						recordErr("Vault.Resolve.Secret", errors.New("unexpected secret value"))
					}
					if _, e := env.vault.ListMeta(ctx, ""); e != nil {
						recordErr("Vault.ListMeta", e)
					}
					if e := env.vault.BindReference(ctx, cred.Ref, "host", "race-host-1", "credRef"); e != nil {
						recordErr("Vault.BindReference", e)
					}
				}
			}
		}()
	}

	// Concurrent RollbackSnapshot calls (mutating Store.db via RestoreFromFile & Vault.db via SetDB)
	for i := 0; i < 4; i++ {
		if _, e := env.mgr.RollbackSnapshot(ctx, snap.ID); e != nil {
			close(stopCh)
			wg.Wait()
			t.Fatalf("RollbackSnapshot iteration %d failed: %v", i, e)
		}
		time.Sleep(15 * time.Millisecond)
	}
	close(stopCh)
	wg.Wait()

	if len(unexpectedErrs) > 0 {
		t.Fatalf("unexpected concurrent errors during rollback: %v", unexpectedErrs[0])
	}
}

func TestUpdaterConcurrentStartDownloadCancelWaitAndCloseRace(t *testing.T) {
	// 1. Concurrent StartDownload with nil latestManifest & auto-download must download asset at most once.
	env := newTestEnv(t)
	ctx := context.Background()
	approveUpdaterPatch(t, env.cfg, config.PatchOp{Path: "updater.downloadPolicy", Value: "auto-download"})
	env.mgr.OnSettingsUpdated()
	env.srv.ClearRequests()

	var dlWG sync.WaitGroup
	errs := make([]error, 4)
	for i := 0; i < 4; i++ {
		dlWG.Add(1)
		go func(idx int) {
			defer dlWG.Done()
			_, errs[idx] = env.mgr.StartDownload(ctx)
		}(i)
	}
	dlWG.Wait()
	for idx, e := range errs {
		if e != nil {
			t.Fatalf("concurrent StartDownload[%d] failed: %v", idx, e)
		}
	}
	assetGets := 0
	for _, r := range env.srv.Requests() {
		if strings.Contains(r.Path, "/assets/") {
			assetGets++
		}
	}
	if assetGets != 1 {
		t.Fatalf("expected exactly 1 asset download under concurrent StartDownload, got %d (%+v)", assetGets, env.srv.Requests())
	}

	// 2. Switching checkInterval away from manual via OnSettingsUpdated starts schedule loop cleanly.
	approveUpdaterPatch(t, env.cfg, config.PatchOp{Path: "updater.checkInterval", Value: "manual"})
	env.mgr.OnSettingsUpdated()
	env.srv.ClearRequests()
	approveUpdaterPatch(t, env.cfg, config.PatchOp{Path: "updater.checkInterval", Value: "startup"})
	env.mgr.OnSettingsUpdated()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(env.srv.Requests()) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(env.srv.Requests()) == 0 {
		t.Fatalf("expected OnSettingsUpdated switching manual -> startup to trigger schedule check")
	}

	// 3. Concurrent wait_completion + CancelWait + CheckNow + Close must not race or invoke ApplyHook after cancel/close.
	env.mu.Lock()
	env.guard = RestartGuardStatus{
		Allowed: false,
		Reasons: []string{"1 active SSH session"},
		Counts:  ActiveTaskCounts{SSHSessions: 1, TotalBlocking: 1},
	}
	env.mu.Unlock()
	if _, err := env.mgr.PrepareInstall(ctx, GuardWaitCompletion); err != nil {
		t.Fatalf("PrepareInstall(wait_completion): %v", err)
	}

	var opsWG sync.WaitGroup
	opsWG.Add(3)
	go func() {
		defer opsWG.Done()
		env.mgr.CancelWait()
	}()
	go func() {
		defer opsWG.Done()
		_, _ = env.mgr.CheckManifestOnly(ctx)
	}()
	go func() {
		defer opsWG.Done()
		env.mu.Lock()
		env.guard = RestartGuardStatus{Allowed: true}
		env.mu.Unlock()
		_ = env.mgr.Close()
	}()
	opsWG.Wait()
	_ = env.mgr.Close()

	if env.applied.Load() != 0 {
		t.Fatalf("expected ApplyHook not called after concurrent CancelWait + Close, got %d", env.applied.Load())
	}
}

func TestUpdaterConcurrentRollbackAndSettingsWritesRace(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	snap, err := env.mgr.CreateSnapshot(ctx, CurrentAppVersion(), "concurrent_rollback_stress")
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	// Phase A: 4 goroutines calling RollbackSnapshot concurrently (4x5 = 20 calls)
	var rbWG sync.WaitGroup
	rbErrs := make(chan error, 20)
	for w := 0; w < 4; w++ {
		rbWG.Add(1)
		go func(worker int) {
			defer rbWG.Done()
			for iter := 0; iter < 5; iter++ {
				if _, e := env.mgr.RollbackSnapshot(ctx, snap.ID); e != nil {
					rbErrs <- fmt.Errorf("worker=%d iter=%d: %w", worker, iter, e)
					return
				}
			}
		}(w)
	}
	rbWG.Wait()
	close(rbErrs)
	for e := range rbErrs {
		t.Fatalf("concurrent RollbackSnapshot failed: %v", e)
	}

	// Phase B: RollbackSnapshot + CreateSnapshot concurrent with 4 settings-writing goroutines
	var mixWG sync.WaitGroup
	mixErrs := make(chan error, 40)
	for w := 0; w < 2; w++ {
		mixWG.Add(1)
		go func(worker int) {
			defer mixWG.Done()
			for iter := 0; iter < 5; iter++ {
				if _, e := env.mgr.RollbackSnapshot(ctx, snap.ID); e != nil {
					mixErrs <- fmt.Errorf("rollback worker=%d iter=%d: %w", worker, iter, e)
					return
				}
				if iter%2 == 0 {
					if _, e := env.mgr.CreateSnapshot(ctx, CurrentAppVersion(), "concurrent_snap"); e != nil {
						mixErrs <- fmt.Errorf("createSnapshot worker=%d iter=%d: %w", worker, iter, e)
						return
					}
				}
			}
		}(w)
	}
	for w := 0; w < 4; w++ {
		mixWG.Add(1)
		go func(worker int) {
			defer mixWG.Done()
			for iter := 0; iter < 8; iter++ {
				if _, e := env.cfg.Patch(config.PatchRequest{
					Caller: "user",
					Ops:    []config.PatchOp{{Path: "ui.railExpanded", Value: (worker+iter)%2 == 0}},
				}); e != nil {
					mixErrs <- fmt.Errorf("patch worker=%d iter=%d: %w", worker, iter, e)
					return
				}
			}
		}(w)
	}
	mixWG.Wait()
	close(mixErrs)
	for e := range mixErrs {
		t.Fatalf("concurrent RollbackSnapshot + Patch failed: %v", e)
	}
}

func TestUpdaterExecuteApplyCanceledCtxSkipsApplyHook(t *testing.T) {
	env := newTestEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	stagedPath := filepath.Join(env.paths.HomeDir, "updates", "staging", "v2.1.0", "update.bin")
	if err := os.MkdirAll(filepath.Dir(stagedPath), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(stagedPath, []byte("payload"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	_, err := env.mgr.executeApplyWithSnapshot(ctx, stagedPath, Manifest{Version: "v2.1.0", Channel: "stable"}, "pre_upgrade_wait_complete")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if env.applied.Load() != 0 {
		t.Fatalf("expected ApplyHook not called on canceled ctx, got %d", env.applied.Load())
	}
}

func TestUpdaterRollbackSnapshotNilConfigWithEmit(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	snap, err := env.mgr.CreateSnapshot(ctx, CurrentAppVersion(), "nil_cfg_emit")
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	var mu sync.Mutex
	emitted := make([]string, 0, 4)
	nilCfgMgr := NewManager(ManagerConfig{
		Paths: env.paths,
		Store: env.store,
		Vault: env.vault,
		Emit: func(event string, _ any) {
			mu.Lock()
			emitted = append(emitted, event)
			mu.Unlock()
		},
	})
	defer func() { _ = nilCfgMgr.Close() }()

	got, err := nilCfgMgr.RollbackSnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatalf("RollbackSnapshot with nil Config: %v", err)
	}
	if got.ID != snap.ID {
		t.Fatalf("expected snapshot %s, got %s", snap.ID, got.ID)
	}

	mu.Lock()
	defer mu.Unlock()
	hasVault := false
	hasSettings := false
	for _, ev := range emitted {
		if ev == "vault:updated" {
			hasVault = true
		}
		if ev == "settings:updated" {
			hasSettings = true
		}
	}
	if !hasVault {
		t.Fatalf("expected vault:updated event, got %v", emitted)
	}
	if hasSettings {
		t.Fatalf("did not expect settings:updated event when Config is nil, got %v", emitted)
	}
}

func TestUpdaterPostUnlockCancelWaitClearsPendingChoice(t *testing.T) {
	env := newTestEnv(t)

	// 1. Direct CancelWait after State moved past waiting_guard clears GuardWaitCompletion
	env.mgr.mu.Lock()
	env.mgr.status.State = "ready_to_restart"
	env.mgr.status.PendingChoice = string(GuardWaitCompletion)
	env.mgr.mu.Unlock()

	st := env.mgr.CancelWait()
	if st.PendingChoice != "" {
		t.Fatalf("expected PendingChoice cleared on CancelWait, got %q", st.PendingChoice)
	}

	// 2. CancelWait must NOT clobber GuardInstallOnQuit
	env.mgr.mu.Lock()
	env.mgr.status.State = "staged"
	env.mgr.status.PendingChoice = string(GuardInstallOnQuit)
	env.mgr.mu.Unlock()

	st = env.mgr.CancelWait()
	if st.PendingChoice != string(GuardInstallOnQuit) {
		t.Fatalf("expected GuardInstallOnQuit preserved, got %q", st.PendingChoice)
	}

	// 3. Post-unlock ctx cancellation in applyStagedArtifact restores staged & clears GuardWaitCompletion
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	t.Setenv("ROUTEHELM_UPDATER_PUBKEY", hex.EncodeToString(pub))
	stagedPath := filepath.Join(env.paths.HomeDir, "updates", "staging", "v2.1.0", "update.bin")
	if err := os.MkdirAll(filepath.Dir(stagedPath), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	payloadBytes := []byte("payload")
	if err := os.WriteFile(stagedPath, payloadBytes, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	sum := sha256.Sum256(payloadBytes)
	shaHex := hex.EncodeToString(sum[:])
	plat := runtime.GOOS + "/" + runtime.GOARCH
	sigHex := hex.EncodeToString(ed25519.Sign(priv, CanonicalAssetMessage("stable", "v2.1.0", plat, int64(len(payloadBytes)), shaHex)))
	signedManifest := Manifest{
		Version: "v2.1.0",
		Channel: "stable",
		Assets: map[string]ManifestAsset{
			plat: {Size: int64(len(payloadBytes)), SHA256: shaHex, Ed25519Sig: sigHex},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var canceledOnce atomic.Bool
	mgr := NewManager(ManagerConfig{
		Paths:  env.paths,
		Store:  env.store,
		Vault:  env.vault,
		Config: env.cfg,
		Emit: func(event string, data any) {
			if event == "updater:event" {
				if dto, ok := data.(StatusDTO); ok && dto.State == "ready_to_restart" {
					if canceledOnce.CompareAndSwap(false, true) {
						cancel()
					}
				}
			}
		},
		ApplyHook: func(_ context.Context, _ string, _ Manifest) error {
			return nil
		},
	})
	defer func() { _ = mgr.Close() }()

	mgr.mu.Lock()
	mgr.status.State = "waiting_guard"
	mgr.status.PendingChoice = string(GuardWaitCompletion)
	mgr.mu.Unlock()

	got, err := mgr.applyStagedArtifact(ctx, stagedPath, signedManifest)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if got.State != "staged" || got.RestartPending || got.PendingChoice != "" {
		t.Fatalf("expected staged with cleared RestartPending and PendingChoice, got %+v", got)
	}
}

func TestUpdaterApplyHookCanceledCtxRollsBackWithOpenStore(t *testing.T) {
	env := newTestEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	snap, err := env.mgr.CreateSnapshot(context.Background(), CurrentAppVersion(), "pre_cancel_apply")
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	if _, err := env.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "ui.railExpanded", Value: true}},
	}); err != nil {
		t.Fatalf("Patch before apply: %v", err)
	}
	if !env.cfg.Get().UI.RailExpanded {
		t.Fatalf("expected RailExpanded=true before rollback")
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	t.Setenv("ROUTEHELM_UPDATER_PUBKEY", hex.EncodeToString(pub))
	stagedPath := filepath.Join(env.paths.HomeDir, "updates", "staging", "v2.1.0", "update.bin")
	if err := os.MkdirAll(filepath.Dir(stagedPath), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	payloadBytes := []byte("payload")
	if err := os.WriteFile(stagedPath, payloadBytes, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	sum := sha256.Sum256(payloadBytes)
	shaHex := hex.EncodeToString(sum[:])
	plat := runtime.GOOS + "/" + runtime.GOARCH
	sigHex := hex.EncodeToString(ed25519.Sign(priv, CanonicalAssetMessage("stable", "v2.1.0", plat, int64(len(payloadBytes)), shaHex)))
	signedManifest := Manifest{
		Version: "v2.1.0",
		Channel: "stable",
		Assets: map[string]ManifestAsset{
			plat: {Size: int64(len(payloadBytes)), SHA256: shaHex, Ed25519Sig: sigHex},
		},
	}

	mgr := NewManager(ManagerConfig{
		Paths:  env.paths,
		Store:  env.store,
		Vault:  env.vault,
		Config: env.cfg,
		ApplyHook: func(_ context.Context, _ string, _ Manifest) error {
			cancel()
			return context.Canceled
		},
	})
	defer func() { _ = mgr.Close() }()

	mgr.mu.Lock()
	mgr.status.ActiveSnapshotID = snap.ID
	mgr.mu.Unlock()

	got, err := mgr.applyStagedArtifact(ctx, stagedPath, signedManifest)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from ApplyHook, got %v", err)
	}
	if got.State != "error" || got.RestartPending {
		t.Fatalf("expected error state with RestartPending=false, got %+v", got)
	}
	if env.cfg.Get().UI.RailExpanded {
		t.Fatalf("expected RollbackSnapshot to restore RailExpanded=false despite canceled ctx")
	}

	db := env.store.DB()
	if db == nil {
		t.Fatalf("expected Store.DB() to remain open after canceled-ctx rollback, got nil")
	}
	var one int
	if err := db.QueryRowContext(context.Background(), "SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("expected Store DB queryable after canceled-ctx rollback, got (%d, %v)", one, err)
	}
}

func TestUpdaterPostRestartTamperedStagedArtifactBlocked(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if _, err := env.mgr.CheckNow(ctx); err != nil {
		t.Fatalf("CheckNow: %v", err)
	}
	st, err := env.mgr.StartDownload(ctx)
	if err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if !st.Verified || st.StagedPath == "" {
		t.Fatalf("expected verified staged artifact, got %+v", st)
	}
	// Tamper staged artifact on disk after staging
	if err := os.WriteFile(st.StagedPath, []byte("evil-tampered-binary"), 0o600); err != nil {
		t.Fatalf("tamper write: %v", err)
	}
	// Simulate app restart with fresh Manager hydrating from KV
	var hookCalled atomic.Bool
	restarted := NewManager(ManagerConfig{
		Paths:  env.paths,
		Store:  env.store,
		Vault:  env.vault,
		Config: env.cfg,
		InspectGuard: func(_ context.Context) RestartGuardStatus {
			return RestartGuardStatus{Allowed: true}
		},
		ApplyHook: func(_ context.Context, _ string, _ Manifest) error {
			hookCalled.Store(true)
			return nil
		},
	})
	defer func() { _ = restarted.Close() }()
	if restarted.GetStatus().Verified {
		t.Fatalf("restarted manager must NOT trust tampered staged file as verified")
	}
	if _, err := restarted.PrepareInstall(ctx, ""); err == nil {
		t.Fatalf("expected PrepareInstall to fail for tampered staged artifact")
	}
	if hookCalled.Load() {
		t.Fatalf("ApplyHook must NEVER be invoked on tampered staged artifact")
	}
}

func TestUpdaterRollbackIncompatibleSnapshotPreservesLiveDBAndVault(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// Seed v1 credential & host, take snapshot
	credV1, err := env.vault.Store(ctx, vault.ScopeSSH, "V1 Key", vault.KindSSHPassword, vault.SecretPayload{Secret: "V1Secret#2026"})
	if err != nil {
		t.Fatalf("Store v1: %v", err)
	}
	if err := env.store.UpsertHost(ctx, store.HostRecord{
		ID:      "snap-host-1",
		Name:    "Before-Rotate",
		Host:    "203.0.113.10",
		Port:    22,
		CredRef: credV1.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	snap, err := env.mgr.CreateSnapshot(ctx, CurrentAppVersion(), "pre_rotate")
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	// Simulate a legacy pre-Wave-8 snapshot lacking vault.key (remove vault.key from snapshot & manifest metadata)
	snapDir := filepath.Join(env.paths.BackupsDir, snap.ID)
	_ = os.Remove(filepath.Join(snapDir, "vault.key"))
	metaPath := filepath.Join(snapDir, "snapshot.json")
	rawMeta, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("read snapshot.json: %v", err)
	}
	var info SnapshotInfo
	if err := json.Unmarshal(rawMeta, &info); err != nil {
		t.Fatalf("unmarshal snapshot.json: %v", err)
	}
	info.VaultKeySHA256 = ""
	updatedMeta, _ := json.MarshalIndent(info, "", "  ")
	if err := os.WriteFile(metaPath, updatedMeta, 0o600); err != nil {
		t.Fatalf("write legacy snapshot.json: %v", err)
	}

	// Rotate master key and mutate live DB + settings after snapshot
	if err := env.vault.RotateMasterKey(ctx, env.paths.VaultKeyPath); err != nil {
		t.Fatalf("RotateMasterKey: %v", err)
	}
	if _, err := env.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "ui.locale", Value: "en-US"}},
	}); err != nil {
		t.Fatalf("Patch ui.locale: %v", err)
	}
	if err := env.store.UpsertHost(ctx, store.HostRecord{
		ID:      "post-rotate-host",
		Name:    "After-Rotate",
		Host:    "203.0.113.20",
		Port:    22,
		CredRef: credV1.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost post-rotate: %v", err)
	}

	// Rollback to legacy incompatible snapshot MUST fail cleanly in preflight
	if _, err := env.mgr.RollbackSnapshot(ctx, snap.ID); err == nil {
		t.Fatalf("expected RollbackSnapshot to fail on legacy snapshot missing vault.key after master key rotation")
	}

	// Live DB, live settings.json, and live Vault handle MUST all remain intact and usable!
	if gotLoc := env.cfg.Get().UI.Locale; gotLoc != "en-US" {
		t.Fatalf("expected live settings.json untouched on failed rollback, got %q", gotLoc)
	}
	if h, err := env.store.GetHost(ctx, "post-rotate-host"); err != nil || h.Name != "After-Rotate" {
		t.Fatalf("expected live DB untouched after failed rollback, got (%+v, %v)", h, err)
	}
	resolved, _, err := env.vault.Resolve(ctx, credV1.Ref)
	if err != nil || resolved.Secret != "V1Secret#2026" {
		t.Fatalf("expected live Vault DB handle intact & decryptable after failed rollback, got (%q, %v)", resolved.Secret, err)
	}
}
