package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"routehelm/internal/config"
	"routehelm/internal/store"
)

func (r *CapabilityRegistry) appendWave25ToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	if caps.WorkflowEdit {
		defs = append(defs,
			LLMToolDef{
				Name:        "workflow_update",
				Description: "Incrementally update an existing saved workflow by workflowId: rename title/description, change static targetHostIds or dynamic hostSelector, update Cron schedule or batchFirstGuard, or add/update/remove steps. Automatically invalidates any previous TrustDigest so modified write workflows require one-time Trust Overview confirmation before running, broadcasts workflow:updated, and returns a plain-language diff summary. Plaintext secrets are strictly forbidden and host IDs must match real managed hosts.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workflowId":      map[string]any{"type": "string", "description": "Saved workflow ID to update (use attached active workflow context if present)"},
						"name":            map[string]any{"type": "string", "description": "Optional new workflow title"},
						"description":     map[string]any{"type": "string", "description": "Optional new workflow description"},
						"targetHostIds":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional static real managed host IDs"},
						"hostSelector":    map[string]any{"type": "object", "description": "Optional host selector { mode: \"static\"|\"dynamic\", hostIds?, tags?, regions?, onlineOnly? }"},
						"cronExpr":        map[string]any{"type": "string", "description": "Optional 5-field Cron expression"},
						"cronEnabled":     map[string]any{"type": "boolean", "description": "Optional toggle for Cron schedule"},
						"batchFirstGuard": map[string]any{"type": "boolean", "description": "Optional 1st-host guard for multi-host write workflows"},
						"addSteps":        map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Optional new step nodes to add ({ id?, type, label, hostId?, section?, config?, customNodeId?, inlineDef?, policy?, insertAt? })"},
						"updateSteps":     map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Optional patches for existing steps ({ nodeId, label?, hostId?, section?, config?, configPatch?, inlineDef?, policy? })"},
						"removeStepIds":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional step node IDs to remove"},
					},
					"required": []string{"workflowId"},
				},
			},
			LLMToolDef{
				Name:        "workflow_distill_from_chat",
				Description: "Distill successful operational tool executions from the current (or specified) Agent chat session into a persisted draft workflow (isDraftFromChat=true, untrusted until user reviews & trusts). Use this when the user runs /flow or asks in natural language to save what just succeeded as a reusable workflow.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"sessionId": map[string]any{"type": "string", "description": "Optional session ID (defaults to current chat session)"},
						"name":      map[string]any{"type": "string", "description": "Optional title for the distilled draft workflow"},
						"prompt":    map[string]any{"type": "string", "description": "Optional natural-language focus or description from the user"},
						"locale":    map[string]any{"type": "string", "enum": []string{"zh-CN", "en-US"}, "description": "Optional locale for generated draft labels"},
					},
				},
			},
		)
	}
	return defs
}

// --- Port resolver (explicit setter OR automatic interface upgrade) ---

func (r *CapabilityRegistry) resolveWorkflowWave25Port() WorkflowWave25Port {
	if r.workflowWave25Port != nil {
		return r.workflowWave25Port
	}
	if p, ok := r.workflowManagePort.(WorkflowWave25Port); ok {
		return p
	}
	if p, ok := r.workflowPort.(WorkflowWave25Port); ok {
		return p
	}
	return nil
}

// --- HostSelector Validation (shared by workflow_draft / workflow_save / workflow_update) ---

func validateAndNormalizeHostSelector(
	ctx context.Context,
	st *store.Store,
	scrubber func(string) string,
	raw any,
	checkExistence bool,
) (map[string]any, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	sel, ok := raw.(map[string]any)
	if !ok {
		return nil, true, errors.New("INVALID_ARGS: hostSelector must be an object")
	}
	out := cloneAgentJSONMap(sel)
	mode := strings.ToLower(strings.TrimSpace(stringArg(out, "mode")))
	if mode == "" {
		mode = "static"
	}
	if mode != "static" && mode != "dynamic" {
		return nil, true, fmt.Errorf("INVALID_ARGS: hostSelector.mode %q must be \"static\" or \"dynamic\"", mode)
	}
	out["mode"] = mode

	if cleanedIDs, present, err := normalizeAndValidateHostIDList(ctx, st, scrubber, out["hostIds"], "hostSelector.hostIds", checkExistence); err != nil {
		return nil, true, err
	} else if present {
		out["hostIds"] = cleanedIDs
	}

	validateStringTagList := func(field string) error {
		v, exists := out[field]
		if !exists || v == nil {
			return nil
		}
		items := stringSliceArg(out, field)
		clean := make([]string, 0, len(items))
		seen := map[string]struct{}{}
		for i, item := range items {
			t := strings.TrimSpace(item)
			if t == "" {
				continue
			}
			if utf8.RuneCountInString(t) > 64 || strings.ContainsAny(item, "\r\n\x00") {
				return fmt.Errorf("INVALID_ARGS: hostSelector.%s[%d] must be single-line <=64 chars", field, i)
			}
			if containsPlaintextSecretText(scrubber, t) {
				return fmt.Errorf("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — hostSelector.%s[%d] must not contain secrets", field, i)
			}
			key := strings.ToLower(t)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			clean = append(clean, t)
		}
		out[field] = clean
		return nil
	}
	if err := validateStringTagList("tags"); err != nil {
		return nil, true, err
	}
	if err := validateStringTagList("regions"); err != nil {
		return nil, true, err
	}
	return out, true, nil
}

// --- Wave 25 Tool 1: workflow_update (incremental edit + trust invalidation) ---

func extractObjectSlice(raw any, field string) ([]map[string]any, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	switch x := raw.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(x))
		for _, m := range x {
			out = append(out, cloneAgentJSONMap(m))
		}
		return out, true, nil
	case []any:
		out := make([]map[string]any, 0, len(x))
		for i, item := range x {
			m, ok := item.(map[string]any)
			if !ok || m == nil {
				return nil, true, fmt.Errorf("INVALID_ARGS: %s[%d] must be an object", field, i)
			}
			out = append(out, cloneAgentJSONMap(m))
		}
		return out, true, nil
	default:
		return nil, true, fmt.Errorf("INVALID_ARGS: %s must be an array of objects", field)
	}
}

func (r *CapabilityRegistry) execWorkflowUpdate(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	w25 := r.resolveWorkflowWave25Port()
	if w25 == nil || r.workflowManagePort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("workflow update port unavailable")
	}

	wfID := nonEmptyStr(stringArg(args, "workflowId"), stringArg(args, "id"))
	if wfID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: workflow_update requires workflowId")
	}

	rawDef, err := w25.GetWorkflowDefinition(ctx, wfID)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	if rawDef == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("workflow %q not found", wfID)
	}
	def := cloneAgentJSONMap(rawDef)
	if boolArg(def, "isOfficial") {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: official workflow templates are read-only; clone via workflow_save(action=clone_template) first")
	}

	var diffs []string

	// 1. Metadata updates (name / description)
	if rawName, exists := args["name"]; exists && rawName != nil {
		newName := strings.TrimSpace(stringArg(args, "name"))
		if newName == "" || utf8.RuneCountInString(newName) > 120 || strings.ContainsAny(newName, "\r\n\x00") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: name must be non-empty, single-line, <=120 chars")
		}
		if containsPlaintextSecretText(r.scrubText, newName) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — workflow name must not contain secrets")
		}
		oldName := stringArg(def, "name")
		def["name"] = newName
		if oldName != newName {
			diffs = append(diffs, fmt.Sprintf("Renamed workflow %q -> %q", oldName, newName))
		}
	}
	if rawDesc, exists := args["description"]; exists && rawDesc != nil {
		newDesc := strings.TrimSpace(stringArg(args, "description"))
		if containsPlaintextSecretText(r.scrubText, newDesc) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — workflow description must not contain secrets")
		}
		def["description"] = newDesc
		diffs = append(diffs, "Updated workflow description")
	}

	// 2. Host bindings (targetHostIds & hostSelector)
	if rawTH, exists := args["targetHostIds"]; exists && rawTH != nil {
		cleaned, _, herr := normalizeAndValidateHostIDList(ctx, r.store, r.scrubText, rawTH, "targetHostIds", true)
		if herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
		}
		def["targetHostIds"] = cleaned
		if existingSel, ok := def["hostSelector"].(map[string]any); ok && strings.EqualFold(stringArg(existingSel, "mode"), "static") {
			existingSel["hostIds"] = cleaned
		}
		diffs = append(diffs, fmt.Sprintf("Updated bound hosts (%d): %s", len(cleaned), strings.Join(cleaned, ", ")))
	}
	if rawSel, exists := args["hostSelector"]; exists && rawSel != nil {
		sel, _, serr := validateAndNormalizeHostSelector(ctx, r.store, r.scrubText, rawSel, true)
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, serr
		}
		def["hostSelector"] = sel
		if strings.EqualFold(stringArg(sel, "mode"), "static") {
			if hids := stringSliceArg(sel, "hostIds"); len(hids) > 0 {
				def["targetHostIds"] = hids
			}
			diffs = append(diffs, fmt.Sprintf("Set static host selector (%d host(s))", len(stringSliceArg(sel, "hostIds"))))
		} else {
			diffs = append(diffs, fmt.Sprintf("Set dynamic host selector (tags=%v, regions=%v, onlineOnly=%t)",
				stringSliceArg(sel, "tags"), stringSliceArg(sel, "regions"), boolArg(sel, "onlineOnly")))
		}
	}

	// 3. Schedule & BatchFirstGuard
	if _, hasCronExpr := args["cronExpr"]; hasCronExpr {
		def["cronExpr"] = strings.TrimSpace(stringArg(args, "cronExpr"))
		diffs = append(diffs, fmt.Sprintf("Updated Cron expression to %q", stringArg(def, "cronExpr")))
	}
	if _, hasCronEn := args["cronEnabled"]; hasCronEn {
		en := boolArg(args, "cronEnabled")
		def["cronEnabled"] = en
		diffs = append(diffs, fmt.Sprintf("Set Cron schedule enabled=%t", en))
	}
	if boolArg(def, "cronEnabled") && len(strings.Fields(stringArg(def, "cronExpr"))) != 5 {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: cronExpr must be a valid 5-field cron expression when cronEnabled=true")
	}
	if _, hasGuard := args["batchFirstGuard"]; hasGuard {
		g := boolArg(args, "batchFirstGuard")
		def["batchFirstGuard"] = g
		diffs = append(diffs, fmt.Sprintf("Set multi-host 1st-host guard=%t", g))
	}

	// Extract current nodes & edges slices for step mutations
	nodes, _, err := extractObjectSlice(def["nodes"], "nodes")
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	edges, _, _ := extractObjectSlice(def["edges"], "edges")

	// 4. Update existing steps
	if patchSteps, present, perr := extractObjectSlice(args["updateSteps"], "updateSteps"); perr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, perr
	} else if present {
		for _, p := range patchSteps {
			targetID := nonEmptyStr(stringArg(p, "nodeId"), stringArg(p, "id"))
			if targetID == "" {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: updateSteps entry requires nodeId")
			}
			idx := -1
			for i, n := range nodes {
				if strings.EqualFold(stringArg(n, "id"), targetID) {
					idx = i
					break
				}
			}
			if idx < 0 {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: step %q not found in workflow %q", targetID, wfID)
			}
			node := nodes[idx]
			if v, ok := p["label"]; ok && v != nil {
				node["label"] = strings.TrimSpace(stringArg(p, "label"))
			}
			if v, ok := p["hostId"]; ok {
				if v == nil {
					node["hostId"] = ""
				} else {
					node["hostId"] = v
				}
			}
			if v, ok := p["section"]; ok {
				node["section"] = v
			}
			if cfgFull, ok := p["config"].(map[string]any); ok && cfgFull != nil {
				node["config"] = cloneAgentJSONMap(cfgFull)
			}
			if cfgPatch, ok := p["configPatch"].(map[string]any); ok && cfgPatch != nil {
				curCfg, _ := node["config"].(map[string]any)
				if curCfg == nil {
					curCfg = map[string]any{}
				}
				for ck, cv := range cfgPatch {
					curCfg[ck] = cv
				}
				node["config"] = curCfg
			}
			if inl, ok := p["inlineDef"].(map[string]any); ok && inl != nil {
				node["inlineDef"] = cloneAgentJSONMap(inl)
			}
			if pol, ok := p["policy"].(map[string]any); ok && pol != nil {
				curPol, _ := node["policy"].(map[string]any)
				if curPol == nil {
					curPol = map[string]any{}
				}
				for pk, pv := range pol {
					curPol[pk] = pv
				}
				node["policy"] = curPol
			}
			nodes[idx] = node
			diffs = append(diffs, fmt.Sprintf("Updated step %q (%s)", nonEmptyStr(stringArg(node, "label"), targetID), targetID))
		}
	}

	// 5. Remove steps by ID (bridging single linear predecessors -> successors cleanly)
	if rawRem, exists := args["removeStepIds"]; exists && rawRem != nil {
		remIDs := stringSliceArg(args, "removeStepIds")
		remSet := map[string]bool{}
		for _, rid := range remIDs {
			clean := strings.TrimSpace(rid)
			if clean != "" {
				remSet[clean] = true
			}
		}
		if len(remSet) > 0 {
			kept := make([]map[string]any, 0, len(nodes))
			removedCount := 0
			for _, n := range nodes {
				nid := stringArg(n, "id")
				if remSet[nid] {
					removedCount++
					diffs = append(diffs, fmt.Sprintf("Removed step %q (%s)", nonEmptyStr(stringArg(n, "label"), nid), nid))
					continue
				}
				kept = append(kept, n)
			}
			if removedCount == 0 {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: none of removeStepIds %v exist in workflow %q", remIDs, wfID)
			}
			nodes = kept
			keptEdges := make([]map[string]any, 0, len(edges))
			inPreds := map[string][]string{}
			outSuccs := map[string][]string{}
			seenEdgePair := map[string]bool{}
			for _, e := range edges {
				src := nonEmptyStr(stringArg(e, "source"), stringArg(e, "fromNodeId"))
				dst := nonEmptyStr(stringArg(e, "target"), stringArg(e, "toNodeId"))
				if remSet[src] || remSet[dst] {
					if remSet[dst] && !remSet[src] && src != "" {
						inPreds[dst] = append(inPreds[dst], src)
					}
					if remSet[src] && !remSet[dst] && dst != "" {
						outSuccs[src] = append(outSuccs[src], dst)
					}
					continue
				}
				seenEdgePair[src+"->"+dst] = true
				keptEdges = append(keptEdges, e)
			}
			// Bridge single linear predecessors -> successors cleanly when middle steps are removed.
			for remID := range remSet {
				for _, p := range inPreds[remID] {
					for _, s := range outSuccs[remID] {
						if p == s || seenEdgePair[p+"->"+s] {
							continue
						}
						seenEdgePair[p+"->"+s] = true
						keptEdges = append(keptEdges, map[string]any{
							"id":           "e_" + p + "_" + s,
							"source":       p,
							"sourceHandle": "out",
							"target":       s,
						})
					}
				}
			}
			edges = keptEdges
		}
	}

	// 6. Add new steps
	if newSteps, present, aerr := extractObjectSlice(args["addSteps"], "addSteps"); aerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, aerr
	} else if present {
		for _, ns := range newSteps {
			nid := strings.TrimSpace(stringArg(ns, "id"))
			if nid == "" {
				nid = "step_" + uuid.NewString()[:8]
				ns["id"] = nid
			}
			if stringArg(ns, "type") == "" && (ns["inlineDef"] != nil || stringArg(ns, "customNodeId") != "") {
				ns["type"] = "custom.node"
			}
			insertAt := intArg(ns, "insertAt", -1)
			delete(ns, "insertAt")

			prevTailID := ""
			if len(nodes) > 0 {
				prevTailID = stringArg(nodes[len(nodes)-1], "id")
			}
			if insertAt >= 0 && insertAt < len(nodes) {
				nodes = append(nodes, nil)
				copy(nodes[insertAt+1:], nodes[insertAt:])
				nodes[insertAt] = ns
			} else {
				nodes = append(nodes, ns)
				if prevTailID != "" && prevTailID != nid {
					edges = append(edges, map[string]any{
						"id":           "e_" + prevTailID + "_" + nid,
						"source":       prevTailID,
						"sourceHandle": "out",
						"target":       nid,
					})
				}
			}
			diffs = append(diffs, fmt.Sprintf("Added step %q (%s)", nonEmptyStr(stringArg(ns, "label"), nid), nid))
		}
	}

	if len(diffs) == 0 {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: workflow_update requires at least one change (name, description, targetHostIds, hostSelector, cronExpr, cronEnabled, batchFirstGuard, addSteps, updateSteps, or removeStepIds)")
	}

	// Reattach updated nodes & edges as []any for uniform JSON validation
	nodesAny := make([]any, len(nodes))
	for i, n := range nodes {
		nodesAny[i] = n
	}
	edgesAny := make([]any, len(edges))
	for i, e := range edges {
		edgesAny[i] = e
	}
	def["nodes"] = nodesAny
	def["edges"] = edgesAny

	// Full Zero-Trust validation BEFORE persistence
	if verr := validateRunbookNodesInDefinition(r.scrubText, def); verr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
	}
	if herr := validateWorkflowHostBindings(ctx, r.store, r.scrubText, def, true); herr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
	}
	if r.workflowPort != nil {
		if valid, issues, verr := r.workflowPort.ValidateDraft(def); !valid || verr != nil {
			msg := strings.Join(issues, "; ")
			if verr != nil && msg == "" {
				msg = verr.Error()
			}
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: updated workflow failed validation: %s", msg)
		}
	}

	// Explicitly invalidate old TrustDigest so modified workflows MUST be re-reviewed before running write steps!
	def["trustedDigest"] = ""
	def["trustedAt"] = ""
	def["isTrusted"] = false
	def["trustReason"] = "modified"

	saved, serr := r.workflowManagePort.SaveWorkflow(ctx, def)
	if serr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
	}

	savedID := nonEmptyStr(stringArg(saved, "id"), wfID)
	savedName := nonEmptyStr(stringArg(saved, "name"), stringArg(def, "name"))
	boundHosts := stringSliceArg(def, "targetHostIds")
	savedTrusted := boolArg(saved, "isTrusted")
	return toolExecOutcome{
		Result: r.sanitizeAgentResult(map[string]any{
			"status":           "updated",
			"workflowId":       savedID,
			"name":             savedName,
			"isTrusted":        savedTrusted,
			"trustInvalidated": !savedTrusted,
			"diffs":            diffs,
			"diffSummary":      strings.Join(diffs, "; "),
			"stepCount":        len(nodes),
			"boundHostCount":   len(boundHosts),
			"workflow":         saved,
		}),
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// --- Wave 25 Tool 2: workflow_distill_from_chat (/flow & natural-language distillation) ---

func (r *CapabilityRegistry) execWorkflowDistillFromChat(
	ctx context.Context,
	sessionID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	w25 := r.resolveWorkflowWave25Port()
	if w25 == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("workflow chat distillation unavailable")
	}

	sid := nonEmptyStr(stringArg(args, "sessionId"), strings.TrimSpace(sessionID))
	if sid == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: workflow_distill_from_chat requires an active sessionId")
	}
	name := strings.TrimSpace(nonEmptyStr(stringArg(args, "name"), stringArg(args, "title")))
	if name != "" {
		if utf8.RuneCountInString(name) > 120 || strings.ContainsAny(name, "\r\n\x00") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: workflow name must be single-line <=120 chars")
		}
		if containsPlaintextSecretText(r.scrubText, name) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — workflow name must not contain secrets")
		}
	}
	prompt := strings.TrimSpace(nonEmptyStr(stringArg(args, "prompt"), stringArg(args, "userInstruction")))
	locale := strings.TrimSpace(stringArg(args, "locale"))
	if locale == "" && r.cfg != nil {
		locale = strings.TrimSpace(r.cfg.Get().UI.Locale)
	}
	if locale == "" {
		locale = "zh-CN"
	}

	reqMap := map[string]any{
		"sessionId": sid,
		"locale":    locale,
	}
	if name != "" {
		reqMap["name"] = name
	}
	if prompt != "" {
		reqMap["prompt"] = r.scrubText(prompt)
	}

	res, err := w25.DistillWorkflowFromSession(ctx, reqMap)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}

	out := cloneAgentJSONMap(res)
	wfObj, _ := out["workflow"].(map[string]any)
	out["status"] = "distilled"
	out["isDraftFromChat"] = true
	out["isTrusted"] = false
	if stringArg(out, "workflowId") == "" {
		out["workflowId"] = nonEmptyStr(stringArg(wfObj, "id"), stringArg(out, "id"))
	}
	if stringArg(out, "workflowName") == "" {
		out["workflowName"] = nonEmptyStr(stringArg(wfObj, "name"), nonEmptyStr(stringArg(out, "name"), name))
	}
	if _, hasRetained := out["retainedStepCount"]; !hasRetained && wfObj != nil {
		if nodes, ok := wfObj["nodes"].([]any); ok {
			out["retainedStepCount"] = len(nodes)
		}
	}
	if _, hasNoise := out["filteredNoiseCount"]; !hasNoise {
		out["filteredNoiseCount"] = 0
	}
	if _, hasHosts := out["boundHosts"]; !hasHosts && wfObj != nil {
		out["boundHosts"] = stringSliceArg(wfObj, "targetHostIds")
	}
	if _, hasSteps := out["steps"]; !hasSteps && wfObj != nil {
		out["steps"] = wfObj["nodes"]
	}

	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(out),
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// --- Wave 25 Trust-Aware Direct workflow_run ---

func (r *CapabilityRegistry) execTrustAwareWorkflowRun(
	ctx context.Context,
	w25 WorkflowWave25Port,
	workflowID string,
	args map[string]any,
	cfg config.Settings,
	start time.Time,
) (toolExecOutcome, error) {
	// Only override hostIds when explicitly requested; otherwise let the saved
	// workflow use its own TargetHostIDs / dynamic HostSelector.
	var explicitHostIDs []string
	if rawTH, exists := args["hostIds"]; exists && rawTH != nil {
		cleaned, _, herr := normalizeAndValidateHostIDList(ctx, r.store, r.scrubText, rawTH, "hostIds", true)
		if herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
		}
		explicitHostIDs = cleaned
	} else if single := strings.TrimSpace(stringArg(args, "hostId")); single != "" {
		cleaned, _, herr := normalizeAndValidateHostIDList(ctx, r.store, r.scrubText, []string{single}, "hostId", true)
		if herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
		}
		explicitHostIDs = cleaned
	}

	overview, oerr := w25.GetTrustOverview(ctx, workflowID)
	if oerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(oerr.Error()))
	}
	isTrusted := boolArg(overview, "isTrusted")
	requiresTrust := boolArg(overview, "requiresTrust")
	hasWrite := boolArg(overview, "hasMutatingSteps") || boolArg(overview, "hasLocalSteps") || boolArg(overview, "hasWriteSteps") || boolArg(overview, "scriptDrifted")
	wfName := nonEmptyStr(stringArg(overview, "workflowName"), stringArg(overview, "name"))
	trustReason := nonEmptyStr(stringArg(overview, "reason"), stringArg(overview, "trustReason"))

	// Untrusted write/local workflow OR scriptDrifted -> never execute silently; surface TrustOverview for 1-click user trust!
	// Note: TrustOverview.RequiresTrust stays true for trusted mutating workflows (meaning "contains write/local steps"),
	// so trusted versions (isTrusted=true && !scriptDrifted) MUST proceed directly to RunTrustedWorkflow.
	if (!isTrusted && (requiresTrust || hasWrite)) || boolArg(overview, "scriptDrifted") {
		resOut := map[string]any{
			"status":        "waiting_trust",
			"trustRequired": true,
			"workflowId":    workflowID,
			"workflowName":  wfName,
			"trustReason":   trustReason,
			"currentDigest": stringArg(overview, "currentDigest"),
			"trustOverview": overview,
		}
		copyPreFlightFields(resOut, overview)
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(resOut),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	mode := nonEmptyStr(stringArg(args, "strategy"), stringArg(args, "mode"))
	if mode == "" {
		mode = cfg.Workflow.DefaultMode
	}
	failPolicy := stringArg(args, "failPolicy")
	if failPolicy == "" {
		failPolicy = cfg.Workflow.DefaultFailPolicy
	}
	var inputs map[string]any
	if rawInputs, ok := args["inputs"].(map[string]any); ok && len(rawInputs) > 0 {
		inputs = cloneAgentJSONMap(rawInputs)
	}
	if boolArg(args, "skipProbeIfUnready") {
		if inputs == nil {
			inputs = map[string]any{}
		}
		inputs["skipProbeIfUnready"] = true
	}

	runRes, rerr := w25.RunTrustedWorkflow(ctx, workflowID, inputs, explicitHostIDs, mode, failPolicy)
	if rerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(rerr.Error()))
	}

	runStatus := strings.ToLower(strings.TrimSpace(stringArg(runRes, "status")))
	if runStatus == "waiting_trust" || boolArg(runRes, "trustRequired") {
		ov := overview
		if nested, ok := runRes["trustOverview"].(map[string]any); ok && nested != nil {
			ov = nested
		}
		resOut := map[string]any{
			"status":        "waiting_trust",
			"trustRequired": true,
			"workflowId":    workflowID,
			"workflowName":  nonEmptyStr(stringArg(runRes, "workflowName"), wfName),
			"trustOverview": ov,
		}
		copyPreFlightFields(resOut, ov)
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(resOut),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	out := map[string]any{
		"status":       nonEmptyStr(stringArg(runRes, "status"), "completed"),
		"autoExecuted": true,
		"workflowId":   workflowID,
		"workflowName": nonEmptyStr(stringArg(runRes, "workflowName"), wfName),
		"runId":        nonEmptyStr(stringArg(runRes, "runId"), stringArg(runRes, "id")),
		"run":          runRes,
	}
	if inputs != nil && boolArg(inputs, "skipProbeIfUnready") {
		out["skipProbeIfUnready"] = true
	}
	copyPreFlightFields(out, overview)
	copyPreFlightFields(out, runRes)
	for _, k := range []string{"durationMs", "hostCount", "passedHosts", "failedHosts", "failedHostIds", "summary", "stoppedEarlyByAi", "stoppedEarlyByAI"} {
		if v, ok := runRes[k]; ok {
			out[k] = v
		}
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(out),
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}
