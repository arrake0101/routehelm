package blocks

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/agent"
)

// ============================================================
// 1. trigger.form — Manual Launch Trigger + Dynamic inputsSchema
// ============================================================

type triggerFormBlock struct{}

func (triggerFormBlock) Meta() BlockMeta {
	defCfg := map[string]any{"inputsSchema": []any{}}
	return BlockMeta{
		Type:          "trigger.form",
		Code:          "TRG-FORM",
		Category:      "trigger",
		Target:        "memory",
		RiskBadge:     "trigger",
		TitleZH:       "表单启动触发",
		TitleEN:       "Form Launch Trigger",
		SummaryZH:     "定义启动参数表单，支持单次或批量多组输入运行",
		SummaryEN:     "Define launch form fields for single or multi-set batch runs",
		Ports:         []string{"out"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (triggerFormBlock) Validate(_ map[string]any) error { return nil }

func (triggerFormBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	merged := make(map[string]any)
	for k, v := range ec.Inputs {
		merged[k] = v
	}
	if _, ok := merged["hostIds"]; !ok && len(ec.AllHostIDs) > 0 {
		merged["hostIds"] = append([]string(nil), ec.AllHostIDs...)
	}
	return StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     map[string]any{"inputs": scrubAny(deps, merged)},
		Logs:       fmt.Sprintf("trigger.form launched with %d input key(s)", len(merged)),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

// ============================================================
// 2. trigger.cron — 5-Field Local-Time Cron Trigger
// ============================================================

type triggerCronBlock struct{}

func (triggerCronBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"cronExpr":      "0 * * * *",
		"defaultInputs": map[string]any{},
	}
	return BlockMeta{
		Type:          "trigger.cron",
		Code:          "TRG-CRON",
		Category:      "trigger",
		Target:        "memory",
		RiskBadge:     "trigger",
		TitleZH:       "定时计划触发",
		TitleEN:       "Scheduled Trigger",
		SummaryZH:     "按本地时间 5 位定时表达式自动触发并传入默认参数",
		SummaryEN:     "Run automatically on a 5-field local schedule with default inputs",
		Ports:         []string{"out"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (triggerCronBlock) Validate(params map[string]any) error {
	expr := strings.TrimSpace(strParam(params, "cronExpr", ""))
	if expr != "" && len(strings.Fields(expr)) != 5 {
		return fmt.Errorf("trigger.cron: cronExpr must have 5 space-separated fields, got %q", expr)
	}
	return nil
}

func (triggerCronBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	merged := make(map[string]any)
	if defs, ok := ec.Params["defaultInputs"].(map[string]any); ok {
		for k, v := range defs {
			merged[k] = v
		}
	}
	for k, v := range ec.Inputs {
		merged[k] = v
	}
	return StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     map[string]any{"triggeredAt": now, "inputs": scrubAny(deps, merged)},
		Logs:       fmt.Sprintf("trigger.cron fired at %s", now),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

// ============================================================
// 7. data.transform — In-Memory JSONPath / Regex / Template / Base64
// ============================================================

type dataTransformBlock struct{}

func (dataTransformBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"mode":         "template",
		"template":     "",
		"jsonPath":     "",
		"captureRegex": "",
		"encodeBase64": false,
	}
	return BlockMeta{
		Type:          "data.transform",
		Code:          "DAT-XFM",
		Category:      "logic",
		Target:        "memory",
		RiskBadge:     "read-only",
		TitleZH:       "数据整理与模板",
		TitleEN:       "Data Transform & Template",
		SummaryZH:     "在内存中提取字段、正则匹配、拼接模板或进行 Base64 编码",
		SummaryEN:     "Extract fields, match regex, render templates, or Base64-encode in memory",
		Ports:         []string{"out"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (dataTransformBlock) Validate(params map[string]any) error {
	if pat := strings.TrimSpace(strParam(params, "captureRegex", "")); pat != "" && !strings.Contains(pat, "{{") {
		if _, err := regexp.Compile(pat); err != nil {
			return fmt.Errorf("data.transform: invalid captureRegex: %w", err)
		}
	}
	return nil
}

func (dataTransformBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	params, err := resolveParams(ec, deps)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "out", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	mode := strings.ToLower(strings.TrimSpace(strParam(params, "mode", "template")))
	tmpl := strParam(params, "template", "")
	jsonPath := strings.TrimSpace(strParam(params, "jsonPath", ""))
	captureRegex := strings.TrimSpace(strParam(params, "captureRegex", ""))
	encodeB64 := boolParam(params, "encodeBase64", false)

	var result any = tmpl
	textOut := tmpl
	var rowsOut []map[string]any
	var captures map[string]any

	if jsonPath != "" {
		src := params["source"]
		if src == nil {
			src = ec.Vars
		}
		extracted := ExtractJSONPath(src, jsonPath)
		result = extracted
		if extracted != nil {
			switch tv := extracted.(type) {
			case string:
				textOut = tv
			default:
				if b, err := json.Marshal(tv); err == nil {
					textOut = string(b)
				}
			}
		}
	} else if mode == "metrics_rows" || mode == "table" || params["rowsExpr"] != nil {
		if rowsExpr := strings.TrimSpace(strParam(params, "rowsExpr", "")); rowsExpr != "" {
			rawRows := resolveRowsCandidate(rowsExpr, ec.Vars)
			rowsOut = normalizeRows(rawRows)
			result = rowsOut
			if b, err := json.Marshal(rowsOut); err == nil {
				textOut = string(b)
			}
		}
	}

	if captureRegex != "" {
		re, rerr := regexp.Compile(captureRegex)
		if rerr != nil {
			return StepOutput{Status: "error", OutPort: "out", Error: fmt.Sprintf("data.transform regex error: %v", rerr), ZeroWrite: true}, nil
		}
		if m := re.FindStringSubmatch(textOut); len(m) > 0 {
			captures = make(map[string]any, len(m))
			names := re.SubexpNames()
			for i, val := range m {
				captures[fmt.Sprintf("$%d", i)] = scrub(deps, val)
				if i < len(names) && names[i] != "" {
					captures[names[i]] = scrub(deps, val)
				}
			}
			if len(m) > 1 {
				result = m[1]
				textOut = m[1]
			}
		}
	}

	// Best-effort auto-detect array rows if result is JSON array of objects
	if len(rowsOut) == 0 {
		if arr := normalizeRows(result); len(arr) > 0 {
			rowsOut = arr
		} else if strings.HasPrefix(strings.TrimSpace(textOut), "[") {
			var parsed any
			if json.Unmarshal([]byte(strings.TrimSpace(textOut)), &parsed) == nil {
				if arr := normalizeRows(parsed); len(arr) > 0 {
					rowsOut = arr
				}
			}
		}
	}

	b64 := ""
	if encodeB64 {
		b64 = base64.StdEncoding.EncodeToString([]byte(textOut))
	}

	out := map[string]any{
		"result": scrubAny(deps, result),
		"text":   scrub(deps, textOut),
		"base64": scrub(deps, b64),
	}
	if len(rowsOut) > 0 {
		out["rows"] = scrubAny(deps, rowsOut)
	}
	if len(captures) > 0 {
		out["captures"] = captures
	}
	return StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     out,
		Logs:       scrub(deps, fmt.Sprintf("data.transform mode=%s textLen=%d rows=%d", mode, len(textOut), len(rowsOut))),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

// ============================================================
// 8. logic.branch — IF / Switch Multi-Port Router
// ============================================================

type logicBranchBlock struct{}

func (logicBranchBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"cases": []map[string]any{
			{"port": "pass", "label": "达标", "expr": "true"},
		},
	}
	return BlockMeta{
		Type:          "logic.branch",
		Code:          "LOG-BR",
		Category:      "logic",
		Target:        "memory",
		RiskBadge:     "gate",
		TitleZH:       "条件分支路由",
		TitleEN:       "Conditional Branch",
		SummaryZH:     "按上游输出表达式分流至不同后续出口，支持默认兜底分支",
		SummaryEN:     "Route execution across named conditional ports with a default fallback",
		Ports:         []string{"pass", "default"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (logicBranchBlock) Validate(_ map[string]any) error { return nil }

func (logicBranchBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	// Do NOT pre-interpolate case exprs as strings; evaluate them via deps.EvalBool against ec.Vars!
	cases := extractBranchCases(ec.Params)
	matchedPort := "default"
	matchedLabel := "default"

	for _, c := range cases {
		if strings.TrimSpace(c.Expr) == "" || deps == nil {
			continue
		}
		ok, err := deps.EvalBool(c.Expr, ec.Vars)
		if err != nil {
			// Treat missing/false variable gracefully so downstream default port can catch it
			continue
		}
		if ok {
			matchedPort = c.Port
			matchedLabel = c.Label
			break
		}
	}

	return StepOutput{
		Status:  "pass",
		OutPort: matchedPort,
		Output: map[string]any{
			"matchedPort":  matchedPort,
			"matchedLabel": matchedLabel,
		},
		Logs:       fmt.Sprintf("logic.branch matched port=%q (%s)", matchedPort, matchedLabel),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

type parsedBranchCase struct {
	Port  string
	Label string
	Expr  string
}

func extractBranchCases(params map[string]any) []parsedBranchCase {
	if params == nil {
		return nil
	}
	raw, ok := params["cases"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var items []struct {
		Port  string `json:"port"`
		Label string `json:"label"`
		Expr  string `json:"expr"`
	}
	if json.Unmarshal(b, &items) != nil {
		return nil
	}
	out := make([]parsedBranchCase, 0, len(items))
	for _, it := range items {
		p := strings.TrimSpace(it.Port)
		if p == "" {
			continue
		}
		out = append(out, parsedBranchCase{Port: p, Label: it.Label, Expr: it.Expr})
	}
	return out
}

// ============================================================
// 9. logic.batch — Multi-Target Fan-Out -> Fan-In Group Container
// ============================================================

type logicBatchBlock struct{}

func (logicBatchBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"itemsExpr":       "{{inputs.hostIds}}",
		"strategy":        "canary",
		"maxConcurrency":  3,
		"continueOnError": true,
	}
	return BlockMeta{
		Type:          "logic.batch",
		Code:          "LOG-BAT",
		Category:      "logic",
		Target:        "memory",
		RiskBadge:     "gate",
		TitleZH:       "多机批量容器",
		TitleEN:       "Multi-Target Batch Group",
		SummaryZH:     "对主机或参数列表执行串行、并行或先试跑 1 台后全量推开",
		SummaryEN:     "Fan-out/fan-in container running child steps serial, parallel, or 1st-host-first",
		IsContainer:   true,
		Ports:         []string{"out"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (logicBatchBlock) Validate(params map[string]any) error {
	strategy := strings.ToLower(strings.TrimSpace(strParam(params, "strategy", "canary")))
	switch strategy {
	case "", "serial", "parallel", "canary":
		return nil
	default:
		return fmt.Errorf("logic.batch: invalid strategy %q", strategy)
	}
}

func (logicBatchBlock) Execute(_ context.Context, _ ExecContext, _ RuntimeDeps) (StepOutput, error) {
	// Executed directly by Eino engine as a nested sub-graph container.
	return StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     map[string]any{"passedItems": []any{}, "failedItems": []any{}, "results": []any{}, "summary": "empty batch"},
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

// ============================================================
// 10. hitl.approve — Cross-Restart Durable Approval & Param Tweak
// ============================================================

type hitlApproveBlock struct{}

func (hitlApproveBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"summary":     "请确认变更内容与参数后再继续执行",
		"tweakFields": []any{},
	}
	return BlockMeta{
		Type:          "hitl.approve",
		Code:          "APP-GATE",
		Category:      "logic",
		Target:        "memory",
		RiskBadge:     "gate",
		TitleZH:       "人工确认与微调",
		TitleEN:       "Approval & Param Tweak",
		SummaryZH:     "暂停流程持久化检查点，重启可续跑，确认前支持微调参数",
		SummaryEN:     "Persist checkpoint across restarts and allow parameter tweaks before resuming",
		Ports:         []string{"approved", "rejected"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (hitlApproveBlock) Validate(_ map[string]any) error { return nil }

func (hitlApproveBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	// Eino engine intercepts hitl.approve via StatefulInterrupt before calling Execute on resume.
	outPort := "approved"
	status := "pass"
	if !ec.Approved {
		outPort = "rejected"
		status = "fail"
	}
	tweaks := ec.TweakParams
	if tweaks == nil {
		tweaks = map[string]any{}
	}
	return StepOutput{
		Status:     status,
		OutPort:    outPort,
		Output:     map[string]any{"approved": ec.Approved, "tweaks": scrubAny(deps, tweaks)},
		Logs:       scrub(deps, fmt.Sprintf("hitl.approve resolved approved=%v tweaks=%d", ec.Approved, len(tweaks))),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

// ============================================================
// 11. ai.step — Controlled AI Analysis & Tuning Step
// ============================================================

type aiStepBlock struct{}

func (aiStepBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"promptTemplate":    "请结合上游步骤结果分析异常原因并给出清晰建议。",
		"providerId":        "",
		"modelId":           "",
		"jsonSchemaHint":    "",
		"allowedTools":      []string{},
		"maxToolSteps":      3,
		"maxLoopIterations": 2,
	}
	return BlockMeta{
		Type:          "ai.step",
		Code:          "AI-STEP",
		Category:      "ai",
		Target:        "ai",
		RiskBadge:     "ai",
		TitleZH:       "AI 智能分析与调优",
		TitleEN:       "Controlled AI Step",
		SummaryZH:     "结合上下文诊断异常或生成调优补丁，受限于最大步数与只读工具集",
		SummaryEN:     "Diagnose issues or suggest tuning patches within bounded steps and read-only tools",
		Ports:         []string{"out"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (aiStepBlock) Validate(_ map[string]any) error { return nil }

func (aiStepBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	params, err := resolveParams(ec, deps)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "out", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	if deps == nil || deps.Agent() == nil {
		return StepOutput{Status: "error", OutPort: "out", Error: "agent manager unavailable", ZeroWrite: true}, nil
	}
	prompt := strParam(params, "promptTemplate", "请结合上游步骤结果分析异常原因并给出清晰建议。")
	providerID := strParam(params, "providerId", ec.ProviderID)
	modelID := strParam(params, "modelId", ec.ModelID)
	jsonHint := strParam(params, "jsonSchemaHint", "")
	allowedTools := strSliceParam(params, "allowedTools")
	maxSteps := intParam(params, "maxToolSteps", 3)

	res, err := deps.Agent().RunWorkflowAIStep(ctx, agent.WorkflowAIStepRequest{
		WorkflowID:     ec.WorkflowID,
		WorkflowName:   ec.WorkflowName,
		RunID:          ec.RunID,
		NodeID:         ec.NodeID,
		Prompt:         prompt,
		ProviderID:     providerID,
		ModelID:        modelID,
		JSONSchemaHint: jsonHint,
		AllowedTools:   allowedTools,
		MaxToolSteps:   maxSteps,
		ContextData: map[string]any{
			"inputs": ec.Inputs,
			"steps":  ec.UpstreamOutputs,
		},
	})
	if err != nil {
		return StepOutput{Status: "error", OutPort: "out", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}

	out := map[string]any{
		"text":           res.Text,
		"summary":        res.Summary,
		"modelId":        res.ModelID,
		"providerId":     res.ProviderID,
		"toolStepsUsed":  res.ToolStepsUsed,
		"json":           res.JSON,
		"suggestedPatch": res.SuggestedPatch,
	}

	// Wave 25: parse structured decision ("continue" | "stop_early") + extractedParams + stopOnFalse support
	decision, aiSummary, extractedParams := parseAIDecisionResult(res.JSON, res.Text)
	if aiSummary != "" && strings.TrimSpace(res.Summary) == "" {
		out["summary"] = aiSummary
	}
	out["decision"] = decision
	if len(extractedParams) > 0 {
		out["extractedParams"] = scrubAny(deps, extractedParams)
	}
	stopOnFalse := boolParam(params, "stopOnFalse", false)
	stopEarly := stopOnFalse && decision == "stop_early"
	out["stopEarly"] = stopEarly

	outPort := "out"
	if stopEarly {
		outPort = "stop_early"
	}
	return StepOutput{
		Status:     "pass",
		OutPort:    outPort,
		Output:     out,
		Logs:       scrub(deps, fmt.Sprintf("ai.step model=%s tools=%d decision=%s stopEarly=%v summary=%s", res.ModelID, res.ToolStepsUsed, decision, stopEarly, out["summary"])),
		ZeroWrite:  true,
		ZeroTokens: false,
	}, nil
}

func parseAIDecisionResult(parsedJSON any, rawText string) (decision, summary string, extracted map[string]any) {
	decision = "continue"
	var obj map[string]any
	if m, ok := parsedJSON.(map[string]any); ok {
		obj = m
	} else if trimmed := strings.TrimSpace(rawText); trimmed != "" {
		if start := strings.IndexByte(trimmed, '{'); start >= 0 {
			if end := strings.LastIndexByte(trimmed, '}'); end > start {
				var tmp map[string]any
				if json.Unmarshal([]byte(trimmed[start:end+1]), &tmp) == nil {
					obj = tmp
				}
			}
		}
	}
	if obj != nil {
		if d, ok := obj["decision"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(d)) {
			case "stop_early", "stop", "halt", "abort", "false", "no":
				decision = "stop_early"
			case "continue", "proceed", "pass", "true", "yes":
				decision = "continue"
			}
		} else if cont, ok := obj["shouldContinue"].(bool); ok && !cont {
			decision = "stop_early"
		} else if cont, ok := obj["continue"].(bool); ok && !cont {
			decision = "stop_early"
		} else if stop, ok := obj["stopEarly"].(bool); ok && stop {
			decision = "stop_early"
		}
		if s, ok := obj["summary"].(string); ok {
			summary = strings.TrimSpace(s)
		}
		if ep, ok := obj["extractedParams"].(map[string]any); ok {
			extracted = ep
		}
	}
	return decision, summary, extracted
}

// ============================================================
// 12. output.artifact — Structured Delivery Artifacts Builder
// ============================================================

type outputArtifactBlock struct{}

func (outputArtifactBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"artifacts": []map[string]any{
			{
				"kind":          "url_copy",
				"title":         "交付链接",
				"subtitle":      "",
				"valueTemplate": "",
			},
		},
	}
	return BlockMeta{
		Type:          "output.artifact",
		Code:          "OUT-ART",
		Category:      "output",
		Target:        "memory",
		RiskBadge:     "output",
		TitleZH:       "交付产物输出",
		TitleEN:       "Delivery Artifacts",
		SummaryZH:     "生成可一键复制的链接、离线二维码、多机指标对比表或文本文件",
		SummaryEN:     "Emit copyable URLs, offline QR codes, multi-host metrics tables, or text files",
		Ports:         []string{},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (outputArtifactBlock) Validate(_ map[string]any) error { return nil }

func (outputArtifactBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	// Note: ec.Params may have interpolated strings already, OR we can resolve rowsExpr against ec.Vars.
	rawSpecs, _ := ec.Params["artifacts"]
	b, _ := json.Marshal(rawSpecs)
	var specs []struct {
		ID            string   `json:"id"`
		Kind          string   `json:"kind"`
		Title         string   `json:"title"`
		Subtitle      string   `json:"subtitle"`
		ValueTemplate string   `json:"valueTemplate"`
		Columns       []string `json:"columns"`
		RowsExpr      string   `json:"rowsExpr"`
		Filename      string   `json:"filename"`
	}
	_ = json.Unmarshal(b, &specs)

	baseTime := time.Now().UTC()
	artifacts := make([]map[string]any, 0, len(specs))
	for idx, sp := range specs {
		now := baseTime.Add(time.Duration(idx) * time.Millisecond).Format(time.RFC3339Nano)
		kind := strings.TrimSpace(sp.Kind)
		if kind == "" {
			kind = "url_copy"
		}
		aid := strings.TrimSpace(sp.ID)
		if aid == "" {
			aid = "wfa_" + uuid.NewString()[:12]
		}
		val := sp.ValueTemplate
		if deps != nil && !ec.ParamsInterpolated && strings.Contains(val, "{{") {
			if rendered, err := deps.InterpolateString(val, ec.Vars); err == nil {
				val = rendered
			}
		}
		var rows []map[string]any
		if strings.TrimSpace(sp.RowsExpr) != "" {
			rows = normalizeRows(resolveRowsCandidate(sp.RowsExpr, ec.Vars))
		}
		cols := append([]string(nil), sp.Columns...)
		if len(cols) == 0 && len(rows) > 0 {
			for k := range rows[0] {
				cols = append(cols, k)
			}
		}
		item := map[string]any{
			"id":        aid,
			"runId":     ec.RunID,
			"kind":      kind,
			"title":     scrub(deps, sp.Title),
			"subtitle":  scrub(deps, sp.Subtitle),
			"value":     scrub(deps, val),
			"columns":   cols,
			"rows":      scrubAny(deps, rows),
			"filename":  scrub(deps, sp.Filename),
			"nodeId":    ec.NodeID,
			"createdAt": now,
		}
		artifacts = append(artifacts, item)
	}

	return StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     map[string]any{"artifacts": artifacts},
		Logs:       fmt.Sprintf("output.artifact emitted %d artifact(s)", len(artifacts)),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

func resolveRowsCandidate(expr string, vars map[string]any) any {
	clean := strings.TrimSpace(expr)
	clean = strings.TrimPrefix(clean, "{{")
	clean = strings.TrimSuffix(clean, "}}")
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return nil
	}
	if v := ExtractJSONPath(vars, clean); v != nil {
		return v
	}
	// If already interpolated JSON array string
	var parsed any
	if json.Unmarshal([]byte(expr), &parsed) == nil {
		return parsed
	}
	return nil
}

func normalizeRows(v any) []map[string]any {
	if v == nil {
		return nil
	}
	switch arr := v.(type) {
	case []map[string]any:
		return arr
	case []any:
		out := make([]map[string]any, 0, len(arr))
		for _, it := range arr {
			if mp, ok := it.(map[string]any); ok {
				out = append(out, mp)
			}
		}
		return out
	default:
		return nil
	}
}
