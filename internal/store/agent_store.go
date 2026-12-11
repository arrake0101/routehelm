package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/vault"
)

var (
	ErrSessionNotFound            = errors.New("chat session not found")
	ErrMessageNotFound            = errors.New("chat message not found")
	ErrHITLNotFound               = errors.New("agent hitl request not found")
	ErrHITLAlreadyClaimed         = errors.New("agent hitl request already processed or expired")
	ErrSecretPromptNotFound       = errors.New("agent secret prompt not found")
	ErrSecretPromptAlreadyClaimed = errors.New("agent secret prompt already processed or expired")
)

const (
	CategoryManual     = "manual"
	CategoryCronReport = "cron_report"
	CategoryAutoDiag   = "auto_diag"
	CategoryMultihost  = "multihost"
	CategorySetup      = "setup"
)

func NormalizeSessionCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case CategoryCronReport:
		return CategoryCronReport
	case CategoryAutoDiag:
		return CategoryAutoDiag
	case CategoryMultihost, "batch_ops":
		return CategoryMultihost
	case CategorySetup:
		return CategorySetup
	default:
		return CategoryManual
	}
}

type ChatSessionRecord struct {
	ID                 string `json:"id"`
	Title              string `json:"title"`
	Category           string `json:"category"`
	SetupKey           string `json:"setupKey,omitempty"`
	Pinned             bool   `json:"pinned"`
	Archived           bool   `json:"archived"`
	Unread             bool   `json:"unread"`
	ParentSessionID    string `json:"parentSessionId,omitempty"`
	ForkMessageID      string `json:"forkMessageId,omitempty"`
	HostIDsJSON        string `json:"hostIdsJson"`
	WorkflowID         string `json:"workflowId,omitempty"`
	WorkflowRunID      string `json:"workflowRunId,omitempty"`
	WorkflowNodeID     string `json:"workflowNodeId,omitempty"`
	ProviderID         string `json:"providerId,omitempty"`
	ModelID            string `json:"modelId,omitempty"`
	CompactedSummary   string `json:"compactedSummary,omitempty"`
	CompactedBeforeSeq int    `json:"compactedBeforeSeq,omitempty"`
	MessageCount       int    `json:"messageCount"`
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}

type ChatSessionFilter struct {
	Category        string `json:"category"`
	Query           string `json:"query"`
	IncludeArchived bool   `json:"includeArchived"`
	OnlyArchived    bool   `json:"onlyArchived"`
	Limit           int    `json:"limit"`
}

type ChatMessageRecord struct {
	ID              string `json:"id"`
	SessionID       string `json:"sessionId"`
	Seq             int    `json:"seq"`
	Role            string `json:"role"`
	PartsJSON       string `json:"partsJson"`
	PlainText       string `json:"plainText"`
	ContextRefsJSON string `json:"contextRefsJson"`
	ProviderID      string `json:"providerId,omitempty"`
	ModelID         string `json:"modelId,omitempty"`
	LatencyMs       int64  `json:"latencyMs,omitempty"`
	TokenUsageJSON  string `json:"tokenUsageJson,omitempty"`
	Compacted       bool   `json:"compacted"`
	CreatedAt       string `json:"createdAt"`
}

type AgentRunRecord struct {
	ID            string `json:"id"`
	SessionID     string `json:"sessionId"`
	TriggerSource string `json:"triggerSource"`
	Status        string `json:"status"`
	ProviderID    string `json:"providerId"`
	ModelID       string `json:"modelId"`
	HostIDsJSON   string `json:"hostIdsJson"`
	WorkflowRunID string `json:"workflowRunId,omitempty"`
	ErrorText     string `json:"errorText,omitempty"`
	StartedAt     string `json:"startedAt"`
	FinishedAt    string `json:"finishedAt,omitempty"`
	CreatedAt     string `json:"createdAt"`
}

type AgentHITLRecord struct {
	ID          string `json:"id"`
	RunID       string `json:"runId"`
	SessionID   string `json:"sessionId"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	Summary     string `json:"summary"`
	PayloadJSON string `json:"payloadJson"`
	ResultJSON  string `json:"resultJson"`
	ExpiresAt   string `json:"expiresAt,omitempty"`
	CreatedAt   string `json:"createdAt"`
	ResolvedAt  string `json:"resolvedAt,omitempty"`
}

func scrubStr(v *vault.Vault, s string) string {
	if v == nil || s == "" {
		return s
	}
	return v.ScrubText(s)
}

func scrubJSONStr(v *vault.Vault, s string) string {
	if v == nil || s == "" {
		return s
	}
	return v.ScrubJSON(s)
}

func (s *Store) CreateChatSession(ctx context.Context, v *vault.Vault, rec ChatSessionRecord) (ChatSessionRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "sess_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.Title) == "" {
		rec.Title = "New Agent Session"
	}
	rec.Title = scrubStr(v, rec.Title)
	rec.Category = NormalizeSessionCategory(rec.Category)
	if strings.TrimSpace(rec.HostIDsJSON) == "" {
		rec.HostIDsJSON = "[]"
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = now
	}

	if s == nil {
		return ChatSessionRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return ChatSessionRecord{}, errStoreClosed
	}

	pinnedInt, archivedInt, unreadInt := boolToInt(rec.Pinned), boolToInt(rec.Archived), boolToInt(rec.Unread)
	rec.SetupKey = strings.TrimSpace(rec.SetupKey)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO chat_sessions (
	id, title, category, setup_key, pinned, archived, unread,
	parent_session_id, fork_message_id, host_ids_json,
	workflow_id, workflow_run_id, workflow_node_id,
	provider_id, model_id, compacted_summary, compacted_before_seq,
	created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.Title, rec.Category, rec.SetupKey, pinnedInt, archivedInt, unreadInt,
		rec.ParentSessionID, rec.ForkMessageID, scrubJSONStr(v, rec.HostIDsJSON),
		rec.WorkflowID, rec.WorkflowRunID, rec.WorkflowNodeID,
		rec.ProviderID, rec.ModelID, scrubStr(v, rec.CompactedSummary), rec.CompactedBeforeSeq,
		rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		return ChatSessionRecord{}, err
	}
	// Index session title in FTS so title-only sessions are searchable even before messages arrive.
	_, _ = s.db.ExecContext(ctx, `INSERT INTO chat_messages_fts (session_id, message_id, title, plain_text) VALUES (?, '', ?, '')`, rec.ID, rec.Title)
	return rec, nil
}

func (s *Store) GetChatSession(ctx context.Context, id string) (ChatSessionRecord, error) {
	if s == nil {
		return ChatSessionRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return ChatSessionRecord{}, errStoreClosed
	}
	row := s.db.QueryRowContext(ctx, `
SELECT cs.id, cs.title, cs.category, cs.setup_key, cs.pinned, cs.archived, cs.unread,
       cs.parent_session_id, cs.fork_message_id, cs.host_ids_json,
       cs.workflow_id, cs.workflow_run_id, cs.workflow_node_id,
       cs.provider_id, cs.model_id, cs.compacted_summary, cs.compacted_before_seq,
       (SELECT COUNT(*) FROM chat_messages cm WHERE cm.session_id = cs.id) AS msg_count,
       cs.created_at, cs.updated_at
FROM chat_sessions cs
WHERE cs.id = ?`, strings.TrimSpace(id))
	rec, err := scanChatSessionRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatSessionRecord{}, fmt.Errorf("%w: %s", ErrSessionNotFound, id)
	}
	return rec, err
}

// FindActiveSetupSessionByKey locates the newest non-archived setup session matching setupKey.
func (s *Store) FindActiveSetupSessionByKey(ctx context.Context, setupKey string) (ChatSessionRecord, bool, error) {
	cleanKey := strings.TrimSpace(setupKey)
	if cleanKey == "" {
		return ChatSessionRecord{}, false, nil
	}
	if s == nil {
		return ChatSessionRecord{}, false, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return ChatSessionRecord{}, false, errStoreClosed
	}
	row := s.db.QueryRowContext(ctx, `
SELECT cs.id, cs.title, cs.category, cs.setup_key, cs.pinned, cs.archived, cs.unread,
       cs.parent_session_id, cs.fork_message_id, cs.host_ids_json,
       cs.workflow_id, cs.workflow_run_id, cs.workflow_node_id,
       cs.provider_id, cs.model_id, cs.compacted_summary, cs.compacted_before_seq,
       (SELECT COUNT(*) FROM chat_messages cm WHERE cm.session_id = cs.id) AS msg_count,
       cs.created_at, cs.updated_at
FROM chat_sessions cs
WHERE cs.setup_key = ? AND cs.archived = 0
ORDER BY cs.updated_at DESC, cs.id DESC
LIMIT 1`, cleanKey)
	rec, err := scanChatSessionRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatSessionRecord{}, false, nil
	}
	if err != nil {
		return ChatSessionRecord{}, false, err
	}
	return rec, true, nil
}

func scanChatSessionRow(scanner interface{ Scan(dest ...any) error }) (ChatSessionRecord, error) {
	var r ChatSessionRecord
	var pinned, archived, unread int
	if err := scanner.Scan(
		&r.ID, &r.Title, &r.Category, &r.SetupKey, &pinned, &archived, &unread,
		&r.ParentSessionID, &r.ForkMessageID, &r.HostIDsJSON,
		&r.WorkflowID, &r.WorkflowRunID, &r.WorkflowNodeID,
		&r.ProviderID, &r.ModelID, &r.CompactedSummary, &r.CompactedBeforeSeq,
		&r.MessageCount,
		&r.CreatedAt, &r.UpdatedAt,
	); err != nil {
		return ChatSessionRecord{}, err
	}
	r.Pinned = pinned != 0
	r.Archived = archived != 0
	r.Unread = unread != 0
	return r, nil
}

func (s *Store) ListChatSessions(ctx context.Context, filter ChatSessionFilter) ([]ChatSessionRecord, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 200
	}

	var args []any
	var where []string

	if filter.OnlyArchived {
		where = append(where, "cs.archived = 1")
	} else if !filter.IncludeArchived {
		where = append(where, "cs.archived = 0")
	}
	if cat := strings.TrimSpace(filter.Category); cat != "" && cat != "all" {
		where = append(where, "cs.category = ?")
		args = append(args, NormalizeSessionCategory(cat))
	}

	query := strings.TrimSpace(filter.Query)
	if query != "" {
		likePattern := "%" + escapeLike(query) + "%"
		if ftsPrefix := buildASCIIFTSPrefixQuery(query); ftsPrefix != "" {
			// Pure ASCII token/prefix search is served directly by chat_messages_fts without
			// scanning every chat_messages row via LIKE, while still checking session metadata.
			where = append(where, `(
				cs.title LIKE ? ESCAPE '\'
				OR cs.compacted_summary LIKE ? ESCAPE '\'
				OR cs.id IN (SELECT session_id FROM chat_messages_fts WHERE chat_messages_fts MATCH ?)
			)`)
			args = append(args, likePattern, likePattern, ftsPrefix)
		} else if ftsToken := buildFTSQuery(query); ftsToken != "" {
			where = append(where, `(
				cs.title LIKE ? ESCAPE '\'
				OR cs.compacted_summary LIKE ? ESCAPE '\'
				OR EXISTS (SELECT 1 FROM chat_messages cm WHERE cm.session_id = cs.id AND cm.plain_text LIKE ? ESCAPE '\')
				OR cs.id IN (SELECT session_id FROM chat_messages_fts WHERE chat_messages_fts MATCH ?)
			)`)
			args = append(args, likePattern, likePattern, likePattern, ftsToken)
		} else {
			where = append(where, `(
				cs.title LIKE ? ESCAPE '\'
				OR cs.compacted_summary LIKE ? ESCAPE '\'
				OR EXISTS (SELECT 1 FROM chat_messages cm WHERE cm.session_id = cs.id AND cm.plain_text LIKE ? ESCAPE '\')
			)`)
			args = append(args, likePattern, likePattern, likePattern)
		}
	}

	sqlStr := `
SELECT cs.id, cs.title, cs.category, cs.setup_key, cs.pinned, cs.archived, cs.unread,
       cs.parent_session_id, cs.fork_message_id, cs.host_ids_json,
       cs.workflow_id, cs.workflow_run_id, cs.workflow_node_id,
       cs.provider_id, cs.model_id, cs.compacted_summary, cs.compacted_before_seq,
       COALESCE(cmc.cnt, 0) AS msg_count,
       cs.created_at, cs.updated_at
FROM chat_sessions cs
LEFT JOIN (
       SELECT session_id, COUNT(*) AS cnt
       FROM chat_messages
       GROUP BY session_id
) cmc ON cmc.session_id = cs.id`
	if len(where) > 0 {
		sqlStr += " WHERE " + strings.Join(where, " AND ")
	}
	sqlStr += " ORDER BY cs.pinned DESC, cs.updated_at DESC, cs.id DESC LIMIT ?"
	args = append(args, limit)

	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}

	rows, err := s.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		// If FTS MATCH fails on an unusual punctuation query, fall back strictly to LIKE.
		if query != "" {
			return s.listChatSessionsLikeOnly(ctx, filter, limit)
		}
		return nil, err
	}
	defer rows.Close()

	out := make([]ChatSessionRecord, 0)
	for rows.Next() {
		rec, err := scanChatSessionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) listChatSessionsLikeOnly(ctx context.Context, filter ChatSessionFilter, limit int) ([]ChatSessionRecord, error) {
	var args []any
	var where []string
	if filter.OnlyArchived {
		where = append(where, "cs.archived = 1")
	} else if !filter.IncludeArchived {
		where = append(where, "cs.archived = 0")
	}
	if cat := strings.TrimSpace(filter.Category); cat != "" && cat != "all" {
		where = append(where, "cs.category = ?")
		args = append(args, NormalizeSessionCategory(cat))
	}
	likePattern := "%" + escapeLike(strings.TrimSpace(filter.Query)) + "%"
	where = append(where, `(
		cs.title LIKE ? ESCAPE '\'
		OR cs.compacted_summary LIKE ? ESCAPE '\'
		OR EXISTS (SELECT 1 FROM chat_messages cm WHERE cm.session_id = cs.id AND cm.plain_text LIKE ? ESCAPE '\')
	)`)
	args = append(args, likePattern, likePattern, likePattern, limit)

	sqlStr := `
SELECT cs.id, cs.title, cs.category, cs.setup_key, cs.pinned, cs.archived, cs.unread,
       cs.parent_session_id, cs.fork_message_id, cs.host_ids_json,
       cs.workflow_id, cs.workflow_run_id, cs.workflow_node_id,
       cs.provider_id, cs.model_id, cs.compacted_summary, cs.compacted_before_seq,
       COALESCE(cmc.cnt, 0) AS msg_count,
       cs.created_at, cs.updated_at
FROM chat_sessions cs
LEFT JOIN (
       SELECT session_id, COUNT(*) AS cnt
       FROM chat_messages
       GROUP BY session_id
) cmc ON cmc.session_id = cs.id
WHERE ` + strings.Join(where, " AND ") + `
ORDER BY cs.pinned DESC, cs.updated_at DESC, cs.id DESC LIMIT ?`

	rows, err := s.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChatSessionRecord, 0)
	for rows.Next() {
		rec, err := scanChatSessionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

type UpdateChatSessionMetaInput struct {
	Title      *string `json:"title,omitempty"`
	Pinned     *bool   `json:"pinned,omitempty"`
	Archived   *bool   `json:"archived,omitempty"`
	Unread     *bool   `json:"unread,omitempty"`
	ProviderID *string `json:"providerId,omitempty"`
	ModelID    *string `json:"modelId,omitempty"`
}

func (s *Store) UpdateChatSessionMeta(ctx context.Context, v *vault.Vault, id string, in UpdateChatSessionMetaInput) (ChatSessionRecord, error) {
	cur, err := s.GetChatSession(ctx, id)
	if err != nil {
		return ChatSessionRecord{}, err
	}
	titleChanged := false
	if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
		cur.Title = scrubStr(v, strings.TrimSpace(*in.Title))
		titleChanged = true
	}
	if in.Pinned != nil {
		cur.Pinned = *in.Pinned
	}
	if in.Archived != nil {
		cur.Archived = *in.Archived
	}
	if in.Unread != nil {
		cur.Unread = *in.Unread
	}
	if in.ProviderID != nil {
		cur.ProviderID = strings.TrimSpace(*in.ProviderID)
	}
	if in.ModelID != nil {
		cur.ModelID = strings.TrimSpace(*in.ModelID)
	}
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)

	if s == nil {
		return ChatSessionRecord{}, errStoreClosed
	}
	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return ChatSessionRecord{}, errStoreClosed
	}
	_, err = s.db.ExecContext(ctx, `
UPDATE chat_sessions
SET title = ?, pinned = ?, archived = ?, unread = ?, provider_id = ?, model_id = ?, updated_at = ?
WHERE id = ?`,
		cur.Title, boolToInt(cur.Pinned), boolToInt(cur.Archived), boolToInt(cur.Unread),
		cur.ProviderID, cur.ModelID, cur.UpdatedAt, cur.ID,
	)
	if err != nil {
		s.mu.RUnlock()
		return ChatSessionRecord{}, err
	}
	if titleChanged {
		_, _ = s.db.ExecContext(ctx, `UPDATE chat_messages_fts SET title = ? WHERE session_id = ?`, cur.Title, cur.ID)
	}
	s.mu.RUnlock()
	return s.GetChatSession(ctx, cur.ID)
}

func (s *Store) DeleteChatSession(ctx context.Context, id string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	sid := strings.TrimSpace(id)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, _ = tx.ExecContext(ctx, `DELETE FROM chat_messages_fts WHERE session_id = ?`, sid)
	_, _ = tx.ExecContext(ctx, `DELETE FROM agent_secret_prompts WHERE session_id = ?`, sid)
	res, err := tx.ExecContext(ctx, `DELETE FROM chat_sessions WHERE id = ?`, sid)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		_ = tx.Rollback()
		return fmt.Errorf("%w: %s", ErrSessionNotFound, id)
	}
	return tx.Commit()
}

func (s *Store) CountUnreadCronReports(ctx context.Context) (int, error) {
	if s == nil {
		return 0, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_sessions WHERE category = ? AND unread = 1 AND archived = 0`, CategoryCronReport).Scan(&count)
	return count, err
}

func (s *Store) MarkSessionRead(ctx context.Context, id string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `UPDATE chat_sessions SET unread = 0 WHERE id = ?`, strings.TrimSpace(id))
	return err
}

func (s *Store) MarkCategoryRead(ctx context.Context, category string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `UPDATE chat_sessions SET unread = 0 WHERE category = ?`, NormalizeSessionCategory(category))
	return err
}

func (s *Store) AppendChatMessage(ctx context.Context, v *vault.Vault, msg ChatMessageRecord) (ChatMessageRecord, error) {
	if strings.TrimSpace(msg.ID) == "" {
		msg.ID = "msg_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(msg.PartsJSON) == "" {
		msg.PartsJSON = "[]"
	}
	if strings.TrimSpace(msg.ContextRefsJSON) == "" {
		msg.ContextRefsJSON = "[]"
	}
	if strings.TrimSpace(msg.TokenUsageJSON) == "" {
		msg.TokenUsageJSON = "{}"
	}
	if strings.TrimSpace(msg.CreatedAt) == "" {
		msg.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}

	msg.PartsJSON = scrubJSONStr(v, msg.PartsJSON)
	msg.PlainText = scrubStr(v, msg.PlainText)
	msg.ContextRefsJSON = scrubJSONStr(v, msg.ContextRefsJSON)

	if s == nil {
		return ChatMessageRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return ChatMessageRecord{}, errStoreClosed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ChatMessageRecord{}, err
	}

	var sessionTitle string
	err = tx.QueryRowContext(ctx, `SELECT title FROM chat_sessions WHERE id = ?`, msg.SessionID).Scan(&sessionTitle)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return ChatMessageRecord{}, fmt.Errorf("%w: %s", ErrSessionNotFound, msg.SessionID)
	}
	if err != nil {
		_ = tx.Rollback()
		return ChatMessageRecord{}, err
	}

	if msg.Seq <= 0 {
		var maxSeq int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM chat_messages WHERE session_id = ?`, msg.SessionID).Scan(&maxSeq); err != nil {
			_ = tx.Rollback()
			return ChatMessageRecord{}, err
		}
		msg.Seq = maxSeq + 1
	}

	_, err = tx.ExecContext(ctx, `
INSERT INTO chat_messages (
	id, session_id, seq, role, parts_json, plain_text, context_refs_json,
	provider_id, model_id, latency_ms, token_usage_json, compacted, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		msg.ID, msg.SessionID, msg.Seq, msg.Role, msg.PartsJSON, msg.PlainText, msg.ContextRefsJSON,
		msg.ProviderID, msg.ModelID, msg.LatencyMs, msg.TokenUsageJSON, boolToInt(msg.Compacted), msg.CreatedAt,
	)
	if err != nil {
		_ = tx.Rollback()
		return ChatMessageRecord{}, err
	}

	_, err = tx.ExecContext(ctx, `UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, msg.CreatedAt, msg.SessionID)
	if err != nil {
		_ = tx.Rollback()
		return ChatMessageRecord{}, err
	}

	_, _ = tx.ExecContext(ctx, `INSERT INTO chat_messages_fts (session_id, message_id, title, plain_text) VALUES (?, ?, ?, ?)`,
		msg.SessionID, msg.ID, sessionTitle, msg.PlainText)

	if err := tx.Commit(); err != nil {
		return ChatMessageRecord{}, err
	}
	// Pure INSERT of already-scrubbed data: plaintext never touched SQLite/WAL.
	return msg, nil
}

func (s *Store) UpdateChatMessage(ctx context.Context, v *vault.Vault, msg ChatMessageRecord) error {
	origParts, origPlain := msg.PartsJSON, msg.PlainText
	msg.PartsJSON = scrubJSONStr(v, msg.PartsJSON)
	msg.PlainText = scrubStr(v, msg.PlainText)
	wasScrubbed := msg.PartsJSON != origParts || msg.PlainText != origPlain
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
UPDATE chat_messages
SET parts_json = ?, plain_text = ?, provider_id = ?, model_id = ?, latency_ms = ?, token_usage_json = ?
WHERE id = ?`,
		msg.PartsJSON, msg.PlainText, msg.ProviderID, msg.ModelID, msg.LatencyMs, msg.TokenUsageJSON, msg.ID,
	)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		_ = tx.Rollback()
		return fmt.Errorf("%w: %s", ErrMessageNotFound, msg.ID)
	}
	_, _ = tx.ExecContext(ctx, `UPDATE chat_messages_fts SET plain_text = ? WHERE message_id = ?`, msg.PlainText, msg.ID)
	_, _ = tx.ExecContext(ctx, `UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339Nano), msg.SessionID)
	if err := tx.Commit(); err != nil {
		return err
	}
	if wasScrubbed {
		_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return nil
}

func (s *Store) DeleteChatMessage(ctx context.Context, messageID string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_messages WHERE id = ?`, messageID); err != nil {
		_ = tx.Rollback()
		return err
	}
	_, _ = tx.ExecContext(ctx, `DELETE FROM chat_messages_fts WHERE message_id = ?`, messageID)
	return tx.Commit()
}

func extractPartApprovalAndPromptIDs(partsJSON string, approvalIDs, promptIDs map[string]bool) {
	trimmed := strings.TrimSpace(partsJSON)
	if trimmed == "" || trimmed == "[]" {
		return
	}
	var parts []struct {
		Type         string `json:"type"`
		ApprovalID   string `json:"approvalId"`
		SecretPrompt *struct {
			RequestID string `json:"requestId"`
		} `json:"secretPrompt"`
	}
	if err := json.Unmarshal([]byte(trimmed), &parts); err != nil {
		return
	}
	for _, p := range parts {
		switch p.Type {
		case "approval-request":
			if id := strings.TrimSpace(p.ApprovalID); id != "" {
				approvalIDs[id] = true
			}
		case "secret-input-request":
			if p.SecretPrompt != nil {
				if id := strings.TrimSpace(p.SecretPrompt.RequestID); id != "" {
					promptIDs[id] = true
				}
			}
		}
	}
}

// TruncateChatMessagesFromSeq atomically deletes chat messages in sessionID from fromSeq
// (inclusive: seq >= fromSeq; exclusive: seq > fromSeq), removes their FTS entries, cancels any
// pending HITL approvals / secret prompts / paused runs orphaned by the truncation, resets stale
// compaction metadata when deleted turns overlap compacted history, updates session updated_at,
// and returns the remaining ordered chat messages.
func (s *Store) TruncateChatMessagesFromSeq(ctx context.Context, sessionID string, fromSeq int, inclusive bool) ([]ChatMessageRecord, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}

	var compactedSummary string
	var compactedBeforeSeq int
	err = tx.QueryRowContext(ctx, `
SELECT compacted_summary, compacted_before_seq
FROM chat_sessions
WHERE id = ?`, sid).Scan(&compactedSummary, &compactedBeforeSeq)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
	}
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// Read all messages in session inside the transaction before deleting so we know exact kept vs deleted sets.
	rows, err := tx.QueryContext(ctx, `
SELECT id, session_id, seq, role, parts_json, plain_text, context_refs_json,
       provider_id, model_id, latency_ms, token_usage_json, compacted, created_at
FROM chat_messages
WHERE session_id = ?
ORDER BY seq ASC`, sid)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	kept := make([]ChatMessageRecord, 0)
	deletedIDs := make([]string, 0)
	keptApprovalIDs := make(map[string]bool)
	keptPromptIDs := make(map[string]bool)
	for rows.Next() {
		var m ChatMessageRecord
		var comp int
		if err := rows.Scan(
			&m.ID, &m.SessionID, &m.Seq, &m.Role, &m.PartsJSON, &m.PlainText, &m.ContextRefsJSON,
			&m.ProviderID, &m.ModelID, &m.LatencyMs, &m.TokenUsageJSON, &comp, &m.CreatedAt,
		); err != nil {
			_ = rows.Close()
			_ = tx.Rollback()
			return nil, err
		}
		m.Compacted = comp != 0
		shouldDelete := m.Seq > fromSeq
		if inclusive {
			shouldDelete = m.Seq >= fromSeq
		}
		if shouldDelete {
			deletedIDs = append(deletedIDs, m.ID)
		} else {
			kept = append(kept, m)
			extractPartApprovalAndPromptIDs(m.PartsJSON, keptApprovalIDs, keptPromptIDs)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		_ = tx.Rollback()
		return nil, err
	}
	_ = rows.Close()

	deleteQuery := `DELETE FROM chat_messages WHERE session_id = ? AND seq > ?`
	if inclusive {
		deleteQuery = `DELETE FROM chat_messages WHERE session_id = ? AND seq >= ?`
	}
	if _, err := tx.ExecContext(ctx, deleteQuery, sid, fromSeq); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// Keep FTS index strictly in sync (preserve the session-title row where message_id = '').
	for _, mid := range deletedIDs {
		_, _ = tx.ExecContext(ctx, `DELETE FROM chat_messages_fts WHERE session_id = ? AND message_id = ?`, sid, mid)
	}
	_, _ = tx.ExecContext(ctx, `
DELETE FROM chat_messages_fts
WHERE session_id = ?
  AND message_id != ''
  AND message_id NOT IN (SELECT id FROM chat_messages WHERE session_id = ?)`, sid, sid)

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	// Cancel any pending HITL requests in this session no longer referenced by a surviving message.
	hitlRows, err := tx.QueryContext(ctx, `
SELECT id FROM agent_hitl_requests
WHERE session_id = ? AND status = 'pending'`, sid)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	var orphanHITLIDs []string
	for hitlRows.Next() {
		var hid string
		if err := hitlRows.Scan(&hid); err != nil {
			_ = hitlRows.Close()
			_ = tx.Rollback()
			return nil, err
		}
		if !keptApprovalIDs[hid] {
			orphanHITLIDs = append(orphanHITLIDs, hid)
		}
	}
	if err := hitlRows.Err(); err != nil {
		_ = hitlRows.Close()
		_ = tx.Rollback()
		return nil, err
	}
	_ = hitlRows.Close()
	for _, hid := range orphanHITLIDs {
		if _, err := tx.ExecContext(ctx, `
UPDATE agent_hitl_requests
SET status = 'cancelled', result_json = '{"cancelled":"session rewound"}', resolved_at = ?
WHERE id = ? AND status = 'pending'`, nowStr, hid); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	// Cancel any awaiting secret prompts in this session no longer referenced by a surviving message.
	spRows, err := tx.QueryContext(ctx, `
SELECT id FROM agent_secret_prompts
WHERE session_id = ? AND status = 'awaiting_secret_input'`, sid)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	var orphanPromptIDs []string
	for spRows.Next() {
		var spid string
		if err := spRows.Scan(&spid); err != nil {
			_ = spRows.Close()
			_ = tx.Rollback()
			return nil, err
		}
		if !keptPromptIDs[spid] {
			orphanPromptIDs = append(orphanPromptIDs, spid)
		}
	}
	if err := spRows.Err(); err != nil {
		_ = spRows.Close()
		_ = tx.Rollback()
		return nil, err
	}
	_ = spRows.Close()
	for _, spid := range orphanPromptIDs {
		if _, err := tx.ExecContext(ctx, `
UPDATE agent_secret_prompts
SET status = 'cancelled', result_json = '{"cancelled":"session rewound"}', resolved_at = ?
WHERE id = ? AND status = 'awaiting_secret_input'`, nowStr, spid); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	// Cancel any paused runs in this session whose HITL/secret prompts were just cancelled.
	if _, err := tx.ExecContext(ctx, `
UPDATE agent_runs
SET status = 'cancelled',
    error_text = COALESCE(NULLIF(error_text, ''), 'Cancelled by session rewind'),
    finished_at = ?
WHERE session_id = ?
  AND status IN ('waiting_hitl', 'awaiting_secret_input')
  AND NOT EXISTS (SELECT 1 FROM agent_hitl_requests h WHERE h.run_id = agent_runs.id AND h.status = 'pending')
  AND NOT EXISTS (SELECT 1 FROM agent_secret_prompts sp WHERE sp.run_id = agent_runs.id AND sp.status = 'awaiting_secret_input')`,
		nowStr, sid); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	// Reset compaction state if deleted turns overlapped compacted history (or session has no remaining messages).
	resetCompaction := false
	if compactedBeforeSeq > 0 {
		if inclusive && compactedBeforeSeq >= fromSeq {
			resetCompaction = true
		} else if !inclusive && compactedBeforeSeq > fromSeq {
			resetCompaction = true
		}
	} else if strings.TrimSpace(compactedSummary) != "" && (len(kept) == 0 || len(deletedIDs) > 0) {
		resetCompaction = true
	}
	if len(kept) == 0 && (compactedBeforeSeq > 0 || strings.TrimSpace(compactedSummary) != "") {
		resetCompaction = true
	}

	if resetCompaction {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_messages SET compacted = 0 WHERE session_id = ?`, sid); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		for i := range kept {
			kept[i].Compacted = false
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE chat_sessions
SET compacted_summary = '', compacted_before_seq = 0, updated_at = ?
WHERE id = ?`, nowStr, sid); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, nowStr, sid); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return kept, nil
}

func (s *Store) ListChatMessages(ctx context.Context, sessionID string, includeCompacted bool) ([]ChatMessageRecord, error) {
	query := `
SELECT id, session_id, seq, role, parts_json, plain_text, context_refs_json,
       provider_id, model_id, latency_ms, token_usage_json, compacted, created_at
FROM chat_messages
WHERE session_id = ?`
	if !includeCompacted {
		query += ` AND compacted = 0`
	}
	query += ` ORDER BY seq ASC`

	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}

	rows, err := s.db.QueryContext(ctx, query, strings.TrimSpace(sessionID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ChatMessageRecord, 0)
	for rows.Next() {
		var m ChatMessageRecord
		var comp int
		if err := rows.Scan(
			&m.ID, &m.SessionID, &m.Seq, &m.Role, &m.PartsJSON, &m.PlainText, &m.ContextRefsJSON,
			&m.ProviderID, &m.ModelID, &m.LatencyMs, &m.TokenUsageJSON, &comp, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		m.Compacted = comp != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) UpdateChatSessionRuntimeMeta(ctx context.Context, sessionID, providerID, modelID string, hostIDs []string) error {
	if s == nil {
		return errStoreClosed
	}
	cur, err := s.GetChatSession(ctx, sessionID)
	if err != nil {
		return err
	}
	nextProvider := cur.ProviderID
	if p := strings.TrimSpace(providerID); p != "" {
		nextProvider = p
	}
	nextModel := cur.ModelID
	if m := strings.TrimSpace(modelID); m != "" {
		nextModel = m
	}
	nextHostIDsJSON := cur.HostIDsJSON
	if len(hostIDs) > 0 {
		var existing []string
		_ = json.Unmarshal([]byte(cur.HostIDsJSON), &existing)
		seen := make(map[string]bool, len(existing)+len(hostIDs))
		merged := make([]string, 0, len(existing)+len(hostIDs))
		for _, id := range existing {
			if id != "" && !seen[id] {
				seen[id] = true
				merged = append(merged, id)
			}
		}
		for _, id := range hostIDs {
			if id != "" && !seen[id] {
				seen[id] = true
				merged = append(merged, id)
			}
		}
		nextHostIDsJSON = MarshalStringListJSON(merged)
	}
	if nextProvider == cur.ProviderID && nextModel == cur.ModelID && nextHostIDsJSON == cur.HostIDsJSON {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `
UPDATE chat_sessions
SET provider_id = ?, model_id = ?, host_ids_json = ?, updated_at = ?
WHERE id = ?`, nextProvider, nextModel, nextHostIDsJSON, now, strings.TrimSpace(sessionID))
	return err
}

func freezePendingForkParts(partsJSON string) string {
	trimmed := strings.TrimSpace(partsJSON)
	if trimmed == "" || trimmed == "[]" {
		return partsJSON
	}
	var parts []map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parts); err != nil {
		return partsJSON
	}
	changed := false
	for i := range parts {
		tp, _ := parts[i]["type"].(string)
		switch tp {
		case "approval-request":
			st, _ := parts[i]["approvalStatus"].(string)
			if st == "" || st == "pending" || st == "executing" {
				parts[i]["approvalStatus"] = "forked_inactive"
				delete(parts[i], "approvalId")
				changed = true
			}
		case "secret-input-request":
			if sp, ok := parts[i]["secretPrompt"].(map[string]any); ok {
				st, _ := sp["status"].(string)
				if st == "" || st == "awaiting_secret_input" || st == "pending" || st == "executing" {
					sp["status"] = "forked_inactive"
					delete(sp, "requestId")
					changed = true
				}
			}
		}
	}
	if !changed {
		return partsJSON
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return partsJSON
	}
	return string(b)
}

func (s *Store) ForkChatSession(ctx context.Context, v *vault.Vault, sourceSessionID, upToMessageID, newTitle string) (ChatSessionRecord, error) {
	src, err := s.GetChatSession(ctx, sourceSessionID)
	if err != nil {
		return ChatSessionRecord{}, err
	}
	msgs, err := s.ListChatMessages(ctx, sourceSessionID, true)
	if err != nil {
		return ChatSessionRecord{}, err
	}
	cutoffSeq := 0
	if len(msgs) > 0 {
		cutoffSeq = msgs[len(msgs)-1].Seq
	}
	if strings.TrimSpace(upToMessageID) != "" {
		found := false
		for _, m := range msgs {
			if m.ID == upToMessageID {
				cutoffSeq = m.Seq
				found = true
				break
			}
		}
		if !found {
			return ChatSessionRecord{}, fmt.Errorf("%w: %s", ErrMessageNotFound, upToMessageID)
		}
	}

	title := strings.TrimSpace(newTitle)
	if title == "" {
		title = src.Title + " (Fork)"
	}

	forked, err := s.CreateChatSession(ctx, v, ChatSessionRecord{
		Title:           title,
		Category:        src.Category,
		ParentSessionID: src.ID,
		ForkMessageID:   upToMessageID,
		HostIDsJSON:     src.HostIDsJSON,
		WorkflowID:      src.WorkflowID,
		WorkflowRunID:   src.WorkflowRunID,
		WorkflowNodeID:  src.WorkflowNodeID,
		ProviderID:      src.ProviderID,
		ModelID:         src.ModelID,
	})
	if err != nil {
		return ChatSessionRecord{}, err
	}

	// Preserve compacted summary & cutoff watermark on forked session so compacted history is not erased.
	if src.CompactedSummary != "" || src.CompactedBeforeSeq > 0 {
		compactedBefore := src.CompactedBeforeSeq
		if cutoffSeq > 0 && compactedBefore > cutoffSeq {
			compactedBefore = cutoffSeq
		}
		s.mu.RLock()
		if s.db != nil {
			_, _ = s.db.ExecContext(ctx, `
UPDATE chat_sessions SET compacted_summary = ?, compacted_before_seq = ? WHERE id = ?`,
				scrubStr(v, src.CompactedSummary), compactedBefore, forked.ID)
		}
		s.mu.RUnlock()
	}

	for _, m := range msgs {
		if m.Seq > cutoffSeq {
			continue
		}
		cp := m
		cp.ID = "msg_" + uuid.NewString()[:12]
		cp.SessionID = forked.ID
		cp.PartsJSON = freezePendingForkParts(cp.PartsJSON)
		if _, err := s.AppendChatMessage(ctx, v, cp); err != nil {
			return ChatSessionRecord{}, err
		}
	}
	return s.GetChatSession(ctx, forked.ID)
}

func (s *Store) CompactChatSession(ctx context.Context, v *vault.Vault, sessionID, summary string, keepRecent int) (ChatSessionRecord, error) {
	if keepRecent <= 0 {
		keepRecent = 4
	}
	msgs, err := s.ListChatMessages(ctx, sessionID, false)
	if err != nil {
		return ChatSessionRecord{}, err
	}
	cur, err := s.GetChatSession(ctx, sessionID)
	if err != nil {
		return ChatSessionRecord{}, err
	}
	cleanSummary := scrubStr(v, summary)
	cutoffSeq := cur.CompactedBeforeSeq
	if len(msgs) > keepRecent {
		cutoffSeq = msgs[len(msgs)-keepRecent-1].Seq
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if s == nil {
		return ChatSessionRecord{}, errStoreClosed
	}
	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return ChatSessionRecord{}, errStoreClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.RUnlock()
		return ChatSessionRecord{}, err
	}
	if cutoffSeq > 0 && len(msgs) > keepRecent {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_messages SET compacted = 1 WHERE session_id = ? AND seq <= ?`, sessionID, cutoffSeq); err != nil {
			_ = tx.Rollback()
			s.mu.RUnlock()
			return ChatSessionRecord{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE chat_sessions
SET compacted_summary = ?, compacted_before_seq = ?, updated_at = ?
WHERE id = ?`, cleanSummary, cutoffSeq, now, sessionID); err != nil {
		_ = tx.Rollback()
		s.mu.RUnlock()
		return ChatSessionRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		s.mu.RUnlock()
		return ChatSessionRecord{}, err
	}
	s.mu.RUnlock()
	_ = cur
	return s.GetChatSession(ctx, sessionID)
}

func (s *Store) CreateAgentRun(ctx context.Context, v *vault.Vault, run AgentRunRecord) (AgentRunRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(run.ID) == "" {
		run.ID = "run_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(run.TriggerSource) == "" {
		run.TriggerSource = "manual"
	}
	if strings.TrimSpace(run.Status) == "" {
		run.Status = "running"
	}
	if strings.TrimSpace(run.HostIDsJSON) == "" {
		run.HostIDsJSON = "[]"
	}
	if strings.TrimSpace(run.StartedAt) == "" {
		run.StartedAt = now
	}
	if strings.TrimSpace(run.CreatedAt) == "" {
		run.CreatedAt = now
	}
	run.ErrorText = scrubStr(v, run.ErrorText)

	if s == nil {
		return AgentRunRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return AgentRunRecord{}, errStoreClosed
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO agent_runs (
	id, session_id, trigger_source, status, provider_id, model_id,
	host_ids_json, workflow_run_id, error_text, started_at, finished_at, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.SessionID, run.TriggerSource, run.Status, run.ProviderID, run.ModelID,
		run.HostIDsJSON, run.WorkflowRunID, run.ErrorText, run.StartedAt, run.FinishedAt, run.CreatedAt,
	)
	if err != nil {
		return AgentRunRecord{}, err
	}
	return run, nil
}

func (s *Store) UpdateAgentRunStatus(ctx context.Context, v *vault.Vault, runID, status, errorText string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	finishedAt := ""
	if status != "running" && status != "waiting_hitl" {
		finishedAt = now
	}
	scrubbedErr := scrubStr(v, errorText)
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE agent_runs SET status = ?, error_text = ?, finished_at = ? WHERE id = ?`,
		status, scrubbedErr, finishedAt, strings.TrimSpace(runID))
	return err
}

func (s *Store) GetAgentRun(ctx context.Context, runID string) (AgentRunRecord, error) {
	if s == nil {
		return AgentRunRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return AgentRunRecord{}, errStoreClosed
	}
	var r AgentRunRecord
	err := s.db.QueryRowContext(ctx, `
SELECT id, session_id, trigger_source, status, provider_id, model_id,
       host_ids_json, workflow_run_id, error_text, started_at, finished_at, created_at
FROM agent_runs WHERE id = ?`, strings.TrimSpace(runID)).Scan(
		&r.ID, &r.SessionID, &r.TriggerSource, &r.Status, &r.ProviderID, &r.ModelID,
		&r.HostIDsJSON, &r.WorkflowRunID, &r.ErrorText, &r.StartedAt, &r.FinishedAt, &r.CreatedAt,
	)
	return r, err
}

func (s *Store) UpsertHITLRequest(ctx context.Context, v *vault.Vault, req AgentHITLRecord) (AgentHITLRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(req.ID) == "" {
		req.ID = "hitl_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(req.Status) == "" {
		req.Status = "pending"
	}
	if strings.TrimSpace(req.PayloadJSON) == "" {
		req.PayloadJSON = "{}"
	}
	if strings.TrimSpace(req.ResultJSON) == "" {
		req.ResultJSON = "{}"
	}
	if strings.TrimSpace(req.CreatedAt) == "" {
		req.CreatedAt = now
	}
	req.Summary = scrubStr(v, req.Summary)
	if req.Kind == "settings_patch" {
		var tmp map[string]any
		if json.Unmarshal([]byte(req.PayloadJSON), &tmp) == nil {
			pt, _ := tmp["patchToken"].(string)
			delete(tmp, "patchToken")
			if b, err := json.Marshal(tmp); err == nil {
				scrubbed := scrubJSONStr(v, string(b))
				var tmp2 map[string]any
				if json.Unmarshal([]byte(scrubbed), &tmp2) == nil {
					if pt != "" {
						tmp2["patchToken"] = pt
					}
					if b2, err2 := json.Marshal(tmp2); err2 == nil {
						req.PayloadJSON = string(b2)
					}
				}
			}
		} else {
			req.PayloadJSON = scrubJSONStr(v, req.PayloadJSON)
		}
	} else {
		req.PayloadJSON = scrubJSONStr(v, req.PayloadJSON)
	}
	req.ResultJSON = scrubJSONStr(v, req.ResultJSON)

	if s == nil {
		return AgentHITLRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return AgentHITLRecord{}, errStoreClosed
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO agent_hitl_requests (
	id, run_id, session_id, kind, status, summary, payload_json, result_json, expires_at, created_at, resolved_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	status = excluded.status,
	summary = excluded.summary,
	payload_json = excluded.payload_json,
	result_json = excluded.result_json,
	resolved_at = excluded.resolved_at`,
		req.ID, req.RunID, req.SessionID, req.Kind, req.Status, req.Summary,
		req.PayloadJSON, req.ResultJSON, req.ExpiresAt, req.CreatedAt, req.ResolvedAt,
	)
	if err != nil {
		return AgentHITLRecord{}, err
	}
	return req, nil
}

func (s *Store) GetHITLRequest(ctx context.Context, id string) (AgentHITLRecord, error) {
	if s == nil {
		return AgentHITLRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return AgentHITLRecord{}, errStoreClosed
	}
	var r AgentHITLRecord
	err := s.db.QueryRowContext(ctx, `
SELECT id, run_id, session_id, kind, status, summary, payload_json, result_json, expires_at, created_at, resolved_at
FROM agent_hitl_requests WHERE id = ?`, strings.TrimSpace(id)).Scan(
		&r.ID, &r.RunID, &r.SessionID, &r.Kind, &r.Status, &r.Summary,
		&r.PayloadJSON, &r.ResultJSON, &r.ExpiresAt, &r.CreatedAt, &r.ResolvedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentHITLRecord{}, fmt.Errorf("%w: %s", ErrHITLNotFound, id)
	}
	return r, err
}

// ClaimHITLRequest atomically transitions a pending, unexpired HITL approval to 'executing'
// so concurrent double-clicks cannot execute mutating actions twice.
func (s *Store) ClaimHITLRequest(ctx context.Context, id string, now time.Time) (AgentHITLRecord, error) {
	if s == nil {
		return AgentHITLRecord{}, errStoreClosed
	}
	cleanID := strings.TrimSpace(id)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowStr := now.UTC().Format(time.RFC3339Nano)

	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return AgentHITLRecord{}, errStoreClosed
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE agent_hitl_requests
SET status = 'executing'
WHERE id = ? AND status = 'pending' AND (expires_at = '' OR julianday(expires_at) > julianday(?))`,
		cleanID, nowStr)
	s.mu.RUnlock()
	if err != nil {
		return AgentHITLRecord{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		cur, gerr := s.GetHITLRequest(ctx, cleanID)
		if gerr != nil {
			return AgentHITLRecord{}, gerr
		}
		if cur.Status == "pending" && isTimestampExpired(cur.ExpiresAt, now) {
			_, _ = s.ResolveHITLRequest(ctx, nil, cleanID, "expired", `{"error":"approval expired"}`)
			return AgentHITLRecord{}, fmt.Errorf("%w: approval %s expired", ErrHITLAlreadyClaimed, cleanID)
		}
		return AgentHITLRecord{}, fmt.Errorf("%w: approval %s is %s", ErrHITLAlreadyClaimed, cleanID, cur.Status)
	}
	rec, err := s.GetHITLRequest(ctx, cleanID)
	if err != nil {
		return AgentHITLRecord{}, err
	}
	if isTimestampExpired(rec.ExpiresAt, now) {
		_, _ = s.ResolveHITLRequest(ctx, nil, cleanID, "expired", `{"error":"approval expired"}`)
		return AgentHITLRecord{}, fmt.Errorf("%w: approval %s expired", ErrHITLAlreadyClaimed, cleanID)
	}
	return rec, nil
}

// ClaimHITLRequestForReject atomically transitions a pending or expired HITL approval to 'executing'
// so users can dismiss/reject stale or expired approval cards cleanly without racing ApproveHITL.
func (s *Store) ClaimHITLRequestForReject(ctx context.Context, id string) (AgentHITLRecord, error) {
	if s == nil {
		return AgentHITLRecord{}, errStoreClosed
	}
	cleanID := strings.TrimSpace(id)
	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return AgentHITLRecord{}, errStoreClosed
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE agent_hitl_requests
SET status = 'executing'
WHERE id = ? AND status IN ('pending', 'expired')`, cleanID)
	s.mu.RUnlock()
	if err != nil {
		return AgentHITLRecord{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		cur, gerr := s.GetHITLRequest(ctx, cleanID)
		if gerr != nil {
			return AgentHITLRecord{}, gerr
		}
		return AgentHITLRecord{}, fmt.Errorf("%w: approval %s is %s", ErrHITLAlreadyClaimed, cleanID, cur.Status)
	}
	return s.GetHITLRequest(ctx, cleanID)
}

// RevertHITLClaim restores an 'executing' HITL request back to 'pending' (used if a pre-flight validation fails before execution).
func (s *Store) RevertHITLClaim(ctx context.Context, id string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `UPDATE agent_hitl_requests SET status = 'pending' WHERE id = ? AND status = 'executing'`, strings.TrimSpace(id))
	return err
}

func (s *Store) ResolveHITLRequest(ctx context.Context, v *vault.Vault, id, status, resultJSON string) (AgentHITLRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(resultJSON) == "" {
		resultJSON = "{}"
	}
	scrubbedResult := scrubJSONStr(v, resultJSON)
	if s == nil {
		return AgentHITLRecord{}, errStoreClosed
	}
	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return AgentHITLRecord{}, errStoreClosed
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE agent_hitl_requests SET status = ?, result_json = ?, resolved_at = ? WHERE id = ?`,
		status, scrubbedResult, now, strings.TrimSpace(id))
	s.mu.RUnlock()
	if err != nil {
		return AgentHITLRecord{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return AgentHITLRecord{}, fmt.Errorf("%w: %s", ErrHITLNotFound, id)
	}
	return s.GetHITLRequest(ctx, id)
}

func (s *Store) CountPendingHITLRequests(ctx context.Context) (int, error) {
	if s == nil {
		return 0, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM agent_hitl_requests
WHERE status = 'pending' AND (expires_at = '' OR julianday(expires_at) > julianday(?))`, nowStr).Scan(&count)
	return count, err
}

func (s *Store) CountPendingHITLRequestsExcludingKind(ctx context.Context, excludeKind string) (int, error) {
	if s == nil {
		return 0, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM agent_hitl_requests
WHERE status = 'pending' AND kind != ? AND (expires_at = '' OR julianday(expires_at) > julianday(?))`,
		strings.TrimSpace(excludeKind), nowStr).Scan(&count)
	return count, err
}

func (s *Store) CountPendingSecretPrompts(ctx context.Context) (int, error) {
	if s == nil {
		return 0, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var count int
	err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM agent_secret_prompts
WHERE status IN ('awaiting_secret_input', 'executing') AND (expires_at = '' OR julianday(expires_at) > julianday(?))`, nowStr).Scan(&count)
	return count, err
}

func (s *Store) ListPendingHITLRequests(ctx context.Context) ([]AgentHITLRecord, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := s.db.QueryContext(ctx, `
SELECT id, run_id, session_id, kind, status, summary, payload_json, result_json, expires_at, created_at, resolved_at
FROM agent_hitl_requests
WHERE status = 'pending' AND (expires_at = '' OR julianday(expires_at) > julianday(?))
ORDER BY created_at DESC`, nowStr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentHITLRecord, 0)
	for rows.Next() {
		var r AgentHITLRecord
		if err := rows.Scan(
			&r.ID, &r.RunID, &r.SessionID, &r.Kind, &r.Status, &r.Summary,
			&r.PayloadJSON, &r.ResultJSON, &r.ExpiresAt, &r.CreatedAt, &r.ResolvedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type AgentSecretPromptRecord struct {
	ID            string `json:"id"`
	RunID         string `json:"runId"`
	SessionID     string `json:"sessionId"`
	ToolCallID    string `json:"toolCallId"`
	ToolName      string `json:"toolName"`
	Kind          string `json:"kind"`
	Status        string `json:"status"` // "awaiting_secret_input" | "executing" | "completed" | "cancelled" | "expired"
	Label         string `json:"label"`
	Description   string `json:"description"`
	VaultPrefix   string `json:"vaultPrefix"`
	AllowExisting bool   `json:"allowExisting"`
	PayloadJSON   string `json:"payloadJson"`
	ResultJSON    string `json:"resultJson"`
	ExpiresAt     string `json:"expiresAt,omitempty"`
	CreatedAt     string `json:"createdAt"`
	ResolvedAt    string `json:"resolvedAt"`
}

func (s *Store) CreateSecretPrompt(ctx context.Context, v *vault.Vault, rec AgentSecretPromptRecord) (AgentSecretPromptRecord, error) {
	if s == nil {
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "sp_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.Status) == "" {
		rec.Status = "awaiting_secret_input"
	}
	if strings.TrimSpace(rec.VaultPrefix) == "" {
		rec.VaultPrefix = "vault://secret/"
	}
	if strings.TrimSpace(rec.PayloadJSON) == "" {
		rec.PayloadJSON = "{}"
	}
	if strings.TrimSpace(rec.ResultJSON) == "" {
		rec.ResultJSON = "{}"
	}
	rec.Label = scrubStr(v, rec.Label)
	rec.Description = scrubStr(v, rec.Description)
	rec.PayloadJSON = scrubJSONStr(v, rec.PayloadJSON)
	rec.ResultJSON = scrubJSONStr(v, rec.ResultJSON)
	now := time.Now().UTC()
	rec.CreatedAt = now.Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.ExpiresAt) == "" {
		rec.ExpiresAt = now.Add(15 * time.Minute).Format(time.RFC3339Nano)
	}

	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO agent_secret_prompts (
	id, run_id, session_id, tool_call_id, tool_name, kind, status, label, description,
	vault_prefix, allow_existing, payload_json, result_json, expires_at, created_at, resolved_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')`,
		rec.ID, rec.RunID, rec.SessionID, rec.ToolCallID, rec.ToolName, rec.Kind, rec.Status,
		rec.Label, rec.Description, rec.VaultPrefix, boolToInt(rec.AllowExisting),
		rec.PayloadJSON, rec.ResultJSON, rec.ExpiresAt, rec.CreatedAt,
	)
	s.mu.RUnlock()
	if err != nil {
		return AgentSecretPromptRecord{}, err
	}
	return rec, nil
}

func (s *Store) GetSecretPrompt(ctx context.Context, id string) (AgentSecretPromptRecord, error) {
	if s == nil {
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	var r AgentSecretPromptRecord
	var allowInt int
	err := s.db.QueryRowContext(ctx, `
SELECT id, run_id, session_id, tool_call_id, tool_name, kind, status, label, description,
       vault_prefix, allow_existing, payload_json, result_json, expires_at, created_at, resolved_at
FROM agent_secret_prompts WHERE id = ?`, strings.TrimSpace(id)).Scan(
		&r.ID, &r.RunID, &r.SessionID, &r.ToolCallID, &r.ToolName, &r.Kind, &r.Status,
		&r.Label, &r.Description, &r.VaultPrefix, &allowInt, &r.PayloadJSON, &r.ResultJSON,
		&r.ExpiresAt, &r.CreatedAt, &r.ResolvedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentSecretPromptRecord{}, fmt.Errorf("%w: %s", ErrSecretPromptNotFound, id)
	}
	if err != nil {
		return AgentSecretPromptRecord{}, err
	}
	r.AllowExisting = allowInt != 0
	return r, nil
}

// ClaimSecretPrompt atomically transitions an awaiting, unexpired secret prompt to 'executing'
// so concurrent submissions cannot create duplicate credentials or duplicate hosts/connectors.
func (s *Store) ClaimSecretPrompt(ctx context.Context, id string, now time.Time) (AgentSecretPromptRecord, error) {
	if s == nil {
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	cleanID := strings.TrimSpace(id)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowStr := now.UTC().Format(time.RFC3339Nano)

	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE agent_secret_prompts
SET status = 'executing'
WHERE id = ? AND status = 'awaiting_secret_input' AND (expires_at = '' OR julianday(expires_at) > julianday(?))`,
		cleanID, nowStr)
	s.mu.RUnlock()
	if err != nil {
		return AgentSecretPromptRecord{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		cur, gerr := s.GetSecretPrompt(ctx, cleanID)
		if gerr != nil {
			return AgentSecretPromptRecord{}, gerr
		}
		if cur.Status == "awaiting_secret_input" && isTimestampExpired(cur.ExpiresAt, now) {
			_, _ = s.ResolveSecretPrompt(ctx, nil, cleanID, "expired", `{"error":"secret prompt expired"}`)
			return AgentSecretPromptRecord{}, fmt.Errorf("%w: secret prompt %s expired", ErrSecretPromptAlreadyClaimed, cleanID)
		}
		return AgentSecretPromptRecord{}, fmt.Errorf("%w: secret prompt %s is %s", ErrSecretPromptAlreadyClaimed, cleanID, cur.Status)
	}
	rec, err := s.GetSecretPrompt(ctx, cleanID)
	if err != nil {
		return AgentSecretPromptRecord{}, err
	}
	if isTimestampExpired(rec.ExpiresAt, now) {
		_, _ = s.ResolveSecretPrompt(ctx, nil, cleanID, "expired", `{"error":"secret prompt expired"}`)
		return AgentSecretPromptRecord{}, fmt.Errorf("%w: secret prompt %s expired", ErrSecretPromptAlreadyClaimed, cleanID)
	}
	return rec, nil
}

// ClaimSecretPromptForCancel atomically transitions an awaiting or expired secret prompt to 'executing'
// so users can cleanly cancel/dismiss stale or expired secret cards without racing submission.
func (s *Store) ClaimSecretPromptForCancel(ctx context.Context, id string) (AgentSecretPromptRecord, error) {
	if s == nil {
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	cleanID := strings.TrimSpace(id)
	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE agent_secret_prompts
SET status = 'executing'
WHERE id = ? AND status IN ('awaiting_secret_input', 'expired')`, cleanID)
	s.mu.RUnlock()
	if err != nil {
		return AgentSecretPromptRecord{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		cur, gerr := s.GetSecretPrompt(ctx, cleanID)
		if gerr != nil {
			return AgentSecretPromptRecord{}, gerr
		}
		return AgentSecretPromptRecord{}, fmt.Errorf("%w: secret prompt %s is %s", ErrSecretPromptAlreadyClaimed, cleanID, cur.Status)
	}
	return s.GetSecretPrompt(ctx, cleanID)
}

// RevertSecretPromptClaim restores an 'executing' prompt back to 'awaiting_secret_input' on validation error.
func (s *Store) RevertSecretPromptClaim(ctx context.Context, id string) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	_, err := s.db.ExecContext(ctx, `UPDATE agent_secret_prompts SET status = 'awaiting_secret_input' WHERE id = ? AND status = 'executing'`, strings.TrimSpace(id))
	return err
}

func (s *Store) ResolveSecretPrompt(ctx context.Context, v *vault.Vault, id, status, resultJSON string) (AgentSecretPromptRecord, error) {
	if s == nil {
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	if strings.TrimSpace(resultJSON) == "" {
		resultJSON = "{}"
	}
	scrubbedResult := scrubJSONStr(v, resultJSON)
	now := time.Now().UTC().Format(time.RFC3339Nano)

	s.mu.RLock()
	if s.db == nil {
		s.mu.RUnlock()
		return AgentSecretPromptRecord{}, errStoreClosed
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE agent_secret_prompts SET status = ?, result_json = ?, resolved_at = ? WHERE id = ?`,
		status, scrubbedResult, now, strings.TrimSpace(id))
	s.mu.RUnlock()
	if err != nil {
		return AgentSecretPromptRecord{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return AgentSecretPromptRecord{}, fmt.Errorf("%w: %s", ErrSecretPromptNotFound, id)
	}
	return s.GetSecretPrompt(ctx, id)
}

func (s *Store) ListPendingSecretPrompts(ctx context.Context) ([]AgentSecretPromptRecord, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := s.db.QueryContext(ctx, `
SELECT id, run_id, session_id, tool_call_id, tool_name, kind, status, label, description,
       vault_prefix, allow_existing, payload_json, result_json, expires_at, created_at, resolved_at
FROM agent_secret_prompts
WHERE status = 'awaiting_secret_input' AND (expires_at = '' OR julianday(expires_at) > julianday(?))
ORDER BY created_at DESC`, nowStr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AgentSecretPromptRecord, 0)
	for rows.Next() {
		var r AgentSecretPromptRecord
		var allowInt int
		if err := rows.Scan(
			&r.ID, &r.RunID, &r.SessionID, &r.ToolCallID, &r.ToolName, &r.Kind, &r.Status,
			&r.Label, &r.Description, &r.VaultPrefix, &allowInt, &r.PayloadJSON, &r.ResultJSON,
			&r.ExpiresAt, &r.CreatedAt, &r.ResolvedAt,
		); err != nil {
			return nil, err
		}
		r.AllowExisting = allowInt != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReconcileOrphanedAgentState cleans up in-flight runs, expired prompts, and unresumable
// in-memory HITL cards left behind by a prior crash or restart so guards never wedge.
func (s *Store) ReconcileOrphanedAgentState(ctx context.Context) (int, error) {
	if s == nil {
		return 0, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	total := 0

	// 1. In-flight executing HITL requests crashed mid-action -> interrupted
	if res, err := s.db.ExecContext(ctx, `
UPDATE agent_hitl_requests
SET status = 'interrupted', resolved_at = ?
WHERE status = 'executing'`, nowStr); err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	// 2. Expired HITL requests OR HITL kinds whose in-memory state does not survive restart -> expired
	if res, err := s.db.ExecContext(ctx, `
UPDATE agent_hitl_requests
SET status = 'expired', resolved_at = ?
WHERE status = 'pending' AND (
	kind IN ('settings_patch', 'workflow_rescue')
	OR (expires_at != '' AND julianday(expires_at) <= julianday(?))
)`, nowStr, nowStr); err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	// 3. In-flight executing secret prompts -> interrupted
	if res, err := s.db.ExecContext(ctx, `
UPDATE agent_secret_prompts
SET status = 'interrupted', resolved_at = ?
WHERE status = 'executing'`, nowStr); err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	// 4. Expired secret prompts -> expired
	if res, err := s.db.ExecContext(ctx, `
UPDATE agent_secret_prompts
SET status = 'expired', resolved_at = ?
WHERE status = 'awaiting_secret_input' AND expires_at != '' AND julianday(expires_at) <= julianday(?)`, nowStr, nowStr); err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	// 5. Running agent runs have no live goroutine after restart -> interrupted
	if res, err := s.db.ExecContext(ctx, `
UPDATE agent_runs
SET status = 'interrupted', error_text = COALESCE(NULLIF(error_text, ''), 'Interrupted by application restart'), finished_at = ?
WHERE status IN ('running', 'executing')`, nowStr); err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	// 6. waiting_hitl / awaiting_secret_input runs with no active pending HITL or secret prompt -> interrupted
	if res, err := s.db.ExecContext(ctx, `
UPDATE agent_runs
SET status = 'interrupted', error_text = COALESCE(NULLIF(error_text, ''), 'Interrupted by application restart'), finished_at = ?
WHERE status IN ('waiting_hitl', 'awaiting_secret_input')
  AND NOT EXISTS (SELECT 1 FROM agent_hitl_requests h WHERE h.run_id = agent_runs.id AND h.status = 'pending')
  AND NOT EXISTS (SELECT 1 FROM agent_secret_prompts sp WHERE sp.run_id = agent_runs.id AND sp.status = 'awaiting_secret_input')`, nowStr); err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			total += int(n)
		}
	}
	return total, nil
}

func isTimestampExpired(raw string, now time.Time) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		t, err = time.Parse(time.RFC3339, trimmed)
		if err != nil {
			return false
		}
	}
	return !now.Before(t)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// buildASCIIFTSPrefixQuery builds a prefix-enabled FTS5 query when raw consists solely of
// ASCII word tokens (letters, digits, whitespace, '-', '_') so chat_messages_fts can serve the
// search directly without a full-table LIKE fallback on chat_messages. CJK, single-character,
// and punctuated queries (IPs, paths, URLs) return "" to preserve LIKE substring parity.
func buildASCIIFTSPrefixQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	tokens := make([]string, 0, len(fields))
	for _, f := range fields {
		if len(f) < 2 {
			return ""
		}
		hasAlnum := false
		for _, r := range f {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				hasAlnum = true
				continue
			}
			if r == '-' || r == '_' {
				continue
			}
			return ""
		}
		trimmed := strings.Trim(f, "-_")
		if !hasAlnum || len(trimmed) < 2 || trimmed != f {
			return ""
		}
		tokens = append(tokens, `"`+trimmed+`"*`)
	}
	return strings.Join(tokens, " AND ")
}

func buildFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	tokens := make([]string, 0, len(fields))
	for _, f := range fields {
		clean := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r >= 0x4E00 {
				return r
			}
			return -1
		}, f)
		if clean != "" {
			tokens = append(tokens, `"`+clean+`"`)
		}
	}
	return strings.Join(tokens, " AND ")
}

func MarshalStringListJSON(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(items)
	return string(b)
}
