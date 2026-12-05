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
export type MonitorSortId = 'status' | 'cpu' | 'memory' | 'traffic' | 'latency' | 'name';
export type MonitorSparklineMode = 'cpu' | 'rtt';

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
  provider: string;
  os: string;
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
  avgCpuPct: number;
  avgMemPct: number;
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
      // fall through to window.open
    }
  }
  if (typeof window !== 'undefined') {
    window.open(url, '_blank', 'noopener,noreferrer');
  }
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
    // ignore malformed json
  }
  try {
    if (host.factsJson && host.factsJson !== '{}') {
      parsed = JSON.parse(host.factsJson) as Partial<HostFacts>;
      parsedHostFactsCache.set(host, parsed);
      return parsed;
    }
  } catch {
    // ignore malformed json
  }
  parsedHostFactsCache.set(host, parsed);
  return parsed;
}

export interface HostStaticMeta {
  facts: Partial<HostFacts>;
  displayTags: string[];
}

/**
 * Precompute static host facts & display tags (memoizable by `[hosts, locale]`)
 * so 2-second WebSocket telemetry ticks perform zero JSON.parse calls.
 */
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

/**
 * Filter sparkline strictly to real CPU/Net telemetry points (never padding ping[]-only
 * entries into fake flat lines). Falls back to a single live reading only if none exist yet.
 */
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
  if (item.hasTelemetry && (item.online || item.cpuPct > 0 || item.netRxBps > 0 || item.netTxBps > 0)) {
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

/**
 * Filter sparkline strictly to positive carrier RTT points so 2s CPU-only WSS deltas
 * never create false 0ms drops in the multi-carrier latency chart.
 */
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
  const warnQuotaThreshold = Math.min(100, Math.max(50, monthlyQuotaWarnPct || DEFAULT_MONTHLY_QUOTA_WARN_PCT));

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

  // Secondary match by exact name or IP if backend boundHostId not populated yet
  for (const h of hosts) {
    if (panelByHostId.has(h.id)) continue;
    const found = validPanelServers.find(
      (srv) =>
        !matchedServerIds.has(srv.serverId) &&
        ((srv.name && srv.name.toLowerCase() === h.name.toLowerCase()) ||
          (srv.ip && srv.ip === h.host)),
    );
    if (found) {
      panelByHostId.set(h.id, found);
      matchedServerIds.add(found.serverId);
    }
  }

  const managedItems: MonitorItem[] = [];
  const unmonitoredHosts: HostRecord[] = [];

  for (const h of hosts) {
    const tele = !isBogusMonitorKey(h.id) ? telemetryByHost[h.id] ?? null : null;
    const srv = panelByHostId.get(h.id);
    const hasTelemetry = Boolean(tele || srv);

    // 1:1 Web Panel parity: RouteHelm SSH hosts without a probe go to unmonitoredHosts
    // instead of inflating monitored fleet counts or KPIs.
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
          : tele?.monthRxBytes ?? srv?.monthRxBytes ?? 0;
    const monthTxBytes =
      tele && tele.monthTxBytes > 0
        ? tele.monthTxBytes
        : srv && typeof srv.monthTxBytes === 'number' && srv.monthTxBytes > 0
          ? srv.monthTxBytes
          : tele?.monthTxBytes ?? srv?.monthTxBytes ?? 0;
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
          : tele?.lossPct ?? srv?.lossPct ?? 0;
    const uptimeSec =
      tele && tele.uptimeSec > 0
        ? tele.uptimeSec
        : srv && typeof srv.uptimeSec === 'number' && srv.uptimeSec > 0
          ? srv.uptimeSec
          : tele?.uptimeSec ?? srv?.uptimeSec ?? 0;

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

    // Avoid scary false red highLoad alert flicker from host-shared /proc/stat spikes on shared containers
    const highLoad =
      online && ((!isSharedContainer && cpuPct >= 85) || memPct >= 88 || diskUsedPct >= 90 || lossPct >= 5);
    const hasWarning = !online || quotaWarn || highLoad;

    const region = h.region || srv?.region || '';
    const provider = h.provider || srv?.provider || '';
    const ip = h.host || srv?.ip || '';
    const cpuCores = srv?.cpuCores || facts.cpuCores || 0;
    const agentVersion = tele?.agentVersion || srv?.agentVersion || '';
    const lastReportAt = pickLatestIso(tele?.reportedAt, srv?.lastUpdated) || h.updatedAt || '';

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
    const searchHaystack = [h.name, ip, region, provider, os, arch, virt, ...tags]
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
      provider,
      os,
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
    const srvTele = !isBogusMonitorKey(srv.serverId) ? telemetryByHost[srv.serverId] ?? null : null;
    const carrierRttMs: CarrierRttMs = srvTele?.carrierRttMs ?? srv.carrierRttMs ?? { CT: 0, CU: 0, CM: 0 };
    const avgRttMs = computeAvgRtt(carrierRttMs);
    const lossPct = srvTele && srvTele.lossPct > 0 ? srvTele.lossPct : srv.lossPct ?? 0;
    const cpuPct = srvTele ? srvTele.cpuPct : srv.cpuPct;
    const netRxBps = srvTele ? srvTele.netRxBps : srv.netInSpeed;
    const netTxBps = srvTele ? srvTele.netTxBps : srv.netOutSpeed;
    const lastReportAt = pickLatestIso(srvTele?.reportedAt, srv.lastUpdated);
    const tags = (srv.tags ?? []).filter((tag) => tag && !tag.startsWith('cfsm:'));
    const name = srv.name || srv.serverId;
    const ip = srv.ip || '';
    const region = srv.region || '';
    const provider = srv.provider || '';
    const os = srv.os || '';
    const arch = srv.arch || '';
    const { virt, isSharedContainer } = detectSharedContainer('', tags, '', os);
    const highLoad =
      srv.online &&
      ((!isSharedContainer && cpuPct >= 85) || srv.memPct >= 88 || srv.diskUsedPct >= 90 || lossPct >= 5);
    const sparkline: TelemetrySparklinePoint[] =
      srvTele?.sparkline && srvTele.sparkline.length > 0
        ? srvTele.sparkline
        : srv.online || cpuPct > 0 || netRxBps > 0 || netTxBps > 0 || avgRttMs > 0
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
      provider,
      os,
      arch,
      virt,
      isSharedContainer,
      cpuCores: srv.cpuCores || 0,
      agentVersion: srvTele?.agentVersion || srv.agentVersion || '',
      lastReportAt,
      online: srvTele ? Boolean(srvTele.online) : Boolean(srv.online),
      hasTelemetry: true,
      cpuPct,
      memPct: srv.memPct,
      memUsedMb: srvTele ? srvTele.memUsedMb : srv.memUsedMb,
      memTotalMb: srvTele ? srvTele.memTotalMb : srv.memTotalMb,
      diskUsedPct: srvTele ? srvTele.diskUsedPct : srv.diskUsedPct,
      diskUsedGb: srv.diskUsedGb ?? 0,
      diskTotalGb: srv.diskTotalGb ?? 0,
      netRxBps,
      netTxBps,
      monthRxBytes: srvTele && srvTele.monthRxBytes > 0 ? srvTele.monthRxBytes : srv.monthRxBytes ?? 0,
      monthTxBytes: srvTele && srvTele.monthTxBytes > 0 ? srvTele.monthTxBytes : srv.monthTxBytes ?? 0,
      monthlyQuotaGb: 0,
      quotaPct: 0,
      quotaWarn: false,
      highLoad,
      hasWarning: !srv.online || highLoad,
      uptimeSec: srvTele && srvTele.uptimeSec > 0 ? srvTele.uptimeSec : srv.uptimeSec ?? 0,
      lossPct,
      carrierRttMs,
      avgRttMs,
      sparkline,
      tags,
      searchHaystack: [name, srv.serverId, ip, region, provider, os, arch, ...tags]
        .join(' ')
        .toLowerCase(),
    };
  });

  // Synthesize fallback items for any cached/live telemetry frames whose hostId is not yet in
  // `hosts` or `panelServers` (e.g., cold-boot upgrade before panel_servers_cache is populated),
  // guaranteeing cached telemetry renders immediately with zero false empty state.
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
    const highLoad =
      Boolean(tele.online) &&
      (tele.cpuPct >= 85 || memPct >= 88 || tele.diskUsedPct >= 90 || tele.lossPct >= 5);
    const sparkline: TelemetrySparklinePoint[] =
      tele.sparkline && tele.sparkline.length > 0
        ? tele.sparkline
        : tele.online || tele.cpuPct > 0 || tele.netRxBps > 0 || tele.netTxBps > 0 || avgRttMs > 0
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
      provider: '',
      os: '',
      arch: '',
      virt: '',
      isSharedContainer: false,
      cpuCores: 0,
      agentVersion: tele.agentVersion || '',
      lastReportAt: tele.reportedAt || '',
      online: Boolean(tele.online),
      hasTelemetry: true,
      cpuPct: tele.cpuPct,
      memPct,
      memUsedMb: tele.memUsedMb,
      memTotalMb: tele.memTotalMb,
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
      highLoad,
      hasWarning: !tele.online || highLoad,
      uptimeSec: tele.uptimeSec ?? 0,
      lossPct: tele.lossPct ?? 0,
      carrierRttMs,
      avgRttMs,
      sparkline,
      tags: [],
      searchHaystack: hostId.toLowerCase(),
    });
  }

  const allItems = [...managedItems, ...unboundItems, ...telemetryOnlyItems];

  const onlineItems = allItems.filter((it) => it.online);
  const offlineCount = allItems.filter((it) => !it.online).length;
  const warningCount = allItems.filter((it) => it.hasWarning).length;

  const avgCpuPct =
    onlineItems.length > 0
      ? onlineItems.reduce((acc, it) => acc + it.cpuPct, 0) / onlineItems.length
      : 0;
  const avgMemPct =
    onlineItems.length > 0
      ? onlineItems.reduce((acc, it) => acc + it.memPct, 0) / onlineItems.length
      : 0;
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
      avgCpuPct,
      avgMemPct,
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

export function sortMonitorItems(items: MonitorItem[], sortBy: MonitorSortId): MonitorItem[] {
  const copy = [...items];
  copy.sort((a, b) => {
    switch (sortBy) {
      case 'cpu':
        return b.cpuPct - a.cpuPct || a.name.localeCompare(b.name);
      case 'memory':
        return b.memPct - a.memPct || a.name.localeCompare(b.name);
      case 'traffic':
        return b.netRxBps + b.netTxBps - (a.netRxBps + a.netTxBps) || a.name.localeCompare(b.name);
      case 'latency': {
        const ra = a.avgRttMs > 0 ? a.avgRttMs : 99999;
        const rb = b.avgRttMs > 0 ? b.avgRttMs : 99999;
        return ra - rb || a.name.localeCompare(b.name);
      }
      case 'name':
        return a.name.localeCompare(b.name);
      case 'status':
      default: {
        // Offline / warning first when attention needed, then online bound, then unbound
        const rank = (it: MonitorItem) => {
          if (!it.online && it.bound) return 0;
          if (it.online && it.hasWarning) return 1;
          if (it.online && it.bound) return 2;
          if (!it.bound && it.online) return 3;
          return 4;
        };
        return rank(a) - rank(b) || a.name.localeCompare(b.name);
      }
    }
  });
  return copy;
}

/** Strict ASCII byte volume formatter (B, KB, MB, GB, TB). */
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

/** Strict ASCII memory spec (e.g. 684 / 2048 MB or 1.4 / 4.0 GB). */
export function formatMemSpec(usedMb: number, totalMb: number): string {
  if (totalMb <= 0) return '--';
  if (totalMb >= 2048) {
    return `${(usedMb / 1024).toFixed(1)} / ${(totalMb / 1024).toFixed(1)} GB`;
  }
  return `${Math.round(usedMb)} / ${Math.round(totalMb)} MB`;
}

/** Strict ASCII disk spec (e.g. 11.4 / 40 GB). */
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

/** Pure ASCII progress bar for Atlas monospace view (e.g. [######----]). */
export function formatAsciiBar(pct: number, width = 10): string {
  const clamped = Math.max(0, Math.min(100, Number.isFinite(pct) ? pct : 0));
  const filled = Math.round((clamped / 100) * width);
  return `[${'#'.repeat(filled)}${'-'.repeat(Math.max(0, width - filled))}]`;
}

/** Compute clamped SVG coordinates for a numeric series. */
function buildSvgCoords(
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

/**
 * Pure-SVG Fritsch-Carlson monotone cubic Bezier path generator.
 * Produces smooth curves that strictly stay within [0, maxVal] with zero overshoot.
 */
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

  // Fritsch-Carlson monotonicity clamp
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

/** Rightmost SVG coordinate for a live terminal pulse dot. */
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

/** Pure-SVG closed area fill path under a monotone cubic curve. */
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
