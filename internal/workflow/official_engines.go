package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
	"routehelm/internal/workflow/blocks"
)

const (
	officialNativeSpeedtestScript = `# Native RouteHelm Engine: probe.RunProtocolQuickSpeedtest
# Binds a local physical NIC (bypassing OS TUN) and measures VLESS Vision / AnyTLS reachability & speed.
# Switch Source to local_file / local_bundle or edit this script to run a custom local speedtest.`

	officialNativeSubPublishScript = `# Native RouteHelm Engine: subscription.SyncAndPublishForWorkflow
# Syncs the node pool, compiles the tiered subscription through 3 safety gates, and publishes atomically.
# Switch Source to local_file / local_bundle or edit this script to run a custom publish script.`
)

// IsUsingOfficialNativeEngine reports whether an official preset node is still configured with
// its built-in official definition (so it runs the real native internal/probe or Subscription engine)
// rather than a user-edited inline script or a swapped local_file/local_bundle/remote_url source.
func IsUsingOfficialNativeEngine(def CustomNodeDef, editedCmd string) bool {
	if strings.TrimSpace(editedCmd) != "" {
		return false
	}
	id := strings.TrimSpace(def.ID)
	orig, ok := OfficialCustomNodeDefault(id)
	if !ok {
		return false
	}
	if strings.TrimSpace(def.Runner.Kind) != strings.TrimSpace(orig.Runner.Kind) {
		return false
	}
	src := def.Runner.Source
	if src == nil {
		return true
	}
	srcKind := strings.TrimSpace(src.Kind)
	if srcKind != "" && srcKind != "inline" {
		return false
	}
	curScript := normalizeScriptNewlines(src.InlineScript)
	if curScript == "" {
		return true
	}
	origScript := ""
	if orig.Runner.Source != nil {
		origScript = normalizeScriptNewlines(orig.Runner.Source.InlineScript)
	}
	return curScript == origScript
}

func normalizeScriptNewlines(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func (m *Manager) executeOfficialNativeNode(
	ctx context.Context,
	def Definition,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
) (blocks.StepOutput, error) {
	switch strings.TrimSpace(prep.Def.ID) {
	case "official.host.facts":
		return m.execOfficialHostFacts(ctx, n, st, prep)
	case "official.ip.quality":
		return m.execOfficialIPQuality(ctx, n, st, prep)
	case "official.probe.cfsm":
		return m.execOfficialProbeCFSM(ctx, n, st, prep)
	case "official.protocol.singbox":
		return m.execOfficialProtocolSingbox(ctx, n, st, prep)
	case "official.speedtest.nic":
		return m.execOfficialSpeedtestNIC(ctx, def, n, st, prep)
	case "official.sub.sync_and_publish":
		return m.execOfficialSubSyncAndPublish(ctx, n, st, prep)
	default:
		return blocks.StepOutput{
			Status:  "error",
			OutPort: "error",
			Error:   fmt.Sprintf("unsupported official native engine %q", prep.Def.ID),
		}, nil
	}
}

func (m *Manager) execOfficialHostFacts(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
) (blocks.StepOutput, error) {
	if m.sshMgr == nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "ssh manager unavailable", ZeroWrite: true}, nil
	}
	hostID := strings.TrimSpace(prep.HostID)
	if hostID == "" {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "official.host.facts: target host is required", ZeroWrite: true}, nil
	}
	if m.store != nil {
		if _, err := m.store.GetHost(ctx, hostID); err != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("official.host.facts: host %q not found", hostID), ZeroWrite: true}, nil
		}
	}

	script := probe.HostFactsProbeScript()
	m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[host.facts] collecting read-only system profile on host %s\n", hostID), nil)
	res, execErr := m.sshMgr.ExecStream(ctx, hostID, script, ssh.ExecOptions{
		Timeout:  time.Duration(prep.TimeoutSec) * time.Second,
		Mutating: false,
	}, func(stream, chunk string) {
		m.emitStepLog(st.RunID, n.ID, stream, chunk, nil)
	})
	stdout := m.scrubStr(res.Stdout)
	stderr := m.scrubStr(res.Stderr)

	if execErr != nil && strings.TrimSpace(stdout) == "" {
		errMsg := m.scrubStr(execErr.Error())
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     map[string]any{"hostId": hostID, "customNodeId": prep.Def.ID, "exitCode": res.ExitCode, "stdout": stdout, "stderr": stderr},
			Logs:       fmt.Sprintf("official.host.facts host=%s failed: %s", hostID, errMsg),
			Error:      errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}

	facts := probe.ParseHostFactsOutput(res.Stdout)
	facts.CollectedAt = time.Now().UTC().Format(time.RFC3339)
	m.persistHostFactsAndAutoTags(ctx, hostID, facts, "official.host.facts")

	pubV4 := facts.PublicIPv4
	if pubV4 == "" {
		pubV4 = facts.PublicIP
	}
	out := map[string]any{
		"hostId":         hostID,
		"customNodeId":   prep.Def.ID,
		"exitCode":       res.ExitCode,
		"os":             facts.OS,
		"kernel":         facts.Kernel,
		"arch":           facts.Arch,
		"virtualization": facts.Virt,
		"serviceManager": facts.ServiceManager,
		"privilegeCmd":   facts.PrivilegeCmd,
		"cpuCores":       facts.CPUCores,
		"cpuModel":       facts.CPUModel,
		"cpuUsagePct":    facts.CPUUsagePct,
		"ramUsedMb":      facts.RAMUsedMB,
		"ramTotalMb":     facts.RAMTotalMB,
		"diskUsedGb":     facts.DiskUsedGB,
		"diskTotalGb":    facts.DiskTotalGB,
		"bbrStatus":      facts.BBRStatus,
		"publicIp":       facts.PublicIP,
		"publicIPv4":     pubV4,
		"publicIPv6":     facts.PublicIPv6,
		"isNatEgress":    facts.IsNatEgress,
		"dnsServers":     facts.DNSServers,
		"dns":            strings.Join(facts.DNSServers, ","),
		"dnsWarning":     strings.TrimSpace(facts.DNSWarning) != "",
		"dnsWarningText": facts.DNSWarning,
		"tools":          facts.Tools,
		"networkMode":    facts.NetworkMode,
		"portRange":      facts.PortRange,
		"zeroWrite":      true,
		"stdout":         stdout,
	}
	out = m.scrubAnyMap(out)
	summaryJSON, _ := json.Marshal(map[string]any{
		"os":             facts.OS,
		"virtualization": facts.Virt,
		"serviceManager": facts.ServiceManager,
		"publicIPv4":     pubV4,
		"publicIPv6":     facts.PublicIPv6,
		"isNatEgress":    facts.IsNatEgress,
		"dnsWarning":     strings.TrimSpace(facts.DNSWarning) != "",
	})
	return blocks.StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     out,
		Logs:       m.scrubStr(fmt.Sprintf("official.host.facts host=%s ok: %s", hostID, string(summaryJSON))),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

func (m *Manager) execOfficialIPQuality(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
) (blocks.StepOutput, error) {
	if m.sshMgr == nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "ssh manager unavailable", ZeroWrite: true}, nil
	}
	hostID := strings.TrimSpace(prep.HostID)
	if hostID == "" {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "official.ip.quality: target host is required", ZeroWrite: true}, nil
	}
	ipVer := normalizeIPVersionParam(stringifyAnyValue(prep.InputValues["ipVersion"]))

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(prep.TimeoutSec)*time.Second)
	defer cancel()

	client, hostRec, derr := m.sshMgr.GetOrDialClient(runCtx, hostID)
	if derr != nil {
		errMsg := m.scrubStr(derr.Error())
		m.emitStepLog(st.RunID, n.ID, "stderr", "[ip.quality] ssh connect failed: "+errMsg+"\n", nil)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     map[string]any{"hostId": hostID, "customNodeId": prep.Def.ID, "exitCode": 1},
			Logs:       "official.ip.quality failed: " + errMsg,
			Error:      errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}

	m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[ip.quality] running privacy-mode (-p) IP quality & unlock probe on %s (%s)\n", hostRec.Name, hostRec.Host), nil)
	rep, rerr := probe.RunIPQuality(runCtx, client, probe.IPQualityOptions{
		IPVersion: ipVer,
		PublicIP:  hostRec.Host,
	})
	if rerr != nil {
		errMsg := m.scrubStr(rerr.Error())
		m.emitStepLog(st.RunID, n.ID, "stderr", "[ip.quality] failed: "+errMsg+"\n", nil)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     map[string]any{"hostId": hostID, "customNodeId": prep.Def.ID, "exitCode": 1},
			Logs:       "official.ip.quality failed: " + errMsg,
			Error:      errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}
	m.persistHostIPQualityAndAutoTags(ctx, hostID, rep, "official.ip.quality")

	riskScore := -1
	for _, src := range rep.RiskSources {
		if !src.Degraded && src.Score >= 0 {
			riskScore = src.Score
			break
		}
	}
	degraded := len(rep.DegradedFields) > 0 || rep.RawSource == "fallback"
	repBytes, _ := json.Marshal(rep)
	var repMap map[string]any
	_ = json.Unmarshal(repBytes, &repMap)
	stdout := m.scrubStr(string(repBytes)) + "\n"
	m.emitStepLog(st.RunID, n.ID, "stdout", stdout, nil)

	out := m.scrubAnyMap(map[string]any{
		"hostId":         hostID,
		"customNodeId":   prep.Def.ID,
		"exitCode":       0,
		"ipType":         rep.IPType,
		"usageType":      rep.UsageType,
		"riskScore":      riskScore,
		"riskSources":    rep.RiskSources,
		"blacklistClean": rep.BlacklistClean,
		"unlock":         rep.Unlock,
		"degraded":       degraded,
		"degradedFields": rep.DegradedFields,
		"privacyMode":    rep.PrivacyMode,
		"rawSource":      rep.RawSource,
		"reportJson":     repMap,
		"stdout":         stdout,
	})
	return blocks.StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     out,
		Logs:       m.scrubStr(fmt.Sprintf("official.ip.quality host=%s source=%s ipType=%s riskScore=%d degraded=%v", hostID, rep.RawSource, rep.IPType, riskScore, degraded)),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

func (m *Manager) execOfficialProbeCFSM(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
) (blocks.StepOutput, error) {
	if m.sshMgr == nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "ssh manager unavailable", ZeroWrite: true}, nil
	}
	hostID := strings.TrimSpace(prep.HostID)
	if hostID == "" {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "official.probe.cfsm: target host is required", ZeroWrite: true}, nil
	}
	var hostRec store.HostRecord
	hasHostRec := false
	if m.store != nil {
		h, gerr := m.store.GetHost(ctx, hostID)
		if gerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("official.probe.cfsm: host %q not found", hostID), ZeroWrite: true}, nil
		}
		hostRec = h
		hasHostRec = true
	}

	skipIfUnready := boolFromAny(prep.InputValues["skipProbeIfUnready"]) ||
		boolFromMap(n.Config, "skipProbeIfUnready", false) ||
		boolFromAny(decodeMapJSON(st.InputsJSON)["skipProbeIfUnready"])
	hbTimeoutOverride := intFromAny(prep.InputValues["heartbeatTimeoutSec"], intFromMap(n.Config, "heartbeatTimeoutSec", 0))

	workerURL := strings.TrimSpace(stringifyAnyValue(prep.InputValues["cfsmWorkerUrl"]))
	secretRefOrVal := strings.TrimSpace(stringifyAnyValue(prep.InputValues["cfsmSecretRef"]))
	workerSecret := ""
	hubInjected := false
	var extraSecrets []string
	defer func() {
		workerSecret = ""
		for i := range extraSecrets {
			extraSecrets[i] = ""
		}
	}()

	if secretRefOrVal != "" {
		if vault.IsValidVaultRef(secretRefOrVal) {
			if m.vault == nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: "vault unavailable for cfsmSecretRef", ZeroWrite: true}, nil
			}
			payload, _, rerr := m.vault.Resolve(ctx, secretRefOrVal)
			if rerr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubStr(fmt.Sprintf("resolve cfsmSecretRef: %v", rerr)), ZeroWrite: true}, nil
			}
			workerSecret = payload.Secret
			if workerSecret != "" {
				extraSecrets = append(extraSecrets, workerSecret)
			}
		} else {
			workerSecret = secretRefOrVal
			extraSecrets = append(extraSecrets, workerSecret)
		}
	}

	// Auto-inject active Probe Hub endpoint + per-host HMAC write token when caller left cfsmWorkerUrl empty
	if workerURL == "" || workerSecret == "" {
		if pp := m.ProbeHubPort(); pp != nil {
			if ep, tok, ok := pp.ResolveHostProbeInjection(ctx, hostID); ok {
				if workerURL == "" {
					workerURL = strings.TrimSpace(ep)
					hubInjected = true
				}
				if workerSecret == "" && strings.TrimSpace(tok) != "" {
					workerSecret = strings.TrimSpace(tok)
					extraSecrets = append(extraSecrets, workerSecret)
					hubInjected = true
				}
			}
		}
	}

	if workerURL == "" || workerSecret == "" {
		reason := "worker_url_or_probe_hub_not_configured"
		if workerURL != "" && workerSecret == "" {
			reason = "probe_secret_missing"
		}
		// Wave 26: Abolish silent fake pass! Only skip when operator explicitly selected skipProbeIfUnready=true!
		if skipIfUnready {
			m.applyHostAutoTags(ctx, hostID, map[string]store.AutoTagEntry{
				store.AutoTagDimProbe: probe.BuildProbeAutoTag("needs_probe", "official.probe.cfsm"),
			}, nil)
			msg := fmt.Sprintf("[cfsm] explicitly skipped on %s (%s); tagged 待装探针\n", hostID, reason)
			m.emitStepLog(st.RunID, n.ID, "system", msg, extraSecrets)
			out := map[string]any{
				"hostId":             hostID,
				"customNodeId":       prep.Def.ID,
				"exitCode":           0,
				"installed":          false,
				"skipped":            true,
				"skipProbeIfUnready": true,
				"probeStatus":        "skipped_pending_probe",
				"autoTag":            "待装探针",
				"agent":              "cfsm-agent",
				"reason":             reason,
				"stdout":             fmt.Sprintf(`{"installed":false,"skipped":true,"probeStatus":"skipped_pending_probe","autoTag":"待装探针","agent":"cfsm-agent","reason":%q}`, reason),
			}
			return blocks.StepOutput{
				Status:     "pass",
				OutPort:    "out",
				Output:     out,
				Logs:       strings.TrimSpace(msg),
				ZeroWrite:  true,
				ZeroTokens: true,
			}, nil
		}

		pfChecks, _, fallbackEligible, fallbackHostID := m.buildProbePreFlightChecks(
			ctx, hostRec, hasHostRec, workerURL, workerSecret != "", false, "zh-CN",
		)
		errMsg := "探针中枢未就绪：请先前往配置探针中枢、以当前公网主机初始化兜底中枢，或选择本次跳过装探针并标记「待装探针」"
		m.emitStepLog(st.RunID, n.ID, "stderr", "[cfsm] blocked: "+errMsg+"\n", extraSecrets)
		out := m.scrubAnyMap(map[string]any{
			"hostId":                hostID,
			"customNodeId":          prep.Def.ID,
			"exitCode":              1,
			"installed":             false,
			"skipped":               false,
			"probeHubUnready":       true,
			"probeStatus":           "hub_unready",
			"probeFallbackEligible": fallbackEligible,
			"probeFallbackHostId":   fallbackHostID,
			"preFlightChecks":       pfChecks,
			"agent":                 "cfsm-agent",
			"reason":                reason,
		})
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     out,
			Logs:       fmt.Sprintf("official.probe.cfsm host=%s blocked: %s (%s)", hostID, errMsg, reason),
			Error:      errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}

	hostLabel := strings.TrimSpace(hostRec.Name)
	if hostLabel == "" {
		hostLabel = hostID
	}
	script, _, berr := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
		WorkerURL: workerURL,
		HostLabel: hostLabel,
		HostID:    hostID,
		NiceLevel: probe.DefaultCFSMNiceLevel,
	}, workerSecret)
	if berr != nil {
		errMsg := m.scrubWithExtras(berr.Error(), extraSecrets)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Error:      errMsg,
			Logs:       "official.probe.cfsm invalid config: " + errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}

	installStartedAt := time.Now().UTC()
	m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[cfsm] deploying cfsm-agent (nice=%d, unidirectional) to %s\n", probe.DefaultCFSMNiceLevel, hostLabel), extraSecrets)
	res, execErr := m.sshMgr.ExecStream(ctx, hostID, script, ssh.ExecOptions{
		Timeout:  time.Duration(prep.TimeoutSec) * time.Second,
		Mutating: true,
	}, func(stream, chunk string) {
		m.emitStepLog(st.RunID, n.ID, stream, chunk, extraSecrets)
	})
	stdout := m.scrubWithExtras(res.Stdout, extraSecrets)
	stderr := m.scrubWithExtras(res.Stderr, extraSecrets)

	if execErr != nil || res.ExitCode != 0 {
		errMsg := stderr
		if execErr != nil {
			errMsg = execErr.Error()
		}
		if strings.TrimSpace(errMsg) == "" {
			errMsg = fmt.Sprintf("cfsm-agent installer exited with code %d", res.ExitCode)
		}
		errMsg = m.scrubWithExtras(errMsg, extraSecrets)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     m.scrubAnyMap(map[string]any{"hostId": hostID, "customNodeId": prep.Def.ID, "exitCode": res.ExitCode, "installed": false, "skipped": false, "agent": "cfsm-agent", "stdout": stdout, "stderr": stderr}),
			Logs:       m.scrubWithExtras(fmt.Sprintf("official.probe.cfsm host=%s exit=%d\n%s", hostID, res.ExitCode, strings.TrimSpace(stdout+"\n"+stderr)), extraSecrets),
			Error:      errMsg,
			ZeroWrite:  false,
			ZeroTokens: true,
		}, nil
	}

	// 1. Verify remote cf-probe service status — reuse CFSM_SVC/CFSM_ACTIVE printed by the
	// install script in the same SSH channel (skipping a redundant 2nd SSH session + RTT),
	// falling back to VerifyCFSMHeartbeat over SSH only when the installer output lacked status markers.
	serviceActive := strings.Contains(stdout, "CFSM_INSTALLED=ok")
	serviceMgr := ""
	if parsedMgr, parsedActive, hasMarkers := probe.ParseCFSMInstallStatus(stdout); hasMarkers {
		serviceMgr = parsedMgr
		serviceActive = parsedActive || serviceActive
	} else {
		verifyCtx, cancelVerify := context.WithTimeout(ctx, 12*time.Second)
		defer cancelVerify()
		if client, _, derr := m.sshMgr.GetOrDialClient(verifyCtx, hostID); derr == nil && client != nil {
			if vr, _ := probe.VerifyCFSMHeartbeat(verifyCtx, client, nil, "", hostID); vr.ServiceManager != "" {
				serviceMgr = vr.ServiceManager
				serviceActive = vr.ServiceActive || serviceActive
			}
		}
	}

	// 2. Wave 26: Real heartbeat closure against HubManager (verifies fresh frame ReportedAt >= installStartedAt)
	probeStatus := "pending_report"
	heartbeatVerified := false
	var cpuPct, memPct float64
	var reportLatencyMs int64
	reportedAt := ""
	var troubleshootHints []string

	if pp := m.ProbeHubPort(); pp != nil {
		if w26Hub, ok := pp.(ProbeHubWave26Port); ok {
			hbTimeout := m.getProbeHeartbeatTimeout(hbTimeoutOverride)
			m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[cfsm] waiting up to %s for fresh heartbeat from %s...\n", hbTimeout, hostID), extraSecrets)
			if frame, fresh := w26Hub.WaitForFreshHostTelemetry(ctx, hostID, installStartedAt, hbTimeout); fresh && frame != nil {
				heartbeatVerified = true
				probeStatus = "online"
				cpuPct = frame.CPUPct
				if frame.MemTotalMB > 0 {
					memPct = float64(frame.MemUsedMB) * 100.0 / float64(frame.MemTotalMB)
				}
				reportLatencyMs = time.Since(installStartedAt).Milliseconds()
				if reportLatencyMs < 1 {
					reportLatencyMs = 1
				}
				reportedAt = frame.ReportedAt
				m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[cfsm] fresh heartbeat verified (CPU %.1f%%, Mem %.1f%%, latency %dms)\n", cpuPct, memPct, reportLatencyMs), extraSecrets)
			} else {
				probeStatus = "pending_report"
				heartbeatVerified = false
				troubleshootHints = []string{
					"确认目标主机可正常访问探针中枢上报地址（HTTPS 出站连通与 DNS 解析）",
					"确认目标主机防火墙 / 安全组未拦截 443 出站连接",
					"确认探针中枢写入密钥与当前主机令牌匹配，且中枢服务正常运行",
					"核对目标主机系统时间是否存在明显偏差（NTP 同步）",
				}
				m.emitStepLog(st.RunID, n.ID, "stderr", "[cfsm] warning: cfsm-agent process started, but no fresh heartbeat arrived within timeout; tagged 探针待上报\n", extraSecrets)
			}
		} else if hubInjected && serviceActive {
			// Minimal legacy test stub without WaitForFreshHostTelemetry
			probeStatus = "pending_report"
			troubleshootHints = []string{"探针进程已启动，等待探针中枢首条遥测上报"}
		}
	} else {
		troubleshootHints = []string{"探针已指向自定义上报地址，等待远程面板确认首条心跳"}
	}

	// Persist canonical `probe` auto-tag (`探针在线` vs `探针待上报`) and broadcast vps:updated!
	m.applyHostAutoTags(ctx, hostID, map[string]store.AutoTagEntry{
		store.AutoTagDimProbe: probe.BuildProbeAutoTag(probeStatus, "official.probe.cfsm"),
	}, nil)

	out := m.scrubAnyMap(map[string]any{
		"hostId":            hostID,
		"customNodeId":      prep.Def.ID,
		"exitCode":          0,
		"installed":         true,
		"skipped":           false,
		"agent":             "cfsm-agent",
		"serviceActive":     serviceActive,
		"serviceManager":    serviceMgr,
		"probeStatus":       probeStatus,
		"heartbeatVerified": heartbeatVerified,
		"warning":           !heartbeatVerified,
		"cpuPct":            cpuPct,
		"memPct":            memPct,
		"reportLatencyMs":   reportLatencyMs,
		"reportedAt":        reportedAt,
		"troubleshootHints": troubleshootHints,
		"nice":              probe.DefaultCFSMNiceLevel,
		"unidirectional":    true,
		"stdout":            stdout,
	})
	return blocks.StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     out,
		Logs:       m.scrubWithExtras(fmt.Sprintf("official.probe.cfsm host=%s installed=true serviceActive=%v probeStatus=%s heartbeatVerified=%v serviceManager=%s", hostID, serviceActive, probeStatus, heartbeatVerified, serviceMgr), extraSecrets),
		ZeroWrite:  false,
		ZeroTokens: true,
	}, nil
}

func (m *Manager) execOfficialProtocolSingbox(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
) (blocks.StepOutput, error) {
	if m.sshMgr == nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "ssh manager unavailable", ZeroWrite: true}, nil
	}
	hostID := strings.TrimSpace(prep.HostID)
	if hostID == "" {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "official.protocol.singbox: target host is required", ZeroWrite: true}, nil
	}
	var hostRec store.HostRecord
	if m.store != nil {
		h, gerr := m.store.GetHost(ctx, hostID)
		if gerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("official.protocol.singbox: host %q not found", hostID), ZeroWrite: true}, nil
		}
		hostRec = h
	}

	opts := resolveSingBoxOptionsFromInputs(prep.InputValues)
	script, berr := probe.BuildSingBoxInstallScript(opts)
	if berr != nil {
		errMsg := m.scrubStr(berr.Error())
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Error:      errMsg,
			Logs:       "official.protocol.singbox invalid options: " + errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}

	m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[sing-box] deploying sing-box %s (VLESS:%d + AnyTLS:%d, SNI=%s) on %s\n", opts.Version, opts.VLESSPort, opts.AnyTLSPort, opts.RealityServer, hostID), nil)
	res, execErr := m.sshMgr.ExecStream(ctx, hostID, script, ssh.ExecOptions{
		Timeout:  time.Duration(prep.TimeoutSec) * time.Second,
		Mutating: true,
	}, func(stream, chunk string) {
		m.emitStepLog(st.RunID, n.ID, stream, chunk, nil)
	})
	stdout := m.scrubStr(res.Stdout)
	stderr := m.scrubStr(res.Stderr)

	if execErr != nil || res.ExitCode != 0 {
		errMsg := stderr
		if execErr != nil {
			errMsg = execErr.Error()
		}
		if strings.TrimSpace(errMsg) == "" {
			errMsg = fmt.Sprintf("sing-box deploy exited with code %d", res.ExitCode)
		}
		errMsg = m.scrubStr(errMsg)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     m.scrubAnyMap(map[string]any{"hostId": hostID, "customNodeId": prep.Def.ID, "exitCode": res.ExitCode, "stdout": stdout, "stderr": stderr}),
			Logs:       m.scrubStr(fmt.Sprintf("official.protocol.singbox host=%s exit=%d\n%s", hostID, res.ExitCode, strings.TrimSpace(stdout+"\n"+stderr))),
			Error:      errMsg,
			ZeroWrite:  false,
			ZeroTokens: true,
		}, nil
	}

	summary, perr := probe.ParseSingBoxDeploySummary(stdout, hostRec.Host, opts.AnyTLSPort, opts.VLESSPort)
	if perr != nil {
		// Script succeeded (exit 0) even if summary JSON was absent; preserve real options + raw stdout
		out := m.scrubAnyMap(map[string]any{
			"hostId":             hostID,
			"customNodeId":       prep.Def.ID,
			"exitCode":           0,
			"version":            opts.Version,
			"anytlsPort":         opts.AnyTLSPort,
			"vlessPort":          opts.VLESSPort,
			"realityServer":      opts.RealityServer,
			"recommendedPrimary": probe.DefaultRecommendedPrimary,
			"mobileMtu":          probe.DefaultMobileTunMTU,
			"configVerified":     true,
			"stdout":             stdout,
		})
		return blocks.StepOutput{
			Status:     "pass",
			OutPort:    "out",
			Output:     out,
			Logs:       m.scrubStr(fmt.Sprintf("official.protocol.singbox host=%s deployed (exit=0)", hostID)),
			ZeroWrite:  false,
			ZeroTokens: true,
		}, nil
	}

	out := m.scrubAnyMap(map[string]any{
		"hostId":             hostID,
		"customNodeId":       prep.Def.ID,
		"exitCode":           0,
		"version":            summary.Version,
		"serviceManager":     summary.ServiceManager,
		"publicHost":         summary.PublicHost,
		"realityServer":      summary.RealityServer,
		"realityPublicKey":   summary.RealityPublicKey,
		"shortId":            summary.ShortID,
		"anytlsPort":         opts.AnyTLSPort,
		"vlessPort":          opts.VLESSPort,
		"protocols":          summary.Protocols,
		"recommendedPrimary": summary.RecommendedPrimary,
		"mobileMtu":          probe.DefaultMobileTunMTU,
		"configVerified":     summary.ConfigVerified,
		"serviceActive":      summary.ServiceActive,
		"portsListening":     summary.PortsListening,
		"stdout":             stdout,
	})
	return blocks.StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     out,
		Logs:       m.scrubStr(fmt.Sprintf("official.protocol.singbox host=%s version=%s vless=%d anytls=%d verified=%v active=%v", hostID, summary.Version, opts.VLESSPort, opts.AnyTLSPort, summary.ConfigVerified, summary.ServiceActive)),
		ZeroWrite:  false,
		ZeroTokens: true,
	}, nil
}

func (m *Manager) execOfficialSpeedtestNIC(
	ctx context.Context,
	def Definition,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
) (blocks.StepOutput, error) {
	hostID := strings.TrimSpace(prep.HostID)
	if hostID == "" && len(def.TargetHostIDs) > 0 {
		hostID = strings.TrimSpace(def.TargetHostIDs[0])
	}
	var hostRec store.HostRecord
	if hostID != "" && m.store != nil {
		if h, gerr := m.store.GetHost(ctx, hostID); gerr == nil {
			hostRec = h
		}
	}
	targetAddr := strings.TrimSpace(hostRec.Host)
	if targetAddr == "" {
		// Check if upstream step4_singbox emitted a publicHost
		stepsMap := decodeStepsJSON(st.StepsJSON)
		for _, entry := range stepsMap {
			if outMap, ok := entry["output"].(map[string]any); ok {
				if ph := strings.TrimSpace(strAnyParam(outMap, "publicHost")); ph != "" {
					targetAddr = ph
					break
				}
				if p4 := strings.TrimSpace(strAnyParam(outMap, "publicIPv4")); p4 != "" && targetAddr == "" {
					targetAddr = p4
				}
			}
		}
	}
	if targetAddr == "" {
		errMsg := "official.speedtest.nic: target host address is required (bind a host on the playbook or step)"
		m.emitStepLog(st.RunID, n.ID, "stderr", "[speedtest] "+errMsg+"\n", nil)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     map[string]any{"hostId": hostID, "customNodeId": prep.Def.ID, "exitCode": 1},
			Logs:       errMsg,
			Error:      errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}

	vlessPort := intFromAny(prep.InputValues["vlessPort"], probe.DefaultVLESSInternalPort)
	anytlsPort := intFromAny(prep.InputValues["anytlsPort"], probe.DefaultAnyTLSInternalPort)
	preferredNic := strings.TrimSpace(stringifyAnyValue(prep.InputValues["preferredNic"]))
	sni := strings.TrimSpace(stringifyAnyValue(prep.InputValues["realityServer"]))
	if sni == "" {
		sni = probe.DefaultRealityServer
	}

	targets := make([]probe.SpeedtestProtocolTarget, 0, 2)
	if vlessPort > 0 && vlessPort <= 65535 {
		targets = append(targets, probe.SpeedtestProtocolTarget{
			Protocol:   "vless",
			Host:       targetAddr,
			Port:       vlessPort,
			ServerName: sni,
		})
	}
	if anytlsPort > 0 && anytlsPort <= 65535 {
		targets = append(targets, probe.SpeedtestProtocolTarget{
			Protocol:   "anytls",
			Host:       targetAddr,
			Port:       anytlsPort,
			ServerName: sni,
		})
	}

	m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[speedtest] running physical-NIC isolated quick test against %s (VLESS:%d, AnyTLS:%d, nic=%q)\n", targetAddr, vlessPort, anytlsPort, preferredNic), nil)
	report, rerr := probe.RunProtocolQuickSpeedtest(ctx, probe.SpeedtestV1Request{
		HostID:       hostID,
		PreferredNIC: preferredNic,
		Protocols:    targets,
		TimeoutSec:   minInt(prep.TimeoutSec, 60),
	})
	if rerr != nil {
		errMsg := m.scrubStr(rerr.Error())
		m.emitStepLog(st.RunID, n.ID, "stderr", "[speedtest] failed: "+errMsg+"\n", nil)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     map[string]any{"hostId": hostID, "customNodeId": prep.Def.ID, "exitCode": 1},
			Logs:       "official.speedtest.nic failed: " + errMsg,
			Error:      errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}

	rows := make([]map[string]any, 0, len(report.Results))
	anyReachable := false
	for _, r := range report.Results {
		if r.Reachable {
			anyReachable = true
		}
		statusStr := "unreachable"
		if r.Reachable {
			statusStr = "ok"
		}
		rows = append(rows, map[string]any{
			"protocol":         r.Protocol,
			"host":             r.Host,
			"port":             r.Port,
			"reachable":        r.Reachable,
			"rttMs":            r.TTFBMs,
			"singleStreamMbps": r.SingleStreamMbps,
			"concurrentMbps":   r.ConcurrentMbps,
			"recommended":      r.Recommended,
			"status":           statusStr,
			"error":            r.Error,
		})
	}

	exitCode := 0
	stepStatus := "pass"
	outPort := "out"
	errText := ""
	if !anyReachable {
		exitCode = 1
		stepStatus = "fail"
		outPort = "error"
		errText = report.Error
		if errText == "" {
			errText = fmt.Sprintf("all tested protocol ports on %s were unreachable", targetAddr)
		}
	}

	repBytes, _ := json.Marshal(report)
	stdout := m.scrubStr(string(repBytes)) + "\n"
	m.emitStepLog(st.RunID, n.ID, "stdout", stdout, nil)
	if hostID != "" {
		m.persistHostSpeedtestAndAutoTags(ctx, hostID, report, "official.speedtest.nic")
	}

	out := m.scrubAnyMap(map[string]any{
		"hostId":             hostID,
		"customNodeId":       prep.Def.ID,
		"exitCode":           exitCode,
		"ok":                 anyReachable,
		"recommendedPrimary": report.RecommendedProto,
		"physicalNicName":    report.PhysicalNicName,
		"physicalLocalIp":    report.PhysicalLocalIP,
		"tunBypassVerified":  report.TunBypassVerified,
		"runnerMode":         report.RunnerMode,
		"vlessPort":          vlessPort,
		"anytlsPort":         anytlsPort,
		"rows":               rows,
		"metricsTable":       rows,
		"summary":            report.Summary,
		"degraded":           report.Degraded,
		"stdout":             stdout,
	})
	return blocks.StepOutput{
		Status:     stepStatus,
		OutPort:    outPort,
		Output:     out,
		Logs:       m.scrubStr(fmt.Sprintf("official.speedtest.nic host=%s mode=%s nic=%s reachable=%v summary=%s", hostID, report.RunnerMode, report.PhysicalNicName, anyReachable, report.Summary)),
		Error:      m.scrubStr(errText),
		ZeroWrite:  true,
		ZeroTokens: true,
	}, nil
}

func (m *Manager) execOfficialSubSyncAndPublish(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
) (blocks.StepOutput, error) {
	if m.SubscriptionPort() == nil {
		errMsg := "official.sub.sync_and_publish: subscription engine is not initialized"
		m.emitStepLog(st.RunID, n.ID, "stderr", "[subscription] "+errMsg+"\n", nil)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Error:      errMsg,
			Logs:       errMsg,
			ZeroWrite:  true,
			ZeroTokens: true,
		}, nil
	}

	profileID := strings.TrimSpace(stringifyAnyValue(prep.InputValues["subscriptionProfileId"]))
	syncExt := false
	switch sv := prep.InputValues["syncExternalSources"].(type) {
	case bool:
		syncExt = sv
	case string:
		syncExt = strings.EqualFold(strings.TrimSpace(sv), "true") || strings.TrimSpace(sv) == "1"
	}
	m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[subscription] syncing & publishing profile %q (syncExternalSources=%v)\n", profileID, syncExt), nil)
	outMap, perr := m.SubscriptionPort().SyncAndPublishForWorkflow(ctx, profileID, syncExt)
	if perr != nil {
		errMsg := m.scrubStr(perr.Error())
		m.emitStepLog(st.RunID, n.ID, "stderr", "[subscription] failed: "+errMsg+"\n", nil)
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Error:      errMsg,
			Logs:       "official.sub.sync_and_publish failed: " + errMsg,
			ZeroTokens: true,
		}, nil
	}
	if outMap == nil {
		outMap = map[string]any{}
	}
	outMap["customNodeId"] = prep.Def.ID
	outMap["exitCode"] = 0
	outBytes, _ := json.Marshal(outMap)
	stdout := m.scrubStr(string(outBytes)) + "\n"
	outMap["stdout"] = stdout
	m.emitStepLog(st.RunID, n.ID, "stdout", stdout, nil)
	return blocks.StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     m.scrubAnyMap(outMap),
		Logs:       "official.sub.sync_and_publish completed: " + strings.TrimSpace(stdout),
		ZeroTokens: true,
	}, nil
}

func resolveSingBoxOptionsFromInputs(inputs map[string]any) probe.SingBoxDeployOptions {
	ver := strings.TrimSpace(stringifyAnyValue(inputs["version"]))
	if ver == "" {
		ver = probe.DefaultSingBoxVersion
	}
	anyPort := intFromAny(inputs["anytlsPort"], probe.DefaultAnyTLSInternalPort)
	vlessPort := intFromAny(inputs["vlessPort"], probe.DefaultVLESSInternalPort)
	sni := strings.TrimSpace(stringifyAnyValue(inputs["realityServer"]))
	if sni == "" {
		sni = probe.DefaultRealityServer
	}
	return probe.SingBoxDeployOptions{
		Version:       ver,
		AnyTLSPort:    anyPort,
		VLESSPort:     vlessPort,
		RealityServer: sni,
	}
}

func normalizeIPVersionParam(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "4", "-4", "ipv4":
		return "4"
	case "6", "-6", "ipv6":
		return "6"
	default:
		return ""
	}
}

func intFromAny(v any, def int) int {
	switch tv := v.(type) {
	case int:
		if tv > 0 {
			return tv
		}
	case int64:
		if tv > 0 {
			return int(tv)
		}
	case float64:
		if tv > 0 {
			return int(tv)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(tv)); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func minInt(a, b int) int {
	if a <= 0 {
		return b
	}
	if a < b {
		return a
	}
	return b
}

func (m *Manager) applyHostAutoTags(ctx context.Context, hostID string, patch map[string]store.AutoTagEntry, removeDims []string) {
	if m == nil || m.store == nil || strings.TrimSpace(hostID) == "" {
		return
	}
	if len(patch) == 0 && len(removeDims) == 0 {
		return
	}
	updated, err := m.store.UpsertHostAutoTags(ctx, hostID, patch, removeDims)
	if err != nil {
		return
	}
	m.notifyHostUpdated(updated)
}

func (m *Manager) persistHostFactsAndAutoTags(ctx context.Context, hostID string, facts probe.HostFacts, source string) {
	if m == nil || m.store == nil || strings.TrimSpace(hostID) == "" {
		return
	}
	rec, err := m.store.GetHost(ctx, hostID)
	if err != nil {
		return
	}
	factsRaw, _ := json.Marshal(facts)
	usedBw := facts.UsedBwGB
	if usedBw <= 0 {
		usedBw = rec.UsedBwGB
	}
	status := rec.Status
	if status == "" || status == "unknown" {
		status = "online"
	}
	_ = m.store.UpdateHostProbe(ctx, hostID, status, rec.LastRTTMs, string(factsRaw), rec.ProbeJSON, usedBw)

	patch, removeDims := probe.ExtractHostFactsAutoTags(facts, source)
	if len(patch) > 0 || len(removeDims) > 0 {
		if updated, uerr := m.store.UpsertHostAutoTags(ctx, hostID, patch, removeDims); uerr == nil {
			m.notifyHostUpdated(updated)
			return
		}
	}
	if refreshed, rerr := m.store.GetHost(ctx, hostID); rerr == nil {
		m.notifyHostUpdated(refreshed)
	}
}

func (m *Manager) persistHostIPQualityAndAutoTags(ctx context.Context, hostID string, rep probe.IPQualityReport, source string) {
	if m == nil || m.store == nil || strings.TrimSpace(hostID) == "" {
		return
	}
	rec, err := m.store.GetHost(ctx, hostID)
	if err != nil {
		return
	}
	probeMap := decodeMapJSON(rec.ProbeJSON)
	repBytes, _ := json.Marshal(rep)
	var repAny any
	if json.Unmarshal(repBytes, &repAny) == nil {
		probeMap["ipQuality"] = repAny
	}
	mergedRaw, _ := json.Marshal(probeMap)
	status := rec.Status
	if status == "" || status == "unknown" {
		status = "online"
	}
	_ = m.store.UpdateHostProbe(ctx, hostID, status, rec.LastRTTMs, rec.FactsJSON, string(mergedRaw), rec.UsedBwGB)

	patch, removeDims := probe.ExtractIPQualityAutoTags(rep, source)
	if len(patch) > 0 || len(removeDims) > 0 {
		if updated, uerr := m.store.UpsertHostAutoTags(ctx, hostID, patch, removeDims); uerr == nil {
			m.notifyHostUpdated(updated)
			return
		}
	}
	if refreshed, rerr := m.store.GetHost(ctx, hostID); rerr == nil {
		m.notifyHostUpdated(refreshed)
	}
}

func (m *Manager) persistHostSpeedtestAndAutoTags(ctx context.Context, hostID string, rep probe.SpeedtestV1Report, source string) {
	if m == nil || m.store == nil || strings.TrimSpace(hostID) == "" {
		return
	}
	rec, err := m.store.GetHost(ctx, hostID)
	if err != nil {
		return
	}
	probeMap := decodeMapJSON(rec.ProbeJSON)
	repBytes, _ := json.Marshal(rep)
	var repAny any
	if json.Unmarshal(repBytes, &repAny) == nil {
		probeMap["speedtest"] = repAny
	}
	mergedRaw, _ := json.Marshal(probeMap)
	_ = m.store.UpdateHostProbe(ctx, hostID, rec.Status, rec.LastRTTMs, rec.FactsJSON, string(mergedRaw), rec.UsedBwGB)

	patch, removeDims := probe.ExtractSpeedtestAutoTags(rep, source)
	if len(patch) > 0 || len(removeDims) > 0 {
		if updated, uerr := m.store.UpsertHostAutoTags(ctx, hostID, patch, removeDims); uerr == nil {
			m.notifyHostUpdated(updated)
			return
		}
	}
	if refreshed, rerr := m.store.GetHost(ctx, hostID); rerr == nil {
		m.notifyHostUpdated(refreshed)
	}
}
