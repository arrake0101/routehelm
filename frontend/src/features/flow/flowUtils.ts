import {
  getHostMergedTagTokens,
  type FlowBinding,
  type FlowBindingSelector,
  type FlowFileEntry,
  type FlowRunStepRecord,
  type FlowSchedule,
  type FlowStep,
  type FlowTemplateMeta,
  type HostRecord,
} from '@/lib/bridge';
import { hasCjk, resolveEffectiveLocale, translate } from '@/lib/i18n';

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
  openDirModal?: boolean;
}

export function isZhLocale(locale: string): boolean {
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
}

export function isHostOnlineStatus(status?: string): boolean {
  const s = (status || '').trim().toLowerCase();
  if (!s) return true;
  return s !== 'offline' && s !== 'error' && s !== 'unreachable' && s !== 'auth_failed';
}

/**
 * Sanitize commercial Chinese copy so raw Go strings never expose Wave 9 banned jargon
 * (`VPS`, `物理网卡`, `金丝雀`, `落盘`, `Schema`, `HostFacts`, `HITL`, `Vault` in zh-CN prose).
 */
export function sanitizeCommercialFlowText(raw: string | undefined, locale: string): string {
  const text = (raw || '').trim();
  if (!text) return '';
  if (!isZhLocale(locale)) return text;
  return text
    .replace(/\bVPS\b/gi, '主机')
    .replace(/物理网卡/g, '本机网卡')
    .replace(/金丝雀/g, '首发单机验收')
    .replace(/落盘/g, '写入磁盘')
    .replace(/\bSchema\b/gi, '结构')
    .replace(/\bHostFacts\b/gi, '主机基础信息')
    .replace(/\bHITL\b/g, '人工确认')
    .replace(/\bVault\b/g, '凭据库');
}

const TEMPLATE_EN_MAP: Record<string, { name: string; description: string }> = {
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

const KNOWN_STEP_EN_MAP: Record<string, { title: string; description: string }> = {
  '01-inspect': {
    title: '1. Remote Inspect & Host Profile',
    description: 'Read-only OS, kernel, arch, CPU/RAM/disk, BBR, DNS, NAT, and public IP check.',
  },
  '02-ip-quality': {
    title: '2. Privacy IP Quality & Unlock Check',
    description: 'Detect IP type, risk score, and OpenAI/Claude/Netflix/Disney+ unlock status.',
  },
  '03-deploy-singbox': {
    title: '3. Deploy sing-box Dual Protocol (VLESS-Reality + AnyTLS)',
    description: 'Multi-file pure sing-box setup; secrets sealed automatically via encrypted store.',
  },
  '04-speedtest': {
    title: '4. Local NIC Speedtest, Node Pool & Offline QR',
    description: 'Run managed local sing-box speedtest bypassing system TUN, register nodes, emit QR.',
  },
  '05-install-probe': {
    title: '5. Install Probe Agent & Verify Heartbeat',
    description: 'Install lightweight cfsm-agent and verify live heartbeat with the Probe Hub.',
  },
  '01-check': {
    title: '1. Connectivity & Environment Check',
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
    name: hasCjk(tpl.name) ? tpl.defaultSlug || tpl.id : tpl.name,
    description: hasCjk(tpl.description) ? `${tpl.stepCount} steps` : tpl.description,
  };
}

export function localizeFlowName(slug: string, rawName: string, locale: string): string {
  const cleanName = (rawName || '').trim() || slug;
  if (isZhLocale(locale)) {
    if (slug === 'vps-5step-onboarding' && /VPS/i.test(cleanName)) {
      return TEMPLATE_ZH_MAP['vps-5step-onboarding'].name;
    }
    return sanitizeCommercialFlowText(cleanName, locale);
  }
  if (hasCjk(cleanName)) {
    const preset = TEMPLATE_EN_MAP[slug];
    if (preset) return preset.name;
    return slug;
  }
  return cleanName;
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
  const title = hasCjk(rawTitle) ? (enPreset?.title ?? step.id) : rawTitle;
  const description = hasCjk(rawDesc)
    ? (enPreset?.description ?? (step.entry || step.uses || ''))
    : rawDesc;
  return { title, description };
}

export function resolveDynamicHosts(
  hosts: HostRecord[],
  selector: FlowBindingSelector | null | undefined,
): HostRecord[] {
  const sel = selector ?? {};
  const onlineOnly = sel.onlineOnly !== false;
  const wantedTags = Array.isArray(sel.tags)
    ? sel.tags.map((t) => t.trim().toLowerCase()).filter(Boolean)
    : [];
  const wantedRegion = typeof sel.region === 'string' ? sel.region.trim().toLowerCase() : '';
  const wantedRole = typeof sel.role === 'string' ? sel.role.trim().toLowerCase() : '';

  return hosts.filter((h) => {
    if (onlineOnly && !isHostOnlineStatus(h.status)) return false;
    if (wantedRole && (h.role || '').trim().toLowerCase() !== wantedRole) return false;
    if (wantedRegion && !(h.region || '').toLowerCase().includes(wantedRegion)) return false;
    if (wantedTags.length > 0) {
      const tokens = new Set(getHostMergedTagTokens(h.tagsJson, h.autoTagsJson));
      if (h.region) tokens.add(h.region.trim().toLowerCase());
      if (h.role) tokens.add(h.role.trim().toLowerCase());
      const matchesAll = wantedTags.every((tag) => tokens.has(tag));
      if (!matchesAll) return false;
    }
    return true;
  });
}

export function resolveBindingHosts(
  hosts: HostRecord[],
  binding: FlowBinding | null | undefined,
): HostRecord[] {
  if (!binding) return hosts.length > 0 ? [hosts[0]] : [];
  if (binding.mode === 'dynamic') {
    return resolveDynamicHosts(hosts, binding.selector);
  }
  const idSet = new Set(Array.isArray(binding.hostIds) ? binding.hostIds : []);
  if (idSet.size === 0) return [];
  const byId = new Map(hosts.map((h) => [h.id, h]));
  const ordered: HostRecord[] = [];
  for (const id of binding.hostIds ?? []) {
    const found = byId.get(id);
    if (found) ordered.push(found);
  }
  return ordered;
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
  const fullEntry = normDir && normEntry && !normEntry.startsWith(`${normDir}/`)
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

  // Sort entry script first, then alphabetical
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

/**
 * Normalize canonical Go Flow v2 run/step statuses (`succeeded`, `waiting_canary`,
 * `degraded`, `needs_rescue`, `canceled`) onto the i18n status key set (`passed`,
 * `paused`, `partial`, `failed`, `canceled`, `aborted`, `running`).
 */
export function normalizeFlowStatus(status?: string): string {
  const s = (status || '').trim().toLowerCase();
  switch (s) {
    case 'succeeded':
    case 'done':
    case 'passed':
      return 'passed';
    case 'waiting_canary':
    case 'paused':
      return 'paused';
    case 'degraded':
    case 'partial':
      return 'partial';
    case 'needs_rescue':
    case 'failed':
      return 'failed';
    case 'canceled':
      return 'canceled';
    case 'aborted':
      return 'aborted';
    case 'running':
      return 'running';
    default:
      return s || 'idle';
  }
}

export function isFlowStatusPassed(status?: string): boolean {
  return normalizeFlowStatus(status) === 'passed';
}

export function isFlowStatusFailed(status?: string): boolean {
  return normalizeFlowStatus(status) === 'failed';
}

export function isFlowStatusPaused(status?: string): boolean {
  return normalizeFlowStatus(status) === 'paused';
}

export function formatStepKindBadge(
  kind: string,
  locale: string,
): { label: string; variant: 'primary' | 'success' | 'agent' | 'warning' | 'neutral' } {
  const key = `flow.step.kind.${kind}`;
  const label = translate(locale, key);
  const finalLabel = label === key ? kind : label;
  switch (kind) {
    case 'script':
      return { label: finalLabel, variant: 'primary' };
    case 'app':
      return { label: finalLabel, variant: 'success' };
    case 'agent':
      return { label: finalLabel, variant: 'agent' };
    case 'local_script':
      return { label: finalLabel, variant: 'warning' };
    default:
      return { label: finalLabel, variant: 'neutral' };
  }
}

export function formatEffectLabel(effect: string, locale: string): string {
  const isZh = isZhLocale(locale);
  switch (effect) {
    case 'host.update_facts':
      return isZh ? '更新主机基础画像' : 'Update host profile';
    case 'host.update_ip_quality':
      return isZh ? '更新 IP 质量与解锁信息' : 'Update IP quality & unlock';
    case 'host.set_tags':
      return isZh ? '刷新主机自动标签' : 'Update host auto-tags';
    case 'node.upsert':
      return isZh ? '写入订阅节点池' : 'Upsert proxy node pool';
    case 'sub.publish':
      return isZh ? '发布订阅配置' : 'Publish subscription';
    case 'probe.verify_heartbeat':
      return isZh ? '核验探针实时心跳' : 'Verify probe heartbeat';
    case 'artifact.emit':
      return isZh ? '输出连接链接与离线二维码' : 'Emit URI & offline QR';
    default:
      return effect;
  }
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
      // ignore restricted clipboard errors
    }
  }
}
