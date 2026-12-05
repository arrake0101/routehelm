package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func (r *CapabilityRegistry) execDocFetch(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.connectors == nil {
		r.connectors = NewConnectorRuntimeWithCacheDir(r.homeDir)
	}
	rawURL := stringArg(args, "url")
	if rawURL == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: doc_fetch requires url")
	}
	query := stringArg(args, "query")
	section := stringArg(args, "section")
	offset := intArg(args, "offset", 0)
	limit := intArg(args, "limit", docFetchDefaultLimit)
	forceRefresh := boolArg(args, "forceRefresh")

	var existingConns []config.ConnectorConfig
	if r.cfg != nil {
		existingConns = config.MergeBuiltinConnectors(r.cfg.ListConnectors())
	} else {
		existingConns = config.MergeBuiltinConnectors(nil)
	}

	res, err := r.connectors.DocFetchWithOptions(ctx, rawURL, query, section, offset, limit, forceRefresh, existingConns)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.scrubAny(res),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func connectorEndpointsArg(args map[string]any, key string, scrub func(string) string) ([]config.ConnectorEndpoint, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("INVALID_ARGS: %s must be an array of endpoint objects", key)
	}
	if len(list) > config.MaxConnectorEndpoints {
		return nil, fmt.Errorf("INVALID_ARGS: %s cannot exceed %d endpoints", key, config.MaxConnectorEndpoints)
	}
	out := make([]config.ConnectorEndpoint, 0, len(list))
	for i, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("INVALID_ARGS: %s[%d] must be an object", key, i)
		}
		method := strings.ToUpper(strings.TrimSpace(stringArg(m, "method")))
		switch method {
		case "GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE":
		default:
			return nil, fmt.Errorf("INVALID_ARGS: %s[%d].method %q must be a valid HTTP method", key, i, method)
		}
		epPath := strings.TrimSpace(stringArg(m, "path"))
		if epPath == "" || len(epPath) > 256 || strings.ContainsAny(epPath, " \t\r\n\x00") || strings.Contains(epPath, "://") {
			return nil, fmt.Errorf("INVALID_ARGS: %s[%d].path %q must be a non-empty relative path", key, i, epPath)
		}
		summary := strings.TrimSpace(stringArg(m, "summary"))
		paramsHint := strings.TrimSpace(stringArg(m, "paramsHint"))
		responseHint := strings.TrimSpace(stringArg(m, "responseHint"))
		if scrub != nil {
			summary = scrub(summary)
			paramsHint = scrub(paramsHint)
			responseHint = scrub(responseHint)
		}
		out = append(out, config.ConnectorEndpoint{
			Method:       method,
			Path:         epPath,
			Summary:      summary,
			ParamsHint:   paramsHint,
			ResponseHint: responseHint,
		})
	}
	return config.NormalizeConnectorEndpoints(out), nil
}

func (r *CapabilityRegistry) execConnectorRegister(ctx context.Context, sessionID, runID string, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.connectors == nil {
		r.connectors = NewConnectorRuntimeWithCacheDir(r.homeDir)
	}
	name := strings.TrimSpace(stringArg(args, "name"))
	baseURL := strings.TrimSpace(stringArg(args, "baseUrl"))
	allowedHosts := config.NormalizeAllowedHosts(stringSliceArg(args, "allowedHosts"))
	if name == "" || baseURL == "" || len(allowedHosts) == 0 {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: connector_register requires name, baseUrl, and non-empty allowedHosts")
	}
	if err := r.connectors.ValidateConnectorNetworkPolicy(baseURL, allowedHosts); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}

	connID := strings.ToLower(strings.TrimSpace(stringArg(args, "id")))
	if connID == "" {
		connID = slugifyConnectorID(name)
	}
	if !config.IsValidConnectorID(connID) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: invalid connector id %q", connID)
	}
	authType := strings.ToLower(strings.TrimSpace(stringArg(args, "authType")))
	if authType == "" {
		authType = "bearer"
	}
	switch authType {
	case "bearer", "header", "query", "basic", "custom", "none":
	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported authType %q", authType)
	}
	authDesc := strings.TrimSpace(stringArg(args, "authDescription"))
	defaultHeaders := stringMapArg(args, "defaultHeaders")
	secretPaths := stringSliceArg(args, "secretPaths")
	secretRef := strings.TrimSpace(stringArg(args, "secretRef"))
	if secretRef != "" && (!vault.IsValidVaultRef(secretRef) || !vault.HasScopePrefix(secretRef, vault.ScopeConnector)) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: secretRef must be an opaque vault://connector/<id> handle; plaintext secrets and cross-scope handles are forbidden")
	}
	docURL := strings.TrimSpace(stringArg(args, "docUrl"))
	if docURL != "" {
		if err := r.connectors.ValidateSafeDocURL(docURL); err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: invalid docUrl: %w", err)
		}
		if r.scrubText(docURL) != docURL || strings.Contains(docURL, vault.RedactedPlaceholder) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: docUrl must not contain plaintext secrets")
		}
	}
	endpoints, epErr := connectorEndpointsArg(args, "endpoints", r.scrubText)
	if epErr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, epErr
	}
	playbook := strings.TrimSpace(r.scrubText(stringArg(args, "playbook")))
	playbookSkill := strings.ToLower(strings.TrimSpace(stringArg(args, "playbookSkill")))
	if playbook != "" && playbookSkill == "" {
		if IsValidSkillSlug(connID) {
			playbookSkill = connID
		} else {
			playbookSkill = slugifyConnectorID(connID + "-playbook")
		}
	}
	if playbookSkill != "" && !IsValidSkillSlug(playbookSkill) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: invalid playbookSkill slug %q (must match ^[a-z0-9][a-z0-9_-]{1,48}$)", playbookSkill)
	}
	playbookPreview := ""
	if playbook != "" {
		rendered := FormatSkillMarkdown(playbookSkill, r.scrubText(name)+" Playbook", "Reusable connector playbook for "+r.scrubText(name), playbook)
		if len(rendered)+1 > MaxSkillFileBytes {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: playbook content exceeds max size (%d bytes)", MaxSkillFileBytes)
		}
		playbookPreview = rendered
		if len(playbookPreview) > 2000 {
			playbookPreview = truncateUTF8Bytes(playbookPreview, 2000) + "\n... [truncated]"
		}
	}
	notes := strings.TrimSpace(stringArg(args, "notes"))

	requiresSecret := authType != "none" && secretRef == ""
	if rawReq, has := args["requiresSecret"]; has {
		if b, ok := rawReq.(bool); ok {
			requiresSecret = b && secretRef == ""
		}
	}
	if requiresSecret && !r.cfg.Get().Agent.Capabilities.VaultInput {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput required to collect connector secret)", ErrCapabilityDisabled)
	}

	preview := &ConnectorHITLPreview{
		ConnectorID:     connID,
		Name:            name,
		BaseURL:         baseURL,
		AllowedHosts:    allowedHosts,
		AuthType:        authType,
		AuthDescription: authDesc,
		SecretPaths:     secretPaths,
		DocURL:          r.scrubText(docURL),
		PlaybookSkill:   playbookSkill,
		Endpoints:       endpoints,
		PlaybookPreview: playbookPreview,
		RequiresSecret:  requiresSecret,
	}
	approvalID := "hitl_" + uuid.NewString()[:12]
	summary := fmt.Sprintf("Register external connector %s (%s) locked to %s", name, baseURL, strings.Join(allowedHosts, ", "))
	payloadObj := map[string]any{
		"connectorId":      connID,
		"name":             name,
		"baseUrl":          baseURL,
		"allowedHosts":     allowedHosts,
		"authType":         authType,
		"authDescription":  authDesc,
		"defaultHeaders":   defaultHeaders,
		"secretPaths":      secretPaths,
		"docUrl":           docURL,
		"playbookSkill":    playbookSkill,
		"playbook":         playbook,
		"endpoints":        endpoints,
		"requiresSecret":   requiresSecret,
		"secretRef":        secretRef,
		"notes":            notes,
		"connectorPreview": preview,
	}
	payloadBytes, _ := json.Marshal(r.scrubAny(payloadObj))
	if _, err := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		RunID:       runID,
		SessionID:   sessionID,
		Kind:        "connector_register",
		Status:      "pending",
		Summary:     summary,
		PayloadJSON: string(payloadBytes),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}

	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                "connector_register",
		Status:              "pending",
		Summary:             summary,
		RiskTier:            RiskTierL2,
		CanGrantSessionHost: false,
		ConnectorPreview:    preview,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        "connector_register",
		Summary:             summary,
		Risk:                "high",
		RiskTier:            RiskTierL2,
		CanGrantSessionHost: false,
		ApprovalStatus:      "pending",
		ConnectorPreview:    preview,
	}
	return toolExecOutcome{
		Result: r.scrubAny(map[string]any{
			"status":       "awaiting_approval",
			"approvalId":   approvalID,
			"connectorId":  connID,
			"name":         name,
			"baseUrl":      baseURL,
			"allowedHosts": allowedHosts,
		}),
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execConnectorHTTPCall(ctx context.Context, sessionID, runID string, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.connectors == nil {
		r.connectors = NewConnectorRuntime()
	}
	connectorID := strings.TrimSpace(stringArg(args, "connectorId"))
	method := strings.TrimSpace(stringArg(args, "method"))
	reqPath := strings.TrimSpace(stringArg(args, "path"))
	if connectorID == "" || reqPath == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: connector_http_call requires connectorId and path")
	}
	conn, ok := r.cfg.GetConnector(connectorID)
	if !ok {
		if spec, isBuiltin := config.FindBuiltinConnectorSpec(connectorID); isBuiltin {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("%w: built-in connector %q (%s) is not configured yet (configured=false, missing API key; open its setup wizard or run /init %s)", ErrConnectorDisabled, spec.ID, spec.NameEn, spec.ID)
		}
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("%w: %s", config.ErrConnectorNotFound, connectorID)
	}
	if spec, isBuiltin := config.FindBuiltinConnectorSpec(conn.ID); isBuiltin && strings.TrimSpace(conn.SecretRef) == "" && !strings.EqualFold(conn.AuthType, "none") {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("%w: built-in connector %q (%s) has no API key bound (configured=false; open its setup wizard or run /init %s)", ErrConnectorDisabled, spec.ID, spec.NameEn, spec.ID)
	}
	query := stringMapArg(args, "query")
	headers := stringMapArg(args, "headers")
	body := args["body"]

	prep, err := r.connectors.PrepareHTTPCall(r.vault, sessionID, conn, method, reqPath, query, headers, body)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}

	// Read-only methods (GET / HEAD / OPTIONS) execute immediately without HITL!
	if prep.ReadOnly {
		res, execErr := r.connectors.ExecuteHTTPCall(ctx, r.vault, conn, prep)
		if execErr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, execErr
		}
		return toolExecOutcome{
			Result:     res,
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	// Unified PolicyEngine: POST/PUT/PATCH are L1 (respect strict/smart+grant/auto_ops); DELETE is L2 hard red line!
	httpDecision := EvaluateToolPolicy(PolicyRequest{
		Autonomy:  r.currentAutonomy(),
		SessionID: sessionID,
		ToolKind:  "connector_http_call",
		Action:    prep.Method,
	}, r.hasSessionGrant)
	if httpDecision.AutoExecute {
		res, execErr := r.connectors.ExecuteHTTPCall(ctx, r.vault, conn, prep)
		if execErr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, execErr
		}
		return toolExecOutcome{
			Result:     r.scrubAny(res),
			ReadOnly:   false,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	approvalID := "hitl_" + uuid.NewString()[:12]
	summary := fmt.Sprintf("Send HTTP %s %s via connector %s", prep.Method, prep.Path, conn.Name)
	previewCopy := prep.Preview
	payloadObj := map[string]any{
		"prepared":            prep,
		"connectorPreview":    &previewCopy,
		"action":              prep.Method,
		"riskTier":            httpDecision.Tier,
		"canGrantSessionHost": httpDecision.CanGrantSessionHost,
		"grantScope":          httpDecision.GrantHostID,
	}
	payloadBytes, _ := json.Marshal(payloadObj)
	if _, err := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		RunID:       runID,
		SessionID:   sessionID,
		Kind:        "connector_http_call",
		Status:      "pending",
		Summary:     summary,
		PayloadJSON: string(payloadBytes),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}

	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                "connector_http_call",
		Status:              "pending",
		Summary:             summary,
		RiskTier:            httpDecision.Tier,
		CanGrantSessionHost: httpDecision.CanGrantSessionHost,
		ConnectorPreview:    &previewCopy,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        "connector_http_call",
		Summary:             summary,
		Risk:                "high",
		RiskTier:            httpDecision.Tier,
		CanGrantSessionHost: httpDecision.CanGrantSessionHost,
		ApprovalStatus:      "pending",
		ConnectorPreview:    &previewCopy,
	}
	return toolExecOutcome{
		Result: r.scrubAny(map[string]any{
			"status":      "awaiting_approval",
			"approvalId":  approvalID,
			"connectorId": conn.ID,
			"method":      prep.Method,
			"url":         previewCopy.URL,
		}),
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execConnectorSaveSkill(ctx context.Context, sessionID, runID string, args map[string]any, start time.Time) (toolExecOutcome, error) {
	slug := strings.ToLower(strings.TrimSpace(stringArg(args, "slug")))
	title := strings.TrimSpace(stringArg(args, "title"))
	desc := strings.TrimSpace(stringArg(args, "description"))
	content := strings.TrimSpace(stringArg(args, "content"))
	connectorID := strings.ToLower(strings.TrimSpace(stringArg(args, "connectorId")))
	if !IsValidSkillSlug(slug) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: invalid skill slug %q (must match ^[a-z0-9][a-z0-9_-]{1,48}$)", slug)
	}
	if title == "" {
		title = slug
	}
	if content == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: connector_save_skill requires non-empty content")
	}
	if connectorID != "" && r.cfg != nil {
		if _, ok := r.cfg.GetConnector(connectorID); !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("%w: %s", config.ErrConnectorNotFound, connectorID)
		}
	}

	scrubbedContent := r.scrubText(content)
	rendered := FormatSkillMarkdown(slug, r.scrubText(title), r.scrubText(desc), scrubbedContent)
	if len(rendered)+1 > MaxSkillFileBytes {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: skill content exceeds max size (%d bytes)", MaxSkillFileBytes)
	}
	contentPreview := rendered
	if len(contentPreview) > 4000 {
		contentPreview = contentPreview[:4000] + "\n... [truncated]"
	}
	targetPath := fmt.Sprintf("skills/%s/SKILL.md", slug)
	if cleanHome := strings.TrimSpace(r.homeDir); cleanHome != "" {
		targetPath = filepath.Join(cleanHome, "skills", slug, "SKILL.md")
	}
	preview := &ConnectorHITLPreview{
		ConnectorID:    connectorID,
		Slug:           slug,
		TargetPath:     targetPath,
		Title:          r.scrubText(title),
		Description:    r.scrubText(desc),
		ContentPreview: contentPreview,
	}
	skillDecision := EvaluateToolPolicy(PolicyRequest{
		Autonomy:  r.currentAutonomy(),
		SessionID: sessionID,
		ToolKind:  "connector_save_skill",
	}, r.hasSessionGrant)
	if skillDecision.AutoExecute && r.autoSaveSkillFn != nil {
		savedRes, serr := r.autoSaveSkillFn(slug, r.scrubText(title), r.scrubText(desc), rendered, targetPath, connectorID)
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, serr
		}
		savedRes["autoExecuted"] = true
		savedRes["riskTier"] = skillDecision.Tier
		return toolExecOutcome{
			Result:     r.scrubAny(savedRes),
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	approvalID := "hitl_" + uuid.NewString()[:12]
	summary := fmt.Sprintf("Save reusable playbook %s (%s)", slug, targetPath)
	payloadObj := map[string]any{
		"slug":                slug,
		"title":               r.scrubText(title),
		"description":         r.scrubText(desc),
		"content":             rendered,
		"targetPath":          targetPath,
		"connectorId":         connectorID,
		"connectorPreview":    preview,
		"riskTier":            skillDecision.Tier,
		"canGrantSessionHost": skillDecision.CanGrantSessionHost,
		"grantScope":          skillDecision.GrantHostID,
	}
	payloadBytes, _ := json.Marshal(r.scrubAny(payloadObj))
	if _, err := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		RunID:       runID,
		SessionID:   sessionID,
		Kind:        "connector_save_skill",
		Status:      "pending",
		Summary:     summary,
		PayloadJSON: string(payloadBytes),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}

	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                "connector_save_skill",
		Status:              "pending",
		Summary:             summary,
		RiskTier:            skillDecision.Tier,
		CanGrantSessionHost: skillDecision.CanGrantSessionHost,
		ConnectorPreview:    preview,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        "connector_save_skill",
		Summary:             summary,
		Risk:                "high",
		RiskTier:            skillDecision.Tier,
		CanGrantSessionHost: skillDecision.CanGrantSessionHost,
		ApprovalStatus:      "pending",
		ConnectorPreview:    preview,
	}
	resMap := map[string]any{
		"status":     "awaiting_approval",
		"approvalId": approvalID,
		"slug":       slug,
		"title":      preview.Title,
		"path":       targetPath,
	}
	if connectorID != "" {
		resMap["connectorId"] = connectorID
	}
	return toolExecOutcome{
		Result:       r.scrubAny(resMap),
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execConnectorUpdateEndpoints(_ context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.connectors == nil {
		r.connectors = NewConnectorRuntimeWithCacheDir(r.homeDir)
	}
	connectorID := strings.ToLower(strings.TrimSpace(stringArg(args, "connectorId")))
	if connectorID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: connector_update_endpoints requires connectorId")
	}
	if _, ok := r.cfg.GetConnector(connectorID); !ok {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("%w: %s", config.ErrConnectorNotFound, connectorID)
	}

	docURL := strings.TrimSpace(stringArg(args, "docUrl"))
	if docURL != "" {
		if err := r.connectors.ValidateSafeDocURL(docURL); err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: invalid docUrl: %w", err)
		}
		if r.scrubText(docURL) != docURL || strings.Contains(docURL, vault.RedactedPlaceholder) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: docUrl must not contain plaintext secrets")
		}
	}
	playbookSkill := strings.ToLower(strings.TrimSpace(stringArg(args, "playbookSkill")))
	if playbookSkill != "" && !IsValidSkillSlug(playbookSkill) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: invalid playbookSkill slug %q (must match ^[a-z0-9][a-z0-9_-]{1,48}$)", playbookSkill)
	}
	endpoints, epErr := connectorEndpointsArg(args, "endpoints", r.scrubText)
	if epErr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, epErr
	}
	replace := boolArg(args, "replace")
	if docURL == "" && playbookSkill == "" && len(endpoints) == 0 && !replace {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: connector_update_endpoints requires endpoints, docUrl, or playbookSkill")
	}

	nextSettings, saved, _, uerr := r.cfg.UpdateConnectorMetadataWithRev(connectorID, docURL, playbookSkill, endpoints, replace)
	if uerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New(r.scrubText(uerr.Error()))
	}
	if r.emitFn != nil {
		r.emitFn("settings:updated", nextSettings)
	}
	return toolExecOutcome{
		Result: r.scrubAny(map[string]any{
			"status":        "updated",
			"connectorId":   saved.ID,
			"docUrl":        saved.DocURL,
			"playbookSkill": saved.PlaybookSkill,
			"endpointCount": len(saved.Endpoints),
		}),
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}
