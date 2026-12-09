package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"time"

	"github.com/google/uuid"
	"routehelm/internal/config"
	"routehelm/internal/store"
)

func (r *CapabilityRegistry) execSSHOrWorkflowRun(ctx context.Context, sessionID, runID, name string, defaultHostIDs []string, cfg config.Settings, caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if name == "ssh_exec" && !caps.SSHExec {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
	}
	if (name == "multihost_exec" || name == "workflow_run") && !caps.WorkflowDispatch {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
	}
	workflowID := stringArg(args, "workflowId")
	command := r.scrubText(stringArg(args, "command"))
	if (name == "multihost_exec" || (name == "workflow_run" && workflowID == "" && command != "")) && !caps.SSHExec {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
	}
	if name == "workflow_run" && workflowID == "" && command == "" {
		return toolExecOutcome{}, errors.New("INVALID_ARGS: workflow_run requires workflowId or command")
	}
	if name == "workflow_run" && workflowID != "" {
		if w25 := r.resolveWorkflowWave25Port(); w25 != nil {
			return r.execTrustAwareWorkflowRun(ctx, w25, workflowID, args, cfg, start)
		}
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

	sshDecision := RiskDecision{Tier: RiskTierL2, Reason: "workflow_multihost"}
	if workflowID == "" {
		sshDecision = EvaluateSSHRisk(cfg.Agent.Autonomy, sessionID, hostIDs, command, r.hasSessionGrant)
		if sshDecision.AutoExecute && r.sshPort != nil {
			if len(hostIDs) == 1 {
				execRes, eerr := r.sshPort.ExecCommand(ctx, hostIDs[0], command, ExecBridgeOpts{
					Timeout:        30 * time.Second,
					MaxOutputBytes: 64 * 1024,
					Mutating:       sshDecision.Tier != RiskTierL0,
				})
				if eerr != nil {
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(eerr.Error()))
				}
				return toolExecOutcome{
					Result: r.sanitizeAgentResult(map[string]any{
						"hostId":       hostIDs[0],
						"command":      r.scrubText(command),
						"exitCode":     execRes.ExitCode,
						"stdout":       r.scrubText(execRes.Stdout),
						"stderr":       r.scrubText(execRes.Stderr),
						"durationMs":   execRes.DurationMs,
						"truncated":    execRes.Truncated,
						"riskTier":     sshDecision.Tier,
						"autoExecuted": true,
					}),
					ReadOnly:   sshDecision.Tier == RiskTierL0,
					DurationMs: time.Since(start).Milliseconds(),
				}, nil
			}
			if len(hostIDs) > 1 && sshDecision.Tier == RiskTierL0 {
				results := make([]map[string]any, 0, len(hostIDs))
				for _, hid := range hostIDs {
					execRes, eerr := r.sshPort.ExecCommand(ctx, hid, command, ExecBridgeOpts{
						Timeout:        30 * time.Second,
						MaxOutputBytes: 64 * 1024,
						Mutating:       false,
					})
					if eerr != nil {
						results = append(results, map[string]any{
							"hostId": hid,
							"error":  r.scrubText(eerr.Error()),
						})
						continue
					}
					results = append(results, map[string]any{
						"hostId":     hid,
						"exitCode":   execRes.ExitCode,
						"stdout":     r.scrubText(execRes.Stdout),
						"stderr":     r.scrubText(execRes.Stderr),
						"durationMs": execRes.DurationMs,
						"truncated":  execRes.Truncated,
					})
				}
				return toolExecOutcome{
					Result: r.sanitizeAgentResult(map[string]any{
						"hostIds":      hostIDs,
						"command":      r.scrubText(command),
						"results":      results,
						"riskTier":     RiskTierL0,
						"autoExecuted": true,
					}),
					ReadOnly:   true,
					DurationMs: time.Since(start).Milliseconds(),
				}, nil
			}
		}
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
	var summary string
	if workflowID != "" {
		if len(matrix) == 1 {
			summary = fmt.Sprintf("Run workflow %s on %s", workflowID, matrix[0].HostName)
		} else {
			summary = fmt.Sprintf("Run workflow %s (%s / %s) on %d hosts", workflowID, mode, failPolicy, len(hostIDs))
		}
	} else if len(matrix) == 1 {
		summary = fmt.Sprintf("Run SSH command on %s", matrix[0].HostName)
	} else if kind == "workflow_multihost" {
		summary = fmt.Sprintf("Run SSH command on %d hosts (%s / %s)", len(hostIDs), mode, failPolicy)
	} else {
		summary = fmt.Sprintf("Run SSH command on %d hosts", len(hostIDs))
	}
	payloadObj := map[string]any{
		"command":             command,
		"workflowId":          workflowID,
		"sourceTool":          name,
		"hostIds":             hostIDs,
		"mode":                mode,
		"failPolicy":          failPolicy,
		"matrix":              matrix,
		"riskTier":            sshDecision.Tier,
		"riskReason":          sshDecision.Reason,
		"canGrantSessionHost": sshDecision.CanGrantSessionHost,
	}
	if rawInputs, ok := args["inputs"].(map[string]any); ok && len(rawInputs) > 0 {
		inputsCopy := cloneAgentJSONMap(rawInputs)
		if boolArg(args, "skipProbeIfUnready") {
			inputsCopy["skipProbeIfUnready"] = true
		}
		payloadObj["inputs"] = inputsCopy
	} else if boolArg(args, "skipProbeIfUnready") {
		payloadObj["inputs"] = map[string]any{"skipProbeIfUnready": true}
	}
	payloadJSON, _ := json.Marshal(r.scrubAny(payloadObj))
	if _, herr := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		RunID:       runID,
		SessionID:   sessionID,
		Kind:        kind,
		Status:      "pending",
		Summary:     summary,
		PayloadJSON: string(payloadJSON),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); herr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("persist %s HITL request: %w", kind, herr)
	}

	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                kind,
		Status:              "pending",
		Summary:             summary,
		RiskTier:            sshDecision.Tier,
		RiskReason:          sshDecision.Reason,
		CanGrantSessionHost: sshDecision.CanGrantSessionHost,
		Command:             command,
		HostIDs:             hostIDs,
		Mode:                mode,
		FailPolicy:          failPolicy,
		Matrix:              matrix,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        kind,
		Summary:             summary,
		Risk:                "high",
		RiskTier:            sshDecision.Tier,
		RiskReason:          sshDecision.Reason,
		CanGrantSessionHost: sshDecision.CanGrantSessionHost,
		ApprovalStatus:      "pending",
		Command:             command,
		HostIDs:             hostIDs,
		Mode:                mode,
		FailPolicy:          failPolicy,
		Matrix:              matrix,
	}
	return toolExecOutcome{
		Result:       map[string]any{"status": "pending_hitl", "approvalId": approvalID, "command": command},
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execSFTPRead(ctx context.Context, defaultHostIDs []string, caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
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
	if IsSensitiveRemotePath(remotePath) {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("SENSITIVE_PATH_BLOCKED: reading sensitive auth/credential path %q is forbidden via auto-read sftp_read", r.scrubText(remotePath))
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
}

func (r *CapabilityRegistry) execSFTPWrite(ctx context.Context, sessionID, runID string, defaultHostIDs []string, cfg config.Settings, caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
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

	// Wave 25 D8: L1 (reversible single-host .bak write) vs L2 (sensitive auth/credential path)
	sftpDecision := EvaluateSFTPWriteRisk(cfg.Agent.Autonomy, sessionID, hostID, remotePath, r.hasSessionGrant)
	if sftpDecision.AutoExecute && r.sshPort != nil {
		saveRes, serr := r.sshPort.SaveTextFile(ctx, hostID, remotePath, content, true)
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
		}
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"hostId":       hostID,
				"path":         r.scrubText(saveRes.Path),
				"backupPath":   r.scrubText(saveRes.BackupPath),
				"bytes":        saveRes.Bytes,
				"riskTier":     sftpDecision.Tier,
				"autoExecuted": true,
			}),
			ReadOnly:   false,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	hostName := hostID
	if r.store != nil {
		if h, err := r.store.GetHost(ctx, hostID); err == nil && h.Name != "" {
			hostName = h.Name
		}
	}
	baseName := path.Base(remotePath)
	if baseName == "" || baseName == "." || baseName == "/" {
		baseName = remotePath
	}
	approvalID := "hitl_" + uuid.NewString()[:12]
	summary := fmt.Sprintf("Write remote file on %s (%s)", hostName, baseName)
	payloadJSON, _ := json.Marshal(map[string]any{
		"hostIds":             []string{hostID},
		"remotePath":          remotePath,
		"content":             content,
		"riskTier":            sftpDecision.Tier,
		"riskReason":          sftpDecision.Reason,
		"canGrantSessionHost": sftpDecision.CanGrantSessionHost,
	})
	if _, herr := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		RunID:       runID,
		SessionID:   sessionID,
		Kind:        "sftp_transfer",
		Status:      "pending",
		Summary:     summary,
		PayloadJSON: string(payloadJSON),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); herr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("persist sftp_transfer HITL request: %w", herr)
	}
	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                "sftp_transfer",
		Status:              "pending",
		Summary:             summary,
		RiskTier:            sftpDecision.Tier,
		RiskReason:          sftpDecision.Reason,
		CanGrantSessionHost: sftpDecision.CanGrantSessionHost,
		RemotePath:          remotePath,
		HostIDs:             []string{hostID},
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        "sftp_transfer",
		Summary:             summary,
		Risk:                "high",
		RiskTier:            sftpDecision.Tier,
		RiskReason:          sftpDecision.Reason,
		CanGrantSessionHost: sftpDecision.CanGrantSessionHost,
		ApprovalStatus:      "pending",
		RemotePath:          remotePath,
		HostIDs:             []string{hostID},
	}
	return toolExecOutcome{
		Result:       map[string]any{"status": "pending_hitl", "approvalId": approvalID},
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}
