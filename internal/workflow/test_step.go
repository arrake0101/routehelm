package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/agent"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/workflow/blocks"
)

const (
	testStepApprovalTTL = 15 * time.Minute
	maxTestApprovals    = 256
	maxTestLogExcerpt   = 8192
)

type pendingTestStepApproval struct {
	ApprovalID   string
	RunID        string
	NodeID       string
	NodeDigest   string
	ScriptSHA256 string
	Approval     WorkflowApprovalRequest
	ExpiresAt    time.Time
}

// TestStep executes a single workflow step in isolation ("Live Runbook" inline testing)
// with priorStepOutputs injection, real-time workflow:step_log streaming, flattened outputKeys,
// and strict zero-trust approval gating (never allowing unconfirmed write/local/drifted execution).
func (m *Manager) TestStep(ctx context.Context, req TestStepRequest) (TestStepResult, error) {
	start := time.Now()
	node := NormalizeNode(req.Node)
	if strings.TrimSpace(node.ID) == "" {
		node.ID = "step_" + uuid.NewString()[:8]
	}

	runID := "wft_" + uuid.NewString()[:12]
	if node.Type == "logic.batch" {
		return TestStepResult{
			RunID:      runID,
			NodeID:     node.ID,
			Status:     "failed",
			DurationMs: time.Since(start).Milliseconds(),
			Error:      "logic.batch is a container step; test an individual step inside it instead",
		}, nil
	}

	// Build isolated synthetic state with inputs + targetHostId + priorStepOutputs
	rawInputs := cloneAnyMap(req.Inputs)
	inputs := cloneAnyMap(req.Inputs)
	if th := strings.TrimSpace(req.TargetHostID); th != "" {
		if _, exists := inputs["targetHostId"]; !exists {
			inputs["targetHostId"] = th
		}
		if _, exists := inputs["hostId"]; !exists {
			inputs["hostId"] = th
		}
	}
	if req.Confirmed && len(req.TweakValues) > 0 {
		if allowedTweaks := extractDeclaredTweakKeys(node.Config); len(allowedTweaks) > 0 {
			for k, v := range req.TweakValues {
				if allowedTweaks[k] {
					inputs[k] = v
				}
			}
		}
	}

	var hostIDs []string
	if nh := strings.TrimSpace(node.HostID); nh != "" {
		hostIDs = []string{nh}
	} else if th := strings.TrimSpace(req.TargetHostID); th != "" {
		hostIDs = []string{th}
	}

	// Populate StepsJSON so both {{steps.<id>.<field>}} and {{steps.<id>.output.<field>}} resolve cleanly.
	stepsMap := make(map[string]map[string]any, len(req.PriorStepOutputs))
	upstreamOut := make(map[string]map[string]any, len(req.PriorStepOutputs))
	for sid, rawOut := range req.PriorStepOutputs {
		cleanSID := strings.TrimSpace(sid)
		if cleanSID == "" {
			continue
		}
		clonedOut := cloneAnyMap(rawOut)
		upstreamOut[cleanSID] = clonedOut
		entry := cloneAnyMap(clonedOut)
		entry["output"] = clonedOut
		entry["status"] = "pass"
		stepsMap[cleanSID] = entry
	}

	st := WorkflowState{
		RunID:           runID,
		WorkflowID:      strings.TrimSpace(req.WorkflowID),
		WorkflowName:    "test-step",
		FailPolicy:      "stop_on_error",
		InputsJSON:      marshalJSONDefault(inputs, "{}"),
		HostIDsJSON:    marshalJSONDefault(hostIDs, "[]"),
		StepsJSON:      marshalJSONDefault(stepsMap, "{}"),
		NodeStatesJSON: "{}",
		HostStatesJSON: "{}",
		ArtifactsJSON:  "[]",
		ItemJSON:       "{}",
		SkipNodeIDsJSON: "[]",
		LoopCountsJSON: "{}",
		ZeroTokens:     true,
	}

	vars := m.buildVarsFromState(st, node.Config)
	interpCfg, interpErr := InterpolateParams(node.Config, vars)
	if interpErr != nil {
		interpCfg = cloneAnyMap(node.Config)
	}

	// Resolve CustomNodeDef (Priority 1: Copy-on-Insert node.InlineDef, Priority 2: CustomNodeID registry)
	var (
		hasCustomDef bool
		customDef    CustomNodeDef
		customPrep   customNodePrepared
	)
	if node.Type == CustomNodeType || node.InlineDef != nil {
		cdef, okDef, cerr := ResolveNodeCustomDef(node, m.CustomNodes())
		if cerr != nil || !okDef {
			errMsg := "custom node definition could not be resolved"
			if cerr != nil {
				errMsg = m.scrubStr(cerr.Error())
			}
			return TestStepResult{
				RunID:      runID,
				NodeID:     node.ID,
				Status:     "failed",
				DurationMs: time.Since(start).Milliseconds(),
				Error:      errMsg,
			}, nil
		}
		customDef = cdef
		hasCustomDef = true
		p, perr := m.prepareCustomNode(customDef, node, st, vars, hostIDs)
		if perr != nil {
			return TestStepResult{
				RunID:      runID,
				NodeID:     node.ID,
				Status:     "failed",
				DurationMs: time.Since(start).Milliseconds(),
				Error:      m.scrubStr(perr.Error()),
			}, nil
		}
		customPrep = p
		if customPrep.HostID == "" && strings.TrimSpace(req.TargetHostID) != "" {
			customPrep.HostID = strings.TrimSpace(req.TargetHostID)
		}
	}

	// Evaluate strict Wave 23 Zero-Trust Gate
	needsApproval, approvalMeta := m.evaluateTestStepApproval(ctx, node, hasCustomDef, customDef, customPrep, interpCfg, inputs, runID, req.WorkflowID)
	effectiveHostID := strings.TrimSpace(req.TargetHostID)
	if hasCustomDef && strings.TrimSpace(customPrep.HostID) != "" {
		effectiveHostID = strings.TrimSpace(customPrep.HostID)
	} else if !hasCustomDef {
		if resolved := resolveTargetHostForNode(node, interpCfg, map[string]any{}, inputs, hostIDs); resolved != "" {
			effectiveHostID = resolved
		}
	}
	nodeDigest := m.digestTestStepRequest(ctx, node, hasCustomDef, customDef, effectiveHostID, rawInputs, req.PriorStepOutputs)

	if needsApproval {
		if !req.Confirmed || strings.TrimSpace(req.ApprovalID) == "" {
			m.storeTestStepApproval(pendingTestStepApproval{
				ApprovalID:   approvalMeta.ApprovalID,
				RunID:        runID,
				NodeID:       node.ID,
				NodeDigest:   nodeDigest,
				ScriptSHA256: approvalMeta.ScriptSHA256,
				Approval:     approvalMeta,
				ExpiresAt:    time.Now().UTC().Add(testStepApprovalTTL),
			})
			appCopy := approvalMeta
			return TestStepResult{
				RunID:            runID,
				NodeID:           node.ID,
				Status:           "waiting_approval",
				DurationMs:       time.Since(start).Milliseconds(),
				ApprovalRequired: true,
				Approval:         &appCopy,
			}, nil
		}

		// Confirmed path: atomically claim pending approval + verify node digest & TOCTOU SHA-256!
		pend, ok := m.claimTestStepApproval(strings.TrimSpace(req.ApprovalID))
		if !ok {
			return TestStepResult{
				RunID:      runID,
				NodeID:     node.ID,
				Status:     "failed",
				DurationMs: time.Since(start).Milliseconds(),
				Error:      "test step approvalId is invalid, already used, or expired; request approval again",
			}, nil
		}
		if pend.NodeID != node.ID || pend.NodeDigest != nodeDigest {
			return TestStepResult{
				RunID:      runID,
				NodeID:     node.ID,
				Status:     "failed",
				DurationMs: time.Since(start).Milliseconds(),
				Error:      "step configuration changed after approval was issued; re-confirmation required",
			}, nil
		}
		if pend.ScriptSHA256 != "" {
			liveSHA := strings.TrimSpace(customPrep.ScriptSHA256)
			if liveSHA == "" || !strings.EqualFold(pend.ScriptSHA256, liveSHA) {
				return TestStepResult{
					RunID:      runID,
					NodeID:     node.ID,
					Status:     "failed",
					DurationMs: time.Since(start).Milliseconds(),
					Output: map[string]any{
						"approvedSha256": pend.ScriptSHA256,
						"liveSha256":     liveSHA,
					},
					OutputKeys: []string{"approvedSha256", "liveSha256"},
					Error:      fmt.Sprintf("script SHA-256 changed while awaiting approval (approved=%s live=%s); re-confirmation required", shortSHA(pend.ScriptSHA256), shortSHA(liveSHA)),
				}, nil
			}
		}
		// Keep original test runID for log continuity
		if pend.RunID != "" {
			runID = pend.RunID
			st.RunID = runID
		}
	}

	// Execute hitl.approve after confirmation directly
	if node.Type == "hitl.approve" {
		outMap := m.scrubAnyMap(map[string]any{
			"approved":    true,
			"tweakValues": cloneAnyMap(req.TweakValues),
		})
		return TestStepResult{
			RunID:       runID,
			NodeID:      node.ID,
			Status:      "completed",
			DurationMs:  time.Since(start).Milliseconds(),
			Output:      outMap,
			OutputKeys:  extractFlattenedOutputKeys(outMap),
			LogsExcerpt: "Operator confirmed manual approval checkpoint.",
		}, nil
	}

	// Execute step (CustomNode / InlineDef OR atomic block)
	var (
		stepOut    blocks.StepOutput
		execErr    error
		emittedLog bool
	)

	if hasCustomDef {
		emittedLog = true // executeCustomNode streams workflow:step_log directly
		synthDef := Definition{
			ID:    strings.TrimSpace(req.WorkflowID),
			Name:  "test-step",
			Nodes: []Node{node},
		}
		stepOut, execErr = m.executeCustomNode(ctx, synthDef, node, st, customPrep, "")
	} else {
		exec, ok := m.reg.Get(node.Type)
		if !ok {
			return TestStepResult{
				RunID:      runID,
				NodeID:     node.ID,
				Status:     "failed",
				DurationMs: time.Since(start).Milliseconds(),
				Error:      fmt.Sprintf("unknown workflow step type %q", node.Type),
			}, nil
		}

		var hostRec store.HostRecord
		targetHostID := resolveTargetHostForNode(node, interpCfg, map[string]any{}, inputs, hostIDs)
		if targetHostID == "" {
			targetHostID = strings.TrimSpace(req.TargetHostID)
		}
		if targetHostID != "" && m.store != nil {
			if h, gerr := m.store.GetHost(ctx, targetHostID); gerr == nil {
				hostRec = h
			}
		}

		ecParams := interpCfg
		paramsInterpolated := interpErr == nil
		if node.Type == "logic.branch" || node.Type == "output.artifact" {
			ecParams = cloneAnyMap(node.Config)
			paramsInterpolated = false
		}

		ec := blocks.ExecContext{
			RunID:              runID,
			WorkflowID:         strings.TrimSpace(req.WorkflowID),
			WorkflowName:       "test-step",
			NodeID:             node.ID,
			Host:               hostRec,
			AllHostIDs:         hostIDs,
			Inputs:             inputs,
			Item:               map[string]any{},
			TriggerPayload:     inputs,
			UpstreamOutputs:    upstreamOut,
			Vars:               vars,
			Params:             ecParams,
			ParamsInterpolated: paramsInterpolated,
			TimeoutSec:         node.Policy.TimeoutSec,
			ProviderID:         node.Policy.ProviderID,
			ModelID:            node.Policy.ModelID,
			IsResumed:          req.Confirmed,
			Approved:           req.Confirmed,
			TweakParams:        cloneAnyMap(req.TweakValues),
		}
		stepOut, execErr = exec.Execute(ctx, ec, m.runtimeDeps())
	}

	durMs := time.Since(start).Milliseconds()
	if execErr != nil {
		errText := m.scrubStr(execErr.Error())
		m.emitStepLog(runID, node.ID, "stderr", errText+"\n", nil)
		return TestStepResult{
			RunID:       runID,
			NodeID:      node.ID,
			Status:      "failed",
			DurationMs:  durMs,
			LogsExcerpt: truncateLogExcerpt(errText),
			Error:       errText,
		}, nil
	}

	scrubbedOut := m.scrubAnyMap(stepOut.Output)
	scrubbedLogs := m.scrubStr(stepOut.Logs)
	scrubbedErr := m.scrubStr(stepOut.Error)

	// Emit at least one scrubbed workflow:step_log chunk for atomic blocks so live viewers populate cleanly
	if !emittedLog && scrubbedLogs != "" {
		stream := "stdout"
		if stepOut.Status == "error" || stepOut.Status == "fail" {
			stream = "stderr"
		}
		m.emitStepLog(runID, node.ID, stream, scrubbedLogs+"\n", nil)
	}

	// Extract & scrub artifacts if output.artifact (or custom node) emitted them
	var artifacts []WorkflowArtifact
	if scrubbedOut != nil {
		if rawArts, ok := scrubbedOut["artifacts"]; ok && rawArts != nil {
			if b, err := json.Marshal(rawArts); err == nil {
				var parsed []WorkflowArtifact
				if json.Unmarshal(b, &parsed) == nil && len(parsed) > 0 {
					for i := range parsed {
						parsed[i].RunID = runID
						parsed[i].NodeID = node.ID
						if parsed[i].ID == "" {
							parsed[i].ID = "wfa_" + uuid.NewString()[:12]
						}
						if parsed[i].CreatedAt == "" {
							parsed[i].CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
						}
						if m.vault != nil {
							parsed[i].Title = m.vault.ScrubText(parsed[i].Title)
							parsed[i].Subtitle = m.vault.ScrubText(parsed[i].Subtitle)
							parsed[i].Value = m.vault.ScrubText(parsed[i].Value)
						}
					}
					artifacts = parsed
				}
			}
		}
	}

	status := "completed"
	if stepOut.Status == "error" || stepOut.Status == "fail" {
		status = "failed"
		if scrubbedErr == "" {
			scrubbedErr = "step execution failed"
		}
	}

	return TestStepResult{
		RunID:       runID,
		NodeID:      node.ID,
		Status:      status,
		DurationMs:  durMs,
		Output:      scrubbedOut,
		OutputKeys:  extractFlattenedOutputKeys(scrubbedOut),
		Artifacts:   artifacts,
		LogsExcerpt: truncateLogExcerpt(scrubbedLogs),
		Error:       scrubbedErr,
	}, nil
}

func (m *Manager) evaluateTestStepApproval(
	ctx context.Context,
	node Node,
	hasCustomDef bool,
	customDef CustomNodeDef,
	customPrep customNodePrepared,
	interpCfg map[string]any,
	inputs map[string]any,
	runID, workflowID string,
) (bool, WorkflowApprovalRequest) {
	needsApproval := false
	kind := node.Type
	cmd := ""
	summary := strAnyParam(interpCfg, "summary")
	scriptPath := ""
	scriptSHA := ""
	interp := ""
	sourceKind := ""
	var envKeys []string

	if hasCustomDef {
		kind = CustomNodeType
		cmd = customPrep.ApprovalCmd
		if summary == "" {
			summary = customPrep.ApprovalSummary
		}
		// Wave 24: when testing an unmodified official native capability, surface the exact real
		// scrubbed execution command/parameters on the approval card instead of static defaults.
		if IsUsingOfficialNativeEngine(customDef, "") {
			switch strings.TrimSpace(customDef.ID) {
			case "official.protocol.singbox":
				opts := resolveSingBoxOptionsFromInputs(customPrep.InputValues)
				if realScript, berr := probe.BuildSingBoxInstallScript(opts); berr == nil {
					cmd = realScript
				}
				summary = fmt.Sprintf("确认在主机 %s 上部署 sing-box %s (VLESS:%d + AnyTLS:%d, SNI=%s)", fallbackStr(customPrep.HostID, "target-host"), opts.Version, opts.VLESSPort, opts.AnyTLSPort, opts.RealityServer)
			case "official.probe.cfsm":
				workerURL := strings.TrimSpace(stringifyAnyValue(customPrep.InputValues["cfsmWorkerUrl"]))
				if workerURL == "" && m.ProbeHubPort() != nil {
					if ep, _, ok := m.ProbeHubPort().ResolveHostProbeInjection(ctx, customPrep.HostID); ok && strings.TrimSpace(ep) != "" {
						workerURL = strings.TrimSpace(ep)
					}
				}
				if workerURL == "" {
					workerURL = "https://probe-hub.unconfigured.example/api/report"
				}
				if _, previewScript, berr := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
					WorkerURL: workerURL,
					HostLabel: fallbackStr(customPrep.HostID, "target-host"),
					HostID:    customPrep.HostID,
					NiceLevel: probe.DefaultCFSMNiceLevel,
				}, "[VAULT_SECRET]"); berr == nil {
					cmd = previewScript
				}
				summary = fmt.Sprintf("确认在主机 %s 上部署轻量单向 Go 探针 (cfsm-agent)", fallbackStr(customPrep.HostID, "target-host"))
			case "official.speedtest.nic":
				vp := intFromAny(customPrep.InputValues["vlessPort"], probe.DefaultVLESSInternalPort)
				ap := intFromAny(customPrep.InputValues["anytlsPort"], probe.DefaultAnyTLSInternalPort)
				cmd = fmt.Sprintf("probe.RunProtocolQuickSpeedtest host=%s vless=%d anytls=%d", fallbackStr(customPrep.HostID, "unbound"), vp, ap)
				summary = fmt.Sprintf("确认绑定本机网卡对 %s 执行隔离快测 (VLESS:%d / AnyTLS:%d)", fallbackStr(customPrep.HostID, "target-host"), vp, ap)
			case "official.sub.sync_and_publish":
				profID := fallbackStr(strings.TrimSpace(stringifyAnyValue(customPrep.InputValues["subscriptionProfileId"])), "sp_mobile_main")
				cmd = fmt.Sprintf("subscription.SyncAndPublishForWorkflow profile=%s", profID)
				summary = fmt.Sprintf("确认同步节点池并发布订阅方案「%s」", profID)
			}
		}
		scriptPath = customPrep.ScriptPath
		scriptSHA = customPrep.ScriptSHA256
		interp = customPrep.Interpreter
		sourceKind = customPrep.SourceKind
		envKeys = customPrep.EnvKeys

		// Strict Zero-Trust Gate for TestStep on custom/inline steps:
		// 1) prepareCustomNode already flagged approval (untrusted/drifted local_file, unpinned remote_url, local_confirm, requiresApproval=true)
		// 2) RiskLevel != "read_only" (write_confirm / local_confirm / empty)
		// 3) Runner kind is mutating/local (script_local, sftp_render, non-GET connector_http)
		// 4) local_file / local_bundle MUST have matching non-empty trustedSha256 even when read_only!
		// 5) inline script_remote MUST be strictly read-only (or pristine official read_only default)!
		// 6) subflow MUST recursively inspect child workflow steps (fail-CLOSED if missing/cycle/depth/mutating)!
		if customPrep.NeedsApproval || strings.TrimSpace(customDef.RiskLevel) != "read_only" {
			needsApproval = true
		}
		switch strings.TrimSpace(customDef.Runner.Kind) {
		case "script_local", "sftp_render":
			needsApproval = true
		case "connector_http":
			meth := strings.ToUpper(strings.TrimSpace(customDef.Runner.HTTPMethod))
			if meth != "" && meth != "GET" && meth != "HEAD" {
				needsApproval = true
			}
		case "script_remote":
			if src := customDef.Runner.Source; src != nil {
				switch strings.TrimSpace(src.Kind) {
				case "local_file", "local_bundle":
					trusted := strings.TrimSpace(src.TrustedSHA256)
					if trusted == "" || scriptSHA == "" || !strings.EqualFold(trusted, scriptSHA) {
						needsApproval = true
					}
				case "remote_url":
					if strings.TrimSpace(src.ExpectedSHA256) == "" {
						needsApproval = true
					}
				case "inline", "":
					if !isPristineOfficialScript(customDef) && !isReadOnlySSHScript(src.InlineScript) {
						needsApproval = true
						if cmd == "" {
							cmd = src.InlineScript
						}
					}
				default:
					needsApproval = true
				}
			}
		case "subflow":
			subWFID := strings.TrimSpace(customDef.Runner.SubflowWorkflowID)
			if subWFID == "" {
				subWFID = strings.TrimSpace(strAnyParam(interpCfg, "subflowWorkflowId"))
			}
			visited := map[string]bool{}
			if curWF := strings.TrimSpace(workflowID); curWF != "" {
				visited[curWF] = true
			}
			if m.subflowNeedsTestApproval(ctx, subWFID, visited, 0) {
				needsApproval = true
				if cmd == "" {
					cmd = "subflow:" + subWFID
				}
				if summary == "" {
					summary = fmt.Sprintf("确认试跑子流程「%s」（包含写操作或需确认步骤）", subWFID)
				}
			}
		default:
			needsApproval = true
		}
	} else {
		switch node.Type {
		case "trigger.form", "trigger.cron", "data.transform", "logic.branch", "output.artifact", "ai.step":
			needsApproval = false
		case "hitl.approve":
			needsApproval = true
			if summary == "" {
				summary = fmt.Sprintf("确认检查点「%s」", node.Label)
			}
		case "local.exec":
			needsApproval = true
			cmd = strAnyParam(interpCfg, "command")
			if summary == "" {
				summary = fmt.Sprintf("确认在本机执行命令：%s", truncateOneLine(cmd, 120))
			}
		case "sftp.render":
			needsApproval = true
			cmd = strAnyParam(interpCfg, "remotePath")
			if summary == "" {
				summary = fmt.Sprintf("确认通过 SFTP 写入远端配置：%s", cmd)
			}
		case "ssh.exec":
			cmd = strAnyParam(interpCfg, "script")
			if cmd == "" {
				cmd = strAnyParam(interpCfg, "command")
			}
			if boolFromMap(interpCfg, "requiresApproval", false) || !isReadOnlySSHScript(cmd) {
				needsApproval = true
				if summary == "" {
					summary = fmt.Sprintf("确认在目标主机执行写操作命令：%s", truncateOneLine(cmd, 120))
				}
			}
		case "connector.http":
			meth := strings.ToUpper(strings.TrimSpace(strAnyParam(interpCfg, "method")))
			p := strAnyParam(interpCfg, "path")
			cmd = strings.TrimSpace(meth + " " + p)
			if boolFromMap(interpCfg, "requiresApproval", false) || (meth != "" && meth != "GET" && meth != "HEAD") {
				needsApproval = true
				if summary == "" {
					summary = fmt.Sprintf("确认调用外部服务接口：%s", cmd)
				}
			}
		default:
			needsApproval = true
		}
	}

	if !needsApproval {
		return false, WorkflowApprovalRequest{}
	}

	var tweakFields []WorkflowInputField
	if rawTF, ok := node.Config["tweakFields"]; ok && rawTF != nil {
		if b, err := json.Marshal(rawTF); err == nil {
			_ = json.Unmarshal(b, &tweakFields)
		}
	}
	curVals := make(map[string]any)
	for _, tf := range tweakFields {
		if v, ok := inputs[tf.Key]; ok {
			curVals[tf.Key] = v
		} else if tf.DefaultValue != nil {
			curVals[tf.Key] = tf.DefaultValue
		}
	}
	if strings.TrimSpace(summary) == "" {
		summary = fmt.Sprintf("确认试跑步骤「%s」", node.Label)
	}

	app := WorkflowApprovalRequest{
		ApprovalID:       "wft_app_" + uuid.NewString()[:12],
		RunID:            runID,
		WorkflowID:       strings.TrimSpace(workflowID),
		NodeID:           node.ID,
		NodeLabel:        node.Label,
		Kind:             kind,
		Summary:          m.scrubStr(summary),
		Command:          m.scrubStr(cmd),
		ScriptPath:       m.scrubStr(scriptPath),
		ScriptSHA256:     scriptSHA,
		Interpreter:      interp,
		ScriptSourceKind: sourceKind,
		EnvKeys:          envKeys,
		TweakFields:      tweakFields,
		CurrentValues:    m.scrubAnyMap(curVals),
		Status:           "pending",
		CreatedAt:        time.Now().UTC().Format(time.RFC3339Nano),
	}
	return true, app
}

func (m *Manager) storeTestStepApproval(p pendingTestStepApproval) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.testApprovals == nil {
		m.testApprovals = make(map[string]pendingTestStepApproval)
	}
	now := time.Now().UTC()
	for id, ent := range m.testApprovals {
		if now.After(ent.ExpiresAt) {
			delete(m.testApprovals, id)
		}
	}
	if len(m.testApprovals) >= maxTestApprovals {
		// Evict oldest expiring entry
		var oldestID string
		var oldestExp time.Time
		for id, ent := range m.testApprovals {
			if oldestID == "" || ent.ExpiresAt.Before(oldestExp) {
				oldestID = id
				oldestExp = ent.ExpiresAt
			}
		}
		if oldestID != "" {
			delete(m.testApprovals, oldestID)
		}
	}
	m.testApprovals[p.ApprovalID] = p
}

func (m *Manager) claimTestStepApproval(approvalID string) (pendingTestStepApproval, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.testApprovals == nil {
		return pendingTestStepApproval{}, false
	}
	ent, ok := m.testApprovals[approvalID]
	if !ok {
		return pendingTestStepApproval{}, false
	}
	delete(m.testApprovals, approvalID)
	if time.Now().UTC().After(ent.ExpiresAt) {
		return pendingTestStepApproval{}, false
	}
	return ent, true
}

func (m *Manager) cancelTestStepApproval(approvalID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.testApprovals == nil {
		return false
	}
	if _, ok := m.testApprovals[approvalID]; ok {
		delete(m.testApprovals, approvalID)
		return true
	}
	return false
}

func extractDeclaredTweakKeys(cfg map[string]any) map[string]bool {
	if len(cfg) == 0 {
		return nil
	}
	rawTF, ok := cfg["tweakFields"]
	if !ok || rawTF == nil {
		return nil
	}
	var fields []WorkflowInputField
	b, err := json.Marshal(rawTF)
	if err != nil || json.Unmarshal(b, &fields) != nil || len(fields) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(fields))
	for _, f := range fields {
		if k := strings.TrimSpace(f.Key); k != "" {
			allowed[k] = true
		}
	}
	return allowed
}

func isPristineOfficialScript(def CustomNodeDef) bool {
	id := strings.TrimSpace(def.ID)
	if !strings.HasPrefix(id, "official.") || def.Runner.Source == nil {
		return false
	}
	orig, ok := OfficialCustomNodeDefault(id)
	if !ok || strings.TrimSpace(orig.RiskLevel) != "read_only" || orig.Runner.Source == nil {
		return false
	}
	return strings.TrimSpace(orig.Runner.Kind) == strings.TrimSpace(def.Runner.Kind) &&
		strings.TrimSpace(orig.Runner.Source.Kind) == strings.TrimSpace(def.Runner.Source.Kind) &&
		normalizeScriptNewlines(orig.Runner.Source.InlineScript) == normalizeScriptNewlines(def.Runner.Source.InlineScript)
}

// subflowNeedsTestApproval recursively inspects a child workflow for TestStep zero-trust gating.
// It fails CLOSED (returns true) when the subflow is missing, cyclic, exceeds maxSubflowDepth,
// or contains ANY enabled mutating/local/untrusted/approval-requiring step.
func (m *Manager) subflowNeedsTestApproval(ctx context.Context, subWFID string, visited map[string]bool, depth int) bool {
	subWFID = strings.TrimSpace(subWFID)
	if subWFID == "" || depth >= maxSubflowDepth || visited[subWFID] {
		return true
	}
	subDef, err := m.GetWorkflow(ctx, subWFID)
	if err != nil {
		return true
	}
	nextVisited := make(map[string]bool, len(visited)+1)
	for k, v := range visited {
		nextVisited[k] = v
	}
	nextVisited[subWFID] = true

	for _, rawNode := range subDef.Nodes {
		sn := NormalizeNode(rawNode)
		if sn.Policy.Disabled {
			continue
		}
		if sn.Type == CustomNodeType || sn.InlineDef != nil {
			sDef, ok, rerr := ResolveNodeCustomDef(sn, m.CustomNodes())
			if rerr != nil || !ok {
				return true
			}
			if strings.TrimSpace(sDef.RiskLevel) != "read_only" {
				return true
			}
			switch strings.TrimSpace(sDef.Runner.Kind) {
			case "script_local", "sftp_render":
				return true
			case "connector_http":
				meth := strings.ToUpper(strings.TrimSpace(sDef.Runner.HTTPMethod))
				if meth != "" && meth != "GET" && meth != "HEAD" {
					return true
				}
			case "subflow":
				if m.subflowNeedsTestApproval(ctx, sDef.Runner.SubflowWorkflowID, nextVisited, depth+1) {
					return true
				}
			case "script_remote":
				src := sDef.Runner.Source
				if src == nil {
					return true
				}
				switch strings.TrimSpace(src.Kind) {
				case "local_file", "local_bundle":
					if strings.TrimSpace(src.TrustedSHA256) == "" {
						return true
					}
				case "remote_url":
					if strings.TrimSpace(src.ExpectedSHA256) == "" {
						return true
					}
				case "inline", "":
					if !isPristineOfficialScript(sDef) && !isReadOnlySSHScript(src.InlineScript) {
						return true
					}
				default:
					return true
				}
			default:
				return true
			}
			continue
		}
		switch sn.Type {
		case "trigger.form", "trigger.cron", "data.transform", "logic.branch", "logic.batch", "output.artifact", "ai.step":
			continue
		case "hitl.approve", "local.exec", "sftp.render":
			return true
		case "ssh.exec":
			cmd := strAnyParam(sn.Config, "script")
			if cmd == "" {
				cmd = strAnyParam(sn.Config, "command")
			}
			if boolFromMap(sn.Config, "requiresApproval", false) || !isReadOnlySSHScript(cmd) {
				return true
			}
		case "connector.http":
			meth := strings.ToUpper(strings.TrimSpace(strAnyParam(sn.Config, "method")))
			if boolFromMap(sn.Config, "requiresApproval", false) || (meth != "" && meth != "GET" && meth != "HEAD") {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func (m *Manager) digestTestStepRequest(
	ctx context.Context,
	n Node,
	hasCustomDef bool,
	customDef CustomNodeDef,
	targetHostID string,
	rawInputs map[string]any,
	priorStepOutputs map[string]map[string]any,
) string {
	var subflowDigest string
	if hasCustomDef && strings.TrimSpace(customDef.Runner.Kind) == "subflow" {
		subWFID := strings.TrimSpace(customDef.Runner.SubflowWorkflowID)
		if subWFID != "" {
			if subDef, err := m.GetWorkflow(ctx, subWFID); err == nil {
				if sb, merr := json.Marshal(struct {
					Nodes []Node `json:"nodes"`
					Edges []Edge `json:"edges"`
				}{Nodes: subDef.Nodes, Edges: subDef.Edges}); merr == nil {
					sSum := sha256.Sum256(sb)
					subflowDigest = hex.EncodeToString(sSum[:])
				}
			}
		}
	}
	payload := struct {
		ID               string                    `json:"id"`
		Type             string                    `json:"type"`
		CustomNodeID     string                    `json:"customNodeId"`
		InlineDef        *CustomNodeDef            `json:"inlineDef,omitempty"`
		HostID           string                    `json:"hostId,omitempty"`
		Target           string                    `json:"target"`
		TargetHostID     string                    `json:"targetHostId"`
		Config           map[string]any            `json:"config"`
		Inputs           map[string]any            `json:"inputs,omitempty"`
		PriorStepOutputs map[string]map[string]any `json:"priorStepOutputs,omitempty"`
		SubflowDigest    string                    `json:"subflowDigest,omitempty"`
	}{
		ID:               n.ID,
		Type:             n.Type,
		CustomNodeID:     n.CustomNodeID,
		InlineDef:        n.InlineDef,
		HostID:           strings.TrimSpace(n.HostID),
		Target:           n.Target,
		TargetHostID:     strings.TrimSpace(targetHostID),
		Config:           n.Config,
		Inputs:           rawInputs,
		PriorStepOutputs: priorStepOutputs,
		SubflowDigest:    subflowDigest,
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var (
	reSafeNullRedirStrict = regexp.MustCompile(`(?:\s+[012]?>&\s*[012](?:\s|$)|\s+[012]?>\s*/dev/null(?:\s|$))`)
	reSafeEchoTemplateRef = regexp.MustCompile(`\{\{\s*(?:inputs|steps|item|host)\.[A-Za-z0-9_.-]+\s*\}\}`)
)

// pristineOfficialReadOnlyProbeScripts holds the exact built-in read-only probe scripts shipped
// inside Official Templates 02 & 03. Even a 1-byte modification drops out of this set and falls
// through to the strict allowlist lexical classifier below.
var pristineOfficialReadOnlyProbeScripts = map[string]bool{
	`LOAD=$(awk '{print $1}' /proc/loadavg 2>/dev/null || echo 0.00); MEM=$(free -m 2>/dev/null | awk '/^Mem:/{printf "%d/%dMB",$3,$2}'); printf '{"host":"%s","load":"%s","mem":"%s","status":"ok"}\n' "$(hostname 2>/dev/null || echo '{{item.hostId}}')" "${LOAD:-0.00}" "${MEM:-n/a}"`:                                             true,
	`SVC="sing-box"; if systemctl is-active --quiet "$SVC" 2>/dev/null || rc-service "$SVC" status >/dev/null 2>&1; then printf '{"healthy":true,"service":"%s"}\n' "$SVC"; else printf '{"healthy":false,"service":"%s"}\n' "$SVC"; fi`: true,
}

func isSafeSingleEchoLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed != "echo" && !strings.HasPrefix(trimmed, "echo ") && !strings.HasPrefix(trimmed, "echo\t") {
		return false
	}
	if strings.ContainsAny(trimmed, "|;&<>`$()\r\n\x00") {
		return false
	}
	if isL2, _ := agent.IsHighRiskL2SSHCommand(trimmed); isL2 {
		return false
	}
	// Strip valid {{inputs|steps|item|host.*}} placeholders and verify no stray shell brace expansions remain outside quotes.
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "echo"))
	rest = reSafeEchoTemplateRef.ReplaceAllString(rest, "VAL")
	inSingle := false
	inDouble := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble && (c == '{' || c == '}' || c == '\\') {
			return false
		}
	}
	return !inSingle && !inDouble
}

// isReadOnlySSHScript strictly verifies via allowlist lexical classification that a workflow
// SSH script is 100% read-only. Every active line must pass agent.IsSafeReadOnlySSHCommand
// (allowing only explicit stderr/null redirections 2>/dev/null and 2>&1) or be a pure
// shell-metacharacter-free echo line or exact built-in official template probe script.
// Any unknown binary, wrapper (env/nohup/bash), redirection, subshell, sensitive path, or
// parser ambiguity fails closed (returns false -> requires TrustDigest / HITL approval).
func isReadOnlySSHScript(raw string) bool {
	trimmed := strings.TrimSpace(normalizeScriptNewlines(raw))
	if trimmed == "" {
		return false
	}
	if pristineOfficialReadOnlyProbeScripts[trimmed] {
		return true
	}
	var activeLines []string
	for _, line := range strings.Split(trimmed, "\n") {
		lt := strings.TrimSpace(line)
		if lt == "" || strings.HasPrefix(lt, "#") {
			continue
		}
		activeLines = append(activeLines, lt)
	}
	if len(activeLines) == 0 {
		return false
	}
	for _, line := range activeLines {
		if isL2, _ := agent.IsHighRiskL2SSHCommand(line); isL2 {
			return false
		}
		// Strip ONLY exact whitespace-bounded 2>/dev/null, 1>/dev/null, >/dev/null, 2>&1.
		stripped := line
		for {
			next := reSafeNullRedirStrict.ReplaceAllString(stripped, " ")
			if next == stripped {
				break
			}
			stripped = next
		}
		stripped = strings.TrimSpace(stripped)
		if stripped == "" || strings.ContainsAny(stripped, "<>") {
			return false
		}
		if agent.IsSafeReadOnlySSHCommand(stripped) {
			continue
		}
		if isSafeSingleEchoLine(stripped) {
			continue
		}
		return false
	}
	return true
}

func extractFlattenedOutputKeys(out map[string]any) []string {
	if len(out) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var walk func(prefix string, m map[string]any, depth int)
	walk = func(prefix string, m map[string]any, depth int) {
		if depth > 3 || len(seen) >= 128 {
			return
		}
		for k, v := range m {
			cleanK := strings.TrimSpace(k)
			if cleanK == "" {
				continue
			}
			fullKey := cleanK
			if prefix != "" {
				fullKey = prefix + "." + cleanK
			}
			seen[fullKey] = struct{}{}
			if sub, ok := v.(map[string]any); ok && len(sub) > 0 && depth < 3 {
				walk(fullKey, sub, depth+1)
			}
		}
	}
	walk("", out, 0)
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func truncateLogExcerpt(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) <= maxTestLogExcerpt {
		return trimmed
	}
	return trimmed[:maxTestLogExcerpt] + "\n...[truncated]"
}
