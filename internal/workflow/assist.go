package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/agent"
	"routehelm/internal/probe"
	"routehelm/internal/vault"
)

var reAssistPlaintextSecret = regexp.MustCompile(`(?i)(` +
	`sshpass\s+-p\s+\S+` +
	`|\b(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?token|auth[_-]?token|private[_-]?key)\s*[:=]\s*['"]?(?:[^\s'"${}]{4,})` +
	`|Authorization:\s*Bearer\s+\S{6,}` +
	`)`)

// scrubPlaintextPreserveVaultRefs scrubs both live Vault secrets and static secret patterns
// (Bearer tokens, sk-*, PEM keys, inline PASSWORD=/TOKEN= assignments) while keeping valid
// opaque vault://<scope>/<id> handles intact so workflows remain executable without secrets.
func (m *Manager) scrubPlaintextPreserveVaultRefs(s string) string {
	if s == "" {
		return ""
	}
	out := m.scrubStr(s)
	out = (&vault.Vault{}).ScrubText(out)
	out = reAssistPlaintextSecret.ReplaceAllStringFunc(out, func(match string) string {
		if strings.Contains(strings.ToLower(match), "vault://") {
			return match
		}
		if idx := strings.IndexAny(match, ":="); idx > 0 {
			return match[:idx+1] + "[REDACTED]"
		}
		return "[REDACTED]"
	})
	return out
}

// GenerateStepFromPrompt synthesizes a transparent, executable playbook step from plain language,
// adapting to the target host's OS/service manager (systemd vs OpenRC/Alpine) when available.
// Uses optional LLM assistance when configured, with fast deterministic fallback and mandatory
// static risk re-classification (never trusting self-reported risk, never emitting plaintext secrets).
func (m *Manager) GenerateStepFromPrompt(ctx context.Context, req GenerateStepRequest) (GenerateStepDraft, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return GenerateStepDraft{}, fmt.Errorf("prompt cannot be empty")
	}

	targetHostID := strings.TrimSpace(req.TargetHostID)
	if targetHostID == "" && len(req.HostIDs) > 0 {
		targetHostID = strings.TrimSpace(req.HostIDs[0])
	}

	targetOS := "Linux"
	serviceMgr := "systemd"
	isAlpine := false
	if targetHostID != "" && m != nil && m.store != nil {
		if h, err := m.store.GetHost(ctx, targetHostID); err == nil {
			var facts probe.HostFacts
			if strings.TrimSpace(h.FactsJSON) != "" && h.FactsJSON != "{}" && json.Unmarshal([]byte(h.FactsJSON), &facts) == nil {
				if strings.TrimSpace(facts.OS) != "" {
					targetOS = strings.TrimSpace(facts.OS)
				}
				if strings.TrimSpace(facts.ServiceManager) != "" {
					serviceMgr = strings.TrimSpace(facts.ServiceManager)
				}
				if strings.Contains(strings.ToLower(facts.OS), "alpine") || strings.EqualFold(facts.ServiceManager, "openrc") {
					isAlpine = true
					serviceMgr = "openrc"
				}
			}
		}
	}

	// Optional bounded LLM generation when Agent has an enabled provider
	if draft, ok := m.tryLLMGenerateStep(ctx, prompt, targetHostID, targetOS, serviceMgr, req.Locale); ok {
		return m.finalizeGeneratedStepDraft(draft, targetOS), nil
	}

	// Fast deterministic host-OS-aware synthesizer
	draft := synthesizeDeterministicStep(prompt, targetHostID, targetOS, serviceMgr, isAlpine, req.Locale)
	return m.finalizeGeneratedStepDraft(draft, targetOS), nil
}

func (m *Manager) tryLLMGenerateStep(ctx context.Context, prompt, hostID, targetOS, serviceMgr, locale string) (GenerateStepDraft, bool) {
	if m == nil || m.agentMgr == nil || m.cfg == nil {
		return GenerateStepDraft{}, false
	}
	settings := m.cfg.Get()
	hasProvider := false
	for _, p := range settings.Agent.Providers {
		if p.Enabled && strings.TrimSpace(p.Endpoint) != "" {
			hasProvider = true
			break
		}
	}
	if !hasProvider {
		return GenerateStepDraft{}, false
	}

	llmCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	sysPrompt := fmt.Sprintf(
		"Convert the user's ops request into ONE safe playbook step JSON object: "+
			`{"label":"short title","type":"ssh.exec|sftp.render|connector.http|ai.step","script":"posix shell command (when ssh.exec)","remotePath":"(when sftp.render)","template":"(when sftp.render)","promptTemplate":"(when ai.step)","stopOnFalse":false,"explanation":"plain explanation"}. `+
			"Target host OS: %s, serviceManager: %s. NEVER include plaintext secrets or passwords; use env vars or vault:// placeholders. User request: %s",
		targetOS, serviceMgr, prompt,
	)
	res, err := m.agentMgr.RunWorkflowAIStep(llmCtx, agent.WorkflowAIStepRequest{
		WorkflowID:   "generate_step",
		WorkflowName: "Generate Step",
		RunID:        "gen_" + uuid.NewString()[:8],
		NodeID:       "gen",
		Prompt:       sysPrompt,
		MaxToolSteps: 0,
	})
	if err != nil {
		return GenerateStepDraft{}, false
	}

	var parsed struct {
		Label          string `json:"label"`
		Type           string `json:"type"`
		Script         string `json:"script"`
		RemotePath     string `json:"remotePath"`
		Template       string `json:"template"`
		PromptTemplate string `json:"promptTemplate"`
		StopOnFalse    bool   `json:"stopOnFalse"`
		Explanation    string `json:"explanation"`
	}
	if res.JSON != nil {
		if b, merr := json.Marshal(res.JSON); merr == nil {
			_ = json.Unmarshal(b, &parsed)
		}
	}
	if parsed.Type == "" && strings.TrimSpace(res.Text) != "" {
		raw := strings.TrimSpace(res.Text)
		if s := strings.IndexByte(raw, '{'); s >= 0 {
			if e := strings.LastIndexByte(raw, '}'); e > s {
				_ = json.Unmarshal([]byte(raw[s:e+1]), &parsed)
			}
		}
	}
	switch parsed.Type {
	case "ssh.exec":
		if strings.TrimSpace(parsed.Script) == "" {
			return GenerateStepDraft{}, false
		}
		n := NormalizeNode(Node{
			ID:     "step_" + uuid.NewString()[:8],
			Type:   "ssh.exec",
			Label:  fallbackStr(parsed.Label, truncateOneLine(prompt, 32)),
			Target: "host",
			Config: map[string]any{"script": strings.TrimSpace(parsed.Script), "timeoutSec": 60},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     fallbackStr(parsed.Explanation, n.Label),
			Explanation: fallbackStr(parsed.Explanation, n.Label),
			Command:     strings.TrimSpace(parsed.Script),
			UsedLLM:     true,
		}, true
	case "sftp.render":
		if strings.TrimSpace(parsed.RemotePath) == "" {
			return GenerateStepDraft{}, false
		}
		n := NormalizeNode(Node{
			ID:     "step_" + uuid.NewString()[:8],
			Type:   "sftp.render",
			Label:  fallbackStr(parsed.Label, truncateOneLine(prompt, 32)),
			Target: "host",
			Config: map[string]any{"remotePath": strings.TrimSpace(parsed.RemotePath), "template": parsed.Template},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     fallbackStr(parsed.Explanation, n.Label),
			Explanation: fallbackStr(parsed.Explanation, n.Label),
			Command:     strings.TrimSpace(parsed.RemotePath),
			UsedLLM:     true,
		}, true
	case "ai.step":
		n := NormalizeNode(Node{
			ID:     "step_" + uuid.NewString()[:8],
			Type:   "ai.step",
			Label:  fallbackStr(parsed.Label, locStr(locale, "AI 智能判断与汇总", "AI Judge & Summary")),
			Target: "ai",
			Config: map[string]any{
				"promptTemplate": fallbackStr(parsed.PromptTemplate, prompt),
				"stopOnFalse":    parsed.StopOnFalse,
			},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     fallbackStr(parsed.Explanation, n.Label),
			Explanation: fallbackStr(parsed.Explanation, n.Label),
			UsedLLM:     true,
		}, true
	default:
		return GenerateStepDraft{}, false
	}
}

func synthesizeDeterministicStep(prompt, hostID, targetOS, serviceMgr string, isAlpine bool, locale string) GenerateStepDraft {
	low := strings.ToLower(prompt)
	nodeID := "step_" + uuid.NewString()[:8]

	svcName := detectServiceNameFromPrompt(low)
	restartCmd := func(svc string) string {
		if isAlpine {
			return fmt.Sprintf("rc-service %s restart && rc-service %s status", svc, svc)
		}
		return fmt.Sprintf("systemctl restart %s && systemctl is-active %s", svc, svc)
	}
	reloadCmd := func(svc string) string {
		if isAlpine {
			return fmt.Sprintf("rc-service %s reload || rc-service %s restart", svc, svc)
		}
		return fmt.Sprintf("systemctl reload %s || systemctl restart %s", svc, svc)
	}
	statusCmd := func(svc string) string {
		if isAlpine {
			return fmt.Sprintf("rc-service %s status 2>&1 || true", svc)
		}
		return fmt.Sprintf("systemctl status %s --no-pager -n 20 2>&1 || true", svc)
	}

	switch {
	case strings.Contains(low, "ai") && (strings.Contains(low, "判断") || strings.Contains(low, "总结") || strings.Contains(low, "汇总") || strings.Contains(low, "judge") || strings.Contains(low, "summar") || strings.Contains(low, "analy")):
		stopOnFalse := strings.Contains(low, "停止") || strings.Contains(low, "中断") || strings.Contains(low, "stop") || strings.Contains(low, "判断")
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ai.step",
			Label:  locStr(locale, "AI 判断与汇总", "AI Judge & Summary"),
			Target: "ai",
			Config: map[string]any{
				"promptTemplate": prompt,
				"stopOnFalse":    stopOnFalse,
				"maxToolSteps":   2,
			},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, "根据上游输出执行 AI 判断与汇总", "Evaluate upstream outputs with AI and summarize"),
			Explanation: locStr(locale, "此步骤按需调用模型判断条件或整理报告，默认不修改主机文件。", "Invokes AI on demand to judge results or summarize outputs without mutating hosts."),
		}

	case strings.Contains(low, "重启") || strings.Contains(low, "restart"):
		cmd := restartCmd(svcName)
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ssh.exec",
			Label:  locStr(locale, fmt.Sprintf("重启 %s 服务", svcName), fmt.Sprintf("Restart %s service", svcName)),
			Target: "host",
			Config: map[string]any{"script": cmd, "timeoutSec": 45},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, fmt.Sprintf("在主机上重启 %s 并确认处于运行状态", svcName), fmt.Sprintf("Restart %s and confirm active state", svcName)),
			Explanation: locStr(locale, fmt.Sprintf("已按目标主机服务管理器（%s）生成重启命令；涉及服务变更，归为写操作。", serviceMgr), fmt.Sprintf("Generated restart command for %s; classified as write action.", serviceMgr)),
			Command:     cmd,
		}

	case strings.Contains(low, "重载") || strings.Contains(low, "reload"):
		cmd := reloadCmd(svcName)
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ssh.exec",
			Label:  locStr(locale, fmt.Sprintf("重载 %s 配置", svcName), fmt.Sprintf("Reload %s config", svcName)),
			Target: "host",
			Config: map[string]any{"script": cmd, "timeoutSec": 45},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, fmt.Sprintf("平滑重载 %s 配置（不支持时回退重启）", svcName), fmt.Sprintf("Gracefully reload %s config (fallback restart)", svcName)),
			Explanation: locStr(locale, fmt.Sprintf("已按 %s 生成平滑重载命令；涉及运行服务变更，归为写操作。", serviceMgr), fmt.Sprintf("Generated reload command for %s; classified as write action.", serviceMgr)),
			Command:     cmd,
		}

	case strings.Contains(low, "清理") || strings.Contains(low, "clean") || strings.Contains(low, "vacuum") || strings.Contains(low, "释放空间"):
		cmd := "journalctl --vacuum-size=200M 2>/dev/null || true; df -h /"
		if isAlpine {
			cmd = "find /var/log -name '*.gz' -mtime +14 -delete 2>/dev/null || true; df -h /"
		}
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ssh.exec",
			Label:  locStr(locale, "清理历史日志并检查磁盘", "Clean old logs & check disk"),
			Target: "host",
			Config: map[string]any{"script": cmd, "timeoutSec": 60},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, "回收超额系统日志并输出清理后的磁盘余量", "Trim excess logs and report remaining disk space"),
			Explanation: locStr(locale, "会清理旧日志释放空间，归为写操作；执行前需通过信任总览确认。", "Removes old logs to free disk space; classified as write action."),
			Command:     cmd,
		}

	case strings.Contains(low, "日志") || strings.Contains(low, "log") || strings.Contains(low, "journal"):
		cmd := fmt.Sprintf("journalctl -u %s -n 80 --no-pager 2>/dev/null || tail -n 80 /var/log/messages /var/log/syslog 2>/dev/null || true", svcName)
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ssh.exec",
			Label:  locStr(locale, fmt.Sprintf("查看 %s 最近日志", svcName), fmt.Sprintf("Tail recent %s logs", svcName)),
			Target: "host",
			Config: map[string]any{"script": cmd, "timeoutSec": 30},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, fmt.Sprintf("只读拉取 %s 最近 80 行运行日志", svcName), fmt.Sprintf("Read last 80 log lines for %s", svcName)),
			Explanation: locStr(locale, "纯只读拉取日志，不会修改主机状态。", "Strictly read-only log inspection."),
			Command:     cmd,
		}

	case strings.Contains(low, "端口") || strings.Contains(low, "port") || strings.Contains(low, "监听") || strings.Contains(low, "listen"):
		cmd := "ss -ltnup 2>/dev/null || netstat -ltnup 2>/dev/null || ss -ltn"
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ssh.exec",
			Label:  locStr(locale, "检查监听端口与进程", "Inspect listening ports"),
			Target: "host",
			Config: map[string]any{"script": cmd, "timeoutSec": 30},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, "只读列出主机当前监听的 TCP/UDP 端口", "List currently listening TCP/UDP sockets"),
			Explanation: locStr(locale, "纯只读网络端口检查，零写入风险。", "Strictly read-only port listing."),
			Command:     cmd,
		}

	case strings.Contains(low, "磁盘") || strings.Contains(low, "内存") || strings.Contains(low, "负载") || strings.Contains(low, "disk") || strings.Contains(low, "memory") || strings.Contains(low, "cpu") || strings.Contains(low, "资源"):
		cmd := "uptime && free -m && df -hP /"
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ssh.exec",
			Label:  locStr(locale, "检查磁盘、内存与负载", "Check disk, memory & load"),
			Target: "host",
			Config: map[string]any{"script": cmd, "timeoutSec": 30},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, "只读采集 CPU 负载、内存占用与根分区磁盘余量", "Collect uptime load, memory usage, and root disk free space"),
			Explanation: locStr(locale, "纯只读资源巡检命令，可直接自动执行。", "Strictly read-only resource check."),
			Command:     cmd,
		}

	case strings.Contains(low, "状态") || strings.Contains(low, "status") || strings.Contains(low, "健康") || strings.Contains(low, "health"):
		cmd := statusCmd(svcName)
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ssh.exec",
			Label:  locStr(locale, fmt.Sprintf("检查 %s 运行状态", svcName), fmt.Sprintf("Check %s service status", svcName)),
			Target: "host",
			Config: map[string]any{"script": cmd, "timeoutSec": 30},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, fmt.Sprintf("只读检查 %s 服务运行状态", svcName), fmt.Sprintf("Check %s service status", svcName)),
			Explanation: locStr(locale, fmt.Sprintf("按 %s 生成只读状态检查命令，零写入风险。", serviceMgr), fmt.Sprintf("Generated read-only status check for %s.", serviceMgr)),
			Command:     cmd,
		}

	case strings.Contains(low, "写入") || strings.Contains(low, "配置") || strings.Contains(low, "write file") || strings.Contains(low, "config file"):
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "sftp.render",
			Label:  locStr(locale, "写入远端配置文件", "Write remote config file"),
			Target: "host",
			Config: map[string]any{
				"remotePath": "/etc/app/config.conf",
				"template":   "# Generated from playbook prompt\n",
			},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, "通过 SFTP 原子写入远端配置文件（自动备份）", "Atomically write remote config file via SFTP with auto-backup"),
			Explanation: locStr(locale, "写入远端文件会在覆盖前自动备份旧版本，归为写操作。", "Atomically writes target file with automatic backup; classified as write action."),
			Command:     "/etc/app/config.conf",
		}

	default:
		cmd := "uname -srm && uptime && df -hP / && free -m"
		n := NormalizeNode(Node{
			ID:     nodeID,
			Type:   "ssh.exec",
			Label:  truncateOneLine(prompt, 32),
			Target: "host",
			Config: map[string]any{"script": cmd, "timeoutSec": 45},
		})
		return GenerateStepDraft{
			Node:        n,
			Summary:     locStr(locale, "已生成基础主机诊断命令，可在下方按需微调", "Generated a safe baseline host diagnostic command; edit as needed"),
			Explanation: locStr(locale, fmt.Sprintf("已适配目标主机（%s），默认采用安全只读诊断命令。", targetOS), fmt.Sprintf("Adapted for %s using a safe read-only diagnostic baseline.", targetOS)),
			Command:     cmd,
		}
	}
}

func detectServiceNameFromPrompt(low string) string {
	for _, svc := range []string{"sing-box", "nginx", "caddy", "docker", "xray", "cf-probe", "sshd", "redis", "postgres", "postgresql", "mysql", "mariadb"} {
		if strings.Contains(low, svc) {
			return svc
		}
	}
	return "sing-box"
}

func (m *Manager) finalizeGeneratedStepDraft(d GenerateStepDraft, targetOS string) GenerateStepDraft {
	d.Node = NormalizeNode(d.Node)
	d.TargetOS = targetOS
	// Scrub every generated field so zero plaintext secrets ever survive (preserving opaque vault:// refs)!
	d.Summary = m.scrubPlaintextPreserveVaultRefs(d.Summary)
	d.Explanation = m.scrubPlaintextPreserveVaultRefs(d.Explanation)
	d.Command = m.scrubPlaintextPreserveVaultRefs(d.Command)
	if d.Node.Config != nil {
		if sc, ok := d.Node.Config["script"].(string); ok {
			d.Node.Config["script"] = m.scrubPlaintextPreserveVaultRefs(sc)
		}
		if tpl, ok := d.Node.Config["template"].(string); ok {
			d.Node.Config["template"] = m.scrubPlaintextPreserveVaultRefs(tpl)
		}
	}
	// Mandatory static risk classification (NEVER trust LLM self-reported risk!)
	switch d.Node.Type {
	case "ssh.exec":
		cmd := strAnyParam(d.Node.Config, "script")
		if isReadOnlySSHScript(cmd) {
			d.RiskLevel = "read_only"
		} else {
			d.RiskLevel = "write_confirm"
		}
	case "sftp.render":
		d.RiskLevel = "write_confirm"
	case "local.exec":
		d.RiskLevel = "local_confirm"
	case "connector.http":
		meth := strings.ToUpper(strings.TrimSpace(strAnyParam(d.Node.Config, "method")))
		if meth == "" || meth == "GET" || meth == "HEAD" || meth == "OPTIONS" {
			d.RiskLevel = "read_only"
		} else {
			d.RiskLevel = "write_confirm"
		}
	default:
		d.RiskLevel = "read_only"
	}
	return d
}

// DistillWorkflowFromSession inspects an Agent chat session's persisted tool executions,
// keeps ONLY real succeeded operational steps (filtering failed/rejected trials & read-only
// exploration noise), abstracts operated hosts to playbook TargetHostIDs/HostSelector,
// preserves vault:// references with zero plaintext secrets, and saves a reviewable draft workflow
// (IsDraftFromChat=true, TrustedDigest="", emitting workflow:updated).
func (m *Manager) DistillWorkflowFromSession(ctx context.Context, req DistillWorkflowRequest) (DistillWorkflowResult, error) {
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		return DistillWorkflowResult{}, fmt.Errorf("sessionId is required to distill workflow")
	}
	if m == nil || m.store == nil {
		return DistillWorkflowResult{}, fmt.Errorf("store unavailable")
	}

	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return DistillWorkflowResult{}, fmt.Errorf("load chat session messages: %w", err)
	}

	// Collect tool-call args by toolCallId + succeeded tool-results + completed HITL approval-requests
	callArgsByID := make(map[string]map[string]any)
	callNameByID := make(map[string]string)

	type distilledOp struct {
		toolName   string
		hostIDs    []string
		command    string
		remotePath string
		content    string
		connID     string
		httpMethod string
		httpPath   string
		profileID  string
		summary    string
	}
	var ops []distilledOp
	filteredNoise := 0
	seenReadOnlyDedup := make(map[string]bool)

	for _, msg := range msgs {
		if strings.TrimSpace(msg.PartsJSON) == "" || msg.PartsJSON == "[]" {
			continue
		}
		var parts []agent.UIMessagePart
		if json.Unmarshal([]byte(msg.PartsJSON), &parts) != nil {
			continue
		}
		for _, p := range parts {
			switch p.Type {
			case "tool-call":
				if p.ToolCallID != "" {
					callArgsByID[p.ToolCallID] = p.Args
					callNameByID[p.ToolCallID] = p.ToolName
				}
			case "tool-result":
				tName := strings.TrimSpace(p.ToolName)
				if tName == "" {
					tName = callNameByID[p.ToolCallID]
				}
				args := callArgsByID[p.ToolCallID]
				if strings.EqualFold(p.Status, "error") || strings.EqualFold(p.Status, "failed") || !isToolResultSucceeded(p.Result) {
					filteredNoise++
					continue
				}
				op, keep := extractDistilledOpFromTool(tName, args, p.Result)
				if !keep {
					filteredNoise++
					continue
				}
				if op.toolName == "ssh_exec" && isReadOnlySSHScript(op.command) {
					dedupKey := strings.TrimSpace(op.command)
					if seenReadOnlyDedup[dedupKey] {
						filteredNoise++
						continue
					}
					seenReadOnlyDedup[dedupKey] = true
				}
				ops = append(ops, op)

			case "approval-request":
				if !strings.EqualFold(p.ApprovalStatus, "completed") && !strings.EqualFold(p.ApprovalStatus, "approved") {
					filteredNoise++
					continue
				}
				op, keep := extractDistilledOpFromApproval(p)
				if !keep {
					filteredNoise++
					continue
				}
				ops = append(ops, op)
			}
		}
	}

	if len(ops) == 0 {
		return DistillWorkflowResult{}, fmt.Errorf("%s", locStr(req.Locale,
			"当前对话中尚未发现可固化的成功运维操作，请先在对话中完成至少一次有效操作后再使用 /flow",
			"No succeeded operational steps found in this chat session to distill into a playbook",
		))
	}

	// Collect all distinct operated hosts across retained ops
	hostSet := make(map[string]bool)
	var allHostIDs []string
	for _, op := range ops {
		for _, hid := range op.hostIDs {
			clean := strings.TrimSpace(hid)
			if clean != "" && !hostSet[clean] {
				hostSet[clean] = true
				allHostIDs = append(allHostIDs, clean)
			}
		}
	}

	// Build clean linear playbook Definition (trg_form -> step_1 -> step_2 -> ...)
	nodes := []Node{
		{
			ID:       "trg_form",
			Type:     "trigger.form",
			Label:    locStr(req.Locale, "手动触发启动", "Manual Trigger"),
			Target:   "memory",
			Position: Point2D{X: 40, Y: 40},
			Config:   map[string]any{},
		},
	}
	edges := make([]Edge, 0, len(ops))
	previews := make([]DistillStepPreview, 0, len(ops))
	prevID := "trg_form"

	for idx, op := range ops {
		stepID := fmt.Sprintf("step_%d", idx+1)
		var n Node
		risk := "read_only"
		stepSum := op.summary

		// If multiple distinct hosts exist in the session and this op targeted a specific subset != allHostIDs,
		// pin Node.HostID; otherwise inherit playbook TargetHostIDs cleanly!
		stepHostOverride := ""
		if len(allHostIDs) > 1 && len(op.hostIDs) == 1 {
			stepHostOverride = op.hostIDs[0]
		}

		switch op.toolName {
		case "vps_facts_read":
			n = Node{
				ID:           stepID,
				Type:         CustomNodeType,
				CustomNodeID: "official.host.facts",
				HostID:       stepHostOverride,
				Label:        locStr(req.Locale, "采集主机基本信息", "Collect Host Profile"),
				Target:       "host",
				Position:     Point2D{X: 40, Y: float64(180 + idx*140)},
				Config:       map[string]any{"customNodeId": "official.host.facts"},
			}
			risk = "read_only"
			if stepSum == "" {
				stepSum = locStr(req.Locale, "只读采集主机系统、资源与网络画像", "Collect read-only host OS, resource, and network facts")
			}

		case "probe_deploy":
			n = Node{
				ID:           stepID,
				Type:         CustomNodeType,
				CustomNodeID: "official.probe.cfsm",
				HostID:       stepHostOverride,
				Label:        locStr(req.Locale, "部署轻量监控探针", "Deploy Lightweight Probe"),
				Target:       "host",
				Position:     Point2D{X: 40, Y: float64(180 + idx*140)},
				Config:       map[string]any{"customNodeId": "official.probe.cfsm"},
			}
			risk = "write_confirm"
			if stepSum == "" {
				stepSum = locStr(req.Locale, "部署轻量单向 Go 探针 (cfsm-agent)", "Deploy lightweight unidirectional cfsm-agent probe")
			}

		case "subscription_publish":
			profID := fallbackStr(op.profileID, "sp_mobile_main")
			n = Node{
				ID:           stepID,
				Type:         CustomNodeType,
				CustomNodeID: "official.sub.sync_and_publish",
				Label:        locStr(req.Locale, "同步并发布订阅方案", "Sync & Publish Subscription"),
				Target:       "memory",
				Position:     Point2D{X: 40, Y: float64(180 + idx*140)},
				Config: map[string]any{
					"customNodeId":          "official.sub.sync_and_publish",
					"subscriptionProfileId": profID,
				},
			}
			risk = "write_confirm"
			if stepSum == "" {
				stepSum = locStr(req.Locale, fmt.Sprintf("同步节点池并发布订阅方案 %s", profID), fmt.Sprintf("Sync pool and publish subscription %s", profID))
			}

		case "sftp_write":
			cleanPath := m.scrubPlaintextPreserveVaultRefs(op.remotePath)
			cleanContent := m.scrubPlaintextPreserveVaultRefs(op.content)
			n = Node{
				ID:       stepID,
				Type:     "sftp.render",
				HostID:   stepHostOverride,
				Label:    locStr(req.Locale, fmt.Sprintf("写入 %s", truncateOneLine(cleanPath, 26)), fmt.Sprintf("Write %s", truncateOneLine(cleanPath, 26))),
				Target:   "host",
				Position: Point2D{X: 40, Y: float64(180 + idx*140)},
				Config: map[string]any{
					"remotePath": cleanPath,
					"template":   cleanContent,
				},
			}
			risk = "write_confirm"
			if stepSum == "" {
				stepSum = locStr(req.Locale, fmt.Sprintf("原子写入远端文件 %s", cleanPath), fmt.Sprintf("Atomically write %s", cleanPath))
			}

		case "connector_http":
			meth := fallbackStr(strings.ToUpper(op.httpMethod), "GET")
			hp := m.scrubPlaintextPreserveVaultRefs(fallbackStr(op.httpPath, "/"))
			n = Node{
				ID:       stepID,
				Type:     "connector.http",
				Label:    fmt.Sprintf("%s %s", meth, truncateOneLine(hp, 24)),
				Target:   "connector",
				Position: Point2D{X: 40, Y: float64(180 + idx*140)},
				Config: map[string]any{
					"connectorId": op.connID,
					"method":      meth,
					"path":        hp,
				},
			}
			if meth != "GET" && meth != "HEAD" && meth != "OPTIONS" {
				risk = "write_confirm"
			}
			if stepSum == "" {
				stepSum = fmt.Sprintf("%s %s (%s)", meth, hp, op.connID)
			}

		default: // ssh_exec
			cleanCmd := m.scrubPlaintextPreserveVaultRefs(op.command)
			if !isReadOnlySSHScript(cleanCmd) {
				risk = "write_confirm"
			}
			lbl := deriveConciseCommandLabel(cleanCmd, req.Locale)
			n = Node{
				ID:       stepID,
				Type:     "ssh.exec",
				HostID:   stepHostOverride,
				Label:    lbl,
				Target:   "host",
				Position: Point2D{X: 40, Y: float64(180 + idx*140)},
				Config: map[string]any{
					"script":     cleanCmd,
					"timeoutSec": 60,
				},
			}
			if stepSum == "" {
				stepSum = lbl
			}
		}

		nodes = append(nodes, NormalizeNode(n))
		edges = append(edges, Edge{
			ID:           fmt.Sprintf("e_distill_%d", idx+1),
			Source:       prevID,
			SourceHandle: "out",
			Target:       stepID,
		})
		previews = append(previews, DistillStepPreview{
			NodeID:    stepID,
			Label:     n.Label,
			Type:      n.Type,
			RiskLevel: risk,
			Summary:   m.scrubPlaintextPreserveVaultRefs(stepSum),
		})
		prevID = stepID
	}

	wfName := strings.TrimSpace(req.Name)
	if wfName == "" && strings.TrimSpace(req.Prompt) != "" {
		wfName = truncateOneLine(strings.TrimSpace(req.Prompt), 40)
	}
	if wfName == "" {
		wfName = locStr(req.Locale, "对话提纯流程草稿", "Chat Distilled Playbook Draft")
	}

	var sel *HostSelector
	if len(allHostIDs) > 0 {
		sel = &HostSelector{
			Mode:    "static",
			HostIDs: append([]string(nil), allHostIDs...),
		}
	}

	draftDef := Definition{
		ID:                "wf_" + uuid.NewString()[:12],
		Version:           2,
		Name:              wfName,
		Description:       locStr(req.Locale, fmt.Sprintf("从对话会话提纯生成（保留 %d 个有效步骤，过滤 %d 条探索噪音）", len(ops), filteredNoise), fmt.Sprintf("Distilled from chat session (%d retained step(s), %d noise filtered)", len(ops), filteredNoise)),
		DefaultMode:       "parallel",
		DefaultFailPolicy: "continue_on_error",
		TargetHostIDs:     allHostIDs,
		HostSelector:      sel,
		BatchFirstGuard:   len(allHostIDs) > 1,
		IsDraftFromChat:   true,
		TrustedDigest:     "",
		TrustedAt:         "",
		Nodes:             nodes,
		Edges:             edges,
	}

	saved, err := m.SaveWorkflow(ctx, draftDef)
	if err != nil {
		return DistillWorkflowResult{}, err
	}
	boundHosts, _ := m.lookupResolvedHosts(ctx, allHostIDs, true, req.Locale)
	if boundHosts == nil {
		boundHosts = []ResolvedHostTarget{}
	}

	return DistillWorkflowResult{
		Workflow:           saved,
		WorkflowID:         saved.ID,
		WorkflowName:       saved.Name,
		RetainedStepCount:  len(ops),
		FilteredNoiseCount: filteredNoise,
		BoundHosts:         boundHosts,
		Steps:              previews,
		Summary: locStr(req.Locale,
			fmt.Sprintf("已从对话提纯生成草稿流程「%s」（保留 %d 步，过滤 %d 条噪音）", saved.Name, len(ops), filteredNoise),
			fmt.Sprintf("Distilled draft playbook \"%s\" (%d steps retained, %d noise filtered)", saved.Name, len(ops), filteredNoise),
		),
	}, nil
}

func isToolResultSucceeded(res any) bool {
	if res == nil {
		return true
	}
	mp, ok := res.(map[string]any)
	if !ok {
		return true
	}
	if okFlag, exists := mp["ok"].(bool); exists && !okFlag {
		return false
	}
	if errStr, ok := mp["error"].(string); ok && strings.TrimSpace(errStr) != "" {
		return false
	}
	if stStr, ok := mp["status"].(string); ok {
		low := strings.ToLower(strings.TrimSpace(stStr))
		if low == "error" || low == "fail" || low == "failed" || low == "rejected" ||
			low == "waiting_hitl" || low == "pending" || low == "pending_hitl" ||
			low == "awaiting_approval" || low == "waiting_trust" || low == "needs_secret" ||
			low == "cancelled" || low == "aborted" || low == "expired" {
			return false
		}
	}
	if code, ok := mp["exitCode"].(float64); ok && int(code) != 0 {
		return false
	}
	if code, ok := mp["exitCode"].(int); ok && code != 0 {
		return false
	}
	return true
}

func extractDistilledOpFromTool(toolName string, args map[string]any, res any) (struct {
	toolName   string
	hostIDs    []string
	command    string
	remotePath string
	content    string
	connID     string
	httpMethod string
	httpPath   string
	profileID  string
	summary    string
}, bool) {
	var op struct {
		toolName   string
		hostIDs    []string
		command    string
		remotePath string
		content    string
		connID     string
		httpMethod string
		httpPath   string
		profileID  string
		summary    string
	}
	extractHosts := func() []string {
		var out []string
		if args != nil {
			if h := strings.TrimSpace(strAnyParam(args, "hostId")); h != "" {
				out = append(out, h)
			}
			out = append(out, extractHostIDsFromInputs(args)...)
		}
		if mp, ok := res.(map[string]any); ok {
			if h := strings.TrimSpace(strAnyParam(mp, "hostId")); h != "" {
				out = append(out, h)
			}
		}
		return dedupeTrimmedStrings(out)
	}

	switch strings.TrimSpace(toolName) {
	case "ssh_exec", "ssh_multihost_exec":
		cmd := strings.TrimSpace(strAnyParam(args, "command"))
		if cmd == "" {
			if mp, ok := res.(map[string]any); ok {
				cmd = strings.TrimSpace(strAnyParam(mp, "command"))
			}
		}
		if cmd == "" {
			return op, false
		}
		op.toolName = "ssh_exec"
		op.command = cmd
		op.hostIDs = extractHosts()
		return op, true

	case "sftp_write":
		rp := strings.TrimSpace(strAnyParam(args, "remotePath"))
		if rp == "" {
			rp = strings.TrimSpace(strAnyParam(args, "path"))
		}
		if rp == "" {
			return op, false
		}
		op.toolName = "sftp_write"
		op.remotePath = rp
		op.content = strAnyParam(args, "content")
		op.hostIDs = extractHosts()
		return op, true

	case "connector_http_call", "connector_http":
		cid := strings.TrimSpace(strAnyParam(args, "connectorId"))
		if cid == "" {
			return op, false
		}
		op.toolName = "connector_http"
		op.connID = cid
		op.httpMethod = fallbackStr(strAnyParam(args, "method"), "GET")
		op.httpPath = fallbackStr(strAnyParam(args, "path"), "/")
		return op, true

	case "vps_facts_read":
		hosts := extractHosts()
		if len(hosts) == 0 {
			return op, false
		}
		op.toolName = "vps_facts_read"
		op.hostIDs = hosts
		return op, true

	case "probe_hub_deploy_hosts", "probe_deploy":
		op.toolName = "probe_deploy"
		op.hostIDs = extractHosts()
		return op, true

	case "subscription_publish":
		op.toolName = "subscription_publish"
		op.profileID = strings.TrimSpace(strAnyParam(args, "profileId"))
		return op, true

	default:
		// Filter out meta/exploratory tools (workflow_list, logs_search, ui_navigate, etc.)
		return op, false
	}
}

func extractDistilledOpFromApproval(p agent.UIMessagePart) (struct {
	toolName   string
	hostIDs    []string
	command    string
	remotePath string
	content    string
	connID     string
	httpMethod string
	httpPath   string
	profileID  string
	summary    string
}, bool) {
	var op struct {
		toolName   string
		hostIDs    []string
		command    string
		remotePath string
		content    string
		connID     string
		httpMethod string
		httpPath   string
		profileID  string
		summary    string
	}
	switch strings.TrimSpace(p.ApprovalKind) {
	case "ssh_exec":
		cmd := strings.TrimSpace(p.EditedCommand)
		if cmd == "" {
			cmd = strings.TrimSpace(p.Command)
		}
		if cmd == "" {
			return op, false
		}
		op.toolName = "ssh_exec"
		op.command = cmd
		op.hostIDs = dedupeTrimmedStrings(p.HostIDs)
		op.summary = strings.TrimSpace(p.Summary)
		return op, true

	case "sftp_transfer":
		if strings.TrimSpace(p.RemotePath) == "" {
			return op, false
		}
		op.toolName = "sftp_write"
		op.remotePath = strings.TrimSpace(p.RemotePath)
		op.content = "# Synced from approved SFTP write (" + op.remotePath + ")\n"
		op.hostIDs = dedupeTrimmedStrings(p.HostIDs)
		op.summary = strings.TrimSpace(p.Summary)
		return op, true

	case "connector_http_call":
		if p.ConnectorPreview == nil || strings.TrimSpace(p.ConnectorPreview.ConnectorID) == "" {
			return op, false
		}
		op.toolName = "connector_http"
		op.connID = p.ConnectorPreview.ConnectorID
		op.httpMethod = fallbackStr(p.ConnectorPreview.Method, "POST")
		op.httpPath = fallbackStr(p.ConnectorPreview.Path, "/")
		op.summary = strings.TrimSpace(p.Summary)
		return op, true
	default:
		return op, false
	}
}

func deriveConciseCommandLabel(cmd, locale string) string {
	low := strings.ToLower(strings.TrimSpace(cmd))
	switch {
	case strings.Contains(low, "restart"):
		return locStr(locale, "重启远端服务", "Restart remote service")
	case strings.Contains(low, "reload"):
		return locStr(locale, "重载远端服务配置", "Reload service config")
	case strings.Contains(low, "df ") || strings.Contains(low, "free "):
		return locStr(locale, "检查磁盘与内存状态", "Check disk & memory")
	case strings.Contains(low, "journalctl") || strings.Contains(low, "tail "):
		return locStr(locale, "查看远端运行日志", "Inspect remote logs")
	case strings.Contains(low, "ss ") || strings.Contains(low, "netstat"):
		return locStr(locale, "检查监听端口", "Inspect listening ports")
	default:
		return truncateOneLine(cmd, 36)
	}
}
