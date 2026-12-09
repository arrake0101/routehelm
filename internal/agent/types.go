package agent

import (
	"context"
	"errors"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

var (
	ErrSessionNotFound      = errors.New("agent session not found")
	ErrMessageNotFound      = errors.New("agent message not found")
	ErrSessionBusy          = errors.New("agent session has an active run")
	ErrApprovalNotFound     = errors.New("agent hitl approval not found")
	ErrSecretPromptNotFound = errors.New("agent secret input request not found")
	ErrCapabilityDisabled   = errors.New("agent capability is disabled")
	ErrManualOnlySetting    = errors.New("agent capabilities can only be modified manually by user")
	ErrInvalidProvider      = errors.New("invalid agent provider configuration")
	ErrInvalidInput         = errors.New("invalid agent input")
	ErrRunNotFound          = errors.New("agent run not found")
)

type MultiHostHostStatus struct {
	HostID     string `json:"hostId"`
	HostName   string `json:"hostName"`
	Status     string `json:"status"` // "pending" | "waiting_confirm" | "running" | "pass" | "fail" | "skipped"
	ExitCode   int    `json:"exitCode"`
	DurationMs int64  `json:"durationMs"`
	LogExcerpt string `json:"logExcerpt,omitempty"`
	Error      string `json:"error,omitempty"`
}

type UIMessagePart struct {
	Type string `json:"type"` // "text" | "reasoning" | "tool-call" | "tool-result" | "approval-request" | "secret-input-request" | "data-progress"

	// text / reasoning
	Text        string             `json:"text,omitempty"`
	AirlockHits []vault.AirlockHit `json:"airlockHits,omitempty"`

	// tool-call / tool-result
	ToolCallID string         `json:"toolCallId,omitempty"`
	ToolName   string         `json:"toolName,omitempty"`
	Args       map[string]any `json:"args,omitempty"`
	Result     any            `json:"result,omitempty"`
	Status     string         `json:"status,omitempty"` // "running" | "ok" | "error"
	DurationMs int64          `json:"durationMs,omitempty"`
	ReadOnly   bool           `json:"readOnly,omitempty"`

	// approval-request (HITL)
	ApprovalID       string                   `json:"approvalId,omitempty"`
	ApprovalKind     string                   `json:"approvalKind,omitempty"` // "settings_patch" | "ssh_exec" | "sftp_transfer" | "workflow_multihost" | "workflow_rescue" | "connector_register" | "connector_http_call" | "connector_save_skill"
	Summary             string                   `json:"summary,omitempty"`
	Risk                string                   `json:"risk,omitempty"`                // "high"
	RiskTier            string                   `json:"riskTier,omitempty"`            // "L0" | "L1" | "L2"
	RiskReason          string                   `json:"riskReason,omitempty"`
	CanGrantSessionHost bool                     `json:"canGrantSessionHost,omitempty"` // true for eligible single-host/local L1 HITL cards
	ApprovalStatus      string                   `json:"approvalStatus,omitempty"`      // "pending" | "approved" | "rejected" | "completed"
	Command          string                   `json:"command,omitempty"`
	EditedCommand    string                   `json:"editedCommand,omitempty"`
	RemotePath       string                   `json:"remotePath,omitempty"`
	HostIDs          []string                 `json:"hostIds,omitempty"`
	WorkflowID       string                   `json:"workflowId,omitempty"`
	FlowSlug         string                   `json:"flowSlug,omitempty"`
	FlowTrustDiff    map[string]any           `json:"flowTrustDiff,omitempty"`
	WorkflowRunID    string                   `json:"workflowRunId,omitempty"`
	WorkflowNodeID   string                   `json:"workflowNodeId,omitempty"`
	Mode             string                   `json:"mode,omitempty"`       // "parallel" | "serial" | "canary"
	FailPolicy       string                   `json:"failPolicy,omitempty"` // "stop_on_error" | "continue_on_error"
	DiffCard            *config.HITLApprovalCard        `json:"diffCard,omitempty"`
	Matrix              []MultiHostHostStatus           `json:"matrix,omitempty"`
	ConnectorPreview    *ConnectorHITLPreview           `json:"connectorPreview,omitempty"`
	SubscriptionPreview *SubscriptionPublishHITLPreview `json:"subscriptionPreview,omitempty"`

	// secret-input-request (zero-trust blocking inline Vault capture)
	SecretPrompt *SecretPromptState `json:"secretPrompt,omitempty"`

	// data-progress
	Label      string               `json:"label,omitempty"`
	Completed  int                  `json:"completed,omitempty"`
	Total      int                  `json:"total,omitempty"`
	HostStatus *MultiHostHostStatus `json:"hostStatus,omitempty"`
}

type ContextRef struct {
	Type    string `json:"type"` // "host" | "file" | "logs" | "settings" | "workflow"
	ID      string `json:"id"`
	Label   string `json:"label"`
	HostID  string `json:"hostId,omitempty"`
	Path    string `json:"path,omitempty"`
	Excerpt string `json:"excerpt,omitempty"`
}

type SessionDTO struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Category         string   `json:"category"` // "manual" | "cron_report" | "auto_diag" | "multihost" | "setup"
	SetupKey         string   `json:"setupKey,omitempty"`
	Pinned           bool     `json:"pinned"`
	Archived         bool     `json:"archived"`
	Unread           bool     `json:"unread"`
	ParentSessionID  string   `json:"parentSessionId,omitempty"`
	ForkMessageID    string   `json:"forkMessageId,omitempty"`
	HostIDs          []string `json:"hostIds"`
	WorkflowID       string   `json:"workflowId,omitempty"`
	WorkflowRunID    string   `json:"workflowRunId,omitempty"`
	WorkflowNodeID   string   `json:"workflowNodeId,omitempty"`
	ProviderID       string   `json:"providerId,omitempty"`
	ModelID          string   `json:"modelId,omitempty"`
	CompactedSummary string   `json:"compactedSummary,omitempty"`
	MessageCount     int      `json:"messageCount"`
	ActiveRunID      string   `json:"activeRunId,omitempty"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
}

type TokenUsage struct {
	PromptTokens      int `json:"promptTokens,omitempty"`
	CompletionTokens  int `json:"completionTokens,omitempty"`
	TotalTokens       int `json:"totalTokens,omitempty"`
	CachedTokens      int `json:"cachedTokens,omitempty"`
	CacheCreateTokens int `json:"cacheCreateTokens,omitempty"`
}

func (u *TokenUsage) Add(other TokenUsage) {
	if u == nil {
		return
	}
	u.PromptTokens += other.PromptTokens
	u.CompletionTokens += other.CompletionTokens
	if other.TotalTokens > 0 {
		u.TotalTokens += other.TotalTokens
	} else {
		u.TotalTokens += other.PromptTokens + other.CompletionTokens
	}
	u.CachedTokens += other.CachedTokens
	u.CacheCreateTokens += other.CacheCreateTokens
}

func (u TokenUsage) IsZero() bool {
	return u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0 && u.CachedTokens == 0 && u.CacheCreateTokens == 0
}

type MessageDTO struct {
	ID          string          `json:"id"`
	SessionID   string          `json:"sessionId"`
	Seq         int             `json:"seq"`
	Role        string          `json:"role"` // "user" | "assistant" | "system"
	Parts       []UIMessagePart `json:"parts"`
	PlainText   string          `json:"plainText"`
	ContextRefs []ContextRef    `json:"contextRefs,omitempty"`
	ProviderID  string          `json:"providerId,omitempty"`
	ModelID     string          `json:"modelId,omitempty"`
	LatencyMs   int64           `json:"latencyMs,omitempty"`
	TokenUsage  *TokenUsage     `json:"tokenUsage,omitempty"`
	Compacted   bool            `json:"compacted"`
	CreatedAt   string          `json:"createdAt"`
}

type SessionDetail struct {
	Session     SessionDTO   `json:"session"`
	Messages    []MessageDTO `json:"messages"`
	ActiveRunID string       `json:"activeRunId,omitempty"`
}

type SessionUpdatedEvent struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
	UpdatedAt string `json:"updatedAt"`
	Source    string `json:"source"` // "user" | "agent"
}

type CreateSessionInput struct {
	Title          string   `json:"title"`
	Category       string   `json:"category"`
	SetupKey       string   `json:"setupKey,omitempty"`
	HostIDs        []string `json:"hostIds,omitempty"`
	WorkflowID     string   `json:"workflowId,omitempty"`
	WorkflowRunID  string   `json:"workflowRunId,omitempty"`
	WorkflowNodeID string   `json:"workflowNodeId,omitempty"`
	ProviderID     string   `json:"providerId,omitempty"`
	ModelID        string   `json:"modelId,omitempty"`
	Unread         bool     `json:"unread,omitempty"`
}

type UpdateSessionInput struct {
	SessionID string  `json:"sessionId"`
	Title     *string `json:"title,omitempty"`
	Pinned    *bool   `json:"pinned,omitempty"`
	Archived  *bool   `json:"archived,omitempty"`
	Unread    *bool   `json:"unread,omitempty"`
}

type SessionFilter struct {
	Category        string `json:"category"`
	Query           string `json:"query"`
	IncludeArchived bool   `json:"includeArchived"`
	OnlyArchived    bool   `json:"onlyArchived"`
	Limit           int    `json:"limit"`
}

type SendMessageInput struct {
	SessionID          string       `json:"sessionId"`
	Prompt             string       `json:"prompt"`
	ContextRefs        []ContextRef `json:"contextRefs,omitempty"`
	HostIDs            []string     `json:"hostIds,omitempty"`
	ProviderID         string       `json:"providerId,omitempty"`
	ModelID            string       `json:"modelId,omitempty"`
	Category           string       `json:"category,omitempty"`
	Scenario           string       `json:"scenario,omitempty"` // "chat" | "patrol"
	RetryFromMessageID string       `json:"retryFromMessageId,omitempty"`
	Interrupt          bool         `json:"interrupt,omitempty"`
	SealSuspicious     bool         `json:"sealSuspicious,omitempty"`
}

type SendMessageAck struct {
	SessionID string `json:"sessionId"`
	RunID     string `json:"runId"`
	MessageID string `json:"messageId"`
}

type ExportResult struct {
	SessionID string `json:"sessionId"`
	Format    string `json:"format"`
	Filename  string `json:"filename"`
	Content   string `json:"content"`
}

type MagpieStatus struct {
	Detected        bool     `json:"detected"`
	Endpoint        string   `json:"endpoint"`
	Models          []string `json:"models"`
	LatencyMs       int64    `json:"latencyMs"`
	DiscoverySource string   `json:"discoverySource,omitempty"` // "custom" | "env" | "metadata" | "process" | "cli" | "fallback"
	Version         string   `json:"version,omitempty"`
	PID             int      `json:"pid,omitempty"`
	Error           string   `json:"error,omitempty"`
}

type CatalogModel struct {
	ID         string  `json:"id"`
	ProviderID string  `json:"providerId"`
	Name       string  `json:"name"`
	ContextLen int     `json:"contextLen"`
	OutputLen  int     `json:"outputLen"`
	ToolCall   bool    `json:"toolCall"`
	Reasoning  bool    `json:"reasoning"`
	InputCost  float64 `json:"inputCost"`
	OutputCost float64 `json:"outputCost"`
}

type CatalogProvider struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	API    string         `json:"api"`
	Models []CatalogModel `json:"models"`
}

type ModelsDevCatalog struct {
	Source        string            `json:"source"` // "online" | "cache" | "seed"
	SyncedAt      string            `json:"syncedAt"`
	ProviderCount int               `json:"providerCount"`
	ModelCount    int               `json:"modelCount"`
	SyncWarning   string            `json:"syncWarning,omitempty"`
	Providers     []CatalogProvider `json:"providers"`
}

type CapabilityMeta struct {
	Key         string `json:"key"`
	ToolNames   []string `json:"toolNames"`
	Enabled     bool   `json:"enabled"`
	RiskTier    string `json:"riskTier"` // "read-only" | "low" | "medium" | "high" | "tiered"
	ManualOnly  bool   `json:"manualOnly"`
}

const (
	StopReasonStop                = "stop"
	StopReasonLength              = "length"
	StopReasonMaxToolRounds       = "max_tool_rounds"
	StopReasonToolLoop            = "tool_loop"
	StopReasonWaitingHITL         = "waiting_hitl"
	StopReasonAwaitingSecretInput = "awaiting_secret_input"
	StopReasonAborted             = "aborted"
	StopReasonError               = "error"
)

type StreamEvent struct {
	SessionID  string         `json:"sessionId"`
	RunID      string         `json:"runId"`
	MessageID  string         `json:"messageId"`
	EventType  string         `json:"eventType"` // "start" | "part" | "finish" | "error" | "aborted"
	StopReason string         `json:"stopReason,omitempty"` // "stop" | "length" | "max_tool_rounds" | "tool_loop" | "waiting_hitl" | "awaiting_secret_input" | "aborted" | "error"
	Truncated  bool           `json:"truncated,omitempty"`
	Part       *UIMessagePart `json:"part,omitempty"`
	ProviderID string         `json:"providerId,omitempty"`
	ModelID    string         `json:"modelId,omitempty"`
	LatencyMs  int64          `json:"latencyMs,omitempty"`
	Usage      *TokenUsage    `json:"usage,omitempty"`
	Error      string         `json:"error,omitempty"`
}

type HITLState struct {
	ApprovalID     string                   `json:"approvalId"`
	RunID          string                   `json:"runId"`
	SessionID      string                   `json:"sessionId"`
	Kind           string                   `json:"kind"`
	Status         string                   `json:"status"` // "pending" | "approved" | "rejected" | "completed"
	Summary             string                   `json:"summary"`
	RiskTier            string                   `json:"riskTier,omitempty"`            // "L0" | "L1" | "L2"
	RiskReason          string                   `json:"riskReason,omitempty"`
	CanGrantSessionHost bool                     `json:"canGrantSessionHost,omitempty"` // true for eligible single-host/local L1 HITL cards
	Command             string                   `json:"command,omitempty"`
	EditedCommand  string                   `json:"editedCommand,omitempty"`
	RemotePath     string                   `json:"remotePath,omitempty"`
	HostIDs        []string                 `json:"hostIds,omitempty"`
	WorkflowID          string                   `json:"workflowId,omitempty"`
	WorkflowRunID       string                   `json:"workflowRunId,omitempty"`
	WorkflowNodeID      string                   `json:"workflowNodeId,omitempty"`
	FlowSlug            string                   `json:"flowSlug,omitempty"`
	FlowTrustDiff       map[string]any           `json:"flowTrustDiff,omitempty"`
	Mode           string                   `json:"mode,omitempty"`
	FailPolicy     string                   `json:"failPolicy,omitempty"`
	DiffCard            *config.HITLApprovalCard        `json:"diffCard,omitempty"`
	Matrix              []MultiHostHostStatus           `json:"matrix,omitempty"`
	ConnectorPreview    *ConnectorHITLPreview           `json:"connectorPreview,omitempty"`
	SubscriptionPreview *SubscriptionPublishHITLPreview `json:"subscriptionPreview,omitempty"`
	CanaryPending       bool                            `json:"canaryPending,omitempty"`
	Error               string                          `json:"error,omitempty"`
}

// SubscriptionPublishHITLPreview carries structured, redacted subscription assembly & delivery details
// rendered in the HITL approval card before saving or publishing a subscription profile.
type SubscriptionPublishHITLPreview struct {
	Action                 string   `json:"action,omitempty"`
	ProfileID              string   `json:"profileId,omitempty"`
	ProfileName            string   `json:"profileName,omitempty"`
	PublishMode            string   `json:"publishMode,omitempty"`
	TargetFormat           string   `json:"targetFormat,omitempty"`
	SelectionMode          string   `json:"selectionMode,omitempty"`
	NodeCount              int      `json:"nodeCount,omitempty"`
	ExternalSourceCount    int      `json:"externalSourceCount,omitempty"`
	RegionAutoGroups       bool     `json:"regionAutoGroups,omitempty"`
	RemoteQuotaHeaderMode  string   `json:"remoteQuotaHeaderMode,omitempty"`
	InjectRemoteQuotaNodes bool     `json:"injectRemoteQuotaNodes,omitempty"`
	StrictLocked           bool     `json:"strictLocked,omitempty"`
	CloudflareWorkerName   string   `json:"cloudflareWorkerName,omitempty"`
	CloudflareCustomDomain string   `json:"cloudflareCustomDomain,omitempty"`
	PublishVersion         int      `json:"publishVersion,omitempty"`
	CompileOK              *bool    `json:"compileOk,omitempty"`
	SummaryLines           []string `json:"summaryLines,omitempty"`
}

type ConnectorHITLPreview struct {
	// connector_register / shared
	ConnectorID     string                     `json:"connectorId,omitempty"`
	Name            string                     `json:"name,omitempty"`
	BaseURL         string                     `json:"baseUrl,omitempty"`
	AllowedHosts    []string                   `json:"allowedHosts,omitempty"`
	AuthType        string                     `json:"authType,omitempty"`
	AuthDescription string                     `json:"authDescription,omitempty"`
	SecretPaths     []string                   `json:"secretPaths,omitempty"`
	DocURL          string                     `json:"docUrl,omitempty"`
	PlaybookSkill   string                     `json:"playbookSkill,omitempty"`
	Endpoints       []config.ConnectorEndpoint `json:"endpoints,omitempty"`
	PlaybookPreview string                     `json:"playbookPreview,omitempty"`
	RequiresSecret  bool                       `json:"requiresSecret,omitempty"`

	// connector_http_call
	Method      string            `json:"method,omitempty"`
	URL         string            `json:"url,omitempty"`
	Path        string            `json:"path,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Query       map[string]string `json:"query,omitempty"`
	BodyPreview string            `json:"bodyPreview,omitempty"`

	// connector_save_skill
	Slug           string `json:"slug,omitempty"`
	TargetPath     string `json:"targetPath,omitempty"`
	Title          string `json:"title,omitempty"`
	Description    string `json:"description,omitempty"`
	ContentPreview string `json:"contentPreview,omitempty"`
}

type SecretPromptConnectorDraft struct {
	ConnectorID     string                     `json:"connectorId"`
	Name            string                     `json:"name"`
	BaseURL         string                     `json:"baseUrl"`
	AllowedHosts    []string                   `json:"allowedHosts"`
	AuthType        string                     `json:"authType,omitempty"`
	AuthDescription string                     `json:"authDescription,omitempty"`
	DefaultHeaders  map[string]string          `json:"defaultHeaders,omitempty"`
	SecretPaths     []string                   `json:"secretPaths,omitempty"`
	DocURL          string                     `json:"docUrl,omitempty"`
	PlaybookSkill   string                     `json:"playbookSkill,omitempty"`
	Playbook        string                     `json:"playbook,omitempty"`
	Endpoints       []config.ConnectorEndpoint `json:"endpoints,omitempty"`
	Notes           string                     `json:"notes,omitempty"`
}

type WorkflowPort interface {
	ValidateDraft(draft map[string]any) (bool, []string, error)
	ListWorkflowsSummary(ctx context.Context) ([]map[string]any, error)
	RunApprovedWorkflow(ctx context.Context, workflowID string, hostIDs []string, mode, failPolicy string) (map[string]any, error)
	RunApprovedWorkflowWithInputs(ctx context.Context, workflowID string, inputs map[string]any, hostIDs []string, mode, failPolicy string) (map[string]any, error)
	ListCustomNodesSummary(ctx context.Context) ([]map[string]any, error)
	SaveAgentCustomNode(ctx context.Context, raw map[string]any) (map[string]any, error)
}

type WorkflowAIStepRequest struct {
	WorkflowID     string         `json:"workflowId"`
	WorkflowName   string         `json:"workflowName"`
	RunID          string         `json:"runId"`
	NodeID         string         `json:"nodeId"`
	Prompt         string         `json:"prompt"`
	ProviderID     string         `json:"providerId,omitempty"`
	ModelID        string         `json:"modelId,omitempty"`
	JSONSchemaHint string         `json:"jsonSchemaHint,omitempty"`
	AllowedTools   []string       `json:"allowedTools,omitempty"`
	MaxToolSteps   int            `json:"maxToolSteps,omitempty"`
	ContextData    map[string]any `json:"contextData,omitempty"`
}

type WorkflowAIStepResult struct {
	Text           string         `json:"text"`
	JSON           map[string]any `json:"json,omitempty"`
	Summary        string         `json:"summary"`
	SuggestedPatch map[string]any `json:"suggestedPatch,omitempty"`
	ModelID        string         `json:"modelId,omitempty"`
	ProviderID     string         `json:"providerId,omitempty"`
	ToolStepsUsed  int            `json:"toolStepsUsed"`
}

type CreateHostInput struct {
	Name          string   `json:"name"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Username      string   `json:"username"`
	AuthKind      string   `json:"authKind,omitempty"`
	Secret        string   `json:"secret,omitempty"`
	Passphrase    string   `json:"passphrase,omitempty"`
	CredRef       string   `json:"credRef,omitempty"`
	Role          string   `json:"role,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	Region        string   `json:"region,omitempty"`
	ExpireDate    string   `json:"expireDate,omitempty"`
	MonthlyBwGB   float64  `json:"monthlyBwGb,omitempty"`
	NetworkMode   string   `json:"networkMode,omitempty"`
	PortRange     string   `json:"portRange,omitempty"`
	InternalIP    string   `json:"internalIp,omitempty"`
	SSHRouteMode  string   `json:"sshRouteMode,omitempty"`
	SSHProxyURL   string   `json:"sshProxyUrl,omitempty"`
	SSHJumpHostID string   `json:"sshJumpHostId,omitempty"`
	SSHBindNIC    string   `json:"sshBindNic,omitempty"`
	ConsoleURL    string   `json:"consoleUrl,omitempty"`
	ConsoleNote   string   `json:"consoleNote,omitempty"`
	Notes         string   `json:"notes,omitempty"`
	SkipProbe     bool     `json:"skipProbe,omitempty"`
}

type CreateHostOutput struct {
	HostID       string `json:"hostId"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Username     string `json:"username"`
	CredRef      string `json:"credRef"`
	SSHRouteMode string `json:"sshRouteMode,omitempty"`
}

type UpdateHostPortInput struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Host          string   `json:"host,omitempty"`
	Port          int      `json:"port,omitempty"`
	Username      string   `json:"username,omitempty"`
	CredMode      string   `json:"credMode,omitempty"` // "keep" | "ssh_password" | "ssh_private_key" | "existing"
	Secret        string   `json:"secret,omitempty"`
	Passphrase    string   `json:"passphrase,omitempty"`
	CredRef       string   `json:"credRef,omitempty"`
	Role          string   `json:"role,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	Region        string   `json:"region,omitempty"`
	ExpireDate    string   `json:"expireDate,omitempty"`
	MonthlyBwGB   float64  `json:"monthlyBwGb,omitempty"`
	NetworkMode   string   `json:"networkMode,omitempty"`
	PortRange     string   `json:"portRange,omitempty"`
	InternalIP    string   `json:"internalIp,omitempty"`
	SSHRouteMode  string   `json:"sshRouteMode,omitempty"`
	SSHProxyURL   string   `json:"sshProxyUrl,omitempty"`
	SSHJumpHostID string   `json:"sshJumpHostId,omitempty"`
	SSHBindNIC    string   `json:"sshBindNic,omitempty"`
	ConsoleURL    string   `json:"consoleUrl,omitempty"`
	ConsoleNote   string   `json:"consoleNote,omitempty"`
	HasSSHRoute   bool     `json:"-"`
	Notes         string   `json:"notes,omitempty"`
	HasNotes      bool     `json:"-"`
}

type HostCreatorPort interface {
	CreateHost(ctx context.Context, in CreateHostInput) (CreateHostOutput, error)
	UpdateHost(ctx context.Context, in UpdateHostPortInput) (CreateHostOutput, error)
}

type SecretPromptHostDraft struct {
	HostID        string   `json:"hostId,omitempty"`
	HostName      string   `json:"hostName,omitempty"`
	Name          string   `json:"name,omitempty"`
	Host          string   `json:"host,omitempty"`
	Port          int      `json:"port,omitempty"`
	Username      string   `json:"username,omitempty"`
	Role          string   `json:"role,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	Region        string   `json:"region,omitempty"`
	ExpireDate    string   `json:"expireDate,omitempty"`
	MonthlyBwGB   float64  `json:"monthlyBwGb,omitempty"`
	NetworkMode   string   `json:"networkMode,omitempty"`
	PortRange     string   `json:"portRange,omitempty"`
	InternalIP    string   `json:"internalIp,omitempty"`
	SSHRouteMode  string   `json:"sshRouteMode,omitempty"`
	SSHProxyURL   string   `json:"sshProxyUrl,omitempty"`
	SSHJumpHostID string   `json:"sshJumpHostId,omitempty"`
	SSHBindNIC    string   `json:"sshBindNic,omitempty"`
	ConsoleURL    string   `json:"consoleUrl,omitempty"`
	ConsoleNote   string   `json:"consoleNote,omitempty"`
	Notes         string   `json:"notes,omitempty"`
}

type SecretPromptState struct {
	RequestID     string                 `json:"requestId"`
	RunID         string                 `json:"runId"`
	SessionID     string                 `json:"sessionId"`
	ToolCallID    string                 `json:"toolCallId,omitempty"`
	ToolName      string                 `json:"toolName,omitempty"`
	Kind          string                 `json:"kind"`   // "host_create" | "host_credential_update" | "api_key" | "ssh_password" | "ssh_private_key" | "proxy_secret" | "generic_secret"
	Status        string                 `json:"status"` // "awaiting_secret_input" | "completed" | "cancelled"
	Label         string                 `json:"label"`
	Description   string                 `json:"description,omitempty"`
	VaultPrefix   string                 `json:"vaultPrefix"` // "vault://ssh/" | "vault://api/" | "vault://proxy/" | "vault://secret/"
	AllowExisting  bool                        `json:"allowExisting"`
	HostDraft      *SecretPromptHostDraft      `json:"hostDraft,omitempty"`
	ConnectorDraft *SecretPromptConnectorDraft `json:"connectorDraft,omitempty"`
	VaultRef       string                      `json:"vaultRef,omitempty"`
	HostID         string                      `json:"hostId,omitempty"`
	Error          string                      `json:"error,omitempty"`
}

type ResolveSecretInputPayload struct {
	Action      string                 `json:"action"` // "submit" | "cancel"
	CredMode    string                 `json:"credMode,omitempty"`
	Secret      string                 `json:"secret,omitempty"`
	Passphrase  string                 `json:"passphrase,omitempty"`
	ExistingRef string                 `json:"existingRef,omitempty"`
	Label       string                 `json:"label,omitempty"`
	HostDraft   *SecretPromptHostDraft `json:"hostDraft,omitempty"`
}

type WorkflowRescueRequest struct {
	WorkflowID      string
	WorkflowName    string
	WorkflowRunID   string
	WorkflowNodeID  string
	HostID          string
	HostName        string
	ProposedCommand string
	ErrorSummary    string
}

type WorkflowAIAnalysis struct {
	SessionID string `json:"sessionId"`
	Severity  string `json:"severity"` // "low" | "high"
	Summary   string `json:"summary"`
	ModelID   string `json:"modelId"`
}

type SkillSOP struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	Source      string `json:"source,omitempty"` // "builtin" | "user"
}
