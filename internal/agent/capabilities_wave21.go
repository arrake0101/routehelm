package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
	"secret":              true,
	"password":            true,
	"proxypassword":       true,
	"proxy_password":      true,
	"proxyusername":       true,
	"proxy_username":      true,
	"passphrase":          true,
	"privatekey":          true,
	"private_key":         true,
	"token":               true,
	"writetoken":          true,
	"write_token":         true,
	"readtoken":           true,
	"read_token":          true,
	"rawurl":              true,
	"raw_url":             true,
	"subscribeurl":        true,
	"subscribe_url":       true,
	"singboximporturl":    true,
	"clashimporturl":      true,
	"clash_import_url":    true,
	"importurl":           true,
	"import_url":          true,
	"cfapitoken":          true,
	"cf_api_token":        true,
	"apitoken":            true,
	"api_token":           true,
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

// CFSMProbeHubPort optionally extends ProbeHubPort with Wave 30 native CF-Server-Monitor
// (huilang-me/CF-Server-Monitor) Feishu-style CF auth template, token verification,
// automated deployment, existing-panel connection, deploy-token cleanup, and panel server listing.
// Type-asserted from ProbeHubPort so existing adapters and mocks remain 100% backward compatible.
type CFSMProbeHubPort interface {
	GetCloudflareTokenTemplate(ctx context.Context, includeCustomDomain bool) (map[string]any, error)
	VerifyCloudflareToken(ctx context.Context, apiTokenOrRef string) (map[string]any, error)
	DeployCFServerMonitor(ctx context.Context, raw map[string]any) (map[string]any, error)
	ConnectCFServerMonitor(ctx context.Context, raw map[string]any) (map[string]any, error)
	ClearDeployCFToken(ctx context.Context) (map[string]any, error)
	ListPanelServers(ctx context.Context) ([]map[string]any, error)
	ListCFSMThemes(ctx context.Context) (map[string]any, error)
	ApplyCFSMTheme(ctx context.Context, req map[string]any) (map[string]any, error)
	AdoptPanelServer(ctx context.Context, req map[string]any) (map[string]any, error)
}

func validateOptionalThemeURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", nil
	}
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", fmt.Errorf("INVALID_ARGS: themeUrl must be empty (Official Default) or a valid http(s) URL (got %q)", raw)
	}
	return u, nil
}

func buildDefaultCloudflareTokenTemplate(includeCustomDomain bool) map[string]any {
	type permItem struct {
		Key      string `json:"key"`
		Type     string `json:"type"`
		LabelZh  string `json:"labelZh"`
		LabelEn  string `json:"labelEn"`
		ReasonZh string `json:"reasonZh"`
		ReasonEn string `json:"reasonEn"`
	}
	perms := []permItem{
		{Key: "workers_scripts", Type: "edit", LabelZh: "Workers 脚本（编辑）", LabelEn: "Workers Scripts (Edit)", ReasonZh: "部署与更新 CF-Server-Monitor Worker 及 Durable Object", ReasonEn: "Deploy and update CF-Server-Monitor Worker & Durable Object"},
		{Key: "d1", Type: "edit", LabelZh: "D1 数据库（编辑）", LabelEn: "D1 Database (Edit)", ReasonZh: "自动创建并初始化历史指标 D1 数据库", ReasonEn: "Create and initialize the D1 metrics database"},
		{Key: "workers_routes", Type: "edit", LabelZh: "Workers 路由（编辑）", LabelEn: "Workers Routes (Edit)", ReasonZh: "配置 Worker 访问路径与自定义域名路由", ReasonEn: "Configure Worker routes and custom domain bindings"},
		{Key: "account_settings", Type: "read", LabelZh: "账户设置（只读）", LabelEn: "Account Settings (Read)", ReasonZh: "读取账户 ID 与 *.workers.dev 子域名", ReasonEn: "Read Account ID and *.workers.dev subdomain"},
	}
	if includeCustomDomain {
		perms = append(perms,
			permItem{Key: "zone", Type: "read", LabelZh: "域名区域（只读）", LabelEn: "Zone (Read)", ReasonZh: "列出可选的 Cloudflare 托管域名", ReasonEn: "List available Cloudflare hosted zones"},
			permItem{Key: "dns", Type: "edit", LabelZh: "DNS 记录（编辑）", LabelEn: "DNS (Edit)", ReasonZh: "自动绑定自定义域名记录到 Worker", ReasonEn: "Bind custom domain DNS record to the Worker"},
		)
	}
	rawKeys := make([]map[string]string, 0, len(perms))
	permMaps := make([]map[string]any, 0, len(perms))
	for _, p := range perms {
		rawKeys = append(rawKeys, map[string]string{"key": p.Key, "type": p.Type})
		permMaps = append(permMaps, map[string]any{
			"key":      p.Key,
			"type":     p.Type,
			"labelZh":  p.LabelZh,
			"labelEn":  p.LabelEn,
			"reasonZh": p.ReasonZh,
			"reasonEn": p.ReasonEn,
		})
	}
	keysJSON, _ := json.Marshal(rawKeys)
	q := url.Values{}
	q.Set("permissionGroupKeys", string(keysJSON))
	q.Set("accountId", "*")
	q.Set("zoneId", "all")
	q.Set("name", "RouteHelm-CF-Server-Monitor-Deploy")
	return map[string]any{
		"url":                 "https://dash.cloudflare.com/profile/api-tokens?" + q.Encode(),
		"name":                "RouteHelm-CF-Server-Monitor-Deploy",
		"includeCustomDomain": includeCustomDomain,
		"permissions":         permMaps,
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
				Description: "Zero-SSH live telemetry (CPU/RAM/disk/traffic/carrier RTT) and Probe Hub status for one or all hosts.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId": map[string]any{"type": "string"},
					},
				},
			},
			LLMToolDef{
				Name:        "vps_direct_nic_probe",
				Description: "List local physical NICs and test direct-NIC TCP reachability/RTT bypassing OS TUN.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId":       map[string]any{"type": "string"},
						"preferredNic": map[string]any{"type": "string"},
						"listOnly":     map[string]any{"type": "boolean"},
					},
				},
			},
		)
	}

	if caps.VPSManage {
		defs = append(defs, LLMToolDef{
			Name:        "probe_hub_manage",
			Description: "Manage native CF-Server-Monitor / Probe Hub. L0: get_auth_url, list_panel_servers, list_themes, clear_deploy_token, test_connection; L1: connect_cfsm, apply_theme, adopt_panel_server, save_config, reconnect; L2: deploy_cfsm, rotate_tokens, multi-host deploy_probes. Use vault://probe/* refs only.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{
							"get_auth_url", "list_panel_servers", "list_themes", "clear_deploy_token",
							"connect_cfsm", "apply_theme", "adopt_panel_server", "deploy_cfsm",
							"save_config", "deploy_cloudflare", "deploy_host", "deploy_probes", "rotate_tokens", "reconnect", "test_connection",
						},
					},
					"mode":                  map[string]any{"type": "string", "enum": []string{"auto", "cloudflare", "cfsm", "host", "disabled"}},
					"panelUrl":              map[string]any{"type": "string"},
					"apiSecretRef":          map[string]any{"type": "string"},
					"appPasswordRef":        map[string]any{"type": "string"},
					"includeCustomDomain":   map[string]any{"type": "boolean"},
					"keepDeployToken":       map[string]any{"type": "boolean"},
					"themeUrl":              map[string]any{"type": "string"},
					"siteTitle":             map[string]any{"type": "string"},
					"themeOptions":          map[string]any{"type": "object"},
					"saveAsDefault":         map[string]any{"type": "boolean"},
					"serverId":              map[string]any{"type": "string"},
					"hostId":                map[string]any{"type": "string"},
					"name":                  map[string]any{"type": "string"},
					"ip":                    map[string]any{"type": "string"},
					"os":                    map[string]any{"type": "string"},
					"cfAccountId":           map[string]any{"type": "string"},
					"cfTokenSecretRef":      map[string]any{"type": "string"},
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

	// Wave 29: Legacy workflow_save & custom_node_manage schemas retired from LLM ToolDefinitions
	// in favor of the 5 orthogonal Flow v2 tools (flow_list, flow_inspect, flow_upsert, flow_run, flow_runs_read).

	if caps.SubscriptionRead {
		defs = append(defs,
			LLMToolDef{
				Name:        "sub_overview_read",
				Description: "Read redacted nodes, sources, routing & publish profiles; optional simulateTarget or test_connectivity.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":                    map[string]any{"type": "string", "enum": []string{"overview", "test_connectivity"}},
						"profileId":                 map[string]any{"type": "string"},
						"routingProfileId":          map[string]any{"type": "string"},
						"simulateTarget":            map[string]any{"type": "string"},
						"simulateQueryType":         map[string]any{"type": "string", "enum": []string{"A", "AAAA", "HTTPS", "QUIC"}},
						"testConnectivityProfileId": map[string]any{"type": "string"},
					},
				},
			},
			LLMToolDef{
				Name:        "sub_preview_compile",
				Description: "Pre-flight 3-gate compile check and redacted sing-box/Clash Mihomo/URI preview for profileId.",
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
				Description: "HITL-gated external subscription source save/delete/sync. defaultTier=proxy|download (never strict); pass urlSecretRef (vault://sub/*).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":             map[string]any{"type": "string", "enum": []string{"save", "delete", "sync"}},
						"id":                 map[string]any{"type": "string"},
						"sourceId":           map[string]any{"type": "string"},
						"name":               map[string]any{"type": "string"},
						"urlSecretRef":       map[string]any{"type": "string"},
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
				Description: "HITL node pool: upsert_nodes (Vault-stashed; http/socks -> __relay_group__), import_uri, set_detour, set_enabled, update_tier, set_primary, save, delete.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":              map[string]any{"type": "string", "enum": []string{"update_tier", "set_primary", "set_enabled", "set_detour", "save", "delete", "import_uri", "upsert_nodes"}},
						"nodeId":              map[string]any{"type": "string"},
						"hostId":              map[string]any{"type": "string"},
						"tier":                map[string]any{"type": "string", "enum": []string{"strict", "quality", "proxy", "download", "disabled"}},
						"status":              map[string]any{"type": "string", "enum": []string{"active", "disabled"}},
						"detourNodeId":        map[string]any{"type": "string"},
						"ipQualitySummary":    map[string]any{"type": "string"},
						"confirmStrict":       map[string]any{"type": "boolean"},
						"allowExternalStrict": map[string]any{"type": "boolean"},
						"enabled":             map[string]any{"type": "boolean"},
						"node":                map[string]any{"type": "object"},
						"nodes":               map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
						"rawText":             map[string]any{"type": "string"},
						"defaultTier":         map[string]any{"type": "string", "enum": []string{"strict", "quality", "proxy", "download"}},
						"namePrefix":          map[string]any{"type": "string"},
					},
					"required": []string{"action"},
				},
			},
			LLMToolDef{
				Name:        "sub_routing_save",
				Description: "HITL routing profile: patch (addRules/removeRuleIds, upsertGroups/removeGroupIds/setGroupDefault, toggleScenarios, dnsBaselinePatch), save, delete.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":             map[string]any{"type": "string", "enum": []string{"patch", "save", "delete"}},
						"id":                 map[string]any{"type": "string"},
						"routingProfileId":   map[string]any{"type": "string"},
						"name":               map[string]any{"type": "string"},
						"description":        map[string]any{"type": "string"},
						"addRules":           map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
						"removeRuleIds":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"upsertGroups":       map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
						"removeGroupIds":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"setGroupDefault":    map[string]any{"type": "object"},
						"toggleScenarios":    map[string]any{"type": "object"},
						"dnsBaselinePatch":   map[string]any{"type": "object"},
						"policyGroups":       map[string]any{"type": "array"},
						"scenarioPresets":    map[string]any{"type": "array"},
						"l0Baseline":         map[string]any{"type": "object"},
						"l1CustomRules":      map[string]any{"type": "array"},
						"l2RuleSets":         map[string]any{"type": "array"},
						"finalSlot":          map[string]any{"type": "string"},
						"customTemplatePath": map[string]any{"type": "string"},
					},
				},
			},
			LLMToolDef{
				Name:        "sub_profile_publish",
				Description: "HITL publish: save (profile: nodeFilter, regionAutoGroups, remoteQuotaHeaderMode, injectRemoteQuotaNodes, cloudflare_*), delete, init_host, publish, rotate_token, revoke, export_local, test_connectivity.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action":        map[string]any{"type": "string", "enum": []string{"save", "delete", "init_host", "publish", "rotate_token", "revoke", "export_local", "test_connectivity"}},
						"profileId":     map[string]any{"type": "string"},
						"profile":       map[string]any{"type": "object"},
						"targetFormat":  map[string]any{"type": "string", "enum": []string{"singbox_mobile", "singbox_desktop", "clash_mihomo", "uri_list"}},
						"publishMode":   map[string]any{"type": "string", "enum": []string{"cloudflare_worker", "sftp_static", "local_export"}},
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

	// Unified PolicyEngine evaluation: L1 reversible ops honor auto_ops / smart session grant; L2 stays hard-gated!
	policyDec := EvaluateToolPolicy(PolicyRequest{
		Autonomy:  r.currentAutonomy(),
		SessionID: sessionID,
		ToolKind:  kind,
		Payload:   payload,
	}, r.hasSessionGrant)

	if policyDec.AutoExecute {
		var autoRes map[string]any
		var autoErr error
		switch kind {
		case "terminal_snippet_manage":
			if r.autoExecWave22Fn != nil {
				autoRes, autoErr = r.autoExecWave22Fn(ctx, kind, payload)
			}
		default:
			if r.autoExecWave21Fn != nil {
				autoRes, autoErr = r.autoExecWave21Fn(ctx, kind, payload)
			}
		}
		if autoRes != nil || autoErr != nil {
			if autoErr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, autoErr
			}
			out := map[string]any{
				"autoExecuted": true,
				"riskTier":     policyDec.Tier,
				"summary":      r.scrubText(summary),
			}
			for k, v := range extraResult {
				out[k] = v
			}
			for k, v := range autoRes {
				out[k] = v
			}
			return toolExecOutcome{
				Result:     r.sanitizeAgentResult(out),
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
	}

	approvalID := "hitl_" + uuid.NewString()[:12]
	scrubbedSummary := r.scrubText(summary)
	scrubbedCmd := r.scrubText(commandPreview)
	if payload != nil {
		payload["riskTier"] = policyDec.Tier
		payload["canGrantSessionHost"] = policyDec.CanGrantSessionHost
		if policyDec.GrantHostID != "" {
			payload["grantScope"] = policyDec.GrantHostID
		}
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
	var subPreview *SubscriptionPublishHITLPreview
	if payload != nil {
		if rawSP, ok := payload["subscriptionPreview"]; ok && rawSP != nil {
			if typed, ok2 := rawSP.(*SubscriptionPublishHITLPreview); ok2 && typed != nil {
				cp := *typed
				subPreview = &cp
			} else if typedVal, ok2 := rawSP.(SubscriptionPublishHITLPreview); ok2 {
				cp := typedVal
				subPreview = &cp
			} else if b, merr := json.Marshal(rawSP); merr == nil && string(b) != "null" {
				var parsed SubscriptionPublishHITLPreview
				if json.Unmarshal(b, &parsed) == nil {
					subPreview = &parsed
				}
			}
		}
	}
	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                kind,
		Status:              "pending",
		Summary:             scrubbedSummary,
		RiskTier:            policyDec.Tier,
		CanGrantSessionHost: policyDec.CanGrantSessionHost,
		Command:             scrubbedCmd,
		SubscriptionPreview: subPreview,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        kind,
		Summary:             scrubbedSummary,
		Command:             scrubbedCmd,
		Risk:                "high",
		RiskTier:            policyDec.Tier,
		CanGrantSessionHost: policyDec.CanGrantSessionHost,
		ApprovalStatus:      "pending",
		SubscriptionPreview: subPreview,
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
			return nil, fmt.Errorf("INVALID_ARGS: unsupported ui_nav route %q (must be agent|monitor|hosts|flows|workflows|subscriptions|proxy|settings)", route)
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

func (r *CapabilityRegistry) execSubOverviewRead(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}

	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	if action != "" && action != "overview" && action != "test_connectivity" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_overview_read action %q (must be overview|test_connectivity)", action)
	}

	if action == "test_connectivity" {
		pid := nonEmptyStr(
			stringArg(args, "profileId"),
			nonEmptyStr(stringArg(args, "testConnectivityProfileId"), stringArg(args, "id")),
		)
		if pid == "" {
			if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
				for _, m := range extractMapSlice(ov, "subscriptionProfiles", "profiles") {
					if cand := stringArg(m, "id"); cand != "" {
						pid = cand
						break
					}
				}
			}
		}
		if pid == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: profileId is required for test_connectivity")
		}
		connPort, ok := r.subscriptionPort.(SubscriptionConnectivityPort)
		if !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("subscription connectivity tester unavailable")
		}
		connRes, cerr := connPort.TestProfileConnectivity(ctx, pid)
		if cerr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(cerr.Error()))
		}
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"profileId":    pid,
				"connectivity": connRes,
			}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	overview, err := r.subscriptionPort.GetOverview(ctx)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	out := make(map[string]any, len(overview)+2)
	for k, v := range overview {
		out[k] = v
	}

	if simTarget := strings.TrimSpace(stringArg(args, "simulateTarget")); simTarget != "" {
		if utf8.RuneCountInString(simTarget) > 256 || strings.ContainsAny(simTarget, "\r\n\x00") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: simulateTarget must be <=256 chars with no control characters")
		}
		qType := strings.ToUpper(strings.TrimSpace(stringArg(args, "simulateQueryType")))
		if qType == "" {
			qType = "A"
		}
		switch qType {
		case "A", "AAAA", "HTTPS", "QUIC":
		default:
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: unsupported simulateQueryType %q (must be A|AAAA|HTTPS|QUIC)", qType)
		}
		rpID := nonEmptyStr(stringArg(args, "routingProfileId"), "rp_official_tiered")
		routePort := r.resolveSubRouteTestPort()
		if routePort == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("subscription route tester unavailable")
		}
		simRes, serr := routePort.SimulateRoute(ctx, map[string]any{
			"routingProfileId": rpID,
			"target":           simTarget,
			"queryType":        qType,
		})
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
		}
		out["routeSimulation"] = simRes
	}

	if connPID := strings.TrimSpace(stringArg(args, "testConnectivityProfileId")); connPID != "" {
		connPort, ok := r.subscriptionPort.(SubscriptionConnectivityPort)
		if !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("subscription connectivity tester unavailable")
		}
		connRes, cerr := connPort.TestProfileConnectivity(ctx, connPID)
		if cerr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(cerr.Error()))
		}
		out["connectivity"] = connRes
	}

	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(out),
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
	enriched := make(map[string]any, len(res)+1)
	for k, v := range res {
		enriched[k] = v
	}
	if summary := r.buildSubscriptionHITLPreview(ctx, "preview", profileID, nil, res); summary != nil {
		enriched["assemblySummary"] = summary
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(enriched),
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
		if rawStatus := strings.ToLower(strings.TrimSpace(stringArg(args, "status"))); rawStatus != "" {
			switch rawStatus {
			case "active", "enabled":
				enabled = true
			case "disabled":
				enabled = false
			default:
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: set_enabled status must be active or disabled (got %q)", rawStatus)
			}
		}
		nextTier := "disabled"
		if enabled {
			explicitTier := strings.ToLower(strings.TrimSpace(stringArg(args, "tier")))
			if explicitTier != "" {
				switch explicitTier {
				case "strict":
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						errors.New("STRICT_CONFIRM_REQUIRED: use action=update_tier with confirmStrict=true to enable into strict tier")
				case "quality", "proxy", "download":
					nextTier = explicitTier
				default:
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						fmt.Errorf("INVALID_ARGS: invalid active node tier %q", explicitTier)
				}
			} else {
				nextTier = "proxy"
				if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
					if existing := findNodeInOverview(ov, nodeID); existing != nil {
						curTier := strings.ToLower(strings.TrimSpace(stringArg(existing, "tier")))
						if curTier == "quality" || curTier == "proxy" || curTier == "download" {
							nextTier = curTier
						}
					}
				}
			}
		}
		nodeStatus := ternaryStr(enabled, "active", "disabled")
		summary := fmt.Sprintf("%s proxy node %q (status=%s, tier=%s)", ternaryStr(enabled, "Enable", "Disable"), nodeID, nodeStatus, nextTier)
		cmd := fmt.Sprintf("sub_node_manage set_enabled nodeId=%s status=%s tier=%s", nodeID, nodeStatus, nextTier)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action":  "set_enabled",
			"nodeId":  nodeID,
			"enabled": enabled,
			"status":  nodeStatus,
			"tier":    nextTier,
		}, map[string]any{"action": "set_enabled", "nodeId": nodeID, "enabled": enabled, "status": nodeStatus}, start)

	case "set_detour":
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		if nodeID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: set_detour requires nodeId")
		}
		_, hasDetourID := args["detourNodeId"]
		_, hasDetour := args["detour"]
		if !hasDetourID && !hasDetour {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: set_detour requires detourNodeId (\"none\" | \"__relay_group__\" | <nodeId>)")
		}
		rawDetour := strings.TrimSpace(nonEmptyStr(stringArg(args, "detourNodeId"), stringArg(args, "detour")))
		detourNodeID := normalizeWave21DetourNodeID(rawDetour)
		if detourNodeID != "" && detourNodeID == nodeID {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: node cannot reference itself as detourNodeId")
		}
		if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
			if existing := findNodeInOverview(ov, nodeID); existing != nil {
				proto := strings.ToLower(strings.TrimSpace(stringArg(existing, "protocol")))
				curTier := strings.ToLower(strings.TrimSpace(stringArg(existing, "tier")))
				curStatus := strings.ToLower(strings.TrimSpace(stringArg(existing, "status")))
				if isWave21PlaintextResidentialProto(proto) && detourNodeID == "" && curTier != "disabled" && curStatus != "disabled" {
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						fmt.Errorf("EXIT_RELAY_GUARD: active %s residential node %q cannot dial direct without an encrypted detour relay (use \"__relay_group__\" or a transit nodeId)", proto, nodeID)
				}
			}
		}
		detourLabel := detourNodeID
		if detourLabel == "" {
			detourLabel = "none (direct)"
		}
		payloadMap := map[string]any{
			"action":       "set_detour",
			"nodeId":       nodeID,
			"detourNodeId": detourNodeID,
		}
		if ipq := strings.TrimSpace(stringArg(args, "ipQualitySummary")); ipq != "" {
			payloadMap["ipQualitySummary"] = ipq
		}
		summary := fmt.Sprintf("Set detour relay for proxy node %q to %s", nodeID, detourLabel)
		cmd := fmt.Sprintf("sub_node_manage set_detour nodeId=%s detourNodeId=%q", nodeID, detourLabel)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, payloadMap, map[string]any{
			"action":       "set_detour",
			"nodeId":       nodeID,
			"detourNodeId": detourNodeID,
		}, start)

	case "save":
		nodeObj, _ := args["node"].(map[string]any)
		if nodeObj == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: save requires node object")
		}
		for _, forbidden := range []string{"password", "proxyPassword", "proxy_password", "username", "proxyUsername", "proxy_username", "uuid", "secret", "passphrase", "privateKey", "private_key", "token", "obfsPassword", "obfs_password"} {
			if raw, exists := nodeObj[forbidden]; exists && strings.TrimSpace(fmt.Sprint(raw)) != "" {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("PLAINTEXT_SECRET_FORBIDDEN: node.%s cannot contain plaintext secrets in action=save; use action=upsert_nodes (which auto-stashes into vault://node/*) or pass a vault://node/* secretRef", forbidden)
			}
		}
		if secRef := stringArg(nodeObj, "secretRef"); secRef != "" {
			if !vault.IsValidVaultRef(secRef) || !vault.HasScopePrefix(secRef, vault.ScopeNode) {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("INVALID_ARGS: node.secretRef must be a valid vault://node/* handle")
			}
		}
		confirmStrict := boolArg(args, "confirmStrict")
		if strings.EqualFold(stringArg(nodeObj, "tier"), "strict") && !confirmStrict {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("STRICT_CONFIRM_REQUIRED: saving a node in strict tier requires confirmStrict=true")
		}
		nodeCopy := cloneStringAnyMap(nodeObj)
		if rawProto := stringArg(nodeCopy, "protocol"); rawProto != "" {
			normProto, perr := normalizeWave21NodeProtocol(rawProto)
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, perr
			}
			nodeCopy["protocol"] = normProto
			rawDetour := strings.TrimSpace(stringArg(nodeCopy, "detourNodeId"))
			if isWave21PlaintextResidentialProto(normProto) {
				if isExplicitDirectDetour(rawDetour) && !strings.EqualFold(stringArg(nodeCopy, "tier"), "disabled") && !strings.EqualFold(stringArg(nodeCopy, "status"), "disabled") {
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						fmt.Errorf("EXIT_RELAY_GUARD: active %s residential proxy node cannot dial direct without an encrypted detour relay", normProto)
				}
				if rawDetour == "" {
					nodeCopy["detourNodeId"] = "__relay_group__"
				} else {
					nodeCopy["detourNodeId"] = normalizeWave21DetourNodeID(rawDetour)
				}
			} else if rawDetour != "" {
				nodeCopy["detourNodeId"] = normalizeWave21DetourNodeID(rawDetour)
			}
		}
		if ipq := strings.TrimSpace(stringArg(args, "ipQualitySummary")); ipq != "" && stringArg(nodeCopy, "ipQualitySummary") == "" {
			nodeCopy["ipQualitySummary"] = ipq
		}
		nodeID := nonEmptyStr(stringArg(nodeCopy, "id"), stringArg(nodeCopy, "name"))
		summary := fmt.Sprintf("Save proxy node %q", nodeID)
		cmd := fmt.Sprintf("sub_node_manage save node=%s", nodeID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action":        "save",
			"node":          nodeCopy,
			"confirmStrict": confirmStrict,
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
		// Immediately register URI credentials into Vault's ephemeral scrubber so LLM history,
		// HITL summaries, and error messages can never leak user:pass / UUIDs!
		hasResidentialURI := r.trackSecretsFromRawURIText(sessionID, rawText)

		defaultTier := strings.ToLower(strings.TrimSpace(stringArg(args, "defaultTier")))
		if defaultTier == "" {
			defaultTier = "proxy"
		}
		confirmStrict := boolArg(args, "confirmStrict")
		switch defaultTier {
		case "proxy", "download", "quality":
		case "strict":
			if !confirmStrict {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("STRICT_CONFIRM_REQUIRED: importing nodes directly into strict tier requires confirmStrict=true")
			}
		default:
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: import_uri defaultTier %q invalid (must be proxy, download, quality, or strict)", defaultTier)
		}
		rawDetour := strings.TrimSpace(nonEmptyStr(stringArg(args, "detourNodeId"), stringArg(args, "detour")))
		if hasResidentialURI && isExplicitDirectDetour(rawDetour) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("EXIT_RELAY_GUARD: http/socks residential proxy URIs cannot be imported with detour=none (plaintext direct-dial forbidden)")
		}
		effectiveDetour := normalizeWave21DetourNodeID(rawDetour)
		if hasResidentialURI && effectiveDetour == "" {
			effectiveDetour = "__relay_group__"
		}
		ipQualitySummary := strings.TrimSpace(stringArg(args, "ipQualitySummary"))
		namePrefix := stringArg(args, "namePrefix")
		lineCount := 0
		for _, ln := range strings.Split(rawText, "\n") {
			if strings.TrimSpace(ln) != "" && !strings.HasPrefix(strings.TrimSpace(ln), "#") {
				lineCount++
			}
		}
		if lineCount == 0 {
			lineCount = 1
		}
		// Zero-trust: stash raw URI payload encrypted inside Vault instead of storing plaintext credentials in SQLite HITL payload!
		payloadMap := map[string]any{
			"action":        "import_uri",
			"defaultTier":   defaultTier,
			"confirmStrict": confirmStrict,
			"namePrefix":    namePrefix,
		}
		if effectiveDetour != "" {
			payloadMap["detourNodeId"] = effectiveDetour
		}
		if ipQualitySummary != "" {
			payloadMap["ipQualitySummary"] = ipQualitySummary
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
		if effectiveDetour != "" {
			summary = fmt.Sprintf("Import %d proxy URI line(s) into node pool (defaultTier=%s, detour=%s; credentials stripped into Vault)", lineCount, defaultTier, effectiveDetour)
		}
		cmd := fmt.Sprintf("sub_node_manage import_uri lines=%d defaultTier=%s detour=%q prefix=%q", lineCount, defaultTier, effectiveDetour, namePrefix)
		extra := map[string]any{
			"action":      "import_uri",
			"lineCount":   lineCount,
			"defaultTier": defaultTier,
		}
		if effectiveDetour != "" {
			extra["detourNodeId"] = effectiveDetour
		}
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, payloadMap, extra, start)

	case "upsert_nodes", "batch_import":
		return r.execSubNodeUpsertBatch(ctx, sessionID, runID, args, start)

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
		if hasAnyRoutingPatchKey(args) {
			action = "patch"
		} else {
			action = "save"
		}
	}
	switch action {
	case "delete":
		id := nonEmptyStr(stringArg(args, "id"), nonEmptyStr(stringArg(args, "routingProfileId"), stringArg(args, "profileId")))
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

	case "patch":
		profileID := nonEmptyStr(stringArg(args, "id"), nonEmptyStr(stringArg(args, "routingProfileId"), stringArg(args, "profileId")))
		if profileID == "" {
			profileID = "rp_official_tiered"
		}
		normPatch, patchSummaryParts, perr := r.validateAndNormalizeRoutingPatch(ctx, profileID, args)
		if perr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, perr
		}
		summary := fmt.Sprintf("Patch routing profile %q (%s)", profileID, strings.Join(patchSummaryParts, ", "))
		cmd := fmt.Sprintf("sub_routing_save patch id=%s ops=%s", profileID, strings.Join(patchSummaryParts, "+"))
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_routing_save", summary, cmd, map[string]any{
			"action": "patch",
			"id":     profileID,
			"patch":  normPatch,
		}, map[string]any{
			"action": "patch",
			"id":     profileID,
			"ops":    patchSummaryParts,
		}, start)

	case "save":
		name := stringArg(args, "name")
		id := nonEmptyStr(stringArg(args, "id"), stringArg(args, "routingProfileId"))
		if name == "" && id == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sub_routing_save requires name")
		}
		rawFinal := strings.TrimSpace(stringArg(args, "finalSlot"))
		if rawFinal == "" {
			rawFinal = "proxy"
		}
		customGroupIDs := extractPolicyGroupIDsFromAny(args["policyGroups"])
		finalSlot, ferr := normalizeWave21RoutingSlot(rawFinal, customGroupIDs)
		if ferr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: invalid finalSlot %q", rawFinal)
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
		if v, ok := args["policyGroups"]; ok {
			profileObj["policyGroups"] = v
		}
		if v, ok := args["scenarioPresets"]; ok {
			profileObj["scenarioPresets"] = v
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
			fmt.Errorf("INVALID_ARGS: unsupported sub_routing_save action %q (must be patch|save|delete)", action)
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
			for _, key := range []string{
				"id", "name", "targetFormat", "routingProfileId", "nodeFilter", "strictGuard",
				"regionAutoGroups", "remoteQuotaHeaderMode", "injectRemoteQuotaNodes",
				"publishMode", "publishHostId", "publicBaseUrl", "remoteDir", "fileSlug",
				"cloudflareConnectorId", "cloudflareWorkerName", "cloudflareCustomDomain",
			} {
				if v, ok := args[key]; ok {
					profObj[key] = v
				}
			}
		} else {
			// Clone shallowly and merge any top-level override fields when omitted in nested profile
			cloned := make(map[string]any, len(profObj)+8)
			for k, v := range profObj {
				cloned[k] = v
			}
			for _, key := range []string{
				"targetFormat", "nodeFilter", "regionAutoGroups", "remoteQuotaHeaderMode",
				"injectRemoteQuotaNodes", "publishMode", "cloudflareConnectorId",
				"cloudflareWorkerName", "cloudflareCustomDomain",
			} {
				if _, exists := cloned[key]; !exists {
					if v, ok := args[key]; ok {
						cloned[key] = v
					}
				}
			}
			profObj = cloned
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
		if pm := strings.ToLower(strings.TrimSpace(stringArg(profObj, "publishMode"))); pm != "" {
			switch pm {
			case "cloudflare_worker", "sftp_static", "local_export":
				profObj["publishMode"] = pm
			default:
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: unsupported publishMode %q (must be cloudflare_worker|sftp_static|local_export)", pm)
			}
		}
		// Never allow plaintext token injection
		delete(profObj, "token")
		delete(profObj, "cfApiToken")
		label := nonEmptyStr(stringArg(profObj, "name"), stringArg(profObj, "id"))
		subPreview := r.buildSubscriptionHITLPreview(ctx, "save", stringArg(profObj, "id"), profObj, nil)
		summary := fmt.Sprintf("Save subscription publish profile %q", label)
		if subPreview != nil && len(subPreview.SummaryLines) > 0 {
			summary = fmt.Sprintf("Save subscription profile %q (%s)", label, strings.Join(subPreview.SummaryLines, " · "))
		}
		cmd := fmt.Sprintf("sub_profile_publish save name=%q mode=%s format=%s", label, nonEmptyStr(stringArg(profObj, "publishMode"), "sftp_static"), nonEmptyStr(stringArg(profObj, "targetFormat"), "singbox_mobile"))
		payload := map[string]any{
			"action":  "save",
			"profile": profObj,
		}
		extra := map[string]any{"action": "save", "name": label}
		if subPreview != nil {
			payload["subscriptionPreview"] = subPreview
			extra["subscriptionPreview"] = subPreview
		}
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, payload, extra, start)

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
		var preflight map[string]any
		if action == "publish" || action == "rotate_token" {
			if prev, perr := r.subscriptionPort.PreviewCompile(ctx, profileID); perr == nil {
				preflight = prev
			}
		}
		subPreview := r.buildSubscriptionHITLPreview(ctx, action, profileID, nil, preflight)
		displayTarget := profileID
		if subPreview != nil && subPreview.ProfileName != "" {
			displayTarget = subPreview.ProfileName
		}
		descMap := map[string]string{
			"publish":      fmt.Sprintf("Compile, validate (3 gates), and atomically publish subscription %q", displayTarget),
			"rotate_token": fmt.Sprintf("Rotate publish URL token for %q and invalidate old endpoint immediately", displayTarget),
			"revoke":       fmt.Sprintf("Revoke & remove published remote subscription artifact for %q", displayTarget),
		}
		summary := descMap[action]
		if subPreview != nil && len(subPreview.SummaryLines) > 0 {
			summary = fmt.Sprintf("%s (%s)", summary, strings.Join(subPreview.SummaryLines, " · "))
		}
		cmd := fmt.Sprintf("sub_profile_publish %s profileId=%s", action, profileID)
		payload := map[string]any{
			"action":    action,
			"profileId": profileID,
		}
		extra := map[string]any{"action": action, "profileId": profileID}
		if subPreview != nil {
			payload["subscriptionPreview"] = subPreview
			extra["subscriptionPreview"] = subPreview
		}
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, payload, extra, start)

	case "export_local":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required for export_local")
		}
		destPath := stringArg(args, "destPath")
		if destPath != "" && strings.Contains(filepath.ToSlash(destPath), "..") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: destPath must not contain path traversal (..)")
		}
		var preflight map[string]any
		if prev, perr := r.subscriptionPort.PreviewCompile(ctx, profileID); perr == nil {
			preflight = prev
		}
		subPreview := r.buildSubscriptionHITLPreview(ctx, "export_local", profileID, nil, preflight)
		summary := fmt.Sprintf("Compile & export local subscription file for profile %q", profileID)
		cmd := fmt.Sprintf("sub_profile_publish export_local profileId=%s destPath=%q", profileID, destPath)
		payload := map[string]any{
			"action":    "export_local",
			"profileId": profileID,
			"destPath":  destPath,
		}
		extra := map[string]any{"action": "export_local", "profileId": profileID}
		if subPreview != nil {
			payload["subscriptionPreview"] = subPreview
			extra["subscriptionPreview"] = subPreview
		}
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, payload, extra, start)

	case "test_connectivity":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required for test_connectivity")
		}
		if _, ok := r.subscriptionPort.(SubscriptionConnectivityPort); !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription connectivity tester unavailable")
		}
		summary := fmt.Sprintf("Run on-demand connectivity & policy group reachability check for profile %q", profileID)
		cmd := fmt.Sprintf("sub_profile_publish test_connectivity profileId=%s", profileID)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, map[string]any{
			"action":    "test_connectivity",
			"profileId": profileID,
		}, map[string]any{"action": "test_connectivity", "profileId": profileID}, start)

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

	// Reject any plaintext secrets passed in args -> guide L3 vault_request_secret!
	if nonEmptyStr(stringArg(args, "cfApiToken"), nonEmptyStr(stringArg(args, "apiToken"), stringArg(args, "token"))) != "" {
		return toolExecOutcome{
			Result: map[string]any{
				"status":          "needs_secret",
				"recommendedTool": "vault_request_secret",
				"secretKind":      "probe_secret",
				"label":           "Cloudflare API Token (Scoped Deploy Token)",
				"message":         "Never pass plaintext Cloudflare API tokens in tool arguments. Use probe_hub_manage(action=\"get_auth_url\") for scoped permissions, call vault_request_secret(kind=\"probe_secret\") first, then pass the returned vault://probe/* handle in cfTokenSecretRef.",
			},
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}
	if nonEmptyStr(stringArg(args, "apiSecret"), nonEmptyStr(stringArg(args, "appPassword"), nonEmptyStr(stringArg(args, "secret"), stringArg(args, "password")))) != "" {
		return toolExecOutcome{
			Result: map[string]any{
				"status":          "needs_secret",
				"recommendedTool": "vault_request_secret",
				"secretKind":      "probe_secret",
				"label":           "CF-Server-Monitor API Secret",
				"message":         "Never pass plaintext panel API secrets or passwords in tool arguments. Call vault_request_secret(kind=\"probe_secret\") first, then pass the returned vault://probe/* handle in apiSecretRef or appPasswordRef.",
			},
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	// L0 actions: read-only & safe temporary deploy-token hygiene cleanup (execute directly without HITL).
	switch action {
	case "test_connection":
		res, err := r.probeHubPort.TestHubConnection(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(res),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "get_auth_url":
		includeCustomDomain := boolArg(args, "includeCustomDomain")
		if cfsm, ok := r.probeHubPort.(CFSMProbeHubPort); ok {
			res, err := cfsm.GetCloudflareTokenTemplate(ctx, includeCustomDomain)
			if err != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
			}
			return toolExecOutcome{
				Result:     r.sanitizeAgentResult(res),
				ReadOnly:   true,
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(buildDefaultCloudflareTokenTemplate(includeCustomDomain)),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "list_panel_servers":
		cfsm, ok := r.probeHubPort.(CFSMProbeHubPort)
		if !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("CF-Server-Monitor panel server listing unavailable")
		}
		servers, err := cfsm.ListPanelServers(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"count":   len(servers),
				"servers": servers,
			}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "list_themes":
		cfsm, ok := r.probeHubPort.(CFSMProbeHubPort)
		if !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("CF-Server-Monitor theme catalog unavailable")
		}
		res, err := cfsm.ListCFSMThemes(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
		}
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(res),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "clear_deploy_token":
		cfsm, ok := r.probeHubPort.(CFSMProbeHubPort)
		if !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("CF-Server-Monitor deploy token cleanup unavailable")
		}
		res, err := cfsm.ClearDeployCFToken(ctx)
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
	apiSecretRef := strings.TrimSpace(stringArg(args, "apiSecretRef"))
	if apiSecretRef != "" && (!vault.IsValidVaultRef(apiSecretRef) || !vault.HasScopePrefix(apiSecretRef, vault.ScopeProbe)) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: apiSecretRef must be an opaque vault://probe/* handle")
	}
	appPasswordRef := strings.TrimSpace(stringArg(args, "appPasswordRef"))
	if appPasswordRef != "" && (!vault.IsValidVaultRef(appPasswordRef) || !vault.HasScopePrefix(appPasswordRef, vault.ScopeProbe)) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: appPasswordRef must be an opaque vault://probe/* handle")
	}

	switch action {
	case "connect_cfsm":
		panelURL := strings.TrimSpace(nonEmptyStr(stringArg(args, "panelUrl"), stringArg(args, "endpoint")))
		if panelURL == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: panelUrl is required for connect_cfsm")
		}
		parsedURL, perr := url.Parse(panelURL)
		if perr != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || strings.TrimSpace(parsedURL.Host) == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: panelUrl must be a valid http(s) URL (got %q)", panelURL)
		}
		reqObj := map[string]any{
			"panelUrl": panelURL,
		}
		if apiSecretRef != "" {
			reqObj["apiSecretRef"] = apiSecretRef
		}
		if appPasswordRef != "" {
			reqObj["appPasswordRef"] = appPasswordRef
		}
		summary := fmt.Sprintf("Connect existing CF-Server-Monitor panel (%s)", parsedURL.Host)
		cmd := fmt.Sprintf("probe_hub_manage connect_cfsm panelUrl=%s", panelURL)
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "connect_cfsm",
			"request": reqObj,
		}, map[string]any{"action": "connect_cfsm", "panelUrl": panelURL}, start)

	case "apply_theme":
		themeURL, terr := validateOptionalThemeURL(stringArg(args, "themeUrl"))
		if terr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, terr
		}
		reqObj := map[string]any{
			"themeUrl":      themeURL,
			"saveAsDefault": boolArg(args, "saveAsDefault"),
		}
		if siteTitle := strings.TrimSpace(stringArg(args, "siteTitle")); siteTitle != "" {
			reqObj["siteTitle"] = siteTitle
		}
		if opts, ok := args["themeOptions"].(map[string]any); ok && len(opts) > 0 {
			reqObj["themeOptions"] = opts
		}
		themeLabel := themeURL
		if themeLabel == "" {
			themeLabel = "Official Default"
		}
		summary := fmt.Sprintf("Apply CF-Server-Monitor Web theme (%s)", themeLabel)
		cmd := fmt.Sprintf("probe_hub_manage apply_theme themeUrl=%q saveAsDefault=%t", themeURL, boolArg(args, "saveAsDefault"))
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "apply_theme",
			"request": reqObj,
		}, map[string]any{"action": "apply_theme", "themeUrl": themeURL}, start)

	case "adopt_panel_server":
		serverID := strings.TrimSpace(stringArg(args, "serverId"))
		if serverID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: serverId is required for adopt_panel_server")
		}
		hostID := strings.TrimSpace(stringArg(args, "hostId"))
		name := strings.TrimSpace(stringArg(args, "name"))
		ip := strings.TrimSpace(stringArg(args, "ip"))
		osName := strings.TrimSpace(stringArg(args, "os"))
		reqObj := map[string]any{
			"serverId": serverID,
		}
		if hostID != "" {
			reqObj["hostId"] = hostID
		}
		if name != "" {
			reqObj["name"] = name
		}
		if ip != "" {
			reqObj["ip"] = ip
		}
		if osName != "" {
			reqObj["os"] = osName
		}
		summary := fmt.Sprintf("Adopt panel server %q as a RouteHelm monitored host", nonEmptyStr(name, serverID))
		if hostID != "" {
			summary = fmt.Sprintf("Link panel server %q to existing RouteHelm host %q", nonEmptyStr(name, serverID), hostID)
		}
		cmd := fmt.Sprintf("probe_hub_manage adopt_panel_server serverId=%s hostId=%s", serverID, nonEmptyStr(hostID, "(new)"))
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "adopt_panel_server",
			"request": reqObj,
		}, map[string]any{"action": "adopt_panel_server", "serverId": serverID, "hostId": hostID}, start)

	case "deploy_cfsm":
		effectiveTokenRef := nonEmptyStr(cfTokenRef, strings.TrimSpace(curHub.CFTokenSecretRef))
		if effectiveTokenRef == "" {
			return toolExecOutcome{
				Result: map[string]any{
					"status":          "needs_secret",
					"recommendedTool": "vault_request_secret",
					"secretKind":      "probe_secret",
					"label":           "Cloudflare Scoped Deploy API Token",
					"message":         "Cloudflare scoped deploy token handle is required before deploying CF-Server-Monitor. Call probe_hub_manage(action=\"get_auth_url\") for the pre-filled permission link, store the token via vault_request_secret(kind=\"probe_secret\"), then pass cfTokenSecretRef.",
				},
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		themeURL, terr := validateOptionalThemeURL(stringArg(args, "themeUrl"))
		if terr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, terr
		}
		accountID := nonEmptyStr(stringArg(args, "cfAccountId"), curHub.CFAccountID)
		workerName := nonEmptyStr(stringArg(args, "cfWorkerName"), nonEmptyStr(curHub.CFWorkerName, "cf-server-monitor"))
		customDomain := nonEmptyStr(stringArg(args, "cfCustomDomain"), curHub.CFCustomDomain)
		reqObj := map[string]any{
			"tokenSecretRef":  effectiveTokenRef,
			"accountId":       accountID,
			"workerName":      workerName,
			"customDomain":    customDomain,
			"keepDeployToken": boolArg(args, "keepDeployToken"),
		}
		if themeURL != "" {
			reqObj["themeUrl"] = themeURL
		}
		if apiSecretRef != "" {
			reqObj["apiSecretRef"] = apiSecretRef
		}
		summary := fmt.Sprintf("Deploy upstream CF-Server-Monitor to Cloudflare Workers + D1 (%s)", workerName)
		if customDomain != "" {
			summary = fmt.Sprintf("Deploy upstream CF-Server-Monitor (%s) & bind custom domain %s", workerName, customDomain)
		}
		cmd := fmt.Sprintf("probe_hub_manage deploy_cfsm worker=%s customDomain=%s", workerName, nonEmptyStr(customDomain, "(workers.dev)"))
		return r.createWave21HITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "deploy_cfsm",
			"request": reqObj,
		}, map[string]any{"action": "deploy_cfsm", "workerName": workerName, "customDomain": customDomain}, start)

	case "save_config":
		mode := strings.ToLower(strings.TrimSpace(stringArg(args, "mode")))
		if mode != "" {
			switch mode {
			case "auto", "cloudflare", "cfsm", "host", "disabled":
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
			enabled := boolArg(payload, "enabled")
			return map[string]any{
				"status":     "updated",
				"action":     "set_enabled",
				"enabled":    enabled,
				"nodeStatus": nonEmptyStr(stringArg(payload, "status"), ternaryStr(enabled, "active", "disabled")),
				"node":       m.sanitizeAgentResult(node),
			}, nil
		case "set_detour":
			nid := stringArg(payload, "nodeId")
			detourID := stringArg(payload, "detourNodeId")
			var baseNode map[string]any
			if ov, oerr := m.subscriptionPort.GetOverview(ctx); oerr == nil {
				if found := findNodeInOverview(ov, nid); found != nil {
					baseNode = cloneStringAnyMap(found)
				}
			}
			if baseNode == nil {
				return nil, fmt.Errorf("proxy node %q not found in node pool", nid)
			}
			proto := strings.ToLower(strings.TrimSpace(stringArg(baseNode, "protocol")))
			curTier := strings.ToLower(strings.TrimSpace(stringArg(baseNode, "tier")))
			curStatus := strings.ToLower(strings.TrimSpace(stringArg(baseNode, "status")))
			if isWave21PlaintextResidentialProto(proto) && detourID == "" && curTier != "disabled" && curStatus != "disabled" {
				return nil, fmt.Errorf("EXIT_RELAY_GUARD: active %s residential node %q requires an encrypted detour relay", proto, nid)
			}
			baseNode["detourNodeId"] = detourID
			if ipq := strings.TrimSpace(stringArg(payload, "ipQualitySummary")); ipq != "" {
				baseNode["ipQualitySummary"] = ipq
			}
			saved, err := m.subscriptionPort.SaveNode(ctx, baseNode)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{
				"status":       "updated",
				"action":       "set_detour",
				"nodeId":       nid,
				"detourNodeId": detourID,
				"node":         m.sanitizeAgentResult(saved),
			}, nil
		case "save":
			nodeObj, _ := payload["node"].(map[string]any)
			saved, err := m.saveOrPromoteWave21Node(ctx, nodeObj, boolArg(payload, "confirmStrict"))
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
			reqTier := strings.ToLower(strings.TrimSpace(stringArg(payload, "defaultTier")))
			if reqTier == "" {
				reqTier = "proxy"
			}
			baseImportTier := reqTier
			if baseImportTier != "proxy" && baseImportTier != "download" {
				baseImportTier = "proxy"
			}
			res, err := m.subscriptionPort.ImportNodesFromText(ctx, map[string]any{
				"rawText":     rawText,
				"defaultTier": baseImportTier,
				"namePrefix":  stringArg(payload, "namePrefix"),
			})
			rawText = ""
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			if vaultRef != "" && m.vault != nil {
				_ = m.vault.Delete(context.Background(), vaultRef)
			}
			wantDetour := strings.TrimSpace(stringArg(payload, "detourNodeId"))
			wantIPQ := strings.TrimSpace(stringArg(payload, "ipQualitySummary"))
			confirmStrict := boolArg(payload, "confirmStrict")
			if res != nil && (reqTier == "quality" || reqTier == "strict" || wantDetour != "" || wantIPQ != "") {
				importedNodes := extractMapSlice(res, "nodes")
				updatedNodes := make([]map[string]any, 0, len(importedNodes))
				for _, impNode := range importedNodes {
					cur := cloneStringAnyMap(impNode)
					nid := stringArg(cur, "id")
					proto := strings.ToLower(strings.TrimSpace(stringArg(cur, "protocol")))
					needSave := false
					if wantIPQ != "" && stringArg(cur, "ipQualitySummary") == "" {
						cur["ipQualitySummary"] = wantIPQ
						needSave = true
					}
					if wantDetour != "" && stringArg(cur, "detourNodeId") != wantDetour {
						cur["detourNodeId"] = wantDetour
						needSave = true
					} else if isWave21PlaintextResidentialProto(proto) && stringArg(cur, "detourNodeId") == "" {
						cur["detourNodeId"] = "__relay_group__"
						needSave = true
					}
					if needSave && nid != "" {
						if saved, serr := m.subscriptionPort.SaveNode(ctx, cur); serr == nil && saved != nil {
							cur = saved
						}
					}
					if (reqTier == "quality" || reqTier == "strict") && nid != "" {
						if promoted, perr := m.subscriptionPort.UpdateNodeTier(ctx, nid, reqTier, confirmStrict); perr == nil && promoted != nil {
							cur = promoted
						}
					}
					updatedNodes = append(updatedNodes, cur)
				}
				if len(updatedNodes) > 0 {
					res["nodes"] = updatedNodes
				}
			}
			return map[string]any{"status": "imported", "action": "import_uri", "result": m.sanitizeAgentResult(res)}, nil
		case "upsert_nodes", "batch_import":
			rawItems := extractMapSlice(payload, "nodes")
			if len(rawItems) == 0 {
				return nil, fmt.Errorf("%w: upsert_nodes payload has no nodes", ErrInvalidInput)
			}
			stashSet := map[string]bool{}
			for _, s := range stringSliceArg(payload, "stashVaultRefs") {
				stashSet[s] = true
			}
			topConfirmStrict := boolArg(payload, "confirmStrict")
			savedList := make([]map[string]any, 0, len(rawItems))
			for idx, item := range rawItems {
				confirmStrict := topConfirmStrict || boolArg(item, "confirmStrict")
				nodeCopy := cloneStringAnyMap(item)
				delete(nodeCopy, "confirmStrict")
				saved, serr := m.saveOrPromoteWave21Node(ctx, nodeCopy, confirmStrict)
				if serr != nil {
					// Clean up unpersisted stash refs from idx onwards on failure
					if m.vault != nil {
						for j := idx; j < len(rawItems); j++ {
							ref := stringArg(rawItems[j], "secretRef")
							if stashSet[ref] {
								_ = m.vault.Delete(context.Background(), ref)
							}
						}
					}
					return nil, errors.New(m.scrubText(serr.Error()))
				}
				savedList = append(savedList, saved)
			}
			return map[string]any{
				"status":        "imported",
				"action":        "upsert_nodes",
				"importedCount": len(savedList),
				"nodes":         m.sanitizeAgentResult(savedList),
			}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported sub_node_manage action %q", ErrInvalidInput, action)
		}

	case "sub_routing_save":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		switch action {
		case "delete":
			id := stringArg(payload, "id")
			if err := m.subscriptionPort.DeleteRoutingProfile(ctx, id); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "id": id}, nil
		case "patch":
			id := nonEmptyStr(stringArg(payload, "id"), "rp_official_tiered")
			patchMap, _ := payload["patch"].(map[string]any)
			saved, err := m.applyApprovedRoutingPatch(ctx, id, patchMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{
				"status":  "patched",
				"action":  "patch",
				"id":      id,
				"profile": m.sanitizeAgentResult(saved),
			}, nil
		default:
			profObj, _ := payload["profile"].(map[string]any)
			saved, err := m.subscriptionPort.SaveRoutingProfile(ctx, profObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "profile": m.sanitizeAgentResult(saved)}, nil
		}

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
			sanitized := m.sanitizeAgentResult(res)
			delivery := buildSanitizedSubDelivery(pid, res)
			out := map[string]any{
				"status":   "published",
				"action":   "publish",
				"delivery": m.sanitizeAgentResult(delivery),
				"result":   sanitized,
			}
			for k, v := range delivery {
				out[k] = v
			}
			return out, nil
		case "rotate_token":
			res, err := m.subscriptionPort.RotatePublishToken(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			sanitized := m.sanitizeAgentResult(res)
			delivery := buildSanitizedSubDelivery(pid, res)
			out := map[string]any{
				"status":   "rotated",
				"action":   "rotate_token",
				"delivery": m.sanitizeAgentResult(delivery),
				"result":   sanitized,
			}
			for k, v := range delivery {
				out[k] = v
			}
			return out, nil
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
			sanitized := m.sanitizeAgentResult(res)
			delivery := buildSanitizedSubDelivery(pid, res)
			out := map[string]any{
				"status":   "exported",
				"action":   "export_local",
				"delivery": m.sanitizeAgentResult(delivery),
				"result":   sanitized,
			}
			for k, v := range delivery {
				out[k] = v
			}
			return out, nil
		case "test_connectivity":
			connPort, ok := m.subscriptionPort.(SubscriptionConnectivityPort)
			if !ok {
				return nil, errors.New("subscription connectivity tester unavailable")
			}
			res, err := connPort.TestProfileConnectivity(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "tested", "action": "test_connectivity", "profileId": pid, "connectivity": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported sub_profile_publish action %q", ErrInvalidInput, action)
		}

	case "probe_hub_manage":
		if m.probeHubPort == nil {
			return nil, errors.New("probe hub manager unavailable")
		}
		switch action {
		case "connect_cfsm":
			cfsm, ok := m.probeHubPort.(CFSMProbeHubPort)
			if !ok {
				return nil, errors.New("CF-Server-Monitor panel connector unavailable")
			}
			reqMap, _ := payload["request"].(map[string]any)
			res, err := cfsm.ConnectCFServerMonitor(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "connected", "action": "connect_cfsm", "result": m.sanitizeAgentResult(res)}, nil
		case "apply_theme":
			cfsm, ok := m.probeHubPort.(CFSMProbeHubPort)
			if !ok {
				return nil, errors.New("CF-Server-Monitor theme applier unavailable")
			}
			reqMap, _ := payload["request"].(map[string]any)
			res, err := cfsm.ApplyCFSMTheme(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "applied", "action": "apply_theme", "result": m.sanitizeAgentResult(res)}, nil
		case "adopt_panel_server":
			cfsm, ok := m.probeHubPort.(CFSMProbeHubPort)
			if !ok {
				return nil, errors.New("CF-Server-Monitor server adoption unavailable")
			}
			reqMap, _ := payload["request"].(map[string]any)
			res, err := cfsm.AdoptPanelServer(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "adopted", "action": "adopt_panel_server", "result": m.sanitizeAgentResult(res)}, nil
		case "deploy_cfsm":
			cfsm, ok := m.probeHubPort.(CFSMProbeHubPort)
			if !ok {
				return nil, errors.New("CF-Server-Monitor deployer unavailable")
			}
			reqMap, _ := payload["request"].(map[string]any)
			res, err := cfsm.DeployCFServerMonitor(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deployed", "action": "deploy_cfsm", "result": m.sanitizeAgentResult(res)}, nil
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
		for _, ref := range stringSliceArg(payload, "stashVaultRefs") {
			if strings.TrimSpace(ref) != "" {
				_ = m.vault.Delete(context.Background(), strings.TrimSpace(ref))
			}
		}
	}
}

// --- Wave 21 Subscription V4 Helpers (Residential Vault Stashing, Detour Guard & Incremental Routing Patch) ---

func isWave21PlaintextResidentialProto(proto string) bool {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "http", "https", "socks", "socks5", "socks5h":
		return true
	default:
		return false
	}
}

func isExplicitDirectDetour(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none", "__none__", "direct", "直连":
		return true
	default:
		return false
	}
}

func normalizeWave21DetourNodeID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "none", "__none__", "direct", "直连":
		return ""
	case "__relay_group__", "relay_group", "relay", "__relay__", "中转":
		return "__relay_group__"
	default:
		return s
	}
}

func normalizeWave21NodeProtocol(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch p {
	case "vless", "anytls", "hysteria2", "trojan", "shadowsocks", "vmess", "tuic", "http", "socks":
		return p, nil
	case "hy2":
		return "hysteria2", nil
	case "ss":
		return "shadowsocks", nil
	case "socks5", "socks5h":
		return "socks", nil
	case "https":
		return "http", nil
	default:
		return "", fmt.Errorf("INVALID_ARGS: unsupported proxy protocol %q", raw)
	}
}

func computeWave21NodeFingerprint(proto, server string, port int, pub map[string]any, username string) string {
	strVal := func(k string) string {
		if pub == nil {
			return ""
		}
		v, ok := pub[k]
		if !ok || v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
	cleanProto := strings.ToLower(strings.TrimSpace(proto))
	raw := fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s|%s",
		cleanProto,
		strings.ToLower(strings.TrimSpace(server)),
		port,
		strings.ToLower(strVal("sni")),
		strVal("path"),
		strings.ToLower(strVal("shortId")),
		strVal("serviceName"),
		strings.ToLower(strVal("method")),
	)
	if isWave21PlaintextResidentialProto(cleanProto) && strings.TrimSpace(username) != "" {
		uSum := sha256.Sum256([]byte(strings.TrimSpace(username)))
		raw += "|" + hex.EncodeToString(uSum[:8])
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

func (r *CapabilityRegistry) trackEphemeralNodeSecrets(sessionID string, values ...string) {
	if r == nil || r.vault == nil {
		return
	}
	for _, raw := range values {
		val := strings.TrimSpace(raw)
		if len(val) < 4 || vault.IsAnyVaultRef(val) || vault.IsAirlockPlaceholder(val) {
			continue
		}
		_, _ = r.vault.StoreEphemeral(val, 15*time.Minute, vault.EphemeralMeta{
			SessionID: strings.TrimSpace(sessionID),
		})
	}
}

func (r *CapabilityRegistry) trackSecretsFromRawURIText(sessionID, rawText string) (hasResidential bool) {
	for _, rawLine := range strings.Split(rawText, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.Index(line, "://")
		if idx <= 0 {
			continue
		}
		scheme := strings.ToLower(strings.TrimSpace(line[:idx]))
		if isWave21PlaintextResidentialProto(scheme) {
			hasResidential = true
		}
		if u, err := url.Parse(line); err == nil && u != nil {
			if u.User != nil {
				uname := strings.TrimSpace(u.User.Username())
				pw, _ := u.User.Password()
				r.trackEphemeralNodeSecrets(sessionID, uname, pw)
			}
			q := u.Query()
			r.trackEphemeralNodeSecrets(sessionID, q.Get("password"), q.Get("secret"), q.Get("token"), q.Get("obfs-password"))
		}
	}
	return hasResidential
}

func (r *CapabilityRegistry) execSubNodeUpsertBatch(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	rawItems := extractMapSlice(args, "nodes")
	if len(rawItems) == 0 {
		if single, ok := args["node"].(map[string]any); ok && single != nil {
			rawItems = []map[string]any{single}
		}
	}
	if len(rawItems) == 0 {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: upsert_nodes requires a non-empty nodes array")
	}
	if len(rawItems) > 100 {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: upsert_nodes supports at most 100 nodes per batch")
	}

	topDefaultTier := strings.ToLower(strings.TrimSpace(stringArg(args, "defaultTier")))
	if topDefaultTier == "" {
		topDefaultTier = "proxy"
	}
	topConfirmStrict := boolArg(args, "confirmStrict")
	topPrefix := stringArg(args, "namePrefix")
	topIPQuality := strings.TrimSpace(stringArg(args, "ipQualitySummary"))
	topDetourRaw := strings.TrimSpace(nonEmptyStr(stringArg(args, "detourNodeId"), stringArg(args, "detour")))

	var createdVaultRefs []string
	rollbackStashes := func() {
		if r.vault == nil {
			return
		}
		for _, ref := range createdVaultRefs {
			_ = r.vault.Delete(context.Background(), ref)
		}
	}

	preparedNodes := make([]map[string]any, 0, len(rawItems))
	nodeNames := make([]string, 0, len(rawItems))

	for idx, rawItem := range rawItems {
		item := cloneStringAnyMap(rawItem)

		// Optional inline URI shorthand inside nodes[] item (e.g. {"uri": "http://user:pass@ip:port#Name", "tier": "strict"})
		if rawURI := strings.TrimSpace(stringArg(item, "uri")); rawURI != "" {
			delete(item, "uri")
			_ = r.trackSecretsFromRawURIText(sessionID, rawURI)
			u, uerr := url.Parse(rawURI)
			if uerr != nil || strings.TrimSpace(u.Hostname()) == "" {
				rollbackStashes()
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: nodes[%d].uri is malformed", idx)
			}
			if stringArg(item, "protocol") == "" {
				item["protocol"] = u.Scheme
			}
			if stringArg(item, "server") == "" {
				item["server"] = u.Hostname()
			}
			if intArg(item, "port", 0) <= 0 {
				if p, perr := strconv.Atoi(u.Port()); perr == nil && p > 0 {
					item["port"] = p
				}
			}
			if stringArg(item, "name") == "" && strings.TrimSpace(u.Fragment) != "" {
				if frag, ferr := url.QueryUnescape(strings.TrimSpace(u.Fragment)); ferr == nil && frag != "" {
					item["name"] = frag
				}
			}
			if u.User != nil {
				uname := strings.TrimSpace(u.User.Username())
				pw, hasPw := u.User.Password()
				if stringArg(item, "protocol") == "vless" || stringArg(item, "protocol") == "vmess" || stringArg(item, "protocol") == "tuic" {
					if uname != "" && stringArg(item, "uuid") == "" {
						item["uuid"] = uname
					}
					if hasPw && pw != "" && stringArg(item, "password") == "" {
						item["password"] = pw
					}
				} else if isWave21PlaintextResidentialProto(u.Scheme) {
					if uname != "" && stringArg(item, "username") == "" {
						item["username"] = uname
					}
					if pw != "" && stringArg(item, "password") == "" {
						item["password"] = pw
					}
				} else {
					if hasPw && pw != "" {
						item["password"] = pw
					} else if uname != "" && stringArg(item, "password") == "" {
						item["password"] = uname
					}
				}
			}
		}

		proto, perr := normalizeWave21NodeProtocol(stringArg(item, "protocol"))
		if perr != nil {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d]: %v", idx, perr)
		}
		server := strings.TrimSpace(nonEmptyStr(stringArg(item, "server"), nonEmptyStr(stringArg(item, "ip"), stringArg(item, "host"))))
		port := intArg(item, "port", 0)
		if server == "" || port <= 0 || port > 65535 {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d] requires valid server and port (1..65535)", idx)
		}

		nodeTier := strings.ToLower(strings.TrimSpace(nonEmptyStr(stringArg(item, "tier"), topDefaultTier)))
		switch nodeTier {
		case "strict", "quality", "proxy", "download", "disabled":
		default:
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d] invalid tier %q", idx, nodeTier)
		}
		nodeConfirmStrict := topConfirmStrict || boolArg(item, "confirmStrict")
		if nodeTier == "strict" && !nodeConfirmStrict {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("STRICT_CONFIRM_REQUIRED: nodes[%d] tier=strict requires confirmStrict=true", idx)
		}

		nodeID := strings.TrimSpace(stringArg(item, "id"))
		rawDetour := strings.TrimSpace(nonEmptyStr(stringArg(item, "detourNodeId"), nonEmptyStr(stringArg(item, "detour"), topDetourRaw)))
		isRes := isWave21PlaintextResidentialProto(proto)
		statusStr := strings.ToLower(strings.TrimSpace(stringArg(item, "status")))
		if statusStr == "" {
			if nodeTier == "disabled" {
				statusStr = "disabled"
			} else {
				statusStr = "active"
			}
		}
		var detourNodeID string
		if isRes {
			if isExplicitDirectDetour(rawDetour) && nodeTier != "disabled" && statusStr != "disabled" {
				rollbackStashes()
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("EXIT_RELAY_GUARD: nodes[%d] (%s) is a plaintext residential proxy and cannot dial direct without an encrypted detour relay (use \"__relay_group__\" or a transit nodeId)", idx, proto)
			}
			if rawDetour == "" {
				detourNodeID = "__relay_group__"
			} else {
				detourNodeID = normalizeWave21DetourNodeID(rawDetour)
			}
		} else {
			detourNodeID = normalizeWave21DetourNodeID(rawDetour)
		}
		if detourNodeID != "" && nodeID != "" && detourNodeID == nodeID {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d] cannot detour through itself", idx)
		}

		name := strings.TrimSpace(stringArg(item, "name"))
		if name == "" {
			name = fmt.Sprintf("%s-%s:%d", strings.ToUpper(proto), server, port)
		}
		if topPrefix != "" && !strings.HasPrefix(name, topPrefix) {
			name = topPrefix + name
		}

		// Extract & strip all credentials from item and nested config
		pubCfg := map[string]any{}
		if rawCfgStr := strings.TrimSpace(stringArg(item, "configJson")); rawCfgStr != "" {
			_ = json.Unmarshal([]byte(rawCfgStr), &pubCfg)
		}
		if cfgMap, ok := item["config"].(map[string]any); ok {
			for k, v := range cfgMap {
				pubCfg[k] = v
			}
		}
		if proto == "socks" && pubCfg["version"] == nil {
			pubCfg["version"] = "5"
		}

		pickSecret := func(keys ...string) string {
			for _, k := range keys {
				if v := strings.TrimSpace(stringArg(item, k)); v != "" {
					delete(item, k)
					delete(pubCfg, k)
					return v
				}
				if v := strings.TrimSpace(stringArg(pubCfg, k)); v != "" {
					delete(pubCfg, k)
					return v
				}
			}
			return ""
		}

		username := pickSecret("username", "proxyUsername", "proxy_username", "user")
		password := pickSecret("password", "proxyPassword", "proxy_password", "pass")
		uuidStr := pickSecret("uuid")
		secretVal := pickSecret("secret", "token")
		passphrase := pickSecret("passphrase")
		privateKey := pickSecret("privateKey", "private_key")
		obfsPassword := pickSecret("obfsPassword", "obfs_password")

		// Strip any residual secret keys from pubCfg defensively
		for k := range pubCfg {
			low := strings.ToLower(strings.TrimSpace(k))
			if wave21SecretFieldKeys[low] || low == "username" || low == "user" || low == "pass" {
				delete(pubCfg, k)
			}
		}

		r.trackEphemeralNodeSecrets(sessionID, username, password, uuidStr, secretVal, passphrase, privateKey, obfsPassword)

		secRef := strings.TrimSpace(stringArg(item, "secretRef"))
		if secRef != "" && (!vault.IsValidVaultRef(secRef) || !vault.HasScopePrefix(secRef, vault.ScopeNode)) {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d].secretRef must be a valid vault://node/* handle", idx)
		}

		secFields := map[string]string{}
		if username != "" {
			secFields["username"] = username
		}
		if password != "" {
			secFields["password"] = password
		} else if secretVal != "" && uuidStr == "" {
			secFields["password"] = secretVal
		}
		if uuidStr != "" {
			secFields["uuid"] = uuidStr
		}
		if obfsPassword != "" {
			secFields["obfsPassword"] = obfsPassword
		}
		if privateKey != "" {
			secFields["privateKey"] = privateKey
		}
		if passphrase != "" {
			secFields["passphrase"] = passphrase
		}

		if len(secFields) > 0 {
			if r.vault == nil {
				rollbackStashes()
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("vault unavailable to encrypt proxy node credentials")
			}
			secBytes, _ := json.Marshal(secFields)
			primaryTrack := nonEmptyStr(password, nonEmptyStr(uuidStr, nonEmptyStr(secretVal, obfsPassword)))
			meta, verr := r.vault.Store(ctx, vault.ScopeNode, "Manual: "+name, vault.KindNodeSecret, vault.SecretPayload{
				Secret:     string(secBytes),
				Passphrase: primaryTrack,
				Username:   username,
			})
			if verr != nil {
				rollbackStashes()
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(verr.Error()))
			}
			secRef = meta.Ref
			createdVaultRefs = append(createdVaultRefs, meta.Ref)
		}

		cfgBytes, _ := json.Marshal(pubCfg)
		if len(pubCfg) == 0 {
			cfgBytes = []byte("{}")
		}
		fp := strings.TrimSpace(stringArg(item, "stableFingerprint"))
		if fp == "" {
			fp = computeWave21NodeFingerprint(proto, server, port, pubCfg, username)
		}
		tags := stringSliceArg(item, "tags")
		if tags == nil {
			tags = []string{}
		}
		cleanNode := map[string]any{
			"name":              name,
			"sourceType":        "manual",
			"stableFingerprint": fp,
			"protocol":          proto,
			"server":            server,
			"port":              port,
			"configJson":        string(cfgBytes),
			"secretRef":         secRef,
			"detourNodeId":      detourNodeID,
			"tier":              nodeTier,
			"status":            statusStr,
			"tags":              tags,
			"confirmStrict":     nodeConfirmStrict,
		}
		if nodeID != "" {
			cleanNode["id"] = nodeID
		}
		if reg := strings.TrimSpace(stringArg(item, "region")); reg != "" {
			cleanNode["region"] = reg
		}
		if ipq := nonEmptyStr(stringArg(item, "ipQualitySummary"), topIPQuality); ipq != "" {
			cleanNode["ipQualitySummary"] = ipq
		}
		preparedNodes = append(preparedNodes, cleanNode)
		nodeNames = append(nodeNames, name)
	}

	payloadMap := map[string]any{
		"action":         "upsert_nodes",
		"nodes":          preparedNodes,
		"confirmStrict":  topConfirmStrict,
		"stashVaultRefs": createdVaultRefs,
	}
	previewNames := strings.Join(nodeNames, ", ")
	if len(nodeNames) > 3 {
		previewNames = strings.Join(nodeNames[:3], ", ") + fmt.Sprintf(" (+%d more)", len(nodeNames)-3)
	}
	summary := fmt.Sprintf("Import/upsert %d proxy node(s) into node pool [%s] (credentials encrypted in Vault)", len(preparedNodes), previewNames)
	cmd := fmt.Sprintf("sub_node_manage upsert_nodes count=%d", len(preparedNodes))
	return r.createWave21HITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, payloadMap, map[string]any{
		"action":    "upsert_nodes",
		"nodeCount": len(preparedNodes),
		"nodeNames": nodeNames,
	}, start)
}

func (m *Manager) saveOrPromoteWave21Node(ctx context.Context, nodeObj map[string]any, confirmStrict bool) (map[string]any, error) {
	if nodeObj == nil {
		return nil, errors.New("node object cannot be nil")
	}
	wantTier := strings.ToLower(strings.TrimSpace(stringArg(nodeObj, "tier")))
	if wantTier != "strict" {
		return m.subscriptionPort.SaveNode(ctx, nodeObj)
	}
	if !confirmStrict {
		return nil, errors.New("STRICT_CONFIRM_REQUIRED: promoting node to strict tier requires confirmStrict=true")
	}
	// Check if already persisted in strict tier; otherwise SaveNode first in quality tier, then promote via UpdateNodeTier!
	nodeID := strings.TrimSpace(stringArg(nodeObj, "id"))
	alreadyStrict := false
	if nodeID != "" {
		if ov, oerr := m.subscriptionPort.GetOverview(ctx); oerr == nil {
			if existing := findNodeInOverview(ov, nodeID); existing != nil && strings.EqualFold(stringArg(existing, "tier"), "strict") {
				alreadyStrict = true
			}
		}
	}
	if alreadyStrict {
		return m.subscriptionPort.SaveNode(ctx, nodeObj)
	}
	initialCopy := cloneStringAnyMap(nodeObj)
	initialCopy["tier"] = "quality"
	saved, err := m.subscriptionPort.SaveNode(ctx, initialCopy)
	if err != nil {
		return nil, err
	}
	savedID := nonEmptyStr(stringArg(saved, "id"), nodeID)
	if savedID == "" {
		return saved, nil
	}
	promoted, perr := m.subscriptionPort.UpdateNodeTier(ctx, savedID, "strict", true)
	if perr != nil {
		return nil, perr
	}
	return promoted, nil
}

// --- Incremental Routing Profile Patch Validation & Merge ---

func hasAnyRoutingPatchKey(args map[string]any) bool {
	for _, k := range []string{"addRules", "removeRuleIds", "upsertGroups", "removeGroupIds", "setGroupDefault", "toggleScenarios", "dnsBaselinePatch"} {
		if v, ok := args[k]; ok && v != nil {
			return true
		}
	}
	return false
}

var wave21BuiltinScenarioIDs = map[string]bool{
	"sc_remote_desktop": true,
	"sc_wechat_meeting": true,
	"sc_cn_mirrors":     true,
	"sc_claude":         true,
	"sc_ai_split":       true,
	"sc_dev_dl":         true,
	"sc_cn_base":        true,
}

func defaultWave21OfficialPolicyGroups() []map[string]any {
	return []map[string]any{
		{"id": "proxy", "name": "日常", "nameEn": "Daily", "description": "普通海外网站默认兜底出口", "descriptionEn": "Default outbound for general global sites", "role": "proxy"},
		{"id": "strict", "name": "Claude", "nameEn": "Claude", "description": "严选独立出口防风控，禁止外部机场订阅混入", "descriptionEn": "Dedicated anti-risk exit; external subscriptions blocked", "role": "strict", "strictNoExternalSub": true},
		{"id": "quality", "name": "AI", "nameEn": "AI", "description": "ChatGPT / Gemini / Cursor 等主流 AI 平台", "descriptionEn": "ChatGPT / Gemini / Cursor & mainstream AI services", "role": "quality"},
		{"id": "download", "name": "下载", "nameEn": "Download", "description": "GitHub / Docker / 模型权重与大体积下载", "descriptionEn": "GitHub / Docker / model weights & bulk downloads", "role": "download"},
		{"id": "relay", "name": "中转", "nameEn": "Relay", "description": "为静态住宅与链式节点提供共用加密前置跳板", "descriptionEn": "Shared encrypted transit hop for static residential & chained nodes", "role": "relay"},
	}
}

func defaultWave21OfficialScenarios() []map[string]any {
	return []map[string]any{
		{
			"id": "sc_remote_desktop", "name": "远程桌面强制直连 (ToDesk / 向日葵 / RustDesk)", "nameEn": "Remote Desktop Direct (ToDesk / Sunlogin / RustDesk)",
			"enabled": true, "slot": "direct",
			"domains":             []string{"todesk.com", "oray.com", "oray.net", "sunlogin.oray.com", "rustdesk.com"},
			"processNames":        []string{"ToDesk.exe", "ToDesk_Service.exe", "SunloginClient.exe", "rustdesk.exe"},
			"sniffExcludeDomains": []string{"todesk.com", "oray.com", "oray.net", "rustdesk.com"},
		},
		{
			"id": "sc_wechat_meeting", "name": "国内即时通讯与会议直连 (微信 / 腾讯会议 / 飞书)", "nameEn": "Domestic IM & Conferencing Direct (WeChat / Tencent Meeting / Feishu)",
			"enabled": true, "slot": "direct",
			"domains":             []string{"weixin.qq.com", "wechat.com", "qpic.cn", "wemeet.qq.com", "meeting.tencent.com", "feishu.cn", "larksuite.com", "push.apple.com"},
			"processNames":        []string{"Weixin.exe", "WeChat.exe", "wemeetapp.exe", "Feishu.exe"},
			"sniffExcludeDomains": []string{"weixin.qq.com", "wechat.com", "wemeet.qq.com", "feishu.cn", "push.apple.com", "telegram.org", "t.me"},
		},
		{
			"id": "sc_cn_mirrors", "name": "国内开发镜像源直连 (npmmirror / 清华 TUNA / 中科大)", "nameEn": "Domestic Dev Mirrors Direct (npmmirror / TUNA / USTC)",
			"enabled": true, "slot": "direct",
			"domains": []string{"registry.npmmirror.com", "npmmirror.com", "mirrors.tuna.tsinghua.edu.cn", "mirrors.ustc.edu.cn", "mirrors.aliyun.com", "rsproxy.cn", "pub.flutter-io.cn", "storage.flutter-io.cn", "goproxy.cn"},
		},
		{
			"id": "sc_claude", "name": "Claude 独立防风控通道", "nameEn": "Claude Dedicated Anti-Risk Channel",
			"enabled": true, "slot": "strict",
			"domains":             []string{"claude.ai", "anthropic.com", "claude.com", "claudeusercontent.com"},
			"processNames":        []string{"claude.exe", "Claude.exe"},
			"ruleSetTags":         []string{"geosite-anthropic"},
			"sniffExcludeDomains": []string{"claude.ai", "anthropic.com", "claudeusercontent.com"},
		},
		{
			"id": "sc_ai_split", "name": "主流 AI 自动剥离模型大文件下载", "nameEn": "Mainstream AI with Model Weight Split",
			"enabled": true, "slot": "quality",
			"domains":            []string{"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com", "gemini.google.com", "aistudio.google.com", "generativelanguage.googleapis.com", "cursor.sh", "cursor.com", "cursorapi.com", "perplexity.ai", "x.ai", "grok.com", "huggingface.co"},
			"ruleSetTags":        []string{"geosite-openai", "geosite-google-gemini"},
			"excludeRuleSetTags": []string{"scene-download"},
		},
		{
			"id": "sc_dev_dl", "name": "代码仓库与大体积下载 (GitHub / Docker / HF 权重 / Steam)", "nameEn": "Code Registries & Bulk Downloads (GitHub / Docker / HF Weights / Steam)",
			"enabled": true, "slot": "download",
			"domains":     []string{"hf.co", "cdn-lfs.huggingface.co", "objects.githubusercontent.com", "release-assets.githubusercontent.com", "ghcr.io", "registry-1.docker.io", "production.cloudflare.docker.com", "files.pythonhosted.org", "pypi.org", "registry.npmjs.org", "static.crates.io", "crates.io", "steamcontent.com", "steampipe.akamaized.net"},
			"ruleSetTags": []string{"geosite-github", "geosite-docker", "geosite-python", "geosite-npm"},
		},
		{
			"id": "sc_cn_base", "name": "中国大陆域名与 IP 库兜底直连", "nameEn": "Mainland China Geosite & GeoIP Direct",
			"enabled": true, "slot": "direct",
			"ruleSetTags": []string{"geosite-cn", "geoip-cn"},
		},
	}
}

func extractPolicyGroupIDsFromAny(raw any) map[string]string {
	out := map[string]string{}
	for _, g := range toMapSlice(raw) {
		role := strings.ToLower(strings.TrimSpace(stringArg(g, "role")))
		if role == "relay" {
			continue
		}
		gid := nonEmptyStr(stringArg(g, "id"), stringArg(g, "name"))
		if gid == "" {
			continue
		}
		canonical := gid
		switch role {
		case "strict", "quality", "proxy", "download":
			if strings.EqualFold(gid, role) {
				canonical = role
			}
		}
		out[strings.ToLower(gid)] = canonical
		if name := stringArg(g, "name"); name != "" {
			out[strings.ToLower(name)] = canonical
		}
		if nameEN := stringArg(g, "nameEn"); nameEN != "" {
			out[strings.ToLower(nameEN)] = canonical
		}
	}
	return out
}

func normalizeWave21RoutingSlot(raw string, customGroups map[string]string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, ",\r\n\x00") {
		return "", fmt.Errorf("INVALID_ARGS: invalid routing target slot %q", raw)
	}
	low := strings.ToLower(s)
	switch low {
	case "strict", "claude":
		return "strict", nil
	case "quality", "ai":
		return "quality", nil
	case "proxy", "daily", "日常":
		return "proxy", nil
	case "download", "下载":
		return "download", nil
	case "direct", "直连", "本机直连":
		return "direct", nil
	case "block", "reject", "拦截":
		return "block", nil
	}
	if customGroups != nil {
		if resolved, ok := customGroups[low]; ok && resolved != "" {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("INVALID_ARGS: unknown routing target slot/group %q", raw)
}

func normalizeWave21MatchType(raw string) (string, error) {
	mt := strings.ToLower(strings.TrimSpace(raw))
	switch mt {
	case "domain", "domain_suffix", "domain_keyword", "ip_cidr", "geosite", "geoip", "process_name", "process_path":
		return mt, nil
	default:
		return "", fmt.Errorf("INVALID_ARGS: unsupported routing rule matchType %q", raw)
	}
}

func (r *CapabilityRegistry) validateAndNormalizeRoutingPatch(
	ctx context.Context,
	profileID string,
	args map[string]any,
) (map[string]any, []string, error) {
	knownGroups := extractPolicyGroupIDsFromAny(defaultWave21OfficialPolicyGroups())
	knownScenarios := map[string]bool{}
	for k := range wave21BuiltinScenarioIDs {
		knownScenarios[k] = true
	}

	if r.subscriptionPort != nil {
		if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
			if existing := findRoutingProfileInOverview(ov, profileID); existing != nil {
				for k, v := range extractPolicyGroupIDsFromAny(existing["policyGroups"]) {
					knownGroups[k] = v
				}
				for _, sc := range extractMapSlice(existing, "scenarioPresets") {
					if sid := stringArg(sc, "id"); sid != "" {
						knownScenarios[sid] = true
					}
				}
			}
		}
	}

	patchOut := map[string]any{}
	var ops []string

	// 1. upsertGroups (processed first so addRules / setGroupDefault / finalSlot in the same patch can target newly added groups!)
	if rawUpsert, has := args["upsertGroups"]; has && rawUpsert != nil {
		groupMaps := toMapSlice(rawUpsert)
		if len(groupMaps) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: upsertGroups must be a non-empty array of group objects")
		}
		cleanGroups := make([]map[string]any, 0, len(groupMaps))
		for idx, gm := range groupMaps {
			name := strings.TrimSpace(stringArg(gm, "name"))
			gid := strings.TrimSpace(nonEmptyStr(stringArg(gm, "id"), name))
			if gid == "" || strings.ContainsAny(gid, ",\r\n\x00") {
				return nil, nil, fmt.Errorf("INVALID_ARGS: upsertGroups[%d] requires a valid id or name", idx)
			}
			if name == "" {
				name = gid
			}
			role := strings.ToLower(strings.TrimSpace(stringArg(gm, "role")))
			if role == "" {
				role = "custom"
			}
			switch role {
			case "strict", "quality", "proxy", "download", "custom", "relay":
			default:
				return nil, nil, fmt.Errorf("INVALID_ARGS: upsertGroups[%d] unsupported role %q", idx, role)
			}
			cg := map[string]any{
				"id":                  gid,
				"name":                name,
				"nameEn":              strings.TrimSpace(stringArg(gm, "nameEn")),
				"description":         strings.TrimSpace(stringArg(gm, "description")),
				"descriptionEn":       strings.TrimSpace(stringArg(gm, "descriptionEn")),
				"role":                role,
				"defaultNodeId":       strings.TrimSpace(nonEmptyStr(stringArg(gm, "defaultNodeId"), stringArg(gm, "nodeId"))),
				"strictNoExternalSub": boolArg(gm, "strictNoExternalSub"),
			}
			cleanGroups = append(cleanGroups, cg)
			if role != "relay" {
				knownGroups[strings.ToLower(gid)] = gid
				knownGroups[strings.ToLower(name)] = gid
				if nen := stringArg(cg, "nameEn"); nen != "" {
					knownGroups[strings.ToLower(nen)] = gid
				}
			}
		}
		patchOut["upsertGroups"] = cleanGroups
		ops = append(ops, fmt.Sprintf("upsertGroups(%d)", len(cleanGroups)))
	}

	// 2. removeGroupIds
	if rmGroups := stringSliceArg(args, "removeGroupIds"); len(rmGroups) > 0 {
		for _, gid := range rmGroups {
			switch strings.ToLower(strings.TrimSpace(gid)) {
			case "proxy", "strict", "quality", "download", "relay", "日常", "claude", "ai", "下载", "中转":
				return nil, nil, fmt.Errorf("INVALID_ARGS: built-in policy group %q cannot be removed", gid)
			}
		}
		patchOut["removeGroupIds"] = rmGroups
		ops = append(ops, fmt.Sprintf("removeGroupIds(%d)", len(rmGroups)))
	}

	// 3. setGroupDefault (map {"Claude": "node-1"} OR array [{"groupId": "Claude", "defaultNodeId": "node-1"}])
	if rawSetDef, has := args["setGroupDefault"]; has && rawSetDef != nil {
		defMap := map[string]string{}
		switch tv := rawSetDef.(type) {
		case map[string]any:
			for k, v := range tv {
				gk := strings.TrimSpace(k)
				if gk != "" {
					defMap[gk] = strings.TrimSpace(fmt.Sprint(v))
				}
			}
		default:
			for _, item := range toMapSlice(rawSetDef) {
				gk := nonEmptyStr(stringArg(item, "groupId"), nonEmptyStr(stringArg(item, "id"), stringArg(item, "group")))
				nv := nonEmptyStr(stringArg(item, "defaultNodeId"), stringArg(item, "nodeId"))
				if gk != "" {
					defMap[gk] = nv
				}
			}
		}
		if len(defMap) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: setGroupDefault cannot be empty")
		}
		patchOut["setGroupDefault"] = defMap
		ops = append(ops, fmt.Sprintf("setGroupDefault(%d)", len(defMap)))
	}

	// 4. addRules
	if rawAddRules, has := args["addRules"]; has && rawAddRules != nil {
		ruleMaps := toMapSlice(rawAddRules)
		if len(ruleMaps) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: addRules must be a non-empty array of rule objects")
		}
		cleanRules := make([]map[string]any, 0, len(ruleMaps))
		for idx, rm := range ruleMaps {
			mt, mterr := normalizeWave21MatchType(stringArg(rm, "matchType"))
			if mterr != nil {
				return nil, nil, fmt.Errorf("INVALID_ARGS: addRules[%d]: %v", idx, mterr)
			}
			vals := stringSliceArg(rm, "values")
			if len(vals) == 0 {
				if singleVal := strings.TrimSpace(stringArg(rm, "value")); singleVal != "" {
					vals = []string{singleVal}
				}
			}
			cleanVals := make([]string, 0, len(vals))
			for _, v := range vals {
				cv := strings.TrimSpace(v)
				if cv == "" {
					continue
				}
				if strings.ContainsAny(cv, ",\r\n\x00") {
					return nil, nil, fmt.Errorf("INVALID_ARGS: addRules[%d] value %q cannot contain commas or control characters", idx, cv)
				}
				cleanVals = append(cleanVals, cv)
			}
			if len(cleanVals) == 0 {
				return nil, nil, fmt.Errorf("INVALID_ARGS: addRules[%d] requires non-empty values", idx)
			}
			rawSlot := nonEmptyStr(stringArg(rm, "slot"), nonEmptyStr(stringArg(rm, "target"), stringArg(rm, "group")))
			slot, serr := normalizeWave21RoutingSlot(rawSlot, knownGroups)
			if serr != nil {
				return nil, nil, fmt.Errorf("INVALID_ARGS: addRules[%d]: %v", idx, serr)
			}
			enabled := true
			if _, hasEn := rm["enabled"]; hasEn {
				enabled = boolArg(rm, "enabled")
			}
			rid := strings.TrimSpace(stringArg(rm, "id"))
			if rid == "" {
				rid = "r1_" + uuid.NewString()[:8]
			}
			cleanRules = append(cleanRules, map[string]any{
				"id":        rid,
				"enabled":   enabled,
				"matchType": mt,
				"values":    cleanVals,
				"slot":      slot,
				"comment":   strings.TrimSpace(stringArg(rm, "comment")),
			})
		}
		patchOut["addRules"] = cleanRules
		ops = append(ops, fmt.Sprintf("addRules(%d)", len(cleanRules)))
	}

	// 5. removeRuleIds
	if rmRules := stringSliceArg(args, "removeRuleIds"); len(rmRules) > 0 {
		patchOut["removeRuleIds"] = rmRules
		ops = append(ops, fmt.Sprintf("removeRuleIds(%d)", len(rmRules)))
	}

	// 6. toggleScenarios (map {"sc_remote_desktop": true} OR array [{"id": "sc_remote_desktop", "enabled": true}])
	if rawScen, has := args["toggleScenarios"]; has && rawScen != nil {
		scenMap := map[string]bool{}
		switch tv := rawScen.(type) {
		case map[string]any:
			for k, v := range tv {
				sk := strings.TrimSpace(k)
				if sk == "" {
					continue
				}
				if !knownScenarios[sk] {
					return nil, nil, fmt.Errorf("INVALID_ARGS: unknown scenario preset id %q", sk)
				}
				b, ok := v.(bool)
				if !ok {
					b = strings.EqualFold(strings.TrimSpace(fmt.Sprint(v)), "true")
				}
				scenMap[sk] = b
			}
		default:
			for _, item := range toMapSlice(rawScen) {
				sk := strings.TrimSpace(stringArg(item, "id"))
				if sk == "" || !knownScenarios[sk] {
					return nil, nil, fmt.Errorf("INVALID_ARGS: unknown scenario preset id %q", sk)
				}
				scenMap[sk] = boolArg(item, "enabled")
			}
		}
		if len(scenMap) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: toggleScenarios cannot be empty")
		}
		patchOut["toggleScenarios"] = scenMap
		ops = append(ops, fmt.Sprintf("toggleScenarios(%d)", len(scenMap)))
	}

	// 7. dnsBaselinePatch
	if rawDNS, has := args["dnsBaselinePatch"]; has && rawDNS != nil {
		dnsMap, ok := rawDNS.(map[string]any)
		if !ok || len(dnsMap) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: dnsBaselinePatch must be a non-empty object")
		}
		cleanDNS := map[string]any{}
		for k, v := range dnsMap {
			switch k {
			case "enableFakeIp", "ecsEvaluate", "predefinedNoErrorAaaa", "rejectQuic", "ruleSetBootstrapDirect",
				"dnsSplitBySlot", "blockAAAA", "blockHttpsSvcb":
				b, ok := v.(bool)
				if !ok {
					return nil, nil, fmt.Errorf("INVALID_ARGS: dnsBaselinePatch.%s must be a boolean", k)
				}
				cleanDNS[k] = b
			case "mobileMtu":
				mtu := intArg(dnsMap, "mobileMtu", 0)
				if mtu < 1280 || mtu > 1500 {
					return nil, nil, errors.New("INVALID_ARGS: dnsBaselinePatch.mobileMtu must be in [1280..1500]")
				}
				cleanDNS["mobileMtu"] = mtu
			default:
				return nil, nil, fmt.Errorf("INVALID_ARGS: unsupported dnsBaselinePatch key %q", k)
			}
		}
		patchOut["dnsBaselinePatch"] = cleanDNS
		ops = append(ops, fmt.Sprintf("dnsBaselinePatch(%d)", len(cleanDNS)))
	}

	// 8. Optional finalSlot / name / description
	if rawFinal := strings.TrimSpace(stringArg(args, "finalSlot")); rawFinal != "" {
		fs, ferr := normalizeWave21RoutingSlot(rawFinal, knownGroups)
		if ferr != nil {
			return nil, nil, ferr
		}
		patchOut["finalSlot"] = fs
		ops = append(ops, "finalSlot="+fs)
	}
	if name := strings.TrimSpace(stringArg(args, "name")); name != "" {
		patchOut["name"] = name
		ops = append(ops, "name")
	}
	if _, hasDesc := args["description"]; hasDesc {
		patchOut["description"] = strings.TrimSpace(stringArg(args, "description"))
		ops = append(ops, "description")
	}

	if len(ops) == 0 {
		return nil, nil, errors.New("INVALID_ARGS: sub_routing_save(action=patch) requires at least one patch operation (addRules, removeRuleIds, upsertGroups, removeGroupIds, setGroupDefault, toggleScenarios, dnsBaselinePatch, or finalSlot)")
	}
	return patchOut, ops, nil
}

func (m *Manager) applyApprovedRoutingPatch(ctx context.Context, profileID string, patch map[string]any) (map[string]any, error) {
	if patch == nil {
		return nil, fmt.Errorf("%w: missing routing patch payload", ErrInvalidInput)
	}
	var overview map[string]any
	if ov, err := m.subscriptionPort.GetOverview(ctx); err == nil {
		overview = ov
	}

	var base map[string]any
	if overview != nil {
		if found := findRoutingProfileInOverview(overview, profileID); found != nil {
			base = deepCloneMap(found)
		}
	}
	if base == nil {
		base = map[string]any{
			"id":        profileID,
			"name":      ternaryStr(profileID == "rp_official_tiered", "官方四层分流", profileID),
			"finalSlot": "proxy",
			"l0Baseline": map[string]any{
				"mobileMtu":      1400,
				"dnsSplitBySlot": true,
				"blockAAAA":      true,
				"blockHttpsSvcb": true,
			},
			"l1CustomRules": []map[string]any{},
			"l2RuleSets":    []map[string]any{},
		}
	}
	if stringArg(base, "id") == "" {
		base["id"] = profileID
	}
	if stringArg(base, "name") == "" {
		base["name"] = ternaryStr(profileID == "rp_official_tiered", "官方四层分流", profileID)
	}
	if stringArg(base, "finalSlot") == "" {
		base["finalSlot"] = "proxy"
	}

	// Resolve node names -> node IDs from overview for ergonomic setGroupDefault / upsertGroups
	resolveNodeRef := func(rawRef string) string {
		clean := strings.TrimSpace(rawRef)
		if clean == "" || strings.EqualFold(clean, "none") || strings.EqualFold(clean, "__none__") || strings.EqualFold(clean, "auto") {
			return ""
		}
		if overview == nil {
			return clean
		}
		nodes := extractMapSlice(overview, "nodes")
		for _, n := range nodes {
			if stringArg(n, "id") == clean {
				return clean
			}
		}
		for _, n := range nodes {
			if strings.EqualFold(stringArg(n, "name"), clean) {
				return stringArg(n, "id")
			}
		}
		return clean
	}

	// 1. Policy groups: upsertGroups / removeGroupIds / setGroupDefault
	_, hasUpsertG := patch["upsertGroups"]
	_, hasRmG := patch["removeGroupIds"]
	_, hasSetDef := patch["setGroupDefault"]
	if hasUpsertG || hasRmG || hasSetDef {
		groups := extractMapSlice(base, "policyGroups")
		if len(groups) == 0 {
			groups = defaultWave21OfficialPolicyGroups()
		}
		if rmIDs := stringSliceArg(patch, "removeGroupIds"); len(rmIDs) > 0 {
			rmSet := map[string]bool{}
			for _, id := range rmIDs {
				rmSet[strings.ToLower(strings.TrimSpace(id))] = true
			}
			filtered := make([]map[string]any, 0, len(groups))
			for _, g := range groups {
				if rmSet[strings.ToLower(stringArg(g, "id"))] || rmSet[strings.ToLower(stringArg(g, "name"))] {
					continue
				}
				filtered = append(filtered, g)
			}
			groups = filtered
		}
		for _, ug := range extractMapSlice(patch, "upsertGroups") {
			ugCopy := cloneStringAnyMap(ug)
			if defNode := stringArg(ugCopy, "defaultNodeId"); defNode != "" {
				ugCopy["defaultNodeId"] = resolveNodeRef(defNode)
			}
			ugID := strings.ToLower(stringArg(ugCopy, "id"))
			ugName := strings.ToLower(stringArg(ugCopy, "name"))
			replaced := false
			for i, eg := range groups {
				if (ugID != "" && strings.ToLower(stringArg(eg, "id")) == ugID) ||
					(ugName != "" && strings.ToLower(stringArg(eg, "name")) == ugName) {
					groups[i] = ugCopy
					replaced = true
					break
				}
			}
			if !replaced {
				// Insert custom groups right before "relay" ("中转") if present so Relay stays cleanly at the end
				relayIdx := -1
				for i, eg := range groups {
					if strings.EqualFold(stringArg(eg, "role"), "relay") || strings.EqualFold(stringArg(eg, "id"), "relay") {
						relayIdx = i
						break
					}
				}
				if relayIdx >= 0 {
					groups = append(groups[:relayIdx], append([]map[string]any{ugCopy}, groups[relayIdx:]...)...)
				} else {
					groups = append(groups, ugCopy)
				}
			}
		}
		if defRaw, ok := patch["setGroupDefault"].(map[string]any); ok {
			for gKey, nVal := range defRaw {
				lowKey := strings.ToLower(strings.TrimSpace(gKey))
				resolvedNode := resolveNodeRef(fmt.Sprint(nVal))
				for i, eg := range groups {
					if strings.ToLower(stringArg(eg, "id")) == lowKey ||
						strings.ToLower(stringArg(eg, "role")) == lowKey ||
						strings.ToLower(stringArg(eg, "name")) == lowKey ||
						strings.ToLower(stringArg(eg, "nameEn")) == lowKey {
						groups[i]["defaultNodeId"] = resolvedNode
					}
				}
			}
		}
		base["policyGroups"] = groups
	}

	// 2. L1 custom priority rules: removeRuleIds / addRules (non-destructive merge!)
	_, hasRmRules := patch["removeRuleIds"]
	_, hasAddRules := patch["addRules"]
	if hasRmRules || hasAddRules {
		rules := extractMapSlice(base, "l1CustomRules")
		if rmIDs := stringSliceArg(patch, "removeRuleIds"); len(rmIDs) > 0 {
			rmSet := map[string]bool{}
			for _, id := range rmIDs {
				rmSet[strings.TrimSpace(id)] = true
			}
			filtered := make([]map[string]any, 0, len(rules))
			for _, r := range rules {
				if rmSet[stringArg(r, "id")] {
					continue
				}
				filtered = append(filtered, r)
			}
			rules = filtered
		}
		for _, ar := range extractMapSlice(patch, "addRules") {
			arCopy := cloneStringAnyMap(ar)
			rid := stringArg(arCopy, "id")
			mt := stringArg(arCopy, "matchType")
			slot := stringArg(arCopy, "slot")
			valsKey := strings.Join(stringSliceArg(arCopy, "values"), "|")

			replaced := false
			for i, er := range rules {
				if rid != "" && stringArg(er, "id") == rid {
					rules[i] = arCopy
					replaced = true
					break
				}
				if stringArg(er, "matchType") == mt &&
					stringArg(er, "slot") == slot &&
					strings.Join(stringSliceArg(er, "values"), "|") == valsKey {
					rules[i] = arCopy
					replaced = true
					break
				}
			}
			if !replaced {
				rules = append(rules, arCopy)
			}
		}
		base["l1CustomRules"] = rules
	}

	// 3. Scenario presets: toggleScenarios
	if rawScen, ok := patch["toggleScenarios"].(map[string]any); ok && len(rawScen) > 0 {
		scenarios := extractMapSlice(base, "scenarioPresets")
		if len(scenarios) == 0 {
			scenarios = defaultWave21OfficialScenarios()
		}
		for sid, rawEn := range rawScen {
			en, isBool := rawEn.(bool)
			if !isBool {
				en = strings.EqualFold(strings.TrimSpace(fmt.Sprint(rawEn)), "true")
			}
			for i, sc := range scenarios {
				if strings.EqualFold(stringArg(sc, "id"), strings.TrimSpace(sid)) {
					scenarios[i]["enabled"] = en
				}
			}
		}
		base["scenarioPresets"] = scenarios
	}

	// 4. DNS & IP resolution baseline patch: dnsBaselinePatch
	if dnsPatch, ok := patch["dnsBaselinePatch"].(map[string]any); ok && len(dnsPatch) > 0 {
		l0, _ := base["l0Baseline"].(map[string]any)
		if l0 == nil {
			l0 = map[string]any{"mobileMtu": 1400}
		} else {
			l0 = cloneStringAnyMap(l0)
		}
		for k, v := range dnsPatch {
			l0[k] = v
		}
		base["l0Baseline"] = l0
	}

	// 5. Optional scalar updates
	if fs := stringArg(patch, "finalSlot"); fs != "" {
		base["finalSlot"] = fs
	}
	if nm := stringArg(patch, "name"); nm != "" {
		base["name"] = nm
	}
	if _, hasDesc := patch["description"]; hasDesc {
		base["description"] = stringArg(patch, "description")
	}

	return m.subscriptionPort.SaveRoutingProfile(ctx, base)
}

func cloneStringAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func deepCloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	b, err := json.Marshal(src)
	if err != nil {
		return cloneStringAnyMap(src)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return cloneStringAnyMap(src)
	}
	return out
}

func toMapSlice(raw any) []map[string]any {
	switch tv := raw.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(tv))
		for _, m := range tv {
			if m != nil {
				out = append(out, m)
			}
		}
		return out
	case []any:
		out := make([]map[string]any, 0, len(tv))
		for _, item := range tv {
			if m, ok := item.(map[string]any); ok && m != nil {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func extractMapSlice(container map[string]any, keys ...string) []map[string]any {
	if container == nil {
		return nil
	}
	for _, k := range keys {
		if raw, ok := container[k]; ok && raw != nil {
			if res := toMapSlice(raw); len(res) > 0 {
				return res
			}
		}
	}
	return nil
}

func findNodeInOverview(ov map[string]any, nodeID string) map[string]any {
	cleanID := strings.TrimSpace(nodeID)
	if cleanID == "" || ov == nil {
		return nil
	}
	for _, nm := range extractMapSlice(ov, "nodes") {
		if stringArg(nm, "id") == cleanID {
			return nm
		}
	}
	return nil
}

func findRoutingProfileInOverview(ov map[string]any, profileID string) map[string]any {
	cleanID := strings.TrimSpace(profileID)
	if cleanID == "" || ov == nil {
		return nil
	}
	for _, rp := range extractMapSlice(ov, "routingProfiles") {
		if stringArg(rp, "id") == cleanID {
			return rp
		}
	}
	return nil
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

func anySliceToMapSlice(raw any) []map[string]any {
	return toMapSlice(raw)
}

func intFromMap(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return 0
}

func boolFromMap(m map[string]any, key string) (bool, bool) {
	if m == nil {
		return false, false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func stringSliceFromMap(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	switch v := m[key].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}

func (r *CapabilityRegistry) buildSubscriptionHITLPreview(
	ctx context.Context,
	action, profileID string,
	overrideProf map[string]any,
	previewRes map[string]any,
) *SubscriptionPublishHITLPreview {
	if r == nil || r.subscriptionPort == nil {
		return nil
	}
	var prof map[string]any
	var allNodes []map[string]any
	if ov, err := r.subscriptionPort.GetOverview(ctx); err == nil && ov != nil {
		allNodes = extractMapSlice(ov, "nodes")
		for _, cand := range extractMapSlice(ov, "subscriptionProfiles") {
			if profileID != "" && strings.EqualFold(stringArg(cand, "id"), profileID) {
				prof = cand
				break
			}
		}
	}
	merged := map[string]any{}
	for k, v := range prof {
		merged[k] = v
	}
	for k, v := range overrideProf {
		merged[k] = v
	}
	if len(merged) == 0 && previewRes == nil {
		return nil
	}

	nf, _ := merged["nodeFilter"].(map[string]any)
	selMode := strings.ToLower(strings.TrimSpace(stringArg(nf, "selectionMode")))
	if selMode == "" {
		selMode = "rule"
	}
	pubMode := strings.ToLower(strings.TrimSpace(stringArg(merged, "publishMode")))
	if pubMode == "" {
		pubMode = "sftp_static"
	}
	quotaMode := strings.TrimSpace(stringArg(merged, "remoteQuotaHeaderMode"))
	if quotaMode == "" {
		quotaMode = "auto"
	}
	cfWorker := strings.TrimSpace(stringArg(merged, "cloudflareWorkerName"))
	if cfWorker == "" && pubMode == "cloudflare_worker" {
		cfWorker = "routehelm-sub"
	}

	extSrcIDs := map[string]bool{}
	for _, sid := range stringSliceFromMap(nf, "sourceIds") {
		extSrcIDs[sid] = true
	}
	if len(extSrcIDs) == 0 {
		incExt, hasIncExt := boolFromMap(nf, "includeExternalSubscriptions")
		incIDs := make(map[string]bool)
		for _, nid := range stringSliceFromMap(nf, "includeNodeIds") {
			incIDs[nid] = true
		}
		srcTypes := make(map[string]bool)
		for _, st := range stringSliceFromMap(nf, "sourceTypes") {
			srcTypes[strings.ToLower(st)] = true
		}
		for _, n := range allNodes {
			if strings.ToLower(stringArg(n, "sourceType")) != "subscription" {
				continue
			}
			sid := stringArg(n, "subscriptionId")
			if sid == "" {
				continue
			}
			if selMode == "manual" {
				if incIDs[stringArg(n, "id")] {
					extSrcIDs[sid] = true
				}
			} else if (hasIncExt && incExt) || srcTypes["subscription"] || incIDs[stringArg(n, "id")] {
				extSrcIDs[sid] = true
			}
		}
	}

	strictGuard, hasStrict := boolFromMap(merged, "strictGuard")
	if !hasStrict {
		strictGuard = true
	}
	regAuto, _ := boolFromMap(merged, "regionAutoGroups")
	injQuota, _ := boolFromMap(merged, "injectRemoteQuotaNodes")

	out := &SubscriptionPublishHITLPreview{
		Action:                 action,
		ProfileID:              nonEmptyStr(stringArg(merged, "id"), profileID),
		ProfileName:            nonEmptyStr(stringArg(merged, "name"), profileID),
		PublishMode:            pubMode,
		TargetFormat:           nonEmptyStr(stringArg(merged, "targetFormat"), "singbox_mobile"),
		SelectionMode:          selMode,
		ExternalSourceCount:    len(extSrcIDs),
		RegionAutoGroups:       regAuto,
		RemoteQuotaHeaderMode:  quotaMode,
		InjectRemoteQuotaNodes: injQuota,
		StrictLocked:           strictGuard,
		CloudflareWorkerName:   cfWorker,
		CloudflareCustomDomain: strings.TrimSpace(stringArg(merged, "cloudflareCustomDomain")),
		PublishVersion:         intFromMap(merged, "publishVersion"),
	}

	if previewRes != nil {
		out.NodeCount = intFromMap(previewRes, "nodeCount")
		if okVal, hasOK := boolFromMap(previewRes, "ok"); hasOK {
			okCopy := okVal
			out.CompileOK = &okCopy
		}
	}

	var lines []string
	if pubMode == "cloudflare_worker" {
		target := cfWorker
		if out.CloudflareCustomDomain != "" {
			target = out.CloudflareCustomDomain
		}
		lines = append(lines, fmt.Sprintf("Delivery: Cloudflare Worker (%s)", target))
	} else {
		lines = append(lines, fmt.Sprintf("Delivery: %s (%s)", pubMode, out.TargetFormat))
	}
	if out.NodeCount > 0 {
		lines = append(lines, fmt.Sprintf("Nodes: %d (mode=%s, externalSources=%d)", out.NodeCount, selMode, out.ExternalSourceCount))
	} else {
		lines = append(lines, fmt.Sprintf("Selection: %s (externalSources=%d)", selMode, out.ExternalSourceCount))
	}
	if regAuto {
		lines = append(lines, "Region auto urltest groups: enabled")
	}
	if out.ExternalSourceCount > 0 {
		lines = append(lines, fmt.Sprintf("Remote quota header: %s · status lines: %t", quotaMode, injQuota))
	}
	if out.CompileOK != nil {
		if *out.CompileOK {
			lines = append(lines, "Pre-flight 3-gate check: PASS")
		} else {
			lines = append(lines, "Pre-flight 3-gate check: FAILED")
		}
	}
	out.SummaryLines = lines
	return out
}

// buildSanitizedSubDelivery builds the redacted delivery card payload for chat UI (ZERO raw token/URL).
func buildSanitizedSubDelivery(fallbackProfileID string, res map[string]any) map[string]any {
	profMap, _ := res["profile"].(map[string]any)
	previewMap, _ := res["preview"].(map[string]any)
	logMap, _ := res["log"].(map[string]any)

	nodeCount := intFromMap(previewMap, "nodeCount")
	if nodeCount == 0 {
		nodeCount = intFromMap(logMap, "nodeCount")
	}
	if nodeCount == 0 {
		nodeCount = intFromMap(res, "nodeCount")
	}
	verifyStatus := strings.ToLower(strings.TrimSpace(stringArg(res, "verifyStatus")))
	verified := verifyStatus == "verified" || verifyStatus == "exported"

	return map[string]any{
		"profileId":      nonEmptyStr(stringArg(profMap, "id"), fallbackProfileID),
		"profileName":    stringArg(profMap, "name"),
		"publishVersion": intFromMap(profMap, "publishVersion"),
		"publishMode":    stringArg(profMap, "publishMode"),
		"maskedUrl":      stringArg(res, "maskedUrl"),
		"nodeCount":      nodeCount,
		"verified":       verified,
	}
}
