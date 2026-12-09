package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"strings"
	"time"

	"routehelm/internal/lazyre"
	"routehelm/internal/vault"
)

var (
	ErrFlowBindingNotFound  = errors.New("flow binding not found")
	ErrFlowScheduleNotFound = errors.New("flow schedule not found")
	ErrFlowTrustNotFound    = errors.New("flow trust record not found")
	ErrFlowRunNotFound      = errors.New("flow run not found")
	ErrFlowRunStepNotFound  = errors.New("flow run step not found")
)

type FlowBindingRecord struct {
	Slug         string `json:"slug"`
	Mode         string `json:"mode"` // "static" | "dynamic"
	HostIDsJSON  string `json:"hostIdsJson"`
	SelectorJSON string `json:"selectorJson"`
	ParamsJSON   string `json:"paramsJson"`
	CanaryFirst  bool   `json:"canaryFirst"`
	UpdatedAt    string `json:"updatedAt"`
}

type FlowScheduleRecord struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	CronExpr    string `json:"cronExpr"`
	Enabled     bool   `json:"enabled"`
	BindingJSON string `json:"bindingJson"`
	LastRunAt   string `json:"lastRunAt"`
	NextRunAt   string `json:"nextRunAt"`
	UpdatedAt   string `json:"updatedAt"`
}

type FlowTrustRecord struct {
	Slug                string `json:"slug"`
	CodeDigest          string `json:"codeDigest"`
	TrustedAt           string `json:"trustedAt"`
	TrustedSnapshotJSON string `json:"trustedSnapshotJson"`
	TrustMode           string `json:"trustMode"`      // "digest" | "agent_managed"
	TrustedBy           string `json:"trustedBy"`      // "user" | "user_edit" | "builtin_template" | "agent_session" | "agent_managed" | "agent_auto_ops"
	LastAppDigest       string `json:"lastAppDigest"`  // latest app-mediated codeDigest (user/agent/template/imported)
	LastAppActor        string `json:"lastAppActor"`   // "user" | "agent" | "template" | "imported"
	ImportReviewed      bool   `json:"importReviewed"` // false for unreviewed .rhflow.zip import; sticky until explicit human TrustFlow
}

type FlowRunRecord struct {
	ID            string `json:"id"`
	Slug          string `json:"slug"`
	FlowName      string `json:"flowName"`
	TriggerSource string `json:"triggerSource"` // manual | step_test | retry | resume | cron | agent
	Status        string `json:"status"`        // running | waiting_canary | waiting_choice | paused | succeeded | degraded | needs_rescue | failed | canceled
	CodeDigest    string `json:"codeDigest"`
	HostIDsJSON   string `json:"hostIdsJson"`
	Summary       string `json:"summary"`
	ErrorMessage  string `json:"errorMessage"`
	StartedAt     string `json:"startedAt"`
	FinishedAt    string `json:"finishedAt"`
	CreatedAt     string `json:"createdAt"`
}

type FlowRunStepRecord struct {
	ID              int64  `json:"id"`
	RunID           string `json:"runId"`
	Slug            string `json:"slug"`
	HostID          string `json:"hostId"`
	StepID          string `json:"stepId"`
	StepIndex       int    `json:"stepIndex"`
	Kind            string `json:"kind"` // script | app | agent | local_script
	Status          string `json:"status"`
	Summary         string `json:"summary"`
	OutputJSON      string `json:"outputJson"`
	SecretsRefsJSON string `json:"secretsRefsJson"`
	EffectsJSON     string `json:"effectsJson"`
	LogText         string `json:"logText"`
	DurationMs      int64  `json:"durationMs"`
	StartedAt       string `json:"startedAt"`
	FinishedAt      string `json:"finishedAt"`
}

// --- Flow Bindings ---

func (s *Store) GetFlowBinding(ctx context.Context, slug string) (FlowBindingRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowBindingRecord{}, err
	}
	cleanSlug := strings.TrimSpace(slug)
	var rec FlowBindingRecord
	var canary int
	err = db.QueryRowContext(ctx, `
SELECT slug, mode, host_ids_json, selector_json, params_json, canary_first, updated_at
FROM flow_bindings WHERE slug = ?`, cleanSlug).Scan(
		&rec.Slug, &rec.Mode, &rec.HostIDsJSON, &rec.SelectorJSON, &rec.ParamsJSON, &canary, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return FlowBindingRecord{}, fmt.Errorf("%w: %s", ErrFlowBindingNotFound, cleanSlug)
	}
	if err != nil {
		return FlowBindingRecord{}, err
	}
	rec.CanaryFirst = canary != 0
	return rec, nil
}

func (s *Store) UpsertFlowBinding(ctx context.Context, v *vault.Vault, rec FlowBindingRecord) (FlowBindingRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowBindingRecord{}, err
	}
	rec.Slug = strings.TrimSpace(rec.Slug)
	if rec.Slug == "" {
		return FlowBindingRecord{}, errors.New("flow binding slug is required")
	}
	if strings.TrimSpace(rec.Mode) == "" {
		rec.Mode = "static"
	}
	if strings.TrimSpace(rec.HostIDsJSON) == "" {
		rec.HostIDsJSON = "[]"
	}
	if strings.TrimSpace(rec.SelectorJSON) == "" {
		rec.SelectorJSON = "{}"
	}
	if strings.TrimSpace(rec.ParamsJSON) == "" {
		rec.ParamsJSON = "{}"
	}
	wasScrubbed := false
	if v != nil {
		orig := rec.ParamsJSON
		rec.ParamsJSON = v.ScrubJSON(rec.ParamsJSON)
		wasScrubbed = rec.ParamsJSON != orig
	}
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)

	_, err = db.ExecContext(ctx, `
INSERT INTO flow_bindings (slug, mode, host_ids_json, selector_json, params_json, canary_first, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(slug) DO UPDATE SET
	mode = excluded.mode,
	host_ids_json = excluded.host_ids_json,
	selector_json = excluded.selector_json,
	params_json = excluded.params_json,
	canary_first = excluded.canary_first,
	updated_at = excluded.updated_at`,
		rec.Slug, rec.Mode, rec.HostIDsJSON, rec.SelectorJSON, rec.ParamsJSON, boolToInt(rec.CanaryFirst), rec.UpdatedAt,
	)
	if err != nil {
		return FlowBindingRecord{}, err
	}
	if wasScrubbed {
		_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return rec, nil
}

func (s *Store) DeleteFlowBinding(ctx context.Context, slug string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM flow_bindings WHERE slug = ?`, strings.TrimSpace(slug))
	return err
}

func (s *Store) ListFlowBindings(ctx context.Context) ([]FlowBindingRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT slug, mode, host_ids_json, selector_json, params_json, canary_first, updated_at
FROM flow_bindings ORDER BY slug ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FlowBindingRecord, 0)
	for rows.Next() {
		var rec FlowBindingRecord
		var canary int
		if err := rows.Scan(&rec.Slug, &rec.Mode, &rec.HostIDsJSON, &rec.SelectorJSON, &rec.ParamsJSON, &canary, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.CanaryFirst = canary != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// --- Flow Schedules ---

func (s *Store) GetFlowSchedule(ctx context.Context, id string) (FlowScheduleRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowScheduleRecord{}, err
	}
	cleanID := strings.TrimSpace(id)
	var rec FlowScheduleRecord
	var enabled int
	err = db.QueryRowContext(ctx, `
SELECT id, slug, name, cron_expr, enabled, binding_json, last_run_at, next_run_at, updated_at
FROM flow_schedules WHERE id = ?`, cleanID).Scan(
		&rec.ID, &rec.Slug, &rec.Name, &rec.CronExpr, &enabled, &rec.BindingJSON, &rec.LastRunAt, &rec.NextRunAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return FlowScheduleRecord{}, fmt.Errorf("%w: %s", ErrFlowScheduleNotFound, cleanID)
	}
	if err != nil {
		return FlowScheduleRecord{}, err
	}
	rec.Enabled = enabled != 0
	return rec, nil
}

func (s *Store) UpsertFlowSchedule(ctx context.Context, rec FlowScheduleRecord) (FlowScheduleRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowScheduleRecord{}, err
	}
	rec.ID = strings.TrimSpace(rec.ID)
	rec.Slug = strings.TrimSpace(rec.Slug)
	rec.CronExpr = strings.TrimSpace(rec.CronExpr)
	if rec.ID == "" || rec.Slug == "" || rec.CronExpr == "" {
		return FlowScheduleRecord{}, errors.New("flow schedule id, slug, and cronExpr are required")
	}
	if strings.TrimSpace(rec.BindingJSON) == "" {
		rec.BindingJSON = "{}"
	}
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.ExecContext(ctx, `
INSERT INTO flow_schedules (id, slug, name, cron_expr, enabled, binding_json, last_run_at, next_run_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	slug = excluded.slug,
	name = excluded.name,
	cron_expr = excluded.cron_expr,
	enabled = excluded.enabled,
	binding_json = excluded.binding_json,
	last_run_at = excluded.last_run_at,
	next_run_at = excluded.next_run_at,
	updated_at = excluded.updated_at`,
		rec.ID, rec.Slug, strings.TrimSpace(rec.Name), rec.CronExpr, boolToInt(rec.Enabled),
		rec.BindingJSON, strings.TrimSpace(rec.LastRunAt), strings.TrimSpace(rec.NextRunAt), rec.UpdatedAt,
	)
	if err != nil {
		return FlowScheduleRecord{}, err
	}
	return rec, nil
}

func (s *Store) DeleteFlowSchedule(ctx context.Context, id string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM flow_schedules WHERE id = ?`, strings.TrimSpace(id))
	return err
}

func (s *Store) DeleteFlowSchedulesBySlug(ctx context.Context, slug string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM flow_schedules WHERE slug = ?`, strings.TrimSpace(slug))
	return err
}

func (s *Store) ListFlowSchedules(ctx context.Context, slug string) ([]FlowScheduleRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	var (
		rows *sql.Rows
	)
	if clean := strings.TrimSpace(slug); clean != "" {
		rows, err = db.QueryContext(ctx, `
SELECT id, slug, name, cron_expr, enabled, binding_json, last_run_at, next_run_at, updated_at
FROM flow_schedules WHERE slug = ? ORDER BY updated_at DESC, id ASC`, clean)
	} else {
		rows, err = db.QueryContext(ctx, `
SELECT id, slug, name, cron_expr, enabled, binding_json, last_run_at, next_run_at, updated_at
FROM flow_schedules ORDER BY slug ASC, updated_at DESC, id ASC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FlowScheduleRecord, 0)
	for rows.Next() {
		var rec FlowScheduleRecord
		var enabled int
		if err := rows.Scan(&rec.ID, &rec.Slug, &rec.Name, &rec.CronExpr, &enabled, &rec.BindingJSON, &rec.LastRunAt, &rec.NextRunAt, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.Enabled = enabled != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) ListEnabledFlowSchedules(ctx context.Context) ([]FlowScheduleRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, slug, name, cron_expr, enabled, binding_json, last_run_at, next_run_at, updated_at
FROM flow_schedules WHERE enabled = 1 ORDER BY slug ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FlowScheduleRecord, 0)
	for rows.Next() {
		var rec FlowScheduleRecord
		var enabled int
		if err := rows.Scan(&rec.ID, &rec.Slug, &rec.Name, &rec.CronExpr, &enabled, &rec.BindingJSON, &rec.LastRunAt, &rec.NextRunAt, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.Enabled = enabled != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// --- Flow Trust ---

func normalizeFlowTrustMode(mode string) (string, error) {
	switch strings.TrimSpace(mode) {
	case "":
		return "", nil
	case "digest", "agent_managed":
		return strings.TrimSpace(mode), nil
	default:
		return "", fmt.Errorf("invalid flow trust mode %q (want digest or agent_managed)", mode)
	}
}

func (s *Store) GetFlowTrust(ctx context.Context, slug string) (FlowTrustRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowTrustRecord{}, err
	}
	cleanSlug := strings.TrimSpace(slug)
	var rec FlowTrustRecord
	var importReviewed int
	err = db.QueryRowContext(ctx, `
SELECT slug, code_digest, trusted_at, trusted_snapshot_json,
       trust_mode, trusted_by, last_app_digest, last_app_actor, import_reviewed
FROM flow_trust WHERE slug = ?`, cleanSlug).Scan(
		&rec.Slug, &rec.CodeDigest, &rec.TrustedAt, &rec.TrustedSnapshotJSON,
		&rec.TrustMode, &rec.TrustedBy, &rec.LastAppDigest, &rec.LastAppActor, &importReviewed,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return FlowTrustRecord{}, fmt.Errorf("%w: %s", ErrFlowTrustNotFound, cleanSlug)
	}
	if err != nil {
		return FlowTrustRecord{}, err
	}
	if strings.TrimSpace(rec.TrustMode) == "" {
		rec.TrustMode = "digest"
	}
	if strings.TrimSpace(rec.TrustedBy) == "" {
		rec.TrustedBy = "user"
	}
	rec.ImportReviewed = importReviewed != 0
	return rec, nil
}

func (s *Store) UpsertFlowTrust(ctx context.Context, rec FlowTrustRecord) (FlowTrustRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowTrustRecord{}, err
	}
	rec.Slug = strings.TrimSpace(rec.Slug)
	rec.CodeDigest = strings.TrimSpace(rec.CodeDigest)
	if rec.Slug == "" || rec.CodeDigest == "" {
		return FlowTrustRecord{}, errors.New("flow trust slug and codeDigest are required")
	}
	trustMode, err := normalizeFlowTrustMode(rec.TrustMode)
	if err != nil {
		return FlowTrustRecord{}, err
	}
	insertTrustMode := trustMode
	if insertTrustMode == "" {
		insertTrustMode = "digest"
	}
	trustedBy := strings.TrimSpace(rec.TrustedBy)
	if trustedBy == "" {
		trustedBy = "user"
	}
	if strings.TrimSpace(rec.TrustedAt) == "" {
		rec.TrustedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(rec.TrustedSnapshotJSON) == "" {
		rec.TrustedSnapshotJSON = "{}"
	}
	lastAppDigest := strings.TrimSpace(rec.LastAppDigest)
	if lastAppDigest == "" {
		lastAppDigest = rec.CodeDigest
	}
	lastAppActor := strings.TrimSpace(rec.LastAppActor)
	// Security invariant: only explicit human TrustFlow ("user") or official built-in template
	// seeding ("builtin_template") may flip an unreviewed import (import_reviewed=0) to 1.
	// Agent auto-trust ("agent_*") and human UI self-edits ("user_edit") preserve any sticky 0.
	canClearImportFlag := 0
	if trustedBy == "user" || trustedBy == "builtin_template" {
		canClearImportFlag = 1
	}

	_, err = db.ExecContext(ctx, `
INSERT INTO flow_trust (
	slug, code_digest, trusted_at, trusted_snapshot_json,
	trust_mode, trusted_by, last_app_digest, last_app_actor, import_reviewed
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1)
ON CONFLICT(slug) DO UPDATE SET
	code_digest = excluded.code_digest,
	trusted_at = excluded.trusted_at,
	trusted_snapshot_json = excluded.trusted_snapshot_json,
	trust_mode = CASE WHEN ? != '' THEN ? ELSE flow_trust.trust_mode END,
	trusted_by = excluded.trusted_by,
	last_app_digest = excluded.last_app_digest,
	last_app_actor = CASE WHEN excluded.last_app_actor != '' THEN excluded.last_app_actor ELSE flow_trust.last_app_actor END,
	import_reviewed = CASE WHEN ? = 1 THEN 1 ELSE flow_trust.import_reviewed END`,
		rec.Slug, rec.CodeDigest, rec.TrustedAt, rec.TrustedSnapshotJSON,
		insertTrustMode, trustedBy, lastAppDigest, lastAppActor,
		trustMode, trustMode, canClearImportFlag,
	)
	if err != nil {
		return FlowTrustRecord{}, err
	}
	return s.GetFlowTrust(ctx, rec.Slug)
}

// RecordFlowAppWrite records an app-mediated disk write (user UI edit, agent flow_upsert,
// undo, template creation, or .rhflow.zip import) without advancing code_digest.
// When importReviewed is non-nil and false (external .rhflow.zip import), it also resets
// code_digest=”, trust_mode='digest', and marks import_reviewed=0 (sticky until human TrustFlow).
func (s *Store) RecordFlowAppWrite(ctx context.Context, slug, digest, actor string, importReviewed *bool) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	cleanSlug := strings.TrimSpace(slug)
	if cleanSlug == "" {
		return errors.New("flow trust slug is required")
	}
	cleanDigest := strings.TrimSpace(digest)
	cleanActor := strings.TrimSpace(actor)

	if importReviewed != nil && !*importReviewed {
		_, err = db.ExecContext(ctx, `
INSERT INTO flow_trust (
	slug, code_digest, trusted_at, trusted_snapshot_json,
	trust_mode, trusted_by, last_app_digest, last_app_actor, import_reviewed
) VALUES (?, '', '', '{}', 'digest', 'user', ?, ?, 0)
ON CONFLICT(slug) DO UPDATE SET
	code_digest = '',
	trusted_at = '',
	trusted_snapshot_json = '{}',
	trust_mode = 'digest',
	trusted_by = 'user',
	last_app_digest = excluded.last_app_digest,
	last_app_actor = excluded.last_app_actor,
	import_reviewed = 0`,
			cleanSlug, cleanDigest, cleanActor,
		)
		return err
	}

	insertImportVal := 1
	explicitSetImport := 0
	if importReviewed != nil {
		insertImportVal = boolToInt(*importReviewed)
		explicitSetImport = 1
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO flow_trust (
	slug, code_digest, trusted_at, trusted_snapshot_json,
	trust_mode, trusted_by, last_app_digest, last_app_actor, import_reviewed
) VALUES (?, '', '', '{}', 'digest', 'user', ?, ?, ?)
ON CONFLICT(slug) DO UPDATE SET
	last_app_digest = excluded.last_app_digest,
	last_app_actor = excluded.last_app_actor,
	import_reviewed = CASE WHEN ? = 1 THEN excluded.import_reviewed ELSE flow_trust.import_reviewed END`,
		cleanSlug, cleanDigest, cleanActor, insertImportVal, explicitSetImport,
	)
	return err
}

// SetFlowTrustMode updates a flow's persistent trust mode ("digest" | "agent_managed").
func (s *Store) SetFlowTrustMode(ctx context.Context, slug, mode string) (FlowTrustRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowTrustRecord{}, err
	}
	cleanSlug := strings.TrimSpace(slug)
	if cleanSlug == "" {
		return FlowTrustRecord{}, errors.New("flow trust slug is required")
	}
	cleanMode, err := normalizeFlowTrustMode(mode)
	if err != nil || cleanMode == "" {
		if err != nil {
			return FlowTrustRecord{}, err
		}
		return FlowTrustRecord{}, errors.New("flow trust mode is required (digest or agent_managed)")
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO flow_trust (
	slug, code_digest, trusted_at, trusted_snapshot_json,
	trust_mode, trusted_by, last_app_digest, last_app_actor, import_reviewed
) VALUES (?, '', '', '{}', ?, 'user', '', '', 1)
ON CONFLICT(slug) DO UPDATE SET
	trust_mode = excluded.trust_mode`,
		cleanSlug, cleanMode,
	)
	if err != nil {
		return FlowTrustRecord{}, err
	}
	return s.GetFlowTrust(ctx, cleanSlug)
}

func (s *Store) DeleteFlowTrust(ctx context.Context, slug string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM flow_trust WHERE slug = ?`, strings.TrimSpace(slug))
	return err
}

func (s *Store) ListFlowTrusts(ctx context.Context) ([]FlowTrustRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT slug, code_digest, trusted_at, trusted_snapshot_json,
       trust_mode, trusted_by, last_app_digest, last_app_actor, import_reviewed
FROM flow_trust ORDER BY slug ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FlowTrustRecord, 0)
	for rows.Next() {
		var rec FlowTrustRecord
		var importReviewed int
		if err := rows.Scan(
			&rec.Slug, &rec.CodeDigest, &rec.TrustedAt, &rec.TrustedSnapshotJSON,
			&rec.TrustMode, &rec.TrustedBy, &rec.LastAppDigest, &rec.LastAppActor, &importReviewed,
		); err != nil {
			return nil, err
		}
		if strings.TrimSpace(rec.TrustMode) == "" {
			rec.TrustMode = "digest"
		}
		if strings.TrimSpace(rec.TrustedBy) == "" {
			rec.TrustedBy = "user"
		}
		rec.ImportReviewed = importReviewed != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// --- Flow Runs ---

func (s *Store) UpsertFlowRun(ctx context.Context, v *vault.Vault, rec FlowRunRecord) (FlowRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowRunRecord{}, err
	}
	rec.ID = strings.TrimSpace(rec.ID)
	rec.Slug = strings.TrimSpace(rec.Slug)
	if rec.ID == "" || rec.Slug == "" {
		return FlowRunRecord{}, errors.New("flow run id and slug are required")
	}
	if strings.TrimSpace(rec.TriggerSource) == "" {
		rec.TriggerSource = "manual"
	}
	if strings.TrimSpace(rec.Status) == "" {
		rec.Status = "running"
	}
	if strings.TrimSpace(rec.HostIDsJSON) == "" {
		rec.HostIDsJSON = "[]"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.StartedAt) == "" {
		rec.StartedAt = now
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	wasScrubbed := false
	if v != nil {
		origSum, origErr := rec.Summary, rec.ErrorMessage
		rec.Summary = v.ScrubText(rec.Summary)
		rec.ErrorMessage = v.ScrubText(rec.ErrorMessage)
		wasScrubbed = rec.Summary != origSum || rec.ErrorMessage != origErr
	}

	_, err = db.ExecContext(ctx, `
INSERT INTO flow_runs (
	id, slug, flow_name, trigger_source, status, code_digest,
	host_ids_json, summary, error_message, started_at, finished_at, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	flow_name = excluded.flow_name,
	status = excluded.status,
	code_digest = CASE WHEN excluded.code_digest != '' THEN excluded.code_digest ELSE flow_runs.code_digest END,
	host_ids_json = excluded.host_ids_json,
	summary = excluded.summary,
	error_message = excluded.error_message,
	finished_at = excluded.finished_at`,
		rec.ID, rec.Slug, rec.FlowName, rec.TriggerSource, rec.Status, rec.CodeDigest,
		rec.HostIDsJSON, rec.Summary, rec.ErrorMessage, rec.StartedAt, rec.FinishedAt, rec.CreatedAt,
	)
	if err != nil {
		return FlowRunRecord{}, err
	}
	if wasScrubbed {
		_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return rec, nil
}

func (s *Store) GetFlowRun(ctx context.Context, runID string) (FlowRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowRunRecord{}, err
	}
	cleanID := strings.TrimSpace(runID)
	var rec FlowRunRecord
	err = db.QueryRowContext(ctx, `
SELECT id, slug, flow_name, trigger_source, status, code_digest,
       host_ids_json, summary, error_message, started_at, finished_at, created_at
FROM flow_runs WHERE id = ?`, cleanID).Scan(
		&rec.ID, &rec.Slug, &rec.FlowName, &rec.TriggerSource, &rec.Status, &rec.CodeDigest,
		&rec.HostIDsJSON, &rec.Summary, &rec.ErrorMessage, &rec.StartedAt, &rec.FinishedAt, &rec.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return FlowRunRecord{}, fmt.Errorf("%w: %s", ErrFlowRunNotFound, cleanID)
	}
	return rec, err
}

func (s *Store) ListFlowRuns(ctx context.Context, slug string, limit int) ([]FlowRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	var rows *sql.Rows
	if clean := strings.TrimSpace(slug); clean != "" {
		rows, err = db.QueryContext(ctx, `
SELECT id, slug, flow_name, trigger_source, status, code_digest,
       host_ids_json, summary, error_message, started_at, finished_at, created_at
FROM flow_runs WHERE slug = ? ORDER BY created_at DESC LIMIT ?`, clean, limit)
	} else {
		rows, err = db.QueryContext(ctx, `
SELECT id, slug, flow_name, trigger_source, status, code_digest,
       host_ids_json, summary, error_message, started_at, finished_at, created_at
FROM flow_runs ORDER BY created_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FlowRunRecord, 0)
	for rows.Next() {
		var rec FlowRunRecord
		if err := rows.Scan(
			&rec.ID, &rec.Slug, &rec.FlowName, &rec.TriggerSource, &rec.Status, &rec.CodeDigest,
			&rec.HostIDsJSON, &rec.Summary, &rec.ErrorMessage, &rec.StartedAt, &rec.FinishedAt, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) ListFlowRunsByHost(ctx context.Context, hostID string, limit int) ([]FlowRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	cleanHost := strings.TrimSpace(hostID)
	if cleanHost == "" {
		return []FlowRunRecord{}, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	needle := `"` + cleanHost + `"`
	rows, err := db.QueryContext(ctx, `
SELECT r.id, r.slug, r.flow_name, r.trigger_source, r.status, r.code_digest,
       r.host_ids_json, r.summary, r.error_message, r.started_at, r.finished_at, r.created_at
FROM flow_runs r
WHERE instr(r.host_ids_json, ?) > 0
   OR EXISTS (SELECT 1 FROM flow_run_steps s WHERE s.run_id = r.id AND s.host_id = ?)
ORDER BY r.created_at DESC
LIMIT ?`, needle, cleanHost, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FlowRunRecord, 0)
	for rows.Next() {
		var rec FlowRunRecord
		if err := rows.Scan(
			&rec.ID, &rec.Slug, &rec.FlowName, &rec.TriggerSource, &rec.Status, &rec.CodeDigest,
			&rec.HostIDsJSON, &rec.Summary, &rec.ErrorMessage, &rec.StartedAt, &rec.FinishedAt, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) CountActiveFlowRuns(ctx context.Context) (int, error) {
	db, err := s.getDB()
	if err != nil {
		return 0, err
	}
	var cnt int
	err = db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM flow_runs
WHERE status IN ('running', 'executing', 'waiting_canary', 'waiting_choice', 'waiting_hitl', 'waiting_gate', 'paused')`).Scan(&cnt)
	return cnt, err
}

func (s *Store) ReconcileOrphanedFlowRuns(ctx context.Context) (int64, error) {
	db, err := s.getDB()
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := db.ExecContext(ctx, `
UPDATE flow_runs
SET status = 'failed',
    error_message = CASE WHEN error_message = '' THEN 'interrupted by app restart' ELSE error_message END,
    finished_at = CASE WHEN finished_at = '' THEN ? ELSE finished_at END
WHERE status IN ('running', 'executing', 'waiting_canary', 'waiting_choice', 'paused')`, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// --- Flow Run Steps (with O(1) prior-output backfill) ---

func (s *Store) InsertFlowRunStep(ctx context.Context, v *vault.Vault, rec FlowRunStepRecord) (FlowRunStepRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowRunStepRecord{}, err
	}
	rec.RunID = strings.TrimSpace(rec.RunID)
	rec.Slug = strings.TrimSpace(rec.Slug)
	rec.StepID = strings.TrimSpace(rec.StepID)
	if rec.RunID == "" || rec.Slug == "" || rec.StepID == "" {
		return FlowRunStepRecord{}, errors.New("flow run step runId, slug, and stepId are required")
	}
	if strings.TrimSpace(rec.Status) == "" {
		rec.Status = "running"
	}
	if strings.TrimSpace(rec.OutputJSON) == "" {
		rec.OutputJSON = "{}"
	}
	if strings.TrimSpace(rec.SecretsRefsJSON) == "" {
		rec.SecretsRefsJSON = "{}"
	}
	if strings.TrimSpace(rec.EffectsJSON) == "" {
		rec.EffectsJSON = "[]"
	}
	if strings.TrimSpace(rec.StartedAt) == "" {
		rec.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	wasScrubbed := scrubFlowRunStep(v, &rec)

	res, err := db.ExecContext(ctx, `
INSERT INTO flow_run_steps (
	run_id, slug, host_id, step_id, step_index, kind, status,
	summary, output_json, secrets_refs_json, effects_json, log_text,
	duration_ms, started_at, finished_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.RunID, rec.Slug, strings.TrimSpace(rec.HostID), rec.StepID, rec.StepIndex,
		strings.TrimSpace(rec.Kind), rec.Status, rec.Summary, rec.OutputJSON,
		rec.SecretsRefsJSON, rec.EffectsJSON, rec.LogText, rec.DurationMs, rec.StartedAt, rec.FinishedAt,
	)
	if err != nil {
		return FlowRunStepRecord{}, err
	}
	if id, ierr := res.LastInsertId(); ierr == nil {
		rec.ID = id
	}
	if wasScrubbed {
		_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return rec, nil
}

func (s *Store) UpdateFlowRunStep(ctx context.Context, v *vault.Vault, rec FlowRunStepRecord) (FlowRunStepRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowRunStepRecord{}, err
	}
	if rec.ID <= 0 {
		return FlowRunStepRecord{}, errors.New("flow run step id is required for update")
	}
	if strings.TrimSpace(rec.OutputJSON) == "" {
		rec.OutputJSON = "{}"
	}
	if strings.TrimSpace(rec.SecretsRefsJSON) == "" {
		rec.SecretsRefsJSON = "{}"
	}
	if strings.TrimSpace(rec.EffectsJSON) == "" {
		rec.EffectsJSON = "[]"
	}
	wasScrubbed := scrubFlowRunStep(v, &rec)

	_, err = db.ExecContext(ctx, `
UPDATE flow_run_steps
SET status = ?, summary = ?, output_json = ?, secrets_refs_json = ?,
    effects_json = ?, log_text = ?, duration_ms = ?, finished_at = ?
WHERE id = ?`,
		rec.Status, rec.Summary, rec.OutputJSON, rec.SecretsRefsJSON,
		rec.EffectsJSON, rec.LogText, rec.DurationMs, rec.FinishedAt, rec.ID,
	)
	if err != nil {
		return FlowRunStepRecord{}, err
	}
	if wasScrubbed {
		_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return rec, nil
}

func (s *Store) ListFlowRunSteps(ctx context.Context, runID, hostID string) ([]FlowRunStepRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	var (
		rows *sql.Rows
	)
	if cleanHost := strings.TrimSpace(hostID); cleanHost != "" {
		rows, err = db.QueryContext(ctx, `
SELECT id, run_id, slug, host_id, step_id, step_index, kind, status,
       summary, output_json, secrets_refs_json, effects_json, log_text,
       duration_ms, started_at, finished_at
FROM flow_run_steps
WHERE run_id = ? AND host_id = ?
ORDER BY step_index ASC, id ASC`, strings.TrimSpace(runID), cleanHost)
	} else {
		rows, err = db.QueryContext(ctx, `
SELECT id, run_id, slug, host_id, step_id, step_index, kind, status,
       summary, output_json, secrets_refs_json, effects_json, log_text,
       duration_ms, started_at, finished_at
FROM flow_run_steps
WHERE run_id = ?
ORDER BY host_id ASC, step_index ASC, id ASC`, strings.TrimSpace(runID))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFlowRunStepRows(rows)
}

// GetLatestSucceededFlowStep performs an O(1) indexed lookup (via idx_flow_run_steps_backfill)
// for the most recent succeeded execution of (slug, hostID, stepID) to backfill single-step test runs.
func (s *Store) GetLatestSucceededFlowStep(ctx context.Context, slug, hostID, stepID string) (FlowRunStepRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return FlowRunStepRecord{}, err
	}
	var rec FlowRunStepRecord
	err = db.QueryRowContext(ctx, `
SELECT id, run_id, slug, host_id, step_id, step_index, kind, status,
       summary, output_json, secrets_refs_json, effects_json, log_text,
       duration_ms, started_at, finished_at
FROM flow_run_steps
WHERE slug = ? AND host_id = ? AND step_id = ? AND status = 'succeeded'
ORDER BY id DESC
LIMIT 1`, strings.TrimSpace(slug), strings.TrimSpace(hostID), strings.TrimSpace(stepID)).Scan(
		&rec.ID, &rec.RunID, &rec.Slug, &rec.HostID, &rec.StepID, &rec.StepIndex, &rec.Kind, &rec.Status,
		&rec.Summary, &rec.OutputJSON, &rec.SecretsRefsJSON, &rec.EffectsJSON, &rec.LogText,
		&rec.DurationMs, &rec.StartedAt, &rec.FinishedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return FlowRunStepRecord{}, fmt.Errorf("%w: %s/%s/%s", ErrFlowRunStepNotFound, slug, hostID, stepID)
	}
	return rec, err
}

// GetLatestSucceededFlowStepsForHost returns the latest succeeded FlowRunStepRecord per step_id
// for a given (slug, hostID) so single-step testing can automatically backfill all prior outputs & secret refs.
func (s *Store) GetLatestSucceededFlowStepsForHost(ctx context.Context, slug, hostID string) (map[string]FlowRunStepRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT s.id, s.run_id, s.slug, s.host_id, s.step_id, s.step_index, s.kind, s.status,
       s.summary, s.output_json, s.secrets_refs_json, s.effects_json, s.log_text,
       s.duration_ms, s.started_at, s.finished_at
FROM flow_run_steps s
INNER JOIN (
	SELECT step_id, MAX(id) AS max_id
	FROM flow_run_steps
	WHERE slug = ? AND host_id = ? AND status = 'succeeded'
	GROUP BY step_id
) latest ON latest.max_id = s.id
ORDER BY s.step_index ASC`, strings.TrimSpace(slug), strings.TrimSpace(hostID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := scanFlowRunStepRows(rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]FlowRunStepRecord, len(list))
	for _, rec := range list {
		out[rec.StepID] = rec
	}
	return out, nil
}

var reFlowVaultRef = lazyre.Regexp{Pattern: `vault://(?:ssh|providers|scripts|generic|api|proxy|secret|connector|probe|sub|node|flow)/[a-zA-Z0-9._-]+`}

// FlowVaultRefScanner returns a Vault SettingsRefScanner inspecting flow_bindings.params_json
// and flow_run_steps.secrets_refs_json so Vault orphan cleanup never deletes active Flow v2 secret handles.
func (s *Store) FlowVaultRefScanner() vault.SettingsRefScanner {
	return func(ctx context.Context) (map[string][]vault.CredentialRefUsage, error) {
		out := make(map[string][]vault.CredentialRefUsage)
		if s == nil {
			return out, nil
		}
		db, err := s.getDB()
		if err != nil {
			return out, nil
		}
		addMatches := func(raw, ownerType, ownerID, field string) {
			if !strings.Contains(raw, "vault://") {
				return
			}
			for _, ref := range reFlowVaultRef.FindAllString(raw, -1) {
				out[ref] = append(out[ref], vault.CredentialRefUsage{
					OwnerType: ownerType,
					OwnerID:   ownerID,
					Field:     field,
				})
			}
		}
		if rows, err := db.QueryContext(ctx, `SELECT slug, params_json FROM flow_bindings WHERE instr(params_json, 'vault://') > 0`); err == nil {
			defer rows.Close()
			for rows.Next() {
				var slug, paramsJSON string
				if rows.Scan(&slug, &paramsJSON) == nil {
					addMatches(paramsJSON, "flow_binding", slug, "paramsJson")
				}
			}
		}
		if rows, err := db.QueryContext(ctx, `SELECT id, slug, binding_json FROM flow_schedules WHERE instr(binding_json, 'vault://') > 0`); err == nil {
			defer rows.Close()
			for rows.Next() {
				var id, slug, bindingJSON string
				if rows.Scan(&id, &slug, &bindingJSON) == nil {
					addMatches(bindingJSON, "flow_schedule", slug+"/"+id, "bindingJson")
				}
			}
		}
		if rows, err := db.QueryContext(ctx, `SELECT slug, step_id, secrets_refs_json FROM flow_run_steps WHERE instr(secrets_refs_json, 'vault://') > 0`); err == nil {
			defer rows.Close()
			for rows.Next() {
				var slug, stepID, refsJSON string
				if rows.Scan(&slug, &stepID, &refsJSON) == nil {
					addMatches(refsJSON, "flow_step_secret", slug+"/"+stepID, "secretsRefsJson")
				}
			}
		}
		return out, nil
	}
}

func scrubFlowRunStep(v *vault.Vault, rec *FlowRunStepRecord) bool {
	if v == nil || rec == nil {
		return false
	}
	o1, o2, o3, o4 := rec.Summary, rec.OutputJSON, rec.EffectsJSON, rec.LogText
	rec.Summary = v.ScrubText(rec.Summary)
	rec.OutputJSON = v.ScrubJSON(rec.OutputJSON)
	rec.EffectsJSON = v.ScrubJSON(rec.EffectsJSON)
	rec.LogText = v.ScrubText(rec.LogText)
	return rec.Summary != o1 || rec.OutputJSON != o2 || rec.EffectsJSON != o3 || rec.LogText != o4
}

func scanFlowRunStepRows(rows *sql.Rows) ([]FlowRunStepRecord, error) {
	out := make([]FlowRunStepRecord, 0)
	for rows.Next() {
		var rec FlowRunStepRecord
		if err := rows.Scan(
			&rec.ID, &rec.RunID, &rec.Slug, &rec.HostID, &rec.StepID, &rec.StepIndex, &rec.Kind, &rec.Status,
			&rec.Summary, &rec.OutputJSON, &rec.SecretsRefsJSON, &rec.EffectsJSON, &rec.LogText,
			&rec.DurationMs, &rec.StartedAt, &rec.FinishedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
