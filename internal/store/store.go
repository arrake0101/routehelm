package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/vault"
)

var (
	ErrHostNotFound = errors.New("host not found")
	errStoreClosed  = errors.New("store database is closed")
)

type Store struct {
	mu     sync.RWMutex
	db     *sql.DB
	dbPath string
}

type HostRecord struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Host          string  `json:"host"`
	Port          int     `json:"port"`
	Username      string  `json:"username"`
	CredRef       string  `json:"credRef"`
	HostKeyFP     string  `json:"hostKeyFp"`
	TagsJSON      string  `json:"tagsJson"`
	AutoTagsJSON  string  `json:"autoTagsJson"`
	Role          string  `json:"role"`
	Provider      string  `json:"provider"`
	Region        string  `json:"region"`
	ExpireDate    string  `json:"expireDate"`
	MonthlyBwGB   float64 `json:"monthlyBwGb"`
	UsedBwGB      float64 `json:"usedBwGb"`
	Status        string  `json:"status"`
	LastRTTMs     int     `json:"lastRttMs"`
	FactsJSON     string  `json:"factsJson"`
	ProbeJSON     string  `json:"probeJson"`
	ZeroWrite     bool    `json:"zeroWrite"`
	MutatingOps   int     `json:"mutatingOps"`
	LastMutatedAt string  `json:"lastMutatedAt"`
	NetworkMode   string  `json:"networkMode"`
	PortRange     string  `json:"portRange"`
	InternalIP    string  `json:"internalIp"`
	SSHRouteMode  string  `json:"sshRouteMode"`
	SSHProxyURL   string  `json:"sshProxyUrl,omitempty"`
	SSHJumpHostID string  `json:"sshJumpHostId,omitempty"`
	SSHBindNIC    string  `json:"sshBindNic,omitempty"`
	ConsoleURL    string  `json:"consoleUrl,omitempty"`
	ConsoleNote   string  `json:"consoleNote,omitempty"`
	Notes         string  `json:"notes"`
	LegacyID      string  `json:"legacyId,omitempty"`
	CreatedAt     string  `json:"createdAt"`
	UpdatedAt     string  `json:"updatedAt"`
}

type HostLogRecord struct {
	ID        string `json:"id"`
	HostID    string `json:"hostId"`
	Category  string `json:"category"`
	Level     string `json:"level"`
	Source    string `json:"source"`
	Message   string `json:"message"`
	MetaJSON  string `json:"metaJson"`
	CreatedAt string `json:"createdAt"`
}

type HostWorkflowRunRecord struct {
	ID            string `json:"id"`
	WorkflowRunID string `json:"workflowRunId"`
	HostID        string `json:"hostId"`
	WorkflowID    string `json:"workflowId"`
	WorkflowName  string `json:"workflowName"`
	Status        string `json:"status"`
	TriggerSource string `json:"triggerSource"`
	Summary       string `json:"summary"`
	LogsJSON      string `json:"logsJson"`
	ZeroWrite     bool   `json:"zeroWrite"`
	StartedAt     string `json:"startedAt"`
	FinishedAt    string `json:"finishedAt"`
	CreatedAt     string `json:"createdAt"`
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

	if err := applySQLitePragmas(context.Background(), db); err != nil {
		_ = db.Close()
		return nil, err
	}

	st := &Store{db: db, dbPath: dbPath}
	if err := st.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return st, nil
}

func applySQLitePragmas(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode = WAL;`); err != nil {
		return fmt.Errorf("exec %q: %w", `PRAGMA journal_mode = WAL;`, err)
	}
	const batchPragmas = `
PRAGMA synchronous = NORMAL;
PRAGMA busy_timeout = 5000;
PRAGMA foreign_keys = ON;
PRAGMA temp_store = MEMORY;
PRAGMA cache_size = -16000;
PRAGMA journal_size_limit = 67108864;`
	if _, err := db.ExecContext(ctx, batchPragmas); err != nil {
		return fmt.Errorf("exec sqlite pragmas: %w", err)
	}
	return nil
}

func (s *Store) DB() *sql.DB {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.db
}

func (s *Store) DBPath() string {
	return s.dbPath
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s == nil || s.db == nil {
		return nil
	}
	_, _ = s.db.Exec(`PRAGMA optimize;`)
	err := s.db.Close()
	s.db = nil
	return err
}

// BackupTo creates a consistent single-file SQLite snapshot using VACUUM INTO.
func (s *Store) BackupTo(ctx context.Context, destPath string) error {
	cleanDest := strings.TrimSpace(destPath)
	if cleanDest == "" {
		return errors.New("backup destPath cannot be empty")
	}
	if err := os.MkdirAll(filepath.Dir(cleanDest), 0o700); err != nil {
		return fmt.Errorf("mkdir backup dir: %w", err)
	}
	_ = os.Remove(cleanDest)
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, cleanDest); err != nil {
		return fmt.Errorf("sqlite VACUUM INTO %s: %w", cleanDest, err)
	}
	return nil
}

// CheckpointWAL truncates the SQLite WAL file so pre-scrub or stale pages do not linger on disk.
func (s *Store) CheckpointWAL(ctx context.Context) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	return err
}

func openAndVerifySQLite(ctx context.Context, path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, p := range []string{
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA foreign_keys = ON;`,
	} {
		if _, err := db.ExecContext(ctx, p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}
	var check string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check;`).Scan(&check); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite integrity_check failed: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(check), "ok") {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite integrity_check reported: %s", check)
	}
	return db, nil
}

// RestoreFromFile validates the candidate backup DB with PRAGMA integrity_check BEFORE swapping,
// preserves and re-opens the previous DB on any error (never leaving s.db == nil), and returns
// the newly opened *sql.DB handle.
func (s *Store) RestoreFromFile(ctx context.Context, srcPath string) (*sql.DB, error) {
	cleanSrc := strings.TrimSpace(srcPath)
	if cleanSrc == "" {
		return nil, errors.New("restore srcPath cannot be empty")
	}
	if s.dbPath == "" || s.dbPath == ":memory:" || strings.HasPrefix(s.dbPath, "file:") {
		return nil, errors.New("RestoreFromFile requires a file-backed store")
	}
	srcFile, err := os.Open(cleanSrc)
	if err != nil {
		return nil, fmt.Errorf("open backup db %s: %w", cleanSrc, err)
	}
	defer srcFile.Close()

	// Stage and verify candidate DB completely BEFORE locking or closing the live DB.
	tmpFile, err := os.CreateTemp(filepath.Dir(s.dbPath), filepath.Base(s.dbPath)+".restore.*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create restore temp db: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
			_ = os.Remove(tmpPath + "-wal")
			_ = os.Remove(tmpPath + "-shm")
		}
	}()
	if _, err := io.Copy(tmpFile, srcFile); err != nil {
		_ = tmpFile.Close()
		return nil, fmt.Errorf("copy backup db: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return nil, fmt.Errorf("sync restore temp db: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("close restore temp db: %w", err)
	}
	_ = os.Chmod(tmpPath, 0o600)

	verifyDB, err := openAndVerifySQLite(ctx, tmpPath)
	if err != nil {
		return nil, fmt.Errorf("verify candidate restore db: %w", err)
	}
	verifyStore := &Store{db: verifyDB, dbPath: tmpPath}
	if err := verifyStore.migrate(ctx); err != nil {
		_ = verifyDB.Close()
		return nil, fmt.Errorf("validate candidate restore db schema: %w", err)
	}
	_, _ = verifyDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	if err := verifyDB.Close(); err != nil {
		return nil, fmt.Errorf("close verified temp db: %w", err)
	}
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")

	s.mu.Lock()
	defer s.mu.Unlock()

	reopenExisting := func() {
		if db, oerr := sql.Open("sqlite", s.dbPath); oerr == nil {
			db.SetMaxOpenConns(1)
			_ = applySQLitePragmas(ctx, db)
			s.db = db
		}
	}

	if s.db != nil {
		_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
		if err := s.db.Close(); err != nil {
			return nil, fmt.Errorf("close active db before restore: %w", err)
		}
		s.db = nil
	}

	backupOld := s.dbPath + ".pre_restore.bak"
	_ = os.Remove(backupOld)
	hasBackupOld := false
	if _, serr := os.Stat(s.dbPath); serr == nil {
		if rerr := os.Rename(s.dbPath, backupOld); rerr != nil {
			reopenExisting()
			return nil, fmt.Errorf("stage existing db backup: %w", rerr)
		}
		hasBackupOld = true
	}
	_ = os.Remove(s.dbPath + "-wal")
	_ = os.Remove(s.dbPath + "-shm")

	restorePrevious := func() {
		_ = os.Remove(s.dbPath)
		_ = os.Remove(s.dbPath + "-wal")
		_ = os.Remove(s.dbPath + "-shm")
		if hasBackupOld {
			_ = os.Rename(backupOld, s.dbPath)
		}
		reopenExisting()
	}

	if err := os.Rename(tmpPath, s.dbPath); err != nil {
		restorePrevious()
		return nil, fmt.Errorf("replace db %s: %w", s.dbPath, err)
	}
	cleanupTmp = false

	db, err := openAndVerifySQLite(ctx, s.dbPath)
	if err != nil {
		restorePrevious()
		return nil, fmt.Errorf("re-open restored sqlite %s: %w", s.dbPath, err)
	}
	if err := applySQLitePragmas(ctx, db); err != nil {
		_ = db.Close()
		restorePrevious()
		return nil, fmt.Errorf("re-open pragmas: %w", err)
	}
	s.db = db
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		s.db = nil
		restorePrevious()
		return nil, fmt.Errorf("migrate restored db: %w", err)
	}
	if hasBackupOld {
		_ = os.Remove(backupOld)
	}
	return s.db, nil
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
	{
		version: 2,
		sql: `
ALTER TABLE hosts ADD COLUMN probe_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE hosts ADD COLUMN zero_write INTEGER NOT NULL DEFAULT 1;
ALTER TABLE hosts ADD COLUMN mutating_ops INTEGER NOT NULL DEFAULT 0;
ALTER TABLE hosts ADD COLUMN last_mutated_at TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN network_mode TEXT NOT NULL DEFAULT 'public_ip';
ALTER TABLE hosts ADD COLUMN port_range TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN internal_ip TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS host_logs (
	id TEXT PRIMARY KEY,
	host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
	category TEXT NOT NULL,
	level TEXT NOT NULL,
	source TEXT NOT NULL,
	message TEXT NOT NULL,
	meta_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_host_logs_host_created ON host_logs(host_id, created_at DESC);

CREATE TABLE IF NOT EXISTS host_workflow_runs (
	id TEXT PRIMARY KEY,
	host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
	workflow_id TEXT NOT NULL DEFAULT '',
	workflow_name TEXT NOT NULL,
	status TEXT NOT NULL,
	trigger_source TEXT NOT NULL DEFAULT 'manual',
	summary TEXT NOT NULL DEFAULT '',
	logs_json TEXT NOT NULL DEFAULT '[]',
	zero_write INTEGER NOT NULL DEFAULT 1,
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
	CREATE INDEX IF NOT EXISTS idx_host_wf_runs_host_created ON host_workflow_runs(host_id, created_at DESC);`,
	},
	{
		version: 3,
		sql: `
CREATE TABLE IF NOT EXISTS chat_sessions (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	category TEXT NOT NULL DEFAULT 'manual',
	pinned INTEGER NOT NULL DEFAULT 0,
	archived INTEGER NOT NULL DEFAULT 0,
	unread INTEGER NOT NULL DEFAULT 0,
	parent_session_id TEXT NOT NULL DEFAULT '',
	fork_message_id TEXT NOT NULL DEFAULT '',
	host_ids_json TEXT NOT NULL DEFAULT '[]',
	workflow_id TEXT NOT NULL DEFAULT '',
	workflow_run_id TEXT NOT NULL DEFAULT '',
	workflow_node_id TEXT NOT NULL DEFAULT '',
	provider_id TEXT NOT NULL DEFAULT '',
	model_id TEXT NOT NULL DEFAULT '',
	compacted_summary TEXT NOT NULL DEFAULT '',
	compacted_before_seq INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_chat_sessions_list ON chat_sessions(archived, pinned DESC, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_chat_sessions_cat_unread ON chat_sessions(category, unread);

CREATE TABLE IF NOT EXISTS chat_messages (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
	seq INTEGER NOT NULL,
	role TEXT NOT NULL,
	parts_json TEXT NOT NULL DEFAULT '[]',
	plain_text TEXT NOT NULL DEFAULT '',
	context_refs_json TEXT NOT NULL DEFAULT '[]',
	provider_id TEXT NOT NULL DEFAULT '',
	model_id TEXT NOT NULL DEFAULT '',
	latency_ms INTEGER NOT NULL DEFAULT 0,
	token_usage_json TEXT NOT NULL DEFAULT '{}',
	compacted INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_chat_messages_session_seq ON chat_messages(session_id, seq);

CREATE TABLE IF NOT EXISTS agent_runs (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
	trigger_source TEXT NOT NULL DEFAULT 'manual',
	status TEXT NOT NULL DEFAULT 'running',
	provider_id TEXT NOT NULL DEFAULT '',
	model_id TEXT NOT NULL DEFAULT '',
	host_ids_json TEXT NOT NULL DEFAULT '[]',
	workflow_run_id TEXT NOT NULL DEFAULT '',
	error_text TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_runs_session ON agent_runs(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_runs_status ON agent_runs(status);

CREATE TABLE IF NOT EXISTS agent_hitl_requests (
	id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'pending',
	summary TEXT NOT NULL DEFAULT '',
	payload_json TEXT NOT NULL DEFAULT '{}',
	result_json TEXT NOT NULL DEFAULT '{}',
	expires_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	resolved_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_agent_hitl_status ON agent_hitl_requests(status, created_at DESC);

CREATE VIRTUAL TABLE IF NOT EXISTS chat_messages_fts USING fts5(
	session_id UNINDEXED,
	message_id UNINDEXED,
	title,
	plain_text,
	tokenize='unicode61'
);`,
	},
	{
		version: 4,
		sql: `
CREATE TABLE IF NOT EXISTS workflows (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	is_official INTEGER NOT NULL DEFAULT 0,
	template_id TEXT NOT NULL DEFAULT '',
	cron_expr TEXT NOT NULL DEFAULT '',
	cron_enabled INTEGER NOT NULL DEFAULT 0,
	last_cron_at TEXT NOT NULL DEFAULT '',
	default_mode TEXT NOT NULL DEFAULT 'canary',
	default_fail_policy TEXT NOT NULL DEFAULT 'stop_on_error',
	definition_json TEXT NOT NULL,
	draft_json TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS workflow_runs (
	id TEXT PRIMARY KEY,
	workflow_id TEXT NOT NULL,
	workflow_name TEXT NOT NULL,
	trigger_source TEXT NOT NULL DEFAULT 'manual',
	mode TEXT NOT NULL DEFAULT 'canary',
	fail_policy TEXT NOT NULL DEFAULT 'stop_on_error',
	status TEXT NOT NULL,
	host_ids_json TEXT NOT NULL DEFAULT '[]',
	canary_host_id TEXT NOT NULL DEFAULT '',
	pending_hitl_id TEXT NOT NULL DEFAULT '',
	pending_node_id TEXT NOT NULL DEFAULT '',
	definition_snapshot_json TEXT NOT NULL DEFAULT '{}',
	host_states_json TEXT NOT NULL DEFAULT '{}',
	refund_evidence_json TEXT NOT NULL DEFAULT '{}',
	summary TEXT NOT NULL DEFAULT '',
	zero_tokens INTEGER NOT NULL DEFAULT 0,
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_wf ON workflow_runs(workflow_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_status ON workflow_runs(status);

CREATE TABLE IF NOT EXISTS workflow_step_logs (
	id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
	host_id TEXT NOT NULL DEFAULT '',
	node_id TEXT NOT NULL,
	block_type TEXT NOT NULL,
	status TEXT NOT NULL,
	out_port TEXT NOT NULL DEFAULT 'pass',
	input_json TEXT NOT NULL DEFAULT '{}',
	output_json TEXT NOT NULL DEFAULT '{}',
	logs_text TEXT NOT NULL DEFAULT '',
	error_text TEXT NOT NULL DEFAULT '',
	zero_write INTEGER NOT NULL DEFAULT 1,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	attempt INTEGER NOT NULL DEFAULT 1,
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_wf_step_logs_run_host ON workflow_step_logs(run_id, host_id, created_at ASC);`,
	},
	{
		version: 5,
		sql: `
ALTER TABLE host_workflow_runs ADD COLUMN workflow_run_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_host_wf_runs_wf_run_id ON host_workflow_runs(workflow_run_id);`,
	},
	{
		version: 6,
		sql: `
CREATE TABLE IF NOT EXISTS agent_secret_prompts (
	id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL DEFAULT '',
	tool_call_id TEXT NOT NULL DEFAULT '',
	tool_name TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	status TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	vault_prefix TEXT NOT NULL DEFAULT 'vault://secret/',
	allow_existing INTEGER NOT NULL DEFAULT 1,
	payload_json TEXT NOT NULL DEFAULT '{}',
	result_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	resolved_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_agent_secret_prompts_status ON agent_secret_prompts(status, created_at DESC);`,
	},
	{
		version: 7,
		sql: `
CREATE TABLE IF NOT EXISTS agent_secret_prompts_v2 (
	id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
	tool_call_id TEXT NOT NULL DEFAULT '',
	tool_name TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	status TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	vault_prefix TEXT NOT NULL DEFAULT 'vault://secret/',
	allow_existing INTEGER NOT NULL DEFAULT 1,
	payload_json TEXT NOT NULL DEFAULT '{}',
	result_json TEXT NOT NULL DEFAULT '{}',
	expires_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	resolved_at TEXT NOT NULL DEFAULT ''
);
INSERT INTO agent_secret_prompts_v2 (
	id, run_id, session_id, tool_call_id, tool_name, kind, status, label, description,
	vault_prefix, allow_existing, payload_json, result_json, expires_at, created_at, resolved_at
)
SELECT
	id, run_id, session_id, tool_call_id, tool_name, kind, status, label, description,
	vault_prefix, allow_existing, payload_json, result_json, '', created_at, resolved_at
FROM agent_secret_prompts
WHERE session_id IN (SELECT id FROM chat_sessions);
DROP TABLE agent_secret_prompts;
ALTER TABLE agent_secret_prompts_v2 RENAME TO agent_secret_prompts;
CREATE INDEX IF NOT EXISTS idx_agent_secret_prompts_status ON agent_secret_prompts(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_secret_prompts_session ON agent_secret_prompts(session_id, status);`,
	},
	{
		version: 8,
		sql: `
CREATE TABLE IF NOT EXISTS workflow_checkpoints (
	checkpoint_id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL,
	workflow_id TEXT NOT NULL DEFAULT '',
	node_id TEXT NOT NULL DEFAULT '',
	state_json TEXT NOT NULL DEFAULT '{}',
	data BLOB NOT NULL,
	status TEXT NOT NULL DEFAULT 'active',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_workflow_checkpoints_run ON workflow_checkpoints(run_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS workflow_artifacts (
	id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
	workflow_id TEXT NOT NULL DEFAULT '',
	node_id TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	subtitle TEXT NOT NULL DEFAULT '',
	value TEXT NOT NULL DEFAULT '',
	columns_json TEXT NOT NULL DEFAULT '[]',
	rows_json TEXT NOT NULL DEFAULT '[]',
	filename TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_workflow_artifacts_run ON workflow_artifacts(run_id, created_at ASC);

ALTER TABLE workflow_runs ADD COLUMN batch_id TEXT NOT NULL DEFAULT '';
ALTER TABLE workflow_runs ADD COLUMN batch_index INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_runs ADD COLUMN batch_total INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_runs ADD COLUMN inputs_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE workflow_runs ADD COLUMN node_states_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE workflow_runs ADD COLUMN pending_approval_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE workflow_runs ADD COLUMN checkpoint_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_workflow_runs_batch ON workflow_runs(batch_id, created_at ASC);`,
	},
	{
		version: 9,
		sql: `
ALTER TABLE hosts ADD COLUMN ssh_route_mode TEXT NOT NULL DEFAULT 'system';
ALTER TABLE hosts ADD COLUMN ssh_proxy_url TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN ssh_jump_host_id TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN ssh_bind_nic TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN console_url TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN console_note TEXT NOT NULL DEFAULT '';`,
	},
	{
		version: 10,
		sql: `
CREATE TABLE IF NOT EXISTS subscription_sources (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	url_secret_ref TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT 'sing-box/1.14.3',
	sync_cron TEXT NOT NULL DEFAULT '',
	filter_include_regex TEXT NOT NULL DEFAULT '',
	filter_exclude_regex TEXT NOT NULL DEFAULT '',
	name_prefix TEXT NOT NULL DEFAULT '',
	default_tier TEXT NOT NULL DEFAULT 'proxy' CHECK (default_tier IN ('proxy', 'download')),
	upload_bytes INTEGER NOT NULL DEFAULT 0,
	download_bytes INTEGER NOT NULL DEFAULT 0,
	total_bytes INTEGER NOT NULL DEFAULT 0,
	expire_at TEXT NOT NULL DEFAULT '',
	last_synced_at TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS proxy_nodes (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	source_type TEXT NOT NULL DEFAULT 'manual',
	host_id TEXT NOT NULL DEFAULT '',
	subscription_id TEXT NOT NULL DEFAULT '',
	stable_fingerprint TEXT NOT NULL DEFAULT '',
	protocol TEXT NOT NULL,
	server TEXT NOT NULL,
	port INTEGER NOT NULL,
	config_json TEXT NOT NULL DEFAULT '{}',
	secret_ref TEXT NOT NULL DEFAULT '',
	detour_node_id TEXT NOT NULL DEFAULT '',
	tier TEXT NOT NULL DEFAULT 'proxy',
	tier_locked INTEGER NOT NULL DEFAULT 0,
	is_primary INTEGER NOT NULL DEFAULT 0,
	region TEXT NOT NULL DEFAULT '',
	tags_json TEXT NOT NULL DEFAULT '[]',
	ip_quality_summary TEXT NOT NULL DEFAULT '',
	rtt_ms INTEGER NOT NULL DEFAULT 0,
	throughput_mbps REAL NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'active',
	last_tested_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_proxy_nodes_sub_fp ON proxy_nodes(subscription_id, stable_fingerprint);
CREATE INDEX IF NOT EXISTS idx_proxy_nodes_host_proto ON proxy_nodes(host_id, protocol);
CREATE INDEX IF NOT EXISTS idx_proxy_nodes_tier_status ON proxy_nodes(tier, status);

CREATE TABLE IF NOT EXISTS routing_profiles (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	is_builtin INTEGER NOT NULL DEFAULT 0,
	description TEXT NOT NULL DEFAULT '',
	l0_baseline_json TEXT NOT NULL DEFAULT '{}',
	l1_custom_rules_json TEXT NOT NULL DEFAULT '[]',
	l2_rule_sets_json TEXT NOT NULL DEFAULT '[]',
	final_slot TEXT NOT NULL DEFAULT 'proxy',
	custom_template_path TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS subscription_profiles (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	target_format TEXT NOT NULL DEFAULT 'singbox_mobile',
	routing_profile_id TEXT NOT NULL DEFAULT 'rp_official_tiered',
	node_filter_json TEXT NOT NULL DEFAULT '{}',
	strict_guard INTEGER NOT NULL DEFAULT 1,
	publish_mode TEXT NOT NULL DEFAULT 'sftp_static',
	publish_host_id TEXT NOT NULL DEFAULT '',
	public_base_url TEXT NOT NULL DEFAULT '',
	remote_dir TEXT NOT NULL DEFAULT '/srv/routehelm-sub',
	file_slug TEXT NOT NULL DEFAULT 'mobile',
	token_secret_ref TEXT NOT NULL DEFAULT '',
	last_published_at TEXT NOT NULL DEFAULT '',
	last_sha256 TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS subscription_publish_logs (
	id TEXT PRIMARY KEY,
	profile_id TEXT NOT NULL REFERENCES subscription_profiles(id) ON DELETE CASCADE,
	action TEXT NOT NULL,
	status TEXT NOT NULL,
	node_count INTEGER NOT NULL DEFAULT 0,
	sha256 TEXT NOT NULL DEFAULT '',
	verify_status TEXT NOT NULL DEFAULT '',
	verify_message TEXT NOT NULL DEFAULT '',
	error_text TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sub_publish_logs_profile ON subscription_publish_logs(profile_id, created_at DESC);`,
	},
	{
		version: 11,
		sql: `
CREATE TABLE IF NOT EXISTS host_telemetry_cache (
	host_id TEXT PRIMARY KEY,
	frame_json TEXT NOT NULL,
	sparkline_json TEXT NOT NULL DEFAULT '[]',
	online INTEGER NOT NULL DEFAULT 0,
	reported_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_host_telemetry_cache_updated ON host_telemetry_cache(updated_at DESC);`,
	},
	{
		version: 12,
		sql: `
ALTER TABLE workflows ADD COLUMN trusted_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE workflows ADD COLUMN trusted_at TEXT NOT NULL DEFAULT '';
ALTER TABLE workflows ADD COLUMN host_selector_json TEXT NOT NULL DEFAULT '';
ALTER TABLE workflows ADD COLUMN is_draft_from_chat INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflows ADD COLUMN batch_first_guard INTEGER NOT NULL DEFAULT 0;`,
	},
	{
		version: 13,
		sql: `
ALTER TABLE hosts ADD COLUMN auto_tags_json TEXT NOT NULL DEFAULT '{}';`,
	},
	{
		version: 14,
		sql: `
CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_logs_cat_created ON audit_logs(category, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_hitl_run_status ON agent_hitl_requests(run_id, status);
CREATE INDEX IF NOT EXISTS idx_agent_secret_prompts_run_status ON agent_secret_prompts(run_id, status);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_created ON workflow_runs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_sub_publish_logs_created ON subscription_publish_logs(created_at DESC);`,
	},
	{
		version: 15,
		sql: `
CREATE TABLE IF NOT EXISTS flow_bindings (
	slug TEXT PRIMARY KEY,
	mode TEXT NOT NULL DEFAULT 'static',
	host_ids_json TEXT NOT NULL DEFAULT '[]',
	selector_json TEXT NOT NULL DEFAULT '{}',
	params_json TEXT NOT NULL DEFAULT '{}',
	canary_first INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS flow_schedules (
	id TEXT PRIMARY KEY,
	slug TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	cron_expr TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	binding_json TEXT NOT NULL DEFAULT '{}',
	last_run_at TEXT NOT NULL DEFAULT '',
	next_run_at TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_flow_schedules_slug ON flow_schedules(slug);

CREATE TABLE IF NOT EXISTS flow_trust (
	slug TEXT PRIMARY KEY,
	code_digest TEXT NOT NULL,
	trusted_at TEXT NOT NULL,
	trusted_snapshot_json TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS flow_runs (
	id TEXT PRIMARY KEY,
	slug TEXT NOT NULL,
	flow_name TEXT NOT NULL DEFAULT '',
	trigger_source TEXT NOT NULL DEFAULT 'manual',
	status TEXT NOT NULL,
	code_digest TEXT NOT NULL DEFAULT '',
	host_ids_json TEXT NOT NULL DEFAULT '[]',
	summary TEXT NOT NULL DEFAULT '',
	error_message TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_flow_runs_slug_created ON flow_runs(slug, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_flow_runs_status ON flow_runs(status);

CREATE TABLE IF NOT EXISTS flow_run_steps (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	run_id TEXT NOT NULL REFERENCES flow_runs(id) ON DELETE CASCADE,
	slug TEXT NOT NULL,
	host_id TEXT NOT NULL DEFAULT '',
	step_id TEXT NOT NULL,
	step_index INTEGER NOT NULL DEFAULT 0,
	kind TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	summary TEXT NOT NULL DEFAULT '',
	output_json TEXT NOT NULL DEFAULT '{}',
	secrets_refs_json TEXT NOT NULL DEFAULT '{}',
	effects_json TEXT NOT NULL DEFAULT '[]',
	log_text TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_flow_run_steps_run_host_step ON flow_run_steps(run_id, host_id, step_index);
CREATE INDEX IF NOT EXISTS idx_flow_run_steps_backfill ON flow_run_steps(slug, host_id, step_id, status, id DESC);`,
	},
	{
		version: 16,
		sql: `
CREATE TABLE IF NOT EXISTS panel_servers_cache (
	endpoint TEXT PRIMARY KEY,
	servers_json TEXT NOT NULL DEFAULT '[]',
	updated_at TEXT NOT NULL
);
ALTER TABLE flow_trust ADD COLUMN trust_mode TEXT NOT NULL DEFAULT 'digest';
ALTER TABLE flow_trust ADD COLUMN trusted_by TEXT NOT NULL DEFAULT 'user';
ALTER TABLE flow_trust ADD COLUMN last_app_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE flow_trust ADD COLUMN last_app_actor TEXT NOT NULL DEFAULT '';
ALTER TABLE flow_trust ADD COLUMN import_reviewed INTEGER NOT NULL DEFAULT 1;`,
	},
	{
		version: 17,
		sql: `
ALTER TABLE chat_sessions ADD COLUMN setup_key TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_chat_sessions_setup_key ON chat_sessions(setup_key, archived, updated_at DESC);`,
	},
	{
		version: 18,
		sql: `
ALTER TABLE subscription_sources ADD COLUMN total_node_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE proxy_nodes ADD COLUMN multiplier TEXT NOT NULL DEFAULT '';
ALTER TABLE subscription_profiles ADD COLUMN region_auto_groups INTEGER NOT NULL DEFAULT 0;
ALTER TABLE subscription_profiles ADD COLUMN remote_quota_header_mode TEXT NOT NULL DEFAULT 'auto';
ALTER TABLE subscription_profiles ADD COLUMN inject_remote_quota_nodes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE subscription_profiles ADD COLUMN cloudflare_connector_id TEXT NOT NULL DEFAULT 'cloudflare';
ALTER TABLE subscription_profiles ADD COLUMN cloudflare_worker_name TEXT NOT NULL DEFAULT 'routehelm-sub';
ALTER TABLE subscription_profiles ADD COLUMN cloudflare_custom_domain TEXT NOT NULL DEFAULT '';
ALTER TABLE subscription_profiles ADD COLUMN publish_version INTEGER NOT NULL DEFAULT 0;`,
	},
	{
		version: 21,
		sql:     speedtestAndRouteTablesDDL,
	},
	{
		version: 22,
		sql: `
CREATE INDEX IF NOT EXISTS idx_credential_refs_owner ON credential_refs(owner_type, owner_id);`,
	},
}

const speedtestAndRouteTablesDDL = `
CREATE TABLE IF NOT EXISTS speedtest_runs (
	id TEXT PRIMARY KEY,
	node_id TEXT NOT NULL,
	node_name TEXT NOT NULL DEFAULT '',
	host_id TEXT NOT NULL DEFAULT '',
	source_type TEXT NOT NULL DEFAULT 'manual',
	protocol TEXT NOT NULL DEFAULT '',
	chain_summary TEXT NOT NULL DEFAULT '',
	trigger_source TEXT NOT NULL DEFAULT 'manual',
	mode TEXT NOT NULL DEFAULT 'single',
	target_group TEXT NOT NULL DEFAULT 'cloudflare',
	upload_enabled INTEGER NOT NULL DEFAULT 0,
	physical_nic TEXT NOT NULL DEFAULT '',
	physical_ip TEXT NOT NULL DEFAULT '',
	reachable INTEGER NOT NULL DEFAULT 0,
	idle_rtt_ms REAL NOT NULL DEFAULT 0,
	jitter_ms REAL NOT NULL DEFAULT 0,
	loss_pct REAL NOT NULL DEFAULT 0,
	cold_ttfb_ms INTEGER NOT NULL DEFAULT 0,
	warm_ttfb_ms INTEGER NOT NULL DEFAULT 0,
	sustained_down_mbps REAL NOT NULL DEFAULT 0,
	loaded_down_rtt_ms REAL NOT NULL DEFAULT 0,
	sustained_up_mbps REAL NOT NULL DEFAULT 0,
	loaded_up_rtt_ms REAL NOT NULL DEFAULT 0,
	bytes_used INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	pings_json TEXT NOT NULL DEFAULT '[]',
	down_trend_json TEXT NOT NULL DEFAULT '[]',
	up_trend_json TEXT NOT NULL DEFAULT '[]',
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_speedtest_runs_node_created ON speedtest_runs(node_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_speedtest_runs_host_created ON speedtest_runs(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_speedtest_runs_created ON speedtest_runs(created_at DESC);

CREATE TABLE IF NOT EXISTS route_trace_runs (
	id TEXT PRIMARY KEY,
	target_type TEXT NOT NULL,
	target_id TEXT NOT NULL,
	target_name TEXT NOT NULL DEFAULT '',
	target_address TEXT NOT NULL DEFAULT '',
	host_id TEXT NOT NULL DEFAULT '',
	physical_nic TEXT NOT NULL DEFAULT '',
	can_return INTEGER NOT NULL DEFAULT 0,
	outbound_grade TEXT NOT NULL DEFAULT '',
	return_grade TEXT NOT NULL DEFAULT '',
	outbound_hops_json TEXT NOT NULL DEFAULT '[]',
	return_hops_json TEXT NOT NULL DEFAULT '[]',
	detour_anomaly TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	direct_rtt_ms INTEGER NOT NULL DEFAULT -1,
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_route_trace_runs_target_created ON route_trace_runs(target_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_route_trace_runs_host_created ON route_trace_runs(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_route_trace_runs_created ON route_trace_runs(created_at DESC);`

// RetentionStats summarizes rows pruned by PruneRetention across bounded append-only tables.
type RetentionStats struct {
	AuditLogsDeleted         int64
	HostLogsDeleted          int64
	HostWorkflowRunsDeleted  int64
	WorkflowRunsDeleted      int64
	WorkflowCheckpointsPrune int64
	FlowRunsDeleted          int64
	SubPublishLogsDeleted    int64
	AgentRunsDeleted         int64
	SpeedtestRunsDeleted     int64
	RouteTraceRunsDeleted    int64
}

// PruneRetention enforces bounded retention on append-only history tables without ever
// deleting active/pending/waiting runs. Safe to invoke on startup and periodically.
func (s *Store) PruneRetention(ctx context.Context) (RetentionStats, error) {
	var stats RetentionStats
	if s == nil {
		return stats, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return stats, errStoreClosed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return stats, err
	}
	defer func() { _ = tx.Rollback() }()

	cutoff90d := time.Now().UTC().Add(-90 * 24 * time.Hour).Format(time.RFC3339Nano)
	if res, err := tx.ExecContext(ctx, `
DELETE FROM audit_logs
WHERE created_at < ?
   OR id NOT IN (SELECT id FROM audit_logs ORDER BY created_at DESC LIMIT 5000)`, cutoff90d); err != nil {
		return stats, fmt.Errorf("prune audit_logs: %w", err)
	} else {
		stats.AuditLogsDeleted, _ = res.RowsAffected()
	}

	if res, err := tx.ExecContext(ctx, `
DELETE FROM host_logs
WHERE id IN (
	SELECT id FROM (
		SELECT id, ROW_NUMBER() OVER (PARTITION BY host_id ORDER BY created_at DESC) AS rn
		FROM host_logs
	) WHERE rn > 1000
)`); err != nil {
		return stats, fmt.Errorf("prune host_logs: %w", err)
	} else {
		stats.HostLogsDeleted, _ = res.RowsAffected()
	}

	if res, err := tx.ExecContext(ctx, `
DELETE FROM host_workflow_runs
WHERE id IN (
	SELECT id FROM (
		SELECT id, ROW_NUMBER() OVER (PARTITION BY host_id ORDER BY created_at DESC) AS rn
		FROM host_workflow_runs
	) WHERE rn > 500
)`); err != nil {
		return stats, fmt.Errorf("prune host_workflow_runs: %w", err)
	} else {
		stats.HostWorkflowRunsDeleted, _ = res.RowsAffected()
	}

	// Keep active/pending/waiting runs untouched; cap terminal workflow_runs at 500 newest
	// (cascading workflow_step_logs and workflow_artifacts via ON DELETE CASCADE).
	if res, err := tx.ExecContext(ctx, `
DELETE FROM workflow_runs
WHERE status NOT IN ('running', 'executing', 'waiting_hitl', 'waiting_gate', 'waiting_trust', 'waiting_approval', 'awaiting_secret_input', 'pending')
  AND pending_hitl_id = ''
  AND id NOT IN (
	SELECT id FROM workflow_runs
	WHERE status NOT IN ('running', 'executing', 'waiting_hitl', 'waiting_gate', 'waiting_trust', 'waiting_approval', 'awaiting_secret_input', 'pending')
	  AND pending_hitl_id = ''
	ORDER BY created_at DESC LIMIT 500
)`); err != nil {
		return stats, fmt.Errorf("prune workflow_runs: %w", err)
	} else {
		stats.WorkflowRunsDeleted, _ = res.RowsAffected()
	}

	if res, err := tx.ExecContext(ctx, `
DELETE FROM workflow_checkpoints
WHERE run_id NOT IN (SELECT id FROM workflow_runs)`); err != nil {
		return stats, fmt.Errorf("prune workflow_checkpoints: %w", err)
	} else {
		stats.WorkflowCheckpointsPrune, _ = res.RowsAffected()
	}

	// Keep active/pending/waiting/paused Flow v2 runs untouched; cap terminal flow_runs at 500 newest
	// (cascading flow_run_steps via ON DELETE CASCADE).
	if res, err := tx.ExecContext(ctx, `
DELETE FROM flow_runs
WHERE status NOT IN ('running', 'executing', 'waiting_hitl', 'waiting_gate', 'waiting_canary', 'waiting_choice', 'waiting_trust', 'waiting_approval', 'paused', 'awaiting_secret_input', 'pending')
  AND id NOT IN (
	SELECT id FROM flow_runs
	WHERE status NOT IN ('running', 'executing', 'waiting_hitl', 'waiting_gate', 'waiting_canary', 'waiting_choice', 'waiting_trust', 'waiting_approval', 'paused', 'awaiting_secret_input', 'pending')
	ORDER BY created_at DESC LIMIT 500
)`); err != nil {
		return stats, fmt.Errorf("prune flow_runs: %w", err)
	} else {
		stats.FlowRunsDeleted, _ = res.RowsAffected()
	}

	if res, err := tx.ExecContext(ctx, `
DELETE FROM subscription_publish_logs
WHERE id NOT IN (SELECT id FROM subscription_publish_logs ORDER BY created_at DESC LIMIT 500)`); err != nil {
		return stats, fmt.Errorf("prune subscription_publish_logs: %w", err)
	} else {
		stats.SubPublishLogsDeleted, _ = res.RowsAffected()
	}

	if res, err := tx.ExecContext(ctx, `
DELETE FROM agent_runs
WHERE status NOT IN ('running', 'executing', 'waiting_hitl', 'waiting_secret', 'awaiting_secret_input', 'pending')
  AND id NOT IN (
	SELECT run_id FROM agent_hitl_requests WHERE status = 'pending' AND run_id != ''
	UNION
	SELECT run_id FROM agent_secret_prompts WHERE status = 'pending' AND run_id != ''
  )
  AND id NOT IN (
	SELECT id FROM agent_runs
	WHERE status NOT IN ('running', 'executing', 'waiting_hitl', 'waiting_secret', 'awaiting_secret_input', 'pending')
	ORDER BY created_at DESC LIMIT 1000
)`); err != nil {
		return stats, fmt.Errorf("prune agent_runs: %w", err)
	} else {
		stats.AgentRunsDeleted, _ = res.RowsAffected()
	}

	if res, err := tx.ExecContext(ctx, `
DELETE FROM speedtest_runs
WHERE created_at < ?
   OR id NOT IN (SELECT id FROM speedtest_runs ORDER BY created_at DESC LIMIT 1000)`, cutoff90d); err != nil {
		return stats, fmt.Errorf("prune speedtest_runs: %w", err)
	} else {
		stats.SpeedtestRunsDeleted, _ = res.RowsAffected()
	}

	if res, err := tx.ExecContext(ctx, `
DELETE FROM route_trace_runs
WHERE created_at < ?
   OR id NOT IN (SELECT id FROM route_trace_runs ORDER BY created_at DESC LIMIT 500)`, cutoff90d); err != nil {
		return stats, fmt.Errorf("prune route_trace_runs: %w", err)
	} else {
		stats.RouteTraceRunsDeleted, _ = res.RowsAffected()
	}

	if err := tx.Commit(); err != nil {
		return stats, err
	}
	return stats, nil
}

// CountHosts returns the exact number of hosts without loading JSON blobs.
func (s *Store) CountHosts(ctx context.Context) (int, error) {
	if s == nil {
		return 0, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM hosts`).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// GetHostMonthlyBwGB returns only monthly_bw_gb for a host without reading heavy JSON columns.
func (s *Store) GetHostMonthlyBwGB(ctx context.Context, id string) (float64, error) {
	if s == nil {
		return 0, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	var bw float64
	err := s.db.QueryRowContext(ctx, `SELECT monthly_bw_gb FROM hosts WHERE id = ?`, strings.TrimSpace(id)).Scan(&bw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	return bw, err
}

func (s *Store) migrate(ctx context.Context) error {
	latestVer := 0
	if len(migrations) > 0 {
		latestVer = migrations[len(migrations)-1].version
	}
	latestVerStr := fmt.Sprintf("%d", latestVer)

	// Fast path for already-migrated existing DBs: 1 lightweight metadata query instead of 24+ roundtrips,
	// while still preserving self-healing if speedtest_runs / route_trace_runs were dropped.
	var appliedCount, maxVer, selfHealTables int
	var bootVer sql.NullString
	if err := s.db.QueryRowContext(ctx, `
SELECT
	(SELECT COUNT(*) FROM schema_migrations),
	(SELECT COALESCE(MAX(version), 0) FROM schema_migrations),
	(SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('speedtest_runs', 'route_trace_runs')),
	(SELECT value FROM app_kv WHERE key = 'schema_bootstrap_version')`).Scan(&appliedCount, &maxVer, &selfHealTables, &bootVer); err == nil &&
		appliedCount >= len(migrations) && maxVer >= latestVer && selfHealTables == 2 && bootVer.Valid && bootVer.String == latestVerStr {
		return nil
	}

	if _, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	applied_at TEXT NOT NULL
);`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	applied := make(map[int]bool, len(migrations))
	if rows, err := s.db.QueryContext(ctx, `SELECT version FROM schema_migrations`); err == nil {
		for rows.Next() {
			var v int
			if scanErr := rows.Scan(&v); scanErr == nil {
				applied[v] = true
			}
		}
		_ = rows.Close()
	}

	for _, m := range migrations {
		if applied[m.version] {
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
	// Self-healing idempotent guard: even if an existing user DB already had overlapping
	// schema_migrations version numbers recorded from another branch/build, guarantee
	// speedtest_runs, route_trace_runs, and credential_refs owner index exist.
	if _, err := s.db.ExecContext(ctx, speedtestAndRouteTablesDDL); err != nil {
		return fmt.Errorf("ensure speedtest & route_trace tables: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_credential_refs_owner ON credential_refs(owner_type, owner_id);`); err != nil {
		return fmt.Errorf("ensure idx_credential_refs_owner: %w", err)
	}
	if err := seedBuiltinRoutingProfileDB(ctx, s.db); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = s.db.ExecContext(ctx, `
INSERT INTO app_kv (key, value, updated_at) VALUES ('schema_bootstrap_version', ?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, latestVerStr, now)
	return nil
}

func (s *Store) SetKV(ctx context.Context, key, value string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO app_kv (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
`, key, value, now)
	return err
}

func (s *Store) GetKV(ctx context.Context, key string) (string, error) {
	if s == nil {
		return "", errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return "", errStoreClosed
	}
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_kv WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

func (s *Store) RecordAuditLog(ctx context.Context, id, category, action, summary, metaJSON string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	if strings.TrimSpace(metaJSON) == "" {
		metaJSON = "{}"
	}
	var nilVault *vault.Vault
	summary = nilVault.ScrubText(summary)
	metaJSON = nilVault.ScrubJSON(metaJSON)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO audit_logs (id, category, action, summary, meta_json, created_at)
VALUES (?, ?, ?, ?, ?, ?)
`, id, category, action, summary, metaJSON, now)
	return err
}

func (s *Store) UpsertHost(ctx context.Context, h HostRecord) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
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
	if strings.TrimSpace(h.AutoTagsJSON) == "" {
		h.AutoTagsJSON = "{}"
	}
	if h.FactsJSON == "" {
		h.FactsJSON = "{}"
	}
	if h.ProbeJSON == "" {
		h.ProbeJSON = "{}"
	}
	if h.Role == "" {
		h.Role = "general"
	}
	if h.Status == "" {
		h.Status = "unknown"
	}
	if h.NetworkMode == "" {
		h.NetworkMode = "public_ip"
	}
	if strings.TrimSpace(h.SSHRouteMode) == "" {
		h.SSHRouteMode = "system"
	}
	zeroWriteInt := 1
	if h.MutatingOps > 0 || strings.TrimSpace(h.LastMutatedAt) != "" {
		zeroWriteInt = 0
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO hosts (
	id, name, host, port, username, cred_ref, host_key_fp, tags_json, auto_tags_json, role,
	provider, region, expire_date, monthly_bw_gb, used_bw_gb, status, last_rtt_ms,
	facts_json, probe_json, zero_write, mutating_ops, last_mutated_at,
	network_mode, port_range, internal_ip,
	ssh_route_mode, ssh_proxy_url, ssh_jump_host_id, ssh_bind_nic, console_url, console_note,
	notes, legacy_id, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name = excluded.name,
	host = excluded.host,
	port = excluded.port,
	username = excluded.username,
	cred_ref = excluded.cred_ref,
	host_key_fp = CASE WHEN excluded.host_key_fp != '' THEN excluded.host_key_fp ELSE hosts.host_key_fp END,
	tags_json = excluded.tags_json,
	auto_tags_json = CASE WHEN excluded.auto_tags_json != '{}' AND excluded.auto_tags_json != '' THEN excluded.auto_tags_json ELSE hosts.auto_tags_json END,
	role = excluded.role,
	provider = excluded.provider,
	region = excluded.region,
	expire_date = excluded.expire_date,
	monthly_bw_gb = excluded.monthly_bw_gb,
	used_bw_gb = CASE WHEN excluded.used_bw_gb > 0 THEN excluded.used_bw_gb ELSE hosts.used_bw_gb END,
	status = CASE WHEN excluded.status != 'unknown' THEN excluded.status ELSE hosts.status END,
	last_rtt_ms = CASE WHEN excluded.last_rtt_ms >= 0 THEN excluded.last_rtt_ms ELSE hosts.last_rtt_ms END,
	facts_json = CASE WHEN excluded.facts_json != '{}' AND excluded.facts_json != '' THEN excluded.facts_json ELSE hosts.facts_json END,
	probe_json = CASE WHEN excluded.probe_json != '{}' AND excluded.probe_json != '' THEN excluded.probe_json ELSE hosts.probe_json END,
	zero_write = CASE WHEN excluded.mutating_ops > 0 THEN 0 ELSE hosts.zero_write END,
	mutating_ops = CASE WHEN excluded.mutating_ops > 0 THEN excluded.mutating_ops ELSE hosts.mutating_ops END,
	last_mutated_at = CASE WHEN excluded.last_mutated_at != '' THEN excluded.last_mutated_at ELSE hosts.last_mutated_at END,
	network_mode = excluded.network_mode,
	port_range = excluded.port_range,
	internal_ip = excluded.internal_ip,
	ssh_route_mode = excluded.ssh_route_mode,
	ssh_proxy_url = excluded.ssh_proxy_url,
	ssh_jump_host_id = excluded.ssh_jump_host_id,
	ssh_bind_nic = excluded.ssh_bind_nic,
	console_url = excluded.console_url,
	console_note = excluded.console_note,
	notes = excluded.notes,
	legacy_id = CASE WHEN excluded.legacy_id != '' THEN excluded.legacy_id ELSE hosts.legacy_id END,
	updated_at = excluded.updated_at
`, h.ID, h.Name, h.Host, h.Port, h.Username, h.CredRef, h.HostKeyFP, h.TagsJSON, h.AutoTagsJSON, h.Role,
		h.Provider, h.Region, h.ExpireDate, h.MonthlyBwGB, h.UsedBwGB, h.Status, h.LastRTTMs,
		h.FactsJSON, h.ProbeJSON, zeroWriteInt, h.MutatingOps, h.LastMutatedAt,
		h.NetworkMode, h.PortRange, h.InternalIP,
		h.SSHRouteMode, h.SSHProxyURL, h.SSHJumpHostID, h.SSHBindNIC, h.ConsoleURL, h.ConsoleNote,
		h.Notes, h.LegacyID, h.CreatedAt, h.UpdatedAt)
	return err
}

func scanHostRow(scanner interface {
	Scan(dest ...any) error
}) (HostRecord, error) {
	var h HostRecord
	var zeroWriteInt int
	if err := scanner.Scan(
		&h.ID, &h.Name, &h.Host, &h.Port, &h.Username, &h.CredRef, &h.HostKeyFP, &h.TagsJSON, &h.AutoTagsJSON, &h.Role,
		&h.Provider, &h.Region, &h.ExpireDate, &h.MonthlyBwGB, &h.UsedBwGB, &h.Status, &h.LastRTTMs,
		&h.FactsJSON, &h.ProbeJSON, &zeroWriteInt, &h.MutatingOps, &h.LastMutatedAt,
		&h.NetworkMode, &h.PortRange, &h.InternalIP,
		&h.SSHRouteMode, &h.SSHProxyURL, &h.SSHJumpHostID, &h.SSHBindNIC, &h.ConsoleURL, &h.ConsoleNote,
		&h.Notes, &h.LegacyID, &h.CreatedAt, &h.UpdatedAt,
	); err != nil {
		return HostRecord{}, err
	}
	if strings.TrimSpace(h.AutoTagsJSON) == "" {
		h.AutoTagsJSON = "{}"
	}
	if strings.TrimSpace(h.SSHRouteMode) == "" {
		h.SSHRouteMode = "system"
	}
	h.ZeroWrite = zeroWriteInt != 0 && h.MutatingOps == 0
	return h, nil
}

const hostSelectColumns = `id, name, host, port, username, cred_ref, host_key_fp, tags_json, auto_tags_json, role,
       provider, region, expire_date, monthly_bw_gb, used_bw_gb, status, last_rtt_ms,
       facts_json, probe_json, zero_write, mutating_ops, last_mutated_at,
       network_mode, port_range, internal_ip,
       ssh_route_mode, ssh_proxy_url, ssh_jump_host_id, ssh_bind_nic, console_url, console_note,
       notes, legacy_id, created_at, updated_at`

func (s *Store) ListHosts(ctx context.Context) ([]HostRecord, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+hostSelectColumns+` FROM hosts ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]HostRecord, 0)
	for rows.Next() {
		h, err := scanHostRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) GetHost(ctx context.Context, id string) (HostRecord, error) {
	if s == nil {
		return HostRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return HostRecord{}, errStoreClosed
	}
	row := s.db.QueryRowContext(ctx, `SELECT `+hostSelectColumns+` FROM hosts WHERE id = ?`, strings.TrimSpace(id))
	h, err := scanHostRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return HostRecord{}, fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	return h, err
}

func (s *Store) DeleteHost(ctx context.Context, id string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	cleanID := strings.TrimSpace(id)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `DELETE FROM hosts WHERE id = ?`, cleanID)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM proxy_nodes WHERE host_id = ? AND source_type = 'self_hosted'`, cleanID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_telemetry_cache WHERE host_id = ?`, cleanID); err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)

	type bindingPatch struct {
		slug string
		next string
	}
	var bindPatches []bindingPatch
	if rows, qerr := tx.QueryContext(ctx, `SELECT slug, host_ids_json FROM flow_bindings WHERE instr(host_ids_json, ?) > 0`, cleanID); qerr == nil {
		for rows.Next() {
			var slug, raw string
			if rows.Scan(&slug, &raw) == nil {
				var ids []string
				if json.Unmarshal([]byte(raw), &ids) == nil {
					filtered := make([]string, 0, len(ids))
					removed := false
					for _, hid := range ids {
						if strings.TrimSpace(hid) == cleanID {
							removed = true
							continue
						}
						filtered = append(filtered, hid)
					}
					if removed {
						b, _ := json.Marshal(filtered)
						bindPatches = append(bindPatches, bindingPatch{slug: slug, next: string(b)})
					}
				}
			}
		}
		_ = rows.Close()
	}
	for _, bp := range bindPatches {
		if _, err := tx.ExecContext(ctx, `UPDATE flow_bindings SET host_ids_json = ?, updated_at = ? WHERE slug = ?`, bp.next, now, bp.slug); err != nil {
			return err
		}
	}

	type schedPatch struct {
		id   string
		next string
	}
	var schedPatches []schedPatch
	if rows, qerr := tx.QueryContext(ctx, `SELECT id, binding_json FROM flow_schedules WHERE instr(binding_json, ?) > 0`, cleanID); qerr == nil {
		for rows.Next() {
			var sid, raw string
			if rows.Scan(&sid, &raw) == nil {
				var obj map[string]any
				if json.Unmarshal([]byte(raw), &obj) == nil && obj != nil {
					if rawIDs, ok := obj["hostIds"].([]any); ok {
						filtered := make([]any, 0, len(rawIDs))
						removed := false
						for _, el := range rawIDs {
							if s, ok := el.(string); ok && strings.TrimSpace(s) == cleanID {
								removed = true
								continue
							}
							filtered = append(filtered, el)
						}
						if removed {
							obj["hostIds"] = filtered
							if b, merr := json.Marshal(obj); merr == nil {
								schedPatches = append(schedPatches, schedPatch{id: sid, next: string(b)})
							}
						}
					}
				}
			}
		}
		_ = rows.Close()
	}
	for _, sp := range schedPatches {
		if _, err := tx.ExecContext(ctx, `UPDATE flow_schedules SET binding_json = ?, updated_at = ? WHERE id = ?`, sp.next, now, sp.id); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) UpdateHostKeyFP(ctx context.Context, id, fp string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `UPDATE hosts SET host_key_fp = ?, updated_at = ? WHERE id = ?`, fp, now, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	return nil
}


// ResetHostProbeState explicitly clears stale TOFU fingerprint (when resetHostKey is true)
// and cached probe/facts/bandwidth state when a host's target endpoint or credentials change.
func (s *Store) ResetHostProbeState(ctx context.Context, id string, resetHostKey bool) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var (
		res sql.Result
		err error
	)
	if resetHostKey {
		res, err = s.db.ExecContext(ctx, `
UPDATE hosts
SET host_key_fp = '', status = 'unknown', last_rtt_ms = -1, facts_json = '{}', probe_json = '{}', auto_tags_json = '{}', used_bw_gb = 0, updated_at = ?
WHERE id = ?`, now, strings.TrimSpace(id))
	} else {
		res, err = s.db.ExecContext(ctx, `
UPDATE hosts
SET status = 'unknown', last_rtt_ms = -1, facts_json = '{}', probe_json = '{}', auto_tags_json = '{}', used_bw_gb = 0, updated_at = ?
WHERE id = ?`, now, strings.TrimSpace(id))
	}
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	return nil
}


func (s *Store) UpdateHostProbe(ctx context.Context, id, status string, lastRTTMs int, factsJSON, probeJSON string, usedBwGB float64) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(status) == "" {
		status = "unknown"
	}
	if strings.TrimSpace(factsJSON) == "" {
		factsJSON = "{}"
	}
	if strings.TrimSpace(probeJSON) == "" {
		probeJSON = "{}"
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE hosts SET
	status = ?,
	last_rtt_ms = ?,
	facts_json = CASE WHEN ? != '{}' THEN ? ELSE facts_json END,
	probe_json = CASE WHEN ? != '{}' THEN ? ELSE probe_json END,
	used_bw_gb = CASE WHEN ? > 0 THEN ? ELSE used_bw_gb END,
	updated_at = ?
WHERE id = ?`,
		status, lastRTTMs,
		factsJSON, factsJSON,
		probeJSON, probeJSON,
		usedBwGB, usedBwGB,
		now, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	return nil
}


// MergeHostProbeDimensions incrementally merges dimension sub-objects (e.g. hostfacts, directProbe,
// ipQuality, protocolDeploy, speedtest) into hosts.probe_json without overwriting or zeroing unrelated
// dimensions already stored on the host.
func (s *Store) MergeHostProbeDimensions(
	ctx context.Context,
	v *vault.Vault,
	id string,
	status string,
	lastRTTMs int,
	factsJSON string,
	dims map[string]any,
	usedBwGB float64,
) (string, error) {
	if s == nil {
		return "", errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return "", errStoreClosed
	}
	cleanID := strings.TrimSpace(id)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var existingProbe, existingStatus, existingFacts string
	var existingRTT int
	var existingUsedBw float64
	err = tx.QueryRowContext(ctx, `
SELECT probe_json, status, last_rtt_ms, facts_json, used_bw_gb
FROM hosts WHERE id = ?`, cleanID).Scan(&existingProbe, &existingStatus, &existingRTT, &existingFacts, &existingUsedBw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	if err != nil {
		return "", err
	}

	merged := make(map[string]any)
	if strings.TrimSpace(existingProbe) != "" && existingProbe != "{}" {
		_ = json.Unmarshal([]byte(existingProbe), &merged)
	}
	for k, val := range dims {
		if strings.TrimSpace(k) == "" || val == nil {
			continue
		}
		if v != nil {
			val = v.ScrubAny(val)
		}
		merged[k] = val
	}
	if _, hasHostID := merged["hostId"]; !hasHostID {
		merged["hostId"] = cleanID
	}
	mergedBytes, err := json.Marshal(merged)
	if err != nil {
		return "", fmt.Errorf("marshal merged probe_json: %w", err)
	}
	mergedJSON := string(mergedBytes)
	if v != nil {
		mergedJSON = v.ScrubJSON(mergedJSON)
	}

	nextStatus := existingStatus
	if strings.TrimSpace(status) != "" {
		nextStatus = strings.TrimSpace(status)
	}
	nextRTT := existingRTT
	if lastRTTMs >= 0 || nextStatus == "offline" {
		nextRTT = lastRTTMs
	}
	nextFacts := existingFacts
	if strings.TrimSpace(factsJSON) != "" && strings.TrimSpace(factsJSON) != "{}" {
		if v != nil {
			nextFacts = v.ScrubJSON(factsJSON)
		} else {
			nextFacts = factsJSON
		}
	}
	nextUsedBw := existingUsedBw
	if usedBwGB > 0 {
		nextUsedBw = usedBwGB
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `
UPDATE hosts SET
	status = ?,
	last_rtt_ms = ?,
	facts_json = ?,
	probe_json = ?,
	used_bw_gb = ?,
	updated_at = ?
WHERE id = ?`, nextStatus, nextRTT, nextFacts, mergedJSON, nextUsedBw, now, cleanID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return mergedJSON, nil
}

func (s *Store) MarkHostMutated(ctx context.Context, id string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
UPDATE hosts SET
	zero_write = 0,
	mutating_ops = mutating_ops + 1,
	last_mutated_at = ?,
	updated_at = ?
WHERE id = ?`, now, now, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	return nil
}


func (s *Store) HasHostMutated(ctx context.Context, id string) (bool, error) {
	if s == nil {
		return false, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return false, errStoreClosed
	}
	var zeroWriteInt, mutatingOps int
	err := s.db.QueryRowContext(ctx, `SELECT zero_write, mutating_ops FROM hosts WHERE id = ?`, strings.TrimSpace(id)).Scan(&zeroWriteInt, &mutatingOps)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("%w: %s", ErrHostNotFound, id)
	}
	if err != nil {
		return false, err
	}
	return zeroWriteInt == 0 || mutatingOps > 0, nil
}

func (s *Store) AppendHostLog(ctx context.Context, v *vault.Vault, entry HostLogRecord) (HostLogRecord, error) {
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = uuid.NewString()
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(entry.Category) == "" {
		entry.Category = "system"
	}
	if strings.TrimSpace(entry.Level) == "" {
		entry.Level = "info"
	}
	if strings.TrimSpace(entry.MetaJSON) == "" {
		entry.MetaJSON = "{}"
	}
	if v != nil {
		entry.Source = v.ScrubText(entry.Source)
		entry.Message = v.ScrubText(entry.Message)
		entry.MetaJSON = v.ScrubJSON(entry.MetaJSON)
	}
	if s == nil {
		return HostLogRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return HostLogRecord{}, errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO host_logs (id, host_id, category, level, source, message, meta_json, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.HostID, entry.Category, entry.Level, entry.Source, entry.Message, entry.MetaJSON, entry.CreatedAt)
	if err != nil {
		return HostLogRecord{}, err
	}
	return entry, nil
}

func (s *Store) ListHostLogs(ctx context.Context, hostID string, limit int) ([]HostLogRecord, error) {
	if limit <= 0 {
		limit = 200
	}
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, host_id, category, level, source, message, meta_json, created_at
FROM host_logs
WHERE host_id = ?
ORDER BY created_at DESC, id DESC
LIMIT ?`, strings.TrimSpace(hostID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]HostLogRecord, 0)
	for rows.Next() {
		var r HostLogRecord
		if err := rows.Scan(&r.ID, &r.HostID, &r.Category, &r.Level, &r.Source, &r.Message, &r.MetaJSON, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) RecordHostWorkflowRun(ctx context.Context, v *vault.Vault, run HostWorkflowRunRecord) (HostWorkflowRunRecord, error) {
	if strings.TrimSpace(run.ID) == "" {
		run.ID = uuid.NewString()
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(run.StartedAt) == "" {
		run.StartedAt = now
	}
	if strings.TrimSpace(run.CreatedAt) == "" {
		run.CreatedAt = now
	}
	if strings.TrimSpace(run.TriggerSource) == "" {
		run.TriggerSource = "manual"
	}
	if strings.TrimSpace(run.LogsJSON) == "" {
		run.LogsJSON = "[]"
	}
	if v != nil {
		run.Summary = v.ScrubText(run.Summary)
		run.LogsJSON = v.ScrubJSON(run.LogsJSON)
	}
	zw := 0
	if run.ZeroWrite {
		zw = 1
	}
	if s == nil {
		return HostWorkflowRunRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return HostWorkflowRunRecord{}, errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO host_workflow_runs (
	id, workflow_run_id, host_id, workflow_id, workflow_name, status, trigger_source,
	summary, logs_json, zero_write, started_at, finished_at, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	workflow_run_id = CASE WHEN excluded.workflow_run_id != '' THEN excluded.workflow_run_id ELSE host_workflow_runs.workflow_run_id END,
	status = excluded.status,
	summary = excluded.summary,
	logs_json = excluded.logs_json,
	zero_write = excluded.zero_write,
	finished_at = excluded.finished_at`,
		run.ID, run.WorkflowRunID, run.HostID, run.WorkflowID, run.WorkflowName, run.Status, run.TriggerSource,
		run.Summary, run.LogsJSON, zw, run.StartedAt, run.FinishedAt, run.CreatedAt)
	if err != nil {
		return HostWorkflowRunRecord{}, err
	}
	return run, nil
}

func (s *Store) ListHostWorkflowRuns(ctx context.Context, hostID string, limit int) ([]HostWorkflowRunRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, workflow_run_id, host_id, workflow_id, workflow_name, status, trigger_source,
       summary, logs_json, zero_write, started_at, finished_at, created_at
FROM host_workflow_runs
WHERE host_id = ?
ORDER BY created_at DESC, id DESC
LIMIT ?`, strings.TrimSpace(hostID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]HostWorkflowRunRecord, 0)
	for rows.Next() {
		var r HostWorkflowRunRecord
		var zw int
		if err := rows.Scan(
			&r.ID, &r.WorkflowRunID, &r.HostID, &r.WorkflowID, &r.WorkflowName, &r.Status, &r.TriggerSource,
			&r.Summary, &r.LogsJSON, &zw, &r.StartedAt, &r.FinishedAt, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		r.ZeroWrite = zw != 0
		out = append(out, r)
	}
	return out, rows.Err()
}
