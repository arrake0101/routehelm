package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"routehelm/internal/probe"
	"routehelm/internal/ssh"
)

func (r *Registry) registerInspect() {
	r.register(inspectHostFactsBlock{})
	r.register(inspectRTTLossBlock{})
	r.register(inspectFraudUnlockBlock{})
	r.register(inspectReturnRouteBlock{})
	r.register(inspectSpeedtestCappedBlock{})
	r.register(inspectLogsPullBlock{})
}

// I1: inspect.hostfacts
type inspectHostFactsBlock struct{}

func (inspectHostFactsBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "inspect.hostfacts",
		Code:      "I1",
		Category:  "inspect",
		RiskBadge: "read-only",
		TitleZH:   "SSH 连通与 HostFacts 画像",
		TitleEN:   "SSH & HostFacts Probe",
		SummaryZH: "只读采集 OS、内核、虚拟化、CPU/内存/流量与 NAT 端口段",
		SummaryEN: "Read-only SSH inspection of OS, virt, CPU/RAM, BBR & NAT range",
		Ports:     []string{"pass", "error"},
		ZeroWrite: true,
	}
}
func (inspectHostFactsBlock) Validate(_ map[string]any) error { return nil }
func (inspectHostFactsBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	client, _, err := deps.SSH().GetOrDialClient(ctx, ec.Host.ID)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	facts, err := probe.CollectHostFacts(ctx, client)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	if facts.MonthlyBwGB == 0 {
		facts.MonthlyBwGB = ec.Host.MonthlyBwGB
	}
	if facts.UsedBwGB == 0 {
		facts.UsedBwGB = ec.Host.UsedBwGB
	}
	if facts.PortRange == "" && ec.Host.PortRange != "" {
		facts.PortRange = ec.Host.PortRange
		facts.NetworkMode = ec.Host.NetworkMode
	}
	if factsBytes, jerr := json.Marshal(facts); jerr == nil {
		_ = deps.Store().UpdateHostProbe(ctx, ec.Host.ID, "online", ec.Host.LastRTTMs, string(factsBytes), "{}", facts.UsedBwGB)
	}
	out := map[string]any{
		"os":           facts.OS,
		"kernel":       facts.Kernel,
		"arch":         facts.Arch,
		"virt":         facts.Virt,
		"privilegeCmd": facts.PrivilegeCmd,
		"cpuCores":     facts.CPUCores,
		"cpuUsagePct":  facts.CPUUsagePct,
		"ramUsedMb":    facts.RAMUsedMB,
		"ramTotalMb":   facts.RAMTotalMB,
		"bbrStatus":    facts.BBRStatus,
		"publicIp":     facts.PublicIP,
		"usedBwGb":     facts.UsedBwGB,
		"monthlyBwGb":  facts.MonthlyBwGB,
		"networkMode":  facts.NetworkMode,
		"portRange":    facts.PortRange,
		"facts":        facts,
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output:    out,
		Logs:      scrub(deps, fmt.Sprintf("inspect.hostfacts host=%s os=%q virt=%s priv=%s bbr=%q nat=%q", ec.Host.ID, facts.OS, facts.Virt, facts.PrivilegeCmd, facts.BBRStatus, facts.PortRange)),
	}, nil
}

// I2: inspect.rtt_loss
type inspectRTTLossBlock struct{}

func (inspectRTTLossBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "inspect.rtt_loss",
		Code:      "I2",
		Category:  "inspect",
		RiskBadge: "read-only",
		TitleZH:   "物理网卡真连延迟与丢包",
		TitleEN:   "Direct NIC RTT & Loss",
		SummaryZH: "TCP+SSH 握手并发采样测算直连延迟与丢包率",
		SummaryEN: "Measure direct TCP+SSH banner RTT and packet drop loss",
		Ports:     []string{"pass", "error"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"samples": 8,
		},
		Fields: []BlockParamField{
			{Key: "samples", LabelZH: "采样次数", LabelEN: "Probe Samples", Kind: "number"},
		},
	}
}
func (inspectRTTLossBlock) Validate(_ map[string]any) error { return nil }
func (inspectRTTLossBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	samples := intParam(ec.Params, "samples", 8)
	netM := probe.MeasureDirectRTT(ctx, ec.Host.Host, ec.Host.Port, samples)
	status := "pass"
	outPort := "pass"
	if !netM.Reachable {
		status = "error"
		outPort = "error"
	}
	out := map[string]any{
		"avgRttMs":   netM.AvgRTTMs,
		"avg_rtt_ms": netM.AvgRTTMs,
		"minRttMs":   netM.MinRTTMs,
		"maxRttMs":   netM.MaxRTTMs,
		"lossPct":    netM.LossPct,
		"loss_pct":   netM.LossPct,
		"samples":    netM.Samples,
		"reachable":  netM.Reachable,
		"network":    netM,
	}
	return StepOutput{
		Status:    status,
		OutPort:   outPort,
		ZeroWrite: true,
		Output:    out,
		Error:     netM.Error,
		Logs:      scrub(deps, fmt.Sprintf("inspect.rtt_loss host=%s avg_rtt=%dms loss=%.1f%% reachable=%v", ec.Host.ID, netM.AvgRTTMs, netM.LossPct, netM.Reachable)),
	}, nil
}

// I3: inspect.fraud_unlock
type inspectFraudUnlockBlock struct{}

func (inspectFraudUnlockBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "inspect.fraud_unlock",
		Code:      "I3",
		Category:  "inspect",
		RiskBadge: "read-only",
		TitleZH:   "IP 欺诈分与 AI/流媒体解锁",
		TitleEN:   "Fraud Score & Unlock Matrix",
		SummaryZH: "探测 Scamalytics 欺诈分及 ChatGPT/Claude/Netflix 等 6 项解锁",
		SummaryEN: "Probe Scamalytics fraud score and 6-service AI/streaming unlock",
		Ports:     []string{"pass", "error"},
		ZeroWrite: true,
	}
}
func (inspectFraudUnlockBlock) Validate(_ map[string]any) error { return nil }
func (inspectFraudUnlockBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	client, _, err := deps.SSH().GetOrDialClient(ctx, ec.Host.ID)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	pubIP := ""
	if fMap, ok := ec.Vars["画像"].(map[string]any); ok {
		if fresh := strings.TrimSpace(strParam(fMap, "publicIp", "")); fresh != "" {
			pubIP = fresh
		}
	}
	if pubIP == "" {
		var prevFacts probe.HostFacts
		_ = json.Unmarshal([]byte(ec.Host.FactsJSON), &prevFacts)
		if prevFacts.PublicIP != "" {
			pubIP = prevFacts.PublicIP
		}
	}
	if pubIP == "" {
		pubIP = probe.CanonicalizeHost(ec.Host.Host)
	}
	fraud := probe.ProbeFraudScore(ctx, client, pubIP)
	unlocks := probe.ProbeUnlockMatrix(ctx, client)
	unlockMap := make(map[string]string, len(unlocks))
	for _, u := range unlocks {
		label := u.Status
		if u.Region != "" {
			label += ":" + u.Region
		}
		unlockMap[u.Service] = label
	}
	out := map[string]any{
		"fraudScore":  fraud.Score,
		"fraud_score": fraud.Score,
		"score":       fraud.Score,
		"riskLevel":   fraud.RiskLevel,
		"fraud":       fraud,
		"unlock":      unlockMap,
		"unlockList":  unlocks,
	}
	for k, v := range unlockMap {
		out[k] = v
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output:    out,
		Logs:      scrub(deps, fmt.Sprintf("inspect.fraud_unlock host=%s fraud=%d (%s) ChatGPT=%s Netflix=%s", ec.Host.ID, fraud.Score, fraud.RiskLevel, unlockMap["ChatGPT"], unlockMap["Netflix"])),
	}, nil
}

// I4: inspect.return_route
type inspectReturnRouteBlock struct{}

func (inspectReturnRouteBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "inspect.return_route",
		Code:      "I4",
		Category:  "inspect",
		RiskBadge: "read-only",
		TitleZH:   "三网回程路由检测",
		TitleEN:   "3-Net Return Route Probe",
		SummaryZH: "只读探测电信/联通/移动三网回程 ASN 与骨干线路",
		SummaryEN: "Read-only CT/CU/CM return route carrier and ASN inspection",
		Ports:     []string{"pass", "error"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"targetIp": "202.97.33.1",
		},
		Fields: []BlockParamField{
			{Key: "targetIp", LabelZH: "探测目标 IP", LabelEN: "Probe Target IP", Kind: "text"},
		},
	}
}
func (inspectReturnRouteBlock) Validate(_ map[string]any) error { return nil }
func isSafeTargetHostOrIP(target string) bool {
	if target == "" || len(target) > 253 {
		return false
	}
	if net.ParseIP(target) != nil {
		return true
	}
	for i := 0; i < len(target); i++ {
		c := target[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isNum := c >= '0' && c <= '9'
		if !isAlpha && !isNum && c != '.' && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func isValidHTTPURL(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, "'\"`$;|&\n\r \t") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

func classifyBackboneFromTrace(carrier, traceText string) string {
	// Classify common China Telecom (CT), China Unicom (CU), and China Mobile (CM) backbone prefixes/ASNs.
	switch {
	case strings.Contains(traceText, "59.43.") || strings.Contains(traceText, "AS4809"):
		return "CN2-GIA (AS4809)"
	case strings.Contains(traceText, "202.97.") || strings.Contains(traceText, "AS4134"):
		return "China163 (AS4134)"
	case strings.Contains(traceText, "210.51.") || strings.Contains(traceText, "218.105.") || strings.Contains(traceText, "AS9929"):
		return "CUII/9929 (AS9929)"
	case strings.Contains(traceText, "219.158.") || strings.Contains(traceText, "AS4837"):
		return "CU169 (AS4837)"
	case strings.Contains(traceText, "221.176.") || strings.Contains(traceText, "AS58807"):
		return "CMIN2 (AS58807)"
	case strings.Contains(traceText, "223.120.") || strings.Contains(traceText, "221.183.") || strings.Contains(traceText, "AS9808"):
		return "CMI (AS9808)"
	default:
		if strings.TrimSpace(traceText) != "" {
			return carrier + " (Direct/Other)"
		}
		return ""
	}
}

func (inspectReturnRouteBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	targetIP := strings.TrimSpace(strParam(interp, "targetIp", "202.97.33.1"))
	if !isSafeTargetHostOrIP(targetIP) {
		return StepOutput{Status: "error", OutPort: "error", Error: "invalid targetIp", ZeroWrite: true}, nil
	}
	cuTarget := strings.TrimSpace(strParam(interp, "cuTargetIp", "219.158.3.1"))
	if !isSafeTargetHostOrIP(cuTarget) {
		cuTarget = "219.158.3.1"
	}
	cmTarget := strings.TrimSpace(strParam(interp, "cmTargetIp", "221.183.55.22"))
	if !isSafeTargetHostOrIP(cmTarget) {
		cmTarget = "221.183.55.22"
	}
	// Probe CT, CU, and CM targets using traceroute or mtr while keeping ROUTE| parsing compatible with mock fixtures.
	cmd := fmt.Sprintf(
		`sh -c 'trace_one() { printf "__CARRIER__|%%s\n" "$1"; traceroute -n -w 2 -q 1 -m 18 "$2" 2>/dev/null || mtr -n -r -c 1 "$2" 2>/dev/null; }; `+
			`if ! command -v traceroute >/dev/null 2>&1 && ! command -v mtr >/dev/null 2>&1; then echo "traceroute/mtr not found" >&2; exit 127; fi; `+
			`trace_one CT %s; trace_one CU %s; trace_one CM %s'`,
		ssh.ShellQuote(targetIP), ssh.ShellQuote(cuTarget), ssh.ShellQuote(cmTarget),
	)
	res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, cmd, ssh.ExecOptions{
		Timeout:  25 * time.Second,
		Mutating: false,
	})
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	if res.ExitCode != 0 {
		errMsg := strings.TrimSpace(res.Stderr)
		if errMsg == "" {
			errMsg = fmt.Sprintf("return route probe failed (exit=%d)", res.ExitCode)
		}
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Error:     scrub(deps, errMsg),
			ZeroWrite: true,
			Logs:      scrub(deps, strings.TrimSpace(res.Stdout+"\n"+res.Stderr)),
		}, nil
	}
	routes := map[string]string{}
	sections := map[string]*strings.Builder{}
	curCarrier := "CT"
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ROUTE|") {
			parts := strings.Split(line, "|")
			if len(parts) >= 5 {
				routes[parts[1]] = fmt.Sprintf("%s (%s, %s)", parts[3], parts[2], parts[4])
			}
			continue
		}
		if strings.HasPrefix(line, "__CARRIER__|") {
			curCarrier = strings.TrimSpace(strings.TrimPrefix(line, "__CARRIER__|"))
			if _, ok := sections[curCarrier]; !ok {
				sections[curCarrier] = &strings.Builder{}
			}
			continue
		}
		if line != "" {
			if _, ok := sections[curCarrier]; !ok {
				sections[curCarrier] = &strings.Builder{}
			}
			sections[curCarrier].WriteString(line)
			sections[curCarrier].WriteByte('\n')
		}
	}
	for _, carrier := range []string{"CT", "CU", "CM"} {
		if routes[carrier] != "" {
			continue
		}
		if sb, ok := sections[carrier]; ok {
			if classified := classifyBackboneFromTrace(carrier, sb.String()); classified != "" {
				routes[carrier] = classified
			}
		}
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"routes": routes,
			"ct":     routes["CT"],
			"cu":     routes["CU"],
			"cm":     routes["CM"],
			"raw":    res.Stdout,
		},
		Logs: scrub(deps, fmt.Sprintf("inspect.return_route host=%s routes=%v", ec.Host.ID, routes)),
	}, nil
}

// I5: inspect.speedtest_capped
type inspectSpeedtestCappedBlock struct{}

func (inspectSpeedtestCappedBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "inspect.speedtest_capped",
		Code:      "I5",
		Category:  "inspect",
		RiskBadge: "read-only",
		TitleZH:   "限额带宽测速（防跑超流量）",
		TitleEN:   "Quota-Capped Speedtest",
		SummaryZH: "校验剩余流量配额并严格截断测速流量上限",
		SummaryEN: "Verify remaining bandwidth quota and cap speedtest bytes",
		Ports:     []string{"pass", "fail", "error"},
		ZeroWrite: true,
		DefaultParams: map[string]any{
			"maxMb":        10,
			"reserveMinGb": 10.0,
		},
		Fields: []BlockParamField{
			{Key: "maxMb", LabelZH: "单次测速上限 (MB)", LabelEN: "Max Transfer (MB)", Kind: "number"},
			{Key: "reserveMinGb", LabelZH: "最小保留配额 (GB)", LabelEN: "Min Reserve Quota (GB)", Kind: "number"},
			{Key: "url", LabelZH: "测速流端点 URL（可选）", LabelEN: "Speedtest Stream URL", Kind: "text"},
		},
	}
}
func (inspectSpeedtestCappedBlock) Validate(_ map[string]any) error { return nil }
func (inspectSpeedtestCappedBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	maxMB := intParam(interp, "maxMb", 10)
	if maxMB <= 0 {
		maxMB = 10
	}
	if maxMB > 100 {
		maxMB = 100
	}
	reserveMinGB := floatParam(interp, "reserveMinGb", 10.0)
	if ec.Host.MonthlyBwGB > 0 {
		rem := ec.Host.MonthlyBwGB - ec.Host.UsedBwGB
		if rem < reserveMinGB {
			return StepOutput{
				Status:    "fail",
				OutPort:   "fail",
				ZeroWrite: true,
				Output: map[string]any{
					"skippedQuota": true,
					"remainingGb":  rem,
					"reserveMinGb": reserveMinGB,
				},
				Logs: fmt.Sprintf("inspect.speedtest_capped skipped: remaining %.2f GB < reserve %.2f GB", rem, reserveMinGB),
			}, nil
		}
	}

	maxBytes := int64(maxMB) * 1024 * 1024
	envURL := strings.TrimSpace(os.Getenv("ROUTEHELM_SPEEDTEST_URL"))
	if envURL != "" {
		if !isValidHTTPURL(envURL) {
			return StepOutput{Status: "error", OutPort: "error", Error: "invalid ROUTEHELM_SPEEDTEST_URL", ZeroWrite: true}, nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, envURL, nil)
		if err != nil {
			return StepOutput{Status: "error", OutPort: "error", Error: err.Error(), ZeroWrite: true}, nil
		}
		start := time.Now()
		// ROUTEHELM_SPEEDTEST_URL is an explicit local process env override (e.g. test fixtures);
		// use a bounded client with DisableKeepAlives while keeping DAG-supplied URLs strictly SSRF-gated.
		envClient := &http.Client{
			Timeout:   20 * time.Second,
			Transport: &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 10 * time.Second},
		}
		defer envClient.CloseIdleConnections()
		resp, err := envClient.Do(req)
		if err != nil {
			return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
		}
		n, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, maxBytes))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     fmt.Sprintf("speedtest HTTP %d", resp.StatusCode),
				ZeroWrite: true,
			}, nil
		}
		elapsed := time.Since(start).Seconds()
		if elapsed <= 0 {
			elapsed = 0.001
		}
		mbps := (float64(n) * 8.0 / 1_000_000.0) / elapsed
		if copyErr != nil && n == 0 {
			return StepOutput{Status: "error", OutPort: "error", Error: copyErr.Error(), ZeroWrite: true}, nil
		}
		return StepOutput{
			Status:    "pass",
			OutPort:   "pass",
			ZeroWrite: true,
			Output: map[string]any{
				"bytesTransferred":  n,
				"bytes_transferred": n,
				"maxMb":             maxMB,
				"mbps":              mbps,
				"capped":            true,
			},
			Logs: fmt.Sprintf("inspect.speedtest_capped http host=%s bytes=%d mbps=%.1f capped=true", ec.Host.ID, n, mbps),
		}, nil
	}

	targetURL := strings.TrimSpace(strParam(interp, "url", ""))
	if targetURL == "" {
		targetURL = fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", maxBytes)
	}
	if !isValidHTTPURL(targetURL) {
		return StepOutput{Status: "error", OutPort: "error", Error: "invalid speedtest url", ZeroWrite: true}, nil
	}

	cmd := fmt.Sprintf(
		`sh -c 'CAP=%d; URL='\''%s'\''; T0=$(cut -d" " -f1 /proc/uptime 2>/dev/null || date +%%s); `+
			`if command -v curl >/dev/null 2>&1; then BYTES=$(curl -4 -fsSL --max-time 15 "$URL" 2>/dev/null | head -c "$CAP" | wc -c); `+
			`elif command -v wget >/dev/null 2>&1; then BYTES=$(wget -4 -qO- -T 15 "$URL" 2>/dev/null | head -c "$CAP" | wc -c); `+
			`else echo "curl and wget unavailable" >&2; exit 127; fi; `+
			`T1=$(cut -d" " -f1 /proc/uptime 2>/dev/null || date +%%s); `+
			`BYTES=$(echo "$BYTES" | tr -dc "0-9"); `+
			`if [ -z "$BYTES" ] || [ "$BYTES" -le 0 ]; then echo "speedtest transferred 0 bytes" >&2; exit 1; fi; `+
			`ELAPSED_MS=$(awk -v t0="$T0" -v t1="$T1" "BEGIN{d=(t1-t0)*1000; if(d<1) d=1; printf \"%%.0f\", d}"); `+
			`echo "SPEEDTEST_BYTES=$BYTES"; echo "SPEEDTEST_ELAPSED_MS=$ELAPSED_MS"'`,
		maxBytes, targetURL,
	)
	start := time.Now()
	res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, cmd, ssh.ExecOptions{
		Timeout:  20 * time.Second,
		Mutating: false,
	})
	goElapsedMs := time.Since(start).Milliseconds()
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	if res.ExitCode != 0 {
		errMsg := strings.TrimSpace(res.Stderr)
		if errMsg == "" {
			errMsg = fmt.Sprintf("speedtest ssh failed (exit=%d)", res.ExitCode)
		}
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Error:     scrub(deps, errMsg),
			ZeroWrite: true,
			Logs:      scrub(deps, strings.TrimSpace(res.Stdout+"\n"+res.Stderr)),
		}, nil
	}

	var bytesTransferred int64
	var elapsedMs int64
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "SPEEDTEST_BYTES="); ok {
			if parsed, perr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); perr == nil {
				bytesTransferred = parsed
			}
		} else if v, ok := strings.CutPrefix(line, "SPEEDTEST_ELAPSED_MS="); ok {
			if parsed, perr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); perr == nil {
				elapsedMs = parsed
			}
		}
	}
	if bytesTransferred <= 0 {
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Error:     "failed to parse speedtest output",
			ZeroWrite: true,
			Logs:      scrub(deps, strings.TrimSpace(res.Stdout)),
		}, nil
	}
	if bytesTransferred > maxBytes {
		bytesTransferred = maxBytes
	}
	if elapsedMs <= 0 {
		elapsedMs = goElapsedMs
	}
	if elapsedMs <= 0 {
		elapsedMs = 1
	}
	mbps := (float64(bytesTransferred) * 8.0 / 1_000_000.0) / (float64(elapsedMs) / 1000.0)
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"bytesTransferred":  bytesTransferred,
			"bytes_transferred": bytesTransferred,
			"maxMb":             maxMB,
			"elapsedMs":         elapsedMs,
			"mbps":              mbps,
			"capped":            true,
			"raw":               scrub(deps, strings.TrimSpace(res.Stdout)),
		},
		Logs: scrub(deps, fmt.Sprintf("inspect.speedtest_capped ssh host=%s bytes=%d elapsed_ms=%d mbps=%.2f max_mb=%d capped=true", ec.Host.ID, bytesTransferred, elapsedMs, mbps, maxMB)),
	}, nil
}

// I6 (+1 sub-variant): inspect.logs_pull
type inspectLogsPullBlock struct{}

func (inspectLogsPullBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:         "inspect.logs_pull",
		Code:         "I6",
		Category:     "inspect",
		RiskBadge:    "read-only",
		TitleZH:      "多机系统/服务日志拉取（自动脱敏）",
		TitleEN:      "Pull Redacted System/Service Logs",
		SummaryZH:    "只读拉取 journalctl / syslog 日志并经 Vault 实时脱敏",
		SummaryEN:    "Read-only journalctl/syslog pull with Vault secret redaction",
		IsSubVariant: true,
		VariantOf:    "inspect.hostfacts",
		Ports:        []string{"pass", "error"},
		ZeroWrite:    true,
		DefaultParams: map[string]any{
			"unit":  "sing-box",
			"lines": 50,
		},
		Fields: []BlockParamField{
			{Key: "unit", LabelZH: "服务单元名称", LabelEN: "Systemd/OpenRC Unit", Kind: "text"},
			{Key: "lines", LabelZH: "拉取行数", LabelEN: "Tail Lines", Kind: "number"},
		},
	}
}
var reSystemdUnit = regexp.MustCompile(`^[A-Za-z0-9@._:-]+$`)

func validateUnitName(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", fmt.Errorf("unit cannot be empty")
	}
	if !reSystemdUnit.MatchString(u) {
		return "", fmt.Errorf("invalid unit name %q", raw)
	}
	return u, nil
}

func (inspectLogsPullBlock) Validate(params map[string]any) error {
	raw := strParam(params, "unit", "sing-box")
	if strings.Contains(raw, "{{") {
		return nil
	}
	_, err := validateUnitName(raw)
	return err
}
func (inspectLogsPullBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	unit, err := validateUnitName(strParam(interp, "unit", "sing-box"))
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: err.Error(), ZeroWrite: true}, err
	}
	lines := intParam(interp, "lines", 50)
	if lines <= 0 {
		lines = 50
	}
	cmd := fmt.Sprintf("journalctl -u %s -n %d --no-pager 2>/dev/null || tail -n %d /var/log/syslog 2>/dev/null", unit, lines, lines)
	res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, cmd, ssh.ExecOptions{
		Timeout:  15 * time.Second,
		Mutating: false,
	})
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	cleanLogs := scrub(deps, strings.TrimSpace(res.Stdout))
	low := strings.ToLower(cleanLogs)
	hasErrors := strings.Contains(low, "error") || strings.Contains(low, "fatal") || strings.Contains(low, "panic")
	lineCount := 0
	if cleanLogs != "" {
		lineCount = len(strings.Split(cleanLogs, "\n"))
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"unit":      unit,
			"logsText":  cleanLogs,
			"lineCount": lineCount,
			"hasErrors": hasErrors,
		},
		Logs: cleanLogs,
	}, nil
}
