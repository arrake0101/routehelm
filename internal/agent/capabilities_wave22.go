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
	"unicode/utf8"

	"github.com/google/uuid"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

var (
	reWave22ChmodOctal = regexp.MustCompile(`^0?[0-7]{3}$`)
	// reWave22SnippetSecret mirrors and augments config snippet secret checks
	// so Agent-proposed terminal snippets can never embed plaintext secrets/keys.
	reWave22SnippetSecret = regexp.MustCompile(`(?i)(` +
		`sshpass\s+-p\s+\S+` +
		`|\b(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?token|auth[_-]?token|bearer|private[_-]?key)\s*[:=]\s*['"]?[^\s'"${}]{4,}` +
		`|-----BEGIN\s+[A-Z0-9 ]*PRIVATE KEY-----` +
		`|\bsk-[A-Za-z0-9_-]{16,}\b` +
		`|\bgh[pousr]_[A-Za-z0-9_]{20,}\b` +
		`|Authorization:\s*Bearer\s+\S{8,}` +
		`)`)
)

func isWave22HITLKind(kind string) bool {
	switch kind {
	case "terminal_snippet_manage", "sftp_chmod":
		return true
	default:
		return false
	}
}

func (r *CapabilityRegistry) appendWave22ToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	if caps.SubscriptionRead {
		defs = append(defs, LLMToolDef{
			Name:        "sub_route_test",
			Description: "Read-only deterministic L0 -> L1 -> L2 -> FINAL routing hit simulator. Tests a domain, IPv4/IPv6 address, or process name (with optional queryType A|AAAA|HTTPS) against a routing profile and returns matchedLayer, matchedRule/matchedPresetId, targetSlot, dnsRouteNote, and candidate proxy node summary.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"routingProfileId": map[string]any{"type": "string", "description": "Routing profile ID (omit for default rp_official_tiered)"},
					"target":           map[string]any{"type": "string", "description": "Domain (e.g. api.openai.com), IPv4/IPv6 address, or desktop process name (e.g. chrome.exe)"},
					"queryType":        map[string]any{"type": "string", "enum": []string{"A", "AAAA", "HTTPS"}, "description": "Optional DNS query type (default A)"},
				},
				"required": []string{"target"},
			},
		})
	}

	if caps.VPSManage {
		defs = append(defs, LLMToolDef{
			Name:        "terminal_snippet_manage",
			Description: "Manage reusable SSH terminal command snippets persisted in settings.json (terminal.snippets). action=\"list\" is read-only and auto-executes; action=\"save\" (create/update) and action=\"delete\" require mandatory HITL approval. Max 64 snippets, command <= 1024 chars, no NUL bytes, and plaintext passwords/tokens/keys are strictly forbidden.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":   map[string]any{"type": "string", "enum": []string{"list", "save", "delete"}},
					"id":       map[string]any{"type": "string", "description": "Snippet ID (optional for save — auto-generated if omitted; required for delete)"},
					"label":    map[string]any{"type": "string", "description": "Short display label (<=120 chars, single-line; required for save)"},
					"command":  map[string]any{"type": "string", "description": "Shell command (<=1024 chars, zero plaintext secrets; required for save)"},
					"category": map[string]any{"type": "string", "description": "Optional grouping tag (e.g. network, proxy, system; <=64 chars)"},
					"autoRun":  map[string]any{"type": "boolean", "description": "When true, clicking the snippet sends Enter immediately; default false (insert only)"},
				},
				"required": []string{"action"},
			},
		})
	}

	if caps.SFTPTransfer {
		defs = append(defs, LLMToolDef{
			Name:        "sftp_chmod",
			Description: "High-risk HITL-gated SFTP chmod on a managed VPS host. modeOctal MUST match ^0?[0-7]{3}$ (e.g. \"0600\", \"0644\", \"0755\"; SUID/SGID/sticky special bits are forbidden). Root path \"/\" and \"..\" path traversal are strictly rejected.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"hostId":     map[string]any{"type": "string", "description": "Target host ID (defaults to session primary host if omitted)"},
					"remotePath": map[string]any{"type": "string", "description": "Absolute POSIX path on remote host (not \"/\", no \"..\" traversal)"},
					"modeOctal":  map[string]any{"type": "string", "description": "3-digit octal mode matching ^0?[0-7]{3}$ (e.g. \"0600\", \"0644\", \"0755\")"},
				},
				"required": []string{"remotePath", "modeOctal"},
			},
		})
	}

	return defs
}

// --- Port resolvers (explicit setter OR automatic interface upgrade) ---

func (r *CapabilityRegistry) resolveSubRouteTestPort() SubscriptionRouteTestPort {
	if r.subRouteTestPort != nil {
		return r.subRouteTestPort
	}
	if p, ok := r.subscriptionPort.(SubscriptionRouteTestPort); ok {
		return p
	}
	return nil
}

func (r *CapabilityRegistry) resolveSFTPChmodPort() SFTPChmodPort {
	if r.sftpChmodPort != nil {
		return r.sftpChmodPort
	}
	if p, ok := r.sshPort.(SFTPChmodPort); ok {
		return p
	}
	return nil
}

func (m *Manager) resolveSFTPChmodPort() SFTPChmodPort {
	if m.sftpChmodPort != nil {
		return m.sftpChmodPort
	}
	if p, ok := m.sshPort.(SFTPChmodPort); ok {
		return p
	}
	return nil
}

// --- Wave 22 Tool 1: sub_route_test (read-only, subscriptionRead) ---

func (r *CapabilityRegistry) execSubRouteTest(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	port := r.resolveSubRouteTestPort()
	if port == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription route tester unavailable")
	}
	target := strings.TrimSpace(stringArg(args, "target"))
	if target == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sub_route_test requires non-empty target")
	}
	if utf8.RuneCountInString(target) > 256 || strings.ContainsAny(target, "\r\n\x00") {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: target must be <=256 chars with no control characters")
	}
	queryType := strings.ToUpper(strings.TrimSpace(stringArg(args, "queryType")))
	if queryType == "" {
		queryType = "A"
	}
	switch queryType {
	case "A", "AAAA", "HTTPS":
	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: unsupported queryType %q (must be A|AAAA|HTTPS)", queryType)
	}
	routingProfileID := nonEmptyStr(stringArg(args, "routingProfileId"), nonEmptyStr(stringArg(args, "profileId"), stringArg(args, "id")))
	if routingProfileID == "" {
		routingProfileID = "rp_official_tiered"
	}
	res, err := port.SimulateRoute(ctx, map[string]any{
		"routingProfileId": routingProfileID,
		"target":           target,
		"queryType":        queryType,
	})
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(res),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// --- Wave 22 Tool 2: terminal_snippet_manage (vpsManage; list=read-only, save/delete=HITL) ---

func snippetsToMaps(list []config.TerminalSnippet) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, sn := range list {
		item := map[string]any{
			"id":      sn.ID,
			"label":   sn.Label,
			"command": sn.Command,
			"autoRun": sn.AutoRun,
		}
		if strings.TrimSpace(sn.Category) != "" {
			item["category"] = sn.Category
		}
		out = append(out, item)
	}
	return out
}

func mapsToSnippets(raw []map[string]any) []config.TerminalSnippet {
	out := make([]config.TerminalSnippet, 0, len(raw))
	for _, m := range raw {
		out = append(out, config.TerminalSnippet{
			ID:       strings.TrimSpace(stringArg(m, "id")),
			Label:    strings.TrimSpace(stringArg(m, "label")),
			Command:  strings.TrimSpace(stringArg(m, "command")),
			Category: strings.TrimSpace(stringArg(m, "category")),
			AutoRun:  boolArg(m, "autoRun"),
		})
	}
	return out
}

func (r *CapabilityRegistry) loadCurrentSnippets(ctx context.Context) ([]config.TerminalSnippet, error) {
	if r.terminalSnippetPort != nil {
		raw, err := r.terminalSnippetPort.ListSnippets(ctx)
		if err != nil {
			return nil, err
		}
		return mapsToSnippets(raw), nil
	}
	if r.cfg == nil {
		return nil, errors.New("config manager unavailable")
	}
	cur := r.cfg.Get().Terminal.Snippets
	out := make([]config.TerminalSnippet, len(cur))
	copy(out, cur)
	return out, nil
}

func (m *Manager) loadCurrentSnippets(ctx context.Context) ([]config.TerminalSnippet, error) {
	if m.terminalSnippetPort != nil {
		raw, err := m.terminalSnippetPort.ListSnippets(ctx)
		if err != nil {
			return nil, err
		}
		return mapsToSnippets(raw), nil
	}
	if m.cfg == nil {
		return nil, errors.New("config manager unavailable")
	}
	cur := m.cfg.Get().Terminal.Snippets
	out := make([]config.TerminalSnippet, len(cur))
	copy(out, cur)
	return out, nil
}

func validateSnippetCandidate(scrubber func(string) string, sn config.TerminalSnippet) error {
	if sn.ID == "" || utf8.RuneCountInString(sn.ID) > 64 || strings.ContainsAny(sn.ID, " \t\r\n\x00") {
		return errors.New("INVALID_ARGS: snippet id must be non-empty, <=64 chars, and contain no whitespace or control characters")
	}
	if sn.Label == "" || utf8.RuneCountInString(sn.Label) > 120 || strings.ContainsAny(sn.Label, "\r\n\x00") {
		return errors.New("INVALID_ARGS: snippet label must be non-empty (<=120 chars, single-line)")
	}
	if sn.Command == "" {
		return errors.New("INVALID_ARGS: snippet command cannot be empty")
	}
	if strings.ContainsRune(sn.Command, 0) {
		return errors.New("INVALID_ARGS: snippet command cannot contain NUL bytes")
	}
	if utf8.RuneCountInString(sn.Command) > config.MaxTerminalSnippetCmdLen {
		return fmt.Errorf("INVALID_ARGS: snippet command cannot exceed %d characters", config.MaxTerminalSnippetCmdLen)
	}
	if sn.Category != "" && (utf8.RuneCountInString(sn.Category) > 64 || strings.ContainsAny(sn.Category, "\r\n\x00")) {
		return errors.New("INVALID_ARGS: snippet category must be <=64 chars and single-line")
	}
	// Zero-trust: block plaintext secrets (both static patterns & live vaulted secrets).
	if reWave22SnippetSecret.MatchString(sn.Command) ||
		(&vault.Vault{}).ScrubText(sn.Command) != sn.Command ||
		(scrubber != nil && scrubber(sn.Command) != sn.Command) {
		return errors.New("INVALID_ARGS: PLAINTEXT_SECRET_FORBIDDEN — terminal snippet command must not hardcode plaintext passwords, tokens, or private keys")
	}
	return nil
}

func upsertSnippetInSlice(list []config.TerminalSnippet, sn config.TerminalSnippet) ([]config.TerminalSnippet, bool, error) {
	out := make([]config.TerminalSnippet, len(list))
	copy(out, list)
	for i, existing := range out {
		if strings.EqualFold(existing.ID, sn.ID) {
			out[i] = sn
			return out, true, nil
		}
	}
	if len(out) >= config.MaxTerminalSnippets {
		return nil, false, fmt.Errorf("INVALID_ARGS: terminal snippets cannot exceed %d entries", config.MaxTerminalSnippets)
	}
	out = append(out, sn)
	return out, false, nil
}

func deleteSnippetFromSlice(list []config.TerminalSnippet, id string) ([]config.TerminalSnippet, config.TerminalSnippet, bool) {
	out := make([]config.TerminalSnippet, 0, len(list))
	var removed config.TerminalSnippet
	found := false
	for _, existing := range list {
		if strings.EqualFold(existing.ID, id) {
			removed = existing
			found = true
			continue
		}
		out = append(out, existing)
	}
	return out, removed, found
}

func (r *CapabilityRegistry) execTerminalSnippetManage(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	if action == "" {
		action = "list"
	}

	switch action {
	case "list":
		list, err := r.loadCurrentSnippets(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"count":    len(list),
				"snippets": snippetsToMaps(list),
			}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "save":
		rawCmd, _ := args["command"].(string)
		if strings.ContainsRune(rawCmd, 0) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: snippet command cannot contain NUL bytes")
		}
		sn := config.TerminalSnippet{
			ID:       strings.TrimSpace(stringArg(args, "id")),
			Label:    strings.TrimSpace(stringArg(args, "label")),
			Command:  strings.TrimSpace(rawCmd),
			Category: strings.TrimSpace(stringArg(args, "category")),
			AutoRun:  boolArg(args, "autoRun"),
		}
		if sn.ID == "" {
			sn.ID = "snip-" + uuid.NewString()[:8]
		}
		if err := validateSnippetCandidate(r.scrubText, sn); err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
		}
		cur, err := r.loadCurrentSnippets(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		candidateList, isUpdate, err := upsertSnippetInSlice(cur, sn)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
		}
		if r.cfg != nil {
			candCfg := r.cfg.Get()
			candCfg.Terminal.Snippets = candidateList
			if verr := config.ValidateSettings(candCfg); verr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: %v", verr)
			}
		}
		verb := "Create"
		if isUpdate {
			verb = "Update"
		}
		summary := fmt.Sprintf("%s SSH terminal snippet %q (%s, autoRun=%t)", verb, sn.Label, sn.ID, sn.AutoRun)
		cmdPreview := fmt.Sprintf("[%s] %s", sn.ID, sn.Command)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "terminal_snippet_manage", summary, cmdPreview, map[string]any{
			"action":  "save",
			"command": cmdPreview,
			"snippet": map[string]any{
				"id":       sn.ID,
				"label":    sn.Label,
				"command":  sn.Command,
				"category": sn.Category,
				"autoRun":  sn.AutoRun,
			},
		}, map[string]any{
			"action":  "save",
			"id":      sn.ID,
			"label":   sn.Label,
			"autoRun": sn.AutoRun,
		}, start)

	case "delete":
		id := strings.TrimSpace(stringArg(args, "id"))
		if id == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: terminal_snippet_manage(delete) requires id")
		}
		cur, err := r.loadCurrentSnippets(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		_, existing, found := deleteSnippetFromSlice(cur, id)
		if !found {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: terminal snippet %q not found", id)
		}
		summary := fmt.Sprintf("Delete SSH terminal snippet %q (%s)", existing.Label, existing.ID)
		cmdPreview := fmt.Sprintf("delete snippet %s (%s)", existing.ID, existing.Label)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "terminal_snippet_manage", summary, cmdPreview, map[string]any{
			"action":  "delete",
			"id":      existing.ID,
			"label":   existing.Label,
			"command": cmdPreview,
		}, map[string]any{
			"action": "delete",
			"id":     existing.ID,
		}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported terminal_snippet_manage action %q (must be list|save|delete)", action)
	}
}

// --- Wave 22 Tool 3: sftp_chmod (high-risk HITL, sftpTransfer) ---

func validateSFTPChmodArgs(remotePath, modeOctal string) (cleanPath, normMode string, err error) {
	rawPath := strings.TrimSpace(remotePath)
	if rawPath == "" {
		return "", "", errors.New("INVALID_ARGS: sftp_chmod requires remotePath")
	}
	if strings.ContainsAny(rawPath, "\r\n\x00") {
		return "", "", errors.New("INVALID_ARGS: remotePath cannot contain control characters or NUL bytes")
	}
	if !strings.HasPrefix(rawPath, "/") {
		return "", "", errors.New("INVALID_ARGS: remotePath must be an absolute POSIX path starting with /")
	}
	if strings.Contains(rawPath, "..") {
		return "", "", errors.New("INVALID_ARGS: PATH_TRAVERSAL_BLOCKED — remotePath must not contain '..'")
	}
	cleaned := path.Clean(rawPath)
	if cleaned == "/" || cleaned == "." || !strings.HasPrefix(cleaned, "/") {
		return "", "", errors.New("INVALID_ARGS: ROOT_PATH_BLOCKED — refusing to chmod root directory '/'")
	}

	rawMode := strings.TrimSpace(modeOctal)
	if !reWave22ChmodOctal.MatchString(rawMode) {
		return "", "", fmt.Errorf("INVALID_ARGS: INVALID_MODE_OCTAL — modeOctal %q must match ^0?[0-7]{3}$ (SUID/SGID/sticky special bits are forbidden)", rawMode)
	}
	if len(rawMode) == 3 {
		rawMode = "0" + rawMode
	}
	return cleaned, rawMode, nil
}

func (r *CapabilityRegistry) execSFTPChmod(
	ctx context.Context,
	sessionID, runID string,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.store == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("agent store unavailable for HITL approval")
	}
	hostID := strings.TrimSpace(stringArg(args, "hostId"))
	if hostID == "" && len(defaultHostIDs) > 0 {
		hostID = strings.TrimSpace(defaultHostIDs[0])
	}
	if hostID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sftp_chmod requires hostId")
	}
	cleanPath, normMode, err := validateSFTPChmodArgs(stringArg(args, "remotePath"), stringArg(args, "modeOctal"))
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}

	autonomy := "smart"
	if r.cfg != nil {
		autonomy = r.cfg.Get().Agent.Autonomy
	}
	chmodDecision := EvaluateSFTPChmodRisk(autonomy, sessionID, hostID, cleanPath, normMode, r.hasSessionGrant)
	if chmodDecision.AutoExecute {
		if port := r.resolveSFTPChmodPort(); port != nil {
			entry, cerr := port.Chmod(ctx, hostID, cleanPath, normMode)
			if cerr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(cerr.Error()))
			}
			return toolExecOutcome{
				Result: r.sanitizeAgentResult(map[string]any{
					"status":       "completed",
					"hostId":       hostID,
					"remotePath":   cleanPath,
					"modeOctal":    normMode,
					"entry":        entry,
					"riskTier":     chmodDecision.Tier,
					"autoExecuted": true,
				}),
				ReadOnly:   false,
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
	}

	approvalID := "hitl_" + uuid.NewString()[:12]
	cmd := fmt.Sprintf("chmod %s %s", normMode, cleanPath)
	summary := fmt.Sprintf("Change remote permissions on %s:%s to %s", hostID, cleanPath, normMode)
	scrubbedSummary := r.scrubText(summary)
	scrubbedCmd := r.scrubText(cmd)
	payloadBytes, _ := json.Marshal(r.scrubAny(map[string]any{
		"hostId":              hostID,
		"hostIds":             []string{hostID},
		"remotePath":          cleanPath,
		"modeOctal":           normMode,
		"command":             scrubbedCmd,
		"riskTier":            chmodDecision.Tier,
		"canGrantSessionHost": chmodDecision.CanGrantSessionHost,
	}))
	if _, herr := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		SessionID:   sessionID,
		RunID:       runID,
		Kind:        "sftp_chmod",
		Status:      "pending",
		Summary:     scrubbedSummary,
		PayloadJSON: string(payloadBytes),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); herr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("persist sftp_chmod HITL request: %w", herr)
	}
	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                "sftp_chmod",
		Status:              "pending",
		Summary:             scrubbedSummary,
		RiskTier:            chmodDecision.Tier,
		CanGrantSessionHost: chmodDecision.CanGrantSessionHost,
		Command:             scrubbedCmd,
		RemotePath:          cleanPath,
		HostIDs:             []string{hostID},
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        "sftp_chmod",
		Summary:             scrubbedSummary,
		Command:             scrubbedCmd,
		Risk:                "high",
		RiskTier:            chmodDecision.Tier,
		CanGrantSessionHost: chmodDecision.CanGrantSessionHost,
		ApprovalStatus:      "pending",
		RemotePath:          cleanPath,
		HostIDs:             []string{hostID},
	}
	return toolExecOutcome{
		Result: r.sanitizeAgentResult(map[string]any{
			"status":       "awaiting_approval",
			"approvalId":   approvalID,
			"approvalKind": "sftp_chmod",
			"summary":      scrubbedSummary,
			"hostId":       hostID,
			"remotePath":   cleanPath,
			"modeOctal":    normMode,
		}),
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

// --- Approved Wave 22 HITL Execution (called from Manager.ApproveHITL) ---

func (m *Manager) executeApprovedWave22HITL(ctx context.Context, rec store.AgentHITLRecord) (map[string]any, error) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(rec.PayloadJSON), &payload); err != nil || payload == nil {
		return nil, fmt.Errorf("%w: malformed HITL payload for %s", ErrInvalidInput, rec.Kind)
	}

	switch rec.Kind {
	case "terminal_snippet_manage":
		action := strings.ToLower(strings.TrimSpace(stringArg(payload, "action")))
		cur, err := m.loadCurrentSnippets(ctx)
		if err != nil {
			return nil, errors.New(m.scrubText(err.Error()))
		}
		var nextList []config.TerminalSnippet
		var targetID string

		switch action {
		case "save":
			snMap, _ := payload["snippet"].(map[string]any)
			if snMap == nil {
				return nil, fmt.Errorf("%w: missing snippet payload", ErrInvalidInput)
			}
			sn := config.TerminalSnippet{
				ID:       strings.TrimSpace(stringArg(snMap, "id")),
				Label:    strings.TrimSpace(stringArg(snMap, "label")),
				Command:  strings.TrimSpace(stringArg(snMap, "command")),
				Category: strings.TrimSpace(stringArg(snMap, "category")),
				AutoRun:  boolArg(snMap, "autoRun"),
			}
			if verr := validateSnippetCandidate(m.scrubText, sn); verr != nil {
				return nil, verr
			}
			updated, _, uerr := upsertSnippetInSlice(cur, sn)
			if uerr != nil {
				return nil, uerr
			}
			nextList = updated
			targetID = sn.ID

		case "delete":
			id := strings.TrimSpace(stringArg(payload, "id"))
			if id == "" {
				return nil, fmt.Errorf("%w: missing snippet id", ErrInvalidInput)
			}
			updated, removed, found := deleteSnippetFromSlice(cur, id)
			if !found {
				return nil, fmt.Errorf("%w: terminal snippet %q not found", ErrInvalidInput, id)
			}
			nextList = updated
			targetID = removed.ID

		default:
			return nil, fmt.Errorf("%w: unsupported terminal_snippet_manage action %q", ErrInvalidInput, action)
		}

		if m.terminalSnippetPort != nil {
			saved, serr := m.terminalSnippetPort.SaveSnippets(ctx, snippetsToMaps(nextList))
			if serr != nil {
				return nil, errors.New(m.scrubText(serr.Error()))
			}
			return map[string]any{
				"status":   "completed",
				"action":   action,
				"id":       targetID,
				"count":    len(saved),
				"snippets": m.sanitizeAgentResult(saved),
			}, nil
		}
		if m.cfg == nil {
			return nil, errors.New("config manager unavailable")
		}
		nextSettings, savedList, _, serr := m.cfg.SaveTerminalSnippetsWithRev(nextList)
		if serr != nil {
			return nil, errors.New(m.scrubText(serr.Error()))
		}
		m.emit("settings:updated", nextSettings)
		return map[string]any{
			"status":   "completed",
			"action":   action,
			"id":       targetID,
			"count":    len(savedList),
			"snippets": m.sanitizeAgentResult(snippetsToMaps(savedList)),
		}, nil

	case "sftp_chmod":
		port := m.resolveSFTPChmodPort()
		if port == nil {
			return nil, errors.New("SFTP chmod port unavailable")
		}
		hostID := strings.TrimSpace(stringArg(payload, "hostId"))
		if hostID == "" {
			if arr, ok := payload["hostIds"].([]any); ok && len(arr) > 0 {
				if s, ok := arr[0].(string); ok {
					hostID = strings.TrimSpace(s)
				}
			}
		}
		if hostID == "" {
			return nil, fmt.Errorf("%w: missing hostId", ErrInvalidInput)
		}
		cleanPath, normMode, verr := validateSFTPChmodArgs(stringArg(payload, "remotePath"), stringArg(payload, "modeOctal"))
		if verr != nil {
			return nil, verr
		}
		entry, cerr := port.Chmod(ctx, hostID, cleanPath, normMode)
		if cerr != nil {
			return nil, errors.New(m.scrubText(cerr.Error()))
		}
		return map[string]any{
			"status":     "completed",
			"hostId":     hostID,
			"remotePath": cleanPath,
			"modeOctal":  normMode,
			"entry":      m.sanitizeAgentResult(entry),
		}, nil

	default:
		return nil, fmt.Errorf("%w: unsupported Wave 22 HITL kind %q", ErrInvalidInput, rec.Kind)
	}
}
