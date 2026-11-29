package blocks

import (
	"context"
	"net/http"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type BlockParamField struct {
	Key         string   `json:"key"`
	LabelZH     string   `json:"labelZh"`
	LabelEN     string   `json:"labelEn"`
	Kind        string   `json:"kind"` // "text" | "number" | "boolean" | "select" | "expr" | "textarea"
	Options     []string `json:"options,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
}

type BlockMeta struct {
	Type          string            `json:"type"`
	Code          string            `json:"code"`     // T1..T4, S1..S3, I1..I6, G1..G4, A1..A7, AI1..AI3
	Category      string            `json:"category"` // trigger | scope | inspect | gate | action | agent
	RiskBadge     string            `json:"riskBadge"` // trigger | scope | read-only | gate | remote-write | ai
	TitleZH       string            `json:"titleZh"`
	TitleEN       string            `json:"titleEn"`
	SummaryZH     string            `json:"summaryZh"`
	SummaryEN     string            `json:"summaryEn"`
	IsSubVariant  bool              `json:"isSubVariant"`
	VariantOf     string            `json:"variantOf,omitempty"`
	Ports         []string          `json:"ports"`
	ZeroWrite     bool              `json:"zeroWrite"`
	DefaultParams map[string]any    `json:"defaultParams,omitempty"`
	Fields        []BlockParamField `json:"fields,omitempty"`
}

type ExecContext struct {
	RunID           string
	WorkflowID      string
	WorkflowName    string
	NodeID          string
	Host            store.HostRecord
	AllHostIDs      []string
	TriggerPayload  map[string]any
	UpstreamOutputs map[string]map[string]any
	Vars               map[string]any
	Params             map[string]any
	ParamsInterpolated bool
	TimeoutSec         int
	ProviderID      string
	ModelID         string
	IsResumed       bool
	ManualOption    string
	RemediationCmd  string
}

type StepOutput struct {
	Status         string                `json:"status"`  // pass | fail | error | circuit_broken | waiting_hitl | waiting_gate | skipped
	OutPort        string                `json:"outPort"` // pass | fail | error | clean | optionId
	Output         map[string]any        `json:"output"`
	Logs           string                `json:"logs"`
	Error          string                `json:"error,omitempty"`
	ZeroWrite      bool                  `json:"zeroWrite"`
	ZeroTokens    bool           `json:"zeroTokens,omitempty"`
	PendingHITLID string         `json:"pendingHitlId,omitempty"`
}

type RuntimeDeps interface {
	Store() *store.Store
	Vault() *vault.Vault
	Config() *config.Manager
	I18n() *i18n.Engine
	SSH() *ssh.Manager
	Agent() *agent.Manager
	HTTPClient() *http.Client
	Emit(event string, data any)
	Log(category, level, source, msg string, meta map[string]any)
	EvalBool(expr string, vars map[string]any) (bool, error)
	InterpolateParams(params map[string]any, vars map[string]any) (map[string]any, error)
}

type BlockExecutor interface {
	Meta() BlockMeta
	Validate(params map[string]any) error
	Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error)
}

// resolveParams returns ec.Params directly when workflow.Manager has already performed
// central {{...}} interpolation (preventing double-interpolation / template injection),
// while preserving direct block unit-test execution where ParamsInterpolated is false.
func resolveParams(ec ExecContext, deps RuntimeDeps) (map[string]any, error) {
	if ec.ParamsInterpolated || deps == nil {
		if ec.Params == nil {
			return map[string]any{}, nil
		}
		return ec.Params, nil
	}
	return deps.InterpolateParams(ec.Params, ec.Vars)
}
