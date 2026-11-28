package agent

import (
	"context"
	"errors"

	"routehelm/internal/config"
)

var (
	ErrSessionNotFound    = errors.New("agent session not found")
	ErrApprovalNotFound   = errors.New("agent hitl approval not found")
	ErrCapabilityDisabled = errors.New("agent capability is disabled")
	ErrManualOnlySetting  = errors.New("agent capabilities can only be modified manually by user")
	ErrInvalidProvider    = errors.New("invalid agent provider configuration")
	ErrInvalidInput       = errors.New("invalid agent input")
	ErrRunNotFound        = errors.New("agent run not found")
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
	Type string `json:"type"` // "text" | "reasoning" | "tool-call" | "tool-result" | "approval-request" | "data-progress"

	// text / reasoning
	Text string `json:"text,omitempty"`

	// tool-call / tool-result
	ToolCallID string         `json:"toolCallId,omitempty"`
	ToolName   string         `json:"toolName,omitempty"`
	Args       map[string]any `json:"args,omitempty"`
	Result     any            `json:"result,omitempty"`
	Status     string         `json:"status,omitempty"` // "running" | "ok" | "error"
	DurationMs int64          `json:"durationMs,omitempty"`
	ReadOnly   bool           `json:"readOnly,omitempty"`

	// approval-request (HITL)
	ApprovalID     string                   `json:"approvalId,omitempty"`
	ApprovalKind   string                   `json:"approvalKind,omitempty"` // "settings_patch" | "ssh_exec" | "sftp_transfer" | "workflow_multihost" | "workflow_rescue"
	Summary        string                   `json:"summary,omitempty"`
	Risk           string                   `json:"risk,omitempty"`           // "high"
	ApprovalStatus string                   `json:"approvalStatus,omitempty"` // "pending" | "approved" | "rejected" | "completed"
	Command        string                   `json:"command,omitempty"`
	EditedCommand  string                   `json:"editedCommand,omitempty"`
	RemotePath     string                   `json:"remotePath,omitempty"`
	HostIDs        []string                 `json:"hostIds,omitempty"`
	WorkflowID     string                   `json:"workflowId,omitempty"`
	WorkflowRunID  string                   `json:"workflowRunId,omitempty"`
	WorkflowNodeID string                   `json:"workflowNodeId,omitempty"`
	Mode           string                   `json:"mode,omitempty"`       // "parallel" | "serial" | "canary"
	FailPolicy     string                   `json:"failPolicy,omitempty"` // "stop_on_error" | "continue_on_error"
	DiffCard       *config.HITLApprovalCard `json:"diffCard,omitempty"`
	Matrix         []MultiHostHostStatus    `json:"matrix,omitempty"`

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
	Category         string   `json:"category"` // "manual" | "cron_report" | "auto_diag" | "multihost"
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
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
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
	Compacted   bool            `json:"compacted"`
	CreatedAt   string          `json:"createdAt"`
}

type SessionDetail struct {
	Session  SessionDTO   `json:"session"`
	Messages []MessageDTO `json:"messages"`
}

type CreateSessionInput struct {
	Title          string   `json:"title"`
	Category       string   `json:"category"`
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
	Detected  bool     `json:"detected"`
	Endpoint  string   `json:"endpoint"`
	Models    []string `json:"models"`
	LatencyMs int64    `json:"latencyMs"`
	Error     string   `json:"error,omitempty"`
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

type StreamEvent struct {
	SessionID  string         `json:"sessionId"`
	RunID      string         `json:"runId"`
	MessageID  string         `json:"messageId"`
	EventType  string         `json:"eventType"` // "start" | "part" | "finish" | "error" | "aborted"
	Part       *UIMessagePart `json:"part,omitempty"`
	ProviderID string         `json:"providerId,omitempty"`
	ModelID    string         `json:"modelId,omitempty"`
	LatencyMs  int64          `json:"latencyMs,omitempty"`
	Error      string         `json:"error,omitempty"`
}

type HITLState struct {
	ApprovalID     string                   `json:"approvalId"`
	RunID          string                   `json:"runId"`
	SessionID      string                   `json:"sessionId"`
	Kind           string                   `json:"kind"`
	Status         string                   `json:"status"` // "pending" | "approved" | "rejected" | "completed"
	Summary        string                   `json:"summary"`
	Command        string                   `json:"command,omitempty"`
	EditedCommand  string                   `json:"editedCommand,omitempty"`
	RemotePath     string                   `json:"remotePath,omitempty"`
	HostIDs        []string                 `json:"hostIds,omitempty"`
	WorkflowID     string                   `json:"workflowId,omitempty"`
	WorkflowRunID  string                   `json:"workflowRunId,omitempty"`
	WorkflowNodeID string                   `json:"workflowNodeId,omitempty"`
	Mode           string                   `json:"mode,omitempty"`
	FailPolicy     string                   `json:"failPolicy,omitempty"`
	DiffCard       *config.HITLApprovalCard `json:"diffCard,omitempty"`
	Matrix         []MultiHostHostStatus    `json:"matrix,omitempty"`
	CanaryPending  bool                     `json:"canaryPending,omitempty"`
	Error          string                   `json:"error,omitempty"`
}

type WorkflowPort interface {
	ValidateDraft(draft map[string]any) (bool, []string, error)
	RunApprovedWorkflow(ctx context.Context, workflowID string, hostIDs []string, mode, failPolicy string) (map[string]any, error)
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
}
