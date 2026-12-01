package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type LogEntryView struct {
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Category  string `json:"category"`
	Level     string `json:"level"`
	Source    string `json:"source"`
	Message   string `json:"message"`
}

type HostPort interface {
	ListHosts(ctx context.Context) ([]store.HostRecord, error)
	GetHost(ctx context.Context, id string) (store.HostRecord, error)
	ListHostLogs(ctx context.Context, hostID string, limit int) ([]store.HostLogRecord, error)
	ListHostWorkflowRuns(ctx context.Context, hostID string, limit int) ([]store.HostWorkflowRunRecord, error)
}

type SSHPort interface {
	ExecCommand(ctx context.Context, hostID, command string, opts ExecBridgeOpts) (ExecBridgeResult, error)
	ReadTextPreview(ctx context.Context, hostID, remotePath string) (SFTPPreviewResult, error)
	SaveTextFile(ctx context.Context, hostID, remotePath, content string, createBackup bool) (SFTPSaveResult, error)
	RunProbe(ctx context.Context, hostID string) (any, error)
}

type ExecBridgeOpts struct {
	Timeout        time.Duration
	MaxOutputBytes int
	Mutating       bool
}

type ExecBridgeResult struct {
	HostID     string `json:"hostId"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	DurationMs int64  `json:"durationMs"`
	Truncated  bool   `json:"truncated"`
}

type SFTPPreviewResult struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Content  string `json:"content"`
	IsBinary bool   `json:"isBinary"`
	TooLarge bool   `json:"tooLarge"`
}

type SFTPSaveResult struct {
	Path       string `json:"path"`
	BackupPath string `json:"backupPath,omitempty"`
	Bytes      int64  `json:"bytes"`
}

type UpdaterPort interface {
	CheckNowReadOnly(ctx context.Context) (any, error)
}

type CapabilityRegistry struct {
	homeDir            string
	store              *store.Store
	vault              *vault.Vault
	cfg                *config.Manager
	sshPort            SSHPort
	hostCreator        HostCreatorPort
	workflowPort            WorkflowPort
	workflowManagePort      WorkflowManagePort
	workflowStepTestPort    WorkflowStepTestPort
	workflowPlanPreviewPort WorkflowPlanPreviewPort
	workflowWave25Port      WorkflowWave25Port
	subscriptionPort    SubscriptionPort
	subRouteTestPort    SubscriptionRouteTestPort
	probeHubPort        ProbeHubPort
	directNICPort       DirectNICPort
	sftpChmodPort       SFTPChmodPort
	terminalSnippetPort TerminalSnippetPort
	updaterPort        UpdaterPort
	connectors         *ConnectorRuntime
	renameSessionFn func(ctx context.Context, sessionID, title, source string) (SessionDTO, error)
	hasSessionGrant func(sessionID, hostID string) bool
	listLog         func(category, query string, limit int) []LogEntryView
	emitFn             func(event string, data any)
}

func NewCapabilityRegistry(
	st *store.Store,
	v *vault.Vault,
	cfg *config.Manager,
	sshPort SSHPort,
	listLog func(category, query string, limit int) []LogEntryView,
	emitFn func(event string, data any),
) *CapabilityRegistry {
	return &CapabilityRegistry{
		store:      st,
		vault:      v,
		cfg:        cfg,
		sshPort:    sshPort,
		connectors: NewConnectorRuntime(),
		listLog:    listLog,
		emitFn:     emitFn,
	}
}

func (r *CapabilityRegistry) ListCapabilities(cfg config.Settings) []CapabilityMeta {
	caps := cfg.Agent.Capabilities
	return []CapabilityMeta{
		{Key: "uiNav", ToolNames: []string{"ui_nav"}, Enabled: caps.UINav, RiskTier: "low", ManualOnly: true},
		{Key: "settingsPatch", ToolNames: []string{"settings_patch"}, Enabled: caps.SettingsPatch, RiskTier: "tiered", ManualOnly: true},
		{Key: "vpsRead", ToolNames: []string{"vps_facts_read", "probe_doh", "probe_telemetry_read", "vps_direct_nic_probe"}, Enabled: caps.VPSRead, RiskTier: "read-only", ManualOnly: true},
		{Key: "vpsManage", ToolNames: []string{"vps_create_host", "vps_update_host", "vps_rotate_credential", "probe_hub_manage", "terminal_snippet_manage"}, Enabled: caps.VPSManage, RiskTier: "medium", ManualOnly: true},
		{Key: "vaultInput", ToolNames: []string{"vault_request_secret"}, Enabled: caps.VaultInput, RiskTier: "low", ManualOnly: true},
		{Key: "logSearch", ToolNames: []string{"logs_search"}, Enabled: caps.LogSearch, RiskTier: "read-only", ManualOnly: true},
		{Key: "workflowEdit", ToolNames: []string{"workflow_draft", "workflow_save", "workflow_update", "workflow_distill_from_chat", "workflow_preview_plan", "custom_node_list", "custom_node_save", "custom_node_manage"}, Enabled: caps.WorkflowEdit, RiskTier: "medium", ManualOnly: true},
		{Key: "workflowDispatch", ToolNames: []string{"workflow_list", "workflow_run", "workflow_test_step", "multihost_exec"}, Enabled: caps.WorkflowDispatch, RiskTier: "high", ManualOnly: true},
		{Key: "sshExec", ToolNames: []string{"ssh_exec"}, Enabled: caps.SSHExec, RiskTier: "high", ManualOnly: true},
		{Key: "sftpTransfer", ToolNames: []string{"sftp_read", "sftp_write", "sftp_chmod"}, Enabled: caps.SFTPTransfer, RiskTier: "high", ManualOnly: true},
		{Key: "apiConnectors", ToolNames: []string{"doc_fetch", "connector_register", "connector_http_call", "connector_save_skill", "connector_update_endpoints"}, Enabled: caps.APIConnectors, RiskTier: "high", ManualOnly: true},
		{Key: "subscriptionRead", ToolNames: []string{"sub_overview_read", "sub_preview_compile", "sub_route_test"}, Enabled: caps.SubscriptionRead, RiskTier: "read-only", ManualOnly: true},
		{Key: "subscriptionManage", ToolNames: []string{"sub_source_manage", "sub_node_manage", "sub_routing_save", "sub_profile_publish"}, Enabled: caps.SubscriptionManage, RiskTier: "high", ManualOnly: true},
	}
}

// ToolDefinitions returns ONLY tools whose capability switches are currently enabled.
func (r *CapabilityRegistry) ToolDefinitions(cfg config.Settings) []LLMToolDef {
	caps := cfg.Agent.Capabilities
	var defs []LLMToolDef

	if caps.UINav {
		defs = append(defs, LLMToolDef{
			Name:        "ui_nav",
			Description: "Navigate or filter RouteHelm UI panels without modifying persisted state. Supports routes: hosts (tab: overview|ssh|sftp|logs), workflows (tab: hub|canvas|replay), subscriptions (tab: nodes|sources|routing|publish), settings (tab: appearance|agent|connectors|vault|probeHub|general).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"route":      map[string]any{"type": "string", "enum": []string{"hosts", "workflows", "subscriptions", "settings"}},
					"hostId":     map[string]any{"type": "string"},
					"workflowId": map[string]any{"type": "string"},
					"tab":        map[string]any{"type": "string"},
				},
			},
		})
	}
	if caps.SettingsPatch {
		defs = append(defs, LLMToolDef{
			Name:        "settings_patch",
			Description: "Propose changes to RouteHelm settings.json (high-risk paths require HITL approval; agent.capabilities.* is manual-only)",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ops": map[string]any{"type": "array"},
				},
				"required": []string{"ops"},
			},
		})
	}
	if caps.VPSRead {
		defs = append(defs,
			LLMToolDef{
				Name:        "vps_facts_read",
				Description: "Read zero-write HostFacts, RTT, unlock status, and host logs for one or all VPS hosts",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId": map[string]any{"type": "string"},
						"probe":  map[string]any{"type": "boolean"},
					},
				},
			},
			LLMToolDef{
				Name:        "probe_doh",
				Description: "Run read-only DNS-over-HTTPS / network latency check on a host",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId": map[string]any{"type": "string"},
					},
				},
			},
		)
	}
	if caps.VPSManage {
		defs = append(defs,
			LLMToolDef{
				Name:        "vps_create_host",
				Description: "Create a new VPS host record in RouteHelm. Prefer omitting secret so RouteHelm pauses the turn with a blocking inline zero-trust Vault input card right in chat; if user already pasted a password/key or provider snippet, pass secret/rawText to encrypt directly into Vault.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"rawText":     map[string]any{"type": "string"},
						"name":        map[string]any{"type": "string"},
						"host":        map[string]any{"type": "string"},
						"port":        map[string]any{"type": "integer"},
						"username":    map[string]any{"type": "string"},
						"role":        map[string]any{"type": "string"},
						"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"provider":    map[string]any{"type": "string"},
						"region":      map[string]any{"type": "string"},
						"expireDate":  map[string]any{"type": "string"},
						"monthlyBwGb": map[string]any{"type": "number"},
						"networkMode":    map[string]any{"type": "string"},
						"portRange":      map[string]any{"type": "string"},
						"internalIp":     map[string]any{"type": "string"},
						"sshRouteMode":   map[string]any{"type": "string", "enum": []string{"system", "proxy", "jump", "direct_nic"}},
						"sshProxyUrl":    map[string]any{"type": "string"},
						"sshJumpHostId":  map[string]any{"type": "string"},
						"sshBindNic":     map[string]any{"type": "string"},
						"sshRouteConfig": map[string]any{"type": "object", "description": "Optional nested SSH route settings { proxyUrl, proxySecretRef, jumpHostId, bindNic, consoleUrl, consoleNote }"},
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
			LLMToolDef{
				Name:        "vps_update_host",
				Description: "Update metadata, mutedAutoTags (mute/unmute 6-dim automatic host tags without touching manual tags), and SSH route settings of an existing host record (name, host, port, username, role, tags, mutedAutoTags, provider, region, expireDate, monthlyBwGb, networkMode, portRange, internalIp, sshRouteMode, sshRouteConfig, sshProxyUrl, sshJumpHostId, sshBindNic, consoleUrl, consoleNote, notes). Set rotateCredential=true to open the blocking inline Vault credential update card.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId":           map[string]any{"type": "string"},
						"name":             map[string]any{"type": "string"},
						"host":             map[string]any{"type": "string"},
						"port":             map[string]any{"type": "integer"},
						"username":         map[string]any{"type": "string"},
						"role":             map[string]any{"type": "string"},
						"tags":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Manual user tags only (never overwrites automatic tags)"},
						"mutedAutoTags":    map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"net_env", "ip_type", "ip_risk", "unlock", "speed", "probe"}}, "description": "Optional list of automatic tag dimensions to mute on this host (pass [] to restore all auto tags; never modifies manual tags)"},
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
						"sshRouteConfig":   map[string]any{"type": "object", "description": "Optional nested SSH route settings { proxyUrl, proxySecretRef, jumpHostId, bindNic, consoleUrl, consoleNote }"},
						"consoleUrl":       map[string]any{"type": "string"},
						"consoleNote":      map[string]any{"type": "string"},
						"notes":            map[string]any{"type": "string"},
						"rotateCredential": map[string]any{"type": "boolean"},
					},
					"required": []string{"hostId"},
				},
			},
		)
	}
	if caps.VPSManage && caps.VaultInput {
		defs = append(defs, LLMToolDef{
			Name:        "vps_rotate_credential",
			Description: "Rotate or update the SSH password/private key of an existing VPS host via a blocking inline zero-trust Vault input card (model never sees plaintext credentials).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"hostId": map[string]any{"type": "string"},
				},
				"required": []string{"hostId"},
			},
		})
	}
	if caps.VaultInput {
		defs = append(defs, LLMToolDef{
			Name:        "vault_request_secret",
			Description: "Request ANY sensitive credential (API key, SSH password/key, proxy token, subscription URL, Cloudflare/ProbeHub token, or generic secret) from the user via a blocking inline masked Vault card in chat. Returns only an opaque vault:// handle once encrypted.",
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
		})
	}
	if caps.LogSearch {
		defs = append(defs, LLMToolDef{
			Name:        "logs_search",
			Description: "Search redacted RouteHelm runtime logs and host logs",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"hostId": map[string]any{"type": "string"},
					"query":  map[string]any{"type": "string"},
					"limit":  map[string]any{"type": "integer"},
				},
			},
		})
	}
	if caps.WorkflowEdit || caps.WorkflowDispatch {
		defs = append(defs, LLMToolDef{
			Name:        "custom_node_list",
			Description: "Read-only list of official preset custom nodes and user/agent custom nodes in the Step Library (including their inputs, script source kind, and declared outputs)",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		})
	}
	if caps.WorkflowEdit {
		defs = append(defs,
			LLMToolDef{
				Name:        "workflow_draft",
				Description: "Create or update an unsaved transparent playbook hot-preview draft. Bind real managed host IDs via targetHostIds (workflow default) and optional per-step node.hostId (empty inherits targetHostIds; avoid {{inputs.targetHostId}} placeholders). Each node also supports self-contained inlineDef (strictly zero plaintext secrets — use vault:// handles) and optional section phase grouping.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workflowId":    map[string]any{"type": "string"},
						"summary":       map[string]any{"type": "string"},
						"targetHostIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Real managed host IDs bound to this playbook"},
						"nodes":         map[string]any{"type": "array", "description": "Playbook nodes (each may include id, type, label, hostId?, section?, config?, customNodeId?, inlineDef?)"},
						"edges":         map[string]any{"type": "array"},
					},
				},
			},
			LLMToolDef{
				Name:        "custom_node_save",
				Description: "Author and save a reusable Custom Node definition into ~/.routehelm/nodes/<id>.json (write/local/file/bundle/remote nodes require mandatory human approval before saving; never embed plaintext secrets — use vault:// handles in envMap/inputs)",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":            map[string]any{"type": "string", "description": "Safe slug ID such as custom.my-check"},
						"name":          map[string]any{"type": "string"},
						"nameEn":        map[string]any{"type": "string"},
						"description":   map[string]any{"type": "string"},
						"descriptionEn": map[string]any{"type": "string"},
						"category":      map[string]any{"type": "string", "enum": []string{"trigger", "remote", "local", "logic", "ai", "output", "custom"}},
						"riskLevel":     map[string]any{"type": "string", "enum": []string{"read_only", "write_confirm", "local_confirm"}},
						"defaultTarget": map[string]any{"type": "string", "enum": []string{"host", "local", "connector", "ai", "memory"}},
						"inputs":        map[string]any{"type": "array"},
						"runner":        map[string]any{"type": "object"},
						"outputs":       map[string]any{"type": "array"},
					},
					"required": []string{"name", "runner"},
				},
			},
		)
	}
	if caps.WorkflowDispatch {
		defs = append(defs,
			LLMToolDef{
				Name:        "workflow_list",
				Description: "Read-only list of saved workflows and official templates with their inputsSchema and target hosts",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			LLMToolDef{
				Name:        "workflow_run",
				Description: "Run a saved workflow by workflowId (with optional inputs matching inputsSchema, optional hostIds override, and optional skipProbeIfUnready=true to explicitly skip Step 5 probe installation and tag 待装探针 when Probe Hub is unready). Trusted versions and read-only workflows auto-execute with zero popups and return a compact result summary with runId and any preFlightChecks diagnostics; untrusted write workflows return trustRequired=true + trustOverview (including preFlightChecks & probeHubUnready) for one-time user trust confirmation.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workflowId":         map[string]any{"type": "string"},
						"inputs":             map[string]any{"type": "object"},
						"hostIds":            map[string]any{"type": "array"},
						"strategy":           map[string]any{"type": "string"},
						"failPolicy":         map[string]any{"type": "string"},
						"skipProbeIfUnready": map[string]any{"type": "boolean", "description": "When true, explicitly skips Step 5 probe installation and tags 待装探针 if Probe Hub is not configured"},
					},
					"required": []string{"workflowId"},
				},
			},
		)
		if caps.SSHExec {
			defs = append(defs,
				LLMToolDef{
					Name:        "multihost_exec",
					Description: "Propose a multi-host execution plan (parallel/serial/canary) gated by HITL approval",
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
			)
		}
	}
	if caps.SSHExec {
		defs = append(defs, LLMToolDef{
			Name:        "ssh_exec",
			Description: "Propose executing an SSH command on one or more VPS hosts (always requires human HITL approval)",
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
		})
	}
	if caps.SFTPTransfer {
		defs = append(defs,
			LLMToolDef{
				Name:        "sftp_read",
				Description: "Read a remote text file over SFTP (scrubbed)",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"hostId":     map[string]any{"type": "string"},
						"remotePath": map[string]any{"type": "string"},
					},
					"required": []string{"hostId", "remotePath"},
				},
			},
			LLMToolDef{
				Name:        "sftp_write",
				Description: "Propose writing a remote file over SFTP with .bak backup (requires HITL approval)",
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
		)
	}

	if caps.APIConnectors {
		endpointItemSchema := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"method":       map[string]any{"type": "string", "enum": []string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE"}},
				"path":         map[string]any{"type": "string", "description": "Relative API path such as /v1/vms"},
				"summary":      map[string]any{"type": "string", "description": "Concise 1-line summary"},
				"paramsHint":   map[string]any{"type": "string", "description": "Key query/body parameters hint"},
				"responseHint": map[string]any{"type": "string", "description": "Key response fields hint"},
			},
			"required": []string{"method", "path"},
		}
		defs = append(defs,
			LLMToolDef{
				Name:        "doc_fetch",
				Description: "Read-only SSRF-safe external API documentation fetcher with Swagger ?url= unwrap, persistent 24h disk cache, keyword/section search, and offset/limit slicing. Do NOT call again for an already-registered connector whose endpoints/playbook are already provided in context unless forceRefresh=true is requested or an endpoint returned 404/schema mismatch.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"url":          map[string]any{"type": "string", "description": "HTTP(S) documentation or Swagger UI URL"},
						"query":        map[string]any{"type": "string", "description": "Optional keyword/path/tag search query for large OpenAPI docs"},
						"section":      map[string]any{"type": "string", "description": "Optional section or path filter"},
						"offset":       map[string]any{"type": "integer", "description": "Character offset for pagination"},
						"limit":        map[string]any{"type": "integer", "description": "Max characters to return (default 12000, max 32000)"},
						"forceRefresh": map[string]any{"type": "boolean", "description": "Bypass local disk/RAM cache and re-fetch from remote URL"},
					},
					"required": []string{"url"},
				},
			},
			LLMToolDef{
				Name:        "connector_register",
				Description: "Register a domain-locked external API connector (Learn Once: pass docUrl, learned key endpoints, and optional concise playbook Markdown so future sessions reuse endpoints directly without re-fetching docs). Requires HITL approval for allowedHosts whitelist, followed by inline local Vault capture for the API key.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":              map[string]any{"type": "string", "description": "Optional lowercase slug id (e.g. narwhal-cloud)"},
						"name":            map[string]any{"type": "string"},
						"baseUrl":         map[string]any{"type": "string"},
						"allowedHosts":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"authType":        map[string]any{"type": "string", "enum": []string{"bearer", "header", "query", "basic", "custom", "none"}},
						"authDescription": map[string]any{"type": "string"},
						"defaultHeaders":  map[string]any{"type": "object"},
						"secretPaths":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"docUrl":          map[string]any{"type": "string", "description": "Source API documentation / OpenAPI URL"},
						"playbookSkill":   map[string]any{"type": "string", "description": "Optional skill slug to bind (defaults to connector id when playbook is supplied)"},
						"playbook":        map[string]any{"type": "string", "description": "Optional concise Markdown playbook saved & auto-linked on approval (zero plaintext secrets)"},
						"endpoints":       map[string]any{"type": "array", "items": endpointItemSchema, "description": "Structured list of key API endpoints learned from the docs (max 64)"},
						"requiresSecret":  map[string]any{"type": "boolean"},
						"secretRef":       map[string]any{"type": "string"},
						"notes":           map[string]any{"type": "string"},
					},
					"required": []string{"name", "baseUrl", "allowedHosts"},
				},
			},
			LLMToolDef{
				Name:        "connector_http_call",
				Description: "Call a registered domain-locked external API connector. Use {{vault://connector/<id>}} for auth injection. GET/HEAD/OPTIONS auto-run; POST/PUT/PATCH/DELETE require HITL approval. Sensitive JSON response fields are automatically intercepted into vault://ephemeral/<uuid>.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"connectorId": map[string]any{"type": "string"},
						"method":      map[string]any{"type": "string", "enum": []string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE"}},
						"path":        map[string]any{"type": "string"},
						"query":       map[string]any{"type": "object"},
						"headers":     map[string]any{"type": "object"},
						"body":        map[string]any{"description": "Optional JSON object/array or raw string body"},
					},
					"required": []string{"connectorId", "method", "path"},
				},
			},
			LLMToolDef{
				Name:        "connector_save_skill",
				Description: "Save a reusable provider playbook Markdown skill to ~/.routehelm/skills/<slug>/SKILL.md (requires mandatory HITL approval; never include plaintext secrets). Pass optional connectorId to automatically link playbookSkill on the registered connector.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"slug":        map[string]any{"type": "string", "description": "Lowercase slug ^[a-z0-9][a-z0-9_-]{1,48}$"},
						"title":       map[string]any{"type": "string"},
						"description": map[string]any{"type": "string"},
						"content":     map[string]any{"type": "string"},
						"connectorId": map[string]any{"type": "string", "description": "Optional registered connector id to bind playbookSkill automatically"},
					},
					"required": []string{"slug", "title", "description", "content"},
				},
			},
			LLMToolDef{
				Name:        "connector_update_endpoints",
				Description: "Low-risk metadata update on an ALREADY-registered connector: incrementally record newly learned endpoints, docUrl, or playbookSkill without modifying allowedHosts or Vault secrets (no HITL required).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"connectorId":   map[string]any{"type": "string", "description": "Existing registered connector id"},
						"docUrl":        map[string]any{"type": "string", "description": "Optional source documentation URL"},
						"playbookSkill": map[string]any{"type": "string", "description": "Optional skill slug to link"},
						"replace":       map[string]any{"type": "boolean", "description": "Replace existing endpoints list when true; merge by METHOD+path when false/omitted"},
						"endpoints":     map[string]any{"type": "array", "items": endpointItemSchema, "description": "Structured API endpoints to save (max 64 total)"},
					},
					"required": []string{"connectorId"},
				},
			},
		)
	}

	defs = r.appendWave21ToolDefs(defs, caps)
	defs = r.appendWave22ToolDefs(defs, caps)
	defs = r.appendWave23ToolDefs(defs, caps)
	defs = r.appendWave24ToolDefs(defs, caps)
	defs = r.appendWave25ToolDefs(defs, caps)

	defs = append(defs,
		LLMToolDef{
			Name:        "read_skill",
			Description: "Read the full Markdown playbook (SKILL.md) of a built-in or user-saved operational skill by slug (read-only, always enabled).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug": map[string]any{
						"type":        "string",
						"description": "Skill slug identifier (e.g. from the available skills index in the system prompt). Omit or pass empty to list available skill slugs.",
					},
				},
			},
		},
		LLMToolDef{
			Name:        "updater_check",
			Description: "Read-only check for RouteHelm updates, release channel, version, and changelog (never downloads or restarts)",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		LLMToolDef{
			Name:        "session_rename",
			Description: "Rename the active RouteHelm Agent conversation title to a concise topic summary (always enabled, no approval required).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title": map[string]any{
						"type":        "string",
						"description": "Concise conversation title (plain text, max 80 characters, matching the conversation language).",
					},
				},
				"required": []string{"title"},
			},
		},
	)

	return defs
}

func canonicalToolName(raw string) string {
	n := strings.ToLower(strings.TrimSpace(raw))
	n = strings.ReplaceAll(n, ".", "_")
	switch n {
	case "read_logs", "logs_tail_redacted":
		return "logs_search"
	case "workflow_run":
		return "workflow_run"
	case "vps_facts_read":
		return "vps_facts_read"
	default:
		return n
	}
}

type toolExecOutcome struct {
	Result        any
	ReadOnly      bool
	PendingHITL   *HITLState
	ApprovalPart  *UIMessagePart
	PendingSecret *SecretPromptState
	SecretPart    *UIMessagePart
	DurationMs    int64
}

func (r *CapabilityRegistry) ExecuteTool(
	ctx context.Context,
	sessionID, runID string,
	defaultHostIDs []string,
	tc LLMToolCall,
) (toolExecOutcome, error) {
	start := time.Now()
	cfg := r.cfg.Get()
	caps := cfg.Agent.Capabilities
	name := canonicalToolName(tc.Name)

	var args map[string]any
	if strings.TrimSpace(tc.Arguments) != "" {
		if err := json.Unmarshal([]byte(tc.Arguments), &args); err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: malformed tool JSON arguments: %w", err)
		}
	}
	if args == nil {
		args = map[string]any{}
	}

	switch name {
	case "vps_facts_read", "probe_doh":
		if !caps.VPSRead {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsRead)", ErrCapabilityDisabled)
		}
		hostID := stringArg(args, "hostId")
		if hostID == "" && len(defaultHostIDs) > 0 {
			hostID = defaultHostIDs[0]
		}
		if hostID != "" {
			h, err := r.store.GetHost(ctx, hostID)
			if err != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
			}
			var probeRes any
			if (boolArg(args, "probe") || name == "probe_doh") && r.sshPort != nil {
				pr, perr := r.sshPort.RunProbe(ctx, hostID)
				if perr == nil {
					probeRes = pr
					if refreshed, rerr := r.store.GetHost(ctx, hostID); rerr == nil && refreshed.ID != "" {
						h = refreshed
					}
				}
			}
			autoTagsView, mutedAutoTags := buildAgentAutoTagsView(h.AutoTagsJSON)
			out := map[string]any{
				"hostId":        h.ID,
				"name":          h.Name,
				"status":        h.Status,
				"lastRttMs":     h.LastRTTMs,
				"zeroWrite":     h.ZeroWrite,
				"tags":          parseManualTagsJSON(h.TagsJSON),
				"autoTags":      autoTagsView,
				"mutedAutoTags": mutedAutoTags,
				"facts":         json.RawMessage(nonEmptyJSON(h.FactsJSON)),
				"probe":         probeRes,
			}
			return toolExecOutcome{
				Result:     r.sanitizeAgentResult(out),
				ReadOnly:   true,
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		hosts, err := r.store.ListHosts(ctx)
		if err != nil {
			return toolExecOutcome{}, err
		}
		summaries := make([]map[string]any, 0, len(hosts))
		for _, h := range hosts {
			autoTagsView, mutedAutoTags := buildAgentAutoTagsView(h.AutoTagsJSON)
			summaries = append(summaries, map[string]any{
				"hostId":        h.ID,
				"name":          h.Name,
				"status":        h.Status,
				"lastRttMs":     h.LastRTTMs,
				"zeroWrite":     h.ZeroWrite,
				"tags":          parseManualTagsJSON(h.TagsJSON),
				"autoTags":      autoTagsView,
				"mutedAutoTags": mutedAutoTags,
			})
		}
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(map[string]any{"hosts": summaries}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "vps_create_host":
		if !caps.VPSManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsManage)", ErrCapabilityDisabled)
		}
		return r.execVPSCreateHost(ctx, sessionID, runID, tc.ID, name, caps, args, start)

	case "vps_update_host":
		if !caps.VPSManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsManage)", ErrCapabilityDisabled)
		}
		return r.execVPSUpdateHost(ctx, sessionID, runID, tc.ID, name, defaultHostIDs, caps, args, start)

	case "vps_rotate_credential":
		if !caps.VPSManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsManage)", ErrCapabilityDisabled)
		}
		if !caps.VaultInput {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
		}
		return r.execVPSRotateCredential(ctx, sessionID, runID, tc.ID, name, defaultHostIDs, args, start)

	case "vault_request_secret":
		if !caps.VaultInput {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
		}
		return r.execVaultRequestSecret(ctx, sessionID, runID, tc.ID, name, args, start)

	case "logs_search":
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

	case "ui_nav":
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

	case "probe_telemetry_read":
		if !caps.VPSRead {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsRead)", ErrCapabilityDisabled)
		}
		return r.execProbeTelemetryRead(ctx, defaultHostIDs, args, start)

	case "vps_direct_nic_probe":
		if !caps.VPSRead {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsRead)", ErrCapabilityDisabled)
		}
		return r.execVPSDirectNICProbe(ctx, defaultHostIDs, args, start)

	case "probe_hub_manage":
		if !caps.VPSManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsManage)", ErrCapabilityDisabled)
		}
		return r.execProbeHubManage(ctx, sessionID, runID, args, start)

	case "sub_overview_read":
		if !caps.SubscriptionRead {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionRead)", ErrCapabilityDisabled)
		}
		return r.execSubOverviewRead(ctx, start)

	case "sub_preview_compile":
		if !caps.SubscriptionRead {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionRead)", ErrCapabilityDisabled)
		}
		return r.execSubPreviewCompile(ctx, args, start)

	case "sub_route_test":
		if !caps.SubscriptionRead {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionRead)", ErrCapabilityDisabled)
		}
		return r.execSubRouteTest(ctx, args, start)

	case "terminal_snippet_manage":
		if !caps.VPSManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsManage)", ErrCapabilityDisabled)
		}
		return r.execTerminalSnippetManage(ctx, sessionID, runID, args, start)

	case "sftp_chmod":
		if !caps.SFTPTransfer {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sftpTransfer)", ErrCapabilityDisabled)
		}
		return r.execSFTPChmod(ctx, sessionID, runID, defaultHostIDs, args, start)

	case "sub_source_manage":
		if !caps.SubscriptionManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionManage)", ErrCapabilityDisabled)
		}
		return r.execSubSourceManage(ctx, sessionID, runID, args, start)

	case "sub_node_manage":
		if !caps.SubscriptionManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionManage)", ErrCapabilityDisabled)
		}
		return r.execSubNodeManage(ctx, sessionID, runID, args, start)

	case "sub_routing_save":
		if !caps.SubscriptionManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionManage)", ErrCapabilityDisabled)
		}
		return r.execSubRoutingSave(ctx, sessionID, runID, args, start)

	case "sub_profile_publish":
		if !caps.SubscriptionManage {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionManage)", ErrCapabilityDisabled)
		}
		return r.execSubProfilePublish(ctx, sessionID, runID, args, start)

	case "workflow_save":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		return r.execWorkflowSave(ctx, sessionID, runID, args, start)

	case "custom_node_manage":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		return r.execCustomNodeManage(ctx, sessionID, runID, args, start)

	case "workflow_draft":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		if verr := validateRunbookNodesInDefinition(r.scrubText, args); verr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
		}
		if herr := validateWorkflowHostBindings(ctx, r.store, r.scrubText, args, true); herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, herr
		}
		draft, _ := r.scrubAny(args).(map[string]any)
		if draft == nil {
			draft = map[string]any{}
		}
		valid := true
		var issues []string
		if r.workflowPort != nil {
			vOK, vIssues, vErr := r.workflowPort.ValidateDraft(draft)
			valid = vOK
			issues = vIssues
			if vErr != nil && len(issues) == 0 {
				issues = append(issues, vErr.Error())
			}
			draft["valid"] = valid
			if len(issues) > 0 {
				draft["validationIssues"] = issues
			}
		}
		if r.emitFn != nil {
			r.emitFn("workflow:draft_preview", draft)
		}
		return toolExecOutcome{
			Result:     map[string]any{"ok": true, "hotPreview": true, "valid": valid, "issues": issues, "draft": draft},
			ReadOnly:   false,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "workflow_preview_plan":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		return r.execWorkflowPreviewPlan(ctx, args, start)

	case "workflow_update":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		return r.execWorkflowUpdate(ctx, args, start)

	case "workflow_distill_from_chat":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		return r.execWorkflowDistillFromChat(ctx, sessionID, args, start)

	case "workflow_test_step":
		if !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
		}
		return r.execWorkflowTestStep(ctx, sessionID, runID, defaultHostIDs, args, start)

	case "custom_node_list":
		if !caps.WorkflowEdit && !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		if r.workflowPort == nil {
			return toolExecOutcome{}, errors.New("workflow manager unavailable")
		}
		items, err := r.workflowPort.ListCustomNodesSummary(ctx)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
		}
		return toolExecOutcome{
			Result:     map[string]any{"customNodes": r.scrubAny(items), "count": len(items)},
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "custom_node_save":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		if r.workflowPort == nil {
			return toolExecOutcome{}, errors.New("workflow manager unavailable")
		}
		nodeDef, _ := r.scrubAny(args).(map[string]any)
		if nodeDef == nil {
			return toolExecOutcome{}, errors.New("INVALID_ARGS: custom_node_save requires a custom node definition object")
		}
		nodeDef["origin"] = "agent"
		nodeName := strings.TrimSpace(stringArg(nodeDef, "name"))
		if nodeName == "" {
			return toolExecOutcome{}, errors.New("INVALID_ARGS: custom_node_save requires name")
		}
		riskLevel := strings.ToLower(strings.TrimSpace(stringArg(nodeDef, "riskLevel")))
		runnerMap, _ := nodeDef["runner"].(map[string]any)
		runnerKind := strings.ToLower(strings.TrimSpace(stringArg(runnerMap, "kind")))
		if runnerKind == "" {
			runnerKind = "script_remote"
		}
		sourceMap, _ := runnerMap["source"].(map[string]any)
		sourceKind := strings.ToLower(strings.TrimSpace(stringArg(sourceMap, "kind")))
		httpMethod := strings.ToUpper(strings.TrimSpace(stringArg(runnerMap, "httpMethod")))
		if httpMethod == "" {
			httpMethod = "GET"
		}
		nodeID := strings.TrimSpace(stringArg(nodeDef, "id"))
		if strings.HasPrefix(strings.ToLower(nodeID), "official.") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: agent cannot overwrite official preset custom node %q", nodeID)
		}

		// Write, local, file, bundle, remote URL, SFTP write, subflow, or mutating HTTP custom nodes
		// MUST pass HITL approval before registration regardless of claimed riskLevel!
		needsHITL := riskLevel != "read_only" ||
			runnerKind == "script_local" ||
			runnerKind == "sftp_render" ||
			runnerKind == "subflow" ||
			(runnerKind == "connector_http" && httpMethod != "GET" && httpMethod != "HEAD" && httpMethod != "OPTIONS") ||
			sourceKind == "local_file" ||
			sourceKind == "local_bundle" ||
			sourceKind == "remote_url"
		if !needsHITL {
			saved, serr := r.workflowPort.SaveAgentCustomNode(ctx, nodeDef)
			if serr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, serr
			}
			return toolExecOutcome{
				Result:     map[string]any{"status": "saved", "customNode": r.scrubAny(saved)},
				ReadOnly:   false,
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}

		approvalID := "hitl_" + uuid.NewString()[:12]
		summary := fmt.Sprintf("Save custom node %q (%s / %s)", nodeName, runnerKind, riskLevel)
		previewCmd := buildCustomNodeApprovalPreview(runnerKind, sourceKind, runnerMap, sourceMap)
		payloadBytes, _ := json.Marshal(map[string]any{
			"node":    nodeDef,
			"command": r.scrubText(previewCmd),
		})
		if _, err := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
			ID:          approvalID,
			SessionID:   sessionID,
			RunID:       runID,
			Kind:        "custom_node_save",
			Status:      "pending",
			Summary:     r.scrubText(summary),
			PayloadJSON: string(payloadBytes),
			ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
		}); err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
		}
		state := &HITLState{
			ApprovalID:          approvalID,
			RunID:               runID,
			SessionID:           sessionID,
			Kind:                "custom_node_save",
			Status:              "pending",
			Summary:             r.scrubText(summary),
			RiskTier:            RiskTierL2,
			CanGrantSessionHost: false,
			Command:             r.scrubText(previewCmd),
		}
		part := &UIMessagePart{
			Type:                "approval-request",
			ApprovalID:          approvalID,
			ApprovalKind:        "custom_node_save",
			Summary:             r.scrubText(summary),
			Command:             r.scrubText(previewCmd),
			Risk:                "high",
			RiskTier:            RiskTierL2,
			CanGrantSessionHost: false,
			ApprovalStatus:      "pending",
		}
		return toolExecOutcome{
			Result: r.scrubAny(map[string]any{
				"status":     "awaiting_approval",
				"approvalId": approvalID,
				"name":       nodeName,
				"runnerKind": runnerKind,
				"riskLevel":  riskLevel,
			}),
			PendingHITL:  state,
			ApprovalPart: part,
			DurationMs:   time.Since(start).Milliseconds(),
		}, nil

	case "settings_patch":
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

	case "workflow_list":
		if !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
		}
		if r.workflowPort == nil {
			return toolExecOutcome{}, errors.New("workflow manager unavailable")
		}
		items, err := r.workflowPort.ListWorkflowsSummary(ctx)
		if err != nil {
			return toolExecOutcome{}, err
		}
		return toolExecOutcome{
			ReadOnly:   true,
			Result:     map[string]any{"workflows": r.scrubAny(items), "count": len(items)},
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "ssh_exec", "multihost_exec", "workflow_run":
		if name == "ssh_exec" && !caps.SSHExec {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
		}
		if (name == "multihost_exec" || name == "workflow_run") && !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
		}
		workflowID := stringArg(args, "workflowId")
		command := r.scrubText(stringArg(args, "command"))
		if (name == "multihost_exec" || (name == "workflow_run" && workflowID == "" && command != "")) && !caps.SSHExec {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
		}
		if name == "workflow_run" && workflowID == "" && command == "" {
			return toolExecOutcome{}, errors.New("INVALID_ARGS: workflow_run requires workflowId or command")
		}
		if name == "workflow_run" && workflowID != "" {
			if w25 := r.resolveWorkflowWave25Port(); w25 != nil {
				return r.execTrustAwareWorkflowRun(ctx, w25, workflowID, args, cfg, start)
			}
		}
		if name != "workflow_run" && command == "" {
			return toolExecOutcome{}, errors.New("INVALID_ARGS: ssh_exec requires command")
		}
		if workflowID != "" && command == "" {
			command = fmt.Sprintf("workflow.run(%s)", workflowID)
		}
		hostIDs := stringSliceArg(args, "hostIds")
		if single := stringArg(args, "hostId"); single != "" && len(hostIDs) == 0 {
			hostIDs = []string{single}
		}
		if len(hostIDs) == 0 {
			hostIDs = append([]string(nil), defaultHostIDs...)
		}
		if len(hostIDs) == 0 && workflowID == "" {
			return toolExecOutcome{}, errors.New("INVALID_ARGS: no target hostId specified")
		}

		// Wave 25 D8: 3-tier risk classification (L0 read-only / L1 reversible / L2 high-risk)
		sshDecision := RiskDecision{Tier: RiskTierL2, Reason: "workflow_multihost"}
		if workflowID == "" {
			sshDecision = EvaluateSSHRisk(cfg.Agent.Autonomy, sessionID, hostIDs, command, r.hasSessionGrant)
			if sshDecision.AutoExecute && len(hostIDs) == 1 && r.sshPort != nil {
				execRes, eerr := r.sshPort.ExecCommand(ctx, hostIDs[0], command, ExecBridgeOpts{
					Timeout:        30 * time.Second,
					MaxOutputBytes: 64 * 1024,
					Mutating:       sshDecision.Tier != RiskTierL0,
				})
				if eerr != nil {
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(eerr.Error()))
				}
				return toolExecOutcome{
					Result: r.sanitizeAgentResult(map[string]any{
						"hostId":       hostIDs[0],
						"command":      r.scrubText(command),
						"exitCode":     execRes.ExitCode,
						"stdout":       r.scrubText(execRes.Stdout),
						"stderr":       r.scrubText(execRes.Stderr),
						"durationMs":   execRes.DurationMs,
						"truncated":    execRes.Truncated,
						"riskTier":     sshDecision.Tier,
						"autoExecuted": true,
					}),
					ReadOnly:   sshDecision.Tier == RiskTierL0,
					DurationMs: time.Since(start).Milliseconds(),
				}, nil
			}
		}

		mode := stringArg(args, "strategy")
		if mode == "" {
			mode = stringArg(args, "mode")
		}
		if mode == "" {
			if len(hostIDs) > 1 {
				mode = cfg.Workflow.DefaultMode
			} else {
				mode = "serial"
			}
		}
		failPolicy := stringArg(args, "failPolicy")
		if failPolicy == "" {
			failPolicy = cfg.Workflow.DefaultFailPolicy
		}

		kind := "ssh_exec"
		if len(hostIDs) > 1 || name == "multihost_exec" || name == "workflow_run" {
			kind = "workflow_multihost"
		}
		matrix := make([]MultiHostHostStatus, 0, len(hostIDs))
		for _, hid := range hostIDs {
			hName := hid
			if h, err := r.store.GetHost(ctx, hid); err == nil && h.Name != "" {
				hName = h.Name
			}
			matrix = append(matrix, MultiHostHostStatus{
				HostID:   hid,
				HostName: hName,
				Status:   "pending",
			})
		}

		approvalID := "hitl_" + uuid.NewString()[:12]
		summary := fmt.Sprintf("Run SSH command on %d host(s): %s", len(hostIDs), command)
		if workflowID != "" {
			summary = fmt.Sprintf("Run workflow %s (%s / %s) on %d host(s)", workflowID, mode, failPolicy, len(hostIDs))
		} else if kind == "workflow_multihost" {
			summary = fmt.Sprintf("Multi-host command (%s / %s) on %d host(s): %s", mode, failPolicy, len(hostIDs), command)
		}
		payloadObj := map[string]any{
			"command":             command,
			"workflowId":          workflowID,
			"sourceTool":          name,
			"hostIds":             hostIDs,
			"mode":                mode,
			"failPolicy":          failPolicy,
			"matrix":              matrix,
			"riskTier":            sshDecision.Tier,
			"canGrantSessionHost": sshDecision.CanGrantSessionHost,
		}
		if rawInputs, ok := args["inputs"].(map[string]any); ok && len(rawInputs) > 0 {
			inputsCopy := cloneAgentJSONMap(rawInputs)
			if boolArg(args, "skipProbeIfUnready") {
				inputsCopy["skipProbeIfUnready"] = true
			}
			payloadObj["inputs"] = inputsCopy
		} else if boolArg(args, "skipProbeIfUnready") {
			payloadObj["inputs"] = map[string]any{"skipProbeIfUnready": true}
		}
		payloadJSON, _ := json.Marshal(r.scrubAny(payloadObj))
		if _, herr := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
			ID:          approvalID,
			RunID:       runID,
			SessionID:   sessionID,
			Kind:        kind,
			Status:      "pending",
			Summary:     summary,
			PayloadJSON: string(payloadJSON),
			ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
		}); herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("persist %s HITL request: %w", kind, herr)
		}

		state := &HITLState{
			ApprovalID:          approvalID,
			RunID:               runID,
			SessionID:           sessionID,
			Kind:                kind,
			Status:              "pending",
			Summary:             summary,
			RiskTier:            sshDecision.Tier,
			CanGrantSessionHost: sshDecision.CanGrantSessionHost,
			Command:             command,
			HostIDs:             hostIDs,
			Mode:                mode,
			FailPolicy:          failPolicy,
			Matrix:              matrix,
		}
		part := &UIMessagePart{
			Type:                "approval-request",
			ApprovalID:          approvalID,
			ApprovalKind:        kind,
			Summary:             summary,
			Risk:                "high",
			RiskTier:            sshDecision.Tier,
			CanGrantSessionHost: sshDecision.CanGrantSessionHost,
			ApprovalStatus:      "pending",
			Command:             command,
			HostIDs:             hostIDs,
			Mode:                mode,
			FailPolicy:          failPolicy,
			Matrix:              matrix,
		}
		return toolExecOutcome{
			Result:       map[string]any{"status": "pending_hitl", "approvalId": approvalID, "command": command},
			PendingHITL:  state,
			ApprovalPart: part,
			DurationMs:   time.Since(start).Milliseconds(),
		}, nil

	case "sftp_read":
		if !caps.SFTPTransfer {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sftpTransfer)", ErrCapabilityDisabled)
		}
		hostID := stringArg(args, "hostId")
		if hostID == "" && len(defaultHostIDs) > 0 {
			hostID = defaultHostIDs[0]
		}
		remotePath := stringArg(args, "remotePath")
		if hostID == "" || remotePath == "" {
			return toolExecOutcome{}, errors.New("INVALID_ARGS: sftp_read requires hostId and remotePath")
		}
		if IsSensitiveRemotePath(remotePath) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("SENSITIVE_PATH_BLOCKED: reading sensitive auth/credential path %q is forbidden via auto-read sftp_read", r.scrubText(remotePath))
		}
		prev, err := r.sshPort.ReadTextPreview(ctx, hostID, remotePath)
		if err != nil {
			return toolExecOutcome{}, err
		}
		prev.Path = r.scrubText(prev.Path)
		prev.Content = r.scrubText(prev.Content)
		return toolExecOutcome{
			Result:     prev,
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "sftp_write":
		if !caps.SFTPTransfer {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sftpTransfer)", ErrCapabilityDisabled)
		}
		hostID := stringArg(args, "hostId")
		if hostID == "" && len(defaultHostIDs) > 0 {
			hostID = defaultHostIDs[0]
		}
		remotePath := r.scrubText(stringArg(args, "remotePath"))
		content := r.scrubText(stringArg(args, "content"))
		if hostID == "" || remotePath == "" {
			return toolExecOutcome{}, errors.New("INVALID_ARGS: sftp_write requires hostId and remotePath")
		}

		// Wave 25 D8: L1 (reversible single-host .bak write) vs L2 (sensitive auth/credential path)
		sftpDecision := EvaluateSFTPWriteRisk(cfg.Agent.Autonomy, sessionID, hostID, remotePath, r.hasSessionGrant)
		if sftpDecision.AutoExecute && r.sshPort != nil {
			saveRes, serr := r.sshPort.SaveTextFile(ctx, hostID, remotePath, content, true)
			if serr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
			}
			return toolExecOutcome{
				Result: r.sanitizeAgentResult(map[string]any{
					"hostId":       hostID,
					"path":         r.scrubText(saveRes.Path),
					"backupPath":   r.scrubText(saveRes.BackupPath),
					"bytes":        saveRes.Bytes,
					"riskTier":     sftpDecision.Tier,
					"autoExecuted": true,
				}),
				ReadOnly:   false,
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}

		approvalID := "hitl_" + uuid.NewString()[:12]
		summary := fmt.Sprintf("Write remote file %s:%s (.bak backup enabled)", hostID, remotePath)
		payloadJSON, _ := json.Marshal(map[string]any{
			"hostIds":             []string{hostID},
			"remotePath":          remotePath,
			"content":             content,
			"riskTier":            sftpDecision.Tier,
			"canGrantSessionHost": sftpDecision.CanGrantSessionHost,
		})
		if _, herr := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
			ID:          approvalID,
			RunID:       runID,
			SessionID:   sessionID,
			Kind:        "sftp_transfer",
			Status:      "pending",
			Summary:     summary,
			PayloadJSON: string(payloadJSON),
			ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
		}); herr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("persist sftp_transfer HITL request: %w", herr)
		}
		state := &HITLState{
			ApprovalID:          approvalID,
			RunID:               runID,
			SessionID:           sessionID,
			Kind:                "sftp_transfer",
			Status:              "pending",
			Summary:             summary,
			RiskTier:            sftpDecision.Tier,
			CanGrantSessionHost: sftpDecision.CanGrantSessionHost,
			RemotePath:          remotePath,
			HostIDs:             []string{hostID},
		}
		part := &UIMessagePart{
			Type:                "approval-request",
			ApprovalID:          approvalID,
			ApprovalKind:        "sftp_transfer",
			Summary:             summary,
			Risk:                "high",
			RiskTier:            sftpDecision.Tier,
			CanGrantSessionHost: sftpDecision.CanGrantSessionHost,
			ApprovalStatus:      "pending",
			RemotePath:          remotePath,
			HostIDs:             []string{hostID},
		}
		return toolExecOutcome{
			Result:       map[string]any{"status": "pending_hitl", "approvalId": approvalID},
			PendingHITL:  state,
			ApprovalPart: part,
			DurationMs:   time.Since(start).Milliseconds(),
		}, nil

	case "doc_fetch":
		if !caps.APIConnectors {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (apiConnectors)", ErrCapabilityDisabled)
		}
		return r.execDocFetch(ctx, args, start)

	case "connector_register":
		if !caps.APIConnectors {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (apiConnectors)", ErrCapabilityDisabled)
		}
		return r.execConnectorRegister(ctx, sessionID, runID, args, start)

	case "connector_http_call":
		if !caps.APIConnectors {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (apiConnectors)", ErrCapabilityDisabled)
		}
		return r.execConnectorHTTPCall(ctx, sessionID, runID, args, start)

	case "connector_save_skill":
		if !caps.APIConnectors {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (apiConnectors)", ErrCapabilityDisabled)
		}
		return r.execConnectorSaveSkill(ctx, sessionID, runID, args, start)

	case "connector_update_endpoints":
		if !caps.APIConnectors {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (apiConnectors)", ErrCapabilityDisabled)
		}
		return r.execConnectorUpdateEndpoints(ctx, args, start)

	case "read_skill":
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

	case "updater_check":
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

	case "session_rename":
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

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("TOOL_NOT_FOUND: unknown tool %q", tc.Name)
	}
}

func (r *CapabilityRegistry) scrubText(s string) string {
	if r.vault != nil {
		return r.vault.ScrubText(s)
	}
	return s
}

func (r *CapabilityRegistry) scrubAny(v any) any {
	if r.vault != nil {
		return r.vault.ScrubAny(v)
	}
	return v
}

func parsePatchOps(args map[string]any) ([]config.PatchOp, error) {
	rawOps, ok := args["ops"]
	if !ok {
		// Support single {path, value} shorthand too
		if p := stringArg(args, "path"); p != "" {
			return []config.PatchOp{{Path: p, Value: args["value"]}}, nil
		}
		return nil, errors.New("INVALID_ARGS: settings_patch requires ops array")
	}
	b, err := json.Marshal(rawOps)
	if err != nil {
		return nil, fmt.Errorf("INVALID_ARGS: %w", err)
	}
	var ops []config.PatchOp
	if err := json.Unmarshal(b, &ops); err != nil || len(ops) == 0 {
		return nil, errors.New("INVALID_ARGS: settings_patch ops must be non-empty")
	}
	return ops, nil
}

func stringArg(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprintf("%v", v))
}

func boolArg(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	b, _ := v.(bool)
	return b
}

func intArg(m map[string]any, key string, def int) int {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return def
	}
}

func stringSliceArg(m map[string]any, key string) []string {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		if ss, ok2 := v.([]string); ok2 {
			return append([]string(nil), ss...)
		}
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s := strings.TrimSpace(fmt.Sprintf("%v", it)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func nonEmptyJSON(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return "{}"
	}
	return t
}

func floatArg(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return 0
	}
}

func (r *CapabilityRegistry) execVPSCreateHost(
	ctx context.Context,
	sessionID, runID, toolCallID, toolName string,
	caps config.AgentCapabilities,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	in := CreateHostInput{
		Port:        22,
		Username:    "root",
		Role:        "general",
		Tags:        []string{},
		NetworkMode: "public_ip",
		SkipProbe:   true,
	}

	// 1. Parse rawText first if provided, then overlay explicit fields.
	if rawText := stringArg(args, "rawText"); rawText != "" {
		parsed := probe.ParseMerchantEmail(rawText)
		if parsed.Name != "" {
			in.Name = parsed.Name
		}
		if parsed.Host != "" {
			in.Host = parsed.Host
		}
		if parsed.Port > 0 {
			in.Port = parsed.Port
		}
		if parsed.Username != "" {
			in.Username = parsed.Username
		}
		if parsed.Password != "" {
			in.Secret = parsed.Password
		} else if parsed.PrivateKey != "" {
			in.Secret = parsed.PrivateKey
			in.AuthKind = vault.KindSSHPrivateKey
		}
		if parsed.Passphrase != "" {
			in.Passphrase = parsed.Passphrase
		}
		if len(parsed.Tags) > 0 {
			in.Tags = append([]string(nil), parsed.Tags...)
			if parsed.Role != "" {
				in.Role = parsed.Role
			}
		}
		if parsed.Provider != "" {
			in.Provider = parsed.Provider
		}
		if parsed.Region != "" {
			in.Region = parsed.Region
		}
		if parsed.ExpireDate != "" {
			in.ExpireDate = parsed.ExpireDate
		}
		if parsed.MonthlyBwGB > 0 {
			in.MonthlyBwGB = parsed.MonthlyBwGB
		}
		if parsed.NetworkMode != "" {
			in.NetworkMode = parsed.NetworkMode
		}
		if parsed.PortRange != "" {
			in.PortRange = parsed.PortRange
		}
		if parsed.InternalIP != "" {
			in.InternalIP = parsed.InternalIP
		}
	}

	// 2. Overlay explicit arguments.
	if v := stringArg(args, "name"); v != "" {
		in.Name = v
	}
	if v := stringArg(args, "host"); v != "" {
		in.Host = v
	}
	if p := intArg(args, "port", 0); p > 0 {
		in.Port = p
	}
	if v := stringArg(args, "username"); v != "" {
		in.Username = v
	}
	if v := stringArg(args, "role"); v != "" {
		in.Role = v
	}
	if tags := stringSliceArg(args, "tags"); len(tags) > 0 {
		in.Tags = tags
	}
	if v := stringArg(args, "provider"); v != "" {
		in.Provider = v
	}
	if v := stringArg(args, "region"); v != "" {
		in.Region = v
	}
	if v := stringArg(args, "expireDate"); v != "" {
		if norm := probe.NormalizeExpireDate(v); norm != "" {
			in.ExpireDate = norm
		} else {
			in.ExpireDate = v
		}
	}
	if bw := floatArg(args, "monthlyBwGb"); bw > 0 {
		in.MonthlyBwGB = bw
	}
	if v := stringArg(args, "networkMode"); v != "" {
		in.NetworkMode = v
	}
	if v := stringArg(args, "portRange"); v != "" {
		in.PortRange = v
		if stringArg(args, "networkMode") == "" {
			in.NetworkMode = "nat"
		}
	}
	if v := stringArg(args, "internalIp"); v != "" {
		in.InternalIP = v
	}
	if v := stringArg(args, "notes"); v != "" {
		in.Notes = v
	}
	routeArgs, rerr := extractSSHRouteArgs(args)
	if rerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, rerr
	}
	if routeArgs.Provided {
		validatedMode, verr := r.validateSSHRouteWithStore(
			ctx,
			"",
			routeArgs.Mode,
			routeArgs.ProxyURL,
			routeArgs.JumpHostID,
			routeArgs.BindNIC,
			routeArgs.ConsoleURL,
		)
		if verr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
		}
		in.SSHRouteMode = validatedMode
		in.SSHProxyURL = routeArgs.ProxyURL
		in.SSHJumpHostID = routeArgs.JumpHostID
		in.SSHBindNIC = routeArgs.BindNIC
		in.ConsoleURL = routeArgs.ConsoleURL
		in.ConsoleNote = routeArgs.ConsoleNote
	}
	if v := stringArg(args, "authKind"); v != "" {
		in.AuthKind = v
	}
	if v := stringArg(args, "secret"); v != "" {
		in.Secret = v
	}
	if v := stringArg(args, "passphrase"); v != "" {
		in.Passphrase = v
	}
	if v := stringArg(args, "credRef"); v != "" {
		in.CredRef = v
	}

	if in.Port <= 0 {
		in.Port = 22
	}
	if strings.TrimSpace(in.Username) == "" {
		in.Username = "root"
	}
	if strings.TrimSpace(in.Role) == "" {
		in.Role = "general"
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	if strings.TrimSpace(in.NetworkMode) == "" {
		if in.PortRange != "" {
			in.NetworkMode = "nat"
		} else {
			in.NetworkMode = "public_ip"
		}
	}

	if strings.TrimSpace(in.Host) == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: host IP or hostname is required to create a VPS host record")
	}
	if err := probe.ValidateHostTarget(in.Host, in.Port); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: %w", err)
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = in.Host
	}

	// Never persist a redacted placeholder as a real credential; fall back to Path B inline Vault card instead.
	if strings.Contains(in.Secret, vault.RedactedPlaceholder) {
		in.Secret = ""
	}
	if strings.Contains(in.Passphrase, vault.RedactedPlaceholder) {
		in.Passphrase = ""
	}

	// Path B: No credential provided -> pause turn with blocking inline Vault secret-input card (requires vaultInput).
	if strings.TrimSpace(in.Secret) == "" && strings.TrimSpace(in.CredRef) == "" {
		if !caps.VaultInput {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
		}
		draft := &SecretPromptHostDraft{
			Name:          in.Name,
			Host:          in.Host,
			Port:          in.Port,
			Username:      in.Username,
			Role:          in.Role,
			Tags:          append([]string(nil), in.Tags...),
			Provider:      in.Provider,
			Region:        in.Region,
			ExpireDate:    in.ExpireDate,
			MonthlyBwGB:   in.MonthlyBwGB,
			NetworkMode:   in.NetworkMode,
			PortRange:     in.PortRange,
			InternalIP:    in.InternalIP,
			SSHRouteMode:  in.SSHRouteMode,
			SSHProxyURL:   in.SSHProxyURL,
			SSHJumpHostID: in.SSHJumpHostID,
			SSHBindNIC:    in.SSHBindNIC,
			ConsoleURL:    in.ConsoleURL,
			ConsoleNote:   in.ConsoleNote,
			Notes:         in.Notes,
		}
		return r.createPendingSecretPrompt(
			ctx,
			sessionID,
			runID,
			toolCallID,
			toolName,
			"host_create",
			in.Name,
			fmt.Sprintf("%s@%s:%d", in.Username, in.Host, in.Port),
			"vault://ssh/",
			true,
			draft,
			start,
		)
	}

	// Zero-trust ephemeral promotion: credRef="vault://ephemeral/<uuid>" decrypts strictly inside Go memory
	// and re-encrypts into a permanent vault://ssh/<new_id> handle before creating the host.
	promotedFromEphemeral := false
	sourceEphemeralRef := ""
	if vault.IsEphemeralVaultRef(strings.TrimSpace(in.CredRef)) {
		if r.vault == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("vault unavailable for ephemeral credential promotion")
		}
		sourceEphemeralRef = strings.TrimSpace(in.CredRef)
		meta, perr := r.vault.PromoteEphemeralToSSHForSession(ctx, sessionID, sourceEphemeralRef, in.Name+" SSH", in.Username)
		if perr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("promote ephemeral credential failed: %w", perr)
		}
		in.CredRef = meta.Ref
		in.Secret = ""
		in.Passphrase = ""
		promotedFromEphemeral = true
	}

	// Path A: Credential provided (secret or credRef) -> encrypt into Vault and create host record immediately.
	created, err := r.createHostDirect(ctx, in)
	// Wipe plaintext secret copies immediately.
	in.Secret = ""
	in.Passphrase = ""
	if err != nil {
		if promotedFromEphemeral && in.CredRef != "" && r.vault != nil {
			_ = r.vault.Delete(ctx, in.CredRef)
		}
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New(r.scrubText(err.Error()))
	}

	resultMap := map[string]any{
		"status":       "created",
		"hostId":       created.HostID,
		"name":         created.Name,
		"host":         created.Host,
		"port":         created.Port,
		"username":     created.Username,
		"credRef":      created.CredRef,
		"sshRouteMode": nonEmptyStr(created.SSHRouteMode, nonEmptyStr(in.SSHRouteMode, "system")),
		"vaultStored":  true,
	}
	if promotedFromEphemeral {
		resultMap["promotedFromEphemeral"] = true
		resultMap["sourceRef"] = sourceEphemeralRef
	}
	return toolExecOutcome{
		Result:     r.scrubAny(resultMap),
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execVPSUpdateHost(
	ctx context.Context,
	sessionID, runID, toolCallID, toolName string,
	defaultHostIDs []string,
	caps config.AgentCapabilities,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if boolArg(args, "rotateCredential") {
		if !caps.VaultInput {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
		}
		return r.execVPSRotateCredential(ctx, sessionID, runID, toolCallID, toolName, defaultHostIDs, args, start)
	}

	hostID := stringArg(args, "hostId")
	if hostID == "" {
		hostID = stringArg(args, "id")
	}
	if hostID == "" && len(defaultHostIDs) > 0 {
		hostID = defaultHostIDs[0]
	}
	if hostID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: hostId is required")
	}

	mutedDims, hasMutedAutoTags, merr := validateMutedAutoTagDims(args["mutedAutoTags"])
	if merr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, merr
	}

	// Support updating ONLY mutedAutoTags without touching manual tags or host metadata!
	if hasMutedAutoTags && !hasOtherHostUpdateFields(args) {
		if r.store == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("host store unavailable")
		}
		rec, serr := r.store.SetHostMutedAutoTags(ctx, hostID, mutedDims)
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
		}
		if r.emitFn != nil {
			r.emitFn("vps:updated", map[string]any{"action": "auto_tags_muted", "hostId": rec.ID})
		}
		autoTagsView, nextMuted := buildAgentAutoTagsView(rec.AutoTagsJSON)
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"status":        "updated",
				"hostId":        rec.ID,
				"name":          rec.Name,
				"host":          rec.Host,
				"port":          rec.Port,
				"username":      rec.Username,
				"credRef":       rec.CredRef,
				"sshRouteMode":  rec.SSHRouteMode,
				"tags":          parseManualTagsJSON(rec.TagsJSON),
				"autoTags":      autoTagsView,
				"mutedAutoTags": nextMuted,
			}),
			ReadOnly:   false,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	in := UpdateHostPortInput{
		ID:          hostID,
		Name:        stringArg(args, "name"),
		Host:        stringArg(args, "host"),
		Port:        intArg(args, "port", 0),
		Username:    stringArg(args, "username"),
		CredMode:    "keep",
		Role:        stringArg(args, "role"),
		Tags:        stringSliceArg(args, "tags"),
		Provider:    stringArg(args, "provider"),
		Region:      stringArg(args, "region"),
		ExpireDate:  stringArg(args, "expireDate"),
		MonthlyBwGB: floatArg(args, "monthlyBwGb"),
		NetworkMode: stringArg(args, "networkMode"),
		PortRange:   stringArg(args, "portRange"),
		InternalIP:  stringArg(args, "internalIp"),
	}
	if _, hasNotes := args["notes"]; hasNotes {
		in.Notes = stringArg(args, "notes")
		in.HasNotes = true
	}
	routeArgs, rerr := extractSSHRouteArgs(args)
	if rerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, rerr
	}
	if routeArgs.Provided {
		nextMode := routeArgs.Mode
		nextProxy := routeArgs.ProxyURL
		nextJump := routeArgs.JumpHostID
		nextNIC := routeArgs.BindNIC
		nextConsoleURL := routeArgs.ConsoleURL
		nextConsoleNote := routeArgs.ConsoleNote
		if r.store != nil {
			if cur, gerr := r.store.GetHost(ctx, hostID); gerr == nil {
				if nextMode == "" {
					nextMode = cur.SSHRouteMode
				}
				if nextProxy == "" && args["sshProxyUrl"] == nil && args["sshRouteConfig"] == nil {
					nextProxy = cur.SSHProxyURL
				}
				if nextJump == "" && args["sshJumpHostId"] == nil && args["sshRouteConfig"] == nil {
					nextJump = cur.SSHJumpHostID
				}
				if nextNIC == "" && args["sshBindNic"] == nil && args["sshRouteConfig"] == nil {
					nextNIC = cur.SSHBindNIC
				}
				if nextConsoleURL == "" && args["consoleUrl"] == nil && args["sshRouteConfig"] == nil {
					nextConsoleURL = cur.ConsoleURL
				}
				if nextConsoleNote == "" && args["consoleNote"] == nil && args["sshRouteConfig"] == nil {
					nextConsoleNote = cur.ConsoleNote
				}
			}
		}
		validatedMode, verr := r.validateSSHRouteWithStore(ctx, hostID, nextMode, nextProxy, nextJump, nextNIC, nextConsoleURL)
		if verr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
		}
		in.HasSSHRoute = true
		in.SSHRouteMode = validatedMode
		in.SSHProxyURL = nextProxy
		in.SSHJumpHostID = nextJump
		in.SSHBindNIC = nextNIC
		in.ConsoleURL = nextConsoleURL
		in.ConsoleNote = nextConsoleNote
	}
	if in.ExpireDate != "" {
		if norm := probe.NormalizeExpireDate(in.ExpireDate); norm != "" {
			in.ExpireDate = norm
		}
	}

	updated, err := r.updateHostDirect(ctx, in)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New(r.scrubText(err.Error()))
	}
	resMap := map[string]any{
		"status":       "updated",
		"hostId":       updated.HostID,
		"name":         updated.Name,
		"host":         updated.Host,
		"port":         updated.Port,
		"username":     updated.Username,
		"credRef":      updated.CredRef,
		"sshRouteMode": nonEmptyStr(updated.SSHRouteMode, in.SSHRouteMode),
	}
	if hasMutedAutoTags && r.store != nil {
		rec, serr := r.store.SetHostMutedAutoTags(ctx, updated.HostID, mutedDims)
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
		}
		if r.emitFn != nil {
			r.emitFn("vps:updated", map[string]any{"action": "auto_tags_muted", "hostId": rec.ID})
		}
		autoTagsView, nextMuted := buildAgentAutoTagsView(rec.AutoTagsJSON)
		resMap["tags"] = parseManualTagsJSON(rec.TagsJSON)
		resMap["autoTags"] = autoTagsView
		resMap["mutedAutoTags"] = nextMuted
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(resMap),
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execVPSRotateCredential(
	ctx context.Context,
	sessionID, runID, toolCallID, toolName string,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	hostID := stringArg(args, "hostId")
	if hostID == "" {
		hostID = stringArg(args, "id")
	}
	if hostID == "" && len(defaultHostIDs) > 0 {
		hostID = defaultHostIDs[0]
	}
	if hostID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: hostId is required to rotate host credential")
	}
	h, err := r.store.GetHost(ctx, hostID)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	draft := &SecretPromptHostDraft{
		HostID:   h.ID,
		HostName: h.Name,
		Name:     h.Name,
		Host:     h.Host,
		Port:     h.Port,
		Username: h.Username,
	}
	return r.createPendingSecretPrompt(
		ctx,
		sessionID,
		runID,
		toolCallID,
		toolName,
		"host_credential_update",
		h.Name,
		fmt.Sprintf("%s@%s:%d", h.Username, h.Host, h.Port),
		"vault://ssh/",
		true,
		draft,
		start,
	)
}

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

func (r *CapabilityRegistry) createHostDirect(ctx context.Context, in CreateHostInput) (CreateHostOutput, error) {
	if strings.TrimSpace(in.Secret) != "" {
		switch strings.ToLower(strings.TrimSpace(in.AuthKind)) {
		case "ssh_private_key", "private_key":
			in.AuthKind = vault.KindSSHPrivateKey
		case "password", "ssh_password":
			if strings.Contains(in.Secret, "-----BEGIN ") {
				in.AuthKind = vault.KindSSHPrivateKey
			} else {
				in.AuthKind = vault.KindSSHPassword
			}
		default:
			if strings.Contains(in.Secret, "-----BEGIN ") {
				in.AuthKind = vault.KindSSHPrivateKey
			} else {
				in.AuthKind = vault.KindSSHPassword
			}
		}
	}
	if r.hostCreator != nil {
		return r.hostCreator.CreateHost(ctx, in)
	}
	return r.createHostFallback(ctx, in)
}

func (r *CapabilityRegistry) updateHostDirect(ctx context.Context, in UpdateHostPortInput) (CreateHostOutput, error) {
	if r.hostCreator != nil {
		return r.hostCreator.UpdateHost(ctx, in)
	}
	return r.updateHostFallback(ctx, in)
}

func (r *CapabilityRegistry) updateHostFallback(ctx context.Context, in UpdateHostPortInput) (CreateHostOutput, error) {
	if r.store == nil || r.vault == nil {
		return CreateHostOutput{}, errors.New("host store or vault unavailable")
	}
	cur, err := r.store.GetHost(ctx, in.ID)
	if err != nil {
		return CreateHostOutput{}, err
	}
	origCur := cur
	oldCredRef := cur.CredRef

	// Validate host target fields BEFORE mutating Vault so invalid updates never leave orphan Vault entries.
	if strings.TrimSpace(in.Name) != "" {
		cur.Name = strings.TrimSpace(in.Name)
	}
	if strings.TrimSpace(in.Host) != "" {
		cur.Host = probe.CanonicalizeHost(in.Host)
	}
	if in.Port > 0 {
		cur.Port = in.Port
	}
	if err := probe.ValidateHostTarget(cur.Host, cur.Port); err != nil {
		return CreateHostOutput{}, err
	}
	checkExpire := cur.ExpireDate
	if in.ExpireDate != "" {
		checkExpire = strings.TrimSpace(in.ExpireDate)
	}
	checkBw := cur.MonthlyBwGB
	if in.MonthlyBwGB != 0 {
		checkBw = in.MonthlyBwGB
	}
	if err := probe.ValidateHostOptionalFields(checkExpire, checkBw); err != nil {
		return CreateHostOutput{}, err
	}
	if strings.TrimSpace(in.Username) != "" {
		cur.Username = strings.TrimSpace(in.Username)
	}

	newCredRef := oldCredRef
	createdNewVaultEntry := false
	mode := strings.ToLower(strings.TrimSpace(in.CredMode))
	switch mode {
	case "", "keep":
		if strings.TrimSpace(in.CredRef) != "" && strings.TrimSpace(in.CredRef) != oldCredRef {
			newCredRef = strings.TrimSpace(in.CredRef)
			if !vault.HasScopePrefix(newCredRef, vault.ScopeSSH) {
				return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: must be under vault://ssh/", newCredRef)
			}
			if _, _, rerr := r.vault.Resolve(ctx, newCredRef); rerr != nil {
				return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: %w", newCredRef, rerr)
			}
		}
	case "existing":
		newCredRef = strings.TrimSpace(in.CredRef)
		if newCredRef == "" {
			return CreateHostOutput{}, errors.New("credRef is required when credMode=existing")
		}
		if !vault.HasScopePrefix(newCredRef, vault.ScopeSSH) {
			return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: must be under vault://ssh/", newCredRef)
		}
		if _, _, rerr := r.vault.Resolve(ctx, newCredRef); rerr != nil {
			return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: %w", newCredRef, rerr)
		}
	case "ssh_password", "ssh_private_key":
		if strings.TrimSpace(in.Secret) == "" {
			return CreateHostOutput{}, errors.New("secret is required for credential rotation")
		}
		kind := vault.KindSSHPassword
		if mode == "ssh_private_key" || strings.Contains(in.Secret, "-----BEGIN ") {
			kind = vault.KindSSHPrivateKey
		}
		meta, verr := r.vault.Store(ctx, vault.ScopeSSH, cur.Name+" SSH", kind, vault.SecretPayload{
			Secret:     in.Secret,
			Passphrase: in.Passphrase,
			Username:   cur.Username,
		})
		in.Secret = ""
		in.Passphrase = ""
		if verr != nil {
			return CreateHostOutput{}, verr
		}
		newCredRef = meta.Ref
		createdNewVaultEntry = true
	default:
		return CreateHostOutput{}, fmt.Errorf("unsupported credMode %q", in.CredMode)
	}

	if in.Tags != nil {
		tb, _ := json.Marshal(in.Tags)
		cur.TagsJSON = string(tb)
	}
	if strings.TrimSpace(in.Role) != "" {
		cur.Role = strings.TrimSpace(in.Role)
	}
	if in.Provider != "" {
		cur.Provider = strings.TrimSpace(in.Provider)
	}
	if in.Region != "" {
		cur.Region = strings.TrimSpace(in.Region)
	}
	if in.ExpireDate != "" {
		cur.ExpireDate = strings.TrimSpace(in.ExpireDate)
	}
	if in.MonthlyBwGB > 0 {
		cur.MonthlyBwGB = in.MonthlyBwGB
	}
	if in.NetworkMode != "" {
		cur.NetworkMode = strings.TrimSpace(in.NetworkMode)
	}
	if in.PortRange != "" {
		cur.PortRange = strings.TrimSpace(in.PortRange)
	}
	if in.InternalIP != "" {
		cur.InternalIP = strings.TrimSpace(in.InternalIP)
	}
	if in.HasSSHRoute {
		cur.SSHRouteMode = nonEmptyStr(in.SSHRouteMode, "system")
		cur.SSHProxyURL = strings.TrimSpace(in.SSHProxyURL)
		cur.SSHJumpHostID = strings.TrimSpace(in.SSHJumpHostID)
		cur.SSHBindNIC = strings.TrimSpace(in.SSHBindNIC)
		cur.ConsoleURL = strings.TrimSpace(in.ConsoleURL)
		cur.ConsoleNote = strings.TrimSpace(in.ConsoleNote)
	}
	if in.HasNotes {
		cur.Notes = in.Notes
	}
	cur.CredRef = newCredRef

	// Preserve live SQLite hosts.auto_tags_json on metadata/manual-tag updates so concurrent
	// probe/heartbeat/workflow auto-tag writes are never clobbered by a stale snapshot.
	cur.AutoTagsJSON = ""
	origCur.AutoTagsJSON = ""
	if err := r.store.UpsertHost(ctx, cur); err != nil {
		if createdNewVaultEntry {
			_ = r.vault.Delete(ctx, newCredRef)
		}
		return CreateHostOutput{}, err
	}
	if newCredRef != oldCredRef {
		if berr := r.vault.BindReference(ctx, newCredRef, "host", cur.ID, "credRef"); berr != nil {
			_ = r.store.UpsertHost(ctx, origCur)
			if createdNewVaultEntry {
				_ = r.vault.Delete(ctx, newCredRef)
			}
			return CreateHostOutput{}, berr
		}
		if oldCredRef != "" {
			_ = r.vault.UnbindReference(ctx, oldCredRef, "host", cur.ID, "credRef")
		}
	}
	targetChanged := !strings.EqualFold(probe.CanonicalizeHost(origCur.Host), probe.CanonicalizeHost(cur.Host)) || origCur.Port != cur.Port
	authChanged := origCur.Username != cur.Username || newCredRef != oldCredRef
	routeChanged := strings.ToLower(strings.TrimSpace(origCur.SSHRouteMode)) != strings.ToLower(strings.TrimSpace(cur.SSHRouteMode)) ||
		strings.TrimSpace(origCur.SSHProxyURL) != strings.TrimSpace(cur.SSHProxyURL) ||
		strings.TrimSpace(origCur.SSHJumpHostID) != strings.TrimSpace(cur.SSHJumpHostID) ||
		strings.TrimSpace(origCur.SSHBindNIC) != strings.TrimSpace(cur.SSHBindNIC)
	if targetChanged || authChanged || routeChanged {
		if targetChanged || authChanged {
			_ = r.store.ResetHostProbeState(ctx, cur.ID, targetChanged)
		}
		if closer, ok := r.sshPort.(interface{ CloseHostClient(string) }); ok {
			closer.CloseHostClient(cur.ID)
		}
		if refreshed, gerr := r.store.GetHost(ctx, cur.ID); gerr == nil {
			cur = refreshed
		}
	}
	if r.emitFn != nil {
		if newCredRef != oldCredRef {
			r.emitFn("vault:updated", map[string]string{"hostId": cur.ID, "credRef": cur.CredRef})
		}
		r.emitFn("vps:updated", cur)
	}
	return CreateHostOutput{
		HostID:       cur.ID,
		Name:         cur.Name,
		Host:         cur.Host,
		Port:         cur.Port,
		Username:     cur.Username,
		CredRef:      cur.CredRef,
		SSHRouteMode: cur.SSHRouteMode,
	}, nil
}

var reAgentHostSlug = regexp.MustCompile(`[^a-z0-9-]+`)

func (r *CapabilityRegistry) createHostFallback(ctx context.Context, in CreateHostInput) (CreateHostOutput, error) {
	if r.store == nil || r.vault == nil {
		return CreateHostOutput{}, errors.New("host store or vault unavailable")
	}
	if err := probe.ValidateHostTarget(in.Host, in.Port); err != nil {
		return CreateHostOutput{}, err
	}
	if err := probe.ValidateHostOptionalFields(in.ExpireDate, in.MonthlyBwGB); err != nil {
		return CreateHostOutput{}, err
	}
	in.Host = probe.CanonicalizeHost(in.Host)
	existing, err := r.store.ListHosts(ctx)
	if err != nil {
		return CreateHostOutput{}, err
	}
	for _, ex := range existing {
		if strings.EqualFold(ex.Name, in.Name) {
			return CreateHostOutput{}, fmt.Errorf("duplicate host alias %q already exists", in.Name)
		}
		if strings.EqualFold(probe.CanonicalizeHost(ex.Host), in.Host) && ex.Port == in.Port {
			return CreateHostOutput{}, fmt.Errorf("duplicate host target %s:%d already exists", in.Host, in.Port)
		}
	}

	slug := strings.ToLower(strings.TrimSpace(in.Name))
	slug = strings.ReplaceAll(slug, " ", "-")
	slug = reAgentHostSlug.ReplaceAllString(slug, "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "vps-" + uuid.NewString()[:8]
	}
	for _, ex := range existing {
		if ex.ID == slug {
			slug = slug + "-" + uuid.NewString()[:6]
			break
		}
	}

	credRef := strings.TrimSpace(in.CredRef)
	createdNewVaultEntry := false
	if credRef == "" {
		meta, verr := r.vault.Store(ctx, vault.ScopeSSH, in.Name+" SSH", in.AuthKind, vault.SecretPayload{
			Secret:     in.Secret,
			Passphrase: in.Passphrase,
			Username:   in.Username,
		})
		if verr != nil {
			return CreateHostOutput{}, verr
		}
		credRef = meta.Ref
		createdNewVaultEntry = true
	} else {
		if !vault.HasScopePrefix(credRef, vault.ScopeSSH) {
			return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: must be under vault://ssh/", credRef)
		}
		if _, _, rerr := r.vault.Resolve(ctx, credRef); rerr != nil {
			return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: %w", credRef, rerr)
		}
	}

	tagsBytes, _ := json.Marshal(in.Tags)
	rec := store.HostRecord{
		ID:            slug,
		Name:          in.Name,
		Host:          in.Host,
		Port:          in.Port,
		Username:      in.Username,
		CredRef:       credRef,
		TagsJSON:      string(tagsBytes),
		Role:          in.Role,
		Provider:      in.Provider,
		Region:        in.Region,
		ExpireDate:    in.ExpireDate,
		MonthlyBwGB:   in.MonthlyBwGB,
		Status:        "unknown",
		LastRTTMs:     -1,
		FactsJSON:     "{}",
		ProbeJSON:     "{}",
		ZeroWrite:     true,
		NetworkMode:   in.NetworkMode,
		PortRange:     in.PortRange,
		InternalIP:    in.InternalIP,
		SSHRouteMode:  nonEmptyStr(in.SSHRouteMode, "system"),
		SSHProxyURL:   strings.TrimSpace(in.SSHProxyURL),
		SSHJumpHostID: strings.TrimSpace(in.SSHJumpHostID),
		SSHBindNIC:    strings.TrimSpace(in.SSHBindNIC),
		ConsoleURL:    strings.TrimSpace(in.ConsoleURL),
		ConsoleNote:   strings.TrimSpace(in.ConsoleNote),
		Notes:         in.Notes,
	}
	if err := r.store.UpsertHost(ctx, rec); err != nil {
		if createdNewVaultEntry {
			_ = r.vault.Delete(ctx, credRef)
		}
		return CreateHostOutput{}, err
	}
	if err := r.vault.BindReference(ctx, credRef, "host", rec.ID, "credRef"); err != nil {
		_ = r.store.DeleteHost(ctx, rec.ID)
		if createdNewVaultEntry {
			_ = r.vault.Delete(ctx, credRef)
		}
		return CreateHostOutput{}, err
	}
	if r.emitFn != nil {
		r.emitFn("vault:updated", map[string]string{"hostId": rec.ID, "credRef": rec.CredRef})
		r.emitFn("vps:updated", rec)
	}
	return CreateHostOutput{
		HostID:       rec.ID,
		Name:         rec.Name,
		Host:         rec.Host,
		Port:         rec.Port,
		Username:     rec.Username,
		CredRef:      rec.CredRef,
		SSHRouteMode: rec.SSHRouteMode,
	}, nil
}

func isSensitiveToolArgKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "secret", "password", "passwd", "pwd", "passphrase",
		"privatekey", "private_key", "apikey", "api_key", "token":
		return true
	default:
		return false
	}
}

func redactRawHostText(v *vault.Vault, raw string) string {
	out := raw
	parsed := probe.ParseMerchantEmail(raw)
	for _, s := range []string{parsed.PrivateKey, parsed.Password, parsed.Passphrase} {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = strings.ReplaceAll(out, trimmed, "[REDACTED_SECRET]")
		}
	}
	if v != nil {
		out = v.ScrubText(out)
	}
	return out
}

func sanitizeToolCallArgs(v *vault.Vault, toolName string, args map[string]any) map[string]any {
	if args == nil {
		return nil
	}
	clean := make(map[string]any, len(args))
	isCreateHost := canonicalToolName(toolName) == "vps_create_host"
	for k, val := range args {
		if isSensitiveToolArgKey(k) {
			if s, ok := val.(string); ok && strings.TrimSpace(s) != "" && !vault.IsAnyVaultRef(s) && !strings.Contains(s, "{{vault://") {
				clean[k] = "[REDACTED_SECRET]"
				continue
			}
		}
		if isCreateHost && strings.EqualFold(k, "rawText") {
			if s, ok := val.(string); ok && strings.TrimSpace(s) != "" {
				clean[k] = redactRawHostText(v, s)
				continue
			}
		}
		if nested, ok := val.(map[string]any); ok {
			clean[k] = sanitizeToolCallArgs(v, toolName, nested)
			continue
		}
		clean[k] = val
	}
	return scrubMap(v, clean)
}

func stringMapArg(args map[string]any, key string) map[string]string {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		ck := strings.TrimSpace(k)
		if ck == "" {
			continue
		}
		switch tv := v.(type) {
		case string:
			out[ck] = tv
		case nil:
		default:
			out[ck] = fmt.Sprint(tv)
		}
	}
	return out
}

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
		existingConns = r.cfg.ListConnectors()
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
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("%w: %s", config.ErrConnectorNotFound, connectorID)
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

	// Mutating methods (POST / PUT / PATCH / DELETE) require mandatory high-risk HITL approval!
	approvalID := "hitl_" + uuid.NewString()[:12]
	summary := fmt.Sprintf("Send HTTP %s %s via connector %s", prep.Method, prep.Path, conn.Name)
	previewCopy := prep.Preview
	payloadObj := map[string]any{
		"prepared":         prep,
		"connectorPreview": &previewCopy,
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
		RiskTier:            RiskTierL2,
		CanGrantSessionHost: false,
		ConnectorPreview:    &previewCopy,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        "connector_http_call",
		Summary:             summary,
		Risk:                "high",
		RiskTier:            RiskTierL2,
		CanGrantSessionHost: false,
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
	targetPath := fmt.Sprintf("~/.routehelm/skills/%s/SKILL.md", slug)
	preview := &ConnectorHITLPreview{
		ConnectorID:    connectorID,
		Slug:           slug,
		TargetPath:     targetPath,
		Title:          r.scrubText(title),
		Description:    r.scrubText(desc),
		ContentPreview: contentPreview,
	}
	approvalID := "hitl_" + uuid.NewString()[:12]
	summary := fmt.Sprintf("Save reusable playbook %s (%s)", slug, targetPath)
	payloadObj := map[string]any{
		"slug":             slug,
		"title":            r.scrubText(title),
		"description":      r.scrubText(desc),
		"content":          rendered,
		"targetPath":       targetPath,
		"connectorId":      connectorID,
		"connectorPreview": preview,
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
		RiskTier:            RiskTierL2,
		CanGrantSessionHost: false,
		ConnectorPreview:    preview,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        "connector_save_skill",
		Summary:             summary,
		Risk:                "high",
		RiskTier:            RiskTierL2,
		CanGrantSessionHost: false,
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

func buildCustomNodeApprovalPreview(runnerKind, sourceKind string, runnerMap, sourceMap map[string]any) string {
	switch runnerKind {
	case "subflow":
		return "subflow -> " + strings.TrimSpace(stringArg(runnerMap, "subflowWorkflowId"))
	case "sftp_render":
		return "sftp_render -> " + strings.TrimSpace(stringArg(runnerMap, "remotePath"))
	case "connector_http":
		method := strings.ToUpper(strings.TrimSpace(stringArg(runnerMap, "httpMethod")))
		if method == "" {
			method = "GET"
		}
		return strings.TrimSpace(method + " " + stringArg(runnerMap, "httpPath"))
	}
	switch sourceKind {
	case "local_bundle":
		dir := strings.TrimSpace(stringArg(sourceMap, "localDir"))
		entry := strings.TrimSpace(stringArg(sourceMap, "entryCommand"))
		return strings.TrimSpace(fmt.Sprintf("[local_bundle] %s | %s", dir, entry))
	case "local_file":
		return strings.TrimSpace("[local_file] " + stringArg(sourceMap, "localPath"))
	case "remote_url":
		rk := strings.TrimSpace(stringArg(sourceMap, "remoteKind"))
		if rk == "" {
			rk = "script"
		}
		return strings.TrimSpace(fmt.Sprintf("[remote_url:%s] %s", rk, stringArg(sourceMap, "url")))
	case "inline":
		snippet := strings.Join(strings.Fields(stringArg(sourceMap, "inlineScript")), " ")
		if len(snippet) > 180 {
			snippet = snippet[:180] + "..."
		}
		return strings.TrimSpace("[inline] " + snippet)
	default:
		return runnerKind
	}
}
