package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

// FlowAgentUpsertRequest is the structured L0 local draft upsert contract for flow_upsert.
type FlowAgentUpsertRequest struct {
	Slug        string            `json:"slug"`
	Name        string            `json:"name,omitempty"`
	Description string            `json:"description,omitempty"`
	FlowYAML    string            `json:"flowYaml,omitempty"`
	Files       map[string]string `json:"files,omitempty"`       // relative path (scripts/**, files/**) -> UTF-8 content
	DeleteFiles []string          `json:"deleteFiles,omitempty"` // relative paths to remove
	RecordUndo  bool              `json:"recordUndo"`
}

// FlowAgentRunRequest is the structured execution request for flow_run / TrustAndRunFlow.
type FlowAgentRunRequest struct {
	Slug            string         `json:"slug"`
	HostIDs         []string       `json:"hostIds,omitempty"`
	Params          map[string]any `json:"params,omitempty"`
	OnlyStepID      string         `json:"onlyStepId,omitempty"`
	StartFromStepID string         `json:"startFromStepId,omitempty"`
	RetryRunID      string         `json:"retryRunId,omitempty"`
	CanaryFirst     bool           `json:"canaryFirst,omitempty"`
	TrustCodeDigest string         `json:"trustCodeDigest,omitempty"`
	TriggerSource   string         `json:"triggerSource,omitempty"`
}

// FlowTrajectoryStep represents one verified succeeded tool invocation extracted for /flow distillation.
type FlowTrajectoryStep struct {
	ToolName string         `json:"toolName"`
	HostID   string         `json:"hostId,omitempty"`
	Command  string         `json:"command,omitempty"`
	Args     map[string]any `json:"args,omitempty"`
	Summary  string         `json:"summary,omitempty"`
}

// FlowDistillRequest carries succeeded session tool steps to distill into a Flow v2 draft folder.
type FlowDistillRequest struct {
	SessionID string               `json:"sessionId"`
	Slug      string               `json:"slug,omitempty"`
	Name      string               `json:"name,omitempty"`
	Hint      string               `json:"hint,omitempty"`
	Locale    string               `json:"locale,omitempty"`
	Steps     []FlowTrajectoryStep `json:"steps"`
}

// FlowAgentPort decouples internal/agent from internal/flow & internal/app without circular imports.
// Implemented by internal/app/flow_adapters.go and wired via Manager.SetFlowAgentPort.
type FlowAgentPort interface {
	ListFlows(ctx context.Context) ([]map[string]any, error)
	InspectFlow(ctx context.Context, slug string, includeFiles bool) (map[string]any, error)
	UpsertFlow(ctx context.Context, req FlowAgentUpsertRequest) (map[string]any, error)
	UndoLastFlowChange(ctx context.Context, slug string) (map[string]any, error)
	GetTrustDiff(ctx context.Context, slug string) (map[string]any, error)
	RunFlow(ctx context.Context, req FlowAgentRunRequest) (map[string]any, error)
	TrustAndRunFlow(ctx context.Context, req FlowAgentRunRequest) (map[string]any, error)
	ListRuns(ctx context.Context, slug string, limit int) ([]map[string]any, error)
	GetRunDetail(ctx context.Context, runID string) (map[string]any, error)
	DistillFromTrajectory(ctx context.Context, req FlowDistillRequest) (map[string]any, error)
}

var (
	reFlowV2Slug       = regexp.MustCompile(`^[a-z0-9_][a-z0-9_-]{0,63}$`)
	rePlaintextPrivKey = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[ \t]*\r?\n[A-Za-z0-9+/=]`)
	rePlaintextSecret  = regexp.MustCompile(`(?i)\b(?:sk-[a-z0-9_-]{20,}|ghp_[a-z0-9]{20,}|AKIA[0-9A-Z]{16})\b`)
)

// SetFlowAgentPort registers the Wave 29 Flow v2 adapter on Manager and CapabilityRegistry.
func (m *Manager) SetFlowAgentPort(p FlowAgentPort) {
	m.mu.Lock()
	m.flowAgentPort = p
	if m.caps != nil {
		m.caps.flowAgentPort = p
	}
	m.mu.Unlock()
}

func (r *CapabilityRegistry) appendFlowV2ToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	if caps.WorkflowEdit || caps.WorkflowDispatch {
		defs = append(defs,
			LLMToolDef{
				Name:        "flow_list",
				Description: "List all Flow v2 folders (<DataDir>/flows/<slug>) with step count, readOnly flag, codeDigest, declared effects, and trust status.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			LLMToolDef{
				Name:        "flow_inspect",
				Description: "Read complete flow.yaml and all sandboxed script/template files in <DataDir>/flows/<slug>/ (scrubbed via Vault; use to inspect imported or custom flows).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"slug":         map[string]any{"type": "string"},
						"includeFiles": map[string]any{"type": "boolean"},
					},
					"required": []string{"slug"},
				},
			},
			LLMToolDef{
				Name:        "flow_runs_read",
				Description: "Read Flow v2 run history by slug or detailed step outputs/logs for a runId (L0 read-only).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"slug":  map[string]any{"type": "string"},
						"runId": map[string]any{"type": "string"},
						"limit": map[string]any{"type": "integer"},
					},
				},
			},
		)
	}
	if caps.WorkflowEdit {
		defs = append(defs, LLMToolDef{
			Name:        "flow_upsert",
			Description: "Create or update a local Flow v2 draft folder (<DataDir>/flows/<slug>/flow.yaml + scripts/** + files/**). L0 local draft with automatic .rh-undo/ snapshot; strictly blocks path traversal and plaintext secrets (use vault:// refs only).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug":        map[string]any{"type": "string"},
					"name":        map[string]any{"type": "string"},
					"description": map[string]any{"type": "string"},
					"flowYaml":    map[string]any{"type": "string"},
					"files":       map[string]any{"type": "object"},
					"deleteFiles": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"undo":        map[string]any{"type": "boolean"},
				},
				"required": []string{"slug"},
			},
		})
	}
	if caps.WorkflowDispatch {
		defs = append(defs, LLMToolDef{
			Name:        "flow_run",
			Description: "Run Flow v2 slug. Read-only or trusted codeDigest runs immediately (L0); untrusted write flows return an L2 line-level Diff approval card.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug":            map[string]any{"type": "string"},
					"hostIds":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"params":          map[string]any{"type": "object"},
					"onlyStepId":      map[string]any{"type": "string"},
					"startFromStepId": map[string]any{"type": "string"},
					"retryRunId":      map[string]any{"type": "string"},
					"canaryFirst":     map[string]any{"type": "boolean"},
				},
				"required": []string{"slug"},
			},
		})
	}
	return defs
}

func validateFlowRelPathAgent(rel string) (string, error) {
	raw := strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "", errors.New("INVALID_ARGS: empty or invalid file path")
	}
	if strings.HasPrefix(raw, "/") || strings.ContainsRune(raw, ':') {
		return "", fmt.Errorf("INVALID_ARGS: PATH_ESCAPE — absolute or drive/ADS path %q rejected", rel)
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains("/"+cleaned+"/", "/../") {
		return "", fmt.Errorf("INVALID_ARGS: PATH_ESCAPE — traversal in %q rejected", rel)
	}
	if cleaned == ".rh-undo" || strings.HasPrefix(cleaned, ".rh-undo/") {
		return "", fmt.Errorf("INVALID_ARGS: PATH_ESCAPE — protected path %q rejected", rel)
	}
	if cleaned != "flow.yaml" && !strings.HasPrefix(cleaned, "scripts/") && !strings.HasPrefix(cleaned, "files/") {
		return "", fmt.Errorf("INVALID_ARGS: PATH_ESCAPE — only flow.yaml, scripts/**, and files/** may be written (got %q)", cleaned)
	}
	return cleaned, nil
}

func containsForbiddenFlowPlaintextSecret(v *vault.Vault, content string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	if rePlaintextPrivKey.MatchString(content) || rePlaintextSecret.MatchString(content) {
		return true
	}
	return v.ScrubSourceCode(content) != content
}

func (r *CapabilityRegistry) execFlowList(ctx context.Context, start time.Time) (toolExecOutcome, error) {
	if r.flowAgentPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New("flow v2 port unavailable")
	}
	items, err := r.flowAgentPort.ListFlows(ctx)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.scrubAny(map[string]any{"count": len(items), "flows": items}),
		DurationMs: time.Since(start).Milliseconds(),
		ReadOnly:   true,
	}, nil
}

func (r *CapabilityRegistry) execFlowInspect(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.flowAgentPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New("flow v2 port unavailable")
	}
	slug := strings.TrimSpace(nonEmptyStr(stringArg(args, "slug"), stringArg(args, "id")))
	if !reFlowV2Slug.MatchString(slug) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, fmt.Errorf("INVALID_ARGS: invalid flow slug %q", slug)
	}
	includeFiles := true
	if _, exists := args["includeFiles"]; exists {
		includeFiles = boolArg(args, "includeFiles")
	}
	detail, err := r.flowAgentPort.InspectFlow(ctx, slug, includeFiles)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.vault.ScrubSourceAny(detail),
		DurationMs: time.Since(start).Milliseconds(),
		ReadOnly:   true,
	}, nil
}

func (r *CapabilityRegistry) execFlowUpsert(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.flowAgentPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("flow v2 port unavailable")
	}
	slug := strings.TrimSpace(nonEmptyStr(stringArg(args, "slug"), stringArg(args, "id")))
	if !reFlowV2Slug.MatchString(slug) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: invalid flow slug %q", slug)
	}

	if boolArg(args, "undo") {
		undone, err := r.flowAgentPort.UndoLastFlowChange(ctx, slug)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		if r.emitFn != nil {
			r.emitFn("flow:updated", map[string]any{"slug": slug, "action": "undo"})
		}
		return toolExecOutcome{
			Result:     r.vault.ScrubSourceAny(undone),
			DurationMs: time.Since(start).Milliseconds(),
			ReadOnly:   true,
		}, nil
	}

	flowYAML := stringArg(args, "flowYaml")
	if flowYAML != "" && containsForbiddenFlowPlaintextSecret(r.vault, flowYAML) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — flow.yaml must not contain plaintext secrets; use vault:// refs or $RH_SECRETS_FILE")
	}

	cleanFiles := make(map[string]string)
	if rawFiles, ok := args["files"].(map[string]any); ok {
		for k, v := range rawFiles {
			cleanRel, perr := validateFlowRelPathAgent(k)
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, perr
			}
			content := fmt.Sprint(v)
			if containsForbiddenFlowPlaintextSecret(r.vault, content) {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — file %q must not contain plaintext secrets", cleanRel)
			}
			cleanFiles[cleanRel] = content
		}
	}

	var cleanDeletes []string
	for _, delPath := range stringSliceArg(args, "deleteFiles") {
		cleanRel, perr := validateFlowRelPathAgent(delPath)
		if perr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, perr
		}
		if cleanRel == "flow.yaml" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: cannot delete flow.yaml")
		}
		cleanDeletes = append(cleanDeletes, cleanRel)
	}

	if flowYAML == "" && len(cleanFiles) == 0 && len(cleanDeletes) == 0 && stringArg(args, "name") == "" && stringArg(args, "description") == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: flow_upsert requires flowYaml, files, deleteFiles, name, or description")
	}

	req := FlowAgentUpsertRequest{
		Slug:        slug,
		Name:        strings.TrimSpace(stringArg(args, "name")),
		Description: strings.TrimSpace(stringArg(args, "description")),
		FlowYAML:    flowYAML,
		Files:       cleanFiles,
		DeleteFiles: cleanDeletes,
		RecordUndo:  true,
	}
	res, err := r.flowAgentPort.UpsertFlow(ctx, req)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	if r.emitFn != nil {
		r.emitFn("flow:updated", map[string]any{"slug": slug, "action": "upsert"})
	}
	return toolExecOutcome{
		Result:     r.scrubAny(res),
		DurationMs: time.Since(start).Milliseconds(),
		ReadOnly:   true, // L0 local draft write with automatic .rh-undo/ snapshot (does not touch remote hosts)
	}, nil
}

func (r *CapabilityRegistry) execFlowRun(
	ctx context.Context,
	sessionID, runID string,
	sessionHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.flowAgentPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("flow v2 port unavailable")
	}
	slug := strings.TrimSpace(nonEmptyStr(stringArg(args, "slug"), stringArg(args, "id")))
	if !reFlowV2Slug.MatchString(slug) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: invalid flow slug %q", slug)
	}

	hostIDs := stringSliceArg(args, "hostIds")
	if len(hostIDs) == 0 && len(sessionHostIDs) > 0 {
		hostIDs = append([]string(nil), sessionHostIDs...)
	}
	params, _ := args["params"].(map[string]any)

	req := FlowAgentRunRequest{
		Slug:            slug,
		HostIDs:         hostIDs,
		Params:          params,
		OnlyStepID:      strings.TrimSpace(stringArg(args, "onlyStepId")),
		StartFromStepID: strings.TrimSpace(stringArg(args, "startFromStepId")),
		RetryRunID:      strings.TrimSpace(stringArg(args, "retryRunId")),
		CanaryFirst:     boolArg(args, "canaryFirst"),
		TriggerSource:   "agent",
	}

	// Check pure code-digest trust status first: read-only OR trusted codeDigest executes directly (L0)!
	trustDiff, err := r.flowAgentPort.GetTrustDiff(ctx, slug)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	isReadOnly := boolArg(trustDiff, "readOnly")
	isTrusted := boolArg(trustDiff, "trusted")
	codeDigest := strings.TrimSpace(nonEmptyStr(stringArg(trustDiff, "newDigest"), stringArg(trustDiff, "codeDigest")))

	if isReadOnly || isTrusted {
		runRes, rerr := r.flowAgentPort.RunFlow(ctx, req)
		if rerr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(rerr.Error()))
		}
		return toolExecOutcome{
			Result:     r.scrubAny(runRes),
			DurationMs: time.Since(start).Milliseconds(),
			ReadOnly:   isReadOnly,
		}, nil
	}

	// Untrusted mutating flow -> L2 Hard Red Line (line-level Diff approval card in EVERY autonomy mode!)
	approvalID := "hitl_" + uuid.NewString()[:12]
	summary := fmt.Sprintf("信任并运行流程 %s (codeDigest: %s)", slug, shortDigest(codeDigest))
	if s := strings.TrimSpace(stringArg(trustDiff, "summary")); s != "" {
		summary = fmt.Sprintf("信任并运行流程 %s — %s", slug, s)
	}
	req.TrustCodeDigest = codeDigest
	payloadBytes, _ := json.Marshal(map[string]any{
		"slug":          slug,
		"runRequest":    req,
		"trustDiff":     r.scrubAny(trustDiff),
		"riskTier":      RiskTierL2,
		"riskReason":    "untrusted_write_flow",
	})
	expiresAt := time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339)
	if r.store != nil {
		_, _ = r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
			ID:          approvalID,
			RunID:       runID,
			SessionID:   sessionID,
			Kind:        "flow_run",
			Status:      "pending",
			Summary:     summary,
			PayloadJSON: string(payloadBytes),
			ExpiresAt:   expiresAt,
		})
	}
	scrubbedDiff, _ := r.scrubAny(trustDiff).(map[string]any)
	hitl := &HITLState{
		ApprovalID:    approvalID,
		RunID:         runID,
		SessionID:     sessionID,
		Kind:          "flow_run",
		Status:        "pending",
		Summary:       summary,
		RiskTier:      RiskTierL2,
		HostIDs:       hostIDs,
		WorkflowID:    slug,
		FlowSlug:      slug,
		FlowTrustDiff: scrubbedDiff,
	}
	part := &UIMessagePart{
		Type:           "approval-request",
		ApprovalID:     approvalID,
		ApprovalKind:   "flow_run",
		Summary:        summary,
		Risk:           "high",
		RiskTier:       RiskTierL2,
		ApprovalStatus: "pending",
		HostIDs:        hostIDs,
		WorkflowID:     slug,
		FlowSlug:       slug,
		FlowTrustDiff:  scrubbedDiff,
	}
	return toolExecOutcome{
		Result: map[string]any{
			"status":        "waiting_hitl",
			"approvalId":    approvalID,
			"slug":          slug,
			"riskTier":      RiskTierL2,
			"trustRequired": true,
			"trustDiff":     scrubbedDiff,
		},
		ApprovalPart: part,
		PendingHITL:  hitl,
		DurationMs:   time.Since(start).Milliseconds(),
		ReadOnly:     false,
	}, nil
}

func (r *CapabilityRegistry) execFlowRunsRead(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.flowAgentPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New("flow v2 port unavailable")
	}
	if runID := strings.TrimSpace(stringArg(args, "runId")); runID != "" {
		detail, err := r.flowAgentPort.GetRunDetail(ctx, runID)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
		}
		return toolExecOutcome{
			Result:     r.scrubAny(detail),
			DurationMs: time.Since(start).Milliseconds(),
			ReadOnly:   true,
		}, nil
	}
	slug := strings.TrimSpace(stringArg(args, "slug"))
	limit := intArg(args, "limit", 10)
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	runs, err := r.flowAgentPort.ListRuns(ctx, slug, limit)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.scrubAny(map[string]any{"slug": slug, "count": len(runs), "runs": runs}),
		DurationMs: time.Since(start).Milliseconds(),
		ReadOnly:   true,
	}, nil
}

func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

// --- Deterministic /flow [optional hint] Trajectory Distillation ---

func parseFlowSlashCommand(prompt string) (isFlowCmd bool, hint string) {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "/flow" {
		return true, ""
	}
	if strings.HasPrefix(trimmed, "/flow ") || strings.HasPrefix(trimmed, "/flow\t") || strings.HasPrefix(trimmed, "/flow\n") {
		return true, strings.TrimSpace(trimmed[len("/flow"):])
	}
	return false, ""
}

// extractSucceededTrajectorySteps scans persisted chat messages for sessionID and extracts
// ONLY succeeded tool invocations (strictly filtering out failed/errored trial-and-error calls).
func (m *Manager) extractSucceededTrajectorySteps(ctx context.Context, sessionID string) []FlowTrajectoryStep {
	if m.store == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return nil
	}
	var out []FlowTrajectoryStep
	for _, msg := range msgs {
		if msg.Role != "assistant" || strings.TrimSpace(msg.PartsJSON) == "" {
			continue
		}
		var parts []UIMessagePart
		if json.Unmarshal([]byte(msg.PartsJSON), &parts) != nil {
			continue
		}
		// Build map of tool-result statuses so failed/errored calls are strictly excluded!
		resultStatus := make(map[string]string)
		resultSummary := make(map[string]string)
		for _, p := range parts {
			if p.Type == "tool-result" && p.ToolCallID != "" {
				resultStatus[p.ToolCallID] = strings.ToLower(strings.TrimSpace(p.Status))
				if rm, ok := p.Result.(map[string]any); ok {
					if s := strings.TrimSpace(stringArg(rm, "summary")); s != "" {
						resultSummary[p.ToolCallID] = m.scrubText(s)
					}
				}
			}
		}
		for _, p := range parts {
			if p.Type != "tool-call" {
				continue
			}
			// Strictly keep ONLY succeeded invocations!
			st := resultStatus[p.ToolCallID]
			if st != "ok" && st != "passed" && st != "succeeded" && strings.ToLower(strings.TrimSpace(p.Status)) != "ok" {
				continue
			}
			if st == "error" || strings.ToLower(strings.TrimSpace(p.Status)) == "error" {
				continue
			}
			toolName := strings.TrimSpace(p.ToolName)
			// Skip pure UI/meta noise tools that aren't operational steps.
			switch toolName {
			case "", "ui_nav", "session_rename", "read_skill", "flow_list", "flow_inspect", "flow_runs_read", "flow_upsert", "logs_search", "proxy_status_read":
				continue
			}
			step := FlowTrajectoryStep{
				ToolName: toolName,
				HostID:   strings.TrimSpace(stringArg(p.Args, "hostId")),
				Command:  m.scrubText(strings.TrimSpace(stringArg(p.Args, "command"))),
				Args:     sanitizeToolCallArgs(m.vault, toolName, p.Args),
				Summary:  resultSummary[p.ToolCallID],
			}
			out = append(out, step)
		}
	}
	return out
}

// handleFlowSlashCommand executes deterministic /flow trajectory distillation without requiring an LLM.
func (m *Manager) handleFlowSlashCommand(
	ctx context.Context,
	sessionID string,
	replyLocale string,
	hint string,
) (summaryText string, cardData map[string]any, err error) {
	isZh := strings.HasPrefix(strings.ToLower(strings.TrimSpace(replyLocale)), "zh")
	if m.flowAgentPort == nil {
		if isZh {
			return "当前未启用 Flow v2 引擎，无法执行 `/flow` 轨迹提纯。", nil, nil
		}
		return "Flow v2 engine is unavailable; cannot distill `/flow` trajectory.", nil, nil
	}

	steps := m.extractSucceededTrajectorySteps(ctx, sessionID)
	if len(steps) == 0 {
		if isZh {
			return "当前会话暂无成功执行的运维步骤可供提纯。请先在对话中完成操作验证，再输入 `/flow [可选名称或要求]` 生成流程草稿。", nil, nil
		}
		return "No succeeded operational tool steps were found in this session to distill. Run and verify steps first, then invoke `/flow [optional name or notes]`.", nil, nil
	}

	req := FlowDistillRequest{
		SessionID: sessionID,
		Hint:      strings.TrimSpace(hint),
		Locale:    replyLocale,
		Steps:     steps,
	}
	if req.Hint != "" {
		req.Name = req.Hint
	}
	res, derr := m.flowAgentPort.DistillFromTrajectory(ctx, req)
	if derr != nil {
		return "", nil, derr
	}
	scrubbed, _ := m.scrubAny(res).(map[string]any)
	slug := strings.TrimSpace(stringArg(scrubbed, "slug"))
	name := strings.TrimSpace(nonEmptyStr(stringArg(scrubbed, "name"), slug))
	stepCount := intArg(scrubbed, "stepCount", len(steps))
	if m.emitFn != nil && slug != "" {
		m.emitFn("flow:updated", map[string]any{"slug": slug, "action": "distill"})
	}

	if isZh {
		summaryText = fmt.Sprintf("已从当前会话的 **%d** 条成功轨迹提纯生成 Flow 草稿 **%s**（`%s`），已自动过滤失败/重试记录。点击下方卡片审阅代码并信任后即可一键复用。", stepCount, name, slug)
	} else {
		summaryText = fmt.Sprintf("Distilled **%d** succeeded trajectory steps into Flow draft **%s** (`%s`), excluding failed attempts. Review the generated files and trust before running.", stepCount, name, slug)
	}
	return summaryText, scrubbed, nil
}
