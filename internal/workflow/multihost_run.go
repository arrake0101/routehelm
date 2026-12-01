package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/store"
)

const batchFirstGuardApprovalKind = "batch_first_guard"

type batchFirstGuardCheckpoint struct {
	RunID             string                  `json:"runId"`
	WorkflowID        string                  `json:"workflowId"`
	TrustedRun        bool                    `json:"trustedRun"`
	Inputs            map[string]any          `json:"inputs"`
	AllHostIDs        []string                `json:"allHostIds"`
	RemainingHostIDs  []string                `json:"remainingHostIds"`
	HostStates        map[string]HostRunState `json:"hostStates"`
	NodeStates        map[string]NodeRunState `json:"nodeStates"`
	Artifacts         []WorkflowArtifact      `json:"artifacts"`
	Summary           string                  `json:"summary"`
	ZeroTokens        bool                    `json:"zeroTokens"`
}

func hasLogicBatchNode(def Definition) bool {
	for _, n := range def.Nodes {
		if n.Type == "logic.batch" && !n.Policy.Disabled {
			return true
		}
	}
	return false
}

func hasHostTargetedNode(def Definition) bool {
	for _, n := range def.Nodes {
		if n.Policy.Disabled {
			continue
		}
		if n.Type == "ssh.exec" || n.Type == "sftp.render" || n.Type == CustomNodeType || n.InlineDef != nil {
			if strings.TrimSpace(n.Target) == "" || n.Target == "host" || n.Type == "ssh.exec" || n.Type == "sftp.render" {
				return true
			}
		}
	}
	return false
}

// executeMultiHostPlaybookRun runs a flat (no logic.batch container) multi-host playbook with
// strict per-host isolation (one failed host never aborts healthy hosts) and optional
// BatchFirstGuard (pause after host[0] before parallel fan-out across host[1:]).
func (m *Manager) executeMultiHostPlaybookRun(
	ctx context.Context,
	def Definition,
	req RunRequest,
	inputs map[string]any,
	hostIDs []string,
	mode, failPolicy, triggerSrc string,
	trustedRun bool,
	hasMutating bool,
) (RunDetail, error) {
	runID := "wfr_" + uuid.NewString()[:12]
	now := time.Now().UTC().Format(time.RFC3339Nano)
	defBytes, _ := json.Marshal(def)

	hostStates := make(map[string]HostRunState, len(hostIDs))
	for idx, hid := range hostIDs {
		stage := "rollout"
		if idx == 0 && def.BatchFirstGuard {
			stage = "canary"
		}
		hostStates[hid] = HostRunState{
			HostID:   hid,
			HostName: m.lookupHostName(ctx, hid),
			Stage:    stage,
			Status:   "pending",
		}
	}

	runRec := store.WorkflowRunRecord{
		ID:                     runID,
		WorkflowID:             def.ID,
		WorkflowName:           def.Name,
		TriggerSource:          triggerSrc,
		Mode:                   mode,
		FailPolicy:             failPolicy,
		Status:                 "running",
		HostIDsJSON:            marshalJSONDefault(hostIDs, "[]"),
		CanaryHostID:           hostIDs[0],
		DefinitionSnapshotJSON: string(defBytes),
		HostStatesJSON:         marshalJSONDefault(hostStates, "{}"),
		NodeStatesJSON:         "{}",
		InputsJSON:             marshalJSONDefault(m.scrubAny(inputs), "{}"),
		PendingApprovalJSON:    "{}",
		CheckpointID:           runID,
		ZeroTokens:             true,
		StartedAt:              now,
		CreatedAt:              now,
	}
	if m.store != nil {
		if _, err := m.store.CreateWorkflowRun(ctx, m.vault, runRec); err != nil {
			return RunDetail{}, err
		}
	}
	m.emit("workflow:run", runRecordToDetail(runRec, []StepLogDTO{}, []WorkflowArtifact{}))

	runCtx, cancel := context.WithCancel(ctx)
	m.registerActiveRun(runID, def.ID, cancel)
	defer m.unregisterActiveRun(runID, cancel)

	// Wave 25: BatchFirstGuard pauses after host 0 when multi-host playbook contains mutating steps
	if def.BatchFirstGuard && hasMutating && len(hostIDs) > 1 {
		firstID := hostIDs[0]
		hs, ns, arts, zeroTok := m.runPlaybookOnSingleHost(runCtx, runID, def, inputs, firstID, "canary", trustedRun)
		hostStates[firstID] = hs

		// If 1st host failed, abort rollout cleanly and surface failure (zero collateral damage!)
		if hs.Status == "fail" || hs.Status == "error" {
			for _, rem := range hostIDs[1:] {
				stRem := hostStates[rem]
				stRem.Status = "skipped"
				stRem.Summary = "skipped because 1st-host guard check failed"
				hostStates[rem] = stRem
			}
			return m.finalizeMultiHostRecord(ctx, runRec, hostStates, ns, arts, zeroTok, false), nil
		}

		// Pause for operator confirmation before rolling out to hostIDs[1:]
		approvalID := "wfa_bfg_" + uuid.NewString()[:12]
		appReq := WorkflowApprovalRequest{
			ApprovalID:  approvalID,
			InterruptID: approvalID,
			RunID:       runID,
			WorkflowID:  def.ID,
			NodeID:      "batch_first_guard",
			NodeLabel:   "第 1 台验证通过 · 确认推送其余主机",
			Kind:        batchFirstGuardApprovalKind,
			Summary:     fmt.Sprintf("第 1 台主机 %s 已执行通过，确认继续向其余 %d 台主机推开执行", hs.HostName, len(hostIDs)-1),
			CanaryResult: map[string]any{
				"hostId":     hs.HostID,
				"hostName":   hs.HostName,
				"status":     hs.Status,
				"durationMs": hs.DurationMs,
				"summary":    hs.Summary,
				"remaining":  len(hostIDs) - 1,
			},
			Status:    "pending",
			CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		}
		cpData := batchFirstGuardCheckpoint{
			RunID:            runID,
			WorkflowID:       def.ID,
			TrustedRun:       trustedRun,
			Inputs:           inputs,
			AllHostIDs:       hostIDs,
			RemainingHostIDs: hostIDs[1:],
			HostStates:       hostStates,
			NodeStates:       ns,
			Artifacts:        arts,
			ZeroTokens:       zeroTok,
		}
		if m.store != nil {
			_, _ = m.store.UpsertWorkflowCheckpoint(ctx, m.vault, store.WorkflowCheckpointRecord{
				CheckpointID: runID,
				RunID:        runID,
				WorkflowID:   def.ID,
				NodeID:       "batch_first_guard",
				StateJSON:    marshalJSONDefault(cpData, "{}"),
				Status:       "active",
			})
		}

		runRec.Status = "waiting_hitl"
		runRec.PendingHITLID = approvalID
		runRec.PendingNodeID = "batch_first_guard"
		runRec.PendingApprovalJSON = marshalJSONDefault(appReq, "{}")
		runRec.HostStatesJSON = marshalJSONDefault(hostStates, "{}")
		runRec.NodeStatesJSON = marshalJSONDefault(ns, "{}")
		runRec.ZeroTokens = zeroTok
		runRec.Summary = appReq.Summary
		if m.store != nil {
			_, _ = m.store.UpdateWorkflowRun(ctx, m.vault, runRec)
		}
		det := m.loadFullRunDetail(ctx, runRec, arts)
		m.emit("workflow:run_updated", det)
		m.emit("workflow:approval_required", appReq)
		return det, nil
	}

	// Parallel (up to 4 concurrent) or serial fan-out with strict per-host isolation
	nodeStates, arts, zeroTok, stoppedEarly := m.fanOutHostsIsolated(runCtx, runID, def, inputs, hostIDs, hostStates, mode, trustedRun)
	return m.finalizeMultiHostRecord(ctx, runRec, hostStates, nodeStates, arts, zeroTok, stoppedEarly), nil
}

func (m *Manager) resumeBatchFirstGuard(ctx context.Context, runRec store.WorkflowRunRecord, def Definition, approve bool) (RunDetail, error) {
	var cp batchFirstGuardCheckpoint
	if m.store != nil {
		if cpRec, err := m.store.GetLatestWorkflowCheckpointByRun(ctx, runRec.ID); err == nil {
			_ = json.Unmarshal([]byte(cpRec.StateJSON), &cp)
		}
	}
	if cp.HostStates == nil {
		cp.HostStates = decodeHostStatesJSON(runRec.HostStatesJSON)
	}
	if cp.NodeStates == nil {
		cp.NodeStates = decodeNodeStatesJSON(runRec.NodeStatesJSON)
	}
	if cp.Inputs == nil {
		cp.Inputs = decodeMapJSON(runRec.InputsJSON)
	}

	if !approve {
		for _, rem := range cp.RemainingHostIDs {
			st := cp.HostStates[rem]
			st.HostID = rem
			if st.HostName == "" {
				st.HostName = m.lookupHostName(ctx, rem)
			}
			st.Status = "skipped"
			st.Summary = "cancelled by operator after 1st-host guard"
			cp.HostStates[rem] = st
		}
		runRec.Status = "aborted"
		runRec.PendingHITLID = ""
		runRec.PendingNodeID = ""
		runRec.PendingApprovalJSON = "{}"
		runRec.HostStatesJSON = marshalJSONDefault(cp.HostStates, "{}")
		runRec.Summary = "Rollout cancelled by operator after 1st-host verification"
		runRec.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if m.store != nil {
			_, _ = m.store.UpdateWorkflowRun(ctx, m.vault, runRec)
			_ = m.store.UpdateWorkflowCheckpointStatus(ctx, runRec.ID, "cancelled")
		}
		det := m.loadFullRunDetail(ctx, runRec, cp.Artifacts)
		m.emit("workflow:run_updated", det)
		return det, nil
	}

	runCtx, cancel := context.WithCancel(ctx)
	m.registerActiveRun(runRec.ID, runRec.WorkflowID, cancel)
	defer m.unregisterActiveRun(runRec.ID, cancel)

	runRec.Status = "running"
	runRec.PendingHITLID = ""
	runRec.PendingNodeID = ""
	runRec.PendingApprovalJSON = "{}"
	if m.store != nil {
		_, _ = m.store.UpdateWorkflowRun(ctx, m.vault, runRec)
		_ = m.store.UpdateWorkflowCheckpointStatus(ctx, runRec.ID, "resumed")
	}

	ns, remArts, remZeroTok, stoppedEarly := m.fanOutHostsIsolated(
		runCtx, runRec.ID, def, cp.Inputs, cp.RemainingHostIDs, cp.HostStates, runRec.Mode, cp.TrustedRun,
	)
	for k, v := range ns {
		cp.NodeStates[k] = v
	}
	allArts := append(cp.Artifacts, remArts...)
	if m.store != nil {
		_ = m.store.UpdateWorkflowCheckpointStatus(ctx, runRec.ID, "completed")
	}
	return m.finalizeMultiHostRecord(ctx, runRec, cp.HostStates, cp.NodeStates, allArts, cp.ZeroTokens && remZeroTok, stoppedEarly), nil
}

func (m *Manager) fanOutHostsIsolated(
	ctx context.Context,
	runID string,
	def Definition,
	inputs map[string]any,
	hostIDs []string,
	hostStates map[string]HostRunState,
	mode string,
	trustedRun bool,
) (map[string]NodeRunState, []WorkflowArtifact, bool, bool) {
	maxConc := 4
	if strings.EqualFold(strings.TrimSpace(mode), "serial") {
		maxConc = 1
	}
	sem := make(chan struct{}, maxConc)
	var (
		mu           sync.Mutex
		wg           sync.WaitGroup
		mergedNodes  = make(map[string]NodeRunState)
		mergedArts   []WorkflowArtifact
		allZeroTok   = true
		stoppedEarly = false
	)
	for _, hid := range hostIDs {
		wg.Add(1)
		go func(targetHost string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				mu.Lock()
				hostStates[targetHost] = HostRunState{
					HostID:   targetHost,
					HostName: m.lookupHostName(ctx, targetHost),
					Stage:    "rollout",
					Status:   "skipped",
					Error:    "cancelled",
				}
				mu.Unlock()
				return
			}
			hs, ns, arts, zeroTok := m.runPlaybookOnSingleHost(ctx, runID, def, inputs, targetHost, "rollout", trustedRun)
			mu.Lock()
			hostStates[targetHost] = hs
			for k, v := range ns {
				if prev, exists := mergedNodes[k]; !exists || v.Status == "failed" || prev.Status == "pending" {
					mergedNodes[k] = v
				}
			}
			mergedArts = append(mergedArts, arts...)
			if !zeroTok {
				allZeroTok = false
			}
			if strings.Contains(hs.Summary, "stopped_early_by_ai") {
				stoppedEarly = true
			}
			mu.Unlock()
		}(hid)
	}
	wg.Wait()
	return mergedNodes, mergedArts, allZeroTok, stoppedEarly
}

func (m *Manager) runPlaybookOnSingleHost(
	ctx context.Context,
	parentRunID string,
	def Definition,
	baseInputs map[string]any,
	hostID, stage string,
	trustedRun bool,
) (HostRunState, map[string]NodeRunState, []WorkflowArtifact, bool) {
	start := time.Now()
	startedAt := start.UTC().Format(time.RFC3339Nano)
	hName := m.lookupHostName(ctx, hostID)

	hostInputs := cloneAnyMap(baseInputs)
	hostInputs["targetHostId"] = hostID
	hostInputs["hostId"] = hostID
	hostInputs["hostIds"] = []string{hostID}

	initState := newInitialWorkflowState(
		parentRunID, def.ID, def.Name, "multihost", "continue_on_error",
		hostInputs, []string{hostID}, nil, nil, nil, "", 0, 0,
	)
	initState.TrustedRun = trustedRun
	scrubWorkflowState(m.vault, &initState)

	cpStore := &sqliteCheckPointStore{
		store:       nil, // parent run manages top-level checkpoint
		vault:       m.vault,
		runID:       parentRunID + "_" + hostID,
		workflowID:  def.ID,
		latestState: initState,
	}
	runnable, err := m.compileEinoGraph(ctx, def, "", cpStore, 64)
	if err != nil {
		return HostRunState{
			HostID:     hostID,
			HostName:   hName,
			Stage:      stage,
			Status:     "fail",
			DurationMs: time.Since(start).Milliseconds(),
			Error:      m.scrubStr(err.Error()),
			StartedAt:  startedAt,
			FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
		}, nil, nil, true
	}

	outSt, invokeErr := runnable.Invoke(ctx, initState)
	durMs := time.Since(start).Milliseconds()
	ns := decodeNodeStatesJSON(outSt.NodeStatesJSON)
	arts := decodeArtifactsJSON(outSt.ArtifactsJSON)

	status := "pass"
	errText := strings.TrimSpace(outSt.ErrorText)
	if invokeErr != nil {
		status = "fail"
		if errText == "" {
			errText = m.scrubStr(invokeErr.Error())
		}
	} else if errText != "" {
		status = "fail"
	} else {
		for _, nst := range ns {
			if nst.Status == "failed" {
				status = "fail"
				if errText == "" {
					errText = nst.Error
				}
				break
			}
		}
	}

	summary := fmt.Sprintf("host %s: %s (%dms)", hName, status, durMs)
	if outSt.StoppedEarlyByAI {
		summary += " [stopped_early_by_ai]"
	}
	return HostRunState{
		HostID:     hostID,
		HostName:   hName,
		Stage:      stage,
		Status:     status,
		ZeroTokens: outSt.ZeroTokens,
		DurationMs: durMs,
		Summary:    m.scrubStr(summary),
		Error:      m.scrubStr(errText),
		StartedAt:  startedAt,
		FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}, ns, arts, outSt.ZeroTokens
}

func (m *Manager) finalizeMultiHostRecord(
	ctx context.Context,
	runRec store.WorkflowRunRecord,
	hostStates map[string]HostRunState,
	nodeStates map[string]NodeRunState,
	artifacts []WorkflowArtifact,
	zeroTokens bool,
	stoppedEarly bool,
) RunDetail {
	passed, failed := 0, 0
	var failedIDs []string
	for hid, hs := range hostStates {
		if hs.Status == "fail" || hs.Status == "error" {
			failed++
			failedIDs = append(failedIDs, hid)
		} else if hs.Status == "pass" {
			passed++
		}
	}
	sort.Strings(failedIDs)

	finalStatus := "passed"
	if failed > 0 && passed > 0 {
		finalStatus = "partial"
	} else if failed > 0 {
		finalStatus = "failed"
	}
	summary := fmt.Sprintf("Multi-host run %s: %d passed, %d failed", finalStatus, passed, failed)
	if stoppedEarly {
		summary += " (stopped early by AI)"
	}

	runRec.Status = finalStatus
	runRec.PendingHITLID = ""
	runRec.PendingNodeID = ""
	runRec.PendingApprovalJSON = "{}"
	runRec.HostStatesJSON = marshalJSONDefault(hostStates, "{}")
	runRec.NodeStatesJSON = marshalJSONDefault(nodeStates, "{}")
	runRec.ZeroTokens = zeroTokens
	runRec.Summary = m.scrubStr(summary)
	runRec.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if m.store != nil {
		_, _ = m.store.UpdateWorkflowRun(ctx, m.vault, runRec)
	}
	det := m.loadFullRunDetail(ctx, runRec, artifacts)
	det.FailedHostIDs = failedIDs
	det.StoppedEarlyByAI = stoppedEarly
	m.emit("workflow:run_updated", det)
	return det
}

func (m *Manager) loadFullRunDetail(ctx context.Context, runRec store.WorkflowRunRecord, fallbackArts []WorkflowArtifact) RunDetail {
	if det, err := m.GetRunDetail(ctx, runRec.ID); err == nil {
		if len(det.Artifacts) == 0 && len(fallbackArts) > 0 {
			det.Artifacts = fallbackArts
		}
		det.FailedHostIDs = extractFailedHostIDs(det.HostStates)
		return det
	}
	det := runRecordToDetail(runRec, []StepLogDTO{}, fallbackArts)
	det.FailedHostIDs = extractFailedHostIDs(det.HostStates)
	return det
}

// RetryFailedHosts re-runs a prior workflow run strictly against the hosts that failed,
// leaving already-succeeded hosts untouched.
func (m *Manager) RetryFailedHosts(ctx context.Context, runID string) (RunDetail, error) {
	cleanID := strings.TrimSpace(runID)
	if cleanID == "" {
		return RunDetail{}, fmt.Errorf("%w: runId is required", store.ErrWorkflowRunNotFound)
	}
	if m == nil || m.store == nil {
		return RunDetail{}, fmt.Errorf("store unavailable")
	}
	prevRec, err := m.store.GetWorkflowRun(ctx, cleanID)
	if err != nil {
		return RunDetail{}, err
	}
	hostStates := decodeHostStatesJSON(prevRec.HostStatesJSON)
	failedHosts := extractFailedHostIDs(hostStates)
	if len(failedHosts) == 0 {
		return RunDetail{}, fmt.Errorf("no failed hosts found in run %s", cleanID)
	}

	var def Definition
	if err := json.Unmarshal([]byte(prevRec.DefinitionSnapshotJSON), &def); err != nil {
		return RunDetail{}, fmt.Errorf("parse run snapshot: %w", err)
	}
	def = NormalizeDefinition(def)
	// Preserve latest stored trust anchor if workflow still exists in DB, and verify NO bound
	// local script drifted or went missing on disk before allowing automatic failed-host retry!
	origDef := def
	if stored, serr := m.GetWorkflow(ctx, prevRec.WorkflowID); serr == nil {
		origDef.TrustedDigest = stored.TrustedDigest
		origDef.TrustedAt = stored.TrustedAt
		def.TrustedDigest = stored.TrustedDigest
		def.TrustedAt = stored.TrustedAt
	}
	origOv, _ := m.GetTrustOverview(ctx, origDef, "zh-CN")
	_, origMeta, _ := m.ComputeWorkflowTrustDigest(ctx, origDef)
	scriptSafe := !origOv.ScriptDrifted && !hasMissingLocalScript(origMeta)

	def.TargetHostIDs = failedHosts
	if def.HostSelector != nil {
		def.HostSelector = &HostSelector{Mode: "static", HostIDs: failedHosts}
	}

	prevInputs := decodeMapJSON(prevRec.InputsJSON)
	prevInputs["hostIds"] = failedHosts
	prevInputs["targetHostId"] = failedHosts[0]

	overview, _ := m.GetTrustOverview(ctx, def, "zh-CN")
	trustAndRun := scriptSafe
	expectedDigest := ""
	if trustAndRun {
		expectedDigest = overview.CurrentDigest
	}
	return m.RunWorkflow(ctx, RunRequest{
		WorkflowID:     prevRec.WorkflowID,
		Inputs:         prevInputs,
		HostIDs:        failedHosts,
		Mode:           prevRec.Mode,
		FailPolicy:     prevRec.FailPolicy,
		TriggerSource:  "retry_failed",
		Definition:     &def,
		TrustAndRun:    trustAndRun,
		ExpectedDigest: expectedDigest,
	})
}

func extractFailedHostIDs(hostStates map[string]HostRunState) []string {
	var failed []string
	for hid, hs := range hostStates {
		if hs.Status == "fail" || hs.Status == "error" {
			failed = append(failed, hid)
		}
	}
	sort.Strings(failed)
	return failed
}

func (m *Manager) lookupHostName(ctx context.Context, hostID string) string {
	if m != nil && m.store != nil {
		if h, err := m.store.GetHost(ctx, hostID); err == nil && strings.TrimSpace(h.Name) != "" {
			return strings.TrimSpace(h.Name)
		}
	}
	return hostID
}
