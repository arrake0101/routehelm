package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"routehelm/internal/probe"
	"routehelm/internal/vault"
)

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
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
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
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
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
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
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
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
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
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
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
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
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
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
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
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "deploy_probes",
			"request": map[string]any{"hostIds": hostIDs},
		}, map[string]any{"action": "deploy_probes", "hostCount": len(hostIDs)}, start)

	case "rotate_tokens":
		summary := "Rotate Probe Hub write master secret & read token (requires re-syncing host probes)"
		cmd := "probe_hub_manage rotate_tokens confirm=true"
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action":  "rotate_tokens",
			"confirm": true,
		}, map[string]any{"action": "rotate_tokens"}, start)

	case "reconnect":
		summary := "Reconnect passive WebSocket telemetry receiver to active Probe Hub"
		cmd := "probe_hub_manage reconnect"
		return r.createManagedHITLProposal(ctx, sessionID, runID, "probe_hub_manage", summary, cmd, map[string]any{
			"action": "reconnect",
		}, map[string]any{"action": "reconnect"}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported probe_hub_manage action %q", action)
	}
}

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
