import type { PhysicalDirectResult } from '@/lib/bridge';
import { formatHostAddress, formatHostPort } from '@/lib/host-format';
import { translate } from '@/lib/i18n';

export type DirectProbeErrorCode =
  | 'fakeip_blocked'
  | 'timeout'
  | 'connection_refused'
  | 'connection_reset'
  | 'dns_failed'
  | 'no_physical_nic'
  | 'ipv6_unavailable'
  | 'ipv4_unavailable'
  | 'network_unreachable'
  | 'host_unreachable'
  | 'ssh_banner_failed'
  | 'dial_failed';

export interface DirectProbeDiagnosis {
  code: DirectProbeErrorCode;
  severity: 'warning' | 'danger';
  title: string;
  shortHint: string;
  detailHint: string;
  resolvedIp?: string;
  targetSummary?: string;
  rawError?: string;
  tooltipPlain: string;
}

const FAKE_IP_RE = /\b(198\.(?:18|19)\.\d{1,3}\.\d{1,3})\b/;
const KNOWN_CODES = new Set<DirectProbeErrorCode>([
  'fakeip_blocked',
  'timeout',
  'connection_refused',
  'connection_reset',
  'dns_failed',
  'no_physical_nic',
  'ipv6_unavailable',
  'ipv4_unavailable',
  'network_unreachable',
  'host_unreachable',
  'ssh_banner_failed',
  'dial_failed',
]);

/**
 * Classifies a failed PhysicalDirectResult using backend `errorCode` first and gracefully
 * falling back to parsing legacy cached `physicalDirectError` strings (including Clash/mihomo
 * FakeIP 198.18.0.0/15 dial timeouts and English/Chinese Windows Winsock messages).
 */
export function classifyDirectProbeFailureCode(
  direct?: Partial<PhysicalDirectResult>,
): DirectProbeErrorCode {
  const explicit = (direct?.errorCode ?? '').trim().toLowerCase() as DirectProbeErrorCode;
  if (explicit && KNOWN_CODES.has(explicit)) {
    return explicit;
  }

  const raw = (direct?.physicalDirectError ?? '').trim();
  const resolvedIp = (direct?.resolvedIp ?? '').trim();
  const low = raw.toLowerCase();

  if (FAKE_IP_RE.test(resolvedIp) || FAKE_IP_RE.test(raw) || low.includes('fakeip')) {
    return 'fakeip_blocked';
  }
  if (low.includes('ssh banner') || low.includes('banner timeout')) {
    return 'ssh_banner_failed';
  }
  if (
    low.includes('no active physical') ||
    low.includes('virtual/tun') ||
    low.includes('physical interface') ||
    low.includes('cannot assign requested address')
  ) {
    return 'no_physical_nic';
  }
  if (low.includes('ipv6') && (low.includes('no usable') || low.includes('unavailable'))) {
    return 'ipv6_unavailable';
  }
  if (low.includes('ipv4') && (low.includes('no usable') || low.includes('unavailable'))) {
    return 'ipv4_unavailable';
  }
  if (
    low.includes('connection refused') ||
    low.includes('actively refused') ||
    raw.includes('积极拒绝')
  ) {
    return 'connection_refused';
  }
  if (
    low.includes('connection reset') ||
    low.includes('forcibly closed') ||
    raw.includes('强迫关闭')
  ) {
    return 'connection_reset';
  }
  if (
    low.includes('network is unreachable') ||
    low.includes('unreachable network') ||
    raw.includes('无法连接的网络')
  ) {
    return 'network_unreachable';
  }
  if (
    low.includes('no route to host') ||
    low.includes('host is unreachable') ||
    low.includes('host is down') ||
    raw.includes('无法连接的主机')
  ) {
    return 'host_unreachable';
  }
  if (
    low.includes('no such host') ||
    low.includes('server misbehaving') ||
    low.includes('lookup ') ||
    low.includes('dns') ||
    raw.includes('不知道这样的主机')
  ) {
    return 'dns_failed';
  }
  if (
    low.includes('i/o timeout') ||
    low.includes('timed out') ||
    low.includes('deadline exceeded') ||
    raw.includes('没有正确答复') ||
    raw.includes('超时')
  ) {
    return 'timeout';
  }
  return 'dial_failed';
}

export function extractDirectProbeResolvedIp(
  direct?: Partial<PhysicalDirectResult>,
): string | undefined {
  const explicit = (direct?.resolvedIp ?? '').trim();
  if (explicit) return explicit;
  const raw = (direct?.physicalDirectError ?? '').trim();
  const fakeMatch = FAKE_IP_RE.exec(raw);
  if (fakeMatch?.[1]) return fakeMatch[1];
  return undefined;
}

export function buildDirectProbeDiagnosis(
  direct: Partial<PhysicalDirectResult> | undefined,
  options: {
    locale: string;
    hostTarget?: string;
    hostPort?: number;
    sshOnline?: boolean;
  },
): DirectProbeDiagnosis | null {
  if (!direct || direct.physicalDirectReachable) return null;
  const hasFailureSignal = Boolean(
    direct.errorCode || direct.physicalDirectError || direct.probedAt || direct.physicalNicName,
  );
  if (!hasFailureSignal) return null;

  const code = classifyDirectProbeFailureCode(direct);
  const t = (key: string) => translate(options.locale, key);

  const severity: 'warning' | 'danger' =
    code === 'fakeip_blocked' ||
    code === 'no_physical_nic' ||
    code === 'ipv6_unavailable' ||
    code === 'ipv4_unavailable' ||
    code === 'ssh_banner_failed'
      ? 'warning'
      : 'danger';

  const title = t(`host.direct.err.${code}.title`);
  const shortHint =
    code === 'timeout' && options.sshOnline
      ? t('host.direct.err.timeout.shortSshOnline')
      : t(`host.direct.err.${code}.short`);
  const detailHint = t(`host.direct.err.${code}.hint`);

  const rawResolvedIp = extractDirectProbeResolvedIp(direct);
  const resolvedIp = rawResolvedIp ? formatHostAddress(rawResolvedIp) : undefined;
  const targetHost = formatHostAddress(direct.targetHost || options.hostTarget || '');
  const targetPort = direct.targetPort || options.hostPort || 0;
  const portArg = targetPort > 0 ? targetPort : undefined;

  let targetSummary: string | undefined;
  if (targetHost && resolvedIp && resolvedIp.toLowerCase() !== targetHost.toLowerCase()) {
    targetSummary = `${formatHostPort(targetHost, portArg)} -> ${formatHostPort(resolvedIp, portArg)}`;
  } else if (resolvedIp) {
    targetSummary = formatHostPort(resolvedIp, portArg);
  } else if (targetHost) {
    targetSummary = formatHostPort(targetHost, portArg);
  }

  const rawError = (direct.physicalDirectError ?? '').trim() || undefined;
  const tooltipPlain = [title, detailHint, targetSummary, rawError].filter(Boolean).join('\n');

  return {
    code,
    severity,
    title,
    shortHint,
    detailHint,
    resolvedIp,
    targetSummary,
    rawError,
    tooltipPlain,
  };
}
