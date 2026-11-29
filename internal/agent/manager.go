package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type activeRun struct {
	id             string
	sessionID      string
	isContinuation bool
	cancel         context.CancelFunc
	done           chan struct{}
}

type WorkflowHITLCallback func(ctx context.Context, approvalID, workflowRunID, workflowNodeID string, approved bool, editedCommand, reason string)

type Manager struct {
	homeDir        string
	store          *store.Store
	vault          *vault.Vault
	cfg            *config.Manager
	i18nEng        *i18n.Engine
	sshPort        SSHPort
	workflowPort   WorkflowPort
	workflowHITLCb WorkflowHITLCallback
	emitFn         func(event string, data any)
	logFn          func(category, level, source, message string, meta map[string]any)
	syncer         *ModelsDevSyncer
	llm            *LLMClient
	caps           *CapabilityRegistry
	skills         []SkillSOP

	mu                  sync.Mutex
	closed              bool
	continuationTimeout time.Duration
	activeRuns          map[string]*activeRun
}

func (m *Manager) SetContinuationTimeout(d time.Duration) {
	m.mu.Lock()
	m.continuationTimeout = d
	m.mu.Unlock()
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	return closed
}

func (m *Manager) SetWorkflowPort(p WorkflowPort) {
	m.mu.Lock()
	m.workflowPort = p
	if m.caps != nil {
		m.caps.workflowPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetUpdaterPort(p UpdaterPort) {
	m.mu.Lock()
	if m.caps != nil {
		m.caps.updaterPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetWorkflowHITLCallback(cb WorkflowHITLCallback) {
	m.mu.Lock()
	m.workflowHITLCb = cb
	m.mu.Unlock()
}

func NewManager(
	homeDir string,
	st *store.Store,
	v *vault.Vault,
	cfg *config.Manager,
	i18nEng *i18n.Engine,
	sshPort SSHPort,
	listLogs func(category, query string, limit int) []LogEntryView,
	emitFn func(event string, data any),
	logFn func(category, level, source, message string, meta map[string]any),
) *Manager {
	m := &Manager{
		homeDir:    homeDir,
		store:      st,
		vault:      v,
		cfg:        cfg,
		i18nEng:    i18nEng,
		sshPort:    sshPort,
		emitFn:     emitFn,
		logFn:      logFn,
		syncer:     NewModelsDevSyncer(homeDir),
		llm:        NewLLMClient(v),
		caps:       NewCapabilityRegistry(st, v, cfg, sshPort, listLogs, emitFn),
		skills:     LoadSkillsReadOnly(),
		activeRuns: make(map[string]*activeRun),
	}
	return m
}

func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	runs := make([]*activeRun, 0, len(m.activeRuns))
	for _, r := range m.activeRuns {
		runs = append(runs, r)
	}
	m.mu.Unlock()
	for _, r := range runs {
		r.cancel()
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for _, r := range runs {
		select {
		case <-r.done:
		case <-deadline.C:
			return nil
		}
	}
	return nil
}

func (m *Manager) scrubText(s string) string {
	if m.vault != nil {
		return m.vault.ScrubText(s)
	}
	return s
}

func (m *Manager) scrubAny(v any) any {
	if m.vault != nil {
		return m.vault.ScrubAny(v)
	}
	return v
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}

func (m *Manager) emit(event string, data any) {
	if m.emitFn == nil {
		return
	}
	if m.vault != nil {
		data = m.vault.ScrubAny(data)
	}
	m.emitFn(event, data)
}

func (m *Manager) logEvent(level, source, msg string, meta map[string]any) {
	if m.logFn == nil {
		return
	}
	m.logFn("agent", level, source, m.scrubText(msg), meta)
}

func (m *Manager) ProbeMagpie(ctx context.Context) MagpieStatus {
	st := ProbeMagpie(ctx, m.cfg.Get())
	m.emit("agent:providers", map[string]any{"magpie": st})
	return st
}

func (m *Manager) SyncModelsDev(ctx context.Context) ModelsDevCatalog {
	cat, err := m.syncer.Sync(ctx)
	if err != nil {
		m.logEvent("warn", "agent.modelsdev", "models.dev sync failed; retaining offline catalog: "+err.Error(), nil)
	} else {
		m.logEvent("info", "agent.modelsdev", fmt.Sprintf("Synced %d providers (%d models) from models.dev", cat.ProviderCount, cat.ModelCount), nil)
	}
	m.emit("agent:providers", map[string]any{"catalog": cat})
	return cat
}

func (m *Manager) ListCatalogProviders() ModelsDevCatalog {
	return m.syncer.Catalog()
}

func (m *Manager) SearchModels(query, providerID string) []CatalogModel {
	return m.syncer.SearchModels(query, providerID)
}

func (m *Manager) ListCapabilities() []CapabilityMeta {
	return m.caps.ListCapabilities(m.cfg.Get())
}

func (m *Manager) ListSkills() []SkillSOP {
	return append([]SkillSOP(nil), m.skills...)
}

func (m *Manager) ActiveRunsCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, r := range m.activeRuns {
		if !r.isContinuation {
			count++
		}
	}
	return count
}

func (m *Manager) PendingHITLCount(ctx context.Context) int {
	n, err := m.store.CountPendingHITLRequests(ctx)
	if err != nil {
		return 0
	}
	return n
}

func (m *Manager) ListPendingHITL(ctx context.Context) ([]HITLState, error) {
	rows, err := m.store.ListPendingHITLRequests(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HITLState, 0, len(rows))
	for _, r := range rows {
		out = append(out, hitlRecordToState(r))
	}
	return out, nil
}

// --- Sessions ---

func (m *Manager) CreateSession(ctx context.Context, in CreateSessionInput) (SessionDTO, error) {
	rec, err := m.store.CreateChatSession(ctx, m.vault, store.ChatSessionRecord{
		Title:          in.Title,
		Category:       in.Category,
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
	out := make([]SessionDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, sessionRecordToDTO(r))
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
		dtoMsgs = append(dtoMsgs, messageRecordToDTO(msg))
	}
	return SessionDetail{
		Session:  sessionRecordToDTO(rec),
		Messages: dtoMsgs,
	}, nil
}

func (m *Manager) UpdateSession(ctx context.Context, in UpdateSessionInput) (SessionDTO, error) {
	rec, err := m.store.UpdateChatSessionMeta(ctx, m.vault, in.SessionID, store.UpdateChatSessionMetaInput{
		Title:    in.Title,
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
	m.emit("agent:session", map[string]any{"action": "updated", "session": dto})
	return dto, nil
}

func (m *Manager) DeleteSession(ctx context.Context, sessionID string) error {
	if err := m.store.DeleteChatSession(ctx, sessionID); err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return err
	}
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

func (m *Manager) CompactSession(ctx context.Context, sessionID string) (SessionDetail, error) {
	msgs, err := m.store.ListChatMessages(ctx, sessionID, false)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	var lines []string
	for _, msg := range msgs {
		if msg.PlainText != "" {
			snippet := truncateRunes(msg.PlainText, 160)
			lines = append(lines, fmt.Sprintf("[%s] %s", msg.Role, snippet))
		}
	}
	summary := truncateRunes("Compacted conversation context:\n"+strings.Join(lines, "\n"), 1200)
	if _, err := m.store.CompactChatSession(ctx, m.vault, sessionID, summary, 4); err != nil {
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

// --- Chat & Runs ---

func (m *Manager) SendMessage(ctx context.Context, in SendMessageInput) (SendMessageAck, error) {
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return SendMessageAck{}, fmt.Errorf("%w: prompt cannot be empty", ErrInvalidInput)
	}

	hostIDs := append([]string(nil), in.HostIDs...)
	for _, ref := range in.ContextRefs {
		if ref.HostID != "" {
			hostIDs = append(hostIDs, ref.HostID)
		}
	}
	hostIDs = uniqueStrings(hostIDs)

	category := in.Category
	if category == "" {
		if len(hostIDs) > 1 {
			category = store.CategoryMultihost
		} else {
			category = store.CategoryManual
		}
	}

	cleanPrompt := m.scrubText(prompt)
	cleanRefs := m.scrubContextRefs(in.ContextRefs)

	sessionID := strings.TrimSpace(in.SessionID)
	if sessionID == "" {
		title := truncateRunes(cleanPrompt, 42)
		sess, err := m.CreateSession(ctx, CreateSessionInput{
			Title:      title,
			Category:   category,
			HostIDs:    hostIDs,
			ProviderID: in.ProviderID,
			ModelID:    in.ModelID,
			Unread:     store.NormalizeSessionCategory(category) == store.CategoryCronReport,
		})
		if err != nil {
			return SendMessageAck{}, err
		}
		sessionID = sess.ID
	} else {
		if _, err := m.store.GetChatSession(ctx, sessionID); err != nil {
			return SendMessageAck{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
	}

	var userMsgID string
	var retryAssistant *store.ChatMessageRecord
	if retryID := strings.TrimSpace(in.RetryFromMessageID); retryID != "" {
		existingMsgs, lerr := m.store.ListChatMessages(ctx, sessionID, false)
		if lerr == nil {
			for i := range existingMsgs {
				if existingMsgs[i].ID == retryID && existingMsgs[i].Role == "assistant" {
					cp := existingMsgs[i]
					cp.PartsJSON = "[]"
					cp.PlainText = ""
					cp.ProviderID = in.ProviderID
					cp.ModelID = in.ModelID
					cp.LatencyMs = 0
					if uerr := m.store.UpdateChatMessage(ctx, m.vault, cp); uerr == nil {
						retryAssistant = &cp
						for j := i - 1; j >= 0; j-- {
							if existingMsgs[j].Role == "user" {
								userMsgID = existingMsgs[j].ID
								break
							}
						}
					}
					break
				}
			}
		}
	}

	if retryAssistant == nil {
		userParts := []UIMessagePart{{Type: "text", Text: cleanPrompt}}
		userPartsJSON, _ := json.Marshal(m.scrubAny(userParts))
		refsJSON, _ := json.Marshal(cleanRefs)

		userMsg, err := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
			SessionID:       sessionID,
			Role:            "user",
			PartsJSON:       string(userPartsJSON),
			PlainText:       cleanPrompt,
			ContextRefsJSON: string(refsJSON),
			ProviderID:      in.ProviderID,
			ModelID:         in.ModelID,
		})
		if err != nil {
			return SendMessageAck{}, err
		}
		userMsgID = userMsg.ID
	}

	runID := "run_" + uuid.NewString()[:12]
	_, _ = m.store.CreateAgentRun(ctx, m.vault, store.AgentRunRecord{
		ID:            runID,
		SessionID:     sessionID,
		TriggerSource: category,
		Status:        "running",
		ProviderID:    in.ProviderID,
		ModelID:       in.ModelID,
		HostIDsJSON:   store.MarshalStringListJSON(hostIDs),
	})

	runCtx, cancel := context.WithCancel(context.Background())
	ar := &activeRun{
		id:        runID,
		sessionID: sessionID,
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	m.mu.Lock()
	m.activeRuns[runID] = ar
	m.mu.Unlock()

	cleanInput := in
	cleanInput.Prompt = cleanPrompt
	cleanInput.ContextRefs = cleanRefs
	go m.executeRun(runCtx, ar, sessionID, hostIDs, cleanInput, retryAssistant)

	return SendMessageAck{
		SessionID: sessionID,
		RunID:     runID,
		MessageID: userMsgID,
	}, nil
}

func (m *Manager) WaitRun(ctx context.Context, runID string) error {
	m.mu.Lock()
	ar := m.activeRuns[runID]
	m.mu.Unlock()
	if ar == nil {
		return nil
	}
	select {
	case <-ar.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) StopRun(runID string) error {
	m.mu.Lock()
	ar := m.activeRuns[strings.TrimSpace(runID)]
	m.mu.Unlock()
	if ar == nil {
		return fmt.Errorf("%w: %s", ErrRunNotFound, runID)
	}
	ar.cancel()
	<-ar.done
	return nil
}

func (m *Manager) executeRun(ctx context.Context, ar *activeRun, sessionID string, hostIDs []string, in SendMessageInput, existingAssistant *store.ChatMessageRecord) {
	defer func() {
		m.mu.Lock()
		delete(m.activeRuns, ar.id)
		m.mu.Unlock()
		close(ar.done)
	}()

	start := time.Now()
	cfg := m.cfg.Get()
	scenario := in.Scenario
	if scenario == "" && store.NormalizeSessionCategory(in.Category) == store.CategoryCronReport {
		scenario = "patrol"
	}

	replyLocale := "en-US"
	if m.i18nEng != nil {
		replyLocale = m.i18nEng.ResolveAgentReplyLocale(cfg.Agent.ReplyLanguage, cfg.UI.Locale, in.Prompt)
	}

	var assistantMsg store.ChatMessageRecord
	if existingAssistant != nil {
		assistantMsg = *existingAssistant
	} else {
		var err error
		assistantMsg, err = m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
			SessionID:  sessionID,
			Role:       "assistant",
			PartsJSON:  "[]",
			PlainText:  "",
			ProviderID: in.ProviderID,
			ModelID:    in.ModelID,
		})
		if err != nil {
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "failed", err.Error())
			return
		}
	}

	m.emit("agent:stream", StreamEvent{
		SessionID: sessionID,
		RunID:     ar.id,
		MessageID: assistantMsg.ID,
		EventType: "start",
	})

	llmMsgs := m.buildLLMMessages(ctx, sessionID, replyLocale, in.ContextRefs)
	var parts []UIMessagePart
	var textAccum strings.Builder

	persistParts := func(providerID, modelID string) {
		b, _ := json.Marshal(m.scrubAny(parts))
		assistantMsg.PartsJSON = string(b)
		assistantMsg.PlainText = m.scrubText(textAccum.String())
		assistantMsg.ProviderID = providerID
		assistantMsg.ModelID = modelID
		assistantMsg.LatencyMs = time.Since(start).Milliseconds()
		_ = m.store.UpdateChatMessage(context.Background(), m.vault, assistantMsg)
	}

	var finalProvider, finalModel string
	var runErr error

	const maxToolRounds = 6
	for round := 0; round < maxToolRounds; round++ {
		if ctx.Err() != nil {
			runErr = ctx.Err()
			break
		}
		// Refresh settings & advertised tools before every turn (live capability revocation!)
		curCfg := m.cfg.Get()
		tools := m.caps.ToolDefinitions(curCfg)

		var reasoningPartIdx = -1
		var textPartIdx = -1
		turnRes, err := m.llm.StreamWithFailover(
			ctx,
			curCfg,
			in.ProviderID,
			in.ModelID,
			scenario,
			llmMsgs,
			tools,
			func(kind, delta string) {
				if kind == "reasoning" {
					if reasoningPartIdx < 0 {
						parts = append(parts, UIMessagePart{Type: "reasoning", Text: delta})
						reasoningPartIdx = len(parts) - 1
					} else {
						parts[reasoningPartIdx].Text += delta
					}
					m.emit("agent:stream", StreamEvent{
						SessionID: sessionID,
						RunID:     ar.id,
						MessageID: assistantMsg.ID,
						EventType: "part",
						Part:      &UIMessagePart{Type: "reasoning", Text: delta},
					})
				} else if kind == "text" {
					textAccum.WriteString(delta)
					if textPartIdx < 0 {
						parts = append(parts, UIMessagePart{Type: "text", Text: delta})
						textPartIdx = len(parts) - 1
					} else {
						parts[textPartIdx].Text += delta
					}
					m.emit("agent:stream", StreamEvent{
						SessionID: sessionID,
						RunID:     ar.id,
						MessageID: assistantMsg.ID,
						EventType: "part",
						Part:      &UIMessagePart{Type: "text", Text: delta},
					})
				}
			},
			func(fromP, toP, reason string) {
				m.logEvent("warn", "agent.failover", fmt.Sprintf("Provider %s failed (%s); failing over to %s", fromP, reason, toP), nil)
			},
		)

		if turnRes.ProviderID != "" {
			finalProvider = turnRes.ProviderID
			finalModel = turnRes.ModelID
		}
		if err != nil {
			runErr = err
			break
		}

		if len(turnRes.ToolCalls) == 0 {
			break
		}

		llmMsgs = append(llmMsgs, LLMMessage{
			Role:      "assistant",
			Content:   turnRes.Text,
			ToolCalls: turnRes.ToolCalls,
		})

		pausedForHITL := false
		for _, tc := range turnRes.ToolCalls {
			var argsMap map[string]any
			_ = json.Unmarshal([]byte(tc.Arguments), &argsMap)
			argsMap = scrubMap(m.vault, argsMap)

			callPart := UIMessagePart{
				Type:       "tool-call",
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Args:       argsMap,
				Status:     "running",
			}
			parts = append(parts, callPart)
			callIdx := len(parts) - 1
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &callPart,
			})

			outcome, toolErr := m.caps.ExecuteTool(ctx, sessionID, ar.id, hostIDs, tc)
			parts[callIdx].DurationMs = outcome.DurationMs
			parts[callIdx].ReadOnly = outcome.ReadOnly

			var resPayload any
			if toolErr != nil {
				parts[callIdx].Status = "error"
				resPayload = map[string]any{"error": m.scrubText(toolErr.Error())}
			} else {
				parts[callIdx].Status = "ok"
				resPayload = outcome.Result
			}

			resPart := UIMessagePart{
				Type:       "tool-result",
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Result:     resPayload,
				DurationMs: outcome.DurationMs,
				ReadOnly:   outcome.ReadOnly,
			}
			parts = append(parts, resPart)
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &resPart,
			})

			if outcome.ApprovalPart != nil && outcome.PendingHITL != nil {
				parts = append(parts, *outcome.ApprovalPart)
				m.emit("agent:stream", StreamEvent{
					SessionID: sessionID,
					RunID:     ar.id,
					MessageID: assistantMsg.ID,
					EventType: "part",
					Part:      outcome.ApprovalPart,
				})
				m.emit("agent:hitl", *outcome.PendingHITL)
				pausedForHITL = true
			}

			resBytes, _ := json.Marshal(m.scrubAny(resPayload))
			llmMsgs = append(llmMsgs, LLMMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    m.scrubText(string(resBytes)),
			})
		}

		persistParts(finalProvider, finalModel)
		if pausedForHITL {
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "waiting_hitl", "")
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "finish",
				ProviderID: finalProvider,
				ModelID:    finalModel,
				LatencyMs:  time.Since(start).Milliseconds(),
			})
			return
		}
	}

	persistParts(finalProvider, finalModel)

	if runErr != nil {
		if errors.Is(runErr, context.Canceled) {
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "aborted", "")
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "aborted",
				ProviderID: finalProvider,
				ModelID:    finalModel,
				LatencyMs:  time.Since(start).Milliseconds(),
			})
			return
		}
		cleanErr := m.scrubText(runErr.Error())
		_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "failed", cleanErr)
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "error",
			ProviderID: finalProvider,
			ModelID:    finalModel,
			LatencyMs:  time.Since(start).Milliseconds(),
			Error:      cleanErr,
		})
		return
	}

	_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "completed", "")
	m.emit("agent:stream", StreamEvent{
		SessionID:  sessionID,
		RunID:      ar.id,
		MessageID:  assistantMsg.ID,
		EventType:  "finish",
		ProviderID: finalProvider,
		ModelID:    finalModel,
		LatencyMs:  time.Since(start).Milliseconds(),
	})
}

func (m *Manager) buildLLMMessages(ctx context.Context, sessionID, replyLocale string, refs []ContextRef) []LLMMessage {
	var sys strings.Builder
	sys.WriteString("You are RouteHelm v1 Operations Agent. Follow zero-trust security: never print or request plaintext secrets; rely on read-only tools for diagnostics and HITL approvals for mutating commands. Reply locale: ")
	sys.WriteString(replyLocale)
	sys.WriteString(".\n")
	if len(m.skills) > 0 {
		sys.WriteString("Operational SOP constraints loaded from skills:\n")
		for _, sk := range m.skills {
			fmt.Fprintf(&sys, "- %s: %s\n", sk.ID, sk.Description)
		}
	}

	out := []LLMMessage{{Role: "system", Content: sys.String()}}

	if sess, err := m.store.GetChatSession(ctx, sessionID); err == nil && sess.CompactedSummary != "" {
		out = append(out, LLMMessage{
			Role:    "system",
			Content: "Compacted earlier session summary:\n" + m.scrubText(sess.CompactedSummary),
		})
	}

	msgs, err := m.store.ListChatMessages(ctx, sessionID, false)
	if err == nil {
		for _, msg := range msgs {
			if msg.Role != "user" && msg.Role != "assistant" {
				continue
			}
			txt := m.scrubText(msg.PlainText)
			if txt == "" {
				continue
			}
			out = append(out, LLMMessage{Role: msg.Role, Content: txt})
		}
	}

	if len(refs) > 0 && len(out) > 0 {
		var ctxNote strings.Builder
		ctxNote.WriteString("\nAttached context references:\n")
		for _, ref := range refs {
			fmt.Fprintf(&ctxNote, "- [%s] %s", ref.Type, ref.Label)
			if ref.Path != "" {
				fmt.Fprintf(&ctxNote, " (path: %s)", ref.Path)
			}
			if ref.Excerpt != "" {
				fmt.Fprintf(&ctxNote, "\n```\n%s\n```", m.scrubText(ref.Excerpt))
			}
			ctxNote.WriteByte('\n')
		}
		lastIdx := len(out) - 1
		if out[lastIdx].Role == "user" {
			out[lastIdx].Content += ctxNote.String()
		}
	}
	return out
}

// --- HITL Approval / Rejection ---

func (m *Manager) ApproveHITL(ctx context.Context, approvalID, editedCommand, mode, failPolicy string) (HITLState, error) {
	rec, err := m.store.GetHITLRequest(ctx, approvalID)
	if err != nil {
		return HITLState{}, fmt.Errorf("%w: %s", ErrApprovalNotFound, approvalID)
	}
	if rec.Status == "rejected" || rec.Status == "completed" {
		return hitlRecordToState(rec), nil
	}

	switch rec.Kind {
	case "settings_patch":
		var payload struct {
			PatchToken string                   `json:"patchToken"`
			DiffCard   *config.HITLApprovalCard `json:"diffCard"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		tok := strings.TrimSpace(payload.PatchToken)
		if tok == "" && payload.DiffCard != nil && !strings.HasPrefix(payload.DiffCard.Token, "[REDACTED") {
			tok = strings.TrimSpace(payload.DiffCard.Token)
		}
		if tok == "" {
			return HITLState{}, fmt.Errorf("%w: missing settings diff card token", ErrInvalidInput)
		}
		next, err := m.cfg.ApprovePatch(tok)
		if err != nil {
			return HITLState{}, err
		}
		resJSON, _ := json.Marshal(map[string]any{"applied": true})
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		m.emit("settings:updated", next)
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		m.startPostHITLContinuation(rec, st, true, "")
		return st, nil

	case "sftp_transfer":
		var payload struct {
			HostIDs    []string `json:"hostIds"`
			RemotePath string   `json:"remotePath"`
			Content    string   `json:"content"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		if len(payload.HostIDs) == 0 {
			return HITLState{}, fmt.Errorf("%w: missing hostId", ErrInvalidInput)
		}
		saveRes, err := m.sshPort.SaveTextFile(ctx, payload.HostIDs[0], payload.RemotePath, payload.Content, true)
		if err != nil {
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "failed", m.scrubText(err.Error()))
			}
			return HITLState{}, err
		}
		resJSON, _ := json.Marshal(m.scrubAny(saveRes))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		m.startPostHITLContinuation(rec, st, true, "")
		return st, nil

	case "ssh_exec", "workflow_multihost":
		// Validate command is non-empty when edited
		var p struct {
			Command        string   `json:"command"`
			WorkflowID     string   `json:"workflowId"`
			WorkflowRunID  string   `json:"workflowRunId"`
			WorkflowNodeID string   `json:"workflowNodeId"`
			HostIDs        []string `json:"hostIds"`
			Mode           string   `json:"mode"`
			FailPolicy     string   `json:"failPolicy"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if p.WorkflowID != "" && m.workflowPort != nil {
			effMode := strings.TrimSpace(mode)
			if effMode == "" {
				effMode = p.Mode
			}
			effFP := strings.TrimSpace(failPolicy)
			if effFP == "" {
				effFP = p.FailPolicy
			}
			wfRes, werr := m.workflowPort.RunApprovedWorkflow(ctx, p.WorkflowID, p.HostIDs, effMode, effFP)
			if werr != nil {
				if rec.RunID != "" {
					_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "failed", m.scrubText(werr.Error()))
				}
				return HITLState{}, werr
			}
			resJSON, _ := json.Marshal(m.scrubAny(wfRes))
			rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
			}
			st := hitlRecordToState(rec)
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
			m.startPostHITLContinuation(rec, st, true, "")
			return st, nil
		}
		if editedCommand != "" && strings.TrimSpace(editedCommand) == "" {
			return HITLState{}, fmt.Errorf("%w: edited command cannot be whitespace", ErrInvalidInput)
		}
		if strings.TrimSpace(editedCommand) == "" && strings.TrimSpace(p.Command) == "" {
			return HITLState{}, fmt.Errorf("%w: command cannot be empty", ErrInvalidInput)
		}
		st, execErr := m.executeMultiHostHITL(ctx, rec, editedCommand, mode, failPolicy)
		if execErr == nil && !st.CanaryPending {
			if updatedRec, gerr := m.store.GetHITLRequest(ctx, rec.ID); gerr == nil {
				m.startPostHITLContinuation(updatedRec, st, true, "")
			} else {
				m.startPostHITLContinuation(rec, st, true, "")
			}
		}
		return st, execErr

	case "workflow_rescue":
		var p struct {
			Command        string   `json:"command"`
			WorkflowID     string   `json:"workflowId"`
			WorkflowRunID  string   `json:"workflowRunId"`
			WorkflowNodeID string   `json:"workflowNodeId"`
			HostIDs        []string `json:"hostIds"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if editedCommand != "" && strings.TrimSpace(editedCommand) == "" {
			return HITLState{}, fmt.Errorf("%w: edited command cannot be whitespace", ErrInvalidInput)
		}
		execCmd := strings.TrimSpace(editedCommand)
		if execCmd == "" {
			execCmd = strings.TrimSpace(p.Command)
		}
		var st HITLState
		var runErr error
		if execCmd != "" {
			st, runErr = m.executeMultiHostHITL(ctx, rec, editedCommand, mode, failPolicy)
			if runErr != nil {
				return st, runErr
			}
		} else {
			resJSON, _ := json.Marshal(map[string]any{"resumed": true})
			rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
			st = hitlRecordToState(rec)
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		}
		m.mu.Lock()
		cb := m.workflowHITLCb
		m.mu.Unlock()
		if cb != nil && p.WorkflowRunID != "" {
			// Check whether command execution failed
			approvedOK := true
			for _, row := range st.Matrix {
				if row.Status == "fail" {
					approvedOK = false
					break
				}
			}
			cb(ctx, rec.ID, p.WorkflowRunID, p.WorkflowNodeID, approvedOK, execCmd, st.Error)
		}
		return st, nil

	default:
		return HITLState{}, fmt.Errorf("%w: unsupported HITL kind %s", ErrInvalidInput, rec.Kind)
	}
}

func (m *Manager) RejectHITL(ctx context.Context, approvalID, reason string) (HITLState, error) {
	rec, err := m.store.GetHITLRequest(ctx, approvalID)
	if err != nil {
		return HITLState{}, fmt.Errorf("%w: %s", ErrApprovalNotFound, approvalID)
	}
	if rec.Status == "rejected" || rec.Status == "completed" {
		return hitlRecordToState(rec), nil
	}
	if rec.Kind == "settings_patch" {
		var payload struct {
			PatchToken string                   `json:"patchToken"`
			DiffCard   *config.HITLApprovalCard `json:"diffCard"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		tok := strings.TrimSpace(payload.PatchToken)
		if tok == "" && payload.DiffCard != nil && !strings.HasPrefix(payload.DiffCard.Token, "[REDACTED") {
			tok = strings.TrimSpace(payload.DiffCard.Token)
		}
		if tok != "" {
			_ = m.cfg.RejectPatch(tok)
		}
	}
	resJSON, _ := json.Marshal(map[string]any{"rejected": true, "reason": m.scrubText(reason)})
	rec, err = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "rejected", string(resJSON))
	if err != nil {
		return HITLState{}, err
	}
	if rec.RunID != "" {
		_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "rejected", "")
	}
	st := hitlRecordToState(rec)
	m.emit("agent:hitl", st)
	m.updateApprovalPartInSession(ctx, rec.SessionID, st)
	if rec.Kind == "workflow_rescue" || rec.Kind == "workflow_multihost" {
		var p struct {
			WorkflowRunID  string `json:"workflowRunId"`
			WorkflowNodeID string `json:"workflowNodeId"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		m.mu.Lock()
		cb := m.workflowHITLCb
		m.mu.Unlock()
		if cb != nil && p.WorkflowRunID != "" {
			cb(ctx, rec.ID, p.WorkflowRunID, p.WorkflowNodeID, false, "", reason)
		}
	}
	if rec.Kind == "ssh_exec" || rec.Kind == "sftp_transfer" || rec.Kind == "settings_patch" || rec.Kind == "workflow_multihost" {
		m.startPostHITLContinuation(rec, st, false, reason)
	}
	return st, nil
}

func (m *Manager) startPostHITLContinuation(rec store.AgentHITLRecord, st HITLState, approved bool, rejectReason string) {
	if strings.TrimSpace(rec.SessionID) == "" || strings.TrimSpace(rec.RunID) == "" {
		return
	}
	contID := "cont_" + uuid.NewString()[:12]
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	timeout := m.continuationTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)
	ar := &activeRun{
		id:             contID,
		sessionID:      rec.SessionID,
		isContinuation: true,
		cancel:         cancel,
		done:           make(chan struct{}),
	}
	m.activeRuns[contID] = ar
	m.mu.Unlock()

	go m.executePostHITLContinuation(runCtx, ar, rec, st, approved, rejectReason)
}

func (m *Manager) executePostHITLContinuation(
	ctx context.Context,
	ar *activeRun,
	rec store.AgentHITLRecord,
	st HITLState,
	approved bool,
	rejectReason string,
) {
	defer func() {
		ar.cancel()
		m.mu.Lock()
		delete(m.activeRuns, ar.id)
		m.mu.Unlock()
		close(ar.done)
	}()

	start := time.Now()
	if m.isClosed() {
		return
	}

	cfg := m.cfg.Get()
	sessionID := rec.SessionID
	var providerID, modelID string
	var lastUserPrompt string
	if sess, err := m.store.GetChatSession(ctx, sessionID); err == nil {
		providerID = sess.ProviderID
		modelID = sess.ModelID
	}
	if msgs, err := m.store.ListChatMessages(ctx, sessionID, false); err == nil {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" && strings.TrimSpace(msgs[i].PlainText) != "" {
				lastUserPrompt = msgs[i].PlainText
				break
			}
		}
	}

	replyLocale := "en-US"
	if m.i18nEng != nil {
		replyLocale = m.i18nEng.ResolveAgentReplyLocale(cfg.Agent.ReplyLanguage, cfg.UI.Locale, lastUserPrompt)
	}

	assistantMsg, err := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
		SessionID:  sessionID,
		Role:       "assistant",
		PartsJSON:  "[]",
		PlainText:  "",
		ProviderID: providerID,
		ModelID:    modelID,
	})
	if err != nil {
		return
	}

	m.emit("agent:stream", StreamEvent{
		SessionID: sessionID,
		RunID:     ar.id,
		MessageID: assistantMsg.ID,
		EventType: "start",
	})

	llmMsgs := m.buildLLMMessages(ctx, sessionID, replyLocale, nil)
	toolCallID := "hitl_" + st.ApprovalID
	toolName := rec.Kind
	if toolName == "workflow_multihost" {
		toolName = "multihost_exec"
	} else if toolName == "sftp_transfer" {
		toolName = "sftp_write"
	}
	toolArgs := m.scrubText(strings.TrimSpace(rec.PayloadJSON))
	if toolArgs == "" {
		toolArgs = "{}"
	}
	var outcomeObj map[string]any
	if approved {
		outcomeObj = map[string]any{
			"approvalId": st.ApprovalID,
			"kind":       rec.Kind,
			"status":     st.Status,
			"summary":    m.scrubText(st.Summary),
		}
		if st.EditedCommand != "" {
			outcomeObj["command"] = m.scrubText(st.EditedCommand)
		} else if st.Command != "" {
			outcomeObj["command"] = m.scrubText(st.Command)
		}
		if st.RemotePath != "" {
			outcomeObj["remotePath"] = m.scrubText(st.RemotePath)
		}
		if len(st.Matrix) > 0 {
			outcomeObj["matrix"] = m.scrubAny(st.Matrix)
		}
		if rec.ResultJSON != "" {
			var parsed any
			if json.Unmarshal([]byte(rec.ResultJSON), &parsed) == nil {
				outcomeObj["result"] = m.scrubAny(parsed)
			}
		}
	} else {
		outcomeObj = map[string]any{
			"approvalId": st.ApprovalID,
			"kind":       rec.Kind,
			"status":     "rejected",
			"rejected":   true,
			"reason":     m.scrubText(rejectReason),
			"summary":    m.scrubText(st.Summary),
		}
	}
	outcomeBytes, _ := json.Marshal(m.scrubAny(outcomeObj))

	llmMsgs = append(llmMsgs,
		LLMMessage{
			Role: "assistant",
			ToolCalls: []LLMToolCall{{
				ID:        toolCallID,
				Name:      toolName,
				Arguments: toolArgs,
			}},
		},
		LLMMessage{
			Role:       "tool",
			ToolCallID: toolCallID,
			Content:    m.scrubText(string(outcomeBytes)),
		},
	)

	var textAccum strings.Builder
	var parts []UIMessagePart
	var textPartIdx = -1
	finalProvider, finalModel := providerID, modelID

	turnRes, llmErr := m.llm.StreamWithFailover(
		ctx,
		cfg,
		providerID,
		modelID,
		"chat",
		llmMsgs,
		nil,
		func(kind, delta string) {
			if kind != "text" || delta == "" {
				return
			}
			cleanDelta := m.scrubText(delta)
			textAccum.WriteString(cleanDelta)
			if textPartIdx < 0 {
				parts = append(parts, UIMessagePart{Type: "text", Text: cleanDelta})
				textPartIdx = len(parts) - 1
			} else {
				parts[textPartIdx].Text += cleanDelta
			}
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &UIMessagePart{Type: "text", Text: cleanDelta},
			})
		},
		nil,
	)
	if turnRes.ProviderID != "" {
		finalProvider = turnRes.ProviderID
		finalModel = turnRes.ModelID
	}

	if m.isClosed() {
		if strings.TrimSpace(textAccum.String()) == "" {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = m.store.DeleteChatMessage(cleanCtx, assistantMsg.ID)
			cleanCancel()
		}
		return
	}

	// User or caller explicitly canceled continuation -> persist partial text or remove blank row and emit aborted
	if errors.Is(ctx.Err(), context.Canceled) {
		persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer persistCancel()
		if strings.TrimSpace(textAccum.String()) == "" {
			_ = m.store.DeleteChatMessage(persistCtx, assistantMsg.ID)
		} else {
			b, _ := json.Marshal(m.scrubAny(parts))
			assistantMsg.PartsJSON = string(b)
			assistantMsg.PlainText = m.scrubText(textAccum.String())
			assistantMsg.ProviderID = finalProvider
			assistantMsg.ModelID = finalModel
			assistantMsg.LatencyMs = time.Since(start).Milliseconds()
			_ = m.store.UpdateChatMessage(persistCtx, m.vault, assistantMsg)
		}
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "aborted",
			ProviderID: finalProvider,
			ModelID:    finalModel,
			LatencyMs:  time.Since(start).Milliseconds(),
		})
		return
	}

	// Deadline exceeded or upstream error or blank reply -> emit deterministic fallback summary and finish cleanly
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || llmErr != nil || strings.TrimSpace(textAccum.String()) == "" {
		fallback := m.buildPostHITLFallbackSummary(replyLocale, rec, st, approved, rejectReason)
		textAccum.Reset()
		textAccum.WriteString(fallback)
		parts = []UIMessagePart{{Type: "text", Text: fallback}}
		m.emit("agent:stream", StreamEvent{
			SessionID: sessionID,
			RunID:     ar.id,
			MessageID: assistantMsg.ID,
			EventType: "part",
			Part:      &UIMessagePart{Type: "text", Text: fallback},
		})
	}

	persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer persistCancel()
	b, _ := json.Marshal(m.scrubAny(parts))
	assistantMsg.PartsJSON = string(b)
	assistantMsg.PlainText = m.scrubText(textAccum.String())
	assistantMsg.ProviderID = finalProvider
	assistantMsg.ModelID = finalModel
	assistantMsg.LatencyMs = time.Since(start).Milliseconds()
	_ = m.store.UpdateChatMessage(persistCtx, m.vault, assistantMsg)

	m.emit("agent:stream", StreamEvent{
		SessionID:  sessionID,
		RunID:      ar.id,
		MessageID:  assistantMsg.ID,
		EventType:  "finish",
		ProviderID: finalProvider,
		ModelID:    finalModel,
		LatencyMs:  assistantMsg.LatencyMs,
	})
}

func (m *Manager) buildPostHITLFallbackSummary(
	replyLocale string,
	rec store.AgentHITLRecord,
	st HITLState,
	approved bool,
	rejectReason string,
) string {
	isZh := strings.HasPrefix(strings.ToLower(replyLocale), "zh")
	if !approved {
		if isZh {
			if strings.TrimSpace(rejectReason) != "" {
				return fmt.Sprintf("已拒绝此次操作（%s）。原因：%s。未对目标主机或配置做任何写入。", m.scrubText(st.Summary), m.scrubText(rejectReason))
			}
			return fmt.Sprintf("已拒绝此次操作（%s），未对目标主机或配置做任何写入。", m.scrubText(st.Summary))
		}
		if strings.TrimSpace(rejectReason) != "" {
			return fmt.Sprintf("Rejected action (%s): %s. No changes were written.", m.scrubText(st.Summary), m.scrubText(rejectReason))
		}
		return fmt.Sprintf("Rejected action (%s). No changes were written.", m.scrubText(st.Summary))
	}

	switch rec.Kind {
	case "settings_patch":
		if isZh {
			return "配置变更已批准并成功写入 `settings.json`。"
		}
		return "Configuration patch approved and saved to `settings.json`."
	case "sftp_transfer":
		target := m.scrubText(st.RemotePath)
		if isZh {
			return fmt.Sprintf("远端文件 `%s` 已写入完成（原文件已自动生成 `.bak` 备份）。", target)
		}
		return fmt.Sprintf("Remote file `%s` saved with automatic `.bak` backup.", target)
	default:
		if len(st.Matrix) > 0 {
			passed, failed, skipped := 0, 0, 0
			for _, row := range st.Matrix {
				switch row.Status {
				case "pass":
					passed++
				case "fail":
					failed++
				case "skipped":
					skipped++
				}
			}
			cmd := st.EditedCommand
			if cmd == "" {
				cmd = st.Command
			}
			cmd = m.scrubText(cmd)
			if isZh {
				return fmt.Sprintf("命令 `%s` 执行结束：通过 %d 台，失败 %d 台，跳过 %d 台。", cmd, passed, failed, skipped)
			}
			return fmt.Sprintf("Command `%s` finished: %d passed, %d failed, %d skipped.", cmd, passed, failed, skipped)
		}
		if isZh {
			return fmt.Sprintf("已批准并完成执行：%s。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and completed: %s.", m.scrubText(st.Summary))
	}
}

func (m *Manager) WaitAllContinuations(ctx context.Context) error {
	for {
		m.mu.Lock()
		var ch chan struct{}
		for _, r := range m.activeRuns {
			if r.isContinuation {
				ch = r.done
				break
			}
		}
		m.mu.Unlock()
		if ch == nil {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (m *Manager) updateApprovalPartInSession(ctx context.Context, sessionID string, st HITLState) {
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msg.PartsJSON), &parts); err != nil {
			continue
		}
		updated := false
		for j := range parts {
			if parts[j].Type == "approval-request" && parts[j].ApprovalID == st.ApprovalID {
				parts[j].ApprovalStatus = st.Status
				if st.EditedCommand != "" {
					parts[j].EditedCommand = st.EditedCommand
				}
				if st.Mode != "" {
					parts[j].Mode = st.Mode
				}
				if st.FailPolicy != "" {
					parts[j].FailPolicy = st.FailPolicy
				}
				if len(st.Matrix) > 0 {
					parts[j].Matrix = st.Matrix
				}
				updated = true
			}
		}
		if updated {
			b, _ := json.Marshal(m.scrubAny(parts))
			msg.PartsJSON = string(b)
			_ = m.store.UpdateChatMessage(ctx, m.vault, msg)
			return
		}
	}
}

func (m *Manager) findApprovalMessageID(ctx context.Context, sessionID, approvalID string) string {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(approvalID) == "" {
		return ""
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msgs[i].PartsJSON), &parts); err != nil {
			continue
		}
		for _, p := range parts {
			if p.Type == "approval-request" && p.ApprovalID == approvalID {
				return msgs[i].ID
			}
		}
	}
	return ""
}

func (m *Manager) scrubContextRefs(refs []ContextRef) []ContextRef {
	if len(refs) == 0 {
		return refs
	}
	if m.vault != nil {
		if scrubbed, ok := m.vault.ScrubAny(refs).([]ContextRef); ok {
			return scrubbed
		}
	}
	out := append([]ContextRef(nil), refs...)
	for i := range out {
		out[i].Label = m.scrubText(out[i].Label)
		out[i].Path = m.scrubText(out[i].Path)
		out[i].Excerpt = m.scrubText(out[i].Excerpt)
	}
	return out
}

// --- Helpers ---

func sessionRecordToDTO(r store.ChatSessionRecord) SessionDTO {
	var hostIDs []string
	_ = json.Unmarshal([]byte(r.HostIDsJSON), &hostIDs)
	if hostIDs == nil {
		hostIDs = []string{}
	}
	return SessionDTO{
		ID:               r.ID,
		Title:            r.Title,
		Category:         r.Category,
		Pinned:           r.Pinned,
		Archived:         r.Archived,
		Unread:           r.Unread,
		ParentSessionID:  r.ParentSessionID,
		ForkMessageID:    r.ForkMessageID,
		HostIDs:          hostIDs,
		WorkflowID:       r.WorkflowID,
		WorkflowRunID:    r.WorkflowRunID,
		WorkflowNodeID:   r.WorkflowNodeID,
		ProviderID:       r.ProviderID,
		ModelID:          r.ModelID,
		CompactedSummary: r.CompactedSummary,
		MessageCount:     r.MessageCount,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
	}
}

func messageRecordToDTO(r store.ChatMessageRecord) MessageDTO {
	var parts []UIMessagePart
	_ = json.Unmarshal([]byte(r.PartsJSON), &parts)
	if parts == nil {
		parts = []UIMessagePart{}
	}
	var refs []ContextRef
	_ = json.Unmarshal([]byte(r.ContextRefsJSON), &refs)
	return MessageDTO{
		ID:          r.ID,
		SessionID:   r.SessionID,
		Seq:         r.Seq,
		Role:        r.Role,
		Parts:       parts,
		PlainText:   r.PlainText,
		ContextRefs: refs,
		ProviderID:  r.ProviderID,
		ModelID:     r.ModelID,
		LatencyMs:   r.LatencyMs,
		Compacted:   r.Compacted,
		CreatedAt:   r.CreatedAt,
	}
}

func hitlRecordToState(r store.AgentHITLRecord) HITLState {
	st := HITLState{
		ApprovalID: r.ID,
		RunID:      r.RunID,
		SessionID:  r.SessionID,
		Kind:       r.Kind,
		Status:     r.Status,
		Summary:    r.Summary,
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(r.PayloadJSON), &raw); err == nil {
		if cmd, ok := raw["command"].(string); ok {
			st.Command = cmd
		}
		if ecmd, ok := raw["editedCommand"].(string); ok {
			st.EditedCommand = ecmd
		}
		if rp, ok := raw["remotePath"].(string); ok {
			st.RemotePath = rp
		}
		if md, ok := raw["mode"].(string); ok {
			st.Mode = md
		}
		if fp, ok := raw["failPolicy"].(string); ok {
			st.FailPolicy = fp
		}
		if wid, ok := raw["workflowId"].(string); ok {
			st.WorkflowID = wid
		}
		if wrid, ok := raw["workflowRunId"].(string); ok {
			st.WorkflowRunID = wrid
		}
		if wnid, ok := raw["workflowNodeId"].(string); ok {
			st.WorkflowNodeID = wnid
		}
		if b, err := json.Marshal(raw["hostIds"]); err == nil {
			_ = json.Unmarshal(b, &st.HostIDs)
		}
		if b, err := json.Marshal(raw["matrix"]); err == nil {
			_ = json.Unmarshal(b, &st.Matrix)
		}
		if b, err := json.Marshal(raw["diffCard"]); err == nil && string(b) != "null" {
			var dc config.HITLApprovalCard
			if json.Unmarshal(b, &dc) == nil && dc.Token != "" {
				st.DiffCard = &dc
			}
		}
	}
	return st
}

func scrubMap(v *vault.Vault, m map[string]any) map[string]any {
	if v == nil || m == nil {
		return m
	}
	scrubbed, ok := v.ScrubAny(m).(map[string]any)
	if ok {
		return scrubbed
	}
	return m
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// --- Workflow AI Bridges (Blocks AI1 / AI2 / AI3) ---

func (m *Manager) AnalyzeWorkflowLogs(
	ctx context.Context,
	hostIDs []string,
	workflowID, runID, nodeID, providerID, modelID, logsText string,
) (WorkflowAIAnalysis, error) {
	scrubbedLogs := m.scrubText(logsText)
	curCfg := m.cfg.Get()
	msgs := []LLMMessage{
		{
			Role:    "system",
			Content: "You are RouteHelm v1 Ops Patrol Agent. Analyze the scrubbed VPS logs and summarize anomalies concisely. Never output secrets.",
		},
		{
			Role:    "user",
			Content: fmt.Sprintf("Analyze logs for workflow=%s hosts=%s:\n%s", workflowID, strings.Join(hostIDs, ","), scrubbedLogs),
		},
	}

	var summary string
	var usedModel = modelID
	turnRes, err := m.llm.StreamWithFailover(ctx, curCfg, providerID, modelID, "patrol", msgs, nil, nil, nil)
	if err != nil {
		return WorkflowAIAnalysis{}, fmt.Errorf("agent log analysis failed: %s", m.scrubText(err.Error()))
	}
	summary = m.scrubText(strings.TrimSpace(turnRes.Text))
	if turnRes.ModelID != "" {
		usedModel = turnRes.ModelID
	}
	if summary == "" {
		summary = "Log analysis completed with no additional findings."
	}

	low := strings.ToLower(scrubbedLogs + "\n" + summary)
	severity := "low"
	cat := store.CategoryCronReport
	title := fmt.Sprintf("Cron Log Report · %s", workflowID)
	unread := true
	pinned := false
	if strings.Contains(low, "error") || strings.Contains(low, "fatal") || strings.Contains(low, "panic") || strings.Contains(low, "timeout") || strings.Contains(low, "refused") {
		severity = "high"
		title = fmt.Sprintf("Cron Log Alert · %s", workflowID)
		pinned = true
	}

	sess, err := m.store.CreateChatSession(ctx, m.vault, store.ChatSessionRecord{
		Title:          title,
		Category:       cat,
		Pinned:         pinned,
		Unread:         unread,
		HostIDsJSON:    store.MarshalStringListJSON(hostIDs),
		WorkflowID:     workflowID,
		WorkflowRunID:  runID,
		WorkflowNodeID: nodeID,
		ProviderID:     turnRes.ProviderID,
		ModelID:        usedModel,
	})
	if err == nil {
		partsBytes, _ := json.Marshal([]UIMessagePart{{Type: "text", Text: summary}})
		_, _ = m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
			SessionID:  sess.ID,
			Role:       "assistant",
			PartsJSON:  string(partsBytes),
			PlainText:  summary,
			ProviderID: turnRes.ProviderID,
			ModelID:    usedModel,
		})
		dto := sessionRecordToDTO(sess)
		dto.MessageCount = 1
		m.emit("agent:session", map[string]any{"action": "created", "session": dto})
	}

	return WorkflowAIAnalysis{
		SessionID: sess.ID,
		Severity:  severity,
		Summary:   summary,
		ModelID:   usedModel,
	}, nil
}

func (m *Manager) ExtractStructuredJSON(
	ctx context.Context,
	providerID, modelID, rawText, schemaHint string,
) (map[string]any, error) {
	scrubbedInput := m.scrubText(rawText)
	curCfg := m.cfg.Get()
	msgs := []LLMMessage{
		{
			Role:    "system",
			Content: "Extract structured JSON strictly matching the requested schema. Respond with valid JSON object only.",
		},
		{
			Role:    "user",
			Content: fmt.Sprintf("Schema hint: %s\n\nInput text:\n%s", schemaHint, scrubbedInput),
		},
	}

	turnRes, err := m.llm.StreamWithFailover(ctx, curCfg, providerID, modelID, "chat", msgs, nil, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("agent structured extract failed: %s", m.scrubText(err.Error()))
	}
	rawOut := strings.TrimSpace(turnRes.Text)
	// Strip optional markdown code fences
	rawOut = strings.TrimPrefix(rawOut, "```json")
	rawOut = strings.TrimPrefix(rawOut, "```")
	rawOut = strings.TrimSuffix(rawOut, "```")
	rawOut = strings.TrimSpace(rawOut)

	var parsed map[string]any
	if jerr := json.Unmarshal([]byte(rawOut), &parsed); jerr != nil {
		// Try extracting first {...} JSON object from text
		start := strings.IndexByte(rawOut, '{')
		end := strings.LastIndexByte(rawOut, '}')
		if start >= 0 && end > start {
			if jerr2 := json.Unmarshal([]byte(rawOut[start:end+1]), &parsed); jerr2 != nil {
				return nil, fmt.Errorf("structured extract returned invalid JSON: %w", jerr)
			}
		} else {
			return nil, fmt.Errorf("structured extract returned invalid JSON: %w", jerr)
		}
	}
	if scrubbed, ok := m.scrubAny(parsed).(map[string]any); ok {
		parsed = scrubbed
	}
	return parsed, nil
}

func (m *Manager) CreateWorkflowRescueHITL(ctx context.Context, req WorkflowRescueRequest) (HITLState, error) {
	hostName := req.HostName
	if hostName == "" {
		hostName = req.HostID
	}
	sessTitle := fmt.Sprintf("Workflow Rescue · %s (%s)", req.WorkflowName, hostName)
	sess, err := m.store.CreateChatSession(ctx, m.vault, store.ChatSessionRecord{
		Title:          sessTitle,
		Category:       store.CategoryAutoDiag,
		Pinned:         true,
		Unread:         true,
		HostIDsJSON:    store.MarshalStringListJSON([]string{req.HostID}),
		WorkflowID:     req.WorkflowID,
		WorkflowRunID:  req.WorkflowRunID,
		WorkflowNodeID: req.WorkflowNodeID,
	})
	if err != nil {
		return HITLState{}, err
	}

	approvalID := "hitl_" + uuid.NewString()[:12]
	cmd := m.scrubText(strings.TrimSpace(req.ProposedCommand))
	if cmd == "" {
		cmd = "systemctl restart sing-box"
	}
	summary := fmt.Sprintf("Workflow rescue on %s (%s): %s", hostName, req.WorkflowNodeID, m.scrubText(req.ErrorSummary))
	matrix := []MultiHostHostStatus{{
		HostID:   req.HostID,
		HostName: hostName,
		Status:   "pending",
	}}
	payloadObj := map[string]any{
		"command":        cmd,
		"workflowId":     req.WorkflowID,
		"workflowRunId":  req.WorkflowRunID,
		"workflowNodeId": req.WorkflowNodeID,
		"hostIds":        []string{req.HostID},
		"mode":           "serial",
		"failPolicy":     "stop_on_error",
		"matrix":         matrix,
	}
	payloadJSON, _ := json.Marshal(m.scrubAny(payloadObj))
	rec, err := m.store.UpsertHITLRequest(ctx, m.vault, store.AgentHITLRecord{
		ID:          approvalID,
		SessionID:   sess.ID,
		Kind:        "workflow_rescue",
		Status:      "pending",
		Summary:     summary,
		PayloadJSON: string(payloadJSON),
		ExpiresAt:   time.Now().UTC().Add(60 * time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		return HITLState{}, err
	}

	parts := []UIMessagePart{
		{
			Type: "text",
			Text: fmt.Sprintf("Workflow `%s` paused at `%s` on `%s`: %s", req.WorkflowName, req.WorkflowNodeID, hostName, m.scrubText(req.ErrorSummary)),
		},
		{
			Type:           "approval-request",
			ApprovalID:     approvalID,
			ApprovalKind:   "workflow_rescue",
			Summary:        summary,
			Risk:           "high",
			ApprovalStatus: "pending",
			Command:        cmd,
			HostIDs:        []string{req.HostID},
			WorkflowID:     req.WorkflowID,
			WorkflowRunID:  req.WorkflowRunID,
			WorkflowNodeID: req.WorkflowNodeID,
			Mode:           "serial",
			FailPolicy:     "stop_on_error",
			Matrix:         matrix,
		},
	}
	partsBytes, _ := json.Marshal(m.scrubAny(parts))
	_, _ = m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PartsJSON: string(partsBytes),
		PlainText: parts[0].Text,
	})

	st := hitlRecordToState(rec)
	m.emit("agent:session", map[string]any{"action": "created", "session": sessionRecordToDTO(sess)})
	m.emit("agent:hitl", st)
	return st, nil
}
