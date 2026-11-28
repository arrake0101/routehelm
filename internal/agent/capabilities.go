package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/config"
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
	store        *store.Store
	vault        *vault.Vault
	cfg          *config.Manager
	sshPort      SSHPort
	workflowPort WorkflowPort
	updaterPort  UpdaterPort
	listLog      func(category, query string, limit int) []LogEntryView
	emitFn       func(event string, data any)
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
		store:   st,
		vault:   v,
		cfg:     cfg,
		sshPort: sshPort,
		listLog: listLog,
		emitFn:  emitFn,
	}
}

func (r *CapabilityRegistry) ListCapabilities(cfg config.Settings) []CapabilityMeta {
	caps := cfg.Agent.Capabilities
	return []CapabilityMeta{
		{Key: "uiNav", ToolNames: []string{"ui_nav"}, Enabled: caps.UINav, RiskTier: "low", ManualOnly: true},
		{Key: "settingsPatch", ToolNames: []string{"settings_patch"}, Enabled: caps.SettingsPatch, RiskTier: "tiered", ManualOnly: true},
		{Key: "vpsRead", ToolNames: []string{"vps_facts_read", "probe_doh"}, Enabled: caps.VPSRead, RiskTier: "read-only", ManualOnly: true},
		{Key: "logSearch", ToolNames: []string{"logs_search"}, Enabled: caps.LogSearch, RiskTier: "read-only", ManualOnly: true},
		{Key: "workflowEdit", ToolNames: []string{"workflow_draft"}, Enabled: caps.WorkflowEdit, RiskTier: "medium", ManualOnly: true},
		{Key: "workflowDispatch", ToolNames: []string{"workflow_run", "multihost_exec"}, Enabled: caps.WorkflowDispatch, RiskTier: "high", ManualOnly: true},
		{Key: "sshExec", ToolNames: []string{"ssh_exec"}, Enabled: caps.SSHExec, RiskTier: "high", ManualOnly: true},
		{Key: "sftpTransfer", ToolNames: []string{"sftp_read", "sftp_write"}, Enabled: caps.SFTPTransfer, RiskTier: "high", ManualOnly: true},
	}
}

// ToolDefinitions returns ONLY tools whose capability switches are currently enabled.
func (r *CapabilityRegistry) ToolDefinitions(cfg config.Settings) []LLMToolDef {
	caps := cfg.Agent.Capabilities
	var defs []LLMToolDef

	if caps.UINav {
		defs = append(defs, LLMToolDef{
			Name:        "ui_nav",
			Description: "Navigate or filter RouteHelm UI panels without modifying persisted state",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"route":  map[string]any{"type": "string"},
					"hostId": map[string]any{"type": "string"},
					"tab":    map[string]any{"type": "string"},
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
	if caps.WorkflowEdit {
		defs = append(defs, LLMToolDef{
			Name:        "workflow_draft",
			Description: "Create or update an unsaved workflow canvas hot-preview draft",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"workflowId": map[string]any{"type": "string"},
					"summary":    map[string]any{"type": "string"},
					"nodes":      map[string]any{"type": "array"},
				},
			},
		})
	}
	if caps.WorkflowDispatch {
		defs = append(defs,
			LLMToolDef{
				Name:        "workflow_run",
				Description: "Propose running a saved workflow across target hosts (parallel/serial/canary) gated by HITL approval",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workflowId": map[string]any{"type": "string"},
						"hostIds":    map[string]any{"type": "array"},
						"strategy":   map[string]any{"type": "string"},
						"failPolicy": map[string]any{"type": "string"},
					},
					"required": []string{"workflowId"},
				},
			},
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

	defs = append(defs, LLMToolDef{
		Name:        "updater_check",
		Description: "Read-only check for RouteHelm updates, release channel, version, and changelog (never downloads or restarts)",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	})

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
	Result       any
	ReadOnly     bool
	PendingHITL  *HITLState
	ApprovalPart *UIMessagePart
	DurationMs   int64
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
				}
			}
			out := map[string]any{
				"hostId":    h.ID,
				"name":      h.Name,
				"status":    h.Status,
				"lastRttMs": h.LastRTTMs,
				"zeroWrite": h.ZeroWrite,
				"facts":     json.RawMessage(nonEmptyJSON(h.FactsJSON)),
				"probe":     probeRes,
			}
			return toolExecOutcome{
				Result:     r.scrubAny(out),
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
			summaries = append(summaries, map[string]any{
				"hostId":    h.ID,
				"name":      h.Name,
				"status":    h.Status,
				"lastRttMs": h.LastRTTMs,
				"zeroWrite": h.ZeroWrite,
			})
		}
		return toolExecOutcome{
			Result:     r.scrubAny(map[string]any{"hosts": summaries}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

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
		directive := r.scrubAny(args)
		if r.emitFn != nil {
			r.emitFn("agent:ui_nav", directive)
		}
		return toolExecOutcome{
			Result:     map[string]any{"ok": true, "nav": directive},
			ReadOnly:   false,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil

	case "workflow_draft":
		if !caps.WorkflowEdit {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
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
			_, _ = r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
				ID:          approvalID,
				RunID:       runID,
				SessionID:   sessionID,
				Kind:        "settings_patch",
				Status:      "pending",
				Summary:     cleanCard.Summary,
				PayloadJSON: string(payloadJSON),
				ExpiresAt:   cleanCard.ExpiresAt,
			})
			state := &HITLState{
				ApprovalID: approvalID,
				RunID:      runID,
				SessionID:  sessionID,
				Kind:       "settings_patch",
				Status:     "pending",
				Summary:    cleanCard.Summary,
				DiffCard:   cleanCard,
			}
			part := &UIMessagePart{
				Type:           "approval-request",
				ApprovalID:     approvalID,
				ApprovalKind:   "settings_patch",
				Summary:        cleanCard.Summary,
				Risk:           "high",
				ApprovalStatus: "pending",
				DiffCard:       cleanCard,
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

	case "ssh_exec", "multihost_exec", "workflow_run":
		if name == "ssh_exec" && !caps.SSHExec {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
		}
		if (name == "multihost_exec" || name == "workflow_run") && !caps.WorkflowDispatch {
			return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
		}
		workflowID := stringArg(args, "workflowId")
		command := r.scrubText(stringArg(args, "command"))
		if name == "workflow_run" && workflowID == "" && command == "" {
			return toolExecOutcome{}, errors.New("INVALID_ARGS: workflow_run requires workflowId or command")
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
		summary := fmt.Sprintf("SSH exec on %d host(s): %s", len(hostIDs), command)
		if workflowID != "" {
			summary = fmt.Sprintf("Workflow plan %s (%s / %s) on %d host(s)", workflowID, mode, failPolicy, len(hostIDs))
		} else if kind == "workflow_multihost" {
			summary = fmt.Sprintf("Multi-host (%s / %s) on %d host(s): %s", mode, failPolicy, len(hostIDs), command)
		}
		payloadObj := map[string]any{
			"command":    command,
			"workflowId": workflowID,
			"hostIds":    hostIDs,
			"mode":       mode,
			"failPolicy": failPolicy,
			"matrix":     matrix,
		}
		payloadJSON, _ := json.Marshal(r.scrubAny(payloadObj))
		_, _ = r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
			ID:          approvalID,
			RunID:       runID,
			SessionID:   sessionID,
			Kind:        kind,
			Status:      "pending",
			Summary:     summary,
			PayloadJSON: string(payloadJSON),
			ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
		})

		state := &HITLState{
			ApprovalID: approvalID,
			RunID:      runID,
			SessionID:  sessionID,
			Kind:       kind,
			Status:     "pending",
			Summary:    summary,
			Command:    command,
			HostIDs:    hostIDs,
			Mode:       mode,
			FailPolicy: failPolicy,
			Matrix:     matrix,
		}
		part := &UIMessagePart{
			Type:           "approval-request",
			ApprovalID:     approvalID,
			ApprovalKind:   kind,
			Summary:        summary,
			Risk:           "high",
			ApprovalStatus: "pending",
			Command:        command,
			HostIDs:        hostIDs,
			Mode:           mode,
			FailPolicy:     failPolicy,
			Matrix:         matrix,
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
		approvalID := "hitl_" + uuid.NewString()[:12]
		summary := fmt.Sprintf("SFTP write %s:%s (.bak backup enabled)", hostID, remotePath)
		payloadJSON, _ := json.Marshal(map[string]any{
			"hostIds":    []string{hostID},
			"remotePath": remotePath,
			"content":    content,
		})
		_, _ = r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
			ID:          approvalID,
			RunID:       runID,
			SessionID:   sessionID,
			Kind:        "sftp_transfer",
			Status:      "pending",
			Summary:     summary,
			PayloadJSON: string(payloadJSON),
			ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
		})
		state := &HITLState{
			ApprovalID: approvalID,
			RunID:      runID,
			SessionID:  sessionID,
			Kind:       "sftp_transfer",
			Status:     "pending",
			Summary:    summary,
			RemotePath: remotePath,
			HostIDs:    []string{hostID},
		}
		part := &UIMessagePart{
			Type:           "approval-request",
			ApprovalID:     approvalID,
			ApprovalKind:   "sftp_transfer",
			Summary:        summary,
			Risk:           "high",
			ApprovalStatus: "pending",
			RemotePath:     remotePath,
			HostIDs:        []string{hostID},
		}
		return toolExecOutcome{
			Result:       map[string]any{"status": "pending_hitl", "approvalId": approvalID},
			PendingHITL:  state,
			ApprovalPart: part,
			DurationMs:   time.Since(start).Milliseconds(),
		}, nil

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
