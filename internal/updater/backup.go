package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

	files := []string{"settings.json", "routehelm.db", "snapshot.json"}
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
			files = []string{"settings.json", "routehelm.db", "vault.key", "snapshot.json"}
		}
	}

	info := SnapshotInfo{
		ID:             snapID,
		CreatedAt:      now.Format(time.RFC3339Nano),
		Version:        ver,
		Reason:         reason,
		Dir:            snapDir,
		SettingsSHA256: settingsSHA,
		DBSHA256:       dbSHA,
		VaultKeySHA256: vaultKeySHA,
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
