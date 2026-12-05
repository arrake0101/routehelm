package proxy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	externalProfilesDirName   = "proxy_profiles"
	externalProfilesIndexName = "index.json"
	maxExternalProfileBytes   = 4 * 1024 * 1024
)

// ExternalProfilesDir returns <DataDir>/proxy_profiles.
func ExternalProfilesDir(dataDir string) string {
	return filepath.Join(dataDir, externalProfilesDirName)
}

// ExternalProfilesIndexPath returns <DataDir>/proxy_profiles/index.json.
func ExternalProfilesIndexPath(dataDir string) string {
	return filepath.Join(dataDir, externalProfilesDirName, externalProfilesIndexName)
}

// ManagedProfileFilePath returns <DataDir>/proxy_profiles/<id>.json.
func ManagedProfileFilePath(dataDir, id string) string {
	return filepath.Join(dataDir, externalProfilesDirName, strings.TrimSpace(id)+".json")
}

// BuiltinSnapshotFilePath returns <DataDir>/proxy_profiles/builtin_<profileId>.json after validating profileID.
func BuiltinSnapshotFilePath(dataDir, profileID string) (string, error) {
	cleanID := strings.TrimSpace(profileID)
	if cleanID == "" {
		return "", fmt.Errorf("%w: builtin profile id is required", ErrInvalidProfilePath)
	}
	if strings.ContainsAny(cleanID, `/\:*?"<>|`+"\x00") || strings.Contains(cleanID, "..") {
		return "", fmt.Errorf("%w: invalid builtin profile id %q", ErrInvalidProfilePath, profileID)
	}
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("dataDir is required to locate builtin profile snapshot")
	}
	return filepath.Join(dataDir, externalProfilesDirName, "builtin_"+cleanID+".json"), nil
}

// IsManagedProfileFile reports whether filePath resides strictly inside <DataDir>/proxy_profiles/
// (excluding index.json).
func IsManagedProfileFile(dataDir, filePath string) bool {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(filePath) == "" {
		return false
	}
	dirAbs, err := filepath.Abs(ExternalProfilesDir(dataDir))
	if err != nil {
		return false
	}
	fileAbs, err := filepath.Abs(filePath)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dirAbs, fileAbs)
	if err != nil || rel == "" || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return false
	}
	if strings.EqualFold(filepath.Base(fileAbs), externalProfilesIndexName) {
		return false
	}
	return true
}

type externalProfileRecord struct {
	ExternalProxyProfile
	AuthSecretRef string `json:"authSecretRef,omitempty"`
}

type externalProfilesIndex struct {
	Profiles        []externalProfileRecord               `json:"profiles"`
	BuiltinProfiles map[string]BuiltinProfileSnapshotMeta `json:"builtinProfiles,omitempty"`
}

func normalizeExternalProfileRecord(rec *externalProfileRecord) {
	if rec == nil {
		return
	}
	t := strings.ToLower(strings.TrimSpace(rec.Type))
	if t != ProfileTypeRemote {
		t = ProfileTypeLocal
	}
	rec.Type = t
	if rec.Type == ProfileTypeRemote {
		rec.RemoteURL = ScrubRemoteURL(rec.RemoteURL)
		rec.AutoUpdateIntervalMinutes = NormalizeAutoUpdateIntervalMinutes(rec.AutoUpdateIntervalMinutes)
	} else {
		rec.RemoteURL = ""
		rec.AutoUpdate = false
		rec.AutoUpdateIntervalMinutes = 0
		rec.LastUpdated = ""
		rec.AuthSecretRef = ""
	}
}

// UniqueProfileName returns desired if unused among existing records (excluding excludeID),
// otherwise appends " (1)", " (2)", ... until unique (case-insensitive).
func UniqueProfileName(existing []ExternalProxyProfile, desired, excludeID string) string {
	base := strings.TrimSpace(desired)
	if base == "" {
		base = "Profile"
	}
	used := make(map[string]struct{}, len(existing))
	for _, p := range existing {
		if excludeID != "" && p.ID == excludeID {
			continue
		}
		if n := strings.ToLower(strings.TrimSpace(p.Name)); n != "" {
			used[n] = struct{}{}
		}
	}
	if _, exists := used[strings.ToLower(base)]; !exists {
		return base
	}
	for i := 1; i < 10000; i++ {
		cand := fmt.Sprintf("%s (%d)", base, i)
		if _, exists := used[strings.ToLower(cand)]; !exists {
			return cand
		}
	}
	return fmt.Sprintf("%s (%s)", base, uuid.NewString()[:8])
}

// ValidateExternalProfilePath ensures path points to a readable local .json/.jsonc file
// and rejects UNC paths, NUL bytes, directories, oversized files, and RouteHelm internal files.
func ValidateExternalProfilePath(filePath string) (string, error) {
	raw := strings.TrimSpace(filePath)
	if raw == "" {
		return "", fmt.Errorf("%w: path is empty", ErrInvalidProfilePath)
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("%w: path contains NUL byte", ErrInvalidProfilePath)
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, `//`) {
		return "", fmt.Errorf("%w: UNC network paths are not permitted", ErrInvalidProfilePath)
	}
	absPath, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidProfilePath, err)
	}
	ext := strings.ToLower(filepath.Ext(absPath))
	if ext != ".json" && ext != ".jsonc" {
		return "", fmt.Errorf("%w: only .json and .jsonc files are supported", ErrInvalidProfilePath)
	}
	lowerSlash := strings.ToLower(filepath.ToSlash(absPath))
	base := strings.ToLower(filepath.Base(absPath))
	if base == "settings.json" ||
		strings.HasPrefix(base, "vault.key") ||
		strings.HasSuffix(base, ".db") ||
		strings.Contains(lowerSlash, "/backups/") {
		return "", fmt.Errorf("%w: RouteHelm internal files cannot be imported as proxy profiles", ErrInvalidProfilePath)
	}

	st, err := os.Stat(absPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidProfilePath, err)
	}
	if st.IsDir() {
		return "", fmt.Errorf("%w: path is a directory", ErrInvalidProfilePath)
	}
	if st.Size() > maxExternalProfileBytes {
		return "", fmt.Errorf("%w: file exceeds 4 MiB limit", ErrInvalidProfilePath)
	}
	return absPath, nil
}

// RegisterExternalProfile validates and registers an external .json/.jsonc profile in
// <DataDir>/proxy_profiles/index.json. Re-registering the same path updates its name and timestamp.
func (m *Manager) RegisterExternalProfile(name, filePath string) (ExternalProxyProfile, error) {
	absPath, err := ValidateExternalProfilePath(filePath)
	if err != nil {
		return ExternalProxyProfile{}, err
	}

	displayName := strings.TrimSpace(name)
	if displayName == "" {
		displayName = strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
	}

	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return ExternalProxyProfile{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)

	for i := range idx.Profiles {
		if strings.EqualFold(filepath.Clean(idx.Profiles[i].Path), filepath.Clean(absPath)) {
			idx.Profiles[i].Name = displayName
			idx.Profiles[i].Type = ProfileTypeLocal
			idx.Profiles[i].Path = absPath
			idx.Profiles[i].UpdatedAt = now
			normalizeExternalProfileRecord(&idx.Profiles[i])
			if err := writeExternalProfilesIndex(m.dataDir, idx); err != nil {
				return ExternalProxyProfile{}, err
			}
			return idx.Profiles[i].ExternalProxyProfile, nil
		}
	}

	rec := externalProfileRecord{
		ExternalProxyProfile: ExternalProxyProfile{
			ID:        uuid.NewString(),
			Name:      displayName,
			Type:      ProfileTypeLocal,
			Path:      absPath,
			UpdatedAt: now,
		},
	}
	normalizeExternalProfileRecord(&rec)
	idx.Profiles = append(idx.Profiles, rec)
	if err := writeExternalProfilesIndex(m.dataDir, idx); err != nil {
		return ExternalProxyProfile{}, err
	}
	return rec.ExternalProxyProfile, nil
}

// UpsertManagedProfile creates or updates a managed local/remote profile record in index.json.
func (m *Manager) UpsertManagedProfile(prof ExternalProxyProfile, authSecretRef string, deduplicateName bool) (ExternalProxyProfile, error) {
	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return ExternalProxyProfile{}, err
	}

	existingDTOs := make([]ExternalProxyProfile, len(idx.Profiles))
	for i := range idx.Profiles {
		existingDTOs[i] = idx.Profiles[i].ExternalProxyProfile
	}

	rec := externalProfileRecord{
		ExternalProxyProfile: prof,
		AuthSecretRef:        strings.TrimSpace(authSecretRef),
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = uuid.NewString()
	}
	if deduplicateName {
		rec.Name = UniqueProfileName(existingDTOs, rec.Name, rec.ID)
	}
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	normalizeExternalProfileRecord(&rec)

	replaced := false
	for i := range idx.Profiles {
		if idx.Profiles[i].ID == rec.ID {
			idx.Profiles[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		idx.Profiles = append(idx.Profiles, rec)
	}
	if err := writeExternalProfilesIndex(m.dataDir, idx); err != nil {
		return ExternalProxyProfile{}, err
	}
	return rec.ExternalProxyProfile, nil
}

// WriteManagedProfileContent atomically writes profile bytes (0600) to <DataDir>/proxy_profiles/<id>.json.
func (m *Manager) WriteManagedProfileContent(id string, content []byte) (string, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return "", fmt.Errorf("%w: profile id is required", ErrInvalidProfilePath)
	}
	if strings.TrimSpace(m.dataDir) == "" {
		return "", fmt.Errorf("dataDir is required to persist managed profile content")
	}
	if len(content) > maxExternalProfileBytes {
		return "", fmt.Errorf("%w: profile content exceeds 4 MiB limit", ErrInvalidProfilePath)
	}
	targetPath := ManagedProfileFilePath(m.dataDir, cleanID)
	if err := writeFileAtomic(targetPath, content, 0o600); err != nil {
		return "", fmt.Errorf("write managed profile content: %w", err)
	}
	return targetPath, nil
}

// ListExternalProfiles returns all registered external .json/.jsonc profiles (scrubbed DTOs).
func (m *Manager) ListExternalProfiles() ([]ExternalProxyProfile, error) {
	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return nil, err
	}
	out := make([]ExternalProxyProfile, len(idx.Profiles))
	for i := range idx.Profiles {
		out[i] = idx.Profiles[i].ExternalProxyProfile
	}
	return out, nil
}

// GetExternalProfileRecord looks up a profile by ID and returns its DTO plus internal authSecretRef.
func (m *Manager) GetExternalProfileRecord(id string) (ExternalProxyProfile, string, bool, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return ExternalProxyProfile{}, "", false, fmt.Errorf("profile id is required")
	}
	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return ExternalProxyProfile{}, "", false, err
	}
	for _, rec := range idx.Profiles {
		if rec.ID == cleanID {
			return rec.ExternalProxyProfile, rec.AuthSecretRef, true, nil
		}
	}
	return ExternalProxyProfile{}, "", false, nil
}

// ListAuthSecretRefs returns a map of profileID -> vault:// authSecretRef for all remote profiles
// carrying Vault-backed Basic-Auth credentials.
func (m *Manager) ListAuthSecretRefs() (map[string]string, error) {
	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, rec := range idx.Profiles {
		if ref := strings.TrimSpace(rec.AuthSecretRef); ref != "" {
			out[rec.ID] = ref
		}
	}
	return out, nil
}

// ReadExternalProfileContent reads the raw JSON/JSONC content (<= 4 MiB) of a registered profile.
func (m *Manager) ReadExternalProfileContent(id string) (string, error) {
	prof, _, found, err := m.GetExternalProfileRecord(id)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("%w: external profile %q not found", ErrInvalidProfilePath, strings.TrimSpace(id))
	}
	absPath, err := ValidateExternalProfilePath(prof.Path)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidProfilePath, err)
	}
	if len(raw) > maxExternalProfileBytes {
		return "", fmt.Errorf("%w: file exceeds 4 MiB limit", ErrInvalidProfilePath)
	}
	return string(raw), nil
}

// DeleteExternalProfile removes a registered external profile by ID from index.json
// and deletes its managed <DataDir>/proxy_profiles/<id>.json file when managed.
func (m *Manager) DeleteExternalProfile(id string) error {
	_, _, _, err := m.DeleteExternalProfileWithMeta(id)
	return err
}

// DeleteExternalProfileWithMeta deletes a profile from index.json, removes its managed file
// if stored inside <DataDir>/proxy_profiles/, and returns its deleted path and authSecretRef.
func (m *Manager) DeleteExternalProfileWithMeta(id string) (deletedPath, authSecretRef string, removedManagedFile bool, err error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", "", false, fmt.Errorf("profile id is required")
	}

	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return "", "", false, err
	}
	filtered := make([]externalProfileRecord, 0, len(idx.Profiles))
	for _, p := range idx.Profiles {
		if p.ID == id {
			deletedPath = p.Path
			authSecretRef = p.AuthSecretRef
			continue
		}
		filtered = append(filtered, p)
	}
	idx.Profiles = filtered
	if err := writeExternalProfilesIndex(m.dataDir, idx); err != nil {
		return "", "", false, err
	}

	if deletedPath != "" && IsManagedProfileFile(m.dataDir, deletedPath) {
		if rerr := os.Remove(deletedPath); rerr == nil {
			removedManagedFile = true
		}
	}
	return deletedPath, authSecretRef, removedManagedFile, nil
}

// WriteBuiltinProfileSnapshot atomically pins a compiled built-in SubscriptionProfile snapshot (0600)
// to <DataDir>/proxy_profiles/builtin_<profileId>.json and records its version & update metadata.
func (m *Manager) WriteBuiltinProfileSnapshot(profileID string, content []byte, loadedVersion int) (BuiltinProfileSnapshotMeta, error) {
	cleanID := strings.TrimSpace(profileID)
	targetPath, err := BuiltinSnapshotFilePath(m.dataDir, cleanID)
	if err != nil {
		return BuiltinProfileSnapshotMeta{}, err
	}
	if len(content) == 0 {
		return BuiltinProfileSnapshotMeta{}, fmt.Errorf("%w: builtin snapshot content is empty", ErrInvalidProfilePath)
	}
	if len(content) > maxExternalProfileBytes {
		return BuiltinProfileSnapshotMeta{}, fmt.Errorf("%w: builtin snapshot content exceeds 4 MiB limit", ErrInvalidProfilePath)
	}
	if err := writeFileAtomic(targetPath, content, 0o600); err != nil {
		return BuiltinProfileSnapshotMeta{}, fmt.Errorf("write builtin profile snapshot: %w", err)
	}

	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return BuiltinProfileSnapshotMeta{}, err
	}
	if idx.BuiltinProfiles == nil {
		idx.BuiltinProfiles = make(map[string]BuiltinProfileSnapshotMeta)
	}
	meta := idx.BuiltinProfiles[cleanID]
	meta.ProfileID = cleanID
	meta.SnapshotPath = targetPath
	meta.LoadedVersion = loadedVersion
	meta.LastUpdated = time.Now().UTC().Format(time.RFC3339)
	meta.AutoUpdateIntervalMinutes = NormalizeAutoUpdateIntervalMinutes(meta.AutoUpdateIntervalMinutes)
	idx.BuiltinProfiles[cleanID] = meta
	if err := writeExternalProfilesIndex(m.dataDir, idx); err != nil {
		return BuiltinProfileSnapshotMeta{}, err
	}
	return meta, nil
}

// GetBuiltinProfileMeta returns the persisted snapshot metadata for a built-in SubscriptionProfile.
func (m *Manager) GetBuiltinProfileMeta(profileID string) (BuiltinProfileSnapshotMeta, bool, error) {
	cleanID := strings.TrimSpace(profileID)
	if cleanID == "" {
		return BuiltinProfileSnapshotMeta{}, false, nil
	}
	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return BuiltinProfileSnapshotMeta{}, false, err
	}
	meta, ok := idx.BuiltinProfiles[cleanID]
	if !ok {
		return BuiltinProfileSnapshotMeta{}, false, nil
	}
	meta.AutoUpdateIntervalMinutes = NormalizeAutoUpdateIntervalMinutes(meta.AutoUpdateIntervalMinutes)
	return meta, true, nil
}

// ListBuiltinProfileMetas returns all persisted built-in profile snapshot metadata entries.
func (m *Manager) ListBuiltinProfileMetas() ([]BuiltinProfileSnapshotMeta, error) {
	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return nil, err
	}
	out := make([]BuiltinProfileSnapshotMeta, 0, len(idx.BuiltinProfiles))
	for _, meta := range idx.BuiltinProfiles {
		meta.AutoUpdateIntervalMinutes = NormalizeAutoUpdateIntervalMinutes(meta.AutoUpdateIntervalMinutes)
		out = append(out, meta)
	}
	return out, nil
}

// UpdateBuiltinProfileSettings persists autoUpdate and interval settings for a built-in SubscriptionProfile.
func (m *Manager) UpdateBuiltinProfileSettings(profileID string, autoUpdate bool, intervalMinutes int) (BuiltinProfileSnapshotMeta, error) {
	cleanID := strings.TrimSpace(profileID)
	snapPath, err := BuiltinSnapshotFilePath(m.dataDir, cleanID)
	if err != nil {
		return BuiltinProfileSnapshotMeta{}, err
	}
	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return BuiltinProfileSnapshotMeta{}, err
	}
	if idx.BuiltinProfiles == nil {
		idx.BuiltinProfiles = make(map[string]BuiltinProfileSnapshotMeta)
	}
	meta := idx.BuiltinProfiles[cleanID]
	meta.ProfileID = cleanID
	if strings.TrimSpace(meta.SnapshotPath) == "" {
		if st, serr := os.Stat(snapPath); serr == nil && !st.IsDir() {
			meta.SnapshotPath = snapPath
		}
	}
	meta.AutoUpdate = autoUpdate
	meta.AutoUpdateIntervalMinutes = NormalizeAutoUpdateIntervalMinutes(intervalMinutes)
	idx.BuiltinProfiles[cleanID] = meta
	if err := writeExternalProfilesIndex(m.dataDir, idx); err != nil {
		return BuiltinProfileSnapshotMeta{}, err
	}
	return meta, nil
}

func readExternalProfilesIndex(dataDir string) (externalProfilesIndex, error) {
	if strings.TrimSpace(dataDir) == "" {
		return externalProfilesIndex{Profiles: []externalProfileRecord{}}, nil
	}
	p := ExternalProfilesIndexPath(dataDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return externalProfilesIndex{Profiles: []externalProfileRecord{}}, nil
		}
		return externalProfilesIndex{}, fmt.Errorf("read external profiles index: %w", err)
	}
	var idx externalProfilesIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return externalProfilesIndex{}, fmt.Errorf("parse external profiles index: %w", err)
	}
	if idx.Profiles == nil {
		idx.Profiles = []externalProfileRecord{}
	}
	if idx.BuiltinProfiles == nil {
		idx.BuiltinProfiles = make(map[string]BuiltinProfileSnapshotMeta)
	}
	for i := range idx.Profiles {
		normalizeExternalProfileRecord(&idx.Profiles[i])
	}
	return idx, nil
}

func writeExternalProfilesIndex(dataDir string, idx externalProfilesIndex) error {
	if strings.TrimSpace(dataDir) == "" {
		return fmt.Errorf("dataDir is required to persist external profiles")
	}
	raw, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(ExternalProfilesIndexPath(dataDir), raw, 0o600)
}
