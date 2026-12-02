package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	AutoTagDimNetEnv = "net_env"
	AutoTagDimIPType = "ip_type"
	AutoTagDimIPRisk = "ip_risk"
	AutoTagDimUnlock = "unlock"
	AutoTagDimSpeed  = "speed"
	AutoTagDimProbe  = "probe"
)

// CanonicalAutoTagDims defines the fixed, restrained display order for the 6 auto-tag dimensions.
var CanonicalAutoTagDims = []string{
	AutoTagDimNetEnv,
	AutoTagDimIPType,
	AutoTagDimIPRisk,
	AutoTagDimUnlock,
	AutoTagDimSpeed,
	AutoTagDimProbe,
}

type AutoTagEntry struct {
	Value     string `json:"value"`
	LabelZh   string `json:"labelZh"`
	LabelEn   string `json:"labelEn"`
	Tone      string `json:"tone"` // "success" | "primary" | "warn" | "danger" | "neutral"
	Source    string `json:"source"`
	UpdatedAt string `json:"updatedAt"`
}

type HostAutoTags struct {
	Dims  map[string]AutoTagEntry `json:"dims"`
	Muted []string                `json:"muted,omitempty"`
}

func IsValidAutoTagDim(dim string) bool {
	switch strings.ToLower(strings.TrimSpace(dim)) {
	case AutoTagDimNetEnv, AutoTagDimIPType, AutoTagDimIPRisk, AutoTagDimUnlock, AutoTagDimSpeed, AutoTagDimProbe:
		return true
	default:
		return false
	}
}

func normalizeAutoTagTone(tone string) string {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "success", "primary", "warn", "danger", "neutral":
		return strings.ToLower(strings.TrimSpace(tone))
	default:
		return "neutral"
	}
}

func normalizeMutedAutoTagDims(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	want := make(map[string]bool, len(in))
	for _, raw := range in {
		d := strings.ToLower(strings.TrimSpace(raw))
		if IsValidAutoTagDim(d) {
			want[d] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	out := make([]string, 0, len(want))
	for _, dim := range CanonicalAutoTagDims {
		if want[dim] {
			out = append(out, dim)
		}
	}
	return out
}

// ParseHostAutoTags parses hosts.auto_tags_json defensively and guarantees a non-nil Dims map.
func ParseHostAutoTags(raw string) HostAutoTags {
	out := HostAutoTags{
		Dims: make(map[string]AutoTagEntry),
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return out
	}
	var parsed HostAutoTags
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return out
	}
	for k, v := range parsed.Dims {
		dim := strings.ToLower(strings.TrimSpace(k))
		if !IsValidAutoTagDim(dim) || strings.TrimSpace(v.Value) == "" {
			continue
		}
		v.Value = strings.TrimSpace(v.Value)
		v.LabelZh = strings.TrimSpace(v.LabelZh)
		v.LabelEn = strings.TrimSpace(v.LabelEn)
		if v.LabelZh == "" {
			v.LabelZh = v.Value
		}
		if v.LabelEn == "" {
			v.LabelEn = v.LabelZh
		}
		v.Tone = normalizeAutoTagTone(v.Tone)
		v.Source = strings.TrimSpace(v.Source)
		v.UpdatedAt = strings.TrimSpace(v.UpdatedAt)
		out.Dims[dim] = v
	}
	out.Muted = normalizeMutedAutoTagDims(parsed.Muted)
	return out
}

// MarshalHostAutoTags encodes HostAutoTags cleanly for SQLite persistence.
func MarshalHostAutoTags(at HostAutoTags) string {
	clean := HostAutoTags{
		Dims:  make(map[string]AutoTagEntry, len(at.Dims)),
		Muted: normalizeMutedAutoTagDims(at.Muted),
	}
	for k, v := range at.Dims {
		dim := strings.ToLower(strings.TrimSpace(k))
		if !IsValidAutoTagDim(dim) || strings.TrimSpace(v.Value) == "" {
			continue
		}
		v.Value = strings.TrimSpace(v.Value)
		v.Tone = normalizeAutoTagTone(v.Tone)
		clean.Dims[dim] = v
	}
	if len(clean.Dims) == 0 && len(clean.Muted) == 0 {
		return "{}"
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ActiveAutoTags returns only non-muted dimension entries from hosts.auto_tags_json.
func ActiveAutoTags(raw string) map[string]AutoTagEntry {
	at := ParseHostAutoTags(raw)
	mutedSet := make(map[string]bool, len(at.Muted))
	for _, m := range at.Muted {
		mutedSet[m] = true
	}
	active := make(map[string]AutoTagEntry, len(at.Dims))
	for dim, entry := range at.Dims {
		if mutedSet[dim] {
			continue
		}
		active[dim] = entry
	}
	return active
}

// OrderedActiveAutoTags returns non-muted auto-tag entries in canonical 6-dimension display order.
func OrderedActiveAutoTags(raw string) []AutoTagEntry {
	active := ActiveAutoTags(raw)
	if len(active) == 0 {
		return nil
	}
	out := make([]AutoTagEntry, 0, len(active))
	for _, dim := range CanonicalAutoTagDims {
		if entry, ok := active[dim]; ok {
			out = append(out, entry)
		}
	}
	return out
}

// GetHostAutoTags reads only hosts.auto_tags_json for a host without loading heavy probe/facts columns.
func (s *Store) GetHostAutoTags(ctx context.Context, hostID string) (HostAutoTags, error) {
	if s == nil {
		return HostAutoTags{}, errStoreClosed
	}
	id := strings.TrimSpace(hostID)
	if id == "" {
		return HostAutoTags{}, fmt.Errorf("%w: empty host id", ErrHostNotFound)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return HostAutoTags{}, errStoreClosed
	}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT auto_tags_json FROM hosts WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return HostAutoTags{}, fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	if err != nil {
		return HostAutoTags{}, err
	}
	return ParseHostAutoTags(raw), nil
}

// UpsertHostAutoTags idempotently merges per-dimension auto-tags and removes cleared dimensions
// on hosts.auto_tags_json. It NEVER modifies hosts.tags_json and NEVER un-mutes muted dimensions.
func (s *Store) UpsertHostAutoTags(ctx context.Context, hostID string, patch map[string]AutoTagEntry, removeDims []string) (HostRecord, error) {
	if s == nil {
		return HostRecord{}, errStoreClosed
	}
	id := strings.TrimSpace(hostID)
	if id == "" {
		return HostRecord{}, fmt.Errorf("%w: empty host id", ErrHostNotFound)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return HostRecord{}, errStoreClosed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return HostRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var currentRaw string
	if err := tx.QueryRowContext(ctx, `SELECT auto_tags_json FROM hosts WHERE id = ?`, id).Scan(&currentRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return HostRecord{}, fmt.Errorf("%w: %s", ErrHostNotFound, id)
		}
		return HostRecord{}, err
	}

	at := ParseHostAutoTags(currentRaw)
	now := time.Now().UTC().Format(time.RFC3339Nano)

	for _, rawDim := range removeDims {
		dim := strings.ToLower(strings.TrimSpace(rawDim))
		if IsValidAutoTagDim(dim) {
			delete(at.Dims, dim)
		}
	}
	for rawDim, entry := range patch {
		dim := strings.ToLower(strings.TrimSpace(rawDim))
		if !IsValidAutoTagDim(dim) {
			continue
		}
		if strings.TrimSpace(entry.Value) == "" {
			delete(at.Dims, dim)
			continue
		}
		entry.Value = strings.TrimSpace(entry.Value)
		entry.LabelZh = strings.TrimSpace(entry.LabelZh)
		entry.LabelEn = strings.TrimSpace(entry.LabelEn)
		if entry.LabelZh == "" {
			entry.LabelZh = entry.Value
		}
		if entry.LabelEn == "" {
			entry.LabelEn = entry.LabelZh
		}
		entry.Tone = normalizeAutoTagTone(entry.Tone)
		entry.Source = strings.TrimSpace(entry.Source)
		if strings.TrimSpace(entry.UpdatedAt) == "" {
			entry.UpdatedAt = now
		}
		at.Dims[dim] = entry
	}

	nextRaw := MarshalHostAutoTags(at)
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET auto_tags_json = ?, updated_at = ? WHERE id = ?`, nextRaw, now, id); err != nil {
		return HostRecord{}, err
	}
	row := tx.QueryRowContext(ctx, `SELECT `+hostSelectColumns+` FROM hosts WHERE id = ?`, id)
	updated, err := scanHostRow(row)
	if err != nil {
		return HostRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return HostRecord{}, err
	}
	return updated, nil
}

// SetHostMutedAutoTags updates ONLY the muted dimension list in hosts.auto_tags_json,
// keeping underlying auto-tag facts intact and NEVER modifying hosts.tags_json.
func (s *Store) SetHostMutedAutoTags(ctx context.Context, hostID string, mutedDims []string) (HostRecord, error) {
	if s == nil {
		return HostRecord{}, errStoreClosed
	}
	id := strings.TrimSpace(hostID)
	if id == "" {
		return HostRecord{}, fmt.Errorf("%w: empty host id", ErrHostNotFound)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return HostRecord{}, errStoreClosed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return HostRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var currentRaw string
	if err := tx.QueryRowContext(ctx, `SELECT auto_tags_json FROM hosts WHERE id = ?`, id).Scan(&currentRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return HostRecord{}, fmt.Errorf("%w: %s", ErrHostNotFound, id)
		}
		return HostRecord{}, err
	}

	at := ParseHostAutoTags(currentRaw)
	at.Muted = normalizeMutedAutoTagDims(mutedDims)
	nextRaw := MarshalHostAutoTags(at)
	now := time.Now().UTC().Format(time.RFC3339Nano)

	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET auto_tags_json = ?, updated_at = ? WHERE id = ?`, nextRaw, now, id); err != nil {
		return HostRecord{}, err
	}
	row := tx.QueryRowContext(ctx, `SELECT `+hostSelectColumns+` FROM hosts WHERE id = ?`, id)
	updated, err := scanHostRow(row)
	if err != nil {
		return HostRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return HostRecord{}, err
	}
	return updated, nil
}
