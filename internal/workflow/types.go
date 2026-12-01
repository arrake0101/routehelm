package workflow

import (
	"encoding/json"
	"errors"
	"strings"
)

var (
	ErrDAGCycle           = errors.New("workflow DAG contains a cycle")
	ErrDAGInvalid         = errors.New("workflow DAG validation failed")
	ErrOfficialImmutable  = errors.New("official workflow templates are immutable")
	ErrWorkflowNotFound   = errors.New("workflow not found")
	ErrMissingHost        = errors.New("target host does not exist")
	ErrInvalidCron        = errors.New("invalid cron expression")
	ErrExpressionInvalid  = errors.New("invalid template expression")
	ErrApprovalNotFound   = errors.New("workflow approval not found or already resolved")
	ErrCheckpointMissing  = errors.New("workflow checkpoint not found")
	ErrCustomNodeNotFound = errors.New("custom node not found")
	ErrCustomNodeInvalid  = errors.New("custom node validation failed")
	ErrSubflowCycle       = errors.New("subflow recursion or max depth exceeded")
)

type Point2D struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type WorkflowInputOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type WorkflowInputField struct {
	Key          string                `json:"key"`
	Label        string                `json:"label"`
	Type         string                `json:"type"` // "text" | "textarea" | "host" | "hosts" | "select" | "number" | "boolean"
	Required     bool                  `json:"required,omitempty"`
	DefaultValue any                   `json:"defaultValue,omitempty"`
	Options      []WorkflowInputOption `json:"options,omitempty"`
	Placeholder  string                `json:"placeholder,omitempty"`
	Description  string                `json:"description,omitempty"`
}

type BranchCase struct {
	Port  string `json:"port"`
	Label string `json:"label"`
	Expr  string `json:"expr"`
}

type ArtifactSpec struct {
	ID            string   `json:"id,omitempty"`
	Kind          string   `json:"kind"` // "url_copy" | "qr" | "metrics_table" | "text_file"
	Title         string   `json:"title"`
	Subtitle      string   `json:"subtitle,omitempty"`
	ValueTemplate string   `json:"valueTemplate,omitempty"`
	Columns       []string `json:"columns,omitempty"`
	RowsExpr      string   `json:"rowsExpr,omitempty"`
	Filename      string   `json:"filename,omitempty"`
}

type WorkflowArtifact struct {
	ID        string           `json:"id"`
	RunID     string           `json:"runId,omitempty"`
	Kind      string           `json:"kind"` // "url_copy" | "qr" | "metrics_table" | "text_file"
	Title     string           `json:"title"`
	Subtitle  string           `json:"subtitle,omitempty"`
	Value     string           `json:"value"`
	Columns   []string         `json:"columns,omitempty"`
	Rows      []map[string]any `json:"rows,omitempty"`
	Filename  string           `json:"filename,omitempty"`
	NodeID    string           `json:"nodeId"`
	CreatedAt string           `json:"createdAt"`
}

type WorkflowApprovalRequest struct {
	ApprovalID       string               `json:"approvalId"`
	InterruptID      string               `json:"interruptId,omitempty"`
	RunID            string               `json:"runId"`
	WorkflowID       string               `json:"workflowId"`
	NodeID           string               `json:"nodeId"`
	NodeLabel        string               `json:"nodeLabel,omitempty"`
	Kind             string               `json:"kind"` // "hitl.approve" | "logic.batch" | "local.exec" | "ssh.exec" | "sftp.render" | "custom.node"
	Summary          string               `json:"summary"`
	Command          string               `json:"command,omitempty"`
	ScriptPath       string               `json:"scriptPath,omitempty"`
	ScriptSHA256     string               `json:"scriptSha256,omitempty"`
	Interpreter      string               `json:"interpreter,omitempty"`
	ScriptSourceKind string               `json:"scriptSourceKind,omitempty"`
	EnvKeys          []string             `json:"envKeys,omitempty"`
	CanaryResult     map[string]any       `json:"canaryResult,omitempty"`
	TweakFields      []WorkflowInputField `json:"tweakFields,omitempty"`
	CurrentValues    map[string]any       `json:"currentValues,omitempty"`
	Status           string               `json:"status"` // "pending" | "approved" | "rejected" | "cancelled"
	CreatedAt        string               `json:"createdAt,omitempty"`
}

type ExecPolicy struct {
	TimeoutSec int    `json:"timeoutSec,omitempty"`
	Retries    int    `json:"retries,omitempty"`
	Disabled   bool   `json:"disabled,omitempty"`
	OnFail     string `json:"onFail,omitempty"` // "stop" | "continue" | "error_port"
	ProviderID string `json:"providerId,omitempty"`
	ModelID    string `json:"modelId,omitempty"`
}

type Node struct {
	ID               string         `json:"id"`
	Type             string         `json:"type"`
	CustomNodeID     string         `json:"customNodeId,omitempty"`
	InlineDef        *CustomNodeDef `json:"inlineDef,omitempty"`
	Section          string         `json:"section,omitempty"`
	HostID           string         `json:"hostId,omitempty"`
	Label            string         `json:"label"`
	Target           string         `json:"target"` // "connector" | "host" | "local" | "ai" | "memory"
	ParentID         string         `json:"parentId,omitempty"`
	Width            float64        `json:"width,omitempty"`
	Height           float64        `json:"height,omitempty"`
	Position         Point2D        `json:"position"`
	Config           map[string]any `json:"config"`
	ConcurrencyKey   string         `json:"concurrencyKey,omitempty"`
	ConcurrencyLimit int            `json:"concurrencyLimit,omitempty"`
	RuleSummary      string         `json:"ruleSummary,omitempty"`
	Policy           ExecPolicy     `json:"policy,omitempty"`

	// Legacy v1 fields accepted on read and normalized into v2
	BlockType string         `json:"blockType,omitempty"`
	Title     string         `json:"title,omitempty"`
	PosX      float64        `json:"posX,omitempty"`
	PosY      float64        `json:"posY,omitempty"`
	Params    map[string]any `json:"params,omitempty"`
}

type Edge struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	SourceHandle string `json:"sourceHandle,omitempty"`
	Target       string `json:"target"`
	TargetHandle string `json:"targetHandle,omitempty"`
	Label        string `json:"label,omitempty"`

	// Legacy v1 fields accepted on read and normalized into v2
	FromNodeID string `json:"fromNodeId,omitempty"`
	FromPort   string `json:"fromPort,omitempty"`
	ToNodeID   string `json:"toNodeId,omitempty"`
}

// HostSelector binds a playbook either to an explicit static list of host IDs or to a dynamic
// filter evaluated against current store hosts (tags, regions, onlineOnly).
type HostSelector struct {
	Mode       string   `json:"mode"` // "static" | "dynamic"
	HostIDs    []string `json:"hostIds,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Regions    []string `json:"regions,omitempty"`
	OnlineOnly bool     `json:"onlineOnly,omitempty"`
}

type Definition struct {
	ID                string               `json:"id"`
	Version           int                  `json:"version"`
	Name              string               `json:"name"`
	Description       string               `json:"description,omitempty"`
	IsOfficial        bool                 `json:"isOfficial"`
	TemplateID        string               `json:"templateId,omitempty"`
	CronExpr          string               `json:"cronExpr,omitempty"`
	CronEnabled       bool                 `json:"cronEnabled"`
	LastCronAt        string               `json:"lastCronAt,omitempty"`
	DefaultMode       string               `json:"defaultMode"`       // "parallel" | "serial" | "canary"
	DefaultFailPolicy string               `json:"defaultFailPolicy"` // "stop_on_error" | "continue_on_error"
	TargetHostIDs     []string             `json:"targetHostIds,omitempty"`
	HostSelector      *HostSelector        `json:"hostSelector,omitempty"`
	BatchFirstGuard   bool                 `json:"batchFirstGuard,omitempty"`
	IsDraftFromChat   bool                 `json:"isDraftFromChat,omitempty"`
	TrustedDigest     string               `json:"trustedDigest,omitempty"`
	TrustedAt         string               `json:"trustedAt,omitempty"`
	CurrentDigest     string               `json:"currentDigest,omitempty"`
	IsTrusted         bool                 `json:"isTrusted"`
	TrustReason       string               `json:"trustReason,omitempty"`
	InputsSchema      []WorkflowInputField `json:"inputsSchema,omitempty"`
	Nodes             []Node               `json:"nodes"`
	Edges             []Edge               `json:"edges"`
	CreatedAt         string               `json:"createdAt,omitempty"`
	UpdatedAt         string               `json:"updatedAt,omitempty"`
}

type OfficialTemplateMeta struct {
	ID         string     `json:"id"`
	Code       string     `json:"code"`
	NameZH     string     `json:"nameZh"`
	NameEN     string     `json:"nameEn"`
	DescZH     string     `json:"descZh"`
	DescEN     string     `json:"descEn"`
	BadgeZH    string     `json:"badgeZh"`
	BadgeEN    string     `json:"badgeEn"`
	BadgeTone  string     `json:"badgeTone"`
	Definition Definition `json:"definition"`
}

type ValidationIssue struct {
	NodeID  string `json:"nodeId,omitempty"`
	EdgeID  string `json:"edgeId,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ValidationReport struct {
	Valid  bool              `json:"valid"`
	Issues []ValidationIssue `json:"issues,omitempty"`
	Order  []string          `json:"order,omitempty"`
}

type RunRequest struct {
	WorkflowID         string         `json:"workflowId"`
	Inputs             map[string]any `json:"inputs,omitempty"`
	HostIDs            []string       `json:"hostIds,omitempty"`
	Mode               string         `json:"mode,omitempty"`
	FailPolicy         string         `json:"failPolicy,omitempty"`
	TriggerSource      string         `json:"triggerSource,omitempty"` // "manual" | "cron" | "agent" | "batch" | "rerun"
	TriggerPayload     map[string]any `json:"triggerPayload,omitempty"`
	Definition         *Definition    `json:"definition,omitempty"`
	TrustAndRun        bool           `json:"trustAndRun,omitempty"`
	ExpectedDigest     string         `json:"expectedDigest,omitempty"`
	SkipProbeIfUnready bool           `json:"skipProbeIfUnready,omitempty"`
}

type BatchRunRequest struct {
	WorkflowID  string           `json:"workflowId"`
	BatchInputs []map[string]any `json:"batchInputs"`
	Definition  *Definition      `json:"definition,omitempty"`
}

type BatchRunResult struct {
	BatchID string      `json:"batchId"`
	Runs    []RunDetail `json:"runs"`
}

type RerunFromNodeRequest struct {
	RunID         string         `json:"runId"`
	NodeID        string         `json:"nodeId"`
	PatchedConfig map[string]any `json:"patchedConfig,omitempty"`
}

type ResolveApprovalRequest struct {
	RunID         string         `json:"runId"`
	ApprovalID    string         `json:"approvalId"`
	Approve       bool           `json:"approve"`
	TweakParams   map[string]any `json:"tweakParams,omitempty"`
	EditedCommand string         `json:"editedCommand,omitempty"`
}

type TestStepRequest struct {
	WorkflowID       string                    `json:"workflowId,omitempty"`
	Node             Node                      `json:"node"`
	TargetHostID     string                    `json:"targetHostId,omitempty"`
	Inputs           map[string]any            `json:"inputs,omitempty"`
	PriorStepOutputs map[string]map[string]any `json:"priorStepOutputs,omitempty"`
	Confirmed        bool                      `json:"confirmed,omitempty"`
	ApprovalID       string                    `json:"approvalId,omitempty"`
	TweakValues      map[string]any            `json:"tweakValues,omitempty"`
}

type TestStepResult struct {
	RunID            string                   `json:"runId"`
	NodeID           string                   `json:"nodeId"`
	Status           string                   `json:"status"` // "completed" | "failed" | "waiting_approval"
	DurationMs       int64                    `json:"durationMs"`
	Output           map[string]any           `json:"output,omitempty"`
	OutputKeys       []string                 `json:"outputKeys,omitempty"`
	Artifacts        []WorkflowArtifact       `json:"artifacts,omitempty"`
	LogsExcerpt      string                   `json:"logsExcerpt,omitempty"`
	Error            string                   `json:"error,omitempty"`
	ApprovalRequired bool                     `json:"approvalRequired,omitempty"`
	Approval         *WorkflowApprovalRequest `json:"approval,omitempty"`
}

// ResolvedHostTarget describes a concrete target host resolved for a playbook step or HostSelector.
type ResolvedHostTarget struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Address      string   `json:"address"`
	SSHRouteMode string   `json:"sshRouteMode"`
	Region       string   `json:"region,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Status       string   `json:"status,omitempty"`
	Missing      bool     `json:"missing,omitempty"`
	Inherited    bool     `json:"inherited,omitempty"`
}

// PreFlightCheckItem represents a server-side or target-host pre-flight check displayed
// in StepDetailModal and TrustOverviewModal before executing sensitive/probe steps.
type PreFlightCheckItem struct {
	Key         string `json:"key"`
	Scope       string `json:"scope"`  // "server" | "target"
	Status      string `json:"status"` // "ready" | "warn" | "blocked"
	Title       string `json:"title"`
	Detail      string `json:"detail"`
	Remediation string `json:"remediation,omitempty"`
}

// StepExecutionPlan describes the exact, secret-scrubbed action, target host(s), and command/file/request
// payload that a playbook step will execute ("what you see = 100% what runs").
type StepExecutionPlan struct {
	NodeID                string               `json:"nodeId"`
	TargetKind            string               `json:"targetKind"` // "host" | "local" | "connector" | "ai" | "control"
	ResolvedHosts         []ResolvedHostTarget `json:"resolvedHosts"`
	ActionSummary         string               `json:"actionSummary"`
	ExactContentKind      string               `json:"exactContentKind"` // "shell_script" | "file_write" | "http_request" | "local_action" | "subscription_publish" | "approval" | "branch" | "ai_prompt"
	ExactContent          string               `json:"exactContent"`
	ContentLang           string               `json:"contentLang"`
	TargetPath            string               `json:"targetPath,omitempty"`
	HTTPMethod            string               `json:"httpMethod,omitempty"`
	HTTPURL               string               `json:"httpUrl,omitempty"`
	RiskLevel             string               `json:"riskLevel"`
	RequiresApproval      bool                 `json:"requiresApproval"`
	EngineMode            string               `json:"engineMode"`
	Warnings              []string             `json:"warnings,omitempty"`
	PreFlightChecks       []PreFlightCheckItem `json:"preFlightChecks,omitempty"`
	ProbeHubUnready       bool                 `json:"probeHubUnready,omitempty"`
	ProbeFallbackEligible bool                 `json:"probeFallbackEligible,omitempty"`
	ProbeFallbackHostID   string               `json:"probeFallbackHostId,omitempty"`
}

type PreviewStepPlanRequest struct {
	Workflow         Definition                `json:"workflow"`
	NodeID           string                    `json:"nodeId"`
	SampleHostID     string                    `json:"sampleHostId,omitempty"`
	Inputs           map[string]any            `json:"inputs,omitempty"`
	PriorStepOutputs map[string]map[string]any `json:"priorStepOutputs,omitempty"`
	Locale           string                    `json:"locale,omitempty"`
}

type PreviewWorkflowPlanRequest struct {
	Workflow         Definition                `json:"workflow"`
	Inputs           map[string]any            `json:"inputs,omitempty"`
	PriorStepOutputs map[string]map[string]any `json:"priorStepOutputs,omitempty"`
	Locale           string                    `json:"locale,omitempty"`
}

// TrustStepSummary summarizes one step's risk & drift status inside a workflow TrustOverview.
type TrustStepSummary struct {
	NodeID       string   `json:"nodeId"`
	Label        string   `json:"label"`
	Type         string   `json:"type"`
	TargetKind   string   `json:"targetKind"` // "host" | "local" | "connector" | "ai" | "control"
	RiskLevel    string   `json:"riskLevel"`  // "read_only" | "write_confirm" | "local_confirm"
	Summary      string   `json:"summary"`
	CommandHint  string   `json:"commandHint,omitempty"`
	ScriptPath   string   `json:"scriptPath,omitempty"`
	ScriptSHA256 string   `json:"scriptSha256,omitempty"`
	Drifted      bool     `json:"drifted,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
}

// TrustOverview reports the canonical TrustDigest evaluation for a workflow version.
type TrustOverview struct {
	WorkflowID          string               `json:"workflowId"`
	WorkflowName        string               `json:"workflowName"`
	CurrentDigest       string               `json:"currentDigest"`
	TrustedDigest       string               `json:"trustedDigest,omitempty"`
	TrustedAt           string               `json:"trustedAt,omitempty"`
	IsTrusted           bool                 `json:"isTrusted"`
	RequiresTrust       bool                 `json:"requiresTrust"`
	HasMutatingSteps    bool                 `json:"hasMutatingSteps"`
	HasLocalSteps       bool                 `json:"hasLocalSteps"`
	ScriptDrifted       bool                 `json:"scriptDrifted,omitempty"`
	Reason              string               `json:"reason"` // "trusted" | "read_only" | "untrusted_new" | "draft_from_chat" | "definition_changed" | "script_file_changed"
	ResolvedHosts       []ResolvedHostTarget `json:"resolvedHosts"`
	Steps               []TrustStepSummary   `json:"steps"`
	MutatingStepCount   int                  `json:"mutatingStepCount"`
	Warnings              []string             `json:"warnings,omitempty"`
	PreFlightChecks       []PreFlightCheckItem `json:"preFlightChecks,omitempty"`
	ProbeHubUnready       bool                 `json:"probeHubUnready,omitempty"`
	ProbeFallbackEligible bool                 `json:"probeFallbackEligible,omitempty"`
	ProbeFallbackHostID   string               `json:"probeFallbackHostId,omitempty"`
}

// GenerateStepRequest asks RouteHelm to synthesize a single transparent playbook step from plain language.
type GenerateStepRequest struct {
	Prompt       string   `json:"prompt"`
	TargetHostID string   `json:"targetHostId,omitempty"`
	HostIDs      []string `json:"hostIds,omitempty"`
	Locale       string   `json:"locale,omitempty"`
}

// GenerateStepDraft is the previewable draft step returned by GenerateStepFromPrompt.
type GenerateStepDraft struct {
	Node        Node     `json:"node"`
	Summary     string   `json:"summary"`
	RiskLevel   string   `json:"riskLevel"` // "read_only" | "write_confirm" | "local_confirm"
	Explanation string   `json:"explanation"`
	Command     string   `json:"command,omitempty"`
	TargetOS    string   `json:"targetOs,omitempty"`
	UsedLLM     bool     `json:"usedLlm,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// DistillWorkflowRequest asks RouteHelm to distill a chat session's succeeded ops tool calls into a reusable draft workflow.
type DistillWorkflowRequest struct {
	SessionID string `json:"sessionId"`
	Name      string `json:"name,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	Locale    string `json:"locale,omitempty"`
}

type DistillStepPreview struct {
	NodeID    string `json:"nodeId"`
	Label     string `json:"label"`
	Type      string `json:"type"`
	RiskLevel string `json:"riskLevel"`
	Summary   string `json:"summary"`
}

type DistillWorkflowResult struct {
	Workflow           Definition           `json:"workflow"`
	WorkflowID         string               `json:"workflowId"`
	WorkflowName       string               `json:"workflowName"`
	RetainedStepCount  int                  `json:"retainedStepCount"`
	FilteredNoiseCount int                  `json:"filteredNoiseCount"`
	BoundHosts         []ResolvedHostTarget `json:"boundHosts"`
	Steps              []DistillStepPreview `json:"steps"`
	Summary            string               `json:"summary"`
	Warnings           []string             `json:"warnings,omitempty"`
}

type StepLogDTO struct {
	ID         string         `json:"id"`
	RunID      string         `json:"runId"`
	HostID     string         `json:"hostId"`
	NodeID     string         `json:"nodeId"`
	BlockType  string         `json:"blockType"`
	Status     string         `json:"status"` // "pass" | "fail" | "error" | "skipped" | "waiting_hitl"
	OutPort    string         `json:"outPort"`
	Input      map[string]any `json:"input"`
	Output     map[string]any `json:"output"`
	LogsText   string         `json:"logsText"`
	ErrorText  string         `json:"errorText,omitempty"`
	ZeroWrite  bool           `json:"zeroWrite"`
	DurationMs int64          `json:"durationMs"`
	Attempt    int            `json:"attempt"`
	StartedAt  string         `json:"startedAt"`
	FinishedAt string         `json:"finishedAt"`
}

type HostRunState struct {
	HostID        string `json:"hostId"`
	HostName      string `json:"hostName"`
	Stage         string `json:"stage"`  // "canary" | "rollout" | "single"
	Status        string `json:"status"` // "pending" | "running" | "pass" | "fail" | "skipped" | "waiting_hitl"
	ZeroWrite     bool   `json:"zeroWrite"`
	ZeroTokens    bool   `json:"zeroTokens"`
	DurationMs    int64  `json:"durationMs"`
	Summary       string `json:"summary,omitempty"`
	Error         string `json:"error,omitempty"`
	PendingHITLID string `json:"pendingHitlId,omitempty"`
	PendingNodeID string `json:"pendingNodeId,omitempty"`
	StartedAt     string `json:"startedAt,omitempty"`
	FinishedAt    string `json:"finishedAt,omitempty"`
}

type NodeRunState struct {
	NodeID            string `json:"nodeId"`
	Status            string `json:"status"` // "pending" | "running" | "passed" | "failed" | "waiting_hitl" | "skipped"
	DurationMs        int64  `json:"durationMs,omitempty"`
	Attempt           int    `json:"attempt,omitempty"`
	Summary           string `json:"summary,omitempty"`
	Error             string `json:"error,omitempty"`
	BatchTotal        int    `json:"batchTotal,omitempty"`
	BatchDone         int    `json:"batchDone,omitempty"`
	BatchFailed       int    `json:"batchFailed,omitempty"`
	PendingApprovalID string `json:"pendingApprovalId,omitempty"`
}

type RunDetail struct {
	ID                 string                   `json:"id"`
	WorkflowID         string                   `json:"workflowId"`
	WorkflowName       string                   `json:"workflowName"`
	TriggerSource      string                   `json:"triggerSource"`
	Mode               string                   `json:"mode"`
	FailPolicy         string                   `json:"failPolicy"`
	Status             string                   `json:"status"` // "running" | "waiting_hitl" | "passed" | "failed" | "aborted" | "interrupted"
	Inputs             map[string]any           `json:"inputs,omitempty"`
	HostIDs            []string                 `json:"hostIds"`
	CanaryHostID       string                   `json:"canaryHostId,omitempty"`
	PendingHITLID      string                   `json:"pendingHitlId,omitempty"`
	PendingNodeID      string                   `json:"pendingNodeId,omitempty"`
	PendingApproval    *WorkflowApprovalRequest `json:"pendingApproval,omitempty"`
	DefinitionSnapshot Definition               `json:"definitionSnapshot"`
	HostStates         map[string]HostRunState  `json:"hostStates"`
	NodeStates         map[string]NodeRunState  `json:"nodeStates,omitempty"`
	Steps              []StepLogDTO             `json:"steps"`
	Artifacts          []WorkflowArtifact       `json:"artifacts,omitempty"`
	BatchID            string                   `json:"batchId,omitempty"`
	BatchIndex         int                      `json:"batchIndex,omitempty"`
	BatchTotal         int                      `json:"batchTotal,omitempty"`
	Resumable          bool                     `json:"resumable,omitempty"`
	TrustOverview      *TrustOverview           `json:"trustOverview,omitempty"`
	StoppedEarlyByAI   bool                     `json:"stoppedEarlyByAi,omitempty"`
	FailedHostIDs      []string                 `json:"failedHostIds,omitempty"`
	Summary            string                   `json:"summary"`
	ZeroTokens         bool                     `json:"zeroTokens"`
	StartedAt          string                   `json:"startedAt"`
	FinishedAt         string                   `json:"finishedAt"`
}

// DefaultTargetForNodeType returns the Wave 16/19 execution target for a node type.
func DefaultTargetForNodeType(tp string) string {
	switch strings.TrimSpace(tp) {
	case "connector.http":
		return "connector"
	case "ssh.exec", "sftp.render", CustomNodeType:
		return "host"
	case "local.exec":
		return "local"
	case "ai.step":
		return "ai"
	default:
		return "memory"
	}
}

func upgradeLegacyBlockType(raw string) string {
	tp := strings.TrimSpace(raw)
	switch tp {
	case "trigger.manual", "trigger.import_event", "trigger.agent_dispatch":
		return "trigger.form"
	case "action.ssh_exec", "action.linux_init", "action.probe_deploy", "action.protocol_deploy",
		"inspect.host_facts", "inspect.latency_loss", "inspect.fraud_score", "inspect.unlock_matrix", "inspect.route_trace", "inspect.logs_tail":
		return "ssh.exec"
	case "action.sftp_render":
		return "sftp.render"
	case "action.e2e_verify":
		return "local.exec"
	case "action.notify_export":
		return "output.artifact"
	case "gate.if_switch", "gate.risk_threshold", "gate.circuit_breaker":
		return "logic.branch"
	case "gate.manual_choice", "agent.rescue_hitl":
		return "hitl.approve"
	case "scope.host_selector", "scope.tag_filter", "scope.strategy":
		return "data.transform"
	case "agent.log_analyze", "agent.structured_extract":
		return "ai.step"
	default:
		return tp
	}
}

// NormalizeNode upgrades legacy v1 node fields (blockType/title/posX/posY/params) into clean v2 fields.
func NormalizeNode(n Node) Node {
	tp := strings.TrimSpace(n.Type)
	if tp == "" {
		tp = upgradeLegacyBlockType(n.BlockType)
	} else if n.BlockType != "" && n.Type == "" {
		tp = upgradeLegacyBlockType(n.BlockType)
	}
	if tp == "" {
		tp = "ssh.exec"
	}
	n.Type = tp
	n.BlockType = ""

	if strings.TrimSpace(n.Label) == "" {
		if strings.TrimSpace(n.Title) != "" {
			n.Label = strings.TrimSpace(n.Title)
		} else {
			n.Label = tp
		}
	}
	n.Title = ""

	if n.Position.X == 0 && n.Position.Y == 0 && (n.PosX != 0 || n.PosY != 0) {
		n.Position = Point2D{X: n.PosX, Y: n.PosY}
	}
	n.PosX = 0
	n.PosY = 0

	if n.Config == nil {
		if n.Params != nil {
			n.Config = cloneAnyMap(n.Params)
		} else {
			n.Config = map[string]any{}
		}
	}
	n.Params = nil

	n.Section = strings.TrimSpace(n.Section)
	n.HostID = strings.TrimSpace(n.HostID)
	n.CustomNodeID = strings.TrimSpace(n.CustomNodeID)
	if n.CustomNodeID == "" {
		if cid, ok := n.Config["customNodeId"].(string); ok && strings.TrimSpace(cid) != "" {
			n.CustomNodeID = strings.TrimSpace(cid)
		}
	}
	if n.InlineDef != nil {
		cloned := cloneCustomNodeDef(*n.InlineDef)
		n.InlineDef = &cloned
		if tp == "" || tp == CustomNodeType {
			n.Type = CustomNodeType
			tp = CustomNodeType
		}
		if strings.TrimSpace(n.Target) == "" && strings.TrimSpace(cloned.DefaultTarget) != "" {
			n.Target = strings.TrimSpace(cloned.DefaultTarget)
		}
	}
	if n.CustomNodeID != "" && (tp == "" || tp == CustomNodeType) {
		n.Type = CustomNodeType
		tp = CustomNodeType
	}
	if strings.TrimSpace(n.Target) == "" {
		n.Target = DefaultTargetForNodeType(tp)
	}
	n.ConcurrencyKey = strings.TrimSpace(n.ConcurrencyKey)
	if n.ConcurrencyLimit < 0 {
		n.ConcurrencyLimit = 0
	}
	// Preserve legacy ssh.exec command -> script
	if tp == "ssh.exec" {
		if _, hasScript := n.Config["script"]; !hasScript {
			if cmd, ok := n.Config["command"].(string); ok && strings.TrimSpace(cmd) != "" {
				n.Config["script"] = cmd
			}
		}
	}
	return n
}

// NormalizeEdge upgrades legacy v1 edge fields (fromNodeId/fromPort/toNodeId) into clean v2 fields.
func NormalizeEdge(e Edge) Edge {
	if strings.TrimSpace(e.Source) == "" {
		e.Source = strings.TrimSpace(e.FromNodeID)
	}
	if strings.TrimSpace(e.Target) == "" {
		e.Target = strings.TrimSpace(e.ToNodeID)
	}
	if strings.TrimSpace(e.SourceHandle) == "" {
		fp := strings.TrimSpace(e.FromPort)
		if fp == "pass" {
			// Keep "pass" if explicitly set (used by logic.branch); default generic port is "out"
			e.SourceHandle = fp
		} else if fp != "" {
			e.SourceHandle = fp
		} else {
			e.SourceHandle = "out"
		}
	}
	e.FromNodeID = ""
	e.FromPort = ""
	e.ToNodeID = ""
	return e
}

// NormalizeDefinition ensures version 2 canonical shape and syncs trigger.form inputsSchema.
func NormalizeDefinition(def Definition) Definition {
	def.Version = 2
	if strings.TrimSpace(def.DefaultMode) == "" {
		def.DefaultMode = "canary"
	}
	if strings.TrimSpace(def.DefaultFailPolicy) == "" {
		def.DefaultFailPolicy = "stop_on_error"
	}
	def.TargetHostIDs = dedupeTrimmedStrings(def.TargetHostIDs)
	if def.HostSelector != nil {
		sel := *def.HostSelector
		sel.Mode = strings.ToLower(strings.TrimSpace(sel.Mode))
		if sel.Mode != "dynamic" {
			sel.Mode = "static"
		}
		sel.HostIDs = dedupeTrimmedStrings(sel.HostIDs)
		sel.Tags = dedupeTrimmedStrings(sel.Tags)
		sel.Regions = dedupeTrimmedStrings(sel.Regions)
		if sel.Mode == "static" {
			if len(sel.HostIDs) == 0 && len(def.TargetHostIDs) > 0 {
				sel.HostIDs = append([]string(nil), def.TargetHostIDs...)
			} else if len(sel.HostIDs) > 0 {
				def.TargetHostIDs = append([]string(nil), sel.HostIDs...)
			}
		}
		def.HostSelector = &sel
	}
	def.TrustedDigest = strings.TrimSpace(def.TrustedDigest)
	def.TrustedAt = strings.TrimSpace(def.TrustedAt)
	nodes := make([]Node, 0, len(def.Nodes))
	nodeTypeByID := make(map[string]string, len(def.Nodes))
	for _, n := range def.Nodes {
		nn := NormalizeNode(n)
		nodes = append(nodes, nn)
		nodeTypeByID[nn.ID] = nn.Type
	}
	def.Nodes = nodes

	edges := make([]Edge, 0, len(def.Edges))
	for _, e := range def.Edges {
		ne := NormalizeEdge(e)
		if ne.Source == "" || ne.Target == "" {
			continue
		}
		// Normalize legacy "pass" handle on non-branch nodes to "out"
		if ne.SourceHandle == "pass" && nodeTypeByID[ne.Source] != "logic.branch" {
			if nodeTypeByID[ne.Source] == "hitl.approve" {
				ne.SourceHandle = "approved"
			} else {
				ne.SourceHandle = "out"
			}
		}
		if ne.SourceHandle == "fail" && nodeTypeByID[ne.Source] == "hitl.approve" {
			ne.SourceHandle = "rejected"
		}
		edges = append(edges, ne)
	}
	def.Edges = edges

	// Sync definition-level inputsSchema <-> trigger.form node config.inputsSchema
	if len(def.InputsSchema) == 0 {
		for _, n := range def.Nodes {
			if n.Type == "trigger.form" && n.Config != nil {
				if raw, ok := n.Config["inputsSchema"]; ok && raw != nil {
					if b, err := json.Marshal(raw); err == nil {
						var parsed []WorkflowInputField
						if json.Unmarshal(b, &parsed) == nil && len(parsed) > 0 {
							def.InputsSchema = parsed
							break
						}
					}
				}
			}
		}
	} else {
		for i := range def.Nodes {
			if def.Nodes[i].Type == "trigger.form" {
				if def.Nodes[i].Config == nil {
					def.Nodes[i].Config = map[string]any{}
				}
				if _, ok := def.Nodes[i].Config["inputsSchema"]; !ok {
					def.Nodes[i].Config["inputsSchema"] = def.InputsSchema
				}
				break
			}
		}
	}
	return def
}

func cloneAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		out := make(map[string]any, len(in))
		for k, v := range in {
			out[k] = v
		}
		return out
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil || out == nil {
		return map[string]any{}
	}
	return out
}
