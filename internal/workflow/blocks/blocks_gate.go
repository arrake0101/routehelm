package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"routehelm/internal/probe"
)

func (r *Registry) registerGate() {
	r.register(gateIfSwitchBlock{})
	r.register(gateCircuitBreakerBlock{})
	r.register(gateRulePrefilterBlock{})
	r.register(gateManualGateBlock{})
}

// G1: gate.if_switch
type gateIfSwitchBlock struct{}

func (gateIfSwitchBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "gate.if_switch",
		Code:      "G1",
		Category:  "gate",
		RiskBadge: "gate",
		TitleZH:   "IF / Switch 条件分支",
		TitleEN:   "IF / Switch Condition",
		SummaryZH: "解析 {{ }} 上游表达式并路由至 Pass 或 Fail 分支",
		SummaryEN: "Evaluate {{ }} condition expression to pass/fail port",
		Ports:     []string{"pass", "fail"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"expression": "{{ 画像.virt != 'openvz' }}",
		},
		Fields: []BlockParamField{
			{Key: "expression", LabelZH: "条件表达式", LabelEN: "Condition Expression", Kind: "expr", Placeholder: "{{ inspect_02.fraud_score <= 45 }}"},
		},
	}
}
func (gateIfSwitchBlock) Validate(_ map[string]any) error { return nil }
func (gateIfSwitchBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	expr := strParam(ec.Params, "expression", "true")
	matched, err := deps.EvalBool(expr, ec.Vars)
	if err != nil {
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Error:     err.Error(),
			ZeroWrite: true,
		}, nil
	}
	port := "fail"
	if matched {
		port = "pass"
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   port,
		ZeroWrite: true,
		Output: map[string]any{
			"expression": expr,
			"matched":    matched,
			"branch":     port,
		},
		Logs: fmt.Sprintf("gate.if_switch expr=%q matched=%v -> %s", expr, matched, port),
	}, nil
}

// G2: gate.circuit_breaker
type gateCircuitBreakerBlock struct{}

func (gateCircuitBreakerBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "gate.circuit_breaker",
		Code:      "G2",
		Category:  "gate",
		RiskBadge: "gate",
		TitleZH:   "硬熔断红线门控",
		TitleEN:   "Hard Circuit-Breaker Gate",
		SummaryZH: "欺诈分/丢包/延迟或解锁不达标时零写入终止并生成双语退款证据",
		SummaryEN: "Zero-write abort + bilingual refund ticket when thresholds fail",
		Ports:     []string{"pass", "fail"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"maxFraudScore": 45,
			"maxLossPct":    2.0,
			"maxRttMs":      120,
			"skipDirectRtt": false,
			"requireUnlock": []string{},
		},
		Fields: []BlockParamField{
			{Key: "maxFraudScore", LabelZH: "最大 IP 欺诈分", LabelEN: "Max Fraud Score", Kind: "number"},
			{Key: "maxLossPct", LabelZH: "最大丢包率 (%)", LabelEN: "Max Loss (%)", Kind: "number"},
			{Key: "maxRttMs", LabelZH: "最大直连延迟 (ms)", LabelEN: "Max Direct RTT (ms)", Kind: "number"},
			{Key: "skipDirectRtt", LabelZH: "跳过直连延迟校验（落地机）", LabelEN: "Skip Direct RTT (Landing)", Kind: "boolean"},
			{Key: "requireUnlock", LabelZH: "必选解锁服务", LabelEN: "Required Unlocks", Kind: "text", Placeholder: "ChatGPT,Netflix"},
			{Key: "expression", LabelZH: "附加表达式（可选）", LabelEN: "Extra Expression", Kind: "expr"},
		},
	}
}
func (gateCircuitBreakerBlock) Validate(_ map[string]any) error { return nil }
func (gateCircuitBreakerBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	maxFraud := intParam(ec.Params, "maxFraudScore", 45)
	maxLoss := floatParam(ec.Params, "maxLossPct", 2.0)
	maxRTT := intParam(ec.Params, "maxRttMs", 120)
	skipDirectRTT := boolParam(ec.Params, "skipDirectRtt", false)
	reqUnlocks := strSliceParam(ec.Params, "requireUnlock")
	extraExpr := strings.TrimSpace(strParam(ec.Params, "expression", ""))

	var reasons []string

	// Pull latest metrics from upstream inspect blocks or host snapshot
	fraudScore := -1
	if fMap, ok := ec.Vars["欺诈"].(map[string]any); ok {
		fraudScore = intParam(fMap, "fraudScore", -1)
	}
	avgRTT := ec.Host.LastRTTMs
	lossPct := 0.0
	if rttMap, ok := ec.Vars["延迟"].(map[string]any); ok {
		avgRTT = intParam(rttMap, "avgRttMs", avgRTT)
		lossPct = floatParam(rttMap, "lossPct", 0)
	}
	unlockMap := map[string]string{}
	if uMap, ok := ec.Vars["解锁"].(map[string]any); ok {
		if nested, ok2 := uMap["unlock"].(map[string]string); ok2 {
			unlockMap = nested
		} else if nestedAny, ok2 := uMap["unlock"].(map[string]any); ok2 {
			for k, v := range nestedAny {
				unlockMap[k] = fmt.Sprintf("%v", v)
			}
		}
	}

	if fraudScore >= 0 && maxFraud > 0 && fraudScore > maxFraud {
		reasons = append(reasons, fmt.Sprintf("fraud_score=%d > %d", fraudScore, maxFraud))
	}
	if !skipDirectRTT {
		if avgRTT > 0 && maxRTT > 0 && avgRTT > maxRTT {
			reasons = append(reasons, fmt.Sprintf("rtt=%dms > %dms", avgRTT, maxRTT))
		}
		if maxLoss >= 0 && lossPct > maxLoss {
			reasons = append(reasons, fmt.Sprintf("loss=%.1f%% > %.1f%%", lossPct, maxLoss))
		}
	}
	for _, svc := range reqUnlocks {
		st := strings.ToLower(unlockMap[svc])
		if st == "" || strings.Contains(st, "blocked") || strings.Contains(st, "unknown") {
			reasons = append(reasons, fmt.Sprintf("unlock_%s=%q", svc, unlockMap[svc]))
		}
	}
	if extraExpr != "" {
		ok, err := deps.EvalBool(extraExpr, ec.Vars)
		if err != nil {
			return StepOutput{Status: "error", OutPort: "error", Error: err.Error(), ZeroWrite: true}, nil
		}
		if !ok {
			reasons = append(reasons, "expression_failed: "+extraExpr)
		}
	}

	if len(reasons) == 0 {
		return StepOutput{
			Status:    "pass",
			OutPort:   "pass",
			ZeroWrite: true,
			Output: map[string]any{
				"tripped":       false,
				"fraudScore":    fraudScore,
				"avgRttMs":      avgRTT,
				"lossPct":       lossPct,
				"skipDirectRtt": skipDirectRTT,
			},
			Logs: fmt.Sprintf("gate.circuit_breaker PASS host=%s fraud=%d rtt=%dms loss=%.1f%%", ec.Host.ID, fraudScore, avgRTT, lossPct),
		}, nil
	}

	// Hard circuit-breaker tripped! Verify zero-write and generate bilingual refund evidence.
	mutated, _ := deps.Store().HasHostMutated(ctx, ec.Host.ID)
	hostForEvidence := ec.Host
	// Enrich snapshot with live run outputs so ticket includes exact observed metrics
	var snap probe.ProbeSnapshot
	_ = json.Unmarshal([]byte(hostForEvidence.ProbeJSON), &snap)
	if fMap, ok := ec.Vars["画像"].(map[string]any); ok {
		if fObj, ok2 := fMap["facts"].(probe.HostFacts); ok2 {
			snap.Facts = fObj
		}
	}
	if avgRTT > 0 {
		snap.Network.AvgRTTMs = avgRTT
		snap.Network.LossPct = lossPct
		snap.Network.Samples = 8
		snap.Network.Reachable = true
	}
	if fraudScore >= 0 {
		snap.Fraud.Score = fraudScore
		if fraudScore > 70 {
			snap.Fraud.RiskLevel = "high"
		} else if fraudScore >= 30 {
			snap.Fraud.RiskLevel = "medium"
		} else {
			snap.Fraud.RiskLevel = "low"
		}
	}
	if len(unlockMap) > 0 {
		snap.Unlock = nil
		for svc, val := range unlockMap {
			parts := strings.SplitN(val, ":", 2)
			u := probe.UnlockStatus{Service: svc, Status: parts[0]}
			if len(parts) == 2 {
				u.Region = parts[1]
			}
			snap.Unlock = append(snap.Unlock, u)
		}
	}
	if b, err := json.Marshal(snap); err == nil {
		hostForEvidence.ProbeJSON = string(b)
	}

	exportLocale := deps.Config().Get().Export.RefundTicketLocale
	reasonText := strings.Join(reasons, "; ")
	ev := probe.BuildRefundEvidence(hostForEvidence, mutated, exportLocale, reasonText, deps.I18n(), deps.Vault())

	return StepOutput{
		Status:         "circuit_broken",
		OutPort:        "fail",
		ZeroWrite:      !mutated,
		RefundEvidence: &ev,
		Output: map[string]any{
			"tripped":        true,
			"reasons":        reasons,
			"zeroWrite":      !mutated,
			"refundEvidence": ev,
		},
		Logs: scrub(deps, fmt.Sprintf("gate.circuit_breaker TRIPPED host=%s zeroWrite=%v locale=%s reasons=%s", ec.Host.ID, !mutated, ev.Locale, reasonText)),
	}, nil
}

// G3: gate.rule_prefilter
type gateRulePrefilterBlock struct{}

func (gateRulePrefilterBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "gate.rule_prefilter",
		Code:      "G3",
		Category:  "gate",
		RiskBadge: "gate",
		TitleZH:   "规则预过滤（0 Token）",
		TitleEN:   "Rule Prefilter (0-Token)",
		SummaryZH: "正则/关键词预检日志，无异常直接 0 Token 静默结束",
		SummaryEN: "Regex prefilter: silent 0-Token exit when clean",
		Ports:     []string{"pass", "clean"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"pattern": "(?i)(error|fatal|panic|timeout|refused)",
		},
		Fields: []BlockParamField{
			{Key: "pattern", LabelZH: "异常匹配正则", LabelEN: "Anomaly Regex Pattern", Kind: "text"},
		},
	}
}
func (gateRulePrefilterBlock) Validate(_ map[string]any) error { return nil }
func (gateRulePrefilterBlock) Execute(_ context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	pattern := strParam(ec.Params, "pattern", `(?i)(error|fatal|panic|timeout|refused)`)
	re, err := regexp.Compile(pattern)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: err.Error(), ZeroWrite: true}, nil
	}
	logsText := strParam(ec.Params, "text", "")
	if logsText == "" {
		if lMap, ok := ec.Vars["日志"].(map[string]any); ok {
			logsText, _ = lMap["logsText"].(string)
		}
	}
	logsText = scrub(deps, logsText)
	matches := re.FindAllString(logsText, 10)
	if len(matches) == 0 {
		return StepOutput{
			Status:     "pass",
			OutPort:    "clean",
			ZeroWrite:  true,
			ZeroTokens: true,
			Output: map[string]any{
				"clean":      true,
				"zeroTokens": true,
				"matches":    []string{},
			},
			Logs: fmt.Sprintf("gate.rule_prefilter host=%s clean=true zero_tokens=true", ec.Host.ID),
		}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"clean":      false,
			"zeroTokens": false,
			"matches":    matches,
			"logsText":   logsText,
		},
		Logs: scrub(deps, fmt.Sprintf("gate.rule_prefilter host=%s anomalies=%d -> pass to AI", ec.Host.ID, len(matches))),
	}, nil
}

// G4 (+1 sub-variant): gate.manual_gate
type gateManualGateBlock struct{}

func (gateManualGateBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:         "gate.manual_gate",
		Code:         "G4",
		Category:     "gate",
		RiskBadge:    "gate",
		TitleZH:      "人工停靠确认门（Manual Gate）",
		TitleEN:      "Manual Approval Gate",
		SummaryZH:    "暂停流程等待操作员人工放行或驳回",
		SummaryEN:    "Pause workflow execution for manual operator approval",
		IsSubVariant: true,
		VariantOf:    "gate.if_switch",
		Ports:        []string{"pass", "fail"},
		ZeroWrite:    true,
		DefaultParams: map[string]any{
			"prompt": "Confirm proceeding with downstream actions",
		},
		Fields: []BlockParamField{
			{Key: "prompt", LabelZH: "停靠确认提示语", LabelEN: "Approval Prompt", Kind: "text"},
		},
	}
}
func (gateManualGateBlock) Validate(_ map[string]any) error { return nil }
func (gateManualGateBlock) Execute(_ context.Context, ec ExecContext, _ RuntimeDeps) (StepOutput, error) {
	if !ec.IsResumed {
		return StepOutput{
			Status:    "waiting_gate",
			OutPort:   "",
			ZeroWrite: true,
			Output: map[string]any{
				"waitingGate": true,
				"prompt":      strParam(ec.Params, "prompt", "Confirm proceeding"),
			},
			Logs: fmt.Sprintf("gate.manual_gate paused host=%s node=%s", ec.Host.ID, ec.NodeID),
		}, nil
	}
	opt := strings.TrimSpace(ec.ManualOption)
	if opt == "" {
		opt = "pass"
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   opt,
		ZeroWrite: true,
		Output: map[string]any{
			"resumed": true,
			"option":  opt,
		},
		Logs: fmt.Sprintf("gate.manual_gate resumed host=%s option=%s", ec.Host.ID, opt),
	}, nil
}
