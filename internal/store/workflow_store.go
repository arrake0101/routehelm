package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/vault"
)

var (
	ErrWorkflowNotFound           = errors.New("workflow not found")
	ErrWorkflowRunNotFound        = errors.New("workflow run not found")
	ErrWorkflowCheckpointNotFound = errors.New("workflow checkpoint not found")
)

type WorkflowCheckpointRecord struct {
	CheckpointID string `json:"checkpointId"`
	RunID        string `json:"runId"`
	WorkflowID   string `json:"workflowId"`
	NodeID       string `json:"nodeId"`
	StateJSON    string `json:"stateJson"`
	Data         []byte `json:"-"`
	Status       string `json:"status"` // "active" | "resumed" | "completed" | "cancelled"
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

type WorkflowArtifactRecord struct {
	ID          string `json:"id"`
	RunID       string `json:"runId"`
	WorkflowID  string `json:"workflowId"`
	NodeID      string `json:"nodeId"`
	Kind        string `json:"kind"` // "url_copy" | "qr" | "metrics_table" | "text_file"
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	Value       string `json:"value"`
	ColumnsJSON string `json:"columnsJson"`
	RowsJSON    string `json:"rowsJson"`
	Filename    string `json:"filename"`
	CreatedAt   string `json:"createdAt"`
}

type WorkflowRecord struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	IsOfficial        bool   `json:"isOfficial"`
	TemplateID        string `json:"templateId"`
	CronExpr          string `json:"cronExpr"`
	CronEnabled       bool   `json:"cronEnabled"`
	LastCronAt        string `json:"lastCronAt"`
	DefaultMode       string `json:"defaultMode"`
	DefaultFailPolicy string `json:"defaultFailPolicy"`
	DefinitionJSON    string `json:"definitionJson"`
	DraftJSON         string `json:"draftJson"`
	TrustedDigest     string `json:"trustedDigest"`
	TrustedAt         string `json:"trustedAt"`
	HostSelectorJSON  string `json:"hostSelectorJson"`
	IsDraftFromChat   bool   `json:"isDraftFromChat"`
	BatchFirstGuard   bool   `json:"batchFirstGuard"`
	CreatedAt         string `json:"createdAt"`
	UpdatedAt         string `json:"updatedAt"`
}

type WorkflowRunRecord struct {
	ID                     string `json:"id"`
	WorkflowID             string `json:"workflowId"`
	WorkflowName           string `json:"workflowName"`
	TriggerSource          string `json:"triggerSource"`
	Mode                   string `json:"mode"`
	FailPolicy             string `json:"failPolicy"`
	Status                 string `json:"status"`
	HostIDsJSON            string `json:"hostIdsJson"`
	CanaryHostID           string `json:"canaryHostId"`
	PendingHITLID          string `json:"pendingHitlId"`
	PendingNodeID          string `json:"pendingNodeId"`
	DefinitionSnapshotJSON string `json:"definitionSnapshotJson"`
	HostStatesJSON         string `json:"hostStatesJson"`
	NodeStatesJSON         string `json:"nodeStatesJson"`
	InputsJSON             string `json:"inputsJson"`
	PendingApprovalJSON    string `json:"pendingApprovalJson"`
	CheckpointID           string `json:"checkpointId"`
	BatchID                string `json:"batchId"`
	BatchIndex             int    `json:"batchIndex"`
	BatchTotal             int    `json:"batchTotal"`
	Summary                string `json:"summary"`
	ZeroTokens             bool   `json:"zeroTokens"`
	StartedAt              string `json:"startedAt"`
	FinishedAt             string `json:"finishedAt"`
	CreatedAt              string `json:"createdAt"`
}

type WorkflowStepLogRecord struct {
	ID         string `json:"id"`
	RunID      string `json:"runId"`
	HostID     string `json:"hostId"`
	NodeID     string `json:"nodeId"`
	BlockType  string `json:"blockType"`
	Status     string `json:"status"`
	OutPort    string `json:"outPort"`
	InputJSON  string `json:"inputJson"`
	OutputJSON string `json:"outputJson"`
	LogsText   string `json:"logsText"`
	ErrorText  string `json:"errorText"`
	ZeroWrite  bool   `json:"zeroWrite"`
	DurationMs int64  `json:"durationMs"`
	Attempt    int    `json:"attempt"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
	CreatedAt  string `json:"createdAt"`
}

func (s *Store) UpsertWorkflow(ctx context.Context, v *vault.Vault, rec WorkflowRecord) (WorkflowRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "wf_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		if existing, err := s.GetWorkflow(ctx, rec.ID); err == nil && existing.CreatedAt != "" {
			rec.CreatedAt = existing.CreatedAt
		} else {
			rec.CreatedAt = now
		}
	}
	rec.UpdatedAt = now
	if strings.TrimSpace(rec.DefaultMode) == "" {
		rec.DefaultMode = "canary"
	}
	if strings.TrimSpace(rec.DefaultFailPolicy) == "" {
		rec.DefaultFailPolicy = "stop_on_error"
	}
	if strings.TrimSpace(rec.DefinitionJSON) == "" {
		rec.DefinitionJSON = "{}"
	}
	rec.Name = scrubStr(v, strings.TrimSpace(rec.Name))
	rec.Description = scrubStr(v, rec.Description)
	rec.DefinitionJSON = scrubJSONStr(v, rec.DefinitionJSON)
	rec.DraftJSON = scrubJSONStr(v, rec.DraftJSON)

	isOff := 0
	if rec.IsOfficial {
		isOff = 1
	}
	cronEn := 0
	if rec.CronEnabled {
		cronEn = 1
	}
	isDraft := 0
	if rec.IsDraftFromChat {
		isDraft = 1
	}
	batchGuard := 0
	if rec.BatchFirstGuard {
		batchGuard = 1
	}
	rec.TrustedDigest = strings.TrimSpace(rec.TrustedDigest)
	rec.TrustedAt = strings.TrimSpace(rec.TrustedAt)
	rec.HostSelectorJSON = scrubJSONStr(v, strings.TrimSpace(rec.HostSelectorJSON))

	if s == nil {
		return WorkflowRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowRecord{}, errStoreClosed
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflows (
	id, name, description, is_official, template_id, cron_expr, cron_enabled,
	last_cron_at, default_mode, default_fail_policy, definition_json, draft_json,
	trusted_digest, trusted_at, host_selector_json, is_draft_from_chat, batch_first_guard,
	created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name = excluded.name,
	description = excluded.description,
	is_official = excluded.is_official,
	template_id = excluded.template_id,
	cron_expr = excluded.cron_expr,
	cron_enabled = excluded.cron_enabled,
	last_cron_at = excluded.last_cron_at,
	default_mode = excluded.default_mode,
	default_fail_policy = excluded.default_fail_policy,
	definition_json = excluded.definition_json,
	draft_json = excluded.draft_json,
	trusted_digest = excluded.trusted_digest,
	trusted_at = excluded.trusted_at,
	host_selector_json = excluded.host_selector_json,
	is_draft_from_chat = excluded.is_draft_from_chat,
	batch_first_guard = excluded.batch_first_guard,
	updated_at = excluded.updated_at`,
		rec.ID, rec.Name, rec.Description, isOff, rec.TemplateID, rec.CronExpr, cronEn,
		rec.LastCronAt, rec.DefaultMode, rec.DefaultFailPolicy, rec.DefinitionJSON, rec.DraftJSON,
		rec.TrustedDigest, rec.TrustedAt, rec.HostSelectorJSON, isDraft, batchGuard,
		rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return WorkflowRecord{}, err
	}
	return rec, nil
}

func (s *Store) GetWorkflow(ctx context.Context, id string) (WorkflowRecord, error) {
	if s == nil {
		return WorkflowRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowRecord{}, errStoreClosed
	}
	var rec WorkflowRecord
	var isOff, cronEn, isDraft, batchGuard int
	err := s.db.QueryRowContext(ctx, `
SELECT id, name, description, is_official, template_id, cron_expr, cron_enabled,
       last_cron_at, default_mode, default_fail_policy, definition_json, draft_json,
       trusted_digest, trusted_at, host_selector_json, is_draft_from_chat, batch_first_guard,
       created_at, updated_at
FROM workflows WHERE id = ?`, strings.TrimSpace(id)).Scan(
		&rec.ID, &rec.Name, &rec.Description, &isOff, &rec.TemplateID, &rec.CronExpr, &cronEn,
		&rec.LastCronAt, &rec.DefaultMode, &rec.DefaultFailPolicy, &rec.DefinitionJSON, &rec.DraftJSON,
		&rec.TrustedDigest, &rec.TrustedAt, &rec.HostSelectorJSON, &isDraft, &batchGuard,
		&rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowRecord{}, fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
	}
	if err != nil {
		return WorkflowRecord{}, err
	}
	rec.IsOfficial = isOff != 0
	rec.CronEnabled = cronEn != 0
	rec.IsDraftFromChat = isDraft != 0
	rec.BatchFirstGuard = batchGuard != 0
	return rec, nil
}

func (s *Store) ListWorkflows(ctx context.Context) ([]WorkflowRecord, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, description, is_official, template_id, cron_expr, cron_enabled,
       last_cron_at, default_mode, default_fail_policy, definition_json, draft_json,
       trusted_digest, trusted_at, host_selector_json, is_draft_from_chat, batch_first_guard,
       created_at, updated_at
FROM workflows
ORDER BY updated_at DESC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkflowRecord, 0)
	for rows.Next() {
		var rec WorkflowRecord
		var isOff, cronEn, isDraft, batchGuard int
		if err := rows.Scan(
			&rec.ID, &rec.Name, &rec.Description, &isOff, &rec.TemplateID, &rec.CronExpr, &cronEn,
			&rec.LastCronAt, &rec.DefaultMode, &rec.DefaultFailPolicy, &rec.DefinitionJSON, &rec.DraftJSON,
			&rec.TrustedDigest, &rec.TrustedAt, &rec.HostSelectorJSON, &isDraft, &batchGuard,
			&rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		rec.IsOfficial = isOff != 0
		rec.CronEnabled = cronEn != 0
		rec.IsDraftFromChat = isDraft != 0
		rec.BatchFirstGuard = batchGuard != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) UpdateWorkflowTrust(ctx context.Context, id, trustedDigest, trustedAt string, clearDraft bool) error {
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
	if clearDraft {
		res, err = s.db.ExecContext(ctx, `
UPDATE workflows
SET trusted_digest = ?,
    trusted_at = ?,
    is_draft_from_chat = 0,
    updated_at = ?
WHERE id = ?`, strings.TrimSpace(trustedDigest), strings.TrimSpace(trustedAt), now, strings.TrimSpace(id))
	} else {
		res, err = s.db.ExecContext(ctx, `
UPDATE workflows
SET trusted_digest = ?,
    trusted_at = ?,
    updated_at = ?
WHERE id = ?`, strings.TrimSpace(trustedDigest), strings.TrimSpace(trustedAt), now, strings.TrimSpace(id))
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
	}
	return nil
}

func (s *Store) DeleteWorkflow(ctx context.Context, id string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM workflows WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
	}
	return nil
}

func (s *Store) UpdateWorkflowCron(ctx context.Context, id, cronExpr string, enabled bool, lastCronAt string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	cronEn := 0
	if enabled {
		cronEn = 1
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE workflows
SET cron_expr = ?,
    cron_enabled = ?,
    last_cron_at = CASE WHEN ? != '' THEN ? ELSE last_cron_at END,
    updated_at = ?
WHERE id = ?`,
		strings.TrimSpace(cronExpr), cronEn, lastCronAt, lastCronAt, now, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
	}
	return nil
}

func (s *Store) CreateWorkflowRun(ctx context.Context, v *vault.Vault, rec WorkflowRunRecord) (WorkflowRunRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "wfr_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.StartedAt) == "" {
		rec.StartedAt = now
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	if strings.TrimSpace(rec.TriggerSource) == "" {
		rec.TriggerSource = "manual"
	}
	if strings.TrimSpace(rec.Mode) == "" {
		rec.Mode = "canary"
	}
	if strings.TrimSpace(rec.FailPolicy) == "" {
		rec.FailPolicy = "stop_on_error"
	}
	if strings.TrimSpace(rec.HostIDsJSON) == "" {
		rec.HostIDsJSON = "[]"
	}
	if strings.TrimSpace(rec.DefinitionSnapshotJSON) == "" {
		rec.DefinitionSnapshotJSON = "{}"
	}
	if strings.TrimSpace(rec.HostStatesJSON) == "" {
		rec.HostStatesJSON = "{}"
	}
	if strings.TrimSpace(rec.NodeStatesJSON) == "" {
		rec.NodeStatesJSON = "{}"
	}
	if strings.TrimSpace(rec.InputsJSON) == "" {
		rec.InputsJSON = "{}"
	}
	if strings.TrimSpace(rec.PendingApprovalJSON) == "" {
		rec.PendingApprovalJSON = "{}"
	}

	origSnap, origHS, origNS, origIn, origPA, origSum := rec.DefinitionSnapshotJSON, rec.HostStatesJSON, rec.NodeStatesJSON, rec.InputsJSON, rec.PendingApprovalJSON, rec.Summary
	rec.WorkflowName = scrubStr(v, rec.WorkflowName)
	rec.DefinitionSnapshotJSON = scrubJSONStr(v, rec.DefinitionSnapshotJSON)
	rec.HostStatesJSON = scrubJSONStr(v, rec.HostStatesJSON)
	rec.NodeStatesJSON = scrubJSONStr(v, rec.NodeStatesJSON)
	rec.InputsJSON = scrubJSONStr(v, rec.InputsJSON)
	rec.PendingApprovalJSON = scrubJSONStr(v, rec.PendingApprovalJSON)
	rec.Summary = scrubStr(v, rec.Summary)
	wasScrubbed := rec.DefinitionSnapshotJSON != origSnap || rec.HostStatesJSON != origHS || rec.NodeStatesJSON != origNS || rec.InputsJSON != origIn || rec.PendingApprovalJSON != origPA || rec.Summary != origSum

	zt := 0
	if rec.ZeroTokens {
		zt = 1
	}

	if s == nil {
		return WorkflowRunRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowRunRecord{}, errStoreClosed
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflow_runs (
	id, workflow_id, workflow_name, trigger_source, mode, fail_policy, status,
	host_ids_json, canary_host_id, pending_hitl_id, pending_node_id,
	definition_snapshot_json, host_states_json, node_states_json, inputs_json,
	pending_approval_json, checkpoint_id, batch_id, batch_index, batch_total,
	summary, zero_tokens, started_at, finished_at, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.WorkflowID, rec.WorkflowName, rec.TriggerSource, rec.Mode, rec.FailPolicy, rec.Status,
		rec.HostIDsJSON, rec.CanaryHostID, rec.PendingHITLID, rec.PendingNodeID,
		rec.DefinitionSnapshotJSON, rec.HostStatesJSON, rec.NodeStatesJSON, rec.InputsJSON,
		rec.PendingApprovalJSON, rec.CheckpointID, rec.BatchID, rec.BatchIndex, rec.BatchTotal,
		rec.Summary, zt, rec.StartedAt, rec.FinishedAt, rec.CreatedAt)
	if err != nil {
		return WorkflowRunRecord{}, err
	}
	if wasScrubbed {
		_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return rec, nil
}

func (s *Store) UpdateWorkflowRun(ctx context.Context, v *vault.Vault, rec WorkflowRunRecord) (WorkflowRunRecord, error) {
	if strings.TrimSpace(rec.HostStatesJSON) == "" {
		rec.HostStatesJSON = "{}"
	}
	if strings.TrimSpace(rec.NodeStatesJSON) == "" {
		rec.NodeStatesJSON = "{}"
	}
	if strings.TrimSpace(rec.InputsJSON) == "" {
		rec.InputsJSON = "{}"
	}
	if strings.TrimSpace(rec.PendingApprovalJSON) == "" {
		rec.PendingApprovalJSON = "{}"
	}
	origHS, origNS, origIn, origPA, origSum := rec.HostStatesJSON, rec.NodeStatesJSON, rec.InputsJSON, rec.PendingApprovalJSON, rec.Summary
	rec.HostStatesJSON = scrubJSONStr(v, rec.HostStatesJSON)
	rec.NodeStatesJSON = scrubJSONStr(v, rec.NodeStatesJSON)
	rec.InputsJSON = scrubJSONStr(v, rec.InputsJSON)
	rec.PendingApprovalJSON = scrubJSONStr(v, rec.PendingApprovalJSON)
	rec.Summary = scrubStr(v, rec.Summary)
	wasScrubbed := rec.HostStatesJSON != origHS || rec.NodeStatesJSON != origNS || rec.InputsJSON != origIn || rec.PendingApprovalJSON != origPA || rec.Summary != origSum

	zt := 0
	if rec.ZeroTokens {
		zt = 1
	}

	if s == nil {
		return WorkflowRunRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowRunRecord{}, errStoreClosed
	}

	res, err := s.db.ExecContext(ctx, `
UPDATE workflow_runs
SET status = ?,
    canary_host_id = ?,
    pending_hitl_id = ?,
    pending_node_id = ?,
    host_states_json = ?,
    node_states_json = ?,
    inputs_json = ?,
    pending_approval_json = ?,
    checkpoint_id = ?,
    batch_id = ?,
    batch_index = ?,
    batch_total = ?,
    summary = ?,
    zero_tokens = ?,
    finished_at = ?
WHERE id = ?`,
		rec.Status, rec.CanaryHostID, rec.PendingHITLID, rec.PendingNodeID,
		rec.HostStatesJSON, rec.NodeStatesJSON, rec.InputsJSON,
		rec.PendingApprovalJSON, rec.CheckpointID, rec.BatchID, rec.BatchIndex, rec.BatchTotal,
		rec.Summary, zt, rec.FinishedAt, rec.ID)
	if err != nil {
		return WorkflowRunRecord{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return WorkflowRunRecord{}, fmt.Errorf("%w: %s", ErrWorkflowRunNotFound, rec.ID)
	}
	if wasScrubbed {
		_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return rec, nil
}

func (s *Store) GetWorkflowRun(ctx context.Context, id string) (WorkflowRunRecord, error) {
	if s == nil {
		return WorkflowRunRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowRunRecord{}, errStoreClosed
	}
	var rec WorkflowRunRecord
	var zt int
	err := s.db.QueryRowContext(ctx, `
SELECT id, workflow_id, workflow_name, trigger_source, mode, fail_policy, status,
       host_ids_json, canary_host_id, pending_hitl_id, pending_node_id,
       definition_snapshot_json, host_states_json, node_states_json, inputs_json,
       pending_approval_json, checkpoint_id, batch_id, batch_index, batch_total,
       summary, zero_tokens, started_at, finished_at, created_at
FROM workflow_runs WHERE id = ?`, strings.TrimSpace(id)).Scan(
		&rec.ID, &rec.WorkflowID, &rec.WorkflowName, &rec.TriggerSource, &rec.Mode, &rec.FailPolicy, &rec.Status,
		&rec.HostIDsJSON, &rec.CanaryHostID, &rec.PendingHITLID, &rec.PendingNodeID,
		&rec.DefinitionSnapshotJSON, &rec.HostStatesJSON, &rec.NodeStatesJSON, &rec.InputsJSON,
		&rec.PendingApprovalJSON, &rec.CheckpointID, &rec.BatchID, &rec.BatchIndex, &rec.BatchTotal,
		&rec.Summary, &zt, &rec.StartedAt, &rec.FinishedAt, &rec.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowRunRecord{}, fmt.Errorf("%w: %s", ErrWorkflowRunNotFound, id)
	}
	if err != nil {
		return WorkflowRunRecord{}, err
	}
	rec.ZeroTokens = zt != 0
	return rec, nil
}

func (s *Store) ListWorkflowRuns(ctx context.Context, workflowID string, limit int) ([]WorkflowRunRecord, error) {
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
	var rows *sql.Rows
	var err error
	if strings.TrimSpace(workflowID) != "" {
		rows, err = s.db.QueryContext(ctx, `
SELECT id, workflow_id, workflow_name, trigger_source, mode, fail_policy, status,
       host_ids_json, canary_host_id, pending_hitl_id, pending_node_id,
       definition_snapshot_json, host_states_json, node_states_json, inputs_json,
       pending_approval_json, checkpoint_id, batch_id, batch_index, batch_total,
       summary, zero_tokens, started_at, finished_at, created_at
FROM workflow_runs
WHERE workflow_id = ?
ORDER BY created_at DESC, id DESC
LIMIT ?`, strings.TrimSpace(workflowID), limit)
	} else {
		rows, err = s.db.QueryContext(ctx, `
SELECT id, workflow_id, workflow_name, trigger_source, mode, fail_policy, status,
       host_ids_json, canary_host_id, pending_hitl_id, pending_node_id,
       definition_snapshot_json, host_states_json, node_states_json, inputs_json,
       pending_approval_json, checkpoint_id, batch_id, batch_index, batch_total,
       summary, zero_tokens, started_at, finished_at, created_at
FROM workflow_runs
ORDER BY created_at DESC, id DESC
LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkflowRunRecord, 0)
	for rows.Next() {
		var rec WorkflowRunRecord
		var zt int
		if err := rows.Scan(
			&rec.ID, &rec.WorkflowID, &rec.WorkflowName, &rec.TriggerSource, &rec.Mode, &rec.FailPolicy, &rec.Status,
			&rec.HostIDsJSON, &rec.CanaryHostID, &rec.PendingHITLID, &rec.PendingNodeID,
			&rec.DefinitionSnapshotJSON, &rec.HostStatesJSON, &rec.NodeStatesJSON, &rec.InputsJSON,
			&rec.PendingApprovalJSON, &rec.CheckpointID, &rec.BatchID, &rec.BatchIndex, &rec.BatchTotal,
			&rec.Summary, &zt, &rec.StartedAt, &rec.FinishedAt, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		rec.ZeroTokens = zt != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ReconcileOrphanedWorkflowRuns marks stale in-flight 'running' runs (and legacy paused runs
// lacking any SQLite checkpoint) as 'interrupted' on startup, while preserving checkpoint-backed
// waiting_hitl / waiting_gate / paused runs so Wave 16 Eino runs stay resumable across restarts!
func (s *Store) ReconcileOrphanedWorkflowRuns(ctx context.Context) (int, error) {
	if s == nil {
		return 0, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
UPDATE workflow_runs
SET status = 'interrupted',
    finished_at = ?,
    summary = COALESCE(NULLIF(summary, ''), 'Interrupted by application restart')
WHERE status = 'running'
   OR (
       status IN ('waiting_hitl', 'waiting_gate', 'paused')
       AND NOT EXISTS (
           SELECT 1 FROM workflow_checkpoints wc
           WHERE wc.run_id = workflow_runs.id AND wc.status = 'active'
       )
   )`, nowStr)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) UpsertWorkflowStepLog(ctx context.Context, v *vault.Vault, rec WorkflowStepLogRecord) (WorkflowStepLogRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "wsl_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.StartedAt) == "" {
		rec.StartedAt = now
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	if strings.TrimSpace(rec.OutPort) == "" {
		rec.OutPort = "pass"
	}
	if strings.TrimSpace(rec.InputJSON) == "" {
		rec.InputJSON = "{}"
	}
	if strings.TrimSpace(rec.OutputJSON) == "" {
		rec.OutputJSON = "{}"
	}
	if rec.Attempt <= 0 {
		rec.Attempt = 1
	}

	rec.InputJSON = scrubJSONStr(v, rec.InputJSON)
	rec.OutputJSON = scrubJSONStr(v, rec.OutputJSON)
	rec.LogsText = scrubStr(v, rec.LogsText)
	rec.ErrorText = scrubStr(v, rec.ErrorText)

	zw := 0
	if rec.ZeroWrite {
		zw = 1
	}

	if s == nil {
		return WorkflowStepLogRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowStepLogRecord{}, errStoreClosed
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflow_step_logs (
	id, run_id, host_id, node_id, block_type, status, out_port,
	input_json, output_json, logs_text, error_text, zero_write,
	duration_ms, attempt, started_at, finished_at, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	status = excluded.status,
	out_port = excluded.out_port,
	input_json = excluded.input_json,
	output_json = excluded.output_json,
	logs_text = excluded.logs_text,
	error_text = excluded.error_text,
	zero_write = excluded.zero_write,
	duration_ms = excluded.duration_ms,
	attempt = excluded.attempt,
	finished_at = excluded.finished_at`,
		rec.ID, rec.RunID, rec.HostID, rec.NodeID, rec.BlockType, rec.Status, rec.OutPort,
		rec.InputJSON, rec.OutputJSON, rec.LogsText, rec.ErrorText, zw,
		rec.DurationMs, rec.Attempt, rec.StartedAt, rec.FinishedAt, rec.CreatedAt)
	if err != nil {
		return WorkflowStepLogRecord{}, err
	}
	return rec, nil
}

func (s *Store) ListWorkflowStepLogs(ctx context.Context, runID, hostID string) ([]WorkflowStepLogRecord, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	var rows *sql.Rows
	var err error
	if strings.TrimSpace(hostID) != "" {
		rows, err = s.db.QueryContext(ctx, `
SELECT id, run_id, host_id, node_id, block_type, status, out_port,
       input_json, output_json, logs_text, error_text, zero_write,
       duration_ms, attempt, started_at, finished_at, created_at
FROM workflow_step_logs
WHERE run_id = ? AND host_id = ?
ORDER BY created_at ASC, id ASC`, strings.TrimSpace(runID), strings.TrimSpace(hostID))
	} else {
		rows, err = s.db.QueryContext(ctx, `
SELECT id, run_id, host_id, node_id, block_type, status, out_port,
       input_json, output_json, logs_text, error_text, zero_write,
       duration_ms, attempt, started_at, finished_at, created_at
FROM workflow_step_logs
WHERE run_id = ?
ORDER BY created_at ASC, id ASC`, strings.TrimSpace(runID))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkflowStepLogRecord, 0)
	for rows.Next() {
		var rec WorkflowStepLogRecord
		var zw int
		if err := rows.Scan(
			&rec.ID, &rec.RunID, &rec.HostID, &rec.NodeID, &rec.BlockType, &rec.Status, &rec.OutPort,
			&rec.InputJSON, &rec.OutputJSON, &rec.LogsText, &rec.ErrorText, &zw,
			&rec.DurationMs, &rec.Attempt, &rec.StartedAt, &rec.FinishedAt, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		rec.ZeroWrite = zw != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// UpsertWorkflowCheckpoint stores an Eino workflow checkpoint (gob data + JSON state) in SQLite.
// Zero-trust guarantee: both StateJSON and raw Data are scanned/scrubbed against Vault secrets
// before writing, and WAL is truncated whenever any secret is redacted.
func (s *Store) UpsertWorkflowCheckpoint(ctx context.Context, v *vault.Vault, rec WorkflowCheckpointRecord) (WorkflowCheckpointRecord, error) {
	if s == nil {
		return WorkflowCheckpointRecord{}, errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rec.CheckpointID = strings.TrimSpace(rec.CheckpointID)
	if rec.CheckpointID == "" {
		rec.CheckpointID = "wfcp_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.StateJSON) == "" {
		rec.StateJSON = "{}"
	}
	if strings.TrimSpace(rec.Status) == "" {
		rec.Status = "active"
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now

	origState := rec.StateJSON
	rec.StateJSON = scrubJSONStr(v, rec.StateJSON)
	wasScrubbed := rec.StateJSON != origState

	if len(rec.Data) == 0 {
		rec.Data = []byte{}
	} else if v != nil {
		scrubbedBytes, didScrub := v.ScrubBytesInPlace(rec.Data)
		if didScrub {
			rec.Data = scrubbedBytes
			wasScrubbed = true
		}
	} else {
		var tmpV vault.Vault
		scrubbedBytes, didScrub := tmpV.ScrubBytesInPlace(rec.Data)
		if didScrub {
			rec.Data = scrubbedBytes
			wasScrubbed = true
		}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowCheckpointRecord{}, errStoreClosed
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflow_checkpoints (
	checkpoint_id, run_id, workflow_id, node_id, state_json, data, status, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(checkpoint_id) DO UPDATE SET
	run_id = CASE WHEN excluded.run_id != '' THEN excluded.run_id ELSE workflow_checkpoints.run_id END,
	workflow_id = CASE WHEN excluded.workflow_id != '' THEN excluded.workflow_id ELSE workflow_checkpoints.workflow_id END,
	node_id = CASE WHEN excluded.node_id != '' THEN excluded.node_id ELSE workflow_checkpoints.node_id END,
	state_json = CASE WHEN excluded.state_json != '{}' THEN excluded.state_json ELSE workflow_checkpoints.state_json END,
	data = CASE WHEN length(excluded.data) > 0 THEN excluded.data ELSE workflow_checkpoints.data END,
	status = excluded.status,
	updated_at = excluded.updated_at`,
		rec.CheckpointID, rec.RunID, rec.WorkflowID, rec.NodeID, rec.StateJSON, rec.Data, rec.Status, rec.CreatedAt, rec.UpdatedAt)
	if err != nil {
		return WorkflowCheckpointRecord{}, err
	}
	if wasScrubbed {
		_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return rec, nil
}

func (s *Store) GetWorkflowCheckpoint(ctx context.Context, checkpointID string) (WorkflowCheckpointRecord, error) {
	if s == nil {
		return WorkflowCheckpointRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowCheckpointRecord{}, errStoreClosed
	}
	var rec WorkflowCheckpointRecord
	err := s.db.QueryRowContext(ctx, `
SELECT checkpoint_id, run_id, workflow_id, node_id, state_json, data, status, created_at, updated_at
FROM workflow_checkpoints
WHERE checkpoint_id = ?`, strings.TrimSpace(checkpointID)).Scan(
		&rec.CheckpointID, &rec.RunID, &rec.WorkflowID, &rec.NodeID, &rec.StateJSON, &rec.Data, &rec.Status, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowCheckpointRecord{}, fmt.Errorf("%w: %s", ErrWorkflowCheckpointNotFound, checkpointID)
	}
	return rec, err
}

func (s *Store) GetLatestWorkflowCheckpointByRun(ctx context.Context, runID string) (WorkflowCheckpointRecord, error) {
	if s == nil {
		return WorkflowCheckpointRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowCheckpointRecord{}, errStoreClosed
	}
	var rec WorkflowCheckpointRecord
	err := s.db.QueryRowContext(ctx, `
SELECT checkpoint_id, run_id, workflow_id, node_id, state_json, data, status, created_at, updated_at
FROM workflow_checkpoints
WHERE run_id = ?
ORDER BY updated_at DESC, checkpoint_id DESC
LIMIT 1`, strings.TrimSpace(runID)).Scan(
		&rec.CheckpointID, &rec.RunID, &rec.WorkflowID, &rec.NodeID, &rec.StateJSON, &rec.Data, &rec.Status, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowCheckpointRecord{}, fmt.Errorf("%w: run %s", ErrWorkflowCheckpointNotFound, runID)
	}
	return rec, err
}

func (s *Store) UpdateWorkflowCheckpointStatus(ctx context.Context, checkpointID, status string) error {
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
UPDATE workflow_checkpoints SET status = ?, updated_at = ? WHERE checkpoint_id = ?`,
		strings.TrimSpace(status), now, strings.TrimSpace(checkpointID))
	return err
}

func (s *Store) DeleteWorkflowCheckpointsByRun(ctx context.Context, runID string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM workflow_checkpoints WHERE run_id = ?`, strings.TrimSpace(runID))
	return err
}

func (s *Store) UpsertWorkflowArtifact(ctx context.Context, v *vault.Vault, rec WorkflowArtifactRecord) (WorkflowArtifactRecord, error) {
	if s == nil {
		return WorkflowArtifactRecord{}, errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "wfa_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.ColumnsJSON) == "" {
		rec.ColumnsJSON = "[]"
	}
	if strings.TrimSpace(rec.RowsJSON) == "" {
		rec.RowsJSON = "[]"
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	origTitle, origSub, origVal, origCols, origRows, origFile := rec.Title, rec.Subtitle, rec.Value, rec.ColumnsJSON, rec.RowsJSON, rec.Filename
	rec.Title = scrubStr(v, rec.Title)
	rec.Subtitle = scrubStr(v, rec.Subtitle)
	rec.Value = scrubStr(v, rec.Value)
	rec.ColumnsJSON = scrubJSONStr(v, rec.ColumnsJSON)
	rec.RowsJSON = scrubJSONStr(v, rec.RowsJSON)
	rec.Filename = scrubStr(v, rec.Filename)
	wasScrubbed := rec.Title != origTitle || rec.Subtitle != origSub || rec.Value != origVal || rec.ColumnsJSON != origCols || rec.RowsJSON != origRows || rec.Filename != origFile

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return WorkflowArtifactRecord{}, errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflow_artifacts (
	id, run_id, workflow_id, node_id, kind, title, subtitle, value, columns_json, rows_json, filename, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	kind = excluded.kind,
	title = excluded.title,
	subtitle = excluded.subtitle,
	value = excluded.value,
	columns_json = excluded.columns_json,
	rows_json = excluded.rows_json,
	filename = excluded.filename`,
		rec.ID, rec.RunID, rec.WorkflowID, rec.NodeID, rec.Kind, rec.Title, rec.Subtitle,
		rec.Value, rec.ColumnsJSON, rec.RowsJSON, rec.Filename, rec.CreatedAt)
	if err != nil {
		return WorkflowArtifactRecord{}, err
	}
	if wasScrubbed {
		_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return rec, nil
}

func (s *Store) ListWorkflowArtifactsByRun(ctx context.Context, runID string) ([]WorkflowArtifactRecord, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, run_id, workflow_id, node_id, kind, title, subtitle, value, columns_json, rows_json, filename, created_at
FROM workflow_artifacts
WHERE run_id = ?
ORDER BY created_at ASC, id ASC`, strings.TrimSpace(runID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WorkflowArtifactRecord, 0)
	for rows.Next() {
		var rec WorkflowArtifactRecord
		if err := rows.Scan(
			&rec.ID, &rec.RunID, &rec.WorkflowID, &rec.NodeID, &rec.Kind, &rec.Title, &rec.Subtitle,
			&rec.Value, &rec.ColumnsJSON, &rec.RowsJSON, &rec.Filename, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) ListWorkflowRunsByBatch(ctx context.Context, batchID string) ([]WorkflowRunRecord, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, workflow_id, workflow_name, trigger_source, mode, fail_policy, status,
       host_ids_json, canary_host_id, pending_hitl_id, pending_node_id,
       definition_snapshot_json, host_states_json, node_states_json, inputs_json,
       pending_approval_json, checkpoint_id, batch_id, batch_index, batch_total,
       summary, zero_tokens, started_at, finished_at, created_at
FROM workflow_runs
WHERE batch_id = ?
ORDER BY batch_index ASC, created_at ASC`, strings.TrimSpace(batchID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WorkflowRunRecord, 0)
	for rows.Next() {
		var rec WorkflowRunRecord
		var zt int
		if err := rows.Scan(
			&rec.ID, &rec.WorkflowID, &rec.WorkflowName, &rec.TriggerSource, &rec.Mode, &rec.FailPolicy, &rec.Status,
			&rec.HostIDsJSON, &rec.CanaryHostID, &rec.PendingHITLID, &rec.PendingNodeID,
			&rec.DefinitionSnapshotJSON, &rec.HostStatesJSON, &rec.NodeStatesJSON, &rec.InputsJSON,
			&rec.PendingApprovalJSON, &rec.CheckpointID, &rec.BatchID, &rec.BatchIndex, &rec.BatchTotal,
			&rec.Summary, &zt, &rec.StartedAt, &rec.FinishedAt, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		rec.ZeroTokens = zt != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}
