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

func (m *Manager) checkCapabilityForHITL(kind, sourceTool string, hasWorkflowID, hasExecCmd bool) error {
	caps := m.cfg.Get().Agent.Capabilities
	switch kind {
	case "settings_patch":
		if !caps.SettingsPatch {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (settingsPatch)", ErrCapabilityDisabled)
		}
	case "sftp_transfer", "sftp_chmod":
		if !caps.SFTPTransfer {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (sftpTransfer)", ErrCapabilityDisabled)
		}
	case "ssh_exec":
		if !caps.SSHExec {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
		}
	case "workflow_multihost":
		if hasWorkflowID || sourceTool == "workflow_run" {
			if !caps.WorkflowDispatch {
				return fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
			}
		} else {
			if !caps.SSHExec {
				return fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
			}
			if sourceTool == "multihost_exec" && !caps.WorkflowDispatch {
				return fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
			}
		}
	case "workflow_rescue":
		if hasExecCmd && !caps.SSHExec {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
		}
	case "connector_register", "connector_http_call", "connector_save_skill":
		if !caps.APIConnectors {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (apiConnectors)", ErrCapabilityDisabled)
		}
	case "custom_node_save", "workflow_save", "custom_node_manage":
		if !caps.WorkflowEdit {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (workflowEdit)", ErrCapabilityDisabled)
		}
	case "sub_source_manage", "sub_node_manage", "sub_routing_save", "sub_profile_publish":
		if !caps.SubscriptionManage {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (subscriptionManage)", ErrCapabilityDisabled)
		}
	case "flow_run", "workflow_test_step":
		if !caps.WorkflowDispatch {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (workflowDispatch)", ErrCapabilityDisabled)
		}
	case "probe_hub_manage", "terminal_snippet_manage":
		if !caps.VPSManage {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (vpsManage)", ErrCapabilityDisabled)
		}
	}
	return nil
}

func (m *Manager) ApproveHITL(ctx context.Context, approvalID, editedCommand, mode, failPolicy string) (HITLState, error) {
	return m.approveHITLCore(ctx, approvalID, editedCommand, mode, failPolicy, false)
}

func (m *Manager) approveHITLCore(ctx context.Context, approvalID, editedCommand, mode, failPolicy string, suppressContinuation bool) (HITLState, error) {
	rec, err := m.store.GetHITLRequest(ctx, approvalID)
	if err != nil {
		return HITLState{}, fmt.Errorf("%w: %s", ErrApprovalNotFound, approvalID)
	}
	if rec.Status == "rejected" || rec.Status == "completed" {
		return hitlRecordToState(rec), nil
	}

	// Pre-check current capability toggles before claiming so revoked capabilities fail fast without mutating state.
	var metaProbe struct {
		Command    string `json:"command"`
		WorkflowID string `json:"workflowId"`
		SourceTool string `json:"sourceTool"`
	}
	_ = json.Unmarshal([]byte(rec.PayloadJSON), &metaProbe)
	hasExecCmd := strings.TrimSpace(editedCommand) != "" || strings.TrimSpace(metaProbe.Command) != ""
	if err := m.checkCapabilityForHITL(rec.Kind, metaProbe.SourceTool, metaProbe.WorkflowID != "", hasExecCmd); err != nil {
		return HITLState{}, err
	}

	// Atomically claim the pending HITL record (enforcing ExpiresAt) so concurrent clicks can never double-execute.
	claimed, claimErr := m.store.ClaimHITLRequest(ctx, rec.ID, time.Now().UTC())
	if claimErr != nil {
		if errors.Is(claimErr, store.ErrHITLAlreadyClaimed) {
			if cur, gerr := m.store.GetHITLRequest(ctx, rec.ID); gerr == nil {
				if cur.Status == "completed" || cur.Status == "rejected" {
					return hitlRecordToState(cur), nil
				}
				if cur.Status == "expired" {
					st := hitlRecordToState(cur)
					m.emit("agent:hitl", st)
					m.updateApprovalPartInSession(ctx, cur.SessionID, st)
				}
			}
			return HITLState{}, fmt.Errorf("%w: approval %s is already executing or expired", store.ErrHITLAlreadyClaimed, rec.ID)
		}
		return HITLState{}, claimErr
	}
	rec = claimed

	// Revert the claim if pre-flight validation fails before any irreversible execution occurs.
	revertClaim := true
	defer func() {
		if revertClaim {
			_ = m.store.RevertHITLClaim(context.Background(), rec.ID)
		}
	}()

	switch rec.Kind {
	case "settings_patch":
		var payload struct {
			PatchToken string                   `json:"patchToken"`
			DiffCard   *config.HITLApprovalCard `json:"diffCard"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		tok := strings.TrimSpace(payload.PatchToken)
		if tok == "" && payload.DiffCard != nil && !strings.HasPrefix(payload.DiffCard.Token, "[REDACTED") {
			tok = strings.TrimSpace(payload.DiffCard.Token)
		}
		if tok == "" {
			return HITLState{}, fmt.Errorf("%w: missing settings diff card token", ErrInvalidInput)
		}
		next, err := m.cfg.ApprovePatch(tok)
		if err != nil {
			return HITLState{}, err
		}
		revertClaim = false
		resJSON, _ := json.Marshal(map[string]any{"applied": true})
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		m.emit("settings:updated", next)
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	case "sftp_transfer":
		var payload struct {
			HostIDs    []string `json:"hostIds"`
			RemotePath string   `json:"remotePath"`
			Content    string   `json:"content"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		if len(payload.HostIDs) == 0 {
			return HITLState{}, fmt.Errorf("%w: missing hostId", ErrInvalidInput)
		}
		saveRes, err := m.sshPort.SaveTextFile(ctx, payload.HostIDs[0], payload.RemotePath, payload.Content, true)
		if err != nil {
			// Claim reverts to pending so the user can retry after fixing connectivity; keep run waiting_hitl.
			return HITLState{}, err
		}
		revertClaim = false
		resJSON, _ := json.Marshal(m.scrubAny(saveRes))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	case "ssh_exec", "workflow_multihost":
		// Validate command is non-empty when edited
		var p struct {
			Command        string         `json:"command"`
			WorkflowID     string         `json:"workflowId"`
			WorkflowRunID  string         `json:"workflowRunId"`
			WorkflowNodeID string         `json:"workflowNodeId"`
			Inputs         map[string]any `json:"inputs"`
			HostIDs        []string       `json:"hostIds"`
			Mode           string         `json:"mode"`
			FailPolicy     string         `json:"failPolicy"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if p.WorkflowID != "" && m.workflowPort != nil {
			effMode := strings.TrimSpace(mode)
			if effMode == "" {
				effMode = p.Mode
			}
			effFP := strings.TrimSpace(failPolicy)
			if effFP == "" {
				effFP = p.FailPolicy
			}
			var wfRes map[string]any
			var werr error
			if len(p.Inputs) > 0 {
				wfRes, werr = m.workflowPort.RunApprovedWorkflowWithInputs(ctx, p.WorkflowID, p.Inputs, p.HostIDs, effMode, effFP)
			} else {
				wfRes, werr = m.workflowPort.RunApprovedWorkflow(ctx, p.WorkflowID, p.HostIDs, effMode, effFP)
			}
			if werr != nil {
				// Claim reverts to pending so the user can retry; keep run waiting_hitl.
				return HITLState{}, werr
			}
			revertClaim = false
			resJSON, _ := json.Marshal(m.scrubAny(wfRes))
			rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
			}
			st := hitlRecordToState(rec)
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
			if !suppressContinuation {
				m.startPostHITLContinuation(rec, st, true, "")
			}
			return st, nil
		}
		if editedCommand != "" && strings.TrimSpace(editedCommand) == "" {
			return HITLState{}, fmt.Errorf("%w: edited command cannot be whitespace", ErrInvalidInput)
		}
		if strings.TrimSpace(editedCommand) == "" && strings.TrimSpace(p.Command) == "" {
			return HITLState{}, fmt.Errorf("%w: command cannot be empty", ErrInvalidInput)
		}
		st, execErr := m.executeMultiHostHITL(ctx, rec, editedCommand, mode, failPolicy)
		if execErr == nil {
			revertClaim = false
			if !st.CanaryPending {
				if updatedRec, gerr := m.store.GetHITLRequest(ctx, rec.ID); gerr == nil {
					if !suppressContinuation {
						m.startPostHITLContinuation(updatedRec, st, true, "")
					}
				} else {
					if !suppressContinuation {
						m.startPostHITLContinuation(rec, st, true, "")
					}
				}
			}
		}
		return st, execErr

	case "workflow_rescue":
		var p struct {
			Command        string   `json:"command"`
			WorkflowID     string   `json:"workflowId"`
			WorkflowRunID  string   `json:"workflowRunId"`
			WorkflowNodeID string   `json:"workflowNodeId"`
			HostIDs        []string `json:"hostIds"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if editedCommand != "" && strings.TrimSpace(editedCommand) == "" {
			return HITLState{}, fmt.Errorf("%w: edited command cannot be whitespace", ErrInvalidInput)
		}
		execCmd := strings.TrimSpace(editedCommand)
		if execCmd == "" {
			execCmd = strings.TrimSpace(p.Command)
		}
		var st HITLState
		var runErr error
		if execCmd != "" {
			st, runErr = m.executeMultiHostHITL(ctx, rec, editedCommand, mode, failPolicy)
			if runErr != nil {
				return st, runErr
			}
		} else {
			resJSON, _ := json.Marshal(map[string]any{"resumed": true})
			rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
			st = hitlRecordToState(rec)
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		}
		revertClaim = false
		m.mu.Lock()
		cb := m.workflowHITLCb
		m.mu.Unlock()
		if cb != nil && p.WorkflowRunID != "" {
			// Check whether command execution failed
			approvedOK := true
			for _, row := range st.Matrix {
				if row.Status == "fail" {
					approvedOK = false
					break
				}
			}
			cb(ctx, rec.ID, p.WorkflowRunID, p.WorkflowNodeID, approvedOK, execCmd, st.Error)
		}
		return st, nil

	case "connector_register":
		var p struct {
			ConnectorID     string                     `json:"connectorId"`
			Name            string                     `json:"name"`
			BaseURL         string                     `json:"baseUrl"`
			AllowedHosts    []string                   `json:"allowedHosts"`
			AuthType        string                     `json:"authType"`
			AuthDescription string                     `json:"authDescription"`
			DefaultHeaders  map[string]string          `json:"defaultHeaders"`
			SecretPaths     []string                   `json:"secretPaths"`
			DocURL          string                     `json:"docUrl"`
			PlaybookSkill   string                     `json:"playbookSkill"`
			Playbook        string                     `json:"playbook"`
			Endpoints       []config.ConnectorEndpoint `json:"endpoints"`
			RequiresSecret  bool                       `json:"requiresSecret"`
			SecretRef       string                     `json:"secretRef"`
			Notes           string                     `json:"notes"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if err := m.ValidateConnectorNetworkPolicy(p.BaseURL, p.AllowedHosts); err != nil {
			return HITLState{}, err
		}

		// If connector does not require a secret (or already references a valid vault://connector/ handle), persist immediately!
		if !p.RequiresSecret || strings.TrimSpace(p.SecretRef) != "" {
			cleanRef := strings.TrimSpace(p.SecretRef)
			if cleanRef != "" {
				if !vault.HasScopePrefix(cleanRef, vault.ScopeConnector) {
					return HITLState{}, fmt.Errorf("%w: connector secretRef %q must be under vault://connector/", ErrInvalidInput, cleanRef)
				}
				if _, _, rerr := m.vault.Resolve(ctx, cleanRef); rerr != nil {
					return HITLState{}, fmt.Errorf("invalid connector secretRef %s: %w", cleanRef, rerr)
				}
			}
			playbookSkill := strings.ToLower(strings.TrimSpace(p.PlaybookSkill))
			if strings.TrimSpace(p.Playbook) != "" {
				if playbookSkill == "" && IsValidSkillSlug(p.ConnectorID) {
					playbookSkill = p.ConnectorID
				}
				if IsValidSkillSlug(playbookSkill) {
					cleanPlaybook := m.scrubText(strings.TrimSpace(p.Playbook))
					title := strings.TrimSpace(p.Name)
					if title == "" {
						title = playbookSkill
					}
					if _, serr := SaveUserSkill(m.homeDir, playbookSkill, title+" Playbook", "Reusable connector playbook for "+title, cleanPlaybook); serr != nil {
						return HITLState{}, serr
					}
					m.invalidateSkillsCache()
					m.reloadSkills()
				}
			}
			nextSettings, savedConn, _, uerr := m.cfg.UpsertConnectorWithRev(config.ConnectorConfig{
				ID:              p.ConnectorID,
				Name:            p.Name,
				BaseURL:         p.BaseURL,
				AllowedHosts:    p.AllowedHosts,
				AuthType:        p.AuthType,
				AuthDescription: p.AuthDescription,
				DefaultHeaders:  p.DefaultHeaders,
				SecretRef:       cleanRef,
				SecretPaths:     p.SecretPaths,
				DocURL:          p.DocURL,
				PlaybookSkill:   playbookSkill,
				Endpoints:       p.Endpoints,
				Enabled:         true,
				Notes:           p.Notes,
			})
			if uerr != nil {
				return HITLState{}, uerr
			}
			revertClaim = false
			resJSON, _ := json.Marshal(m.scrubAny(map[string]any{
				"status":        "registered",
				"connectorId":   savedConn.ID,
				"name":          savedConn.Name,
				"baseUrl":       savedConn.BaseURL,
				"allowedHosts":  savedConn.AllowedHosts,
				"secretRef":     savedConn.SecretRef,
				"vaultStored":   savedConn.SecretRef != "",
				"docUrl":        savedConn.DocURL,
				"playbookSkill": savedConn.PlaybookSkill,
				"endpointCount": len(savedConn.Endpoints),
			}))
			rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
			}
			m.emit("settings:updated", nextSettings)
			st := hitlRecordToState(rec)
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
			if !suppressContinuation {
				m.startPostHITLContinuation(rec, st, true, "")
			}
			return st, nil
		}

		// Seamless blocking inline Vault capture: pause in awaiting_secret_input (kind: connector_secret)
		if !m.cfg.Get().Agent.Capabilities.VaultInput {
			return HITLState{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
		}
		revertClaim = false
		resJSON, _ := json.Marshal(map[string]any{
			"status":      "awaiting_secret_input",
			"connectorId": p.ConnectorID,
			"name":        p.Name,
		})
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)

		draft := &SecretPromptConnectorDraft{
			ConnectorID:     p.ConnectorID,
			Name:            p.Name,
			BaseURL:         p.BaseURL,
			AllowedHosts:    p.AllowedHosts,
			AuthType:        p.AuthType,
			AuthDescription: p.AuthDescription,
			DefaultHeaders:  p.DefaultHeaders,
			SecretPaths:     p.SecretPaths,
			DocURL:          p.DocURL,
			PlaybookSkill:   p.PlaybookSkill,
			Playbook:        p.Playbook,
			Endpoints:       p.Endpoints,
			Notes:           p.Notes,
		}
		spPayload, _ := json.Marshal(m.scrubAny(map[string]any{
			"connectorDraft": draft,
		}))
		spRec, sperr := m.store.CreateSecretPrompt(ctx, m.vault, store.AgentSecretPromptRecord{
			RunID:         rec.RunID,
			SessionID:     rec.SessionID,
			ToolCallID:    "hitl_" + rec.ID,
			ToolName:      "connector_register",
			Kind:          "connector_secret",
			Status:        "awaiting_secret_input",
			Label:         FormatConnectorSecretLabel(p.Name),
			Description:   p.AuthDescription,
			VaultPrefix:   "vault://connector/",
			AllowExisting: true,
			PayloadJSON:   string(spPayload),
			ExpiresAt:     time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339),
		})
		if sperr != nil {
			return st, sperr
		}
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "awaiting_secret_input", "")
		}
		spState := secretPromptRecordToState(spRec)
		spPart := UIMessagePart{
			Type:         "secret-input-request",
			SecretPrompt: &spState,
		}
		msgID := m.appendPartToApprovalMessage(ctx, rec.SessionID, rec.ID, spPart)
		m.emit("agent:stream", StreamEvent{
			SessionID: rec.SessionID,
			RunID:     rec.RunID,
			MessageID: msgID,
			EventType: "part",
			Part:      &spPart,
		})
		m.emit("agent:secret_prompt", spState)
		return st, nil

	case "connector_http_call":
		var p struct {
			Prepared PreparedHTTPCall `json:"prepared"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if p.Prepared.ConnectorID == "" || p.Prepared.URL == "" {
			return HITLState{}, fmt.Errorf("%w: missing prepared connector HTTP call", ErrInvalidInput)
		}
		if strings.TrimSpace(p.Prepared.SessionID) == "" {
			p.Prepared.SessionID = rec.SessionID
		}
		conn, ok := m.cfg.GetConnector(p.Prepared.ConnectorID)
		if !ok {
			return HITLState{}, fmt.Errorf("%w: %s", config.ErrConnectorNotFound, p.Prepared.ConnectorID)
		}
		execRes, execErr := m.connectors.ExecuteHTTPCall(ctx, m.vault, conn, p.Prepared)
		if execErr != nil {
			// Mark failed rather than reverting to pending so mutating POST/DELETE requests are never blindly double-sent.
			revertClaim = false
			scrubbedErr := m.scrubText(execErr.Error())
			failJSON, _ := json.Marshal(map[string]any{"error": scrubbedErr})
			failedRec, rerr := m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "failed", string(failJSON))
			if rerr == nil {
				rec = failedRec
			} else {
				rec.Status = "failed"
				rec.ResultJSON = string(failJSON)
			}
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "failed", scrubbedErr)
			}
			st := hitlRecordToState(rec)
			st.Status = "failed"
			st.Error = scrubbedErr
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
			return HITLState{}, execErr
		}
		revertClaim = false
		resJSON, _ := json.Marshal(m.scrubAny(execRes))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	case "connector_save_skill":
		var p struct {
			Slug        string `json:"slug"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Content     string `json:"content"`
			TargetPath  string `json:"targetPath"`
			ConnectorID string `json:"connectorId"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		cleanContent := m.scrubText(p.Content)
		if _, serr := SaveUserSkill(m.homeDir, p.Slug, p.Title, p.Description, cleanContent); serr != nil {
			// Claim reverts to pending so the user can retry after fixing disk/permission error; keep run waiting_hitl.
			return HITLState{}, serr
		}
		revertClaim = false
		m.invalidateSkillsCache()
		m.reloadSkills()
		resPayload := map[string]any{
			"status": "saved",
			"slug":   p.Slug,
			"title":  p.Title,
			"path":   p.TargetPath,
		}
		if cid := strings.ToLower(strings.TrimSpace(p.ConnectorID)); cid != "" && m.cfg != nil {
			if nextSettings, _, _, uerr := m.cfg.UpdateConnectorMetadataWithRev(cid, "", p.Slug, nil, false); uerr == nil {
				m.emit("settings:updated", nextSettings)
				resPayload["linkedConnectorId"] = cid
			}
		}
		resJSON, _ := json.Marshal(m.scrubAny(resPayload))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	case "custom_node_save":
		if m.workflowPort == nil {
			return HITLState{}, errors.New("workflow manager unavailable")
		}
		var p struct {
			Node map[string]any `json:"node"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if p.Node == nil {
			return HITLState{}, fmt.Errorf("%w: missing custom node payload", ErrInvalidInput)
		}
		saved, serr := m.workflowPort.SaveAgentCustomNode(ctx, p.Node)
		if serr != nil {
			return HITLState{}, serr
		}
		revertClaim = false
		resPayload := map[string]any{
			"status":     "saved",
			"customNode": m.scrubAny(saved),
		}
		resJSON, _ := json.Marshal(m.scrubAny(resPayload))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	case "sub_source_manage", "sub_node_manage", "sub_routing_save", "sub_profile_publish",
		"probe_hub_manage", "workflow_save", "custom_node_manage":
		resPayload, werr := m.executeApprovedManagedHITL(ctx, rec)
		if werr != nil {
			return HITLState{}, werr
		}
		revertClaim = false
		resJSON, _ := json.Marshal(m.sanitizeAgentResult(resPayload))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	case "terminal_snippet_manage", "sftp_chmod":
		resPayload, werr := m.executeApprovedWave22HITL(ctx, rec)
		if werr != nil {
			return HITLState{}, werr
		}
		revertClaim = false
		resJSON, _ := json.Marshal(m.sanitizeAgentResult(resPayload))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	case "flow_run":
		if m.flowAgentPort == nil {
			return HITLState{}, errors.New("flow v2 port unavailable")
		}
		var p struct {
			Slug       string              `json:"slug"`
			RunRequest FlowAgentRunRequest `json:"runRequest"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if strings.TrimSpace(p.RunRequest.Slug) == "" {
			p.RunRequest.Slug = strings.TrimSpace(p.Slug)
		}
		if p.RunRequest.Slug == "" {
			return HITLState{}, fmt.Errorf("%w: missing flow slug in flow_run approval", ErrInvalidInput)
		}
		resPayload, ferr := m.flowAgentPort.TrustAndRunFlow(ctx, p.RunRequest)
		if ferr != nil {
			return HITLState{}, ferr
		}
		revertClaim = false
		resJSON, _ := json.Marshal(m.sanitizeAgentResult(resPayload))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	case "workflow_test_step":
		resPayload, werr := m.executeApprovedWave23HITL(ctx, rec)
		if werr != nil {
			return HITLState{}, werr
		}
		revertClaim = false
		resJSON, _ := json.Marshal(m.sanitizeAgentResult(resPayload))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		if !suppressContinuation {
			m.startPostHITLContinuation(rec, st, true, "")
		}
		return st, nil

	default:
		return HITLState{}, fmt.Errorf("%w: unsupported HITL kind %s", ErrInvalidInput, rec.Kind)
	}
}

func (m *Manager) RejectHITL(ctx context.Context, approvalID, reason string) (HITLState, error) {
	return m.rejectHITLCore(ctx, approvalID, reason, false)
}

func (m *Manager) rejectHITLCore(ctx context.Context, approvalID, reason string, suppressContinuation bool) (HITLState, error) {
	rec, err := m.store.GetHITLRequest(ctx, approvalID)
	if err != nil {
		return HITLState{}, fmt.Errorf("%w: %s", ErrApprovalNotFound, approvalID)
	}
	if rec.Status == "rejected" || rec.Status == "completed" {
		return hitlRecordToState(rec), nil
	}
	// Atomically claim (including expired cards so users can dismiss stale approvals cleanly) to prevent concurrent approve/reject races.
	claimed, claimErr := m.store.ClaimHITLRequestForReject(ctx, rec.ID)
	if claimErr != nil {
		if errors.Is(claimErr, store.ErrHITLAlreadyClaimed) {
			if cur, gerr := m.store.GetHITLRequest(ctx, rec.ID); gerr == nil && (cur.Status == "completed" || cur.Status == "rejected") {
				return hitlRecordToState(cur), nil
			}
			return HITLState{}, fmt.Errorf("%w: approval %s is already executing", store.ErrHITLAlreadyClaimed, rec.ID)
		}
		return HITLState{}, claimErr
	}
	rec = claimed
	if rec.Kind == "settings_patch" {
		var payload struct {
			PatchToken string                   `json:"patchToken"`
			DiffCard   *config.HITLApprovalCard `json:"diffCard"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		tok := strings.TrimSpace(payload.PatchToken)
		if tok == "" && payload.DiffCard != nil && !strings.HasPrefix(payload.DiffCard.Token, "[REDACTED") {
			tok = strings.TrimSpace(payload.DiffCard.Token)
		}
		if tok != "" {
			_ = m.cfg.RejectPatch(tok)
		}
	}
	if isManagedHITLKind(rec.Kind) {
		m.cleanupRejectedManagedHITL(rec)
	}
	resJSON, _ := json.Marshal(map[string]any{"rejected": true, "reason": m.scrubText(reason)})
	rec, err = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "rejected", string(resJSON))
	if err != nil {
		_ = m.store.RevertHITLClaim(context.Background(), rec.ID)
		return HITLState{}, err
	}
	if rec.RunID != "" {
		_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "rejected", "")
	}
	st := hitlRecordToState(rec)
	m.emit("agent:hitl", st)
	m.updateApprovalPartInSession(ctx, rec.SessionID, st)
	if rec.Kind == "workflow_rescue" || rec.Kind == "workflow_multihost" {
		var p struct {
			WorkflowRunID  string `json:"workflowRunId"`
			WorkflowNodeID string `json:"workflowNodeId"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		m.mu.Lock()
		cb := m.workflowHITLCb
		m.mu.Unlock()
		if cb != nil && p.WorkflowRunID != "" {
			cb(ctx, rec.ID, p.WorkflowRunID, p.WorkflowNodeID, false, "", reason)
		}
	}
	if !suppressContinuation && (rec.Kind == "ssh_exec" || rec.Kind == "sftp_transfer" || rec.Kind == "settings_patch" || rec.Kind == "workflow_multihost" ||
		rec.Kind == "connector_register" || rec.Kind == "connector_http_call" || rec.Kind == "connector_save_skill" || rec.Kind == "custom_node_save" ||
		isManagedHITLKind(rec.Kind) || isWave22HITLKind(rec.Kind) || isWave23HITLKind(rec.Kind)) {
		m.startPostHITLContinuation(rec, st, false, reason)
	}
	return st, nil
}

func (m *Manager) startPostHITLContinuation(rec store.AgentHITLRecord, st HITLState, approved bool, rejectReason string) {
	if strings.TrimSpace(rec.SessionID) == "" || strings.TrimSpace(rec.RunID) == "" {
		return
	}
	contID := "cont_" + uuid.NewString()[:12]
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	timeout := m.continuationTimeout
	if timeout <= 0 {
		timeout = defaultContinuationTimeout
	}
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)
	m.activeRunSeq++
	ar := &activeRun{
		id:             contID,
		sessionID:      rec.SessionID,
		isContinuation: true,
		createdSeq:     m.activeRunSeq,
		cancel:         cancel,
		done:           make(chan struct{}),
	}
	m.activeRuns[contID] = ar
	m.mu.Unlock()

	go m.executePostHITLContinuation(runCtx, ar, rec, st, approved, rejectReason)
}

func (m *Manager) executePostHITLContinuation(
	ctx context.Context,
	ar *activeRun,
	rec store.AgentHITLRecord,
	st HITLState,
	approved bool,
	rejectReason string,
) {
	defer func() {
		ar.cancel()
		m.mu.Lock()
		delete(m.activeRuns, ar.id)
		m.mu.Unlock()
		close(ar.done)
	}()

	start := time.Now()
	if m.isClosed() {
		return
	}
	releaseSem, semErr := m.acquireSessionRunSem(ctx, rec.SessionID)
	if semErr != nil {
		if errors.Is(semErr, context.Canceled) && !m.isClosed() {
			m.emit("agent:stream", StreamEvent{
				SessionID:  rec.SessionID,
				RunID:      ar.id,
				EventType:  "aborted",
				StopReason: "aborted",
			})
		}
		return
	}
	defer releaseSem()
	if m.isClosed() {
		return
	}

	cfg := m.cfg.Get()
	sessionID := rec.SessionID
	var providerID, modelID string
	var sessionHostIDs []string
	var lastUserPrompt string
	if sess, err := m.store.GetChatSession(ctx, sessionID); err == nil {
		providerID = sess.ProviderID
		modelID = sess.ModelID
		_ = json.Unmarshal([]byte(sess.HostIDsJSON), &sessionHostIDs)
	}
	if msgs, err := m.store.ListChatMessages(ctx, sessionID, false); err == nil {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" && strings.TrimSpace(msgs[i].PlainText) != "" {
				lastUserPrompt = msgs[i].PlainText
				break
			}
		}
	}

	replyLocale := "en-US"
	if m.i18nEng != nil {
		replyLocale = m.i18nEng.ResolveAgentReplyLocale(cfg.Agent.ReplyLanguage, cfg.UI.Locale, lastUserPrompt)
	}

	assistantMsg, err := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
		SessionID:  sessionID,
		Role:       "assistant",
		PartsJSON:  "[]",
		PlainText:  "",
		ProviderID: providerID,
		ModelID:    modelID,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) && !m.isClosed() {
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				EventType:  "aborted",
				StopReason: "aborted",
			})
		}
		return
	}

	m.emit("agent:stream", StreamEvent{
		SessionID: sessionID,
		RunID:     ar.id,
		MessageID: assistantMsg.ID,
		EventType: "start",
	})

	llmMsgs := m.buildLLMMessages(ctx, sessionID, replyLocale, nil)
	toolCallID := "hitl_" + st.ApprovalID
	toolName := rec.Kind
	if toolName == "workflow_multihost" {
		toolName = "multihost_exec"
	} else if toolName == "sftp_transfer" {
		toolName = "sftp_write"
	}
	toolArgs := m.scrubText(strings.TrimSpace(rec.PayloadJSON))
	if toolArgs == "" {
		toolArgs = "{}"
	}
	var outcomeObj map[string]any
	if approved {
		outcomeObj = map[string]any{
			"approvalId": st.ApprovalID,
			"kind":       rec.Kind,
			"status":     st.Status,
			"summary":    m.scrubText(st.Summary),
		}
		if st.EditedCommand != "" {
			outcomeObj["command"] = m.scrubText(st.EditedCommand)
		} else if st.Command != "" {
			outcomeObj["command"] = m.scrubText(st.Command)
		}
		if st.RemotePath != "" {
			outcomeObj["remotePath"] = m.scrubText(st.RemotePath)
		}
		if len(st.Matrix) > 0 {
			outcomeObj["matrix"] = m.scrubAny(st.Matrix)
		}
		if rec.ResultJSON != "" {
			var parsed any
			if json.Unmarshal([]byte(rec.ResultJSON), &parsed) == nil {
				outcomeObj["result"] = m.scrubAny(parsed)
			}
		}
	} else {
		outcomeObj = map[string]any{
			"approvalId": st.ApprovalID,
			"kind":       rec.Kind,
			"status":     "rejected",
			"rejected":   true,
			"reason":     m.scrubText(rejectReason),
			"summary":    m.scrubText(st.Summary),
		}
	}
	outcomeBytes, _ := json.Marshal(m.scrubAny(outcomeObj))

	llmMsgs = append(llmMsgs,
		LLMMessage{
			Role: "assistant",
			ToolCalls: []LLMToolCall{{
				ID:        toolCallID,
				Name:      toolName,
				Arguments: toolArgs,
			}},
		},
		LLMMessage{
			Role:       "tool",
			ToolCallID: toolCallID,
			Content:    m.scrubText(string(outcomeBytes)),
		},
	)

	m.runContinuationToolLoop(
		ctx,
		ar,
		sessionID,
		providerID,
		modelID,
		sessionHostIDs,
		assistantMsg,
		llmMsgs,
		start,
		func() string { return m.buildPostHITLFallbackSummary(replyLocale, rec, st, approved, rejectReason) },
	)
}

func (m *Manager) buildPostHITLFallbackSummary(
	replyLocale string,
	rec store.AgentHITLRecord,
	st HITLState,
	approved bool,
	rejectReason string,
) string {
	isZh := strings.HasPrefix(strings.ToLower(replyLocale), "zh")
	if !approved {
		if isZh {
			if strings.TrimSpace(rejectReason) != "" {
				return fmt.Sprintf("已拒绝此次操作（%s）。原因：%s。未对目标主机或配置做任何写入。", m.scrubText(st.Summary), m.scrubText(rejectReason))
			}
			return fmt.Sprintf("已拒绝此次操作（%s），未对目标主机或配置做任何写入。", m.scrubText(st.Summary))
		}
		if strings.TrimSpace(rejectReason) != "" {
			return fmt.Sprintf("Rejected action (%s): %s. No changes were written.", m.scrubText(st.Summary), m.scrubText(rejectReason))
		}
		return fmt.Sprintf("Rejected action (%s). No changes were written.", m.scrubText(st.Summary))
	}

	switch rec.Kind {
	case "settings_patch":
		if isZh {
			return "配置变更已确认并成功保存到 `settings.json`。"
		}
		return "Settings change approved and saved to `settings.json`."
	case "sftp_transfer":
		target := m.scrubText(st.RemotePath)
		if isZh {
			return fmt.Sprintf("远端文件 `%s` 已写入完成（原文件已自动生成 `.bak` 备份）。", target)
		}
		return fmt.Sprintf("Remote file `%s` saved with automatic `.bak` backup.", target)
	case "connector_register":
		if isZh {
			return fmt.Sprintf("外部服务连接器已注册完成（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("External API connector registered (%s).", m.scrubText(st.Summary))
	case "connector_http_call":
		if isZh {
			return fmt.Sprintf("已确认并完成外部服务 API 请求（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and completed external API request (%s).", m.scrubText(st.Summary))
	case "connector_save_skill":
		if isZh {
			return fmt.Sprintf("已确认并保存复用技能文件（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and saved reusable playbook (%s).", m.scrubText(st.Summary))
	case "custom_node_save":
		if isZh {
			return fmt.Sprintf("已确认并注册自定义工作流节点（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and registered custom workflow node (%s).", m.scrubText(st.Summary))
	case "sub_source_manage", "sub_node_manage", "sub_routing_save", "sub_profile_publish":
		if isZh {
			return fmt.Sprintf("已确认并完成节点与订阅变更（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and completed subscription action (%s).", m.scrubText(st.Summary))
	case "probe_hub_manage":
		if isZh {
			return fmt.Sprintf("已确认并完成探针中枢操作（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and completed Probe Hub action (%s).", m.scrubText(st.Summary))
	case "workflow_save":
		if isZh {
			return fmt.Sprintf("已确认并持久化工作流变更（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and saved workflow changes (%s).", m.scrubText(st.Summary))
	case "custom_node_manage":
		if isZh {
			return fmt.Sprintf("已确认并更新步骤库自定义节点（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and updated Step Library custom node (%s).", m.scrubText(st.Summary))
	case "terminal_snippet_manage":
		if isZh {
			return fmt.Sprintf("已确认并更新 SSH 终端快捷指令库（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and updated SSH terminal snippets (%s).", m.scrubText(st.Summary))
	case "sftp_chmod":
		target := m.scrubText(st.RemotePath)
		if isZh {
			return fmt.Sprintf("已确认并修改远端路径 `%s` 的文件权限（%s）。", target, m.scrubText(st.Command))
		}
		return fmt.Sprintf("Approved and updated permissions for `%s` (%s).", target, m.scrubText(st.Command))
	case "flow_run":
		if isZh {
			return fmt.Sprintf("已信任并执行流程（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Trusted and executed flow (%s).", m.scrubText(st.Summary))
	case "workflow_test_step":
		if isZh {
			return fmt.Sprintf("已确认并完成工作流单步试跑（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and completed single-step workflow test (%s).", m.scrubText(st.Summary))
	default:
		if len(st.Matrix) > 0 {
			passed, failed, skipped := 0, 0, 0
			for _, row := range st.Matrix {
				switch row.Status {
				case "pass":
					passed++
				case "fail":
					failed++
				case "skipped":
					skipped++
				}
			}
			cmd := st.EditedCommand
			if cmd == "" {
				cmd = st.Command
			}
			cmd = m.scrubText(cmd)
			if isZh {
				return fmt.Sprintf("命令 `%s` 执行结束：通过 %d 台，失败 %d 台，跳过 %d 台。", cmd, passed, failed, skipped)
			}
			return fmt.Sprintf("Command `%s` finished: %d passed, %d failed, %d skipped.", cmd, passed, failed, skipped)
		}
		if isZh {
			return fmt.Sprintf("已批准并完成执行：%s。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and completed: %s.", m.scrubText(st.Summary))
	}
}

func (m *Manager) WaitAllContinuations(ctx context.Context) error {
	for {
		m.mu.Lock()
		var ch chan struct{}
		for _, r := range m.activeRuns {
			if r.isContinuation {
				ch = r.done
				break
			}
		}
		m.mu.Unlock()
		if ch == nil {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (m *Manager) updateApprovalPartInSession(ctx context.Context, sessionID string, st HITLState) {
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msg.PartsJSON), &parts); err != nil {
			continue
		}
		updated := false
		for j := range parts {
			if parts[j].Type == "approval-request" && parts[j].ApprovalID == st.ApprovalID {
				parts[j].ApprovalStatus = st.Status
				if st.EditedCommand != "" {
					parts[j].EditedCommand = st.EditedCommand
				}
				if st.Mode != "" {
					parts[j].Mode = st.Mode
				}
				if st.FailPolicy != "" {
					parts[j].FailPolicy = st.FailPolicy
				}
				if len(st.Matrix) > 0 {
					parts[j].Matrix = st.Matrix
				}
				updated = true
			}
		}
		if updated {
			b, _ := json.Marshal(m.scrubAny(parts))
			msg.PartsJSON = string(b)
			_ = m.store.UpdateChatMessage(ctx, m.vault, msg)
			return
		}
	}
}

func (m *Manager) findApprovalMessageID(ctx context.Context, sessionID, approvalID string) string {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(approvalID) == "" {
		return ""
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msgs[i].PartsJSON), &parts); err != nil {
			continue
		}
		for _, p := range parts {
			if p.Type == "approval-request" && p.ApprovalID == approvalID {
				return msgs[i].ID
			}
		}
	}
	return ""
}

func (m *Manager) appendPartToApprovalMessage(ctx context.Context, sessionID, approvalID string, newPart UIMessagePart) string {
	if strings.TrimSpace(sessionID) == "" || m.store == nil {
		return ""
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msg.PartsJSON), &parts); err != nil {
			continue
		}
		found := false
		for _, p := range parts {
			if p.Type == "approval-request" && p.ApprovalID == approvalID {
				found = true
				break
			}
		}
		if found {
			parts = append(parts, newPart)
			b, _ := json.Marshal(m.scrubAny(parts))
			msg.PartsJSON = string(b)
			_ = m.store.UpdateChatMessage(ctx, m.vault, msg)
			return msg.ID
		}
	}
	// Fallback: append a fresh assistant message carrying the part so UI & DB stay consistent.
	b, _ := json.Marshal(m.scrubAny([]UIMessagePart{newPart}))
	created, cerr := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
		SessionID: sessionID,
		Role:      "assistant",
		PartsJSON: string(b),
	})
	if cerr != nil {
		return ""
	}
	return created.ID
}
