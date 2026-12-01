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
  out = out.replace(/\bHostFacts\b/g, zh ? '系统画像' : 'system profile');
  return out;
}

export function localizePortLabel(locale: string, port: string): string {
  switch (port) {
    case 'out':
      return translate(locale, 'workflow.port.out');
    case 'default':
      return translate(locale, 'workflow.port.default');
    case 'approved':
      return translate(locale, 'workflow.port.approved');
    case 'rejected':
      return translate(locale, 'workflow.port.rejected');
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

export function localizeTargetLabel(locale: string, target: string): string {
  switch (target) {
    case 'connector':
      return translate(locale, 'workflow.target.connector');
    case 'host':
      return translate(locale, 'workflow.target.host');
    case 'local':
      return translate(locale, 'workflow.target.local');
    case 'ai':
      return translate(locale, 'workflow.target.ai');
    case 'memory':
      return translate(locale, 'workflow.target.memory');
    default:
      return target;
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

interface BilingualEntry {
  zh: string;
  en: string;
  aliases?: string[];
}

/**
 * Authoritative Wave 9 product copy dictionary for built-in workflow templates,
 * seeded flows, template badges, node titles, and rule summaries.
 * Maps both new polished copy and pre-Wave-9 legacy persisted DB strings cleanly
 * into natural zh-CN / en-US copy while leaving user-edited custom text untouched.
 */
const CANONICAL_WORKFLOW_TEXT: BilingualEntry[] = [
  // Wave 20 6th Official Transparent Preset Custom Node (official.sub.sync_and_publish)
  {
    zh: '⑥ 入池并推送发布订阅',
    en: '6 · Sync Pool & Publish Subscription',
    aliases: ['⑥ 入池并发布订阅', '6 · Pool Sync & Publish Subscription'],
  },
  {
    zh: '将本流程自建节点与测速指标同步入池，编译 sing-box 分级订阅并通过三道安全门禁推送发布至绑定公网主机',
    en: 'Sync provisioned nodes and speedtest metrics into the node pool, compile tiered sing-box subscription through 3 safety gates, and publish to the bound public host',
  },
  { zh: '订阅发布方案', en: 'Subscription Profile' },
  { zh: '输入订阅发布方案 ID（如 sp_mobile_main）', en: 'Enter subscription profile ID (e.g. sp_mobile_main)' },
  { zh: '同步外部订阅源', en: 'Sync External Sources' },
  { zh: '关联自建主机', en: 'Self-Hosted Node Host' },
  { zh: '发布成功', en: 'Published' },
  { zh: '编译节点数', en: 'Compiled Nodes' },
  { zh: '配置摘要 (SHA-256)', en: 'Config SHA-256' },
  { zh: '公网回源校验', en: 'Origin Verify Status' },
  { zh: '发布文件标识', en: 'Publish File Slug' },

  // Wave 19 Official Transparent Preset Custom Nodes (5) — 1:1 parity with Go internal/workflow/custom_nodes.go
  {
    zh: '① 主机基本信息采集',
    en: '1 · Host System Profile',
    aliases: ['1. Host Basic Facts & Health Check'],
  },
  {
    zh: '纯只读零写入采集系统版本、虚拟化/容器、服务管理器、CPU、公网出口与 DNS 健检',
    en: 'Zero-write read-only collection of OS, virtualization/Podman, service manager, CPU, public egress, and DNS health',
  },
  {
    zh: '② 验 IP · 多源风控与解锁',
    en: '2 · Privacy-Mode IP Quality & Unlock',
    aliases: ['② 验 IP · xykt/IPQuality', '2. IP Quality · xykt/IPQuality'],
  },
  {
    zh: '隐私模式运行 xykt/IPQuality（默认 Check.Place，可随时切换本地脚本），读取 /tmp/ipq.json 并降级不阻断',
    en: 'Privacy-mode xykt/IPQuality multi-source risk & streaming unlock check (swappable to local script), reads /tmp/ipq.json with graceful degradation',
  },
  {
    zh: '③ 部署轻量探针 (cfsm-agent)',
    en: '3 · Deploy Probe (cfsm-agent)',
    aliases: ['③ 部署探针 · cfsm-agent', '3. Deploy Probe · cfsm-agent', '3. Deploy Probe (cfsm-agent)'],
  },
  {
    zh: '部署单向轻量 Go 探针（nice 19），通过密钥库注入凭据；可一键指向本地 go-install.sh 或自定义脚本',
    en: 'Deploy unidirectional lightweight Go probe (nice 19) with Vault env injection; swappable to local go-install.sh or custom source',
  },
  {
    zh: '④ 部署协议 · 纯 sing-box 双协议栈',
    en: '4 · Deploy Pure sing-box Dual Stack',
    aliases: ['④ 部署协议 · 纯 sing-box 多协议', '4. Deploy Protocol · Pure sing-box Multi-Protocol'],
  },
  {
    zh: '按主机并发锁部署纯 sing-box 1.12+（VLESS Vision 主力 + AnyTLS 备用，移动端 MTU 1400，零 s-ui），支持一键指向本地 singbox-manual 目录包',
    en: 'Per-host locked pure sing-box 1.12+ deployment (VLESS Vision primary + AnyTLS fallback, mobile MTU 1400, zero s-ui), swappable to local singbox-manual directory bundle',
  },
  {
    zh: '⑤ 本机网卡隔离轻量快测',
    en: '5 · Local NIC Isolated Quick Speedtest',
    aliases: ['⑤ 物理网卡隔离轻量快测', '⑤ v1 本机网卡隔离快测', '5. Local-NIC Isolated Quick Speedtest'],
  },
  {
    zh: '独占本机网卡锁执行 VLESS Vision / AnyTLS 隔离轻量快测，输出结构化延迟与吞吐对比表',
    en: 'Acquires exclusive local-nic lock to run isolated VLESS Vision / AnyTLS quick speedtest and outputs a structured metrics comparison table',
  },
  { zh: '操作系统', en: 'Operating System' },
  { zh: '虚拟化 / 容器', en: 'Virtualization' },
  { zh: '服务管理器', en: 'Service Manager' },
  { zh: '公网 IPv4', en: 'Public IPv4' },
  { zh: '公网 IPv6', en: 'Public IPv6' },
  { zh: '是否 NAT 出口', en: 'NAT Egress' },
  { zh: 'DNS 异常预警', en: 'DNS Warning' },
  { zh: 'CPU 型号', en: 'CPU Model' },
  { zh: 'IP 属性类型', en: 'IP Type' },
  { zh: '综合风控分', en: 'Risk Score' },
  { zh: '是否降级', en: 'Degraded' },
  { zh: '完整检验报告', en: 'Full IPQuality Report' },
  { zh: '探针已安装', en: 'Probe Installed' },
  { zh: '是否跳过', en: 'Skipped' },
  { zh: '探针名称', en: 'Probe Agent' },
  { zh: '核心版本', en: 'Core Version' },
  { zh: '推荐主力协议', en: 'Recommended Primary' },
  { zh: 'VLESS 端口', en: 'VLESS Port' },
  { zh: 'AnyTLS 端口', en: 'AnyTLS Port' },
  { zh: '伪装域名', en: 'Reality SNI' },
  { zh: '移动端 MTU', en: 'Mobile MTU' },
  { zh: '配置校验通过', en: 'Config Verified' },
  { zh: '退出码', en: 'Exit Code' },
  { zh: '协议快测对比表', en: 'Protocol Metrics Table' },
  { zh: '快测原始输出', en: 'Raw Output' },

  // Wave 17 Official Templates (5-step tpl-01 & read-only tpl-04) — covers both Go templates.go & standalone copy
  {
    zh: '01 · 新机五步上线与隔离快测',
    en: '01 · Five-Step Host Provisioning & Isolated Quick Speedtest',
  },
  {
    zh: '04 · 主机只读深度验机 (①→②)',
    en: '04 · Read-Only Host Deep Inspection (Steps 1-2)',
  },
  {
    zh: '按 ①基础画像 ➔ ②隐私验 IP ➔ ③轻量 Go 探针 ➔ ④纯 sing-box 双协议栈 ➔ ⑤本机网卡隔离快测 的极简五步流水线安全交付。',
    en: 'Streamlined 5-step pipeline: system profile & NIC path check, privacy-mode IPQuality, cfsm-agent probe, pure sing-box dual stack (AnyTLS + VLESS Vision), and local-NIC isolated quick speedtest.',
    aliases: [
      '按 ①基础画像 ➔ ②隐私验 IP ➔ ③轻量 Go 探针 ➔ ④纯 sing-box 双协议栈 ➔ ⑤物理网卡隔离快测 的极简五步流水线安全交付。',
      'Streamlined 5-step pipeline: HostFacts & NIC path check, privacy-mode IPQuality, cfsm-agent probe, pure sing-box dual stack (AnyTLS + VLESS Vision), and physical-NIC isolated quick speedtest.',
      'Streamlined 5-step pipeline: system profile & NIC path check, privacy-mode IPQuality, cfsm-agent probe, pure sing-box dual stack (AnyTLS + VLESS Vision), and physical-NIC isolated quick speedtest.',
    ],
  },
  {
    zh: '完整串联 ①主机画像与路径体检 ➔ ②隐私模式 IP 质量 ➔ ③轻量探针 cfsm-agent ➔ ④纯 sing-box 双协议部署 ➔ ⑤本机网卡隔离快测与离线二维码交付',
    en: 'End-to-end 5-step pipeline: system profile & path check -> privacy-mode IPQuality -> cfsm-agent probe -> pure sing-box dual stack -> local-NIC quick speedtest & offline QR delivery',
    aliases: [
      '完整串联 ①主机画像与路径体检 ➔ ②隐私模式 IP 质量 ➔ ③轻量探针 cfsm-agent ➔ ④纯 sing-box 双协议部署 ➔ ⑤物理网卡隔离快测与离线二维码交付',
    ],
  },
  {
    zh: '纯只读零写入：快速采集系统、Podman/容器、服务管理器、DNS 健检与隐私模式 IPQuality 多源风控解锁报告。',
    en: 'Zero-write inspection: collect OS/Podman/service manager/DNS health facts and privacy-mode IPQuality multi-source risk & unlock report.',
  },
  {
    zh: '纯只读零写入流水线：采集系统/容器/DNS 画像与公网出口，再以隐私模式运行多源 IP 质量与流媒体解锁评估并归档报告',
    en: 'Zero-write read-only pipeline: collect OS/container/DNS profile & public egress, run privacy-mode multi-source IP quality & streaming unlock checks, and archive the report',
  },
  {
    zh: '①基础画像 → ②隐私验 IP → ③轻量探针 → ④纯 sing-box 双协议 → ⑤本机网卡隔离快测交付',
    en: 'Step 1 profile -> Step 2 privacy IPQuality -> Step 3 cfsm-agent -> Step 4 pure sing-box dual stack -> Step 5 isolated quick speedtest delivery',
    aliases: [
      '①基础画像 → ②隐私验 IP → ③轻量探针 → ④纯 sing-box 双协议 → ⑤物理网卡隔离快测交付',
    ],
  },
  { zh: '五步上线', en: '5-Step Deploy' },
  { zh: '只读验机', en: 'Read-Only' },
  // Wave 17 Official Template Node Titles
  { zh: '① 采集主机画像与网络体检', en: '1. System Profile & Network Check' },
  { zh: '① 验机获取基本信息', en: '1. Inspect Host Basics' },
  { zh: '② 隐私模式检验 IP 质量', en: '2. Privacy-Mode IPQuality Check' },
  { zh: '人工确认部署与端口参数', en: 'Confirm Deploy & Port Settings' },
  { zh: '③ 部署纯 sing-box 双协议栈', en: '3. Deploy Pure sing-box Dual Stack' },
  { zh: '④ 部署纯 sing-box 双协议栈', en: '4. Deploy Pure sing-box Dual Stack' },
  { zh: '④ 本机网卡隔离快测', en: '4. Local-NIC Isolated Quick Speedtest' },
  { zh: '⑤ 安装轻量探针并验收心跳', en: '5. Install Lightweight Probe & Verify Heartbeat' },
  { zh: '快测结果与交付判定', en: 'Speedtest Quality Gate' },
  { zh: '输出离线二维码与快测交付包', en: 'Emit Offline QR & Delivery Bundle' },
  { zh: '输出离线二维码与上线交付包', en: 'Emit Offline QR & Onboarding Bundle' },
  { zh: '选择只读验机主机', en: 'Select Host for Read-Only Audit' },
  { zh: '① 采集系统画像、容器与 DNS 健检', en: '1. System, Container & DNS Health Check' },
  { zh: '② 隐私模式多源 IP 质量与解锁检验', en: '2. Privacy-Mode IPQuality & Unlock Check' },
  { zh: '汇总只读验机报告', en: 'Compile Read-Only Audit Report' },
  { zh: '输出只读深度验机档案', en: 'Export Read-Only Audit Report' },
  // Wave 17 & Wave 26 Node Rule Summaries, Descriptions & Approval Copy
  {
    zh: '按 ①基础验机 ➔ ②隐私验 IP ➔ ③纯 sing-box 双协议栈 ➔ ④本机网卡隔离快测 ➔ ⑤安装轻量探针与心跳验收 的极简线性五步流水线安全交付。',
    en: 'Clean linear 5-step pipeline: host inspection, privacy-mode IPQuality, pure sing-box dual stack (AnyTLS + VLESS Vision), local-NIC isolated quick speedtest, and lightweight cfsm-agent probe with live heartbeat verification.',
  },
  {
    zh: '清晰线性五步上线：①主机画像体检 ➔ ②隐私模式 IP 质量 ➔ ③纯 sing-box 双协议部署 ➔ ④本机网卡隔离快测 ➔ ⑤轻量探针安装与真实心跳验收（每步实时刷新主机自动标签）',
    en: 'Linear 5-step onboarding: host profile -> privacy IPQuality -> pure sing-box dual stack -> local-NIC quick speedtest -> lightweight probe with live heartbeat verification (refreshes auto-tags at each step).',
  },
  { zh: '目标主机 · 双协议端口 · 伪装域名 · 测速网卡', en: 'Target host · Dual-stack ports · Reality SNI · Local NIC' },
  { zh: '目标主机 · 双协议端口 · 伪装域名 · 测速网卡 · 探针选项', en: 'Target host · Dual-stack ports · Reality SNI · Local NIC · Probe options' },
  { zh: '中枢未就绪时跳过装探针', en: 'Skip probe install when Probe Hub is unready' },
  { zh: '可选探针中枢 URL（默认复用全局探针中枢）', en: 'Optional Probe Hub URL (defaults to global Probe Hub)' },
  { zh: '探测架构、服务管理器、公网出口、NAT 与 DNS，自动更新网络环境标签', en: 'Inspect arch, service manager, public egress, NAT & DNS, and refresh net-env auto-tag' },
  { zh: '隐私模式多源风控与流媒体/AI 解锁，自动写入 IP 属性/风控/解锁标签', en: 'Privacy-mode risk & streaming/AI unlock check, updating IP type/risk/unlock auto-tags' },
  { zh: '按主机加锁幂等部署 AnyTLS + VLESS Vision，校验端口与配置有效', en: 'Per-host locked idempotent AnyTLS + VLESS Vision deploy with port & config verification' },
  { zh: '绕过本机代理直连测速，自动写入高速/可用/偏慢档位标签', en: 'Bypass local proxy for direct speedtest and update speed tier auto-tag' },
  { zh: '前置亮灯检核中枢与目标机，部署 cfsm-agent 并等待首条真实心跳上线', en: 'Pre-flight check Probe Hub & host, install cfsm-agent, and verify live heartbeat' },
  { zh: '推荐 VLESS Vision 地址 · 离线二维码 · 验收报告', en: 'Recommended VLESS Vision URI · Offline QR · Delivery Report' },
  { zh: '完整交付摘要（含双协议端口、快测与探针心跳状态）', en: 'Full delivery summary (dual-stack ports, speedtest & probe heartbeat status)' },
  { zh: '采集系统、Podman/容器、服务管理器与公网出口', en: 'Collect OS, Podman/container, service manager & public egress' },
  { zh: '隐私模式多源风控与流媒体解锁，降级不阻断', en: 'Privacy-mode multi-source risk & unlock check, graceful degrade' },
  { zh: '跨重启可续跑 · 核对双协议端口与伪装域名', en: 'Resumable checkpoint · Verify dual-stack ports & Reality SNI' },
  {
    zh: '已完成只读验机（步骤 ①②），请核对双协议端口与伪装域名后批准执行探针与 sing-box 部署',
    en: 'Read-only checks (Steps 1-2) complete. Review dual-stack ports and Reality SNI before deploying the probe and sing-box.',
  },
  {
    zh: '隔离快测未达标，请结合上游画像、IP 质量与部署日志给出端口或协议调优建议。',
    en: 'Quick speedtest missed target; inspect upstream host profile, IP quality, and deploy logs to propose port or protocol tuning.',
  },
  {
    zh: '请诊断以下日志中的核心错误并给出安全修复建议：\n{{steps.ssh_logs_02.output.stdout}}',
    en: 'Diagnose core errors in the following logs and suggest a safe recovery plan:\n{{steps.ssh_logs_02.output.stdout}}',
  },
  {
    zh: '请诊断以下日志中的核心错误并给出安全修复建议：',
    en: 'Diagnose core errors in the following logs and suggest a safe recovery plan:',
  },
  {
    zh: 'AI 诊断建议：{{steps.ai_diag_04.output.summary}}。确认后将执行远端修复。',
    en: 'AI diagnosis: {{steps.ai_diag_04.output.summary}}. Confirm to apply the remote recovery step.',
  },
  {
    zh: '请确认变更内容与参数后再继续执行',
    en: 'Review the planned changes and parameters before continuing.',
  },
  {
    zh: '请结合上游步骤结果分析异常原因并给出清晰建议。',
    en: 'Analyze upstream step results to diagnose anomalies and provide clear recommendations.',
  },
  { zh: '部署单向轻量 Go 探针 (nice 19)，未配地址自动跳过', en: 'Deploy lightweight unidirectional Go probe (nice 19); auto-skip if unconfigured' },
  { zh: '按主机加锁部署 AnyTLS + VLESS Vision，零 s-ui', en: 'Per-host locked AnyTLS + VLESS Vision deploy, zero s-ui' },
  {
    zh: '独占本机网卡锁快测，防并发串扰',
    en: 'Exclusive local-NIC lock quick speedtest without cross-talk',
    aliases: ['独占物理网卡锁快测，防并发串扰'],
  },
  { zh: '达标直出交付包 · 未达标进入 AI 调优回环', en: 'Deliver bundle when passed; enter bounded AI tuning loop otherwise' },
  { zh: '推荐 VLESS Vision 地址 · 离线二维码 · 验收报告', en: 'VLESS Vision URI · Offline SVG QR · Delivery report' },
  { zh: '目标主机 · IPv4/IPv6 双栈范围', en: 'Target host · IPv4/IPv6 stack scope' },
  { zh: '只读零写入采集系统、虚拟化与 DNS 健检', en: 'Read-only OS, container/VM & DNS health check' },
  { zh: '隐私模式检查双栈风控分、黑名单与解锁矩阵', en: 'Privacy-mode risk scores, blacklist & streaming unlock check' },
  { zh: '整理步骤 ①② 采集结果为归档报告', en: 'Compile Step 1-2 findings into archive report' },
  { zh: '生成可下载只读验机报告文件', en: 'Export downloadable read-only audit report' },
  // Wave 17 Inputs, Options, Edge Labels & Artifacts
  { zh: '探针汇总接口地址', en: 'Probe Worker Endpoint URL' },
  { zh: '探针接入密钥引用', en: 'Probe Vault Secret Ref' },
  { zh: 'AnyTLS 监听端口', en: 'AnyTLS Listen Port' },
  { zh: 'VLESS 监听端口', en: 'VLESS Listen Port' },
  { zh: '伪装握手目标域名', en: 'Reality Handshake SNI' },
  {
    zh: '本机测速网卡',
    en: 'Local Speedtest NIC',
    aliases: ['本机物理测速网卡'],
  },
  { zh: 'IP 栈检验范围', en: 'IP Stack Scope' },
  { zh: '双栈 (IPv4+IPv6)', en: 'Dual Stack (IPv4+IPv6)' },
  { zh: '仅 IPv4', en: 'IPv4 Only' },
  { zh: '仅 IPv6', en: 'IPv6 Only' },
  { zh: '选择待上线主机', en: 'Select host to provision' },
  { zh: '可选 CF-Server-Monitor Worker URL', en: 'Optional CF-Server-Monitor Worker URL' },
  { zh: '可选 vault://probe/... 密钥句柄', en: 'Optional vault://probe/... secret ref' },
  { zh: '留空自动选择 WLAN / 以太网', en: 'Leave empty to auto-select WLAN / Ethernet' },
  { zh: '选择待只读验机主机', en: 'Select host for read-only audit' },
  { zh: '降级继续', en: 'Degraded Continue' },
  { zh: '跳过探针', en: 'Skip Probe' },
  { zh: '达标交付', en: 'Pass & Deliver' },
  { zh: '达标', en: 'Pass' },
  { zh: '调优', en: 'Tune' },
  { zh: '回环重试', en: 'Loop Retry' },
  { zh: '降级汇总', en: 'Degraded Summary' },
  { zh: '已确认', en: 'Approved' },
  { zh: '推荐主力节点配置地址 (VLESS Vision)', en: 'Recommended Primary Node URI (VLESS Vision)' },
  { zh: '默认推荐 VLESS Vision，规避晚高峰单流抖动', en: 'Recommended VLESS Vision primary to avoid peak-hour single-stream jitter' },
  { zh: '客户端离线导入二维码', en: 'Offline Client Import QR Code' },
  { zh: '本机离线生成 SVG，不上传任何外部服务', en: 'Generated locally offline as SVG with zero external requests' },
  { zh: '五步上线与快测验收报告', en: 'Five-Step Delivery & Speedtest Report' },
  { zh: '完整交付摘要（含双协议端口与网卡自证）', en: 'Full delivery summary with dual-stack ports & physical NIC proof' },
  { zh: '主机只读深度验机报告 (①→②)', en: 'Host Read-Only Deep Inspection Report (Steps 1-2)' },
  { zh: '纯只读零写入评估结果（含容器、DNS 与隐私模式 IP 质量）', en: 'Zero-write inspection findings (container, DNS & privacy-mode IPQuality)' },

  // Wave 16 Official Templates (3) — covers both Go templates.go & standalone copy
  {
    zh: '01 · 新主机部署、探针接入与本机隔离测速交付',
    en: '01 · New Host Deploy, Probe & Isolated Local Speedtest Delivery',
    aliases: [
      '01 · 新机部署、探针接入与本机隔离测速交付',
      '01 · Host Provisioning, Probe Onboarding & Local Speedtest Delivery',
    ],
  },
  {
    zh: '02 · 多主机批量体检与横向对比排行',
    en: '02 · Multi-Host Batch Health Check & Comparison Ranking',
    aliases: ['02 · Multi-Host Batch Health Audit & Comparison Ranking'],
  },
  {
    zh: '03 · 定时巡检、异常诊断与受控自愈',
    en: '03 · Scheduled Patrol, AI Diagnosis & Controlled Recovery',
    aliases: ['03 · Scheduled Patrol, AI Diagnosis & Controlled Remediation'],
  },
  {
    zh: '完整覆盖外部服务查询、远端主机初始化、中转配置串行下发、人工确认微调、本机网卡独占测速、AI 调优回环与多产物交付',
    en: 'End-to-end provisioning across connector API, remote SSH/SFTP with per-hub lock, approval tweak, exclusive local NIC speedtest, AI tuning loop, and URL/QR delivery.',
  },
  {
    zh: '使用批量容器（先试跑 1 台后并行推开）对多台主机并行体检并生成横向对比指标榜',
    en: 'Fan-out across multiple hosts with 1st-host-first strategy and aggregate a sortable comparison table.',
  },
  {
    zh: '按本地计划自动巡检主机健康状态，异常时交由 AI 诊断并经人工确认后执行受控修复',
    en: 'Scheduled local health check with AI root-cause diagnosis on anomaly and approval-gated remediation.',
  },
  // Wave 16 Official Template Node Titles, Form Fields & Approval Copy
  { zh: '表单参数启动', en: 'Form Launch Trigger' },
  { zh: '查询外部服务节点信息', en: 'Fetch External Service Info' },
  { zh: '初始化目标主机与探针', en: 'Initialize Host & Probe' },
  { zh: '下发中转配置并校验', en: 'Render Hub Config & Verify' },
  { zh: '确认配置与微调参数', en: 'Confirm Config & Tweak Params' },
  { zh: '本机独占网卡测速', en: 'Isolated Local NIC Speedtest' },
  { zh: '测速质量判定', en: 'Speedtest Quality Gate' },
  { zh: 'AI 参数诊断调优', en: 'AI Diagnostic & Tuning' },
  { zh: '生成订阅链接与交付表', en: 'Emit Delivery URL & QR' },
  { zh: '选择批量体检主机', en: 'Select Batch Audit Hosts' },
  { zh: '多主机批量体检容器', en: 'Multi-Host Batch Container' },
  { zh: '采集系统与网络指标', en: 'Collect System & Net Metrics' },
  { zh: '整理多机横向对比数据', en: 'Aggregate Comparison Rows' },
  { zh: '输出多机指标对比表', en: 'Output Metrics Comparison Table' },
  { zh: '每小时定时巡检', en: 'Hourly Scheduled Patrol' },
  { zh: '巡检服务运行状态', en: 'Check Service Health' },
  { zh: '健康状态判定', en: 'Health Status Branch' },
  { zh: '记录正常巡检结论', en: 'Record Healthy Patrol' },
  { zh: 'AI 根因诊断', en: 'AI Root-Cause Diagnosis' },
  { zh: '人工审批修复命令', en: 'Approve Remediation Command' },
  { zh: '执行受控自愈', en: 'Run Controlled Remediation' },
  { zh: '输出自愈验收报告', en: 'Output Remediation Report' },
  { zh: '目标主机', en: 'Target Host' },
  { zh: '目标新主机', en: 'Target New Host' },
  { zh: '中转汇聚主机', en: 'Hub Relay Host' },
  { zh: '外部服务连接器', en: 'External API Connector' },
  { zh: '服务域名', en: 'Service Domain' },
  { zh: '监听端口', en: 'Listen Port' },
  { zh: '节点别名', en: 'Node Alias' },
  { zh: '达标延迟上限 (ms)', en: 'Max Latency Threshold (ms)' },
  { zh: '目标主机列表', en: 'Target Hosts' },
  { zh: '待体检主机列表', en: 'Hosts to Audit' },
  { zh: '巡检主机', en: 'Patrol Host' },
  { zh: '探测目标地址', en: 'Probe Target' },
  { zh: '修复命令', en: 'Remediation Command' },
  { zh: '选择新上线主机', en: 'Select newly provisioned host' },
  { zh: '选择中转主机', en: 'Select hub relay host' },
  { zh: '可选外部 API 连接器 ID', en: 'Optional external API connector ID' },
  { zh: '选择多台待体检主机', en: 'Select hosts to audit' },
  { zh: '请确认目标域名与端口参数无误后启动本机隔离测速', en: 'Confirm domain and listen port before starting isolated local speedtest' },
  { zh: 'AI 已完成异常诊断，请审阅并确认即将执行的受控修复命令', en: 'AI diagnosis completed; review and approve the controlled remediation command' },

  // Official template names
  {
    zh: '01 · 新主机只读体检与风险拦截',
    en: '01 · New Host Health Check & Risk Gate',
    aliases: [
      '01 · 新机无痕验货与硬熔断审计',
      '01 · New VPS Zero-Write Audit & Circuit Breaker',
      '01 · 新机无痕验货与红线熔断',
      '01 · New VPS Read-Only Audit & Circuit Breaker',
      '01 · 新主机只读体检与风险阈值拦截',
    ],
  },
  {
    zh: '02 · 直连节点初始化与代理部署',
    en: '02 · Direct Node Setup & Proxy Deploy',
    aliases: [
      '02 · 翻墙直连主机开荒上线',
      '02 · Direct Proxy VPS Provisioning',
      '02 · 直连主机初始化与代理部署',
    ],
  },
  {
    zh: '03 · 解锁落地节点检测与部署',
    en: '03 · Unlock Landing Node Check & Deploy',
    aliases: [
      '03 · 解锁落地机专用验货上线',
      '03 · Unlock Landing VPS Provisioning',
      '03 · 解锁落地主机检测与部署',
    ],
  },
  {
    zh: '04 · 通用 Linux 服务器初始化与加固',
    en: '04 · General Linux Init & Hardening',
  },
  {
    zh: '05 · 定时日志巡检与 AI 自动分析',
    en: '05 · Scheduled Log Patrol & AI Analysis',
    aliases: [
      '05 · VPS 定时日志推送 Agent 自动分析',
      '05 · Cron Log Patrol & Agent Analysis',
      '05 · 定时日志巡检与 AI 分析',
    ],
  },

  // Official template descriptions
  {
    zh: '系统与硬件信息 + 直连延迟与丢包 + IP 风险与流媒体解锁 + 三网回程 + 限额测速 → 风险不达标自动拦截',
    en: 'System & hardware + Direct latency/loss + IP risk/unlock + Return route + Capped speedtest -> Risk threshold gate',
    aliases: [
      '系统与硬件信息 + 直连延迟丢包 + IP 风险与解锁 + 三网回程 + 限额测速 → 未达标自动风险拦截',
      'System & Hardware + Latency/Loss + IP Risk/Unlock + Return Route + Capped Speedtest -> Risk Threshold Gate',
      'Read-only new host health check with automatic risk threshold gating prior to configuration.',
      'HostFacts + 延迟丢包 + 欺诈分与解锁 + 回程 + 限额测速 → 红线不达标硬熔断拦截',
      'HostFacts + RTT/Loss + Fraud/Unlock + Return Route + Capped Speedtest -> Hard Circuit-Breaker Gate',
      'HostFacts + 延迟丢包 + 欺诈分与解锁 + 回程 + 限额测速 → 红线不达标自动熔断停止',
      'HostFacts + RTT/Loss + Fraud/Unlock + Return Route + Capped Speedtest -> Hard Circuit Breaker',
      'Zero-write new VPS audit chain with hard circuit-breaker gating prior to configuration.',
      'Read-only VPS audit and hard circuit-breaker chain',
    ],
  },
  {
    zh: '只读体检 → 风险阈值拦截 → 监控探针部署（禁用 WebSSH）→ 协议栈部署（异常自动触发人工介入修复）→ 直连连通性验证',
    en: 'Health check -> Risk gate -> Monitoring probe (WebSSH disabled) -> sing-box deploy (Error -> Assisted recovery) -> Connectivity check',
    aliases: [
      '只读体检链 → 风险阈值拦截 → 探针部署(禁用WebSSH) → 协议栈部署(异常触发人工介入修复) → 直连连通性验证',
      'Read-Only Audit -> Risk Threshold Gate -> Probe (--disable-web-ssh) -> Sing-Box Deploy (Error->Assisted Recovery) -> Direct Connectivity Check',
      'Direct node provisioning with risk threshold gate, Komari probe (--disable-web-ssh), sing-box deploy, assisted recovery approval, and direct connectivity check.',
      '无痕体检链 → 硬熔断 → 探针部署(禁用WebSSH) → 协议栈部署(含异常口联动 Agent HITL) → 物理真连验收',
      'Audit Chain -> Hard Circuit Breaker -> Probe (--disable-web-ssh) -> Sing-Box Deploy (Error->Agent HITL) -> E2E Verify',
      'Audit -> Circuit Breaker -> Komari (--disable-web-ssh) -> Sing-Box (Error->HITL) -> E2E Verify',
      'Direct proxy provisioning with circuit breaker, Komari probe (--disable-web-ssh), sing-box deploy, Agent HITL rescue, and E2E verification.',
      'Direct proxy provisioning with circuit breaker and Agent HITL rescue',
    ],
  },
  {
    zh: '跳过直连延迟与回程，重点核验 IP 风险分 ≤ 45 与 ChatGPT/Netflix 解锁，部署落地入站',
    en: 'Skip direct latency & return route; verify IP risk <= 45 & ChatGPT/Netflix unlock, then deploy landing inbound',
    aliases: [
      'Skip direct latency & return-route gates; verify fraud <= 45 & ChatGPT/Netflix unlock; deploy landing inbound',
      'Landing node workflow skipping direct latency/return-route gates and prioritizing fraud score <= 45 + ChatGPT/Netflix unlock.',
      '跳过直连延迟与回程，重点核验欺诈分 ≤ 45 与 ChatGPT/Netflix 解锁，部署落地入站',
      'Skip direct RTT & return-route gates; enforce fraud <= 45 & ChatGPT/Netflix unlock; deploy landing inbound',
      'Skip direct RTT & return-route gates; verify fraud <= 45 & ChatGPT/Netflix unlock',
      'Landing VPS flow skipping direct RTT/return-route gates and prioritizing fraud score <= 45 + ChatGPT/Netflix unlock.',
      'Unlock-first landing VPS provisioning',
    ],
  },
  {
    zh: '系统更新 + BBR（LXC 自动安全跳过）+ 防火墙加固 + 监控探针部署 + 多机结果汇总',
    en: 'OS update + BBR (LXC safe skip) + Firewall + Monitoring probe + Result summary',
    aliases: [
      '系统更新 + BBR（LXC 自动安全跳过）+ 防火墙与 SSH 加固 + 探针部署 + 多机结果汇总',
      'OS update + BBR (LXC safe skip) + Firewall & SSH hardening + Probe deploy + Result aggregation',
      '系统更新 + BBR（LXC 自动安全跳过）+ 防火墙加固 + 探针部署 + 多机聚合报告',
      'OS update + BBR (LXC safe patch_blocked_lxc) + Firewall + Probe deploy + Aggregator',
      'OS update + BBR (LXC safe skip) + Firewall + Probe deploy + Aggregator',
      'Cross-distro Linux init & hardening adapting Debian/Ubuntu/Alpine and KVM/LXC safely.',
      'Cross-distro Linux init & hardening',
    ],
  },
  {
    zh: '拉取近期脱敏日志 → 规则预过滤（无异常免模型调用）→ 发现异常时由 AI 汇总写入巡检报告',
    en: 'Pull redacted logs -> 0-Token rule prefilter -> AI summary into Patrol Report session',
    aliases: [
      '拉取近 1h 脱敏日志 → 0-Token 规则预过滤 → 发现异常由 AI 汇总写入定时报告会话',
      'Pull redacted logs -> 0-Token rule prefilter -> AI summary into Scheduled Report session',
      'Hourly scheduled log patrol with 0-Token rule prefilter and AI patrol summary.',
      '拉取近 1h 脱敏日志 → 0-Token 规则预过滤 → 有异常时唤醒 Agent 摘要写入定时报告会话',
      'Pull redacted logs -> 0-Token rule prefilter -> Agent summary into Cron Report session',
      'Pull redacted logs -> 0-Token prefilter -> Patrol Agent summary session',
      'Hourly Cron log patrol with 0-Token prefilter and Patrol-model Agent summary.',
      'Hourly Cron log patrol with 0-Token prefilter',
    ],
  },

  // Official template badges
  {
    zh: '只读体检',
    en: 'Read-Only',
    aliases: ['只读验货', 'Zero-Write', 'Read-Only Audit'],
  },
  {
    zh: '人工介入修复',
    en: 'Assisted Recovery',
    aliases: ['支持人工介入', '含异常修复', '含 HITL 异常口', 'HITL Rescue'],
  },
  {
    zh: '解锁优先',
    en: 'Unlock-First',
  },
  {
    zh: '支持先单机试跑',
    en: '1st Host First',
    aliases: ['金丝雀支持', 'Canary Ready'],
  },
  {
    zh: '定时 + AI',
    en: 'Scheduled + AI',
    aliases: ['Cron + AI', 'Schedule + AI'],
  },

  // Standalone initial seeded workflows
  {
    zh: '每小时在役日志巡检',
    en: 'Hourly Active Log Patrol',
  },
  {
    zh: '规则预过滤（无异常免模型调用）→ AI 自动总结',
    en: 'Rule prefilter (0-Token when clean) -> AI summary',
    aliases: [
      '规则预过滤（无异常不消耗模型额度）→ AI 自动总结',
      '规则预过滤（无异常 0 Token 结束）→ Ollama Cloud 总结',
      'Rule prefilter (0-Token exit when clean) -> Ollama Cloud summary',
    ],
  },
  {
    zh: '东京直连节点部署流',
    en: 'Tokyo Direct Node Setup Flow',
    aliases: [
      '东京直连节点初始化流程',
      '东京直连开荒定制流',
      'Tokyo Direct Setup Flow',
      'Tokyo Direct Provisioning Flow',
    ],
  },
  {
    zh: '只读体检 → 风险阈值拦截 → sing-box 1.12 → 异常人工修复',
    en: 'Health check -> Risk gate -> sing-box deploy -> Assisted recovery',
    aliases: [
      '只读体检 → 风险阈值拦截 → sing-box 部署 → 异常人工介入修复',
      '无痕体检 → 硬熔断 → sing-box 1.12 → 异常口联动 Agent',
      'Zero-write audit -> Circuit breaker -> sing-box 1.12 -> Error to Agent HITL',
    ],
  },
  {
    zh: '全量 BBR 与防火墙加固',
    en: 'Fleet BBR & Firewall Hardening',
  },
  {
    zh: 'Debian/Alpine 自动适配 · 失败即停',
    en: 'Auto Debian/Alpine adaptation · Stop on error',
  },

  // Built-in node titles
  {
    zh: '选择目标主机',
    en: 'Select Target Hosts',
    aliases: ['选机触发', '01 · 选机触发', 'Host Select Trigger', '01 · Host Select Trigger'],
  },
  {
    zh: '系统与硬件信息',
    en: 'System & Hardware',
    aliases: [
      'HostFacts 画像',
      'HostFacts Profile',
      'HostFacts 环境探测',
      'HostFacts Environment Probe',
      '环境画像探测',
      'Environment Profile Probe',
    ],
  },
  {
    zh: '主机体检采集',
    en: 'Host Health Checks',
    aliases: [
      'HostFacts + 延迟 + 欺诈',
      'HostFacts + RTT + Fraud',
      '02 · 无痕体检链',
      '02 · Zero-Write Audit Chain',
    ],
  },
  {
    zh: '直连延迟与丢包',
    en: 'Direct Latency & Loss',
    aliases: [
      '物理网卡延迟丢包',
      'Direct NIC RTT & Loss',
      '直连延迟丢包',
      'Direct RTT & Loss',
    ],
  },
  {
    zh: 'IP 风险与流媒体解锁',
    en: 'IP Risk & Unlock Check',
    aliases: [
      '欺诈分与解锁矩阵',
      'Fraud Score & Unlock Matrix',
      '欺诈分与解锁',
      'Fraud Score & Unlock',
      '欺诈分与解锁核验',
      'Fraud Score & Unlock Audit',
    ],
  },
  {
    zh: '三网回程检测',
    en: '3-Net Return Route',
  },
  {
    zh: '限额带宽测速',
    en: 'Capped Speedtest',
  },
  {
    zh: '风险阈值拦截',
    en: 'Risk Threshold Gate',
    aliases: [
      '硬熔断红线门控',
      'Hard Circuit-Breaker Gate',
      '04 · 硬熔断门控',
      '04 · Hard Circuit-Breaker Gate',
    ],
  },
  {
    zh: '落地解锁风险拦截',
    en: 'Landing Unlock Risk Gate',
    aliases: ['落地解锁门控', 'Landing Unlock Gate'],
  },
  {
    zh: '输出体检报告',
    en: 'Export Health Report',
    aliases: ['输出验货报告', 'Export Audit Report'],
  },
  {
    zh: '部署监控探针',
    en: 'Deploy Monitoring Probe',
    aliases: ['部署 Komari 探针', 'Deploy Komari Probe', 'Deploy Probe Agent'],
  },
  {
    zh: '部署 sing-box 服务',
    en: 'Deploy sing-box',
    aliases: [
      '部署 sing-box 协议栈',
      'Deploy sing-box Stack',
      '05 · 协议栈部署',
      '05 · Protocol Stack Deploy',
    ],
  },
  {
    zh: '人工介入修复',
    en: 'Assisted Recovery',
    aliases: [
      'Agent 异常修复审批',
      'Agent Rescue HITL',
      '06 · Agent 自愈审批',
      '06 · Agent Rescue HITL',
    ],
  },
  {
    zh: '直连连通性验证',
    en: 'Direct Connectivity Check',
    aliases: [
      '物理网卡真连验收',
      'Direct NIC E2E Verify',
      '07 · 真连验收',
      '07 · E2E Verify',
      '真连验收',
      'E2E Verify',
    ],
  },
  {
    zh: '导出配置产物',
    en: 'Export Config Artifact',
  },
  {
    zh: '部署落地服务',
    en: 'Deploy Landing Service',
    aliases: ['部署落地协议栈', 'Deploy Landing Stack'],
  },
  {
    zh: '多机试跑策略',
    en: 'Rollout Strategy',
    aliases: ['多机金丝雀策略', 'Multi-Host Canary Strategy'],
  },
  {
    zh: 'Linux 初始化与加固',
    en: 'Linux Init & Hardening',
    aliases: ['Linux 加固初始化'],
  },
  {
    zh: '多机结果汇总',
    en: 'Aggregate Results',
    aliases: ['多机结果聚合', 'Multi-Host Aggregator'],
  },
  {
    zh: '定时触发',
    en: 'Scheduled Trigger',
    aliases: ['Cron 定时触发', 'Cron Schedule Trigger'],
  },
  {
    zh: '拉取脱敏日志',
    en: 'Pull Redacted Logs',
  },
  {
    zh: '规则预过滤（免模型调用）',
    en: 'Rule Prefilter (0-Token)',
    aliases: ['规则预过滤 (0 Token)'],
  },
  {
    zh: 'AI 日志分析摘要',
    en: 'AI Log Summary',
    aliases: ['Agent 日志分析摘要', 'Agent Log Analysis'],
  },

  // Built-in node rule summaries
  {
    zh: '绑定待体检主机',
    en: 'Bind target hosts for health check',
    aliases: [
      '绑定待体检目标主机',
      '绑定待验货 VPS 主机',
      'Bind target VPS hosts for audit',
      '绑定待验货主机',
      'Bind target hosts for audit',
    ],
  },
  {
    zh: '采集系统、虚拟化、CPU/内存、BBR 与 NAT 端口',
    en: 'Collect OS, kernel, CPU/RAM, BBR & NAT info',
    aliases: [
      '采集系统、内核、CPU、内存、BBR 与 NAT 信息',
      '采集 OS/Virt/CPU/RAM/BBR/NAT',
      'Collect OS/Virt/CPU/RAM/BBR/NAT',
    ],
  },
  {
    zh: '测算直连 TCP/SSH 延迟与丢包率',
    en: 'Measure direct TCP/SSH latency & packet loss',
    aliases: [
      '并发 TCP+SSH 握手测算直连延迟与丢包',
      '并发 TCP+SSH 握手测算 RTT/丢包',
      'Concurrent TCP+SSH RTT & packet loss',
    ],
  },
  {
    zh: 'IP 风险分及 6 项 AI / 流媒体解锁检测',
    en: 'IP risk score & 6 AI/streaming unlock checks',
    aliases: [
      'Scamalytics 欺诈分 + 6 项流媒体/AI 解锁',
      'Scamalytics + 6 项流媒体/AI 解锁',
      'Scamalytics + 6 AI/streaming checks',
    ],
  },
  {
    zh: '检测电信 / 联通 / 移动回程线路',
    en: 'Check CT/CU/CM return route carriers',
    aliases: ['电信/联通/移动回程 ASN 检测', 'CT/CU/CM return route ASN check'],
  },
  {
    zh: '限制单次测速上限 10 MB 防超流量',
    en: 'Cap speedtest at 10 MB to protect quota',
    aliases: [
      '严格限额 max_mb=10 防止超流量',
      '严格截断 max_mb=10 防超流',
      'Hard cap max_mb=10 to protect quota',
    ],
  },
  {
    zh: '导出主机体检报告',
    en: 'Export host health report',
    aliases: [
      '汇总主机体检报告',
      '汇出主机体检报告',
      'Export host audit report',
      '汇总验货体检报告',
      'Summarize host audit report',
    ],
  },
  {
    zh: '选择目标直连主机',
    en: 'Target direct hosts',
    aliases: ['目标直连主机', 'Target direct proxy hosts'],
  },
  {
    zh: '目标：已选主机（先单机试跑）',
    en: 'Targets: Selected hosts (1st host first)',
    aliases: ['目标：已选主机 (金丝雀)', 'Targets: Selected hosts (Canary)'],
  },
  {
    zh: '只读采集主机系统与硬件信息',
    en: 'Read-only system & hardware check',
    aliases: ['只读采集系统与硬件信息', '只读主机画像', 'Read-only host profile'],
  },
  {
    zh: '采集系统、延迟、欺诈分与解锁状态',
    en: 'System info, latency, IP risk & unlock checks',
    aliases: [
      '采集系统信息、延迟与风险解锁状态',
      '系统信息 + 延迟丢包 + IP 风险与解锁',
      'System info + Latency + IP risk & unlock',
      'HostFacts + 延迟 + 欺诈分与解锁',
      'HostFacts + RTT + Fraud & Unlock',
    ],
  },
  {
    zh: '延迟 ≤ 120ms · 风险分 ≤ 45',
    en: 'Latency <= 120ms · Risk <= 45',
    aliases: [
      '延迟 <= 120ms · 欺诈分 <= 45',
      'RTT <= 120ms · Fraud <= 45',
      'rtt <= 120ms · fraud <= 45',
    ],
  },
  {
    zh: '风险分 ≤ 45 · 丢包 ≤ 2% · 延迟 ≤ 120ms',
    en: 'Risk <= 45 · Loss <= 2% · Latency <= 120ms',
    aliases: ['fraud <= 45 · loss <= 2% · rtt <= 120ms'],
  },
  {
    zh: '测算直连延迟与丢包率',
    en: 'Direct latency & packet loss',
    aliases: ['直连延迟与丢包测算', '直连 RTT 与丢包', 'Direct RTT & packet loss'],
  },
  {
    zh: 'Scamalytics 风险分与流媒体解锁',
    en: 'IP risk score & unlock checks',
    aliases: ['IP 风险分与流媒体解锁', 'Scamalytics + 解锁', 'Scamalytics + unlock checks'],
  },
  {
    zh: 'Komari 探针（强制 --disable-web-ssh）',
    en: 'Komari probe (--disable-web-ssh)',
    aliases: [
      '禁用 WebSSH (--disable-web-ssh)',
      'Disable WebSSH (--disable-web-ssh)',
      '强制 --disable-web-ssh',
      'Enforce --disable-web-ssh',
    ],
  },
  {
    zh: '配置校验 + 自动备份上一版本',
    en: 'Config check + auto-backup previous version',
    aliases: ['sing-box check + 备份 .prev', 'sing-box check + .prev backup'],
  },
  {
    zh: '部署 sing-box，失败自动回滚',
    en: 'Deploy sing-box with auto-rollback on failure',
    aliases: [
      'sing-box 1.12 + 失败自动回滚',
      'sing-box 1.12 + auto-rollback on fail',
    ],
  },
  {
    zh: '异常分支触发人工确认修复并继续执行',
    en: 'Pause for assisted recovery on error and resume',
    aliases: [
      '异常出口命中 -> 需人工确认后从断点继续',
      '命中异常分支 → 人工确认后断点续跑',
      '异常出口命中 -> HITL 断点续跑',
      'On Error -> HITL breakpoint resume',
    ],
  },
  {
    zh: '验证进程与端口监听，失败自动回滚',
    en: 'Verify process & ports; auto-rollback on failure',
    aliases: [
      'ss/pgrep 服务与端口校验（失败自动回滚 .prev）',
      '端口监听验证 + .prev 自动回滚保护',
      'ss/pgrep 真连校验（失败回滚 .prev）',
      'Verify ss/pgrep (auto-rollback .prev)',
      '端口监听 + .prev 回滚保护',
      'Port listener check + .prev rollback guard',
    ],
  },
  {
    zh: '生成桌面端 / 移动端配置产物',
    en: 'Generate Desktop/Mobile config artifacts',
    aliases: [
      '生成 Desktop/Mobile 订阅配置',
      '生成 Desktop/Mobile 订阅产物',
      'Generate Desktop/Mobile artifacts',
    ],
  },
  {
    zh: '选择目标解锁落地主机',
    en: 'Target unlock landing hosts',
    aliases: ['目标解锁落地主机', '目标落地节点', '目标解锁落地机', '目标落地机', 'Target landing hosts'],
  },
  {
    zh: '核验 ChatGPT / Netflix 解锁状态',
    en: 'Verify ChatGPT / Netflix unlock',
    aliases: [
      '核验 ChatGPT / Netflix 解锁',
      '重点核验 AI / Netflix 解锁状态',
      '核验 ChatGPT / Netflix',
      '重点校验 AI/Netflix 解锁',
      'Verify AI & Netflix unlock',
    ],
  },
  {
    zh: '跳过直连延迟 · 风险分 ≤ 45 且通过解锁',
    en: 'Skip direct latency · Risk <= 45 & unlocked',
    aliases: [
      '跳过直连延迟 · 欺诈分 <= 45',
      '跳过直连延迟 · fraud <= 45 + 解锁',
      'Skip direct RTT · fraud <= 45 + unlock',
      '跳过直连延迟 · fraud <= 45',
      'Skip direct RTT · fraud <= 45',
    ],
  },
  {
    zh: 'sing-box 落地入站模式',
    en: 'sing-box landing mode',
    aliases: ['sing-box 落地模式', 'sing-box landing 模式'],
  },
  {
    zh: '校验落地入站监听与连通性',
    en: 'Verify landing inbound listener & connectivity',
    aliases: ['验证落地端口监听状态', '验证落地入站监听', 'Verify landing inbound listener'],
  },
  {
    zh: '多机初始化目标主机',
    en: 'Multi-host init targets',
    aliases: ['多机初始化目标'],
  },
  {
    zh: '先单机试跑 · 遇错即停',
    en: '1st host first · Stop on error',
    aliases: ['canary + stop_on_error'],
  },
  {
    zh: '识别 KVM/LXC 与 sudo/doas 提权环境',
    en: 'Detect virtualization & privilege command',
    aliases: [
      '识别虚拟化类型与提权方式',
      '识别 KVM/LXC 与 sudo/doas',
      'Detect KVM/LXC and sudo/doas',
    ],
  },
  {
    zh: '更新依赖 + 开启 BBR（LXC 自动跳过）+ 防火墙',
    en: 'Update deps + BBR (LXC safe skip) + firewall',
    aliases: [
      '依赖更新 + BBR（LXC 跳过）+ 防火墙',
      'BBR（LXC 安全跳过）+ 防火墙',
      '依赖更新 + BBR/LXC 跳过 + 防火墙',
      'Deps update + BBR (LXC safe skip) + firewall',
      'BBR/patch_blocked_lxc + 防火墙',
      'BBR (LXC safe skip) + firewall',
    ],
  },
  {
    zh: '兼容 OpenRC 且默认禁用 WebSSH',
    en: 'OpenRC compatible with WebSSH disabled',
    aliases: [
      '兼容 OpenRC 与 --disable-web-ssh',
      'OpenRC compatible + --disable-web-ssh',
    ],
  },
  {
    zh: '汇总各主机初始化结果',
    en: 'Aggregate per-host init results',
    aliases: [
      '汇总多机初始化结果',
      '汇总各主机初始化状态',
      'Aggregate per-host init status',
      '汇总多机初始化矩阵',
      'Aggregate multi-host init matrix',
    ],
  },
  {
    zh: '按 0 * * * * 每小时巡检',
    en: 'Hourly patrol on 0 * * * *',
    aliases: ['0 * * * * 每小时巡检', '0 * * * * hourly patrol'],
  },
  {
    zh: '只读拉取 journalctl 日志并自动脱敏',
    en: 'Read-only journalctl log pull with auto-redaction',
    aliases: [
      'journalctl 日志拉取 + 自动脱敏',
      '只读拉取日志并自动脱敏',
      'Read-only log pull with auto-redaction',
      'journalctl 只读拉取 + Vault 脱敏',
      'Read-only journalctl + Vault redaction',
      'journalctl + Vault 脱敏',
      'journalctl + Vault redaction',
    ],
  },
  {
    zh: '无异常直接结束，不消耗模型额度',
    en: 'Silent 0-Token exit when logs are clean',
    aliases: [
      '无 ERROR/FATAL 静默结束，不消耗模型额度',
      '无异常时静默结束，不消耗模型额度',
      '无 ERROR/FATAL 静默 0 Token 结束',
      'Silent 0-Token exit when no ERROR/FATAL',
      '无异常 0 Token 静默结束',
      'Silent 0-Token exit when clean',
    ],
  },
  {
    zh: '写入定时巡检报告或异常诊断会话',
    en: 'Write summary to Patrol Report or Diagnostics',
    aliases: [
      '写入定时巡检报告会话',
      '写入「定时日志报告」或「异常自动诊断」',
      'Write to Cron Report or Auto-Diagnose',
      '写入定时日志报告会话',
      'Write to Cron Report session',
    ],
  },
];

const CANONICAL_LOOKUP = (() => {
  const map = new Map<string, { zh: string; en: string }>();
  for (const entry of CANONICAL_WORKFLOW_TEXT) {
    const target = { zh: entry.zh, en: entry.en };
    map.set(entry.zh, target);
    map.set(entry.en, target);
    for (const alias of entry.aliases ?? []) {
      map.set(alias, target);
    }
  }
  return map;
})();

function translateBuiltInText(raw: string, locale: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return raw;
  const zh = isZhLocale(locale);

  // Preserve numeric deduplication suffix e.g. " (2)" or " (Custom)"
  const suffixMatch = trimmed.match(/^(.*?)(\s+\((?:\d+|Custom)\))$/);
  const base = suffixMatch ? suffixMatch[1] : trimmed;
  const suffix = suffixMatch ? suffixMatch[2] : '';

  const hit = CANONICAL_LOOKUP.get(base);
  if (hit) {
    return sanitizeInternalIdentifiers(`${zh ? hit.zh : hit.en}${suffix}`, locale);
  }
  return sanitizeInternalIdentifiers(raw, locale);
}

export function localizeWorkflowText(raw: string, locale: string): string {
  return translateBuiltInText(raw, locale);
}

export function localizeTemplateMeta(
  tpl: OfficialTemplateMeta,
  locale: string,
): { title: string; desc: string; badge: string } {
  const zh = isZhLocale(locale);
  return {
    title: translateBuiltInText(zh ? tpl.nameZh : tpl.nameEn, locale),
    desc: translateBuiltInText(zh ? tpl.descZh : tpl.descEn, locale),
    badge: translateBuiltInText(zh ? tpl.badgeZh : tpl.badgeEn, locale),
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
      return translateBuiltInText(wf.name.replace(tpl.nameZh, tpl.nameEn), locale);
    }
  }
  if (isZhLocale(locale) && wf.templateId && templates) {
    const tpl = templates.find((item) => item.id === wf.templateId);
    if (tpl && wf.name.startsWith(tpl.nameEn)) {
      return translateBuiltInText(wf.name.replace(tpl.nameEn, tpl.nameZh), locale);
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
    if (tpl) return translateBuiltInText(tpl.descEn, locale);
  }
  return sanitizeInternalIdentifiers(wf.description, locale);
}

export function localizeNodeTitle(
  node: Partial<Pick<WorkflowNode, 'label' | 'type' | 'title' | 'blockType'>>,
  locale: string,
  blockMeta?: BlockMeta | null,
  isTemplateDerived = false,
): string {
  const rawTitle = node.label ?? node.title ?? node.type ?? node.blockType ?? '';
  const translated = translateBuiltInText(rawTitle, locale);
  if (translated !== rawTitle) return translated;
  if (!isZhLocale(locale) && isTemplateDerived && hasCjk(rawTitle) && blockMeta?.titleEn) {
    return translateBuiltInText(blockMeta.titleEn, locale);
  }
  return translated;
}

export function localizeNodeSummary(
  node: Partial<Pick<WorkflowNode, 'ruleSummary' | 'type' | 'blockType'>>,
  locale: string,
  blockMeta?: BlockMeta | null,
  isTemplateDerived = false,
): string {
  const zh = isZhLocale(locale);
  const raw = node.ruleSummary?.trim() ?? '';
  const fallbackType = node.type ?? node.blockType ?? '';
  if (!raw) {
    const fallback = (zh ? blockMeta?.summaryZh : blockMeta?.summaryEn) ?? blockMeta?.summaryEn ?? fallbackType;
    return translateBuiltInText(fallback, locale);
  }
  const translated = translateBuiltInText(raw, locale);
  if (translated !== raw) return translated;
  if (!zh && isTemplateDerived && hasCjk(raw) && blockMeta?.summaryEn) {
    return translateBuiltInText(blockMeta.summaryEn, locale);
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
  const localizeInputField = <
    T extends { label: string; placeholder?: string; options?: { label: string; value: string }[] },
  >(
    field: T,
  ): T => ({
    ...field,
    label: translateBuiltInText(field.label, locale),
    ...(field.placeholder ? { placeholder: translateBuiltInText(field.placeholder, locale) } : {}),
    ...(Array.isArray(field.options)
      ? {
          options: field.options.map((opt) => ({
            ...opt,
            label: translateBuiltInText(opt.label, locale),
          })),
        }
      : {}),
  });

  return {
    ...wf,
    name: localizeWorkflowName(wf, locale, templates),
    description: localizeWorkflowDescription(wf, locale, templates) || wf.description,
    ...(Array.isArray(wf.inputsSchema)
      ? { inputsSchema: wf.inputsSchema.map(localizeInputField) }
      : {}),
    nodes: wf.nodes.map((n) => {
      const meta = blockByType.get(n.type || n.blockType || '');
      const localizedTitle = localizeNodeTitle(n, locale, meta, isTemplateDerived);
      const nextConfig = n.config ? { ...n.config } : {};
      if (Array.isArray(nextConfig.inputsSchema)) {
        nextConfig.inputsSchema = (
          nextConfig.inputsSchema as { label: string; placeholder?: string; options?: { label: string; value: string }[] }[]
        ).map(localizeInputField);
      }
      if (Array.isArray(nextConfig.tweakFields)) {
        nextConfig.tweakFields = (
          nextConfig.tweakFields as { label: string; placeholder?: string; options?: { label: string; value: string }[] }[]
        ).map(localizeInputField);
      }
      if (typeof nextConfig.summary === 'string' && nextConfig.summary.trim()) {
        nextConfig.summary = translateBuiltInText(nextConfig.summary, locale);
      }
      return {
        ...n,
        label: localizedTitle,
        title: localizedTitle,
        config: nextConfig,
        ruleSummary: n.ruleSummary
          ? localizeNodeSummary(n, locale, meta, isTemplateDerived)
          : n.ruleSummary,
      };
    }),
    edges: wf.edges.map((e) =>
      e.label ? { ...e, label: translateBuiltInText(e.label, locale) } : e,
    ),
  };
}
