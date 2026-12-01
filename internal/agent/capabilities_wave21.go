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
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

// wave21SecretFieldKeys are stripped defensively from any Agent tool result so
// zero plaintext tokens, subscription URLs, or proxy credentials can ever enter LLM context.
var wave21SecretFieldKeys = map[string]bool{
	"secret":           true,
	"password":         true,
	"passphrase":       true,
	"privatekey":       true,
	"private_key":      true,
	"token":            true,
	"writetoken":       true,
	"write_token":      true,
	"readtoken":        true,
	"read_token":       true,
	"rawurl":           true,
	"raw_url":          true,
	"subscribeurl":        true,
	"subscribe_url":       true,
	"singboximporturl":    true,
	"clashimporturl":      true,
	"clash_import_url":    true,
	"importurl":           true,
	"import_url":          true,
	"cfapitoken":          true,
	"cf_api_token":     true,
	"apitoken":         true,
	"api_token":        true,
	"apikey":              true,
	"api_key":             true,
	"uuid":                true,
	"obfs_password":       true,
	"obfspassword":        true,
	"writemastersecret":   true,
	"write_master_secret": true,
}

func (r *CapabilityRegistry) sanitizeAgentResult(v any) any {
	return sanitizeAgentValue(r.scrubAny(v))
}

func (m *Manager) sanitizeAgentResult(v any) any {
	return sanitizeAgentValue(m.scrubAny(v))
}

func sanitizeAgentValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if wave21SecretFieldKeys[strings.ToLower(strings.TrimSpace(k))] {
				out[k] = vault.RedactedPlaceholder
				continue
			}
			out[k] = sanitizeAgentValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sanitizeAgentValue(item)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, item := range x {
			if m, ok := sanitizeAgentValue(item).(map[string]any); ok {
				out[i] = m
			}
		}
		return out
	default:
		return v
	}
}

func isWave21HITLKind(kind string) bool {
	switch kind {
	case "sub_source_manage",
		"sub_node_manage",
		"sub_routing_save",
		"sub_profile_publish",
		"probe_hub_manage",
		"workflow_save",
		"custom_node_manage":
		return true
	default:
		return false
	}
}

func (r *CapabilityRegistry) appendWave21ToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	if caps.VPSRead {
		defs = append(defs,
			LLMToolDef{
				Name:        "probe_telemetry_read",
				Description: "Read-only zero-SSH live telemetry (CPU, RAM, disk, Rx/Tx bandwidth, monthly traffic, CT/CU/CM carrier latency sparkline) and Probe Hub WebSocket receiver status for one or all hosts",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId": map[string]any{"type": "string", "description": "Optional host ID; omit to retrieve all hosts and hub status"},
					},
				},
			},
			LLMToolDef{
				Name:        "vps_direct_nic_probe",
				Description: "Read-only local NIC enumeration and direct-NIC TCP reachability/RTT test bypassing OS TUN",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId":       map[string]any{"type": "string", "description": "Optional target host ID to probe via local NIC"},
						"preferredNic": map[string]any{"type": "string", "description": "Optional local NIC name (e.g. WLAN or Ethernet)"},
						"listOnly":     map[string]any{"type": "boolean", "description": "When true, only list available local physical NICs without dialing"},
					},
				},
			},
		)
	}

	if caps.VPSManage {
		defs = append(defs, LLMToolDef{
			Name:        "probe_hub_manage",
			Description: "Configure or operate the dual-mode Probe Hub (Cloudflare Worker+DO primary or fallback public host Caddy /probe/*). Never pass plaintext API tokens — collect Cloudflare token via vault_request_secret(kind=\"probe_secret\") and pass cfTokenSecretRef (vault://probe/*). All write/deploy/rotate/reconnect actions require mandatory HITL approval; action=\"test_connection\" is read-only.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{"save_config", "deploy_cloudflare", "deploy_host", "deploy_probes", "rotate_tokens", "reconnect", "test_connection"},
					},
					"mode":                  map[string]any{"type": "string", "enum": []string{"auto", "cloudflare", "host", "disabled"}},
					"cfAccountId":           map[string]any{"type": "string"},
					"cfTokenSecretRef":      map[string]any{"type": "string", "description": "Opaque vault://probe/* handle for Cloudflare API token"},
					"cfWorkerName":          map[string]any{"type": "string"},
					"cfWorkerUrl":           map[string]any{"type": "string"},
					"cfCustomDomain":        map[string]any{"type": "string"},
					"fallbackHostId":        map[string]any{"type": "string"},
					"fallbackPublicBaseUrl": map[string]any{"type": "string"},
					"fallbackPort":          map[string]any{"type": "integer"},
					"confirmCaddyInit":      map[string]any{"type": "boolean"},
					"autoLinkSubscriptions": map[string]any{"type": "boolean"},
					"monthlyQuotaWarnPct":   map[string]any{"type": "integer"},
					"hostIds":               map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"confirm":               map[string]any{"type": "boolean"},
				},
				"required": []string{"action"},
			},
		})
	}

	if caps.WorkflowEdit {
		defs = append(defs,
			LLMToolDef{
				Name:        "workflow_save",
				Description: "HITL-gated persistence for transparent ops playbooks: clone an official template (action=\"clone_template\"), save a workflow definition (action=\"save\"; bind real managed host IDs via definition.targetHostIds and optional per-step node.hostId overrides, plus self-contained inlineDef with vault:// secret handles only and optional section phase headers), or update Cron schedule (action=\"set_cron\")",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":        map[string]any{"type": "string", "enum": []string{"clone_template", "save", "set_cron"}},
						"templateId":    map[string]any{"type": "string"},
						"workflowId":    map[string]any{"type": "string"},
						"name":          map[string]any{"type": "string"},
						"targetHostIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Real managed host IDs bound to this workflow"},
						"definition":    map[string]any{"type": "object", "description": "Workflow definition (supports targetHostIds, per-step node.hostId, self-contained inlineDef, and optional section; zero plaintext secrets)"},
						"cronExpr":      map[string]any{"type": "string"},
						"cronEnabled":   map[string]any{"type": "boolean"},
					},
				},
			},
			LLMToolDef{
				Name:        "custom_node_manage",
				Description: "HITL-gated management of Custom Nodes: delete a user/agent custom node (action=\"delete\") or reset an official preset custom node back to defaults (action=\"reset_official\")",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{"type": "string", "enum": []string{"delete", "reset_official"}},
						"id":     map[string]any{"type": "string", "description": "Custom node ID (e.g. custom.my-check or official.protocol.singbox)"},
					},
					"required": []string{"action", "id"},
				},
			},
		)
	}

	if caps.SubscriptionRead {
		defs = append(defs,
			LLMToolDef{
				Name:        "sub_overview_read",
				Description: "Read-only 100% redacted overview of the Nodes & Subscriptions module: proxy node pool, external subscription sources & traffic quotas, routing profiles, and subscription publish profiles",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			LLMToolDef{
				Name:        "sub_preview_compile",
				Description: "Read-only pre-flight compilation & 3-gate check (strict_guard, validator status, slot distribution, and 100% redacted sing-box JSON / Clash Mihomo YAML / URI list preview) for a subscription profile (supports targetFormat singbox_mobile, singbox_desktop, clash_mihomo, uri_list)",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"profileId": map[string]any{"type": "string"},
					},
					"required": []string{"profileId"},
				},
			},
		)
	}

	if caps.SubscriptionManage {
		defs = append(defs,
			LLMToolDef{
				Name:        "sub_source_manage",
				Description: "HITL-gated external subscription source management: save (add/update), delete, or sync. defaultTier MUST be \"proxy\" or \"download\" (never \"strict\"). Never pass plaintext URLs — collect via vault_request_secret(kind=\"subscription_url\") and pass urlSecretRef (vault://sub/*).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":             map[string]any{"type": "string", "enum": []string{"save", "delete", "sync"}},
						"id":                 map[string]any{"type": "string"},
						"sourceId":           map[string]any{"type": "string"},
						"name":               map[string]any{"type": "string"},
						"urlSecretRef":       map[string]any{"type": "string", "description": "Opaque vault://sub/* handle for subscription URL"},
						"userAgent":          map[string]any{"type": "string"},
						"syncCron":           map[string]any{"type": "string"},
						"filterIncludeRegex": map[string]any{"type": "string"},
						"filterExcludeRegex": map[string]any{"type": "string"},
						"namePrefix":         map[string]any{"type": "string"},
						"defaultTier":        map[string]any{"type": "string", "enum": []string{"proxy", "download"}},
					},
					"required": []string{"action"},
				},
			},
			LLMToolDef{
				Name:        "sub_node_manage",
				Description: "HITL-gated proxy node pool management: update_tier (promoting to \"strict\" requires confirmStrict=true and guards against external source contamination), set_primary, set_enabled, save, delete, or import_uri (credentials stripped into Vault)",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":              map[string]any{"type": "string", "enum": []string{"update_tier", "set_primary", "set_enabled", "save", "delete", "import_uri"}},
						"nodeId":              map[string]any{"type": "string"},
						"hostId":              map[string]any{"type": "string"},
						"tier":                map[string]any{"type": "string", "enum": []string{"strict", "quality", "proxy", "download", "disabled"}},
						"confirmStrict":       map[string]any{"type": "boolean"},
						"allowExternalStrict": map[string]any{"type": "boolean"},
						"enabled":             map[string]any{"type": "boolean"},
						"node":                map[string]any{"type": "object"},
						"rawText":             map[string]any{"type": "string", "description": "Proxy URIs/Clash YAML/sing-box JSON for import_uri (encrypted into Vault immediately, never echoed)"},
						"defaultTier":         map[string]any{"type": "string", "enum": []string{"proxy", "download"}},
						"namePrefix":          map[string]any{"type": "string"},
					},
					"required": []string{"action"},
				},
			},
			LLMToolDef{
				Name:        "sub_routing_save",
				Description: "HITL-gated creation, update, or deletion of L0/L1/L2 tiered routing profiles (L1 matchType supports domain, domain_suffix, domain_keyword, ip_cidr, and process_name for desktop sing-box & Clash Mihomo)",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":             map[string]any{"type": "string", "enum": []string{"save", "delete"}},
						"id":                 map[string]any{"type": "string"},
						"name":               map[string]any{"type": "string"},
						"description":        map[string]any{"type": "string"},
						"l0Baseline":         map[string]any{"type": "object"},
						"l1CustomRules":      map[string]any{"type": "array"},
						"l2RuleSets":         map[string]any{"type": "array"},
						"finalSlot":          map[string]any{"type": "string", "enum": []string{"strict", "quality", "proxy", "download", "direct", "block"}},
						"customTemplatePath": map[string]any{"type": "string"},
					},
				},
			},
			LLMToolDef{
				Name:        "sub_profile_publish",
				Description: "HITL-gated subscription profile persistence & publishing lifecycle: save (targetFormat supports singbox_mobile, singbox_desktop, clash_mihomo [.yaml], uri_list), delete, init_host, publish (compile + SFTP push + origin SHA-256 verify), rotate_token, revoke, or export_local",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":        map[string]any{"type": "string", "enum": []string{"save", "delete", "init_host", "publish", "rotate_token", "revoke", "export_local"}},
						"profileId":     map[string]any{"type": "string"},
						"profile":       map[string]any{"type": "object"},
						"targetFormat":  map[string]any{"type": "string", "enum": []string{"singbox_mobile", "singbox_desktop", "clash_mihomo", "uri_list"}},
						"hostId":        map[string]any{"type": "string"},
						"remoteDir":     map[string]any{"type": "string"},
						"publicBaseUrl": map[string]any{"type": "string"},
						"confirmed":     map[string]any{"type": "boolean"},
						"destPath":      map[string]any{"type": "string"},
					},
					"required": []string{"action"},
				},
			},
		)
	}

	return defs
}

func (r *CapabilityRegistry) createWave21HITLProposal(
	ctx context.Context,
	sessionID, runID, kind, summary, commandPreview string,
	payload map[string]any,
	extraResult map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.store == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("agent store unavailable for HITL approval")
	}
	approvalID := "hitl_" + uuid.NewString()[:12]
	scrubbedSummary := r.scrubText(summary)
	scrubbedCmd := r.scrubText(commandPreview)
	riskTier := defaultRiskTierForHITLKind(kind)
	if payload != nil {
		if _, has := payload["riskTier"]; !has {
			payload["riskTier"] = riskTier
		}
		payload["canGrantSessionHost"] = false
	}
	payloadBytes, _ := json.Marshal(r.scrubAny(payload))
	if _, err := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		SessionID:   sessionID,
		RunID:       runID,
		Kind:        kind,
		Status:      "pending",
		Summary:     scrubbedSummary,
		PayloadJSON: string(payloadBytes),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                kind,
		Status:              "pending",
		Summary:             scrubbedSummary,
		RiskTier:            riskTier,
		CanGrantSessionHost: false,
		Command:             scrubbedCmd,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        kind,
		Summary:             scrubbedSummary,
		Command:             scrubbedCmd,
		Risk:                "high",
		RiskTier:            riskTier,
		CanGrantSessionHost: false,
		ApprovalStatus:      "pending",
	}
	res := map[string]any{
		"status":       "awaiting_approval",
		"approvalId":   approvalID,
		"approvalKind": kind,
		"summary":      scrubbedSummary,
	}
	for k, v := range extraResult {
		res[k] = v
	}
	return toolExecOutcome{
		Result:       r.sanitizeAgentResult(res),
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

// --- ui_nav Wave 21 normalization ---

func validateAndNormalizeUINav(args map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	route := strings.ToLower(strings.TrimSpace(stringArg(args, "route")))
	tab := strings.TrimSpace(stringArg(args, "tab"))
	if route != "" {
		switch route {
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
		case "workflows":
			if tab != "" {
				lt := strings.ToLower(tab)
				switch lt {
				case "hub", "canvas", "replay":
					tab = lt
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported workflows tab %q (must be hub|canvas|replay)", tab)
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
				case "general":
					tab = "general"
				default:
					return nil, fmt.Errorf("INVALID_ARGS: unsupported settings tab %q (must be appearance|agent|connectors|vault|probeHub|general)", tab)
				}
			}
		default:
			return nil, fmt.Errorf("INVALID_ARGS: unsupported ui_nav route %q (must be hosts|workflows|subscriptions|settings)", route)
		}
		out["route"] = route
	}
	if tab != "" {
		out["tab"] = tab
	}
	return out, nil
}

// --- SSH Route extraction & cycle validation for vps_create_host / vps_update_host ---

type parsedSSHRouteArgs struct {
	Provided   bool
	Mode       string
	ProxyURL   string
	JumpHostID string
	BindNIC    string
	ConsoleURL string
	ConsoleNote string
}

func extractSSHRouteArgs(args map[string]any) (parsedSSHRouteArgs, error) {
	var out parsedSSHRouteArgs
	if v := stringArg(args, "sshRouteMode"); v != "" {
		out.Provided = true
		out.Mode = v
	}
	if _, ok := args["sshProxyUrl"]; ok {
		out.Provided = true
		out.ProxyURL = stringArg(args, "sshProxyUrl")
	}
	if _, ok := args["sshJumpHostId"]; ok {
		out.Provided = true
		out.JumpHostID = stringArg(args, "sshJumpHostId")
	}
	if _, ok := args["sshBindNic"]; ok {
		out.Provided = true
		out.BindNIC = stringArg(args, "sshBindNic")
	}
	if _, ok := args["consoleUrl"]; ok {
		out.Provided = true
		out.ConsoleURL = stringArg(args, "consoleUrl")
	}
	if _, ok := args["consoleNote"]; ok {
		out.Provided = true
		out.ConsoleNote = stringArg(args, "consoleNote")
	}

	if rawCfg, ok := args["sshRouteConfig"]; ok && rawCfg != nil {
		cfgMap, ok := rawCfg.(map[string]any)
		if !ok {
			return out, errors.New("INVALID_ARGS: sshRouteConfig must be an object")
		}
		for _, forbidden := range []string{"password", "proxyPassword", "secret", "token", "passphrase", "privateKey", "apiKey"} {
			if raw, exists := cfgMap[forbidden]; exists && strings.TrimSpace(fmt.Sprint(raw)) != "" {
				return out, fmt.Errorf("PLAINTEXT_SECRET_FORBIDDEN: sshRouteConfig.%s is not allowed; store credentials in Vault and pass a vault://proxy/* handle", forbidden)
			}
		}
		out.Provided = true
		if v := stringArg(cfgMap, "mode"); v != "" && out.Mode == "" {
			out.Mode = v
		}
		if v := stringArg(cfgMap, "proxyUrl"); v != "" {
			out.ProxyURL = v
		} else if v := stringArg(cfgMap, "sshProxyUrl"); v != "" {
			out.ProxyURL = v
		}
		if ref := stringArg(cfgMap, "proxySecretRef"); ref != "" {
			if !vault.IsValidVaultRef(ref) || !vault.HasScopePrefix(ref, vault.ScopeProxy) {
				return out, errors.New("INVALID_ARGS: sshRouteConfig.proxySecretRef must be an opaque vault://proxy/* handle")
			}
		}
		if v := stringArg(cfgMap, "jumpHostId"); v != "" {
			out.JumpHostID = v
		} else if v := stringArg(cfgMap, "sshJumpHostId"); v != "" {
			out.JumpHostID = v
		}
		if v := stringArg(cfgMap, "bindNic"); v != "" {
			out.BindNIC = v
		} else if v := stringArg(cfgMap, "sshBindNic"); v != "" {
			out.BindNIC = v
		}
		if v := stringArg(cfgMap, "consoleUrl"); v != "" {
			out.ConsoleURL = v
		}
		if v := stringArg(cfgMap, "consoleNote"); v != "" {
			out.ConsoleNote = v
		}
	}
	return out, nil
}

func (r *CapabilityRegistry) validateSSHRouteWithStore(
	ctx context.Context,
	hostID, mode, proxyURL, jumpHostID, bindNIC, consoleURL string,
) (string, error) {
	validatedMode, err := ssh.ValidateSSHRoute(hostID, mode, proxyURL, jumpHostID, bindNIC, consoleURL)
	if err != nil {
		return "", fmt.Errorf("INVALID_ARGS: %w", err)
	}
	if validatedMode == "jump" && r.store != nil {
		hosts, lerr := r.store.ListHosts(ctx)
		if lerr != nil {
			return "", lerr
		}
		byID := make(map[string]store.HostRecord, len(hosts))
		for _, h := range hosts {
			byID[h.ID] = h
		}
		cleanJump := strings.TrimSpace(jumpHostID)
		if _, exists := byID[cleanJump]; !exists {
			return "", fmt.Errorf("INVALID_ARGS: jump host %q does not exist", cleanJump)
		}
		// Multi-hop cycle check (e.g. A -> B -> A) and max 3 hops limit (matches HostService.UpdateHost).
		visited := map[string]bool{}
		if strings.TrimSpace(hostID) != "" {
			visited[strings.TrimSpace(hostID)] = true
		}
		curHop := cleanJump
		for hops := 1; curHop != ""; hops++ {
			if visited[curHop] {
				return "", fmt.Errorf("INVALID_ARGS: %w (%s)", ssh.ErrJumpCycle, curHop)
			}
			if hops > 3 {
				return "", fmt.Errorf("INVALID_ARGS: %w (max 3 jump hops exceeded)", ssh.ErrJumpCycle)
			}
			visited[curHop] = true
			hopHost, ok := byID[curHop]
			if !ok || strings.ToLower(strings.TrimSpace(hopHost.SSHRouteMode)) != "jump" {
				break
			}
			curHop = strings.TrimSpace(hopHost.SSHJumpHostID)
		}
	}
	return validatedMode, nil
}

// --- Tool 1 & 2: Subscription Read-Only Tools ---

func (r *CapabilityRegistry) execSubOverviewRead(ctx context.Context, start time.Time) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	overview, err := r.subscriptionPort.GetOverview(ctx)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(overview),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execSubPreviewCompile(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	profileID := stringArg(args, "profileId")
	if profileID == "" {
		profileID = stringArg(args, "id")
	}
	if profileID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required")
	}
	res, err := r.subscriptionPort.PreviewCompile(ctx, profileID)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(res),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// --- Tool 3: sub_source_manage (HITL-gated) ---

func (r *CapabilityRegistry) execSubSourceManage(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	switch action {
	case "save":
		// Reject any raw plaintext URL parameter to enforce zero-trust Vault capture.
		if rawURL := stringArg(args, "url"); rawURL != "" {
			return toolExecOutcome{
				Result: map[string]any{
					"status":         "needs_secret",
					"recommendedTool": "vault_request_secret",
					"secretKind":     "subscription_url",
					"message":        "Never pass plaintext subscription URLs directly. Call vault_request_secret(kind=\"subscription_url\", label=\"...\") first, then pass the returned vault://sub/* handle in urlSecretRef.",
				},
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		sourceID := stringArg(args, "id")
		if sourceID == "" {
			sourceID = stringArg(args, "sourceId")
		}
		name := stringArg(args, "name")
		if name == "" && sourceID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: name is required when creating a subscription source")
		}
		defaultTier := strings.ToLower(strings.TrimSpace(stringArg(args, "defaultTier")))
		if defaultTier == "" {
			defaultTier = "proxy"
		}
		if defaultTier != "proxy" && defaultTier != "download" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: external subscription source defaultTier %q forbidden (must be proxy or download; strict is strictly disallowed)", defaultTier)
		}
		urlRef := strings.TrimSpace(stringArg(args, "urlSecretRef"))
		if urlRef == "" && sourceID == "" {
			return toolExecOutcome{
				Result: map[string]any{
					"status":          "needs_secret",
					"recommendedTool": "vault_request_secret",
					"secretKind":      "subscription_url",
					"label":           "Subscription URL (" + name + ")",
					"message":         "Subscription URL secret handle is missing. Call vault_request_secret(kind=\"subscription_url\") to collect the URL locally into Vault (vault://sub/*), then retry sub_source_manage with urlSecretRef.",
				},
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		if urlRef != "" && (!vault.IsValidVaultRef(urlRef) || !vault.HasScopePrefix(urlRef, vault.ScopeSub)) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: urlSecretRef must be an opaque vault://sub/* handle (plaintext URLs and cross-scope handles are forbidden)")
		}
		sourceObj := map[string]any{
			"id":                 sourceID,
			"name":               name,
			"urlSecretRef":       urlRef,
			"userAgent":          stringArg(args, "userAgent"),
			"syncCron":           stringArg(args, "syncCron"),
			"filterIncludeRegex": stringArg(args, "filterIncludeRegex"),
			"filterExcludeRegex": stringArg(args, "filterExcludeRegex"),
			"namePrefix":         stringArg(args, "namePrefix"),
			"defaultTier":        defaultTier,
		}
		summary := fmt.Sprintf("Save external subscription source %q (defaultTier=%s)", nonEmptyStr(name, sourceID), defaultTier)
		cmd := fmt.Sprintf("sub_source_manage save name=%q defaultTier=%s urlSecretRef=%s", nonEmptyStr(name, sourceID), defaultTier, nonEmptyStr(urlRef, "(keep)"))
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_source_manage", summary, cmd, map[string]any{
			"action": "save",
			"source": sourceObj,
		}, map[string]any{"action": "save", "defaultTier": defaultTier}, start)

	case "delete":
		sourceID := nonEmptyStr(stringArg(args, "sourceId"), stringArg(args, "id"))
		if sourceID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sourceId is required for delete")
		}
		summary := fmt.Sprintf("Delete external subscription source %q and clean up its imported nodes", sourceID)
		cmd := fmt.Sprintf("sub_source_manage delete sourceId=%s", sourceID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_source_manage", summary, cmd, map[string]any{
			"action":   "delete",
			"sourceId": sourceID,
		}, map[string]any{"action": "delete", "sourceId": sourceID}, start)

	case "sync":
		sourceID := nonEmptyStr(stringArg(args, "sourceId"), stringArg(args, "id"))
		if sourceID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sourceId is required for sync")
		}
		summary := fmt.Sprintf("Sync external subscription source %q (diff pool & refresh quota)", sourceID)
		cmd := fmt.Sprintf("sub_source_manage sync sourceId=%s", sourceID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_source_manage", summary, cmd, map[string]any{
			"action":   "sync",
			"sourceId": sourceID,
		}, map[string]any{"action": "sync", "sourceId": sourceID}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_source_manage action %q (must be save|delete|sync)", action)
	}
}

// --- Tool 4: sub_node_manage (HITL-gated) ---

func (r *CapabilityRegistry) execSubNodeManage(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	switch action {
	case "update_tier":
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		tier := strings.ToLower(strings.TrimSpace(stringArg(args, "tier")))
		if nodeID == "" || tier == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: update_tier requires nodeId and tier")
		}
		switch tier {
		case "strict", "quality", "proxy", "download", "disabled":
		default:
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: invalid node tier %q", tier)
		}
		confirmStrict := boolArg(args, "confirmStrict")
		allowExternalStrict := boolArg(args, "allowExternalStrict")
		if tier == "strict" && !confirmStrict {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("STRICT_CONFIRM_REQUIRED: promoting a node to strict tier requires confirmStrict=true and explicit user approval")
		}
		// Anti-contamination check: inspect node sourceType in overview when promoting to strict
		var nodeSourceType string
		if tier == "strict" {
			if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
				if rawNodes, ok := ov["nodes"].([]any); ok {
					for _, rn := range rawNodes {
						if nm, ok := rn.(map[string]any); ok && stringArg(nm, "id") == nodeID {
							nodeSourceType = strings.ToLower(stringArg(nm, "sourceType"))
							break
						}
					}
				} else if typedNodes, ok := ov["nodes"].([]map[string]any); ok {
					for _, nm := range typedNodes {
						if stringArg(nm, "id") == nodeID {
							nodeSourceType = strings.ToLower(stringArg(nm, "sourceType"))
							break
						}
					}
				}
			}
			if nodeSourceType == "subscription" && !allowExternalStrict {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("STRICT_GUARD_BLOCKED: node %q comes from an external subscription source and cannot be promoted to strict tier without explicit allowExternalStrict=true", nodeID)
			}
		}
		summary := fmt.Sprintf("Update node %q tier to %s", nodeID, tier)
		if tier == "strict" {
			summary = fmt.Sprintf("[STRICT TIER CONFIRM] Promote node %q to strict tier", nodeID)
		}
		cmd := fmt.Sprintf("sub_node_manage update_tier nodeId=%s tier=%s confirmStrict=%t", nodeID, tier, confirmStrict)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action":        "update_tier",
			"nodeId":        nodeID,
			"tier":          tier,
			"confirmStrict": confirmStrict,
		}, map[string]any{"action": "update_tier", "nodeId": nodeID, "tier": tier}, start)

	case "set_primary":
		hostID := stringArg(args, "hostId")
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		if hostID == "" || nodeID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: set_primary requires hostId and nodeId")
		}
		summary := fmt.Sprintf("Set node %q as primary protocol for host %q", nodeID, hostID)
		cmd := fmt.Sprintf("sub_node_manage set_primary hostId=%s nodeId=%s", hostID, nodeID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action": "set_primary",
			"hostId": hostID,
			"nodeId": nodeID,
		}, map[string]any{"action": "set_primary", "hostId": hostID, "nodeId": nodeID}, start)

	case "set_enabled":
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		if nodeID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: set_enabled requires nodeId")
		}
		enabled := boolArg(args, "enabled")
		nextTier := "disabled"
		if enabled {
			nextTier = nonEmptyStr(strings.ToLower(stringArg(args, "tier")), "proxy")
			if nextTier == "strict" {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("STRICT_CONFIRM_REQUIRED: use action=update_tier with confirmStrict=true to enable into strict tier")
			}
		}
		summary := fmt.Sprintf("%s proxy node %q (tier=%s)", ternaryStr(enabled, "Enable", "Disable"), nodeID, nextTier)
		cmd := fmt.Sprintf("sub_node_manage set_enabled nodeId=%s enabled=%t tier=%s", nodeID, enabled, nextTier)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action":  "set_enabled",
			"nodeId":  nodeID,
			"enabled": enabled,
			"tier":    nextTier,
		}, map[string]any{"action": "set_enabled", "nodeId": nodeID, "enabled": enabled}, start)

	case "save":
		nodeObj, _ := args["node"].(map[string]any)
		if nodeObj == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: save requires node object")
		}
		for _, forbidden := range []string{"password", "uuid", "secret", "passphrase", "privateKey", "token", "obfsPassword", "obfs_password"} {
			if raw, exists := nodeObj[forbidden]; exists && strings.TrimSpace(fmt.Sprint(raw)) != "" {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("PLAINTEXT_SECRET_FORBIDDEN: node.%s cannot contain plaintext secrets; store in Vault and reference via vault://node/*", forbidden)
			}
		}
		if secRef := stringArg(nodeObj, "secretRef"); secRef != "" {
			if !vault.IsValidVaultRef(secRef) || !vault.HasScopePrefix(secRef, vault.ScopeNode) {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("INVALID_ARGS: node.secretRef must be a valid vault://node/* handle")
			}
		}
		if strings.EqualFold(stringArg(nodeObj, "tier"), "strict") && !boolArg(args, "confirmStrict") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("STRICT_CONFIRM_REQUIRED: saving a node in strict tier requires confirmStrict=true")
		}
		nodeID := nonEmptyStr(stringArg(nodeObj, "id"), stringArg(nodeObj, "name"))
		summary := fmt.Sprintf("Save proxy node %q", nodeID)
		cmd := fmt.Sprintf("sub_node_manage save node=%s", nodeID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action": "save",
			"node":   nodeObj,
		}, map[string]any{"action": "save", "nodeId": nodeID}, start)

	case "delete":
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		if nodeID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: delete requires nodeId")
		}
		summary := fmt.Sprintf("Delete proxy node %q from node pool", nodeID)
		cmd := fmt.Sprintf("sub_node_manage delete nodeId=%s", nodeID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action": "delete",
			"nodeId": nodeID,
		}, map[string]any{"action": "delete", "nodeId": nodeID}, start)

	case "import_uri":
		rawText := strings.TrimSpace(nonEmptyStr(stringArg(args, "rawText"), stringArg(args, "text")))
		if rawText == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: import_uri requires non-empty rawText")
		}
		defaultTier := strings.ToLower(strings.TrimSpace(stringArg(args, "defaultTier")))
		if defaultTier == "" {
			defaultTier = "proxy"
		}
		if defaultTier != "proxy" && defaultTier != "download" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: import_uri defaultTier %q forbidden (must be proxy or download)", defaultTier)
		}
		namePrefix := stringArg(args, "namePrefix")
		lineCount := 0
		for _, ln := range strings.Split(rawText, "\n") {
			if strings.TrimSpace(ln) != "" {
				lineCount++
			}
		}
		// Zero-trust: stash raw URI payload encrypted inside Vault instead of storing plaintext credentials in SQLite HITL payload!
		payloadMap := map[string]any{
			"action":      "import_uri",
			"defaultTier": defaultTier,
			"namePrefix":  namePrefix,
		}
		if r.vault != nil {
			meta, verr := r.vault.Store(ctx, vault.ScopeNode, "Pending URI Import Payload", vault.KindNodeSecret, vault.SecretPayload{
				Secret: rawText,
			})
			if verr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(verr.Error()))
			}
			payloadMap["rawTextVaultRef"] = meta.Ref
		} else {
			payloadMap["rawText"] = rawText
		}
		summary := fmt.Sprintf("Import %d proxy URI line(s) into node pool (defaultTier=%s; credentials stripped into Vault)", lineCount, defaultTier)
		cmd := fmt.Sprintf("sub_node_manage import_uri lines=%d defaultTier=%s prefix=%q", lineCount, defaultTier, namePrefix)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, payloadMap, map[string]any{
			"action":      "import_uri",
			"lineCount":   lineCount,
			"defaultTier": defaultTier,
		}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_node_manage action %q", action)
	}
}

// --- Tool 5: sub_routing_save (HITL-gated) ---

func (r *CapabilityRegistry) execSubRoutingSave(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	if action == "" {
		action = "save"
	}
	switch action {
	case "delete":
		id := nonEmptyStr(stringArg(args, "id"), stringArg(args, "profileId"))
		if id == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: id is required to delete routing profile")
		}
		if id == "rp_official_tiered" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: built-in official routing profile rp_official_tiered cannot be deleted")
		}
		summary := fmt.Sprintf("Delete routing profile %q", id)
		cmd := fmt.Sprintf("sub_routing_save delete id=%s", id)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_routing_save", summary, cmd, map[string]any{
			"action": "delete",
			"id":     id,
		}, map[string]any{"action": "delete", "id": id}, start)

	case "save":
		name := stringArg(args, "name")
		id := stringArg(args, "id")
		if name == "" && id == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sub_routing_save requires name")
		}
		finalSlot := strings.ToLower(strings.TrimSpace(stringArg(args, "finalSlot")))
		if finalSlot == "" {
			finalSlot = "proxy"
		}
		switch finalSlot {
		case "strict", "quality", "proxy", "download", "direct", "block":
		default:
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: invalid finalSlot %q", finalSlot)
		}
		if l0, ok := args["l0Baseline"].(map[string]any); ok {
			if mtu := intArg(l0, "mobileMtu", 0); mtu != 0 && (mtu < 1280 || mtu > 1500) {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: l0Baseline.mobileMtu must be in [1280..1500]")
			}
		}
		if tplPath := stringArg(args, "customTemplatePath"); tplPath != "" && strings.Contains(tplPath, "..") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: customTemplatePath must not contain path traversal (..)")
		}
		profileObj := map[string]any{
			"id":                 id,
			"name":               name,
			"description":        stringArg(args, "description"),
			"finalSlot":          finalSlot,
			"customTemplatePath": stringArg(args, "customTemplatePath"),
		}
		if v, ok := args["l0Baseline"]; ok {
			profileObj["l0Baseline"] = v
		}
		if v, ok := args["l1CustomRules"]; ok {
			profileObj["l1CustomRules"] = v
		}
		if v, ok := args["l2RuleSets"]; ok {
			profileObj["l2RuleSets"] = v
		}
		summary := fmt.Sprintf("Save tiered routing profile %q (final=%s)", nonEmptyStr(name, id), finalSlot)
		cmd := fmt.Sprintf("sub_routing_save save name=%q finalSlot=%s", nonEmptyStr(name, id), finalSlot)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_routing_save", summary, cmd, map[string]any{
			"action":  "save",
			"profile": profileObj,
		}, map[string]any{"action": "save", "name": name, "finalSlot": finalSlot}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_routing_save action %q", action)
	}
}

// --- Tool 6: sub_profile_publish (HITL-gated) ---

func (r *CapabilityRegistry) execSubProfilePublish(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	profileID := nonEmptyStr(stringArg(args, "profileId"), stringArg(args, "id"))

	switch action {
	case "save":
		profObj, _ := args["profile"].(map[string]any)
		if profObj == nil {
			// Allow flat profile arguments as convenience
			profObj = map[string]any{}
			for _, key := range []string{"id", "name", "targetFormat", "routingProfileId", "nodeFilter", "strictGuard", "publishMode", "publishHostId", "publicBaseUrl", "remoteDir", "fileSlug"} {
				if v, ok := args[key]; ok {
					profObj[key] = v
				}
			}
		}
		if stringArg(profObj, "name") == "" && stringArg(profObj, "id") == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: save requires profile.name")
		}
		if stringArg(profObj, "targetFormat") == "" {
			if topTF := stringArg(args, "targetFormat"); topTF != "" {
				profObj["targetFormat"] = topTF
			}
		}
		if tf := strings.ToLower(strings.TrimSpace(stringArg(profObj, "targetFormat"))); tf != "" {
			switch tf {
			case "singbox_mobile", "singbox_desktop", "clash_mihomo", "uri_list":
				profObj["targetFormat"] = tf
			default:
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: unsupported targetFormat %q (must be singbox_mobile|singbox_desktop|clash_mihomo|uri_list)", tf)
			}
		}
		// Never allow plaintext token injection
		delete(profObj, "token")
		label := nonEmptyStr(stringArg(profObj, "name"), stringArg(profObj, "id"))
		summary := fmt.Sprintf("Save subscription publish profile %q", label)
		cmd := fmt.Sprintf("sub_profile_publish save name=%q format=%s", label, stringArg(profObj, "targetFormat"))
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, map[string]any{
			"action":  "save",
			"profile": profObj,
		}, map[string]any{"action": "save", "name": label}, start)

	case "delete":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required for delete")
		}
		summary := fmt.Sprintf("Delete subscription profile %q", profileID)
		cmd := fmt.Sprintf("sub_profile_publish delete profileId=%s", profileID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, map[string]any{
			"action":    "delete",
			"profileId": profileID,
		}, map[string]any{"action": "delete", "profileId": profileID}, start)

	case "init_host":
		hostID := stringArg(args, "hostId")
		if hostID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: init_host requires hostId")
		}
		remoteDir := stringArg(args, "remoteDir")
		if strings.Contains(remoteDir, "..") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: remoteDir cannot contain path traversal (..)")
		}
		publicBaseURL := stringArg(args, "publicBaseUrl")
		confirmed := true
		if _, has := args["confirmed"]; has {
			confirmed = boolArg(args, "confirmed")
		}
		summary := fmt.Sprintf("Initialize static subscription publish host %q (Caddy /s/* read-only)", hostID)
		cmd := fmt.Sprintf("sub_profile_publish init_host hostId=%s remoteDir=%q baseUrl=%q", hostID, remoteDir, publicBaseURL)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, map[string]any{
			"action":        "init_host",
			"hostId":        hostID,
			"remoteDir":     remoteDir,
			"publicBaseUrl": publicBaseURL,
			"confirmed":     confirmed,
		}, map[string]any{"action": "init_host", "hostId": hostID}, start)

	case "publish", "rotate_token", "revoke":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: profileId is required for %s", action)
		}
		descMap := map[string]string{
			"publish":      fmt.Sprintf("Compile, validate (3 gates), and atomically publish subscription %q", profileID),
			"rotate_token": fmt.Sprintf("Rotate publish URL token for %q and delete old remote artifact immediately", profileID),
			"revoke":       fmt.Sprintf("Revoke & remove published remote subscription artifact for %q", profileID),
		}
		cmd := fmt.Sprintf("sub_profile_publish %s profileId=%s", action, profileID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", descMap[action], cmd, map[string]any{
			"action":    action,
			"profileId": profileID,
		}, map[string]any{"action": action, "profileId": profileID}, start)

	case "export_local":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required for export_local")
		}
		destPath := stringArg(args, "destPath")
		if destPath != "" && strings.Contains(filepath.ToSlash(destPath), "..") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: destPath must not contain path traversal (..)")
		}
		summary := fmt.Sprintf("Compile & export local subscription file for profile %q", profileID)
		cmd := fmt.Sprintf("sub_profile_publish export_local profileId=%s destPath=%q", profileID, destPath)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, map[string]any{
			"action":    "export_local",
			"profileId": profileID,
			"destPath":  destPath,
		}, map[string]any{"action": "export_local", "profileId": profileID}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_profile_publish action %q", action)
	}
}

// --- Tool 7: probe_telemetry_read (Read-only, zero SSH) ---

func (r *CapabilityRegistry) execProbeTelemetryRead(
	ctx context.Context,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	hostID := stringArg(args, "hostId")
	if hostID == "" && boolArg(args, "useDefaultHost") && len(defaultHostIDs) > 0 {
		hostID = defaultHostIDs[0]
	}
	if r.probeHubPort == nil {
		cfg := r.cfg.Get().ProbeHub
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"available": false,
				"status": map[string]any{
					"configuredMode":  cfg.Mode,
					"activeBackend":   "none",
					"connectionState": "disabled",
				},
				"frames": []any{},
			}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}
	status, serr := r.probeHubPort.GetHubStatus(ctx)
	if serr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
	}
	if hostID != "" {
		frame, ferr := r.probeHubPort.GetHostTelemetry(ctx, hostID)
		if ferr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(ferr.Error()))
		}
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"status": status,
				"hostId": hostID,
				"frame":  frame,
			}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}
	frames, ferr := r.probeHubPort.GetAllTelemetry(ctx)
	if ferr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(ferr.Error()))
	}
	return toolExecOutcome{
		Result: r.sanitizeAgentResult(map[string]any{
			"status": status,
			"frames": frames,
			"count":  len(frames),
		}),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// --- Tool 8: probe_hub_manage (HITL-gated writes; test_connection read-only) ---

func (r *CapabilityRegistry) execProbeHubManage(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.probeHubPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("probe hub manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))

	// Reject any plaintext Cloudflare API token passed in args -> guide vault_request_secret!
	if nonEmptyStr(stringArg(args, "cfApiToken"), nonEmptyStr(stringArg(args, "apiToken"), stringArg(args, "token"))) != "" {
		return toolExecOutcome{
			Result: map[string]any{
				"status":          "needs_secret",
				"recommendedTool": "vault_request_secret",
				"secretKind":      "probe_secret",
				"label":           "Cloudflare API Token (Workers + Durable Objects)",
				"message":         "Never pass plaintext Cloudflare API tokens in tool arguments. Call vault_request_secret(kind=\"probe_secret\") first, then pass the returned vault://probe/* handle in cfTokenSecretRef.",
			},
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	if action == "test_connection" {
		res, err := r.probeHubPort.TestHubConnection(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(res),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	curHub := r.cfg.Get().ProbeHub
	cfTokenRef := strings.TrimSpace(stringArg(args, "cfTokenSecretRef"))
	if cfTokenRef != "" && (!vault.IsValidVaultRef(cfTokenRef) || !vault.HasScopePrefix(cfTokenRef, vault.ScopeProbe)) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: cfTokenSecretRef must be an opaque vault://probe/* handle")
	}

	switch action {
	case "save_config":
		mode := strings.ToLower(strings.TrimSpace(stringArg(args, "mode")))
		if mode != "" {
			switch mode {
			case "auto", "cloudflare", "host", "disabled":
			default:
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: unsupported probeHub mode %q", mode)
			}
		}
		if port := intArg(args, "fallbackPort", 0); port != 0 && (port < 1024 || port > 65535) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: fallbackPort must be in [1024..65535]")
		}
		if pct := intArg(args, "monthlyQuotaWarnPct", 0); pct != 0 && (pct < 50 || pct > 100) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: monthlyQuotaWarnPct must be in [50..100]")
		}
		if mode == "cloudflare" && cfTokenRef == "" && strings.TrimSpace(curHub.CFTokenSecretRef) == "" {
			return toolExecOutcome{
				Result: map[string]any{
					"status":          "needs_secret",
					"recommendedTool": "vault_request_secret",
					"secretKind":      "probe_secret",
					"label":           "Cloudflare API Token",
					"message":         "Cloudflare API token handle is missing. Call vault_request_secret(kind=\"probe_secret\") to store it in Vault (vault://probe/*), then retry with cfTokenSecretRef.",
				},
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		cfgPatch := map[string]any{}
		for _, k := range []string{"mode", "cfAccountId", "cfTokenSecretRef", "cfWorkerName", "cfWorkerUrl", "cfCustomDomain", "fallbackHostId", "fallbackPublicBaseUrl", "fallbackPort", "autoLinkSubscriptions", "monthlyQuotaWarnPct"} {
			if v, ok := args[k]; ok {
				cfgPatch[k] = v
			}
		}
		summary := fmt.Sprintf("Update Probe Hub configuration (mode=%s)", nonEmptyStr(mode, curHub.Mode))
		cmd := fmt.Sprintf("probe_hub_manage save_config mode=%s", nonEmptyStr(mode, curHub.Mode))
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action": "save_config",
			"config": cfgPatch,
		}, map[string]any{"action": "save_config"}, start)

	case "deploy_cloudflare":
		effectiveTokenRef := nonEmptyStr(cfTokenRef, strings.TrimSpace(curHub.CFTokenSecretRef))
		if effectiveTokenRef == "" {
			return toolExecOutcome{
				Result: map[string]any{
					"status":          "needs_secret",
					"recommendedTool": "vault_request_secret",
					"secretKind":      "probe_secret",
					"label":           "Cloudflare API Token (Workers + Durable Objects)",
					"message":         "Cloudflare API token handle is required before deploying ProbeHub Worker+DO. Call vault_request_secret(kind=\"probe_secret\") first, then pass cfTokenSecretRef.",
				},
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		accountID := nonEmptyStr(stringArg(args, "cfAccountId"), curHub.CFAccountID)
		if accountID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: cfAccountId is required for deploy_cloudflare")
		}
		workerName := nonEmptyStr(stringArg(args, "cfWorkerName"), nonEmptyStr(curHub.CFWorkerName, "routehelm-probe-hub"))
		reqObj := map[string]any{
			"accountId":      accountID,
			"tokenSecretRef": effectiveTokenRef,
			"workerName":     workerName,
			"customDomain":   nonEmptyStr(stringArg(args, "cfCustomDomain"), curHub.CFCustomDomain),
		}
		summary := fmt.Sprintf("Deploy Cloudflare Worker + Durable Object Probe Hub (%s)", workerName)
		cmd := fmt.Sprintf("probe_hub_manage deploy_cloudflare worker=%s account=%s", workerName, accountID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "deploy_cloudflare",
			"request": reqObj,
		}, map[string]any{"action": "deploy_cloudflare", "workerName": workerName}, start)

	case "deploy_host":
		hostID := nonEmptyStr(stringArg(args, "fallbackHostId"), nonEmptyStr(stringArg(args, "hostId"), curHub.FallbackHostID))
		if hostID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: fallbackHostId is required for deploy_host")
		}
		port := intArg(args, "fallbackPort", curHub.FallbackPort)
		if port == 0 {
			port = 19080
		}
		if port < 1024 || port > 65535 {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: fallbackPort must be in [1024..65535]")
		}
		reqObj := map[string]any{
			"hostId":           hostID,
			"publicBaseUrl":    nonEmptyStr(stringArg(args, "fallbackPublicBaseUrl"), curHub.FallbackPublicBaseURL),
			"port":             port,
			"confirmCaddyInit": true,
		}
		summary := fmt.Sprintf("Deploy fallback Probe Hub on host %q (127.0.0.1:%d + Caddy /probe/*)", hostID, port)
		cmd := fmt.Sprintf("probe_hub_manage deploy_host hostId=%s port=%d", hostID, port)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "deploy_host",
			"request": reqObj,
		}, map[string]any{"action": "deploy_host", "hostId": hostID}, start)

	case "deploy_probes":
		hostIDs := stringSliceArg(args, "hostIds")
		if len(hostIDs) == 0 {
			if single := stringArg(args, "hostId"); single != "" {
				hostIDs = []string{single}
			}
		}
		if len(hostIDs) == 0 {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: deploy_probes requires non-empty hostIds")
		}
		summary := fmt.Sprintf("Deploy/switch lightweight probe agent onto %d host(s)", len(hostIDs))
		cmd := fmt.Sprintf("probe_hub_manage deploy_probes hosts=%s", strings.Join(hostIDs, ","))
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "deploy_probes",
			"request": map[string]any{"hostIds": hostIDs},
		}, map[string]any{"action": "deploy_probes", "hostCount": len(hostIDs)}, start)

	case "rotate_tokens":
		summary := "Rotate Probe Hub write master secret & read token (requires re-syncing host probes)"
		cmd := "probe_hub_manage rotate_tokens confirm=true"
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "rotate_tokens",
			"confirm": true,
		}, map[string]any{"action": "rotate_tokens"}, start)

	case "reconnect":
		summary := "Reconnect passive WebSocket telemetry receiver to active Probe Hub"
		cmd := "probe_hub_manage reconnect"
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action": "reconnect",
		}, map[string]any{"action": "reconnect"}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported probe_hub_manage action %q", action)
	}
}

// --- Tool 9: vps_direct_nic_probe (Read-only, vpsRead) ---

func (r *CapabilityRegistry) execVPSDirectNICProbe(
	ctx context.Context,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	hostID := stringArg(args, "hostId")
	listOnly := boolArg(args, "listOnly")
	if hostID == "" && !listOnly && len(defaultHostIDs) > 0 {
		hostID = defaultHostIDs[0]
	}
	preferredNIC := stringArg(args, "preferredNic")

	var nicsOut any
	if r.directNICPort != nil {
		nics, nerr := r.directNICPort.ListPhysicalNICs(ctx)
		if nerr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(nerr.Error()))
		}
		nicsOut = nics
	} else {
		nics, nerr := probe.ListPhysicalNICs()
		if nerr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(nerr.Error()))
		}
		nicsOut = nics
	}

	res := map[string]any{
		"nics": nicsOut,
	}
	if hostID != "" && !listOnly {
		if r.directNICPort != nil {
			pr, perr := r.directNICPort.ProbePhysicalDirect(ctx, hostID, preferredNIC)
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(perr.Error()))
			}
			res["hostId"] = hostID
			res["directProbe"] = pr
		} else {
			if r.store == nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("host store unavailable")
			}
			h, herr := r.store.GetHost(ctx, hostID)
			if herr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
			}
			nic := preferredNIC
			if nic == "" {
				nic = strings.TrimSpace(h.SSHBindNIC)
			}
			pr := probe.ProbePhysicalDirectTCP(ctx, h.Host, h.Port, nic)
			res["hostId"] = hostID
			res["directProbe"] = pr
		}
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(res),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// --- Tool 10: workflow_save (HITL-gated, workflowEdit) ---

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
		return r.createWave21HITLProposal(ctx, sessionID, runID, "workflow_save", summary, cmd, map[string]any{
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
		return r.createWave21HITLProposal(ctx, sessionID, runID, "workflow_save", summary, cmd, map[string]any{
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
		return r.createWave21HITLProposal(ctx, sessionID, runID, "workflow_save", summary, cmd, map[string]any{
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

// --- Tool 11: custom_node_manage (HITL-gated, workflowEdit) ---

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
		return r.createWave21HITLProposal(ctx, sessionID, runID, "custom_node_manage", summary, cmd, map[string]any{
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
		return r.createWave21HITLProposal(ctx, sessionID, runID, "custom_node_manage", summary, cmd, map[string]any{
			"action": "reset_official",
			"id":     id,
		}, map[string]any{"action": "reset_official", "id": id}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported custom_node_manage action %q (must be delete|reset_official)", action)
	}
}

// --- Approved Wave 21 HITL Execution (called from Manager.ApproveHITL) ---

func (m *Manager) executeApprovedWave21HITL(ctx context.Context, rec store.AgentHITLRecord) (map[string]any, error) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(rec.PayloadJSON), &payload); err != nil || payload == nil {
		return nil, fmt.Errorf("%w: malformed HITL payload for %s", ErrInvalidInput, rec.Kind)
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(payload, "action")))

	switch rec.Kind {
	case "sub_source_manage":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		switch action {
		case "save":
			srcObj, _ := payload["source"].(map[string]any)
			saved, err := m.subscriptionPort.SaveSource(ctx, srcObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "source": m.sanitizeAgentResult(saved)}, nil
		case "delete":
			sid := stringArg(payload, "sourceId")
			if err := m.subscriptionPort.DeleteSource(ctx, sid); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "sourceId": sid}, nil
		case "sync":
			sid := stringArg(payload, "sourceId")
			res, err := m.subscriptionPort.SyncSource(ctx, sid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "synced", "action": "sync", "result": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported sub_source_manage action %q", ErrInvalidInput, action)
		}

	case "sub_node_manage":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		switch action {
		case "update_tier":
			node, err := m.subscriptionPort.UpdateNodeTier(ctx, stringArg(payload, "nodeId"), stringArg(payload, "tier"), boolArg(payload, "confirmStrict"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "updated", "action": "update_tier", "node": m.sanitizeAgentResult(node)}, nil
		case "set_primary":
			nodes, err := m.subscriptionPort.SetHostPrimaryNode(ctx, stringArg(payload, "hostId"), stringArg(payload, "nodeId"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "updated", "action": "set_primary", "result": m.sanitizeAgentResult(nodes)}, nil
		case "set_enabled":
			node, err := m.subscriptionPort.UpdateNodeTier(ctx, stringArg(payload, "nodeId"), stringArg(payload, "tier"), false)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "updated", "action": "set_enabled", "enabled": boolArg(payload, "enabled"), "node": m.sanitizeAgentResult(node)}, nil
		case "save":
			nodeObj, _ := payload["node"].(map[string]any)
			saved, err := m.subscriptionPort.SaveNode(ctx, nodeObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "node": m.sanitizeAgentResult(saved)}, nil
		case "delete":
			nid := stringArg(payload, "nodeId")
			if err := m.subscriptionPort.DeleteNode(ctx, nid); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "nodeId": nid}, nil
		case "import_uri":
			rawText := stringArg(payload, "rawText")
			vaultRef := stringArg(payload, "rawTextVaultRef")
			if vaultRef != "" && m.vault != nil {
				sp, _, rerr := m.vault.Resolve(ctx, vaultRef)
				if rerr != nil {
					return nil, fmt.Errorf("failed to resolve stashed URI import payload: %w", rerr)
				}
				rawText = sp.Secret
			}
			res, err := m.subscriptionPort.ImportNodesFromText(ctx, map[string]any{
				"rawText":     rawText,
				"defaultTier": stringArg(payload, "defaultTier"),
				"namePrefix":  stringArg(payload, "namePrefix"),
			})
			rawText = ""
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			if vaultRef != "" && m.vault != nil {
				_ = m.vault.Delete(context.Background(), vaultRef)
			}
			return map[string]any{"status": "imported", "action": "import_uri", "result": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported sub_node_manage action %q", ErrInvalidInput, action)
		}

	case "sub_routing_save":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		if action == "delete" {
			id := stringArg(payload, "id")
			if err := m.subscriptionPort.DeleteRoutingProfile(ctx, id); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "id": id}, nil
		}
		profObj, _ := payload["profile"].(map[string]any)
		saved, err := m.subscriptionPort.SaveRoutingProfile(ctx, profObj)
		if err != nil {
			return nil, errors.New(m.scrubText(err.Error()))
		}
		return map[string]any{"status": "saved", "action": "save", "profile": m.sanitizeAgentResult(saved)}, nil

	case "sub_profile_publish":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		pid := stringArg(payload, "profileId")
		switch action {
		case "save":
			profObj, _ := payload["profile"].(map[string]any)
			saved, err := m.subscriptionPort.SaveSubscriptionProfile(ctx, profObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "profile": m.sanitizeAgentResult(saved)}, nil
		case "delete":
			if err := m.subscriptionPort.DeleteSubscriptionProfile(ctx, pid); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "profileId": pid}, nil
		case "init_host":
			res, err := m.subscriptionPort.InitPublishHost(ctx, stringArg(payload, "hostId"), stringArg(payload, "remoteDir"), stringArg(payload, "publicBaseUrl"), boolArg(payload, "confirmed"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "initialized", "action": "init_host", "result": m.sanitizeAgentResult(res)}, nil
		case "publish":
			res, err := m.subscriptionPort.PublishSubscription(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "published", "action": "publish", "result": m.sanitizeAgentResult(res)}, nil
		case "rotate_token":
			res, err := m.subscriptionPort.RotatePublishToken(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "rotated", "action": "rotate_token", "result": m.sanitizeAgentResult(res)}, nil
		case "revoke":
			res, err := m.subscriptionPort.RevokeSubscription(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "revoked", "action": "revoke", "result": m.sanitizeAgentResult(res)}, nil
		case "export_local":
			res, err := m.subscriptionPort.ExportLocalSubscription(ctx, pid, stringArg(payload, "destPath"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "exported", "action": "export_local", "result": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported sub_profile_publish action %q", ErrInvalidInput, action)
		}

	case "probe_hub_manage":
		if m.probeHubPort == nil {
			return nil, errors.New("probe hub manager unavailable")
		}
		switch action {
		case "save_config":
			cfgMap, _ := payload["config"].(map[string]any)
			res, err := m.probeHubPort.SaveHubConfig(ctx, cfgMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save_config", "hub": m.sanitizeAgentResult(res)}, nil
		case "deploy_cloudflare":
			reqMap, _ := payload["request"].(map[string]any)
			res, err := m.probeHubPort.DeployCloudflareHub(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deployed", "action": "deploy_cloudflare", "result": m.sanitizeAgentResult(res)}, nil
		case "deploy_host":
			reqMap, _ := payload["request"].(map[string]any)
			res, err := m.probeHubPort.DeployHostHub(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deployed", "action": "deploy_host", "result": m.sanitizeAgentResult(res)}, nil
		case "deploy_probes":
			reqMap, _ := payload["request"].(map[string]any)
			res, err := m.probeHubPort.DeployProbeToHosts(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deployed", "action": "deploy_probes", "result": m.sanitizeAgentResult(res)}, nil
		case "rotate_tokens":
			res, err := m.probeHubPort.RotateHubTokens(ctx, boolArg(payload, "confirm"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "rotated", "action": "rotate_tokens", "result": m.sanitizeAgentResult(res)}, nil
		case "reconnect":
			res, err := m.probeHubPort.ReconnectHub(ctx)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "reconnected", "action": "reconnect", "result": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported probe_hub_manage action %q", ErrInvalidInput, action)
		}

	case "workflow_save":
		if m.workflowManagePort == nil {
			return nil, errors.New("workflow manage port unavailable")
		}
		switch action {
		case "clone_template":
			res, err := m.workflowManagePort.CloneTemplate(ctx, stringArg(payload, "templateId"), stringArg(payload, "name"), stringSliceArg(payload, "targetHostIds"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "cloned", "action": "clone_template", "workflow": m.sanitizeAgentResult(res)}, nil
		case "save":
			defObj, _ := payload["definition"].(map[string]any)
			if verr := validateRunbookNodesInDefinition(m.scrubText, defObj); verr != nil {
				return nil, verr
			}
			if herr := validateWorkflowHostBindings(ctx, m.store, m.scrubText, defObj, true); herr != nil {
				return nil, herr
			}
			res, err := m.workflowManagePort.SaveWorkflow(ctx, defObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "workflow": m.sanitizeAgentResult(res)}, nil
		case "set_cron":
			res, err := m.workflowManagePort.SetCronEnabled(ctx, stringArg(payload, "workflowId"), stringArg(payload, "cronExpr"), boolArg(payload, "cronEnabled"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "updated", "action": "set_cron", "workflow": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported workflow_save action %q", ErrInvalidInput, action)
		}

	case "custom_node_manage":
		if m.workflowManagePort == nil {
			return nil, errors.New("workflow manage port unavailable")
		}
		id := stringArg(payload, "id")
		switch action {
		case "delete":
			if err := m.workflowManagePort.DeleteCustomNode(ctx, id); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "id": id}, nil
		case "reset_official":
			res, err := m.workflowManagePort.ResetOfficialCustomNode(ctx, id)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "reset", "action": "reset_official", "customNode": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported custom_node_manage action %q", ErrInvalidInput, action)
		}

	default:
		return nil, fmt.Errorf("%w: unsupported Wave 21 HITL kind %q", ErrInvalidInput, rec.Kind)
	}
}

func (m *Manager) cleanupRejectedWave21HITL(rec store.AgentHITLRecord) {
	if rec.Kind != "sub_node_manage" || m.vault == nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(rec.PayloadJSON), &payload); err == nil && payload != nil {
		if ref := stringArg(payload, "rawTextVaultRef"); ref != "" {
			_ = m.vault.Delete(context.Background(), ref)
		}
	}
}

func nonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}

func ternaryStr(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
