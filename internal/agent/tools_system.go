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
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func (r *CapabilityRegistry) execVaultRequestSecret(
	ctx context.Context,
	sessionID, runID, toolCallID, toolName string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	kind := strings.ToLower(strings.TrimSpace(stringArg(args, "kind")))
	switch kind {
	case "api_key", "ssh_password", "ssh_private_key", "proxy_secret", "subscription_url", "probe_secret", "generic_secret":
	case "":
		kind = "generic_secret"
	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported vault secret kind %q", kind)
	}

	label := stringArg(args, "label")
	if label == "" {
		label = kind
	}
	desc := stringArg(args, "description")
	allowExisting := true
	if _, has := args["allowExisting"]; has {
		allowExisting = boolArg(args, "allowExisting")
	}

	var draft *SecretPromptHostDraft
	if hostID := stringArg(args, "hostId"); hostID != "" && r.store != nil {
		if h, err := r.store.GetHost(ctx, hostID); err == nil {
			draft = &SecretPromptHostDraft{
				HostID:   h.ID,
				HostName: h.Name,
				Name:     h.Name,
				Host:     h.Host,
				Port:     h.Port,
				Username: h.Username,
			}
		}
	}

	vaultPrefix := vaultPrefixForSecretKind(kind)
	return r.createPendingSecretPrompt(
		ctx,
		sessionID,
		runID,
		toolCallID,
		toolName,
		kind,
		label,
		desc,
		vaultPrefix,
		allowExisting,
		draft,
		start,
	)
}

func vaultPrefixForSecretKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "host_create", "host_credential_update", "ssh_password", "ssh_private_key":
		return "vault://ssh/"
	case "api_key":
		return "vault://api/"
	case "proxy_secret":
		return "vault://proxy/"
	case "subscription_url":
		return "vault://sub/"
	case "probe_secret":
		return "vault://probe/"
	default:
		return "vault://secret/"
	}
}

func (r *CapabilityRegistry) createPendingSecretPrompt(
	ctx context.Context,
	sessionID, runID, toolCallID, toolName, kind, label, description, vaultPrefix string,
	allowExisting bool,
	draft *SecretPromptHostDraft,
	start time.Time,
) (toolExecOutcome, error) {
	if r.store == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("agent store unavailable for secret prompt")
	}
	payloadMap := map[string]any{}
	if draft != nil {
		payloadMap["hostDraft"] = draft
	}
	payloadBytes, _ := json.Marshal(r.scrubAny(payloadMap))
	rec, err := r.store.CreateSecretPrompt(ctx, r.vault, store.AgentSecretPromptRecord{
		RunID:         runID,
		SessionID:     sessionID,
		ToolCallID:    toolCallID,
		ToolName:      toolName,
		Kind:          kind,
		Status:        "awaiting_secret_input",
		Label:         label,
		Description:   description,
		VaultPrefix:   vaultPrefix,
		AllowExisting: allowExisting,
		PayloadJSON:   string(payloadBytes),
	})
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	st := secretPromptRecordToState(rec)
	part := &UIMessagePart{
		Type:         "secret-input-request",
		SecretPrompt: &st,
	}
	return toolExecOutcome{
		Result: r.scrubAny(map[string]any{
			"status":        "awaiting_secret_input",
			"requestId":     st.RequestID,
			"kind":          st.Kind,
			"label":         st.Label,
			"vaultPrefix":   st.VaultPrefix,
			"allowExisting": st.AllowExisting,
			"hostDraft":     st.HostDraft,
		}),
		ReadOnly:      false,
		PendingSecret: &st,
		SecretPart:    part,
		DurationMs:    time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execSystemInitCheck(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	target := strings.ToLower(strings.TrimSpace(stringArg(args, "target")))
	var raw any
	if r.initStatusPort != nil {
		res, err := r.initStatusPort.GetSetupInboxStatus(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
		}
		raw = res
	} else {
		raw = buildFallbackInitStatus(ctx, r.cfg, r.store, r.vault)
	}
	payload := enrichInitStatusWithTarget(raw, target)
	return toolExecOutcome{
		Result:     r.scrubAny(payload),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func enrichInitStatusWithTarget(raw any, target string) any {
	if strings.TrimSpace(target) == "" || raw == nil {
		return raw
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return raw
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return raw
	}
	m["focusTarget"] = strings.ToLower(strings.TrimSpace(target))
	return m
}

func buildFallbackInitStatus(ctx context.Context, cfgMgr *config.Manager, st *store.Store, v *vault.Vault) map[string]any {
	var cfg config.Settings
	if cfgMgr != nil {
		cfg = cfgMgr.Get()
	} else {
		cfg = config.DefaultSettings()
	}
	llmReady := false
	llmProvider := ""
	for id, p := range cfg.Agent.Providers {
		if !p.Enabled || strings.TrimSpace(p.Endpoint) == "" {
			continue
		}
		if strings.TrimSpace(p.SecretRef) != "" {
			if v == nil {
				llmReady = true
				llmProvider = id
				break
			}
			if payload, _, err := v.Resolve(ctx, p.SecretRef); err == nil && strings.TrimSpace(payload.Secret) != "" {
				llmReady = true
				llmProvider = id
				break
			}
		}
	}
	if !llmReady {
		return map[string]any{
			"llmReady":     false,
			"llmProvider":  "",
			"pendingCount": 0,
			"expiredCount": 0,
			"items":        []any{},
			"probePanel": map[string]any{
				"configured":    false,
				"activeBackend": "none",
				"eligibleHosts": []any{},
				"excludedHosts": []any{},
			},
		}
	}
	existingByID := make(map[string]config.ConnectorConfig, len(cfg.Connectors))
	for _, c := range cfg.Connectors {
		existingByID[strings.ToLower(strings.TrimSpace(c.ID))] = c
	}
	items := make([]map[string]any, 0, 3)
	pending := 0
	expired := 0
	for _, spec := range config.DefaultBuiltinConnectorSpecs() {
		status := "unconfigured"
		acct := ""
		if ex, ok := existingByID[spec.ID]; ok && strings.TrimSpace(ex.SecretRef) != "" {
			status = config.NormalizeConnectorHealthStatus(ex.HealthStatus)
			if status == "" || status == "unconfigured" {
				status = "ready"
			}
			acct = ex.AccountLabel
		}
		if status == "expired" {
			expired++
			pending++
		} else if status == "unconfigured" {
			pending++
		}
		items = append(items, map[string]any{
			"id":           spec.ID,
			"kind":         "connector",
			"builtin":      true,
			"name":         spec.Name,
			"nameEn":       spec.NameEn,
			"category":     spec.Category,
			"baseUrl":      spec.BaseURL,
			"status":       status,
			"accountLabel": acct,
			"desc":         spec.Desc,
			"descEn":       spec.DescEn,
		})
	}
	eligible := []probe.PanelHostEligibility{}
	excluded := []probe.PanelHostEligibility{}
	if st != nil {
		if hosts, err := st.ListHosts(ctx); err == nil {
			for _, h := range hosts {
				elig := probe.EvaluatePanelHostEligibility(h)
				if elig.Eligible {
					eligible = append(eligible, elig)
				} else {
					excluded = append(excluded, elig)
				}
			}
		}
	}
	panelConfigured := strings.TrimSpace(cfg.ProbeHub.Endpoint) != "" ||
		strings.TrimSpace(cfg.ProbeHub.CFWorkerURL) != "" ||
		strings.TrimSpace(cfg.ProbeHub.FallbackPublicBaseURL) != ""
	if !panelConfigured {
		pending++
	}
	return map[string]any{
		"llmReady":     true,
		"llmProvider":  llmProvider,
		"pendingCount": pending,
		"expiredCount": expired,
		"items":        items,
		"probePanel": map[string]any{
			"configured":    panelConfigured,
			"activeBackend": "none",
			"eligibleHosts": eligible,
			"excludedHosts": excluded,
		},
	}
}

func validateAndNormalizeUINav(args map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	route := strings.ToLower(strings.TrimSpace(stringArg(args, "route")))
	tab := strings.TrimSpace(stringArg(args, "tab"))
	if route != "" {
		switch route {
		case "agent":
			if tab != "" {
				tab = strings.ToLower(tab)
			}
		case "monitor":
			if tab != "" {
				tab = strings.ToLower(tab)
			}
		case "hosts":
			if tab != "" {
				lt := strings.ToLower(tab)
				switch lt {
				case "overview", "ssh", "sftp", "logs":
					tab = lt
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported hosts tab %q (must be overview|ssh|sftp|logs)", tab)
				}
			}
		case "workflows", "flows":
			if tab != "" {
				lt := strings.ToLower(tab)
				switch lt {
				case "hub", "canvas", "replay", "runbook", "files", "runs":
					tab = lt
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported %s tab %q (must be hub|canvas|replay|runbook|files|runs)", route, tab)
				}
			}
		case "subscriptions":
			if tab != "" {
				lt := strings.ToLower(tab)
				switch lt {
				case "nodes", "sources", "routing", "publish":
					tab = lt
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported subscriptions tab %q (must be nodes|sources|routing|publish)", tab)
				}
			}
		case "speedtest":
			if tab != "" {
				lt := strings.ToLower(tab)
				switch lt {
				case "live", "schedules", "logs":
					tab = lt
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported speedtest tab %q (must be live|schedules|logs)", tab)
				}
			}
		case "routetrace":
			if tab != "" {
				lt := strings.ToLower(tab)
				switch lt {
				case "dual", "return", "outbound":
					tab = lt
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported routetrace tab %q (must be dual|return|outbound)", tab)
				}
			}
		case "proxy":
			if tab != "" {
				lt := strings.ToLower(tab)
				switch lt {
				case "overview", "groups", "connections", "rules", "logs", "tools":
					tab = lt
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported proxy tab %q (must be overview|groups|connections|rules|logs|tools)", tab)
				}
			}
		case "settings":
			if tab != "" {
				switch strings.ToLower(tab) {
				case "appearance":
					tab = "appearance"
				case "agent":
					tab = "agent"
				case "connectors":
					tab = "connectors"
				case "vault":
					tab = "vault"
				case "probehub", "probe_hub", "probe-hub":
					tab = "probeHub"
				case "localproxy", "local_proxy", "local-proxy", "proxy":
					tab = "localProxy"
				case "general":
					tab = "general"
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported settings tab %q (must be appearance|agent|connectors|vault|probeHub|localProxy|general)", tab)
				}
			}
		default:
			return nil, fmt.Errorf("INVALID_ARGS: unsupported ui_nav route %q (must be agent|monitor|hosts|flows|workflows|subscriptions|speedtest|routetrace|proxy|settings)", route)
		}
		out["route"] = route
	}
	if tab != "" {
		out["tab"] = tab
	}
	flowSlug := strings.TrimSpace(stringArg(args, "flowSlug"))
	if flowSlug == "" {
		flowSlug = strings.TrimSpace(stringArg(args, "flow_slug"))
	}
	if flowSlug != "" {
		out["flowSlug"] = flowSlug
	}
	stepID := strings.TrimSpace(stringArg(args, "stepId"))
	if stepID == "" {
		stepID = strings.TrimSpace(stringArg(args, "step_id"))
	}
	if stepID != "" {
		out["stepId"] = stepID
	}
	return out, nil
}

func (r *CapabilityRegistry) execLogsSearch(ctx context.Context, caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if !caps.LogSearch {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (logSearch)", ErrCapabilityDisabled)
	}
	hostID := stringArg(args, "hostId")
	query := stringArg(args, "query")
	limit := intArg(args, "limit", 30)
	var hostLogs []store.HostLogRecord
	if hostID != "" {
		hostLogs, _ = r.store.ListHostLogs(ctx, hostID, limit)
	}
	var sysLogs []LogEntryView
	if r.listLog != nil {
		sysLogs = r.listLog("all", query, limit)
	}
	return toolExecOutcome{
		Result: r.scrubAny(map[string]any{
			"hostLogs": hostLogs,
			"sysLogs":  sysLogs,
		}),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execUINav(caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if !caps.UINav {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (uiNav)", ErrCapabilityDisabled)
	}
	normNav, nerr := validateAndNormalizeUINav(args)
	if nerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, nerr
	}
	directive := r.scrubAny(normNav)
	if r.emitFn != nil {
		r.emitFn("agent:ui_nav", directive)
	}
	return toolExecOutcome{
		Result:     map[string]any{"ok": true, "nav": directive},
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execSettingsPatch(ctx context.Context, sessionID, runID string, cfg config.Settings, caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if !caps.SettingsPatch {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (settingsPatch)", ErrCapabilityDisabled)
	}
	ops, err := parsePatchOps(args)
	if err != nil {
		return toolExecOutcome{}, err
	}
	// Manual-only guard: Agent can NEVER modify agent.capabilities.* or whole-object agent
	for _, op := range ops {
		p := strings.ToLower(strings.TrimSpace(op.Path))
		if p == "agent" || p == "agent.capabilities" || strings.HasPrefix(p, "agent.capabilities.") {
			return toolExecOutcome{}, fmt.Errorf("%w: MANUAL_ONLY_POLICY blocks %s", ErrManualOnlySetting, op.Path)
		}
	}
	previewOnly := cfg.Agent.Autonomy == "hot-preview"
	out, err := r.cfg.Patch(config.PatchRequest{
		Caller:      "agent",
		Ops:         ops,
		PreviewOnly: previewOnly,
	})
	if errors.Is(err, config.ErrHITLRequired) && out.HITLCard != nil {
		approvalID := "hitl_" + uuid.NewString()[:12]
		cleanCard, _ := r.scrubAny(out.HITLCard).(*config.HITLApprovalCard)
		if cleanCard == nil {
			cleanCard = out.HITLCard
		}
		payloadJSON, _ := json.Marshal(map[string]any{
			"diffCard":   cleanCard,
			"patchToken": out.HITLCard.Token,
		})
		if _, herr := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
			ID:          approvalID,
			RunID:       runID,
			SessionID:   sessionID,
			Kind:        "settings_patch",
			Status:      "pending",
			Summary:     cleanCard.Summary,
			PayloadJSON: string(payloadJSON),
			ExpiresAt:   cleanCard.ExpiresAt,
		}); herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("persist settings_patch HITL request: %w", herr)
		}
		state := &HITLState{
			ApprovalID:          approvalID,
			RunID:               runID,
			SessionID:           sessionID,
			Kind:                "settings_patch",
			Status:              "pending",
			Summary:             cleanCard.Summary,
			RiskTier:            RiskTierL2,
			CanGrantSessionHost: false,
			DiffCard:            cleanCard,
		}
		part := &UIMessagePart{
			Type:                "approval-request",
			ApprovalID:          approvalID,
			ApprovalKind:        "settings_patch",
			Summary:             cleanCard.Summary,
			Risk:                "high",
			RiskTier:            RiskTierL2,
			CanGrantSessionHost: false,
			ApprovalStatus:      "pending",
			DiffCard:            cleanCard,
		}
		return toolExecOutcome{
			Result:       map[string]any{"status": "pending_hitl", "approvalId": approvalID, "token": cleanCard.Token},
			PendingHITL:  state,
			ApprovalPart: part,
			DurationMs:   time.Since(start).Milliseconds(),
		}, nil
	}
	if err != nil {
		return toolExecOutcome{}, err
	}
	if out.Applied && r.emitFn != nil {
		r.emitFn("settings:updated", out.Settings)
	} else if previewOnly && r.emitFn != nil {
		r.emitFn("settings:preview", out.Settings)
	}
	return toolExecOutcome{
		Result:     map[string]any{"applied": out.Applied, "previewOnly": previewOnly, "diffs": out.Diffs},
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execReadSkill(args map[string]any, start time.Time) (toolExecOutcome, error) {
	slug := strings.ToLower(strings.TrimSpace(stringArg(args, "slug")))
	skills := LoadSkillsWithUserDir(r.homeDir)
	if slug == "" {
		list := make([]map[string]any, 0, len(skills))
		for _, sk := range skills {
			list = append(list, map[string]any{
				"id":          sk.ID,
				"name":        sk.Name,
				"description": sk.Description,
				"source":      sk.Source,
			})
		}
		return toolExecOutcome{
			Result:     r.scrubAny(map[string]any{"skills": list, "count": len(list)}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}
	for _, sk := range skills {
		if strings.EqualFold(sk.ID, slug) || strings.EqualFold(sk.Name, slug) {
			return toolExecOutcome{
				Result: r.scrubAny(map[string]any{
					"id":          sk.ID,
					"name":        sk.Name,
					"description": sk.Description,
					"source":      sk.Source,
					"content":     r.scrubText(sk.Content),
				}),
				ReadOnly:   true,
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
	}
	return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
		fmt.Errorf("%w: skill %q not found", ErrInvalidInput, slug)
}

func (r *CapabilityRegistry) execUpdaterCheck(ctx context.Context, cfg config.Settings, start time.Time) (toolExecOutcome, error) {
	if r.updaterPort != nil {
		res, err := r.updaterPort.CheckNowReadOnly(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
		}
		return toolExecOutcome{
			Result:     r.scrubAny(res),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}
	return toolExecOutcome{
		Result: r.scrubAny(map[string]any{
			"channel":        cfg.Updater.Channel,
			"checkInterval":  cfg.Updater.CheckInterval,
			"downloadPolicy": cfg.Updater.DownloadPolicy,
			"skippedVersion": cfg.Updater.SkippedVersion,
			"installOnQuit":  cfg.Updater.InstallOnQuit,
		}),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execSessionRename(ctx context.Context, sessionID string, args map[string]any, start time.Time) (toolExecOutcome, error) {
	title := stringArg(args, "title")
	if strings.TrimSpace(sessionID) == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("%w: no active session to rename", ErrInvalidInput)
	}
	var dto SessionDTO
	var err error
	if r.renameSessionFn != nil {
		dto, err = r.renameSessionFn(ctx, sessionID, title, "agent")
	} else {
		clean := sanitizeSessionTitle(r.scrubText(title))
		if clean == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("%w: session title cannot be empty", ErrInvalidInput)
		}
		rec, uerr := r.store.UpdateChatSessionMeta(ctx, r.vault, sessionID, store.UpdateChatSessionMetaInput{
			Title: &clean,
		})
		if uerr != nil {
			if errors.Is(uerr, store.ErrSessionNotFound) {
				err = fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
			} else {
				err = uerr
			}
		} else {
			dto = sessionRecordToDTO(rec)
			if r.emitFn != nil {
				r.emitFn("agent:session_updated", SessionUpdatedEvent{
					SessionID: dto.ID,
					Title:     dto.Title,
					UpdatedAt: dto.UpdatedAt,
					Source:    "agent",
				})
			}
		}
	}
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	return toolExecOutcome{
		Result: r.scrubAny(map[string]any{
			"status":    "renamed",
			"sessionId": dto.ID,
			"title":     dto.Title,
		}),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}
