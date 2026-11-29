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

const DefaultEphemeralTTL = 10 * time.Minute

// EphemeralMeta records non-sensitive provenance for an in-memory ephemeral secret slot.
type EphemeralMeta struct {
	ConnectorID string    `json:"connectorId,omitempty"`
	FieldPath   string    `json:"fieldPath,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

type ephemeralSlot struct {
	ref        string
	ciphertext []byte
	meta       EphemeralMeta
}

func (v *Vault) ensureEphemeralInitLocked() error {
	if len(v.ephemeralKey) == 32 && v.ephemeralSlots != nil {
		return nil
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return fmt.Errorf("generate ephemeral vault key: %w", err)
	}
	v.ephemeralKey = key
	v.ephemeralSlots = make(map[string]ephemeralSlot)
	return nil
}

func (v *Vault) pruneExpiredEphemeralLocked(now time.Time) {
	for ref, slot := range v.ephemeralSlots {
		if now.After(slot.meta.ExpiresAt) {
			zeroBytes(slot.ciphertext)
			delete(v.ephemeralSlots, ref)
		}
	}
}

// StoreEphemeral encrypts a transient secret in memory under an opaque vault://ephemeral/<id> handle.
// It is NEVER persisted to SQLite and automatically expires after ttl (default 10 minutes).
// Plaintext is also registered with activeSecrets so ScrubText redacts it everywhere.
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
	meta.CreatedAt = now
	meta.ExpiresAt = now.Add(ttl)

	v.ephemeralMu.Lock()
	if err := v.ensureEphemeralInitLocked(); err != nil {
		v.ephemeralMu.Unlock()
		return "", err
	}
	v.pruneExpiredEphemeralLocked(now)
	ct, err := encryptPayload(v.ephemeralKey, ref, ScopeEphemeral, 1, SecretPayload{Secret: secret})
	if err != nil {
		v.ephemeralMu.Unlock()
		return "", err
	}
	v.ephemeralSlots[ref] = ephemeralSlot{
		ref:        ref,
		ciphertext: ct,
		meta:       meta,
	}
	v.ephemeralMu.Unlock()

	v.mu.Lock()
	v.trackSecretLocked(SecretPayload{Secret: secret})
	v.mu.Unlock()
	return ref, nil
}

// ResolveEphemeral decrypts an in-memory vault://ephemeral/<id> handle if present and unexpired.
func (v *Vault) ResolveEphemeral(ref string) (string, EphemeralMeta, error) {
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
	keyCopy := make([]byte, len(v.ephemeralKey))
	copy(keyCopy, v.ephemeralKey)
	ctCopy := make([]byte, len(slot.ciphertext))
	copy(ctCopy, slot.ciphertext)
	meta := slot.meta
	v.ephemeralMu.Unlock()
	defer zeroBytes(keyCopy)

	payload, err := decryptPayload(keyCopy, cleanRef, ScopeEphemeral, 1, ctCopy)
	if err != nil {
		return "", EphemeralMeta{}, err
	}
	return payload.Secret, meta, nil
}

// DeleteEphemeral removes an ephemeral secret slot from memory immediately.
func (v *Vault) DeleteEphemeral(ref string) {
	if v == nil {
		return
	}
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	if slot, ok := v.ephemeralSlots[strings.TrimSpace(ref)]; ok {
		zeroBytes(slot.ciphertext)
		delete(v.ephemeralSlots, strings.TrimSpace(ref))
	}
}

// PromoteEphemeralToSSH decrypts an in-memory vault://ephemeral/<id> secret and re-encrypts it
// directly into a permanent SQLite-backed vault://ssh/<new_id> credential without ever returning plaintext.
func (v *Vault) PromoteEphemeralToSSH(ctx context.Context, ephemeralRef, label, username string) (CredentialMeta, error) {
	secret, _, err := v.ResolveEphemeral(ephemeralRef)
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
