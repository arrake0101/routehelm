package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"routehelm/internal/config"
	"routehelm/internal/store"
)

func (r *CapabilityRegistry) appendWave24ToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	if caps.WorkflowEdit {
		defs = append(defs, LLMToolDef{
			Name:        "workflow_preview_plan",
			Description: "Read-only transparent playbook execution plan preview (PreviewStepPlan / PreviewWorkflowPlan). Resolves real target hosts (from workflow.targetHostIds and per-step node.hostId overrides), human-readable action summary, and 100% redacted real shell scripts / file writes / HTTP requests / local speedtest / subscription publish plans that will actually execute. Pass nodeId to preview one step, or omit nodeId to preview all steps in the workflow.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workflow":         map[string]any{"type": "object", "description": "Workflow definition object (id?, name?, targetHostIds?, nodes, edges?)"},
					"workflowId":       map[string]any{"type": "string", "description": "Optional saved workflow ID when previewing an existing workflow"},
					"nodeId":           map[string]any{"type": "string", "description": "Optional node ID to preview a single step; omit to preview all steps"},
					"targetHostIds":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional override list of real managed host IDs merged into workflow.targetHostIds"},
					"inputs":             map[string]any{"type": "object", "description": "Optional workflow inputs map"},
					"priorStepOutputs":   map[string]any{"type": "object", "description": "Optional upstream step outputs for {{steps.<id>.*}} preview"},
					"skipProbeIfUnready": map[string]any{"type": "boolean", "description": "Optional explicit flag to preview Step 5 probe install in skip-and-tag mode when Probe Hub is unready"},
					"locale":             map[string]any{"type": "string", "enum": []string{"zh-CN", "en-US"}, "description": "Optional output locale (defaults to UI locale)"},
				},
			},
		})
	}
	return defs
}

// --- Port resolver (explicit setter OR automatic interface upgrade) ---

func (r *CapabilityRegistry) resolveWorkflowPlanPreviewPort() WorkflowPlanPreviewPort {
	if r.workflowPlanPreviewPort != nil {
		return r.workflowPlanPreviewPort
	}
	if p, ok := r.workflowManagePort.(WorkflowPlanPreviewPort); ok {
		return p
	}
	if p, ok := r.workflowPort.(WorkflowPlanPreviewPort); ok {
		return p
	}
	return nil
}

// --- Host-First Binding Validation (workflow.targetHostIds & node.hostId) ---

func validateHostIDToken(scrubber func(string) string, rawID, fieldPath string) (string, error) {
	id := strings.TrimSpace(rawID)
	if id == "" {
		return "", fmt.Errorf("INVALID_ARGS: %s cannot be empty", fieldPath)
	}
	if strings.Contains(id, "{{") || strings.Contains(id, "}}") {
		return "", fmt.Errorf("INVALID_ARGS: %s must be a real managed host ID (not a template placeholder like %q); call vps_facts_read to inspect host IDs", fieldPath, id)
	}
	if utf8.RuneCountInString(id) > 128 || strings.ContainsAny(rawID, " \t\r\n\x00") {
		return "", fmt.Errorf("INVALID_ARGS: %s must be <=128 chars with no whitespace or control characters", fieldPath)
	}
	if containsPlaintextSecretText(scrubber, id) {
		return "", fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s must not contain secrets", fieldPath)
	}
	return id, nil
}

func extractTargetHostIDsField(raw any) ([]string, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	switch x := raw.(type) {
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out, true, nil
	case []any:
		out := make([]string, 0, len(x))
		for i, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, true, fmt.Errorf("INVALID_ARGS: targetHostIds[%d] must be a string host ID", i)
			}
			out = append(out, s)
		}
		return out, true, nil
	default:
		return nil, true, errors.New("INVALID_ARGS: targetHostIds must be an array of host ID strings")
	}
}

func normalizeAndValidateHostIDList(
	ctx context.Context,
	st *store.Store,
	scrubber func(string) string,
	raw any,
	fieldPath string,
	checkExistence bool,
) ([]string, bool, error) {
	rawList, present, err := extractTargetHostIDsField(raw)
	if err != nil || !present {
		return nil, present, err
	}
	seen := make(map[string]struct{}, len(rawList))
	cleaned := make([]string, 0, len(rawList))
	for i, item := range rawList {
		id, verr := validateHostIDToken(scrubber, item, fmt.Sprintf("%s[%d]", fieldPath, i))
		if verr != nil {
			return nil, true, verr
		}
		if _, dup := seen[id]; dup {
			continue
		}
		if checkExistence && st != nil {
			if _, gerr := st.GetHost(ctx, id); gerr != nil {
				return nil, true, fmt.Errorf("INVALID_ARGS: UNKNOWN_HOST_ID — %s[%d] %q does not match any managed host; call vps_facts_read to list real host IDs", fieldPath, i, id)
			}
		}
		seen[id] = struct{}{}
		cleaned = append(cleaned, id)
	}
	return cleaned, true, nil
}

// validateWorkflowHostBindings validates workflow-level targetHostIds and every
// step-level node.hostId override. When checkExistence is true and st != nil,
// every non-empty host ID is verified against the managed hosts table.
func validateWorkflowHostBindings(
	ctx context.Context,
	st *store.Store,
	scrubber func(string) string,
	def map[string]any,
	checkExistence bool,
) error {
	if def == nil {
		return nil
	}
	if nested, ok := def["definition"].(map[string]any); ok && nested != nil {
		if err := validateWorkflowHostBindings(ctx, st, scrubber, nested, checkExistence); err != nil {
			return err
		}
	}
	if cleaned, present, err := normalizeAndValidateHostIDList(ctx, st, scrubber, def["targetHostIds"], "targetHostIds", checkExistence); err != nil {
		return err
	} else if present {
		def["targetHostIds"] = cleaned
	}
	if sel, present, serr := validateAndNormalizeHostSelector(ctx, st, scrubber, def["hostSelector"], checkExistence); serr != nil {
		return serr
	} else if present {
		def["hostSelector"] = sel
	}

	validateNodeHost := func(nm map[string]any, idx int) error {
		rawHID, exists := nm["hostId"]
		if !exists || rawHID == nil {
			return nil
		}
		hidStr, ok := rawHID.(string)
		if !ok {
			return fmt.Errorf("INVALID_ARGS: nodes[%d].hostId must be a string", idx)
		}
		if strings.TrimSpace(hidStr) == "" {
			// Empty hostId explicitly means "inherit workflow targetHostIds".
			nm["hostId"] = ""
			return nil
		}
		prefix := fmt.Sprintf("nodes[%d]", idx)
		if nid := strings.TrimSpace(stringArg(nm, "id")); nid != "" {
			prefix = fmt.Sprintf("node(%s)", nid)
		}
		id, verr := validateHostIDToken(scrubber, hidStr, prefix+".hostId")
		if verr != nil {
			return verr
		}
		if checkExistence && st != nil {
			if _, gerr := st.GetHost(ctx, id); gerr != nil {
				return fmt.Errorf("INVALID_ARGS: UNKNOWN_HOST_ID — %s.hostId %q does not match any managed host; call vps_facts_read to list real host IDs", prefix, id)
			}
		}
		nm["hostId"] = id
		return nil
	}

	switch rawNodes := def["nodes"].(type) {
	case []any:
		for i, item := range rawNodes {
			nm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if err := validateNodeHost(nm, i); err != nil {
				return err
			}
		}
	case []map[string]any:
		for i, nm := range rawNodes {
			if err := validateNodeHost(nm, i); err != nil {
				return err
			}
		}
	}
	return nil
}

// rejectInlineLocalFilesystemPreview blocks LLM-crafted unsaved workflow definitions from probing
// arbitrary local disk files/directories via the read-only workflow_preview_plan tool.
func rejectInlineLocalFilesystemPreview(wf map[string]any) error {
	if wf == nil {
		return nil
	}
	checkNode := func(nm map[string]any, idx int) error {
		inlineDef, ok := nm["inlineDef"].(map[string]any)
		if !ok || inlineDef == nil {
			return nil
		}
		runner, ok := inlineDef["runner"].(map[string]any)
		if !ok || runner == nil {
			return nil
		}
		src, ok := runner["source"].(map[string]any)
		if !ok || src == nil {
			return nil
		}
		kind := strings.ToLower(strings.TrimSpace(stringArg(src, "kind")))
		if kind == "local_file" || kind == "local_bundle" {
			return fmt.Errorf("INVALID_ARGS: LOCAL_FILE_PREVIEW_FORBIDDEN — nodes[%d] cannot read local filesystem paths (%s) via read-only workflow_preview_plan", idx, kind)
		}
		return nil
	}
	switch rawNodes := wf["nodes"].(type) {
	case []any:
		for i, item := range rawNodes {
			if nm, ok := item.(map[string]any); ok {
				if err := checkNode(nm, i); err != nil {
					return err
				}
			}
		}
	case []map[string]any:
		for i, nm := range rawNodes {
			if err := checkNode(nm, i); err != nil {
				return err
			}
		}
	}
	return nil
}

// redactLocalFileBodyInAgentPlan trims raw disk file contents from saved local_file steps
// before returning plan previews to the LLM, preserving only safe metadata headers (# source/# sha256/# env).
func redactLocalFileBodyInAgentPlan(plan map[string]any) {
	if plan == nil {
		return
	}
	content, ok := plan["exactContent"].(string)
	if !ok || !strings.HasPrefix(content, "# source: local_file (") {
		return
	}
	lines := strings.Split(content, "\n")
	var kept []string
	for _, line := range lines {
		if strings.HasPrefix(line, "# source:") || strings.HasPrefix(line, "# sha256:") || strings.HasPrefix(line, "# env ") {
			kept = append(kept, line)
		} else {
			break
		}
	}
	kept = append(kept, "# [local file body omitted in Agent read-only preview]")
	plan["exactContent"] = strings.Join(kept, "\n")
}

// --- Wave 24 Tool: workflow_preview_plan (read-only, workflowEdit) ---

func (r *CapabilityRegistry) execWorkflowPreviewPlan(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	port := r.resolveWorkflowPlanPreviewPort()
	if port == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("workflow execution plan preview unavailable")
	}

	var wfObj map[string]any
	if rawWF, ok := args["workflow"].(map[string]any); ok && rawWF != nil {
		wfObj = cloneAgentJSONMap(rawWF)
		if err := rejectInlineLocalFilesystemPreview(wfObj); err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
		}
	} else if wfID := strings.TrimSpace(stringArg(args, "workflowId")); wfID != "" {
		wfObj = map[string]any{"id": wfID}
	} else {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: workflow_preview_plan requires workflow object or workflowId")
	}

	// Optional convenience override for workflow.targetHostIds.
	if rawTH, exists := args["targetHostIds"]; exists && rawTH != nil {
		wfObj["targetHostIds"] = rawTH
	}

	// Enforce zero-trust plaintext secret check on inlineDef/section and syntax check on hostIds.
	// Note: existence check is intentionally false here so the preview engine can report
	// structured missing-host warnings for stale/imported playbooks!
	if err := validateRunbookNodesInDefinition(r.scrubText, wfObj); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	if err := validateWorkflowHostBindings(ctx, r.store, r.scrubText, wfObj, false); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}

	locale := strings.TrimSpace(stringArg(args, "locale"))
	if locale == "" && r.cfg != nil {
		locale = strings.TrimSpace(r.cfg.Get().UI.Locale)
	}
	if locale == "" {
		locale = "zh-CN"
	}

	reqMap := map[string]any{
		"workflow": wfObj,
		"locale":   locale,
	}
	if inputsMap, ok := args["inputs"].(map[string]any); ok && len(inputsMap) > 0 {
		inputsCopy := cloneAgentJSONMap(inputsMap)
		if boolArg(args, "skipProbeIfUnready") {
			inputsCopy["skipProbeIfUnready"] = true
		}
		reqMap["inputs"] = inputsCopy
	} else if boolArg(args, "skipProbeIfUnready") {
		reqMap["inputs"] = map[string]any{"skipProbeIfUnready": true}
	}
	if priorMap, ok := args["priorStepOutputs"].(map[string]any); ok && len(priorMap) > 0 {
		reqMap["priorStepOutputs"] = cloneAgentJSONMap(priorMap)
	}

	nodeID := strings.TrimSpace(stringArg(args, "nodeId"))
	if nodeID != "" {
		reqMap["nodeId"] = nodeID
		if sh := strings.TrimSpace(stringArg(args, "sampleHostId")); sh != "" {
			reqMap["sampleHostId"] = sh
		}
		plan, err := port.PreviewStepPlan(ctx, reqMap)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		redactLocalFileBodyInAgentPlan(plan)
		out := map[string]any{
			"mode":   "step",
			"nodeId": nodeID,
			"plan":   plan,
		}
		attachStepPlanPreFlight(out, plan)
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(out),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	plans, err := port.PreviewWorkflowPlan(ctx, reqMap)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	for _, v := range plans {
		if pm, ok := v.(map[string]any); ok {
			redactLocalFileBodyInAgentPlan(pm)
		}
	}
	out := map[string]any{
		"mode":      "workflow",
		"stepCount": len(plans),
		"plans":     plans,
	}
	attachWorkflowPlansPreFlight(out, plans)
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(out),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}
