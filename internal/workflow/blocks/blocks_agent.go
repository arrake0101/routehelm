package blocks

import (
	"context"
	"fmt"
	"strings"

	"routehelm/internal/agent"
)

func (r *Registry) registerAgent() {
	r.register(agentLogAnalyzeBlock{})
	r.register(agentStructuredExtractBlock{})
	r.register(agentRescueHITLBlock{})
}

// AI1: agent.log_analyze
type agentLogAnalyzeBlock struct{}

func (agentLogAnalyzeBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "agent.log_analyze",
		Code:      "AI1",
		Category:  "agent",
		RiskBadge: "ai",
		TitleZH:   "AI 日志分析与摘要",
		TitleEN:   "AI Log Analysis & Summary",
		SummaryZH: "调用低成本巡检模型分析脱敏日志，写入「定时日志报告」或「异常自动诊断」会话",
		SummaryEN: "Summarize redacted logs with Patrol model into categorized AI sessions",
		Ports:     []string{"pass", "error"},
		ZeroWrite: true,
		Fields: []BlockParamField{
			{Key: "providerId", LabelZH: "指定服务商（可选）", LabelEN: "Provider Override (Optional)", Kind: "text"},
			{Key: "modelId", LabelZH: "指定模型（可选）", LabelEN: "Model Override (Optional)", Kind: "text"},
		},
	}
}
func (agentLogAnalyzeBlock) Validate(_ map[string]any) error { return nil }
func (agentLogAnalyzeBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	if deps.Agent() == nil {
		return StepOutput{Status: "error", OutPort: "error", Error: "agent manager unavailable", ZeroWrite: true}, nil
	}
	logsText := strParam(ec.Params, "logsText", "")
	if logsText == "" {
		if lMap, ok := ec.Vars["日志"].(map[string]any); ok {
			logsText, _ = lMap["logsText"].(string)
		}
	}
	providerID := strParam(ec.Params, "providerId", ec.ProviderID)
	modelID := strParam(ec.Params, "modelId", ec.ModelID)

	res, err := deps.Agent().AnalyzeWorkflowLogs(
		ctx,
		[]string{ec.Host.ID},
		ec.WorkflowID,
		ec.RunID,
		ec.NodeID,
		providerID,
		modelID,
		logsText,
	)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"sessionId": res.SessionID,
			"severity":  res.Severity,
			"summary":   res.Summary,
			"modelId":   res.ModelID,
		},
		Logs: scrub(deps, fmt.Sprintf("agent.log_analyze session=%s severity=%s model=%s", res.SessionID, res.Severity, res.ModelID)),
	}, nil
}

// AI2: agent.structured_extract
type agentStructuredExtractBlock struct{}

func (agentStructuredExtractBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "agent.structured_extract",
		Code:      "AI2",
		Category:  "agent",
		RiskBadge: "ai",
		TitleZH:   "AI 结构化文本提取",
		TitleEN:   "AI Structured JSON Extract",
		SummaryZH: "从非结构化文本或邮件提取结构化 JSON 字段",
		SummaryEN: "Extract structured JSON fields from unstructured text using AI",
		Ports:     []string{"pass", "error"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"schemaHint": "{host, port, username, region, summary}",
		},
		Fields: []BlockParamField{
			{Key: "rawText", LabelZH: "待提取文本", LabelEN: "Input Text", Kind: "textarea"},
			{Key: "schemaHint", LabelZH: "目标 JSON 结构提示", LabelEN: "Schema Hint", Kind: "text"},
		},
	}
}
func (agentStructuredExtractBlock) Validate(_ map[string]any) error { return nil }
func (agentStructuredExtractBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	if deps.Agent() == nil {
		return StepOutput{Status: "error", OutPort: "error", Error: "agent manager unavailable", ZeroWrite: true}, nil
	}
	rawText := strParam(ec.Params, "rawText", "")
	if rawText == "" && ec.TriggerPayload != nil {
		rawText, _ = ec.TriggerPayload["rawText"].(string)
	}
	schemaHint := strParam(ec.Params, "schemaHint", "{host, port, username, summary}")
	providerID := strParam(ec.Params, "providerId", ec.ProviderID)
	modelID := strParam(ec.Params, "modelId", ec.ModelID)

	extracted, err := deps.Agent().ExtractStructuredJSON(ctx, providerID, modelID, rawText, schemaHint)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"extracted": extracted,
		},
		Logs: scrub(deps, fmt.Sprintf("agent.structured_extract keys=%d", len(extracted))),
	}, nil
}

// AI3 (+1 sub-variant): agent.rescue_hitl
type agentRescueHITLBlock struct{}

func (agentRescueHITLBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:         "agent.rescue_hitl",
		Code:         "AI3",
		Category:     "agent",
		RiskBadge:    "ai",
		TitleZH:      "人工介入修复（断点续跑）",
		TitleEN:      "Assisted Recovery (Approval Breakpoint)",
		SummaryZH:    "由异常出口触发，生成修复确认卡并在批准后从断点继续运行下游步骤",
		SummaryEN:    "Pause on error exit, open assisted repair approval card & resume on approval",
		IsSubVariant: true,
		VariantOf:    "agent.log_analyze",
		Ports:        []string{"pass", "fail"},
		ZeroWrite:    true,
		DefaultParams: map[string]any{
			"proposedCommand": "systemctl restart sing-box",
		},
		Fields: []BlockParamField{
			{Key: "proposedCommand", LabelZH: "建议修复命令", LabelEN: "Proposed Remediation Command", Kind: "text"},
		},
	}
}
func (agentRescueHITLBlock) Validate(_ map[string]any) error { return nil }
func (agentRescueHITLBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	if ec.IsResumed {
		return StepOutput{
			Status:    "pass",
			OutPort:   "pass",
			ZeroWrite: true,
			Output: map[string]any{
				"resumed":        true,
				"remediationCmd": ec.RemediationCmd,
			},
			Logs: scrub(deps, fmt.Sprintf("agent.rescue_hitl resumed host=%s cmd=%q", ec.Host.ID, ec.RemediationCmd)),
		}, nil
	}
	if deps.Agent() == nil {
		return StepOutput{Status: "error", OutPort: "error", Error: "agent manager unavailable", ZeroWrite: true}, nil
	}

	proposedCmd := strParam(ec.Params, "proposedCommand", "")
	errSummary := "Upstream node failed"
	for _, out := range ec.UpstreamOutputs {
		if p, ok := out["proposedFixCmd"].(string); ok && strings.TrimSpace(p) != "" && proposedCmd == "" {
			proposedCmd = p
		}
		if e, ok := out["reason"].(string); ok && strings.TrimSpace(e) != "" {
			errSummary = e
		}
	}
	if strings.TrimSpace(proposedCmd) == "" {
		proposedCmd = "systemctl restart sing-box"
	}

	st, err := deps.Agent().CreateWorkflowRescueHITL(ctx, agent.WorkflowRescueRequest{
		WorkflowID:      ec.WorkflowID,
		WorkflowName:    ec.WorkflowName,
		WorkflowRunID:   ec.RunID,
		WorkflowNodeID:  ec.NodeID,
		HostID:          ec.Host.ID,
		HostName:        ec.Host.Name,
		ProposedCommand: proposedCmd,
		ErrorSummary:    errSummary,
	})
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	return StepOutput{
		Status:        "waiting_hitl",
		OutPort:       "",
		PendingHITLID: st.ApprovalID,
		ZeroWrite:     true,
		Output: map[string]any{
			"approvalId":      st.ApprovalID,
			"sessionId":       st.SessionID,
			"proposedCommand": st.Command,
		},
		Logs: scrub(deps, fmt.Sprintf("agent.rescue_hitl paused run=%s host=%s approvalId=%s", ec.RunID, ec.Host.ID, st.ApprovalID)),
	}, nil
}
