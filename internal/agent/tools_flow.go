package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"routehelm/internal/config"
	"routehelm/internal/store"
)

func buildCustomNodeApprovalPreview(runnerKind, sourceKind string, runnerMap, sourceMap map[string]any) string {
	switch runnerKind {
	case "subflow":
		return "subflow -> " + strings.TrimSpace(stringArg(runnerMap, "subflowWorkflowId"))
	case "sftp_render":
		return "sftp_render -> " + strings.TrimSpace(stringArg(runnerMap, "remotePath"))
	case "connector_http":
		method := strings.ToUpper(strings.TrimSpace(stringArg(runnerMap, "httpMethod")))
		if method == "" {
			method = "GET"
		}
		return strings.TrimSpace(method + " " + stringArg(runnerMap, "httpPath"))
	}
	switch sourceKind {
	case "local_bundle":
		dir := strings.TrimSpace(stringArg(sourceMap, "localDir"))
		entry := strings.TrimSpace(stringArg(sourceMap, "entryCommand"))
		return strings.TrimSpace(fmt.Sprintf("[local_bundle] %s | %s", dir, entry))
	case "local_file":
		return strings.TrimSpace("[local_file] " + stringArg(sourceMap, "localPath"))
	case "remote_url":
		rk := strings.TrimSpace(stringArg(sourceMap, "remoteKind"))
		if rk == "" {
			rk = "script"
		}
		return strings.TrimSpace(fmt.Sprintf("[remote_url:%s] %s", rk, stringArg(sourceMap, "url")))
	case "inline":
		snippet := strings.Join(strings.Fields(stringArg(sourceMap, "inlineScript")), " ")
		if len(snippet) > 180 {
			snippet = snippet[:180] + "..."
		}
		return strings.TrimSpace("[inline] " + snippet)
	default:
		return runnerKind
	}
}

func (r *CapabilityRegistry) execWorkflowSave(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.workflowManagePort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("workflow manage port unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	if action == "" {
		if stringArg(args, "templateId") != "" {
			action = "clone_template"
		} else if _, hasDef := args["definition"]; hasDef {
			action = "save"
		} else if stringArg(args, "workflowId") != "" && (stringArg(args, "cronExpr") != "" || args["cronEnabled"] != nil) {
			action = "set_cron"
		} else {
			action = "save"
		}
	}

	switch action {
	case "clone_template":
		tplID := stringArg(args, "templateId")
		if tplID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: clone_template requires templateId")
		}
		customName := stringArg(args, "name")
		targetHostIDs, _, herr := normalizeAndValidateHostIDList(ctx, r.store, r.scrubText, args["targetHostIds"], "targetHostIds", true)
		if herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
		}
		summary := fmt.Sprintf("Clone official workflow template %q into saved workflows", tplID)
		if customName != "" {
			summary = fmt.Sprintf("Clone template %q as saved workflow %q", tplID, customName)
		}
		cmd := fmt.Sprintf("workflow_save clone_template templateId=%s name=%q", tplID, customName)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "workflow_save", summary, cmd, map[string]any{
			"action":        "clone_template",
			"templateId":    tplID,
			"name":          customName,
			"targetHostIds": targetHostIDs,
		}, map[string]any{"action": "clone_template", "templateId": tplID}, start)

	case "save":
		defObj, _ := args["definition"].(map[string]any)
		if defObj == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: workflow_save(action=save) requires definition object")
		}
		if name := stringArg(args, "name"); name != "" && stringArg(defObj, "name") == "" {
			defObj["name"] = name
		}
		if wfID := stringArg(args, "workflowId"); wfID != "" && stringArg(defObj, "id") == "" {
			defObj["id"] = wfID
		}
		if cronExpr := stringArg(args, "cronExpr"); cronExpr != "" {
			defObj["cronExpr"] = cronExpr
		}
		if _, hasCronEn := args["cronEnabled"]; hasCronEn {
			defObj["cronEnabled"] = boolArg(args, "cronEnabled")
		}
		if rawTH, hasTH := args["targetHostIds"]; hasTH && rawTH != nil && defObj["targetHostIds"] == nil {
			defObj["targetHostIds"] = rawTH
		}
		if verr := validateRunbookNodesInDefinition(r.scrubText, defObj); verr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
		}
		if herr := validateWorkflowHostBindings(ctx, r.store, r.scrubText, defObj, true); herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
		}
		if r.workflowPort != nil {
			if valid, issues, verr := r.workflowPort.ValidateDraft(defObj); !valid || verr != nil {
				msg := strings.Join(issues, "; ")
				if verr != nil && msg == "" {
					msg = verr.Error()
				}
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: workflow definition failed validation: %s", msg)
			}
		}
		wfLabel := nonEmptyStr(stringArg(defObj, "name"), nonEmptyStr(stringArg(defObj, "id"), "workflow"))
		summary := fmt.Sprintf("Save persistent workflow %q", wfLabel)
		cmd := fmt.Sprintf("workflow_save save name=%q cronEnabled=%t", wfLabel, boolArg(defObj, "cronEnabled"))
		return r.createManagedHITLProposal(ctx, sessionID, runID, "workflow_save", summary, cmd, map[string]any{
			"action":     "save",
			"definition": defObj,
		}, map[string]any{"action": "save", "name": wfLabel}, start)

	case "set_cron":
		wfID := nonEmptyStr(stringArg(args, "workflowId"), stringArg(args, "id"))
		if wfID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: set_cron requires workflowId")
		}
		cronExpr := stringArg(args, "cronExpr")
		cronEnabled := boolArg(args, "cronEnabled")
		if cronEnabled && len(strings.Fields(cronExpr)) != 5 {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: cronExpr must be a valid 5-field cron expression when enabling schedule")
		}
		summary := fmt.Sprintf("Update Cron schedule for workflow %q (enabled=%t, expr=%q)", wfID, cronEnabled, cronExpr)
		cmd := fmt.Sprintf("workflow_save set_cron workflowId=%s enabled=%t cron=%q", wfID, cronEnabled, cronExpr)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "workflow_save", summary, cmd, map[string]any{
			"action":      "set_cron",
			"workflowId":  wfID,
			"cronExpr":    cronExpr,
			"cronEnabled": cronEnabled,
		}, map[string]any{"action": "set_cron", "workflowId": wfID, "cronEnabled": cronEnabled}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported workflow_save action %q", action)
	}
}

func (r *CapabilityRegistry) execCustomNodeManage(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.workflowManagePort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("workflow manage port unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	id := nonEmptyStr(stringArg(args, "id"), stringArg(args, "customNodeId"))
	if id == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: custom_node_manage requires id")
	}
	isOfficial := strings.HasPrefix(strings.ToLower(id), "official.")
	switch action {
	case "delete":
		if isOfficial {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: official preset node %q cannot be deleted; use action=reset_official instead", id)
		}
		summary := fmt.Sprintf("Delete custom node %q from Step Library", id)
		cmd := fmt.Sprintf("custom_node_manage delete id=%s", id)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "custom_node_manage", summary, cmd, map[string]any{
			"action": "delete",
			"id":     id,
		}, map[string]any{"action": "delete", "id": id}, start)

	case "reset_official":
		if !isOfficial {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: reset_official only applies to official.* preset nodes (got %q)", id)
		}
		summary := fmt.Sprintf("Reset official preset custom node %q back to built-in defaults", id)
		cmd := fmt.Sprintf("custom_node_manage reset_official id=%s", id)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "custom_node_manage", summary, cmd, map[string]any{
			"action": "reset_official",
			"id":     id,
		}, map[string]any{"action": "reset_official", "id": id}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported custom_node_manage action %q (must be delete|reset_official)", action)
	}
}

func (r *CapabilityRegistry) execWorkflowDraft(ctx context.Context, caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if !caps.WorkflowEdit {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
	}
	if verr := validateRunbookNodesInDefinition(r.scrubText, args); verr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
	}
	if herr := validateWorkflowHostBindings(ctx, r.store, r.scrubText, args, true); herr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
	}
	draft, _ := r.scrubAny(args).(map[string]any)
	if draft == nil {
		draft = map[string]any{}
	}
	valid := true
	var issues []string
	if r.workflowPort != nil {
		vOK, vIssues, vErr := r.workflowPort.ValidateDraft(draft)
		valid = vOK
		issues = vIssues
		if vErr != nil && len(issues) == 0 {
			issues = append(issues, vErr.Error())
		}
		draft["valid"] = valid
		if len(issues) > 0 {
			draft["validationIssues"] = issues
		}
	}
	if r.emitFn != nil {
		r.emitFn("workflow:draft_preview", draft)
	}
	return toolExecOutcome{
		Result:     map[string]any{"ok": true, "hotPreview": true, "valid": valid, "issues": issues, "draft": draft},
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execCustomNodeList(ctx context.Context, caps config.AgentCapabilities, start time.Time) (toolExecOutcome, error) {
	if !caps.WorkflowEdit && !caps.WorkflowDispatch {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
	}
	if r.workflowPort == nil {
		return toolExecOutcome{}, errors.New("workflow manager unavailable")
	}
	items, err := r.workflowPort.ListCustomNodesSummary(ctx)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	return toolExecOutcome{
		Result:     map[string]any{"customNodes": r.scrubAny(items), "count": len(items)},
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execCustomNodeSave(ctx context.Context, sessionID, runID string, caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if !caps.WorkflowEdit {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
	}
	if r.workflowPort == nil {
		return toolExecOutcome{}, errors.New("workflow manager unavailable")
	}
	nodeDef, _ := r.scrubAny(args).(map[string]any)
	if nodeDef == nil {
		return toolExecOutcome{}, errors.New("INVALID_ARGS: custom_node_save requires a custom node definition object")
	}
	nodeDef["origin"] = "agent"
	nodeName := strings.TrimSpace(stringArg(nodeDef, "name"))
	if nodeName == "" {
		return toolExecOutcome{}, errors.New("INVALID_ARGS: custom_node_save requires name")
	}
	riskLevel := strings.ToLower(strings.TrimSpace(stringArg(nodeDef, "riskLevel")))
	runnerMap, _ := nodeDef["runner"].(map[string]any)
	runnerKind := strings.ToLower(strings.TrimSpace(stringArg(runnerMap, "kind")))
	if runnerKind == "" {
		runnerKind = "script_remote"
	}
	sourceMap, _ := runnerMap["source"].(map[string]any)
	sourceKind := strings.ToLower(strings.TrimSpace(stringArg(sourceMap, "kind")))
	httpMethod := strings.ToUpper(strings.TrimSpace(stringArg(runnerMap, "httpMethod")))
	if httpMethod == "" {
		httpMethod = "GET"
	}
	nodeID := strings.TrimSpace(stringArg(nodeDef, "id"))
	if strings.HasPrefix(strings.ToLower(nodeID), "official.") {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: agent cannot overwrite official preset custom node %q", nodeID)
	}

	// Write, local, file, bundle, remote URL, SFTP write, subflow, or mutating HTTP custom nodes
	// MUST pass HITL approval before registration regardless of claimed riskLevel!
	needsHITL := riskLevel != "read_only" ||
		runnerKind == "script_local" ||
		runnerKind == "sftp_render" ||
		runnerKind == "subflow" ||
		(runnerKind == "connector_http" && httpMethod != "GET" && httpMethod != "HEAD" && httpMethod != "OPTIONS") ||
		sourceKind == "local_file" ||
		sourceKind == "local_bundle" ||
		sourceKind == "remote_url"
	if !needsHITL {
		saved, serr := r.workflowPort.SaveAgentCustomNode(ctx, nodeDef)
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, serr
		}
		return toolExecOutcome{
			Result:     map[string]any{"status": "saved", "customNode": r.scrubAny(saved)},
			ReadOnly:   false,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	approvalID := "hitl_" + uuid.NewString()[:12]
	summary := fmt.Sprintf("Save custom node %q (%s / %s)", nodeName, runnerKind, riskLevel)
	previewCmd := buildCustomNodeApprovalPreview(runnerKind, sourceKind, runnerMap, sourceMap)
	payloadBytes, _ := json.Marshal(map[string]any{
		"node":    nodeDef,
		"command": r.scrubText(previewCmd),
	})
	if _, err := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		SessionID:   sessionID,
		RunID:       runID,
		Kind:        "custom_node_save",
		Status:      "pending",
		Summary:     r.scrubText(summary),
		PayloadJSON: string(payloadBytes),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                "custom_node_save",
		Status:              "pending",
		Summary:             r.scrubText(summary),
		RiskTier:            RiskTierL2,
		CanGrantSessionHost: false,
		Command:             r.scrubText(previewCmd),
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        "custom_node_save",
		Summary:             r.scrubText(summary),
		Command:             r.scrubText(previewCmd),
		Risk:                "high",
		RiskTier:            RiskTierL2,
		CanGrantSessionHost: false,
		ApprovalStatus:      "pending",
	}
	return toolExecOutcome{
		Result: r.scrubAny(map[string]any{
			"status":     "awaiting_approval",
			"approvalId": approvalID,
			"name":       nodeName,
			"runnerKind": runnerKind,
			"riskLevel":  riskLevel,
		}),
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execWorkflowList(ctx context.Context, caps config.AgentCapabilities, start time.Time) (toolExecOutcome, error) {
	if !caps.WorkflowDispatch {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
	}
	if r.workflowPort == nil {
		return toolExecOutcome{}, errors.New("workflow manager unavailable")
	}
	items, err := r.workflowPort.ListWorkflowsSummary(ctx)
	if err != nil {
		return toolExecOutcome{}, err
	}
	return toolExecOutcome{
		ReadOnly:   true,
		Result:     map[string]any{"workflows": r.scrubAny(items), "count": len(items)},
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}
