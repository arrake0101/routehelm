package agent

import (
	"sync"
	"sync/atomic"

	"routehelm/internal/config"
)

func (r *CapabilityRegistry) ListCapabilities(cfg config.Settings) []CapabilityMeta {
	caps := cfg.Agent.Capabilities
	return []CapabilityMeta{
		{Key: "uiNav", ToolNames: []string{"ui_nav"}, Enabled: caps.UINav, RiskTier: "low", ManualOnly: true},
		{Key: "settingsPatch", ToolNames: []string{"settings_patch"}, Enabled: caps.SettingsPatch, RiskTier: "tiered", ManualOnly: true},
		{Key: "vpsRead", ToolNames: []string{"vps_facts_read", "probe_doh", "probe_telemetry_read", "vps_direct_nic_probe", "route_trace_run"}, Enabled: caps.VPSRead, RiskTier: "read-only", ManualOnly: true},
		{Key: "vpsManage", ToolNames: []string{"vps_create_host", "vps_update_host", "vps_rotate_credential", "probe_hub_manage", "terminal_snippet_manage"}, Enabled: caps.VPSManage, RiskTier: "medium", ManualOnly: true},
		{Key: "vaultInput", ToolNames: []string{"vault_request_secret"}, Enabled: caps.VaultInput, RiskTier: "low", ManualOnly: true},
		{Key: "logSearch", ToolNames: []string{"logs_search"}, Enabled: caps.LogSearch, RiskTier: "read-only", ManualOnly: true},
		{Key: "workflowEdit", ToolNames: []string{"flow_list", "flow_inspect", "flow_upsert", "flow_runs_read"}, Enabled: caps.WorkflowEdit, RiskTier: "low", ManualOnly: true},
		{Key: "workflowDispatch", ToolNames: []string{"flow_list", "flow_inspect", "flow_run", "flow_runs_read", "multihost_exec"}, Enabled: caps.WorkflowDispatch, RiskTier: "high", ManualOnly: true},
		{Key: "sshExec", ToolNames: []string{"ssh_exec"}, Enabled: caps.SSHExec, RiskTier: "high", ManualOnly: true},
		{Key: "sftpTransfer", ToolNames: []string{"sftp_read", "sftp_write", "sftp_chmod"}, Enabled: caps.SFTPTransfer, RiskTier: "high", ManualOnly: true},
		{Key: "apiConnectors", ToolNames: []string{"doc_fetch", "connector_register", "connector_http_call", "connector_save_skill", "connector_update_endpoints"}, Enabled: caps.APIConnectors, RiskTier: "high", ManualOnly: true},
		{Key: "subscriptionRead", ToolNames: []string{"sub_overview_read", "sub_preview_compile", "sub_route_test", "proxy_status_read", "speedtest_run", "speedtest_logs_read", "route_trace_run"}, Enabled: caps.SubscriptionRead, RiskTier: "read-only", ManualOnly: true},
		{Key: "subscriptionManage", ToolNames: []string{"sub_source_manage", "sub_node_manage", "sub_routing_save", "sub_profile_publish"}, Enabled: caps.SubscriptionManage, RiskTier: "high", ManualOnly: true},
	}
}

type staticToolDefGroups struct {
	uiNav           LLMToolDef
	settingsPatch   LLMToolDef
	vpsRead         []LLMToolDef
	vpsManage       []LLMToolDef
	vpsRotateCred   LLMToolDef
	vaultInput      LLMToolDef
	logSearch       LLMToolDef
	multihostExec   LLMToolDef
	sshExec         LLMToolDef
	sftpTransfer    []LLMToolDef
	apiConnectors   []LLMToolDef
	alwaysOn        []LLMToolDef
	domainVPSRead   []LLMToolDef
	domainVPSManage LLMToolDef
	domainSubRead   []LLMToolDef
	domainSubManage []LLMToolDef
}

var (
	staticToolDefsOnce sync.Once
	staticToolDefs     staticToolDefGroups

	toolDefsCachePtr atomic.Pointer[map[config.AgentCapabilities][]LLMToolDef]
	toolDefsCacheMu  sync.Mutex
)

func initStaticToolDefs() {
	staticToolDefsOnce.Do(func() {
		endpointItemSchema := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"method":       map[string]any{"type": "string", "enum": []string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE"}},
				"path":         map[string]any{"type": "string"},
				"summary":      map[string]any{"type": "string"},
				"paramsHint":   map[string]any{"type": "string"},
				"responseHint": map[string]any{"type": "string"},
			},
			"required": []string{"method", "path"},
		}

		staticToolDefs = staticToolDefGroups{
			uiNav: LLMToolDef{
				Name:        "ui_nav",
				Description: "Navigate RouteHelm UI (hosts: overview|ssh|sftp|logs; workflows: hub|canvas|replay; subscriptions: nodes|sources|routing|publish; speedtest: live|schedules|logs; routetrace: dual|return|outbound; proxy: overview|groups|connections|rules|logs|tools; settings: appearance|agent|connectors|vault|probeHub|localProxy|general).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"route":      map[string]any{"type": "string", "enum": []string{"hosts", "workflows", "subscriptions", "speedtest", "routetrace", "proxy", "settings"}},
						"hostId":     map[string]any{"type": "string"},
						"workflowId": map[string]any{"type": "string"},
						"tab":        map[string]any{"type": "string"},
					},
				},
			},
			settingsPatch: LLMToolDef{
				Name:        "settings_patch",
				Description: "Patch settings.json (high-risk paths HITL-gated; agent.capabilities.* manual-only).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ops": map[string]any{"type": "array"},
					},
					"required": []string{"ops"},
				},
			},
			vpsRead: []LLMToolDef{
				{
					Name:        "vps_facts_read",
					Description: "Read HostFacts, RTT, unlock status, manual/auto tags, and logs for one or all hosts.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"hostId": map[string]any{"type": "string"},
							"probe":  map[string]any{"type": "boolean"},
						},
					},
				},
				{
					Name:        "probe_doh",
					Description: "Read-only DoH and network latency check on a host.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"hostId": map[string]any{"type": "string"},
						},
					},
				},
			},
			vpsManage: []LLMToolDef{
				{
					Name:        "vps_create_host",
					Description: "Create a VPS host. Omit secret/credRef to open inline Vault card; pass credRef=\"{{SSH_PASSWORD_1}}\"/\"{{SSH_PRIVATE_KEY_1}}\" (or rawText containing it) from Airlock, or credRef=\"vault://ephemeral/...\" from connector.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"rawText":        map[string]any{"type": "string"},
							"name":           map[string]any{"type": "string"},
							"host":           map[string]any{"type": "string"},
							"port":           map[string]any{"type": "integer"},
							"username":       map[string]any{"type": "string"},
							"role":           map[string]any{"type": "string"},
							"tags":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							"provider":       map[string]any{"type": "string"},
							"region":         map[string]any{"type": "string"},
							"expireDate":     map[string]any{"type": "string"},
							"monthlyBwGb":    map[string]any{"type": "number"},
							"networkMode":    map[string]any{"type": "string"},
							"portRange":      map[string]any{"type": "string"},
							"internalIp":     map[string]any{"type": "string"},
							"sshRouteMode":   map[string]any{"type": "string", "enum": []string{"system", "proxy", "jump", "direct_nic"}},
							"sshProxyUrl":    map[string]any{"type": "string"},
							"sshJumpHostId":  map[string]any{"type": "string"},
							"sshBindNic":     map[string]any{"type": "string"},
							"sshRouteConfig": map[string]any{"type": "object"},
							"consoleUrl":     map[string]any{"type": "string"},
							"consoleNote":    map[string]any{"type": "string"},
							"notes":          map[string]any{"type": "string"},
							"authKind":       map[string]any{"type": "string", "enum": []string{"password", "ssh_private_key"}},
							"secret":         map[string]any{"type": "string"},
							"passphrase":     map[string]any{"type": "string"},
							"credRef":        map[string]any{"type": "string"},
						},
					},
				},
				{
					Name:        "vps_update_host",
					Description: "Update host metadata, manual tags, mutedAutoTags (6-dim auto-tag mute; [] restores all), SSH routing, or rotate credentials using Airlock placeholder credRef=\"{{SSH_PASSWORD_1}}\"/\"{{SSH_PRIVATE_KEY_1}}\" (or rotateCredential=true to open Vault card).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"hostId":           map[string]any{"type": "string"},
							"name":             map[string]any{"type": "string"},
							"host":             map[string]any{"type": "string"},
							"port":             map[string]any{"type": "integer"},
							"username":         map[string]any{"type": "string"},
							"role":             map[string]any{"type": "string"},
							"tags":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							"mutedAutoTags":    map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"net_env", "ip_type", "ip_risk", "unlock", "speed", "probe"}}},
							"provider":         map[string]any{"type": "string"},
							"region":           map[string]any{"type": "string"},
							"expireDate":       map[string]any{"type": "string"},
							"monthlyBwGb":      map[string]any{"type": "number"},
							"networkMode":      map[string]any{"type": "string"},
							"portRange":        map[string]any{"type": "string"},
							"internalIp":       map[string]any{"type": "string"},
							"sshRouteMode":     map[string]any{"type": "string", "enum": []string{"system", "proxy", "jump", "direct_nic"}},
							"sshProxyUrl":      map[string]any{"type": "string"},
							"sshJumpHostId":    map[string]any{"type": "string"},
							"sshBindNic":       map[string]any{"type": "string"},
							"sshRouteConfig":   map[string]any{"type": "object"},
							"consoleUrl":       map[string]any{"type": "string"},
							"consoleNote":      map[string]any{"type": "string"},
							"notes":            map[string]any{"type": "string"},
							"credRef":          map[string]any{"type": "string"},
							"secret":           map[string]any{"type": "string"},
							"passphrase":       map[string]any{"type": "string"},
							"rotateCredential": map[string]any{"type": "boolean"},
						},
						"required": []string{"hostId"},
					},
				},
			},
			vpsRotateCred: LLMToolDef{
				Name:        "vps_rotate_credential",
				Description: "Rotate a host's SSH credential via inline Vault card (zero plaintext).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId": map[string]any{"type": "string"},
					},
					"required": []string{"hostId"},
				},
			},
			vaultInput: LLMToolDef{
				Name:        "vault_request_secret",
				Description: "Collect a secret via blocking inline Vault card; returns opaque vault:// handle.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"kind":          map[string]any{"type": "string", "enum": []string{"api_key", "ssh_password", "ssh_private_key", "proxy_secret", "subscription_url", "probe_secret", "generic_secret"}},
						"label":         map[string]any{"type": "string"},
						"description":   map[string]any{"type": "string"},
						"hostId":        map[string]any{"type": "string"},
						"allowExisting": map[string]any{"type": "boolean"},
					},
					"required": []string{"kind", "label"},
				},
			},
			logSearch: LLMToolDef{
				Name:        "logs_search",
				Description: "Search redacted runtime and host logs.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId": map[string]any{"type": "string"},
						"query":  map[string]any{"type": "string"},
						"limit":  map[string]any{"type": "integer"},
					},
				},
			},
			multihostExec: LLMToolDef{
				Name:        "multihost_exec",
				Description: "Propose HITL-gated multi-host SSH execution (parallel/serial/canary).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostIds":    map[string]any{"type": "array"},
						"command":    map[string]any{"type": "string"},
						"strategy":   map[string]any{"type": "string"},
						"failPolicy": map[string]any{"type": "string"},
					},
					"required": []string{"hostIds", "command"},
				},
			},
			sshExec: LLMToolDef{
				Name:        "ssh_exec",
				Description: "Run SSH command on managed host(s) (read-only L0 auto-runs; writes HITL-gated). Vault Airlock scrubs secrets from stdout automatically, so for read-only diagnostics prefer pure L0 commands (systemctl status/cat/is-active/is-enabled, journalctl, grep, head, tail, jq, cut, tr, echo) without sed/awk to avoid unnecessary approvals.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId":     map[string]any{"type": "string"},
						"hostIds":    map[string]any{"type": "array"},
						"command":    map[string]any{"type": "string"},
						"strategy":   map[string]any{"type": "string"},
						"failPolicy": map[string]any{"type": "string"},
					},
					"required": []string{"command"},
				},
			},
			sftpTransfer: []LLMToolDef{
				{
					Name:        "sftp_read",
					Description: "Read a remote text file over SFTP (scrubbed).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"hostId":     map[string]any{"type": "string"},
							"remotePath": map[string]any{"type": "string"},
						},
						"required": []string{"hostId", "remotePath"},
					},
				},
				{
					Name:        "sftp_write",
					Description: "HITL-gated remote SFTP file write with .bak backup.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"hostId":     map[string]any{"type": "string"},
							"remotePath": map[string]any{"type": "string"},
							"content":    map[string]any{"type": "string"},
						},
						"required": []string{"hostId", "remotePath", "content"},
					},
				},
			},
			apiConnectors: []LLMToolDef{
				{
					Name:        "doc_fetch",
					Description: "Fetch/search external API docs (Swagger ?url= unwrap, 24h cache, offset/limit). Skip if connector endpoints already in context unless forceRefresh=true.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"url":          map[string]any{"type": "string"},
							"query":        map[string]any{"type": "string"},
							"section":      map[string]any{"type": "string"},
							"offset":       map[string]any{"type": "integer"},
							"limit":        map[string]any{"type": "integer"},
							"forceRefresh": map[string]any{"type": "boolean"},
						},
						"required": []string{"url"},
					},
				},
				{
					Name:        "connector_register",
					Description: "HITL-gated external API connector registration (populate docUrl, endpoints, optional playbook; API key captured via Vault card).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id":              map[string]any{"type": "string"},
							"name":            map[string]any{"type": "string"},
							"baseUrl":         map[string]any{"type": "string"},
							"allowedHosts":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							"authType":        map[string]any{"type": "string", "enum": []string{"bearer", "header", "query", "basic", "custom", "none"}},
							"authDescription": map[string]any{"type": "string"},
							"defaultHeaders":  map[string]any{"type": "object"},
							"secretPaths":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							"docUrl":          map[string]any{"type": "string"},
							"playbookSkill":   map[string]any{"type": "string"},
							"playbook":        map[string]any{"type": "string"},
							"endpoints":       map[string]any{"type": "array", "items": endpointItemSchema},
							"requiresSecret":  map[string]any{"type": "boolean"},
							"secretRef":       map[string]any{"type": "string"},
							"notes":           map[string]any{"type": "string"},
						},
						"required": []string{"name", "baseUrl", "allowedHosts"},
					},
				},
				{
					Name:        "connector_http_call",
					Description: "Call registered connector using {{vault://connector/<id>}}. GET/HEAD/OPTIONS auto-run; writes HITL-gated; sensitive response fields intercepted to vault://ephemeral/.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"connectorId": map[string]any{"type": "string"},
							"method":      map[string]any{"type": "string", "enum": []string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE"}},
							"path":        map[string]any{"type": "string"},
							"query":       map[string]any{"type": "object"},
							"headers":     map[string]any{"type": "object"},
							"body":        map[string]any{},
						},
						"required": []string{"connectorId", "method", "path"},
					},
				},
				{
					Name:        "connector_save_skill",
					Description: "HITL-gated save of provider playbook SKILL.md (zero plaintext secrets; optional connectorId auto-links).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"slug":        map[string]any{"type": "string"},
							"title":       map[string]any{"type": "string"},
							"description": map[string]any{"type": "string"},
							"content":     map[string]any{"type": "string"},
							"connectorId": map[string]any{"type": "string"},
						},
						"required": []string{"slug", "title", "description", "content"},
					},
				},
				{
					Name:        "connector_update_endpoints",
					Description: "Record learned endpoints/docUrl/playbookSkill on an existing connector (no HITL).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"connectorId":   map[string]any{"type": "string"},
							"docUrl":        map[string]any{"type": "string"},
							"playbookSkill": map[string]any{"type": "string"},
							"replace":       map[string]any{"type": "boolean"},
							"endpoints":     map[string]any{"type": "array", "items": endpointItemSchema},
						},
						"required": []string{"connectorId"},
					},
				},
			},
			alwaysOn: []LLMToolDef{
				{
					Name:        "read_skill",
					Description: "Read full SKILL.md playbook by slug (omit slug to list).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"slug": map[string]any{"type": "string"},
						},
					},
				},
				{
					Name:        "updater_check",
					Description: "Read-only check for RouteHelm updates and changelog.",
					Parameters: map[string]any{
						"type":       "object",
						"properties": map[string]any{},
					},
				},
				{
					Name:        "system_init_check",
					Description: "Read-only check of built-in connectors (narwhal-cloud/cloudflare/webshare) and Probe Panel host eligibility.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"target": map[string]any{"type": "string"},
						},
					},
				},
				{
					Name:        "session_rename",
					Description: "Rename active chat session title (plain text, <=80 chars).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title": map[string]any{"type": "string"},
						},
						"required": []string{"title"},
					},
				},
			},
			domainVPSRead: []LLMToolDef{
				{
					Name:        "probe_telemetry_read",
					Description: "Zero-SSH live telemetry (CPU/RAM/disk/traffic/carrier RTT) and Probe Hub status for one or all hosts.",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"hostId": map[string]any{"type": "string"},
						},
					},
				},
				{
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
			},
			domainVPSManage: LLMToolDef{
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
			},
			domainSubRead: []LLMToolDef{
				{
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
				{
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
			},
			domainSubManage: []LLMToolDef{
				{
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
				{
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
				{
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
				{
					Name:        "sub_profile_publish",
					Description: "HITL sub publish: profileId edits in place; cloudflareCustomDomain auto-binds CF Worker DNS+TLS (no workers.dev fallback).",
					Parameters: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"action":                 map[string]any{"type": "string", "enum": []string{"save", "delete", "init_host", "publish", "rotate_token", "revoke", "export_local", "test_connectivity"}},
							"profileId":              map[string]any{"type": "string"},
							"profile":                map[string]any{"type": "object"},
							"targetFormat":           map[string]any{"type": "string", "enum": []string{"singbox_mobile", "singbox_desktop", "clash_mihomo", "uri_list"}},
							"publishMode":            map[string]any{"type": "string", "enum": []string{"cloudflare_worker", "sftp_static", "local_export"}},
							"cloudflareWorkerName":   map[string]any{"type": "string"},
							"cloudflareCustomDomain": map[string]any{"type": "string"},
							"hostId":                 map[string]any{"type": "string"},
							"remoteDir":              map[string]any{"type": "string"},
							"publicBaseUrl":          map[string]any{"type": "string"},
							"confirmed":              map[string]any{"type": "boolean"},
							"destPath":               map[string]any{"type": "string"},
						},
						"required": []string{"action"},
					},
				},
			},
		}
	})
}

func getOrBuildToolDefinitions(caps config.AgentCapabilities) []LLMToolDef {
	toolDefsCacheMu.Lock()
	defer toolDefsCacheMu.Unlock()

	cur := toolDefsCachePtr.Load()
	if cur != nil {
		if cached, ok := (*cur)[caps]; ok {
			return cached
		}
	}

	defs := buildToolDefinitions(caps)
	nextSize := 1
	if cur != nil {
		nextSize += len(*cur)
	}
	next := make(map[config.AgentCapabilities][]LLMToolDef, nextSize)
	if cur != nil {
		for k, v := range *cur {
			next[k] = v
		}
	}
	next[caps] = defs
	toolDefsCachePtr.Store(&next)
	return defs
}

func buildToolDefinitions(caps config.AgentCapabilities) []LLMToolDef {
	initStaticToolDefs()
	var nilReg *CapabilityRegistry
	defs := make([]LLMToolDef, 0, 40)

	if caps.UINav {
		defs = append(defs, staticToolDefs.uiNav)
	}
	if caps.SettingsPatch {
		defs = append(defs, staticToolDefs.settingsPatch)
	}
	if caps.VPSRead {
		defs = append(defs, staticToolDefs.vpsRead...)
	}
	if caps.VPSManage {
		defs = append(defs, staticToolDefs.vpsManage...)
	}
	if caps.VPSManage && caps.VaultInput {
		defs = append(defs, staticToolDefs.vpsRotateCred)
	}
	if caps.VaultInput {
		defs = append(defs, staticToolDefs.vaultInput)
	}
	if caps.LogSearch {
		defs = append(defs, staticToolDefs.logSearch)
	}
	defs = nilReg.appendFlowV2ToolDefs(defs, caps)
	if caps.WorkflowDispatch && caps.SSHExec {
		defs = append(defs, staticToolDefs.multihostExec)
	}
	if caps.SSHExec {
		defs = append(defs, staticToolDefs.sshExec)
	}
	if caps.SFTPTransfer {
		defs = append(defs, staticToolDefs.sftpTransfer...)
	}
	if caps.APIConnectors {
		defs = append(defs, staticToolDefs.apiConnectors...)
	}

	defs = nilReg.appendDomainToolDefs(defs, caps)
	defs = nilReg.appendWave22ToolDefs(defs, caps)
	defs = nilReg.appendWave23ToolDefs(defs, caps)
	defs = nilReg.appendWave24ToolDefs(defs, caps)
	defs = nilReg.appendWave25ToolDefs(defs, caps)
	defs = nilReg.appendProxyDiagnosticToolDefs(defs, caps)
	defs = nilReg.appendSpeedtestAndRouteToolDefs(defs, caps)
	defs = append(defs, staticToolDefs.alwaysOn...)

	return defs
}

// ToolDefinitions returns ONLY tools whose capability switches are currently enabled.
func (r *CapabilityRegistry) ToolDefinitions(cfg config.Settings) []LLMToolDef {
	caps := cfg.Agent.Capabilities
	var cached []LLMToolDef
	if m := toolDefsCachePtr.Load(); m != nil {
		cached = (*m)[caps]
	}
	if cached == nil {
		cached = getOrBuildToolDefinitions(caps)
	}
	out := make([]LLMToolDef, len(cached))
	copy(out, cached)
	return out
}

func (r *CapabilityRegistry) appendDomainToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	initStaticToolDefs()
	if caps.VPSRead {
		defs = append(defs, staticToolDefs.domainVPSRead...)
	}
	if caps.VPSManage {
		defs = append(defs, staticToolDefs.domainVPSManage)
	}
	if caps.SubscriptionRead {
		defs = append(defs, staticToolDefs.domainSubRead...)
	}
	if caps.SubscriptionManage {
		defs = append(defs, staticToolDefs.domainSubManage...)
	}
	return defs
}
