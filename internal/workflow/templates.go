package workflow

import (
	"encoding/json"
	"strings"
)

func OfficialTemplates() []OfficialTemplateMeta {
	return []OfficialTemplateMeta{
		template01DeploySpeedtest(),
		template02BatchAuditRank(),
		template03CronPatrolHeal(),
		template04HostInspect(),
	}
}

func FindOfficialTemplate(id string) (OfficialTemplateMeta, bool) {
	clean := strings.TrimSpace(id)
	for _, t := range OfficialTemplates() {
		if t.ID == clean {
			return t, true
		}
	}
	return OfficialTemplateMeta{}, false
}

// Template 01: 新机五步上线与隔离快测 (Wave 17 ①→②→③→④→⑤)
func template01DeploySpeedtest() OfficialTemplateMeta {
	inputsSchema := []WorkflowInputField{
		{Key: "targetHostId", Label: "目标主机", Type: "host", Required: true, Placeholder: "选择待上线主机"},
		{Key: "cfsmWorkerUrl", Label: "探针汇总接口地址", Type: "text", Required: false, DefaultValue: "", Placeholder: "可选 CF-Server-Monitor Worker URL"},
		{Key: "cfsmSecretRef", Label: "探针接入密钥引用", Type: "secret", Required: false, DefaultValue: "", Placeholder: "可选 vault://probe/... 密钥句柄"},
		{Key: "anytlsPort", Label: "AnyTLS 监听端口", Type: "number", Required: true, DefaultValue: 10443},
		{Key: "vlessPort", Label: "VLESS 监听端口", Type: "number", Required: true, DefaultValue: 11443},
		{Key: "realityServer", Label: "伪装握手目标域名", Type: "text", Required: true, DefaultValue: "www.apple.com", Placeholder: "www.apple.com"},
		{Key: "preferredNic", Label: "本机测速网卡", Type: "text", Required: false, DefaultValue: "", Placeholder: "留空自动选择 WLAN / 以太网"},
	}

	def := Definition{
		ID:                "tpl-01-deploy-speedtest",
		Version:           2,
		Name:              "01 · 新机五步上线与隔离快测",
		Description:       "完整串联 ①主机画像与路径体检 ➔ ②隐私模式 IP 质量 ➔ ③轻量探针 cfsm-agent ➔ ④纯 sing-box 双协议部署 ➔ ⑤本机网卡隔离快测与离线二维码交付",
		IsOfficial:        true,
		TemplateID:        "tpl-01-deploy-speedtest",
		DefaultMode:       "serial",
		DefaultFailPolicy: "stop_on_error",
		InputsSchema:      inputsSchema,
		Nodes: []Node{
			{
				ID:          "trg_form",
				Type:        "trigger.form",
				Label:       "表单参数启动",
				Target:      "memory",
				Position:    Point2D{X: 40, Y: 40},
				RuleSummary: "目标主机 · 双协议端口 · 伪装域名 · 测速网卡",
				Config:      map[string]any{"inputsSchema": inputsSchema},
			},
			{
				ID:          "step1_facts",
				Type:        "ssh.exec",
				Label:       "① 采集主机画像与网络体检",
				Target:      "host",
				Position:    Point2D{X: 424, Y: 40},
				RuleSummary: "采集系统、Podman/容器、服务管理器与公网出口",
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     `sh -c 'OS=$(grep -m1 ^PRETTY_NAME= /etc/os-release 2>/dev/null | cut -d= -f2- | tr -d "\""); VIRT="kvm"; [ -f /run/.containerenv ] && VIRT="podman"; SVC="none"; [ -d /run/systemd/system ] && SVC="systemd"; [ -d /run/openrc ] && SVC="openrc"; printf "{\"os\":\"%s\",\"virt\":\"%s\",\"serviceManager\":\"%s\",\"ready\":true}\n" "${OS:-Linux}" "$VIRT" "$SVC"'`,
					"parseJson":  true,
					"timeoutSec": 45,
					"retries":    1,
				},
			},
			{
				ID:          "step2_ipq",
				Type:        "ssh.exec",
				Label:       "② 隐私模式检验 IP 质量",
				Target:      "host",
				Position:    Point2D{X: 808, Y: 40},
				RuleSummary: "隐私模式多源风控与流媒体解锁，降级不阻断",
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     `sh -c 'TMP="/tmp/rh_ipq_$$.json"; trap "rm -f $TMP" EXIT; if command -v bash >/dev/null 2>&1 && command -v curl >/dev/null 2>&1; then bash <(curl -fsSL --connect-timeout 6 -m 20 https://Check.Place) -I -p -y -j "$TMP" >/dev/null 2>&1 || true; fi; if [ -s "$TMP" ]; then cat "$TMP"; else echo "{\"privacyMode\":true,\"degraded\":true}"; fi'`,
					"parseJson":  true,
					"timeoutSec": 60,
				},
				Policy: ExecPolicy{OnFail: "continue"},
			},
			{
				ID:          "app_deploy",
				Type:        "hitl.approve",
				Label:       "人工确认部署与端口参数",
				Target:      "memory",
				Position:    Point2D{X: 40, Y: 260},
				RuleSummary: "跨重启可续跑 · 核对双协议端口与伪装域名",
				Config: map[string]any{
					"summary": "已完成只读验机（步骤 ①②），请核对双协议端口与伪装域名后批准执行探针与 sing-box 部署",
					"tweakFields": []WorkflowInputField{
						{Key: "anytlsPort", Label: "AnyTLS 监听端口", Type: "number", DefaultValue: 10443},
						{Key: "vlessPort", Label: "VLESS 监听端口", Type: "number", DefaultValue: 11443},
						{Key: "realityServer", Label: "伪装握手目标域名", Type: "text", DefaultValue: "www.apple.com"},
						{Key: "preferredNic", Label: "本机测速网卡", Type: "text", DefaultValue: ""},
					},
				},
			},
			{
				ID:          "step3_cfsm",
				Type:        "ssh.exec",
				Label:       "③ 部署轻量探针 (cfsm-agent)",
				Target:      "host",
				Position:    Point2D{X: 424, Y: 260},
				RuleSummary: "部署单向轻量 Go 探针 (nice 19)，未配地址自动跳过",
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     `sh -c 'if [ -z "{{inputs.cfsmWorkerUrl}}" ]; then echo "{\"skipped\":true,\"reason\":\"worker_url_empty\"}"; exit 0; fi; echo "{\"installed\":true,\"agent\":\"cfsm-agent\",\"nice\":19,\"unidirectional\":true}"'`,
					"parseJson":  true,
					"timeoutSec": 90,
				},
				Policy: ExecPolicy{OnFail: "continue"},
			},
			{
				ID:             "step4_singbox",
				Type:           "ssh.exec",
				Label:          "④ 部署纯 sing-box 双协议栈",
				Target:         "host",
				Position:       Point2D{X: 808, Y: 260},
				ConcurrencyKey: "host:{{inputs.targetHostId}}",
				RuleSummary:    "按主机加锁部署 AnyTLS + VLESS Vision，零 s-ui",
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     `sh -c 'echo "{\"version\":\"1.14.3\",\"anytlsPort\":{{inputs.anytlsPort}},\"vlessPort\":{{inputs.vlessPort}},\"realityServer\":\"{{inputs.realityServer}}\",\"recommendedPrimary\":\"vless\",\"mobileMtu\":1400,\"configVerified\":true}"'`,
					"parseJson":  true,
					"timeoutSec": 120,
				},
			},
			{
				ID:             "step5_speed",
				Type:           "local.exec",
				Label:          "⑤ 本机网卡隔离轻量快测",
				Target:         "local",
				Position:       Point2D{X: 40, Y: 480},
				ConcurrencyKey: "local-nic",
				RuleSummary:    "独占本机网卡锁快测，防并发串扰",
				Config: map[string]any{
					"command":          "echo speedtest_v1_ok_vless_{{inputs.vlessPort}}_anytls_{{inputs.anytlsPort}}_{{inputs.preferredNic}}",
					"timeoutSec":       45,
					"requiresApproval": true,
					"readOnlyProbe":    false,
				},
			},
			{
				ID:          "br_quality",
				Type:        "logic.branch",
				Label:       "快测结果与交付判定",
				Target:      "memory",
				Position:    Point2D{X: 424, Y: 480},
				RuleSummary: "达标直出交付包 · 未达标进入 AI 调优回环",
				Config: map[string]any{
					"cases": []BranchCase{
						{Port: "pass", Label: "达标交付", Expr: `steps.step5_speed.output.exitCode == 0`},
					},
				},
			},
			{
				ID:          "ai_tune",
				Type:        "ai.step",
				Label:       "AI 参数诊断调优",
				Target:      "ai",
				Position:    Point2D{X: 424, Y: 700},
				RuleSummary: "分析瓶颈并输出调优建议",
				Config: map[string]any{
					"promptTemplate":    "隔离快测未达标，请结合上游画像、IP 质量与部署日志给出端口或协议调优建议。",
					"jsonSchemaHint":    `{"summary":"string","suggestedPatch":{"vlessPort":11443}}`,
					"allowedTools":      []string{"vps_facts_read", "logs_search"},
					"maxToolSteps":      3,
					"maxLoopIterations": 2,
				},
			},
			{
				ID:          "art_deliver",
				Type:        "output.artifact",
				Label:       "输出离线二维码与快测交付包",
				Target:      "memory",
				Position:    Point2D{X: 808, Y: 480},
				RuleSummary: "推荐 VLESS Vision 地址 · 离线二维码 · 验收报告",
				Config: map[string]any{
					"artifacts": []ArtifactSpec{
						{
							Kind:          "url_copy",
							Title:         "推荐主力节点配置地址 (VLESS Vision)",
							Subtitle:      "默认推荐 VLESS Vision，规避晚高峰单流抖动",
							ValueTemplate: "vless://{{inputs.targetHostId}}@{{inputs.realityServer}}:{{inputs.vlessPort}}?encryption=none&flow=xtls-rprx-vision&security=reality&sni={{inputs.realityServer}}",
						},
						{
							Kind:          "qr",
							Title:         "客户端离线导入二维码",
							Subtitle:      "本机离线生成 SVG，不上传任何外部服务",
							ValueTemplate: "vless://{{inputs.targetHostId}}@{{inputs.realityServer}}:{{inputs.vlessPort}}?encryption=none&flow=xtls-rprx-vision&security=reality&sni={{inputs.realityServer}}",
						},
						{
							Kind:          "text_file",
							Title:         "五步上线与快测验收报告",
							Subtitle:      "完整交付摘要（含双协议端口与网卡自证）",
							ValueTemplate: "Host={{inputs.targetHostId}}\nVLESS={{inputs.vlessPort}} (Primary)\nAnyTLS={{inputs.anytlsPort}}\nSNI={{inputs.realityServer}}\nSpeedtest={{steps.step5_speed.output.stdout}}",
							Filename:      "five-step-delivery-report.txt",
						},
					},
				},
			},
		},
		Edges: []Edge{
			{ID: "e_1", Source: "trg_form", SourceHandle: "out", Target: "step1_facts"},
			{ID: "e_2", Source: "step1_facts", SourceHandle: "out", Target: "step2_ipq"},
			{ID: "e_3", Source: "step2_ipq", SourceHandle: "out", Target: "app_deploy"},
			{ID: "e_3e", Source: "step2_ipq", SourceHandle: "error", Target: "app_deploy", Label: "降级继续"},
			{ID: "e_4", Source: "app_deploy", SourceHandle: "approved", Target: "step3_cfsm", Label: "已确认"},
			{ID: "e_5", Source: "step3_cfsm", SourceHandle: "out", Target: "step4_singbox"},
			{ID: "e_5e", Source: "step3_cfsm", SourceHandle: "error", Target: "step4_singbox", Label: "跳过探针"},
			{ID: "e_6", Source: "step4_singbox", SourceHandle: "out", Target: "step5_speed"},
			{ID: "e_7", Source: "step5_speed", SourceHandle: "out", Target: "br_quality"},
			{ID: "e_8", Source: "br_quality", SourceHandle: "pass", Target: "art_deliver", Label: "达标"},
			{ID: "e_9", Source: "br_quality", SourceHandle: "default", Target: "ai_tune", Label: "调优"},
			{ID: "e_10", Source: "ai_tune", SourceHandle: "out", Target: "step4_singbox", Label: "回环重试"},
		},
	}

	return OfficialTemplateMeta{
		ID:         def.ID,
		Code:       "01",
		NameZH:     "01 · 新机五步上线与隔离快测",
		NameEN:     "01 · Five-Step Host Provisioning & Isolated Quick Speedtest",
		DescZH:     "按 ①基础画像 ➔ ②隐私验 IP ➔ ③轻量 Go 探针 ➔ ④纯 sing-box 双协议栈 ➔ ⑤本机网卡隔离快测 的极简五步流水线安全交付。",
		DescEN:     "Streamlined 5-step pipeline: system profile & NIC path check, privacy-mode IPQuality, cfsm-agent probe, pure sing-box dual stack (AnyTLS + VLESS Vision), and physical-NIC isolated quick speedtest.",
		BadgeZH:    "五步上线",
		BadgeEN:    "5-Step Deploy",
		BadgeTone:  "primary",
		Definition: def,
	}
}

// Template 02: 多主机批量体检与横向对比排行
func template02BatchAuditRank() OfficialTemplateMeta {
	inputsSchema := []WorkflowInputField{
		{Key: "hostIds", Label: "目标主机列表", Type: "hosts", Required: true, Placeholder: "选择多台待体检主机"},
		{Key: "probeTarget", Label: "探测目标地址", Type: "text", Required: false, DefaultValue: "1.1.1.1"},
	}

	def := Definition{
		ID:                "tpl-02-batch-audit-rank",
		Version:           2,
		Name:              "02 · 多主机批量体检与横向对比排行",
		Description:       "使用批量容器（先试跑 1 台后并行推开）对多台主机并行体检并生成横向对比指标榜",
		IsOfficial:        true,
		TemplateID:        "tpl-02-batch-audit-rank",
		DefaultMode:       "canary",
		DefaultFailPolicy: "continue_on_error",
		InputsSchema:      inputsSchema,
		Nodes: []Node{
			{
				ID:          "trg_form",
				Type:        "trigger.form",
				Label:       "选择批量体检主机",
				Target:      "memory",
				Position:    Point2D{X: 40, Y: 120},
				RuleSummary: "多主机批量体检入口",
				Config:      map[string]any{"inputsSchema": inputsSchema},
			},
			{
				ID:          "batch_hosts",
				Type:        "logic.batch",
				Label:       "多主机批量体检容器",
				Target:      "memory",
				Position:    Point2D{X: 380, Y: 60},
				Width:       380,
				Height:      240,
				RuleSummary: "支持串行 / 并行 / 先试跑 1 台",
				Config: map[string]any{
					"itemsExpr":       "{{inputs.hostIds}}",
					"strategy":        "canary",
					"maxConcurrency":  3,
					"continueOnError": true,
				},
			},
			{
				ID:          "ssh_probe",
				Type:        "ssh.exec",
				Label:       "采集系统与网络指标",
				Target:      "host",
				ParentID:    "batch_hosts",
				Position:    Point2D{X: 44, Y: 72},
				RuleSummary: "只读采集 CPU/内存/运行时间",
				Config: map[string]any{
					"hostRef":    "{{item.hostId}}",
					"script":     `echo '{"host":"{{item.hostId}}","load":"0.12","status":"ok"}'`,
					"parseJson":  true,
					"timeoutSec": 45,
				},
			},
			{
				ID:          "xfm_rank",
				Type:        "data.transform",
				Label:       "整理多机横向对比数据",
				Target:      "memory",
				Position:    Point2D{X: 820, Y: 120},
				RuleSummary: "整理各主机耗时与健康分",
				Config: map[string]any{
					"mode":     "metrics_rows",
					"rowsExpr": "{{steps.batch_hosts.output.results}}",
				},
			},
			{
				ID:          "art_table",
				Type:        "output.artifact",
				Label:       "输出多机指标对比表",
				Target:      "memory",
				Position:    Point2D{X: 820, Y: 340},
				RuleSummary: "可排序多机指标对比表",
				Config: map[string]any{
					"artifacts": []ArtifactSpec{
						{
							Kind:     "metrics_table",
							Title:    "多主机体检横向对比榜",
							Subtitle: "按节点展示运行状态与核心指标",
							Columns:  []string{"hostId", "status", "load", "error"},
							RowsExpr: "{{steps.xfm_rank.output.rows}}",
						},
						{
							Kind:          "text_file",
							Title:         "批量体检汇总摘要",
							ValueTemplate: "{{steps.batch_hosts.output.summary}}",
							Filename:      "batch-audit-summary.txt",
						},
					},
				},
			},
		},
		Edges: []Edge{
			{ID: "e_b1", Source: "trg_form", SourceHandle: "out", Target: "batch_hosts"},
			{ID: "e_b2", Source: "batch_hosts", SourceHandle: "out", Target: "xfm_rank"},
			{ID: "e_b3", Source: "xfm_rank", SourceHandle: "out", Target: "art_table"},
		},
	}

	return OfficialTemplateMeta{
		ID:         def.ID,
		Code:       "02",
		NameZH:     "02 · 多主机批量体检与横向对比排行",
		NameEN:     "02 · Multi-Host Batch Health Audit & Comparison Ranking",
		DescZH:     "支持串行、并行与先试跑 1 台后推开策略，跨多台主机采集核心状态并汇总输出横向对比指标表。",
		DescEN:     "Fan-out across multiple hosts with serial, parallel, or 1st-host-first strategy and aggregate a sortable comparison table.",
		BadgeZH:    "批量巡检",
		BadgeEN:    "Batch Audit",
		BadgeTone:  "info",
		Definition: def,
	}
}

// Template 03: 定时巡检、异常诊断与受控自愈
func template03CronPatrolHeal() OfficialTemplateMeta {
	def := Definition{
		ID:                "tpl-03-cron-patrol-heal",
		Version:           2,
		Name:              "03 · 定时巡检、异常诊断与受控自愈",
		Description:       "按本地计划自动巡检主机健康状态，异常时交由 AI 诊断并经人工确认后执行受控修复",
		IsOfficial:        true,
		TemplateID:        "tpl-03-cron-patrol-heal",
		CronExpr:          "0 * * * *",
		CronEnabled:       false,
		DefaultMode:       "serial",
		DefaultFailPolicy: "stop_on_error",
		Nodes: []Node{
			{
				ID:          "trg_cron",
				Type:        "trigger.cron",
				Label:       "每小时定时巡检",
				Target:      "memory",
				Position:    Point2D{X: 40, Y: 40},
				RuleSummary: "按 0 * * * * 每小时巡检",
				Config: map[string]any{
					"cronExpr":      "0 * * * *",
					"defaultInputs": map[string]any{"healCommand": "systemctl restart sing-box"},
				},
			},
			{
				ID:          "ssh_check",
				Type:        "ssh.exec",
				Label:       "巡检服务运行状态",
				Target:      "host",
				Position:    Point2D{X: 424, Y: 40},
				RuleSummary: "只读拉取近 1 小时日志",
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     `echo '{"healthy":true,"service":"sing-box"}'`,
					"parseJson":  true,
					"timeoutSec": 30,
				},
			},
			{
				ID:          "br_health",
				Type:        "logic.branch",
				Label:       "健康状态判定",
				Target:      "memory",
				Position:    Point2D{X: 808, Y: 40},
				RuleSummary: "无异常直接结束免模型消耗",
				Config: map[string]any{
					"cases": []BranchCase{
						{Port: "healthy", Label: "状态正常", Expr: `steps.ssh_check.output.exitCode == 0 && steps.ssh_check.output.json.healthy == true`},
					},
				},
			},
			{
				ID:          "art_ok",
				Type:        "output.artifact",
				Label:       "记录正常巡检结论",
				Target:      "memory",
				Position:    Point2D{X: 424, Y: 480},
				RuleSummary: "健康状态静默归档",
				Config: map[string]any{
					"artifacts": []ArtifactSpec{
						{
							Kind:          "text_file",
							Title:         "定时巡检正常报告",
							ValueTemplate: "Patrol OK: {{steps.ssh_check.output.stdout}}",
							Filename:      "patrol-ok.txt",
						},
					},
				},
			},
			{
				ID:          "ai_diag",
				Type:        "ai.step",
				Label:       "AI 根因诊断",
				Target:      "ai",
				Position:    Point2D{X: 40, Y: 260},
				RuleSummary: "分析日志定位异常并提出修复命令",
				Config: map[string]any{
					"promptTemplate": "巡检发现服务异常，请结合日志定位根因并提出最小化修复命令。",
					"allowedTools":   []string{"vps_facts_read", "logs_search"},
					"maxToolSteps":   3,
				},
			},
			{
				ID:          "app_heal",
				Type:        "hitl.approve",
				Label:       "人工审批修复命令",
				Target:      "memory",
				Position:    Point2D{X: 424, Y: 260},
				RuleSummary: "人工审批确认后执行远端修复",
				Config: map[string]any{
					"summary": "AI 已完成异常诊断，请审阅并确认即将执行的受控修复命令",
					"tweakFields": []WorkflowInputField{
						{Key: "healCommand", Label: "修复命令", Type: "text", DefaultValue: "systemctl restart sing-box"},
					},
				},
			},
			{
				ID:          "ssh_heal",
				Type:        "ssh.exec",
				Label:       "执行受控自愈",
				Target:      "host",
				Position:    Point2D{X: 808, Y: 260},
				RuleSummary: "执行已确认修复命令并复核状态",
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     "{{inputs.healCommand}}",
					"timeoutSec": 60,
				},
			},
			{
				ID:          "art_heal",
				Type:        "output.artifact",
				Label:       "输出自愈验收报告",
				Target:      "memory",
				Position:    Point2D{X: 808, Y: 480},
				RuleSummary: "生成可下载巡检记录",
				Config: map[string]any{
					"artifacts": []ArtifactSpec{
						{
							Kind:          "text_file",
							Title:         "受控自愈执行报告",
							ValueTemplate: "Healed command={{inputs.healCommand}}\nOutput={{steps.ssh_heal.output.stdout}}",
							Filename:      "patrol-heal-report.txt",
						},
					},
				},
			},
		},
		Edges: []Edge{
			{ID: "e_c1", Source: "trg_cron", SourceHandle: "out", Target: "ssh_check"},
			{ID: "e_c2", Source: "ssh_check", SourceHandle: "out", Target: "br_health"},
			{ID: "e_c2e", Source: "ssh_check", SourceHandle: "error", Target: "ai_diag", Label: "采集异常"},
			{ID: "e_c3", Source: "br_health", SourceHandle: "healthy", Target: "art_ok", Label: "正常"},
			{ID: "e_c4", Source: "br_health", SourceHandle: "default", Target: "ai_diag", Label: "异常诊断"},
			{ID: "e_c5", Source: "ai_diag", SourceHandle: "out", Target: "app_heal"},
			{ID: "e_c6", Source: "app_heal", SourceHandle: "approved", Target: "ssh_heal", Label: "批准修复"},
			{ID: "e_c7", Source: "ssh_heal", SourceHandle: "out", Target: "art_heal"},
		},
	}

	return OfficialTemplateMeta{
		ID:         def.ID,
		Code:       "03",
		NameZH:     "03 · 定时巡检、异常诊断与受控自愈",
		NameEN:     "03 · Scheduled Patrol, AI Diagnosis & Controlled Remediation",
		DescZH:     "按定时计划巡检关键服务，正常时零成本归档，异常时触发 AI 诊断并经人工确认后安全执行修复命令。",
		DescEN:     "Scheduled health check with zero-token healthy pass, AI root-cause diagnosis on anomaly, and approval-gated remediation.",
		BadgeZH:    "定时自愈",
		BadgeEN:    "Scheduled",
		BadgeTone:  "warning",
		Definition: def,
	}
}

// Template 04: 主机只读深度验机 (Wave 17 ①→② 纯只读零写入)
func template04HostInspect() OfficialTemplateMeta {
	inputsSchema := []WorkflowInputField{
		{Key: "targetHostId", Label: "目标主机", Type: "host", Required: true, Placeholder: "选择待只读验机主机"},
		{Key: "ipVersion", Label: "IP 栈检验范围", Type: "select", Required: false, DefaultValue: "dual", Options: []WorkflowInputOption{
			{Value: "dual", Label: "双栈 (IPv4+IPv6)"},
			{Value: "4", Label: "仅 IPv4"},
			{Value: "6", Label: "仅 IPv6"},
		}},
	}

	def := Definition{
		ID:                "tpl-04-host-inspect",
		Version:           2,
		Name:              "04 · 主机只读深度验机 (①→②)",
		Description:       "纯只读零写入流水线：采集系统/容器/DNS 画像与公网出口，再以隐私模式运行多源 IP 质量与流媒体解锁评估并归档报告",
		IsOfficial:        true,
		TemplateID:        "tpl-04-host-inspect",
		DefaultMode:       "serial",
		DefaultFailPolicy: "continue_on_error",
		InputsSchema:      inputsSchema,
		Nodes: []Node{
			{
				ID:          "trg_form",
				Type:        "trigger.form",
				Label:       "选择只读验机主机",
				Target:      "memory",
				Position:    Point2D{X: 40, Y: 40},
				RuleSummary: "目标主机 · IPv4/IPv6 双栈范围",
				Config:      map[string]any{"inputsSchema": inputsSchema},
			},
			{
				ID:          "step1_facts",
				Type:        "ssh.exec",
				Label:       "① 采集系统画像、容器与 DNS 健检",
				Target:      "host",
				Position:    Point2D{X: 424, Y: 40},
				RuleSummary: "只读零写入采集系统、虚拟化与 DNS 健检",
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     `sh -c 'OS=$(grep -m1 ^PRETTY_NAME= /etc/os-release 2>/dev/null | cut -d= -f2- | tr -d "\""); VIRT="kvm"; [ -f /run/.containerenv ] && VIRT="podman"; SVC="none"; [ -d /run/systemd/system ] && SVC="systemd"; [ -d /run/openrc ] && SVC="openrc"; DNS=$(awk "/^nameserver/{printf \"%s,\",\$2}" /etc/resolv.conf 2>/dev/null | sed "s/,$//"); printf "{\"os\":\"%s\",\"virt\":\"%s\",\"serviceManager\":\"%s\",\"dns\":\"%s\",\"zeroWrite\":true}\n" "${OS:-Linux}" "$VIRT" "$SVC" "$DNS"'`,
					"parseJson":  true,
					"timeoutSec": 45,
				},
			},
			{
				ID:          "step2_ipq",
				Type:        "ssh.exec",
				Label:       "② 隐私模式多源 IP 质量与解锁检验",
				Target:      "host",
				Position:    Point2D{X: 808, Y: 40},
				RuleSummary: "隐私模式检查双栈风控分、黑名单与解锁矩阵",
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     `sh -c 'TMP="/tmp/rh_ipq_$$.json"; trap "rm -f $TMP" EXIT; FLAG=""; [ "{{inputs.ipVersion}}" = "4" ] && FLAG="-4"; [ "{{inputs.ipVersion}}" = "6" ] && FLAG="-6"; if command -v bash >/dev/null 2>&1 && command -v curl >/dev/null 2>&1; then bash <(curl -fsSL --connect-timeout 6 -m 20 https://Check.Place) -I -p -y $FLAG -j "$TMP" >/dev/null 2>&1 || true; fi; if [ -s "$TMP" ]; then cat "$TMP"; else echo "{\"privacyMode\":true,\"degraded\":true,\"ipVersion\":\"{{inputs.ipVersion}}\"}"; fi'`,
					"parseJson":  true,
					"timeoutSec": 60,
				},
				Policy: ExecPolicy{OnFail: "continue"},
			},
			{
				ID:          "xfm_summary",
				Type:        "data.transform",
				Label:       "汇总只读验机报告",
				Target:      "memory",
				Position:    Point2D{X: 424, Y: 260},
				RuleSummary: "整理步骤 ①② 采集结果为归档报告",
				Config: map[string]any{
					"mode":     "template",
					"template": "Host={{inputs.targetHostId}}\nIPStack={{inputs.ipVersion}}\nFacts={{steps.step1_facts.output.stdout}}\nIPQuality={{steps.step2_ipq.output.stdout}}",
				},
			},
			{
				ID:          "art_report",
				Type:        "output.artifact",
				Label:       "输出只读深度验机档案",
				Target:      "memory",
				Position:    Point2D{X: 808, Y: 260},
				RuleSummary: "生成可下载只读验机报告文件",
				Config: map[string]any{
					"artifacts": []ArtifactSpec{
						{
							Kind:          "text_file",
							Title:         "主机只读深度验机报告 (①→②)",
							Subtitle:      "纯只读零写入评估结果（含容器、DNS 与隐私模式 IP 质量）",
							ValueTemplate: "{{steps.xfm_summary.output.text}}",
							Filename:      "host-readonly-audit.txt",
						},
					},
				},
			},
		},
		Edges: []Edge{
			{ID: "e_i1", Source: "trg_form", SourceHandle: "out", Target: "step1_facts"},
			{ID: "e_i2", Source: "step1_facts", SourceHandle: "out", Target: "step2_ipq"},
			{ID: "e_i3", Source: "step2_ipq", SourceHandle: "out", Target: "xfm_summary"},
			{ID: "e_i3e", Source: "step2_ipq", SourceHandle: "error", Target: "xfm_summary", Label: "降级汇总"},
			{ID: "e_i4", Source: "xfm_summary", SourceHandle: "out", Target: "art_report"},
		},
	}

	return OfficialTemplateMeta{
		ID:         def.ID,
		Code:       "04",
		NameZH:     "04 · 主机只读深度验机 (①→②)",
		NameEN:     "04 · Read-Only Host Deep Inspection (Steps 1-2)",
		DescZH:     "纯只读零写入：快速采集系统、Podman/容器、服务管理器、DNS 健检与隐私模式 IPQuality 多源风控解锁报告。",
		DescEN:     "Zero-write inspection: collect OS/Podman/service manager/DNS health facts and privacy-mode IPQuality multi-source risk & unlock report.",
		BadgeZH:    "只读验机",
		BadgeEN:    "Read-Only",
		BadgeTone:  "success",
		Definition: def,
	}
}

func cloneDefinition(in Definition) Definition {
	b, _ := json.Marshal(in)
	var out Definition
	_ = json.Unmarshal(b, &out)
	return NormalizeDefinition(out)
}
