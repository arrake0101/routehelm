package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db     *sql.DB
	dbPath string
}

type HostRecord struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Host        string  `json:"host"`
	Port        int     `json:"port"`
	Username    string  `json:"username"`
	CredRef     string  `json:"credRef"`
	HostKeyFP   string  `json:"hostKeyFp"`
	TagsJSON    string  `json:"tagsJson"`
	Role        string  `json:"role"`
	Provider    string  `json:"provider"`
	Region      string  `json:"region"`
	ExpireDate  string  `json:"expireDate"`
	MonthlyBwGB float64 `json:"monthlyBwGb"`
	UsedBwGB    float64 `json:"usedBwGb"`
	Status      string  `json:"status"`
	LastRTTMs   int     `json:"lastRttMs"`
	FactsJSON   string  `json:"factsJson"`
	Notes       string  `json:"notes"`
	LegacyID    string  `json:"legacyId,omitempty"`
	CreatedAt   string  `json:"createdAt"`
	UpdatedAt   string  `json:"updatedAt"`
}

func Open(dbPath string) (*Store, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("dbPath cannot be empty")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("mkdir db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)

	pragmas := []string{
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA foreign_keys = ON;`,
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}

	st := &Store{db: db, dbPath: dbPath}
	if err := st.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return st, nil
}

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

type migration struct {
	version int
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		sql: `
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
);
CREATE TABLE IF NOT EXISTS hosts (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	host TEXT NOT NULL,
	port INTEGER NOT NULL DEFAULT 22,
	username TEXT NOT NULL DEFAULT 'root',
	cred_ref TEXT NOT NULL DEFAULT '',
	host_key_fp TEXT NOT NULL DEFAULT '',
	tags_json TEXT NOT NULL DEFAULT '[]',
	role TEXT NOT NULL DEFAULT 'general',
	provider TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	expire_date TEXT NOT NULL DEFAULT '',
	monthly_bw_gb REAL NOT NULL DEFAULT 0,
	used_bw_gb REAL NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'unknown',
	last_rtt_ms INTEGER NOT NULL DEFAULT -1,
	facts_json TEXT NOT NULL DEFAULT '{}',
	notes TEXT NOT NULL DEFAULT '',
	legacy_id TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS audit_logs (
	id TEXT PRIMARY KEY,
	category TEXT NOT NULL,
	action TEXT NOT NULL,
	summary TEXT NOT NULL,
	meta_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS app_kv (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);`,
	},
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	applied_at TEXT NOT NULL
);`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	for _, m := range migrations {
		var exists int
		err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, m.version).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %d: %w", m.version, err)
		}
		if exists > 0 {
			continue
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %d: %w", m.version, err)
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, m.version, now); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SetKV(ctx context.Context, key, value string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO app_kv (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
`, key, value, now)
	return err
}

func (s *Store) GetKV(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_kv WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

func (s *Store) RecordAuditLog(ctx context.Context, id, category, action, summary, metaJSON string) error {
	if strings.TrimSpace(metaJSON) == "" {
		metaJSON = "{}"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO audit_logs (id, category, action, summary, meta_json, created_at)
VALUES (?, ?, ?, ?, ?, ?)
`, id, category, action, summary, metaJSON, now)
	return err
}

func (s *Store) UpsertHost(ctx context.Context, h HostRecord) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if h.CreatedAt == "" {
		h.CreatedAt = now
	}
	h.UpdatedAt = now
	if h.Port <= 0 {
		h.Port = 22
	}
	if h.Username == "" {
		h.Username = "root"
	}
	if h.TagsJSON == "" {
		h.TagsJSON = "[]"
	}
	if h.FactsJSON == "" {
		h.FactsJSON = "{}"
	}
	if h.Role == "" {
		h.Role = "general"
	}
	if h.Status == "" {
		h.Status = "unknown"
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO hosts (
	id, name, host, port, username, cred_ref, host_key_fp, tags_json, role,
	provider, region, expire_date, monthly_bw_gb, used_bw_gb, status, last_rtt_ms,
	facts_json, notes, legacy_id, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name = excluded.name,
	host = excluded.host,
	port = excluded.port,
	username = excluded.username,
	cred_ref = excluded.cred_ref,
	host_key_fp = excluded.host_key_fp,
	tags_json = excluded.tags_json,
	role = excluded.role,
	provider = excluded.provider,
	region = excluded.region,
	expire_date = excluded.expire_date,
	monthly_bw_gb = excluded.monthly_bw_gb,
	used_bw_gb = excluded.used_bw_gb,
	status = excluded.status,
	last_rtt_ms = excluded.last_rtt_ms,
	facts_json = excluded.facts_json,
	notes = excluded.notes,
	legacy_id = excluded.legacy_id,
	updated_at = excluded.updated_at
`, h.ID, h.Name, h.Host, h.Port, h.Username, h.CredRef, h.HostKeyFP, h.TagsJSON, h.Role,
		h.Provider, h.Region, h.ExpireDate, h.MonthlyBwGB, h.UsedBwGB, h.Status, h.LastRTTMs,
		h.FactsJSON, h.Notes, h.LegacyID, h.CreatedAt, h.UpdatedAt)
	return err
}

func (s *Store) ListHosts(ctx context.Context) ([]HostRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, host, port, username, cred_ref, host_key_fp, tags_json, role,
       provider, region, expire_date, monthly_bw_gb, used_bw_gb, status, last_rtt_ms,
       facts_json, notes, legacy_id, created_at, updated_at
FROM hosts ORDER BY name ASC, id ASC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]HostRecord, 0)
	for rows.Next() {
		var h HostRecord
		if err := rows.Scan(
			&h.ID, &h.Name, &h.Host, &h.Port, &h.Username, &h.CredRef, &h.HostKeyFP, &h.TagsJSON, &h.Role,
			&h.Provider, &h.Region, &h.ExpireDate, &h.MonthlyBwGB, &h.UsedBwGB, &h.Status, &h.LastRTTMs,
			&h.FactsJSON, &h.Notes, &h.LegacyID, &h.CreatedAt, &h.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
