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
)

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
	title := fmt.Sprintf("Scheduled Log Report · %s", workflowID)
	unread := true
	pinned := false
	if strings.Contains(low, "error") || strings.Contains(low, "fatal") || strings.Contains(low, "panic") || strings.Contains(low, "timeout") || strings.Contains(low, "refused") {
		severity = "high"
		title = fmt.Sprintf("Scheduled Log Alert · %s", workflowID)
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

	turnRes, err := m.llm.StreamWithFailover(ctx, curCfg, providerID, modelID, "patrol", msgs, nil, nil, nil)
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
	sessTitle := fmt.Sprintf("Assisted Recovery · %s (%s)", req.WorkflowName, hostName)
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
	summary := fmt.Sprintf("Assisted recovery on %s (%s): %s", hostName, req.WorkflowNodeID, m.scrubText(req.ErrorSummary))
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
			Text: fmt.Sprintf("Workflow `%s` paused at `%s` on `%s` for approval: %s", req.WorkflowName, req.WorkflowNodeID, hostName, m.scrubText(req.ErrorSummary)),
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

var workflowAIStepReadOnlyTools = map[string]bool{
	"vps_facts_read": true,
	"logs_search":    true,
	"read_skill":     true,
	"workflow_list":  true,
	"updater_check":  true,
}

// RunWorkflowAIStep executes a bounded, read-only-tool-constrained LLM diagnosis/tuning step
// inside a workflow `ai.step` node, scrubbing all inputs/outputs via Vault.
func (m *Manager) RunWorkflowAIStep(ctx context.Context, req WorkflowAIStepRequest) (WorkflowAIStepResult, error) {
	if m == nil || m.llm == nil || m.cfg == nil {
		return WorkflowAIStepResult{}, errors.New("agent manager unavailable")
	}
	curCfg := m.cfg.Get()
	maxSteps := req.MaxToolSteps
	if maxSteps <= 0 {
		maxSteps = 3
	}
	if maxSteps > 6 {
		maxSteps = 6
	}

	// Intersect caller's allowedTools with strict read-only allowlist so ai.step can NEVER run mutating tools directly.
	allowMap := make(map[string]bool)
	for _, t := range req.AllowedTools {
		clean := strings.TrimSpace(t)
		if workflowAIStepReadOnlyTools[clean] {
			allowMap[clean] = true
		}
	}
	var tools []LLMToolDef
	if len(allowMap) > 0 && m.caps != nil {
		for _, td := range m.caps.ToolDefinitions(curCfg) {
			if allowMap[td.Name] {
				tools = append(tools, td)
			}
		}
	}

	sysPrompt := "You are RouteHelm Controlled Workflow AI Step. Analyze upstream workflow outputs, diagnose failures, or produce concise tuning advice. Follow zero-trust security: never output plaintext secrets."
	if hint := strings.TrimSpace(req.JSONSchemaHint); hint != "" {
		sysPrompt += " Include a valid JSON object matching this hint: " + m.scrubText(hint)
	}
	userText := m.scrubText(strings.TrimSpace(req.Prompt))
	if userText == "" {
		userText = "Analyze the workflow context and provide a concise summary and next action."
	}
	if len(req.ContextData) > 0 {
		if ctxBytes, err := json.Marshal(m.scrubAny(req.ContextData)); err == nil {
			userText += "\n\nWorkflow context (scrubbed JSON):\n" + truncateRunes(m.scrubText(string(ctxBytes)), 6000)
		}
	}

	msgs := []LLMMessage{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: userText},
	}

	var finalText, usedModel, usedProvider string
	toolStepsUsed := 0
	for step := 0; step <= maxSteps; step++ {
		turnTools := tools
		if step == maxSteps {
			turnTools = nil
		}
		turnRes, err := m.llm.StreamWithFailover(ctx, curCfg, req.ProviderID, req.ModelID, "patrol", msgs, turnTools, nil, nil)
		if err != nil {
			return WorkflowAIStepResult{}, fmt.Errorf("workflow ai.step failed: %s", m.scrubText(err.Error()))
		}
		usedModel = turnRes.ModelID
		usedProvider = turnRes.ProviderID
		finalText = m.scrubText(strings.TrimSpace(turnRes.Text))

		if len(turnRes.ToolCalls) == 0 || step == maxSteps || m.caps == nil {
			break
		}
		msgs = append(msgs, LLMMessage{
			Role:      "assistant",
			Content:   finalText,
			ToolCalls: turnRes.ToolCalls,
		})
		for _, tc := range turnRes.ToolCalls {
			toolStepsUsed++
			if !allowMap[tc.Name] {
				msgs = append(msgs, LLMMessage{
					Role:       "tool",
					ToolCallID: tc.ID,
					Content:    `{"error":"tool not in read-only allowlist for workflow ai.step"}`,
				})
				continue
			}
			outcome, terr := m.caps.ExecuteTool(ctx, "wf_"+req.RunID, req.RunID, nil, tc)
			var payload any
			if terr != nil {
				payload = map[string]any{"error": m.scrubText(terr.Error())}
			} else {
				payload = outcome.Result
			}
			b, _ := json.Marshal(m.scrubAny(payload))
			msgs = append(msgs, LLMMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    boundToolResultForLLM(m.scrubText(string(b)), maxLLMToolResultRunes),
			})
		}
	}

	res := WorkflowAIStepResult{
		Text:          finalText,
		Summary:       truncateRunes(finalText, 320),
		ModelID:       usedModel,
		ProviderID:    usedProvider,
		ToolStepsUsed: toolStepsUsed,
	}
	// Best-effort JSON extraction for structured output / suggestedPatch
	raw := finalText
	if start := strings.IndexByte(raw, '{'); start >= 0 {
		if end := strings.LastIndexByte(raw, '}'); end > start {
			var parsed map[string]any
			if json.Unmarshal([]byte(raw[start:end+1]), &parsed) == nil {
				if sc, ok := m.scrubAny(parsed).(map[string]any); ok {
					parsed = sc
				}
				res.JSON = parsed
				if sum, ok := parsed["summary"].(string); ok && strings.TrimSpace(sum) != "" {
					res.Summary = m.scrubText(strings.TrimSpace(sum))
				}
				if patch, ok := parsed["suggestedPatch"].(map[string]any); ok {
					res.SuggestedPatch = patch
				}
			}
		}
	}
	return res, nil
}
