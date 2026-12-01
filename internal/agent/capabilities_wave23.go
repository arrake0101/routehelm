package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func isWave23HITLKind(kind string) bool {
	return kind == "workflow_test_step"
}

func (r *CapabilityRegistry) appendWave23ToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	if caps.WorkflowDispatch {
		defs = append(defs, LLMToolDef{
			Name:        "workflow_test_step",
			Description: "Single-step live runbook test execution (TestStep) for any workflow node (including self-contained node.inlineDef & node.section). Supports injecting targetHostId, inputs, and priorStepOutputs ({{steps.<id>.*}}). Read-only steps execute immediately and return structured output, outputKeys, artifacts, and scrubbed logsExcerpt; write_confirm / local_confirm / ssh.exec write / sftp.render / local.exec / hitl.approve / mutating connector / untrusted or hash-drifted local_file steps ALWAYS pause for mandatory HITL approval (approvalKind=\"workflow_test_step\") with TOCTOU SHA-256 verification. Plaintext secrets inside node.inlineDef are strictly forbidden — always use vault:// handles.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workflowId":       map[string]any{"type": "string", "description": "Optional parent workflow ID"},
					"node":             map[string]any{"type": "object", "description": "Workflow node object (id, type, label, section?, config/params?, customNodeId?, inlineDef?)"},
					"targetHostId":     map[string]any{"type": "string", "description": "Optional target host ID (defaults to session primary host when omitted)"},
					"inputs":           map[string]any{"type": "object", "description": "Optional workflow inputs map for {{inputs.*}}"},
					"priorStepOutputs": map[string]any{"type": "object", "description": "Optional map of stepId -> output map for {{steps.<id>.*}} interpolation"},
					"tweakValues":      map[string]any{"type": "object", "description": "Optional parameter overrides for the step"},
				},
				"required": []string{"node"},
			},
		})
	}
	return defs
}

// --- Port resolvers (explicit setter OR automatic interface upgrade) ---

func (r *CapabilityRegistry) resolveWorkflowStepTestPort() WorkflowStepTestPort {
	if r.workflowStepTestPort != nil {
		return r.workflowStepTestPort
	}
	if p, ok := r.workflowManagePort.(WorkflowStepTestPort); ok {
		return p
	}
	if p, ok := r.workflowPort.(WorkflowStepTestPort); ok {
		return p
	}
	return nil
}

func (m *Manager) resolveWorkflowStepTestPort() WorkflowStepTestPort {
	if m.workflowStepTestPort != nil {
		return m.workflowStepTestPort
	}
	if p, ok := m.workflowManagePort.(WorkflowStepTestPort); ok {
		return p
	}
	if p, ok := m.workflowPort.(WorkflowStepTestPort); ok {
		return p
	}
	return nil
}

// --- Zero-Trust Runbook Node Validation (inlineDef & section) ---

func isAllowedVaultOrTemplateExpr(val string) bool {
	s := strings.TrimSpace(val)
	if s == "" {
		return true
	}
	if vault.IsValidVaultRef(s) {
		return true
	}
	if strings.HasPrefix(s, "{{") && strings.HasSuffix(s, "}}") {
		inner := strings.TrimSpace(s[2 : len(s)-2])
		if vault.IsValidVaultRef(inner) ||
			strings.HasPrefix(inner, "inputs.") ||
			strings.HasPrefix(inner, "steps.") ||
			strings.HasPrefix(inner, "env.") ||
			strings.HasPrefix(inner, "host.") {
			return true
		}
	}
	return false
}

func isVaultRefFieldName(key string) bool {
	lk := strings.ToLower(strings.TrimSpace(key))
	return strings.HasSuffix(lk, "secretref") ||
		strings.HasSuffix(lk, "secret_ref") ||
		strings.HasSuffix(lk, "vaultref") ||
		strings.HasSuffix(lk, "vault_ref") ||
		strings.HasSuffix(lk, "credref") ||
		strings.HasSuffix(lk, "cred_ref")
}

var reWave23AllowedPlaceholder = regexp.MustCompile(`\{\{\s*(?:vault://[A-Za-z0-9/_-]+|(?:inputs|steps|env|host)\.[A-Za-z0-9_.-]+)\s*\}\}|\$\{[A-Za-z_][A-Za-z0-9_]*\}|\$[A-Za-z_][A-Za-z0-9_]*`)

func containsPlaintextSecretText(scrubber func(string) string, s string) bool {
	if strings.TrimSpace(s) == "" {
		return false
	}
	masked := reWave23AllowedPlaceholder.ReplaceAllString(s, "X")
	if reWave22SnippetSecret.MatchString(masked) {
		return true
	}
	if (&vault.Vault{}).ScrubText(masked) != masked {
		return true
	}
	if scrubber != nil && scrubber(s) != s {
		return true
	}
	return false
}

func validateInlineDefValueNoSecrets(scrubber func(string) string, pathPrefix, key string, val any) error {
	switch x := val.(type) {
	case string:
		trimmed := strings.TrimSpace(x)
		if trimmed == "" {
			return nil
		}
		if isVaultRefFieldName(key) {
			if !isAllowedVaultOrTemplateExpr(trimmed) {
				return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s must be an opaque vault://<scope>/<id> handle", pathPrefix)
			}
			return nil
		}
		if key != "" && vault.IsSensitiveFieldName(key) {
			if !isAllowedVaultOrTemplateExpr(trimmed) {
				return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s must use a vault:// handle or template reference instead of plaintext secret", pathPrefix)
			}
			return nil
		}
		if containsPlaintextSecretText(scrubber, x) {
			return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s must not embed plaintext passwords, API keys, tokens, or private keys (use vault:// handles)", pathPrefix)
		}
		return nil

	case map[string]any:
		for k, v := range x {
			childPath := pathPrefix + "." + k
			if err := validateInlineDefValueNoSecrets(scrubber, childPath, k, v); err != nil {
				return err
			}
		}
		return nil

	case []any:
		for i, item := range x {
			childPath := fmt.Sprintf("%s[%d]", pathPrefix, i)
			if err := validateInlineDefValueNoSecrets(scrubber, childPath, "", item); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}

func validateRemoteURLNoCreds(rawURL, fieldPath string) error {
	uStr := strings.TrimSpace(rawURL)
	if uStr == "" || isAllowedVaultOrTemplateExpr(uStr) {
		return nil
	}
	u, err := url.Parse(uStr)
	if err != nil {
		return nil
	}
	if u.User != nil {
		return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s must not embed credentials in URL userinfo", fieldPath)
	}
	for qk, vals := range u.Query() {
		if vault.IsSensitiveFieldName(qk) {
			for _, qv := range vals {
				if strings.TrimSpace(qv) != "" && !isAllowedVaultOrTemplateExpr(qv) {
					return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s query parameter %q must use vault:// handle", fieldPath, qk)
				}
			}
		}
	}
	return nil
}

// validateRunbookNode validates Wave 23 self-contained step fields (section & inlineDef)
// enforcing strict zero-plaintext-secret policy before draft preview, save, or step test.
func validateRunbookNode(scrubber func(string) string, nodeMap map[string]any, idx int) error {
	if nodeMap == nil {
		return fmt.Errorf("INVALID_ARGS: nodes[%d] must be an object", idx)
	}
	prefix := fmt.Sprintf("nodes[%d]", idx)
	if nid := strings.TrimSpace(stringArg(nodeMap, "id")); nid != "" {
		prefix = fmt.Sprintf("node(%s)", nid)
	}

	// 1. Validate optional section label
	if rawSec, exists := nodeMap["section"]; exists && rawSec != nil {
		secStr, ok := rawSec.(string)
		if !ok {
			return fmt.Errorf("INVALID_ARGS: %s.section must be a string", prefix)
		}
		sec := strings.TrimSpace(secStr)
		if utf8.RuneCountInString(sec) > 120 || strings.ContainsAny(secStr, "\r\n\x00") {
			return fmt.Errorf("INVALID_ARGS: %s.section must be single-line and <=120 chars", prefix)
		}
		if containsPlaintextSecretText(scrubber, sec) {
			return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s.section must not contain secrets", prefix)
		}
	}

	// 1b. Scan plain node config / params for plaintext secrets even when inlineDef is omitted!
	for _, cfgKey := range []string{"config", "params"} {
		cfgMap, ok := nodeMap[cfgKey].(map[string]any)
		if !ok || cfgMap == nil {
			continue
		}
		if err := validateInlineDefValueNoSecrets(scrubber, prefix+"."+cfgKey, "", cfgMap); err != nil {
			return err
		}
	}

	// 2. Validate optional inlineDef (Copy-on-Insert CustomNodeDef)
	rawInline, hasInline := nodeMap["inlineDef"]
	if !hasInline || rawInline == nil {
		return nil
	}
	inlineDef, ok := rawInline.(map[string]any)
	if !ok {
		return fmt.Errorf("INVALID_ARGS: %s.inlineDef must be an object", prefix)
	}
	inlinePrefix := prefix + ".inlineDef"

	name := strings.TrimSpace(stringArg(inlineDef, "name"))
	if name == "" || utf8.RuneCountInString(name) > 120 || strings.ContainsAny(name, "\r\n\x00") {
		return fmt.Errorf("INVALID_ARGS: %s.name is required (<=120 chars, single-line)", inlinePrefix)
	}

	if rl := strings.ToLower(strings.TrimSpace(stringArg(inlineDef, "riskLevel"))); rl != "" {
		switch rl {
		case "read_only", "write_confirm", "local_confirm":
		default:
			return fmt.Errorf("INVALID_ARGS: %s.riskLevel %q must be read_only|write_confirm|local_confirm", inlinePrefix, rl)
		}
	}

	runnerMap, hasRunner := inlineDef["runner"].(map[string]any)
	if !hasRunner || runnerMap == nil {
		return fmt.Errorf("INVALID_ARGS: %s.runner is required", inlinePrefix)
	}
	if rk := strings.ToLower(strings.TrimSpace(stringArg(runnerMap, "kind"))); rk != "" {
		switch rk {
		case "script_remote", "script_local", "connector_http", "sftp_render", "subflow":
		default:
			return fmt.Errorf("INVALID_ARGS: %s.runner.kind %q is unsupported", inlinePrefix, rk)
		}
	}
	if srcMap, ok := runnerMap["source"].(map[string]any); ok && srcMap != nil {
		if sk := strings.ToLower(strings.TrimSpace(stringArg(srcMap, "kind"))); sk != "" {
			switch sk {
			case "inline", "local_file", "local_bundle", "remote_url":
			default:
				return fmt.Errorf("INVALID_ARGS: %s.runner.source.kind %q is unsupported", inlinePrefix, sk)
			}
		}
		if u := stringArg(srcMap, "url"); u != "" {
			if err := validateRemoteURLNoCreds(u, inlinePrefix+".runner.source.url"); err != nil {
				return err
			}
		}
	}

	// Strict recursive plaintext secret scan across the entire inlineDef object
	if err := validateInlineDefValueNoSecrets(scrubber, inlinePrefix, "", inlineDef); err != nil {
		return err
	}

	// Secret-typed inputs declared in inlineDef.inputs MUST use vault:// handles in defaultValue & node config/params!
	secretInputKeys := map[string]bool{}
	if inputsRaw, ok := inlineDef["inputs"].([]any); ok {
		for i, item := range inputsRaw {
			inp, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(stringArg(inp, "type")), "secret") {
				ik := strings.TrimSpace(stringArg(inp, "key"))
				if ik != "" {
					secretInputKeys[ik] = true
				}
				if dv, ok := inp["defaultValue"].(string); ok && strings.TrimSpace(dv) != "" && !isAllowedVaultOrTemplateExpr(dv) {
					return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s.inputs[%d].defaultValue for secret input must use a vault:// handle", inlinePrefix, i)
				}
			}
		}
	}
	for _, cfgKey := range []string{"config", "params"} {
		cfgMap, ok := nodeMap[cfgKey].(map[string]any)
		if !ok || cfgMap == nil {
			continue
		}
		inputValsMap, _ := cfgMap["inputValues"].(map[string]any)
		if len(inputValsMap) > 0 {
			if err := validateInlineDefValueNoSecrets(scrubber, prefix+"."+cfgKey+".inputValues", "", inputValsMap); err != nil {
				return err
			}
		}
		if len(secretInputKeys) > 0 {
			for sk := range secretInputKeys {
				if sv, ok := cfgMap[sk].(string); ok && strings.TrimSpace(sv) != "" && !isAllowedVaultOrTemplateExpr(sv) {
					return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s.%s.%s (secret input) must use a vault:// handle", prefix, cfgKey, sk)
				}
				if inputValsMap != nil {
					if sv, ok := inputValsMap[sk].(string); ok && strings.TrimSpace(sv) != "" && !isAllowedVaultOrTemplateExpr(sv) {
						return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — %s.%s.inputValues.%s (secret input) must use a vault:// handle", prefix, cfgKey, sk)
					}
				}
			}
		}
	}

	return nil
}

func validateRunbookNodesInDefinition(scrubber func(string) string, def map[string]any) error {
	if def == nil {
		return nil
	}
	if nested, ok := def["definition"].(map[string]any); ok && nested != nil {
		if err := validateRunbookNodesInDefinition(scrubber, nested); err != nil {
			return err
		}
	}
	switch rawNodes := def["nodes"].(type) {
	case []any:
		for i, item := range rawNodes {
			nm, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("INVALID_ARGS: nodes[%d] must be an object", i)
			}
			if err := validateRunbookNode(scrubber, nm, i); err != nil {
				return err
			}
		}
	case []map[string]any:
		for i, nm := range rawNodes {
			if err := validateRunbookNode(scrubber, nm, i); err != nil {
				return err
			}
		}
	}
	return nil
}

// --- Wave 23 Tool: workflow_test_step (workflowDispatch; read-only direct, write/local/untrusted -> HITL) ---

func buildTestStepPreviewCommand(nodeMap map[string]any) string {
	nodeType := strings.ToLower(strings.TrimSpace(nonEmptyStr(stringArg(nodeMap, "type"), stringArg(nodeMap, "blockType"))))
	if inlineDef, ok := nodeMap["inlineDef"].(map[string]any); ok && inlineDef != nil {
		runnerMap, _ := inlineDef["runner"].(map[string]any)
		runnerKind := strings.ToLower(strings.TrimSpace(stringArg(runnerMap, "kind")))
		sourceMap, _ := runnerMap["source"].(map[string]any)
		sourceKind := strings.ToLower(strings.TrimSpace(stringArg(sourceMap, "kind")))
		return buildCustomNodeApprovalPreview(runnerKind, sourceKind, runnerMap, sourceMap)
	}
	cfgMap, _ := nodeMap["config"].(map[string]any)
	if cfgMap == nil {
		cfgMap, _ = nodeMap["params"].(map[string]any)
	}
	switch nodeType {
	case "ssh.exec", "local.exec":
		cmd := nonEmptyStr(stringArg(cfgMap, "script"), stringArg(cfgMap, "command"))
		if cmd != "" {
			return cmd
		}
	case "sftp.render":
		rp := stringArg(cfgMap, "remotePath")
		if rp != "" {
			return "sftp.render -> " + rp
		}
	}
	return fmt.Sprintf("workflow_test_step %s (%s)", nonEmptyStr(stringArg(nodeMap, "id"), "step"), nonEmptyStr(nodeType, "custom.node"))
}

func (r *CapabilityRegistry) execWorkflowTestStep(
	ctx context.Context,
	sessionID, runID string,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	port := r.resolveWorkflowStepTestPort()
	if port == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("workflow step tester unavailable")
	}

	rawNode, ok := args["node"].(map[string]any)
	if !ok || rawNode == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: workflow_test_step requires a node object")
	}
	if err := validateRunbookNode(r.scrubText, rawNode, 0); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}

	nodeCopy := cloneAgentJSONMap(rawNode)
	nodeID := strings.TrimSpace(stringArg(nodeCopy, "id"))
	if nodeID == "" {
		nodeID = "step_test_" + uuid.NewString()[:8]
		nodeCopy["id"] = nodeID
	}
	nodeType := strings.TrimSpace(nonEmptyStr(stringArg(nodeCopy, "type"), stringArg(nodeCopy, "blockType")))
	if nodeType == "" && nodeCopy["inlineDef"] != nil {
		nodeType = "custom.node"
		nodeCopy["type"] = nodeType
	}
	if nodeType == "" && strings.TrimSpace(stringArg(nodeCopy, "customNodeId")) != "" {
		nodeType = "custom.node"
		nodeCopy["type"] = nodeType
	}
	if nodeType == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: workflow_test_step node requires type, customNodeId, or inlineDef")
	}

	workflowID := strings.TrimSpace(stringArg(args, "workflowId"))
	targetHostID := strings.TrimSpace(stringArg(args, "targetHostId"))
	if targetHostID != "" {
		cleanTargetHost, verr := validateHostIDToken(r.scrubText, targetHostID, "targetHostId")
		if verr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
		}
		targetHostID = cleanTargetHost
	}
	if rawNodeHost := strings.TrimSpace(stringArg(nodeCopy, "hostId")); rawNodeHost != "" {
		cleanNodeHost, verr := validateHostIDToken(r.scrubText, rawNodeHost, "node.hostId")
		if verr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
		}
		nodeCopy["hostId"] = cleanNodeHost
		if targetHostID == "" {
			targetHostID = cleanNodeHost
		}
	}
	if targetHostID == "" && len(defaultHostIDs) > 0 {
		targetHostID = strings.TrimSpace(defaultHostIDs[0])
	}

	// Zero-trust: NEVER allow direct confirmed=true from Agent tool arguments!
	// Confirmation can ONLY happen inside Manager.ApproveHITL after explicit user approval.
	reqMap := map[string]any{
		"node":      nodeCopy,
		"confirmed": false,
	}
	if workflowID != "" {
		reqMap["workflowId"] = workflowID
	}
	if targetHostID != "" {
		reqMap["targetHostId"] = targetHostID
	}
	if inputsMap, ok := args["inputs"].(map[string]any); ok && len(inputsMap) > 0 {
		reqMap["inputs"] = cloneAgentJSONMap(inputsMap)
	}
	if priorMap, ok := args["priorStepOutputs"].(map[string]any); ok && len(priorMap) > 0 {
		reqMap["priorStepOutputs"] = cloneAgentJSONMap(priorMap)
	}
	if tweakMap, ok := args["tweakValues"].(map[string]any); ok && len(tweakMap) > 0 {
		reqMap["tweakValues"] = cloneAgentJSONMap(tweakMap)
	}

	res, err := port.TestStep(ctx, reqMap)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}

	status := strings.ToLower(strings.TrimSpace(stringArg(res, "status")))
	approvalRequired := boolArg(res, "approvalRequired")
	if status == "waiting_approval" || approvalRequired {
		if r.store == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("agent store unavailable for HITL approval")
		}
		approvalObj, _ := res["approval"].(map[string]any)
		backendApprovalID := nonEmptyStr(
			stringArg(approvalObj, "approvalId"),
			nonEmptyStr(stringArg(approvalObj, "id"), stringArg(res, "approvalId")),
		)
		scriptSHA := nonEmptyStr(stringArg(approvalObj, "scriptSha256"), stringArg(approvalObj, "sha256"))
		wfRunID := nonEmptyStr(stringArg(res, "runId"), stringArg(approvalObj, "runId"))
		nodeLabel := nonEmptyStr(stringArg(approvalObj, "nodeLabel"), nonEmptyStr(stringArg(nodeCopy, "label"), nodeID))
		summary := nonEmptyStr(
			stringArg(approvalObj, "summary"),
			fmt.Sprintf("Test workflow step %q (%s) requires security confirmation", nodeLabel, nodeType),
		)
		previewCmd := nonEmptyStr(stringArg(approvalObj, "command"), buildTestStepPreviewCommand(nodeCopy))
		if scriptSHA != "" && !strings.Contains(previewCmd, scriptSHA) {
			shortSHA := scriptSHA
			if len(shortSHA) > 12 {
				shortSHA = shortSHA[:12]
			}
			previewCmd = fmt.Sprintf("%s [sha256:%s]", previewCmd, shortSHA)
		}

		var hostIDs []string
		if targetHostID != "" {
			hostIDs = []string{targetHostID}
		}

		agentApprovalID := "hitl_" + uuid.NewString()[:12]
		scrubbedSummary := r.scrubText(summary)
		scrubbedCmd := r.scrubText(previewCmd)
		payloadMap := map[string]any{
			"request":             reqMap,
			"workflowApprovalId":  backendApprovalID,
			"workflowId":          workflowID,
			"workflowNodeId":      nodeID,
			"workflowRunId":       wfRunID,
			"hostIds":             hostIDs,
			"command":             scrubbedCmd,
			"scriptSha256":        scriptSHA,
			"riskTier":            RiskTierL2,
			"canGrantSessionHost": false,
		}
		if approvalObj != nil {
			if ek, ok := approvalObj["envKeys"]; ok {
				payloadMap["envKeys"] = ek
			}
			if sp := stringArg(approvalObj, "scriptPath"); sp != "" {
				payloadMap["scriptPath"] = sp
			}
		}
		payloadBytes, _ := json.Marshal(r.scrubAny(payloadMap))
		if _, herr := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
			ID:          agentApprovalID,
			SessionID:   sessionID,
			RunID:       runID,
			Kind:        "workflow_test_step",
			Status:      "pending",
			Summary:     scrubbedSummary,
			PayloadJSON: string(payloadBytes),
			ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
		}); herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("persist workflow_test_step HITL request: %w", herr)
		}

		state := &HITLState{
			ApprovalID:          agentApprovalID,
			RunID:               runID,
			SessionID:           sessionID,
			Kind:                "workflow_test_step",
			Status:              "pending",
			Summary:             scrubbedSummary,
			RiskTier:            RiskTierL2,
			CanGrantSessionHost: false,
			Command:             scrubbedCmd,
			HostIDs:             hostIDs,
			WorkflowID:          workflowID,
			WorkflowRunID:       wfRunID,
			WorkflowNodeID:      nodeID,
		}
		part := &UIMessagePart{
			Type:                "approval-request",
			ApprovalID:          agentApprovalID,
			ApprovalKind:        "workflow_test_step",
			Summary:             scrubbedSummary,
			Command:             scrubbedCmd,
			Risk:                "high",
			RiskTier:            RiskTierL2,
			CanGrantSessionHost: false,
			ApprovalStatus:      "pending",
			HostIDs:             hostIDs,
		}
		outRes := map[string]any{
			"status":             "awaiting_approval",
			"approvalId":         agentApprovalID,
			"approvalKind":       "workflow_test_step",
			"workflowApprovalId": backendApprovalID,
			"nodeId":             nodeID,
			"summary":            scrubbedSummary,
		}
		if scriptSHA != "" {
			outRes["scriptSha256"] = scriptSHA
		}
		if approvalObj != nil {
			outRes["approval"] = approvalObj
		}
		return toolExecOutcome{
			Result:       r.sanitizeAgentResult(outRes),
			PendingHITL:  state,
			ApprovalPart: part,
			DurationMs:   time.Since(start).Milliseconds(),
		}, nil
	}

	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(res),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// --- Approved Wave 23 HITL Execution (called from Manager.ApproveHITL) ---

func (m *Manager) executeApprovedWave23HITL(ctx context.Context, rec store.AgentHITLRecord) (map[string]any, error) {
	if rec.Kind != "workflow_test_step" {
		return nil, fmt.Errorf("%w: unsupported Wave 23 HITL kind %q", ErrInvalidInput, rec.Kind)
	}
	port := m.resolveWorkflowStepTestPort()
	if port == nil {
		return nil, errors.New("workflow step tester unavailable")
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(rec.PayloadJSON), &payload); err != nil || payload == nil {
		return nil, fmt.Errorf("%w: malformed HITL payload for workflow_test_step", ErrInvalidInput)
	}
	reqMap, _ := payload["request"].(map[string]any)
	if reqMap == nil {
		return nil, fmt.Errorf("%w: missing workflow_test_step request payload", ErrInvalidInput)
	}
	nodeMap, _ := reqMap["node"].(map[string]any)
	if err := validateRunbookNode(m.scrubText, nodeMap, 0); err != nil {
		return nil, err
	}

	confirmedReq := cloneAgentJSONMap(reqMap)
	confirmedReq["confirmed"] = true
	if wfApprovalID := strings.TrimSpace(stringArg(payload, "workflowApprovalId")); wfApprovalID != "" {
		confirmedReq["approvalId"] = wfApprovalID
	} else {
		confirmedReq["approvalId"] = rec.ID
	}

	res, err := port.TestStep(ctx, confirmedReq)
	if err != nil {
		return nil, errors.New(m.scrubText(err.Error()))
	}
	if sanitized, ok := m.sanitizeAgentResult(res).(map[string]any); ok {
		return sanitized, nil
	}
	return map[string]any{"status": "completed", "result": m.sanitizeAgentResult(res)}, nil
}

func cloneAgentJSONMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		out := make(map[string]any, len(in))
		for k, v := range in {
			out[k] = v
		}
		return out
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil || out == nil {
		return map[string]any{}
	}
	return out
}
