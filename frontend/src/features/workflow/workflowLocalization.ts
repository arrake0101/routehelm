import { hasCjk, resolveEffectiveLocale, translate } from '@/lib/i18n';
import type {
  BlockMeta,
  OfficialTemplateMeta,
  WorkflowDefinition,
  WorkflowNode,
} from '@/lib/workflow-types';

export function formatWorkflowText(
  text: string,
  vars: Record<string, string | number>,
): string {
  let out = text;
  for (const [key, val] of Object.entries(vars)) {
    const str = String(val);
    out = out.replaceAll(`{{${key}}}`, str).replaceAll(`{${key}}`, str);
  }
  return out;
}

export function isZhLocale(locale: string): boolean {
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
}

export function runStatusBadgeVariant(
  status: string,
): 'success' | 'agent' | 'danger' | 'warning' {
  const normalized = status.toLowerCase();
  if (
    normalized === 'passed' ||
    normalized === 'pass' ||
    normalized === 'succeeded' ||
    normalized === 'success'
  ) {
    return 'success';
  }
  if (normalized === 'partial') return 'warning';
  if (normalized === 'waiting_hitl' || normalized === 'waiting_gate') return 'agent';
  if (
    normalized === 'failed' ||
    normalized === 'fail' ||
    normalized === 'aborted' ||
    normalized === 'error' ||
    normalized === 'circuit_broken' ||
    normalized === 'rolled_back' ||
    normalized === 'interrupted'
  ) {
    return 'danger';
  }
  return 'warning';
}

export function localizeRunStatus(locale: string, status: string): string {
  const normalized = status.toLowerCase();
  switch (normalized) {
    case 'passed':
    case 'pass':
    case 'succeeded':
    case 'success':
      return translate(locale, 'workflow.status.passed');
    case 'partial':
      return translate(locale, 'workflow.status.partial');
    case 'aborted':
      return translate(locale, 'workflow.status.aborted');
    case 'failed':
    case 'fail':
    case 'error':
      return translate(locale, 'workflow.status.failed');
    case 'waiting_hitl':
      return translate(locale, 'workflow.status.waitingHitl');
    case 'waiting_gate':
      return translate(locale, 'workflow.status.waitingGate');
    case 'circuit_broken':
      return translate(locale, 'workflow.status.circuitBroken');
    case 'rolled_back':
      return translate(locale, 'workflow.status.rolledBack');
    case 'interrupted':
      return translate(locale, 'workflow.status.interrupted');
    case 'running':
      return translate(locale, 'workflow.status.runRunning');
    case 'pending':
      return translate(locale, 'workflow.status.pending');
    case 'paused':
      return translate(locale, 'workflow.status.paused');
    default:
      return status;
  }
}

export function sanitizeInternalIdentifiers(text: string, locale: string): string {
  if (!text) return text;
  const zh = isZhLocale(locale);
  let out = text;
  out = out.replace(/\(LXC safe patch_blocked_lxc\)/gi, '(LXC safe skip)');
  out = out.replace(/\(safe patch_blocked_lxc on LXC\)/gi, '(LXC safe skip)');
  out = out.replace(/\(patch_blocked_lxc\)/gi, zh ? '(LXC 安全跳过)' : '(LXC safe skip)');
  out = out.replace(/（只读跳过\s*patch_blocked_lxc）/gi, '（LXC 安全跳过）');
  out = out.replace(/BBR\/patch_blocked_lxc/gi, zh ? 'BBR (LXC 安全跳过)' : 'BBR (LXC safe skip)');
  out = out.replace(/patch_blocked_lxc/gi, zh ? 'LXC 安全跳过' : 'LXC safe skip');
  return out;
}

export function localizePortLabel(locale: string, port: string): string {
  switch (port) {
    case 'pass':
      return translate(locale, 'workflow.port.pass');
    case 'fail':
      return translate(locale, 'workflow.port.fail');
    case 'error':
      return translate(locale, 'workflow.port.error');
    case 'clean':
      return translate(locale, 'workflow.port.clean');
    default:
      return port;
  }
}

export function localizeExecMode(locale: string, mode: string): string {
  switch (mode) {
    case 'canary':
      return translate(locale, 'workflow.option.mode.canary');
    case 'serial':
      return translate(locale, 'workflow.option.mode.serial');
    case 'parallel':
      return translate(locale, 'workflow.option.mode.parallel');
    default:
      return mode;
  }
}

export function localizeBlockOption(
  locale: string,
  fieldKey: string,
  opt: string,
): string {
  if (!opt) {
    return translate(locale, 'workflow.option.any');
  }
  if (fieldKey === 'role') {
    const keyMap: Record<string, string> = {
      direct: 'workflow.option.role.direct',
      relay: 'workflow.option.role.relay',
      landing: 'workflow.option.role.landing',
      general: 'workflow.option.role.general',
      fixed_host: 'workflow.option.role.fixed_host',
    };
    return keyMap[opt] ? translate(locale, keyMap[opt]) : opt;
  }
  if (fieldKey === 'networkMode') {
    const keyMap: Record<string, string> = {
      public_ip: 'workflow.option.net.public_ip',
      nat: 'workflow.option.net.nat',
      ipv6_only: 'workflow.option.net.ipv6_only',
    };
    return keyMap[opt] ? translate(locale, keyMap[opt]) : opt;
  }
  if (fieldKey === 'mode') {
    const keyMap: Record<string, string> = {
      canary: 'workflow.option.mode.canary',
      serial: 'workflow.option.mode.serial',
      parallel: 'workflow.option.mode.parallel',
      direct: 'workflow.option.deployMode.direct',
      landing: 'workflow.option.deployMode.landing',
    };
    return keyMap[opt] ? translate(locale, keyMap[opt]) : opt;
  }
  if (fieldKey === 'failPolicy') {
    const keyMap: Record<string, string> = {
      stop_on_error: 'workflow.option.failPolicy.stop_on_error',
      continue_on_error: 'workflow.option.failPolicy.continue_on_error',
    };
    return keyMap[opt] ? translate(locale, keyMap[opt]) : opt;
  }
  if (fieldKey === 'driver') {
    const keyMap: Record<string, string> = {
      komari: 'workflow.option.driver.komari',
      cfsm: 'workflow.option.driver.cfsm',
    };
    return keyMap[opt] ? translate(locale, keyMap[opt]) : opt;
  }
  if (fieldKey === 'targetClient') {
    const keyMap: Record<string, string> = {
      desktop: 'workflow.option.client.desktop',
      mobile: 'workflow.option.client.mobile',
    };
    return keyMap[opt] ? translate(locale, keyMap[opt]) : opt;
  }
  if (fieldKey === 'status') {
    const keyMap: Record<string, string> = {
      online: 'host.overview.statusOnline',
      offline: 'host.overview.statusOffline',
      error: 'host.overview.statusError',
      unknown: 'host.overview.statusNotProbed',
    };
    return keyMap[opt] ? translate(locale, keyMap[opt]) : opt;
  }
  if (fieldKey === 'publishMode') {
    const keyMap: Record<string, string> = {
      local_http: 'workflow.option.publish.local_http',
      ssh_caddy: 'workflow.option.publish.ssh_caddy',
      ssh_nginx: 'workflow.option.publish.ssh_nginx',
      cloudflare_r2: 'workflow.option.publish.cloudflare_r2',
    };
    return keyMap[opt] ? translate(locale, keyMap[opt]) : opt;
  }
  return opt;
}

const BUILTIN_WORKFLOW_TEXT_ZH_TO_EN: Record<string, string> = {
  // Official template names (Go + standalone)
  '01 · 新机无痕验货与硬熔断审计': '01 · New VPS Zero-Write Audit & Circuit Breaker',
  '01 · 新机无痕验货与红线熔断': '01 · New VPS Read-Only Audit & Circuit Breaker',
  '02 · 翻墙直连主机开荒上线': '02 · Direct Proxy VPS Provisioning',
  '03 · 解锁落地机专用验货上线': '03 · Unlock Landing VPS Provisioning',
  '04 · 通用 Linux 服务器初始化与加固': '04 · General Linux Init & Hardening',
  '05 · VPS 定时日志推送 Agent 自动分析': '05 · Cron Log Patrol & Agent Analysis',
  // Standalone initial seeded workflows
  '每小时在役日志巡检': 'Hourly Active Log Patrol',
  '规则预过滤（无异常 0 Token 结束）→ Ollama Cloud 总结':
    'Rule prefilter (0-Token exit when clean) -> Ollama Cloud summary',
  '东京直连开荒定制流': 'Tokyo Direct Provisioning Flow',
  '无痕体检 → 硬熔断 → sing-box 1.12 → 异常口联动 Agent':
    'Zero-write audit -> Circuit breaker -> sing-box 1.12 -> Error to Agent HITL',
  '全量 BBR 与防火墙加固': 'Fleet BBR & Firewall Hardening',
  'Debian/Alpine 自动适配 · 失败即停': 'Auto Debian/Alpine adaptation · Stop on error',

  // Built-in node titles (Go templates.go + standalone)
  '选机触发': 'Host Select Trigger',
  '01 · 选机触发': '01 · Host Select Trigger',
  'HostFacts 画像': 'HostFacts Profile',
  'HostFacts + 延迟 + 欺诈': 'HostFacts + RTT + Fraud',
  '02 · 无痕体检链': '02 · Zero-Write Audit Chain',
  '物理网卡延迟丢包': 'Direct NIC RTT & Loss',
  '直连延迟丢包': 'Direct RTT & Loss',
  '欺诈分与解锁矩阵': 'Fraud Score & Unlock Matrix',
  '欺诈分与解锁': 'Fraud Score & Unlock',
  '欺诈分与解锁核验': 'Fraud Score & Unlock Audit',
  '三网回程检测': '3-Net Return Route',
  '限额带宽测速': 'Capped Speedtest',
  '硬熔断红线门控': 'Hard Circuit-Breaker Gate',
  '04 · 硬熔断门控': '04 · Hard Circuit-Breaker Gate',
  '输出验货报告': 'Export Audit Report',
  '部署 Komari 探针': 'Deploy Komari Probe',
  '部署监控探针': 'Deploy Probe Agent',
  '部署 sing-box 协议栈': 'Deploy sing-box Stack',
  '05 · 协议栈部署': '05 · Protocol Stack Deploy',
  'Agent 异常修复审批': 'Agent Rescue HITL',
  '06 · Agent 自愈审批': '06 · Agent Rescue HITL',
  '物理网卡真连验收': 'Direct NIC E2E Verify',
  '07 · 真连验收': '07 · E2E Verify',
  '真连验收': 'E2E Verify',
  '导出配置产物': 'Export Config Artifact',
  '落地解锁门控': 'Landing Unlock Gate',
  '部署落地协议栈': 'Deploy Landing Stack',
  '多机金丝雀策略': 'Multi-Host Canary Strategy',
  'HostFacts 环境探测': 'HostFacts Environment Probe',
  '环境画像探测': 'Environment Profile Probe',
  'Linux 初始化与加固': 'Linux Init & Hardening',
  'Linux 加固初始化': 'Linux Init & Hardening',
  '多机结果聚合': 'Multi-Host Aggregator',
  'Cron 定时触发': 'Cron Schedule Trigger',
  '拉取脱敏日志': 'Pull Redacted Logs',
  '规则预过滤 (0 Token)': 'Rule Prefilter (0-Token)',
  'Agent 日志分析摘要': 'Agent Log Analysis',

  // Built-in node rule summaries (Go templates.go + standalone)
  '绑定待验货 VPS 主机': 'Bind target VPS hosts for audit',
  '绑定待验货主机': 'Bind target hosts for audit',
  '采集 OS/Virt/CPU/RAM/BBR/NAT': 'Collect OS/Virt/CPU/RAM/BBR/NAT',
  '并发 TCP+SSH 握手测算 RTT/丢包': 'Concurrent TCP+SSH RTT & packet loss',
  'Scamalytics + 6 项流媒体/AI 解锁': 'Scamalytics + 6 AI/streaming checks',
  '电信/联通/移动回程 ASN 检测': 'CT/CU/CM return route ASN check',
  '严格截断 max_mb=10 防超流': 'Hard cap max_mb=10 to protect quota',
  '汇出主机体检报告': 'Export host audit report',
  '汇总验货体检报告': 'Summarize host audit report',
  '目标直连主机': 'Target direct proxy hosts',
  '目标：已选主机 (金丝雀)': 'Targets: Selected hosts (Canary)',
  '只读主机画像': 'Read-only host profile',
  'HostFacts + 延迟 + 欺诈分与解锁': 'HostFacts + RTT + Fraud & Unlock',
  '延迟 <= 120ms · 欺诈分 <= 45': 'RTT <= 120ms · Fraud <= 45',
  '直连 RTT 与丢包': 'Direct RTT & packet loss',
  'Scamalytics + 解锁': 'Scamalytics + unlock checks',
  '强制 --disable-web-ssh': 'Enforce --disable-web-ssh',
  'sing-box check + 备份 .prev': 'sing-box check + .prev backup',
  'sing-box 1.12 + 失败自动回滚': 'sing-box 1.12 + auto-rollback on fail',
  '异常出口命中 -> HITL 断点续跑': 'On Error -> HITL breakpoint resume',
  'ss/pgrep 真连校验（失败回滚 .prev）': 'Verify ss/pgrep (auto-rollback .prev)',
  '端口监听 + .prev 回滚保护': 'Port listener check + .prev rollback guard',
  '生成 Desktop/Mobile 订阅产物': 'Generate Desktop/Mobile artifacts',
  '目标解锁落地机': 'Target unlock landing hosts',
  '目标落地机': 'Target landing hosts',
  '核验 ChatGPT / Netflix': 'Verify ChatGPT / Netflix unlock',
  '重点校验 AI/Netflix 解锁': 'Verify AI & Netflix unlock',
  '跳过直连延迟 · fraud <= 45 + 解锁': 'Skip direct RTT · fraud <= 45 + unlock',
  '跳过直连延迟 · fraud <= 45': 'Skip direct RTT · fraud <= 45',
  'sing-box landing 模式': 'sing-box landing mode',
  '验证落地入站监听': 'Verify landing inbound listener',
  '多机初始化目标': 'Multi-host init targets',
  '识别 KVM/LXC 与 sudo/doas': 'Detect KVM/LXC and sudo/doas',
  '依赖更新 + BBR/LXC 跳过 + 防火墙': 'Deps update + BBR (LXC safe skip) + firewall',
  'BBR/patch_blocked_lxc + 防火墙': 'BBR (LXC safe skip) + firewall',
  '兼容 OpenRC 与 --disable-web-ssh': 'OpenRC compatible + --disable-web-ssh',
  '汇总各主机初始化状态': 'Aggregate per-host init status',
  '汇总多机初始化矩阵': 'Aggregate multi-host init matrix',
  '0 * * * * 每小时巡检': '0 * * * * hourly patrol',
  'journalctl 只读拉取 + Vault 脱敏': 'Read-only journalctl + Vault redaction',
  'journalctl + Vault 脱敏': 'journalctl + Vault redaction',
  '无 ERROR/FATAL 静默 0 Token 结束': 'Silent 0-Token exit when no ERROR/FATAL',
  '无异常 0 Token 静默结束': 'Silent 0-Token exit when clean',
  '写入「定时日志报告」或「异常自动诊断」': 'Write to Cron Report or Auto-Diagnose',
  '写入定时日志报告会话': 'Write to Cron Report session',
};

const BUILTIN_WORKFLOW_TEXT_EN_TO_ZH: Record<string, string> = (() => {
  const rev: Record<string, string> = {};
  for (const [zh, en] of Object.entries(BUILTIN_WORKFLOW_TEXT_ZH_TO_EN)) {
    if (!rev[en]) {
      rev[en] = zh;
    }
  }
  return rev;
})();

function translateBuiltInText(raw: string, locale: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return raw;
  const zh = isZhLocale(locale);

  // Preserve numeric deduplication suffix e.g. " (2)" or " (Custom)"
  const suffixMatch = trimmed.match(/^(.*?)(\s+\((?:\d+|Custom)\))$/);
  const base = suffixMatch ? suffixMatch[1] : trimmed;
  const suffix = suffixMatch ? suffixMatch[2] : '';

  if (!zh) {
    const mapped = BUILTIN_WORKFLOW_TEXT_ZH_TO_EN[base];
    if (mapped) return sanitizeInternalIdentifiers(`${mapped}${suffix}`, locale);
  } else {
    const mapped = BUILTIN_WORKFLOW_TEXT_EN_TO_ZH[base];
    if (mapped) return sanitizeInternalIdentifiers(`${mapped}${suffix}`, locale);
  }
  return sanitizeInternalIdentifiers(raw, locale);
}

export function localizeTemplateMeta(
  tpl: OfficialTemplateMeta,
  locale: string,
): { title: string; desc: string; badge: string } {
  const zh = isZhLocale(locale);
  return {
    title: sanitizeInternalIdentifiers(zh ? tpl.nameZh : tpl.nameEn, locale),
    desc: sanitizeInternalIdentifiers(zh ? tpl.descZh : tpl.descEn, locale),
    badge: sanitizeInternalIdentifiers(zh ? tpl.badgeZh : tpl.badgeEn, locale),
  };
}

export function localizeWorkflowName(
  wf: Pick<WorkflowDefinition, 'name' | 'templateId'>,
  locale: string,
  templates?: OfficialTemplateMeta[],
): string {
  const translated = translateBuiltInText(wf.name, locale);
  if (translated !== wf.name) return translated;
  if (!isZhLocale(locale) && wf.templateId && templates) {
    const tpl = templates.find((item) => item.id === wf.templateId);
    if (tpl && wf.name.startsWith(tpl.nameZh)) {
      return sanitizeInternalIdentifiers(wf.name.replace(tpl.nameZh, tpl.nameEn), locale);
    }
  }
  if (isZhLocale(locale) && wf.templateId && templates) {
    const tpl = templates.find((item) => item.id === wf.templateId);
    if (tpl && wf.name.startsWith(tpl.nameEn)) {
      return sanitizeInternalIdentifiers(wf.name.replace(tpl.nameEn, tpl.nameZh), locale);
    }
  }
  return translated;
}

export function localizeWorkflowDescription(
  wf: Pick<WorkflowDefinition, 'description' | 'templateId'>,
  locale: string,
  templates?: OfficialTemplateMeta[],
): string {
  if (!wf.description) return '';
  const translated = translateBuiltInText(wf.description, locale);
  if (translated !== wf.description) return translated;
  if (!isZhLocale(locale) && wf.templateId && hasCjk(wf.description) && templates) {
    const tpl = templates.find((item) => item.id === wf.templateId);
    if (tpl) return sanitizeInternalIdentifiers(tpl.descEn, locale);
  }
  return sanitizeInternalIdentifiers(wf.description, locale);
}

export function localizeNodeTitle(
  node: Pick<WorkflowNode, 'title' | 'blockType'>,
  locale: string,
  blockMeta?: BlockMeta | null,
  isTemplateDerived = false,
): string {
  const translated = translateBuiltInText(node.title, locale);
  if (translated !== node.title) return translated;
  if (!isZhLocale(locale) && isTemplateDerived && hasCjk(node.title) && blockMeta?.titleEn) {
    return sanitizeInternalIdentifiers(blockMeta.titleEn, locale);
  }
  return translated;
}

export function localizeNodeSummary(
  node: Pick<WorkflowNode, 'ruleSummary' | 'blockType'>,
  locale: string,
  blockMeta?: BlockMeta | null,
  isTemplateDerived = false,
): string {
  const zh = isZhLocale(locale);
  const raw = node.ruleSummary?.trim() ?? '';
  if (!raw) {
    const fallback = (zh ? blockMeta?.summaryZh : blockMeta?.summaryEn) ?? blockMeta?.summaryEn ?? node.blockType;
    return sanitizeInternalIdentifiers(fallback, locale);
  }
  const translated = translateBuiltInText(raw, locale);
  if (translated !== raw) return translated;
  if (!zh && isTemplateDerived && hasCjk(raw) && blockMeta?.summaryEn) {
    return sanitizeInternalIdentifiers(blockMeta.summaryEn, locale);
  }
  return translated;
}

export function localizeClonedWorkflow(
  wf: WorkflowDefinition,
  locale: string,
  blocks: BlockMeta[],
  templates?: OfficialTemplateMeta[],
): WorkflowDefinition {
  const blockByType = new Map(blocks.map((b) => [b.type, b]));
  const isTemplateDerived = Boolean(wf.templateId || wf.isOfficial);
  return {
    ...wf,
    name: localizeWorkflowName(wf, locale, templates),
    description: localizeWorkflowDescription(wf, locale, templates) || wf.description,
    nodes: wf.nodes.map((n) => {
      const meta = blockByType.get(n.blockType);
      return {
        ...n,
        title: localizeNodeTitle(n, locale, meta, isTemplateDerived),
        ruleSummary: n.ruleSummary
          ? localizeNodeSummary(n, locale, meta, isTemplateDerived)
          : n.ruleSummary,
      };
    }),
  };
}
