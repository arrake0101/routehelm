package vault

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	KindSSHPassword     = "ssh_password"
	KindSSHPrivateKey   = "ssh_private_key"
	KindProbeSecret     = "probe_secret"
	KindLLMAPIKey       = "llm_api_key"
	KindAPIKey          = "api_key"
	KindProxySecret     = "proxy_secret"
	KindConnectorSecret = "connector_secret"
	KindWebshareKey     = "webshare_key"
	KindGenericSecret   = "generic_secret"

	ScopeSSH       = "ssh"
	ScopeProviders = "providers"
	ScopeScripts   = "scripts"
	ScopeGeneric   = "generic"
	ScopeAPI       = "api"
	ScopeProxy     = "proxy"
	ScopeSecret    = "secret"
	ScopeConnector = "connector"
	ScopeEphemeral = "ephemeral"
)

var (
	ErrCredentialInUse    = errors.New("credential is still referenced")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrInvalidRef         = errors.New("invalid vault reference handle")
	ErrInvalidSecret      = errors.New("invalid secret payload")
	ErrInvalidBackup      = errors.New("invalid encrypted backup payload")
)

var (
	reValidVaultRef     = regexp.MustCompile(`^vault://(ssh|providers|scripts|generic|api|proxy|secret|connector)/([a-zA-Z0-9._-]+)$`)
	reEphemeralVaultRef = regexp.MustCompile(`^vault://ephemeral/([a-zA-Z0-9._-]+)$`)
	rePEMBoundary       = regexp.MustCompile(`-----BEGIN ([A-Z0-9 ]*PRIVATE KEY)-----([\s\S]+?)-----END ([A-Z0-9 ]*PRIVATE KEY)-----`)
)

// SecretPayload holds sensitive fields stored encrypted inside SQLite.
// It must NEVER be serialized directly to UI responses, logs, or settings.json.
type SecretPayload struct {
	Secret     string `json:"secret"`
	Passphrase string `json:"passphrase,omitempty"`
	Username   string `json:"username,omitempty"`
}

// CredentialMeta exposes only non-sensitive metadata and an opaque vault:// handle.
type CredentialMeta struct {
	Ref        string `json:"ref"`
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	Hint       string `json:"hint"`
	KeyVersion int    `json:"keyVersion"`
	LegacyRef  string `json:"legacyRef,omitempty"`
	RefCount   int    `json:"refCount"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

// CredentialRefUsage describes an owner referencing a vault:// handle.
type CredentialRefUsage struct {
	CredRef   string `json:"credRef"`
	OwnerType string `json:"ownerType"`
	OwnerID   string `json:"ownerId"`
	Field     string `json:"field"`
	CreatedAt string `json:"createdAt"`
}

// SettingsRefScanner discovers vault:// references held outside SQLite (e.g. settings.json).
type SettingsRefScanner func(ctx context.Context) (map[string][]CredentialRefUsage, error)

// Vault provides DPAPI/Argon2id + AES-256-GCM encrypted credential storage backed by SQLite.
type Vault struct {
	db            *sql.DB
	masterKey     []byte
	keyVersion    int
	activeSecrets map[string]struct{}
	refScanner    SettingsRefScanner
	mu            sync.RWMutex

	ephemeralMu    sync.Mutex
	ephemeralKey   []byte
	ephemeralSlots map[string]ephemeralSlot
}

// EnsureSchema creates credentials and credential_refs tables if opened standalone.
func EnsureSchema(db *sql.DB) error {
	if db == nil {
		return errors.New("vault db cannot be nil")
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS credentials (
	ref TEXT PRIMARY KEY,
	label TEXT NOT NULL,
	kind TEXT NOT NULL,
	hint TEXT NOT NULL,
	ciphertext BLOB NOT NULL,
	key_version INTEGER NOT NULL DEFAULT 1,
	legacy_ref TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS credential_refs (
	cred_ref TEXT NOT NULL REFERENCES credentials(ref) ON DELETE RESTRICT,
	owner_type TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	field TEXT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (cred_ref, owner_type, owner_id, field)
);`
	_, err := db.Exec(ddl)
	return err
}

// Open initializes or loads the wrapped 32-byte master key at masterKeyPath and opens the Vault.
func Open(db *sql.DB, masterKeyPath string) (*Vault, error) {
	if db == nil {
		return nil, errors.New("vault db cannot be nil")
	}
	if strings.TrimSpace(masterKeyPath) == "" {
		return nil, errors.New("masterKeyPath cannot be empty")
	}
	if err := EnsureSchema(db); err != nil {
		return nil, fmt.Errorf("ensure vault schema: %w", err)
	}

	var masterKey []byte
	protected, err := os.ReadFile(masterKeyPath)
	if err == nil {
		masterKey, err = unprotectMasterKey(protected, masterKeyPath)
		if err != nil {
			return nil, fmt.Errorf("unwrap master key %s: %w", masterKeyPath, err)
		}
		if len(masterKey) != 32 {
			return nil, fmt.Errorf("invalid master key length %d", len(masterKey))
		}
	} else if errors.Is(err, os.ErrNotExist) {
		masterKey = make([]byte, 32)
		if _, rerr := io.ReadFull(rand.Reader, masterKey); rerr != nil {
			return nil, fmt.Errorf("generate master key: %w", rerr)
		}
		blob, perr := protectMasterKey(masterKey, masterKeyPath)
		if perr != nil {
			return nil, fmt.Errorf("protect master key: %w", perr)
		}
		if merr := os.MkdirAll(filepath.Dir(masterKeyPath), 0o700); merr != nil {
			return nil, fmt.Errorf("mkdir master key dir: %w", merr)
		}
		if werr := writeFileAtomic(masterKeyPath, blob, 0o600); werr != nil {
			return nil, fmt.Errorf("write master key: %w", werr)
		}
	} else {
		return nil, fmt.Errorf("read master key %s: %w", masterKeyPath, err)
	}

	return OpenWithKey(db, masterKey)
}

// OpenWithKey creates a Vault using an explicit 32-byte AES-256 master key.
func OpenWithKey(db *sql.DB, key32 []byte) (*Vault, error) {
	if db == nil {
		return nil, errors.New("vault db cannot be nil")
	}
	if len(key32) != 32 {
		return nil, fmt.Errorf("master key must be 32 bytes, got %d", len(key32))
	}
	if err := EnsureSchema(db); err != nil {
		return nil, fmt.Errorf("ensure vault schema: %w", err)
	}
	keyCopy := make([]byte, 32)
	copy(keyCopy, key32)

	maxVer := 1
	var dbMax sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(key_version) FROM credentials`).Scan(&dbMax); err == nil && dbMax.Valid && dbMax.Int64 > 0 {
		maxVer = int(dbMax.Int64)
	}

	v := &Vault{
		db:            db,
		masterKey:     keyCopy,
		keyVersion:    maxVer,
		activeSecrets: make(map[string]struct{}),
	}
	v.warmupActiveSecrets(context.Background())
	return v, nil
}

// SetSettingsRefScanner registers a callback that inspects settings.json for vault:// references.
func (v *Vault) SetSettingsRefScanner(fn SettingsRefScanner) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.refScanner = fn
}

// SetDB updates the underlying *sql.DB handle (e.g. after live snapshot rollback) and refreshes active secret cache.
func (v *Vault) SetDB(db *sql.DB) {
	if v == nil || db == nil {
		return
	}
	_ = EnsureSchema(db)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.db = db
	v.activeSecrets = make(map[string]struct{})
	v.warmupActiveSecrets(context.Background())
}

// BeginDBSwap acquires Vault's write lock to quiesce all in-flight v.db operations
// before the shared *sql.DB handle is closed and replaced during live rollback.
// Callers MUST pair BeginDBSwap with EndDBSwap.
func (v *Vault) BeginDBSwap() {
	if v == nil {
		return
	}
	v.mu.Lock()
}

// EndDBSwap installs the replacement *sql.DB handle (if non-nil) and releases the write lock
// acquired by BeginDBSwap.
func (v *Vault) EndDBSwap(db *sql.DB) {
	if v == nil {
		return
	}
	defer v.mu.Unlock()
	if db != nil {
		_ = EnsureSchema(db)
		v.db = db
		v.activeSecrets = make(map[string]struct{})
		v.warmupActiveSecrets(context.Background())
	}
}

// IsValidVaultRef returns true if ref matches a persistent vault://<scope>/<id> with no traversal segments.
func IsValidVaultRef(ref string) bool {
	if strings.Contains(ref, "..") || strings.Contains(ref, "\\") {
		return false
	}
	m := reValidVaultRef.FindStringSubmatch(ref)
	if len(m) != 3 {
		return false
	}
	id := m[2]
	return id != "." && id != ".." && !strings.HasPrefix(id, ".")
}

// IsEphemeralVaultRef returns true if ref matches vault://ephemeral/<id> with no traversal segments.
func IsEphemeralVaultRef(ref string) bool {
	if strings.Contains(ref, "..") || strings.Contains(ref, "\\") {
		return false
	}
	m := reEphemeralVaultRef.FindStringSubmatch(ref)
	if len(m) != 2 {
		return false
	}
	id := m[1]
	return id != "." && id != ".." && !strings.HasPrefix(id, ".")
}

// IsAnyVaultRef returns true for both persistent vault:// refs and in-memory vault://ephemeral/ handles.
func IsAnyVaultRef(ref string) bool {
	return IsValidVaultRef(ref) || IsEphemeralVaultRef(ref)
}

// ValidateAndNormalizePayload validates secret material and normalizes CRLF on PEM private keys.
func ValidateAndNormalizePayload(kind string, payload SecretPayload) (SecretPayload, error) {
	normKind := normalizeKind(kind)
	out := SecretPayload{
		Secret:     payload.Secret,
		Passphrase: strings.TrimSpace(payload.Passphrase),
		Username:   strings.TrimSpace(payload.Username),
	}
	if normKind == KindSSHPrivateKey {
		out.Secret = strings.ReplaceAll(strings.TrimSpace(payload.Secret), "\r\n", "\n")
		m := rePEMBoundary.FindStringSubmatch(out.Secret)
		if len(m) < 4 || m[1] != m[3] || strings.TrimSpace(m[2]) == "" {
			return SecretPayload{}, fmt.Errorf("%w: invalid PEM private key boundaries", ErrInvalidSecret)
		}
		return out, nil
	}
	if strings.TrimSpace(out.Secret) == "" {
		return SecretPayload{}, fmt.Errorf("%w: secret cannot be empty", ErrInvalidSecret)
	}
	return out, nil
}

// BuildSafeHint creates a UTF-8 safe masked hint without slicing raw multi-byte runes.
func BuildSafeHint(kind, secret string) string {
	trimmed := strings.ToValidUTF8(strings.TrimSpace(secret), "?")
	if trimmed == "" {
		return "****"
	}
	if normalizeKind(kind) == KindSSHPrivateKey {
		if idx := strings.Index(trimmed, "-----BEGIN "); idx >= 0 {
			rest := trimmed[idx+len("-----BEGIN "):]
			if end := strings.Index(rest, "-----"); end > 0 {
				return "PEM:" + strings.TrimSpace(rest[:end])
			}
		}
		return "PEM:key"
	}
	runes := []rune(trimmed)
	if len(runes) <= 4 {
		return "****"
	}
	return "****" + string(runes[len(runes)-2:])
}

// Store encrypts payload and creates a new vault://<scope>/<id> credential entry.
func (v *Vault) Store(ctx context.Context, scope, label, kind string, payload SecretPayload) (CredentialMeta, error) {
	normScope := normalizeScope(scope, kind)
	id, err := randomHex(4)
	if err != nil {
		return CredentialMeta{}, err
	}
	ref := fmt.Sprintf("vault://%s/%s", normScope, id)
	return v.StoreWithRef(ctx, ref, label, kind, "", payload)
}

// StoreWithRef encrypts payload under an explicit valid vault:// handle (used for idempotent imports).
func (v *Vault) StoreWithRef(ctx context.Context, ref, label, kind, legacyRef string, payload SecretPayload) (CredentialMeta, error) {
	if !IsValidVaultRef(ref) {
		return CredentialMeta{}, fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}
	normKind := normalizeKind(kind)
	normPayload, err := ValidateAndNormalizePayload(normKind, payload)
	if err != nil {
		return CredentialMeta{}, err
	}
	cleanLabel := strings.ToValidUTF8(strings.TrimSpace(label), "?")
	if cleanLabel == "" {
		cleanLabel = normKind
	}
	hint := BuildSafeHint(normKind, normPayload.Secret)

	v.mu.Lock()
	defer v.mu.Unlock()

	keyVer := v.keyVersion
	ct, err := encryptPayload(v.masterKey, ref, normKind, keyVer, normPayload)
	if err != nil {
		return CredentialMeta{}, err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = v.db.ExecContext(ctx, `
INSERT INTO credentials (ref, label, kind, hint, ciphertext, key_version, legacy_ref, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(ref) DO UPDATE SET
	label = excluded.label,
	kind = excluded.kind,
	hint = excluded.hint,
	ciphertext = excluded.ciphertext,
	key_version = excluded.key_version,
	legacy_ref = CASE WHEN excluded.legacy_ref != '' THEN excluded.legacy_ref ELSE credentials.legacy_ref END,
	updated_at = excluded.updated_at
`, ref, cleanLabel, normKind, hint, ct, keyVer, strings.TrimSpace(legacyRef), now, now)
	if err != nil {
		return CredentialMeta{}, fmt.Errorf("upsert credential: %w", err)
	}

	v.trackSecretLocked(normPayload)

	var createdAt string
	_ = v.db.QueryRowContext(ctx, `SELECT created_at FROM credentials WHERE ref = ?`, ref).Scan(&createdAt)
	if createdAt == "" {
		createdAt = now
	}
	return CredentialMeta{
		Ref:        ref,
		Label:      cleanLabel,
		Kind:       normKind,
		Hint:       hint,
		KeyVersion: keyVer,
		LegacyRef:  strings.TrimSpace(legacyRef),
		RefCount:   0,
		CreatedAt:  createdAt,
		UpdatedAt:  now,
	}, nil
}

// Resolve decrypts the secret payload for internal Go execution only.
func (v *Vault) Resolve(ctx context.Context, ref string) (SecretPayload, CredentialMeta, error) {
	if !IsValidVaultRef(ref) {
		return SecretPayload{}, CredentialMeta{}, fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}

	v.mu.RLock()
	masterKey := make([]byte, len(v.masterKey))
	copy(masterKey, v.masterKey)
	var (
		meta       CredentialMeta
		ciphertext []byte
		err        error
	)
	if v.db == nil {
		err = errors.New("vault db cannot be nil")
	} else {
		err = v.db.QueryRowContext(ctx, `
SELECT ref, label, kind, hint, ciphertext, key_version, legacy_ref, created_at, updated_at
FROM credentials WHERE ref = ?
`, ref).Scan(&meta.Ref, &meta.Label, &meta.Kind, &meta.Hint, &ciphertext, &meta.KeyVersion, &meta.LegacyRef, &meta.CreatedAt, &meta.UpdatedAt)
	}
	v.mu.RUnlock()
	defer zeroBytes(masterKey)

	if errors.Is(err, sql.ErrNoRows) {
		return SecretPayload{}, CredentialMeta{}, fmt.Errorf("%w: %s", ErrCredentialNotFound, ref)
	}
	if err != nil {
		return SecretPayload{}, CredentialMeta{}, fmt.Errorf("query credential: %w", err)
	}

	payload, err := decryptPayload(masterKey, meta.Ref, meta.Kind, meta.KeyVersion, ciphertext)
	if err != nil {
		return SecretPayload{}, CredentialMeta{}, err
	}

	v.mu.Lock()
	v.trackSecretLocked(payload)
	v.mu.Unlock()

	refs, _ := v.ListReferences(ctx, ref)
	meta.RefCount = len(refs)
	return payload, meta, nil
}

// ListMeta returns non-sensitive metadata for all stored credentials (never plaintext secrets).
func (v *Vault) ListMeta(ctx context.Context, kindFilter string) ([]CredentialMeta, error) {
	extRefs := v.scanSettingsRefs(ctx)

	query := `
SELECT c.ref, c.label, c.kind, c.hint, c.key_version, c.legacy_ref, c.created_at, c.updated_at,
       (SELECT COUNT(*) FROM credential_refs r WHERE r.cred_ref = c.ref) AS db_refs
FROM credentials c`
	var args []any
	if strings.TrimSpace(kindFilter) != "" {
		query += ` WHERE c.kind = ?`
		args = append(args, normalizeKind(kindFilter))
	}
	query += ` ORDER BY c.updated_at DESC, c.ref ASC`

	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.db == nil {
		return nil, errors.New("vault db cannot be nil")
	}
	rows, err := v.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	defer rows.Close()

	out := make([]CredentialMeta, 0)
	for rows.Next() {
		var m CredentialMeta
		var dbRefs int
		if err := rows.Scan(&m.Ref, &m.Label, &m.Kind, &m.Hint, &m.KeyVersion, &m.LegacyRef, &m.CreatedAt, &m.UpdatedAt, &dbRefs); err != nil {
			return nil, err
		}
		m.Hint = strings.ToValidUTF8(m.Hint, "?")
		m.RefCount = dbRefs + len(extRefs[m.Ref])
		out = append(out, m)
	}
	return out, rows.Err()
}

// RotateCredential updates the encrypted secret payload while preserving the vault:// handle and bindings.
func (v *Vault) RotateCredential(ctx context.Context, ref string, newPayload SecretPayload) (CredentialMeta, error) {
	if !IsValidVaultRef(ref) {
		return CredentialMeta{}, fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	var label, kind, legacyRef, createdAt string
	err := v.db.QueryRowContext(ctx, `SELECT label, kind, legacy_ref, created_at FROM credentials WHERE ref = ?`, ref).
		Scan(&label, &kind, &legacyRef, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CredentialMeta{}, fmt.Errorf("%w: %s", ErrCredentialNotFound, ref)
	}
	if err != nil {
		return CredentialMeta{}, err
	}

	normPayload, err := ValidateAndNormalizePayload(kind, newPayload)
	if err != nil {
		return CredentialMeta{}, err
	}
	hint := BuildSafeHint(kind, normPayload.Secret)
	keyVer := v.keyVersion
	ct, err := encryptPayload(v.masterKey, ref, kind, keyVer, normPayload)
	if err != nil {
		return CredentialMeta{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := v.db.ExecContext(ctx, `
UPDATE credentials SET hint = ?, ciphertext = ?, key_version = ?, updated_at = ? WHERE ref = ?
`, hint, ct, keyVer, now, ref); err != nil {
		return CredentialMeta{}, fmt.Errorf("rotate credential: %w", err)
	}

	v.trackSecretLocked(normPayload)
	refs, _ := v.listReferencesLocked(ctx, ref)
	return CredentialMeta{
		Ref:        ref,
		Label:      label,
		Kind:       kind,
		Hint:       hint,
		KeyVersion: keyVer,
		LegacyRef:  legacyRef,
		RefCount:   len(refs),
		CreatedAt:  createdAt,
		UpdatedAt:  now,
	}, nil
}

// RotateMasterKey generates a new 32-byte master key, re-encrypts all credentials atomically in SQLite,
// and atomically replaces masterKeyPath.
func (v *Vault) RotateMasterKey(ctx context.Context, masterKeyPath string) error {
	if strings.TrimSpace(masterKeyPath) == "" {
		return errors.New("masterKeyPath cannot be empty")
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	newKey := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, newKey); err != nil {
		return fmt.Errorf("generate new master key: %w", err)
	}
	newVersion := v.keyVersion + 1

	tx, err := v.db.BeginTx(ctx, nil)
	if err != nil {
		zeroBytes(newKey)
		return err
	}
	defer tx.Rollback()

	type rowItem struct {
		ref    string
		kind   string
		keyVer int
		ct     []byte
	}
	rows, err := tx.QueryContext(ctx, `SELECT ref, kind, key_version, ciphertext FROM credentials`)
	if err != nil {
		zeroBytes(newKey)
		return err
	}
	var items []rowItem
	for rows.Next() {
		var it rowItem
		if err := rows.Scan(&it.ref, &it.kind, &it.keyVer, &it.ct); err != nil {
			rows.Close()
			zeroBytes(newKey)
			return err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		zeroBytes(newKey)
		return err
	}
	rows.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, it := range items {
		payload, err := decryptPayload(v.masterKey, it.ref, it.kind, it.keyVer, it.ct)
		if err != nil {
			zeroBytes(newKey)
			return fmt.Errorf("decrypt %s during master key rotation: %w", it.ref, err)
		}
		newCT, err := encryptPayload(newKey, it.ref, it.kind, newVersion, payload)
		if err != nil {
			zeroBytes(newKey)
			return fmt.Errorf("re-encrypt %s during master key rotation: %w", it.ref, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE credentials SET ciphertext = ?, key_version = ?, updated_at = ? WHERE ref = ?`,
			newCT, newVersion, now, it.ref); err != nil {
			zeroBytes(newKey)
			return err
		}
	}

	blob, err := protectMasterKey(newKey, masterKeyPath)
	if err != nil {
		zeroBytes(newKey)
		return fmt.Errorf("protect new master key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(masterKeyPath), 0o700); err != nil {
		zeroBytes(newKey)
		return err
	}
	stagingPath := masterKeyPath + ".tmp"
	if err := os.WriteFile(stagingPath, blob, 0o600); err != nil {
		zeroBytes(newKey)
		return fmt.Errorf("stage rotated master key: %w", err)
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(stagingPath)
		zeroBytes(newKey)
		return err
	}
	if err := os.Rename(stagingPath, masterKeyPath); err != nil {
		zeroBytes(newKey)
		return fmt.Errorf("activate rotated master key: %w", err)
	}

	zeroBytes(v.masterKey)
	v.masterKey = newKey
	v.keyVersion = newVersion
	return nil
}

// BindReference records an active dependency on a vault:// credential.
func (v *Vault) BindReference(ctx context.Context, ref, ownerType, ownerID, field string) error {
	if !IsValidVaultRef(ref) {
		return fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.db == nil {
		return errors.New("vault db cannot be nil")
	}
	_, err := v.db.ExecContext(ctx, `
INSERT INTO credential_refs (cred_ref, owner_type, owner_id, field, created_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(cred_ref, owner_type, owner_id, field) DO NOTHING
`, ref, strings.TrimSpace(ownerType), strings.TrimSpace(ownerID), strings.TrimSpace(field), now)
	return err
}

// UnbindReference removes a dependency record on a vault:// credential.
func (v *Vault) UnbindReference(ctx context.Context, ref, ownerType, ownerID, field string) error {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.db == nil {
		return errors.New("vault db cannot be nil")
	}
	_, err := v.db.ExecContext(ctx, `
DELETE FROM credential_refs WHERE cred_ref = ? AND owner_type = ? AND owner_id = ? AND field = ?
`, ref, strings.TrimSpace(ownerType), strings.TrimSpace(ownerID), strings.TrimSpace(field))
	return err
}

// ListReferences returns all DB and settings.json owners referencing ref.
func (v *Vault) ListReferences(ctx context.Context, ref string) ([]CredentialRefUsage, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.listReferencesLocked(ctx, ref)
}

func (v *Vault) listReferencesLocked(ctx context.Context, ref string) ([]CredentialRefUsage, error) {
	rows, err := v.db.QueryContext(ctx, `
SELECT cred_ref, owner_type, owner_id, field, created_at
FROM credential_refs WHERE cred_ref = ? ORDER BY owner_type, owner_id, field
`, ref)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]CredentialRefUsage, 0)
	for rows.Next() {
		var u CredentialRefUsage
		if err := rows.Scan(&u.CredRef, &u.OwnerType, &u.OwnerID, &u.Field, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if v.refScanner != nil {
		if ext, err := v.refScanner(ctx); err == nil {
			out = append(out, ext[ref]...)
		}
	}
	return out, nil
}

// Delete deletes a credential ONLY if zero DB or settings.json references exist.
func (v *Vault) Delete(ctx context.Context, ref string) error {
	if !IsValidVaultRef(ref) {
		return fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	refs, err := v.listReferencesLocked(ctx, ref)
	if err != nil {
		return err
	}
	if len(refs) > 0 {
		return fmt.Errorf("%w: %s has %d active references", ErrCredentialInUse, ref, len(refs))
	}

	res, err := v.db.ExecContext(ctx, `DELETE FROM credentials WHERE ref = ?`, ref)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return fmt.Errorf("%w: %s", ErrCredentialNotFound, ref)
	}
	return nil
}

// CleanupOrphans removes only credentials with zero references in both SQLite and settings.json.
func (v *Vault) CleanupOrphans(ctx context.Context) ([]string, error) {
	extRefs := v.scanSettingsRefs(ctx)

	v.mu.Lock()
	defer v.mu.Unlock()

	rows, err := v.db.QueryContext(ctx, `
SELECT c.ref FROM credentials c
WHERE NOT EXISTS (SELECT 1 FROM credential_refs r WHERE r.cred_ref = c.ref)
ORDER BY c.ref
`)
	if err != nil {
		return nil, err
	}
	var candidates []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			rows.Close()
			return nil, err
		}
		if len(extRefs[ref]) == 0 {
			candidates = append(candidates, ref)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	deleted := make([]string, 0, len(candidates))
	for _, ref := range candidates {
		if _, err := v.db.ExecContext(ctx, `DELETE FROM credentials WHERE ref = ?`, ref); err == nil {
			deleted = append(deleted, ref)
		}
	}
	return deleted, nil
}

type backupEntry struct {
	Ref       string        `json:"ref"`
	Label     string        `json:"label"`
	Kind      string        `json:"kind"`
	LegacyRef string        `json:"legacyRef,omitempty"`
	Payload   SecretPayload `json:"payload"`
	CreatedAt string        `json:"createdAt"`
	UpdatedAt string        `json:"updatedAt"`
}

type backupEnvelope struct {
	Version    int           `json:"version"`
	ExportedAt string        `json:"exportedAt"`
	Items      []backupEntry `json:"items"`
}

// ExportEncryptedBackup exports all credentials into a passphrase-protected RHK1 envelope.
func (v *Vault) ExportEncryptedBackup(ctx context.Context, passphrase string) ([]byte, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, fmt.Errorf("%w: backup passphrase cannot be empty", ErrInvalidBackup)
	}

	env := backupEnvelope{
		Version:    1,
		ExportedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Items:      make([]backupEntry, 0),
	}

	if err := func() error {
		v.mu.RLock()
		defer v.mu.RUnlock()
		if v.db == nil {
			return errors.New("vault db cannot be nil")
		}
		masterKey := make([]byte, len(v.masterKey))
		copy(masterKey, v.masterKey)
		defer zeroBytes(masterKey)

		rows, err := v.db.QueryContext(ctx, `
SELECT ref, label, kind, ciphertext, key_version, legacy_ref, created_at, updated_at
FROM credentials ORDER BY ref
`)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var (
				ref, label, kind, legacyRef, createdAt, updatedAt string
				keyVer                                            int
				ct                                                []byte
			)
			if err := rows.Scan(&ref, &label, &kind, &ct, &keyVer, &legacyRef, &createdAt, &updatedAt); err != nil {
				return err
			}
			payload, err := decryptPayload(masterKey, ref, kind, keyVer, ct)
			if err != nil {
				return fmt.Errorf("decrypt %s for backup: %w", ref, err)
			}
			env.Items = append(env.Items, backupEntry{
				Ref:       ref,
				Label:     label,
				Kind:      kind,
				LegacyRef: legacyRef,
				Payload:   payload,
				CreatedAt: createdAt,
				UpdatedAt: updatedAt,
			})
		}
		return rows.Err()
	}(); err != nil {
		return nil, err
	}

	raw, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(raw)
	return SealWithPassphrase(raw, passphrase)
}

// ImportEncryptedBackup decrypts an RHK1 backup and restores entries into Vault.
func (v *Vault) ImportEncryptedBackup(ctx context.Context, blob []byte, passphrase string) (int, error) {
	raw, err := OpenWithPassphrase(blob, passphrase)
	if err != nil {
		return 0, err
	}
	defer zeroBytes(raw)

	var env backupEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, fmt.Errorf("%w: decode backup json: %v", ErrInvalidBackup, err)
	}
	count := 0
	for _, it := range env.Items {
		if _, err := v.StoreWithRef(ctx, it.Ref, it.Label, it.Kind, it.LegacyRef, it.Payload); err != nil {
			return count, fmt.Errorf("restore %s: %w", it.Ref, err)
		}
		count++
	}
	return count, nil
}

// ExportEncryptedBackupBase64 is a convenience wrapper returning a base64 RHK1 backup string.
func (v *Vault) ExportEncryptedBackupBase64(ctx context.Context, passphrase string) (string, error) {
	blob, err := v.ExportEncryptedBackup(ctx, passphrase)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(blob), nil
}

// ImportEncryptedBackupBase64 decodes base64 and restores an RHK1 backup.
func (v *Vault) ImportEncryptedBackupBase64(ctx context.Context, b64 string, passphrase string) (int, error) {
	blob, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return 0, fmt.Errorf("%w: decode backup base64: %v", ErrInvalidBackup, err)
	}
	return v.ImportEncryptedBackup(ctx, blob, passphrase)
}

// DecryptLegacyCiphertext decrypts a legacy AES-256-GCM record using legacy AAD `ref|kind`.
func DecryptLegacyCiphertext(legacyMasterKey []byte, legacyRef, kind string, blob []byte) (SecretPayload, error) {
	if len(legacyMasterKey) != 32 {
		return SecretPayload{}, errors.New("invalid legacy master key length")
	}
	block, err := aes.NewCipher(legacyMasterKey)
	if err != nil {
		return SecretPayload{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return SecretPayload{}, err
	}
	ns := gcm.NonceSize()
	if len(blob) <= ns {
		return SecretPayload{}, errors.New("legacy ciphertext too short")
	}
	aad := []byte(legacyRef + "|" + kind)
	plain, err := gcm.Open(nil, blob[:ns], blob[ns:], aad)
	if err != nil {
		return SecretPayload{}, err
	}
	defer zeroBytes(plain)

	var p SecretPayload
	if err := json.Unmarshal(plain, &p); err != nil {
		return SecretPayload{}, err
	}
	p.Secret = strings.ToValidUTF8(p.Secret, "?")
	p.Passphrase = strings.ToValidUTF8(p.Passphrase, "?")
	p.Username = strings.ToValidUTF8(p.Username, "?")
	return p, nil
}

func (v *Vault) scanSettingsRefs(ctx context.Context) map[string][]CredentialRefUsage {
	v.mu.RLock()
	fn := v.refScanner
	v.mu.RUnlock()
	if fn == nil {
		return nil
	}
	res, err := fn(ctx)
	if err != nil {
		return nil
	}
	return res
}

func (v *Vault) warmupActiveSecrets(ctx context.Context) {
	rows, err := v.db.QueryContext(ctx, `SELECT ref, kind, ciphertext, key_version FROM credentials`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var ref, kind string
		var ct []byte
		var ver int
		if err := rows.Scan(&ref, &kind, &ct, &ver); err != nil {
			continue
		}
		if p, err := decryptPayload(v.masterKey, ref, kind, ver, ct); err == nil {
			v.trackSecretLocked(p)
		}
	}
}

func (v *Vault) trackSecretLocked(p SecretPayload) {
	for _, s := range []string{p.Secret, p.Passphrase} {
		s = strings.TrimSpace(s)
		if len(s) >= 4 && utf8.ValidString(s) {
			v.activeSecrets[s] = struct{}{}
		}
	}
}

func encryptPayload(masterKey []byte, ref, kind string, keyVersion int, payload SecretPayload) ([]byte, error) {
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(plain)

	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	aad := []byte(fmt.Sprintf("%s|%s|v%d", ref, kind, keyVersion))
	ct := gcm.Seal(nil, nonce, plain, aad)
	out := make([]byte, 0, len(nonce)+len(ct))
	out = append(out, nonce...)
	out = append(out, ct...)
	return out, nil
}

func decryptPayload(masterKey []byte, ref, kind string, keyVersion int, blob []byte) (SecretPayload, error) {
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return SecretPayload{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return SecretPayload{}, err
	}
	ns := gcm.NonceSize()
	if len(blob) <= ns {
		return SecretPayload{}, errors.New("ciphertext too short")
	}
	aad := []byte(fmt.Sprintf("%s|%s|v%d", ref, kind, keyVersion))
	plain, err := gcm.Open(nil, blob[:ns], blob[ns:], aad)
	if err != nil {
		return SecretPayload{}, fmt.Errorf("decrypt credential %s: %w", ref, err)
	}
	defer zeroBytes(plain)

	var out SecretPayload
	if err := json.Unmarshal(plain, &out); err != nil {
		return SecretPayload{}, err
	}
	return out, nil
}

func normalizeKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindSSHPassword:
		return KindSSHPassword
	case KindSSHPrivateKey:
		return KindSSHPrivateKey
	case KindProbeSecret:
		return KindProbeSecret
	case KindLLMAPIKey:
		return KindLLMAPIKey
	case KindAPIKey:
		return KindAPIKey
	case KindProxySecret:
		return KindProxySecret
	case KindConnectorSecret:
		return KindConnectorSecret
	case KindWebshareKey:
		return KindWebshareKey
	default:
		return KindGenericSecret
	}
}

func normalizeScope(scope, kind string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case ScopeSSH:
		return ScopeSSH
	case ScopeProviders:
		return ScopeProviders
	case ScopeScripts:
		return ScopeScripts
	case ScopeGeneric:
		return ScopeGeneric
	case ScopeAPI:
		return ScopeAPI
	case ScopeProxy:
		return ScopeProxy
	case ScopeSecret:
		return ScopeSecret
	case ScopeConnector:
		return ScopeConnector
	}
	switch normalizeKind(kind) {
	case KindSSHPassword, KindSSHPrivateKey:
		return ScopeSSH
	case KindAPIKey:
		return ScopeAPI
	case KindProxySecret:
		return ScopeProxy
	case KindConnectorSecret:
		return ScopeConnector
	case KindLLMAPIKey, KindWebshareKey:
		return ScopeProviders
	case KindProbeSecret:
		return ScopeScripts
	default:
		return ScopeGeneric
	}
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
