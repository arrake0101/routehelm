package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"routehelm/internal/store"
)

var (
	ErrTrustDigestMismatch = errors.New("workflow trust digest mismatch")
)

type trustNodeDigestMeta struct {
	NodeID       string
	ScriptPath   string
	ScriptSHA256 string
	Drifted      bool
	Missing      bool
}

// ResolveHostSelector resolves either a static list of host IDs or a dynamic filter
// (tags, regions, onlineOnly) against current store hosts. Shared 1:1 across PreviewStepPlan,
// PreviewWorkflowPlan, GetTrustOverview, and RunWorkflow!
func (m *Manager) ResolveHostSelector(ctx context.Context, sel HostSelector) ([]ResolvedHostTarget, error) {
	mode := strings.ToLower(strings.TrimSpace(sel.Mode))
	if mode == "" {
		mode = "static"
	}
	if mode == "dynamic" {
		if m == nil || m.store == nil {
			return []ResolvedHostTarget{}, nil
		}
		allHosts, err := m.store.ListHosts(ctx)
		if err != nil {
			return nil, err
		}
		wantTags := lowerSet(sel.Tags)
		wantRegions := lowerSet(sel.Regions)
		out := make([]ResolvedHostTarget, 0)
		for _, h := range allHosts {
			if sel.OnlineOnly && !strings.EqualFold(strings.TrimSpace(h.Status), "online") {
				continue
			}
			if len(wantRegions) > 0 {
				if !wantRegions[strings.ToLower(strings.TrimSpace(h.Region))] {
					continue
				}
			}
			hTags := collectHostMatchableTags(h)
			if len(wantTags) > 0 {
				matched := false
				for _, t := range hTags {
					if wantTags[strings.ToLower(strings.TrimSpace(t))] {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
			out = append(out, hostRecordToResolvedTarget(h, true))
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Name != out[j].Name {
				return out[i].Name < out[j].Name
			}
			return out[i].ID < out[j].ID
		})
		return out, nil
	}

	// Static mode
	ids := dedupeTrimmedStrings(sel.HostIDs)
	hosts, _ := m.lookupResolvedHosts(ctx, ids, true, "en-US")
	if hosts == nil {
		hosts = []ResolvedHostTarget{}
	}
	return hosts, nil
}

// resolveDefinitionHosts resolves the playbook-level target hosts via HostSelector (dynamic/static)
// with backward-compatible fallback to Definition.TargetHostIDs.
func (m *Manager) resolveDefinitionHosts(ctx context.Context, def Definition, locale string) ([]ResolvedHostTarget, []string, []string) {
	if def.HostSelector != nil && strings.EqualFold(strings.TrimSpace(def.HostSelector.Mode), "dynamic") {
		targets, err := m.ResolveHostSelector(ctx, *def.HostSelector)
		if err != nil {
			return []ResolvedHostTarget{}, nil, []string{m.scrubStr(err.Error())}
		}
		ids := make([]string, 0, len(targets))
		for _, t := range targets {
			ids = append(ids, t.ID)
		}
		return targets, ids, nil
	}
	ids := dedupeTrimmedStrings(def.TargetHostIDs)
	if len(ids) == 0 && def.HostSelector != nil {
		ids = dedupeTrimmedStrings(def.HostSelector.HostIDs)
	}
	targets, warns := m.lookupResolvedHosts(ctx, ids, true, locale)
	return targets, ids, warns
}

// ComputeWorkflowTrustDigest computes the canonical SHA-256 content fingerprint of a workflow's
// executable substance (steps, order/edges, execution parameters, policies, target scope,
// BatchFirstGuard, and live disk SHA-256 of any bound local_file / local_bundle scripts).
// Non-functional metadata (name, description, canvas coordinates, timestamps, cron schedule)
// is excluded, and ZERO plaintext Vault secrets ever enter the hash!
func (m *Manager) loadRawDefinitionNoEnrich(ctx context.Context, id string) (Definition, bool) {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return Definition{}, false
	}
	if tpl, ok := FindOfficialTemplate(clean); ok {
		return tpl.Definition, true
	}
	if m == nil || m.store == nil {
		return Definition{}, false
	}
	rec, err := m.store.GetWorkflow(ctx, clean)
	if err != nil {
		return Definition{}, false
	}
	return recordToDefinition(rec), true
}

func (m *Manager) ComputeWorkflowTrustDigest(ctx context.Context, def Definition) (string, map[string]trustNodeDigestMeta, bool) {
	visited := map[string]bool{}
	if id := strings.TrimSpace(def.ID); id != "" {
		visited[id] = true
	}
	return m.computeWorkflowTrustDigestVisited(ctx, def, visited, 0)
}

func (m *Manager) computeWorkflowTrustDigestVisited(
	ctx context.Context,
	rawDef Definition,
	visited map[string]bool,
	depth int,
) (string, map[string]trustNodeDigestMeta, bool) {
	def := NormalizeDefinition(rawDef)
	metaByNode := make(map[string]trustNodeDigestMeta, len(def.Nodes))
	anyScriptDrifted := false

	type canonicalEdge struct {
		Source       string `json:"source"`
		SourceHandle string `json:"sourceHandle"`
		Target       string `json:"target"`
		TargetHandle string `json:"targetHandle"`
	}
	edges := make([]canonicalEdge, 0, len(def.Edges))
	for _, e := range def.Edges {
		edges = append(edges, canonicalEdge{
			Source:       strings.TrimSpace(e.Source),
			SourceHandle: strings.TrimSpace(e.SourceHandle),
			Target:       strings.TrimSpace(e.Target),
			TargetHandle: strings.TrimSpace(e.TargetHandle),
		})
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].Source != edges[j].Source {
			return edges[i].Source < edges[j].Source
		}
		if edges[i].SourceHandle != edges[j].SourceHandle {
			return edges[i].SourceHandle < edges[j].SourceHandle
		}
		if edges[i].Target != edges[j].Target {
			return edges[i].Target < edges[j].Target
		}
		return edges[i].TargetHandle < edges[j].TargetHandle
	})

	type canonicalNode struct {
		ID               string                 `json:"id"`
		Type             string                 `json:"type"`
		CustomNodeID     string                 `json:"customNodeId,omitempty"`
		HostID           string                 `json:"hostId,omitempty"`
		Target           string                 `json:"target,omitempty"`
		ParentID         string                 `json:"parentId,omitempty"`
		ConcurrencyKey   string                 `json:"concurrencyKey,omitempty"`
		ConcurrencyLimit int                    `json:"concurrencyLimit,omitempty"`
		Policy           ExecPolicy             `json:"policy"`
		Config           map[string]any         `json:"config,omitempty"`
		CustomRunner     any                    `json:"customRunner,omitempty"`
		CustomInputs     []CustomNodeInputField `json:"customInputs,omitempty"`
		CustomOutputs    []CustomNodeOutputSpec `json:"customOutputs,omitempty"`
		CustomRisk       string                 `json:"customRisk,omitempty"`
		LiveScriptPath   string                 `json:"liveScriptPath,omitempty"`
		LiveScriptSHA256 string                 `json:"liveScriptSha256,omitempty"`
		SubflowDigest    string                 `json:"subflowDigest,omitempty"`
	}

	nodes := make([]canonicalNode, 0, len(def.Nodes))
	for _, n := range def.Nodes {
		cn := canonicalNode{
			ID:               n.ID,
			Type:             n.Type,
			CustomNodeID:     n.CustomNodeID,
			HostID:           n.HostID,
			Target:           n.Target,
			ParentID:         n.ParentID,
			ConcurrencyKey:   n.ConcurrencyKey,
			ConcurrencyLimit: n.ConcurrencyLimit,
			Policy:           n.Policy,
			Config:           n.Config,
		}
		if n.Type == CustomNodeType || n.InlineDef != nil {
			if cdef, ok, err := ResolveNodeCustomDef(n, m.CustomNodes()); err == nil && ok {
				cn.CustomRisk = strings.TrimSpace(cdef.RiskLevel)
				cn.CustomRunner = cdef.Runner
				cn.CustomInputs = cdef.Inputs
				cn.CustomOutputs = cdef.Outputs
				if src := cdef.Runner.Source; src != nil {
					switch strings.TrimSpace(src.Kind) {
					case "local_file":
						meta := InspectLocalScriptMeta(src.LocalPath, false, m.scrubStr)
						cn.LiveScriptPath = strings.TrimSpace(src.LocalPath)
						cn.LiveScriptSHA256 = strings.TrimSpace(meta.SHA256)
						missing := !meta.Exists || meta.Error != ""
						drifted := missing
						if !drifted {
							if trusted := strings.TrimSpace(src.TrustedSHA256); trusted != "" && (meta.SHA256 == "" || !strings.EqualFold(trusted, meta.SHA256)) {
								drifted = true
							}
						}
						if drifted {
							anyScriptDrifted = true
						}
						metaByNode[n.ID] = trustNodeDigestMeta{
							NodeID:       n.ID,
							ScriptPath:   cn.LiveScriptPath,
							ScriptSHA256: cn.LiveScriptSHA256,
							Drifted:      drifted,
							Missing:      missing,
						}
					case "local_bundle":
						meta := InspectLocalScriptMeta(src.LocalDir, true, m.scrubStr)
						cn.LiveScriptPath = strings.TrimSpace(src.LocalDir)
						cn.LiveScriptSHA256 = strings.TrimSpace(meta.SHA256)
						missing := !meta.Exists || meta.Error != ""
						drifted := missing
						if !drifted {
							if trusted := strings.TrimSpace(src.TrustedSHA256); trusted != "" && (meta.SHA256 == "" || !strings.EqualFold(trusted, meta.SHA256)) {
								drifted = true
							}
						}
						if drifted {
							anyScriptDrifted = true
						}
						metaByNode[n.ID] = trustNodeDigestMeta{
							NodeID:       n.ID,
							ScriptPath:   cn.LiveScriptPath,
							ScriptSHA256: cn.LiveScriptSHA256,
							Drifted:      drifted,
							Missing:      missing,
						}
					}
				}
				if strings.TrimSpace(cdef.Runner.Kind) == "subflow" && depth < maxSubflowDepth {
					subID := strings.TrimSpace(cdef.Runner.SubflowWorkflowID)
					if subID != "" && !visited[subID] {
						if subDef, okSub := m.loadRawDefinitionNoEnrich(ctx, subID); okSub {
							nextVis := make(map[string]bool, len(visited)+1)
							for k, v := range visited {
								nextVis[k] = v
							}
							nextVis[subID] = true
							subDigest, _, subDrift := m.computeWorkflowTrustDigestVisited(ctx, subDef, nextVis, depth+1)
							cn.SubflowDigest = subDigest
							if subDrift {
								anyScriptDrifted = true
							}
						}
					}
				}
			}
		}
		nodes = append(nodes, cn)
	}
	// Preserve node slice order because step sequence IS execution substance!

	var canonSel *HostSelector
	if def.HostSelector != nil {
		cp := *def.HostSelector
		cp.Tags = append([]string(nil), cp.Tags...)
		cp.Regions = append([]string(nil), cp.Regions...)
		sort.Strings(cp.Tags)
		sort.Strings(cp.Regions)
		canonSel = &cp
	}

	payload := struct {
		Version           int             `json:"v"`
		DefaultMode       string          `json:"defaultMode"`
		DefaultFailPolicy string          `json:"defaultFailPolicy"`
		TargetHostIDs     []string        `json:"targetHostIds,omitempty"`
		HostSelector      *HostSelector   `json:"hostSelector,omitempty"`
		BatchFirstGuard   bool            `json:"batchFirstGuard"`
		Nodes             []canonicalNode `json:"nodes"`
		Edges             []canonicalEdge `json:"edges"`
	}{
		Version:           2,
		DefaultMode:       def.DefaultMode,
		DefaultFailPolicy: def.DefaultFailPolicy,
		TargetHostIDs:     def.TargetHostIDs,
		HostSelector:      canonSel,
		BatchFirstGuard:   def.BatchFirstGuard,
		Nodes:             nodes,
		Edges:             edges,
	}

	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), metaByNode, anyScriptDrifted
}

// GetTrustOverview evaluates the canonical TrustDigest, target hosts, risk classification,
// and local-script drift status of a workflow for both UI TrustOverviewModal and runtime gating.
func (m *Manager) GetTrustOverview(ctx context.Context, rawDef Definition, locale string) (TrustOverview, error) {
	def, err := m.resolveWorkflowForPlan(ctx, rawDef)
	if err != nil {
		return TrustOverview{}, err
	}
	// If caller passed an edited definition (with ID), overlay stored trust anchor for accurate diff/reason detection
	if def.ID != "" && m != nil && m.store != nil && !def.IsOfficial {
		if storedRec, serr := m.store.GetWorkflow(ctx, def.ID); serr == nil {
			if def.TrustedDigest == "" {
				def.TrustedDigest = strings.TrimSpace(storedRec.TrustedDigest)
			}
			if def.TrustedAt == "" {
				def.TrustedAt = strings.TrimSpace(storedRec.TrustedAt)
			}
			if !def.IsDraftFromChat && storedRec.IsDraftFromChat && def.TrustedDigest == "" {
				def.IsDraftFromChat = true
			}
		}
	}

	currentDigest, digestMeta, scriptDrifted := m.ComputeWorkflowTrustDigest(ctx, def)
	resolvedHosts, _, hostWarns := m.resolveDefinitionHosts(ctx, def, locale)
	if resolvedHosts == nil {
		resolvedHosts = []ResolvedHostTarget{}
	}

	plans, _ := m.PreviewWorkflowPlan(ctx, PreviewWorkflowPlanRequest{
		Workflow: def,
		Locale:   locale,
	})

	steps := make([]TrustStepSummary, 0, len(def.Nodes))
	warnings := append([]string(nil), hostWarns...)
	var preFlightChecks []PreFlightCheckItem
	seenPreFlight := make(map[string]bool)
	probeHubUnready := false
	probeFallbackEligible := false
	probeFallbackHostID := ""
	hasMutating := false
	hasLocal := false
	mutatingCount := 0

	for _, n := range def.Nodes {
		if n.Policy.Disabled {
			continue
		}
		if n.Type == "trigger.form" || n.Type == "trigger.cron" || n.Type == "data.transform" || n.Type == "logic.branch" || n.Type == "output.artifact" {
			continue
		}
		pl := plans[n.ID]
		if len(pl.PreFlightChecks) > 0 {
			for _, chk := range pl.PreFlightChecks {
				ck := chk.Scope + ":" + chk.Key
				if !seenPreFlight[ck] {
					seenPreFlight[ck] = true
					preFlightChecks = append(preFlightChecks, chk)
				}
				if chk.Scope == "server" && chk.Status == "blocked" {
					probeHubUnready = true
				}
			}
		}
		if pl.ProbeHubUnready {
			probeHubUnready = true
		}
		if probeFallbackHostID == "" && pl.ProbeFallbackEligible && strings.TrimSpace(pl.ProbeFallbackHostID) != "" {
			probeFallbackEligible = true
			probeFallbackHostID = strings.TrimSpace(pl.ProbeFallbackHostID)
		}
		risk := strings.TrimSpace(pl.RiskLevel)
		if risk == "" {
			risk = "read_only"
		}
		dm := digestMeta[n.ID]
		isMut := risk == "write_confirm" || risk == "local_confirm" || dm.Drifted
		if n.Type == "hitl.approve" {
			isMut = false
			risk = "read_only"
		}
		if risk == "local_confirm" {
			hasLocal = true
		}
		if isMut {
			hasMutating = true
			mutatingCount++
		}
		cmdHint := truncateOneLine(pl.ExactContent, 140)
		if pl.TargetPath != "" {
			cmdHint = pl.TargetPath
		} else if pl.HTTPMethod != "" && pl.HTTPURL != "" {
			cmdHint = pl.HTTPMethod + " " + pl.HTTPURL
		}
		stepSum := TrustStepSummary{
			NodeID:       n.ID,
			Label:        n.Label,
			Type:         n.Type,
			TargetKind:   pl.TargetKind,
			RiskLevel:    risk,
			Summary:      m.scrubStr(pl.ActionSummary),
			CommandHint:  m.scrubStr(maskInlineSecretRefs(cmdHint)),
			ScriptPath:   m.scrubStr(dm.ScriptPath),
			ScriptSHA256: dm.ScriptSHA256,
			Drifted:      dm.Drifted,
			Warnings:     pl.Warnings,
		}
		steps = append(steps, stepSum)
		if dm.Drifted {
			warnings = append(warnings, locStr(locale,
				fmt.Sprintf("步骤「%s」绑定的本地脚本已发生变化，需重新确认信任", n.Label),
				fmt.Sprintf("Local script bound to step \"%s\" changed on disk; re-confirmation required", n.Label),
			))
		}
	}

	anyMissing := false
	hasLocalScripts := len(digestMeta) > 0
	for _, dm := range digestMeta {
		if dm.Missing {
			anyMissing = true
			break
		}
	}

	trustedDigest := strings.TrimSpace(def.TrustedDigest)
	if trustedDigest != "" && trustedDigest == currentDigest && !anyMissing {
		// Operator explicitly trusted this exact (workflow + live script bytes) digest!
		scriptDrifted = false
		for i := range steps {
			steps[i].Drifted = false
		}
	} else if trustedDigest != "" && trustedDigest != currentDigest && hasLocalScripts {
		// Saved workflow already clears TrustedDigest on edit, so a live digest mismatch while
		// TrustedDigest is still populated indicates a bound local script changed on disk.
		scriptDrifted = true
		for i := range steps {
			if dm, ok := digestMeta[steps[i].NodeID]; ok && dm.ScriptPath != "" {
				steps[i].Drifted = true
			}
		}
	}

	requiresTrust := hasMutating || hasLocal || scriptDrifted || anyMissing
	isTrusted := false
	reason := "untrusted_new"

	switch {
	case !requiresTrust:
		isTrusted = true
		reason = "read_only"
	case anyMissing || scriptDrifted:
		isTrusted = false
		reason = "script_file_changed"
	case trustedDigest != "" && trustedDigest == currentDigest:
		isTrusted = true
		reason = "trusted"
	case def.IsDraftFromChat:
		isTrusted = false
		reason = "draft_from_chat"
	case trustedDigest != "" && trustedDigest != currentDigest:
		isTrusted = false
		reason = "definition_changed"
	default:
		isTrusted = false
		reason = "untrusted_new"
	}

	return TrustOverview{
		WorkflowID:            def.ID,
		WorkflowName:          def.Name,
		CurrentDigest:         currentDigest,
		TrustedDigest:         trustedDigest,
		TrustedAt:             strings.TrimSpace(def.TrustedAt),
		IsTrusted:             isTrusted,
		RequiresTrust:         requiresTrust,
		HasMutatingSteps:      hasMutating,
		HasLocalSteps:         hasLocal,
		ScriptDrifted:         scriptDrifted,
		Reason:                reason,
		ResolvedHosts:         resolvedHosts,
		Steps:                 steps,
		MutatingStepCount:     mutatingCount,
		Warnings:              dedupeTrimmedStrings(warnings),
		PreFlightChecks:       preFlightChecks,
		ProbeHubUnready:       probeHubUnready,
		ProbeFallbackEligible: probeFallbackEligible,
		ProbeFallbackHostID:   probeFallbackHostID,
	}, nil
}

func collectHostMatchableTags(h store.HostRecord) []string {
	out := parseHostTagsJSON(h.TagsJSON)
	if role := strings.TrimSpace(h.Role); role != "" {
		out = append(out, role)
	}
	active := store.ActiveAutoTags(h.AutoTagsJSON)
	for _, entry := range active {
		if v := strings.TrimSpace(entry.Value); v != "" {
			out = append(out, v)
		}
		if zh := strings.TrimSpace(entry.LabelZh); zh != "" {
			out = append(out, zh)
		}
		if en := strings.TrimSpace(entry.LabelEn); en != "" {
			out = append(out, en)
		}
	}
	return dedupeTrimmedStrings(out)
}

func hasMissingLocalScript(meta map[string]trustNodeDigestMeta) bool {
	for _, dm := range meta {
		if dm.Missing {
			return true
		}
	}
	return false
}

// TrustWorkflow verifies expectedDigest against the live canonical TrustDigest (including live
// disk SHA-256 of any local_file/local_bundle scripts) and persists the trust stamp in SQLite.
func (m *Manager) TrustWorkflow(ctx context.Context, workflowID, expectedDigest string) (Definition, error) {
	id := strings.TrimSpace(workflowID)
	if id == "" {
		return Definition{}, fmt.Errorf("%w: workflowId is required", ErrWorkflowNotFound)
	}
	if _, isTpl := FindOfficialTemplate(id); isTpl {
		return Definition{}, ErrOfficialImmutable
	}
	def, err := m.GetWorkflow(ctx, id)
	if err != nil {
		return Definition{}, err
	}
	if def.IsOfficial {
		return Definition{}, ErrOfficialImmutable
	}
	overview, err := m.GetTrustOverview(ctx, def, "zh-CN")
	if err != nil {
		return Definition{}, err
	}
	_, dMeta, _ := m.ComputeWorkflowTrustDigest(ctx, def)
	if hasMissingLocalScript(dMeta) {
		return Definition{}, fmt.Errorf("%w: bound local script or directory is missing on disk", ErrTrustDigestMismatch)
	}
	exp := strings.TrimSpace(expectedDigest)
	if exp == "" || exp != overview.CurrentDigest {
		return Definition{}, fmt.Errorf("%w: expected %s, live digest is %s (workflow or local script changed)", ErrTrustDigestMismatch, shortSHA(exp), shortSHA(overview.CurrentDigest))
	}

	// Pin live local_file / local_bundle TrustedSHA256 when user explicitly trusts the workflow!
	changedLocalPin := false
	for i := range def.Nodes {
		if def.Nodes[i].InlineDef != nil && def.Nodes[i].InlineDef.Runner.Source != nil {
			src := def.Nodes[i].InlineDef.Runner.Source
			if src.Kind == "local_file" || src.Kind == "local_bundle" {
				meta := InspectLocalScriptMeta(fallbackStr(src.LocalPath, src.LocalDir), src.Kind == "local_bundle", m.scrubStr)
				if meta.Exists && meta.Error == "" && meta.SHA256 != "" && !strings.EqualFold(src.TrustedSHA256, meta.SHA256) {
					src.TrustedSHA256 = meta.SHA256
					changedLocalPin = true
				}
			}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if changedLocalPin {
		// Recompute digest after pinning TrustedSHA256 so stored digest matches GetTrustOverview 1:1
		def.IsDraftFromChat = false
		newDigest, _, _ := m.ComputeWorkflowTrustDigest(ctx, def)
		def.TrustedDigest = newDigest
		def.TrustedAt = now
		if err := m.persistDefinitionTrustFields(ctx, def); err != nil {
			return Definition{}, err
		}
	} else {
		if err := m.store.UpdateWorkflowTrust(ctx, id, overview.CurrentDigest, now, true); err != nil {
			return Definition{}, err
		}
	}

	updated, err := m.GetWorkflow(ctx, id)
	if err != nil {
		return Definition{}, err
	}
	m.emitWorkflowUpdated("trusted", updated.ID, &updated)
	return updated, nil
}

// RevokeWorkflowTrust clears the stored TrustedDigest for a persisted workflow so the next
// mutating execution requires a fresh TrustOverview confirmation.
func (m *Manager) RevokeWorkflowTrust(ctx context.Context, workflowID string) (Definition, error) {
	id := strings.TrimSpace(workflowID)
	if id == "" {
		return Definition{}, fmt.Errorf("%w: workflowId is required", ErrWorkflowNotFound)
	}
	if _, isTpl := FindOfficialTemplate(id); isTpl {
		return Definition{}, ErrOfficialImmutable
	}
	if err := m.store.UpdateWorkflowTrust(ctx, id, "", "", false); err != nil {
		if errors.Is(err, store.ErrWorkflowNotFound) {
			return Definition{}, fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
		}
		return Definition{}, err
	}
	updated, err := m.GetWorkflow(ctx, id)
	if err != nil {
		return Definition{}, err
	}
	m.emitWorkflowUpdated("trust_revoked", updated.ID, &updated)
	return updated, nil
}

func (m *Manager) persistDefinitionTrustFields(ctx context.Context, def Definition) error {
	if m == nil || m.store == nil {
		return nil
	}
	defBytes, _ := json.Marshal(def)
	selBytes := ""
	if def.HostSelector != nil {
		if b, err := json.Marshal(def.HostSelector); err == nil {
			selBytes = string(b)
		}
	}
	_, err := m.store.UpsertWorkflow(ctx, m.vault, store.WorkflowRecord{
		ID:                def.ID,
		Name:              def.Name,
		Description:       def.Description,
		IsOfficial:        false,
		TemplateID:        def.TemplateID,
		CronExpr:          strings.TrimSpace(def.CronExpr),
		CronEnabled:       def.CronEnabled,
		LastCronAt:        def.LastCronAt,
		DefaultMode:       def.DefaultMode,
		DefaultFailPolicy: def.DefaultFailPolicy,
		DefinitionJSON:    string(defBytes),
		TrustedDigest:     def.TrustedDigest,
		TrustedAt:         def.TrustedAt,
		HostSelectorJSON:  selBytes,
		IsDraftFromChat:   def.IsDraftFromChat,
		BatchFirstGuard:   def.BatchFirstGuard,
	})
	return err
}

func (m *Manager) enrichDefinitionTrust(ctx context.Context, def Definition) Definition {
	currentDigest, digestMeta, scriptDrifted := m.ComputeWorkflowTrustDigest(ctx, def)
	def.CurrentDigest = currentDigest
	anyMissing := false
	for _, dm := range digestMeta {
		if dm.Missing {
			anyMissing = true
			break
		}
	}
	if def.TrustedDigest != "" && def.TrustedDigest == currentDigest && !anyMissing {
		scriptDrifted = false
	} else if def.TrustedDigest != "" && def.TrustedDigest != currentDigest && len(digestMeta) > 0 {
		scriptDrifted = true
	}
	// Fast risk scan without full preview I/O when listing many workflows
	hasMut := scriptDrifted || anyMissing
	for _, n := range def.Nodes {
		if n.Policy.Disabled {
			continue
		}
		if m.nodeIsMutatingOrLocal(n) {
			hasMut = true
			break
		}
	}
	if !hasMut {
		def.IsTrusted = true
		def.TrustReason = "read_only"
		return def
	}
	if anyMissing || scriptDrifted {
		def.IsTrusted = false
		def.TrustReason = "script_file_changed"
		return def
	}
	if def.TrustedDigest != "" && def.TrustedDigest == currentDigest {
		def.IsTrusted = true
		def.TrustReason = "trusted"
		return def
	}
	def.IsTrusted = false
	if def.IsDraftFromChat {
		def.TrustReason = "draft_from_chat"
	} else if def.TrustedDigest != "" {
		def.TrustReason = "definition_changed"
	} else {
		def.TrustReason = "untrusted_new"
	}
	return def
}

func (m *Manager) nodeIsMutatingOrLocal(n Node) bool {
	if n.Type == CustomNodeType || n.InlineDef != nil {
		cdef, ok, err := ResolveNodeCustomDef(n, m.CustomNodes())
		if err != nil || !ok {
			return true
		}
		if strings.TrimSpace(cdef.RiskLevel) != "read_only" {
			return true
		}
		switch strings.TrimSpace(cdef.Runner.Kind) {
		case "script_local", "sftp_render":
			return true
		case "connector_http":
			meth := strings.ToUpper(strings.TrimSpace(cdef.Runner.HTTPMethod))
			return meth != "" && meth != "GET" && meth != "HEAD" && meth != "OPTIONS"
		case "script_remote":
			if src := cdef.Runner.Source; src != nil {
				switch strings.TrimSpace(src.Kind) {
				case "local_file", "local_bundle", "remote_url":
					return true
				case "inline", "":
					return !isPristineOfficialScript(cdef) && !isReadOnlySSHScript(src.InlineScript)
				}
			}
			return true
		case "subflow":
			return true
		}
		return false
	}
	switch n.Type {
	case "trigger.form", "trigger.cron", "data.transform", "logic.branch", "logic.batch", "output.artifact", "ai.step", "hitl.approve":
		return false
	case "local.exec", "sftp.render":
		return true
	case "ssh.exec":
		cmd := strAnyParam(n.Config, "script")
		if cmd == "" {
			cmd = strAnyParam(n.Config, "command")
		}
		return boolFromMap(n.Config, "requiresApproval", false) || !isReadOnlySSHScript(cmd)
	case "connector.http":
		meth := strings.ToUpper(strings.TrimSpace(strAnyParam(n.Config, "method")))
		return boolFromMap(n.Config, "requiresApproval", false) || (meth != "" && meth != "GET" && meth != "HEAD" && meth != "OPTIONS")
	default:
		return true
	}
}

func (m *Manager) emitWorkflowUpdated(action, workflowID string, wf *Definition) {
	payload := map[string]any{
		"action":     action,
		"workflowId": workflowID,
	}
	if wf != nil {
		payload["workflow"] = *wf
	}
	m.emit("workflow:updated", payload)
	m.emit("workflow:event", payload)
}

func parseHostTagsJSON(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(trimmed), &out) == nil {
		return dedupeTrimmedStrings(out)
	}
	return nil
}

func lowerSet(in []string) map[string]bool {
	out := make(map[string]bool, len(in))
	for _, s := range in {
		if t := strings.ToLower(strings.TrimSpace(s)); t != "" {
			out[t] = true
		}
	}
	return out
}
