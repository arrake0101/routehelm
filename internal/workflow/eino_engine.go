package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"

	"routehelm/internal/store"
	"routehelm/internal/vault"
	"routehelm/internal/workflow/blocks"
)

func init() {
	schema.RegisterName[WorkflowState]("routehelm_wf_state_v2")
	schema.RegisterName[einoInterruptState]("routehelm_wf_interrupt_state_v2")
	schema.RegisterName[einoResumeDecision]("routehelm_wf_resume_decision_v2")
	schema.RegisterName[WorkflowApprovalRequest]("routehelm_wf_approval_req_v2")
	compose.RegisterValuesMergeFunc[WorkflowState](mergeWorkflowStates)
}

// WorkflowState is the gob-serializable state flowing through CloudWeGo Eino graphs.
// Dynamic maps/slices are stored as scrubbed JSON strings so encoding/gob never fails
// on arbitrary JSON payloads and zero plaintext secrets ever enter SQLite checkpoints.
type WorkflowState struct {
	RunID           string
	WorkflowID      string
	WorkflowName    string
	TriggerSource   string
	BatchID         string
	BatchIndex      int
	BatchTotal      int
	FailPolicy        string
	InputsJSON        string
	TweakedInputsJSON string
	HostIDsJSON       string
	StepsJSON       string
	NodeStatesJSON  string
	HostStatesJSON  string
	ArtifactsJSON   string
	ItemJSON        string
	SkipNodeIDsJSON string
	LoopCountsJSON  string
	LastNodeID       string
	LastOutPort      string
	LastStatus       string
	ErrorText        string
	ZeroTokens       bool
	TrustedRun       bool
	StoppedEarlyByAI bool
}

type einoInterruptState struct {
	ApprovalJSON       string
	State              WorkflowState
	CanaryItemJSON     string
	RemainingItemsJSON string
	BatchResultsJSON   string
}

type einoResumeDecision struct {
	Approve         bool
	TweakParamsJSON string
	EditedCommand   string
}

func newInitialWorkflowState(
	runID, wfID, wfName, triggerSource, failPolicy string,
	inputs map[string]any,
	hostIDs []string,
	skipNodes map[string]bool,
	preloadedSteps map[string]map[string]any,
	preloadedNodeStates map[string]NodeRunState,
	batchID string,
	batchIdx, batchTotal int,
) WorkflowState {
	if inputs == nil {
		inputs = map[string]any{}
	}
	if preloadedSteps == nil {
		preloadedSteps = map[string]map[string]any{}
	}
	if preloadedNodeStates == nil {
		preloadedNodeStates = map[string]NodeRunState{}
	}
	if skipNodes == nil {
		skipNodes = map[string]bool{}
	}
	return WorkflowState{
		RunID:           runID,
		WorkflowID:      wfID,
		WorkflowName:    wfName,
		TriggerSource:   triggerSource,
		BatchID:         batchID,
		BatchIndex:      batchIdx,
		BatchTotal:      batchTotal,
		FailPolicy:      failPolicy,
		InputsJSON:      marshalJSONDefault(inputs, "{}"),
		HostIDsJSON:     marshalJSONDefault(hostIDs, "[]"),
		StepsJSON:       marshalJSONDefault(preloadedSteps, "{}"),
		NodeStatesJSON:  marshalJSONDefault(preloadedNodeStates, "{}"),
		HostStatesJSON:  "{}",
		ArtifactsJSON:   "[]",
		ItemJSON:        "{}",
		SkipNodeIDsJSON: marshalJSONDefault(skipNodes, "{}"),
		LoopCountsJSON:  "{}",
		ZeroTokens:      true,
	}
}

func marshalJSONDefault(v any, fallback string) string {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return fallback
	}
	return string(b)
}

func decodeMapJSON(raw string) map[string]any {
	out := make(map[string]any)
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		out = make(map[string]any)
	}
	return out
}

func decodeStepsJSON(raw string) map[string]map[string]any {
	out := make(map[string]map[string]any)
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		out = make(map[string]map[string]any)
	}
	return out
}

func decodeNodeStatesJSON(raw string) map[string]NodeRunState {
	out := make(map[string]NodeRunState)
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		out = make(map[string]NodeRunState)
	}
	return out
}

func decodeHostStatesJSON(raw string) map[string]HostRunState {
	out := make(map[string]HostRunState)
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		out = make(map[string]HostRunState)
	}
	return out
}

func decodeArtifactsJSON(raw string) []WorkflowArtifact {
	var out []WorkflowArtifact
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		out = []WorkflowArtifact{}
	}
	return out
}

func decodeBoolMapJSON(raw string) map[string]bool {
	out := make(map[string]bool)
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func decodeIntMapJSON(raw string) map[string]int {
	out := make(map[string]int)
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func decodeStringSliceJSON(raw string) []string {
	var out []string
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func mergeWorkflowStates(states []WorkflowState) (WorkflowState, error) {
	if len(states) == 0 {
		return WorkflowState{}, nil
	}
	merged := states[0]
	inputs := decodeMapJSON(merged.InputsJSON)
	steps := decodeStepsJSON(merged.StepsJSON)
	nodeStates := decodeNodeStatesJSON(merged.NodeStatesJSON)
	hostStates := decodeHostStatesJSON(merged.HostStatesJSON)
	artifacts := decodeArtifactsJSON(merged.ArtifactsJSON)
	seenArt := make(map[string]bool, len(artifacts))
	for _, a := range artifacts {
		seenArt[a.ID] = true
	}
	loopCounts := decodeIntMapJSON(merged.LoopCountsJSON)

	for i := 1; i < len(states); i++ {
		s := states[i]
		for k, v := range decodeMapJSON(s.InputsJSON) {
			inputs[k] = v
		}
		for k, v := range decodeStepsJSON(s.StepsJSON) {
			steps[k] = v
		}
		for k, v := range decodeNodeStatesJSON(s.NodeStatesJSON) {
			nodeStates[k] = v
		}
		for k, v := range decodeHostStatesJSON(s.HostStatesJSON) {
			hostStates[k] = v
		}
		for _, a := range decodeArtifactsJSON(s.ArtifactsJSON) {
			if !seenArt[a.ID] {
				seenArt[a.ID] = true
				artifacts = append(artifacts, a)
			}
		}
		for k, v := range decodeIntMapJSON(s.LoopCountsJSON) {
			if v > loopCounts[k] {
				loopCounts[k] = v
			}
		}
		if !s.ZeroTokens {
			merged.ZeroTokens = false
		}
		if s.TrustedRun {
			merged.TrustedRun = true
		}
		if s.StoppedEarlyByAI {
			merged.StoppedEarlyByAI = true
		}
		if s.ErrorText != "" && merged.ErrorText == "" {
			merged.ErrorText = s.ErrorText
		}
		if s.LastNodeID != "" {
			merged.LastNodeID = s.LastNodeID
			merged.LastOutPort = s.LastOutPort
			merged.LastStatus = s.LastStatus
		}
	}
	merged.InputsJSON = marshalJSONDefault(inputs, "{}")
	merged.StepsJSON = marshalJSONDefault(steps, "{}")
	merged.NodeStatesJSON = marshalJSONDefault(nodeStates, "{}")
	merged.HostStatesJSON = marshalJSONDefault(hostStates, "{}")
	merged.ArtifactsJSON = marshalJSONDefault(artifacts, "[]")
	merged.LoopCountsJSON = marshalJSONDefault(loopCounts, "{}")
	return merged, nil
}

func scrubWorkflowState(v *vault.Vault, st *WorkflowState) {
	if v == nil || st == nil {
		return
	}
	st.InputsJSON = v.ScrubText(st.InputsJSON)
	st.StepsJSON = v.ScrubText(st.StepsJSON)
	st.NodeStatesJSON = v.ScrubText(st.NodeStatesJSON)
	st.HostStatesJSON = v.ScrubText(st.HostStatesJSON)
	st.ArtifactsJSON = v.ScrubText(st.ArtifactsJSON)
	st.ItemJSON = v.ScrubText(st.ItemJSON)
	st.ErrorText = v.ScrubText(st.ErrorText)
}

// ============================================================
// SQLite-backed CloudWeGo Eino CheckPointStore
// ============================================================

type sqliteCheckPointStore struct {
	store      *store.Store
	vault      *vault.Vault
	runID      string
	workflowID string

	mu          sync.Mutex
	latestState WorkflowState
	latestNode  string
}

func (c *sqliteCheckPointStore) setSnapshot(nodeID string, st WorkflowState) {
	scrubWorkflowState(c.vault, &st)
	c.mu.Lock()
	c.latestNode = nodeID
	c.latestState = st
	c.mu.Unlock()
}

func (c *sqliteCheckPointStore) Get(ctx context.Context, checkPointID string) ([]byte, bool, error) {
	if c == nil || c.store == nil {
		return nil, false, nil
	}
	rec, err := c.store.GetWorkflowCheckpoint(ctx, checkPointID)
	if err != nil {
		if errors.Is(err, store.ErrWorkflowCheckpointNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(rec.Data) == 0 {
		return nil, false, nil
	}
	return rec.Data, true, nil
}

func (c *sqliteCheckPointStore) Set(ctx context.Context, checkPointID string, checkPoint []byte) error {
	if c == nil || c.store == nil {
		return nil
	}
	c.mu.Lock()
	snap := c.latestState
	nodeID := c.latestNode
	c.mu.Unlock()
	scrubWorkflowState(c.vault, &snap)
	stateJSON := marshalJSONDefault(snap, "{}")

	_, err := c.store.UpsertWorkflowCheckpoint(ctx, c.vault, store.WorkflowCheckpointRecord{
		CheckpointID: checkPointID,
		RunID:        c.runID,
		WorkflowID:   c.workflowID,
		NodeID:       nodeID,
		StateJSON:    stateJSON,
		Data:         checkPoint,
		Status:       "active",
	})
	return err
}

// ============================================================
// Eino Graph Compiler & Execution Runtime
// ============================================================

func (m *Manager) buildEinoCallbackHandler(runID, workflowID string) callbacks.Handler {
	return callbacks.NewHandlerBuilder().
		OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
			if info != nil && info.Name != "" && info.Name != "routehelm_wf_graph" && !strings.HasPrefix(info.Name, "batch_") {
				m.emit("workflow:step", map[string]any{
					"runId":      runID,
					"workflowId": workflowID,
					"nodeId":     info.Name,
					"status":     "running",
				})
			}
			return ctx
		}).
		OnErrorFn(func(ctx context.Context, info *callbacks.RunInfo, err error) context.Context {
			if info != nil && info.Name != "" {
				if _, isInt := compose.ExtractInterruptInfo(err); isInt {
					return ctx
				}
				m.logEvent("workflow", "warn", "workflow.eino", fmt.Sprintf("node %s error: %s", info.Name, m.scrubStr(err.Error())), map[string]any{
					"runId":  runID,
					"nodeId": info.Name,
				})
			}
			return ctx
		}).
		Build()
}

func (m *Manager) compileEinoGraph(
	ctx context.Context,
	def Definition,
	parentID string,
	cpStore *sqliteCheckPointStore,
	maxSteps int,
) (compose.Runnable[WorkflowState, WorkflowState], error) {
	def = NormalizeDefinition(def)

	scopeNodes := make([]Node, 0, len(def.Nodes))
	nodeByID := make(map[string]Node, len(def.Nodes))
	for _, n := range def.Nodes {
		if strings.TrimSpace(n.ParentID) == strings.TrimSpace(parentID) {
			scopeNodes = append(scopeNodes, n)
			nodeByID[n.ID] = n
		}
	}
	if len(scopeNodes) == 0 {
		return nil, fmt.Errorf("%w: no nodes in scope %q", ErrDAGInvalid, parentID)
	}

	outEdges := make(map[string][]Edge, len(scopeNodes))
	inDegree := make(map[string]int, len(scopeNodes))
	for _, n := range scopeNodes {
		inDegree[n.ID] = 0
	}
	for _, e := range def.Edges {
		if _, ok1 := nodeByID[e.Source]; !ok1 {
			continue
		}
		if _, ok2 := nodeByID[e.Target]; !ok2 {
			continue
		}
		outEdges[e.Source] = append(outEdges[e.Source], e)
		inDegree[e.Target]++
	}

	// Identify root entry nodes
	var roots []string
	if parentID == "" {
		for _, n := range scopeNodes {
			if n.Type == "trigger.form" || n.Type == "trigger.cron" {
				roots = append(roots, n.ID)
			}
		}
	}
	if len(roots) == 0 {
		for _, n := range scopeNodes {
			if inDegree[n.ID] == 0 {
				roots = append(roots, n.ID)
			}
		}
	}
	if len(roots) == 0 {
		roots = append(roots, scopeNodes[0].ID)
	}

	g := compose.NewGraph[WorkflowState, WorkflowState]()

	for _, nodeCopy := range scopeNodes {
		n := nodeCopy
		lambda := compose.InvokableLambda(func(lctx context.Context, st WorkflowState) (WorkflowState, error) {
			return m.executeEinoNode(lctx, def, n, st, cpStore)
		}, compose.WithLambdaCallbackEnable(true))
		if err := g.AddLambdaNode(n.ID, lambda, compose.WithNodeName(n.ID)); err != nil {
			return nil, fmt.Errorf("eino add node %s: %w", n.ID, err)
		}
	}

	for _, r := range roots {
		if err := g.AddEdge(compose.START, r); err != nil {
			return nil, fmt.Errorf("eino add START->%s: %w", r, err)
		}
	}

	// Wire edges and conditional branches
	for _, nodeCopy := range scopeNodes {
		n := nodeCopy
		edges := outEdges[n.ID]
		if len(edges) == 0 {
			if err := g.AddEdge(n.ID, compose.END); err != nil {
				return nil, fmt.Errorf("eino add %s->END: %w", n.ID, err)
			}
			continue
		}

		// Determine if this node needs a multi-branch router (branch, hitl, error-handling, multiple ports, or AI loop-back)
		endNodes := map[string]bool{compose.END: true}
		for _, e := range edges {
			endNodes[e.Target] = true
		}

		maxLoop := 2
		if n.Type == "ai.step" {
			if v := intFromMap(n.Config, "maxLoopIterations", 2); v > 0 {
				maxLoop = v
			}
			if maxLoop > 5 {
				maxLoop = 5
			}
		}

		nodeEdges := append([]Edge(nil), edges...)
		nodeType := n.Type
		nodeID := n.ID
		nodeOnFail := strings.ToLower(strings.TrimSpace(n.Policy.OnFail))
		branch := compose.NewGraphMultiBranch(func(_ context.Context, st WorkflowState) (map[string]bool, error) {
			targets := make(map[string]bool)
			// Handle disabled trigger short-circuit
			if (nodeType == "trigger.form" || nodeType == "trigger.cron") && st.LastStatus == "skipped" {
				targets[compose.END] = true
				return targets, nil
			}
			// Handle branch & hitl explicit ports
			if nodeType == "logic.branch" || nodeType == "hitl.approve" {
				wantPort := strings.TrimSpace(st.LastOutPort)
				for _, e := range nodeEdges {
					h := strings.TrimSpace(e.SourceHandle)
					if h == "" {
						h = "out"
					}
					if h == wantPort {
						targets[e.Target] = true
					}
				}
				if len(targets) == 0 && nodeType == "logic.branch" {
					for _, e := range nodeEdges {
						if strings.TrimSpace(e.SourceHandle) == "default" {
							targets[e.Target] = true
						}
					}
				}
				if len(targets) == 0 {
					targets[compose.END] = true
				}
				return targets, nil
			}

			// Handle error routing
			if st.LastStatus == "error" || st.LastStatus == "fail" {
				for _, e := range nodeEdges {
					if strings.TrimSpace(e.SourceHandle) == "error" {
						targets[e.Target] = true
					}
				}
				if len(targets) > 0 {
					return targets, nil
				}
				if st.FailPolicy == "continue_on_error" || nodeOnFail == "continue" {
					for _, e := range nodeEdges {
						if strings.TrimSpace(e.SourceHandle) != "error" {
							targets[e.Target] = true
						}
					}
				}
				if len(targets) == 0 {
					targets[compose.END] = true
				}
				return targets, nil
			}

			// Normal success routing (with bounded loop guard on ai.step!)
			loopCounts := decodeIntMapJSON(st.LoopCountsJSON)
			for _, e := range nodeEdges {
				h := strings.TrimSpace(e.SourceHandle)
				if h == "error" {
					continue
				}
				if nodeType == "ai.step" && loopCounts[nodeID+"->"+e.Target] >= maxLoop {
					continue
				}
				targets[e.Target] = true
			}
			if len(targets) == 0 {
				targets[compose.END] = true
			}
			return targets, nil
		}, endNodes)

		if err := g.AddBranch(n.ID, branch); err != nil {
			return nil, fmt.Errorf("eino add branch %s: %w", n.ID, err)
		}
	}

	if maxSteps <= 0 {
		maxSteps = 48
	}
	graphName := "routehelm_wf_graph"
	if parentID != "" {
		graphName = "batch_" + parentID
	}
	opts := []compose.GraphCompileOption{
		compose.WithGraphName(graphName),
		compose.WithNodeTriggerMode(compose.AnyPredecessor),
		compose.WithMaxRunSteps(maxSteps),
	}
	if cpStore != nil {
		opts = append(opts, compose.WithCheckPointStore(cpStore))
	}
	return g.Compile(ctx, opts...)
}

func (m *Manager) buildVarsFromState(st WorkflowState, nodeCfg map[string]any) map[string]any {
	inputs := decodeMapJSON(st.InputsJSON)
	item := decodeMapJSON(st.ItemJSON)
	stepsTyped := decodeStepsJSON(st.StepsJSON)
	steps := make(map[string]any, len(stepsTyped))
	for k, v := range stepsTyped {
		steps[k] = v
	}
	vars := map[string]any{
		"inputs":  inputs,
		"item":    item,
		"config":  nodeCfg,
		"steps":   steps,
		"trigger": inputs,
	}
	// Convenience host object when item.hostId or inputs.targetHostId is set
	hostID := ""
	if hid, ok := item["hostId"].(string); ok && hid != "" {
		hostID = hid
	} else if hid, ok := inputs["targetHostId"].(string); ok && hid != "" {
		hostID = hid
	} else if hid, ok := inputs["hostId"].(string); ok && hid != "" {
		hostID = hid
	}
	if hostID != "" && m.store != nil {
		if h, err := m.store.GetHost(context.Background(), hostID); err == nil {
			vars["host"] = map[string]any{
				"id":          h.ID,
				"name":        h.Name,
				"host":        h.Host,
				"port":        h.Port,
				"username":    h.Username,
				"provider":    h.Provider,
				"region":      h.Region,
				"networkMode": h.NetworkMode,
				"internalIp":  h.InternalIP,
			}
		}
	}
	return vars
}

func (m *Manager) executeEinoNode(
	ctx context.Context,
	def Definition,
	n Node,
	st WorkflowState,
	cpStore *sqliteCheckPointStore,
) (WorkflowState, error) {
	if ctx.Err() != nil {
		return st, ctx.Err()
	}

	// 1. Re-run from Node: skip already-completed upstream nodes cleanly (0 re-execution!)
	skipMap := decodeBoolMapJSON(st.SkipNodeIDsJSON)
	if skipMap[n.ID] {
		steps := decodeStepsJSON(st.StepsJSON)
		st.LastNodeID = n.ID
		st.LastStatus = "pass"
		st.LastOutPort = "out"
		if prev, ok := steps[n.ID]; ok {
			if op, ok2 := prev["outPort"].(string); ok2 && op != "" {
				st.LastOutPort = op
			}
			if ps, ok2 := prev["status"].(string); ok2 && ps != "" {
				st.LastStatus = ps
			}
		}
		if cpStore != nil {
			cpStore.setSnapshot(n.ID, st)
		}
		return st, nil
	}

	// Track loop visits for ai.step loop-back safety
	loopCounts := decodeIntMapJSON(st.LoopCountsJSON)
	if st.LastNodeID != "" {
		loopCounts[st.LastNodeID+"->"+n.ID]++
		st.LoopCountsJSON = marshalJSONDefault(loopCounts, "{}")
	}

	if n.Policy.Disabled {
		return m.recordStepResult(ctx, n, st, cpStore, blocks.StepOutput{
			Status:     "skipped",
			OutPort:    "out",
			Output:     map[string]any{"skipped": true},
			Logs:       "node disabled by policy",
			ZeroWrite:  true,
			ZeroTokens: true,
		}, 0, n.Config, ""), nil
	}

	// On Eino cross-restart checkpoint resume, restore full WorkflowState before resolving vars/concurrencyKey/batch items!
	if wasInt, hasState, saved := compose.GetInterruptState[einoInterruptState](ctx); wasInt && hasState && saved.State.RunID != "" {
		st = saved.State
	}

	// Pre-resolve custom.node definition so default concurrency locks & approval metadata apply cleanly!
	var (
		hasCustomDef bool
		customDef    CustomNodeDef
		customPrep   customNodePrepared
	)
	if n.Type == CustomNodeType || n.InlineDef != nil {
		cdef, okDef, cerr := ResolveNodeCustomDef(n, m.CustomNodes())
		if cerr != nil || !okDef {
			errMsg := "custom node definition could not be resolved"
			if cerr != nil {
				errMsg = m.scrubStr(cerr.Error())
			}
			return m.recordStepResult(ctx, n, st, cpStore, blocks.StepOutput{
				Status:  "error",
				OutPort: "error",
				Error:   errMsg,
			}, 0, n.Config, ""), nil
		}
		customDef = cdef
		hasCustomDef = true
		if n.ConcurrencyKey == "" && strings.TrimSpace(cdef.DefaultConcurrencyKey) != "" {
			n.ConcurrencyKey = strings.TrimSpace(cdef.DefaultConcurrencyKey)
		}
		if n.ConcurrencyLimit == 0 && cdef.DefaultConcurrencyLimit > 0 {
			n.ConcurrencyLimit = cdef.DefaultConcurrencyLimit
		}
	}

	// Build vars & resolve concurrencyKey BEFORE locking
	vars := m.buildVarsFromState(st, n.Config)
	if n.ConcurrencyKey != "" {
		resolvedKey := n.ConcurrencyKey
		if strings.Contains(resolvedKey, "{{") {
			if rk, err := InterpolateString(resolvedKey, vars); err == nil {
				resolvedKey = rk
			}
		}
		var release func()
		var lockErr error
		ctx, release, lockErr = m.lockPool.AcquireContext(ctx, resolvedKey, n.ConcurrencyLimit)
		if lockErr != nil {
			return st, lockErr
		}
		defer release()
	}

	// 2. Special Eino container node: logic.batch (Fan-Out -> Fan-In nested sub-graph + canary interrupt!)
	if n.Type == "logic.batch" {
		return m.executeEinoBatchNode(ctx, def, n, st, cpStore)
	}

	// 3. Special Eino interrupt nodes: hitl.approve, local.exec (mandatory gate), ssh.exec/sftp.render/custom.node
	interpCfg, interpErr := InterpolateParams(n.Config, vars)
	if interpErr != nil {
		// Keep raw config on branch/approval if interpolation fails on an optional field
		interpCfg = cloneAnyMap(n.Config)
	}

	needsApproval := false
	approvalKind := n.Type
	approvalCmd := ""
	approvalSummaryOverride := ""
	approvalScriptPath := ""
	approvalScriptSHA := ""
	approvalInterp := ""
	approvalSourceKind := ""
	var approvalEnvKeys []string

	if hasCustomDef {
		p, perr := m.prepareCustomNode(customDef, n, st, vars, decodeStringSliceJSON(st.HostIDsJSON))
		if perr != nil {
			return m.recordStepResult(ctx, n, st, cpStore, blocks.StepOutput{
				Status:  "error",
				OutPort: "error",
				Error:   m.scrubStr(perr.Error()),
			}, 0, interpCfg, ""), nil
		}
		customPrep = p
		needsApproval = p.NeedsApproval
		approvalKind = CustomNodeType
		approvalCmd = p.ApprovalCmd
		approvalSummaryOverride = p.ApprovalSummary
		approvalScriptPath = p.ScriptPath
		approvalScriptSHA = p.ScriptSHA256
		approvalInterp = p.Interpreter
		approvalSourceKind = p.SourceKind
		approvalEnvKeys = p.EnvKeys
	} else {
		switch n.Type {
		case "hitl.approve":
			needsApproval = true
		case "local.exec":
			needsApproval = blocks.LocalExecRequiresApproval(interpCfg)
			approvalCmd = strAnyParam(interpCfg, "command")
		case "ssh.exec":
			needsApproval = boolFromMap(interpCfg, "requiresApproval", false)
			approvalCmd = strAnyParam(interpCfg, "script")
			if approvalCmd == "" {
				approvalCmd = strAnyParam(interpCfg, "command")
			}
		case "sftp.render":
			needsApproval = boolFromMap(interpCfg, "requiresApproval", false)
			approvalCmd = strAnyParam(interpCfg, "remotePath")
		case "connector.http":
			needsApproval = boolFromMap(interpCfg, "requiresApproval", false)
			approvalCmd = strings.TrimSpace(strAnyParam(interpCfg, "method") + " " + strAnyParam(interpCfg, "path"))
		}
	}

	// Wave 25: Trusted workflow runs execute all mutating/local steps with ZERO per-step popups!
	// Only explicit operator-placed `hitl.approve` checkpoints pause inside a trusted run.
	if st.TrustedRun && n.Type != "hitl.approve" {
		needsApproval = false
	}

	var resumeDecision einoResumeDecision
	var hasResume bool
	if needsApproval {
		wasInt, hasState, saved := compose.GetInterruptState[einoInterruptState](ctx)
		if !wasInt {
			approvalID := "wfa_app_" + uuid.NewString()[:12]
			summary := strAnyParam(interpCfg, "summary")
			if strings.TrimSpace(summary) == "" && strings.TrimSpace(approvalSummaryOverride) != "" {
				summary = approvalSummaryOverride
			}
			if strings.TrimSpace(summary) == "" {
				if approvalCmd != "" {
					summary = fmt.Sprintf("Confirm %s (%s): %s", n.Label, n.Type, m.scrubStr(approvalCmd))
				} else {
					summary = fmt.Sprintf("Confirm %s before continuing", n.Label)
				}
			}
			var tweakFields []WorkflowInputField
			if rawTF, ok := n.Config["tweakFields"]; ok && rawTF != nil {
				if b, err := json.Marshal(rawTF); err == nil {
					_ = json.Unmarshal(b, &tweakFields)
				}
			}
			curInputs := decodeMapJSON(st.InputsJSON)
			curVals := make(map[string]any)
			for _, tf := range tweakFields {
				if v, ok := curInputs[tf.Key]; ok {
					curVals[tf.Key] = v
				} else if tf.DefaultValue != nil {
					curVals[tf.Key] = tf.DefaultValue
				}
			}
			appReq := WorkflowApprovalRequest{
				ApprovalID:       approvalID,
				RunID:            st.RunID,
				WorkflowID:       st.WorkflowID,
				NodeID:           n.ID,
				NodeLabel:        n.Label,
				Kind:             approvalKind,
				Summary:          m.scrubStr(summary),
				Command:          m.scrubStr(approvalCmd),
				ScriptPath:       m.scrubStr(approvalScriptPath),
				ScriptSHA256:     approvalScriptSHA,
				Interpreter:      approvalInterp,
				ScriptSourceKind: approvalSourceKind,
				EnvKeys:          approvalEnvKeys,
				TweakFields:      tweakFields,
				CurrentValues:    m.scrubAnyMap(curVals),
				Status:           "pending",
				CreatedAt:        time.Now().UTC().Format(time.RFC3339Nano),
			}
			nodeStates := decodeNodeStatesJSON(st.NodeStatesJSON)
			nodeStates[n.ID] = NodeRunState{
				NodeID:            n.ID,
				Status:            "waiting_hitl",
				Summary:           appReq.Summary,
				PendingApprovalID: approvalID,
			}
			st.NodeStatesJSON = marshalJSONDefault(nodeStates, "{}")
			st.LastNodeID = n.ID
			st.LastStatus = "waiting_hitl"
			scrubWorkflowState(m.vault, &st)
			if cpStore != nil {
				cpStore.setSnapshot(n.ID, st)
			}
			return st, compose.StatefulInterrupt(ctx, appReq, einoInterruptState{
				ApprovalJSON: marshalJSONDefault(appReq, "{}"),
				State:        st,
			})
		}

		isRes, hasData, dec := compose.GetResumeContext[einoResumeDecision](ctx)
		if !isRes {
			// Another interrupt point was targeted; preserve this interrupt state
			var prevApp WorkflowApprovalRequest
			_ = json.Unmarshal([]byte(saved.ApprovalJSON), &prevApp)
			return st, compose.StatefulInterrupt(ctx, prevApp, saved)
		}
		if hasState {
			st = saved.State
		}
		if hasData {
			resumeDecision = dec
			hasResume = true
		}

		// TOCTOU defense: if the operator approved a specific script SHA-256 fingerprint,
		// verify the live script on disk has NOT changed before resuming execution!
		if n.Type == CustomNodeType && hasCustomDef && resumeDecision.Approve && strings.TrimSpace(saved.ApprovalJSON) != "" {
			var approvedReq WorkflowApprovalRequest
			if json.Unmarshal([]byte(saved.ApprovalJSON), &approvedReq) == nil {
				approvedSHA := strings.TrimSpace(approvedReq.ScriptSHA256)
				liveSHA := strings.TrimSpace(customPrep.ScriptSHA256)
				if approvedSHA != "" && liveSHA != "" && !strings.EqualFold(approvedSHA, liveSHA) {
					return m.recordStepResult(ctx, n, st, cpStore, blocks.StepOutput{
						Status:    "error",
						OutPort:   "error",
						Output:    map[string]any{"approvedSha256": approvedSHA, "liveSha256": liveSHA},
						Logs:      fmt.Sprintf("custom.node[%s] aborted: script SHA-256 changed after approval", customDef.ID),
						Error:     fmt.Sprintf("script SHA-256 changed while awaiting approval (approved=%s live=%s); re-run required", shortSHA(approvedSHA), shortSHA(liveSHA)),
						ZeroWrite: true,
					}, 0, interpCfg, customPrep.HostID), nil
				}
			}
		}

		// Merge any tweakParams into st.Inputs so ALL downstream nodes see updated values!
		if hasResume && strings.TrimSpace(resumeDecision.TweakParamsJSON) != "" && strings.TrimSpace(resumeDecision.TweakParamsJSON) != "{}" {
			tweaks := decodeMapJSON(resumeDecision.TweakParamsJSON)
			if len(tweaks) > 0 {
				inputs := decodeMapJSON(st.InputsJSON)
				mergedTweaks := decodeMapJSON(st.TweakedInputsJSON)
				for k, v := range tweaks {
					inputs[k] = v
					mergedTweaks[k] = v
				}
				st.InputsJSON = marshalJSONDefault(inputs, "{}")
				st.TweakedInputsJSON = marshalJSONDefault(mergedTweaks, "{}")
				vars = m.buildVarsFromState(st, n.Config)
				if reInterp, err := InterpolateParams(n.Config, vars); err == nil {
					interpCfg = reInterp
				}
				if hasCustomDef {
					if rePrep, perr := m.prepareCustomNode(customDef, n, st, vars, decodeStringSliceJSON(st.HostIDsJSON)); perr == nil {
						customPrep = rePrep
					}
				}
			}
		}

		// If non-hitl.approve node (local.exec / ssh.exec / sftp.render / custom.node) was REJECTED, stop cleanly without executing!
		if n.Type != "hitl.approve" && !resumeDecision.Approve {
			return m.recordStepResult(ctx, n, st, cpStore, blocks.StepOutput{
				Status:    "fail",
				OutPort:   "error",
				Output:    map[string]any{"approved": false},
				Logs:      fmt.Sprintf("%s rejected by operator", n.Type),
				Error:     "execution rejected by operator",
				ZeroWrite: true,
			}, 0, interpCfg, ""), nil
		}
	}

	// 4. Execute custom.node OR atomic block (with bounded Policy.Retries 0..3)
	maxRetries := n.Policy.Retries
	if maxRetries < 0 {
		maxRetries = 0
	}
	if maxRetries > 3 {
		maxRetries = 3
	}
	if hasCustomDef {
		start := time.Now()
		var stepOut blocks.StepOutput
		var execErr error
		for attempt := 0; attempt <= maxRetries; attempt++ {
			stepOut, execErr = m.executeCustomNode(ctx, def, n, st, customPrep, resumeDecision.EditedCommand)
			if execErr == nil && stepOut.Status != "error" && stepOut.Status != "fail" {
				break
			}
			if attempt < maxRetries {
				select {
				case <-ctx.Done():
					break
				case <-time.After(200 * time.Millisecond):
				}
			}
		}
		durMs := time.Since(start).Milliseconds()
		if execErr != nil {
			stepOut = blocks.StepOutput{
				Status:  "error",
				OutPort: "error",
				Error:   m.scrubStr(execErr.Error()),
			}
		}
		prevErrText := st.ErrorText
		nextSt := m.recordStepResult(ctx, n, st, cpStore, stepOut, durMs, interpCfg, customPrep.HostID)
		if (stepOut.Status == "error" || stepOut.Status == "fail") && prevErrText == "" && hasHandledErrorRoute(def, n) {
			nextSt.ErrorText = ""
			if cpStore != nil {
				cpStore.setSnapshot(n.ID, nextSt)
			}
		}
		return nextSt, nil
	}
	exec, ok := m.reg.Get(n.Type)
	if !ok {
		return st, fmt.Errorf("unknown atomic node type %q", n.Type)
	}

	inputs := decodeMapJSON(st.InputsJSON)
	item := decodeMapJSON(st.ItemJSON)
	hostIDs := decodeStringSliceJSON(st.HostIDsJSON)
	stepsMap := decodeStepsJSON(st.StepsJSON)
	upstreamOut := make(map[string]map[string]any, len(stepsMap))
	for sid, entry := range stepsMap {
		if om, ok := entry["output"].(map[string]any); ok {
			upstreamOut[sid] = om
		} else {
			upstreamOut[sid] = entry
		}
	}

	var hostRec store.HostRecord
	targetHostID := resolveTargetHostForNode(n, interpCfg, item, inputs, hostIDs)
	if targetHostID != "" && m.store != nil {
		if h, gerr := m.store.GetHost(ctx, targetHostID); gerr == nil {
			hostRec = h
		}
	}

	ecParams := interpCfg
	paramsInterpolated := interpErr == nil
	if n.Type == "logic.branch" || n.Type == "output.artifact" {
		// logic.branch evaluates cases[].expr directly against vars; output.artifact resolves rowsExpr & valueTemplate
		ecParams = cloneAnyMap(n.Config)
		paramsInterpolated = false
	}

	tweakMap := map[string]any{}
	if hasResume && strings.TrimSpace(resumeDecision.TweakParamsJSON) != "" {
		tweakMap = decodeMapJSON(resumeDecision.TweakParamsJSON)
	}

	ec := blocks.ExecContext{
		RunID:              st.RunID,
		WorkflowID:         st.WorkflowID,
		WorkflowName:       st.WorkflowName,
		NodeID:             n.ID,
		Host:               hostRec,
		AllHostIDs:         hostIDs,
		Inputs:             inputs,
		Item:               item,
		TriggerPayload:     inputs,
		UpstreamOutputs:    upstreamOut,
		Vars:               vars,
		Params:             ecParams,
		ParamsInterpolated: paramsInterpolated,
		TimeoutSec:         n.Policy.TimeoutSec,
		ProviderID:         n.Policy.ProviderID,
		ModelID:            n.Policy.ModelID,
		IsResumed:          hasResume,
		Approved:           resumeDecision.Approve,
		TweakParams:        tweakMap,
		EditedCommand:      resumeDecision.EditedCommand,
	}

	start := time.Now()
	var stepOut blocks.StepOutput
	var execErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		stepOut, execErr = exec.Execute(ctx, ec, m.runtimeDeps())
		if execErr == nil && stepOut.Status != "error" && stepOut.Status != "fail" {
			break
		}
		if attempt < maxRetries {
			select {
			case <-ctx.Done():
				break
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	durMs := time.Since(start).Milliseconds()
	if execErr != nil {
		stepOut = blocks.StepOutput{
			Status:  "error",
			OutPort: "error",
			Error:   m.scrubStr(execErr.Error()),
		}
	}

	// Wave 25: if ai.step decided stop_early with stopOnFalse=true, safely skip all downstream nodes
	// and mark st.StoppedEarlyByAI = true so the playbook finishes cleanly without running remaining writes!
	if n.Type == "ai.step" && stepOut.Status == "pass" && (stepOut.OutPort == "stop_early" || boolFromMap(stepOut.Output, "stopEarly", false)) {
		st.StoppedEarlyByAI = true
		down := computeDownstreamNodes(def, n.ID)
		skipMap := decodeBoolMapJSON(st.SkipNodeIDsJSON)
		if skipMap == nil {
			skipMap = make(map[string]bool)
		}
		for dnID := range down {
			if dnID != n.ID {
				skipMap[dnID] = true
			}
		}
		st.SkipNodeIDsJSON = marshalJSONDefault(skipMap, "{}")
		stepOut.OutPort = "out"
	}

	// If trigger.form or trigger.cron produced merged default inputs, persist them into st.InputsJSON!
	if (n.Type == "trigger.form" || n.Type == "trigger.cron") && stepOut.Output != nil {
		if outInputs, ok := stepOut.Output["inputs"].(map[string]any); ok {
			mergedInputs := decodeMapJSON(st.InputsJSON)
			for k, v := range outInputs {
				if _, exists := mergedInputs[k]; !exists {
					mergedInputs[k] = v
				}
			}
			st.InputsJSON = marshalJSONDefault(mergedInputs, "{}")
		}
	}

	// Persist emitted artifacts from output.artifact into SQLite & st.ArtifactsJSON!
	if n.Type == "output.artifact" && stepOut.Output != nil {
		if rawArts, ok := stepOut.Output["artifacts"]; ok {
			b, _ := json.Marshal(rawArts)
			var arts []WorkflowArtifact
			if json.Unmarshal(b, &arts) == nil && len(arts) > 0 {
				existing := decodeArtifactsJSON(st.ArtifactsJSON)
				for _, art := range arts {
					art.RunID = st.RunID
					art.NodeID = n.ID
					if art.ID == "" {
						art.ID = "wfa_" + uuid.NewString()[:12]
					}
					if art.CreatedAt == "" {
						art.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
					}
					existing = append(existing, art)
					if m.store != nil {
						_, _ = m.store.UpsertWorkflowArtifact(ctx, m.vault, store.WorkflowArtifactRecord{
							ID:          art.ID,
							RunID:       st.RunID,
							WorkflowID:  st.WorkflowID,
							NodeID:      n.ID,
							Kind:        art.Kind,
							Title:       art.Title,
							Subtitle:    art.Subtitle,
							Value:       art.Value,
							ColumnsJSON: marshalJSONDefault(art.Columns, "[]"),
							RowsJSON:    marshalJSONDefault(art.Rows, "[]"),
							Filename:    art.Filename,
							CreatedAt:   art.CreatedAt,
						})
					}
					m.emit("workflow:artifact", art)
				}
				st.ArtifactsJSON = marshalJSONDefault(existing, "[]")
			}
		}
	}

	prevErrText := st.ErrorText
	nextSt := m.recordStepResultWithHostName(ctx, n, st, cpStore, stepOut, durMs, ecParams, targetHostID, hostRec.Name)
	if (stepOut.Status == "error" || stepOut.Status == "fail") && prevErrText == "" && hasHandledErrorRoute(def, n) {
		nextSt.ErrorText = ""
		if cpStore != nil {
			cpStore.setSnapshot(n.ID, nextSt)
		}
	}
	return nextSt, nil
}

func hasHandledErrorRoute(def Definition, n Node) bool {
	hasAnyOut := false
	for _, e := range def.Edges {
		if strings.TrimSpace(e.Source) != n.ID {
			continue
		}
		hasAnyOut = true
		if strings.TrimSpace(e.SourceHandle) == "error" {
			return true
		}
	}
	return hasAnyOut && strings.EqualFold(strings.TrimSpace(n.Policy.OnFail), "continue")
}

func (m *Manager) executeEinoBatchNode(
	ctx context.Context,
	def Definition,
	n Node,
	st WorkflowState,
	cpStore *sqliteCheckPointStore,
) (WorkflowState, error) {
	strategy := strings.ToLower(strings.TrimSpace(strAnyParam(n.Config, "strategy")))
	if strategy == "" {
		strategy = "canary"
	}
	maxConc := intFromMap(n.Config, "maxConcurrency", 3)
	if maxConc <= 0 {
		maxConc = 3
	}
	if maxConc > 16 {
		maxConc = 16
	}
	continueOnErr := boolFromMap(n.Config, "continueOnError", true)

	// Compile nested child Eino graph for this logic.batch container
	childGraph, err := m.compileEinoGraph(ctx, def, n.ID, nil, 32)
	if err != nil {
		// Empty batch group gracefully passes with 0 items
		return m.recordStepResult(ctx, n, st, cpStore, blocks.StepOutput{
			Status:     "pass",
			OutPort:    "out",
			Output:     map[string]any{"passedItems": []any{}, "failedItems": []any{}, "results": []any{}, "summary": "empty batch container"},
			Logs:       "logic.batch has no child nodes",
			ZeroWrite:  true,
			ZeroTokens: true,
		}, 0, n.Config, ""), nil
	}

	runOneItem := func(itemCtx context.Context, idx int, item map[string]any) map[string]any {
		itemSt := st
		itemSt.ItemJSON = marshalJSONDefault(item, "{}")
		itemSt.SkipNodeIDsJSON = "{}"
		itemSt.ErrorText = ""
		itemSt.LastStatus = ""
		outSt, runErr := childGraph.Invoke(itemCtx, itemSt)
		itemSteps := decodeStepsJSON(outSt.StepsJSON)
		itemNodeStates := decodeNodeStatesJSON(outSt.NodeStatesJSON)
		// Collect only child node outputs for this item
		childOutputs := make(map[string]any)
		passed := runErr == nil && outSt.LastStatus != "error" && outSt.LastStatus != "fail" && outSt.ErrorText == ""
		errMsg := outSt.ErrorText
		if runErr != nil {
			passed = false
			errMsg = m.scrubStr(runErr.Error())
		}
		for _, cn := range def.Nodes {
			if cn.ParentID == n.ID {
				if cs, ok := itemSteps[cn.ID]; ok {
					childOutputs[cn.ID] = cs["output"]
				}
				if ns, ok := itemNodeStates[cn.ID]; ok && (ns.Status == "failed" || ns.Status == "error") {
					passed = false
					if errMsg == "" {
						errMsg = ns.Error
					}
				}
			}
		}
		hostID, _ := item["hostId"].(string)
		if hostID == "" {
			hostID, _ = item["id"].(string)
		}
		res := map[string]any{
			"index":   idx,
			"hostId":  hostID,
			"item":    item,
			"passed":  passed,
			"status":  map[bool]string{true: "passed", false: "failed"}[passed],
			"error":   errMsg,
			"outputs": childOutputs,
		}
		// Flatten top-level stdout/json from last child step for easy metrics_table display!
		for _, cn := range def.Nodes {
			if cn.ParentID == n.ID {
				if co, ok := childOutputs[cn.ID].(map[string]any); ok {
					if j, ok := co["json"].(map[string]any); ok {
						for jk, jv := range j {
							res[jk] = jv
						}
					}
				}
			}
		}
		return res
	}

	start := time.Now()
	vars := m.buildVarsFromState(st, n.Config)
	items := resolveBatchItems(n.Config, vars, decodeStringSliceJSON(st.HostIDsJSON))

	// Check if resuming a canary interrupt!
	wasInt, hasState, saved := compose.GetInterruptState[einoInterruptState](ctx)
	var allResults []map[string]any

	if strategy == "canary" && len(items) > 1 {
		if !wasInt {
			// Run item 0 (canary) first!
			canaryRes := runOneItem(ctx, 0, items[0])
			approvalID := "wfa_can_" + uuid.NewString()[:12]
			appReq := WorkflowApprovalRequest{
				ApprovalID:   approvalID,
				RunID:        st.RunID,
				WorkflowID:   st.WorkflowID,
				NodeID:       n.ID,
				NodeLabel:    n.Label,
				Kind:         "logic.batch",
				Summary:      fmt.Sprintf("试跑第 1 项已完成（状态：%v），确认后并行推开剩余 %d 项", canaryRes["status"], len(items)-1),
				CanaryResult: m.scrubAnyMap(canaryRes),
				Status:       "pending",
				CreatedAt:    time.Now().UTC().Format(time.RFC3339Nano),
			}
			nodeStates := decodeNodeStatesJSON(st.NodeStatesJSON)
			nodeStates[n.ID] = NodeRunState{
				NodeID:            n.ID,
				Status:            "waiting_hitl",
				Summary:           appReq.Summary,
				BatchTotal:        len(items),
				BatchDone:         1,
				PendingApprovalID: approvalID,
			}
			st.NodeStatesJSON = marshalJSONDefault(nodeStates, "{}")
			st.LastNodeID = n.ID
			st.LastStatus = "waiting_hitl"
			scrubWorkflowState(m.vault, &st)
			if cpStore != nil {
				cpStore.setSnapshot(n.ID, st)
			}
			return st, compose.StatefulInterrupt(ctx, appReq, einoInterruptState{
				ApprovalJSON:       m.scrubStr(marshalJSONDefault(appReq, "{}")),
				State:              st,
				CanaryItemJSON:     m.scrubStr(marshalJSONDefault(m.scrubAny(items[0]), "{}")),
				RemainingItemsJSON: m.scrubStr(marshalJSONDefault(m.scrubAny(items[1:]), "[]")),
				BatchResultsJSON:   m.scrubStr(marshalJSONDefault(m.scrubAny([]map[string]any{canaryRes}), "[]")),
			})
		}

		isRes, _, dec := compose.GetResumeContext[einoResumeDecision](ctx)
		if !isRes {
			var prevApp WorkflowApprovalRequest
			_ = json.Unmarshal([]byte(saved.ApprovalJSON), &prevApp)
			return st, compose.StatefulInterrupt(ctx, prevApp, saved)
		}
		if hasState {
			st = saved.State
		}
		_ = json.Unmarshal([]byte(saved.BatchResultsJSON), &allResults)
		if !dec.Approve {
			return m.finalizeBatchOutput(ctx, n, st, cpStore, allResults, len(items), time.Since(start).Milliseconds(), false), nil
		}
		var remItems []map[string]any
		_ = json.Unmarshal([]byte(saved.RemainingItemsJSON), &remItems)
		remResults := runBatchItemsParallel(ctx, remItems, 1, maxConc, continueOnErr, runOneItem)
		allResults = append(allResults, remResults...)
		return m.finalizeBatchOutput(ctx, n, st, cpStore, allResults, len(items), time.Since(start).Milliseconds(), true), nil
	}

	if strategy == "serial" {
		allResults = make([]map[string]any, 0, len(items))
		for idx, it := range items {
			if ctx.Err() != nil {
				break
			}
			res := runOneItem(ctx, idx, it)
			allResults = append(allResults, res)
			if ok, _ := res["passed"].(bool); !ok && !continueOnErr {
				break
			}
		}
	} else {
		// parallel (or canary with <= 1 item)
		allResults = runBatchItemsParallel(ctx, items, 0, maxConc, continueOnErr, runOneItem)
	}

	return m.finalizeBatchOutput(ctx, n, st, cpStore, allResults, len(items), time.Since(start).Milliseconds(), true), nil
}

func runBatchItemsParallel(
	ctx context.Context,
	items []map[string]any,
	indexOffset int,
	maxConc int,
	continueOnErr bool,
	fn func(context.Context, int, map[string]any) map[string]any,
) []map[string]any {
	if len(items) == 0 {
		return nil
	}
	results := make([]map[string]any, len(items))
	sem := make(chan struct{}, maxConc)
	batchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func(localIdx int, item map[string]any) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-batchCtx.Done():
				results[localIdx] = map[string]any{"index": indexOffset + localIdx, "item": item, "passed": false, "status": "cancelled"}
				return
			}
			res := fn(batchCtx, indexOffset+localIdx, item)
			results[localIdx] = res
			if ok, _ := res["passed"].(bool); !ok && !continueOnErr {
				cancel()
			}
		}(i, it)
	}
	wg.Wait()
	return results
}

func (m *Manager) finalizeBatchOutput(
	ctx context.Context,
	n Node,
	st WorkflowState,
	cpStore *sqliteCheckPointStore,
	results []map[string]any,
	total int,
	durMs int64,
	approved bool,
) WorkflowState {
	passedItems := make([]any, 0)
	failedItems := make([]any, 0)
	hostStates := decodeHostStatesJSON(st.HostStatesJSON)

	for _, r := range results {
		if r == nil {
			continue
		}
		hid, _ := r["hostId"].(string)
		if ok, _ := r["passed"].(bool); ok {
			passedItems = append(passedItems, r["item"])
			if hid != "" {
				hostStates[hid] = HostRunState{HostID: hid, HostName: hid, Stage: "rollout", Status: "pass", Summary: "batch item passed"}
			}
		} else {
			failedItems = append(failedItems, r["item"])
			errStr, _ := r["error"].(string)
			if hid != "" {
				hostStates[hid] = HostRunState{HostID: hid, HostName: hid, Stage: "rollout", Status: "fail", Error: errStr}
			}
		}
	}
	st.HostStatesJSON = marshalJSONDefault(hostStates, "{}")

	status := "pass"
	errText := ""
	if !approved {
		status = "fail"
		errText = "batch rollout cancelled after canary check"
	} else if len(failedItems) > 0 && len(passedItems) == 0 && total > 0 {
		status = "error"
		errText = fmt.Sprintf("all %d batch item(s) failed", len(failedItems))
	}
	summary := fmt.Sprintf("batch completed: %d/%d passed, %d failed", len(passedItems), total, len(failedItems))
	stepOut := blocks.StepOutput{
		Status:  status,
		OutPort: "out",
		Output: map[string]any{
			"passedItems": passedItems,
			"failedItems": failedItems,
			"results":     results,
			"summary":     summary,
		},
		Logs:       summary,
		Error:      errText,
		ZeroWrite:  false,
		ZeroTokens: true,
	}
	nextSt := m.recordStepResult(ctx, n, st, cpStore, stepOut, durMs, n.Config, "")
	// Enrich NodeRunState with batch counts
	ns := decodeNodeStatesJSON(nextSt.NodeStatesJSON)
	cur := ns[n.ID]
	cur.BatchTotal = total
	cur.BatchDone = len(passedItems) + len(failedItems)
	cur.BatchFailed = len(failedItems)
	ns[n.ID] = cur
	nextSt.NodeStatesJSON = marshalJSONDefault(ns, "{}")
	if cpStore != nil {
		cpStore.setSnapshot(n.ID, nextSt)
	}
	return nextSt
}

func resolveBatchItems(cfg map[string]any, vars map[string]any, fallbackHostIDs []string) []map[string]any {
	expr := strings.TrimSpace(strAnyParam(cfg, "itemsExpr"))
	var raw any
	if expr != "" {
		clean := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(expr, "{{"), "}}"))
		raw = blocks.ExtractJSONPath(vars, clean)
	}
	items := normalizeBatchItemsList(raw)
	if len(items) == 0 && len(fallbackHostIDs) > 0 {
		for _, hid := range fallbackHostIDs {
			items = append(items, map[string]any{"hostId": hid, "id": hid})
		}
	}
	return items
}

func normalizeBatchItemsList(raw any) []map[string]any {
	if raw == nil {
		return nil
	}
	switch arr := raw.(type) {
	case []string:
		out := make([]map[string]any, 0, len(arr))
		for _, s := range arr {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, map[string]any{"hostId": t, "id": t, "value": t})
			}
		}
		return out
	case []map[string]any:
		return arr
	case []any:
		out := make([]map[string]any, 0, len(arr))
		for _, it := range arr {
			switch tv := it.(type) {
			case string:
				if t := strings.TrimSpace(tv); t != "" {
					out = append(out, map[string]any{"hostId": t, "id": t, "value": t})
				}
			case map[string]any:
				out = append(out, tv)
			default:
				out = append(out, map[string]any{"value": tv})
			}
		}
		return out
	case string:
		var parsed any
		if json.Unmarshal([]byte(strings.TrimSpace(arr)), &parsed) == nil {
			return normalizeBatchItemsList(parsed)
		}
		var out []map[string]any
		for _, part := range strings.Split(arr, ",") {
			if t := strings.TrimSpace(part); t != "" {
				out = append(out, map[string]any{"hostId": t, "id": t, "value": t})
			}
		}
		return out
	default:
		return nil
	}
}

const maxWorkflowStateOutputTextRunes = 4096

func compactStepOutputForState(v any) any {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return v
	}
	var copied map[string]any
	for _, key := range []string{"stdout", "stderr"} {
		raw, exists := m[key]
		if !exists {
			continue
		}
		s, isStr := raw.(string)
		if !isStr {
			continue
		}
		runes := []rune(s)
		if len(runes) <= maxWorkflowStateOutputTextRunes {
			continue
		}
		if copied == nil {
			copied = make(map[string]any, len(m)+1)
			for k, val := range m {
				copied[k] = val
			}
		}
		head := (maxWorkflowStateOutputTextRunes * 65) / 100
		tail := (maxWorkflowStateOutputTextRunes * 30) / 100
		copied[key] = string(runes[:head]) + "\n...[checkpoint truncated]...\n" + string(runes[len(runes)-tail:])
		copied[key+"TruncatedInState"] = true
	}
	if copied != nil {
		return copied
	}
	return v
}

func (m *Manager) recordStepResult(
	ctx context.Context,
	n Node,
	st WorkflowState,
	cpStore *sqliteCheckPointStore,
	res blocks.StepOutput,
	durMs int64,
	inputCfg map[string]any,
	hostID string,
) WorkflowState {
	return m.recordStepResultWithHostName(ctx, n, st, cpStore, res, durMs, inputCfg, hostID, "")
}

func (m *Manager) recordStepResultWithHostName(
	ctx context.Context,
	n Node,
	st WorkflowState,
	cpStore *sqliteCheckPointStore,
	res blocks.StepOutput,
	durMs int64,
	inputCfg map[string]any,
	hostID string,
	knownHostName string,
) WorkflowState {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if res.Status == "" {
		res.Status = "pass"
	}
	if res.OutPort == "" {
		res.OutPort = "out"
	}
	if res.Output == nil {
		res.Output = map[string]any{}
	}
	if !res.ZeroTokens && n.Type == "ai.step" {
		st.ZeroTokens = false
	}

	scrubbedOut := m.scrubAny(res.Output)
	scrubbedLogs := m.scrubStr(res.Logs)
	scrubbedErr := m.scrubStr(res.Error)

	stepID := "wsl_" + uuid.NewString()[:12]
	if m.store != nil {
		_, _ = m.store.UpsertWorkflowStepLog(ctx, m.vault, store.WorkflowStepLogRecord{
			ID:         stepID,
			RunID:      st.RunID,
			HostID:     hostID,
			NodeID:     n.ID,
			BlockType:  n.Type,
			Status:     res.Status,
			OutPort:    res.OutPort,
			InputJSON:  marshalJSONDefault(m.scrubAny(inputCfg), "{}"),
			OutputJSON: marshalJSONDefault(scrubbedOut, "{}"),
			LogsText:   scrubbedLogs,
			ErrorText:  scrubbedErr,
			ZeroWrite:  res.ZeroWrite,
			DurationMs: durMs,
			Attempt:    1,
			StartedAt:  now,
			FinishedAt: now,
		})
	}

	steps := decodeStepsJSON(st.StepsJSON)
	steps[n.ID] = map[string]any{
		"status":  res.Status,
		"outPort": res.OutPort,
		"output":  compactStepOutputForState(scrubbedOut),
		"error":   scrubbedErr,
	}
	st.StepsJSON = marshalJSONDefault(steps, "{}")

	nodeStatus := "passed"
	if res.Status == "error" || res.Status == "fail" {
		nodeStatus = "failed"
		if st.ErrorText == "" {
			st.ErrorText = scrubbedErr
		}
	} else if res.Status == "skipped" {
		nodeStatus = "skipped"
	}
	nodeStates := decodeNodeStatesJSON(st.NodeStatesJSON)
	nodeStates[n.ID] = NodeRunState{
		NodeID:     n.ID,
		Status:     nodeStatus,
		DurationMs: durMs,
		Attempt:    1,
		Summary:    scrubbedLogs,
		Error:      scrubbedErr,
	}
	st.NodeStatesJSON = marshalJSONDefault(nodeStates, "{}")

	if hostID != "" {
		hostStates := decodeHostStatesJSON(st.HostStatesJSON)
		hName := strings.TrimSpace(knownHostName)
		if hName == "" {
			if prev, ok := hostStates[hostID]; ok && strings.TrimSpace(prev.HostName) != "" && prev.HostName != hostID {
				hName = prev.HostName
			}
		}
		if hName == "" {
			hName = hostID
			if m.store != nil {
				if h, err := m.store.GetHost(ctx, hostID); err == nil && h.Name != "" {
					hName = h.Name
				}
			}
		}
		hsStatus := "pass"
		if nodeStatus == "failed" {
			hsStatus = "fail"
		}
		hostStates[hostID] = HostRunState{
			HostID:     hostID,
			HostName:   hName,
			Stage:      "single",
			Status:     hsStatus,
			ZeroWrite:  res.ZeroWrite,
			ZeroTokens: st.ZeroTokens,
			DurationMs: durMs,
			Summary:    scrubbedLogs,
			Error:      scrubbedErr,
			FinishedAt: now,
		}
		st.HostStatesJSON = marshalJSONDefault(hostStates, "{}")
	}

	st.LastNodeID = n.ID
	st.LastOutPort = res.OutPort
	st.LastStatus = res.Status
	scrubWorkflowState(m.vault, &st)

	if cpStore != nil {
		cpStore.setSnapshot(n.ID, st)
	}

	m.emit("workflow:step", map[string]any{
		"runId":      st.RunID,
		"workflowId": st.WorkflowID,
		"nodeId":     n.ID,
		"blockType":  n.Type,
		"status":     nodeStatus,
		"outPort":    res.OutPort,
		"durationMs": durMs,
		"error":      scrubbedErr,
	})
	return st
}

func resolveTargetHostForNode(n Node, cfg, item, inputs map[string]any, hostIDs []string) string {
	if nh := strings.TrimSpace(n.HostID); nh != "" && !strings.Contains(nh, "{{") {
		return nh
	}
	return resolveNodeTargetHostID(cfg, item, inputs, hostIDs)
}

func resolveNodeTargetHostID(cfg, item, inputs map[string]any, hostIDs []string) string {
	if hr := strings.TrimSpace(strAnyParam(cfg, "hostRef")); hr != "" && !strings.Contains(hr, "{{") {
		return hr
	}
	if th := strings.TrimSpace(strAnyParam(cfg, "targetHostId")); th != "" && !strings.Contains(th, "{{") {
		return th
	}
	if item != nil {
		if h, ok := item["hostId"].(string); ok && strings.TrimSpace(h) != "" {
			return strings.TrimSpace(h)
		}
	}
	if inputs != nil {
		for _, k := range []string{"targetHostId", "hostId"} {
			if h, ok := inputs[k].(string); ok && strings.TrimSpace(h) != "" {
				return strings.TrimSpace(h)
			}
		}
	}
	if len(hostIDs) > 0 {
		return strings.TrimSpace(hostIDs[0])
	}
	return ""
}

func intFromMap(m map[string]any, key string, def int) int {
	if m == nil {
		return def
	}
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return def
	}
}

func boolFromMap(m map[string]any, key string, def bool) bool {
	if m == nil {
		return def
	}
	if b, ok := m[key].(bool); ok {
		return b
	}
	return def
}

func (m *Manager) scrubStr(s string) string {
	if m != nil && m.vault != nil {
		return m.vault.ScrubText(s)
	}
	return s
}

func (m *Manager) scrubAny(v any) any {
	if m != nil && m.vault != nil {
		return m.vault.ScrubAny(v)
	}
	return v
}

func (m *Manager) scrubAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	if s, ok := m.scrubAny(in).(map[string]any); ok {
		return s
	}
	return in
}

// computeDownstreamNodes returns nodeID itself plus every node reachable downstream from nodeID.
func computeDownstreamNodes(def Definition, startNodeID string) map[string]bool {
	def = NormalizeDefinition(def)
	adj := make(map[string][]string)
	for _, e := range def.Edges {
		adj[e.Source] = append(adj[e.Source], e.Target)
	}
	// If startNodeID is a child inside a logic.batch, re-run the parent batch container cleanly
	for _, n := range def.Nodes {
		if n.ID == startNodeID && strings.TrimSpace(n.ParentID) != "" {
			startNodeID = strings.TrimSpace(n.ParentID)
			break
		}
	}
	down := map[string]bool{startNodeID: true}
	queue := []string{startNodeID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if !down[nxt] {
				down[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	// Sort check not needed; return set
	return down
}

// collectCompletedUpstreamFromRun loads prior step outputs from checkpoint state_json (or step_logs)
// and computes which top-level nodes can be skipped during RerunFromNode (0 upstream re-execution!).
func collectCompletedUpstreamFromRun(
	ctx context.Context,
	st *store.Store,
	runRec store.WorkflowRunRecord,
	def Definition,
	targetNodeID string,
) (skipNodes map[string]bool, steps map[string]map[string]any, nodeStates map[string]NodeRunState, inputs map[string]any) {
	skipNodes = make(map[string]bool)
	steps = make(map[string]map[string]any)
	nodeStates = make(map[string]NodeRunState)
	inputs = decodeMapJSON(runRec.InputsJSON)

	// Prefer latest checkpoint state_json if present
	if st != nil {
		if cp, err := st.GetLatestWorkflowCheckpointByRun(ctx, runRec.ID); err == nil && strings.TrimSpace(cp.StateJSON) != "" && cp.StateJSON != "{}" {
			var snap WorkflowState
			if json.Unmarshal([]byte(cp.StateJSON), &snap) == nil {
				steps = decodeStepsJSON(snap.StepsJSON)
				nodeStates = decodeNodeStatesJSON(snap.NodeStatesJSON)
				if snapInputs := decodeMapJSON(snap.InputsJSON); len(snapInputs) > 0 {
					inputs = snapInputs
				}
			}
		}
		// Fallback/augment from workflow_step_logs
		if logs, err := st.ListWorkflowStepLogs(ctx, runRec.ID, ""); err == nil {
			for _, sr := range logs {
				if _, exists := steps[sr.NodeID]; !exists {
					steps[sr.NodeID] = map[string]any{
						"status":  sr.Status,
						"outPort": sr.OutPort,
						"output":  decodeMapJSON(sr.OutputJSON),
						"error":   sr.ErrorText,
					}
				}
			}
		}
	}

	downstream := computeDownstreamNodes(def, targetNodeID)
	// Remove downstream node outputs/states and mark all completed non-downstream top-level nodes as skipped!
	for _, n := range def.Nodes {
		if n.ParentID != "" {
			continue
		}
		if downstream[n.ID] {
			delete(steps, n.ID)
			delete(nodeStates, n.ID)
			continue
		}
		if prev, ok := steps[n.ID]; ok {
			stStr, _ := prev["status"].(string)
			if stStr == "pass" || stStr == "passed" || stStr == "skipped" {
				skipNodes[n.ID] = true
				if _, hasNS := nodeStates[n.ID]; !hasNS {
					nodeStates[n.ID] = NodeRunState{NodeID: n.ID, Status: "passed", Summary: "reused from checkpoint"}
				}
			}
		}
	}
	return skipNodes, steps, nodeStates, inputs
}

// helper to make deterministic key order when building summaries
func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
