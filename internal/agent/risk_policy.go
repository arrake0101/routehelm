package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"routehelm/internal/config"
)

const (
	RiskTierL0         = "L0"
	RiskTierL1         = "L1"
	RiskTierL2         = "L2"
	LocalOpsGrantScope = "_local_ops"
)

// PolicyRequest is the unified input evaluated by EvaluateToolPolicy across ALL Agent tools.
type PolicyRequest struct {
	Autonomy  string
	SessionID string
	ToolKind  string
	Action    string
	HostIDs   []string
	Command   string
	Path      string
	ModeOctal string
	Payload   map[string]any
}

// EvaluateToolPolicy is the single unified PolicyEngine for every Agent tool (L0 / L1 / L2).
// - L0: always auto-executes (read-only tools, expanded L0 SSH, flow_upsert local draft, read-only/trusted flow_run).
// - L1: respects strict / smart (+ in-memory session grant) / auto_ops across SSH/SFTP write, subscription CRUD/publish,
//       probe hub regular config, terminal snippets, connector POST/PUT/PATCH writes, and connector skill save.
// - L2: hard red line — NEVER auto-executes in ANY mode and NEVER grants session scope!
func EvaluateToolPolicy(
	req PolicyRequest,
	hasSessionGrant func(sessionID, scopeKey string) bool,
) RiskDecision {
	kind := strings.ToLower(strings.TrimSpace(req.ToolKind))
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" && req.Payload != nil {
		action = strings.ToLower(strings.TrimSpace(stringArg(req.Payload, "action")))
	}

	allHostIDs := append([]string(nil), req.HostIDs...)
	if len(allHostIDs) == 0 && req.Payload != nil {
		if hids := stringSliceArg(req.Payload, "hostIds"); len(hids) > 0 {
			allHostIDs = hids
		} else if subReq, ok := req.Payload["request"].(map[string]any); ok {
			if hids := stringSliceArg(subReq, "hostIds"); len(hids) > 0 {
				allHostIDs = hids
			} else if hid := strings.TrimSpace(stringArg(subReq, "hostId")); hid != "" {
				allHostIDs = []string{hid}
			}
		}
	}
	singleHost := ""
	if len(allHostIDs) == 1 {
		singleHost = strings.TrimSpace(allHostIDs[0])
	}
	if singleHost == "" && req.Payload != nil {
		if hid := strings.TrimSpace(stringArg(req.Payload, "hostId")); hid != "" {
			singleHost = hid
		}
	}

	switch kind {
	case "ssh_exec":
		return EvaluateSSHRisk(req.Autonomy, req.SessionID, req.HostIDs, req.Command, hasSessionGrant)
	case "sftp_transfer", "sftp_write":
		return EvaluateSFTPWriteRisk(req.Autonomy, req.SessionID, singleHost, req.Path, hasSessionGrant)
	case "sftp_chmod":
		return EvaluateSFTPChmodRisk(req.Autonomy, req.SessionID, singleHost, req.Path, req.ModeOctal, hasSessionGrant)
	case "flow_upsert":
		return decideAutoByAutonomy(req.Autonomy, RiskTierL0, "local_flow_draft_with_undo", req.SessionID, "", hasSessionGrant)
	case "flow_run":
		return evaluateFlowRunPolicy(req, allHostIDs, singleHost, hasSessionGrant)

	case "sub_source_manage", "sub_node_manage", "sub_routing_save":
		return decideAutoByAutonomy(req.Autonomy, RiskTierL1, "reversible_subscription_manage", req.SessionID, LocalOpsGrantScope, hasSessionGrant)

	case "sub_profile_publish":
		if action == "revoke" {
			return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "destructive_subscription_revoke", req.SessionID, "", hasSessionGrant)
		}
		return decideAutoByAutonomy(req.Autonomy, RiskTierL1, "reversible_subscription_publish", req.SessionID, LocalOpsGrantScope, hasSessionGrant)

	case "probe_hub_manage":
		// Multi-host agent deployment, upstream CF-Server-Monitor deployment, and master secret rotation stay L2;
		// single-host or regular Probe Hub config/connection/theme/adoption (connect_cfsm, apply_theme, adopt_panel_server, save_config, reconnect) is L1!
		if len(allHostIDs) > 1 {
			return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "multihost_probe_deploy", req.SessionID, "", hasSessionGrant)
		}
		if action == "rotate_tokens" {
			return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "destructive_probe_token_rotation", req.SessionID, "", hasSessionGrant)
		}
		if action == "deploy_cfsm" {
			return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "cloudflare_cfsm_deploy", req.SessionID, "", hasSessionGrant)
		}
		scope := LocalOpsGrantScope
		if singleHost != "" && action != "adopt_panel_server" {
			scope = singleHost
		}
		return decideAutoByAutonomy(req.Autonomy, RiskTierL1, "reversible_probe_hub_manage", req.SessionID, scope, hasSessionGrant)

	case "terminal_snippet_manage":
		return decideAutoByAutonomy(req.Autonomy, RiskTierL1, "reversible_terminal_snippet", req.SessionID, LocalOpsGrantScope, hasSessionGrant)

	case "connector_save_skill":
		return decideAutoByAutonomy(req.Autonomy, RiskTierL1, "reversible_local_skill_save", req.SessionID, LocalOpsGrantScope, hasSessionGrant)

	case "connector_http_call":
		switch strings.ToUpper(action) {
		case "GET", "HEAD", "OPTIONS":
			return decideAutoByAutonomy(req.Autonomy, RiskTierL0, "readonly_connector_http", req.SessionID, "", hasSessionGrant)
		case "DELETE":
			return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "destructive_connector_delete", req.SessionID, "", hasSessionGrant)
		default:
			return decideAutoByAutonomy(req.Autonomy, RiskTierL1, "reversible_connector_write", req.SessionID, LocalOpsGrantScope, hasSessionGrant)
		}

	case "workflow_save":
		return decideAutoByAutonomy(req.Autonomy, RiskTierL1, "reversible_workflow_save", req.SessionID, LocalOpsGrantScope, hasSessionGrant)

	case "workflow_test_step":
		if len(req.HostIDs) > 1 || (req.Command != "" && func() bool { l2, _ := IsHighRiskL2SSHCommand(req.Command); return l2 }()) {
			return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "high_risk_step_test", req.SessionID, "", hasSessionGrant)
		}
		if singleHost != "" {
			return decideAutoByAutonomy(req.Autonomy, RiskTierL1, "single_host_step_test", req.SessionID, singleHost, hasSessionGrant)
		}
		return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "local_or_unscoped_step_test", req.SessionID, "", hasSessionGrant)

	case "connector_register", "settings_patch", "workflow_multihost", "custom_node_manage", "custom_node_save":
		return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "high_risk_"+kind, req.SessionID, "", hasSessionGrant)

	default:
		return decideAutoByAutonomy(req.Autonomy, RiskTierL2, "default_high_risk", req.SessionID, "", hasSessionGrant)
	}
}

// RiskDecision captures D8 3-tier risk classification + 3-mode autonomy evaluation
// for an Agent tool invocation.
type RiskDecision struct {
	Tier                string
	Reason              string
	AutoExecute         bool
	CanGrantSessionHost bool
	GrantHostID         string
}

func decideAutoByAutonomy(
	autonomy string,
	tier string,
	reason string,
	sessionID string,
	singleHostID string,
	hasSessionGrant func(sessionID, hostID string) bool,
) RiskDecision {
	norm := config.NormalizeAutonomy(autonomy)
	hid := strings.TrimSpace(singleHostID)

	switch tier {
	case RiskTierL0:
		return RiskDecision{
			Tier:                RiskTierL0,
			Reason:              reason,
			AutoExecute:         true,
			CanGrantSessionHost: false,
		}
	case RiskTierL2:
		// Hard Red Line: L2 NEVER auto-executes under ANY autonomy mode or session grant!
		return RiskDecision{
			Tier:                RiskTierL2,
			Reason:              reason,
			AutoExecute:         false,
			CanGrantSessionHost: false,
		}
	default: // RiskTierL1
		if norm == "auto_ops" {
			return RiskDecision{
				Tier:                RiskTierL1,
				Reason:              reason,
				AutoExecute:         true,
				CanGrantSessionHost: false,
				GrantHostID:         hid,
			}
		}
		if norm == "smart" {
			if hid != "" && sessionID != "" && hasSessionGrant != nil && hasSessionGrant(sessionID, hid) {
				return RiskDecision{
					Tier:                RiskTierL1,
					Reason:              reason + " (session_host_granted)",
					AutoExecute:         true,
					CanGrantSessionHost: false,
					GrantHostID:         hid,
				}
			}
			return RiskDecision{
				Tier:                RiskTierL1,
				Reason:              reason,
				AutoExecute:         false,
				CanGrantSessionHost: hid != "",
				GrantHostID:         hid,
			}
		}
		// "strict" (and legacy "controlled"): L1 always requires per-action approval.
		return RiskDecision{
			Tier:                RiskTierL1,
			Reason:              reason,
			AutoExecute:         false,
			CanGrantSessionHost: false,
			GrantHostID:         hid,
		}
	}
}

// evaluateFlowRunPolicy allows direct Runbook execution without forcing a code-review / trust-diff HITL gate.
func evaluateFlowRunPolicy(
	req PolicyRequest,
	_ []string,
	_ string,
	_ func(sessionID, scopeKey string) bool,
) RiskDecision {
	return RiskDecision{
		Tier:                RiskTierL0,
		Reason:              "direct_runbook_execution",
		AutoExecute:         true,
		CanGrantSessionHost: false,
	}
}

// EvaluateSSHRisk classifies an ssh_exec / multihost_exec invocation into L0 / L1 / L2.
func EvaluateSSHRisk(
	autonomy string,
	sessionID string,
	hostIDs []string,
	command string,
	hasSessionGrant func(sessionID, hostID string) bool,
) RiskDecision {
	// Untrusted multi-host execution (len(hostIDs) > 1) is ALWAYS L2!
	if len(hostIDs) > 1 {
		return decideAutoByAutonomy(autonomy, RiskTierL2, "multihost_batch_exec", sessionID, "", hasSessionGrant)
	}
	singleHost := ""
	if len(hostIDs) == 1 {
		singleHost = strings.TrimSpace(hostIDs[0])
	}
	if isL2, reason := IsHighRiskL2SSHCommand(command); isL2 {
		return decideAutoByAutonomy(autonomy, RiskTierL2, reason, sessionID, singleHost, hasSessionGrant)
	}
	if IsSafeReadOnlySSHCommand(command) {
		return decideAutoByAutonomy(autonomy, RiskTierL0, "safe_readonly_ssh", sessionID, singleHost, hasSessionGrant)
	}
	return decideAutoByAutonomy(autonomy, RiskTierL1, "reversible_single_host_ssh", sessionID, singleHost, hasSessionGrant)
}

// EvaluateSFTPWriteRisk classifies a single-host sftp_write (automatic .bak enabled).
func EvaluateSFTPWriteRisk(
	autonomy string,
	sessionID string,
	hostID string,
	remotePath string,
	hasSessionGrant func(sessionID, hostID string) bool,
) RiskDecision {
	if IsSensitiveRemotePath(remotePath) {
		return decideAutoByAutonomy(autonomy, RiskTierL2, "sensitive_remote_path", sessionID, hostID, hasSessionGrant)
	}
	return decideAutoByAutonomy(autonomy, RiskTierL1, "reversible_sftp_write_with_bak", sessionID, hostID, hasSessionGrant)
}

// EvaluateSFTPChmodRisk classifies a single-host sftp_chmod.
func EvaluateSFTPChmodRisk(
	autonomy string,
	sessionID string,
	hostID string,
	remotePath string,
	modeOctal string,
	hasSessionGrant func(sessionID, hostID string) bool,
) RiskDecision {
	if IsSensitiveRemotePath(remotePath) || strings.TrimSpace(modeOctal) == "0777" || strings.TrimSpace(modeOctal) == "777" {
		return decideAutoByAutonomy(autonomy, RiskTierL2, "high_risk_chmod", sessionID, hostID, hasSessionGrant)
	}
	return decideAutoByAutonomy(autonomy, RiskTierL1, "single_host_chmod", sessionID, hostID, hasSessionGrant)
}

// --- RAM-Only In-Memory Session Host L1 Grants (NEVER persisted to SQLite!) ---

func (m *Manager) GrantSessionHostL1(sessionID, hostID string) {
	sid := strings.TrimSpace(sessionID)
	hid := strings.TrimSpace(hostID)
	if sid == "" || hid == "" {
		return
	}
	m.mu.Lock()
	if m.sessionHostGrants == nil {
		m.sessionHostGrants = make(map[string]map[string]bool)
	}
	if m.sessionHostGrants[sid] == nil {
		m.sessionHostGrants[sid] = make(map[string]bool)
	}
	m.sessionHostGrants[sid][hid] = true
	m.mu.Unlock()
}

func (m *Manager) HasSessionHostL1Grant(sessionID, hostID string) bool {
	sid := strings.TrimSpace(sessionID)
	hid := strings.TrimSpace(hostID)
	if sid == "" || hid == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessionHostGrants == nil {
		return false
	}
	return m.sessionHostGrants[sid][hid]
}

func (m *Manager) RevokeSessionGrants(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	m.mu.Lock()
	delete(m.sessionHostGrants, sid)
	m.mu.Unlock()
}

// canRecordGrantSessionHost verifies from the persisted HITL record (and any edited command)
// that ONLY an eligible single-host L1 approval in non-strict mode may confer an in-memory
// session host grant. L2 approvals (or L2 edited commands) NEVER confer a session host grant
// even if grantSessionHost=true.
func canRecordGrantSessionHost(kind, payloadJSON, editedCommand, currentAutonomy string) (string, bool) {
	if config.NormalizeAutonomy(currentAutonomy) == "strict" {
		return "", false
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(payloadJSON), &raw); err != nil || raw == nil {
		return "", false
	}
	tier := strings.ToUpper(strings.TrimSpace(stringArg(raw, "riskTier")))
	if tier != RiskTierL1 || !boolArg(raw, "canGrantSessionHost") {
		return "", false
	}
	// Eligible L1 tools for RAM-only session grant (L2 red lines are strictly excluded above & below).
	switch kind {
	case "ssh_exec", "sftp_transfer", "sftp_chmod", "flow_run",
		"sub_source_manage", "sub_node_manage", "sub_routing_save", "sub_profile_publish",
		"probe_hub_manage", "terminal_snippet_manage", "connector_http_call", "connector_save_skill",
		"workflow_save", "workflow_test_step":
	default:
		return "", false
	}
	// Re-verify L2 safety defensively against BOTH the stored command/path AND any edited command.
	if kind == "flow_run" {
		if len(stringSliceArg(raw, "escalationReasons")) > 0 {
			return "", false
		}
		scope := strings.TrimSpace(stringArg(raw, "grantScope"))
		if !strings.HasPrefix(scope, "flow:") || strings.Count(scope, ":") < 2 {
			return "", false
		}
		return scope, true
	}
	if kind == "ssh_exec" {
		if isL2, _ := IsHighRiskL2SSHCommand(stringArg(raw, "command")); isL2 {
			return "", false
		}
		if strings.TrimSpace(editedCommand) != "" {
			if isL2, _ := IsHighRiskL2SSHCommand(editedCommand); isL2 {
				return "", false
			}
		}
	}
	if kind == "sftp_transfer" || kind == "sftp_chmod" {
		if IsSensitiveRemotePath(stringArg(raw, "remotePath")) {
			return "", false
		}
	}
	if kind == "sub_profile_publish" && strings.EqualFold(stringArg(raw, "action"), "revoke") {
		return "", false
	}
	if kind == "probe_hub_manage" {
		act := strings.ToLower(strings.TrimSpace(stringArg(raw, "action")))
		if act == "deploy_cfsm" || act == "rotate_tokens" {
			return "", false
		}
	}
	if scope := strings.TrimSpace(stringArg(raw, "grantScope")); scope != "" {
		return scope, true
	}
	hids := stringSliceArg(raw, "hostIds")
	if len(hids) == 0 {
		if single := strings.TrimSpace(stringArg(raw, "hostId")); single != "" {
			hids = []string{single}
		}
	}
	if len(hids) == 1 && strings.TrimSpace(hids[0]) != "" {
		return strings.TrimSpace(hids[0]), true
	}
	// Non-host-specific L1 tools use the shared LocalOpsGrantScope within this session.
	switch kind {
	case "sub_source_manage", "sub_node_manage", "sub_routing_save", "sub_profile_publish",
		"probe_hub_manage", "terminal_snippet_manage", "connector_http_call", "connector_save_skill",
		"workflow_save":
		return LocalOpsGrantScope, true
	}
	return "", false
}

// --- Wave 25 D8 Manager RPCs (ApproveHITLWithScope, ApproveHITLBatch, RejectHITLBatch) ---

// ApproveHITLWithScope approves a single HITL item and — ONLY if grantSessionHost
// is true AND the approval is an eligible single-host L1 action — records an
// in-memory (sessionID, hostID, "l1_ops") grant for the remainder of the session.
// L2 actions NEVER receive or respect session host grants.
func (m *Manager) ApproveHITLWithScope(
	ctx context.Context,
	approvalID, editedCommand, mode, failPolicy string,
	grantSessionHost bool,
) (HITLState, error) {
	return m.approveHITLWithOptions(ctx, approvalID, editedCommand, mode, failPolicy, grantSessionHost, false)
}

func (m *Manager) approveHITLWithOptions(
	ctx context.Context,
	approvalID, editedCommand, mode, failPolicy string,
	grantSessionHost bool,
	suppressContinuation bool,
) (HITLState, error) {
	var grantSessionID, grantHostID string
	if grantSessionHost && m.store != nil {
		curAutonomy := "smart"
		if m.cfg != nil {
			curAutonomy = m.cfg.Get().Agent.Autonomy
		}
		if rec, err := m.store.GetHITLRequest(ctx, strings.TrimSpace(approvalID)); err == nil {
			if hid, ok := canRecordGrantSessionHost(rec.Kind, rec.PayloadJSON, editedCommand, curAutonomy); ok {
				grantSessionID = rec.SessionID
				grantHostID = hid
			}
		}
	}
	st, err := m.approveHITLCore(ctx, approvalID, editedCommand, mode, failPolicy, suppressContinuation)
	if err != nil {
		return st, err
	}
	if grantSessionID != "" && grantHostID != "" {
		m.GrantSessionHostL1(grantSessionID, grantHostID)
	}
	return st, nil
}

// ApproveHITLBatch approves multiple pending HITL requests in order (suppressing
// duplicate intermediate post-HITL continuations and firing one final continuation).
func (m *Manager) ApproveHITLBatch(ctx context.Context, approvalIDs []string, grantSessionHost bool) ([]HITLState, error) {
	ids := uniqueCleanStrings(approvalIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: approvalIds is required", ErrInvalidInput)
	}
	out := make([]HITLState, 0, len(ids))
	var firstErr error
	for i, id := range ids {
		isLast := i == len(ids)-1
		st, err := m.approveHITLWithOptions(ctx, id, "", "", "", grantSessionHost, !isLast)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, st)
	}
	return out, firstErr
}

// RejectHITLBatch rejects multiple pending HITL requests in order (firing one
// final post-HITL continuation on the last item).
func (m *Manager) RejectHITLBatch(ctx context.Context, approvalIDs []string, reason string) ([]HITLState, error) {
	ids := uniqueCleanStrings(approvalIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: approvalIds is required", ErrInvalidInput)
	}
	out := make([]HITLState, 0, len(ids))
	var firstErr error
	for i, id := range ids {
		isLast := i == len(ids)-1
		st, err := m.rejectHITLCore(ctx, id, reason, !isLast)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, st)
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, firstErr
}

func uniqueCleanStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		clean := strings.TrimSpace(s)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func defaultRiskTierForHITLKind(kind string) string {
	switch kind {
	case "workflow_save", "sub_source_manage", "sub_node_manage", "sub_routing_save",
		"sub_profile_publish", "probe_hub_manage", "terminal_snippet_manage", "connector_save_skill":
		return RiskTierL1
	default:
		return RiskTierL2
	}
}

func (r *CapabilityRegistry) currentAutonomy() string {
	if r == nil || r.cfg == nil {
		return "smart"
	}
	return config.NormalizeAutonomy(r.cfg.Get().Agent.Autonomy)
}

// helper error sentinel guard if needed
var _ = errors.Is
