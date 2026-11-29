package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const kvRuntimeStateKey = "updater.runtime_state"

type runtimeStateRecord struct {
	LastCheckedAt    string `json:"lastCheckedAt,omitempty"`
	ActiveSnapshotID string `json:"activeSnapshotId,omitempty"`
	StagedVersion    string `json:"stagedVersion,omitempty"`
	StagedPath       string `json:"stagedPath,omitempty"`
	StagedChannel    string `json:"stagedChannel,omitempty"`
	StagedPlatform   string `json:"stagedPlatform,omitempty"`
	StagedSize       int64  `json:"stagedSize,omitempty"`
	StagedSHA256     string `json:"stagedSha256,omitempty"`
	StagedEd25519Sig string `json:"stagedEd25519Sig,omitempty"`
	Verified         bool   `json:"verified,omitempty"`
}

type Manager struct {
	cfg ManagerConfig

	mu             sync.Mutex
	checkMu        sync.Mutex
	backupMu       sync.Mutex
	wg             sync.WaitGroup
	status         StatusDTO
	latestManifest *Manifest
	stagedAsset    *ManifestAsset
	stagedPlatform string
	stagedChannel  string
	cancelDownload context.CancelFunc
	cancelWait     context.CancelFunc
	waitGen        uint64
	schedCancel    context.CancelFunc
	downloading    bool
	stopping       atomic.Bool
	closed         atomic.Bool
}

func NewManager(cfg ManagerConfig) *Manager {
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 15 * time.Second
	}
	if cfg.GuardPollInterval <= 0 {
		cfg.GuardPollInterval = 250 * time.Millisecond
	}
	if cfg.ApplyHook == nil {
		cfg.ApplyHook = defaultApplyHook
	}
	m := &Manager{
		cfg: cfg,
		status: StatusDTO{
			CurrentVersion: CurrentAppVersion(),
			State:          "idle",
		},
	}
	m.mu.Lock()
	m.syncConfigFieldsLocked()
	m.hydrateRuntimeStateLocked(context.Background())
	m.mu.Unlock()
	return m
}

func defaultApplyHook(_ context.Context, stagedPath string, _ Manifest) error {
	if strings.TrimSpace(stagedPath) == "" {
		return ErrNoStagedUpdate
	}
	if _, err := os.Stat(stagedPath); err != nil {
		return fmt.Errorf("%w: %v", ErrNoStagedUpdate, err)
	}
	return nil
}

func (m *Manager) syncConfigFieldsLocked() {
	if m.cfg.Config == nil {
		return
	}
	u := m.cfg.Config.Get().Updater
	m.status.CurrentVersion = CurrentAppVersion()
	m.status.Channel = normalizeChannel(u.Channel)
	m.status.CheckInterval = u.CheckInterval
	m.status.DownloadPolicy = u.DownloadPolicy
	m.status.ProxyMode = u.ProxyMode
	m.status.SkippedVersion = u.SkippedVersion
	m.status.InstallOnQuit = u.InstallOnQuit
	if m.latestManifest != nil {
		m.status.Skipped = u.SkippedVersion != "" && m.latestManifest.Version == u.SkippedVersion
		if m.status.UpdateAvailable && m.status.Skipped {
			m.status.UpdateAvailable = false
		}
	}
}

func (m *Manager) hydrateRuntimeStateLocked(ctx context.Context) {
	if m.cfg.Store == nil {
		return
	}
	raw, err := m.cfg.Store.GetKV(ctx, kvRuntimeStateKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return
	}
	var rec runtimeStateRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return
	}
	m.status.LastCheckedAt = rec.LastCheckedAt
	m.status.ActiveSnapshotID = rec.ActiveSnapshotID
	if rec.Verified && rec.StagedPath != "" && strings.TrimSpace(rec.StagedSHA256) != "" && strings.TrimSpace(rec.StagedEd25519Sig) != "" {
		plat := strings.TrimSpace(rec.StagedPlatform)
		if plat == "" {
			plat = runtime.GOOS + "/" + runtime.GOARCH
		}
		ch := normalizeChannel(rec.StagedChannel)
		asset := ManifestAsset{
			Size:       rec.StagedSize,
			SHA256:     rec.StagedSHA256,
			Ed25519Sig: rec.StagedEd25519Sig,
		}
		if st, err := os.Stat(rec.StagedPath); err == nil && st.Size() > 0 {
			if pubKey, pkErr := ResolvePublicKey(); pkErr == nil {
				if verr := VerifyFile(rec.StagedPath, asset, ch, rec.StagedVersion, plat, pubKey); verr == nil {
					m.stagedAsset = &asset
					m.stagedPlatform = plat
					m.stagedChannel = ch
					m.status.Verified = true
					m.status.VerifyStatus = "pass"
					m.status.StagedPath = rec.StagedPath
					m.status.LatestVersion = rec.StagedVersion
					m.status.AssetSize = st.Size()
					m.status.TotalBytes = st.Size()
					m.status.DownloadedBytes = st.Size()
					m.status.ProgressPercent = 100
					m.status.State = "staged"
				}
			}
		}
	}
}

func (m *Manager) persistRuntimeState(ctx context.Context) {
	if m.cfg.Store == nil {
		return
	}
	m.mu.Lock()
	rec := runtimeStateRecord{
		LastCheckedAt:    m.status.LastCheckedAt,
		ActiveSnapshotID: m.status.ActiveSnapshotID,
		StagedVersion:    m.status.LatestVersion,
		StagedPath:       m.status.StagedPath,
		StagedChannel:    m.stagedChannel,
		StagedPlatform:   m.stagedPlatform,
		Verified:         m.status.Verified,
	}
	if rec.StagedChannel == "" {
		rec.StagedChannel = m.status.Channel
	}
	if m.stagedAsset != nil {
		rec.StagedSize = m.stagedAsset.Size
		rec.StagedSHA256 = m.stagedAsset.SHA256
		rec.StagedEd25519Sig = m.stagedAsset.Ed25519Sig
	}
	m.mu.Unlock()
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	_ = m.cfg.Store.SetKV(ctx, kvRuntimeStateKey, string(b))
}

func (m *Manager) GetStatus() StatusDTO {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncConfigFieldsLocked()
	cp := m.status
	return cp
}

func (m *Manager) OnSettingsUpdated() {
	m.mu.Lock()
	prevInterval := strings.ToLower(strings.TrimSpace(m.status.CheckInterval))
	m.syncConfigFieldsLocked()
	newInterval := strings.ToLower(strings.TrimSpace(m.status.CheckInterval))
	m.mu.Unlock()
	m.emitStatus()
	if prevInterval != newInterval && !m.closed.Load() && !m.stopping.Load() {
		m.StartScheduleLoop()
	}
}

func (m *Manager) StartScheduleLoop() {
	if m.cfg.Config == nil {
		return
	}
	m.mu.Lock()
	if m.closed.Load() || m.stopping.Load() {
		m.mu.Unlock()
		return
	}
	if m.schedCancel != nil {
		m.schedCancel()
		m.schedCancel = nil
	}
	u := m.cfg.Config.Get().Updater
	interval := strings.ToLower(strings.TrimSpace(u.CheckInterval))
	if interval == "manual" {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.schedCancel = cancel
	lastCheckedStr := m.status.LastCheckedAt

	shouldCheckNow := false
	switch interval {
	case "startup":
		shouldCheckNow = true
	case "daily":
		shouldCheckNow = elapsedSince(lastCheckedStr, 24*time.Hour)
	case "weekly":
		shouldCheckNow = elapsedSince(lastCheckedStr, 7*24*time.Hour)
	}

	if shouldCheckNow {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			cctx, ccancel := context.WithTimeout(ctx, m.cfg.HTTPTimeout)
			defer ccancel()
			_, _ = m.checkNow(cctx, true, true)
		}()
	}

	if interval == "daily" || interval == "weekly" {
		threshold := 24 * time.Hour
		if interval == "weekly" {
			threshold = 7 * 24 * time.Hour
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			ticker := time.NewTicker(1 * time.Hour)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if m.closed.Load() || m.stopping.Load() {
						return
					}
					curInterval := strings.ToLower(strings.TrimSpace(m.cfg.Config.Get().Updater.CheckInterval))
					if curInterval == "manual" || curInterval == "startup" {
						continue
					}
					m.mu.Lock()
					lc := m.status.LastCheckedAt
					m.mu.Unlock()
					if elapsedSince(lc, threshold) {
						cctx, ccancel := context.WithTimeout(ctx, m.cfg.HTTPTimeout)
						_, _ = m.checkNow(cctx, true, true)
						ccancel()
					}
				}
			}
		}()
	}
	m.mu.Unlock()
}

func elapsedSince(rfc3339 string, threshold time.Duration) bool {
	if strings.TrimSpace(rfc3339) == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339Nano, rfc3339)
	if err != nil {
		t, err = time.Parse(time.RFC3339, rfc3339)
		if err != nil {
			return true
		}
	}
	return time.Since(t) >= threshold
}

func (m *Manager) CheckNow(ctx context.Context) (StatusDTO, error) {
	return m.checkNow(ctx, true, false)
}

// CheckManifestOnly fetches and verifies manifest metadata without triggering auto-download.
func (m *Manager) CheckManifestOnly(ctx context.Context) (StatusDTO, error) {
	return m.checkNow(ctx, false, false)
}

func (m *Manager) IsDownloading() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.downloading
}

func (m *Manager) scrubText(s string) string {
	if s == "" {
		return s
	}
	if m.cfg.Vault != nil {
		return m.cfg.Vault.ScrubText(s)
	}
	return s
}

func (m *Manager) checkNow(ctx context.Context, allowAutoDownload, background bool) (StatusDTO, error) {
	if m.closed.Load() {
		return m.GetStatus(), errors.New("updater manager is closed")
	}
	m.checkMu.Lock()
	checkLocked := true
	defer func() {
		if checkLocked {
			m.checkMu.Unlock()
		}
	}()
	if m.closed.Load() {
		return m.GetStatus(), errors.New("updater manager is closed")
	}
	u := m.cfg.Config.Get().Updater

	m.mu.Lock()
	m.syncConfigFieldsLocked()
	prevState := m.status.State
	m.status.State = "checking"
	m.status.LastError = ""
	m.mu.Unlock()
	m.emitStatus()

	client, err := BuildHTTPClient(u, m.cfg.HTTPTimeout)
	if err != nil {
		return m.failCheck(err)
	}
	defer client.CloseIdleConnections()
	manifest, err := FetchManifest(ctx, client, u)
	if err != nil {
		var httpErr *ManifestHTTPError
		unconfiguredDefault := strings.TrimSpace(u.MirrorURL) == "" && strings.TrimSpace(os.Getenv("ROUTEHELM_UPDATER_URL")) == ""
		if background && unconfiguredDefault && errors.As(err, &httpErr) && httpErr.StatusCode == 404 {
			m.mu.Lock()
			if prevState == "staged" || prevState == "up_to_date" {
				m.status.State = prevState
			} else {
				m.status.State = "idle"
			}
			m.status.LastError = ""
			m.mu.Unlock()
			m.emitStatus()
			return m.GetStatus(), nil
		}
		return m.failCheck(err)
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	plat := runtime.GOOS + "/" + runtime.GOARCH
	asset, hasAsset := manifest.Assets[plat]
	if !hasAsset {
		return m.failCheck(fmt.Errorf("%w: no release asset for platform %s", ErrInvalidManifest, plat))
	}

	cmp, err := CompareSemver(manifest.Version, CurrentAppVersion())
	if err != nil {
		return m.failCheck(err)
	}
	if cmp <= 0 {
		m.mu.Lock()
		m.latestManifest = &manifest
		m.status.LastCheckedAt = nowStr
		m.status.LatestVersion = manifest.Version
		m.status.UpdateAvailable = false
		m.status.Skipped = false
		m.status.Changelog = manifest.Changelog
		m.status.PublishedAt = manifest.PublishedAt
		m.status.AssetSize = asset.Size
		m.status.TotalBytes = asset.Size
		m.status.DownloadedBytes = 0
		m.status.ProgressPercent = 0
		m.status.Verified = false
		m.status.VerifyStatus = ""
		m.status.StagedPath = ""
		m.status.State = "up_to_date"
		m.status.LastError = ""
		m.mu.Unlock()
		m.persistRuntimeState(ctx)
		m.logf("system", "info", "updater.check", "Up to date ("+CurrentAppVersion()+", manifest "+manifest.Version+")", map[string]any{
			"currentVersion": CurrentAppVersion(),
			"latestVersion":  manifest.Version,
			"channel":        u.Channel,
		})
		m.emitStatus()
		return m.GetStatus(), nil
	}

	// Higher version available: manifest MUST declare SHA256 and Ed25519Sig.
	if strings.TrimSpace(asset.SHA256) == "" || strings.TrimSpace(asset.Ed25519Sig) == "" {
		return m.failCheck(ErrMissingSignature)
	}

	skipped := strings.TrimSpace(u.SkippedVersion) != "" && manifest.Version == u.SkippedVersion
	resolvedURL := ResolveAssetURL(u, asset.URL)

	m.mu.Lock()
	alreadyStaged := m.status.Verified && m.status.LatestVersion == manifest.Version && m.status.StagedPath != ""
	if alreadyStaged {
		if _, serr := os.Stat(m.status.StagedPath); serr != nil {
			alreadyStaged = false
		}
	}
	m.latestManifest = &manifest
	m.status.LastCheckedAt = nowStr
	m.status.LatestVersion = manifest.Version
	m.status.UpdateAvailable = !skipped
	m.status.Skipped = skipped
	m.status.Changelog = manifest.Changelog
	m.status.PublishedAt = manifest.PublishedAt
	m.status.AssetURL = resolvedURL
	m.status.AssetSize = asset.Size
	m.status.TotalBytes = asset.Size
	m.status.LastError = ""
	if alreadyStaged {
		m.status.State = "staged"
	} else {
		m.status.Verified = false
		m.status.VerifyStatus = ""
		m.status.StagedPath = ""
		m.status.State = "available"
	}
	m.mu.Unlock()
	m.persistRuntimeState(ctx)

	m.logf("system", "info", "updater.manifest", fmt.Sprintf("latest=%s policy=%s channel=%s skipped=%v", manifest.Version, u.DownloadPolicy, u.Channel, skipped), map[string]any{
		"latestVersion":  manifest.Version,
		"downloadPolicy": u.DownloadPolicy,
		"channel":        u.Channel,
		"skipped":        skipped,
	})
	m.emitStatus()

	m.checkMu.Unlock()
	checkLocked = false

	// Strict notify-only default: NEVER download assets unless downloadPolicy == "auto-download" and not skipped.
	if allowAutoDownload && u.DownloadPolicy == "auto-download" && !skipped && !alreadyStaged {
		return m.StartDownload(ctx)
	}
	return m.GetStatus(), nil
}

func safeAssetFilename(assetURL string) string {
	clean := strings.TrimSpace(assetURL)
	if parsed, err := url.Parse(clean); err == nil && parsed.Path != "" {
		clean = parsed.Path
	} else {
		if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
			clean = clean[:idx]
		}
	}
	clean = strings.ReplaceAll(clean, "\\", "/")
	base := path.Base(clean)
	if base == "" || base == "." || base == "/" {
		return "routehelm-update.bin"
	}
	if base == ".." || strings.Contains(base, "..") || strings.ContainsAny(base, "/\\:*?\"<>|\x00") {
		return ""
	}
	for i := 0; i < len(base); i++ {
		if base[i] < 0x20 || base[i] == 0x7f {
			return ""
		}
	}
	return base
}

func (m *Manager) failCheck(err error) (StatusDTO, error) {
	msg := m.scrubText(err.Error())
	m.mu.Lock()
	m.status.State = "error"
	m.status.UpdateAvailable = false
	m.status.LastError = msg
	m.mu.Unlock()
	m.logf("alert", "warn", "updater.check", "Update check failed: "+msg, map[string]any{
		"error": msg,
	})
	m.emitStatus()
	return m.GetStatus(), err
}

func (m *Manager) StartDownload(ctx context.Context) (StatusDTO, error) {
	if m.closed.Load() {
		return m.GetStatus(), errors.New("updater manager is closed")
	}

	dlCtx, dlCancel := context.WithCancel(ctx)
	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		dlCancel()
		return m.GetStatus(), errors.New("updater manager is closed")
	}
	if m.downloading {
		cp := m.status
		m.mu.Unlock()
		dlCancel()
		return cp, nil
	}
	m.downloading = true
	m.cancelDownload = dlCancel
	manifestPtr := m.latestManifest
	m.mu.Unlock()

	defer func() {
		dlCancel()
		m.mu.Lock()
		m.downloading = false
		m.cancelDownload = nil
		m.mu.Unlock()
	}()

	if manifestPtr == nil {
		if _, err := m.CheckManifestOnly(dlCtx); err != nil {
			return m.GetStatus(), err
		}
		m.mu.Lock()
		manifestPtr = m.latestManifest
		m.mu.Unlock()
		if manifestPtr == nil {
			return m.GetStatus(), ErrInvalidManifest
		}
	}

	u := m.cfg.Config.Get().Updater
	manifest := *manifestPtr
	cmp, err := CompareSemver(manifest.Version, CurrentAppVersion())
	if err != nil || cmp <= 0 {
		return m.GetStatus(), fmt.Errorf("%w: no newer version to download", ErrNoStagedUpdate)
	}
	plat := runtime.GOOS + "/" + runtime.GOARCH
	asset, ok := manifest.Assets[plat]
	if !ok {
		return m.GetStatus(), fmt.Errorf("%w: missing asset for %s", ErrInvalidManifest, plat)
	}

	assetURL := ResolveAssetURL(u, asset.URL)
	stagingRoot := filepath.Clean(filepath.Join(m.cfg.Paths.HomeDir, "updates", "staging"))
	stagingDir := filepath.Clean(filepath.Join(stagingRoot, manifest.Version))
	if rel, rerr := filepath.Rel(stagingRoot, stagingDir); rerr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return m.failCheck(fmt.Errorf("%w: unsafe staging version %q", ErrInvalidManifest, manifest.Version))
	}
	fileName := safeAssetFilename(assetURL)
	if fileName == "" {
		return m.failCheck(fmt.Errorf("%w: unsafe asset filename in %q", ErrInvalidManifest, assetURL))
	}
	stagedPath := filepath.Clean(filepath.Join(stagingDir, fileName))
	if rel, rerr := filepath.Rel(stagingRoot, stagedPath); rerr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return m.failCheck(fmt.Errorf("%w: staged path escapes staging root", ErrInvalidManifest))
	}
	partPath := stagedPath + ".part"

	m.mu.Lock()
	m.status.State = "downloading"
	m.status.LastError = ""
	m.status.VerifyStatus = ""
	m.status.Verified = false
	m.status.StagedPath = ""
	m.status.AssetURL = assetURL
	m.status.AssetSize = asset.Size
	m.status.TotalBytes = asset.Size
	m.mu.Unlock()
	m.emitStatus()

	// Use timeout=0 for asset streaming so large/slow downloads are not killed mid-stream;
	// Transport.ResponseHeaderTimeout still bounds hung connections.
	client, err := BuildHTTPClient(u, 0)
	if err != nil {
		msg := m.scrubText(err.Error())
		m.mu.Lock()
		m.status.State = "error"
		m.status.LastError = msg
		m.mu.Unlock()
		m.emitStatus()
		return m.GetStatus(), err
	}
	defer client.CloseIdleConnections()

	err = DownloadResumable(dlCtx, client, assetURL, partPath, asset.Size, func(downloaded, total int64) {
		m.mu.Lock()
		m.status.DownloadedBytes = downloaded
		if total > 0 {
			m.status.TotalBytes = total
			m.status.ProgressPercent = float64(downloaded) * 100.0 / float64(total)
		}
		m.mu.Unlock()
		m.emitStatus()
	})
	if err != nil {
		if errors.Is(err, ErrDownloadCanceled) || errors.Is(dlCtx.Err(), context.Canceled) {
			_ = os.Remove(partPath)
			_ = os.Remove(stagedPath)
			m.mu.Lock()
			m.status.State = "available"
			m.status.DownloadedBytes = 0
			m.status.ProgressPercent = 0
			m.status.Verified = false
			m.status.VerifyStatus = ""
			m.status.StagedPath = ""
			m.status.LastError = ""
			m.mu.Unlock()
			m.logf("system", "info", "updater.download", "Update download canceled; partial staging cleaned", nil)
			m.emitStatus()
			return m.GetStatus(), ErrDownloadCanceled
		}
		// Network drop: preserve .part for Range resume on retry!
		msg := m.scrubText(err.Error())
		m.mu.Lock()
		m.status.State = "error"
		m.status.Verified = false
		m.status.StagedPath = ""
		m.status.LastError = msg
		m.mu.Unlock()
		m.logf("alert", "warn", "updater.download", "Update download interrupted: "+msg, map[string]any{"error": msg})
		m.emitStatus()
		return m.GetStatus(), err
	}

	// Cryptographic verification: SHA-256 + Ed25519
	m.mu.Lock()
	m.status.State = "verifying"
	m.mu.Unlock()
	m.emitStatus()

	pubKey, pkErr := ResolvePublicKey()
	if pkErr != nil {
		_ = os.Remove(partPath)
		_ = os.Remove(stagedPath)
		m.mu.Lock()
		m.status.State = "error"
		m.status.VerifyStatus = "fail"
		m.status.Verified = false
		m.status.StagedPath = ""
		m.status.LastError = pkErr.Error()
		m.mu.Unlock()
		m.logf("alert", "error", "updater.verify", "Ed25519 public key resolution failed; artifact discarded: "+pkErr.Error(), nil)
		m.emitStatus()
		return m.GetStatus(), pkErr
	}

	if verr := VerifyFile(partPath, asset, normalizeChannel(u.Channel), manifest.Version, plat, pubKey); verr != nil {
		_ = os.Remove(partPath)
		_ = os.Remove(stagedPath)
		m.mu.Lock()
		m.status.State = "error"
		m.status.VerifyStatus = "fail"
		m.status.Verified = false
		m.status.StagedPath = ""
		m.status.DownloadedBytes = 0
		m.status.ProgressPercent = 0
		m.status.LastError = verr.Error()
		m.mu.Unlock()
		m.persistRuntimeState(ctx)
		m.logf("alert", "error", "updater.verify", "Verification failed (SHA-256/Ed25519); staged artifact discarded: "+verr.Error(), map[string]any{
			"version": manifest.Version,
			"error":   verr.Error(),
		})
		m.emitStatus()
		return m.GetStatus(), verr
	}

	_ = os.Remove(stagedPath)
	if err := os.Rename(partPath, stagedPath); err != nil {
		_ = os.Remove(partPath)
		return m.failCheck(err)
	}

	assetCopy := asset
	m.mu.Lock()
	m.stagedAsset = &assetCopy
	m.stagedPlatform = plat
	m.stagedChannel = normalizeChannel(u.Channel)
	m.status.State = "staged"
	m.status.VerifyStatus = "pass"
	m.status.Verified = true
	m.status.StagedPath = stagedPath
	m.status.DownloadedBytes = asset.Size
	m.status.TotalBytes = asset.Size
	m.status.ProgressPercent = 100
	m.status.LastError = ""
	m.mu.Unlock()
	m.persistRuntimeState(ctx)

	m.logf("system", "info", "updater.verify", fmt.Sprintf("SHA-256 + Ed25519 verify PASS for %s", manifest.Version), map[string]any{
		"version":    manifest.Version,
		"stagedPath": stagedPath,
		"sha256":     asset.SHA256,
	})
	m.emitStatus()
	return m.GetStatus(), nil
}

func (m *Manager) CancelDownload() StatusDTO {
	m.mu.Lock()
	cancel := m.cancelDownload
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return m.GetStatus()
}

func (m *Manager) SkipVersion(version string) (StatusDTO, error) {
	m.mu.Lock()
	ver := strings.TrimSpace(version)
	if ver == "" && m.latestManifest != nil {
		ver = m.latestManifest.Version
	}
	if ver == "" {
		ver = m.status.LatestVersion
	}
	m.mu.Unlock()

	if _, err := m.cfg.Config.SetUpdaterLocalFlags(&ver, nil); err != nil {
		return m.GetStatus(), err
	}
	m.mu.Lock()
	m.syncConfigFieldsLocked()
	m.status.Skipped = ver != "" && m.status.LatestVersion == ver
	if m.status.Skipped {
		m.status.UpdateAvailable = false
	}
	m.mu.Unlock()
	m.logf("system", "info", "updater.policy", "Skipped version "+ver, map[string]any{"skippedVersion": ver})
	m.emitStatus()
	return m.GetStatus(), nil
}

func (m *Manager) SetInstallOnQuit(enabled bool) (StatusDTO, error) {
	if _, err := m.cfg.Config.SetUpdaterLocalFlags(nil, &enabled); err != nil {
		return m.GetStatus(), err
	}
	m.mu.Lock()
	m.syncConfigFieldsLocked()
	if enabled {
		m.status.PendingChoice = string(GuardInstallOnQuit)
	} else if m.status.PendingChoice == string(GuardInstallOnQuit) {
		m.status.PendingChoice = ""
	}
	m.mu.Unlock()
	m.logf("system", "info", "updater.policy", fmt.Sprintf("Set installOnQuit=%v", enabled), map[string]any{"installOnQuit": enabled})
	m.emitStatus()
	return m.GetStatus(), nil
}

func (m *Manager) CheckRestartGuard(ctx context.Context) RestartGuardStatus {
	var guard RestartGuardStatus
	if m.cfg.InspectGuard != nil {
		guard = m.cfg.InspectGuard(ctx)
	} else {
		guard = RestartGuardStatus{Allowed: true}
	}
	m.mu.Lock()
	dl := m.downloading
	m.mu.Unlock()
	if dl {
		guard.Counts.UpdaterDownloading = true
		guard.Counts.TotalBlocking++
		guard.Reasons = append(guard.Reasons, "1 active update download in progress")
		guard.Allowed = false
	} else {
		guard.Allowed = guard.Counts.TotalBlocking == 0 && len(guard.Reasons) == 0
	}
	return guard
}

func (m *Manager) PrepareInstall(ctx context.Context, choice GuardChoice) (StatusDTO, error) {
	m.mu.Lock()
	verified := m.status.Verified
	stagedPath := m.status.StagedPath
	latestVer := m.status.LatestVersion
	var manifest Manifest
	if m.latestManifest != nil {
		manifest = *m.latestManifest
	} else {
		manifest = Manifest{Version: latestVer, Channel: m.status.Channel}
	}
	m.mu.Unlock()

	if !verified || stagedPath == "" {
		return m.GetStatus(), ErrNoStagedUpdate
	}
	if _, err := os.Stat(stagedPath); err != nil {
		return m.GetStatus(), fmt.Errorf("%w: %v", ErrNoStagedUpdate, err)
	}

	guard := m.CheckRestartGuard(ctx)
	if !guard.Allowed {
		switch choice {
		case "":
			m.mu.Lock()
			m.status.State = "waiting_guard"
			m.status.GuardStatus = &guard
			m.mu.Unlock()
			m.logf("alert", "warn", "updater.guard", "Restart intercepted by Anti-Kill Guard: "+strings.Join(guard.Reasons, "; "), map[string]any{
				"counts": guard.Counts,
			})
			m.emitStatus()
			return m.GetStatus(), ErrGuardBlocked

		case GuardInstallOnQuit:
			if _, err := m.SetInstallOnQuit(true); err != nil {
				return m.GetStatus(), err
			}
			m.mu.Lock()
			m.status.State = "staged"
			m.status.GuardStatus = &guard
			m.status.PendingChoice = string(GuardInstallOnQuit)
			m.mu.Unlock()
			m.emitStatus()
			return m.GetStatus(), nil

		case GuardWaitCompletion:
			m.startWaitCompletionWatcher(stagedPath, manifest, guard)
			return m.GetStatus(), nil

		case GuardForceSnapshotRestart:
			return m.forceSnapshotAndApply(ctx, stagedPath, manifest)

		default:
			return m.GetStatus(), fmt.Errorf("unknown guard choice %q", choice)
		}
	}

	return m.executeApplyWithSnapshot(ctx, stagedPath, manifest, "pre_upgrade")
}

func (m *Manager) CancelWait() StatusDTO {
	m.mu.Lock()
	cancel := m.cancelWait
	m.cancelWait = nil
	m.waitGen++
	if m.status.State == "waiting_guard" {
		m.status.State = "staged"
	}
	if m.status.PendingChoice == string(GuardWaitCompletion) {
		m.status.PendingChoice = ""
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.emitStatus()
	return m.GetStatus()
}

func (m *Manager) startWaitCompletionWatcher(stagedPath string, manifest Manifest, initialGuard RestartGuardStatus) {
	m.mu.Lock()
	if m.closed.Load() || m.stopping.Load() {
		m.mu.Unlock()
		return
	}
	if m.cancelWait != nil {
		m.cancelWait()
	}
	wCtx, wCancel := context.WithCancel(context.Background())
	m.cancelWait = wCancel
	m.waitGen++
	gen := m.waitGen
	m.status.State = "waiting_guard"
	m.status.PendingChoice = string(GuardWaitCompletion)
	m.status.GuardStatus = &initialGuard
	m.wg.Add(1)
	m.mu.Unlock()

	m.logf("system", "info", "updater.guard", "Waiting for active tasks to finish before updating", map[string]any{
		"counts": initialGuard.Counts,
	})
	m.emitStatus()

	go func() {
		defer m.wg.Done()
		defer wCancel()
		ticker := time.NewTicker(m.cfg.GuardPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-wCtx.Done():
				return
			case <-ticker.C:
				if m.closed.Load() || m.stopping.Load() || wCtx.Err() != nil {
					return
				}
				g := m.CheckRestartGuard(wCtx)
				if g.Allowed {
					m.mu.Lock()
					active := !m.closed.Load() &&
						!m.stopping.Load() &&
						wCtx.Err() == nil &&
						m.waitGen == gen &&
						m.status.State == "waiting_guard" &&
						m.status.PendingChoice == string(GuardWaitCompletion)
					m.mu.Unlock()
					if !active {
						return
					}
					_, _ = m.executeApplyWithSnapshot(wCtx, stagedPath, manifest, "pre_upgrade_wait_complete")
					return
				}
				m.mu.Lock()
				if !m.closed.Load() && !m.stopping.Load() && wCtx.Err() == nil && m.waitGen == gen && m.status.State == "waiting_guard" {
					m.status.GuardStatus = &g
				}
				m.mu.Unlock()
			}
		}
	}()
}

func (m *Manager) forceSnapshotAndApply(ctx context.Context, stagedPath string, manifest Manifest) (StatusDTO, error) {
	if _, err := m.CreateSnapshot(ctx, CurrentAppVersion(), "pre_upgrade_force"); err != nil {
		return m.GetStatus(), err
	}
	if m.cfg.TerminateTasks != nil {
		if err := m.cfg.TerminateTasks(ctx); err != nil {
			return m.GetStatus(), err
		}
	}
	return m.applyStagedArtifact(ctx, stagedPath, manifest)
}

func (m *Manager) executeApplyWithSnapshot(ctx context.Context, stagedPath string, manifest Manifest, reason string) (StatusDTO, error) {
	if ctx.Err() != nil {
		return m.GetStatus(), ctx.Err()
	}
	if m.cfg.Config != nil && m.cfg.Config.Get().Updater.AutoBackupConfig {
		if _, err := m.CreateSnapshot(ctx, CurrentAppVersion(), reason); err != nil {
			return m.GetStatus(), err
		}
	}
	if ctx.Err() != nil {
		return m.GetStatus(), ctx.Err()
	}
	return m.applyStagedArtifact(ctx, stagedPath, manifest)
}

func (m *Manager) applyStagedArtifact(ctx context.Context, stagedPath string, manifest Manifest) (StatusDTO, error) {
	m.mu.Lock()
	if ctx.Err() != nil {
		m.mu.Unlock()
		return m.GetStatus(), ctx.Err()
	}
	var expectedAsset ManifestAsset
	hasExpected := false
	plat := m.stagedPlatform
	if plat == "" {
		plat = runtime.GOOS + "/" + runtime.GOARCH
	}
	ch := normalizeChannel(m.stagedChannel)
	if m.stagedChannel == "" {
		ch = normalizeChannel(manifest.Channel)
	}
	if m.stagedAsset != nil {
		expectedAsset = *m.stagedAsset
		hasExpected = true
	} else if a, ok := manifest.Assets[plat]; ok {
		expectedAsset = a
		hasExpected = true
	}
	ver := strings.TrimSpace(manifest.Version)
	if ver == "" {
		ver = strings.TrimSpace(m.status.LatestVersion)
	}
	snapID := m.status.ActiveSnapshotID
	m.mu.Unlock()

	// Re-verify SHA-256 + Ed25519 signature immediately before ApplyHook to prevent
	// post-restart or on-disk TOCTOU tampering of the staged artifact.
	if !hasExpected || strings.TrimSpace(expectedAsset.SHA256) == "" || strings.TrimSpace(expectedAsset.Ed25519Sig) == "" {
		err := fmt.Errorf("%w: missing persisted cryptographic metadata for staged artifact", ErrMissingSignature)
		m.invalidateStagedArtifact(ctx, stagedPath, err)
		return m.GetStatus(), err
	}
	pubKey, pkErr := ResolvePublicKey()
	if pkErr != nil {
		m.invalidateStagedArtifact(ctx, stagedPath, pkErr)
		return m.GetStatus(), pkErr
	}
	if verr := VerifyFile(stagedPath, expectedAsset, ch, ver, plat, pubKey); verr != nil {
		m.invalidateStagedArtifact(ctx, stagedPath, verr)
		return m.GetStatus(), verr
	}

	m.mu.Lock()
	if ctx.Err() != nil {
		m.mu.Unlock()
		return m.GetStatus(), ctx.Err()
	}
	m.status.State = "ready_to_restart"
	m.status.GuardStatus = nil
	m.status.RestartPending = true
	m.mu.Unlock()
	m.emitStatus()

	if ctx.Err() != nil {
		m.mu.Lock()
		if m.status.State == "ready_to_restart" {
			m.status.State = "staged"
			m.status.RestartPending = false
			if m.status.PendingChoice == string(GuardWaitCompletion) {
				m.status.PendingChoice = ""
			}
		}
		m.mu.Unlock()
		m.emitStatus()
		return m.GetStatus(), ctx.Err()
	}

	if err := m.cfg.ApplyHook(ctx, stagedPath, manifest); err != nil {
		msg := m.scrubText(err.Error())
		m.logf("alert", "error", "updater.apply", "Update apply failed: "+msg, map[string]any{
			"snapshotId": snapID,
			"error":      msg,
		})
		if snapID != "" {
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer rbCancel()
			_, _ = m.rollbackSnapshot(rbCtx, snapID, true)
		}
		m.mu.Lock()
		m.status.State = "error"
		m.status.RestartPending = false
		m.status.LastError = msg
		m.mu.Unlock()
		m.emitStatus()
		return m.GetStatus(), err
	}

	m.mu.Lock()
	m.status.State = "applied"
	m.status.LastError = ""
	m.mu.Unlock()
	m.logf("system", "info", "updater.apply", "Prepared update handoff for "+manifest.Version, map[string]any{
		"version":    manifest.Version,
		"stagedPath": stagedPath,
		"snapshotId": snapID,
	})
	m.emitStatus()
	return m.GetStatus(), nil
}

func (m *Manager) invalidateStagedArtifact(ctx context.Context, stagedPath string, err error) {
	if strings.TrimSpace(stagedPath) != "" {
		_ = os.Remove(stagedPath)
	}
	msg := m.scrubText(err.Error())
	m.mu.Lock()
	m.stagedAsset = nil
	m.stagedPlatform = ""
	m.stagedChannel = ""
	m.status.Verified = false
	m.status.VerifyStatus = "fail"
	m.status.StagedPath = ""
	m.status.RestartPending = false
	m.status.State = "error"
	m.status.LastError = msg
	m.mu.Unlock()
	m.persistRuntimeState(ctx)
	m.logf("alert", "error", "updater.verify", "Pre-apply re-verification failed; staged artifact discarded: "+msg, map[string]any{
		"error": msg,
	})
	m.emitStatus()
}

// ApplyStagedOnQuit executes queued install-on-quit updates during clean application shutdown.
func (m *Manager) ApplyStagedOnQuit(ctx context.Context) error {
	if m == nil || m.cfg.Config == nil {
		return nil
	}
	u := m.cfg.Config.Get().Updater
	if !u.InstallOnQuit {
		return nil
	}
	m.mu.Lock()
	verified := m.status.Verified
	stagedPath := m.status.StagedPath
	latestVer := m.status.LatestVersion
	var manifest Manifest
	if m.latestManifest != nil {
		manifest = *m.latestManifest
	} else {
		manifest = Manifest{Version: latestVer, Channel: u.Channel}
	}
	m.mu.Unlock()

	if !verified || stagedPath == "" {
		return nil
	}
	if _, err := os.Stat(stagedPath); err != nil {
		return nil
	}
	_, err := m.executeApplyWithSnapshot(ctx, stagedPath, manifest, "install_on_quit")
	if err == nil {
		disabled := false
		_, _ = m.cfg.Config.SetUpdaterLocalFlags(nil, &disabled)
	}
	return err
}

// StopBackground cancels and joins background schedule and wait-watcher goroutines
// without closing the manager so ApplyStagedOnQuit can run cleanly with Store/Vault open.
func (m *Manager) StopBackground() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stopping.Store(true)
	schedCancel := m.schedCancel
	m.schedCancel = nil
	dlCancel := m.cancelDownload
	waitCancel := m.cancelWait
	m.cancelWait = nil
	m.waitGen++
	m.mu.Unlock()

	if schedCancel != nil {
		schedCancel()
	}
	if dlCancel != nil {
		dlCancel()
	}
	if waitCancel != nil {
		waitCancel()
	}
	m.wg.Wait()
}

func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	alreadyClosed := !m.closed.CompareAndSwap(false, true)
	m.stopping.Store(true)
	schedCancel := m.schedCancel
	m.schedCancel = nil
	dlCancel := m.cancelDownload
	waitCancel := m.cancelWait
	m.cancelWait = nil
	m.waitGen++
	m.mu.Unlock()

	if !alreadyClosed {
		if schedCancel != nil {
			schedCancel()
		}
		if dlCancel != nil {
			dlCancel()
		}
		if waitCancel != nil {
			waitCancel()
		}
	}
	m.wg.Wait()
	return nil
}

func (m *Manager) emitStatus() {
	if m.cfg.Emit != nil {
		m.cfg.Emit("updater:event", m.GetStatus())
	}
}

func (m *Manager) logf(cat, level, source, msg string, meta map[string]any) {
	if m.cfg.Log != nil {
		m.cfg.Log(cat, level, source, msg, meta)
	}
}
