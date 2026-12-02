package vault

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	DefaultEphemeralTTL       = 10 * time.Minute
	MaxEphemeralSlots         = 128
	MaxEphemeralScrubEntries  = 256
	ephemeralScrubGraceWindow = 5 * time.Minute
)

var ErrEphemeralScopeForbidden = errors.New("ephemeral secret scope mismatch")

// EphemeralMeta records non-sensitive provenance for an in-memory ephemeral secret slot.
type EphemeralMeta struct {
	SessionID   string    `json:"sessionId,omitempty"`
	ConnectorID string    `json:"connectorId,omitempty"`
	FieldPath   string    `json:"fieldPath,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

type ephemeralSlot struct {
	ref         string
	ciphertext  []byte
	meta        EphemeralMeta
	lastUsed    time.Time
	lastUsedSeq uint64
}

type ephemeralScrubEntry struct {
	secret      []byte
	expiresAt   time.Time
	lastUsed    time.Time
	lastUsedSeq uint64
}

func (v *Vault) ensureEphemeralInitLocked() error {
	if len(v.ephemeralKey) == 32 && v.ephemeralSlots != nil && v.ephemeralScrub != nil {
		return nil
	}
	if len(v.ephemeralKey) != 32 {
		key := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			return fmt.Errorf("generate ephemeral vault key: %w", err)
		}
		v.ephemeralKey = key
	}
	if v.ephemeralSlots == nil {
		v.ephemeralSlots = make(map[string]ephemeralSlot)
	}
	if v.ephemeralScrub == nil {
		v.ephemeralScrub = make(map[string]ephemeralScrubEntry)
	}
	return nil
}

func (v *Vault) pruneExpiredEphemeralLocked(now time.Time) {
	for ref, slot := range v.ephemeralSlots {
		if now.After(slot.meta.ExpiresAt) {
			zeroBytes(slot.ciphertext)
			delete(v.ephemeralSlots, ref)
		}
	}
	scrubChanged := false
	for id, entry := range v.ephemeralScrub {
		if now.After(entry.expiresAt) {
			zeroBytes(entry.secret)
			delete(v.ephemeralScrub, id)
			scrubChanged = true
		}
	}
	if scrubChanged {
		v.rebuildEphemeralSnapLocked()
	}
}

func (v *Vault) rebuildEphemeralSnapLocked() {
	n := len(v.ephemeralScrub)
	v.ephemeralScrubCount.Store(int32(n))
	if n == 0 {
		v.ephemeralNextExpiryNs.Store(0)
		v.ephemeralSnap.Store(nil)
		return
	}
	list := make([]string, 0, n)
	var minExp int64
	for _, entry := range v.ephemeralScrub {
		expNs := entry.expiresAt.UnixNano()
		if minExp == 0 || expNs < minExp {
			minExp = expNs
		}
		if len(entry.secret) >= 4 {
			list = append(list, string(entry.secret))
		}
	}
	v.ephemeralNextExpiryNs.Store(minExp)
	v.ephemeralSnap.Store(buildScrubSnapshot(list))
}

func (v *Vault) evictLRUEphemeralSlotLocked() {
	var oldestRef string
	var oldestTime time.Time
	var oldestSeq uint64
	first := true
	for ref, slot := range v.ephemeralSlots {
		t := slot.lastUsed
		if t.IsZero() {
			t = slot.meta.CreatedAt
		}
		if first || t.Before(oldestTime) || (t.Equal(oldestTime) && slot.lastUsedSeq < oldestSeq) {
			first = false
			oldestRef = ref
			oldestTime = t
			oldestSeq = slot.lastUsedSeq
		}
	}
	if oldestRef != "" {
		if slot, ok := v.ephemeralSlots[oldestRef]; ok {
			zeroBytes(slot.ciphertext)
			delete(v.ephemeralSlots, oldestRef)
		}
	}
}

func (v *Vault) evictLRUEphemeralScrubLocked() {
	var oldestID string
	var oldestTime time.Time
	var oldestSeq uint64
	first := true
	for id, entry := range v.ephemeralScrub {
		if first || entry.lastUsed.Before(oldestTime) || (entry.lastUsed.Equal(oldestTime) && entry.lastUsedSeq < oldestSeq) {
			first = false
			oldestID = id
			oldestTime = entry.lastUsed
			oldestSeq = entry.lastUsedSeq
		}
	}
	if oldestID != "" {
		if entry, ok := v.ephemeralScrub[oldestID]; ok {
			zeroBytes(entry.secret)
			delete(v.ephemeralScrub, oldestID)
			v.rebuildEphemeralSnapLocked()
		}
	}
}

// StoreEphemeral encrypts a transient secret in memory under an opaque vault://ephemeral/<id> handle.
// It is NEVER persisted to SQLite, is capacity-capped (LRU eviction), and expires after ttl (default 10m).
// Plaintext is registered in a separate TTL-bounded scrub ring (NOT persistent activeSecrets).
func (v *Vault) StoreEphemeral(secret string, ttl time.Duration, meta EphemeralMeta) (string, error) {
	if v == nil {
		return "", errors.New("vault cannot be nil")
	}
	if strings.TrimSpace(secret) == "" {
		return "", fmt.Errorf("%w: ephemeral secret cannot be empty", ErrInvalidSecret)
	}
	if ttl <= 0 {
		ttl = DefaultEphemeralTTL
	}
	id, err := randomHex(8)
	if err != nil {
		return "", err
	}
	ref := "vault://ephemeral/" + id
	now := time.Now().UTC()
	meta.SessionID = strings.TrimSpace(meta.SessionID)
	meta.ConnectorID = strings.TrimSpace(meta.ConnectorID)
	meta.CreatedAt = now
	meta.ExpiresAt = now.Add(ttl)

	v.ephemeralMu.Lock()
	if err := v.ensureEphemeralInitLocked(); err != nil {
		v.ephemeralMu.Unlock()
		return "", err
	}
	v.pruneExpiredEphemeralLocked(now)
	for len(v.ephemeralSlots) >= MaxEphemeralSlots {
		v.evictLRUEphemeralSlotLocked()
	}
	ct, err := encryptPayload(v.ephemeralKey, ref, ScopeEphemeral, 1, SecretPayload{Secret: secret})
	if err != nil {
		v.ephemeralMu.Unlock()
		return "", err
	}
	v.ephemeralSeq++
	seq := v.ephemeralSeq
	v.ephemeralSlots[ref] = ephemeralSlot{
		ref:         ref,
		ciphertext:  ct,
		meta:        meta,
		lastUsed:    now,
		lastUsedSeq: seq,
	}
	trimmed := strings.TrimSpace(secret)
	if len(trimmed) >= 4 {
		for len(v.ephemeralScrub) >= MaxEphemeralScrubEntries {
			v.evictLRUEphemeralScrubLocked()
		}
		buf := make([]byte, len(trimmed))
		copy(buf, trimmed)
		v.ephemeralScrub[ref] = ephemeralScrubEntry{
			secret:      buf,
			expiresAt:   meta.ExpiresAt.Add(ephemeralScrubGraceWindow),
			lastUsed:    now,
			lastUsedSeq: seq,
		}
		v.rebuildEphemeralSnapLocked()
	}
	v.ephemeralMu.Unlock()
	return ref, nil
}

// PeekEphemeralMeta returns non-sensitive provenance metadata for an unexpired ephemeral handle.
func (v *Vault) PeekEphemeralMeta(ref string) (EphemeralMeta, error) {
	if v == nil {
		return EphemeralMeta{}, errors.New("vault cannot be nil")
	}
	cleanRef := strings.TrimSpace(ref)
	if !IsEphemeralVaultRef(cleanRef) {
		return EphemeralMeta{}, fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}
	now := time.Now().UTC()
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	v.pruneExpiredEphemeralLocked(now)
	slot, ok := v.ephemeralSlots[cleanRef]
	if !ok {
		return EphemeralMeta{}, fmt.Errorf("%w: %s", ErrCredentialNotFound, cleanRef)
	}
	return slot.meta, nil
}

// CheckEphemeralScope enforces session and connector ownership on an ephemeral secret handle.
// When requireConnector is true (e.g. connector HTTP calls), both SessionID and ConnectorID must match.
// When requireConnector is false (e.g. vps_create_host promotion), SessionID must still match.
func (v *Vault) CheckEphemeralScope(ref, sessionID, connectorID string, requireConnector bool) (EphemeralMeta, error) {
	meta, err := v.PeekEphemeralMeta(ref)
	if err != nil {
		return EphemeralMeta{}, err
	}
	if err := validateEphemeralOwnership(meta, sessionID, connectorID, requireConnector); err != nil {
		return EphemeralMeta{}, err
	}
	return meta, nil
}

func validateEphemeralOwnership(meta EphemeralMeta, sessionID, connectorID string, requireConnector bool) error {
	wantSess := strings.TrimSpace(meta.SessionID)
	gotSess := strings.TrimSpace(sessionID)
	if wantSess != "" && gotSess != wantSess {
		return fmt.Errorf("%w: ephemeral secret belongs to another session", ErrEphemeralScopeForbidden)
	}
	if requireConnector {
		wantConn := strings.TrimSpace(meta.ConnectorID)
		gotConn := strings.TrimSpace(connectorID)
		if wantConn != "" && gotConn != wantConn {
			return fmt.Errorf("%w: ephemeral secret belongs to connector %q, not %q", ErrEphemeralScopeForbidden, wantConn, gotConn)
		}
	}
	return nil
}

// ResolveEphemeral decrypts an in-memory vault://ephemeral/<id> handle if present and unexpired.
func (v *Vault) ResolveEphemeral(ref string) (string, EphemeralMeta, error) {
	return v.resolveEphemeralInternal(ref, "", "", false, false)
}

// ResolveEphemeralScoped decrypts an ephemeral handle only if caller session/connector owns it.
func (v *Vault) ResolveEphemeralScoped(ref, sessionID, connectorID string, requireConnector bool) (string, EphemeralMeta, error) {
	return v.resolveEphemeralInternal(ref, sessionID, connectorID, true, requireConnector)
}

func (v *Vault) resolveEphemeralInternal(ref, sessionID, connectorID string, enforceScope, requireConnector bool) (string, EphemeralMeta, error) {
	if v == nil {
		return "", EphemeralMeta{}, errors.New("vault cannot be nil")
	}
	cleanRef := strings.TrimSpace(ref)
	if !IsEphemeralVaultRef(cleanRef) {
		return "", EphemeralMeta{}, fmt.Errorf("%w: %q", ErrInvalidRef, ref)
	}
	now := time.Now().UTC()

	v.ephemeralMu.Lock()
	v.pruneExpiredEphemeralLocked(now)
	slot, ok := v.ephemeralSlots[cleanRef]
	if !ok {
		v.ephemeralMu.Unlock()
		return "", EphemeralMeta{}, fmt.Errorf("%w: %s", ErrCredentialNotFound, cleanRef)
	}
	if enforceScope {
		if err := validateEphemeralOwnership(slot.meta, sessionID, connectorID, requireConnector); err != nil {
			v.ephemeralMu.Unlock()
			return "", EphemeralMeta{}, err
		}
	}
	v.ephemeralSeq++
	slot.lastUsed = now
	slot.lastUsedSeq = v.ephemeralSeq
	v.ephemeralSlots[cleanRef] = slot
	keyCopy := make([]byte, len(v.ephemeralKey))
	copy(keyCopy, v.ephemeralKey)
	ctCopy := make([]byte, len(slot.ciphertext))
	copy(ctCopy, slot.ciphertext)
	meta := slot.meta
	v.ephemeralMu.Unlock()
	defer zeroBytes(keyCopy)
	defer zeroBytes(ctCopy)

	payload, err := decryptPayload(keyCopy, cleanRef, ScopeEphemeral, 1, ctCopy)
	if err != nil {
		return "", EphemeralMeta{}, err
	}
	return payload.Secret, meta, nil
}

// DeleteEphemeral removes an ephemeral secret slot from memory immediately and zeros its buffers.
func (v *Vault) DeleteEphemeral(ref string) {
	if v == nil {
		return
	}
	cleanRef := strings.TrimSpace(ref)
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	if slot, ok := v.ephemeralSlots[cleanRef]; ok {
		zeroBytes(slot.ciphertext)
		delete(v.ephemeralSlots, cleanRef)
	}
	if entry, ok := v.ephemeralScrub[cleanRef]; ok {
		// Shorten remaining scrub grace window to 60s instead of leaking forever, or keep brief post-delete scrubbing.
		shortExpiry := time.Now().UTC().Add(60 * time.Second)
		if entry.expiresAt.After(shortExpiry) {
			entry.expiresAt = shortExpiry
			v.ephemeralScrub[cleanRef] = entry
			v.rebuildEphemeralSnapLocked()
		}
	}
}

// getEphemeralScrubSnapshot returns the cached unexpired ephemeral scrub snapshot with a lock-free
// fast path when empty or before the earliest expiry timestamp.
func (v *Vault) getEphemeralScrubSnapshot() *scrubSnapshot {
	if v == nil || v.ephemeralScrubCount.Load() == 0 {
		return nil
	}
	nextExp := v.ephemeralNextExpiryNs.Load()
	if nextExp == 0 || time.Now().UTC().UnixNano() < nextExp {
		return v.ephemeralSnap.Load()
	}
	now := time.Now().UTC()
	v.ephemeralMu.Lock()
	v.pruneExpiredEphemeralLocked(now)
	snap := v.ephemeralSnap.Load()
	v.ephemeralMu.Unlock()
	return snap
}

// collectEphemeralScrubSecrets returns unexpired ephemeral scrub values and prunes expired ones.
func (v *Vault) collectEphemeralScrubSecrets() []string {
	snap := v.getEphemeralScrubSnapshot()
	if snap == nil {
		return nil
	}
	return snap.sorted
}

// PromoteEphemeralToSSH decrypts an in-memory vault://ephemeral/<id> secret and re-encrypts it
// directly into a permanent SQLite-backed vault://ssh/<new_id> credential without ever returning plaintext.
func (v *Vault) PromoteEphemeralToSSH(ctx context.Context, ephemeralRef, label, username string) (CredentialMeta, error) {
	return v.PromoteEphemeralToSSHForSession(ctx, "", ephemeralRef, label, username)
}

// PromoteEphemeralToSSHForSession enforces SessionID ownership before promoting an ephemeral handle to vault://ssh/.
func (v *Vault) PromoteEphemeralToSSHForSession(ctx context.Context, sessionID, ephemeralRef, label, username string) (CredentialMeta, error) {
	secret, _, err := v.ResolveEphemeralScoped(ephemeralRef, sessionID, "", false)
	if err != nil {
		return CredentialMeta{}, err
	}
	kind := KindSSHPassword
	if strings.Contains(secret, "-----BEGIN ") {
		kind = KindSSHPrivateKey
	}
	meta, err := v.Store(ctx, ScopeSSH, label, kind, SecretPayload{
		Secret:   secret,
		Username: strings.TrimSpace(username),
	})
	secret = ""
	if err != nil {
		return CredentialMeta{}, err
	}
	return meta, nil
}
