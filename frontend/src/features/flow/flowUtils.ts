import type {
  FlowBinding,
  FlowFileEntry,
  FlowRunDetailDTO,
  FlowRunResult,
  FlowRunStepRecord,
  FlowSchedule,
  FlowStep,
  FlowTemplateMeta,
} from '@/lib/bridge';
import { hasCjk, translate, translateWithFallback } from '@/lib/i18n';
import {
  extractPriorStepsInfo,
  isFlowStatusFailed,
  isFlowStatusPassed,
  isFlowStatusPaused,
  isFlowStatusWaitingChoice,
  isZhLocale,
  normalizeFlowStatus,
  sanitizeCommercialFlowText,
} from '@/lib/runbook-utils';

export { normalizeFlowStatus };

export const RECOMMENDED_TEMPLATE_ID = 'vps-onboarding';

export interface FlowAskAgentPayload {
  hostIds: string[];
  prompt: string;
  flowSlug?: string;
  flowName?: string;
  flowRunId?: string;
  flowStepId?: string;
  stepTitle?: string;
  errorExcerpt?: string;
  startNewChat?: boolean;
  suppressSeedCard?: boolean;
}

export interface FlowWorkspaceSeed {
  nonce: number;
  slug?: string;
  templateId?: string;
  hostIds?: string[];
  runId?: string;
  stepId?: string;
}

const ESCALATION_REASON_LABELS: Record<string, { zh: string; en: string }> = {
  import_unreviewed: { zh: '外部导入包待首次人工审阅', en: 'Imported pack requires first review' },
  external_disk_drift: { zh: '检测到应用外磁盘改动', en: 'External disk modification detected' },
  local_script_untrusted: { zh: '包含未签发的本机脚本变更', en: 'Untrusted local script change' },
  multihost_untrusted_write: { zh: '多主机未签发写入操作', en: 'Untrusted multi-host write' },
  capability_escalation: { zh: '权限或凭据范围扩大', en: 'Capability or secret scope escalation' },
  high_risk_script_change: { zh: '高危脚本命令变更', en: 'High-risk script command change' },
  binary_file_changed: { zh: '包含二进制或非文本文件变更', en: 'Binary or non-UTF-8 file changed' },
  obfuscated_or_inline_exec: { zh: '内联解释器或动态执行语法', en: 'Inline interpreter or dynamic execution' },
  potential_secret_exfil: { zh: '疑似敏感参数或凭据外传', en: 'Potential secret or parameter exfiltration' },
  rm_var_poisoning: { zh: '清理目录变量赋值存在风险', en: 'Unsafe variable assignment used in rm -rf' },
  remote_pipe_to_shell: { zh: '远端下载后直接管道执行', en: 'Remote download piped to shell' },
  destructive_disk_op: { zh: '破坏性磁盘或文件系统命令', en: 'Destructive disk operation' },
  system_power_control: { zh: '重启或关机命令', en: 'System reboot or power control' },
  firewall_lockout_or_flush: { zh: '防火墙清空或停用远程登录风险', en: 'Firewall flush or SSH lockout risk' },
  auth_or_privilege_config: { zh: '系统认证或提权配置改动', en: 'Auth or privilege config modification' },
  destructive_rm: { zh: '高危递归强制删除命令', en: 'Destructive recursive rm command' },
  sensitive_credential_path: { zh: '访问敏感密钥或凭据路径', en: 'Sensitive key or credential path access' },
};

export function formatEscalationReasonLabel(code: string, locale: string): string {
  const meta = ESCALATION_REASON_LABELS[code.trim()];
  if (meta) return isZhLocale(locale) ? meta.zh : meta.en;
  return code;
}

export function isHostOnlineStatus(status?: string): boolean {
  const s = (status || '').trim().toLowerCase();
  if (!s) return true;
  return s !== 'offline' && s !== 'error' && s !== 'unreachable' && s !== 'auth_failed';
}

const TEMPLATE_EN_MAP: Record<string, { name: string; description: string }> = {
  'vps-onboarding': {
    name: 'Host Onboarding & Speedtest',
    description:
      'State-reconciling 4-step onboarding: inspect host environment & NAT ports, assess IP risk & unlock, probe/deploy singbox-deploy (default AnyTLS+REALITY, optional VLESS / Hysteria2 self-signed TLS), and run local direct speedtest.',
  },
  'vps-5step-onboarding': {
    name: '5-Step Host Onboarding',
    description:
      'Transparent, editable 5-step onboarding: remote inspect, privacy IP check, multi-file sing-box deploy (VLESS-Reality + AnyTLS), local managed sing-box speedtest & node pool registration, and probe heartbeat verification.',
  },
  'read-only-inspect': {
    name: 'Read-Only Host Inspection',
    description:
      'Zero-write 2-step inspection collecting OS/hardware/BBR/NAT/DNS facts, IP risk & streaming/AI unlock status, and updating host auto-tags.',
  },
};

const TEMPLATE_ZH_MAP: Record<string, { name: string; description: string }> = {
  'vps-onboarding': {
    name: '节点上线与测速',
    description:
      '状态调谐的四步标准上线流程：采集主机环境与 NAT 端口池、评估 IP 风险与流媒体/AI 解锁、探测存量 sing-box 或调用 singbox-deploy（默认 AnyTLS+REALITY，可选 VLESS / Hysteria2 自签 TLS）、本机直连测速并入池。',
  },
  'vps-5step-onboarding': {
    name: '新主机五步上线（验机 · 验 IP · sing-box · 测速入池 · 装探针）',
    description:
      '全脚本透明、可自由编辑的五步标准上线流程：远端验机、隐私验 IP、多文件部署纯 sing-box（VLESS-Reality + AnyTLS）、本机受管 sing-box 直连测速入池、安装轻量探针并核验实时心跳。',
  },
  'read-only-inspect': {
    name: '主机只读巡检（基础画像 · IP 质量与流媒体解锁）',
    description:
      '零写入、免确认的 2 步只读巡检流程，自动采集系统硬件/BBR/NAT/DNS 与 IP 风险/AI 解锁并刷新主机自动标签。',
  },
};

export function sortTemplatesWithRecommendedFirst(
  templates: FlowTemplateMeta[],
): FlowTemplateMeta[] {
  return [...templates].sort((a, b) => {
    const aRec = a.id === RECOMMENDED_TEMPLATE_ID || a.defaultSlug === RECOMMENDED_TEMPLATE_ID;
    const bRec = b.id === RECOMMENDED_TEMPLATE_ID || b.defaultSlug === RECOMMENDED_TEMPLATE_ID;
    if (aRec && !bRec) return -1;
    if (!aRec && bRec) return 1;
    return 0;
  });
}

const KNOWN_STEP_EN_MAP: Record<string, { title: string; description: string }> = {
  '01-inspect': {
    title: 'Inspect Host Environment',
    description: 'Read-only OS, kernel, arch, init system, CPU/RAM/disk, BBR, NAT, and public IP check.',
  },
  '02-ip-quality': {
    title: 'Assess IP Quality & Unlock',
    description: 'Detect IP type, risk score, and OpenAI/Claude/Gemini/Netflix/Disney+ unlock status.',
  },
  '03-reconcile-singbox': {
    title: 'Reconcile & Provision sing-box',
    description:
      'Probe existing sing-box first (prompt to reuse or backup & reinstall); auto-provision dual protocol on clean hosts.',
  },
  '03-deploy-singbox': {
    title: 'Deploy sing-box Dual Protocol (VLESS-Reality + AnyTLS)',
    description: 'Multi-file pure sing-box setup; secrets sealed automatically via encrypted store.',
  },
  '04-speedtest': {
    title: 'Local Direct Speedtest',
    description: 'Run managed local sing-box speedtest bypassing system TUN, register nodes, emit QR.',
  },
  '05-install-probe': {
    title: 'Install Probe Agent & Verify Heartbeat',
    description: 'Install lightweight cfsm-agent and verify live heartbeat with the Probe Hub.',
  },
  '01-check': {
    title: 'Connectivity & Environment Check',
    description: 'Read-only connectivity, hostname, and uptime verification.',
  },
};

export function localizeTemplateMeta(
  tpl: FlowTemplateMeta,
  locale: string,
): { name: string; description: string } {
  const id = tpl.id || tpl.defaultSlug;
  if (isZhLocale(locale)) {
    const preset = TEMPLATE_ZH_MAP[id];
    if (preset) return preset;
    return {
      name: sanitizeCommercialFlowText(tpl.name, locale),
      description: sanitizeCommercialFlowText(tpl.description, locale),
    };
  }
  const preset = TEMPLATE_EN_MAP[id];
  if (preset) return preset;
  return {
    name: hasCjk(tpl.name)
      ? sanitizeCommercialFlowText(tpl.defaultSlug || tpl.id, locale)
      : sanitizeCommercialFlowText(tpl.name, locale),
    description: hasCjk(tpl.description)
      ? `${tpl.stepCount} steps`
      : sanitizeCommercialFlowText(tpl.description, locale),
  };
}

export function localizeFlowName(slug: string, rawName: string, locale: string): string {
  const cleanName = (rawName || '').trim() || slug;
  const isOnboardingSlug = slug === 'vps-onboarding' || slug.startsWith('vps-onboarding-');
  const is5StepSlug = slug === 'vps-5step-onboarding' || slug.startsWith('vps-5step-onboarding-');
  if (isZhLocale(locale)) {
    if (isOnboardingSlug && /VPS/i.test(cleanName)) return TEMPLATE_ZH_MAP['vps-onboarding'].name;
    if (is5StepSlug && /VPS/i.test(cleanName)) return TEMPLATE_ZH_MAP['vps-5step-onboarding'].name;
    return sanitizeCommercialFlowText(cleanName, locale);
  }
  if (hasCjk(cleanName) || /\bVPS\b/i.test(cleanName)) {
    if (isOnboardingSlug) return TEMPLATE_EN_MAP['vps-onboarding'].name;
    if (is5StepSlug) return TEMPLATE_EN_MAP['vps-5step-onboarding'].name;
    const preset = TEMPLATE_EN_MAP[slug];
    if (preset) return preset.name;
    if (hasCjk(cleanName)) return slug.replace(/^vps-/i, 'host-');
  }
  return sanitizeCommercialFlowText(cleanName, locale);
}

export function localizeStepDisplay(
  step: FlowStep,
  locale: string,
): { title: string; description: string } {
  const rawTitle = (step.title || '').trim() || step.id;
  const rawDesc = (step.description || '').trim();
  if (isZhLocale(locale)) {
    return {
      title: sanitizeCommercialFlowText(rawTitle, locale),
      description: sanitizeCommercialFlowText(rawDesc, locale),
    };
  }
  const enPreset = KNOWN_STEP_EN_MAP[step.id];
  const title = hasCjk(rawTitle)
    ? (enPreset?.title ?? step.id)
    : sanitizeCommercialFlowText(rawTitle, locale);
  const description = hasCjk(rawDesc)
    ? (enPreset?.description ?? (step.entry || step.uses || ''))
    : sanitizeCommercialFlowText(rawDesc, locale);
  return { title, description };
}

export function normalizeRelPath(p: string | undefined): string {
  return (p || '').replace(/\\/g, '/').replace(/^\/+/, '').trim();
}

export function getStepScriptFiles(
  step: FlowStep | null | undefined,
  allFiles: FlowFileEntry[],
): FlowFileEntry[] {
  if (!step) return [];
  if (step.kind !== 'script' && step.kind !== 'local_script') return [];

  const normDir = normalizeRelPath(step.scriptDir).replace(/\/+$/, '');
  const normEntry = normalizeRelPath(step.entry);
  const fullEntry =
    normDir && normEntry && !normEntry.startsWith(`${normDir}/`)
      ? `${normDir}/${normEntry}`
      : normEntry;

  const entryParent =
    !normDir && fullEntry.includes('/')
      ? fullEntry.slice(0, fullEntry.lastIndexOf('/'))
      : normDir;

  const matched = allFiles.filter((f) => {
    const fp = normalizeRelPath(f.path);
    if (!fp || fp === 'flow.yaml') return false;
    if (entryParent && fp.startsWith(`${entryParent}/`)) return true;
    if (fullEntry && fp === fullEntry) return true;
    return false;
  });

  return matched.sort((a, b) => {
    const ap = normalizeRelPath(a.path);
    const bp = normalizeRelPath(b.path);
    if (fullEntry && ap === fullEntry) return -1;
    if (fullEntry && bp === fullEntry) return 1;
    return ap.localeCompare(bp);
  });
}

export function isStepEnabled(step: FlowStep): boolean {
  return step.enabled !== false;
}

export function isStepMutating(step: FlowStep): boolean {
  if (!isStepEnabled(step)) return false;
  if (step.kind === 'local_script') return true;
  if (step.readOnly) return false;
  if (step.kind === 'agent') return false;
  return true;
}

export function formatScheduleLabel(schedules: FlowSchedule[], locale: string): string {
  const active = schedules.find((s) => s.enabled && s.cronExpr?.trim());
  if (!active) return translate(locale, 'flow.topbar.schedule');
  const expr = active.cronExpr.trim();
  const isZh = isZhLocale(locale);
  if (expr === '0 * * * *') return isZh ? '每小时' : 'Hourly';
  if (expr === '0 3 * * *') return isZh ? '每天 03:00' : 'Daily 03:00';
  if (expr === '0 4 * * 1') return isZh ? '每周一 04:00' : 'Weekly Mon';
  return expr;
}

export function extractStepUri(
  stepRec?: FlowRunStepRecord | null,
  artifacts?: Array<Record<string, unknown>>,
): string {
  const pickFromRecord = (rec: Record<string, unknown>): string => {
    for (const k of ['vlessUri', 'uri', 'anytlsUri', 'shareUri', 'link']) {
      const v = rec[k];
      if (typeof v === 'string' && v.trim()) return v.trim();
    }
    const uris = rec.uris;
    if (Array.isArray(uris)) {
      const first = uris.find((u): u is string => typeof u === 'string' && u.trim() !== '');
      if (first) return first.trim();
    }
    return '';
  };
  const out = stepRec?.output;
  if (out && typeof out === 'object') {
    const direct = pickFromRecord(out);
    if (direct) return direct;
    const nested = out.data;
    if (nested && typeof nested === 'object' && !Array.isArray(nested)) {
      const fromData = pickFromRecord(nested as Record<string, unknown>);
      if (fromData) return fromData;
    }
  }
  if (Array.isArray(artifacts) && stepRec?.stepId) {
    for (const art of artifacts) {
      if (!art || typeof art !== 'object') continue;
      if (art.stepId && art.stepId !== stepRec.stepId) continue;
      if (art.hostId && stepRec.hostId && art.hostId !== stepRec.hostId) continue;
      for (const k of ['qrPayload', 'vlessUri', 'anytlsUri', 'uri', 'shareUri', 'value', 'url']) {
        const v = art[k];
        if (typeof v === 'string' && v.trim()) return v.trim();
      }
      const payload = art.payload;
      if (payload && typeof payload === 'object' && !Array.isArray(payload)) {
        const pRec = payload as Record<string, unknown>;
        for (const k of ['qrPayload', 'vlessUri', 'anytlsUri', 'uri', 'shareUri', 'value', 'url']) {
          const v = pRec[k];
          if (typeof v === 'string' && v.trim()) return v.trim();
        }
      }
    }
  }
  return '';
}

export async function generateOfflineQrDataUri(payload: string): Promise<string> {
  const clean = payload.trim();
  if (!clean) return '';
  try {
    const mod = await import('qrcode');
    const qr = mod.default ?? mod;
    const svg = await qr.toString(clean, {
      type: 'svg',
      margin: 2,
      width: 168,
      errorCorrectionLevel: 'M',
      color: { dark: '#111827', light: '#ffffff' },
    });
    return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
  } catch {
    return '';
  }
}

export async function copyTextSafe(text: string): Promise<void> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
    }
  }
}

export function getStepScopeLabel(step: FlowStep, locale: string): string {
  if (step.kind === 'agent') return 'AI';
  if (step.kind === 'local_script') {
    return translateWithFallback(locale, 'flow.runbook.scopeLocal', '本机', 'Local');
  }
  if (step.kind === 'app') {
    if ((step.uses || '').trim() === 'app.singbox_reconcile') return 'SSH';
    return translateWithFallback(locale, 'flow.runbook.scopeLocal', '本机', 'Local');
  }
  return 'SSH';
}

export function buildStepEntryCommand(step: FlowStep, primaryScriptPath?: string): string {
  if (step.kind === 'script' || step.kind === 'local_script') {
    const normDir = normalizeRelPath(step.scriptDir).replace(/\/+$/, '');
    const normEntry = normalizeRelPath(step.entry);
    const fullEntry =
      normalizeRelPath(primaryScriptPath) ||
      (normDir && normEntry && !normEntry.startsWith(`${normDir}/`)
        ? `${normDir}/${normEntry}`
        : normEntry);
    if (!fullEntry) return '';
    if (fullEntry.endsWith('.ps1')) return `pwsh -File ${fullEntry}`;
    if (fullEntry.endsWith('.py')) return `python3 ${fullEntry}`;
    return `sh ${fullEntry}`;
  }
  if (step.kind === 'app') {
    const uses = (step.uses || '').trim();
    if (uses === 'app.singbox_reconcile') {
      const rawProtos = step.params?.protocols;
      const protos =
        typeof rawProtos === 'string' && rawProtos.trim() && !rawProtos.includes('{{')
          ? rawProtos.trim()
          : 'anytls';
      return `PROTOCOLS=${protos} sh install.sh`;
    }
    if (uses === 'app.speedtest_and_register') {
      return 'speedtest-v2 --mode=single --target=cloudflare --bypass-tun';
    }
    if (uses === 'app.speedtest') {
      return 'speedtest-v2 --mode=single --target=cloudflare --scheduled';
    }
    return uses || 'app';
  }
  if (step.kind === 'agent') {
    return `agent-judge --scope=${step.agentScope || 'per_host'}`;
  }
  return '';
}

export function getStepEntryHint(step: FlowStep, locale: string): string {
  if (step.kind === 'app') {
    const uses = (step.uses || '').trim();
    if (uses === 'app.singbox_reconcile') {
      return translateWithFallback(
        locale,
        'flow.runbook.entryHintReconcile',
        '内置 singbox-deploy 部署入口，检测到远端已有服务时会先询问复用或备份重装',
        'Built-in singbox-deploy entry; probes existing sing-box before provisioning',
      );
    }
    if (uses === 'app.speedtest_and_register') {
      return translateWithFallback(
        locale,
        'flow.runbook.entryHintSpeedtest',
        '调用本机测速引擎（与测速页共用单飞队列），绕过系统代理直连测速并同步节点池',
        'Runs the local speedtest engine (shared single-flight queue), bypassing system proxy',
      );
    }
    if (uses === 'app.speedtest') {
      return translateWithFallback(
        locale,
        'flow.runbook.entryHintSpeedtestScheduled',
        '调用本机测速引擎按单飞队列顺序测速',
        'Runs the local speedtest engine sequentially through the single-flight queue',
      );
    }
  }
  return '';
}

export function buildBuiltinAppScriptPreview(step: FlowStep): string {
  return buildStepEntryCommand(step);
}

export type ReconcilePolicy = 'auto' | 'unattended';

export interface LiveRunUiState {
  runId: string;
  status: string;
  summary: string;
  reusedPrior?: boolean;
  canaryPaused?: boolean;
  hostIds: string[];
  hostStatus: Record<string, string>;
  priorStepsByHost: Record<string, string[]>;
  stepsByHost: Record<string, Record<string, FlowRunStepRecord>>;
  logsByStep: Record<string, string>;
  artifacts: Array<Record<string, unknown>>;
}

export function emptyRunUiState(): LiveRunUiState {
  return {
    runId: '',
    status: 'idle',
    summary: '',
    hostIds: [],
    hostStatus: {},
    priorStepsByHost: {},
    stepsByHost: {},
    logsByStep: {},
    artifacts: [],
  };
}

export function extractPolicyFromBinding(binding?: FlowBinding | null): ReconcilePolicy {
  const raw = String(binding?.params?.reconcile_action ?? '')
    .trim()
    .toLowerCase();
  return raw === 'unattended' || raw === 'reuse' ? 'unattended' : 'auto';
}

const UNATTENDED_POLICY_RE =
  /(?:不要?询问|别询问|别问|免询问|直接复用|直接测速|自动复用|unattended|auto[- ]?reuse|reuse\s*(?:&|and)\s*speedtest|without\s+(?:asking|prompting)|no\s+prompt|don'?t\s+ask|do\s+not\s+ask)/i;

const AUTO_ASK_POLICY_RE =
  /(?:让我选|先?询问我?|每次询问|手动选择|ask\s+me|prompt\s+me|interactive)/i;

const PURE_POLICY_STRIP_RE = new RegExp(
  [
    UNATTENDED_POLICY_RE.source,
    AUTO_ASK_POLICY_RE.source,
    '如果遇到?已有(?:服务|协议|节点|sing-box)',
    '遇到?已有(?:服务|协议|节点|sing-box)',
    '遇存量(?:服务|协议|sing-box)',
    '已有(?:服务|协议|节点|sing-box)',
    '存量(?:服务|协议|sing-box)',
    'if\\s+(?:a\\s+)?(?:service|sing-box)\\s+exists',
    'when\\s+(?:a\\s+)?(?:service|sing-box)\\s+exists',
    'if\\s+existing',
    'existing\\s+(?:service|protocols?|sing-box)',
    '(?:please\\s+)?(?:set|switch|change)(?:\\s+policy)?\\s+to',
    '\\b(?:policy|mode|reuse|speedtest|direct|directly|always|just|only|please|first|and|then|use|me)\\b',
    '(?:请|帮我|把|将|默认|以后|下次|策略|模式|改为|改成|设为|切换为|切换成|使用|启用|开启|并且|而且|并|和|直接|自动|复用|测速|时|的|一下|就好|即可|吧|了)',
  ].join('|'),
  'gi',
);

export function detectLocalPolicyToggle(
  prompt: string,
): { policy: ReconcilePolicy; purePolicyOnly: boolean } | null {
  const trimmed = prompt.trim();
  if (!trimmed) return null;
  const matchesUnattended = UNATTENDED_POLICY_RE.test(trimmed);
  const matchesAuto = !matchesUnattended && AUTO_ASK_POLICY_RE.test(trimmed);
  if (!matchesUnattended && !matchesAuto) return null;

  const residual = trimmed
    .replace(PURE_POLICY_STRIP_RE, ' ')
    .replace(/[\s,，。.;；:：!！?？/\\\-—–·、&()（）「」【】"']+/g, '')
    .trim();

  return {
    policy: matchesUnattended ? 'unattended' : 'auto',
    purePolicyOnly: residual.length === 0,
  };
}

export function appendStepLogChunk(
  prevText: string,
  chunk?: string,
  line?: string,
): string {
  if (chunk) {
    return `${prevText}${chunk}`.slice(-12_000);
  }
  if (line) {
    const joined =
      prevText && !prevText.endsWith('\n') && !line.startsWith('\n')
        ? `${prevText}\n${line}`
        : `${prevText}${line}`;
    return joined.slice(-12_000);
  }
  return prevText;
}

export function finalizeRunningStepsInRunUi(
  prev: LiveRunUiState,
  targetStatus: 'paused' | 'failed',
  summary?: string,
): LiveRunUiState {
  const nextStepsByHost: Record<string, Record<string, FlowRunStepRecord>> = {};
  for (const [hid, stepMap] of Object.entries(prev.stepsByHost)) {
    const nextMap: Record<string, FlowRunStepRecord> = {};
    for (const [sid, rec] of Object.entries(stepMap)) {
      if (normalizeFlowStatus(rec.status) === 'running') {
        nextMap[sid] = {
          ...rec,
          status: targetStatus,
          summary: summary || rec.summary,
        };
      } else {
        nextMap[sid] = rec;
      }
    }
    nextStepsByHost[hid] = nextMap;
  }

  const nextHostStatus: Record<string, string> = {};
  for (const [hid, st] of Object.entries(prev.hostStatus)) {
    nextHostStatus[hid] = normalizeFlowStatus(st) === 'running' ? targetStatus : st;
  }

  return {
    ...prev,
    status: targetStatus,
    summary: summary !== undefined ? summary : prev.summary,
    hostStatus: nextHostStatus,
    stepsByHost: nextStepsByHost,
  };
}

export function mergeFlowRunResultIntoState(
  prev: LiveRunUiState,
  r: FlowRunResult,
  fallbackHostIds: string[],
  locale: string,
  preserveExistingSteps: boolean,
): LiveRunUiState {
  const stepsByHost: Record<string, Record<string, FlowRunStepRecord>> = preserveExistingSteps
    ? { ...prev.stepsByHost }
    : {};
  const priorStepsByHost: Record<string, string[]> = preserveExistingSteps
    ? { ...prev.priorStepsByHost }
    : {};
  const hostStatus: Record<string, string> = preserveExistingSteps ? { ...prev.hostStatus } : {};

  for (const [hid, hr] of Object.entries(r.hosts ?? {})) {
    hostStatus[hid] = normalizeFlowStatus(hr.status);
    const prevHostSteps = prev.stepsByHost[hid] ?? {};
    const mergedHostSteps: Record<string, FlowRunStepRecord> = preserveExistingSteps
      ? { ...prevHostSteps }
      : {};
    const { priorStepIds, priorStepRecords } = extractPriorStepsInfo(hr);

    for (const pid of priorStepIds) {
      if (prevHostSteps[pid]) mergedHostSteps[pid] = prevHostSteps[pid];
    }
    for (const ps of priorStepRecords) {
      mergedHostSteps[ps.stepId] = ps;
    }

    const currentStepIds = new Set<string>();
    for (const st of hr.steps ?? []) {
      mergedHostSteps[st.stepId] = st;
      currentStepIds.add(st.stepId);
    }

    const effectivePriorIds = [...priorStepIds];
    if (r.reusedPrior && effectivePriorIds.length === 0) {
      for (const [sid, prevRec] of Object.entries(prevHostSteps)) {
        if (!currentStepIds.has(sid) && isFlowStatusPassed(prevRec.status)) {
          mergedHostSteps[sid] = prevRec;
          effectivePriorIds.push(sid);
        }
      }
    }

    stepsByHost[hid] = mergedHostSteps;
    if (effectivePriorIds.length > 0) {
      priorStepsByHost[hid] = Array.from(
        new Set([...(priorStepsByHost[hid] ?? []), ...effectivePriorIds]),
      );
    }
  }

  for (const st of r.aggregate ?? []) {
    if (!stepsByHost.__aggregate__) stepsByHost.__aggregate__ = {};
    stepsByHost.__aggregate__[st.stepId] = st;
  }

  const runHostIds =
    Array.isArray(r.run.hostIds) && r.run.hostIds.length > 0
      ? r.run.hostIds
      : Object.keys(r.hosts ?? {}).length > 0
        ? Object.keys(r.hosts ?? {})
        : fallbackHostIds;

  return {
    ...prev,
    runId: r.run.id,
    status: normalizeFlowStatus(r.run.status),
    summary: sanitizeCommercialFlowText(r.run.summary || r.run.errorMessage || '', locale),
    reusedPrior: Boolean(r.reusedPrior) || Object.keys(priorStepsByHost).length > 0,
    canaryPaused: isFlowStatusPaused(r.run.status),
    hostIds: runHostIds,
    hostStatus,
    priorStepsByHost,
    stepsByHost,
    artifacts: Array.isArray(r.artifacts) && r.artifacts.length > 0 ? r.artifacts : prev.artifacts,
  };
}

export function hydrateRunDetailIntoState(
  det: FlowRunDetailDTO & { artifacts?: Array<Record<string, unknown>> },
  locale: string,
): { state: LiveRunUiState; totalDurMs: number; runningStepId: string } {
  const runStatus = normalizeFlowStatus(det.run.status);
  const stepsByHost: Record<string, Record<string, FlowRunStepRecord>> = {};
  const hostStatus: Record<string, string> = {};
  let totalDurMs = 0;
  let runningStepId = '';
  for (const hid of det.run.hostIds ?? []) hostStatus[hid] = runStatus;
  for (const st of det.steps ?? []) {
    const hid = st.hostId || '__aggregate__';
    if (!stepsByHost[hid]) stepsByHost[hid] = {};
    stepsByHost[hid][st.stepId] = st;
    if (st.durationMs > 0) totalDurMs += st.durationMs;
    const stNorm = normalizeFlowStatus(st.status);
    if (stNorm === 'running') {
      runningStepId = st.stepId;
    }
    if (isFlowStatusFailed(stNorm)) {
      hostStatus[hid] = 'failed';
    } else if (hostStatus[hid] !== 'failed' && isFlowStatusWaitingChoice(stNorm)) {
      hostStatus[hid] = 'waiting_choice';
    } else if (
      hostStatus[hid] !== 'failed' &&
      hostStatus[hid] !== 'waiting_choice' &&
      stNorm === 'running'
    ) {
      hostStatus[hid] = 'running';
    } else if (
      hostStatus[hid] !== 'failed' &&
      hostStatus[hid] !== 'waiting_choice' &&
      hostStatus[hid] !== 'running' &&
      runStatus !== 'running' &&
      isFlowStatusPassed(stNorm)
    ) {
      hostStatus[hid] = 'passed';
    }
  }
  const rawArtifacts = det.artifacts;
  const artifacts = Array.isArray(rawArtifacts)
    ? rawArtifacts.filter((item): item is Record<string, unknown> =>
        Boolean(item && typeof item === 'object' && !Array.isArray(item)),
      )
    : [];
  return {
    totalDurMs,
    runningStepId,
    state: {
      runId: det.run.id,
      status: runStatus,
      summary: sanitizeCommercialFlowText(det.run.summary || det.run.errorMessage || '', locale),
      canaryPaused: isFlowStatusPaused(det.run.status),
      hostIds: det.run.hostIds ?? [],
      hostStatus,
      priorStepsByHost: {},
      stepsByHost,
      logsByStep: {},
      artifacts,
    },
  };
}

export function applyChoiceRequiredToRunUi(
  prev: LiveRunUiState,
  raw: {
    runId?: string;
    slug?: string;
    hostId?: string;
    stepId?: string;
    summary?: string;
    output?: Record<string, unknown> | null;
  },
  activeSlug: string,
): LiveRunUiState {
  const sid = raw.stepId || '03-reconcile-singbox';
  const targetHid = raw.hostId || prev.hostIds[0] || '__aggregate__';
  const existing = prev.stepsByHost[targetHid]?.[sid];
  return {
    ...prev,
    runId: raw.runId || prev.runId,
    status: 'waiting_choice',
    summary: raw.summary || prev.summary,
    hostStatus: { ...prev.hostStatus, [targetHid]: 'waiting_choice' },
    stepsByHost: {
      ...prev.stepsByHost,
      [targetHid]: {
        ...(prev.stepsByHost[targetHid] ?? {}),
        [sid]: {
          runId: raw.runId || prev.runId,
          slug: raw.slug || activeSlug,
          hostId: targetHid,
          stepId: sid,
          stepIndex: existing?.stepIndex ?? 2,
          kind: existing?.kind ?? 'app',
          status: 'waiting_choice',
          summary: raw.summary || existing?.summary || '',
          output: raw.output ?? existing?.output ?? null,
          durationMs: existing?.durationMs ?? 0,
          startedAt: existing?.startedAt ?? '',
        },
      },
    },
  };
}

export function applyStepRecordToRunUi(
  prev: LiveRunUiState,
  rec: FlowRunStepRecord,
): LiveRunUiState {
  const hid = rec.hostId || '__aggregate__';
  const norm = normalizeFlowStatus(rec.status);
  const nextHostStatus = { ...prev.hostStatus };
  let nextRunStatus = prev.status;
  if (norm === 'failed') nextHostStatus[hid] = 'failed';
  else if (norm === 'waiting_choice') {
    nextHostStatus[hid] = 'waiting_choice';
    if (nextRunStatus === 'running' || nextRunStatus === 'idle') nextRunStatus = 'waiting_choice';
  } else if (norm === 'running') nextHostStatus[hid] = 'running';
  else if (
    nextHostStatus[hid] !== 'failed' &&
    nextHostStatus[hid] !== 'waiting_choice' &&
    norm === 'passed'
  ) {
    nextHostStatus[hid] = 'passed';
  }
  return {
    ...prev,
    runId: rec.runId || prev.runId,
    status: nextRunStatus,
    hostStatus: nextHostStatus,
    stepsByHost: {
      ...prev.stepsByHost,
      [hid]: { ...(prev.stepsByHost[hid] ?? {}), [rec.stepId]: rec },
    },
  };
}
