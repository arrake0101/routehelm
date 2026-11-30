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
	Code          string            `json:"code"`
	Category      string            `json:"category"`  // trigger | remote | local | logic | ai | output
	Target        string            `json:"target"`    // connector | host | local | ai | memory
	RiskBadge     string            `json:"riskBadge"` // trigger | read-only | gate | remote-write | local-exec | ai | output
	TitleZH       string            `json:"titleZh"`
	TitleEN       string            `json:"titleEn"`
	SummaryZH     string            `json:"summaryZh"`
	SummaryEN     string            `json:"summaryEn"`
	IsContainer   bool              `json:"isContainer,omitempty"`
	IsSubVariant  bool              `json:"isSubVariant,omitempty"`
	VariantOf     string            `json:"variantOf,omitempty"`
	Ports         []string          `json:"ports"`
	ZeroWrite     bool              `json:"zeroWrite"`
	DefaultConfig map[string]any    `json:"defaultConfig,omitempty"`
	DefaultParams map[string]any    `json:"defaultParams,omitempty"`
	Fields        []BlockParamField `json:"fields,omitempty"`
}

type ExecContext struct {
	RunID              string
	WorkflowID         string
	WorkflowName       string
	NodeID             string
	Host               store.HostRecord
	AllHostIDs         []string
	Inputs             map[string]any
	Item               map[string]any
	TriggerPayload     map[string]any
	UpstreamOutputs    map[string]map[string]any
	Vars               map[string]any
	Params             map[string]any
	ParamsInterpolated bool
	TimeoutSec         int
	ProviderID         string
	ModelID            string
	IsResumed          bool
	Approved           bool
	TweakParams        map[string]any
	EditedCommand      string
}

type StepOutput struct {
	Status        string         `json:"status"`  // pass | fail | error | waiting_hitl | skipped
	OutPort       string         `json:"outPort"` // out | error | pass | default | approved | rejected | custom case port
	Output        map[string]any `json:"output"`
	Logs          string         `json:"logs"`
	Error         string         `json:"error,omitempty"`
	ZeroWrite     bool           `json:"zeroWrite"`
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
	InterpolateString(src string, vars map[string]any) (string, error)
}

type BlockExecutor interface {
	Meta() BlockMeta
	Validate(params map[string]any) error
	Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error)
}

// resolveParams returns ec.Params directly when workflow engine already performed single-pass
// {{...}} interpolation (preventing double-interpolation / template injection), while preserving
// direct unit-test execution where ParamsInterpolated is false.
func resolveParams(ec ExecContext, deps RuntimeDeps) (map[string]any, error) {
	if ec.ParamsInterpolated || deps == nil {
		if ec.Params == nil {
			return map[string]any{}, nil
		}
		return ec.Params, nil
	}
	return deps.InterpolateParams(ec.Params, ec.Vars)
}
