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
  { type: 'trigger.manual', code: 'T1', category: 'trigger', riskBadge: 'trigger', titleZh: '手动 / 选机触发', titleEn: 'Manual / Host Select Trigger', summaryZh: '绑定左侧树或界面勾选的目标 VPS 启动流程', summaryEn: 'Trigger workflow for selected VPS hosts', isSubVariant: false, ports: ['pass'], zeroWrite: true, defaultParams: { hostIds: [] } },
  { type: 'trigger.merchant_email', code: 'T2', category: 'trigger', riskBadge: 'trigger', titleZh: '商家文本导入触发', titleEn: 'Merchant Email Import Trigger', summaryZh: '解析商家开通邮件并脱敏生成 Vault 引用', summaryEn: 'Parse merchant provisioning email safely', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'trigger.cron', code: 'T3', category: 'trigger', riskBadge: 'trigger', titleZh: 'Cron 定时触发', titleEn: 'Cron Schedule Trigger', summaryZh: '按 5 段 Cron 表达式周期唤醒流程', summaryEn: 'Fire workflow on 5-field Cron expression', isSubVariant: false, ports: ['pass'], zeroWrite: true, defaultParams: { cronExpr: '0 * * * *' } },
  { type: 'trigger.threshold_alert', code: 'T4', category: 'trigger', riskBadge: 'trigger', titleZh: '探针 / 阈值告警触发', titleEn: 'Probe / Threshold Alert Trigger', summaryZh: '当延迟、丢包、CPU/RAM 或流量配额越限时触发', summaryEn: 'Trigger on probe threshold breach', isSubVariant: false, ports: ['pass', 'fail'], zeroWrite: true },
  // 2. Scope (3)
  { type: 'target.host_filter', code: 'S1', category: 'scope', riskBadge: 'scope', titleZh: 'VPS 动态筛选器', titleEn: 'VPS Dynamic Filter', summaryZh: '按标签、角色、在线状态筛选主机', summaryEn: 'Filter hosts by tag, role, or status', isSubVariant: false, ports: ['pass'], zeroWrite: true },
  { type: 'target.multihost_strategy', code: 'S2', category: 'scope', riskBadge: 'scope', titleZh: '多机执行策略', titleEn: 'Multi-Host Strategy', summaryZh: '设定并行 / 串行 / 金丝雀先试 1 台', summaryEn: 'Configure parallel / serial / canary strategy', isSubVariant: false, ports: ['pass'], zeroWrite: true, defaultParams: { mode: 'canary', failPolicy: 'stop_on_error' } },
  { type: 'target.result_aggregator', code: 'S3', category: 'scope', riskBadge: 'scope', titleZh: '多机结果聚合器', titleEn: 'Multi-Host Result Aggregator', summaryZh: '汇总各主机执行状态与耗时矩阵', summaryEn: 'Aggregate per-host execution outcomes', isSubVariant: false, ports: ['pass'], zeroWrite: true },
  // 3. Inspect (5 + 1 = 6)
  { type: 'inspect.hostfacts', code: 'I1', category: 'inspect', riskBadge: 'read-only', titleZh: 'SSH 连通与 HostFacts 画像', titleEn: 'SSH & HostFacts Probe', summaryZh: '零写入采集 OS、内核、虚拟化、NAT 端口段', summaryEn: 'Read-only OS, virt, CPU/RAM & NAT probe', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'inspect.rtt_loss', code: 'I2', category: 'inspect', riskBadge: 'read-only', titleZh: '物理网卡真连延迟与丢包', titleEn: 'Direct NIC RTT & Loss', summaryZh: '并发采样测算直连延迟与丢包率', summaryEn: 'Measure direct TCP+SSH RTT & packet loss', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true, defaultParams: { samples: 8 } },
  { type: 'inspect.fraud_unlock', code: 'I3', category: 'inspect', riskBadge: 'read-only', titleZh: 'IP 欺诈分与 AI/流媒体解锁', titleEn: 'Fraud Score & Unlock Matrix', summaryZh: 'Scamalytics 欺诈分及 6 项流媒体/AI 解锁', summaryEn: 'Fraud score + 6-service AI/streaming unlock', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'inspect.return_route', code: 'I4', category: 'inspect', riskBadge: 'read-only', titleZh: '三网回程路由检测', titleEn: '3-Net Return Route Probe', summaryZh: '探测电信/联通/移动回程 ASN 与线路', summaryEn: 'Read-only CT/CU/CM return route check', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'inspect.speedtest_capped', code: 'I5', category: 'inspect', riskBadge: 'read-only', titleZh: '限额带宽测速（防跑超流量）', titleEn: 'Quota-Capped Speedtest', summaryZh: '校验剩余流量配额并严格截断测速上限', summaryEn: 'Bandwidth probe with hard transfer cap', isSubVariant: false, ports: ['pass', 'fail', 'error'], zeroWrite: true, defaultParams: { maxMb: 10, reserveMinGb: 10 } },
  { type: 'inspect.logs_pull', code: 'I6', category: 'inspect', riskBadge: 'read-only', titleZh: '多机系统/服务日志拉取（自动脱敏）', titleEn: 'Pull Redacted System/Service Logs', summaryZh: '只读拉取 journalctl 日志并经 Vault 脱敏', summaryEn: 'Read-only journalctl pull with Vault redaction', isSubVariant: true, variantOf: 'inspect.hostfacts', ports: ['pass', 'error'], zeroWrite: true, defaultParams: { unit: 'sing-box', lines: 50 } },
  // 4. Gate (3 + 1 = 4)
  { type: 'gate.if_switch', code: 'G1', category: 'gate', riskBadge: 'gate', titleZh: 'IF / Switch 条件分支', titleEn: 'IF / Switch Condition', summaryZh: '解析 {{ }} 表达式路由至 Pass / Fail', summaryEn: 'Evaluate {{ }} expression to pass/fail port', isSubVariant: false, ports: ['pass', 'fail'], zeroWrite: true, defaultParams: { expression: '{{ 画像.virt != "openvz" }}' } },
  { type: 'gate.circuit_breaker', code: 'G2', category: 'gate', riskBadge: 'gate', titleZh: '硬熔断红线门控', titleEn: 'Hard Circuit-Breaker Gate', summaryZh: '红线不达标零写入终止并生成退款证据', summaryEn: 'Zero-write abort + bilingual refund ticket', isSubVariant: false, ports: ['pass', 'fail'], zeroWrite: true, defaultParams: { maxFraudScore: 45, maxLossPct: 2, maxRttMs: 120, skipDirectRtt: false } },
  { type: 'gate.rule_prefilter', code: 'G3', category: 'gate', riskBadge: 'gate', titleZh: '规则预过滤（0 Token）', titleEn: 'Rule Prefilter (0-Token)', summaryZh: '无异常直接 0 Token 静默结束', summaryEn: 'Silent 0-Token exit when logs are clean', isSubVariant: false, ports: ['pass', 'clean'], zeroWrite: true, defaultParams: { pattern: '(?i)(error|fatal|panic|timeout)' } },
  { type: 'gate.manual_gate', code: 'G4', category: 'gate', riskBadge: 'gate', titleZh: '人工停靠确认门（Manual Gate）', titleEn: 'Manual Approval Gate', summaryZh: '暂停流程等待操作员人工放行', summaryEn: 'Pause workflow for operator approval', isSubVariant: true, variantOf: 'gate.if_switch', ports: ['pass', 'fail'], zeroWrite: true },
  // 5. Action (5 + 2 = 7)
  { type: 'action.ssh_exec', code: 'A1', category: 'action', riskBadge: 'remote-write', titleZh: '执行 SSH 命令 / 自定义脚本', titleEn: 'Execute SSH Command / Script', summaryZh: '带超时、重试与异常出口的 SSH 命令', summaryEn: 'Remote SSH command with timeout & error port', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { command: 'uname -a', mutating: true } },
  { type: 'action.sftp_render', code: 'A2', category: 'action', riskBadge: 'remote-write', titleZh: 'SFTP 上传与配置模板渲染', titleEn: 'SFTP Upload & Template Render', summaryZh: '渲染 {{ }} 并写入远端文件（保留 .bak）', summaryEn: 'Render {{ }} template + SFTP .bak upload', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { remotePath: '/etc/sing-box/note.conf', content: '# {{ host.name }}', createBackup: true } },
  { type: 'action.linux_init', code: 'A3', category: 'action', riskBadge: 'remote-write', titleZh: 'Linux 基础初始化（依赖/BBR/防火墙）', titleEn: 'Linux Init & Hardening (Deps/BBR/Firewall)', summaryZh: '适配 Debian/Alpine 与 KVM/LXC 安全跳过', summaryEn: 'Adapt apt/apk, BBR (patch_blocked_lxc) & firewall', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { enableBbr: true, enableFirewall: true, allowPorts: '22,443' } },
  { type: 'action.probe_deploy', code: 'A4', category: 'action', riskBadge: 'remote-write', titleZh: '监控探针部署（默认禁用 WebSSH）', titleEn: 'Deploy Probe Agent (WebSSH Disabled)', summaryZh: 'Komari (--disable-web-ssh) / CFSM 部署', summaryEn: 'Komari (--disable-web-ssh) or CFSM probe', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { driver: 'komari', endpoint: 'https://probe.local' } },
  { type: 'action.protocol_deploy', code: 'A5', category: 'action', riskBadge: 'remote-write', titleZh: '翻墙协议栈部署（sing-box）', titleEn: 'Protocol Stack Deploy (sing-box)', summaryZh: '校验 NAT/AI SOP、备份 .prev、sing-box check', summaryEn: 'SOP check, .prev backup, sing-box check & restart', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: false, defaultParams: { mode: 'direct', listenPort: 443 } },
  { type: 'action.e2e_verify', code: 'A6', category: 'action', riskBadge: 'remote-write', titleZh: '物理网卡端到端真连验收（失败自动回滚）', titleEn: 'E2E NIC Verify & Auto-Rollback', summaryZh: '端口/进程与可达性验收，失败自动回滚 .prev', summaryEn: 'Verify NIC/port/readback & auto-rollback .prev', isSubVariant: true, variantOf: 'action.protocol_deploy', ports: ['pass', 'error'], zeroWrite: false },
  { type: 'action.notify_export', code: 'A7', category: 'action', riskBadge: 'remote-write', titleZh: '通知与产物导出', titleEn: 'Notify & Artifact Export', summaryZh: 'Desktop/Mobile 产物导出及 SHA-256 校验', summaryEn: 'Export Desktop/Mobile artifact & SHA-256 check', isSubVariant: true, variantOf: 'action.sftp_render', ports: ['pass', 'error'], zeroWrite: false, defaultParams: { targetClient: 'desktop', publishMode: 'local_http' } },
  // 6. Agent (2 + 1 = 3)
  { type: 'agent.log_analyze', code: 'AI1', category: 'agent', riskBadge: 'ai', titleZh: 'Agent 日志分析与总结', titleEn: 'Agent Log Analysis & Summary', summaryZh: '巡检模型分析脱敏日志写入定时报告会话', summaryEn: 'Summarize redacted logs into Agent session', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'agent.structured_extract', code: 'AI2', category: 'agent', riskBadge: 'ai', titleZh: 'Agent 结构化文本提取', titleEn: 'Agent Structured JSON Extract', summaryZh: '从非结构化文本提取强类型 JSON', summaryEn: 'Extract structured JSON via LLM', isSubVariant: false, ports: ['pass', 'error'], zeroWrite: true },
  { type: 'agent.rescue_hitl', code: 'AI3', category: 'agent', riskBadge: 'ai', titleZh: 'Agent 异常修复审批（HITL 断点续跑）', titleEn: 'Agent Rescue HITL Breakpoint', summaryZh: '异常出口触发 HITL 审批并在批准后断点续跑', summaryEn: 'Pause on Error exit, open HITL & resume on approve', isSubVariant: true, variantOf: 'agent.log_analyze', ports: ['pass', 'fail'], zeroWrite: true, defaultParams: { proposedCommand: 'systemctl restart sing-box' } },
];

export const STANDALONE_TEMPLATES_5: OfficialTemplateMeta[] = [
  {
    id: 'tpl-01-new-vps-audit',
    code: '01',
    nameZh: '01 · 新机无痕验货与退款取证',
    nameEn: '01 · New VPS Zero-Write Audit & Refund Evidence',
    descZh: 'HostFacts + 延迟丢包 + 欺诈分与解锁 + 回程 + 限额测速 → 硬熔断输出双语退款证据',
    descEn: 'HostFacts + RTT/Loss + Fraud/Unlock + Return Route + Capped Speedtest -> Hard Circuit Breaker',
    badgeZh: '零写入',
    badgeEn: 'Zero-Write',
    badgeTone: 'success',
    definition: {
      id: 'tpl-01-new-vps-audit',
      name: '01 · 新机无痕验货与退款取证',
      description: 'Zero-write VPS audit and refund evidence chain',
      isOfficial: true,
      templateId: 'tpl-01-new-vps-audit',
      cronEnabled: false,
      defaultMode: 'parallel',
      defaultFailPolicy: 'continue_on_error',
      nodes: [
        { id: 'trigger_01', blockType: 'trigger.manual', title: '选机触发', posX: 40, posY: 120, ruleSummary: '绑定待验货主机' },
        { id: 'inspect_02', blockType: 'inspect.hostfacts', title: 'HostFacts + 延迟 + 欺诈', posX: 280, posY: 120, ruleSummary: 'HostFacts + RTT + Fraud + Unlock' },
        { id: 'gate_risk_04', blockType: 'gate.circuit_breaker', title: '硬熔断红线门控', posX: 520, posY: 120, ruleSummary: '延迟 <= 120ms · 欺诈分 <= 45', params: { maxFraudScore: 45, maxRttMs: 120, maxLossPct: 2, expression: '{{ inspect_02.fraud_score <= 45 && inspect_02.loss_pct <= 2 }}' } },
        { id: 'notify_08', blockType: 'action.notify_export', title: '输出验货报告', posX: 760, posY: 120, ruleSummary: '生成验货与退款工单证据' },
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
    nameZh: '02 · 翻墙直连主机开荒上线',
    nameEn: '02 · Direct Proxy VPS Provisioning',
    descZh: '无痕体检链 → 硬熔断 → 探针部署(禁用WebSSH) → 协议栈部署(含异常口联动 Agent HITL) → 物理真连验收',
    descEn: 'Audit -> Circuit Breaker -> Komari (--disable-web-ssh) -> Sing-Box (Error->HITL) -> E2E Verify',
    badgeZh: '含 HITL 异常口',
    badgeEn: 'HITL Rescue',
    badgeTone: 'warning',
    definition: {
      id: 'tpl-02-direct-proxy',
      name: '02 · 翻墙直连主机开荒上线',
      description: 'Direct proxy provisioning with circuit breaker and Agent HITL rescue',
      isOfficial: true,
      templateId: 'tpl-02-direct-proxy',
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        { id: 'trigger_01', blockType: 'trigger.manual', title: '01 · 选机触发', posX: 40, posY: 120, ruleSummary: '目标：已选主机 (金丝雀)' },
        { id: 'inspect_02', blockType: 'inspect.hostfacts', title: '02 · 无痕体检链', posX: 280, posY: 120, ruleSummary: 'HostFacts + 延迟 + 欺诈分与解锁' },
        { id: 'gate_risk_04', blockType: 'gate.circuit_breaker', title: '04 · 硬熔断门控', posX: 520, posY: 120, ruleSummary: '延迟 <= 120ms · 欺诈分 <= 45', params: { maxFraudScore: 45, maxRttMs: 120, maxLossPct: 2, expression: '{{ inspect_02.fraud_score <= 45 && inspect_02.loss_pct <= 2 }}' } },
        { id: 'deploy_05', blockType: 'action.protocol_deploy', title: '05 · 协议栈部署', posX: 760, posY: 120, ruleSummary: 'sing-box 1.12 + 失败自动回滚', params: { mode: 'direct', listenPort: 443 } },
        { id: 'agent_fix_06', blockType: 'agent.rescue_hitl', title: '06 · Agent 自愈审批', posX: 760, posY: 300, ruleSummary: '异常出口命中 -> HITL 断点续跑', params: { proposedCommand: 'systemctl restart sing-box' } },
        { id: 'verify_07', blockType: 'action.e2e_verify', title: '07 · 真连验收', posX: 1000, posY: 120, ruleSummary: '端口监听 + .prev 回滚保护' },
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
    nameZh: '03 · 解锁落地机专用验货上线',
    nameEn: '03 · Unlock Landing VPS Provisioning',
    descZh: '跳过直连延迟与回程，重点核验欺诈分 ≤ 45 与 ChatGPT/Netflix 解锁，部署落地入站',
    descEn: 'Skip direct RTT & return-route gates; verify fraud <= 45 & ChatGPT/Netflix unlock',
    badgeZh: '解锁优先',
    badgeEn: 'Unlock-First',
    badgeTone: 'primary',
    definition: {
      id: 'tpl-03-unlock-landing',
      name: '03 · 解锁落地机专用验货上线',
      description: 'Unlock-first landing VPS provisioning',
      isOfficial: true,
      templateId: 'tpl-03-unlock-landing',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        { id: 'trigger_01', blockType: 'trigger.manual', title: '选机触发', posX: 40, posY: 120, ruleSummary: '目标落地机' },
        { id: 'inspect_fraud', blockType: 'inspect.fraud_unlock', title: '欺诈分与解锁', posX: 280, posY: 120, ruleSummary: '核验 ChatGPT / Netflix' },
        { id: 'gate_landing', blockType: 'gate.circuit_breaker', title: '落地解锁门控', posX: 520, posY: 120, ruleSummary: '跳过直连延迟 · fraud <= 45', params: { maxFraudScore: 45, skipDirectRtt: true, requireUnlock: ['ChatGPT', 'Netflix'] } },
        { id: 'deploy_landing', blockType: 'action.protocol_deploy', title: '部署落地协议栈', posX: 760, posY: 120, ruleSummary: 'sing-box landing 模式', params: { mode: 'landing', listenPort: 443 } },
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
    descZh: '系统更新 + BBR（LXC 自动安全跳过）+ 防火墙加固 + 探针部署 + 多机聚合报告',
    descEn: 'OS update + BBR (LXC safe skip) + Firewall + Probe deploy + Aggregator',
    badgeZh: '金丝雀支持',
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
        { id: 'trigger_01', blockType: 'trigger.manual', title: '选机触发', posX: 40, posY: 120, ruleSummary: '多机初始化目标' },
        { id: 'inspect_02', blockType: 'inspect.hostfacts', title: '环境画像探测', posX: 280, posY: 120, ruleSummary: '识别 KVM/LXC 与 sudo/doas' },
        { id: 'init_03', blockType: 'action.linux_init', title: 'Linux 加固初始化', posX: 520, posY: 120, ruleSummary: 'BBR/patch_blocked_lxc + 防火墙' },
        { id: 'agg_04', blockType: 'target.result_aggregator', title: '多机结果聚合', posX: 760, posY: 120, ruleSummary: '汇总多机初始化矩阵' },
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
    nameZh: '05 · VPS 定时日志推送 Agent 自动分析',
    nameEn: '05 · Cron Log Patrol & Agent Analysis',
    descZh: '拉取近 1h 脱敏日志 → 0-Token 规则预过滤 → 有异常时唤醒 Agent 摘要写入定时报告会话',
    descEn: 'Pull redacted logs -> 0-Token prefilter -> Patrol Agent summary session',
    badgeZh: 'Cron + AI',
    badgeEn: 'Cron + AI',
    badgeTone: 'agent',
    definition: {
      id: 'tpl-05-cron-log-agent',
      name: '05 · VPS 定时日志推送 Agent 自动分析',
      description: 'Hourly Cron log patrol with 0-Token prefilter',
      isOfficial: true,
      templateId: 'tpl-05-cron-log-agent',
      cronExpr: '0 * * * *',
      cronEnabled: false,
      defaultMode: 'parallel',
      defaultFailPolicy: 'continue_on_error',
      nodes: [
        { id: 'trigger_cron_01', blockType: 'trigger.cron', title: 'Cron 定时触发', posX: 40, posY: 120, ruleSummary: '0 * * * * 每小时巡检', params: { cronExpr: '0 * * * *' } },
        { id: 'logs_02', blockType: 'inspect.logs_pull', title: '拉取脱敏日志', posX: 280, posY: 120, ruleSummary: 'journalctl + Vault 脱敏' },
        { id: 'prefilter_03', blockType: 'gate.rule_prefilter', title: '规则预过滤 (0 Token)', posX: 520, posY: 120, ruleSummary: '无异常 0 Token 静默结束' },
        { id: 'ai_patrol_04', blockType: 'agent.log_analyze', title: 'Agent 日志分析摘要', posX: 760, posY: 120, ruleSummary: '写入定时日志报告会话' },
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
      description: '规则预过滤（无异常 0 Token 结束）→ Ollama Cloud 总结',
      isOfficial: false,
      templateId: 'tpl-05-cron-log-agent',
      cronExpr: '0 * * * *',
      cronEnabled: true,
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
    {
      ...JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_5[1].definition)) as WorkflowDefinition,
      id: 'wf-tokyo-direct',
      name: '东京直连开荒定制流',
      description: '无痕体检 → 硬熔断 → sing-box 1.12 → 异常口联动 Agent',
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
        summary: 'HostFacts -> RTT 38ms -> sing-box check OK -> E2E verify PASS',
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
        summary: 'Canary verified -> Stage 2 rollout PASS',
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
