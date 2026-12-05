import type { FlowRunStepRecord, HostRunResult } from './flow-types';
import {
  hasCjk,
  resolveEffectiveLocale,
  stripCjkInMono,
  translateWithFallback,
} from './i18n';

export function isZhLocale(locale: string): boolean {
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
}

export function isAsciiOnly(raw: string): boolean {
  return !/[^\x00-\x7f]/.test(raw);
}

/**
 * Guarantees strict 7-bit ASCII (\x09, \x0a, \x0d, \x20-\x7e) inside `.mono`, `code`, `pre`, and `kbd`.
 * Normalizes common punctuation (`·`, `→`, `←`, `—`, `–`, `…`, curly quotes) before redacting remaining non-ASCII.
 */
export function toStrictAsciiMono(raw: string): string {
  if (!raw) return '';
  const normalized = raw
    .replace(/·/g, '|')
    .replace(/→/g, '->')
    .replace(/←/g, '<-')
    .replace(/…/g, '...')
    .replace(/[•●]/g, '*')
    .replace(/[—–]/g, '-')
    .replace(/[“”「」『』]/g, '"')
    .replace(/[‘’]/g, "'")
    .replace(/[：]/g, ':')
    .replace(/[（]/g, '(')
    .replace(/[）]/g, ')')
    .replace(/[【]/g, '[')
    .replace(/[】]/g, ']');
  const stripped = stripCjkInMono(normalized);
  let out = '';
  for (let i = 0; i < stripped.length; i += 1) {
    const code = stripped.charCodeAt(i);
    if (code === 9 || code === 10 || code === 13 || (code >= 32 && code <= 126)) {
      out += stripped[i];
    } else {
      out += '*';
    }
  }
  return out;
}

export function formatDurationCompact(durationMs?: number | null): string {
  if (!durationMs || !Number.isFinite(durationMs) || durationMs <= 0) return '';
  if (durationMs < 100) return `${Math.round(durationMs)}ms`;
  return `${(durationMs / 1000).toFixed(1)}s`;
}

/**
 * Sanitizes dynamic backend copy so zh-CN & en-US views never surface banned jargon
 * (`VPS` in zh-CN/en-US, `Vault` / `物理网卡` / `金丝雀` / `落盘` / `Schema` / `HostFacts` / `HITL` in zh-CN).
 */
export function sanitizeCommercialFlowText(raw: string | undefined, locale: string): string {
  const text = (raw || '').trim();
  if (!text) return '';
  if (!isZhLocale(locale)) {
    return text
      .replace(/\bVPS\b/gi, 'Host')
      .replace(/\bHostFacts\b/gi, 'Host Profile')
      .replace(/\bHITL\b/g, 'Approval')
      .replace(/\bSchema\b/gi, 'Format');
  }
  return text
    .replace(/\bVPS\b/gi, '主机')
    .replace(/物理网卡/g, '本机网卡')
    .replace(/金丝雀/g, '首发单机验收')
    .replace(/落盘/g, '写入磁盘')
    .replace(/验货/g, '验收')
    .replace(/积木/g, '组件')
    .replace(/热预览/g, '实时预览')
    .replace(/防误杀/g, '安全防护')
    .replace(/硬熔断/g, '强拦截')
    .replace(/红线熔断/g, '安全拦截')
    .replace(/\bSchema\b/gi, '结构')
    .replace(/\bHostFacts\b/gi, '主机基础信息')
    .replace(/\bHITL\b/g, '人工确认')
    .replace(/\bVault\b/g, '本地凭据库');
}

/**
 * Maps canonical Go Flow run/step statuses (`succeeded`, `waiting_choice`, `waiting_canary`,
 * `degraded`, `needs_rescue`, `skipped`, `canceled`, `aborted`, `running`) onto the normalized UI status set.
 */
export function normalizeFlowStatus(status?: string): string {
  const s = (status || '').trim().toLowerCase();
  switch (s) {
    case 'succeeded':
    case 'done':
    case 'passed':
    case 'ok':
    case 'completed':
      return 'passed';
    case 'waiting_choice':
      return 'waiting_choice';
    case 'waiting_canary':
    case 'paused':
      return 'paused';
    case 'degraded':
    case 'partial':
      return 'partial';
    case 'needs_rescue':
    case 'failed':
    case 'error':
      return 'failed';
    case 'skipped':
      return 'skipped';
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

export function isFlowStatusWaitingChoice(status?: string): boolean {
  return normalizeFlowStatus(status) === 'waiting_choice';
}

export function isFlowStatusPaused(status?: string): boolean {
  return normalizeFlowStatus(status) === 'paused';
}

export function isFlowStatusSkipped(status?: string): boolean {
  return normalizeFlowStatus(status) === 'skipped';
}

function asRec(val: unknown): Record<string, unknown> | null {
  return val && typeof val === 'object' && !Array.isArray(val)
    ? (val as Record<string, unknown>)
    : null;
}

function pickStr(rec: Record<string, unknown> | null, ...keys: string[]): string {
  if (!rec) return '';
  for (const k of keys) {
    const v = rec[k];
    if (typeof v === 'string' && v.trim()) return v.trim();
  }
  return '';
}

function pickNum(rec: Record<string, unknown> | null, ...keys: string[]): number | null {
  if (!rec) return null;
  for (const k of keys) {
    const v = rec[k];
    if (typeof v === 'number' && Number.isFinite(v)) return v;
  }
  return null;
}

/**
 * Extracts prior checkpoint step IDs and full records from `HostRunResult.priorSteps`,
 * handling both Go's canonical `FlowRunStepRecord[]` and legacy `string[]` payloads safely.
 */
export function extractPriorStepsInfo(hostResult: HostRunResult | null | undefined): {
  priorStepIds: string[];
  priorStepRecords: FlowRunStepRecord[];
} {
  const raw = (hostResult as unknown as { priorSteps?: unknown[] } | null | undefined)?.priorSteps;
  if (!Array.isArray(raw) || raw.length === 0) {
    return { priorStepIds: [], priorStepRecords: [] };
  }
  const priorStepIds: string[] = [];
  const priorStepRecords: FlowRunStepRecord[] = [];
  for (const entry of raw) {
    if (typeof entry === 'string' && entry.trim()) {
      priorStepIds.push(entry.trim());
    } else {
      const rec = asRec(entry);
      const stepId = pickStr(rec, 'stepId');
      if (rec && stepId) {
        priorStepIds.push(stepId);
        priorStepRecords.push(rec as unknown as FlowRunStepRecord);
      }
    }
  }
  return { priorStepIds, priorStepRecords };
}

export type StepReconcileBadgeKind =
  | 'checkpoint'
  | 'reused_existing'
  | 'reinstalled_backup'
  | 'skipped'
  | 'rolled_back'
  | null;

export function getStepReconcileBadgeKind(
  stepRec: FlowRunStepRecord | null | undefined,
  isPriorCheckpoint: boolean,
): StepReconcileBadgeKind {
  if (isPriorCheckpoint) return 'checkpoint';
  const out = asRec(stepRec?.output);
  const dataObj = asRec(out?.data) ?? out;
  if (out?.rolledBack === true || dataObj?.rolledBack === true) return 'rolled_back';
  const norm = normalizeFlowStatus(stepRec?.status);
  if (norm === 'skipped') return 'skipped';
  const mode = (
    pickStr(out, 'reconcileState', 'mode', 'action') ||
    pickStr(dataObj, 'reconcileState', 'mode', 'action')
  ).toLowerCase();
  if (
    out?.reusedExisting === true ||
    dataObj?.reusedExisting === true ||
    mode === 'reused' ||
    mode === 'reused_existing'
  ) {
    return 'reused_existing';
  }
  if (mode === 'reinstalled_with_backup' || mode === 'reinstalled') {
    return 'reinstalled_backup';
  }
  return null;
}

export function formatProtocolDisplayName(proto: string): string {
  const lower = proto.trim().toLowerCase();
  if (
    lower === 'vless-reality' ||
    lower === 'vless+reality' ||
    lower === 'vless_reality' ||
    lower === 'vless'
  ) {
    return 'VLESS + Reality';
  }
  if (lower === 'anytls-reality' || lower === 'anytls+reality' || lower === 'anytls') {
    return 'AnyTLS + Reality';
  }
  if (lower === 'hysteria2' || lower === 'hy2') {
    return 'Hysteria2';
  }
  if (lower === 'tuic') {
    return 'TUIC';
  }
  if (lower === 'shadowsocks' || lower === 'ss') {
    return 'Shadowsocks';
  }
  if (lower === 'trojan') {
    return 'Trojan';
  }
  if (lower === 'vmess') {
    return 'VMess';
  }
  return proto || 'Proxy';
}

export interface SpeedtestBarRow {
  protocol: string;
  displayName: string;
  port?: number | null;
  singleMbps: number;
  multiMbps: number;
  ttfbMs: number;
  reachable: boolean;
  recommended: boolean;
}

export function extractSpeedtestRows(
  output: Record<string, unknown> | null | undefined,
): SpeedtestBarRow[] {
  const root = asRec(output);
  if (!root) return [];
  const dataObj = asRec(root.data);
  const summaryRec =
    asRec(root.speedtest) ?? asRec(dataObj?.speedtest) ?? dataObj ?? root;
  const rawList = Array.isArray(summaryRec.protocols)
    ? summaryRec.protocols
    : Array.isArray(summaryRec.results)
      ? summaryRec.results
      : Array.isArray(root.protocols)
        ? root.protocols
        : Array.isArray(root.results)
          ? root.results
          : [];
  const recommendedProto = (
    pickStr(summaryRec, 'recommendedProto', 'recommendedPrimary') ||
    pickStr(root, 'recommendedProto', 'recommendedPrimary')
  ).toLowerCase();

  const rows: SpeedtestBarRow[] = [];
  for (const item of rawList) {
    const r = asRec(item);
    if (!r) continue;
    const proto = pickStr(r, 'protocol', 'name', 'type') || 'proxy';
    const port = pickNum(r, 'port', 'listen_port', 'listenPort', 'publicPort');
    const singleMbps =
      pickNum(r, 'singleMbps', 'singleStreamMbps', 'downloadMbps', 'mbps') ?? 0;
    const multiMbps =
      pickNum(r, 'multiMbps', 'concurrentMbps', 'downloadMbps', 'mbps') ?? singleMbps;
    const ttfbMs = pickNum(r, 'ttfbMs', 'rttMs', 'latencyMs') ?? 0;
    const reachable = r.reachable !== false;
    const recommended =
      Boolean(r.recommended) ||
      Boolean(r.best) ||
      (Boolean(recommendedProto) && proto.toLowerCase() === recommendedProto);
    rows.push({
      protocol: proto,
      displayName: formatProtocolDisplayName(proto),
      port,
      singleMbps,
      multiMbps,
      ttfbMs,
      reachable,
      recommended,
    });
  }

  if (rows.length === 0) {
    const dl = pickNum(summaryRec, 'downloadMbps', 'multiMbps', 'concurrentMbps', 'singleMbps');
    const lat = pickNum(summaryRec, 'ttfbMs', 'latencyMs', 'rttMs');
    const prim =
      pickStr(summaryRec, 'recommendedPrimary', 'recommendedProto') ||
      pickStr(root, 'recommendedPrimary', 'recommendedProto');
    if (dl !== null && dl > 0) {
      const port = prim.toLowerCase().includes('anytls')
        ? pickNum(summaryRec, 'anytlsPublicPort', 'anytlsPort')
        : pickNum(summaryRec, 'vlessPublicPort', 'vlessPort');
      rows.push({
        protocol: prim || 'vless-reality',
        displayName: formatProtocolDisplayName(prim || 'vless-reality'),
        port,
        singleMbps: dl,
        multiMbps: dl,
        ttfbMs: lat ?? 0,
        reachable: summaryRec.reachable !== false,
        recommended: true,
      });
    }
  }
  return rows;
}

export interface ChoiceProtocolRow {
  name: string;
  port: string;
  leftMono: string;
  note: string;
}

export function extractChoiceProtocolRows(
  output: Record<string, unknown> | null | undefined,
  locale: string,
): ChoiceProtocolRow[] {
  const root = asRec(output);
  if (!root) return [];
  const dataObj = asRec(root.data) ?? root;
  const probeObj = asRec(dataObj.probe) ?? asRec(root.probe) ?? dataObj;
  const rawList = Array.isArray(probeObj.inbounds)
    ? probeObj.inbounds
    : Array.isArray(dataObj.existingInbounds)
      ? dataObj.existingInbounds
      : Array.isArray(root.existingInbounds)
        ? root.existingInbounds
        : Array.isArray(dataObj.protocols)
          ? dataObj.protocols
          : Array.isArray(root.protocols)
            ? root.protocols
            : [];

  const rows: ChoiceProtocolRow[] = [];
  for (const item of rawList) {
    const r = asRec(item);
    if (!r) continue;
    const rawProto = pickStr(r, 'type', 'protocol', 'name') || 'inbound';
    const portNum = pickNum(r, 'listen_port', 'listenPort', 'port');
    const portStr = portNum !== null ? String(portNum) : pickStr(r, 'port');
    const realityOn =
      r.realityEnabled === true ||
      r.hasRealityPublicKey === true ||
      r.derivedPublicKey === true ||
      rawProto.toLowerCase().includes('reality');
    const lowerProto = rawProto.toLowerCase();
    const name =
      lowerProto === 'vless' && realityOn
        ? 'VLESS + Reality'
        : lowerProto === 'anytls' && realityOn
          ? 'AnyTLS + Reality'
          : formatProtocolDisplayName(rawProto);
    const asciiPort = toStrictAsciiMono(portStr);
    const leftMono = toStrictAsciiMono(asciiPort ? `${name} (:${asciiPort})` : name);

    const explicitNote = pickStr(r, 'note', 'description');
    if (explicitNote) {
      rows.push({
        name,
        port: asciiPort,
        leftMono,
        note: sanitizeCommercialFlowText(explicitNote, locale),
      });
      continue;
    }

    const parts: string[] = [];
    const sni = pickStr(r, 'sni', 'serverName', 'server_name');
    if (sni) parts.push(`SNI ${sni}`);
    const tag = pickStr(r, 'tag');
    if (tag && !sni) parts.push(tag);
    if (r.hasRealityPublicKey === true || r.derivedPublicKey === true || realityOn) {
      parts.push(
        translateWithFallback(
          locale,
          'flow.runbook.choice.publicKeyDerived',
          '已从私钥恢复公钥',
          'Client public key derived',
        ),
      );
    } else if (r.reusable !== false) {
      parts.push(
        translateWithFallback(
          locale,
          'flow.runbook.choice.reusable',
          '凭据可直接复用',
          'Credentials reusable',
        ),
      );
    }

    rows.push({
      name,
      port: asciiPort,
      leftMono,
      note:
        parts.join(' · ') ||
        translateWithFallback(
          locale,
          'flow.runbook.choice.existingInbound',
          '现有入站配置',
          'Existing inbound',
        ),
    });
  }
  return rows;
}

export interface FlowChoiceOption {
  id: 'reuse' | 'reinstall';
  label: string;
  description: string;
}

export function extractChoiceOptions(
  output: Record<string, unknown> | null | undefined,
  locale: string,
): FlowChoiceOption[] {
  const root = asRec(output);
  const dataObj = asRec(root?.data) ?? root;
  const isZh = isZhLocale(locale);
  const out: FlowChoiceOption[] = [];
  const canReuse = dataObj?.canReuseDirectly !== false && root?.canReuseDirectly !== false;

  const rawChoices = Array.isArray(dataObj?.choices)
    ? dataObj.choices
    : Array.isArray(root?.choices)
      ? root.choices
      : [];

  if (rawChoices.length > 0) {
    for (const item of rawChoices) {
      const r = asRec(item);
      if (!r) continue;
      const rawId = pickStr(r, 'id').toLowerCase();
      if (rawId !== 'reuse' && rawId !== 'reinstall') continue;
      if (rawId === 'reuse' && !canReuse) continue;
      const rawLabel = pickStr(r, 'label');
      const rawDesc = pickStr(r, 'description');
      const fallbackLabel =
        rawId === 'reuse'
          ? translateWithFallback(
              locale,
              'agent.runbook.choiceReuseBtn',
              '直接测速现有协议',
              'Benchmark Existing Protocol',
            )
          : translateWithFallback(
              locale,
              'agent.runbook.choiceReinstallBtn',
              '备份并重新部署',
              'Backup & Re-provision',
            );
      const label =
        !isZh && hasCjk(rawLabel)
          ? fallbackLabel
          : sanitizeCommercialFlowText(rawLabel, locale) || fallbackLabel;
      const desc = !isZh && hasCjk(rawDesc) ? '' : sanitizeCommercialFlowText(rawDesc, locale);
      out.push({ id: rawId, label, description: desc });
    }
    if (out.length > 0) return out;
  }

  if (canReuse) {
    out.push({
      id: 'reuse',
      label: translateWithFallback(
        locale,
        'agent.runbook.choiceReuseBtn',
        '直接测速现有协议',
        'Benchmark Existing Protocol',
      ),
      description: translateWithFallback(
        locale,
        'flow.runbook.choice.reuseDesc',
        '不改动远端现有配置，提取现有入站参数直接测速',
        'Keep existing remote config untouched and benchmark active endpoints directly',
      ),
    });
  }
  out.push({
    id: 'reinstall',
    label: translateWithFallback(
      locale,
      'agent.runbook.choiceReinstallBtn',
      '备份并重新部署',
      'Backup & Re-provision',
    ),
    description: translateWithFallback(
      locale,
      'flow.runbook.choice.reinstallDesc',
      '先备份原配置再按标准双协议部署（预检失败自动回滚）',
      'Snapshot existing config first, then deploy clean dual-protocol config with auto-rollback',
    ),
  });
  return out;
}

export interface StructuredKvRow {
  label: string;
  value: string;
  monoValue?: boolean;
}

export function extractStructuredKvRows(
  output: Record<string, unknown> | null | undefined,
  locale: string,
): StructuredKvRow[] {
  const root = asRec(output);
  if (!root) return [];
  const rows: StructuredKvRow[] = [];

  if (Array.isArray(root.rows)) {
    for (const entry of root.rows) {
      if (Array.isArray(entry) && entry.length >= 2) {
        const k = sanitizeCommercialFlowText(String(entry[0] ?? ''), locale);
        const v = sanitizeCommercialFlowText(String(entry[1] ?? ''), locale);
        if (k && v) rows.push({ label: k, value: v });
      }
    }
    if (rows.length > 0) return rows;
  }

  const dataObj = asRec(root.data) ?? root;
  const facts = asRec(dataObj.facts) ?? dataObj;

  const os = sanitizeCommercialFlowText(pickStr(facts, 'os', 'prettyName'), locale);
  const arch = sanitizeCommercialFlowText(pickStr(facts, 'arch'), locale);
  if (os) {
    rows.push({
      label: translateWithFallback(locale, 'flow.runbook.kv.os', '操作系统', 'OS'),
      value: arch && !os.includes(arch) ? `${os} (${arch})` : os,
    });
  }
  const svc = sanitizeCommercialFlowText(pickStr(facts, 'serviceManager', 'initSystem'), locale);
  if (svc) {
    rows.push({
      label: translateWithFallback(locale, 'flow.runbook.kv.initSystem', '服务管理', 'Init System'),
      value: svc,
    });
  }
  const pubIp = sanitizeCommercialFlowText(
    pickStr(facts, 'publicIp', 'publicIpv4', 'publicIPv4', 'publicHost', 'ip'),
    locale,
  );
  if (pubIp) {
    rows.push({
      label: translateWithFallback(
        locale,
        'flow.runbook.kv.publicAddress',
        '公网地址',
        'Public Address',
      ),
      value: pubIp,
      monoValue: isAsciiOnly(pubIp),
    });
  }
  const portRange = sanitizeCommercialFlowText(pickStr(facts, 'portRange'), locale);
  if (portRange) {
    rows.push({
      label: translateWithFallback(locale, 'flow.runbook.kv.portRange', '映射端口段', 'Port Range'),
      value: portRange,
      monoValue: isAsciiOnly(portRange),
    });
  }
  const bbr = sanitizeCommercialFlowText(pickStr(facts, 'bbrStatus', 'congestionControl'), locale);
  if (bbr) {
    rows.push({
      label: translateWithFallback(locale, 'flow.runbook.kv.congestion', '拥塞控制', 'Congestion'),
      value: bbr,
    });
  }

  const ipq = asRec(dataObj.ipQuality) ?? dataObj;
  const asn = sanitizeCommercialFlowText(pickStr(ipq, 'asn', 'isp', 'lineType'), locale);
  if (asn) {
    rows.push({
      label: translateWithFallback(locale, 'flow.runbook.kv.routeAttr', '线路属性', 'ASN / Route'),
      value: asn,
    });
  }
  const fraudScore = pickNum(ipq, 'fraudScore', 'riskScore', 'score');
  if (fraudScore !== null) {
    const riskLbl = sanitizeCommercialFlowText(pickStr(ipq, 'riskLevel'), locale);
    rows.push({
      label: translateWithFallback(locale, 'flow.runbook.kv.fraudScore', '欺诈风险', 'Fraud Score'),
      value: riskLbl ? `${fraudScore} / 100 (${riskLbl})` : `${fraudScore} / 100`,
    });
  }

  const mode = pickStr(dataObj, 'reconcileState', 'mode', 'action');
  if (mode && mode !== 'waiting_choice') {
    const modeLabel =
      mode === 'reused' || mode === 'reused_existing'
        ? translateWithFallback(
            locale,
            'flow.runbook.kv.strategyReused',
            '零改动只读复用现有协议',
            'Reused existing protocol (read-only)',
          )
        : mode === 'reinstalled_with_backup'
          ? translateWithFallback(
              locale,
              'flow.runbook.kv.strategyReinstalled',
              '已备份旧配置并重新部署',
              'Backed up existing config & re-provisioned',
            )
          : sanitizeCommercialFlowText(mode, locale);
    rows.push({
      label: translateWithFallback(locale, 'flow.runbook.kv.strategy', '处理方式', 'Strategy'),
      value: modeLabel,
    });
  }
  const version = sanitizeCommercialFlowText(
    pickStr(dataObj, 'version', 'singBoxVersion', 'existingVersion'),
    locale,
  );
  if (version) {
    rows.push({
      label: translateWithFallback(
        locale,
        'flow.runbook.kv.singBoxVersion',
        'sing-box 版本',
        'sing-box Version',
      ),
      value: version,
      monoValue: isAsciiOnly(version),
    });
  }
  const backupPath = sanitizeCommercialFlowText(
    pickStr(dataObj, 'backupPath', 'snapshotPath', 'configPath'),
    locale,
  );
  if (backupPath) {
    const isSnap = backupPath.includes('snapshot') || Boolean(pickStr(dataObj, 'backupPath', 'snapshotPath'));
    rows.push({
      label: isSnap
        ? translateWithFallback(locale, 'flow.runbook.kv.snapshotPath', '配置快照', 'Snapshot')
        : translateWithFallback(locale, 'flow.runbook.kv.configPath', '配置文件', 'Config Path'),
      value: backupPath,
      monoValue: isAsciiOnly(backupPath),
    });
  }
  const protoSummary = sanitizeCommercialFlowText(pickStr(dataObj, 'protocolSummary'), locale);
  if (protoSummary) {
    rows.push({
      label: translateWithFallback(locale, 'flow.runbook.kv.inbounds', '入站协议', 'Inbounds'),
      value: protoSummary,
    });
  }

  return rows;
}

export interface FailureDiagnosisInfo {
  fixNote: string;
  diffText: string;
  stderrTail: string;
}

function synthesizeEnglishFixByCodeOrStderr(
  fixCode: string,
  stderrLower: string,
  hostFacts: Record<string, unknown> | null,
): string {
  const os = pickStr(hostFacts, 'os', 'distro');
  const svc = pickStr(hostFacts, 'serviceManager', 'initSystem');
  const portRange = pickStr(hostFacts, 'portRange');
  const code = fixCode.trim().toLowerCase();

  if (
    code === 'no_systemd' ||
    stderrLower.includes('systemctl: not found') ||
    stderrLower.includes('system has not been booted with systemd')
  ) {
    const initLbl = svc || 'OpenRC / background process';
    if (portRange) {
      return `Target host (${os || 'Linux'}, init: ${initLbl}, NAT range ${portRange}) has no systemctl. Switch to ${initLbl} service management and allocate ports inside ${portRange} before continuing.`;
    }
    return `Target host (${os || 'Linux'}, init: ${initLbl}) has no systemctl. Adapt service startup to ${initLbl} and resume from this step.`;
  }
  if (
    code === 'port_conflict' ||
    code === 'nat_port_range' ||
    stderrLower.includes('address already in use') ||
    stderrLower.includes('port range') ||
    stderrLower.includes('failed external tcp pre-flight')
  ) {
    return portRange
      ? `Port conflict, NAT range violation (${portRange}), or external TCP pre-flight failure. Allocate free ports within ${portRange} and confirm firewall rules before retrying.`
      : 'Listening port is already in use or failed external reachability pre-flight. Choose a free port and verify firewall / security group rules before retrying.';
  }
  if (
    code === 'network_dns' ||
    stderrLower.includes('could not resolve host') ||
    stderrLower.includes('connection timed out') ||
    stderrLower.includes('curl:') ||
    stderrLower.includes('wget:')
  ) {
    return 'Remote host failed to reach the upstream download endpoint or DNS. Verify /etc/resolv.conf, IPv4/IPv6 connectivity, or increase retry timeouts before retrying.';
  }
  if (
    code === 'ssh_auth' ||
    stderrLower.includes('unable to authenticate') ||
    stderrLower.includes('handshake failed')
  ) {
    return 'SSH authentication or handshake failed. Verify the host username, port, and stored credential in the local Vault before retrying.';
  }
  if (
    code === 'permission_denied' ||
    stderrLower.includes('permission denied') ||
    stderrLower.includes('read-only file system')
  ) {
    return 'Insufficient remote permissions or read-only filesystem. Use root / passwordless sudo or a writable directory before retrying.';
  }
  return '';
}

export function extractFailureDiagnosis(
  stepRec: FlowRunStepRecord | null | undefined,
  locale: string,
): FailureDiagnosisInfo {
  const isZh = isZhLocale(locale);
  const out = asRec(stepRec?.output);
  const dataObj = asRec(out?.data);
  const diag = asRec(out?.diagnostics) ?? asRec(dataObj?.diagnostics);
  const hostFacts = asRec(diag?.hostFacts);
  const stderrTail =
    pickStr(diag, 'stderrTail', 'stderr', 'error') ||
    (stepRec?.logText ? stepRec.logText.trim().split('\n').slice(-4).join('\n') : '');
  const fixCode = pickStr(diag, 'fixCode', 'code');
  const explicitFixEn = pickStr(diag, 'fixNoteEn', 'suggestedFixEn');
  const explicitFix =
    pickStr(diag, 'fixNote', 'suggestedFix', 'suggestion', 'hint') ||
    pickStr(out, 'fixNote', 'suggestedFix');
  const explicitDiff =
    pickStr(diag, 'suggestedDiff', 'diff', 'patch') ||
    pickStr(out, 'suggestedDiff', 'diff', 'patch');

  let fixNote = '';
  if (!isZh) {
    if (explicitFixEn && !hasCjk(explicitFixEn)) {
      fixNote = sanitizeCommercialFlowText(explicitFixEn, locale);
    } else if (explicitFix && !hasCjk(explicitFix)) {
      fixNote = sanitizeCommercialFlowText(explicitFix, locale);
    } else {
      const combinedLower = `${stderrTail} ${stepRec?.summary ?? ''}`.toLowerCase();
      fixNote = synthesizeEnglishFixByCodeOrStderr(fixCode, combinedLower, hostFacts);
    }
  } else if (explicitFix) {
    fixNote = sanitizeCommercialFlowText(explicitFix, locale);
  }

  if (!fixNote) {
    const os = sanitizeCommercialFlowText(pickStr(hostFacts, 'os', 'distro'), locale);
    const svc = sanitizeCommercialFlowText(pickStr(hostFacts, 'serviceManager', 'initSystem'), locale);
    const portRange = pickStr(hostFacts, 'portRange');
    const envBits = [os, svc, portRange ? `NAT ${portRange}` : ''].filter(Boolean).join(' · ');
    const summaryClean = sanitizeCommercialFlowText(stepRec?.summary, locale);
    const summaryUsable = summaryClean && (isZh || !hasCjk(summaryClean));
    if (envBits && (isZh || !hasCjk(envBits))) {
      fixNote = translateWithFallback(
        locale,
        'flow.runbook.diag.withEnv',
        '结合主机环境（{{env}}）与错误输出，可交由 AI 助手生成适配方案并从当前步骤继续执行。',
        'Using collected host environment ({{env}}) and stderr, AI can generate an adapted fix and resume from this step.',
        { env: envBits },
      );
    } else if (summaryUsable) {
      fixNote = translateWithFallback(
        locale,
        'flow.runbook.diag.withSummary',
        '{{summary}}。可交由 AI 助手结合终端输出诊断并生成适配修复，或直接重试此步。',
        '{{summary}}. Hand off to AI to diagnose stderr and adapt this step, or retry directly.',
        { summary: summaryClean },
      );
    } else {
      fixNote = translateWithFallback(
        locale,
        'flow.runbook.diag.generic',
        '步骤执行失败，可交由 AI 助手诊断终端输出并适配修复，或直接重试此步。',
        'Step execution failed. Ask AI to diagnose logs and adapt this step, or retry.',
      );
    }
  }

  let diffText = explicitDiff;
  if (!diffText) {
    const lines: string[] = [];
    if (stepRec?.summary) {
      lines.push(`- error: ${toStrictAsciiMono(stepRec.summary)}`);
    }
    if (stderrTail) {
      for (const ln of stderrTail.split('\n').slice(0, 6)) {
        const clean = toStrictAsciiMono(ln.trim());
        if (clean) lines.push(`! ${clean}`);
      }
    }
    const os = pickStr(hostFacts, 'os', 'distro');
    const svc = pickStr(hostFacts, 'serviceManager', 'initSystem');
    const portRange = pickStr(hostFacts, 'portRange');
    if (os || svc || portRange) {
      lines.push(
        `+ context: ${toStrictAsciiMono(
          [os, svc, portRange ? `ports=${portRange}` : ''].filter(Boolean).join(' | '),
        )}`,
      );
    }
    diffText = lines.join('\n');
  }

  return {
    fixNote,
    diffText: toStrictAsciiMono(diffText),
    stderrTail: toStrictAsciiMono(stderrTail),
  };
}
