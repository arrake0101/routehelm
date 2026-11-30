package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"routehelm/internal/probe"
	"routehelm/internal/store"
)

func (r *Registry) registerTriggerAndScope() {
	r.register(triggerManualBlock{})
	r.register(triggerMerchantEmailBlock{})
	r.register(triggerCronBlock{})
	r.register(triggerThresholdAlertBlock{})
	r.register(targetHostFilterBlock{})
	r.register(targetMultihostStrategyBlock{})
	r.register(targetResultAggregatorBlock{})
}

// T1: trigger.manual
type triggerManualBlock struct{}

func (triggerManualBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "trigger.manual",
		Code:      "T1",
		Category:  "trigger",
		RiskBadge: "trigger",
		TitleZH:   "手动 / 选择主机触发",
		TitleEN:   "Manual / Select Hosts",
		SummaryZH: "绑定左侧主机列表或当前勾选的目标主机启动流程",
		SummaryEN: "Trigger workflow for selected target hosts",
		Ports:     []string{"pass"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"hostIds": []string{},
		},
		Fields: []BlockParamField{
			{Key: "hostIds", LabelZH: "绑定主机 ID（逗号分隔）", LabelEN: "Target Host IDs", Kind: "text", Placeholder: "jp-tokyo-01,sg-bgp-02"},
		},
	}
}
func (triggerManualBlock) Validate(_ map[string]any) error { return nil }
func (triggerManualBlock) Execute(_ context.Context, ec ExecContext, _ RuntimeDeps) (StepOutput, error) {
	ids := ec.AllHostIDs
	if len(ids) == 0 {
		ids = strSliceParam(ec.Params, "hostIds")
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"trigger":   "manual",
			"hostIds":   ids,
			"hostId":    ec.Host.ID,
			"hostName":  ec.Host.Name,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		},
		Logs: fmt.Sprintf("trigger.manual fired host=%s targets=%d", ec.Host.ID, len(ids)),
	}, nil
}

// T2: trigger.merchant_email
type triggerMerchantEmailBlock struct{}

func (triggerMerchantEmailBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "trigger.merchant_email",
		Code:      "T2",
		Category:  "trigger",
		RiskBadge: "trigger",
		TitleZH:   "服务商邮件导入触发",
		TitleEN:   "Provider Email Import Trigger",
		SummaryZH: "解析服务商开通邮件并自动脱敏生成加密凭据引用",
		SummaryEN: "Parse provider welcome email and redact secrets safely",
		Ports:     []string{"pass", "error"},
		ZeroWrite: true,
		Fields: []BlockParamField{
			{Key: "rawEmail", LabelZH: "服务商开通邮件文本", LabelEN: "Provider Welcome Email", Kind: "textarea"},
		},
	}
}
func (triggerMerchantEmailBlock) Validate(_ map[string]any) error { return nil }
func (triggerMerchantEmailBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	raw := strParam(ec.Params, "rawEmail", "")
	if raw == "" && ec.TriggerPayload != nil {
		raw, _ = ec.TriggerPayload["rawEmail"].(string)
	}
	parsed := probe.ParseMerchantEmail(raw)
	// Never expose plaintext password in output or logs
	hasPassword := parsed.Password != ""
	parsed.Password = ""
	if hasPassword {
		parsed.Password = "[REDACTED]"
	}
	out := map[string]any{
		"trigger":         "merchant_email",
		"host":            parsed.Host,
		"port":            parsed.Port,
		"username":        parsed.Username,
		"hasPassword":     hasPassword,
		"role":            parsed.Role,
		"tags":            parsed.Tags,
		"expireDate":      parsed.ExpireDate,
		"monthlyBwGb":     parsed.MonthlyBwGB,
		"networkMode":     parsed.NetworkMode,
		"portRange":       parsed.PortRange,
		"missing":         parsed.Missing,
		"valid":           parsed.Valid,
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output:    out,
		Logs:      scrub(deps, fmt.Sprintf("trigger.merchant_email parsed host=%s port=%d user=%s", parsed.Host, parsed.Port, parsed.Username)),
	}, nil
}

// T3: trigger.cron
type triggerCronBlock struct{}

func (triggerCronBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "trigger.cron",
		Code:      "T3",
		Category:  "trigger",
		RiskBadge: "trigger",
		TitleZH:   "定时触发",
		TitleEN:   "Scheduled Trigger",
		SummaryZH: "按 5 段 Cron 计划定时启动流程",
		SummaryEN: "Run workflow on a 5-field Cron schedule",
		Ports:     []string{"pass"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"cronExpr": "0 * * * *",
		},
		Fields: []BlockParamField{
			{Key: "cronExpr", LabelZH: "Cron 表达式", LabelEN: "Cron Expression", Kind: "text", Placeholder: "0 * * * *"},
		},
	}
}
func (triggerCronBlock) Validate(_ map[string]any) error { return nil }
func (triggerCronBlock) Execute(_ context.Context, ec ExecContext, _ RuntimeDeps) (StepOutput, error) {
	expr := strParam(ec.Params, "cronExpr", "0 * * * *")
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"trigger":  "cron",
			"cronExpr": expr,
			"firedAt":  time.Now().UTC().Format(time.RFC3339),
			"hostId":   ec.Host.ID,
		},
		Logs: fmt.Sprintf("trigger.cron fired expr=%q host=%s", expr, ec.Host.ID),
	}, nil
}

// T4: trigger.threshold_alert
type triggerThresholdAlertBlock struct{}

func (triggerThresholdAlertBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "trigger.threshold_alert",
		Code:      "T4",
		Category:  "trigger",
		RiskBadge: "trigger",
		TitleZH:   "探针 / 阈值告警触发",
		TitleEN:   "Probe / Threshold Alert Trigger",
		SummaryZH: "当延迟、丢包、CPU/内存或流量配额超过阈值时触发",
		SummaryEN: "Trigger when latency, loss, CPU/RAM, or quota exceeds threshold",
		Ports:     []string{"pass", "fail"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"maxRttMs":   200,
			"maxLossPct": 5.0,
			"maxCpuPct":  85.0,
			"maxBwPct":   90.0,
		},
		Fields: []BlockParamField{
			{Key: "maxRttMs", LabelZH: "最大延迟 (ms)", LabelEN: "Max Latency (ms)", Kind: "number"},
			{Key: "maxLossPct", LabelZH: "最大丢包率 (%)", LabelEN: "Max Loss (%)", Kind: "number"},
			{Key: "maxCpuPct", LabelZH: "最大 CPU (%)", LabelEN: "Max CPU (%)", Kind: "number"},
			{Key: "maxBwPct", LabelZH: "最大流量配额 (%)", LabelEN: "Max Bandwidth (%)", Kind: "number"},
		},
	}
}
func (triggerThresholdAlertBlock) Validate(_ map[string]any) error { return nil }
func (triggerThresholdAlertBlock) Execute(_ context.Context, ec ExecContext, _ RuntimeDeps) (StepOutput, error) {
	maxRTT := intParam(ec.Params, "maxRttMs", 200)
	maxLoss := floatParam(ec.Params, "maxLossPct", 5.0)
	maxCPU := floatParam(ec.Params, "maxCpuPct", 85.0)
	maxBW := floatParam(ec.Params, "maxBwPct", 90.0)

	var snap probe.ProbeSnapshot
	_ = json.Unmarshal([]byte(ec.Host.ProbeJSON), &snap)

	var reasons []string
	if ec.Host.LastRTTMs > 0 && ec.Host.LastRTTMs > maxRTT {
		reasons = append(reasons, fmt.Sprintf("rtt=%dms>%dms", ec.Host.LastRTTMs, maxRTT))
	}
	if snap.Network.LossPct > maxLoss {
		reasons = append(reasons, fmt.Sprintf("loss=%.1f%%>%.1f%%", snap.Network.LossPct, maxLoss))
	}
	if snap.Facts.CPUUsagePct > maxCPU {
		reasons = append(reasons, fmt.Sprintf("cpu=%.1f%%>%.1f%%", snap.Facts.CPUUsagePct, maxCPU))
	}
	if ec.Host.MonthlyBwGB > 0 {
		bwPct := (ec.Host.UsedBwGB / ec.Host.MonthlyBwGB) * 100
		if bwPct > maxBW {
			reasons = append(reasons, fmt.Sprintf("bw=%.1f%%>%.1f%%", bwPct, maxBW))
		}
	}
	if ec.TriggerPayload != nil {
		if force, ok := ec.TriggerPayload["forceAlert"].(bool); ok && force && len(reasons) == 0 {
			reasons = append(reasons, "threshold_alert_injected")
		}
	}

	triggered := len(reasons) > 0
	outPort := "fail"
	if triggered {
		outPort = "pass"
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   outPort,
		ZeroWrite: true,
		Output: map[string]any{
			"trigger":   "threshold_alert",
			"triggered": triggered,
			"reasons":   reasons,
			"hostId":    ec.Host.ID,
		},
		Logs: fmt.Sprintf("trigger.threshold_alert host=%s triggered=%v reasons=%v", ec.Host.ID, triggered, reasons),
	}, nil
}

// S1: target.host_filter
type targetHostFilterBlock struct{}

func (targetHostFilterBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "target.host_filter",
		Code:      "S1",
		Category:  "scope",
		RiskBadge: "scope",
		TitleZH:   "主机动态筛选器",
		TitleEN:   "Dynamic Host Filter",
		SummaryZH: "按标签、角色、在线状态或网络模式筛选目标主机",
		SummaryEN: "Filter target hosts by tag, role, status, or network mode",
		Ports:     []string{"pass"},
		ZeroWrite: true,
		Fields: []BlockParamField{
			{Key: "tag", LabelZH: "标签过滤", LabelEN: "Tag Filter", Kind: "text", Placeholder: "直连"},
			{Key: "role", LabelZH: "角色过滤", LabelEN: "Role Filter", Kind: "select", Options: []string{"", "direct", "relay", "landing", "general", "fixed_host"}},
			{Key: "networkMode", LabelZH: "网络模式", LabelEN: "Network Mode", Kind: "select", Options: []string{"", "public_ip", "nat", "ipv6_only"}},
			{Key: "status", LabelZH: "在线状态", LabelEN: "Host Status", Kind: "select", Options: []string{"", "online", "offline", "error", "unknown"}},
			{Key: "provider", LabelZH: "服务商过滤", LabelEN: "Provider Filter", Kind: "text", Placeholder: "Bandwagon"},
			{Key: "region", LabelZH: "地区过滤", LabelEN: "Region Filter", Kind: "text", Placeholder: "Tokyo"},
		},
	}
}
func (targetHostFilterBlock) Validate(_ map[string]any) error { return nil }

// MatchesHostFilter evaluates target.host_filter criteria (tag, role, networkMode, status, provider, region).
func MatchesHostFilter(h store.HostRecord, params map[string]any) bool {
	tagFilter := strings.TrimSpace(strParam(params, "tag", ""))
	roleFilter := strings.TrimSpace(strParam(params, "role", ""))
	netFilter := strings.TrimSpace(strParam(params, "networkMode", ""))
	statusFilter := strings.TrimSpace(strParam(params, "status", ""))
	providerFilter := strings.TrimSpace(strParam(params, "provider", ""))
	regionFilter := strings.TrimSpace(strParam(params, "region", ""))

	if roleFilter != "" && !strings.EqualFold(strings.TrimSpace(h.Role), roleFilter) {
		return false
	}
	if netFilter != "" && !strings.EqualFold(strings.TrimSpace(h.NetworkMode), netFilter) {
		return false
	}
	if statusFilter != "" && !strings.EqualFold(strings.TrimSpace(h.Status), statusFilter) {
		return false
	}
	if providerFilter != "" && !strings.Contains(strings.ToLower(strings.TrimSpace(h.Provider)), strings.ToLower(providerFilter)) {
		return false
	}
	if regionFilter != "" && !strings.Contains(strings.ToLower(strings.TrimSpace(h.Region)), strings.ToLower(regionFilter)) {
		return false
	}
	if tagFilter != "" {
		var tags []string
		_ = json.Unmarshal([]byte(h.TagsJSON), &tags)
		foundTag := false
		for _, tg := range tags {
			if strings.EqualFold(strings.TrimSpace(tg), tagFilter) {
				foundTag = true
				break
			}
		}
		if !foundTag {
			return false
		}
	}
	return true
}

func (targetHostFilterBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	tagFilter := strings.TrimSpace(strParam(ec.Params, "tag", ""))
	roleFilter := strings.TrimSpace(strParam(ec.Params, "role", ""))
	netFilter := strings.TrimSpace(strParam(ec.Params, "networkMode", ""))
	statusFilter := strings.TrimSpace(strParam(ec.Params, "status", ""))
	providerFilter := strings.TrimSpace(strParam(ec.Params, "provider", ""))
	regionFilter := strings.TrimSpace(strParam(ec.Params, "region", ""))

	hosts, err := deps.Store().ListHosts(ctx)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: err.Error(), ZeroWrite: true}, err
	}
	var matched []string
	currentMatched := false
	for _, h := range hosts {
		if !MatchesHostFilter(h, ec.Params) {
			continue
		}
		matched = append(matched, h.ID)
		if h.ID == ec.Host.ID {
			currentMatched = true
		}
	}
	// If current host does NOT match filter criteria, do NOT route to "pass" so downstream blocks never execute on excluded hosts!
	if !currentMatched && ec.Host.ID != "" {
		return StepOutput{
			Status:    "skipped",
			OutPort:   "excluded",
			ZeroWrite: true,
			Output: map[string]any{
				"hostIds":        matched,
				"count":          len(matched),
				"currentMatched": false,
				"excluded":       true,
				"tag":            tagFilter,
				"role":           roleFilter,
				"networkMode":    netFilter,
				"status":         statusFilter,
				"provider":       providerFilter,
				"region":         regionFilter,
			},
			Logs: fmt.Sprintf("target.host_filter EXCLUDED host=%s (matched=%d tag=%q role=%q status=%q provider=%q region=%q)",
				ec.Host.ID, len(matched), tagFilter, roleFilter, statusFilter, providerFilter, regionFilter),
		}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"hostIds":        matched,
			"count":          len(matched),
			"currentMatched": currentMatched,
			"tag":            tagFilter,
			"role":           roleFilter,
			"networkMode":    netFilter,
			"status":         statusFilter,
			"provider":       providerFilter,
			"region":         regionFilter,
		},
		Logs: fmt.Sprintf("target.host_filter matched=%d tag=%q role=%q status=%q current=%v", len(matched), tagFilter, roleFilter, statusFilter, currentMatched),
	}, nil
}

// S2: target.multihost_strategy
type targetMultihostStrategyBlock struct{}

func (targetMultihostStrategyBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "target.multihost_strategy",
		Code:      "S2",
		Category:  "scope",
		RiskBadge: "scope",
		TitleZH:   "多机执行策略",
		TitleEN:   "Multi-Host Rollout Strategy",
		SummaryZH: "设定并行、串行或先单机试跑及失败处理策略",
		SummaryEN: "Configure parallel, serial, or canary (1st host first) rollout & failure policy",
		Ports:     []string{"pass"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"mode":       "canary",
			"failPolicy": "stop_on_error",
		},
		Fields: []BlockParamField{
			{Key: "mode", LabelZH: "执行模式", LabelEN: "Execution Mode", Kind: "select", Options: []string{"canary", "serial", "parallel"}},
			{Key: "failPolicy", LabelZH: "失败策略", LabelEN: "Failure Policy", Kind: "select", Options: []string{"stop_on_error", "continue_on_error"}},
		},
	}
}
func (targetMultihostStrategyBlock) Validate(_ map[string]any) error { return nil }
func (targetMultihostStrategyBlock) Execute(_ context.Context, ec ExecContext, _ RuntimeDeps) (StepOutput, error) {
	mode := strParam(ec.Params, "mode", "canary")
	fp := strParam(ec.Params, "failPolicy", "stop_on_error")
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"mode":       mode,
			"failPolicy": fp,
			"hostCount":  len(ec.AllHostIDs),
		},
		Logs: fmt.Sprintf("target.multihost_strategy mode=%s failPolicy=%s hosts=%d", mode, fp, len(ec.AllHostIDs)),
	}, nil
}

// S3: target.result_aggregator
type targetResultAggregatorBlock struct{}

func (targetResultAggregatorBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "target.result_aggregator",
		Code:      "S3",
		Category:  "scope",
		RiskBadge: "scope",
		TitleZH:   "多机结果汇总",
		TitleEN:   "Multi-Host Result Aggregator",
		SummaryZH: "汇总各主机执行状态与耗时结果",
		SummaryEN: "Aggregate per-host execution outcomes and read-only status",
		Ports:     []string{"pass"},
		ZeroWrite: true,
	}
}
func (targetResultAggregatorBlock) Validate(_ map[string]any) error { return nil }
func (targetResultAggregatorBlock) Execute(_ context.Context, ec ExecContext, _ RuntimeDeps) (StepOutput, error) {
	completedSteps := len(ec.UpstreamOutputs)
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"hostId":         ec.Host.ID,
			"hostName":       ec.Host.Name,
			"allHostIds":     ec.AllHostIDs,
			"completedSteps": completedSteps,
			"aggregatedAt":   time.Now().UTC().Format(time.RFC3339),
		},
		Logs: fmt.Sprintf("target.result_aggregator host=%s upstream_steps=%d total_hosts=%d", ec.Host.ID, completedSteps, len(ec.AllHostIDs)),
	}, nil
}
