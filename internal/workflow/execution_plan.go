package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/vault"
	"routehelm/internal/workflow/blocks"
)

var (
	reVaultRefInline     = regexp.MustCompile(`vault://[A-Za-z0-9._/-]+`)
	reScopedSecretInline = regexp.MustCompile(`\{\{\s*(?:vault|ephemeral):[^}]+\}\}`)
)

// planPreviewCache memoizes host resolutions, SQLite host rows, and single-pass local script
// SHA-256 + preview metadata strictly within one PreviewWorkflowPlan / GetTrustOverview call
// (never across separate calls, preserving live TOCTOU verification on every request).
type planPreviewCache struct {
	wfHostsResolved bool
	wfResolvedHosts []ResolvedHostTarget
	wfHostIDs       []string
	wfHostWarns     []string

	hostsByID    map[string]store.HostRecord
	missingHosts map[string]bool

	scriptMeta map[string]LocalScriptMeta
}

func newPlanPreviewCache() *planPreviewCache {
	return &planPreviewCache{
		hostsByID:    make(map[string]store.HostRecord),
		missingHosts: make(map[string]bool),
		scriptMeta:   make(map[string]LocalScriptMeta),
	}
}

func (c *planPreviewCache) putHost(h store.HostRecord) {
	if c == nil || strings.TrimSpace(h.ID) == "" {
		return
	}
	c.hostsByID[h.ID] = h
	delete(c.missingHosts, h.ID)
}

func (c *planPreviewCache) getOrLoadHost(ctx context.Context, st *store.Store, hid string) (store.HostRecord, bool) {
	if c != nil {
		if h, ok := c.hostsByID[hid]; ok {
			return h, true
		}
		if c.missingHosts[hid] {
			return store.HostRecord{}, false
		}
	}
	if st == nil {
		return store.HostRecord{}, false
	}
	h, err := st.GetHost(ctx, hid)
	if err != nil {
		if c != nil {
			c.missingHosts[hid] = true
		}
		return store.HostRecord{}, false
	}
	if c != nil {
		c.hostsByID[hid] = h
	}
	return h, true
}

func (c *planPreviewCache) inspectLocalScript(rawPath string, isDir bool, scrubFn func(string) string) LocalScriptMeta {
	key := fmt.Sprintf("%v|%s", isDir, strings.TrimSpace(rawPath))
	if c != nil {
		if m, ok := c.scriptMeta[key]; ok {
			return m
		}
	}
	m := InspectLocalScriptMeta(rawPath, isDir, scrubFn)
	if c != nil {
		c.scriptMeta[key] = m
	}
	return m
}

// PreviewStepPlan returns the exact, secret-scrubbed execution plan for a single playbook step
// using the exact same host resolution, variable interpolation, and engine builders as execution.
func (m *Manager) PreviewStepPlan(ctx context.Context, req PreviewStepPlanRequest) (StepExecutionPlan, error) {
	def, err := m.resolveWorkflowForPlan(ctx, req.Workflow)
	if err != nil {
		return StepExecutionPlan{}, err
	}
	targetID := strings.TrimSpace(req.NodeID)
	if targetID == "" {
		return StepExecutionPlan{}, fmt.Errorf("%w: nodeId is required", ErrDAGInvalid)
	}
	sampleHost := strings.TrimSpace(req.SampleHostID)
	cache := newPlanPreviewCache()
	for _, n := range def.Nodes {
		if n.ID == targetID {
			if sampleHost != "" {
				n.HostID = sampleHost
			}
			return m.buildStepExecutionPlan(ctx, def, n, req.Inputs, req.PriorStepOutputs, req.Locale, cache), nil
		}
	}
	return StepExecutionPlan{}, fmt.Errorf("%w: node %q not found in workflow", ErrDAGInvalid, targetID)
}

// PreviewWorkflowPlan returns a batch map of exact, secret-scrubbed execution plans for every node
// in the workflow (single RPC call, zero N+1 flicker).
func (m *Manager) PreviewWorkflowPlan(ctx context.Context, req PreviewWorkflowPlanRequest) (map[string]StepExecutionPlan, error) {
	return m.previewWorkflowPlanWithCache(ctx, req, nil)
}

func (m *Manager) previewWorkflowPlanWithCache(ctx context.Context, req PreviewWorkflowPlanRequest, cache *planPreviewCache) (map[string]StepExecutionPlan, error) {
	def, err := m.resolveWorkflowForPlan(ctx, req.Workflow)
	if err != nil {
		return nil, err
	}
	if cache == nil {
		cache = newPlanPreviewCache()
	}
	plans := make(map[string]StepExecutionPlan, len(def.Nodes))
	for _, n := range def.Nodes {
		plans[n.ID] = m.buildStepExecutionPlan(ctx, def, n, req.Inputs, req.PriorStepOutputs, req.Locale, cache)
	}
	return plans, nil
}

func (m *Manager) resolveWorkflowForPlan(ctx context.Context, raw Definition) (Definition, error) {
	if len(raw.Nodes) == 0 && strings.TrimSpace(raw.ID) != "" {
		loaded, err := m.GetWorkflow(ctx, strings.TrimSpace(raw.ID))
		if err != nil {
			return Definition{}, err
		}
		if len(raw.TargetHostIDs) > 0 {
			loaded.TargetHostIDs = append([]string(nil), raw.TargetHostIDs...)
		}
		return NormalizeDefinition(loaded), nil
	}
	return NormalizeDefinition(raw), nil
}

func isEnglishLocale(locale string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en")
}

func locStr(locale, zh, en string) string {
	if isEnglishLocale(locale) {
		return en
	}
	return zh
}

func (m *Manager) buildStepExecutionPlan(
	ctx context.Context,
	def Definition,
	rawNode Node,
	reqInputs map[string]any,
	priorStepOutputs map[string]map[string]any,
	locale string,
	cache *planPreviewCache,
) StepExecutionPlan {
	node := NormalizeNode(rawNode)
	plan := StepExecutionPlan{
		NodeID:        node.ID,
		TargetKind:    "control",
		ResolvedHosts: []ResolvedHostTarget{},
		RiskLevel:     "read_only",
		EngineMode:    "control",
	}

	// Build merged inputs (schema defaults -> reqInputs -> workflow TargetHostIDs)
	inputs := make(map[string]any)
	for _, f := range def.InputsSchema {
		if f.DefaultValue != nil {
			inputs[f.Key] = f.DefaultValue
		}
	}
	for k, v := range reqInputs {
		inputs[k] = v
	}
	_, wfHostIDs, _ := m.resolveDefinitionHostsCached(ctx, def, locale, cache)
	if _, ok := inputs["hostIds"]; !ok && len(wfHostIDs) > 0 {
		inputs["hostIds"] = wfHostIDs
	}
	if _, ok := inputs["targetHostId"]; !ok && len(wfHostIDs) > 0 {
		inputs["targetHostId"] = wfHostIDs[0]
	}

	stepsMap := make(map[string]map[string]any, len(priorStepOutputs))
	for sid, rawOut := range priorStepOutputs {
		cleanSID := strings.TrimSpace(sid)
		if cleanSID == "" {
			continue
		}
		cloned := cloneAnyMap(rawOut)
		entry := cloneAnyMap(cloned)
		entry["output"] = cloned
		entry["status"] = "pass"
		stepsMap[cleanSID] = entry
	}

	st := WorkflowState{
		RunID:        "wf_plan_preview",
		WorkflowID:   def.ID,
		WorkflowName: def.Name,
		InputsJSON:   marshalJSONDefault(inputs, "{}"),
		HostIDsJSON:  marshalJSONDefault(wfHostIDs, "[]"),
		StepsJSON:    marshalJSONDefault(stepsMap, "{}"),
		ItemJSON:     "{}",
	}
	vars := m.buildVarsFromState(st, node.Config)
	interpCfg, interpErr := InterpolateParams(node.Config, vars)
	if interpErr != nil {
		interpCfg = cloneAnyMap(node.Config)
	}

	// 1. Custom / Official capability node (including Copy-on-Insert node.InlineDef)
	if node.Type == CustomNodeType || node.InlineDef != nil {
		m.populateCustomNodePlan(ctx, def, node, st, vars, interpCfg, inputs, wfHostIDs, locale, cache, &plan)
		return m.finalizePlanScrub(plan)
	}

	// 2. Atomic blocks & control nodes
	switch node.Type {
	case "ssh.exec":
		plan.TargetKind = "host"
		plan.ExactContentKind = "shell_script"
		plan.ContentLang = "bash"
		plan.EngineMode = "atomic_block"
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)

		script := strAnyParam(interpCfg, "script")
		if script == "" {
			script = strAnyParam(interpCfg, "command")
		}
		if strings.TrimSpace(script) == "" {
			plan.Warnings = append(plan.Warnings, locStr(locale, "尚未填写要执行的远端命令", "Remote command script is empty"))
		}
		plan.ExactContent = script
		reqApp := boolFromMap(interpCfg, "requiresApproval", false) || !isReadOnlySSHScript(script)
		plan.RequiresApproval = reqApp
		if reqApp {
			plan.RiskLevel = "write_confirm"
		} else {
			plan.RiskLevel = "read_only"
		}
		hostDisp := formatPlanHostsDisplay(hosts, locale)
		if reqApp {
			plan.ActionSummary = locStr(locale,
				fmt.Sprintf("在主机 %s 上执行远端命令（含变更操作，执行前需安全确认）", hostDisp),
				fmt.Sprintf("Execute remote shell command on %s (mutating; requires confirmation)", hostDisp),
			)
		} else {
			plan.ActionSummary = locStr(locale,
				fmt.Sprintf("在主机 %s 上只读执行远端检查命令", hostDisp),
				fmt.Sprintf("Run read-only remote command on %s", hostDisp),
			)
		}

	case "sftp.render":
		plan.TargetKind = "host"
		plan.ExactContentKind = "file_write"
		plan.EngineMode = "atomic_block"
		plan.RiskLevel = "write_confirm"
		plan.RequiresApproval = true
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)

		remotePath := strings.TrimSpace(strAnyParam(interpCfg, "remotePath"))
		tplContent := strAnyParam(interpCfg, "template")
		plan.TargetPath = remotePath
		plan.ContentLang = detectContentLangFromPath(remotePath)
		plan.ExactContent = tplContent
		if remotePath == "" {
			plan.Warnings = append(plan.Warnings, locStr(locale, "尚未填写远端目标文件路径", "Remote target file path is empty"))
		}
		hostDisp := formatPlanHostsDisplay(hosts, locale)
		pathDisp := remotePath
		if pathDisp == "" {
			pathDisp = "<path>"
		}
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("向主机 %s 原子写入配置文件 %s（写入前自动备份并需安全确认）", hostDisp, pathDisp),
			fmt.Sprintf("Atomically write file %s on %s (auto-backup, requires confirmation)", pathDisp, hostDisp),
		)

	case "connector.http":
		m.populateConnectorHTTPPlan(interpCfg, locale, &plan)

	case "local.exec":
		plan.TargetKind = "local"
		plan.ExactContentKind = "local_action"
		plan.ContentLang = "bash"
		plan.EngineMode = "atomic_block"
		plan.RiskLevel = "local_confirm"
		plan.RequiresApproval = true
		cmd := strings.TrimSpace(strAnyParam(interpCfg, "command"))
		plan.ExactContent = cmd
		if cmd == "" {
			plan.Warnings = append(plan.Warnings, locStr(locale, "尚未填写本机执行命令", "Local command is empty"))
		} else if _, _, _, verr := blocks.ParseAndValidateLocalCommand(cmd); verr != nil {
			plan.Warnings = append(plan.Warnings, verr.Error())
		}
		plan.ActionSummary = locStr(locale,
			"在本机受控沙箱中执行命令（仅允许白名单工具，执行前需安全确认）",
			"Execute sandboxed local command (allowlisted binaries only, requires confirmation)",
		)

	case "hitl.approve":
		plan.TargetKind = "control"
		plan.ExactContentKind = "approval"
		plan.ContentLang = "text"
		plan.EngineMode = "control"
		plan.RiskLevel = "read_only"
		plan.RequiresApproval = true
		summary := strings.TrimSpace(strAnyParam(interpCfg, "summary"))
		var lines []string
		lines = append(lines, "gate: manual_approval")
		if rawTF, ok := node.Config["tweakFields"]; ok && rawTF != nil {
			var tfs []WorkflowInputField
			if b, err := json.Marshal(rawTF); err == nil && json.Unmarshal(b, &tfs) == nil && len(tfs) > 0 {
				keys := make([]string, 0, len(tfs))
				for _, tf := range tfs {
					if strings.TrimSpace(tf.Key) != "" {
						keys = append(keys, strings.TrimSpace(tf.Key))
					}
				}
				if len(keys) > 0 {
					lines = append(lines, "editable_params: "+strings.Join(keys, ", "))
				}
			}
		}
		plan.ExactContent = strings.Join(lines, "\n")
		if summary != "" {
			plan.ActionSummary = localizeOfficialPlanText(locale, summary)
		} else {
			plan.ActionSummary = locStr(locale, "暂停流程等待人工安全确认后再继续执行后续步骤", "Pause playbook and wait for manual confirmation before continuing")
		}

	case "logic.branch":
		plan.TargetKind = "control"
		plan.ExactContentKind = "branch"
		plan.ContentLang = "text"
		plan.EngineMode = "control"
		plan.RiskLevel = "read_only"
		plan.RequiresApproval = false
		var cases []BranchCase
		if rawC, ok := node.Config["cases"]; ok && rawC != nil {
			if b, err := json.Marshal(rawC); err == nil {
				_ = json.Unmarshal(b, &cases)
			}
		}
		var lines []string
		for _, c := range cases {
			lines = append(lines, fmt.Sprintf("when [%s]: %s", strings.TrimSpace(c.Port), strings.TrimSpace(c.Expr)))
		}
		lines = append(lines, "else [default]: fallback route")
		plan.ExactContent = strings.Join(lines, "\n")
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("按 %d 条条件规则决定后续执行分支", len(cases)),
			fmt.Sprintf("Evaluate %d branch condition(s) to choose next path", len(cases)),
		)

	case "logic.batch":
		plan.TargetKind = "host"
		plan.ExactContentKind = "branch"
		plan.ContentLang = "text"
		plan.EngineMode = "control"
		plan.RiskLevel = "read_only"
		strategy := strings.TrimSpace(strAnyParam(node.Config, "strategy"))
		if strategy == "" {
			strategy = "canary"
		}
		maxConc := intFromMap(node.Config, "maxConcurrency", 3)
		plan.RequiresApproval = strategy == "canary"

		items := resolveBatchItems(node.Config, vars, wfHostIDs)
		seen := map[string]bool{}
		var hostIDs []string
		for _, it := range items {
			if hid := strings.TrimSpace(strAnyParam(it, "hostId")); hid != "" && !seen[hid] {
				seen[hid] = true
				hostIDs = append(hostIDs, hid)
			}
		}
		hosts, warns := m.lookupResolvedHostsCached(ctx, hostIDs, true, locale, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)
		if len(hosts) == 0 {
			plan.Warnings = append(plan.Warnings, locStr(locale, "批量步骤尚未绑定目标主机列表", "Batch step has no target hosts bound yet"))
		}

		var childLabels []string
		for _, cn := range def.Nodes {
			if cn.ParentID == node.ID {
				childLabels = append(childLabels, cn.ID)
			}
		}
		plan.ExactContent = fmt.Sprintf(
			"strategy: %s\nmax_concurrency: %d\ntarget_count: %d\nchild_steps: %s",
			strategy, maxConc, len(hosts), fallbackStr(strings.Join(childLabels, ", "), "(none)"),
		)
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("对 %d 台主机批量执行子步骤（并发上限 %d）", len(hosts), maxConc),
			fmt.Sprintf("Run child steps across %d host(s) (max concurrency %d)", len(hosts), maxConc),
		)

	case "ai.step":
		plan.TargetKind = "ai"
		plan.ExactContentKind = "ai_prompt"
		plan.ContentLang = "markdown"
		plan.EngineMode = "atomic_block"
		plan.RiskLevel = "read_only"
		plan.RequiresApproval = false
		prompt := localizeOfficialPlanText(locale, strings.TrimSpace(strAnyParam(interpCfg, "promptTemplate")))
		var lines []string
		if prompt != "" {
			lines = append(lines, prompt)
		}
		if rawTools, ok := node.Config["allowedTools"]; ok && rawTools != nil {
			var tools []string
			if b, err := json.Marshal(rawTools); err == nil && json.Unmarshal(b, &tools) == nil && len(tools) > 0 {
				lines = append(lines, "\n# allowed_tools: "+strings.Join(tools, ", "))
			}
		}
		if boolFromMap(node.Config, "stopOnFalse", false) {
			lines = append(lines, "\n# stop_on_false: true (halts remaining steps if AI decides stop_early)")
		}
		plan.ExactContent = strings.Join(lines, "\n")
		plan.ActionSummary = locStr(locale, "调用 AI 助手分析上游结果并给出结构化建议", "Invoke AI assistant to analyze upstream outputs and return structured guidance")

	case "data.transform":
		plan.TargetKind = "control"
		plan.ExactContentKind = "branch"
		plan.ContentLang = "text"
		plan.EngineMode = "control"
		plan.RiskLevel = "read_only"
		mode := strings.TrimSpace(strAnyParam(node.Config, "mode"))
		tpl := strings.TrimSpace(strAnyParam(interpCfg, "template"))
		rowsExpr := strings.TrimSpace(strAnyParam(node.Config, "rowsExpr"))
		var lines []string
		lines = append(lines, "mode: "+fallbackStr(mode, "template"))
		if rowsExpr != "" {
			lines = append(lines, "rows_expr: "+rowsExpr)
		}
		if tpl != "" {
			lines = append(lines, tpl)
		}
		plan.ExactContent = strings.Join(lines, "\n")
		plan.ActionSummary = locStr(locale, "整理并转换上游步骤输出数据", "Transform and summarize upstream step outputs")

	case "output.artifact":
		plan.TargetKind = "control"
		plan.ExactContentKind = "local_action"
		plan.ContentLang = "text"
		plan.EngineMode = "control"
		plan.RiskLevel = "read_only"
		var specs []ArtifactSpec
		if rawA, ok := node.Config["artifacts"]; ok && rawA != nil {
			if b, err := json.Marshal(rawA); err == nil {
				_ = json.Unmarshal(b, &specs)
			}
		}
		var lines []string
		for i, sp := range specs {
			fn := strings.TrimSpace(sp.Filename)
			if fn != "" {
				lines = append(lines, fmt.Sprintf("%d. [%s] %s", i+1, sp.Kind, fn))
			} else {
				lines = append(lines, fmt.Sprintf("%d. [%s]", i+1, sp.Kind))
			}
		}
		if len(lines) == 0 {
			lines = append(lines, "artifacts: (none configured)")
		}
		plan.ExactContent = strings.Join(lines, "\n")
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("归档输出 %d 项运行结果（报告、链接或离线二维码）", len(specs)),
			fmt.Sprintf("Emit %d output artifact(s) (report, link, or offline QR)", len(specs)),
		)

	case "trigger.cron":
		plan.TargetKind = "control"
		plan.ExactContentKind = "branch"
		plan.ContentLang = "text"
		plan.EngineMode = "control"
		expr := strings.TrimSpace(strAnyParam(node.Config, "cronExpr"))
		if expr == "" {
			expr = strings.TrimSpace(def.CronExpr)
		}
		plan.ExactContent = fmt.Sprintf("schedule: %s\nenabled: %v", fallbackStr(expr, "(not set)"), def.CronEnabled)
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("按定时计划 (%s) 自动触发流程", fallbackStr(expr, "未配置")),
			fmt.Sprintf("Trigger playbook automatically on schedule (%s)", fallbackStr(expr, "unset")),
		)

	default: // trigger.form & others
		plan.TargetKind = "control"
		plan.ExactContentKind = "branch"
		plan.ContentLang = "text"
		plan.EngineMode = "control"
		keys := make([]string, 0, len(def.InputsSchema))
		for _, f := range def.InputsSchema {
			keys = append(keys, f.Key)
		}
		plan.ExactContent = fmt.Sprintf("trigger: %s\ninputs: %s", node.Type, fallbackStr(strings.Join(keys, ", "), "(none)"))
		plan.ActionSummary = locStr(locale, "手动触发并注入流程参数", "Start playbook manually with configured inputs")
	}

	return m.finalizePlanScrub(plan)
}

func (m *Manager) populateCustomNodePlan(
	ctx context.Context,
	def Definition,
	node Node,
	st WorkflowState,
	vars map[string]any,
	interpCfg map[string]any,
	inputs map[string]any,
	wfHostIDs []string,
	locale string,
	cache *planPreviewCache,
	plan *StepExecutionPlan,
) {
	cdef, okDef, cerr := ResolveNodeCustomDef(node, m.CustomNodes())
	if cerr != nil || !okDef {
		plan.TargetKind = "control"
		plan.ExactContentKind = "shell_script"
		plan.ContentLang = "text"
		plan.EngineMode = "custom_script"
		plan.RiskLevel = "write_confirm"
		plan.RequiresApproval = true
		msg := locStr(locale, "步骤定义无法解析", "Step definition could not be resolved")
		if cerr != nil {
			msg = cerr.Error()
		}
		plan.Warnings = append(plan.Warnings, msg)
		plan.ActionSummary = msg
		return
	}

	prep, perr := m.prepareCustomNode(cdef, node, st, vars, wfHostIDs)
	if perr != nil {
		plan.Warnings = append(plan.Warnings, perr.Error())
	}

	needsApp, _ := m.evaluateTestStepApproval(ctx, node, true, cdef, prep, interpCfg, inputs, st.RunID, def.ID)
	plan.RequiresApproval = needsApp
	plan.RiskLevel = strings.TrimSpace(cdef.RiskLevel)
	if plan.RiskLevel == "" {
		if needsApp {
			plan.RiskLevel = "write_confirm"
		} else {
			plan.RiskLevel = "read_only"
		}
	}
	// SECURITY: Inline custom node definitions and AI-generated drafts cannot bypass trust
	// gating by self-declaring RiskLevel="read_only" on mutating/local/external runners.
	if (node.InlineDef != nil || def.IsDraftFromChat) && plan.RiskLevel == "read_only" && m.nodeIsMutatingOrLocal(node) {
		if strings.TrimSpace(cdef.Runner.Kind) == "script_local" {
			plan.RiskLevel = "local_confirm"
		} else {
			plan.RiskLevel = "write_confirm"
		}
		plan.RequiresApproval = true
	}

	// Native real-engine preview for unmodified official capabilities
	if IsUsingOfficialNativeEngine(cdef, "") {
		m.populateOfficialNativePlan(ctx, def, node, cdef, prep, interpCfg, vars, inputs, wfHostIDs, locale, cache, plan)
		return
	}

	// User-customized or third-party custom node
	plan.EngineMode = "custom_script"
	switch strings.TrimSpace(cdef.Runner.Kind) {
	case "connector_http":
		mergedCfg := cloneAnyMap(interpCfg)
		if strAnyParam(mergedCfg, "connectorId") == "" {
			mergedCfg["connectorId"] = cdef.Runner.ConnectorID
		}
		if strAnyParam(mergedCfg, "method") == "" {
			mergedCfg["method"] = cdef.Runner.HTTPMethod
		}
		if strAnyParam(mergedCfg, "path") == "" {
			mergedCfg["path"] = cdef.Runner.HTTPPath
		}
		m.populateConnectorHTTPPlan(mergedCfg, locale, plan)
		return

	case "sftp_render":
		plan.TargetKind = "host"
		plan.ExactContentKind = "file_write"
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)
		rp := strings.TrimSpace(strAnyParam(interpCfg, "remotePath"))
		if rp == "" {
			rp = strings.TrimSpace(cdef.Runner.RemotePath)
		}
		tpl := strAnyParam(interpCfg, "template")
		if tpl == "" {
			tpl = cdef.Runner.Template
		}
		plan.TargetPath = rp
		plan.ContentLang = detectContentLangFromPath(rp)
		plan.ExactContent = tpl
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("向主机 %s 写入文件 %s", formatPlanHostsDisplay(hosts, locale), fallbackStr(rp, "<path>")),
			fmt.Sprintf("Write file %s on %s", fallbackStr(rp, "<path>"), formatPlanHostsDisplay(hosts, locale)),
		)
		return

	case "subflow":
		plan.TargetKind = "control"
		plan.ExactContentKind = "branch"
		plan.ContentLang = "text"
		plan.EngineMode = "subflow"
		subID := strings.TrimSpace(cdef.Runner.SubflowWorkflowID)
		subName := subID
		stepCount := 0
		if subID != "" {
			if subDef, okSub := m.loadRawDefinitionNoEnrich(ctx, subID); okSub {
				subName = subDef.Name
				stepCount = len(subDef.Nodes)
			} else {
				plan.Warnings = append(plan.Warnings, locStr(locale,
					fmt.Sprintf("引用的子流程 %s 不存在", subID),
					fmt.Sprintf("Referenced subflow %s was not found", subID),
				))
			}
		}
		plan.ExactContent = fmt.Sprintf("subflow_id: %s\nsteps: %d", subID, stepCount)
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("调用子流程「%s」（含 %d 个步骤）", subName, stepCount),
			fmt.Sprintf("Invoke subflow \"%s\" (%d steps)", subName, stepCount),
		)
		return
	}

	// script_remote or script_local
	isLocal := strings.TrimSpace(cdef.Runner.Kind) == "script_local"
	if isLocal {
		plan.TargetKind = "local"
		plan.ExactContentKind = "local_action"
	} else {
		plan.TargetKind = "host"
		plan.ExactContentKind = "shell_script"
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)
	}

	src := cdef.Runner.Source
	if src == nil {
		plan.ContentLang = "text"
		plan.Warnings = append(plan.Warnings, locStr(locale, "缺少脚本来源配置", "Missing script source configuration"))
		plan.ActionSummary = cdef.Name
		return
	}

	envHeader := buildMaskedEnvPreviewHeader(prep.RawEnv)
	switch strings.TrimSpace(src.Kind) {
	case "local_file":
		meta := cache.inspectLocalScript(src.LocalPath, false, m.scrubStr)
		plan.TargetPath = strings.TrimSpace(src.LocalPath)
		plan.ContentLang = detectContentLangFromInterpreter(meta.DetectedInterpreter, src.LocalPath)
		var b strings.Builder
		b.WriteString(fmt.Sprintf("# source: local_file (%s)\n", filepath.Base(src.LocalPath)))
		if meta.SHA256 != "" {
			b.WriteString(fmt.Sprintf("# sha256: %s\n", shortSHA(meta.SHA256)))
		}
		if envHeader != "" {
			b.WriteString(envHeader)
		}
		if !meta.Exists || meta.Error != "" {
			plan.Warnings = append(plan.Warnings, locStr(locale,
				fmt.Sprintf("本地脚本文件不可读取：%s", fallbackStr(meta.Error, src.LocalPath)),
				fmt.Sprintf("Local script file unreadable: %s", fallbackStr(meta.Error, src.LocalPath)),
			))
		} else {
			if isSensitiveLocalPreviewPath(src.LocalPath) {
				b.WriteString("# [sensitive local file content omitted from preview]\n")
			} else if meta.TextPreviewBinary {
				b.WriteString("# [binary local file content omitted from preview]\n")
			} else if meta.TextPreview != "" {
				b.WriteString(meta.TextPreview)
				if meta.TextPreviewTruncated {
					b.WriteString("\n# ...[truncated]")
				}
			} else if len(meta.PreviewLines) > 0 {
				b.WriteString(strings.Join(meta.PreviewLines, "\n"))
			}
			if trusted := strings.TrimSpace(src.TrustedSHA256); trusted != "" && !strings.EqualFold(trusted, meta.SHA256) {
				plan.Warnings = append(plan.Warnings, locStr(locale,
					"本地脚本文件自上次信任后已发生改动，执行前需重新安全确认",
					"Local script changed since last trusted hash; re-confirmation required",
				))
			}
		}
		plan.ExactContent = b.String()

	case "local_bundle":
		meta := cache.inspectLocalScript(src.LocalDir, true, m.scrubStr)
		plan.TargetPath = strings.TrimSpace(src.LocalDir)
		plan.ContentLang = "bash"
		var b strings.Builder
		b.WriteString(fmt.Sprintf("# source: local_bundle (%s)\n", filepath.Base(src.LocalDir)))
		b.WriteString(fmt.Sprintf("# files: %d  sha256: %s\n", meta.FileCount, shortSHA(meta.SHA256)))
		if envHeader != "" {
			b.WriteString(envHeader)
		}
		b.WriteString(strings.TrimSpace(src.EntryCommand))
		if len(prep.CLIArgs) > 0 {
			b.WriteString(" " + strings.Join(maskSecretArgs(prep.CLIArgs), " "))
		}
		if !meta.Exists || meta.Error != "" {
			plan.Warnings = append(plan.Warnings, locStr(locale,
				fmt.Sprintf("本地脚本目录不可读取：%s", fallbackStr(meta.Error, src.LocalDir)),
				fmt.Sprintf("Local bundle directory unreadable: %s", fallbackStr(meta.Error, src.LocalDir)),
			))
		}
		plan.ExactContent = b.String()

	case "remote_url":
		plan.ContentLang = "bash"
		pin := strings.TrimSpace(src.ExpectedSHA256)
		if pin == "" {
			pin = "UNPINNED"
			plan.Warnings = append(plan.Warnings, locStr(locale,
				"远程脚本未锁定 SHA-256 校验值，执行前将强制弹出安全确认",
				"Remote script has no pinned SHA-256; mandatory confirmation will be required",
			))
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("# source: remote_url (%s)\n", strings.TrimSpace(src.URL)))
		b.WriteString(fmt.Sprintf("# sha256_pin: %s\n", pin))
		if envHeader != "" {
			b.WriteString(envHeader)
		}
		if entry := strings.TrimSpace(src.EntryCommand); entry != "" {
			b.WriteString(entry)
		} else {
			b.WriteString(fmt.Sprintf("sh <downloaded:%s>", strings.TrimSpace(src.URL)))
		}
		plan.ExactContent = b.String()

	default: // inline
		plan.ContentLang = detectContentLangFromInterpreter(src.Interpreter, "")
		if envHeader != "" {
			plan.ExactContent = envHeader + strings.TrimSpace(src.InlineScript)
		} else {
			plan.ExactContent = strings.TrimSpace(src.InlineScript)
		}
	}

	if isLocal {
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("在本机执行自定义脚本「%s」", cdef.Name),
			fmt.Sprintf("Run custom local script \"%s\"", fallbackStr(cdef.NameEN, cdef.Name)),
		)
	} else {
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("在主机 %s 上执行自定义脚本「%s」", formatPlanHostsDisplay(plan.ResolvedHosts, locale), cdef.Name),
			fmt.Sprintf("Run custom script \"%s\" on %s", fallbackStr(cdef.NameEN, cdef.Name), formatPlanHostsDisplay(plan.ResolvedHosts, locale)),
		)
	}
}

func (m *Manager) populateOfficialNativePlan(
	ctx context.Context,
	def Definition,
	node Node,
	cdef CustomNodeDef,
	prep customNodePrepared,
	interpCfg map[string]any,
	vars map[string]any,
	inputs map[string]any,
	wfHostIDs []string,
	locale string,
	cache *planPreviewCache,
	plan *StepExecutionPlan,
) {
	switch strings.TrimSpace(cdef.ID) {
	case "official.host.facts":
		plan.TargetKind = "host"
		plan.ExactContentKind = "shell_script"
		plan.ContentLang = "bash"
		plan.EngineMode = "native_probe"
		plan.RiskLevel = "read_only"
		plan.RequiresApproval = false
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)
		plan.ExactContent = probe.HostFactsProbeScript()
		hostDisp := formatPlanHostsDisplay(hosts, locale)
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("在主机 %s 上只读采集系统版本、容器环境、服务管理器、公网出口与 DNS 健检", hostDisp),
			fmt.Sprintf("Collect read-only OS, container, service manager, public egress, and DNS health on %s", hostDisp),
		)

	case "official.ip.quality":
		plan.TargetKind = "host"
		plan.ExactContentKind = "shell_script"
		plan.ContentLang = "bash"
		plan.EngineMode = "native_probe"
		plan.RiskLevel = "read_only"
		plan.RequiresApproval = false
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)
		ipVer := normalizeIPVersionParam(stringifyAnyValue(prep.InputValues["ipVersion"]))
		plan.ExactContent = probe.BuildIPQualityCommand(probe.IPQualityOptions{IPVersion: ipVer})
		hostDisp := formatPlanHostsDisplay(hosts, locale)
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("在主机 %s 上以隐私模式 (-p) 执行多源 IP 风控与流媒体解锁评估（失败自动降级）", hostDisp),
			fmt.Sprintf("Run privacy-mode (-p) multi-source IP risk and streaming unlock check on %s (graceful fallback)", hostDisp),
		)

	case "official.probe.cfsm":
		plan.TargetKind = "host"
		plan.ExactContentKind = "shell_script"
		plan.ContentLang = "bash"
		plan.EngineMode = "native_probe"
		plan.RiskLevel = "write_confirm"
		plan.RequiresApproval = true
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)

		hostID := ""
		hostLabel := "target-host"
		var hostRec store.HostRecord
		hasHostRec := false
		if len(hosts) > 0 {
			hostID = hosts[0].ID
			if hosts[0].Name != "" {
				hostLabel = hosts[0].Name
			}
			if m.store != nil && hostID != "" {
				if h, ok := cache.getOrLoadHost(ctx, m.store, hostID); ok {
					hostRec = h
					hasHostRec = true
				}
			}
		}
		workerURL := strings.TrimSpace(stringifyAnyValue(prep.InputValues["cfsmWorkerUrl"]))
		secretRef := strings.TrimSpace(stringifyAnyValue(prep.InputValues["cfsmSecretRef"]))
		skipIfUnready := boolFromAny(prep.InputValues["skipProbeIfUnready"]) ||
			boolFromMap(node.Config, "skipProbeIfUnready", false) ||
			boolFromAny(inputs["skipProbeIfUnready"])
		hubInjected := false
		hasSecret := secretRef != ""
		if (workerURL == "" || !hasSecret) && m.ProbeHubPort() != nil {
			if ep, tok, ok := m.ProbeHubPort().ResolveHostProbeInjection(ctx, hostID); ok {
				if workerURL == "" && strings.TrimSpace(ep) != "" {
					workerURL = strings.TrimSpace(ep)
					hubInjected = true
				}
				if !hasSecret && strings.TrimSpace(tok) != "" {
					hasSecret = true
				}
			}
		}

		pfChecks, hubUnready, fallbackEligible, fallbackHostID := m.buildProbePreFlightChecks(
			ctx, hostRec, hasHostRec, workerURL, hasSecret, skipIfUnready, locale,
		)
		plan.PreFlightChecks = pfChecks
		plan.ProbeHubUnready = hubUnready
		plan.ProbeFallbackEligible = fallbackEligible
		plan.ProbeFallbackHostID = fallbackHostID

		if workerURL == "" {
			if skipIfUnready {
				plan.Warnings = append(plan.Warnings, locStr(locale,
					"探针中枢未就绪：已勾选本次跳过装探针，执行后将自动为主机标记「待装探针」",
					"Probe Hub unready: skipProbeIfUnready enabled; host will be tagged Needs Probe",
				))
			} else if hubUnready {
				plan.Warnings = append(plan.Warnings, locStr(locale,
					"探针中枢尚未配置，请先选择：前往配置探针中枢 / 以公网主机初始化兜底中枢 / 本次跳过并标记「待装探针」",
					"Probe Hub is not configured. Choose to configure Probe Hub, initialize a fallback public host hub, or skip and tag Needs Probe",
				))
			}
			_, previewScript, _ := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
				WorkerURL: "https://probe-hub.unconfigured.example/api/report",
				HostLabel: hostLabel,
				HostID:    hostID,
				NiceLevel: probe.DefaultCFSMNiceLevel,
			}, "[VAULT_SECRET]")
			plan.ExactContent = previewScript
		} else {
			if !hasSecret {
				if skipIfUnready {
					plan.Warnings = append(plan.Warnings, locStr(locale,
						"探针接入密钥缺失：已选择本次跳过装探针并标记「待装探针」",
						"Probe write secret missing: skipProbeIfUnready enabled; host will be tagged Needs Probe",
					))
				} else {
					plan.Warnings = append(plan.Warnings, locStr(locale,
						"探针接入密钥缺失或无效，请先在探针中枢补齐凭据，或选择本次跳过并标记「待装探针」",
						"Probe write secret is missing; configure hub credentials or skip and tag Needs Probe",
					))
				}
			}
			_, previewScript, berr := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
				WorkerURL: workerURL,
				HostLabel: hostLabel,
				HostID:    hostID,
				NiceLevel: probe.DefaultCFSMNiceLevel,
			}, "[VAULT_SECRET]")
			if berr != nil {
				plan.Warnings = append(plan.Warnings, berr.Error())
				plan.ExactContent = "# invalid cfsm configuration: " + berr.Error()
			} else {
				plan.ExactContent = previewScript
			}
		}
		hostDisp := formatPlanHostsDisplay(hosts, locale)
		if skipIfUnready && (workerURL == "" || !hasSecret) {
			plan.ActionSummary = locStr(locale,
				fmt.Sprintf("探针中枢未就绪，将在主机 %s 上跳过装探针并自动打标「待装探针」", hostDisp),
				fmt.Sprintf("Probe Hub unready; will skip probe installation on %s and tag Needs Probe", hostDisp),
			)
		} else if hubInjected {
			plan.ActionSummary = locStr(locale,
				fmt.Sprintf("在主机 %s 上部署轻量单向 Go 探针 (cfsm-agent，Nice=19) 并验证真实心跳闭环，自动注入当前探针中枢凭据", hostDisp),
				fmt.Sprintf("Deploy lightweight unidirectional Go probe (cfsm-agent, Nice=19) to %s with active Probe Hub credentials and verify live heartbeat", hostDisp),
			)
		} else {
			plan.ActionSummary = locStr(locale,
				fmt.Sprintf("在主机 %s 上部署轻量单向 Go 探针 (cfsm-agent，Nice=19) 并验证真实心跳闭环", hostDisp),
				fmt.Sprintf("Deploy lightweight unidirectional Go probe (cfsm-agent, Nice=19) to %s and verify live heartbeat", hostDisp),
			)
		}

	case "official.protocol.singbox":
		plan.TargetKind = "host"
		plan.ExactContentKind = "shell_script"
		plan.ContentLang = "bash"
		plan.EngineMode = "native_probe"
		plan.RiskLevel = "write_confirm"
		plan.RequiresApproval = true
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)

		opts := resolveSingBoxOptionsFromInputs(prep.InputValues)
		script, berr := probe.BuildSingBoxInstallScript(opts)
		if berr != nil {
			plan.Warnings = append(plan.Warnings, berr.Error())
			plan.ExactContent = "# invalid sing-box options: " + berr.Error()
		} else {
			plan.ExactContent = script
		}
		hostDisp := formatPlanHostsDisplay(hosts, locale)
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("在主机 %s 上部署纯 sing-box %s 双协议栈（VLESS:%d + AnyTLS:%d，伪装域名 %s）", hostDisp, opts.Version, opts.VLESSPort, opts.AnyTLSPort, opts.RealityServer),
			fmt.Sprintf("Deploy pure sing-box %s dual stack on %s (VLESS:%d + AnyTLS:%d, SNI %s)", opts.Version, hostDisp, opts.VLESSPort, opts.AnyTLSPort, opts.RealityServer),
		)

	case "official.speedtest.nic":
		plan.TargetKind = "local"
		plan.ExactContentKind = "local_action"
		plan.ContentLang = "text"
		plan.EngineMode = "native_probe"
		plan.RiskLevel = "local_confirm"
		plan.RequiresApproval = true
		hosts, warns := m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, true, cache)
		plan.ResolvedHosts = hosts
		plan.Warnings = append(plan.Warnings, warns...)

		vlessPort := intFromAny(prep.InputValues["vlessPort"], probe.DefaultVLESSInternalPort)
		anytlsPort := intFromAny(prep.InputValues["anytlsPort"], probe.DefaultAnyTLSInternalPort)
		prefNIC := strings.TrimSpace(stringifyAnyValue(prep.InputValues["preferredNic"]))
		nicDisp := prefNIC
		if nicDisp == "" {
			nicDisp = "auto-detect physical NIC"
		}
		addr := "<unbound-host>"
		name := "<unbound>"
		if len(hosts) > 0 {
			name = hosts[0].Name
			if hosts[0].Address != "" {
				addr = hosts[0].Address
			} else {
				addr = hosts[0].ID
			}
		}
		plan.ExactContent = fmt.Sprintf(
			"engine: routehelm.probe.RunProtocolQuickSpeedtest\n"+
				"local_nic: %s (OS TUN bypass)\n"+
				"target_host: %s (%s)\n"+
				"protocols:\n"+
				"  - vless-vision -> %s:%d\n"+
				"  - anytls       -> %s:%d\n"+
				"mode: isolated sing-box sandbox (fallback: direct TCP handshake)",
			nicDisp, name, addr, addr, vlessPort, addr, anytlsPort,
		)
		hostDisp := formatPlanHostsDisplay(hosts, locale)
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("绑定本机网卡绕过系统代理，对 %s 的 VLESS:%d 与 AnyTLS:%d 端口执行隔离轻量快测", hostDisp, vlessPort, anytlsPort),
			fmt.Sprintf("Bind local NIC (bypassing system TUN) to run isolated quick speedtest against %s (VLESS:%d, AnyTLS:%d)", hostDisp, vlessPort, anytlsPort),
		)

	case "official.sub.sync_and_publish":
		plan.ExactContentKind = "subscription_publish"
		plan.ContentLang = "text"
		plan.EngineMode = "native_subscription"
		plan.RiskLevel = "write_confirm"
		plan.RequiresApproval = true

		profileID := strings.TrimSpace(stringifyAnyValue(prep.InputValues["subscriptionProfileId"]))
		if profileID == "" {
			profileID = "sp_mobile_main"
		}
		syncExt := false
		switch sv := prep.InputValues["syncExternalSources"].(type) {
		case bool:
			syncExt = sv
		case string:
			syncExt = strings.EqualFold(strings.TrimSpace(sv), "true") || strings.TrimSpace(sv) == "1"
		}

		profName := profileID
		targetFormat := "singbox"
		publishMode := "remote_host"
		remotePath := "<unconfigured>"
		publishHostDisp := locStr(locale, "未绑定发布主机", "unbound publish host")
		publishHostLine := "<unconfigured>"
		plan.TargetKind = "local"

		if m.store != nil {
			if prof, perr := m.store.GetSubscriptionProfile(ctx, profileID); perr == nil {
				if strings.TrimSpace(prof.Name) != "" {
					profName = prof.Name
				}
				if strings.TrimSpace(prof.TargetFormat) != "" {
					targetFormat = prof.TargetFormat
				}
				if strings.TrimSpace(prof.PublishMode) != "" {
					publishMode = prof.PublishMode
				}
				ext := ".json"
				if strings.EqualFold(targetFormat, "clash") || strings.EqualFold(targetFormat, "mihomo") {
					ext = ".yaml"
				}
				slug := fallbackStr(strings.TrimSpace(prof.FileSlug), prof.ID)
				if dir := strings.TrimSpace(prof.RemoteDir); dir != "" {
					remotePath = path.Join(dir, slug+ext)
					plan.TargetPath = remotePath
				}
				if phID := strings.TrimSpace(prof.PublishHostID); phID != "" {
					plan.TargetKind = "host"
					hosts, warns := m.lookupResolvedHostsCached(ctx, []string{phID}, false, locale, cache)
					plan.ResolvedHosts = hosts
					plan.Warnings = append(plan.Warnings, warns...)
					if len(hosts) > 0 && !hosts[0].Missing {
						publishHostDisp = fmt.Sprintf("%s (%s)", hosts[0].Name, hosts[0].Address)
						publishHostLine = publishHostDisp
					} else {
						publishHostDisp = phID
						publishHostLine = phID + " (missing)"
					}
				}
			} else {
				plan.Warnings = append(plan.Warnings, locStr(locale,
					fmt.Sprintf("订阅发布方案 %q 尚未创建，请先在订阅页创建或修改方案 ID", profileID),
					fmt.Sprintf("Subscription profile %q was not found; create it in Subscriptions or update profile ID", profileID),
				))
			}
		}

		plan.ExactContent = fmt.Sprintf(
			"engine: routehelm.subscription.SyncAndPublishForWorkflow\n"+
				"profile_id: %s\n"+
				"target_format: %s\n"+
				"sync_external_sources: %v\n"+
				"publish_mode: %s\n"+
				"publish_host: %s\n"+
				"remote_path: %s\n"+
				"safety_gates: compile_check -> atomic_upload -> origin_verify",
			profileID, targetFormat, syncExt, publishMode, publishHostLine, remotePath,
		)
		plan.ActionSummary = locStr(locale,
			fmt.Sprintf("将自建节点入池、编译订阅方案「%s」并通过三道校验门禁发布至 %s", profName, publishHostDisp),
			fmt.Sprintf("Sync pool, compile subscription profile \"%s\", and publish through 3 safety gates to %s", profName, publishHostDisp),
		)
	}
}

func (m *Manager) populateConnectorHTTPPlan(interpCfg map[string]any, locale string, plan *StepExecutionPlan) {
	plan.TargetKind = "connector"
	plan.ExactContentKind = "http_request"
	plan.ContentLang = "http"
	plan.EngineMode = "atomic_block"

	connID := strings.TrimSpace(strAnyParam(interpCfg, "connectorId"))
	method := strings.ToUpper(strings.TrimSpace(strAnyParam(interpCfg, "method")))
	if method == "" {
		method = "GET"
	}
	reqPath := strings.TrimSpace(strAnyParam(interpCfg, "path"))
	if reqPath == "" {
		reqPath = "/"
	}
	reqApp := boolFromMap(interpCfg, "requiresApproval", false) || (method != "GET" && method != "HEAD" && method != "OPTIONS")
	plan.RequiresApproval = reqApp
	if reqApp {
		plan.RiskLevel = "write_confirm"
	} else {
		plan.RiskLevel = "read_only"
	}

	connName := connID
	fullURL := reqPath
	authHint := ""
	if connID == "" {
		plan.Warnings = append(plan.Warnings, locStr(locale, "尚未选择外部服务连接器", "No external service connector selected"))
	} else if m.cfg != nil {
		if conn, ok := m.cfg.GetConnector(connID); ok {
			if strings.TrimSpace(conn.Name) != "" {
				connName = conn.Name
			}
			base := strings.TrimRight(strings.TrimSpace(conn.BaseURL), "/")
			if base != "" {
				if strings.HasPrefix(reqPath, "http://") || strings.HasPrefix(reqPath, "https://") {
					fullURL = reqPath
				} else if strings.HasPrefix(reqPath, "/") {
					fullURL = base + reqPath
				} else {
					fullURL = base + "/" + reqPath
				}
			}
			if !conn.Enabled {
				plan.Warnings = append(plan.Warnings, locStr(locale,
					fmt.Sprintf("连接器「%s」当前已禁用", connName),
					fmt.Sprintf("Connector \"%s\" is currently disabled", connName),
				))
			}
			if strings.TrimSpace(conn.AuthType) != "" && strings.TrimSpace(conn.AuthType) != "none" {
				authHint = fmt.Sprintf("Authorization: [VAULT_SECRET:%s]", strings.TrimSpace(conn.AuthType))
			}
		} else {
			plan.Warnings = append(plan.Warnings, locStr(locale,
				fmt.Sprintf("连接器 %q 不存在，请先在设置页配置", connID),
				fmt.Sprintf("Connector %q was not found in Settings", connID),
			))
		}
	}

	// Append query parameters deterministically
	if qMap, ok := interpCfg["query"].(map[string]any); ok && len(qMap) > 0 {
		qv := url.Values{}
		keys := sortedMapKeys(qMap)
		for _, k := range keys {
			qv.Set(k, maskInlineSecretRefs(stringifyAnyValue(qMap[k])))
		}
		if enc := qv.Encode(); enc != "" {
			if strings.Contains(fullURL, "?") {
				fullURL += "&" + enc
			} else {
				fullURL += "?" + enc
			}
		}
	}

	plan.HTTPMethod = method
	plan.HTTPURL = fullURL

	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s %s\n", method, fullURL))
	if authHint != "" {
		b.WriteString(authHint + "\n")
	}
	if hMap, ok := interpCfg["headers"].(map[string]any); ok && len(hMap) > 0 {
		for _, hk := range sortedMapKeys(hMap) {
			hv := maskInlineSecretRefs(stringifyAnyValue(hMap[hk]))
			if isHeaderSensitiveForPreview(hk) {
				hv = "[VAULT_SECRET]"
			}
			b.WriteString(fmt.Sprintf("%s: %s\n", hk, hv))
		}
	}
	if bodyVal, ok := interpCfg["body"]; ok && bodyVal != nil {
		if bs, isStr := bodyVal.(string); isStr {
			if strings.TrimSpace(bs) != "" {
				b.WriteString("\n" + strings.TrimSpace(bs))
			}
		} else if jb, err := json.MarshalIndent(bodyVal, "", "  "); err == nil && string(jb) != "null" && string(jb) != "{}" {
			b.WriteString("\n" + string(jb))
		}
	}
	plan.ExactContent = strings.TrimSpace(b.String())
	plan.ActionSummary = locStr(locale,
		fmt.Sprintf("通过外部服务「%s」发起 %s %s 请求", fallbackStr(connName, "未配置"), method, reqPath),
		fmt.Sprintf("Send %s %s request via connector \"%s\"", method, reqPath, fallbackStr(connName, "unset")),
	)
}

func (m *Manager) resolveStepPlanHosts(
	ctx context.Context,
	def Definition,
	node Node,
	interpCfg map[string]any,
	vars map[string]any,
	inputs map[string]any,
	wfHostIDs []string,
	locale string,
	warnWhenUnbound bool,
) ([]ResolvedHostTarget, []string) {
	return m.resolveStepPlanHostsCached(ctx, def, node, interpCfg, vars, inputs, wfHostIDs, locale, warnWhenUnbound, nil)
}

func (m *Manager) resolveStepPlanHostsCached(
	ctx context.Context,
	def Definition,
	node Node,
	interpCfg map[string]any,
	vars map[string]any,
	inputs map[string]any,
	wfHostIDs []string,
	locale string,
	warnWhenUnbound bool,
	cache *planPreviewCache,
) ([]ResolvedHostTarget, []string) {
	// Priority 1: explicit Node.HostID
	if nh := strings.TrimSpace(node.HostID); nh != "" && !strings.Contains(nh, "{{") {
		return m.lookupResolvedHostsCached(ctx, []string{nh}, false, locale, cache)
	}

	// Priority 2: explicit step config hostRef / targetHostId (distinguishing inherited {{inputs.targetHostId}})
	rawHostRef := strings.TrimSpace(strAnyParam(node.Config, "hostRef"))
	rawTargetHost := strings.TrimSpace(strAnyParam(node.Config, "targetHostId"))
	isBatchItemRef := rawHostRef == "{{item.hostId}}" || rawTargetHost == "{{item.hostId}}"
	isInputTemplateRef := strings.Contains(rawHostRef, "{{inputs.") || strings.Contains(rawTargetHost, "{{inputs.")

	if isBatchItemRef && strings.TrimSpace(node.ParentID) != "" {
		for _, pn := range def.Nodes {
			if pn.ID == node.ParentID && pn.Type == "logic.batch" {
				items := resolveBatchItems(pn.Config, vars, wfHostIDs)
				var ids []string
				seen := map[string]bool{}
				for _, it := range items {
					if hid := strings.TrimSpace(strAnyParam(it, "hostId")); hid != "" && !seen[hid] {
						seen[hid] = true
						ids = append(ids, hid)
					}
				}
				if len(ids) > 0 {
					return m.lookupResolvedHostsCached(ctx, ids, true, locale, cache)
				}
			}
		}
	}

	if ivMap, ok := interpCfg["inputValues"].(map[string]any); ok && ivMap != nil {
		if v := strings.TrimSpace(strAnyParam(ivMap, "targetHostId")); v != "" && !strings.Contains(v, "{{") {
			rawIV, _ := node.Config["inputValues"].(map[string]any)
			rawIVHost := strings.TrimSpace(strAnyParam(rawIV, "targetHostId"))
			inherited := strings.Contains(rawIVHost, "{{inputs.") && len(wfHostIDs) > 0 && wfHostIDs[0] == v
			return m.lookupResolvedHostsCached(ctx, []string{v}, inherited, locale, cache)
		}
	}

	for _, key := range []string{"hostRef", "targetHostId"} {
		if v := strings.TrimSpace(strAnyParam(interpCfg, key)); v != "" && !strings.Contains(v, "{{") {
			inherited := isInputTemplateRef && len(wfHostIDs) > 0 && wfHostIDs[0] == v
			return m.lookupResolvedHostsCached(ctx, []string{v}, inherited, locale, cache)
		}
	}

	// Priority 3: workflow-level TargetHostIDs (inherited!)
	if len(wfHostIDs) > 0 {
		return m.lookupResolvedHostsCached(ctx, wfHostIDs, true, locale, cache)
	}

	// Priority 4: inputs targetHostId / hostId
	for _, key := range []string{"targetHostId", "hostId"} {
		if v, ok := inputs[key].(string); ok && strings.TrimSpace(v) != "" && !strings.Contains(v, "{{") {
			return m.lookupResolvedHostsCached(ctx, []string{strings.TrimSpace(v)}, true, locale, cache)
		}
	}

	var warns []string
	if warnWhenUnbound {
		warns = append(warns, locStr(locale,
			"尚未绑定目标主机，请在流程顶部或步骤卡片中选择目标主机",
			"No target host bound yet; select a host on the playbook bar or step card",
		))
	}
	return []ResolvedHostTarget{}, warns
}

func (m *Manager) lookupResolvedHosts(ctx context.Context, hostIDs []string, inherited bool, locale string) ([]ResolvedHostTarget, []string) {
	return m.lookupResolvedHostsCached(ctx, hostIDs, inherited, locale, nil)
}

func (m *Manager) lookupResolvedHostsCached(ctx context.Context, hostIDs []string, inherited bool, locale string, cache *planPreviewCache) ([]ResolvedHostTarget, []string) {
	out := make([]ResolvedHostTarget, 0, len(hostIDs))
	var warns []string
	seen := make(map[string]bool, len(hostIDs))
	for _, rawID := range hostIDs {
		hid := strings.TrimSpace(rawID)
		if hid == "" || seen[hid] {
			continue
		}
		seen[hid] = true
		if m.store != nil {
			if h, ok := cache.getOrLoadHost(ctx, m.store, hid); ok {
				out = append(out, hostRecordToResolvedTarget(h, inherited))
				continue
			}
			out = append(out, ResolvedHostTarget{
				ID:           hid,
				Name:         hid,
				Address:      "",
				SSHRouteMode: "system",
				Missing:      true,
				Inherited:    inherited,
			})
			warns = append(warns, locStr(locale,
				fmt.Sprintf("目标主机 %q 不存在或已被删除，请重新绑定主机", hid),
				fmt.Sprintf("Target host %q does not exist; rebind a valid host", hid),
			))
			continue
		}
		out = append(out, ResolvedHostTarget{
			ID:           hid,
			Name:         hid,
			Address:      "",
			SSHRouteMode: "system",
			Inherited:    inherited,
		})
	}
	return out, warns
}

func hostRecordToResolvedTarget(h store.HostRecord, inherited bool) ResolvedHostTarget {
	name := strings.TrimSpace(h.Name)
	if name == "" {
		name = h.ID
	}
	routeMode := strings.TrimSpace(h.SSHRouteMode)
	if routeMode == "" {
		routeMode = "system"
	}
	return ResolvedHostTarget{
		ID:           h.ID,
		Name:         name,
		Address:      strings.TrimSpace(h.Host),
		SSHRouteMode: routeMode,
		Region:       strings.TrimSpace(h.Region),
		Tags:         parseHostTagsJSON(h.TagsJSON),
		Status:       strings.TrimSpace(h.Status),
		Inherited:    inherited,
	}
}

func (m *Manager) finalizePlanScrub(plan StepExecutionPlan) StepExecutionPlan {
	if plan.ResolvedHosts == nil {
		plan.ResolvedHosts = []ResolvedHostTarget{}
	}
	scrubField := func(s string) string {
		if s == "" {
			return ""
		}
		out := maskInlineSecretRefs(s)
		return m.scrubStr(out)
	}
	plan.ActionSummary = scrubField(plan.ActionSummary)
	plan.ExactContent = scrubField(plan.ExactContent)
	plan.TargetPath = scrubField(plan.TargetPath)
	plan.HTTPURL = scrubField(plan.HTTPURL)
	for i := range plan.Warnings {
		plan.Warnings[i] = scrubField(plan.Warnings[i])
	}
	return plan
}

func maskInlineSecretRefs(s string) string {
	out := reVaultRefInline.ReplaceAllString(s, "[VAULT_SECRET]")
	out = reScopedSecretInline.ReplaceAllString(out, "[VAULT_SECRET]")
	return out
}

func buildMaskedEnvPreviewHeader(rawEnv map[string]string) string {
	if len(rawEnv) == 0 {
		return ""
	}
	keys := make([]string, 0, len(rawEnv))
	for k := range rawEnv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := strings.TrimSpace(rawEnv[k])
		if vault.IsValidVaultRef(v) || isHeaderSensitiveForPreview(k) {
			v = "[VAULT_SECRET]"
		} else {
			v = maskInlineSecretRefs(v)
		}
		b.WriteString(fmt.Sprintf("# env %s=%s\n", k, v))
	}
	return b.String()
}

func maskSecretArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if vault.IsValidVaultRef(strings.TrimSpace(a)) {
			out[i] = "[VAULT_SECRET]"
		} else {
			out[i] = maskInlineSecretRefs(a)
		}
	}
	return out
}

func isSensitiveLocalPreviewPath(rawPath string) bool {
	base := strings.ToLower(strings.TrimSpace(filepath.Base(rawPath)))
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(base)))
	if base == "" {
		return true
	}
	if base == "vault.key" || base == ".env" || strings.HasPrefix(base, ".env.") ||
		base == "credentials" || base == "shadow" || base == "master.key" ||
		base == "id_rsa" || base == "id_ed25519" || base == "id_ecdsa" || base == "id_dsa" {
		return true
	}
	switch ext {
	case ".key", ".pem", ".p12", ".pfx", ".jks", ".kdbx", ".db", ".sqlite", ".sqlite3":
		return true
	}
	return false
}

func isHeaderSensitiveForPreview(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	for _, kw := range []string{"auth", "token", "secret", "password", "passwd", "api-key", "apikey", "cookie", "key"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func formatPlanHostsDisplay(hosts []ResolvedHostTarget, locale string) string {
	if len(hosts) == 0 {
		return locStr(locale, "未绑定主机", "unbound host")
	}
	h := hosts[0]
	label := h.Name
	if h.Address != "" && h.Address != h.Name {
		label = fmt.Sprintf("%s (%s)", h.Name, h.Address)
	}
	if len(hosts) == 1 {
		return label
	}
	return locStr(locale,
		fmt.Sprintf("%s 等 %d 台", label, len(hosts)),
		fmt.Sprintf("%s +%d more", label, len(hosts)-1),
	)
}

func detectContentLangFromPath(p string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(p))) {
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".sh", ".bash":
		return "bash"
	case ".py":
		return "python"
	case ".toml", ".ini", ".conf", ".service", ".env":
		return "ini"
	case ".md":
		return "markdown"
	default:
		return "text"
	}
}

func detectContentLangFromInterpreter(interp, filePath string) string {
	switch strings.ToLower(strings.TrimSpace(interp)) {
	case "sh", "bash", "zsh", "dash", "ash":
		return "bash"
	case "python", "python3":
		return "python"
	case "pwsh", "powershell":
		return "powershell"
	case "node", "js":
		return "javascript"
	}
	if filePath != "" {
		if l := detectContentLangFromPath(filePath); l != "text" {
			return l
		}
	}
	return "bash"
}

func dedupeTrimmedStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func fallbackStr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}

var officialPlanTextEN = map[string]string{
	"已完成只读验机（步骤 ①②），请核对双协议端口与伪装域名后批准执行探针与 sing-box 部署": "Read-only inspection (Steps 1-2) is complete. Review dual-protocol ports and Reality SNI domain before approving probe and sing-box deployment.",
	"AI 已完成异常诊断，请审阅并确认即将执行的受控修复命令":                                      "AI root-cause diagnosis is complete. Review and confirm the controlled remediation command before execution.",
	"隔离快测未达标，请结合上游画像、IP 质量与部署日志给出端口或协议调优建议。":                               "Isolated quick speedtest did not pass threshold. Analyze upstream host facts, IP quality, and deployment logs to suggest port or protocol tuning.",
	"巡检发现服务异常，请结合日志定位根因并提出最小化修复命令。":                                       "Patrol detected a service anomaly. Inspect logs to identify the root cause and propose a minimal remediation command.",
}

func localizeOfficialPlanText(locale, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !isEnglishLocale(locale) || trimmed == "" {
		return trimmed
	}
	if en, ok := officialPlanTextEN[trimmed]; ok {
		return en
	}
	return trimmed
}

func boolFromAny(v any) bool {
	switch tv := v.(type) {
	case bool:
		return tv
	case string:
		s := strings.ToLower(strings.TrimSpace(tv))
		return s == "true" || s == "1" || s == "yes"
	case int:
		return tv != 0
	case int64:
		return tv != 0
	case float64:
		return tv != 0
	}
	return false
}

// buildProbePreFlightChecks evaluates both server-side Probe Hub readiness and target-host
// readiness (reusing persisted HostFacts) for Step ⑤ (`official.probe.cfsm`) pre-flight lights.
func (m *Manager) buildProbePreFlightChecks(
	ctx context.Context,
	hostRec store.HostRecord,
	hasHostRec bool,
	workerURL string,
	hasSecret bool,
	skipIfUnready bool,
	locale string,
) (checks []PreFlightCheckItem, hubUnready bool, fallbackEligible bool, fallbackHostID string) {
	checks = make([]PreFlightCheckItem, 0, 8)

	// --- Server-side checks ---
	var hubHealth probe.HubPreFlightHealth
	hasW26Hub := false
	if pp := m.ProbeHubPort(); pp != nil {
		if w26, ok := pp.(ProbeHubWave26Port); ok {
			hubHealth = w26.CheckHubHealthForPreFlight(ctx)
			hasW26Hub = true
		}
	}

	if strings.TrimSpace(workerURL) != "" {
		detail := m.scrubStr(probe.RedactEndpointForDisplay(workerURL))
		if hasW26Hub && hubHealth.Configured && hubHealth.Backend != "none" {
			detail = fmt.Sprintf("%s · %s", hubHealth.Backend, detail)
		}
		checks = append(checks, PreFlightCheckItem{
			Key:    "hub_endpoint",
			Scope:  "server",
			Status: "ready",
			Title:  locStr(locale, "探针中枢上报地址", "Probe Hub Endpoint"),
			Detail: detail,
		})
	} else {
		st := "blocked"
		title := locStr(locale, "探针中枢未配置", "Probe Hub Not Configured")
		detail := locStr(locale, "尚未配置 Cloudflare 或自托管探针中枢，无法接收探针上报", "No Cloudflare or self-hosted Probe Hub configured yet")
		rem := locStr(locale, "请选择：前往配置探针中枢 / 以公网主机初始化兜底中枢 / 本次跳过并标记待装探针", "Configure Probe Hub, initialize a fallback public host hub, or skip and tag Needs Probe")
		if skipIfUnready {
			st = "warn"
			title = locStr(locale, "已选择跳过装探针", "Skip Probe Selected")
			detail = locStr(locale, "探针中枢未就绪，本次运行将跳过步骤 ⑤ 并自动为主机打标「待装探针」", "Probe Hub unready; Step 5 will be skipped and host tagged Needs Probe")
			rem = ""
		} else {
			hubUnready = true
		}
		checks = append(checks, PreFlightCheckItem{
			Key:         "hub_endpoint",
			Scope:       "server",
			Status:      st,
			Title:       title,
			Detail:      detail,
			Remediation: rem,
		})
	}

	if hasSecret {
		checks = append(checks, PreFlightCheckItem{
			Key:    "hub_credentials",
			Scope:  "server",
			Status: "ready",
			Title:  locStr(locale, "探针接入密钥", "Probe Write Credentials"),
			Detail: locStr(locale, "密钥库凭据完整，运行时将按主机派生加密写入令牌", "Vault probe credentials present; per-host token derived in memory"),
		})
	} else {
		st := "blocked"
		if skipIfUnready {
			st = "warn"
		} else {
			hubUnready = true
		}
		checks = append(checks, PreFlightCheckItem{
			Key:         "hub_credentials",
			Scope:       "server",
			Status:      st,
			Title:       locStr(locale, "探针接入密钥缺失", "Probe Credentials Missing"),
			Detail:      locStr(locale, "缺少探针中枢写入密钥或自定义密钥引用", "Missing vault://probe/* write secret or explicit secret reference"),
			Remediation: locStr(locale, "请在设置 → 探针中枢重新保存或初始化中枢凭据", "Save or initialize credentials in Settings -> Probe Hub"),
		})
	}

	if hasW26Hub && hubHealth.Configured {
		if hubHealth.Healthy {
			detail := locStr(locale,
				fmt.Sprintf("中枢 /healthz 连通正常（%dms）", hubHealth.LatencyMs),
				fmt.Sprintf("Hub /healthz reachable (%dms)", hubHealth.LatencyMs),
			)
			checks = append(checks, PreFlightCheckItem{
				Key:    "hub_healthz",
				Scope:  "server",
				Status: "ready",
				Title:  locStr(locale, "探针中枢健康检查", "Probe Hub Health"),
				Detail: detail,
			})
		} else {
			checks = append(checks, PreFlightCheckItem{
				Key:         "hub_healthz",
				Scope:       "server",
				Status:      "warn",
				Title:       locStr(locale, "探针中枢健康检查异常", "Probe Hub Health Warning"),
				Detail:      m.scrubStr(fallbackStr(hubHealth.Error, locStr(locale, "中枢 /healthz 暂不可达", "Hub /healthz unreachable"))),
				Remediation: locStr(locale, "请检查探针中枢域名解析、TLS 证书或网络代理设置", "Check Probe Hub DNS, TLS certificate, or proxy settings"),
			})
		}
	}

	// --- Target-host checks (reusing persisted HostFacts) ---
	var facts probe.HostFacts
	hasFacts := false
	if hasHostRec && strings.TrimSpace(hostRec.FactsJSON) != "" && strings.TrimSpace(hostRec.FactsJSON) != "{}" {
		if json.Unmarshal([]byte(hostRec.FactsJSON), &facts) == nil {
			if facts.OS != "" || facts.Arch != "" || facts.ServiceManager != "" || facts.PublicIP != "" || facts.PublicIPv4 != "" || len(facts.Tools) > 0 {
				hasFacts = true
			}
		}
	}

	fallbackEligible = hasHostRec && isHostPublicFallbackEligible(hostRec, facts)
	if fallbackEligible {
		fallbackHostID = hostRec.ID
	}

	if !hasHostRec {
		checks = append(checks, PreFlightCheckItem{
			Key:         "target_host",
			Scope:       "target",
			Status:      "warn",
			Title:       locStr(locale, "目标主机待绑定", "Target Host Unbound"),
			Detail:      locStr(locale, "尚未选定目标主机，绑定主机后将自动核查架构与网络环境", "Bind a target host to run architecture and egress pre-flight checks"),
			Remediation: locStr(locale, "请在流程顶部目标主机栏选择主机", "Select a target host in the playbook target bar"),
		})
		return checks, hubUnready, fallbackEligible, fallbackHostID
	}

	if !hasFacts {
		checks = append(checks, PreFlightCheckItem{
			Key:    "target_facts",
			Scope:  "target",
			Status: "warn",
			Title:  locStr(locale, "目标机环境待步骤 ① 采集", "Target Profile Pending Step 1"),
			Detail: locStr(locale, "尚未缓存该主机基础信息，将在步骤 ① 验机后自动核查架构、下载工具与 DNS", "No cached profile yet; Step 1 will inspect arch, downloader, and DNS automatically"),
		})
		return checks, hubUnready, fallbackEligible, fallbackHostID
	}

	// 1. Arch whitelist (amd64 / arm64)
	archLow := strings.ToLower(strings.TrimSpace(facts.Arch))
	switch {
	case archLow == "x86_64" || archLow == "amd64" || archLow == "aarch64" || archLow == "arm64":
		checks = append(checks, PreFlightCheckItem{
			Key:    "target_arch",
			Scope:  "target",
			Status: "ready",
			Title:  locStr(locale, "处理器架构兼容", "CPU Architecture Supported"),
			Detail: fmt.Sprintf("linux/%s", archLow),
		})
	case archLow == "":
		checks = append(checks, PreFlightCheckItem{
			Key:    "target_arch",
			Scope:  "target",
			Status: "warn",
			Title:  locStr(locale, "处理器架构待确认", "CPU Architecture Unknown"),
			Detail: locStr(locale, "请先执行一次验机以确认目标机为 amd64 或 arm64", "Run host inspection to confirm amd64 or arm64"),
		})
	default:
		checks = append(checks, PreFlightCheckItem{
			Key:         "target_arch",
			Scope:       "target",
			Status:      "blocked",
			Title:       locStr(locale, "不支持的处理器架构", "Unsupported CPU Architecture"),
			Detail:      locStr(locale, fmt.Sprintf("检测到架构 %s，轻量探针仅提供 linux/amd64 与 linux/arm64 二进制", facts.Arch), fmt.Sprintf("Detected %s; cfsm-agent only supports linux/amd64 and linux/arm64", facts.Arch)),
			Remediation: locStr(locale, "请改用自定义脚本或跳过本机探针安装", "Use a custom probe script or skip probe installation on this host"),
		})
	}

	// 2. Downloader & certs (curl / wget)
	if len(facts.Tools) > 0 {
		hasCurl := facts.Tools["curl"]
		hasWget := facts.Tools["wget"]
		if hasCurl || hasWget {
			tools := []string{}
			if hasCurl {
				tools = append(tools, "curl")
			}
			if hasWget {
				tools = append(tools, "wget")
			}
			checks = append(checks, PreFlightCheckItem{
				Key:    "target_downloader",
				Scope:  "target",
				Status: "ready",
				Title:  locStr(locale, "下载工具与证书链", "Downloader & TLS Tools"),
				Detail: locStr(locale, fmt.Sprintf("已检测到 %s", strings.Join(tools, " / ")), fmt.Sprintf("Detected %s", strings.Join(tools, " / "))),
			})
		} else {
			checks = append(checks, PreFlightCheckItem{
				Key:         "target_downloader",
				Scope:       "target",
				Status:      "warn",
				Title:       locStr(locale, "缺少 curl / wget", "Missing curl / wget"),
				Detail:      locStr(locale, "目标机未检测到 curl 或 wget，下载探针可能失败", "Neither curl nor wget found on target host"),
				Remediation: locStr(locale, "请先在目标机安装 curl 与 ca-certificates", "Install curl and ca-certificates on the target host"),
			})
		}
	}

	// 3. Abnormal DNS check
	hasBadDNS := strings.TrimSpace(facts.DNSWarning) != ""
	if !hasBadDNS {
		for _, srv := range facts.DNSServers {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(srv)), "fd91:") {
				hasBadDNS = true
				break
			}
		}
	}
	if hasBadDNS {
		checks = append(checks, PreFlightCheckItem{
			Key:         "target_dns",
			Scope:       "target",
			Status:      "warn",
			Title:       locStr(locale, "检测到异常 DNS 配置", "Abnormal DNS Detected"),
			Detail:      fallbackStr(strings.TrimSpace(facts.DNSWarning), locStr(locale, "存在可能不可用的本地 DNS（如 fd91::），可能导致探针域名解析失败", "Unreliable local DNS (e.g. fd91::) may break hub domain resolution")),
			Remediation: locStr(locale, "建议先修复 /etc/resolv.conf（如 1.1.1.1 / 8.8.8.8）后再安装探针", "Repair /etc/resolv.conf (e.g. 1.1.1.1 / 8.8.8.8) before installing probe"),
		})
	} else {
		checks = append(checks, PreFlightCheckItem{
			Key:    "target_dns",
			Scope:  "target",
			Status: "ready",
			Title:  locStr(locale, "目标机 DNS 正常", "Target DNS Healthy"),
			Detail: locStr(locale, "未发现异常 DNS 拦截或失效记录", "No abnormal DNS resolvers detected"),
		})
	}

	// 4. Service manager check
	svcMgr := strings.ToLower(strings.TrimSpace(facts.ServiceManager))
	switch svcMgr {
	case "systemd", "openrc":
		checks = append(checks, PreFlightCheckItem{
			Key:    "target_service_mgr",
			Scope:  "target",
			Status: "ready",
			Title:  locStr(locale, "服务常驻托管", "Service Supervision"),
			Detail: locStr(locale, fmt.Sprintf("将由 %s 托管开机自启与保活", svcMgr), fmt.Sprintf("Managed via %s with auto-restart", svcMgr)),
		})
	default:
		checks = append(checks, PreFlightCheckItem{
			Key:         "target_service_mgr",
			Scope:       "target",
			Status:      "warn",
			Title:       locStr(locale, "无标准服务管理器（降级托管）", "No Standard Service Manager"),
			Detail:      locStr(locale, "未检测到 systemd 或 OpenRC，将降级为后台守护进程运行", "Neither systemd nor OpenRC detected; will fall back to background daemon"),
			Remediation: locStr(locale, "主机重启后可能需要重新启动探针进程", "Probe daemon may need restarting after host reboot"),
		})
	}

	// 5. Egress reachability prediction
	if facts.IsNatEgress || strings.EqualFold(strings.TrimSpace(hostRec.NetworkMode), "nat") || (strings.TrimSpace(facts.PublicIPv4) == "" && strings.TrimSpace(facts.PublicIPv6) != "") {
		checks = append(checks, PreFlightCheckItem{
			Key:         "target_egress",
			Scope:       "target",
			Status:      "warn",
			Title:       locStr(locale, "出口连通性提醒", "Outbound Egress Advisory"),
			Detail:      locStr(locale, "目标机处于 NAT 或纯 IPv6 出口环境，请确认可访问探针中枢 HTTPS 地址", "Target uses NAT or IPv6-only egress; verify outbound HTTPS access to Probe Hub"),
			Remediation: locStr(locale, "若探针中枢为纯 IPv4 地址，纯 IPv6 主机需配置双栈中枢或 Cloudflare 中枢", "Use dual-stack or Cloudflare Probe Hub for IPv6-only hosts"),
		})
	} else {
		checks = append(checks, PreFlightCheckItem{
			Key:    "target_egress",
			Scope:  "target",
			Status: "ready",
			Title:  locStr(locale, "公网出口就绪", "Public Outbound Ready"),
			Detail: locStr(locale, "具备公网出口，可向探针中枢发起单向 HTTPS 心跳上报", "Public egress available for unidirectional HTTPS heartbeat reporting"),
		})
	}

	return checks, hubUnready, fallbackEligible, fallbackHostID
}

func isHostPublicFallbackEligible(h store.HostRecord, facts probe.HostFacts) bool {
	if strings.TrimSpace(h.ID) == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(h.Status), "offline") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(h.NetworkMode), "nat") || strings.TrimSpace(h.PortRange) != "" || facts.IsNatEgress {
		return false
	}
	for _, cand := range []string{facts.PublicIPv4, facts.PublicIP, h.Host} {
		s := strings.TrimSpace(cand)
		if s == "" {
			continue
		}
		if ip := net.ParseIP(s); ip != nil {
			if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
				// RFC 6598 CGNAT (100.64.0.0/10) is not directly reachable from the public internet.
				continue
			}
			if !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsMulticast() && !ip.IsUnspecified() {
				return true
			}
			continue
		}
		// Non-IP hostname (public domain)
		if !strings.EqualFold(s, "localhost") && !strings.HasSuffix(strings.ToLower(s), ".local") {
			return true
		}
	}
	return false
}
