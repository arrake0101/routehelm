import type {
  BlockMeta,
  OfficialTemplateMeta,
  RunDetail,
  ValidationIssue,
  ValidationReport,
  WorkflowDefinition,
} from './workflow-types';

export const STANDALONE_BLOCKS_27: BlockMeta[] = [
  // 1. Trigger (4)
  { type: 'trigger.manual', code: 'T1', category: 'trigger', riskBadge: 'trigger', titleZh: '手动 / 选择主机触发', titleEn: 'Manual / Select Host Trigger', summaryZh: '绑定已选目标主机并启动流程', summaryEn: 'Trigger workflow for selected hosts', isSubVariant: false, ports: ['pass'], zeroWrite: true, defaultParams: { hostIds: [] } },
  { type: 'trigger.merchant_email', code: 'T2', category: 'trigger', riskBadge: 'trigger', titleZh: '服务商文本导入触发', titleEn: 'Provider Email Import Trigger', summaryZh: '解析服务商开通邮件并加密保存凭据', summaryEn: 'Parse provider welcome email safely', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'trigger.cron', code: 'T3', category: 'trigger', riskBadge: 'trigger', titleZh: '定时触发', titleEn: 'Scheduled Trigger', summaryZh: '按 5 段 Cron 计划定期启动流程', summaryEn: 'Run workflow on a 5-field cron schedule', isSubVariant: false, ports: ['pass'], zeroWrite: true, defaultParams: { cronExpr: '0 * * * *' } },
  { type: 'trigger.threshold_alert', code: 'T4', category: 'trigger', riskBadge: 'trigger', titleZh: '指标阈值告警触发', titleEn: 'Threshold Alert Trigger', summaryZh: '当延迟、丢包、CPU/内存或流量配额越限时触发', summaryEn: 'Trigger when latency, loss, CPU/RAM, or quota exceeds threshold', isSubVariant: false, ports: ['pass', 'fail'], zeroWrite: true },
  // 2. Scope (3)
  { type: 'target.host_filter', code: 'S1', category: 'scope', riskBadge: 'scope', titleZh: '主机动态筛选器', titleEn: 'Dynamic Host Filter', summaryZh: '按标签、分组或在线状态筛选主机', summaryEn: 'Filter hosts by tag, group, or status', isSubVariant: false, ports: ['pass'], zeroWrite: true },
  { type: 'target.multihost_strategy', code: 'S2', category: 'scope', riskBadge: 'scope', titleZh: '多机执行策略', titleEn: 'Multi-Host Strategy', summaryZh: '设定并行、串行或先单机试跑策略', summaryEn: 'Configure parallel, serial, or canary (1st host first) rollout', isSubVariant: false, ports: ['pass'], zeroWrite: true, defaultParams: { mode: 'canary', failPolicy: 'stop_on_error' } },
  { type: 'target.result_aggregator', code: 'S3', category: 'scope', riskBadge: 'scope', titleZh: '多机结果汇总', titleEn: 'Aggregate Results', summaryZh: '汇总各主机执行状态与耗时矩阵', summaryEn: 'Aggregate per-host execution outcomes', isSubVariant: false, ports: ['pass'], zeroWrite: true },
  // 3. Inspect (5 + 1 = 6)
  { type: 'inspect.hostfacts', code: 'I1', category: 'inspect', riskBadge: 'read-only', titleZh: 'SSH 连通与系统硬件信息', titleEn: 'SSH & System Info Check', summaryZh: '只读采集系统、内核、虚拟化与 NAT 端口段', summaryEn: 'Read-only OS, kernel, virtualization & NAT check', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'inspect.rtt_loss', code: 'I2', category: 'inspect', riskBadge: 'read-only', titleZh: '直连延迟与丢包', titleEn: 'Direct Latency & Loss', summaryZh: '采样测算直连延迟与丢包率', summaryEn: 'Measure direct TCP+SSH latency & packet loss', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true, defaultParams: { samples: 4 } },
  { type: 'inspect.fraud_unlock', code: 'I3', category: 'inspect', riskBadge: 'read-only', titleZh: 'IP 风险与流媒体解锁', titleEn: 'IP Risk & Unlock Check', summaryZh: 'Scamalytics 欺诈分及 6 项 AI/流媒体解锁检测', summaryEn: 'Fraud score + 6-service AI/streaming unlock check', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'inspect.return_route', code: 'I4', category: 'inspect', riskBadge: 'read-only', titleZh: '三网回程检测', titleEn: '3-Net Return Route', summaryZh: '探测电信、联通、移动回程线路与 ASN', summaryEn: 'Read-only CT/CU/CM return route check', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'inspect.speedtest_capped', code: 'I5', category: 'inspect', riskBadge: 'read-only', titleZh: '限额带宽测速', titleEn: 'Capped Speedtest', summaryZh: '校验剩余流量配额并严格限制测速流量上限', summaryEn: 'Bandwidth check with strict transfer cap', isSubVariant: false, ports: ['pass', 'fail', 'error'], zeroWrite: true, defaultParams: { maxMb: 10, reserveMinGb: 10 } },
  { type: 'inspect.logs_pull', code: 'I6', category: 'inspect', riskBadge: 'read-only', titleZh: '拉取脱敏日志', titleEn: 'Pull Redacted Logs', summaryZh: '只读拉取系统与服务日志并自动脱敏敏感凭据', summaryEn: 'Read-only journalctl log pull with automatic secret redaction', isSubVariant: true, variantOf: 'inspect.hostfacts', ports: ['pass', 'error'], zeroWrite: true, defaultParams: { unit: 'sing-box', lines: 50 } },
  // 4. Gate (3 + 1 = 4)
  { type: 'gate.if_switch', code: 'G1', category: 'gate', riskBadge: 'gate', titleZh: '条件分支', titleEn: 'Condition Branch', summaryZh: '按 {{ }} 条件表达式路由至通过或未通过分支', summaryEn: 'Evaluate {{ }} condition to pass or fail branch', isSubVariant: false, ports: ['pass', 'fail'], zeroWrite: true, defaultParams: { expression: '{{ 画像.virt != "openvz" }}' } },
  { type: 'gate.circuit_breaker', code: 'G2', category: 'gate', riskBadge: 'gate', titleZh: '风险阈值拦截', titleEn: 'Risk Threshold Gate', summaryZh: '关键指标不达标时自动终止后续写入步骤', summaryEn: 'Stop downstream changes when health thresholds fail', isSubVariant: false, ports: ['pass', 'fail'], zeroWrite: true, defaultParams: { maxFraudScore: 45, maxLossPct: 2, maxRttMs: 120, skipDirectRtt: false } },
  { type: 'gate.rule_prefilter', code: 'G3', category: 'gate', riskBadge: 'gate', titleZh: '规则预过滤（免模型调用）', titleEn: 'Rule Prefilter (0-Token)', summaryZh: '无异常时直接结束，不消耗模型额度', summaryEn: 'Exit immediately without calling an AI model when logs are clean', isSubVariant: false, ports: ['pass', 'clean'], zeroWrite: true, defaultParams: { pattern: '(?i)(error|fatal|panic|timeout)' } },
  { type: 'gate.manual_gate', code: 'G4', category: 'gate', riskBadge: 'gate', titleZh: '人工确认门控', titleEn: 'Manual Approval Gate', summaryZh: '暂停流程等待人工确认后继续', summaryEn: 'Pause workflow until manually approved', isSubVariant: true, variantOf: 'gate.if_switch', ports: ['pass', 'fail'], zeroWrite: true },
  // 5. Action (5 + 2 = 7)
  { type: 'action.ssh_exec', code: 'A1', category: 'action', riskBadge: 'remote-write', titleZh: '执行 SSH 命令 / 脚本', titleEn: 'Run SSH Command / Script', summaryZh: '支持超时、重试与异常分支的远端 SSH 命令', summaryEn: 'Remote SSH command with timeout, retry & error branch', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { command: 'uname -a', mutating: true } },
  { type: 'action.sftp_render', code: 'A2', category: 'action', riskBadge: 'remote-write', titleZh: 'SFTP 上传与配置渲染', titleEn: 'SFTP Upload & Template Render', summaryZh: '渲染 {{ }} 模板并写入远端文件（自动保留 .bak 备份）', summaryEn: 'Render {{ }} template and upload via SFTP with .bak backup', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { remotePath: '/etc/sing-box/note.conf', content: '# {{ host.name }}', createBackup: true } },
  { type: 'action.linux_init', code: 'A3', category: 'action', riskBadge: 'remote-write', titleZh: 'Linux 初始化与加固', titleEn: 'Linux Init & Hardening', summaryZh: '适配 Debian/Alpine/RHEL，自动安全处理 LXC BBR 与防火墙', summaryEn: 'Cross-distro deps, BBR (LXC safe skip) & firewall setup', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { enableBbr: true, enableFirewall: true, allowPorts: '22,443' } },
  { type: 'action.probe_deploy', code: 'A4', category: 'action', riskBadge: 'remote-write', titleZh: '部署监控探针（默认禁用 WebSSH）', titleEn: 'Deploy Monitoring Probe (WebSSH Disabled)', summaryZh: '部署 Komari（--disable-web-ssh）或 CFSM 监控探针', summaryEn: 'Deploy Komari (--disable-web-ssh) or CFSM probe', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { driver: 'komari', endpoint: 'https://probe.local' } },
  { type: 'action.protocol_deploy', code: 'A5', category: 'action', riskBadge: 'remote-write', titleZh: '部署 sing-box 服务', titleEn: 'Deploy sing-box', summaryZh: '检查配置、备份 .prev、校验并安全重启 sing-box', summaryEn: 'Validate config, backup .prev, run sing-box check & restart', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { mode: 'direct', listenPort: 443 } },
  { type: 'action.e2e_verify', code: 'A6', category: 'action', riskBadge: 'remote-write', titleZh: '直连连通性验证（失败自动回滚）', titleEn: 'Direct Connectivity Check & Auto-Rollback', summaryZh: '验证端口监听与可达性，失败时自动回滚 .prev 配置', summaryEn: 'Verify port/service reachability and auto-rollback .prev on failure', isSubVariant: true, variantOf: 'action.protocol_deploy', ports: ['pass', 'error'], zeroWrite: false },
  { type: 'action.notify_export', code: 'A7', category: 'action', riskBadge: 'remote-write', titleZh: '导出配置与报告产物', titleEn: 'Export Config & Report Artifact', summaryZh: '导出桌面端/移动端配置与体检报告，附 SHA-256 校验', summaryEn: 'Export Desktop/Mobile config & report with SHA-256 digest', isSubVariant: true, variantOf: 'action.sftp_render', ports: ['pass', 'error'], zeroWrite: false, defaultParams: { targetClient: 'desktop', publishMode: 'local_http' } },
  // 6. Agent (2 + 1 = 3)
  { type: 'agent.log_analyze', code: 'AI1', category: 'agent', riskBadge: 'ai', titleZh: 'AI 日志分析摘要', titleEn: 'AI Log Summary', summaryZh: '使用巡检模型总结脱敏日志并写入定时报告', summaryEn: 'Summarize redacted logs into a scheduled AI report', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'agent.structured_extract', code: 'AI2', category: 'agent', riskBadge: 'ai', titleZh: 'AI 结构化信息提取', titleEn: 'AI Structured JSON Extract', summaryZh: '从非结构化文本提取结构化 JSON 数据', summaryEn: 'Extract structured JSON fields with AI', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'agent.rescue_hitl', code: 'AI3', category: 'agent', riskBadge: 'ai', titleZh: '人工介入修复', titleEn: 'Assisted Recovery', summaryZh: '异常分支触发修复方案确认，批准后从断点继续', summaryEn: 'Pause on error for review & approval, then resume from breakpoint', isSubVariant: true, variantOf: 'agent.log_analyze', ports: ['pass', 'fail'], zeroWrite: true, defaultParams: { proposedCommand: 'systemctl restart sing-box' } },
];

export const STANDALONE_TEMPLATES_5: OfficialTemplateMeta[] = [
  {
    id: 'tpl-01-new-vps-audit',
    code: '01',
    nameZh: '01 · 新主机只读体检与风险拦截',
    nameEn: '01 · New Host Health Check & Risk Gate',
    descZh: '系统硬件信息 + 直连延迟丢包 + IP 风险与解锁 + 回程 + 限额测速 → 不达标自动拦截停止',
    descEn: 'System info + Direct latency/loss + IP risk & unlock + Return route + Capped speedtest -> Risk Gate',
    badgeZh: '只读体检',
    badgeEn: 'Read-Only',
    badgeTone: 'success',
    definition: {
      id: 'tpl-01-new-vps-audit',
      name: '01 · 新主机只读体检与风险拦截',
      description: 'Read-only host health check and risk threshold gate',
      isOfficial: true,
      templateId: 'tpl-01-new-vps-audit',
      cronEnabled: false,
      defaultMode: 'parallel',
      defaultFailPolicy: 'continue_on_error',
      nodes: [
        { id: 'trigger_01', blockType: 'trigger.manual', title: '选择目标主机', posX: 40, posY: 120, ruleSummary: '绑定待体检主机' },
        { id: 'inspect_02', blockType: 'inspect.hostfacts', title: '系统与硬件信息', posX: 280, posY: 120, ruleSummary: '采集系统、延迟、欺诈分与解锁状态' },
        { id: 'gate_risk_04', blockType: 'gate.circuit_breaker', title: '风险阈值拦截', posX: 520, posY: 120, ruleSummary: '延迟 <= 120ms · 欺诈分 <= 45', params: { maxFraudScore: 45, maxRttMs: 120, maxLossPct: 2, expression: '{{ inspect_02.fraud_score <= 45 && inspect_02.loss_pct <= 2 }}' } },
        { id: 'notify_08', blockType: 'action.notify_export', title: '输出体检报告', posX: 760, posY: 120, ruleSummary: '汇总主机体检报告' },
      ],
      edges: [
        { id: 'e1', fromNodeId: 'trigger_01', fromPort: 'pass', toNodeId: 'inspect_02' },
        { id: 'e2', fromNodeId: 'inspect_02', fromPort: 'pass', toNodeId: 'gate_risk_04' },
        { id: 'e3', fromNodeId: 'gate_risk_04', fromPort: 'pass', toNodeId: 'notify_08' },
      ],
    },
  },
  {
    id: 'tpl-02-direct-proxy',
    code: '02',
    nameZh: '02 · 直连节点初始化与代理部署',
    nameEn: '02 · Direct Node Setup & Proxy Deploy',
    descZh: '只读体检 → 风险阈值拦截 → 部署监控探针（禁用 WebSSH）→ 部署 sing-box（异常触发人工介入修复）→ 直连连通性验证',
    descEn: 'Health check -> Risk gate -> Probe (--disable-web-ssh) -> Deploy sing-box (Assisted Recovery on error) -> Direct Connectivity Check',
    badgeZh: '含异常修复',
    badgeEn: 'Assisted Recovery',
    badgeTone: 'warning',
    definition: {
      id: 'tpl-02-direct-proxy',
      name: '02 · 直连节点初始化与代理部署',
      description: 'Direct node provisioning with risk gate and assisted recovery',
      isOfficial: true,
      templateId: 'tpl-02-direct-proxy',
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        { id: 'trigger_01', blockType: 'trigger.manual', title: '选择目标主机', posX: 40, posY: 120, ruleSummary: '目标：已选主机（先单机试跑）' },
        { id: 'inspect_02', blockType: 'inspect.hostfacts', title: '系统与硬件信息', posX: 280, posY: 120, ruleSummary: '采集系统信息、延迟与风险解锁状态' },
        { id: 'gate_risk_04', blockType: 'gate.circuit_breaker', title: '风险阈值拦截', posX: 520, posY: 120, ruleSummary: '延迟 <= 120ms · 欺诈分 <= 45', params: { maxFraudScore: 45, maxRttMs: 120, maxLossPct: 2, expression: '{{ inspect_02.fraud_score <= 45 && inspect_02.loss_pct <= 2 }}' } },
        { id: 'deploy_05', blockType: 'action.protocol_deploy', title: '部署 sing-box 服务', posX: 760, posY: 120, ruleSummary: 'sing-box 1.12 + 失败自动回滚', params: { mode: 'direct', listenPort: 443 } },
        { id: 'agent_fix_06', blockType: 'agent.rescue_hitl', title: '人工介入修复', posX: 760, posY: 300, ruleSummary: '命中异常分支 → 人工确认后断点续跑', params: { proposedCommand: 'systemctl restart sing-box' } },
        { id: 'verify_07', blockType: 'action.e2e_verify', title: '直连连通性验证', posX: 1000, posY: 120, ruleSummary: '端口监听验证 + .prev 自动回滚保护' },
      ],
      edges: [
        { id: 'e1', fromNodeId: 'trigger_01', fromPort: 'pass', toNodeId: 'inspect_02' },
        { id: 'e2', fromNodeId: 'inspect_02', fromPort: 'pass', toNodeId: 'gate_risk_04' },
        { id: 'e3', fromNodeId: 'gate_risk_04', fromPort: 'pass', toNodeId: 'deploy_05' },
        { id: 'e4', fromNodeId: 'deploy_05', fromPort: 'pass', toNodeId: 'verify_07' },
        { id: 'e5', fromNodeId: 'deploy_05', fromPort: 'error', toNodeId: 'agent_fix_06' },
        { id: 'e6', fromNodeId: 'agent_fix_06', fromPort: 'pass', toNodeId: 'verify_07' },
      ],
    },
  },
  {
    id: 'tpl-03-unlock-landing',
    code: '03',
    nameZh: '03 · 解锁落地节点检测与部署',
    nameEn: '03 · Unlock Landing Node Check & Deploy',
    descZh: '跳过直连延迟与回程，重点核验欺诈分 ≤ 45 与 ChatGPT/Netflix 解锁，部署落地入站',
    descEn: 'Skip direct latency & return-route gates; verify fraud <= 45 & ChatGPT/Netflix unlock',
    badgeZh: '解锁优先',
    badgeEn: 'Unlock-First',
    badgeTone: 'primary',
    definition: {
      id: 'tpl-03-unlock-landing',
      name: '03 · 解锁落地节点检测与部署',
      description: 'Unlock-first landing node provisioning',
      isOfficial: true,
      templateId: 'tpl-03-unlock-landing',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        { id: 'trigger_01', blockType: 'trigger.manual', title: '选择目标主机', posX: 40, posY: 120, ruleSummary: '目标落地节点' },
        { id: 'inspect_fraud', blockType: 'inspect.fraud_unlock', title: 'IP 风险与流媒体解锁', posX: 280, posY: 120, ruleSummary: '核验 ChatGPT / Netflix 解锁' },
        { id: 'gate_landing', blockType: 'gate.circuit_breaker', title: '风险阈值拦截', posX: 520, posY: 120, ruleSummary: '跳过直连延迟 · 欺诈分 <= 45', params: { maxFraudScore: 45, skipDirectRtt: true, requireUnlock: ['ChatGPT', 'Netflix'] } },
        { id: 'deploy_landing', blockType: 'action.protocol_deploy', title: '部署 sing-box 服务', posX: 760, posY: 120, ruleSummary: 'sing-box 落地模式', params: { mode: 'landing', listenPort: 443 } },
      ],
      edges: [
        { id: 'e1', fromNodeId: 'trigger_01', fromPort: 'pass', toNodeId: 'inspect_fraud' },
        { id: 'e2', fromNodeId: 'inspect_fraud', fromPort: 'pass', toNodeId: 'gate_landing' },
        { id: 'e3', fromNodeId: 'gate_landing', fromPort: 'pass', toNodeId: 'deploy_landing' },
      ],
    },
  },
  {
    id: 'tpl-04-linux-harden',
    code: '04',
    nameZh: '04 · 通用 Linux 服务器初始化与加固',
    nameEn: '04 · General Linux Init & Hardening',
    descZh: '系统更新 + BBR（LXC 自动安全跳过）+ 防火墙加固 + 探针部署 + 多机结果汇总',
    descEn: 'OS update + BBR (LXC safe skip) + Firewall + Probe deploy + Aggregate Results',
    badgeZh: '支持先单机试跑',
    badgeEn: 'Canary Ready',
    badgeTone: 'neutral',
    definition: {
      id: 'tpl-04-linux-harden',
      name: '04 · 通用 Linux 服务器初始化与加固',
      description: 'Cross-distro Linux init & hardening',
      isOfficial: true,
      templateId: 'tpl-04-linux-harden',
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        { id: 'trigger_01', blockType: 'trigger.manual', title: '选择目标主机', posX: 40, posY: 120, ruleSummary: '多机初始化目标' },
        { id: 'inspect_02', blockType: 'inspect.hostfacts', title: '系统与硬件信息', posX: 280, posY: 120, ruleSummary: '识别 KVM/LXC 与 sudo/doas' },
        { id: 'init_03', blockType: 'action.linux_init', title: 'Linux 初始化与加固', posX: 520, posY: 120, ruleSummary: 'BBR（LXC 安全跳过）+ 防火墙' },
        { id: 'agg_04', blockType: 'target.result_aggregator', title: '多机结果汇总', posX: 760, posY: 120, ruleSummary: '汇总多机初始化结果' },
      ],
      edges: [
        { id: 'e1', fromNodeId: 'trigger_01', fromPort: 'pass', toNodeId: 'inspect_02' },
        { id: 'e2', fromNodeId: 'inspect_02', fromPort: 'pass', toNodeId: 'init_03' },
        { id: 'e3', fromNodeId: 'init_03', fromPort: 'pass', toNodeId: 'agg_04' },
      ],
    },
  },
  {
    id: 'tpl-05-cron-log-agent',
    code: '05',
    nameZh: '05 · 定时日志巡检与 AI 自动分析',
    nameEn: '05 · Scheduled Log Patrol & AI Analysis',
    descZh: '拉取近 1 小时脱敏日志 → 规则预过滤（无异常免模型调用）→ 异常时生成 AI 巡检摘要',
    descEn: 'Pull redacted logs -> Rule prefilter (0-Token when clean) -> AI patrol summary',
    badgeZh: '定时 + AI',
    badgeEn: 'Schedule + AI',
    badgeTone: 'agent',
    definition: {
      id: 'tpl-05-cron-log-agent',
      name: '05 · 定时日志巡检与 AI 自动分析',
      description: 'Hourly scheduled log patrol with 0-Token prefilter',
      isOfficial: true,
      templateId: 'tpl-05-cron-log-agent',
      cronExpr: '0 * * * *',
      cronEnabled: false,
      defaultMode: 'parallel',
      defaultFailPolicy: 'continue_on_error',
      nodes: [
        { id: 'trigger_cron_01', blockType: 'trigger.cron', title: '定时触发', posX: 40, posY: 120, ruleSummary: '0 * * * * 每小时巡检', params: { cronExpr: '0 * * * *' } },
        { id: 'logs_02', blockType: 'inspect.logs_pull', title: '拉取脱敏日志', posX: 280, posY: 120, ruleSummary: 'journalctl 日志拉取 + 自动脱敏' },
        { id: 'prefilter_03', blockType: 'gate.rule_prefilter', title: '规则预过滤（免模型调用）', posX: 520, posY: 120, ruleSummary: '无异常直接结束，不消耗模型额度' },
        { id: 'ai_patrol_04', blockType: 'agent.log_analyze', title: 'AI 日志分析摘要', posX: 760, posY: 120, ruleSummary: '写入定时巡检报告会话' },
      ],
      edges: [
        { id: 'e1', fromNodeId: 'trigger_cron_01', fromPort: 'pass', toNodeId: 'logs_02' },
        { id: 'e2', fromNodeId: 'logs_02', fromPort: 'pass', toNodeId: 'prefilter_03' },
        { id: 'e3', fromNodeId: 'prefilter_03', fromPort: 'pass', toNodeId: 'ai_patrol_04' },
      ],
    },
  },
];

export function createStandaloneInitialWorkflows(): WorkflowDefinition[] {
  return [
    {
      ...JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_5[4].definition)) as WorkflowDefinition,
      id: 'wf-cron-hourly',
      name: '每小时在役日志巡检',
      description: '规则预过滤（无异常免模型调用）→ AI 自动总结',
      isOfficial: false,
      templateId: 'tpl-05-cron-log-agent',
      cronExpr: '0 * * * *',
      cronEnabled: true,
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
    {
      ...JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_5[1].definition)) as WorkflowDefinition,
      id: 'wf-tokyo-direct',
      name: '东京直连节点部署流',
      description: '只读体检 → 风险阈值拦截 → sing-box 1.12 → 异常人工修复',
      isOfficial: false,
      templateId: 'tpl-02-direct-proxy',
      cronEnabled: false,
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
    {
      ...JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_5[3].definition)) as WorkflowDefinition,
      id: 'wf-bbr-harden',
      name: '全量 BBR 与防火墙加固',
      description: 'Debian/Alpine 自动适配 · 失败即停',
      isOfficial: false,
      templateId: 'tpl-04-linux-harden',
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
  ];
}

export function createStandaloneSampleRun(): RunDetail {
  const wf = createStandaloneInitialWorkflows()[1];
  const now = new Date().toISOString();
  return {
    id: 'run-108',
    workflowId: wf.id,
    workflowName: wf.name,
    triggerSource: 'manual',
    mode: 'canary',
    failPolicy: 'stop_on_error',
    status: 'passed',
    hostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    canaryHostId: 'jp-tokyo-01',
    definitionSnapshot: wf,
    hostStates: {
      'jp-tokyo-01': {
        hostId: 'jp-tokyo-01',
        hostName: 'JP-Tokyo-01',
        stage: 'canary',
        status: 'pass',
        zeroWrite: false,
        zeroTokens: true,
        durationMs: 4210,
        summary: 'System check -> RTT 38ms -> sing-box check OK -> Connectivity PASS',
        startedAt: now,
        finishedAt: now,
      },
      'sg-bgp-02': {
        hostId: 'sg-bgp-02',
        hostName: 'SG-BGP-02',
        stage: 'rollout',
        status: 'pass',
        zeroWrite: false,
        zeroTokens: true,
        durationMs: 5120,
        summary: 'First host verified -> Remaining rollout PASS',
        startedAt: now,
        finishedAt: now,
      },
    },
    steps: [
      {
        id: 'step-108-jp-deploy',
        runId: 'run-108',
        hostId: 'jp-tokyo-01',
        nodeId: 'deploy_05',
        blockType: 'action.protocol_deploy',
        status: 'pass',
        outPort: 'pass',
        input: { mode: 'direct', listenPort: 443 },
        output: {
          run_id: 108,
          host: 'jp-tokyo-01',
          mode: 'canary',
          duration_ms: 4210,
          credential_ref: 'vault://ssh-jp-01',
          secret_exposure: 'REDACTED',
          status: 'PASS',
        },
        logsText: '[20:17:09] deploy sing-box check=passed credential=vault://ssh-jp-01 token=[REDACTED] status=PASS',
        zeroWrite: false,
        durationMs: 4210,
        attempt: 1,
        startedAt: now,
        finishedAt: now,
      },
      {
        id: 'step-108-sg-deploy',
        runId: 'run-108',
        hostId: 'sg-bgp-02',
        nodeId: 'deploy_05',
        blockType: 'action.protocol_deploy',
        status: 'pass',
        outPort: 'pass',
        input: { mode: 'direct', listenPort: 443 },
        output: {
          run_id: 108,
          host: 'sg-bgp-02',
          mode: 'canary',
          duration_ms: 5120,
          credential_ref: 'vault://ssh-sg-02',
          secret_exposure: 'REDACTED',
          status: 'PASS',
        },
        logsText: '[20:17:14] deploy sing-box check=passed credential=vault://ssh-sg-02 token=[REDACTED] status=PASS',
        zeroWrite: false,
        durationMs: 5120,
        attempt: 1,
        startedAt: now,
        finishedAt: now,
      },
    ],
    summary: '2/2 PASS · 9.3s',
    zeroTokens: true,
    startedAt: now,
    finishedAt: now,
  };
}

export function validateWorkflowClient(def: WorkflowDefinition): ValidationReport {
  const issues: ValidationIssue[] = [];
  if (!def.nodes || def.nodes.length === 0) {
    issues.push({ code: 'EMPTY_WORKFLOW', message: 'Workflow has no nodes' });
    return { valid: false, issues };
  }
  const nodeMap = new Map<string, WorkflowDefinition['nodes'][number]>();
  const triggers: string[] = [];
  for (const n of def.nodes) {
    if (!n.id.trim()) {
      issues.push({ code: 'EMPTY_NODE_ID', message: 'Node ID cannot be empty' });
      continue;
    }
    if (nodeMap.has(n.id)) {
      issues.push({ nodeId: n.id, code: 'DUPLICATE_NODE_ID', message: `Duplicate node ID ${n.id}` });
      continue;
    }
    nodeMap.set(n.id, n);
    if (n.blockType.startsWith('trigger.')) {
      triggers.push(n.id);
    }
  }
  if (triggers.length === 0) {
    issues.push({ code: 'MISSING_TRIGGER', message: 'Workflow needs at least one trigger node' });
  }

  const adj = new Map<string, string[]>();
  const indeg = new Map<string, number>();
  for (const id of nodeMap.keys()) {
    adj.set(id, []);
    indeg.set(id, 0);
  }
  for (const e of def.edges ?? []) {
    if (e.fromNodeId === e.toNodeId) {
      issues.push({ edgeId: e.id, nodeId: e.fromNodeId, code: 'SELF_LOOP', message: `Self-loop on ${e.fromNodeId} is not allowed` });
      continue;
    }
    if (!nodeMap.has(e.fromNodeId) || !nodeMap.has(e.toNodeId)) {
      issues.push({ edgeId: e.id, code: 'UNKNOWN_ENDPOINT', message: `Unknown edge endpoint ${e.fromNodeId} -> ${e.toNodeId}` });
      continue;
    }
    adj.get(e.fromNodeId)?.push(e.toNodeId);
    indeg.set(e.toNodeId, (indeg.get(e.toNodeId) ?? 0) + 1);
  }

  const q: string[] = [];
  for (const [id, d] of indeg.entries()) {
    if (d === 0) q.push(id);
  }
  const order: string[] = [];
  while (q.length > 0) {
    const cur = q.shift()!;
    order.push(cur);
    for (const nxt of adj.get(cur) ?? []) {
      const nd = (indeg.get(nxt) ?? 0) - 1;
      indeg.set(nxt, nd);
      if (nd === 0) q.push(nxt);
    }
  }
  if (order.length < nodeMap.size) {
    issues.push({ code: 'DAG_CYCLE', message: 'Cycle detected in workflow graph' });
  }

  // Reachability check from triggers
  if (triggers.length > 0) {
    const seen = new Set<string>(triggers);
    const bfs = [...triggers];
    while (bfs.length > 0) {
      const cur = bfs.shift()!;
      for (const nxt of adj.get(cur) ?? []) {
        if (!seen.has(nxt)) {
          seen.add(nxt);
          bfs.push(nxt);
        }
      }
    }
    for (const id of nodeMap.keys()) {
      if (!seen.has(id)) {
        issues.push({ nodeId: id, code: 'ORPHAN_NODE', message: `Disconnected orphan node ${id}` });
      }
    }
  }

  // Validate {{ }} expressions syntax & basic upstream references
  const builtinRoots = new Set(['host', 'slot', 'trigger', 'steps', '画像', '延迟', '欺诈', '解锁', '路由', '测速', '日志']);
  for (const n of def.nodes) {
    if (!n.params) continue;
    for (const [k, v] of Object.entries(n.params)) {
      if (typeof v !== 'string') continue;
      if (v.includes('{{') || v.includes('}}') || k === 'expression') {
        const open = (v.match(/\{\{/g) ?? []).length;
        const close = (v.match(/\}\}/g) ?? []).length;
        if (open !== close) {
          issues.push({ nodeId: n.id, code: 'INVALID_EXPRESSION', message: `Unclosed {{ }} expression in ${n.id}.${k}` });
          continue;
        }
        const matches = Array.from(v.matchAll(/\{\{([\s\S]*?)\}\}/g));
        for (const m of matches) {
          const inner = m[1].trim();
          if (!inner) {
            issues.push({ nodeId: n.id, code: 'INVALID_EXPRESSION', message: `Empty {{ }} expression in ${n.id}.${k}` });
            continue;
          }
          const identMatches = Array.from(inner.matchAll(/([a-zA-Z_\u4E00-\u9FFF][a-zA-Z0-9_\-\u4E00-\u9FFF]*)\./g));
          for (const im of identMatches) {
            const root = im[1];
            if (!builtinRoots.has(root) && !nodeMap.has(root)) {
              issues.push({ nodeId: n.id, code: 'INVALID_EXPRESSION', message: `Unknown upstream reference "${root}" in ${n.id}` });
            }
          }
        }
      }
    }
  }

  return { valid: issues.length === 0, issues, order };
}
