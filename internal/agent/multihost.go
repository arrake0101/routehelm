package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"routehelm/internal/store"
)

type multiHostPayload struct {
	Command       string                `json:"command"`
	EditedCommand string                `json:"editedCommand,omitempty"`
	WorkflowID    string                `json:"workflowId,omitempty"`
	HostIDs       []string              `json:"hostIds"`
	Mode          string                `json:"mode"`       // "parallel" | "serial" | "canary"
	FailPolicy    string                `json:"failPolicy"` // "stop_on_error" | "continue_on_error"
	Matrix        []MultiHostHostStatus `json:"matrix"`
	CanaryDone    bool                  `json:"canaryDone,omitempty"`
}

func (m *Manager) executeMultiHostHITL(
	ctx context.Context,
	rec store.AgentHITLRecord,
	editedCommand, mode, failPolicy string,
) (HITLState, error) {
	var p multiHostPayload
	if err := json.Unmarshal([]byte(rec.PayloadJSON), &p); err != nil {
		return HITLState{}, fmt.Errorf("decode multihost payload: %w", err)
	}
	if strings.TrimSpace(editedCommand) != "" {
		p.EditedCommand = m.scrubText(strings.TrimSpace(editedCommand))
	}
	if strings.TrimSpace(mode) != "" {
		p.Mode = strings.TrimSpace(mode)
	}
	if strings.TrimSpace(failPolicy) != "" {
		p.FailPolicy = strings.TrimSpace(failPolicy)
	}
	if p.Mode == "" {
		p.Mode = "serial"
	}
	if p.FailPolicy == "" {
		p.FailPolicy = "stop_on_error"
	}

	execCmd := p.Command
	if p.EditedCommand != "" {
		execCmd = p.EditedCommand
	}
	if strings.TrimSpace(execCmd) == "" {
		return HITLState{}, fmt.Errorf("%w: command cannot be empty", ErrInvalidInput)
	}

	if len(p.Matrix) == 0 {
		for _, hid := range p.HostIDs {
			hName := hid
			if h, err := m.store.GetHost(ctx, hid); err == nil && h.Name != "" {
				hName = h.Name
			}
			p.Matrix = append(p.Matrix, MultiHostHostStatus{HostID: hid, HostName: hName, Status: "pending"})
		}
	}

	approvalMsgID := m.findApprovalMessageID(ctx, rec.SessionID, rec.ID)
	var mu sync.Mutex
	total := len(p.Matrix)
	emitMatrix := func(completed int) {
		mu.Lock()
		matrixCopy := append([]MultiHostHostStatus(nil), p.Matrix...)
		mu.Unlock()
		st := HITLState{
			ApprovalID:    rec.ID,
			RunID:         rec.RunID,
			SessionID:     rec.SessionID,
			Kind:          rec.Kind,
			Status:        "approved",
			Summary:       rec.Summary,
			Command:       p.Command,
			EditedCommand: p.EditedCommand,
			HostIDs:       p.HostIDs,
			Mode:          p.Mode,
			FailPolicy:    p.FailPolicy,
			Matrix:        matrixCopy,
		}
		m.emit("agent:hitl", st)
		m.emit("agent:stream", StreamEvent{
			SessionID: rec.SessionID,
			RunID:     rec.RunID,
			MessageID: approvalMsgID,
			EventType: "part",
			Part: &UIMessagePart{
				Type:      "data-progress",
				Label:     fmt.Sprintf("%s (%d/%d)", p.Mode, completed, total),
				Completed: completed,
				Total:     total,
			},
		})
	}

	runOne := func(runCtx context.Context, idx int) bool {
		mu.Lock()
		p.Matrix[idx].Status = "running"
		hid := p.Matrix[idx].HostID
		completed := countFinished(p.Matrix)
		mu.Unlock()
		emitMatrix(completed)

		res, err := m.sshPort.ExecCommand(runCtx, hid, execCmd, ExecBridgeOpts{
			Timeout:        30 * time.Second,
			MaxOutputBytes: 64 * 1024,
			Mutating:       true,
		})

		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			p.Matrix[idx].Status = "fail"
			p.Matrix[idx].ExitCode = -1
			p.Matrix[idx].Error = m.scrubText(err.Error())
			p.Matrix[idx].LogExcerpt = m.scrubText(strings.TrimSpace(res.Stdout + "\n" + res.Stderr))
			p.Matrix[idx].DurationMs = res.DurationMs
			return false
		}
		p.Matrix[idx].ExitCode = res.ExitCode
		p.Matrix[idx].DurationMs = res.DurationMs
		p.Matrix[idx].LogExcerpt = m.scrubText(strings.TrimSpace(res.Stdout + "\n" + res.Stderr))
		if res.ExitCode != 0 {
			p.Matrix[idx].Status = "fail"
			p.Matrix[idx].Error = fmt.Sprintf("exit code %d", res.ExitCode)
			return false
		}
		p.Matrix[idx].Status = "pass"
		p.Matrix[idx].Error = ""
		return true
	}

	canaryPending := false
	finalStatus := "completed"

	switch p.Mode {
	case "canary":
		if len(p.Matrix) > 1 && !p.CanaryDone {
			ok := runOne(ctx, 0)
			if !ok && p.FailPolicy == "stop_on_error" {
				for i := 1; i < len(p.Matrix); i++ {
					p.Matrix[i].Status = "skipped"
				}
				p.CanaryDone = true
			} else if ok {
				for i := 1; i < len(p.Matrix); i++ {
					p.Matrix[i].Status = "waiting_confirm"
				}
				p.CanaryDone = true
				canaryPending = true
				finalStatus = "pending"
			} else {
				// Canary failed with continue_on_error -> pause for confirmation or run remaining
				for i := 1; i < len(p.Matrix); i++ {
					p.Matrix[i].Status = "waiting_confirm"
				}
				p.CanaryDone = true
				canaryPending = true
				finalStatus = "pending"
			}
		} else {
			startIdx := 0
			if len(p.Matrix) > 1 && p.CanaryDone && (p.Matrix[0].Status == "pass" || p.Matrix[0].Status == "fail") {
				startIdx = 1
			}
			for i := startIdx; i < len(p.Matrix); i++ {
				ok := runOne(ctx, i)
				emitMatrix(countFinished(p.Matrix))
				if !ok && p.FailPolicy == "stop_on_error" {
					for j := i + 1; j < len(p.Matrix); j++ {
						p.Matrix[j].Status = "skipped"
					}
					break
				}
			}
		}

	case "parallel":
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		var wg sync.WaitGroup
		for i := range p.Matrix {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				ok := runOne(runCtx, idx)
				emitMatrix(countFinishedSafe(&mu, p.Matrix))
				if !ok && p.FailPolicy == "stop_on_error" {
					cancel()
				}
			}(i)
		}
		wg.Wait()

	default: // "serial"
		for i := range p.Matrix {
			ok := runOne(ctx, i)
			emitMatrix(countFinished(p.Matrix))
			if !ok && p.FailPolicy == "stop_on_error" {
				for j := i + 1; j < len(p.Matrix); j++ {
					p.Matrix[j].Status = "skipped"
				}
				break
			}
		}
	}

	cleanPayload := m.scrubMultiHostPayload(p)
	payloadJSON, _ := json.Marshal(cleanPayload)
	resJSON, _ := json.Marshal(map[string]any{"matrix": cleanPayload.Matrix, "canaryPending": canaryPending})
	rec.PayloadJSON = string(payloadJSON)
	rec.ResultJSON = string(resJSON)
	rec.Status = finalStatus
	_, _ = m.store.UpsertHITLRequest(ctx, m.vault, rec)

	if rec.RunID != "" {
		if canaryPending {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "waiting_hitl", "")
		} else {
			runStatus, runErrText := deriveMatrixRunStatus(cleanPayload.Matrix)
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, runStatus, runErrText)
		}
	}

	st := HITLState{
		ApprovalID:    rec.ID,
		RunID:         rec.RunID,
		SessionID:     rec.SessionID,
		Kind:          rec.Kind,
		Status:        finalStatus,
		Summary:       rec.Summary,
		Command:       cleanPayload.Command,
		EditedCommand: cleanPayload.EditedCommand,
		HostIDs:       cleanPayload.HostIDs,
		Mode:          cleanPayload.Mode,
		FailPolicy:    cleanPayload.FailPolicy,
		Matrix:        cleanPayload.Matrix,
		CanaryPending: canaryPending,
	}
	m.emit("agent:hitl", st)
	m.updateApprovalPartInSession(ctx, rec.SessionID, st)
	return st, nil
}

func (m *Manager) RetryHost(ctx context.Context, approvalID, hostID string) (HITLState, error) {
	cleanID := strings.TrimSpace(approvalID)
	if cleanID == "" {
		return HITLState{}, fmt.Errorf("%w: approvalId is required", ErrInvalidInput)
	}
	unlock := m.lockApprovalRetry(cleanID)
	defer unlock()

	rec, err := m.store.GetHITLRequest(ctx, cleanID)
	if err != nil {
		return HITLState{}, fmt.Errorf("%w: %s", ErrApprovalNotFound, approvalID)
	}
	// Strictly block HITL bypass: RetryHost is only permitted on previously approved/completed SSH/multihost/rescue records.
	switch rec.Kind {
	case "ssh_exec", "workflow_multihost", "workflow_rescue":
	default:
		return HITLState{}, fmt.Errorf("%w: approval %s of kind %q does not support host retry", ErrInvalidInput, cleanID, rec.Kind)
	}
	if rec.Status != "approved" && rec.Status != "completed" {
		return HITLState{}, fmt.Errorf("%w: approval %s has status %q (must be approved/completed before retry)", ErrInvalidInput, cleanID, rec.Status)
	}
	if isTimestampExpired(rec.ExpiresAt, time.Now().UTC()) {
		return HITLState{}, fmt.Errorf("%w: approval %s has expired", ErrInvalidInput, cleanID)
	}
	// Re-verify live capability toggles at retry execution time.
	caps := m.cfg.Get().Agent.Capabilities
	if !caps.SSHExec {
		return HITLState{}, fmt.Errorf("%w: CAPABILITY_DISABLED (sshExec)", ErrCapabilityDisabled)
	}

	var p multiHostPayload
	if err := json.Unmarshal([]byte(rec.PayloadJSON), &p); err != nil {
		return HITLState{}, err
	}
	if strings.TrimSpace(p.WorkflowID) != "" {
		return HITLState{}, fmt.Errorf("%w: workflow_run approval %s must be retried via workflow run host retry, not SSH exec", ErrInvalidInput, cleanID)
	}
	execCmd := p.Command
	if p.EditedCommand != "" {
		execCmd = p.EditedCommand
	}
	if strings.TrimSpace(execCmd) == "" {
		return HITLState{}, fmt.Errorf("%w: command cannot be empty", ErrInvalidInput)
	}

	idx := -1
	for i, row := range p.Matrix {
		if row.HostID == hostID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return HITLState{}, fmt.Errorf("%w: host %s not in approval %s", ErrInvalidInput, hostID, approvalID)
	}

	p.Matrix[idx].Status = "running"
	res, execErr := m.sshPort.ExecCommand(ctx, hostID, execCmd, ExecBridgeOpts{
		Timeout:        30 * time.Second,
		MaxOutputBytes: 64 * 1024,
		Mutating:       true,
	})
	if execErr != nil {
		p.Matrix[idx].Status = "fail"
		p.Matrix[idx].ExitCode = -1
		p.Matrix[idx].Error = m.scrubText(execErr.Error())
		p.Matrix[idx].LogExcerpt = m.scrubText(strings.TrimSpace(res.Stdout + "\n" + res.Stderr))
	} else {
		p.Matrix[idx].ExitCode = res.ExitCode
		p.Matrix[idx].DurationMs = res.DurationMs
		p.Matrix[idx].LogExcerpt = m.scrubText(strings.TrimSpace(res.Stdout + "\n" + res.Stderr))
		if res.ExitCode != 0 {
			p.Matrix[idx].Status = "fail"
			p.Matrix[idx].Error = fmt.Sprintf("exit code %d", res.ExitCode)
		} else {
			p.Matrix[idx].Status = "pass"
			p.Matrix[idx].Error = ""
		}
	}

	cleanPayload := m.scrubMultiHostPayload(p)
	payloadJSON, _ := json.Marshal(cleanPayload)
	resJSON, _ := json.Marshal(map[string]any{"matrix": cleanPayload.Matrix})
	rec.PayloadJSON = string(payloadJSON)
	rec.ResultJSON = string(resJSON)
	if _, err := m.store.UpsertHITLRequest(ctx, m.vault, rec); err != nil {
		return HITLState{}, err
	}

	if rec.RunID != "" && rec.Status == "completed" {
		runStatus, runErrText := deriveMatrixRunStatus(cleanPayload.Matrix)
		_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, runStatus, runErrText)
	}

	st := HITLState{
		ApprovalID:    rec.ID,
		RunID:         rec.RunID,
		SessionID:     rec.SessionID,
		Kind:          rec.Kind,
		Status:        rec.Status,
		Summary:       rec.Summary,
		Command:       cleanPayload.Command,
		EditedCommand: cleanPayload.EditedCommand,
		HostIDs:       cleanPayload.HostIDs,
		Mode:          cleanPayload.Mode,
		FailPolicy:    cleanPayload.FailPolicy,
		Matrix:        cleanPayload.Matrix,
	}
	m.emit("agent:hitl", st)
	m.updateApprovalPartInSession(ctx, rec.SessionID, st)
	return st, nil
}

func (m *Manager) scrubMultiHostPayload(p multiHostPayload) multiHostPayload {
	if m.vault == nil {
		return p
	}
	if scrubbed, ok := m.vault.ScrubAny(p).(multiHostPayload); ok {
		return scrubbed
	}
	return p
}

func deriveMatrixRunStatus(rows []MultiHostHostStatus) (string, string) {
	for _, r := range rows {
		if r.Status == "fail" {
			errMsg := strings.TrimSpace(r.Error)
			if errMsg == "" {
				errMsg = "host execution failed"
			}
			return "failed", fmt.Sprintf("%s: %s", r.HostID, errMsg)
		}
	}
	return "completed", ""
}

func countFinished(rows []MultiHostHostStatus) int {
	n := 0
	for _, r := range rows {
		if r.Status == "pass" || r.Status == "fail" || r.Status == "skipped" {
			n++
		}
	}
	return n
}

func countFinishedSafe(mu *sync.Mutex, rows []MultiHostHostStatus) int {
	mu.Lock()
	defer mu.Unlock()
	return countFinished(rows)
}
