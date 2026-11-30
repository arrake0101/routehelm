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

// Template 01: 新机部署、探针接入与本机隔离测速交付
func template01DeploySpeedtest() OfficialTemplateMeta {
	inputsSchema := []WorkflowInputField{
		{Key: "targetHostId", Label: "目标主机", Type: "host", Required: true, Placeholder: "选择新上线主机"},
		{Key: "hubHostId", Label: "中转汇聚主机", Type: "host", Required: true, Placeholder: "选择中转主机"},
		{Key: "connectorId", Label: "外部服务连接器", Type: "text", Required: false, DefaultValue: "", Placeholder: "可选外部 API 连接器 ID"},
		{Key: "domain", Label: "服务域名", Type: "text", Required: true, DefaultValue: "edge.example.com", Placeholder: "edge.example.com"},
		{Key: "listenPort", Label: "监听端口", Type: "number", Required: true, DefaultValue: 443},
	}

	def := Definition{
		ID:                "tpl-01-deploy-speedtest",
		Version:           2,
		Name:              "01 · 新机部署、探针接入与本机隔离测速交付",
		Description:       "完整覆盖外部服务查询、远端主机初始化、中转配置串行下发、人工确认微调、本机网卡独占测速、AI 调优回环与多产物交付",
		IsOfficial:        true,
		TemplateID:        "tpl-01-deploy-speedtest",
		DefaultMode:       "serial",
		DefaultFailPolicy: "stop_on_error",
		InputsSchema:      inputsSchema,
		Nodes: []Node{
			{
				ID:       "trg_form",
				Type:     "trigger.form",
				Label:    "表单参数启动",
				Target:   "memory",
				Position: Point2D{X: 40, Y: 160},
				Config:   map[string]any{"inputsSchema": inputsSchema},
			},
			{
				ID:       "api_fetch",
				Type:     "connector.http",
				Label:    "查询外部服务节点信息",
				Target:   "connector",
				Position: Point2D{X: 300, Y: 160},
				Config: map[string]any{
					"connectorId":     "{{inputs.connectorId}}",
					"method":          "GET",
					"path":            "/v1/nodes",
					"extractJsonPath": "data",
					"timeoutSec":      30,
				},
				Policy: ExecPolicy{OnFail: "continue"},
			},
			{
				ID:       "ssh_init",
				Type:     "ssh.exec",
				Label:    "初始化目标主机与探针",
				Target:   "host",
				Position: Point2D{X: 560, Y: 160},
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     "uname -a && uptime && echo '{\"ready\":true,\"port\":{{inputs.listenPort}}}'",
					"parseJson":  true,
					"timeoutSec": 60,
					"retries":    1,
				},
			},
			{
				ID:             "sftp_hub",
				Type:           "sftp.render",
				Label:          "下发中转配置并校验",
				Target:         "host",
				Position:       Point2D{X: 820, Y: 160},
				ConcurrencyKey: "host:{{inputs.hubHostId}}",
				Config: map[string]any{
					"hostRef":        "{{inputs.hubHostId}}",
					"remotePath":     "/etc/sing-box/config.json",
					"template":       "{\n  \"domain\": \"{{inputs.domain}}\",\n  \"port\": {{inputs.listenPort}},\n  \"target\": \"{{inputs.targetHostId}}\"\n}\n",
					"mode":           "0644",
					"readbackVerify": true,
					"rollbackOnFail": true,
				},
			},
			{
				ID:       "app_confirm",
				Type:     "hitl.approve",
				Label:    "确认配置与微调参数",
				Target:   "memory",
				Position: Point2D{X: 1080, Y: 160},
				Config: map[string]any{
					"summary": "请确认目标域名与端口参数无误后启动本机隔离测速",
					"tweakFields": []WorkflowInputField{
						{Key: "domain", Label: "服务域名", Type: "text", DefaultValue: "edge.example.com"},
						{Key: "listenPort", Label: "监听端口", Type: "number", DefaultValue: 443},
					},
				},
			},
			{
				ID:             "loc_speed",
				Type:           "local.exec",
				Label:          "本机独占网卡测速",
				Target:         "local",
				Position:       Point2D{X: 1340, Y: 160},
				ConcurrencyKey: "local-nic",
				Config: map[string]any{
					"command":          "echo speedtest_ok_{{inputs.domain}}_{{inputs.listenPort}}",
					"timeoutSec":       45,
					"requiresApproval": true,
					"readOnlyProbe":    false,
				},
			},
			{
				ID:       "br_quality",
				Type:     "logic.branch",
				Label:    "测速质量判定",
				Target:   "memory",
				Position: Point2D{X: 1600, Y: 160},
				Config: map[string]any{
					"cases": []BranchCase{
						{Port: "pass", Label: "达标交付", Expr: `steps.loc_speed.output.exitCode == 0`},
					},
				},
			},
			{
				ID:       "ai_tune",
				Type:     "ai.step",
				Label:    "AI 参数诊断调优",
				Target:   "ai",
				Position: Point2D{X: 1600, Y: 360},
				Config: map[string]any{
					"promptTemplate":    "测速未达标，请结合上游日志分析原因并给出参数调优建议。",
					"jsonSchemaHint":    `{"summary":"string","suggestedPatch":{"listenPort":443}}`,
					"allowedTools":      []string{"vps_facts_read", "logs_search"},
					"maxToolSteps":      3,
					"maxLoopIterations": 2,
				},
			},
			{
				ID:       "art_deliver",
				Type:     "output.artifact",
				Label:    "生成订阅链接与交付表",
				Target:   "memory",
				Position: Point2D{X: 1860, Y: 160},
				Config: map[string]any{
					"artifacts": []ArtifactSpec{
						{
							Kind:          "url_copy",
							Title:         "订阅配置链接",
							Subtitle:      "一键复制交付地址",
							ValueTemplate: "https://{{inputs.domain}}:{{inputs.listenPort}}/sub/{{inputs.targetHostId}}",
						},
						{
							Kind:          "qr",
							Title:         "客户端导入二维码",
							Subtitle:      "本机离线生成，不上传任何外部服务",
							ValueTemplate: "https://{{inputs.domain}}:{{inputs.listenPort}}/sub/{{inputs.targetHostId}}",
						},
						{
							Kind:          "text_file",
							Title:         "部署与测速报告",
							Subtitle:      "完整交付摘要",
							ValueTemplate: "Host={{inputs.targetHostId}}\nHub={{inputs.hubHostId}}\nDomain={{inputs.domain}}:{{inputs.listenPort}}\nSpeedtest={{steps.loc_speed.output.stdout}}",
							Filename:      "delivery-report.txt",
						},
					},
				},
			},
		},
		Edges: []Edge{
			{ID: "e_1", Source: "trg_form", SourceHandle: "out", Target: "api_fetch"},
			{ID: "e_2", Source: "api_fetch", SourceHandle: "out", Target: "ssh_init"},
			{ID: "e_2e", Source: "api_fetch", SourceHandle: "error", Target: "ssh_init", Label: "跳过外部查询"},
			{ID: "e_3", Source: "ssh_init", SourceHandle: "out", Target: "sftp_hub"},
			{ID: "e_4", Source: "sftp_hub", SourceHandle: "out", Target: "app_confirm"},
			{ID: "e_5", Source: "app_confirm", SourceHandle: "approved", Target: "loc_speed", Label: "已确认"},
			{ID: "e_6", Source: "loc_speed", SourceHandle: "out", Target: "br_quality"},
			{ID: "e_7", Source: "br_quality", SourceHandle: "pass", Target: "art_deliver", Label: "达标"},
			{ID: "e_8", Source: "br_quality", SourceHandle: "default", Target: "ai_tune", Label: "调优"},
			{ID: "e_9", Source: "ai_tune", SourceHandle: "out", Target: "sftp_hub", Label: "回环重试"},
		},
	}

	return OfficialTemplateMeta{
		ID:         def.ID,
		Code:       "01",
		NameZH:     "01 · 新机部署、探针接入与本机隔离测速交付",
		NameEN:     "01 · Host Provisioning, Probe Onboarding & Local Speedtest Delivery",
		DescZH:     "串联外部服务、主机初始化、中转配置串行下发、人工确认微调、本机网卡独占测速、AI 调优回环与订阅链接/二维码交付。",
		DescEN:     "End-to-end provisioning across connector API, remote SSH/SFTP with per-hub lock, approval tweak, exclusive local NIC speedtest, AI tuning loop, and URL/QR delivery.",
		BadgeZH:    "全链路交付",
		BadgeEN:    "End-to-End",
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
				ID:       "trg_form",
				Type:     "trigger.form",
				Label:    "选择批量体检主机",
				Target:   "memory",
				Position: Point2D{X: 40, Y: 140},
				Config:   map[string]any{"inputsSchema": inputsSchema},
			},
			{
				ID:       "batch_hosts",
				Type:     "logic.batch",
				Label:    "多主机批量体检容器",
				Target:   "memory",
				Position: Point2D{X: 320, Y: 80},
				Width:    360,
				Height:   220,
				Config: map[string]any{
					"itemsExpr":       "{{inputs.hostIds}}",
					"strategy":        "canary",
					"maxConcurrency":  3,
					"continueOnError": true,
				},
			},
			{
				ID:       "ssh_probe",
				Type:     "ssh.exec",
				Label:    "采集系统与网络指标",
				Target:   "host",
				ParentID: "batch_hosts",
				Position: Point2D{X: 32, Y: 72},
				Config: map[string]any{
					"hostRef":    "{{item.hostId}}",
					"script":     `echo '{"host":"{{item.hostId}}","load":"0.12","status":"ok"}'`,
					"parseJson":  true,
					"timeoutSec": 45,
				},
			},
			{
				ID:       "xfm_rank",
				Type:     "data.transform",
				Label:    "整理多机横向对比数据",
				Target:   "memory",
				Position: Point2D{X: 760, Y: 140},
				Config: map[string]any{
					"mode":     "metrics_rows",
					"rowsExpr": "{{steps.batch_hosts.output.results}}",
				},
			},
			{
				ID:       "art_table",
				Type:     "output.artifact",
				Label:    "输出多机指标对比表",
				Target:   "memory",
				Position: Point2D{X: 1040, Y: 140},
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
				ID:       "trg_cron",
				Type:     "trigger.cron",
				Label:    "每小时定时巡检",
				Target:   "memory",
				Position: Point2D{X: 40, Y: 160},
				Config: map[string]any{
					"cronExpr":      "0 * * * *",
					"defaultInputs": map[string]any{"healCommand": "systemctl restart sing-box"},
				},
			},
			{
				ID:       "ssh_check",
				Type:     "ssh.exec",
				Label:    "巡检服务运行状态",
				Target:   "host",
				Position: Point2D{X: 300, Y: 160},
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     `echo '{"healthy":true,"service":"sing-box"}'`,
					"parseJson":  true,
					"timeoutSec": 30,
				},
			},
			{
				ID:       "br_health",
				Type:     "logic.branch",
				Label:    "健康状态判定",
				Target:   "memory",
				Position: Point2D{X: 560, Y: 160},
				Config: map[string]any{
					"cases": []BranchCase{
						{Port: "healthy", Label: "状态正常", Expr: `steps.ssh_check.output.exitCode == 0 && steps.ssh_check.output.json.healthy == true`},
					},
				},
			},
			{
				ID:       "art_ok",
				Type:     "output.artifact",
				Label:    "记录正常巡检结论",
				Target:   "memory",
				Position: Point2D{X: 840, Y: 60},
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
				ID:       "ai_diag",
				Type:     "ai.step",
				Label:    "AI 根因诊断",
				Target:   "ai",
				Position: Point2D{X: 840, Y: 260},
				Config: map[string]any{
					"promptTemplate": "巡检发现服务异常，请结合日志定位根因并提出最小化修复命令。",
					"allowedTools":   []string{"vps_facts_read", "logs_search"},
					"maxToolSteps":   3,
				},
			},
			{
				ID:       "app_heal",
				Type:     "hitl.approve",
				Label:    "人工审批修复命令",
				Target:   "memory",
				Position: Point2D{X: 1100, Y: 260},
				Config: map[string]any{
					"summary": "AI 已完成异常诊断，请审阅并确认即将执行的受控修复命令",
					"tweakFields": []WorkflowInputField{
						{Key: "healCommand", Label: "修复命令", Type: "text", DefaultValue: "systemctl restart sing-box"},
					},
				},
			},
			{
				ID:       "ssh_heal",
				Type:     "ssh.exec",
				Label:    "执行受控自愈",
				Target:   "host",
				Position: Point2D{X: 1360, Y: 260},
				Config: map[string]any{
					"hostRef":    "{{inputs.targetHostId}}",
					"script":     "{{inputs.healCommand}}",
					"timeoutSec": 60,
				},
			},
			{
				ID:       "art_heal",
				Type:     "output.artifact",
				Label:    "输出自愈验收报告",
				Target:   "memory",
				Position: Point2D{X: 1620, Y: 260},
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

func cloneDefinition(in Definition) Definition {
	b, _ := json.Marshal(in)
	var out Definition
	_ = json.Unmarshal(b, &out)
	return NormalizeDefinition(out)
}
