package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (m *Manager) CreateSnapshot(ctx context.Context, version, reason string) (SnapshotInfo, error) {
	m.backupMu.Lock()
	defer m.backupMu.Unlock()

	if err := m.cfg.Paths.EnsureDirs(); err != nil {
		return SnapshotInfo{}, err
	}
	ver := strings.TrimSpace(version)
	if ver == "" {
		ver = CurrentAppVersion()
	}
	safeVer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_").Replace(ver)
	shortID := uuid.NewString()[:8]
	now := time.Now().UTC()
	snapID := fmt.Sprintf("%s-%s-%s", now.Format("20060102T150405Z"), safeVer, shortID)
	snapDir := filepath.Join(m.cfg.Paths.BackupsDir, snapID)
	if err := os.MkdirAll(snapDir, 0o700); err != nil {
		return SnapshotInfo{}, fmt.Errorf("create snapshot dir: %w", err)
	}

	settingsDst := filepath.Join(snapDir, "settings.json")
	if m.cfg.Config != nil {
		if err := m.cfg.Config.SnapshotTo(settingsDst); err != nil {
			return SnapshotInfo{}, fmt.Errorf("snapshot settings.json: %w", err)
		}
	} else {
		if err := copyFileAtomic(m.cfg.Paths.SettingsPath, settingsDst, 0o600); err != nil {
			return SnapshotInfo{}, fmt.Errorf("snapshot settings.json: %w", err)
		}
	}
	settingsSHA, err := fileSHA256(settingsDst)
	if err != nil {
		return SnapshotInfo{}, err
	}

	dbDst := filepath.Join(snapDir, "routehelm.db")
	if err := m.cfg.Store.BackupTo(ctx, dbDst); err != nil {
		return SnapshotInfo{}, fmt.Errorf("snapshot routehelm.db: %w", err)
	}
	dbSHA, err := fileSHA256(dbDst)
	if err != nil {
		return SnapshotInfo{}, err
	}

	files := []string{"settings.json", "routehelm.db"}
	vaultKeySHA := ""
	if strings.TrimSpace(m.cfg.Paths.VaultKeyPath) != "" {
		if _, serr := os.Stat(m.cfg.Paths.VaultKeyPath); serr == nil {
			keyDst := filepath.Join(snapDir, "vault.key")
			if err := copyFileAtomic(m.cfg.Paths.VaultKeyPath, keyDst, 0o600); err != nil {
				return SnapshotInfo{}, fmt.Errorf("snapshot vault.key: %w", err)
			}
			vaultKeySHA, err = fileSHA256(keyDst)
			if err != nil {
				return SnapshotInfo{}, err
			}
			files = append(files, "vault.key")
		}
	}

	flowsSHA := ""
	flowsDir := strings.TrimSpace(m.cfg.Paths.FlowsDir)
	if flowsDir == "" && strings.TrimSpace(m.cfg.Paths.DataDir) != "" {
		flowsDir = filepath.Join(m.cfg.Paths.DataDir, "flows")
	}
	if flowsDir == "" && strings.TrimSpace(m.cfg.Paths.HomeDir) != "" {
		flowsDir = filepath.Join(m.cfg.Paths.HomeDir, "flows")
	}
	if flowsDir != "" {
		if st, serr := os.Stat(flowsDir); serr == nil && st.IsDir() {
			flowsDst := filepath.Join(snapDir, "flows.tar.gz")
			hasEntries, perr := packFlowsTarGz(flowsDir, flowsDst)
			if perr != nil {
				return SnapshotInfo{}, fmt.Errorf("snapshot flows.tar.gz: %w", perr)
			}
			if hasEntries {
				flowsSHA, err = fileSHA256(flowsDst)
				if err != nil {
					return SnapshotInfo{}, err
				}
				files = append(files, "flows.tar.gz")
			} else {
				_ = os.Remove(flowsDst)
			}
		}
	}
	files = append(files, "snapshot.json")

	info := SnapshotInfo{
		ID:             snapID,
		CreatedAt:      now.Format(time.RFC3339Nano),
		Version:        ver,
		Reason:         reason,
		Dir:            snapDir,
		SettingsSHA256: settingsSHA,
		DBSHA256:       dbSHA,
		VaultKeySHA256: vaultKeySHA,
		FlowsSHA256:    flowsSHA,
		Files:          files,
	}
	metaBytes, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return SnapshotInfo{}, err
	}
	metaBytes = append(metaBytes, '\n')
	if err := writeFileAtomic(filepath.Join(snapDir, "snapshot.json"), metaBytes, 0o600); err != nil {
		return SnapshotInfo{}, err
	}

	m.mu.Lock()
	m.status.ActiveSnapshotID = info.ID
	m.mu.Unlock()
	m.persistRuntimeState(ctx)

	m.logf("system", "info", "updater.backup", "Created pre-upgrade snapshot "+info.ID, map[string]any{
		"snapshotId": info.ID,
		"version":    info.Version,
		"reason":     reason,
	})
	m.emitStatus()
	return info, nil
}

func (m *Manager) ListSnapshots() ([]SnapshotInfo, error) {
	entries, err := os.ReadDir(m.cfg.Paths.BackupsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SnapshotInfo{}, nil
		}
		return nil, err
	}
	out := make([]SnapshotInfo, 0)
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		metaPath := filepath.Join(m.cfg.Paths.BackupsDir, ent.Name(), "snapshot.json")
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var info SnapshotInfo
		if err := json.Unmarshal(raw, &info); err != nil {
			continue
		}
		info.Dir = filepath.Join(m.cfg.Paths.BackupsDir, ent.Name())
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out, nil
}

func (m *Manager) RollbackSnapshot(ctx context.Context, snapshotID string) (SnapshotInfo, error) {
	return m.rollbackSnapshot(ctx, snapshotID, false)
}

func (m *Manager) rollbackSnapshot(ctx context.Context, snapshotID string, bypassGuard bool) (SnapshotInfo, error) {
	if !bypassGuard {
		guard := m.CheckRestartGuard(ctx)
		if !guard.Allowed {
			return SnapshotInfo{}, fmt.Errorf("%w: %s", ErrGuardBlocked, strings.Join(guard.Reasons, "; "))
		}
	}
	m.backupMu.Lock()
	defer m.backupMu.Unlock()

	snaps, err := m.ListSnapshots()
	if err != nil {
		return SnapshotInfo{}, err
	}
	if len(snaps) == 0 {
		return SnapshotInfo{}, ErrSnapshotNotFound
	}
	var target *SnapshotInfo
	cleanID := strings.TrimSpace(snapshotID)
	if cleanID == "" || cleanID == "latest" {
		target = &snaps[0]
	} else {
		for i := range snaps {
			if snaps[i].ID == cleanID {
				target = &snaps[i]
				break
			}
		}
	}
	if target == nil {
		return SnapshotInfo{}, fmt.Errorf("%w: %s", ErrSnapshotNotFound, snapshotID)
	}

	settingsSrc := filepath.Join(target.Dir, "settings.json")
	dbSrc := filepath.Join(target.Dir, "routehelm.db")
	vaultKeySrc := filepath.Join(target.Dir, "vault.key")
	flowsSrc := filepath.Join(target.Dir, "flows.tar.gz")
	if target.SettingsSHA256 != "" {
		got, err := fileSHA256(settingsSrc)
		if err != nil || got != target.SettingsSHA256 {
			return SnapshotInfo{}, fmt.Errorf("snapshot settings.json integrity check failed")
		}
	}
	if target.DBSHA256 != "" {
		got, err := fileSHA256(dbSrc)
		if err != nil || got != target.DBSHA256 {
			return SnapshotInfo{}, fmt.Errorf("snapshot routehelm.db integrity check failed")
		}
	}
	hasVaultKeySnap := false
	if target.VaultKeySHA256 != "" {
		got, err := fileSHA256(vaultKeySrc)
		if err != nil || got != target.VaultKeySHA256 {
			return SnapshotInfo{}, fmt.Errorf("snapshot vault.key integrity check failed")
		}
		hasVaultKeySnap = true
	} else if _, serr := os.Stat(vaultKeySrc); serr == nil {
		hasVaultKeySnap = true
	}
	hasFlowsSnap := false
	if target.FlowsSHA256 != "" {
		got, err := fileSHA256(flowsSrc)
		if err != nil || got != target.FlowsSHA256 {
			return SnapshotInfo{}, fmt.Errorf("snapshot flows.tar.gz integrity check failed")
		}
		hasFlowsSnap = true
	} else if _, serr := os.Stat(flowsSrc); serr == nil {
		hasFlowsSnap = true
	}
	if hasFlowsSnap {
		if verr := verifyFlowsTarGzSafe(flowsSrc); verr != nil {
			return SnapshotInfo{}, fmt.Errorf("snapshot flows.tar.gz validation failed: %w", verr)
		}
	}

	// Pre-validate settings.json BEFORE touching live DB or vault.key so rollback cannot split-brain.
	if rawSettings, rerr := os.ReadFile(settingsSrc); rerr != nil {
		return SnapshotInfo{}, fmt.Errorf("read snapshot settings.json: %w", rerr)
	} else if !json.Valid(rawSettings) {
		return SnapshotInfo{}, fmt.Errorf("snapshot settings.json is not valid JSON")
	}

	// Pre-validate snapshot DB decryptability against snapshot vault.key (or active key for legacy snapshots)
	// BEFORE mutating live vault.key or calling Store.RestoreFromFile so incompatible snapshots fail cleanly.
	if m.cfg.Vault != nil && m.cfg.Store != nil {
		snapKeyForVerify := ""
		if hasVaultKeySnap {
			snapKeyForVerify = vaultKeySrc
		}
		if verr := m.cfg.Vault.VerifySnapshotDecryptable(ctx, dbSrc, snapKeyForVerify, strings.TrimSpace(m.cfg.Paths.VaultKeyPath)); verr != nil {
			return SnapshotInfo{}, fmt.Errorf("verify snapshot vault compatibility: %w", verr)
		}
	}

	// Restore SQLite DB + vault.key FIRST (Store.RestoreFromFile verifies integrity_check before swap).
	if m.cfg.Vault != nil && m.cfg.Store != nil {
		m.cfg.Vault.BeginDBSwap()
		var restoreErr error
		func() {
			ended := false
			defer func() {
				if !ended {
					// Re-bind Vault to Store's live *sql.DB in case RestoreFromFile closed & reopened it on failure.
					m.cfg.Vault.EndDBSwap(m.cfg.Store.DB())
				}
			}()
			keyPath := strings.TrimSpace(m.cfg.Paths.VaultKeyPath)
			keyBakPath := ""
			if hasVaultKeySnap && keyPath != "" {
				if _, serr := os.Stat(keyPath); serr == nil {
					keyBakPath = keyPath + ".pre_rollback.bak"
					if cerr := copyFileAtomic(keyPath, keyBakPath, 0o600); cerr != nil {
						restoreErr = fmt.Errorf("backup active vault.key: %w", cerr)
						return
					}
				}
				if cerr := copyFileAtomic(vaultKeySrc, keyPath, 0o600); cerr != nil {
					if keyBakPath != "" {
						_ = os.Remove(keyBakPath)
					}
					restoreErr = fmt.Errorf("restore vault.key: %w", cerr)
					return
				}
			}
			newDB, err := m.cfg.Store.RestoreFromFile(ctx, dbSrc)
			if err != nil {
				if keyBakPath != "" {
					_ = copyFileAtomic(keyBakPath, keyPath, 0o600)
					_ = os.Remove(keyBakPath)
				}
				restoreErr = err
				return
			}
			reloadKeyPath := ""
			if hasVaultKeySnap && keyPath != "" {
				reloadKeyPath = keyPath
			}
			ended = true
			if kerr := m.cfg.Vault.EndDBSwapWithKey(newDB, reloadKeyPath); kerr != nil {
				if keyBakPath != "" {
					_ = copyFileAtomic(keyBakPath, keyPath, 0o600)
					_ = os.Remove(keyBakPath)
				}
				restoreErr = kerr
				return
			}
			if keyBakPath != "" {
				_ = os.Remove(keyBakPath)
			}
		}()
		if restoreErr != nil {
			return SnapshotInfo{}, fmt.Errorf("restore routehelm.db: %w", restoreErr)
		}
	} else if m.cfg.Store != nil {
		if _, err := m.cfg.Store.RestoreFromFile(ctx, dbSrc); err != nil {
			return SnapshotInfo{}, fmt.Errorf("restore routehelm.db: %w", err)
		}
	}

	// Restore settings.json AFTER DB + Vault swap succeeded.
	if m.cfg.Config != nil {
		if err := m.cfg.Config.RestoreFromFile(settingsSrc); err != nil {
			return SnapshotInfo{}, fmt.Errorf("restore settings.json: %w", err)
		}
	} else {
		if err := copyFileAtomic(settingsSrc, m.cfg.Paths.SettingsPath, 0o600); err != nil {
			return SnapshotInfo{}, fmt.Errorf("restore settings.json: %w", err)
		}
	}

	// Restore flows/ directory atomically when snapshot includes flows.tar.gz.
	if hasFlowsSnap {
		flowsDir := strings.TrimSpace(m.cfg.Paths.FlowsDir)
		if flowsDir == "" && strings.TrimSpace(m.cfg.Paths.DataDir) != "" {
			flowsDir = filepath.Join(m.cfg.Paths.DataDir, "flows")
		}
		if flowsDir == "" && strings.TrimSpace(m.cfg.Paths.HomeDir) != "" {
			flowsDir = filepath.Join(m.cfg.Paths.HomeDir, "flows")
		}
		if flowsDir != "" {
			if ferr := restoreFlowsTarGzAtomic(flowsSrc, flowsDir); ferr != nil {
				return SnapshotInfo{}, fmt.Errorf("restore flows.tar.gz: %w", ferr)
			}
		}
	}

	if m.cfg.OnRollback != nil {
		m.cfg.OnRollback(ctx)
	}

	m.mu.Lock()
	m.status.ActiveSnapshotID = target.ID
	m.syncConfigFieldsLocked()
	m.mu.Unlock()

	m.logf("system", "info", "updater.rollback", "Rolled back settings.json and routehelm.db to snapshot "+target.ID, map[string]any{
		"snapshotId": target.ID,
		"version":    target.Version,
	})
	if m.cfg.Emit != nil {
		if m.cfg.Config != nil {
			m.cfg.Emit("settings:updated", m.cfg.Config.Get())
		}
		m.cfg.Emit("vault:updated", map[string]string{"rollback": target.ID})
	}
	m.emitStatus()
	return *target, nil
}

func copyFileAtomic(srcPath, dstPath string, perm os.FileMode) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dst, err := os.CreateTemp(dir, filepath.Base(dstPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := dst.Name()
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dstPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeFileAtomic(dstPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(dstPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dstPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

const maxFlowsSnapshotTotalBytes = 64 << 20

func packFlowsTarGz(flowsDir, dstArchive string) (bool, error) {
	absRoot, err := filepath.Abs(flowsDir)
	if err != nil {
		return false, err
	}
	type entry struct {
		rel  string
		full string
		info os.FileInfo
	}
	var entries []entry
	err = filepath.WalkDir(absRoot, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, rerr := filepath.Rel(absRoot, p)
		if rerr != nil || rel == "." {
			return rerr
		}
		// Never pack symlinks outside the sandbox or transient tmp files.
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		entries = append(entries, entry{
			rel:  filepath.ToSlash(rel),
			full: p,
			info: info,
		})
		return nil
	})
	if err != nil {
		return false, err
	}
	if len(entries) == 0 {
		return false, nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].rel < entries[j].rel
	})

	tmp, err := os.CreateTemp(filepath.Dir(dstArchive), "flows.*.tar.gz.tmp")
	if err != nil {
		return false, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	gz := gzip.NewWriter(tmp)
	tw := tar.NewWriter(gz)
	var totalBytes int64
	for _, e := range entries {
		hdr := &tar.Header{
			Name:    e.rel,
			Mode:    int64(e.info.Mode().Perm()),
			ModTime: e.info.ModTime().UTC(),
		}
		if e.info.IsDir() {
			hdr.Typeflag = tar.TypeDir
			hdr.Name = strings.TrimRight(e.rel, "/") + "/"
			if hdr.Mode == 0 {
				hdr.Mode = 0o700
			}
			if err := tw.WriteHeader(hdr); err != nil {
				_ = tw.Close()
				_ = gz.Close()
				_ = tmp.Close()
				return false, err
			}
			continue
		}
		if !e.info.Mode().IsRegular() {
			continue
		}
		totalBytes += e.info.Size()
		if totalBytes > maxFlowsSnapshotTotalBytes {
			_ = tw.Close()
			_ = gz.Close()
			_ = tmp.Close()
			return false, fmt.Errorf("flows snapshot exceeds %d MiB limit", maxFlowsSnapshotTotalBytes>>20)
		}
		hdr.Typeflag = tar.TypeReg
		hdr.Size = e.info.Size()
		if hdr.Mode == 0 {
			hdr.Mode = 0o600
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			_ = tmp.Close()
			return false, err
		}
		f, ferr := os.Open(e.full)
		if ferr != nil {
			_ = tw.Close()
			_ = gz.Close()
			_ = tmp.Close()
			return false, ferr
		}
		_, cerr := io.Copy(tw, io.LimitReader(f, e.info.Size()))
		_ = f.Close()
		if cerr != nil {
			_ = tw.Close()
			_ = gz.Close()
			_ = tmp.Close()
			return false, cerr
		}
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		_ = tmp.Close()
		return false, err
	}
	if err := gz.Close(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, dstArchive); err != nil {
		return false, err
	}
	cleanup = false
	return true, nil
}

func validateTarRelPath(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("illegal NUL byte in tar path %q", name)
	}
	cleaned := strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./")
	cleaned = strings.TrimRight(cleaned, "/")
	if cleaned == "" || cleaned == "." {
		return "", nil
	}
	if strings.HasPrefix(cleaned, "/") || strings.Contains(cleaned, ":") {
		return "", fmt.Errorf("illegal absolute tar path %q", name)
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == ".." {
			return "", fmt.Errorf("illegal traversal tar path %q", name)
		}
	}
	return filepath.FromSlash(cleaned), nil
}

func verifyFlowsTarGzSafe(archivePath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeDir, tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName:
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("symlinks not allowed in flows snapshot (%q)", hdr.Name)
		default:
			return fmt.Errorf("unsupported tar entry type %q in flows snapshot (%q)", hdr.Typeflag, hdr.Name)
		}
		if _, err := validateTarRelPath(hdr.Name); err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeReg {
			if hdr.Size < 0 {
				return fmt.Errorf("invalid negative tar entry size for %q", hdr.Name)
			}
			total += hdr.Size
			if total > maxFlowsSnapshotTotalBytes {
				return fmt.Errorf("flows snapshot uncompressed size exceeds %d MiB limit", maxFlowsSnapshotTotalBytes>>20)
			}
		}
	}
	return nil
}

func restoreFlowsTarGzAtomic(archivePath, flowsDir string) error {
	parentDir := filepath.Dir(flowsDir)
	if err := os.MkdirAll(parentDir, 0o700); err != nil {
		return err
	}
	stageDir, err := os.MkdirTemp(parentDir, "flows.restore.*.tmp")
	if err != nil {
		return err
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			return fmt.Errorf("symlinks not allowed in flows snapshot (%q)", hdr.Name)
		}
		rel, err := validateTarRelPath(hdr.Name)
		if err != nil {
			return err
		}
		if rel == "" {
			continue
		}
		target := filepath.Join(stageDir, rel)
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		total += hdr.Size
		if total > maxFlowsSnapshotTotalBytes {
			return fmt.Errorf("flows snapshot uncompressed size exceeds %d MiB limit", maxFlowsSnapshotTotalBytes>>20)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(tr, hdr.Size+1)); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		if mode := os.FileMode(hdr.Mode).Perm(); mode != 0 {
			_ = os.Chmod(target, mode)
		}
	}

	bakDir := flowsDir + ".pre_rollback.bak"
	_ = os.RemoveAll(bakDir)
	hadLive := false
	if _, serr := os.Stat(flowsDir); serr == nil {
		if err := os.Rename(flowsDir, bakDir); err != nil {
			return fmt.Errorf("stage existing flows dir: %w", err)
		}
		hadLive = true
	}
	if err := os.Rename(stageDir, flowsDir); err != nil {
		if hadLive {
			_ = os.Rename(bakDir, flowsDir)
		}
		return fmt.Errorf("swap restored flows dir: %w", err)
	}
	cleanupStage = false
	if hadLive {
		_ = os.RemoveAll(bakDir)
	}
	return nil
}
