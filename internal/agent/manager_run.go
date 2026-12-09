package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func (m *Manager) SendMessage(ctx context.Context, in SendMessageInput) (SendMessageAck, error) {
	if m.isClosed() {
		return SendMessageAck{}, errors.New("agent manager is closed")
	}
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

	// Pre-session preview ensures auto-generated session titles never contain plaintext secrets
	// (including suspicious unlabeled tokens when the user explicitly clicked SealSuspicious).
	airlockOpts := vault.AirlockOptions{PromoteSuspicious: in.SealSuspicious}
	previewAirlock := vault.PreviewPromptAirlockWithOptions(prompt, airlockOpts)
	safeTitleBase := redactRawHostText(m.vault, m.scrubText(previewAirlock.DisplayText))
	cleanRefs := m.scrubContextRefs(in.ContextRefs)

	sessionID := strings.TrimSpace(in.SessionID)
	if sessionID == "" {
		title := truncateRunes(safeTitleBase, 42)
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
	}

	// Serialize per-session SendMessage mutations so concurrent sends never interleave DB messages or race with DeleteSession.
	unlockSession := m.lockSessionSend(sessionID)
	defer unlockSession()

	if m.isClosed() {
		return SendMessageAck{}, errors.New("agent manager is closed")
	}
	if _, err := m.store.GetChatSession(ctx, sessionID); err != nil {
		return SendMessageAck{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
	}
	if in.Interrupt {
		// Atomically cancel ALL active runs (run_* and cont_*) for this session and await their
		// clean partial persistence / blank-row cleanup BEFORE appending the new user message.
		m.cancelSessionActiveRuns(ctx, sessionID, defaultInterruptWaitTimeout)
		if m.hasActiveRunForSession(sessionID) && ctx.Err() == nil {
			m.cancelSessionActiveRuns(ctx, sessionID, time.Second)
		}
		if ctx.Err() != nil {
			return SendMessageAck{}, ctx.Err()
		}
	}
	// Persist mid-session model switch & newly attached hostIds onto chat_sessions so post-HITL
	// and post-Secret continuations keep the user's selected model and host scope.
	_ = m.store.UpdateChatSessionRuntimeMeta(ctx, sessionID, in.ProviderID, in.ModelID, hostIDs)

	var userMsgID string
	var retryAssistant *store.ChatMessageRecord
	retryID := strings.TrimSpace(in.RetryFromMessageID)
	if retryID != "" {
		if m.hasActiveRunForSession(sessionID) {
			return SendMessageAck{}, fmt.Errorf("%w: cannot retry message in session %s while a run is active", ErrSessionBusy, sessionID)
		}
		existingMsgs, lerr := m.store.ListChatMessages(ctx, sessionID, true)
		if lerr != nil {
			return SendMessageAck{}, lerr
		}
		for i := range existingMsgs {
			if existingMsgs[i].ID == retryID && existingMsgs[i].Role == "assistant" && !existingMsgs[i].Compacted {
				cp := existingMsgs[i]
				cp.PartsJSON = "[]"
				cp.PlainText = ""
				cp.ProviderID = in.ProviderID
				cp.ModelID = in.ModelID
				cp.LatencyMs = 0
				cp.TokenUsageJSON = "{}"
				if uerr := m.store.UpdateChatMessage(ctx, m.vault, cp); uerr != nil {
					return SendMessageAck{}, uerr
				}
				if _, terr := m.store.TruncateChatMessagesFromSeq(ctx, sessionID, cp.Seq, false); terr != nil {
					return SendMessageAck{}, terr
				}
				m.cleanupTruncatedEphemeralSecrets(sessionID, existingMsgs[:i], existingMsgs[i:])
				retryAssistant = &cp
				for j := i - 1; j >= 0; j-- {
					if existingMsgs[j].Role == "user" {
						userMsgID = existingMsgs[j].ID
						break
					}
				}
				break
			}
		}
	}

	cleanPrompt := m.scrubText(previewAirlock.LLMText)
	if retryAssistant == nil {
		// Tokenize literal secrets into session-scoped Option B semantic placeholders AFTER
		// session validation & busy checks (and skipped on retry) so failed/rejected calls
		// never leak unreferenced Airlock slots into RAM.
		var airlockRes vault.AirlockResult
		if m.vault != nil && retryID == "" {
			airlockRes = m.vault.TokenizePromptAirlockWithOptions(sessionID, prompt, airlockOpts)
			for _, h := range airlockRes.Hits {
				if h.Placeholder != "" {
					m.vault.AnnotateAirlockPlaceholder(sessionID, h.Placeholder, h.HostHint, h.Hint)
				}
			}
		} else {
			airlockRes = previewAirlock
		}
		persistPrompt := redactRawHostText(m.vault, m.scrubText(airlockRes.DisplayText))
		cleanPrompt = m.scrubText(airlockRes.LLMText)
		var persistAirlockHits []vault.AirlockHit
		if len(airlockRes.Hits) > 0 {
			persistAirlockHits = make([]vault.AirlockHit, len(airlockRes.Hits))
			for i, h := range airlockRes.Hits {
				persistAirlockHits[i] = vault.AirlockHit{
					Kind:       h.Kind,
					Confidence: h.Confidence,
					Hint:       h.Hint,
					Length:     h.Length,
					HostHint:   h.HostHint,
				}
			}
		}

		userParts := []UIMessagePart{{Type: "text", Text: persistPrompt, AirlockHits: persistAirlockHits}}
		userPartsJSON, _ := json.Marshal(m.scrubAny(userParts))
		refsJSON, _ := json.Marshal(cleanRefs)

		userMsg, err := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
			SessionID:       sessionID,
			Role:            "user",
			PartsJSON:       string(userPartsJSON),
			PlainText:       persistPrompt,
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
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return SendMessageAck{}, errors.New("agent manager is closed")
	}
	m.activeRunSeq++
	ar := &activeRun{
		id:         runID,
		sessionID:  sessionID,
		createdSeq: m.activeRunSeq,
		cancel:     cancel,
		done:       make(chan struct{}),
	}
	m.activeRuns[runID] = ar
	m.mu.Unlock()

	cleanInput := in
	cleanInput.Prompt = cleanPrompt
	cleanInput.ContextRefs = cleanRefs
	go m.executeRun(runCtx, ar, sessionID, userMsgID, hostIDs, cleanInput, retryAssistant)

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
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-ar.done:
	case <-timer.C:
	}
	return nil
}

func (m *Manager) executeRun(ctx context.Context, ar *activeRun, sessionID, userMsgID string, hostIDs []string, in SendMessageInput, existingAssistant *store.ChatMessageRecord) {
	defer func() {
		ar.cancel()
		m.mu.Lock()
		delete(m.activeRuns, ar.id)
		m.mu.Unlock()
		close(ar.done)
	}()

	// Serialize execution per session so concurrent SendMessage calls never interleave streaming turns.
	releaseSem, semErr := m.acquireSessionRunSem(ctx, sessionID)
	if semErr != nil {
		_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "aborted", "")
		if !m.isClosed() {
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				EventType:  "aborted",
				StopReason: "aborted",
			})
		}
		return
	}
	defer releaseSem()
	if m.isClosed() {
		_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "aborted", "")
		return
	}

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
			if errors.Is(err, context.Canceled) {
				_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "aborted", "")
				if !m.isClosed() {
					m.emit("agent:stream", StreamEvent{
						SessionID:  sessionID,
						RunID:      ar.id,
						EventType:  "aborted",
						StopReason: "aborted",
					})
				}
				return
			}
			cleanErr := m.scrubText(err.Error())
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "failed", cleanErr)
			if !m.isClosed() {
				m.emit("agent:stream", StreamEvent{
					SessionID:  sessionID,
					RunID:      ar.id,
					EventType:  "error",
					StopReason: "error",
					Error:      cleanErr,
				})
			}
			return
		}
	}

	m.emit("agent:stream", StreamEvent{
		SessionID: sessionID,
		RunID:     ar.id,
		MessageID: assistantMsg.ID,
		EventType: "start",
	})

	// Wave 29: Deterministic `/flow [optional hint]` trajectory distillation (ONLY slash command; 0 LLM tokens needed).
	if isFlowCmd, flowHint := parseFlowSlashCommand(in.Prompt); isFlowCmd {
		summaryText, cardData, ferr := m.handleFlowSlashCommand(ctx, sessionID, replyLocale, flowHint)
		var fParts []UIMessagePart
		if ferr != nil {
			cleanErr := m.scrubText(ferr.Error())
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "failed", cleanErr)
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "error",
				StopReason: "error",
				LatencyMs:  time.Since(start).Milliseconds(),
				Error:      cleanErr,
			})
			return
		}
		if cardData != nil {
			resPart := UIMessagePart{
				Type:       "tool-result",
				ToolCallID: "flow_distill_" + uuid.NewString()[:8],
				ToolName:   "flow_upsert",
				Status:     "ok",
				Result:     cardData,
				ReadOnly:   true,
			}
			fParts = append(fParts, resPart)
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &resPart,
			})
		}
		textPart := UIMessagePart{Type: "text", Text: summaryText}
		fParts = append(fParts, textPart)
		m.emit("agent:stream", StreamEvent{
			SessionID: sessionID,
			RunID:     ar.id,
			MessageID: assistantMsg.ID,
			EventType: "part",
			Part:      &textPart,
		})
		b, _ := json.Marshal(m.scrubAny(fParts))
		assistantMsg.PartsJSON = string(b)
		assistantMsg.PlainText = m.scrubText(summaryText)
		assistantMsg.LatencyMs = time.Since(start).Milliseconds()
		_ = m.store.UpdateChatMessage(context.Background(), m.vault, assistantMsg)
		_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "completed", "")
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "finish",
			StopReason: "stop",
			LatencyMs:  time.Since(start).Milliseconds(),
		})
		return
	}

	// P2: Deterministic `/init [optional target]` setup check (0 LLM tokens needed).
	if isInitCmd, initTarget := parseInitSlashCommand(in.Prompt); isInitCmd {
		summaryText, cardData, ierr := m.handleInitSlashCommand(ctx, replyLocale, initTarget)
		var iParts []UIMessagePart
		if ierr != nil {
			cleanErr := m.scrubText(ierr.Error())
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "failed", cleanErr)
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "error",
				StopReason: "error",
				LatencyMs:  time.Since(start).Milliseconds(),
				Error:      cleanErr,
			})
			return
		}
		if cardData != nil {
			resPart := UIMessagePart{
				Type:       "tool-result",
				ToolCallID: "init_check_" + uuid.NewString()[:8],
				ToolName:   "system_init_check",
				Status:     "ok",
				Result:     cardData,
				ReadOnly:   true,
			}
			iParts = append(iParts, resPart)
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &resPart,
			})
		}
		textPart := UIMessagePart{Type: "text", Text: summaryText}
		iParts = append(iParts, textPart)
		m.emit("agent:stream", StreamEvent{
			SessionID: sessionID,
			RunID:     ar.id,
			MessageID: assistantMsg.ID,
			EventType: "part",
			Part:      &textPart,
		})
		b, _ := json.Marshal(m.scrubAny(iParts))
		assistantMsg.PartsJSON = string(b)
		assistantMsg.PlainText = m.scrubText(summaryText)
		assistantMsg.LatencyMs = time.Since(start).Milliseconds()
		_ = m.store.UpdateChatMessage(context.Background(), m.vault, assistantMsg)
		_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "completed", "")
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "finish",
			StopReason: "stop",
			LatencyMs:  time.Since(start).Milliseconds(),
		})
		return
	}

	llmMsgs := m.buildLLMMessages(ctx, sessionID, replyLocale, in.ContextRefs)
	if in.Prompt != "" && len(llmMsgs) > 0 && llmMsgs[len(llmMsgs)-1].Role == "user" && !strings.Contains(llmMsgs[len(llmMsgs)-1].Content, in.Prompt) {
		curText := m.scrubText(in.Prompt)
		if idx := strings.Index(llmMsgs[len(llmMsgs)-1].Content, "\nAttached context references:\n"); idx >= 0 {
			llmMsgs[len(llmMsgs)-1].Content = curText + llmMsgs[len(llmMsgs)-1].Content[idx:]
		} else {
			llmMsgs[len(llmMsgs)-1].Content = curText
		}
	}
	var parts []UIMessagePart
	var textAccum strings.Builder
	var totalUsage TokenUsage

	usageSnapshot := func() *TokenUsage {
		if totalUsage.IsZero() {
			return nil
		}
		cp := totalUsage
		return &cp
	}

	persistParts := func(providerID, modelID string) {
		b, _ := json.Marshal(m.scrubPartsForPersistence(parts))
		assistantMsg.PartsJSON = string(b)
		assistantMsg.PlainText = m.scrubText(textAccum.String())
		assistantMsg.ProviderID = providerID
		assistantMsg.ModelID = modelID
		assistantMsg.LatencyMs = time.Since(start).Milliseconds()
		if !totalUsage.IsZero() {
			if ub, uerr := json.Marshal(totalUsage); uerr == nil {
				assistantMsg.TokenUsageJSON = string(ub)
			}
		}
		_ = m.store.UpdateChatMessage(context.Background(), m.vault, assistantMsg)
	}

	var finalProvider, finalModel string
	var runErr error
	var lastStopReason string
	truncated := false
	exhaustedToolRounds := false
	toolLoopBroken := false

	maxToolRounds := m.effectiveMaxToolRounds()
	loopGuard := NewToolLoopGuard()
	var roundToolMsgIndices [][]int
	for round := 0; maxToolRounds <= 0 || round < maxToolRounds; round++ {
		if ctx.Err() != nil {
			runErr = ctx.Err()
			break
		}
		if round >= longTurnCompactMinRound {
			compactOlderInTurnToolOutputs(
				llmMsgs,
				roundToolMsgIndices,
				longTurnCompactMinRound,
				longTurnKeepRecentRounds,
				longTurnOlderToolBudgetBytes,
			)
		}
		// Refresh settings & advertised tools before every turn (live capability revocation!)
		curCfg := m.currentSettings()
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
		if !turnRes.Usage.IsZero() {
			totalUsage.Add(turnRes.Usage)
		}
		if err != nil {
			runErr = err
			break
		}
		lastStopReason = turnRes.StopReason
		if turnRes.StopReason == "length" && hasMalformedToolCallArgs(turnRes.ToolCalls) {
			truncated = true
			break
		}

		if len(turnRes.ToolCalls) == 0 {
			if turnRes.StopReason == "length" {
				truncated = true
			}
			break
		}

		sanitizedToolCalls := make([]LLMToolCall, len(turnRes.ToolCalls))
		for i, tc := range turnRes.ToolCalls {
			stc := tc
			var rawArgs map[string]any
			if json.Unmarshal([]byte(tc.Arguments), &rawArgs) == nil && rawArgs != nil {
				cleanArgs := sanitizeToolCallArgs(m.vault, tc.Name, rawArgs)
				if b, err := json.Marshal(cleanArgs); err == nil {
					stc.Arguments = string(b)
				}
			} else {
				stc.Arguments = m.scrubText(tc.Arguments)
			}
			sanitizedToolCalls[i] = stc
		}

		llmMsgs = append(llmMsgs, LLMMessage{
			Role:      "assistant",
			Content:   turnRes.Text,
			ToolCalls: sanitizedToolCalls,
		})

		pausedForHITL := false
		pausedForSecret := false
		roundRecords := make([]ToolRoundRecord, 0, len(turnRes.ToolCalls))
		msgIndices := make([]int, 0, len(turnRes.ToolCalls))
		for i, tc := range turnRes.ToolCalls {
			var argsMap map[string]any
			_ = json.Unmarshal([]byte(tc.Arguments), &argsMap)
			argsMap = sanitizeToolCallArgs(m.vault, tc.Name, argsMap)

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

			if (canonicalToolName(tc.Name) == "vps_create_host" || canonicalToolName(tc.Name) == "vps_update_host") && toolErr == nil {
				parts[callIdx].Args = sanitizeToolCallArgs(m.vault, tc.Name, parts[callIdx].Args)
				if canonicalToolName(tc.Name) == "vps_create_host" {
					if resMap, ok := outcome.Result.(map[string]any); ok {
						if createdID := strings.TrimSpace(stringArg(resMap, "hostId")); createdID != "" {
							hostIDs = uniqueStrings(append(hostIDs, createdID))
							_ = m.store.UpdateChatSessionRuntimeMeta(ctx, sessionID, in.ProviderID, in.ModelID, hostIDs)
						}
					}
				}
				m.scrubSessionStoredCredentials(ctx, sessionID, userMsgID)
				for mi := range llmMsgs {
					llmMsgs[mi].Content = m.scrubText(llmMsgs[mi].Content)
					for ti := range llmMsgs[mi].ToolCalls {
						llmMsgs[mi].ToolCalls[ti].Arguments = m.scrubText(llmMsgs[mi].ToolCalls[ti].Arguments)
					}
				}
			}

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
				Status:     parts[callIdx].Status,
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

			if outcome.SecretPart != nil && outcome.PendingSecret != nil {
				parts = append(parts, *outcome.SecretPart)
				m.emit("agent:stream", StreamEvent{
					SessionID: sessionID,
					RunID:     ar.id,
					MessageID: assistantMsg.ID,
					EventType: "part",
					Part:      outcome.SecretPart,
				})
				m.emit("agent:secret_prompt", *outcome.PendingSecret)
				pausedForSecret = true
			}

			var resBytes []byte
			var toolResultContent string
			if canonicalToolName(tc.Name) == "flow_inspect" {
				resBytes, _ = json.Marshal(m.vault.ScrubSourceAny(resPayload))
				toolResultContent = boundToolResultForLLM(m.vault.ScrubSourceCode(string(resBytes)), maxLLMToolResultRunes)
			} else {
				resBytes, _ = json.Marshal(m.scrubAny(resPayload))
				toolResultContent = boundToolResultForLLM(m.scrubText(string(resBytes)), maxLLMToolResultRunes)
			}
			llmMsgs = append(llmMsgs, LLMMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    toolResultContent,
			})
			msgIndices = append(msgIndices, len(llmMsgs)-1)
			roundRecords = append(roundRecords, ToolRoundRecord{
				ToolName:   tc.Name,
				ArgsJSON:   sanitizedToolCalls[i].Arguments,
				ResultText: toolResultContent,
				IsError:    toolErr != nil,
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
				StopReason: "waiting_hitl",
				ProviderID: finalProvider,
				ModelID:    finalModel,
				LatencyMs:  time.Since(start).Milliseconds(),
				Usage:      usageSnapshot(),
			})
			return
		}
		if pausedForSecret {
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "awaiting_secret_input", "")
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "finish",
				StopReason: "awaiting_secret_input",
				ProviderID: finalProvider,
				ModelID:    finalModel,
				LatencyMs:  time.Since(start).Milliseconds(),
				Usage:      usageSnapshot(),
			})
			return
		}
		roundToolMsgIndices = append(roundToolMsgIndices, msgIndices)
		decision := loopGuard.RecordRound(roundRecords)
		if decision.Action == LoopGuardHardBreak {
			toolLoopBroken = true
			m.logEvent("warn", "agent.loop_guard", fmt.Sprintf("Tool loop guard tripped (%s) at round %d; pausing with wrap-up", decision.Reason, round+1), nil)
			break
		}
		if maxToolRounds > 0 && round == maxToolRounds-1 {
			exhaustedToolRounds = true
			break
		}
		if decision.Action == LoopGuardSoftNudge && decision.Hint != "" && len(msgIndices) > 0 {
			lastIdx := msgIndices[len(msgIndices)-1]
			llmMsgs[lastIdx].Content = llmMsgs[lastIdx].Content + "\n\n" + decision.Hint
			m.logEvent("warn", "agent.loop_guard", fmt.Sprintf("Tool loop guard soft nudge (%s) at round %d", decision.Reason, round+1), nil)
		}
	}

	if runErr == nil && (exhaustedToolRounds || toolLoopBroken) {
		if ctx.Err() != nil {
			runErr = ctx.Err()
		} else {
			curCfg := m.currentSettings()
			if len(roundToolMsgIndices) >= longTurnCompactMinRound {
				compactOlderInTurnToolOutputs(
					llmMsgs,
					roundToolMsgIndices,
					longTurnCompactMinRound,
					longTurnKeepRecentRounds,
					longTurnOlderToolBudgetBytes,
				)
			}
			wrapPrompt := maxToolRoundsWrapUpPrompt
			if toolLoopBroken {
				wrapPrompt = toolLoopWrapUpPrompt
			}
			wrapUpMsgs := append(append([]LLMMessage(nil), llmMsgs...), LLMMessage{
				Role:    "user",
				Content: wrapPrompt,
			})
			var reasoningPartIdx = -1
			var textPartIdx = -1
			wrapRes, wrapErr := m.llm.StreamWithFailover(
				ctx,
				curCfg,
				in.ProviderID,
				in.ModelID,
				scenario,
				wrapUpMsgs,
				nil,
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
			if wrapRes.ProviderID != "" {
				finalProvider = wrapRes.ProviderID
				finalModel = wrapRes.ModelID
			}
			if !wrapRes.Usage.IsZero() {
				totalUsage.Add(wrapRes.Usage)
			}
			if wrapErr != nil && errors.Is(wrapErr, context.Canceled) {
				runErr = wrapErr
			} else {
				truncated = true
				if toolLoopBroken {
					lastStopReason = StopReasonToolLoop
				} else if wrapRes.StopReason == "length" {
					lastStopReason = "length"
				} else {
					lastStopReason = "max_tool_rounds"
				}
			}
		}
	}

	if runErr != nil {
		if errors.Is(runErr, context.Canceled) {
			if existingAssistant == nil && strings.TrimSpace(textAccum.String()) == "" && len(parts) == 0 {
				cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = m.store.DeleteChatMessage(cleanCtx, assistantMsg.ID)
				cleanCancel()
			} else {
				persistParts(finalProvider, finalModel)
			}
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "aborted", "")
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "aborted",
				StopReason: "aborted",
				ProviderID: finalProvider,
				ModelID:    finalModel,
				LatencyMs:  time.Since(start).Milliseconds(),
				Usage:      usageSnapshot(),
			})
			return
		}
		persistParts(finalProvider, finalModel)
		cleanErr := m.scrubText(runErr.Error())
		_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "failed", cleanErr)
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "error",
			StopReason: "error",
			ProviderID: finalProvider,
			ModelID:    finalModel,
			LatencyMs:  time.Since(start).Milliseconds(),
			Usage:      usageSnapshot(),
			Error:      cleanErr,
		})
		return
	}

	persistParts(finalProvider, finalModel)
	finalStopReason := "stop"
	switch {
	case toolLoopBroken:
		finalStopReason = StopReasonToolLoop
		truncated = true
	case truncated && lastStopReason == "length":
		finalStopReason = "length"
	case exhaustedToolRounds:
		finalStopReason = "max_tool_rounds"
		truncated = true
	}

	_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "completed", "")
	m.emit("agent:stream", StreamEvent{
		SessionID:  sessionID,
		RunID:      ar.id,
		MessageID:  assistantMsg.ID,
		EventType:  "finish",
		StopReason: finalStopReason,
		Truncated:  truncated,
		ProviderID: finalProvider,
		ModelID:    finalModel,
		LatencyMs:  time.Since(start).Milliseconds(),
		Usage:      usageSnapshot(),
	})
}

func parseInitSlashCommand(prompt string) (isInitCmd bool, target string) {
	trimmed := strings.TrimSpace(prompt)
	if strings.EqualFold(trimmed, "/init") {
		return true, ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "/init ") || strings.HasPrefix(lower, "/init\t") || strings.HasPrefix(lower, "/init\n") {
		return true, strings.TrimSpace(trimmed[len("/init"):])
	}
	return false, ""
}

type initStatusSummaryView struct {
	LLMReady     bool   `json:"llmReady"`
	LLMProvider  string `json:"llmProvider"`
	PendingCount int    `json:"pendingCount"`
	ExpiredCount int    `json:"expiredCount"`
	Items        []struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		NameEn       string `json:"nameEn"`
		Builtin      bool   `json:"builtin"`
		Status       string `json:"status"`
		AccountLabel string `json:"accountLabel"`
		ExpiringSoon bool   `json:"expiringSoon"`
	} `json:"items"`
	ProbePanel struct {
		Configured    bool   `json:"configured"`
		ActiveBackend string `json:"activeBackend"`
		TargetLabel   string `json:"targetLabel"`
		EligibleHosts []struct {
			HostID string `json:"hostId"`
			Name   string `json:"name"`
		} `json:"eligibleHosts"`
		ExcludedHosts []struct {
			HostID string `json:"hostId"`
			Name   string `json:"name"`
		} `json:"excludedHosts"`
	} `json:"probePanel"`
}

func (m *Manager) handleInitSlashCommand(
	ctx context.Context,
	replyLocale string,
	target string,
) (summaryText string, cardData any, err error) {
	isZh := strings.HasPrefix(strings.ToLower(strings.TrimSpace(replyLocale)), "zh")
	var raw any
	if m.initStatusPort != nil {
		raw, err = m.initStatusPort.GetSetupInboxStatus(ctx)
		if err != nil {
			return "", nil, err
		}
	} else {
		raw = buildFallbackInitStatus(ctx, m.cfg, m.store, m.vault)
	}

	cardData = enrichInitStatusWithTarget(raw, target)
	b, _ := json.Marshal(raw)
	var view initStatusSummaryView
	_ = json.Unmarshal(b, &view)

	if !view.LLMReady {
		if isZh {
			return "当前尚未配置 **AI 模型 API**（前置条件）。\n\n请先前往「设置 → AI 助手」配置并启用你的大模型提供商与 API Key，完成后再执行 `/init` 或点击顶栏消息栏配置外部服务。", cardData, nil
		}
		return "**AI Model API** is not configured yet (prerequisite).\n\nOpen **Settings -> AI Assistant** to configure an enabled provider and API key first, then run `/init` again to set up external services.", cardData, nil
	}

	var sb strings.Builder
	if isZh {
		fmt.Fprintf(&sb, "外部服务与探针面板初始化检查完成（待配置 %d 项", view.PendingCount)
		if view.ExpiredCount > 0 {
			fmt.Fprintf(&sb, "，其中密钥失效 %d 项", view.ExpiredCount)
		}
		sb.WriteString("）：\n\n")
		for _, it := range view.Items {
			label := it.Name
			if label == "" {
				label = it.ID
			}
			statusZh := map[string]string{
				"ready":        "已就绪",
				"partial":      "部分权限",
				"expired":      "密钥失效（需更新）",
				"unreachable":  "暂不可达",
				"unconfigured": "待配置",
			}[it.Status]
			if statusZh == "" {
				statusZh = it.Status
			}
			fmt.Fprintf(&sb, "- **%s** (`%s`)：%s", label, it.ID, statusZh)
			if it.AccountLabel != "" {
				fmt.Fprintf(&sb, " · %s", it.AccountLabel)
			}
			if it.ExpiringSoon {
				sb.WriteString(" · 即将到期")
			}
			sb.WriteByte('\n')
		}
		if view.ProbePanel.Configured {
			tl := view.ProbePanel.TargetLabel
			if tl == "" {
				tl = view.ProbePanel.ActiveBackend
			}
			fmt.Fprintf(&sb, "- **探针面板**：已部署（%s）\n", tl)
		} else {
			fmt.Fprintf(&sb, "- **探针面板**：未部署（达标公网主机 %d 台，已自动排除 NAT/低配主机 %d 台）\n",
				len(view.ProbePanel.EligibleHosts), len(view.ProbePanel.ExcludedHosts))
		}
		if cleanTarget := strings.TrimSpace(target); cleanTarget != "" {
			fmt.Fprintf(&sb, "\n已聚焦目标 `%s`，点击上方卡片对应按钮即可在右侧滑出配置向导。", cleanTarget)
		} else {
			sb.WriteString("\n点击上方清单卡片中的按钮，即可在右侧打开专用配置向导完成配置。")
		}
	} else {
		fmt.Fprintf(&sb, "External services & Probe Panel setup check complete (%d pending", view.PendingCount)
		if view.ExpiredCount > 0 {
			fmt.Fprintf(&sb, ", %d expired", view.ExpiredCount)
		}
		sb.WriteString("):\n\n")
		for _, it := range view.Items {
			label := it.NameEn
			if label == "" {
				label = it.Name
			}
			if label == "" {
				label = it.ID
			}
			fmt.Fprintf(&sb, "- **%s** (`%s`): %s", label, it.ID, it.Status)
			if it.AccountLabel != "" {
				fmt.Fprintf(&sb, " · %s", it.AccountLabel)
			}
			if it.ExpiringSoon {
				sb.WriteString(" · expiring soon")
			}
			sb.WriteByte('\n')
		}
		if view.ProbePanel.Configured {
			tl := view.ProbePanel.TargetLabel
			if tl == "" {
				tl = view.ProbePanel.ActiveBackend
			}
			fmt.Fprintf(&sb, "- **Probe Panel**: configured (%s)\n", tl)
		} else {
			fmt.Fprintf(&sb, "- **Probe Panel**: not deployed (%d eligible public-IP host(s), %d NAT/low-spec host(s) excluded)\n",
				len(view.ProbePanel.EligibleHosts), len(view.ProbePanel.ExcludedHosts))
		}
		if cleanTarget := strings.TrimSpace(target); cleanTarget != "" {
			fmt.Fprintf(&sb, "\nFocused on `%s` — click the matching action button on the card above to open the setup drawer.", cleanTarget)
		} else {
			sb.WriteString("\nUse the action buttons in the card above to open the guided setup drawer.")
		}
	}
	return sb.String(), cardData, nil
}

func buildSetupSessionContextPrompt(setupKey string) string {
	clean := strings.TrimSpace(setupKey)
	parts := strings.SplitN(clean, ":", 3)
	targetKind := ""
	targetID := ""
	if len(parts) == 3 && parts[0] == "setup" {
		targetKind = parts[1]
		targetID = parts[2]
	}
	if targetKind == "probe_panel" {
		return "Dedicated Setup Session Context (" + clean + "): You are guiding the user to deploy or migrate the RouteHelm Probe Panel. STRICT HARD GUARD: NEVER recommend or deploy onto NAT hosts (networkMode==\"nat\") or low-spec hosts (<512MB RAM or <1.5GB free disk). Only recommend Cloudflare Workers (if Cloudflare token has Workers/D1 scopes) or eligible public-IP hosts (>=512MB RAM, >=1.5GB free disk). Never ask for raw plaintext API keys in chat — direct the user to the inline setup card or Vault card."
	}
	if targetKind == "connector" && targetID != "" {
		return fmt.Sprintf("Dedicated Setup Session Context (%s): You are guiding the user to configure, rotate, or troubleshoot the %q external API connector. ZERO-TRUST RULE: NEVER ask the user to paste raw plaintext API keys directly in plain chat text — instruct them to paste into the inline setup card (local Vault-only encryption) or inline Vault card. Call read_skill(%q) if they ask about required scopes, auth header quirks, or endpoints, and use system_init_check for live setup status.", clean, targetID, targetID)
	}
	return "Dedicated Setup Session Context (" + clean + "): Guide the user through configuring this external service. NEVER ask for raw plaintext API keys in plain chat; use the inline setup card or Vault card."
}
