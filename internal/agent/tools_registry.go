package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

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

// InitStatusPort provides read-only external service & probe panel setup status
// for Agent `/init` and `system_init_check` without circular imports.
type InitStatusPort interface {
	GetSetupInboxStatus(ctx context.Context) (any, error)
}

type CapabilityRegistry struct {
	homeDir                 string
	store                   *store.Store
	vault                   *vault.Vault
	cfg                     *config.Manager
	sshPort                 SSHPort
	hostCreator             HostCreatorPort
	workflowPort            WorkflowPort
	workflowManagePort      WorkflowManagePort
	workflowStepTestPort    WorkflowStepTestPort
	workflowPlanPreviewPort WorkflowPlanPreviewPort
	workflowWave25Port      WorkflowWave25Port
	flowAgentPort           FlowAgentPort
	subscriptionPort        SubscriptionPort
	subRouteTestPort        SubscriptionRouteTestPort
	probeHubPort            ProbeHubPort
	directNICPort           DirectNICPort
	proxyStatusPort         ProxyStatusPort
	sftpChmodPort           SFTPChmodPort
	terminalSnippetPort     TerminalSnippetPort
	updaterPort             UpdaterPort
	initStatusPort          InitStatusPort
	connectors              *ConnectorRuntime
	renameSessionFn         func(ctx context.Context, sessionID, title, source string) (SessionDTO, error)
	hasSessionGrant         func(sessionID, hostID string) bool
	grantSessionHost        func(sessionID, hostID string)
	autoExecManagedFn       func(ctx context.Context, kind string, payload map[string]any) (map[string]any, error)
	autoExecWave22Fn        func(ctx context.Context, kind string, payload map[string]any) (map[string]any, error)
	autoSaveSkillFn         func(slug, title, desc, content, targetPath, connectorID string) (map[string]any, error)
	listLog                 func(category, query string, limit int) []LogEntryView
	emitFn                  func(event string, data any)

	toolDefsMu       sync.RWMutex
	cachedToolCaps   config.AgentCapabilities
	cachedToolDefs   []LLMToolDef
	hasToolDefsCache bool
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
	case "flow_list":
		if !caps.WorkflowEdit && !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit/workflowDispatch)", ErrCapabilityDisabled)
		}
		return r.execFlowList(ctx, start)

	case "flow_inspect":
		if !caps.WorkflowEdit && !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit/workflowDispatch)", ErrCapabilityDisabled)
		}
		return r.execFlowInspect(ctx, args, start)

	case "flow_upsert":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
		return r.execFlowUpsert(ctx, args, start)

	case "flow_run":
		if !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
		}
		return r.execFlowRun(ctx, sessionID, runID, defaultHostIDs, args, start)

	case "flow_runs_read":
		if !caps.WorkflowEdit && !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit/workflowDispatch)", ErrCapabilityDisabled)
		}
		return r.execFlowRunsRead(ctx, args, start)

	case "vps_facts_read", "probe_doh":
		return r.execVPSFactsRead(ctx, name, defaultHostIDs, caps, args, start)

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
		return r.execLogsSearch(ctx, caps, args, start)

	case "ui_nav":
		return r.execUINav(caps, args, start)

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
		return r.execSubOverviewRead(ctx, args, start)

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

	case "proxy_status_read":
		if !caps.SubscriptionRead {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionRead)", ErrCapabilityDisabled)
		}
		return r.execProxyStatusRead(ctx, args, start)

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
		return r.execWorkflowDraft(ctx, caps, args, start)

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
		return r.execCustomNodeList(ctx, caps, start)

	case "custom_node_save":
		return r.execCustomNodeSave(ctx, sessionID, runID, caps, args, start)

	case "settings_patch":
		return r.execSettingsPatch(ctx, sessionID, runID, cfg, caps, args, start)

	case "workflow_list":
		return r.execWorkflowList(ctx, caps, start)

	case "ssh_exec", "multihost_exec", "workflow_run":
		return r.execSSHOrWorkflowRun(ctx, sessionID, runID, name, defaultHostIDs, cfg, caps, args, start)

	case "sftp_read":
		return r.execSFTPRead(ctx, defaultHostIDs, caps, args, start)

	case "sftp_write":
		return r.execSFTPWrite(ctx, sessionID, runID, defaultHostIDs, cfg, caps, args, start)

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
		return r.execReadSkill(args, start)

	case "system_init_check":
		return r.execSystemInitCheck(ctx, args, start)

	case "updater_check":
		return r.execUpdaterCheck(ctx, cfg, start)

	case "session_rename":
		return r.execSessionRename(ctx, sessionID, args, start)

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
			if vault.IsAnyVaultRef(trimmed) || vault.IsAirlockPlaceholder(trimmed) {
				continue
			}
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
			if s, ok := val.(string); ok && strings.TrimSpace(s) != "" &&
				!vault.IsAnyVaultRef(s) && !vault.IsAirlockPlaceholder(s) && !strings.Contains(s, "{{vault://") {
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

// sensitiveResultFieldKeys are stripped defensively from any Agent tool result so
// zero plaintext tokens, subscription URLs, or proxy credentials can ever enter LLM context.
var sensitiveResultFieldKeys = map[string]bool{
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
			if sensitiveResultFieldKeys[strings.ToLower(strings.TrimSpace(k))] {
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
