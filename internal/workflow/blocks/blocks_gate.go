package blocks

import (
	"context"
	"fmt"
	"regexp"
	"strings"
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
		SummaryZH: "计算 {{ }} 上游条件表达式并路由至通过或拦截分支",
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
		TitleZH:   "风险阈值拦截",
		TitleEN:   "Risk Threshold Gate",
		SummaryZH: "当 IP 风险分、丢包、延迟或解锁未达标时自动终止后续配置",
		SummaryEN: "Abort before remote changes when risk, latency, loss, or unlock checks fail",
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
			{Key: "maxFraudScore", LabelZH: "最大 IP 风险分", LabelEN: "Max IP Risk Score", Kind: "number"},
			{Key: "maxLossPct", LabelZH: "最大丢包率 (%)", LabelEN: "Max Loss (%)", Kind: "number"},
			{Key: "maxRttMs", LabelZH: "最大直连延迟 (ms)", LabelEN: "Max Direct Latency (ms)", Kind: "number"},
			{Key: "skipDirectRtt", LabelZH: "跳过直连延迟校验（落地节点）", LabelEN: "Skip Direct Latency (Landing Node)", Kind: "boolean"},
			{Key: "requireUnlock", LabelZH: "必选解锁服务", LabelEN: "Required Unlocks", Kind: "text", Placeholder: "ChatGPT,Netflix"},
			{Key: "expression", LabelZH: "附加表达式（可选）", LabelEN: "Extra Expression (Optional)", Kind: "expr"},
		},
	}
}
func (gateCircuitBreakerBlock) Validate(_ map[string]any) error { return nil }
func hasParamKey(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
		return false
	}
	return true
}

func (gateCircuitBreakerBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	maxFraud := intParam(ec.Params, "maxFraudScore", 45)
	maxLoss := floatParam(ec.Params, "maxLossPct", 2.0)
	maxRTT := intParam(ec.Params, "maxRttMs", 120)
	skipDirectRTT := boolParam(ec.Params, "skipDirectRtt", false)
	reqUnlocks := strSliceParam(ec.Params, "requireUnlock")
	extraExpr := strings.TrimSpace(strParam(ec.Params, "expression", ""))

	// Determine which thresholds are active. If the node only supplies a custom expression
	// without numeric thresholds, honor only the expression + any explicitly set thresholds.
	expressionOnly := extraExpr != "" &&
		!hasParamKey(ec.Params, "maxFraudScore") &&
		!hasParamKey(ec.Params, "maxRttMs") &&
		!hasParamKey(ec.Params, "maxLossPct") &&
		len(reqUnlocks) == 0

	checkFraud := hasParamKey(ec.Params, "maxFraudScore") || !expressionOnly
	checkRTT := !skipDirectRTT && (hasParamKey(ec.Params, "maxRttMs") || (!expressionOnly && !hasParamKey(ec.Params, "skipDirectRtt")))
	checkLoss := !skipDirectRTT && (hasParamKey(ec.Params, "maxLossPct") || (!expressionOnly && !hasParamKey(ec.Params, "skipDirectRtt")))

	var reasons []string

	// Pull latest metrics from upstream inspect blocks or host snapshot, tracking explicit availability.
	fraudScore := -1
	hasFraud := false
	if fMap, ok := ec.Vars["欺诈"].(map[string]any); ok {
		fraudScore = intParam(fMap, "fraudScore", -1)
		if fraudScore >= 0 {
			hasFraud = true
		}
	}

	avgRTT := -1
	lossPct := -1.0
	hasRTT := false
	hasLoss := false
	reachable := true
	if rttMap, ok := ec.Vars["延迟"].(map[string]any); ok {
		reachable = boolParam(rttMap, "reachable", true)
		avgRTT = intParam(rttMap, "avgRttMs", -1)
		lossPct = floatParam(rttMap, "lossPct", -1)
		if reachable && avgRTT >= 0 {
			hasRTT = true
		}
		if reachable && lossPct >= 0 {
			hasLoss = true
		}
	} else if ec.Host.LastRTTMs >= 0 {
		avgRTT = ec.Host.LastRTTMs
		hasRTT = true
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

	// Fail-CLOSED: whenever a configured threshold (including strict 0) lacks a valid probed metric, TRIP!
	if checkFraud {
		if !hasFraud {
			reasons = append(reasons, "fraud_score=unavailable (fail-closed)")
		} else if maxFraud >= 0 && fraudScore > maxFraud {
			reasons = append(reasons, fmt.Sprintf("fraud_score=%d > %d", fraudScore, maxFraud))
		}
	}
	if !skipDirectRTT {
		if !reachable {
			reasons = append(reasons, "host_unreachable (fail-closed)")
		} else {
			if checkRTT {
				if !hasRTT {
					reasons = append(reasons, "rtt=unavailable (fail-closed)")
				} else if maxRTT >= 0 && avgRTT > maxRTT {
					reasons = append(reasons, fmt.Sprintf("rtt=%dms > %dms", avgRTT, maxRTT))
				}
			}
			if checkLoss {
				if !hasLoss {
					reasons = append(reasons, "loss=unavailable (fail-closed)")
				} else if maxLoss >= 0 && lossPct > maxLoss {
					reasons = append(reasons, fmt.Sprintf("loss=%.1f%% > %.1f%%", lossPct, maxLoss))
				}
			}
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
				"hasFraud":      hasFraud,
				"avgRttMs":      avgRTT,
				"hasRtt":        hasRTT,
				"lossPct":       lossPct,
				"hasLoss":       hasLoss,
				"reachable":     reachable,
				"skipDirectRtt": skipDirectRTT,
			},
			Logs: fmt.Sprintf("gate.circuit_breaker PASS host=%s fraud=%d rtt=%dms loss=%.1f%%", ec.Host.ID, fraudScore, avgRTT, lossPct),
		}, nil
	}

	// Hard circuit-breaker tripped! Stop host execution prior to configuration mutation.
	mutated, _ := deps.Store().HasHostMutated(ctx, ec.Host.ID)
	reasonText := strings.Join(reasons, "; ")

	return StepOutput{
		Status:    "circuit_broken",
		OutPort:   "fail",
		ZeroWrite: !mutated,
		Output: map[string]any{
			"tripped":   true,
			"reasons":   reasons,
			"zeroWrite": !mutated,
		},
		Logs: scrub(deps, fmt.Sprintf("gate.circuit_breaker TRIPPED host=%s zeroWrite=%v reasons=%s", ec.Host.ID, !mutated, reasonText)),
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
		TitleZH:   "规则预过滤（免模型调用）",
		TitleEN:   "Rule Prefilter (0-Token)",
		SummaryZH: "使用正则/关键词预检日志，无异常直接静默结束，不消耗模型额度",
		SummaryEN: "Regex prefilter: silent 0-Token exit when logs are clean",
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
		TitleZH:      "人工确认暂停门",
		TitleEN:      "Manual Approval Gate",
		SummaryZH:    "暂停流程等待人工确认放行或终止",
		SummaryEN:    "Pause workflow execution for manual approval",
		IsSubVariant: true,
		VariantOf:    "gate.if_switch",
		Ports:        []string{"pass", "fail"},
		ZeroWrite:    true,
		DefaultParams: map[string]any{
			"prompt": "Confirm proceeding with downstream actions",
		},
		Fields: []BlockParamField{
			{Key: "prompt", LabelZH: "人工确认提示语", LabelEN: "Approval Prompt", Kind: "text"},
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
