package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"routehelm/internal/store"
)

func (m *Manager) CreateSession(ctx context.Context, in CreateSessionInput) (SessionDTO, error) {
	rec, err := m.store.CreateChatSession(ctx, m.vault, store.ChatSessionRecord{
		Title:          in.Title,
		Category:       in.Category,
		SetupKey:       strings.TrimSpace(in.SetupKey),
		Unread:         in.Unread,
		HostIDsJSON:    store.MarshalStringListJSON(in.HostIDs),
		WorkflowID:     in.WorkflowID,
		WorkflowRunID:  in.WorkflowRunID,
		WorkflowNodeID: in.WorkflowNodeID,
		ProviderID:     in.ProviderID,
		ModelID:        in.ModelID,
	})
	if err != nil {
		return SessionDTO{}, err
	}
	dto := sessionRecordToDTO(rec)
	m.emit("agent:session", map[string]any{"action": "created", "session": dto})
	return dto, nil
}

func (m *Manager) ListSessions(ctx context.Context, filter SessionFilter) ([]SessionDTO, error) {
	rows, err := m.store.ListChatSessions(ctx, store.ChatSessionFilter{
		Category:        filter.Category,
		Query:           filter.Query,
		IncludeArchived: filter.IncludeArchived,
		OnlyArchived:    filter.OnlyArchived,
		Limit:           filter.Limit,
	})
	if err != nil {
		return nil, err
	}
	activeBySession := m.activeRunIDsBySession()
	out := make([]SessionDTO, 0, len(rows))
	for _, r := range rows {
		dto := sessionRecordToDTO(r)
		dto.ActiveRunID = activeBySession[r.ID]
		out = append(out, dto)
	}
	return out, nil
}

func (m *Manager) GetSession(ctx context.Context, sessionID string) (SessionDetail, error) {
	rec, err := m.store.GetChatSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, false)
	if err != nil {
		return SessionDetail{}, err
	}
	dtoMsgs := make([]MessageDTO, 0, len(msgs))
	for _, msg := range msgs {
		if rawParts := strings.TrimSpace(msg.PartsJSON); rawParts != "" && !json.Valid([]byte(rawParts)) {
			m.logEvent("warn", "agent.session", fmt.Sprintf("corrupt parts_json in message %s (session %s); falling back to plainText", msg.ID, sessionID), map[string]any{
				"messageId": msg.ID,
				"sessionId": sessionID,
			})
		}
		dtoMsgs = append(dtoMsgs, messageRecordToDTO(msg))
	}
	activeRunID := m.activeRunIDForSession(sessionID)
	dto := sessionRecordToDTO(rec)
	dto.ActiveRunID = activeRunID
	return SessionDetail{
		Session:     dto,
		Messages:    dtoMsgs,
		ActiveRunID: activeRunID,
	}, nil
}

const maxSessionTitleRunes = 80

func sanitizeSessionTitle(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(clean)
	if len(runes) > maxSessionTitleRunes {
		clean = strings.TrimSpace(string(runes[:maxSessionTitleRunes]))
	}
	return clean
}

func (m *Manager) RenameSession(ctx context.Context, sessionID, title string) (SessionDTO, error) {
	return m.renameSessionWithSource(ctx, sessionID, title, "user")
}

func (m *Manager) renameSessionWithSource(ctx context.Context, sessionID, title, source string) (SessionDTO, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return SessionDTO{}, fmt.Errorf("%w: sessionId cannot be empty", ErrInvalidInput)
	}
	cleanTitle := sanitizeSessionTitle(m.scrubText(title))
	if cleanTitle == "" {
		return SessionDTO{}, fmt.Errorf("%w: session title cannot be empty", ErrInvalidInput)
	}
	if source != "agent" {
		source = "user"
	}
	rec, err := m.store.UpdateChatSessionMeta(ctx, m.vault, sid, store.UpdateChatSessionMetaInput{
		Title: &cleanTitle,
	})
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDTO{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
		}
		return SessionDTO{}, err
	}
	dto := sessionRecordToDTO(rec)
	m.emit("agent:session_updated", SessionUpdatedEvent{
		SessionID: dto.ID,
		Title:     dto.Title,
		UpdatedAt: dto.UpdatedAt,
		Source:    source,
	})
	m.emit("agent:session", map[string]any{"action": "updated", "session": dto})
	return dto, nil
}

func (m *Manager) UpdateSession(ctx context.Context, in UpdateSessionInput) (SessionDTO, error) {
	var sanitizedTitle *string
	if in.Title != nil {
		clean := sanitizeSessionTitle(m.scrubText(*in.Title))
		if clean != "" {
			sanitizedTitle = &clean
		}
	}
	rec, err := m.store.UpdateChatSessionMeta(ctx, m.vault, in.SessionID, store.UpdateChatSessionMetaInput{
		Title:    sanitizedTitle,
		Pinned:   in.Pinned,
		Archived: in.Archived,
		Unread:   in.Unread,
	})
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDTO{}, fmt.Errorf("%w: %s", ErrSessionNotFound, in.SessionID)
		}
		return SessionDTO{}, err
	}
	dto := sessionRecordToDTO(rec)
	if sanitizedTitle != nil {
		m.emit("agent:session_updated", SessionUpdatedEvent{
			SessionID: dto.ID,
			Title:     dto.Title,
			UpdatedAt: dto.UpdatedAt,
			Source:    "user",
		})
	}
	m.emit("agent:session", map[string]any{"action": "updated", "session": dto})
	return dto, nil
}

func (m *Manager) DeleteSession(ctx context.Context, sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	// Cancel any active runs or continuations tied to this session before removing it from SQLite.
	m.cancelSessionActiveRuns(ctx, sid, 2*time.Second)

	if err := m.store.DeleteChatSession(ctx, sessionID); err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return err
	}
	m.RevokeSessionGrants(sid)
	if m.vault != nil {
		m.vault.ClearAirlockSession(sid)
	}
	m.mu.Lock()
	delete(m.sessionSendLocks, sid)
	delete(m.sessionRunSems, sid)
	m.mu.Unlock()
	m.emit("agent:session", map[string]any{"action": "deleted", "sessionId": sessionID})
	return nil
}

func (m *Manager) ForkSession(ctx context.Context, sessionID, messageID, newTitle string) (SessionDetail, error) {
	rec, err := m.store.ForkChatSession(ctx, m.vault, sessionID, messageID, newTitle)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	m.emit("agent:session", map[string]any{"action": "forked", "session": sessionRecordToDTO(rec)})
	return m.GetSession(ctx, rec.ID)
}

func (m *Manager) activeRunIDsBySession() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.activeRuns) == 0 {
		return nil
	}
	bestBySession := make(map[string]*activeRun, len(m.activeRuns))
	for _, ar := range m.activeRuns {
		if ar == nil || ar.sessionID == "" {
			continue
		}
		if prev := bestBySession[ar.sessionID]; prev == nil || ar.createdSeq > prev.createdSeq {
			bestBySession[ar.sessionID] = ar
		}
	}
	out := make(map[string]string, len(bestBySession))
	for sid, ar := range bestBySession {
		out[sid] = ar.id
	}
	return out
}

func (m *Manager) activeRunIDForSession(sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *activeRun
	for _, ar := range m.activeRuns {
		if ar == nil || ar.sessionID != sid {
			continue
		}
		if best == nil || ar.createdSeq > best.createdSeq {
			best = ar
		}
	}
	if best == nil {
		return ""
	}
	return best.id
}

func (m *Manager) hasActiveRunForSession(sessionID string) bool {
	return m.activeRunIDForSession(sessionID) != ""
}

func (m *Manager) cancelSessionActiveRuns(ctx context.Context, sessionID string, maxWait time.Duration) int {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return 0
	}
	if maxWait <= 0 {
		maxWait = defaultInterruptWaitTimeout
	}
	m.mu.Lock()
	var toCancel []*activeRun
	for _, ar := range m.activeRuns {
		if ar != nil && ar.sessionID == sid {
			toCancel = append(toCancel, ar)
		}
	}
	m.mu.Unlock()
	if len(toCancel) == 0 {
		return 0
	}
	for _, ar := range toCancel {
		ar.cancel()
	}
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	for _, ar := range toCancel {
		select {
		case <-ar.done:
		case <-ctx.Done():
			return len(toCancel)
		case <-timer.C:
			return len(toCancel)
		}
	}
	return len(toCancel)
}

func (m *Manager) cleanupTruncatedEphemeralSecrets(sessionID string, kept, deleted []store.ChatMessageRecord) {
	if m.vault == nil || len(deleted) == 0 {
		return
	}
	keptRefs := make(map[string]bool)
	keptAirlockPH := make(map[string]bool)
	keptHasAirlockActivity := false
	for _, msg := range kept {
		for _, src := range []string{msg.PartsJSON, msg.PlainText} {
			for _, ref := range reEphemeralVaultRef.FindAllString(src, -1) {
				keptRefs[ref] = true
			}
			for _, ph := range reAirlockPlaceholderRef.FindAllString(src, -1) {
				keptAirlockPH[ph] = true
				keptHasAirlockActivity = true
			}
			if strings.Contains(src, "••••••••") {
				keptHasAirlockActivity = true
			}
		}
	}
	seenDeleted := make(map[string]bool)
	seenDeletedPH := make(map[string]bool)
	deletedHasAirlockActivity := false
	seenDeletedUserAirlock := false
	for _, msg := range deleted {
		if msg.Role == "user" && (strings.Contains(msg.PlainText, "••••••••") || strings.Contains(msg.PartsJSON, "••••••••") || reAirlockPlaceholderRef.MatchString(msg.PlainText) || reAirlockPlaceholderRef.MatchString(msg.PartsJSON)) {
			seenDeletedUserAirlock = true
		}
		for _, src := range []string{msg.PartsJSON, msg.PlainText} {
			for _, ref := range reEphemeralVaultRef.FindAllString(src, -1) {
				if keptRefs[ref] || seenDeleted[ref] {
					continue
				}
				seenDeleted[ref] = true
				m.vault.DeleteEphemeral(ref)
			}
			for _, ph := range reAirlockPlaceholderRef.FindAllString(src, -1) {
				deletedHasAirlockActivity = true
				if !seenDeletedUserAirlock && keptHasAirlockActivity {
					continue
				}
				if keptAirlockPH[ph] || seenDeletedPH[ph] {
					continue
				}
				seenDeletedPH[ph] = true
				m.vault.DeleteAirlockPlaceholder(sessionID, ph)
			}
			if strings.Contains(src, "••••••••") {
				deletedHasAirlockActivity = true
			}
		}
	}
	if strings.TrimSpace(sessionID) != "" && (len(kept) == 0 || (deletedHasAirlockActivity && !keptHasAirlockActivity)) {
		m.vault.ClearAirlockSession(sessionID)
	}
}

// RewindSession atomically truncates fromMessageID and all subsequent messages in sessionID,
// cancels any orphaned HITL approvals / secret prompts / paused runs, cleans up truncated
// ephemeral vault handles, and returns the updated SessionDetail. Rejects cleanly if a run is
// currently active in sessionID.
func (m *Manager) RewindSession(ctx context.Context, sessionID, fromMessageID string) (SessionDetail, error) {
	sid := strings.TrimSpace(sessionID)
	mid := strings.TrimSpace(fromMessageID)
	if sid == "" {
		return SessionDetail{}, fmt.Errorf("%w: sessionId cannot be empty", ErrInvalidInput)
	}
	if mid == "" {
		return SessionDetail{}, fmt.Errorf("%w: fromMessageId cannot be empty", ErrInvalidInput)
	}
	if m.isClosed() {
		return SessionDetail{}, errors.New("agent manager is closed")
	}

	unlockSession := m.lockSessionSend(sid)
	defer unlockSession()

	if m.isClosed() {
		return SessionDetail{}, errors.New("agent manager is closed")
	}
	if m.hasActiveRunForSession(sid) {
		return SessionDetail{}, fmt.Errorf("%w: cannot rewind session %s while a run is active", ErrSessionBusy, sid)
	}

	if _, err := m.store.GetChatSession(ctx, sid); err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
		}
		return SessionDetail{}, err
	}

	allMsgs, err := m.store.ListChatMessages(ctx, sid, true)
	if err != nil {
		return SessionDetail{}, err
	}
	targetIdx := -1
	for i := range allMsgs {
		if allMsgs[i].ID == mid {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return SessionDetail{}, fmt.Errorf("%w: %s", ErrMessageNotFound, mid)
	}

	target := allMsgs[targetIdx]
	keptBefore := allMsgs[:targetIdx]
	deletedMsgs := allMsgs[targetIdx:]

	if _, err := m.store.TruncateChatMessagesFromSeq(ctx, sid, target.Seq, true); err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
		}
		return SessionDetail{}, err
	}

	m.cleanupTruncatedEphemeralSecrets(sid, keptBefore, deletedMsgs)

	detail, err := m.GetSession(ctx, sid)
	if err != nil {
		return SessionDetail{}, err
	}
	m.emit("agent:session", map[string]any{
		"action":        "rewound",
		"sessionId":     sid,
		"fromMessageId": mid,
		"session":       detail.Session,
	})
	return detail, nil
}

func (m *Manager) CompactSession(ctx context.Context, sessionID string) (SessionDetail, error) {
	sess, err := m.store.GetChatSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, false)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	const keepRecent = 4
	toCompact := msgs
	if len(msgs) > keepRecent {
		toCompact = msgs[:len(msgs)-keepRecent]
	}
	var lines []string
	if prior := strings.TrimSpace(sess.CompactedSummary); prior != "" {
		prior = strings.TrimPrefix(prior, "Compacted conversation context:\n")
		lines = append(lines, truncateRunes(m.scrubText(prior), 600))
	}
	for _, msg := range toCompact {
		if msg.PlainText != "" {
			snippet := truncateRunes(m.scrubText(msg.PlainText), 160)
			lines = append(lines, fmt.Sprintf("[%s] %s", msg.Role, snippet))
		}
	}
	summary := truncateRunes("Compacted conversation context:\n"+strings.Join(lines, "\n"), 1600)
	if _, err := m.store.CompactChatSession(ctx, m.vault, sessionID, summary, keepRecent); err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	m.emit("agent:session", map[string]any{"action": "compacted", "sessionId": sessionID})
	return m.GetSession(ctx, sessionID)
}

func (m *Manager) ExportSession(ctx context.Context, sessionID, format string) (ExportResult, error) {
	detail, err := m.GetSession(ctx, sessionID)
	if err != nil {
		return ExportResult{}, err
	}
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		f = "md"
	}

	if f == "json" {
		scrubbedDetail := m.scrubAny(detail)
		b, err := json.MarshalIndent(scrubbedDetail, "", "  ")
		if err != nil {
			return ExportResult{}, err
		}
		return ExportResult{
			SessionID: sessionID,
			Format:    "json",
			Filename:  fmt.Sprintf("routehelm-session-%s.json", sessionID),
			Content:   m.scrubText(string(b)) + "\n",
		}, nil
	}

	var md strings.Builder
	fmt.Fprintf(&md, "# %s\n\n", detail.Session.Title)
	fmt.Fprintf(&md, "- Session ID: `%s`\n", detail.Session.ID)
	fmt.Fprintf(&md, "- Category: `%s`\n", detail.Session.Category)
	fmt.Fprintf(&md, "- Created: `%s`\n\n", detail.Session.CreatedAt)
	for _, msg := range detail.Messages {
		fmt.Fprintf(&md, "## %s (%s)\n\n", strings.ToUpper(msg.Role), msg.CreatedAt)
		if len(msg.ContextRefs) > 0 {
			for _, ref := range msg.ContextRefs {
				fmt.Fprintf(&md, "- Context: `@%s`\n", m.scrubText(ref.Label))
			}
			md.WriteString("\n")
		}
		for _, part := range msg.Parts {
			switch part.Type {
			case "text":
				md.WriteString(m.scrubText(part.Text) + "\n\n")
			case "tool-call":
				argsJSON, _ := json.Marshal(m.scrubAny(part.Args))
				fmt.Fprintf(&md, "- Tool Call: `%s(%s)`\n", part.ToolName, m.scrubText(string(argsJSON)))
			case "tool-result":
				resJSON, _ := json.Marshal(m.scrubAny(part.Result))
				fmt.Fprintf(&md, "- Tool Result: `%s`\n\n", m.scrubText(string(resJSON)))
			case "approval-request":
				fmt.Fprintf(&md, "- HITL Approval (%s): `%s` [%s]\n\n", part.ApprovalKind, m.scrubText(part.Summary), part.ApprovalStatus)
			}
		}
	}
	return ExportResult{
		SessionID: sessionID,
		Format:    "md",
		Filename:  fmt.Sprintf("routehelm-session-%s.md", sessionID),
		Content:   m.scrubText(md.String()),
	}, nil
}

func (m *Manager) MarkSessionRead(ctx context.Context, sessionID string) error {
	return m.store.MarkSessionRead(ctx, sessionID)
}

func (m *Manager) UnreadCronCount(ctx context.Context) int {
	n, err := m.store.CountUnreadCronReports(ctx)
	if err != nil {
		return 0
	}
	return n
}

// UpdateToolResultPart updates an inline tool-result part on an existing assistant message
// (e.g. when a waiting_choice Runbook card is resolved via inline button click) and broadcasts live SSE.
func (m *Manager) UpdateToolResultPart(ctx context.Context, sessionID, messageID, toolCallID string, nextResult any) error {
	sid := strings.TrimSpace(sessionID)
	mid := strings.TrimSpace(messageID)
	tcid := strings.TrimSpace(toolCallID)
	if sid == "" || mid == "" || tcid == "" || m.store == nil {
		return nil
	}
	msgs, err := m.store.ListChatMessages(ctx, sid, true)
	if err != nil {
		return err
	}
	scrubbedRes := m.scrubAny(nextResult)
	for i := range msgs {
		if msgs[i].ID != mid || msgs[i].Role != "assistant" {
			continue
		}
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msgs[i].PartsJSON), &parts); err != nil {
			return err
		}
		var updatedPart *UIMessagePart
		for pi := range parts {
			if parts[pi].Type == "tool-result" && parts[pi].ToolCallID == tcid {
				parts[pi].Result = scrubbedRes
				parts[pi].Status = "ok"
				cp := parts[pi]
				updatedPart = &cp
			} else if parts[pi].Type == "tool-call" && parts[pi].ToolCallID == tcid {
				parts[pi].Status = "ok"
			}
		}
		if updatedPart == nil {
			return nil
		}
		b, _ := json.Marshal(m.scrubPartsForPersistence(parts))
		msgs[i].PartsJSON = string(b)
		if uerr := m.store.UpdateChatMessage(ctx, m.vault, msgs[i]); uerr != nil {
			return uerr
		}
		m.emit("agent:stream", StreamEvent{
			SessionID: sid,
			MessageID: mid,
			EventType: "part",
			Part:      updatedPart,
		})
		return nil
	}
	return nil
}
