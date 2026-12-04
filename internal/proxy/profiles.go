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

// ExternalProfilesIndexPath returns <DataDir>/proxy_profiles/index.json.
func ExternalProfilesIndexPath(dataDir string) string {
	return filepath.Join(dataDir, externalProfilesDirName, externalProfilesIndexName)
}

type externalProfilesIndex struct {
	Profiles []ExternalProxyProfile `json:"profiles"`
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
			idx.Profiles[i].Path = absPath
			idx.Profiles[i].UpdatedAt = now
			if err := writeExternalProfilesIndex(m.dataDir, idx); err != nil {
				return ExternalProxyProfile{}, err
			}
			return idx.Profiles[i], nil
		}
	}

	prof := ExternalProxyProfile{
		ID:        uuid.NewString(),
		Name:      displayName,
		Path:      absPath,
		UpdatedAt: now,
	}
	idx.Profiles = append(idx.Profiles, prof)
	if err := writeExternalProfilesIndex(m.dataDir, idx); err != nil {
		return ExternalProxyProfile{}, err
	}
	return prof, nil
}

// ListExternalProfiles returns all registered external .json/.jsonc profiles.
func (m *Manager) ListExternalProfiles() ([]ExternalProxyProfile, error) {
	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return nil, err
	}
	out := make([]ExternalProxyProfile, len(idx.Profiles))
	copy(out, idx.Profiles)
	return out, nil
}

// DeleteExternalProfile removes a registered external profile by ID from index.json
// without deleting the user's underlying config file on disk.
func (m *Manager) DeleteExternalProfile(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("profile id is required")
	}

	m.profilesMu.Lock()
	defer m.profilesMu.Unlock()

	idx, err := readExternalProfilesIndex(m.dataDir)
	if err != nil {
		return err
	}
	filtered := make([]ExternalProxyProfile, 0, len(idx.Profiles))
	for _, p := range idx.Profiles {
		if p.ID == id {
			continue
		}
		filtered = append(filtered, p)
	}
	idx.Profiles = filtered
	return writeExternalProfilesIndex(m.dataDir, idx)
}

func readExternalProfilesIndex(dataDir string) (externalProfilesIndex, error) {
	if strings.TrimSpace(dataDir) == "" {
		return externalProfilesIndex{Profiles: []ExternalProxyProfile{}}, nil
	}
	p := ExternalProfilesIndexPath(dataDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return externalProfilesIndex{Profiles: []ExternalProxyProfile{}}, nil
		}
		return externalProfilesIndex{}, fmt.Errorf("read external profiles index: %w", err)
	}
	var idx externalProfilesIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return externalProfilesIndex{}, fmt.Errorf("parse external profiles index: %w", err)
	}
	if idx.Profiles == nil {
		idx.Profiles = []ExternalProxyProfile{}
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
