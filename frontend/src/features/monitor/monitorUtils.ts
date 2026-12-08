import {
  detectRuntimeMode,
  getHostDisplayTags,
  type CFPanelServerDTO,
  type CarrierRttMs,
  type HostFacts,
  type HostRecord,
  type HostTelemetryFrame,
  type ProbeSnapshot,
  type TelemetrySparklinePoint,
} from '@/lib/bridge';
import { DEFAULT_MONTHLY_QUOTA_WARN_PCT } from '@/lib/probe-types';
import type { ProxyNode } from '@/lib/subscription-types';

export type MonitorFilterId = 'all' | 'online' | 'offline' | 'warning' | 'unbound';
export type MonitorSortId =
  | 'status'
  | 'cpu'
  | 'memory'
  | 'disk'
  | 'traffic'
  | 'latency'
  | 'uptime'
  | 'name';
export type MonitorSortDir = 'asc' | 'desc';
export type MonitorSparklineMode = 'cpu' | 'rtt' | 'net';
export type MonitorChartWindow = '15m' | '30m' | 'all';

export interface SeriesStats {
  min: number;
  avg: number;
  max: number;
  p95: number;
}

export interface MonitorRegionGroup {
  regionKey: string;
  regionCode: string;
  label: string;
  items: MonitorItem[];
  onlineCount: number;
}

export interface MonitorItem {
  key: string;
  bound: boolean;
  hostId?: string;
  serverId?: string;
  hostRecord?: HostRecord;
  panelServer?: CFPanelServerDTO;
  telemetry?: HostTelemetryFrame | null;
  nodes: ProxyNode[];
  name: string;
  ip: string;
  region: string;
  regionCode?: string;
  regionLabel?: string;
  provider: string;
  os: string;
  osShort?: string;
  arch: string;
  virt: string;
  isSharedContainer: boolean;
  cpuCores: number;
  agentVersion: string;
  lastReportAt: string;
  online: boolean;
  hasTelemetry: boolean;
  cpuPct: number;
  memPct: number;
  memUsedMb: number;
  memTotalMb: number;
  swapUsedMb?: number;
  diskUsedPct: number;
  diskUsedGb: number;
  diskTotalGb: number;
  netRxBps: number;
  netTxBps: number;
  monthRxBytes: number;
  monthTxBytes: number;
  monthlyQuotaGb: number;
  quotaPct: number;
  quotaWarn: boolean;
  expireDate?: string;
  expireDaysLeft?: number | null;
  highLoad: boolean;
  hasWarning: boolean;
  uptimeSec: number;
  lossPct: number;
  carrierRttMs: CarrierRttMs;
  avgRttMs: number;
  sparkline: TelemetrySparklinePoint[];
  tags: string[];
  searchHaystack: string;
}

export interface MonitorKpiSummary {
  onlineCount: number;
  totalCount: number;
  offlineCount: number;
  warningCount: number;
  unboundCount: number;
  onlineRatioPct: number;
  avgCpuPct: number;
  avgMemPct: number;
  totalCpuCores: number;
  totalMemMb: number;
  totalUsedMemMb: number;
  totalRxBps: number;
  totalTxBps: number;
  totalMonthBytes: number;
  totalQuotaGb: number;
  avgCtMs: number;
  avgCuMs: number;
  avgCmMs: number;
  avgLossPct: number;
}

export function isSafeHttpUrl(raw?: string): boolean {
  return Boolean(raw && /^https?:\/\//i.test(raw.trim()));
}

export async function openExternalUrl(rawUrl: string): Promise<void> {
  const url = rawUrl.trim();
  if (!isSafeHttpUrl(url)) return;
  if (detectRuntimeMode() === 'wails') {
    try {
      const rt = await import('@wailsio/runtime');
      await rt.Browser.OpenURL(url);
      return;
    } catch {
      void 0;
    }
  }
  if (typeof window !== 'undefined') {
    window.open(url, '_blank', 'noopener,noreferrer');
  }
}

const REGION_MATCHERS: Array<{ code: string; pattern: RegExp }> = [
  { code: 'JP', pattern: /\b(jp|japan|tokyo|osaka|nrt|kix|tyo)\b|日本|东京|大阪/i },
  { code: 'SG', pattern: /\b(sg|singapore|sin)\b|新加坡/i },
  { code: 'HK', pattern: /\b(hk|hong\s*kong|hkg)\b|香港/i },
  { code: 'US', pattern: /\b(us|usa|united\s*states|lax|sjc|sea|nyc|ewr|ord|dfw|iad|mia|los\s*angeles|san\s*jose|seattle|new\s*york|dallas|virginia|silicon)\b|美国|洛杉矶|圣何塞|西雅图|纽约/i },
  { code: 'DE', pattern: /\b(de|germany|frankfurt|fra|berlin|munich)\b|德国|法兰克福/i },
  { code: 'GB', pattern: /\b(gb|uk|london|lhr|manchester)\b|英国|伦敦/i },
  { code: 'KR', pattern: /\b(kr|korea|seoul|icn)\b|韩国|首尔/i },
  { code: 'TW', pattern: /\b(tw|taiwan|taipei|tpe)\b|台湾|台北/i },
  { code: 'FR', pattern: /\b(fr|france|paris|cdg)\b|法国|巴黎/i },
  { code: 'NL', pattern: /\b(nl|netherlands|amsterdam|ams)\b|荷兰|阿姆斯特丹/i },
  { code: 'CA', pattern: /\b(ca|canada|toronto|vancouver|yyz|yvr)\b|加拿大/i },
  { code: 'AU', pattern: /\b(au|australia|sydney|melbourne|syd)\b|澳大利亚|悉尼/i },
  { code: 'CN', pattern: /\b(cn|china|shanghai|beijing|shenzhen|guangzhou)\b|中国|上海|北京|深圳|广州/i },
  { code: 'RU', pattern: /\b(ru|russia|moscow)\b|俄罗斯|莫斯科/i },
  { code: 'IN', pattern: /\b(in|india|mumbai|bangalore)\b|印度/i },
];

export function normalizeRegionMeta(
  rawRegion?: string,
  fallbackName?: string,
): { regionCode: string; regionLabel: string } {
  const clean = (rawRegion || '').trim();
  if (/^[a-zA-Z]{2}$/.test(clean)) {
    const code = clean.toUpperCase();
    return { regionCode: code, regionLabel: code };
  }
  const source = clean || (fallbackName || '').trim();
  for (const matcher of REGION_MATCHERS) {
    if (matcher.pattern.test(source)) {
      return {
        regionCode: matcher.code,
        regionLabel: clean || matcher.code,
      };
    }
  }
  if (clean) {
    const asciiPrefix = clean.replace(/[^a-zA-Z0-9]/g, '').slice(0, 3).toUpperCase();
    return { regionCode: asciiPrefix || '', regionLabel: clean };
  }
  return { regionCode: '', regionLabel: '' };
}

export function shortenOsName(rawOs?: string): string {
  const clean = (rawOs || '').trim();
  if (!clean) return '';
  const debian = clean.match(/debian(?:\s+gnu\/linux)?\s*(\d+(?:\.\d+)?)?/i);
  if (debian) return debian[1] ? `Debian ${debian[1]}` : 'Debian';
  const ubuntu = clean.match(/ubuntu\s*(\d+\.\d+)?/i);
  if (ubuntu) return ubuntu[1] ? `Ubuntu ${ubuntu[1]}` : 'Ubuntu';
  const alpine = clean.match(/alpine(?:\s+linux)?\s*v?(\d+\.\d+)?/i);
  if (alpine) return alpine[1] ? `Alpine ${alpine[1]}` : 'Alpine';
  const rocky = clean.match(/rocky(?:\s+linux)?\s*(\d+(?:\.\d+)?)?/i);
  if (rocky) return rocky[1] ? `Rocky ${rocky[1]}` : 'Rocky';
  const alma = clean.match(/alma(?:\s*linux)?\s*(\d+(?:\.\d+)?)?/i);
  if (alma) return alma[1] ? `Alma ${alma[1]}` : 'Alma';
  const centos = clean.match(/centos(?:\s+stream)?\s*(\d+)?/i);
  if (centos) return centos[1] ? `CentOS ${centos[1]}` : 'CentOS';
  const arch = clean.match(/arch\s*linux/i);
  if (arch) return 'Arch';
  const fedora = clean.match(/fedora(?:\s+linux)?\s*(\d+)?/i);
  if (fedora) return fedora[1] ? `Fedora ${fedora[1]}` : 'Fedora';
  const asciiOnly = clean.replace(/[^\x20-\x7e]/g, '').trim();
  return asciiOnly.length > 18 ? `${asciiOnly.slice(0, 17)}…` : asciiOnly || clean;
}

export function computeExpireDaysLeft(expireDate?: string, nowMs = Date.now()): number | null {
  const clean = (expireDate || '').trim();
  if (!clean) return null;
  let parsedMs = NaN;
  if (/^\d{4}-\d{2}-\d{2}$/.test(clean)) {
    parsedMs = Date.parse(`${clean}T23:59:59Z`);
  } else {
    parsedMs = Date.parse(clean);
  }
  if (!Number.isFinite(parsedMs)) return null;
  return Math.ceil((parsedMs - nowMs) / 86_400_000);
}

export function getRttTone(ms: number): 'neutral' | 'success' | 'warning' | 'danger' {
  if (!Number.isFinite(ms) || ms <= 0) return 'neutral';
  if (ms < 80) return 'success';
  if (ms < 180) return 'warning';
  return 'danger';
}

export function formatHardwareSpec(
  cores: number,
  memTotalMb: number,
  diskTotalGb: number,
): string {
  const parts: string[] = [];
  if (cores > 0) parts.push(`${cores}C`);
  if (memTotalMb > 0) {
    parts.push(
      memTotalMb >= 1024
        ? `${Number.isInteger(memTotalMb / 1024) ? memTotalMb / 1024 : (memTotalMb / 1024).toFixed(1)}G`
        : `${Math.round(memTotalMb)}M`,
    );
  }
  if (diskTotalGb > 0) {
    parts.push(`${diskTotalGb >= 10 ? Math.round(diskTotalGb) : diskTotalGb.toFixed(1)}G`);
  }
  return parts.join(' / ');
}

export function formatMemCompact(usedMb: number, totalMb: number): string {
  if (totalMb <= 0) return '--';
  if (totalMb >= 1024) {
    return `${(usedMb / 1024).toFixed(1)}/${(totalMb / 1024).toFixed(totalMb % 1024 === 0 ? 0 : 1)}G`;
  }
  return `${Math.round(usedMb)}/${Math.round(totalMb)}M`;
}

export function formatDiskCompact(usedGb: number, totalGb: number): string {
  if (totalGb <= 0) return '--';
  const usedStr = usedGb >= 10 ? Math.round(usedGb).toString() : usedGb.toFixed(1);
  const totalStr = totalGb >= 10 ? Math.round(totalGb).toString() : totalGb.toFixed(1);
  return `${usedStr}/${totalStr}G`;
}

export function buildSshCommand(item: MonitorItem): string {
  const host = (item.hostRecord?.host || item.ip || '').trim();
  if (!host) return '';
  const user = (item.hostRecord?.username || 'root').trim() || 'root';
  const port = item.hostRecord?.port && item.hostRecord.port !== 22 ? item.hostRecord.port : 22;
  return port !== 22 ? `ssh -p ${port} ${user}@${host}` : `ssh ${user}@${host}`;
}

const parsedHostFactsCache = new WeakMap<HostRecord, Partial<HostFacts>>();

function parseHostFactsSafe(host: HostRecord): Partial<HostFacts> {
  const cached = parsedHostFactsCache.get(host);
  if (cached) return cached;
  let parsed: Partial<HostFacts> = {};
  try {
    if (host.probeJson && host.probeJson !== '{}') {
      const snap = JSON.parse(host.probeJson) as Partial<ProbeSnapshot>;
      if (snap.hostfacts?.os || snap.hostfacts?.cpuCores) {
        parsed = snap.hostfacts;
        parsedHostFactsCache.set(host, parsed);
        return parsed;
      }
      if (snap.facts?.os || snap.facts?.cpuCores) {
        parsed = snap.facts;
        parsedHostFactsCache.set(host, parsed);
        return parsed;
      }
    }
  } catch {
    void 0;
  }
  try {
    if (host.factsJson && host.factsJson !== '{}') {
      parsed = JSON.parse(host.factsJson) as Partial<HostFacts>;
      parsedHostFactsCache.set(host, parsed);
      return parsed;
    }
  } catch {
    void 0;
  }
  parsedHostFactsCache.set(host, parsed);
  return parsed;
}

export interface HostStaticMeta {
  facts: Partial<HostFacts>;
  displayTags: string[];
}

export function buildHostStaticMetaMap(
  hosts: HostRecord[],
  locale: string,
): Map<string, HostStaticMeta> {
  const out = new Map<string, HostStaticMeta>();
  for (const h of hosts) {
    out.set(h.id, {
      facts: parseHostFactsSafe(h),
      displayTags: getHostDisplayTags(h.tagsJson, h.autoTagsJson, locale).map((t) => t.label),
    });
  }
  return out;
}

const BOGUS_MONITOR_KEYS = new Set([
  'stats',
  'regionstats',
  'sysconfig',
  'latestreportupdates',
]);

export function isBogusMonitorKey(id?: string | null): boolean {
  if (!id) return true;
  const trimmed = id.trim().toLowerCase();
  return !trimmed || BOGUS_MONITOR_KEYS.has(trimmed);
}

const SHARED_CONTAINER_RE = /\b(podman|lxc|openvz|vz|docker|container)\b/i;

export function detectSharedContainer(
  rawVirt?: string,
  tags?: string[],
  notes?: string,
  os?: string,
): { virt: string; isSharedContainer: boolean } {
  const cleanVirt = (rawVirt || '').trim();
  if (cleanVirt && SHARED_CONTAINER_RE.test(cleanVirt)) {
    return { virt: cleanVirt.toLowerCase(), isSharedContainer: true };
  }
  const combined = [cleanVirt, ...(tags ?? []), notes || '', os || ''].join(' ');
  const m = combined.match(SHARED_CONTAINER_RE);
  if (m) {
    return { virt: (cleanVirt || m[1]).toLowerCase(), isSharedContainer: true };
  }
  return { virt: cleanVirt, isSharedContainer: false };
}

export function getCpuNetSparklinePoints(
  item: MonitorItem,
  limit = 60,
): TelemetrySparklinePoint[] {
  const filtered = item.sparkline.filter(
    (p) => typeof p.cpuPct === 'number' && Number.isFinite(p.cpuPct),
  );
  if (filtered.length > 0) {
    return filtered.slice(-limit);
  }
  if (
    item.hasTelemetry &&
    (item.online || item.cpuPct > 0 || item.netRxBps > 0 || item.netTxBps > 0)
  ) {
    return [
      {
        ts: item.lastReportAt,
        CT: item.carrierRttMs.CT,
        CU: item.carrierRttMs.CU,
        CM: item.carrierRttMs.CM,
        cpuPct: item.cpuPct,
        rxBps: item.netRxBps,
        txBps: item.netTxBps,
      },
    ];
  }
  return [];
}

export function getNetSparklinePoints(
  item: MonitorItem,
  limit = 60,
): TelemetrySparklinePoint[] {
  const filtered = item.sparkline.filter(
    (p) =>
      (typeof p.rxBps === 'number' && Number.isFinite(p.rxBps)) ||
      (typeof p.txBps === 'number' && Number.isFinite(p.txBps)),
  );
  if (filtered.length > 0) {
    return filtered.slice(-limit);
  }
  if (item.hasTelemetry && (item.online || item.netRxBps > 0 || item.netTxBps > 0)) {
    return [
      {
        ts: item.lastReportAt,
        CT: item.carrierRttMs.CT,
        CU: item.carrierRttMs.CU,
        CM: item.carrierRttMs.CM,
        cpuPct: item.cpuPct,
        rxBps: item.netRxBps,
        txBps: item.netTxBps,
      },
    ];
  }
  return [];
}

export function getRttSparklinePoints(
  item: MonitorItem,
  limit = 60,
): TelemetrySparklinePoint[] {
  const filtered = item.sparkline.filter((p) => p.CT > 0 || p.CU > 0 || p.CM > 0);
  if (filtered.length > 0) {
    return filtered.slice(-limit);
  }
  if (item.carrierRttMs.CT > 0 || item.carrierRttMs.CU > 0 || item.carrierRttMs.CM > 0) {
    return [
      {
        ts: item.lastReportAt,
        CT: item.carrierRttMs.CT,
        CU: item.carrierRttMs.CU,
        CM: item.carrierRttMs.CM,
      },
    ];
  }
  return [];
}

export function filterSparklineByWindow(
  points: TelemetrySparklinePoint[],
  window: MonitorChartWindow,
): TelemetrySparklinePoint[] {
  if (window === 'all' || points.length <= 2) return points;
  const windowMs = window === '15m' ? 15 * 60_000 : 30 * 60_000;
  const latestMs = parseTimestampMs(points[points.length - 1]?.ts);
  if (latestMs > 0) {
    const cutoff = latestMs - windowMs;
    const byTime = points.filter((p) => {
      const t = parseTimestampMs(p.ts);
      return t === 0 || t >= cutoff;
    });
    if (byTime.length >= 2) {
      return byTime;
    }
  }
  const fallbackCount = window === '15m' ? Math.max(4, Math.ceil(points.length * 0.4)) : Math.max(6, Math.ceil(points.length * 0.7));
  return points.slice(-fallbackCount);
}

export function computeSeriesStats(values: number[]): SeriesStats | null {
  const clean = values.filter((v) => Number.isFinite(v) && v >= 0);
  if (clean.length === 0) return null;
  const sorted = [...clean].sort((a, b) => a - b);
  const sum = clean.reduce((acc, v) => acc + v, 0);
  const p95Idx = Math.min(sorted.length - 1, Math.floor((sorted.length - 1) * 0.95));
  return {
    min: sorted[0],
    avg: sum / clean.length,
    max: sorted[sorted.length - 1],
    p95: sorted[p95Idx],
  };
}

export function computeAvgRtt(rtt: CarrierRttMs): number {
  const vals = [rtt.CT, rtt.CU, rtt.CM].filter((v) => Number.isFinite(v) && v > 0);
  if (vals.length === 0) return 0;
  return Math.round(vals.reduce((acc, v) => acc + v, 0) / vals.length);
}

export function buildMonitorFleet(params: {
  hosts: HostRecord[];
  telemetryByHost: Record<string, HostTelemetryFrame>;
  panelServers: CFPanelServerDTO[];
  nodes: ProxyNode[];
  locale: string;
  monthlyQuotaWarnPct?: number;
  staticMetaByHost?: Map<string, HostStaticMeta>;
}): {
  managedItems: MonitorItem[];
  unboundServers: CFPanelServerDTO[];
  unmonitoredHosts: HostRecord[];
  allItems: MonitorItem[];
  kpis: MonitorKpiSummary;
} {
  const {
    hosts,
    telemetryByHost,
    panelServers,
    nodes,
    locale,
    monthlyQuotaWarnPct = DEFAULT_MONTHLY_QUOTA_WARN_PCT,
    staticMetaByHost,
  } = params;
  const warnQuotaThreshold = Math.min(
    100,
    Math.max(50, monthlyQuotaWarnPct || DEFAULT_MONTHLY_QUOTA_WARN_PCT),
  );
  const nowMs = Date.now();

  const validPanelServers = panelServers.filter((srv) => !isBogusMonitorKey(srv.serverId));

  const nodesByHost = new Map<string, ProxyNode[]>();
  for (const n of nodes) {
    if (!n.hostId) continue;
    const arr = nodesByHost.get(n.hostId);
    if (arr) arr.push(n);
    else nodesByHost.set(n.hostId, [n]);
  }

  const panelByHostId = new Map<string, CFPanelServerDTO>();
  const matchedServerIds = new Set<string>();
  for (const srv of validPanelServers) {
    if (srv.boundHostId) {
      panelByHostId.set(srv.boundHostId, srv);
      matchedServerIds.add(srv.serverId);
    }
  }

  for (const h of hosts) {
    if (panelByHostId.has(h.id)) continue;
    const hName = h.name.trim().toLowerCase();
    const hHost = h.host.trim().toLowerCase();
    const found = validPanelServers.find((srv) => {
      if (matchedServerIds.has(srv.serverId)) return false;
      const srvName = (srv.name ?? '').trim().toLowerCase();
      const srvIp = (srv.ip ?? '').trim().toLowerCase();
      return (
        (Boolean(srvName) && Boolean(hName) && srvName === hName) ||
        (Boolean(srvIp) && Boolean(hHost) && srvIp === hHost)
      );
    });
    if (found) {
      panelByHostId.set(h.id, found);
      matchedServerIds.add(found.serverId);
    }
  }

  const managedItems: MonitorItem[] = [];
  const unmonitoredHosts: HostRecord[] = [];

  for (const h of hosts) {
    const tele = !isBogusMonitorKey(h.id) ? (telemetryByHost[h.id] ?? null) : null;
    const srv = panelByHostId.get(h.id);
    const hasTelemetry = Boolean(tele || srv);

    if (!hasTelemetry) {
      unmonitoredHosts.push(h);
      continue;
    }

    const staticMeta = staticMetaByHost?.get(h.id);
    const facts = staticMeta ? staticMeta.facts : parseHostFactsSafe(h);
    const hostNodes = nodesByHost.get(h.id) ?? [];
    const online = tele ? Boolean(tele.online) : Boolean(srv?.online);

    const cpuPct = tele
      ? tele.cpuPct
      : srv
        ? srv.cpuPct
        : typeof facts.cpuUsagePct === 'number'
          ? facts.cpuUsagePct
          : 0;
    const memUsedMb = tele
      ? tele.memUsedMb
      : srv
        ? srv.memUsedMb
        : facts.ramUsedMb || 0;
    const memTotalMb = tele
      ? tele.memTotalMb
      : srv
        ? srv.memTotalMb
        : facts.ramTotalMb || 0;
    const memPct =
      memTotalMb > 0
        ? Math.min(100, (memUsedMb / memTotalMb) * 100)
        : srv
          ? srv.memPct
          : 0;
    const swapUsedMb = tele ? tele.swapUsedMb : 0;

    const diskUsedGb = srv?.diskUsedGb ?? facts.diskUsedGb ?? 0;
    const diskTotalGb = srv?.diskTotalGb ?? facts.diskTotalGb ?? 0;
    const diskUsedPct = tele
      ? tele.diskUsedPct
      : srv
        ? srv.diskUsedPct
        : diskTotalGb > 0
          ? Math.min(100, (diskUsedGb / diskTotalGb) * 100)
          : 0;

    const netRxBps = tele ? tele.netRxBps : srv ? srv.netInSpeed : 0;
    const netTxBps = tele ? tele.netTxBps : srv ? srv.netOutSpeed : 0;
    const monthRxBytes =
      tele && tele.monthRxBytes > 0
        ? tele.monthRxBytes
        : srv && typeof srv.monthRxBytes === 'number' && srv.monthRxBytes > 0
          ? srv.monthRxBytes
          : (tele?.monthRxBytes ?? srv?.monthRxBytes ?? 0);
    const monthTxBytes =
      tele && tele.monthTxBytes > 0
        ? tele.monthTxBytes
        : srv && typeof srv.monthTxBytes === 'number' && srv.monthTxBytes > 0
          ? srv.monthTxBytes
          : (tele?.monthTxBytes ?? srv?.monthTxBytes ?? 0);
    const monthlyQuotaGb = h.monthlyBwGb || facts.monthlyBwGb || 0;
    const totalMonthBytes = Math.max(0, monthRxBytes + monthTxBytes);
    const monthGb =
      totalMonthBytes > 0
        ? totalMonthBytes / (1024 * 1024 * 1024)
        : h.usedBwGb || facts.usedBwGb || 0;
    const quotaPct = monthlyQuotaGb > 0 ? Math.round((monthGb / monthlyQuotaGb) * 100) : 0;
    const quotaWarn = monthlyQuotaGb > 0 && quotaPct >= warnQuotaThreshold;

    const teleRtt = tele?.carrierRttMs;
    const srvRtt = srv?.carrierRttMs;
    const carrierRttMs: CarrierRttMs = {
      CT:
        teleRtt && teleRtt.CT > 0
          ? teleRtt.CT
          : srvRtt && srvRtt.CT > 0
            ? srvRtt.CT
            : h.lastRttMs > 0
              ? h.lastRttMs
              : 0,
      CU:
        teleRtt && teleRtt.CU > 0
          ? teleRtt.CU
          : srvRtt && srvRtt.CU > 0
            ? srvRtt.CU
            : 0,
      CM:
        teleRtt && teleRtt.CM > 0
          ? teleRtt.CM
          : srvRtt && srvRtt.CM > 0
            ? srvRtt.CM
            : 0,
    };
    const avgRttMs = computeAvgRtt(carrierRttMs);
    const lossPct =
      tele && tele.lossPct > 0
        ? tele.lossPct
        : srv && typeof srv.lossPct === 'number' && srv.lossPct > 0
          ? srv.lossPct
          : (tele?.lossPct ?? srv?.lossPct ?? 0);
    const uptimeSec =
      tele && tele.uptimeSec > 0
        ? tele.uptimeSec
        : srv && typeof srv.uptimeSec === 'number' && srv.uptimeSec > 0
          ? srv.uptimeSec
          : (tele?.uptimeSec ?? srv?.uptimeSec ?? 0);

    const displayTags = staticMeta
      ? staticMeta.displayTags
      : getHostDisplayTags(h.tagsJson, h.autoTagsJson, locale).map((t) => t.label);
    const extraSrvTags = (srv?.tags ?? []).filter(
      (tag) => tag && !tag.startsWith('cfsm:') && !displayTags.includes(tag),
    );
    const tags = Array.from(new Set([...displayTags, ...extraSrvTags]));

    const os = srv?.os || facts.os || '';
    const arch = srv?.arch || facts.arch || '';
    const { virt, isSharedContainer } = detectSharedContainer(facts.virt, tags, h.notes, os);

    const highLoad =
      online &&
      ((!isSharedContainer && cpuPct >= 85) ||
        memPct >= 88 ||
        diskUsedPct >= 90 ||
        lossPct >= 5);
    const hasWarning = !online || quotaWarn || highLoad;

    const region = h.region || srv?.region || '';
    const { regionCode, regionLabel } = normalizeRegionMeta(region, h.name);
    const provider = h.provider || srv?.provider || '';
    const ip = h.host || srv?.ip || '';
    const cpuCores = srv?.cpuCores || facts.cpuCores || 0;
    const agentVersion = tele?.agentVersion || srv?.agentVersion || '';
    const lastReportAt = pickLatestIso(tele?.reportedAt, srv?.lastUpdated) || h.updatedAt || '';
    const expireDate = (h.expireDate || '').trim();
    const expireDaysLeft = computeExpireDaysLeft(expireDate, nowMs);

    const sparkline: TelemetrySparklinePoint[] =
      tele?.sparkline && tele.sparkline.length > 0
        ? tele.sparkline
        : online || cpuPct > 0 || netRxBps > 0 || netTxBps > 0 || avgRttMs > 0
          ? [
              {
                ts: lastReportAt,
                CT: carrierRttMs.CT,
                CU: carrierRttMs.CU,
                CM: carrierRttMs.CM,
                cpuPct,
                rxBps: netRxBps,
                txBps: netTxBps,
              },
            ]
          : [];
    const searchHaystack = [
      h.name,
      ip,
      region,
      regionCode,
      provider,
      os,
      arch,
      virt,
      ...tags,
    ]
      .join(' ')
      .toLowerCase();

    managedItems.push({
      key: `host:${h.id}`,
      bound: true,
      hostId: h.id,
      serverId: srv?.serverId,
      hostRecord: h,
      panelServer: srv,
      telemetry: tele,
      nodes: hostNodes,
      name: h.name,
      ip,
      region,
      regionCode,
      regionLabel,
      provider,
      os,
      osShort: shortenOsName(os),
      arch,
      virt,
      isSharedContainer,
      cpuCores,
      agentVersion,
      lastReportAt,
      online,
      hasTelemetry: true,
      cpuPct,
      memPct,
      memUsedMb,
      memTotalMb,
      swapUsedMb,
      diskUsedPct,
      diskUsedGb,
      diskTotalGb,
      netRxBps,
      netTxBps,
      monthRxBytes,
      monthTxBytes,
      monthlyQuotaGb,
      quotaPct,
      quotaWarn,
      expireDate,
      expireDaysLeft,
      highLoad,
      hasWarning,
      uptimeSec,
      lossPct,
      carrierRttMs,
      avgRttMs,
      sparkline,
      tags,
      searchHaystack,
    });
  }

  const unboundServers = validPanelServers.filter((srv) => !matchedServerIds.has(srv.serverId));

  const unboundItems: MonitorItem[] = unboundServers.map((srv) => {
    const srvTele = !isBogusMonitorKey(srv.serverId)
      ? (telemetryByHost[srv.serverId] ?? null)
      : null;
    const online = srvTele ? Boolean(srvTele.online) : Boolean(srv.online);
    const carrierRttMs: CarrierRttMs = srvTele?.carrierRttMs ??
      srv.carrierRttMs ?? { CT: 0, CU: 0, CM: 0 };
    const avgRttMs = computeAvgRtt(carrierRttMs);
    const lossPct = srvTele && srvTele.lossPct > 0 ? srvTele.lossPct : (srv.lossPct ?? 0);
    const cpuPct = srvTele ? srvTele.cpuPct : srv.cpuPct;
    const memUsedMb = srvTele ? srvTele.memUsedMb : srv.memUsedMb;
    const memTotalMb = srvTele ? srvTele.memTotalMb : srv.memTotalMb;
    const memPct =
      memTotalMb > 0 ? Math.min(100, (memUsedMb / memTotalMb) * 100) : srv.memPct;
    const swapUsedMb = srvTele ? srvTele.swapUsedMb : 0;
    const diskUsedPct = srvTele ? srvTele.diskUsedPct : srv.diskUsedPct;
    const netRxBps = srvTele ? srvTele.netRxBps : srv.netInSpeed;
    const netTxBps = srvTele ? srvTele.netTxBps : srv.netOutSpeed;
    const lastReportAt = pickLatestIso(srvTele?.reportedAt, srv.lastUpdated);
    const tags = (srv.tags ?? []).filter((tag) => tag && !tag.startsWith('cfsm:'));
    const name = srv.name || srv.serverId;
    const ip = srv.ip || '';
    const region = srv.region || '';
    const { regionCode, regionLabel } = normalizeRegionMeta(region, name);
    const provider = srv.provider || '';
    const os = srv.os || '';
    const arch = srv.arch || '';
    const { virt, isSharedContainer } = detectSharedContainer('', tags, '', os);
    const highLoad =
      online &&
      ((!isSharedContainer && cpuPct >= 85) ||
        memPct >= 88 ||
        diskUsedPct >= 90 ||
        lossPct >= 5);
    const sparkline: TelemetrySparklinePoint[] =
      srvTele?.sparkline && srvTele.sparkline.length > 0
        ? srvTele.sparkline
        : online || cpuPct > 0 || netRxBps > 0 || netTxBps > 0 || avgRttMs > 0
          ? [
              {
                ts: lastReportAt,
                CT: carrierRttMs.CT,
                CU: carrierRttMs.CU,
                CM: carrierRttMs.CM,
                cpuPct,
                rxBps: netRxBps,
                txBps: netTxBps,
              },
            ]
          : [];

    return {
      key: `server:${srv.serverId}`,
      bound: false,
      serverId: srv.serverId,
      panelServer: srv,
      telemetry: srvTele,
      nodes: [],
      name,
      ip,
      region,
      regionCode,
      regionLabel,
      provider,
      os,
      osShort: shortenOsName(os),
      arch,
      virt,
      isSharedContainer,
      cpuCores: srv.cpuCores || 0,
      agentVersion: srvTele?.agentVersion || srv.agentVersion || '',
      lastReportAt,
      online,
      hasTelemetry: true,
      cpuPct,
      memPct,
      memUsedMb,
      memTotalMb,
      swapUsedMb,
      diskUsedPct,
      diskUsedGb: srv.diskUsedGb ?? 0,
      diskTotalGb: srv.diskTotalGb ?? 0,
      netRxBps,
      netTxBps,
      monthRxBytes:
        srvTele && srvTele.monthRxBytes > 0 ? srvTele.monthRxBytes : (srv.monthRxBytes ?? 0),
      monthTxBytes:
        srvTele && srvTele.monthTxBytes > 0 ? srvTele.monthTxBytes : (srv.monthTxBytes ?? 0),
      monthlyQuotaGb: 0,
      quotaPct: 0,
      quotaWarn: false,
      expireDate: '',
      expireDaysLeft: null,
      highLoad,
      hasWarning: !online || highLoad,
      uptimeSec: srvTele && srvTele.uptimeSec > 0 ? srvTele.uptimeSec : (srv.uptimeSec ?? 0),
      lossPct,
      carrierRttMs,
      avgRttMs,
      sparkline,
      tags,
      searchHaystack: [name, srv.serverId, ip, region, regionCode, provider, os, arch, ...tags]
        .join(' ')
        .toLowerCase(),
    };
  });

  const consumedTelemetryIds = new Set<string>();
  for (const item of managedItems) {
    if (item.hostId) consumedTelemetryIds.add(item.hostId);
    if (item.serverId) consumedTelemetryIds.add(item.serverId);
  }
  for (const srv of unboundServers) {
    if (srv.serverId) consumedTelemetryIds.add(srv.serverId);
    if (srv.boundHostId) consumedTelemetryIds.add(srv.boundHostId);
  }

  const telemetryOnlyItems: MonitorItem[] = [];
  for (const [hostId, tele] of Object.entries(telemetryByHost)) {
    if (!tele || isBogusMonitorKey(hostId) || consumedTelemetryIds.has(hostId)) continue;
    const carrierRttMs: CarrierRttMs = tele.carrierRttMs ?? { CT: 0, CU: 0, CM: 0 };
    const avgRttMs = computeAvgRtt(carrierRttMs);
    const memPct =
      tele.memTotalMb > 0 ? Math.min(100, (tele.memUsedMb / tele.memTotalMb) * 100) : 0;
    const online = Boolean(tele.online);
    const highLoad =
      online &&
      (tele.cpuPct >= 85 || memPct >= 88 || tele.diskUsedPct >= 90 || tele.lossPct >= 5);
    const { regionCode, regionLabel } = normalizeRegionMeta('', hostId);
    const sparkline: TelemetrySparklinePoint[] =
      tele.sparkline && tele.sparkline.length > 0
        ? tele.sparkline
        : online || tele.cpuPct > 0 || tele.netRxBps > 0 || tele.netTxBps > 0 || avgRttMs > 0
          ? [
              {
                ts: tele.reportedAt || '',
                CT: carrierRttMs.CT,
                CU: carrierRttMs.CU,
                CM: carrierRttMs.CM,
                cpuPct: tele.cpuPct,
                rxBps: tele.netRxBps,
                txBps: tele.netTxBps,
              },
            ]
          : [];
    telemetryOnlyItems.push({
      key: `server:${hostId}`,
      bound: false,
      serverId: hostId,
      telemetry: tele,
      nodes: [],
      name: hostId,
      ip: '',
      region: '',
      regionCode,
      regionLabel,
      provider: '',
      os: '',
      osShort: '',
      arch: '',
      virt: '',
      isSharedContainer: false,
      cpuCores: 0,
      agentVersion: tele.agentVersion || '',
      lastReportAt: tele.reportedAt || '',
      online,
      hasTelemetry: true,
      cpuPct: tele.cpuPct,
      memPct,
      memUsedMb: tele.memUsedMb,
      memTotalMb: tele.memTotalMb,
      swapUsedMb: tele.swapUsedMb ?? 0,
      diskUsedPct: tele.diskUsedPct,
      diskUsedGb: 0,
      diskTotalGb: 0,
      netRxBps: tele.netRxBps,
      netTxBps: tele.netTxBps,
      monthRxBytes: tele.monthRxBytes ?? 0,
      monthTxBytes: tele.monthTxBytes ?? 0,
      monthlyQuotaGb: 0,
      quotaPct: 0,
      quotaWarn: false,
      expireDate: '',
      expireDaysLeft: null,
      highLoad,
      hasWarning: !online || highLoad,
      uptimeSec: tele.uptimeSec ?? 0,
      lossPct: tele.lossPct ?? 0,
      carrierRttMs,
      avgRttMs,
      sparkline,
      tags: [],
      searchHaystack: `${hostId} ${regionCode}`.toLowerCase(),
    });
  }

  const allItems = [...managedItems, ...unboundItems, ...telemetryOnlyItems];

  const onlineItems = allItems.filter((it) => it.online);
  const offlineCount = allItems.filter((it) => !it.online).length;
  const warningCount = allItems.filter((it) => it.hasWarning).length;
  const onlineRatioPct =
    allItems.length > 0 ? Math.round((onlineItems.length / allItems.length) * 100) : 0;

  const avgCpuPct =
    onlineItems.length > 0
      ? onlineItems.reduce((acc, it) => acc + it.cpuPct, 0) / onlineItems.length
      : 0;
  const avgMemPct =
    onlineItems.length > 0
      ? onlineItems.reduce((acc, it) => acc + it.memPct, 0) / onlineItems.length
      : 0;
  const totalCpuCores = onlineItems.reduce((acc, it) => acc + Math.max(0, it.cpuCores), 0);
  const totalMemMb = onlineItems.reduce((acc, it) => acc + Math.max(0, it.memTotalMb), 0);
  const totalUsedMemMb = onlineItems.reduce((acc, it) => acc + Math.max(0, it.memUsedMb), 0);
  const totalRxBps = onlineItems.reduce((acc, it) => acc + it.netRxBps, 0);
  const totalTxBps = onlineItems.reduce((acc, it) => acc + it.netTxBps, 0);
  const totalMonthBytes = allItems.reduce((acc, it) => acc + it.monthRxBytes + it.monthTxBytes, 0);
  const totalQuotaGb = managedItems.reduce((acc, it) => acc + it.monthlyQuotaGb, 0);

  const avgCarrier = (key: 'CT' | 'CU' | 'CM'): number => {
    const vals = onlineItems.map((it) => it.carrierRttMs[key]).filter((v) => v > 0);
    if (vals.length === 0) return 0;
    return Math.round(vals.reduce((acc, v) => acc + v, 0) / vals.length);
  };
  const avgLossPct =
    onlineItems.length > 0
      ? onlineItems.reduce((acc, it) => acc + it.lossPct, 0) / onlineItems.length
      : 0;

  return {
    managedItems,
    unboundServers,
    unmonitoredHosts,
    allItems,
    kpis: {
      onlineCount: onlineItems.length,
      totalCount: allItems.length,
      offlineCount,
      warningCount,
      unboundCount: unboundServers.length,
      onlineRatioPct,
      avgCpuPct,
      avgMemPct,
      totalCpuCores,
      totalMemMb,
      totalUsedMemMb,
      totalRxBps,
      totalTxBps,
      totalMonthBytes,
      totalQuotaGb,
      avgCtMs: avgCarrier('CT'),
      avgCuMs: avgCarrier('CU'),
      avgCmMs: avgCarrier('CM'),
      avgLossPct,
    },
  };
}

export function defaultSortDirFor(sortBy: MonitorSortId): MonitorSortDir {
  if (sortBy === 'status' || sortBy === 'latency' || sortBy === 'name') {
    return 'asc';
  }
  return 'desc';
}

export function sortMonitorItems(
  items: MonitorItem[],
  sortBy: MonitorSortId,
  sortDir?: MonitorSortDir,
): MonitorItem[] {
  const effectiveDir = sortDir ?? defaultSortDirFor(sortBy);
  const sign = effectiveDir === 'asc' ? 1 : -1;
  const copy = [...items];
  copy.sort((a, b) => {
    switch (sortBy) {
      case 'cpu':
        return (a.cpuPct - b.cpuPct) * sign || a.name.localeCompare(b.name);
      case 'memory':
        return (a.memPct - b.memPct) * sign || a.name.localeCompare(b.name);
      case 'disk':
        return (a.diskUsedPct - b.diskUsedPct) * sign || a.name.localeCompare(b.name);
      case 'traffic':
        return (
          (a.netRxBps + a.netTxBps - (b.netRxBps + b.netTxBps)) * sign ||
          a.name.localeCompare(b.name)
        );
      case 'uptime':
        return (a.uptimeSec - b.uptimeSec) * sign || a.name.localeCompare(b.name);
      case 'latency': {
        const ra = a.avgRttMs > 0 ? a.avgRttMs : 99999;
        const rb = b.avgRttMs > 0 ? b.avgRttMs : 99999;
        if (ra === 99999 && rb === 99999) return a.name.localeCompare(b.name);
        if (ra === 99999) return 1;
        if (rb === 99999) return -1;
        return (ra - rb) * sign || a.name.localeCompare(b.name);
      }
      case 'name':
        return a.name.localeCompare(b.name) * sign;
      case 'status':
      default: {
        const rank = (it: MonitorItem) => {
          if (!it.online && it.bound) return 0;
          if (it.online && it.hasWarning) return 1;
          if (it.online && it.bound) return 2;
          if (!it.bound && it.online) return 3;
          return 4;
        };
        return (rank(a) - rank(b)) * sign || a.name.localeCompare(b.name);
      }
    }
  });
  return copy;
}

const ISO_REGION_NAMES: Record<string, { zh: string; en: string }> = {
  JP: { zh: '日本', en: 'Japan' },
  SG: { zh: '新加坡', en: 'Singapore' },
  HK: { zh: '中国香港', en: 'Hong Kong' },
  TW: { zh: '中国台湾', en: 'Taiwan' },
  KR: { zh: '韩国', en: 'South Korea' },
  US: { zh: '美国', en: 'United States' },
  CA: { zh: '加拿大', en: 'Canada' },
  GB: { zh: '英国', en: 'United Kingdom' },
  DE: { zh: '德国', en: 'Germany' },
  NL: { zh: '荷兰', en: 'Netherlands' },
  FR: { zh: '法国', en: 'France' },
  RU: { zh: '俄罗斯', en: 'Russia' },
  AU: { zh: '澳大利亚', en: 'Australia' },
  IN: { zh: '印度', en: 'India' },
  CN: { zh: '中国大陆', en: 'China' },
  MY: { zh: '马来西亚', en: 'Malaysia' },
  TH: { zh: '泰国', en: 'Thailand' },
  VN: { zh: '越南', en: 'Vietnam' },
  ID: { zh: '印度尼西亚', en: 'Indonesia' },
  PH: { zh: '菲律宾', en: 'Philippines' },
  TR: { zh: '土耳其', en: 'Turkey' },
  BR: { zh: '巴西', en: 'Brazil' },
  SE: { zh: '瑞典', en: 'Sweden' },
  FI: { zh: '芬兰', en: 'Finland' },
  PL: { zh: '波兰', en: 'Poland' },
  CH: { zh: '瑞士', en: 'Switzerland' },
  IE: { zh: '爱尔兰', en: 'Ireland' },
  IT: { zh: '意大利', en: 'Italy' },
  ES: { zh: '西班牙', en: 'Spain' },
  AE: { zh: '阿联酋', en: 'UAE' },
  ZA: { zh: '南非', en: 'South Africa' },
};

export function resolveCanonicalRegionLabel(
  regionCode: string,
  fallbackLabel: string,
  locale = 'en-US',
): string {
  const iso = (regionCode || '').trim().toUpperCase();
  const entry = ISO_REGION_NAMES[iso];
  if (entry) {
    return locale.toLowerCase().startsWith('zh') ? entry.zh : entry.en;
  }
  return fallbackLabel || iso;
}

export function groupMonitorItemsByRegion(
  items: MonitorItem[],
  unknownLabel = 'Other',
  locale = 'en-US',
): MonitorRegionGroup[] {
  const map = new Map<string, MonitorRegionGroup>();
  for (const item of items) {
    const code = (item.regionCode || '').trim().toUpperCase();
    const key = code || item.regionLabel || '__other__';
    const label = code
      ? resolveCanonicalRegionLabel(code, item.regionLabel || code, locale)
      : item.regionLabel || unknownLabel;
    const existing = map.get(key);
    if (existing) {
      existing.items.push(item);
      if (item.online) existing.onlineCount += 1;
    } else {
      map.set(key, {
        regionKey: key,
        regionCode: code,
        label,
        items: [item],
        onlineCount: item.online ? 1 : 0,
      });
    }
  }
  return Array.from(map.values()).sort((a, b) => {
    if (a.regionKey === '__other__') return 1;
    if (b.regionKey === '__other__') return -1;
    return b.items.length - a.items.length || a.label.localeCompare(b.label);
  });
}

export function formatBytesCompact(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

export function formatMemSpec(usedMb: number, totalMb: number): string {
  if (totalMb <= 0) return '--';
  if (totalMb >= 2048) {
    return `${(usedMb / 1024).toFixed(1)} / ${(totalMb / 1024).toFixed(1)} GB`;
  }
  return `${Math.round(usedMb)} / ${Math.round(totalMb)} MB`;
}

export function formatDiskSpec(usedGb: number, totalGb: number, pct: number): string {
  if (totalGb > 0) {
    return `${usedGb.toFixed(1)} / ${totalGb.toFixed(0)} GB (${Math.round(pct)}%)`;
  }
  return pct > 0 ? `${Math.round(pct)}%` : '--';
}

export function parseTimestampMs(raw?: string): number {
  if (!raw) return 0;
  const trimmed = raw.trim();
  if (!trimmed) return 0;
  if (/^\d{10,13}$/.test(trimmed)) {
    const num = Number(trimmed);
    return trimmed.length <= 10 ? num * 1000 : num;
  }
  const parsed = Date.parse(trimmed);
  return Number.isFinite(parsed) ? parsed : 0;
}

export function pickLatestIso(a?: string, b?: string): string {
  const ta = parseTimestampMs(a);
  const tb = parseTimestampMs(b);
  if (ta > 0 && tb > 0) return tb > ta ? (b || '') : (a || '');
  if (ta > 0) return a || '';
  if (tb > 0) return b || '';
  return a || b || '';
}

export function isWsFallbackError(lastError?: string): boolean {
  if (!lastError) return false;
  return /503|websocket|durable|do\s+not\s+bound|\bdo\b/i.test(lastError);
}

export function formatShortTime(iso?: string): string {
  if (!iso) return '--';
  const ms = parseTimestampMs(iso);
  if (ms > 0) {
    const d = new Date(ms);
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    const ss = String(d.getSeconds()).padStart(2, '0');
    return `${hh}:${mm}:${ss}`;
  }
  const clean = iso.replace('T', ' ');
  return clean.length >= 19 ? clean.slice(11, 19) : clean;
}

export function formatAsciiBar(pct: number, width = 10): string {
  const clamped = Math.max(0, Math.min(100, Number.isFinite(pct) ? pct : 0));
  const filled = Math.round((clamped / 100) * width);
  return `[${'#'.repeat(filled)}${'-'.repeat(Math.max(0, width - filled))}]`;
}

export function buildSvgCoords(
  values: number[],
  width: number,
  height: number,
  maxVal: number,
  padX = 2,
  padY = 3,
): Array<{ x: number; y: number }> {
  if (values.length === 0) return [];
  const safeMax = Math.max(1, maxVal);
  const innerW = Math.max(1, width - padX * 2);
  const innerH = Math.max(1, height - padY * 2);
  if (values.length === 1) {
    const v = Number.isFinite(values[0]) ? values[0] : 0;
    const y = padY + innerH - (Math.max(0, Math.min(safeMax, v)) / safeMax) * innerH;
    return [
      { x: padX, y },
      { x: width - padX, y },
    ];
  }
  return values.map((raw, idx) => {
    const v = Number.isFinite(raw) ? raw : 0;
    const x = padX + (idx / (values.length - 1)) * innerW;
    const y = padY + innerH - (Math.max(0, Math.min(safeMax, v)) / safeMax) * innerH;
    return { x, y };
  });
}

export function buildSvgLinePath(
  values: number[],
  width: number,
  height: number,
  maxVal: number,
  padX = 2,
  padY = 3,
): string {
  if (values.length === 0) return '';
  const pts = buildSvgCoords(values, width, height, maxVal, padX, padY);
  if (pts.length === 0) return '';
  if (pts.length === 2) {
    return `M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)} L ${pts[1].x.toFixed(1)} ${pts[1].y.toFixed(1)}`;
  }

  const minY = padY;
  const maxY = height - padY;
  const clampY = (val: number) => Math.max(minY, Math.min(maxY, val));
  const n = pts.length;
  const d: number[] = new Array<number>(n - 1);
  for (let i = 0; i < n - 1; i += 1) {
    const dx = pts[i + 1].x - pts[i].x;
    d[i] = dx > 1e-6 ? (pts[i + 1].y - pts[i].y) / dx : 0;
  }

  const m: number[] = new Array<number>(n);
  m[0] = d[0];
  m[n - 1] = d[n - 2];
  for (let i = 1; i < n - 1; i += 1) {
    if (d[i - 1] * d[i] <= 0) {
      m[i] = 0;
    } else {
      m[i] = (d[i - 1] + d[i]) * 0.5;
    }
  }

  for (let i = 0; i < n - 1; i += 1) {
    if (Math.abs(d[i]) < 1e-6) {
      m[i] = 0;
      m[i + 1] = 0;
    } else {
      const a = m[i] / d[i];
      const b = m[i + 1] / d[i];
      const s = a * a + b * b;
      if (s > 9) {
        const tau = 3 / Math.sqrt(s);
        m[i] = tau * a * d[i];
        m[i + 1] = tau * b * d[i];
      }
    }
  }

  const cmds: string[] = [`M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)}`];
  for (let i = 0; i < n - 1; i += 1) {
    const p0 = pts[i];
    const p1 = pts[i + 1];
    const dx = p1.x - p0.x;
    const cp1x = p0.x + dx / 3;
    const cp1y = clampY(p0.y + (m[i] * dx) / 3);
    const cp2x = p1.x - dx / 3;
    const cp2y = clampY(p1.y - (m[i + 1] * dx) / 3);
    cmds.push(
      `C ${cp1x.toFixed(1)} ${cp1y.toFixed(1)}, ${cp2x.toFixed(1)} ${cp2y.toFixed(1)}, ${p1.x.toFixed(1)} ${p1.y.toFixed(1)}`,
    );
  }
  return cmds.join(' ');
}

export function getSvgLastPoint(
  values: number[],
  width: number,
  height: number,
  maxVal: number,
  padX = 2,
  padY = 3,
): { x: number; y: number } | null {
  if (values.length === 0) return null;
  const pts = buildSvgCoords(values, width, height, maxVal, padX, padY);
  return pts.length > 0 ? pts[pts.length - 1] : null;
}

export function buildSvgAreaPath(
  values: number[],
  width: number,
  height: number,
  maxVal: number,
  padX = 2,
  padY = 3,
): string {
  const line = buildSvgLinePath(values, width, height, maxVal, padX, padY);
  if (!line) return '';
  const baseY = (height - padY).toFixed(1);
  return `${line} L ${(width - padX).toFixed(1)} ${baseY} L ${padX.toFixed(1)} ${baseY} Z`;
}
