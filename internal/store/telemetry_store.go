package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"time"

	"routehelm/internal/vault"
)

var (
	ErrTelemetryCacheNotFound    = errors.New("host telemetry cache not found")
	ErrPanelServersCacheNotFound = errors.New("panel servers cache not found")
)

type PanelServersCacheRecord struct {
	Endpoint    string `json:"endpoint"`
	ServersJSON string `json:"serversJson"`
	UpdatedAt   string `json:"updatedAt"`
}

func redactPanelCacheEndpoint(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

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

// MigrateHostTelemetryCacheID atomically removes a stale unbound serverId cache row and upserts the
// bound RouteHelm hostId row inside a single SQLite transaction (used by AdoptPanelServer).
func (s *Store) MigrateHostTelemetryCacheID(ctx context.Context, v *vault.Vault, oldHostID string, newRec HostTelemetryCacheRecord) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	newID := strings.TrimSpace(newRec.HostID)
	if newID == "" {
		return errors.New("hostId is required")
	}
	oldID := strings.TrimSpace(oldHostID)
	frameJSON := strings.TrimSpace(newRec.FrameJSON)
	if frameJSON == "" {
		frameJSON = "{}"
	}
	sparklineJSON := strings.TrimSpace(newRec.SparklineJSON)
	if sparklineJSON == "" {
		sparklineJSON = "[]"
	}
	if v != nil {
		frameJSON = v.ScrubJSON(frameJSON)
		sparklineJSON = v.ScrubJSON(sparklineJSON)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if oldID != "" && oldID != newID {
		if _, err := tx.ExecContext(ctx, `DELETE FROM host_telemetry_cache WHERE host_id = ?`, oldID); err != nil {
			return err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `
INSERT INTO host_telemetry_cache (host_id, frame_json, sparkline_json, online, reported_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(host_id) DO UPDATE SET
	frame_json = excluded.frame_json,
	sparkline_json = excluded.sparkline_json,
	online = excluded.online,
	reported_at = excluded.reported_at,
	updated_at = excluded.updated_at`,
		newID, frameJSON, sparklineJSON, boolToInt(newRec.Online), strings.TrimSpace(newRec.ReportedAt), now,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpsertPanelServersCache(ctx context.Context, v *vault.Vault, rec PanelServersCacheRecord) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	ep := redactPanelCacheEndpoint(rec.Endpoint)
	if ep == "" {
		return errors.New("valid panel endpoint is required")
	}
	serversJSON := strings.TrimSpace(rec.ServersJSON)
	if serversJSON == "" {
		serversJSON = "[]"
	}
	if v != nil {
		ep = v.ScrubText(ep)
		serversJSON = v.ScrubJSON(serversJSON)
	}
	updatedAt := strings.TrimSpace(rec.UpdatedAt)
	if updatedAt == "" {
		updatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO panel_servers_cache (endpoint, servers_json, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(endpoint) DO UPDATE SET
	servers_json = excluded.servers_json,
	updated_at = excluded.updated_at`,
		ep, serversJSON, updatedAt,
	)
	return err
}

func (s *Store) GetPanelServersCache(ctx context.Context, endpoint string) (PanelServersCacheRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return PanelServersCacheRecord{}, err
	}
	ep := redactPanelCacheEndpoint(endpoint)
	if ep == "" {
		return PanelServersCacheRecord{}, ErrPanelServersCacheNotFound
	}
	var rec PanelServersCacheRecord
	err = db.QueryRowContext(ctx, `
SELECT endpoint, servers_json, updated_at
FROM panel_servers_cache WHERE endpoint = ?`, ep).Scan(
		&rec.Endpoint, &rec.ServersJSON, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PanelServersCacheRecord{}, ErrPanelServersCacheNotFound
	}
	if err != nil {
		return PanelServersCacheRecord{}, err
	}
	return rec, nil
}

func (s *Store) ListPanelServersCache(ctx context.Context) ([]PanelServersCacheRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT endpoint, servers_json, updated_at
FROM panel_servers_cache ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PanelServersCacheRecord, 0)
	for rows.Next() {
		var rec PanelServersCacheRecord
		if err := rows.Scan(&rec.Endpoint, &rec.ServersJSON, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) DeletePanelServersCache(ctx context.Context, endpoint string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	ep := redactPanelCacheEndpoint(endpoint)
	if ep == "" {
		return nil
	}
	_, err = db.ExecContext(ctx, `DELETE FROM panel_servers_cache WHERE endpoint = ?`, ep)
	return err
}
