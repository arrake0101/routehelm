package flow

import (
	"context"
	"errors"
	"io"
	"time"
)

// Canonical Schema v2 version and step/effect enums.
const (
	SchemaVersionV2 = 2

	KindScript      = "script"
	KindApp         = "app"
	KindAgent       = "agent"
	KindLocalScript = "local_script"

	OriginTemplate = "template"
	OriginUser     = "user"
	OriginImported = "imported"
	OriginAgent    = "agent"

	TrustModeDigest       = "digest"
	TrustModeAgentManaged = "agent_managed"

	TrustedByUser            = "user"
	TrustedByUserEdit        = "user_edit"
	TrustedByBuiltinTemplate = "builtin_template"
	TrustedByAgentSession    = "agent_session"
	TrustedByAgentManaged    = "agent_managed"
	TrustedByAgentAutoOps    = "agent_auto_ops"

	AppActorUser     = "user"
	AppActorAgent    = "agent"
	AppActorTemplate = "template"
	AppActorImported = "imported"

	FlowRiskL0 = "L0"
	FlowRiskL1 = "L1"
	FlowRiskL2 = "L2"

	OnErrorStop        = "stop"
	OnErrorContinue    = "continue"
	OnErrorRetry       = "retry"
	OnErrorAgentRescue = "agent_rescue"

	AgentScopePerHost   = "per_host"
	AgentScopeAggregate = "aggregate"

	AgentDecisionContinue      = "continue"
	AgentDecisionStop          = "stop"
	AgentDecisionSkipNext      = "skip_next"
	AgentDecisionPauseForHuman = "pause_for_human"

	AppSpeedtest            = "app.speedtest"
	AppSpeedtestAndRegister = "app.speedtest_and_register"
	AppSingBoxReconcile     = "app.singbox_reconcile"
	AppSubPublish           = "app.sub_publish"
	AppAPICall              = "app.api_call"

	EffectHostUpdateFacts     = "host.update_facts"
	EffectHostUpdateIPQuality = "host.update_ip_quality"
	EffectHostSetTags         = "host.set_tags"
	EffectNodeUpsert          = "node.upsert"
	EffectProbeVerifyHB       = "probe.verify_heartbeat"
	EffectArtifactEmit        = "artifact.emit"

	RunStatusRunning       = "running"
	RunStatusWaitingCanary = "waiting_canary"
	RunStatusWaitingChoice = "waiting_choice"
	RunStatusSucceeded     = "succeeded"
	RunStatusPassed        = "succeeded" // alias matching SQLite flow_runs/flow_run_steps canonical status
	RunStatusFailed        = "failed"
	RunStatusDegraded      = "degraded"
	RunStatusPaused        = "paused"
	RunStatusNeedsRescue   = "needs_rescue"
	RunStatusCanceled      = "canceled"
	RunStatusAborted       = "canceled"

	StepStatusPending       = "pending"
	StepStatusRunning       = "running"
	StepStatusWaitingChoice = "waiting_choice"
	StepStatusSucceeded     = "succeeded"
	StepStatusPassed      = "succeeded" // matches store.GetLatestSucceededFlowStepsForHost status='succeeded'
	StepStatusDegraded    = "degraded"
	StepStatusSkipped     = "skipped"
	StepStatusFailed      = "failed"
	StepStatusPaused      = "paused"
	StepStatusNeedsRescue = "needs_rescue"
	StepStatusCanceled    = "canceled"
	StepStatusAborted     = "canceled"
)

// Sentinel errors for internal/flow.
var (
	ErrFlowNotFound   = errors.New("flow not found")
	ErrFlowExists     = errors.New("flow already exists")
	ErrInvalidSlug    = errors.New("invalid flow slug")
	ErrPathEscape     = errors.New("path escapes flow sandbox")
	ErrFlowInvalid    = errors.New("invalid flow specification")
	ErrUntrustedFlow  = errors.New("flow code digest is not trusted")
	ErrInvalidCron    = errors.New("invalid cron expression")
	ErrInvalidWhen    = errors.New("invalid when expression")
	ErrBundleTooLarge = errors.New("bundle exceeds maximum size")
	ErrRunNotFound    = errors.New("flow run not found")
	ErrBashNotFound   = errors.New("local bash interpreter not found on Windows")
	ErrUndoEmpty      = errors.New("no undo snapshot available for flow")
)

// UntrustedFlowError carries the full TrustDiffReport so callers/UI can render a line-level diff card.
type UntrustedFlowError struct {
	Slug string          `json:"slug"`
	Diff TrustDiffReport `json:"diff"`
}

func (e *UntrustedFlowError) Error() string {
	return ErrUntrustedFlow.Error() + ": " + e.Slug
}

func (e *UntrustedFlowError) Unwrap() error {
	return ErrUntrustedFlow
}

// FlowSpec represents the portable Schema v2 flow.yaml on disk.
// Strictly decoupled from local target host bindings, schedules, trust state, and secrets.
type FlowSpec struct {
	Version     int         `yaml:"version" json:"version"`
	Name        string      `yaml:"name" json:"name"`
	Description string      `yaml:"description,omitempty" json:"description,omitempty"`
	Origin      string      `yaml:"origin,omitempty" json:"origin,omitempty"` // template | user | imported | agent
	ReadOnly    bool        `yaml:"read_only,omitempty" json:"readOnly,omitempty"`
	Params      []FlowParam `yaml:"params,omitempty" json:"params,omitempty"`
	Steps       []FlowStep  `yaml:"steps" json:"steps"`
}

// FlowParam declares a user-configurable flow parameter.
type FlowParam struct {
	Name        string   `yaml:"name" json:"name"`
	Label       string   `yaml:"label,omitempty" json:"label,omitempty"`
	Type        string   `yaml:"type,omitempty" json:"type,omitempty"` // string | int | bool | select | secret_ref
	Default     any      `yaml:"default,omitempty" json:"default,omitempty"`
	Required    bool     `yaml:"required,omitempty" json:"required,omitempty"`
	Secret      bool     `yaml:"secret,omitempty" json:"secret,omitempty"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"`
	Options     []string `yaml:"options,omitempty" json:"options,omitempty"`
}

// FlowStep represents one linear step in FlowSpec.
type FlowStep struct {
	ID            string         `yaml:"id" json:"id"`
	Title         string         `yaml:"title,omitempty" json:"title,omitempty"`
	Description   string         `yaml:"description,omitempty" json:"description,omitempty"`
	Kind          string         `yaml:"kind" json:"kind"` // script | app | agent | local_script
	Enabled       *bool          `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	ReadOnly      bool           `yaml:"read_only,omitempty" json:"readOnly,omitempty"`
	When          string         `yaml:"when,omitempty" json:"when,omitempty"`
	OnError       string         `yaml:"on_error,omitempty" json:"onError,omitempty"` // stop | continue | retry | agent_rescue
	RetryCount    int            `yaml:"retry_count,omitempty" json:"retryCount,omitempty"`
	RetryDelaySec int            `yaml:"retry_delay_sec,omitempty" json:"retryDelaySec,omitempty"`
	TimeoutSec    int            `yaml:"timeout_sec,omitempty" json:"timeoutSec,omitempty"`
	ScriptDir     string         `yaml:"script_dir,omitempty" json:"scriptDir,omitempty"`
	Entry         string         `yaml:"entry,omitempty" json:"entry,omitempty"`
	Uses          string         `yaml:"uses,omitempty" json:"uses,omitempty"`
	AgentScope    string         `yaml:"agent_scope,omitempty" json:"agentScope,omitempty"` // per_host | aggregate
	AgentRule     string         `yaml:"agent_rule,omitempty" json:"agentRule,omitempty"`
	Effects       []string       `yaml:"effects,omitempty" json:"effects,omitempty"`
	Params        map[string]any `yaml:"params,omitempty" json:"params,omitempty"`
}

// IsEnabled returns true unless Enabled is explicitly false.
func (s FlowStep) IsEnabled() bool {
	if s.Enabled == nil {
		return true
	}
	return *s.Enabled
}

// EffectiveOnError returns the normalized error policy (defaults to "stop").
func (s FlowStep) EffectiveOnError() string {
	switch s.OnError {
	case OnErrorContinue, OnErrorRetry, OnErrorAgentRescue:
		return s.OnError
	default:
		return OnErrorStop
	}
}

// FlowFileEntry describes a file inside <DataDir>/flows/<slug>/.
type FlowFileEntry struct {
	Path    string `json:"path"` // forward-slash relative path inside flow dir
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	ModTime string `json:"modTime"`
}

// FlowSummary summarizes a flow directory for list views.
type FlowSummary struct {
	Slug            string   `json:"slug"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Origin          string   `json:"origin"`
	ReadOnly        bool     `json:"readOnly"`
	StepCount       int      `json:"stepCount"`
	FileCount       int      `json:"fileCount"`
	CodeDigest      string   `json:"codeDigest"`
	DeclaredEffects []string `json:"declaredEffects"`
	HasUndo         bool     `json:"hasUndo"`
	ModTime         string   `json:"modTime"`
	DirPath         string   `json:"dirPath"`
}

// FlowDetail is the full inspected view of a flow directory on disk.
type FlowDetail struct {
	Summary FlowSummary     `json:"summary"`
	Spec    FlowSpec        `json:"spec"`
	RawYAML string          `json:"rawYaml"`
	Files   []FlowFileEntry `json:"files"`
}

// TemplateMeta describes a built-in materializable template.
type TemplateMeta struct {
	ID          string   `json:"id"`
	DefaultSlug string   `json:"defaultSlug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	StepCount   int      `json:"stepCount"`
	ReadOnly    bool     `json:"readOnly"`
	Effects     []string `json:"effects"`
}

// FlowYAMLPatch describes a comment-preserving partial update to flow.yaml.
type FlowYAMLPatch struct {
	Name        *string          `json:"name,omitempty"`
	Description *string          `json:"description,omitempty"`
	Origin      *string          `json:"origin,omitempty"`
	ReadOnly    *bool            `json:"readOnly,omitempty"`
	Params      *[]FlowParam     `json:"params,omitempty"`
	StepPatches []FlowStepPatch  `json:"stepPatches,omitempty"`
	AddSteps    []FlowStep       `json:"addSteps,omitempty"`
	RemoveSteps []string         `json:"removeSteps,omitempty"`
	ReorderIDs  []string         `json:"reorderIds,omitempty"`
}

// FlowStepPatch patches a single step by ID while preserving untouched fields and YAML comments.
type FlowStepPatch struct {
	ID            string         `json:"id"`
	Title         *string        `json:"title,omitempty"`
	Description   *string        `json:"description,omitempty"`
	Enabled       *bool          `json:"enabled,omitempty"`
	ReadOnly      *bool          `json:"readOnly,omitempty"`
	When          *string        `json:"when,omitempty"`
	OnError       *string        `json:"onError,omitempty"`
	RetryCount    *int           `json:"retryCount,omitempty"`
	RetryDelaySec *int           `json:"retryDelaySec,omitempty"`
	TimeoutSec    *int           `json:"timeoutSec,omitempty"`
	ScriptDir     *string        `json:"scriptDir,omitempty"`
	Entry         *string        `json:"entry,omitempty"`
	Uses          *string        `json:"uses,omitempty"`
	AgentScope    *string        `json:"agentScope,omitempty"`
	AgentRule     *string        `json:"agentRule,omitempty"`
	Params        map[string]any `json:"params,omitempty"` // merged when non-nil
	ReplaceParams bool           `json:"replaceParams,omitempty"`
}

// CapabilityProfile captures security-relevant capabilities of a flow snapshot
// so capability escalations (local_script, kind:app, mutating effects, vault/secrets)
// can be deterministically detected across edits.
type CapabilityProfile struct {
	HasLocalScript   bool     `json:"hasLocalScript,omitempty"`
	AppUses          []string `json:"appUses,omitempty"`
	DeclaredEffects  []string `json:"declaredEffects,omitempty"`
	SecretParamNames []string `json:"secretParamNames,omitempty"`
	UsesSecretsFile  bool     `json:"usesSecretsFile,omitempty"`
	MutatingSteps    []string `json:"mutatingSteps,omitempty"`
}

// TrustSnapshot stores the canonical file contents at the time a flow was trusted,
// enabling accurate line-level diffs when codeDigest drifts.
type TrustSnapshot struct {
	CodeDigest      string            `json:"codeDigest"`
	SkeletonYAML    string            `json:"skeletonYaml"`
	Files           map[string]string `json:"files"` // sorted rel path -> UTF-8 text (or "<binary sha256:...>")
	DeclaredEffects []string          `json:"declaredEffects"`
	ReadOnly        bool              `json:"readOnly"`
	Capabilities    CapabilityProfile `json:"capabilities,omitempty"`
}

// DiffLine represents a single line in a unified diff hunk.
type DiffLine struct {
	Kind    string `json:"kind"` // "context" | "add" | "remove"
	OldLine int    `json:"oldLine,omitempty"`
	NewLine int    `json:"newLine,omitempty"`
	Text    string `json:"text"`
}

// FileDiff holds line-level diff details for a single executable file.
type FileDiff struct {
	Path   string     `json:"path"`
	Status string     `json:"status"` // "added" | "modified" | "removed"
	Lines  []DiffLine `json:"lines"`
}

// TrustDiffReport summarizes code changes, risk tier, and declared effects for trust approval UI.
type TrustDiffReport struct {
	Slug              string     `json:"slug"`
	FirstTrust        bool       `json:"firstTrust"`
	Trusted           bool       `json:"trusted"`
	ReadOnly          bool       `json:"readOnly"`
	OldDigest         string     `json:"oldDigest,omitempty"`
	NewDigest         string     `json:"newDigest"`
	DeclaredEffects   []string   `json:"declaredEffects"`
	ChangedFiles      []FileDiff `json:"changedFiles"`
	Summary           string     `json:"summary"`
	RiskTier          string     `json:"riskTier,omitempty"`          // "L0" | "L1" | "L2"
	EscalationReasons []string   `json:"escalationReasons,omitempty"` // machine-readable L2 red-line codes
	TrustMode         string     `json:"trustMode,omitempty"`         // "digest" | "agent_managed"
	TrustedBy         string     `json:"trustedBy,omitempty"`         // provenance of stored trust
	LastAppActor      string     `json:"lastAppActor,omitempty"`      // latest app-mediated writer
	ExternalDrift     bool       `json:"externalDrift,omitempty"`     // out-of-band disk change
	ImportUnreviewed  bool       `json:"importUnreviewed,omitempty"`  // sticky unreviewed .rhflow.zip import
	DowngradeOnly     bool       `json:"downgradeOnly,omitempty"`     // non-executable / privilege-downgrade-only diff
}

// ImportPreview summarizes an inspected .rhflow.zip archive before/after import.
type ImportPreview struct {
	SuggestedSlug   string   `json:"suggestedSlug"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	StepCount       int      `json:"stepCount"`
	FileCount       int      `json:"fileCount"`
	TotalBytes      int64    `json:"totalBytes"`
	CodeDigest      string   `json:"codeDigest"`
	ReadOnly        bool     `json:"readOnly"`
	DeclaredEffects []string `json:"declaredEffects"`
	Files           []string `json:"files"`
}

// StepOutputEnvelope is the JSON structure scripts write to $RH_OUTPUT_FILE.
type StepOutputEnvelope struct {
	Summary string         `json:"summary,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
	Effects []StepEffect   `json:"effects,omitempty"`
}

// StepEffect is a declarative side-effect emitted by a script and enforced by Go.
type StepEffect struct {
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload,omitempty"`
}

// EffectExecutionResult records the outcome of one dispatched StepEffect.
type EffectExecutionResult struct {
	Type    string         `json:"type"`
	Status  string         `json:"status"` // "ok" | "degraded" | "rejected" | "error"
	Message string         `json:"message,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

// LocalPreflightResult reports local script runtime readiness (especially bash.exe on Windows).
type LocalPreflightResult struct {
	Available             bool   `json:"available"`
	OS                    string `json:"os"`
	BashPath              string `json:"bashPath,omitempty"`
	NeedsAgentRewriteHint bool   `json:"needsAgentRewriteHint,omitempty"`
	Message               string `json:"message,omitempty"`
}

// --- Local SQLite State DTOs (mirroring Track A1 SQLite v15 tables cleanly) ---

type FlowBinding struct {
	Slug         string         `json:"slug"`
	Mode         string         `json:"mode"` // "static" | "dynamic"
	HostIDs      []string       `json:"hostIds"`
	Selector     map[string]any `json:"selector,omitempty"`
	Params       map[string]any `json:"params,omitempty"`
	CanaryFirst  bool           `json:"canaryFirst"`
	UpdatedAt    string         `json:"updatedAt,omitempty"`
}

type FlowSchedule struct {
	ID        string       `json:"id"`
	Slug      string       `json:"slug"`
	Name      string       `json:"name"`
	CronExpr  string       `json:"cronExpr"`
	Enabled   bool         `json:"enabled"`
	Binding   *FlowBinding `json:"binding,omitempty"`
	LastRunAt string       `json:"lastRunAt,omitempty"`
	NextRunAt string       `json:"nextRunAt,omitempty"`
	UpdatedAt string       `json:"updatedAt,omitempty"`
}

type FlowTrust struct {
	Slug                string `json:"slug"`
	CodeDigest          string `json:"codeDigest"`
	TrustedAt           string `json:"trustedAt"`
	TrustedSnapshotJSON string `json:"trustedSnapshotJson"`
	TrustMode           string `json:"trustMode"`      // "digest" | "agent_managed"
	TrustedBy           string `json:"trustedBy"`      // "user" | "user_edit" | "builtin_template" | "agent_session" | "agent_managed" | "agent_auto_ops"
	LastAppDigest       string `json:"lastAppDigest"`  // latest app-mediated codeDigest
	LastAppActor        string `json:"lastAppActor"`   // "user" | "agent" | "template" | "imported"
	ImportReviewed      bool   `json:"importReviewed"` // false on unreviewed .rhflow.zip import; sticky until explicit human TrustFlow
}

type FlowRunRecord struct {
	ID            string   `json:"id"`
	Slug          string   `json:"slug"`
	FlowName      string   `json:"flowName"`
	TriggerSource string   `json:"triggerSource"` // "manual" | "agent" | "cron" | "step_test" | "retry" | "resume"
	Status        string   `json:"status"`
	CodeDigest    string   `json:"codeDigest"`
	HostIDs       []string `json:"hostIds"`
	Summary       string   `json:"summary"`
	ErrorMessage  string   `json:"errorMessage,omitempty"`
	StartedAt     string   `json:"startedAt"`
	FinishedAt    string   `json:"finishedAt,omitempty"`
	CreatedAt     string   `json:"createdAt"`
}

type FlowRunStepRecord struct {
	ID              int64                   `json:"id,omitempty"`
	RunID           string                  `json:"runId"`
	Slug            string                  `json:"slug"`
	HostID          string                  `json:"hostId"`
	StepID          string                  `json:"stepId"`
	StepIndex       int                     `json:"stepIndex"`
	Kind            string                  `json:"kind"`
	Status          string                  `json:"status"`
	Summary         string                  `json:"summary"`
	Output          map[string]any          `json:"output,omitempty"`
	SecretsRefs     map[string]string       `json:"secretsRefs,omitempty"`
	Effects         []EffectExecutionResult `json:"effects,omitempty"`
	LogText         string                  `json:"logText,omitempty"`
	DurationMs      int64                   `json:"durationMs"`
	StartedAt       string                  `json:"startedAt"`
	FinishedAt      string                  `json:"finishedAt,omitempty"`
}

// --- Execution Engine Options & Results ---

type RunOptions struct {
	RunID                     string                    `json:"runId,omitempty"`
	Slug                      string                    `json:"slug"`
	TriggerSource             string                    `json:"triggerSource,omitempty"`
	HostIDs                   []string                  `json:"hostIds,omitempty"`
	Params                    map[string]any            `json:"params,omitempty"`
	CanaryFirst               bool                      `json:"canaryFirst,omitempty"`
	TrustApproved             bool                      `json:"trustApproved,omitempty"`
	ExpectedDigest            string                    `json:"expectedDigest,omitempty"`            // TOCTOU guard: verify live disk digest matches before executing
	AutoTrustBy               string                    `json:"autoTrustBy,omitempty"`               // provenance tag when TrustApproved=true ("user"|"agent_session"|"agent_managed"|"agent_auto_ops")
	AllowBuiltinTemplateTrust bool                      `json:"allowBuiltinTemplateTrust,omitempty"` // true for human UI/Cron runs; false for Agent mutating dispatch
	OnlyStepID                string                    `json:"onlyStepId,omitempty"`
	StartFromStepID           string                    `json:"startFromStepId,omitempty"`
	StartFromIndex            int                       `json:"startFromIndex,omitempty"`
	RetryRunID                string                    `json:"retryRunId,omitempty"`
	MaxConcurrency            int                       `json:"maxConcurrency,omitempty"`
	OverridePriorOutputs      map[string]map[string]any `json:"overridePriorOutputs,omitempty"` // stepId -> data map
}

type HostRunResult struct {
	HostID      string              `json:"hostId"`
	HostName    string              `json:"hostName,omitempty"`
	Status      string              `json:"status"`
	Error       string              `json:"error,omitempty"`
	FailedStep  string              `json:"failedStep,omitempty"`
	HostFacts   map[string]any      `json:"hostFacts,omitempty"`
	Diagnostics map[string]any      `json:"diagnostics,omitempty"`
	PriorSteps  []FlowRunStepRecord `json:"priorSteps,omitempty"`
	Steps       []FlowRunStepRecord `json:"steps"`
}

type RunResult struct {
	Run         FlowRunRecord            `json:"run"`
	Hosts       map[string]HostRunResult `json:"hosts"`
	Aggregate   []FlowRunStepRecord      `json:"aggregate,omitempty"`
	Artifacts   []map[string]any         `json:"artifacts,omitempty"`
	ReusedPrior bool                     `json:"reusedPrior,omitempty"`
}

// --- Clean Port Interfaces (Zero Circular Dependencies) ---

// HostInfo provides non-secret metadata for a target host.
type HostInfo struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Host        string            `json:"host"`
	Port        int               `json:"port"`
	Username    string            `json:"username"`
	Role        string            `json:"role,omitempty"`
	Region      string            `json:"region,omitempty"`
	Provider    string            `json:"provider,omitempty"`
	NetworkMode string            `json:"networkMode,omitempty"`
	PortRange   string            `json:"portRange,omitempty"`
	InternalIP  string            `json:"internalIp,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	AutoTags    map[string]string `json:"autoTags,omitempty"`
}

// SSHExecResult holds stdout/stderr/exit code from a remote SSH command.
type SSHExecResult struct {
	Stdout     string
	Stderr     string
	MetaOutput string `json:"-"`
	ExitCode   int
}

// SSHPort abstracts remote command execution and file transfer for script steps.
type SSHPort interface {
	ExecStream(ctx context.Context, hostID, command string, timeout time.Duration, mutating bool, onChunk func(stream, chunk string)) (SSHExecResult, error)
	UploadBytes(ctx context.Context, hostID, remotePath string, data []byte, mode uint32) error
	ReadFile(ctx context.Context, hostID, remotePath string, maxBytes int64) ([]byte, error)
	RemovePath(ctx context.Context, hostID, remotePath string) error
}

// FastSSHPort is an optional extension of SSHPort supporting stdin streaming
// and suppressed-trailer demuxing so remote script steps execute in a single SSH round-trip.
type FastSSHPort interface {
	SSHPort
	ExecStreamFast(ctx context.Context, hostID, command string, stdin io.Reader, suppressMarker string, timeout time.Duration, mutating bool, onChunk func(stream, chunk string)) (SSHExecResult, error)
}

// VaultPort seals flow-generated secrets into local encrypted Vault and scrubs logs.
type VaultPort interface {
	StoreFlowSecret(ctx context.Context, scope, label, secret string) (vaultRef string, err error)
	ResolveSecret(ctx context.Context, vaultRef string) (string, error)
	ScrubText(s string) string
	ScrubAny(v any) any
}

// HostPort updates host facts, IP quality, and auto-tags (strictly preserving manual tags_json).
type HostPort interface {
	GetHost(ctx context.Context, hostID string) (HostInfo, error)
	ListHosts(ctx context.Context) ([]HostInfo, error)
	UpdateHostFacts(ctx context.Context, hostID string, facts map[string]any) error
	UpdateHostIPQuality(ctx context.Context, hostID string, report map[string]any) error
	UpsertHostAutoTags(ctx context.Context, hostID string, dimTags map[string]string) error
}

// HostProbeCancelPort is an optional extension of HostPort allowing Runner to cancel
// any in-flight background host probe before starting flow steps on that host.
type HostProbeCancelPort interface {
	CancelHostProbe(hostID string)
}

// SubscriptionPort registers self-hosted nodes and runs subscription sync & publish.
type SubscriptionPort interface {
	UpsertFlowNode(ctx context.Context, hostID string, nodePayload map[string]any) (map[string]any, error)
	SyncAndPublish(ctx context.Context, profileID string, syncExternal bool) (map[string]any, error)
}

// HostPublicPortsLookupPort is an optional extension on SubscriptionPort that
// returns previously registered external NAT ports keyed by protocol ("vless", "anytls").
type HostPublicPortsLookupPort interface {
	LookupHostPublicPorts(ctx context.Context, hostID string) map[string]int
}

// ManagedSpeedtestRequest mirrors Track A1's RunManagedSingBoxSpeedtest input cleanly.
type ManagedSpeedtestRequest struct {
	DataDir                string `json:"dataDir"`
	HostID                 string `json:"hostId"`
	HostName               string `json:"hostName"`
	PublicHost             string `json:"publicHost"`
	PortRange              string `json:"portRange,omitempty"`
	PreferredNIC           string `json:"preferredNic,omitempty"`
	VLESSPort              int    `json:"vlessPort,omitempty"`
	VLESSFlow              string `json:"vlessFlow,omitempty"`
	VLESSFlowExplicit      bool   `json:"vlessFlowExplicit,omitempty"`
	VLESSSNI               string `json:"vlessSni,omitempty"`
	VLESSRealityPublicKey  string `json:"vlessRealityPublicKey,omitempty"`
	VLESSRealityShortID    string `json:"vlessRealityShortId,omitempty"`
	AnyTLSPort             int    `json:"anytlsPort,omitempty"`
	AnyTLSSNI              string `json:"anytlsSni,omitempty"`
	AnyTLSReality          *bool  `json:"anytlsReality,omitempty"`
	AnyTLSRealityPublicKey string `json:"anytlsRealityPublicKey,omitempty"`
	AnyTLSRealityShortID   string `json:"anytlsRealityShortId,omitempty"`
	Hy2Port                int    `json:"hy2Port,omitempty"`
	Hy2SNI                 string `json:"hy2Sni,omitempty"`
	Hy2CertPEM             string `json:"hy2CertPem,omitempty"`
	Hy2CertSHA256          string `json:"hy2CertSha256,omitempty"`
	VLESSUUIDRef           string `json:"vlessUuidRef,omitempty"`
	AnyTLSPassRef          string `json:"anytlsPassRef,omitempty"`
	Hy2PassRef             string `json:"hy2PassRef,omitempty"`
	RealityServer          string `json:"realityServer,omitempty"`
	RealityPublicKey       string `json:"realityPublicKey,omitempty"`
	RealityShortID         string `json:"realityShortId,omitempty"`
	TimeoutSec             int    `json:"timeoutSec,omitempty"`
}

// ManagedSpeedtestResult mirrors Track A1's real throughput speedtest + offline URI/QR payload.
type ManagedSpeedtestResult struct {
	Reachable          bool             `json:"reachable"`
	RecommendedPrimary string           `json:"recommendedPrimary"`
	PhysicalNIC        string           `json:"physicalNic,omitempty"`
	TunBypassVerified  bool             `json:"tunBypassVerified"`
	DownloadMbps       float64          `json:"downloadMbps"`
	LatencyMs          float64          `json:"latencyMs"`
	SpeedTag           string           `json:"speedTag,omitempty"`
	VLESSURI           string           `json:"vlessUri,omitempty"`
	AnyTLSURI          string           `json:"anytlsUri,omitempty"`
	Hy2URI             string           `json:"hy2Uri,omitempty"`
	QRPayload          string           `json:"qrPayload,omitempty"`
	Summary            string           `json:"summary"`
	Details            map[string]any   `json:"details,omitempty"`
	Protocols          []map[string]any `json:"protocols,omitempty"`
}

// CFSMVerifyRequest mirrors Track A1's VerifyCFSMMonitorHeartbeat request cleanly.
type CFSMVerifyRequest struct {
	PanelURL      string    `json:"panelUrl"`
	APISecretRef  string    `json:"apiSecretRef,omitempty"`
	HostID        string    `json:"hostId,omitempty"`
	HostName      string    `json:"hostName,omitempty"`
	PublicIP      string    `json:"publicIp,omitempty"`
	StartedAt     time.Time `json:"startedAt"`
	TimeoutSec    int       `json:"timeoutSec,omitempty"`
	PollInterval  int       `json:"pollIntervalSec,omitempty"`
}

// CFSMVerifyResult mirrors Track A1's VerifyCFSMMonitorHeartbeat response cleanly.
type CFSMVerifyResult struct {
	Online            bool     `json:"online"`
	MatchedBy         string   `json:"matchedBy,omitempty"`
	HostID            string   `json:"hostId,omitempty"`
	HostName          string   `json:"hostName,omitempty"`
	LatencyMs         int64    `json:"latencyMs,omitempty"`
	CPU               float64  `json:"cpu,omitempty"`
	Mem               float64  `json:"mem,omitempty"`
	ReportedAt        string   `json:"reportedAt,omitempty"`
	SourceEndpoint    string   `json:"sourceEndpoint,omitempty"`
	TroubleshootHints []string `json:"troubleshootHints,omitempty"`
	Error             string   `json:"error,omitempty"`
}

// ProbePort abstracts real managed sing-box speedtest & real CF-Server-Monitor heartbeat verification.
type ProbePort interface {
	RunManagedSingBoxSpeedtest(ctx context.Context, req ManagedSpeedtestRequest) (ManagedSpeedtestResult, error)
	VerifyCFSMMonitorHeartbeat(ctx context.Context, req CFSMVerifyRequest) (CFSMVerifyResult, error)
}

// FlowNodeSpeedtestRequest configures the read-only `app.speedtest` built-in step (single-stream default, no node.upsert).
type FlowNodeSpeedtestRequest struct {
	HostID         string   `json:"hostId,omitempty"`
	HostIDs        []string `json:"hostIds,omitempty"`
	NodeIDs        []string `json:"nodeIds,omitempty"`
	ScopeMode      string   `json:"scopeMode,omitempty"` // nodes | hosts | all_self_hosted
	Mode           string   `json:"mode,omitempty"`      // default "single"
	TargetGroup    string   `json:"targetGroup,omitempty"`
	CustomProbeURL string   `json:"customProbeUrl,omitempty"`
	UploadEnabled  bool     `json:"uploadEnabled"` // default false
	TriggerSource  string   `json:"triggerSource,omitempty"`
	QuotaBreakPct  float64  `json:"quotaBreakPct,omitempty"`
}

// FlowNodeSpeedtestItem captures one node's speed.skk.moe v2 benchmark outcome for Flow artifacts.
type FlowNodeSpeedtestItem struct {
	NodeID            string  `json:"nodeId"`
	NodeName          string  `json:"nodeName"`
	HostID            string  `json:"hostId,omitempty"`
	Protocol          string  `json:"protocol"`
	Mode              string  `json:"mode"`
	Reachable         bool    `json:"reachable"`
	SkippedQuota      bool    `json:"skippedQuota,omitempty"`
	IdleRTTMs         float64 `json:"idleRttMs"`
	JitterMs          float64 `json:"jitterMs"`
	LossPct           float64 `json:"lossPct"`
	SustainedDownMbps float64 `json:"sustainedDownMbps"`
	BufferbloatDownMs float64 `json:"bufferbloatDownMs"`
	SustainedUpMbps   float64 `json:"sustainedUpMbps"`
	BytesUsed         int64   `json:"bytesUsed"`
	Error             string  `json:"error,omitempty"`
}

// FlowNodeSpeedtestResult summarizes a batch/single `app.speedtest` step execution.
type FlowNodeSpeedtestResult struct {
	Mode       string                  `json:"mode"`
	TotalNodes int                     `json:"totalNodes"`
	Reachable  int                     `json:"reachable"`
	Skipped    int                     `json:"skipped"`
	Summary    string                  `json:"summary"`
	Items      []FlowNodeSpeedtestItem `json:"items"`
}

// NodeSpeedtestPort is an optional extension on ProbePort implementing `app.speedtest`.
type NodeSpeedtestPort interface {
	RunNodeSpeedtestBatch(ctx context.Context, req FlowNodeSpeedtestRequest) (FlowNodeSpeedtestResult, error)
}

// AgentJudgeRequest invokes a read-only AI judge step (per_host or aggregate).
type AgentJudgeRequest struct {
	FlowSlug  string         `json:"flowSlug"`
	FlowName  string         `json:"flowName"`
	RunID     string         `json:"runId"`
	StepID    string         `json:"stepId"`
	Scope     string         `json:"scope"` // per_host | aggregate
	HostID    string         `json:"hostId,omitempty"`
	Rule      string         `json:"rule"`
	Context   map[string]any `json:"context"`
}

// AgentJudgeResult is the strict structured decision returned by kind: agent.
type AgentJudgeResult struct {
	Decision string         `json:"decision"` // continue | stop | skip_next | pause_for_human
	Reason   string         `json:"reason"`
	Vars     map[string]any `json:"vars,omitempty"`
	ModelID  string         `json:"modelId,omitempty"`
}

// AgentJudgePort abstracts read-only LLM judgment for kind: agent steps.
type AgentJudgePort interface {
	Judge(ctx context.Context, req AgentJudgeRequest) (AgentJudgeResult, error)
}

// ConnectorPort invokes external connector HTTP APIs for app.api_call.
type ConnectorPort interface {
	CallAPI(ctx context.Context, connectorID, endpointID string, params map[string]any) (map[string]any, error)
}

// FlowStorePort abstracts SQLite v15/v16 local flow state persistence.
type FlowStorePort interface {
	GetTrust(ctx context.Context, slug string) (FlowTrust, bool, error)
	SaveTrust(ctx context.Context, trust FlowTrust) error
	DeleteTrust(ctx context.Context, slug string) error
	RecordAppWrite(ctx context.Context, slug, digest, actor string, importReviewed *bool) error
	SetTrustMode(ctx context.Context, slug, mode string) (FlowTrust, error)

	GetBinding(ctx context.Context, slug string) (FlowBinding, bool, error)
	SaveBinding(ctx context.Context, binding FlowBinding) error

	ListSchedules(ctx context.Context, slug string) ([]FlowSchedule, error)
	SaveSchedule(ctx context.Context, sched FlowSchedule) error
	DeleteSchedule(ctx context.Context, id string) error

	CreateRun(ctx context.Context, run FlowRunRecord) error
	UpdateRun(ctx context.Context, run FlowRunRecord) error
	GetRun(ctx context.Context, runID string) (FlowRunRecord, error)
	ListRuns(ctx context.Context, slug string, limit int) ([]FlowRunRecord, error)

	RecordRunStep(ctx context.Context, step FlowRunStepRecord) error
	ListRunSteps(ctx context.Context, runID, hostID string) ([]FlowRunStepRecord, error)
	ListLatestSuccessfulSteps(ctx context.Context, slug, hostID string) ([]FlowRunStepRecord, error)
}

// LegacyWorkflowRecord is the minimal read-only projection needed from legacy SQLite workflows.
type LegacyWorkflowRecord struct {
	ID             string
	Name           string
	Description    string
	IsOfficial     bool
	TemplateID     string
	DefinitionJSON string
}

// LegacyWorkflowStorePort reads legacy workflows for one-time idempotent startup migration.
type LegacyWorkflowStorePort interface {
	ListLegacyWorkflows(ctx context.Context) ([]LegacyWorkflowRecord, error)
}

// EventEmitter publishes live flow execution events to Wails / HTTP SSE.
type EventEmitter func(event string, data any)
