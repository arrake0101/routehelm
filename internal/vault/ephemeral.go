package vault

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"routehelm/internal/lazyre"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultEphemeralTTL       = 10 * time.Minute
	MaxEphemeralSlots         = 128
	MaxEphemeralScrubEntries  = 256
	MaxAirlockSessionSlots    = 1024
	ephemeralScrubGraceWindow = 5 * time.Minute
)

var (
	ErrEphemeralScopeForbidden = errors.New("ephemeral secret scope mismatch")

	reAirlockPlaceholder      = lazyre.Regexp{Pattern: `\{\{(SSH_PASSWORD|SSH_PRIVATE_KEY|SECRET_TOKEN)_([1-9][0-9]*)\}\}`}
	reAirlockPlaceholderExact = lazyre.Regexp{Pattern: `^\{\{(SSH_PASSWORD|SSH_PRIVATE_KEY|SECRET_TOKEN)_([1-9][0-9]*)\}\}$`}
)

// IsAirlockPlaceholder returns true if ref is an Option B session-scoped semantic placeholder
// such as "{{SSH_PASSWORD_1}}", "{{SSH_PRIVATE_KEY_1}}", or "{{SECRET_TOKEN_1}}".
func IsAirlockPlaceholder(ref string) bool {
	return reAirlockPlaceholderExact.MatchString(strings.TrimSpace(ref))
}

// IsAirlockOrEphemeralRef returns true for Option B semantic placeholders or legacy vault://ephemeral/<id> handles.
func IsAirlockOrEphemeralRef(ref string) bool {
	return IsAirlockPlaceholder(ref) || IsEphemeralVaultRef(strings.TrimSpace(ref))
}

// AirlockPlaceholderPrefix maps a Vault secret kind to its Option B semantic placeholder prefix.
func AirlockPlaceholderPrefix(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindSSHPassword:
		return "SSH_PASSWORD"
	case KindSSHPrivateKey:
		return "SSH_PRIVATE_KEY"
	default:
		return "SECRET_TOKEN"
	}
}

func airlockSlotKey(sessionID, placeholder string) string {
	return "airlock:" + strings.TrimSpace(sessionID) + ":" + strings.TrimSpace(placeholder)
}

func computeAirlockSecretHMAC(key []byte, prefix, secret string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(prefix))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(secret))
	return hex.EncodeToString(mac.Sum(nil))
}

// EphemeralMeta records non-sensitive provenance for an in-memory ephemeral secret slot.
type EphemeralMeta struct {
	SessionID   string    `json:"sessionId,omitempty"`
	ConnectorID string    `json:"connectorId,omitempty"`
	FieldPath   string    `json:"fieldPath,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// AirlockPlaceholderSummary describes an active unpromoted Option B semantic placeholder
// without ever exposing plaintext secret bytes.
type AirlockPlaceholderSummary struct {
	Placeholder string `json:"placeholder"`
	Kind        string `json:"kind"`
	HostHint    string `json:"hostHint,omitempty"`
	Hint        string `json:"hint,omitempty"`
}

type ephemeralSlot struct {
	ref              string
	ciphertext       []byte
	meta             EphemeralMeta
	lastUsed         time.Time
	lastUsedSeq      uint64
	isAirlock        bool
	placeholder      string
	kind             string
	hostHint         string
	hint             string
	secretHMAC       string
	promotedVaultRef string
}

type ephemeralScrubEntry struct {
	secret      []byte
	expiresAt   time.Time
	lastUsed    time.Time
	lastUsedSeq uint64
	isAirlock   bool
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
		if slot.isAirlock || slot.meta.ExpiresAt.IsZero() {
			continue
		}
		if now.After(slot.meta.ExpiresAt) {
			zeroBytes(slot.ciphertext)
			delete(v.ephemeralSlots, ref)
		}
	}
	scrubChanged := false
	for id, entry := range v.ephemeralScrub {
		if entry.isAirlock || entry.expiresAt.IsZero() {
			continue
		}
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
		if !entry.isAirlock && !entry.expiresAt.IsZero() {
			expNs := entry.expiresAt.UnixNano()
			if minExp == 0 || expNs < minExp {
				minExp = expNs
			}
		}
		if len(entry.secret) >= 4 {
			list = append(list, string(entry.secret))
		}
	}
	v.ephemeralNextExpiryNs.Store(minExp)
	v.ephemeralSnap.Store(buildScrubSnapshot(list))
}

func (v *Vault) countEphemeralSlotsLocked(airlockOnly bool) int {
	n := 0
	for _, slot := range v.ephemeralSlots {
		if slot.isAirlock == airlockOnly {
			n++
		}
	}
	return n
}

func (v *Vault) countEphemeralScrubLocked(airlockOnly bool) int {
	n := 0
	for _, entry := range v.ephemeralScrub {
		if entry.isAirlock == airlockOnly {
			n++
		}
	}
	return n
}

func (v *Vault) evictLRUEphemeralSlotLocked() {
	v.evictLRUSlotByKindLocked(false)
}

func (v *Vault) evictLRUSlotByKindLocked(airlockOnly bool) {
	var oldestRef string
	var oldestTime time.Time
	var oldestSeq uint64
	first := true
	for ref, slot := range v.ephemeralSlots {
		if slot.isAirlock != airlockOnly {
			continue
		}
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
		if airlockOnly {
			if entry, ok := v.ephemeralScrub[oldestRef]; ok {
				zeroBytes(entry.secret)
				delete(v.ephemeralScrub, oldestRef)
				v.rebuildEphemeralSnapLocked()
			}
		}
	}
}

func (v *Vault) evictLRUEphemeralScrubLocked() {
	var oldestID string
	var oldestTime time.Time
	var oldestSeq uint64
	first := true
	for id, entry := range v.ephemeralScrub {
		if entry.isAirlock {
			continue
		}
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
	for v.countEphemeralSlotsLocked(false) >= MaxEphemeralSlots {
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
		for v.countEphemeralScrubLocked(false) >= MaxEphemeralScrubEntries {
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

// StoreAirlockSecret encrypts an inbound user secret in memory for the lifetime of sessionID
// (never expiring mid-conversation after 10 minutes; cleaned up on session delete or Vault close)
// and returns a deterministic session-scoped Option B semantic placeholder such as
// "{{SSH_PASSWORD_1}}", "{{SSH_PRIVATE_KEY_1}}", or "{{SECRET_TOKEN_1}}".
// Identical secrets within the same session and kind reuse the exact same placeholder index.
func (v *Vault) StoreAirlockSecret(sessionID, kind, secret string) (string, error) {
	if v == nil {
		return "", errors.New("vault cannot be nil")
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return "", fmt.Errorf("%w: airlock sessionID cannot be empty", ErrEphemeralScopeForbidden)
	}
	if strings.TrimSpace(secret) == "" {
		return "", fmt.Errorf("%w: airlock secret cannot be empty", ErrInvalidSecret)
	}

	prefix := AirlockPlaceholderPrefix(kind)
	normKind := strings.TrimSpace(kind)
	if normKind == "" {
		normKind = KindGenericSecret
	}
	now := time.Now().UTC()

	v.ephemeralMu.Lock()
	if err := v.ensureEphemeralInitLocked(); err != nil {
		v.ephemeralMu.Unlock()
		return "", err
	}
	mac := computeAirlockSecretHMAC(v.ephemeralKey, prefix, secret)
	prefixTag := "{{" + prefix + "_"
	maxIdx := 0
	for k, slot := range v.ephemeralSlots {
		if !slot.isAirlock || slot.meta.SessionID != sid {
			continue
		}
		if slot.secretHMAC == mac {
			v.ephemeralSeq++
			slot.lastUsed = now
			slot.lastUsedSeq = v.ephemeralSeq
			v.ephemeralSlots[k] = slot
			ph := slot.placeholder
			v.ephemeralMu.Unlock()
			return ph, nil
		}
		if strings.HasPrefix(slot.placeholder, prefixTag) && strings.HasSuffix(slot.placeholder, "}}") {
			numStr := slot.placeholder[len(prefixTag) : len(slot.placeholder)-2]
			if n, err := strconv.Atoi(numStr); err == nil && n > maxIdx {
				maxIdx = n
			}
		}
	}

	for v.countEphemeralSlotsLocked(true) >= MaxAirlockSessionSlots {
		v.evictLRUSlotByKindLocked(true)
	}

	placeholder := fmt.Sprintf("{{%s_%d}}", prefix, maxIdx+1)
	key := airlockSlotKey(sid, placeholder)
	ct, err := encryptPayload(v.ephemeralKey, key, ScopeEphemeral, 1, SecretPayload{Secret: secret})
	if err != nil {
		v.ephemeralMu.Unlock()
		return "", err
	}
	v.ephemeralSeq++
	seq := v.ephemeralSeq
	v.ephemeralSlots[key] = ephemeralSlot{
		ref:        key,
		ciphertext: ct,
		meta: EphemeralMeta{
			SessionID: sid,
			FieldPath: normKind,
			CreatedAt: now,
		},
		lastUsed:    now,
		lastUsedSeq: seq,
		isAirlock:   true,
		placeholder: placeholder,
		kind:        normKind,
		hint:        MaskSecretPreview(secret),
		secretHMAC:  mac,
	}

	trimmed := strings.TrimSpace(secret)
	if len(trimmed) >= 4 {
		buf := make([]byte, len(trimmed))
		copy(buf, trimmed)
		v.ephemeralScrub[key] = ephemeralScrubEntry{
			secret:      buf,
			lastUsed:    now,
			lastUsedSeq: seq,
			isAirlock:   true,
		}
		if strings.Contains(trimmed, "\r") {
			lf := strings.ReplaceAll(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\r", "\n")
			if lf != trimmed && len(lf) >= 4 {
				lfBuf := make([]byte, len(lf))
				copy(lfBuf, lf)
				v.ephemeralScrub[key+":lf"] = ephemeralScrubEntry{
					secret:      lfBuf,
					lastUsed:    now,
					lastUsedSeq: seq,
					isAirlock:   true,
				}
			}
		}
		v.rebuildEphemeralSnapLocked()
	}
	v.ephemeralMu.Unlock()
	return placeholder, nil
}

// ResolveAirlockPlaceholder decrypts a session-scoped Option B semantic placeholder
// (e.g. "{{SSH_PASSWORD_1}}") strictly for its owning sessionID.
// Callers MUST restrict dereference to whitelisted host-creation/update paths only.
func (v *Vault) ResolveAirlockPlaceholder(sessionID, placeholder string) (secret string, kind string, promotedRef string, err error) {
	if v == nil {
		return "", "", "", errors.New("vault cannot be nil")
	}
	sid := strings.TrimSpace(sessionID)
	ph := strings.TrimSpace(placeholder)
	if sid == "" {
		return "", "", "", fmt.Errorf("%w: airlock sessionID is required", ErrEphemeralScopeForbidden)
	}
	if !IsAirlockPlaceholder(ph) {
		return "", "", "", fmt.Errorf("%w: %q", ErrInvalidRef, placeholder)
	}

	key := airlockSlotKey(sid, ph)
	now := time.Now().UTC()

	v.ephemeralMu.Lock()
	slot, ok := v.ephemeralSlots[key]
	if !ok || !slot.isAirlock {
		otherOwns := false
		for _, s := range v.ephemeralSlots {
			if s.isAirlock && s.placeholder == ph && s.meta.SessionID != sid {
				otherOwns = true
				break
			}
		}
		v.ephemeralMu.Unlock()
		if otherOwns {
			return "", "", "", fmt.Errorf("%w: placeholder %s belongs to another session", ErrEphemeralScopeForbidden, ph)
		}
		return "", "", "", fmt.Errorf("%w: %s", ErrCredentialNotFound, ph)
	}
	v.ephemeralSeq++
	slot.lastUsed = now
	slot.lastUsedSeq = v.ephemeralSeq
	v.ephemeralSlots[key] = slot
	keyCopy := make([]byte, len(v.ephemeralKey))
	copy(keyCopy, v.ephemeralKey)
	ctCopy := make([]byte, len(slot.ciphertext))
	copy(ctCopy, slot.ciphertext)
	kind = slot.kind
	promotedRef = slot.promotedVaultRef
	v.ephemeralMu.Unlock()
	defer zeroBytes(keyCopy)
	defer zeroBytes(ctCopy)

	payload, decErr := decryptPayload(keyCopy, key, ScopeEphemeral, 1, ctCopy)
	if decErr != nil {
		return "", "", "", decErr
	}
	return payload.Secret, kind, promotedRef, nil
}

// AnnotateAirlockPlaceholder attaches non-sensitive host/preview hints onto an existing
// session-scoped Option B airlock slot.
func (v *Vault) AnnotateAirlockPlaceholder(sessionID, placeholder, hostHint, hint string) {
	if v == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	ph := strings.TrimSpace(placeholder)
	if sid == "" || !IsAirlockPlaceholder(ph) {
		return
	}
	key := airlockSlotKey(sid, ph)
	v.ephemeralMu.Lock()
	if slot, ok := v.ephemeralSlots[key]; ok && slot.isAirlock {
		if hh := strings.TrimSpace(hostHint); hh != "" {
			slot.hostHint = hh
		}
		if h := strings.TrimSpace(hint); h != "" {
			slot.hint = h
		}
		v.ephemeralSlots[key] = slot
	}
	v.ephemeralMu.Unlock()
}

// ListActiveAirlockPlaceholders returns deterministic non-secret metadata for all active,
// unpromoted Option B airlock placeholders held in memory for sessionID.
func (v *Vault) ListActiveAirlockPlaceholders(sessionID string) []AirlockPlaceholderSummary {
	if v == nil {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	v.ephemeralMu.Lock()
	var out []AirlockPlaceholderSummary
	for _, slot := range v.ephemeralSlots {
		if !slot.isAirlock || slot.meta.SessionID != sid {
			continue
		}
		if strings.TrimSpace(slot.promotedVaultRef) != "" {
			continue
		}
		out = append(out, AirlockPlaceholderSummary{
			Placeholder: slot.placeholder,
			Kind:        slot.kind,
			HostHint:    slot.hostHint,
			Hint:        slot.hint,
		})
	}
	v.ephemeralMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].Placeholder < out[j].Placeholder
	})
	return out
}

// GetAirlockPromotedRef returns the permanent vault://ssh/<id> handle remembered for a
// session placeholder once promoted (non-sensitive metadata only).
func (v *Vault) GetAirlockPromotedRef(sessionID, placeholder string) string {
	if v == nil {
		return ""
	}
	sid := strings.TrimSpace(sessionID)
	ph := strings.TrimSpace(placeholder)
	if sid == "" || !IsAirlockPlaceholder(ph) {
		return ""
	}
	key := airlockSlotKey(sid, ph)
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	if slot, ok := v.ephemeralSlots[key]; ok && slot.isAirlock {
		return slot.promotedVaultRef
	}
	return ""
}

// HasAirlockSession reports whether Vault currently holds any in-memory airlock placeholder slots for sessionID.
func (v *Vault) HasAirlockSession(sessionID string) bool {
	if v == nil {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	for _, slot := range v.ephemeralSlots {
		if slot.isAirlock && slot.meta.SessionID == sid {
			return true
		}
	}
	return false
}

// DeleteAirlockPlaceholder zeros and removes a single Option B airlock placeholder slot
// and its associated scrub buffers for sessionID (used on targeted session rewind).
func (v *Vault) DeleteAirlockPlaceholder(sessionID, placeholder string) {
	if v == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	ph := strings.TrimSpace(placeholder)
	if sid == "" || !IsAirlockPlaceholder(ph) {
		return
	}
	key := airlockSlotKey(sid, ph)
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	scrubChanged := false
	if slot, ok := v.ephemeralSlots[key]; ok && slot.isAirlock {
		zeroBytes(slot.ciphertext)
		delete(v.ephemeralSlots, key)
	}
	for _, sk := range []string{key, key + ":lf"} {
		if entry, ok := v.ephemeralScrub[sk]; ok {
			zeroBytes(entry.secret)
			delete(v.ephemeralScrub, sk)
			scrubChanged = true
		}
	}
	if scrubChanged {
		v.rebuildEphemeralSnapLocked()
	}
}

// ClearAirlockSession immediately zeros and removes all in-memory airlock placeholders and
// session scrub buffers belonging to sessionID (called on session delete or rewind).
func (v *Vault) ClearAirlockSession(sessionID string) {
	if v == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	scrubChanged := false
	for k, slot := range v.ephemeralSlots {
		if slot.isAirlock && slot.meta.SessionID == sid {
			zeroBytes(slot.ciphertext)
			delete(v.ephemeralSlots, k)
			for _, sk := range []string{k, k + ":lf"} {
				if entry, ok := v.ephemeralScrub[sk]; ok {
					zeroBytes(entry.secret)
					delete(v.ephemeralScrub, sk)
					scrubChanged = true
				}
			}
		}
	}
	if scrubChanged {
		v.rebuildEphemeralSnapLocked()
	}
}

// ClearAllAirlockSessions zeros and removes all in-memory session airlock placeholders across all sessions.
func (v *Vault) ClearAllAirlockSessions() {
	if v == nil {
		return
	}
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	scrubChanged := false
	for k, slot := range v.ephemeralSlots {
		if slot.isAirlock {
			zeroBytes(slot.ciphertext)
			delete(v.ephemeralSlots, k)
			for _, sk := range []string{k, k + ":lf"} {
				if entry, ok := v.ephemeralScrub[sk]; ok {
					zeroBytes(entry.secret)
					delete(v.ephemeralScrub, sk)
					scrubChanged = true
				}
			}
		}
	}
	if scrubChanged {
		v.rebuildEphemeralSnapLocked()
	}
}

// Close zeros all in-memory airlock session tables, ephemeral secret slots, scrub buffers,
// and the in-memory ephemeral encryption key.
func (v *Vault) Close() error {
	if v == nil {
		return nil
	}
	v.ephemeralMu.Lock()
	defer v.ephemeralMu.Unlock()
	for k, slot := range v.ephemeralSlots {
		zeroBytes(slot.ciphertext)
		delete(v.ephemeralSlots, k)
	}
	for k, entry := range v.ephemeralScrub {
		zeroBytes(entry.secret)
		delete(v.ephemeralScrub, k)
	}
	if len(v.ephemeralKey) > 0 {
		zeroBytes(v.ephemeralKey)
		v.ephemeralKey = nil
	}
	v.rebuildEphemeralSnapLocked()
	return nil
}

// PromoteAirlockPlaceholderToSSH promotes a session-scoped Option B semantic placeholder
// directly into a permanent SQLite-backed vault://ssh/<id> credential and remembers the
// promoted vault://ssh/<id> ref on the session slot.
func (v *Vault) PromoteAirlockPlaceholderToSSH(ctx context.Context, sessionID, placeholder, label, username string) (CredentialMeta, error) {
	meta, _, err := v.PromoteAirlockPlaceholderToSSHWithPassphrase(ctx, sessionID, placeholder, "", label, username)
	return meta, err
}

// PromoteAirlockPlaceholderToSSHWithPassphrase promotes a session-scoped Option B placeholder
// (with optional passphrase) into a permanent vault://ssh/<id> credential, remembering and
// reusing the promoted vault://ssh/<id> ref within the session when still valid.
// Returns (meta, newlyCreated, err).
func (v *Vault) PromoteAirlockPlaceholderToSSHWithPassphrase(ctx context.Context, sessionID, placeholder, passphrase, label, username string) (CredentialMeta, bool, error) {
	secret, _, promotedRef, err := v.ResolveAirlockPlaceholder(sessionID, placeholder)
	if err != nil {
		return CredentialMeta{}, false, err
	}
	defer func() {
		secret = ""
		passphrase = ""
	}()

	cleanUser := strings.TrimSpace(username)
	cleanPassphrase := strings.TrimSpace(passphrase)
	if promotedRef != "" && IsValidVaultRef(promotedRef) {
		if existingPayload, existingMeta, rerr := v.Resolve(ctx, promotedRef); rerr == nil {
			if existingPayload.Secret == secret &&
				existingPayload.Passphrase == cleanPassphrase &&
				(cleanUser == "" || existingPayload.Username == "" || existingPayload.Username == cleanUser) {
				return existingMeta, false, nil
			}
		}
	}

	kind := KindSSHPassword
	if strings.Contains(secret, "-----BEGIN ") {
		kind = KindSSHPrivateKey
	}
	meta, err := v.Store(ctx, ScopeSSH, label, kind, SecretPayload{
		Secret:     secret,
		Passphrase: cleanPassphrase,
		Username:   cleanUser,
	})
	if err != nil {
		return CredentialMeta{}, false, err
	}

	key := airlockSlotKey(sessionID, placeholder)
	v.ephemeralMu.Lock()
	if slot, ok := v.ephemeralSlots[key]; ok && slot.isAirlock {
		slot.promotedVaultRef = meta.Ref
		v.ephemeralSlots[key] = slot
	}
	v.ephemeralMu.Unlock()
	return meta, true, nil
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

// PromoteEphemeralToSSHForSession enforces SessionID ownership before promoting an ephemeral handle
// (or an Option B semantic placeholder) to vault://ssh/.
func (v *Vault) PromoteEphemeralToSSHForSession(ctx context.Context, sessionID, ephemeralRef, label, username string) (CredentialMeta, error) {
	if IsAirlockPlaceholder(ephemeralRef) {
		return v.PromoteAirlockPlaceholderToSSH(ctx, sessionID, ephemeralRef, label, username)
	}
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
