package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"routehelm/internal/vault"
)

var ErrTelemetryCacheNotFound = errors.New("host telemetry cache not found")

type HostTelemetryCacheRecord struct {
	HostID        string `json:"hostId"`
	FrameJSON     string `json:"frameJson"`
	SparklineJSON string `json:"sparklineJson"`
	Online        bool   `json:"online"`
	ReportedAt    string `json:"reportedAt"`
	UpdatedAt     string `json:"updatedAt"`
}

func (s *Store) UpsertHostTelemetryCache(ctx context.Context, v *vault.Vault, rec HostTelemetryCacheRecord) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	hostID := strings.TrimSpace(rec.HostID)
	if hostID == "" {
		return errors.New("hostId is required")
	}
	frameJSON := strings.TrimSpace(rec.FrameJSON)
	if frameJSON == "" {
		frameJSON = "{}"
	}
	sparklineJSON := strings.TrimSpace(rec.SparklineJSON)
	if sparklineJSON == "" {
		sparklineJSON = "[]"
	}
	if v != nil {
		frameJSON = v.ScrubJSON(frameJSON)
		sparklineJSON = v.ScrubJSON(sparklineJSON)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.ExecContext(ctx, `
INSERT INTO host_telemetry_cache (host_id, frame_json, sparkline_json, online, reported_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(host_id) DO UPDATE SET
	frame_json = excluded.frame_json,
	sparkline_json = excluded.sparkline_json,
	online = excluded.online,
	reported_at = excluded.reported_at,
	updated_at = excluded.updated_at`,
		hostID, frameJSON, sparklineJSON, boolToInt(rec.Online), strings.TrimSpace(rec.ReportedAt), now,
	)
	return err
}

// UpsertHostTelemetryCacheBatch writes multiple telemetry cache records inside a single SQLite
// transaction so debounced flushes pay at most one commit instead of N separate writes.
func (s *Store) UpsertHostTelemetryCacheBatch(ctx context.Context, v *vault.Vault, recs []HostTelemetryCacheRecord) error {
	if len(recs) == 0 {
		return nil
	}
	db, err := s.getDB()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO host_telemetry_cache (host_id, frame_json, sparkline_json, online, reported_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(host_id) DO UPDATE SET
	frame_json = excluded.frame_json,
	sparkline_json = excluded.sparkline_json,
	online = excluded.online,
	reported_at = excluded.reported_at,
	updated_at = excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, rec := range recs {
		hostID := strings.TrimSpace(rec.HostID)
		if hostID == "" {
			continue
		}
		frameJSON := strings.TrimSpace(rec.FrameJSON)
		if frameJSON == "" {
			frameJSON = "{}"
		}
		sparklineJSON := strings.TrimSpace(rec.SparklineJSON)
		if sparklineJSON == "" {
			sparklineJSON = "[]"
		}
		if v != nil {
			frameJSON = v.ScrubJSON(frameJSON)
			sparklineJSON = v.ScrubJSON(sparklineJSON)
		}
		if _, err := stmt.ExecContext(ctx, hostID, frameJSON, sparklineJSON, boolToInt(rec.Online), strings.TrimSpace(rec.ReportedAt), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetHostTelemetryCache(ctx context.Context, hostID string) (HostTelemetryCacheRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return HostTelemetryCacheRecord{}, err
	}
	var rec HostTelemetryCacheRecord
	var online int
	err = db.QueryRowContext(ctx, `
SELECT host_id, frame_json, sparkline_json, online, reported_at, updated_at
FROM host_telemetry_cache WHERE host_id = ?`, strings.TrimSpace(hostID)).Scan(
		&rec.HostID, &rec.FrameJSON, &rec.SparklineJSON, &online, &rec.ReportedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return HostTelemetryCacheRecord{}, ErrTelemetryCacheNotFound
	}
	if err != nil {
		return HostTelemetryCacheRecord{}, err
	}
	rec.Online = online != 0
	return rec, nil
}

func (s *Store) ListHostTelemetryCache(ctx context.Context) ([]HostTelemetryCacheRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT host_id, frame_json, sparkline_json, online, reported_at, updated_at
FROM host_telemetry_cache ORDER BY host_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]HostTelemetryCacheRecord, 0)
	for rows.Next() {
		var rec HostTelemetryCacheRecord
		var online int
		if err := rows.Scan(&rec.HostID, &rec.FrameJSON, &rec.SparklineJSON, &online, &rec.ReportedAt, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.Online = online != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) DeleteHostTelemetryCache(ctx context.Context, hostID string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM host_telemetry_cache WHERE host_id = ?`, strings.TrimSpace(hostID))
	return err
}
