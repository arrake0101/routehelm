package workflow

import (
	"errors"

	"routehelm/internal/probe"
)

var (
	ErrDAGCycle          = errors.New("workflow DAG contains a cycle")
	ErrDAGInvalid        = errors.New("workflow DAG validation failed")
	ErrOfficialImmutable = errors.New("official workflow templates are immutable")
	ErrWorkflowNotFound  = errors.New("workflow not found")
	ErrMissingHost       = errors.New("target host does not exist")
	ErrInvalidCron       = errors.New("invalid cron expression")
	ErrExpressionInvalid = errors.New("invalid template expression")
)

type ExecPolicy struct {
	TimeoutSec int    `json:"timeoutSec,omitempty"`
	Retries    int    `json:"retries,omitempty"`
	Disabled   bool   `json:"disabled,omitempty"`
	OnFail     string `json:"onFail,omitempty"` // "stop" | "continue" | "error_port"
	ProviderID string `json:"providerId,omitempty"`
	ModelID    string `json:"modelId,omitempty"`
}

type Node struct {
	ID          string         `json:"id"`
	BlockType   string         `json:"blockType"`
	Title       string         `json:"title"`
	PosX        float64        `json:"posX"`
	PosY        float64        `json:"posY"`
	RuleSummary string         `json:"ruleSummary,omitempty"`
	Params      map[string]any `json:"params,omitempty"`
	Policy      ExecPolicy     `json:"policy,omitempty"`
}

type Edge struct {
	ID         string `json:"id"`
	FromNodeID string `json:"fromNodeId"`
	FromPort   string `json:"fromPort"` // "pass" | "fail" | "error" | "clean" | optionId
	ToNodeID   string `json:"toNodeId"`
	Label      string `json:"label,omitempty"`
}

type Definition struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Description       string   `json:"description,omitempty"`
	IsOfficial        bool     `json:"isOfficial"`
	TemplateID        string   `json:"templateId,omitempty"`
	CronExpr          string   `json:"cronExpr,omitempty"`
	CronEnabled       bool     `json:"cronEnabled"`
	LastCronAt        string   `json:"lastCronAt,omitempty"`
	DefaultMode       string   `json:"defaultMode"`       // "parallel" | "serial" | "canary"
	DefaultFailPolicy string   `json:"defaultFailPolicy"` // "stop_on_error" | "continue_on_error"
	TargetHostIDs     []string `json:"targetHostIds,omitempty"`
	Nodes             []Node   `json:"nodes"`
	Edges             []Edge   `json:"edges"`
	CreatedAt         string   `json:"createdAt,omitempty"`
	UpdatedAt         string   `json:"updatedAt,omitempty"`
}

type OfficialTemplateMeta struct {
	ID          string     `json:"id"`
	Code        string     `json:"code"`
	NameZH      string     `json:"nameZh"`
	NameEN      string     `json:"nameEn"`
	DescZH      string     `json:"descZh"`
	DescEN      string     `json:"descEn"`
	BadgeZH     string     `json:"badgeZh"`
	BadgeEN     string     `json:"badgeEn"`
	BadgeTone   string     `json:"badgeTone"`
	Definition  Definition `json:"definition"`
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
	WorkflowID     string         `json:"workflowId"`
	HostIDs        []string       `json:"hostIds,omitempty"`
	Mode           string         `json:"mode,omitempty"`
	FailPolicy     string         `json:"failPolicy,omitempty"`
	TriggerSource  string         `json:"triggerSource,omitempty"` // "manual" | "cron" | "agent" | "canary_confirm"
	TriggerPayload map[string]any `json:"triggerPayload,omitempty"`
	Definition     *Definition    `json:"definition,omitempty"` // optional override for unsaved draft run
}

type StepLogDTO struct {
	ID         string         `json:"id"`
	RunID      string         `json:"runId"`
	HostID     string         `json:"hostId"`
	NodeID     string         `json:"nodeId"`
	BlockType  string         `json:"blockType"`
	Status     string         `json:"status"` // "pass" | "fail" | "error" | "circuit_broken" | "skipped" | "waiting_hitl" | "waiting_gate"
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
	HostID         string                `json:"hostId"`
	HostName       string                `json:"hostName"`
	Stage          string                `json:"stage"`  // "canary" | "rollout" | "single"
	Status         string                `json:"status"` // "pending" | "running" | "pass" | "fail" | "circuit_broken" | "skipped" | "waiting_hitl" | "waiting_gate" | "rolled_back"
	ZeroWrite      bool                  `json:"zeroWrite"`
	ZeroTokens     bool                  `json:"zeroTokens"`
	DurationMs     int64                 `json:"durationMs"`
	Summary        string                `json:"summary,omitempty"`
	Error          string                `json:"error,omitempty"`
	PendingHITLID  string                `json:"pendingHitlId,omitempty"`
	PendingNodeID  string                `json:"pendingNodeId,omitempty"`
	RefundEvidence *probe.RefundEvidence `json:"refundEvidence,omitempty"`
	StartedAt      string                `json:"startedAt,omitempty"`
	FinishedAt     string                `json:"finishedAt,omitempty"`
}

type RunDetail struct {
	ID                 string                  `json:"id"`
	WorkflowID         string                  `json:"workflowId"`
	WorkflowName       string                  `json:"workflowName"`
	TriggerSource      string                  `json:"triggerSource"`
	Mode               string                  `json:"mode"`
	FailPolicy         string                  `json:"failPolicy"`
	Status             string                  `json:"status"` // "running" | "canary_pending" | "waiting_hitl" | "waiting_gate" | "passed" | "failed" | "circuit_broken" | "aborted"
	HostIDs            []string                `json:"hostIds"`
	CanaryHostID       string                  `json:"canaryHostId,omitempty"`
	PendingHITLID      string                  `json:"pendingHitlId,omitempty"`
	PendingNodeID      string                  `json:"pendingNodeId,omitempty"`
	DefinitionSnapshot Definition              `json:"definitionSnapshot"`
	HostStates         map[string]HostRunState `json:"hostStates"`
	Steps              []StepLogDTO            `json:"steps"`
	RefundEvidence     map[string]probe.RefundEvidence `json:"refundEvidence,omitempty"`
	Summary            string                  `json:"summary"`
	ZeroTokens         bool                    `json:"zeroTokens"`
	StartedAt          string                  `json:"startedAt"`
	FinishedAt         string                  `json:"finishedAt"`
}
