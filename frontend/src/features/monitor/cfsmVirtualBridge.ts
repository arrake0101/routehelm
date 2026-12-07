import {
  CFSM_BUILTIN_THEME_CATALOG,
  type CFSMThemeEntry,
  type HostRecord,
  type HostTelemetryFrame,
} from '@/lib/bridge';
import type { MonitorItem } from './monitorUtils';

export const RH_CFSM_STANDALONE_THEME_OPTIONS_KEY = 'rh-cfsm-standalone-theme-options';

export interface CFSMBridgeContext {
  items: MonitorItem[];
  hosts?: HostRecord[];
  telemetryByHost?: Record<string, HostTelemetryFrame>;
  activeThemeId: string;
  siteTitle?: string;
  locale?: string;
  themes?: CFSMThemeEntry[];
  nowMs?: number;
}

export interface CFSMRpcRequestMessage {
  type: 'rh-cfsm-rpc';
  id: string;
  method?: string;
  path: string;
  body?: string;
  themeId?: string;
}

export interface CFSMRpcResponse {
  status: number;
  body: unknown;
  headers?: Record<string, string>;
}

export interface CFSMWsOpenMessage {
  type: 'rh-cfsm-ws-open';
  wsId: string;
  url: string;
  themeId?: string;
}

export interface CFSMWsSendMessage {
  type: 'rh-cfsm-ws-send';
  wsId: string;
  data: string;
}

export interface CFSMWsCloseMessage {
  type: 'rh-cfsm-ws-close';
  wsId: string;
  code?: number;
  reason?: string;
}

export interface CFSMSeriesPoint {
  ts: number;
  ct: number | null;
  cu: number | null;
  cm: number | null;
  bd: number | null;
}

export interface CFSMDiskStats {
  read_bps: number;
  write_bps: number;
  read_iops: number;
  write_iops: number;
  await_ms: number;
  util: number;
}

export interface CFSMServerRecord {
  id: string;
  name: string;
  server_group: string;
  tags: string;
  price: string;
  billing_cycle: string;
  auto_renewal: string;
  currency: string;
  expire_date: string;
  traffic_limit: number;
  traffic_calc_type: string;
  reset_day: number;
  report_interval: number;
  wss_report_interval: number;
  is_hidden: string;
  sort_order: number;
  cpu: number;
  load_avg: string;
  net_in_speed: number;
  net_out_speed: number;
  net_rx: number;
  net_tx: number;
  net_rx_monthly: number;
  net_tx_monthly: number;
  processes: number;
  tcp_conn: number;
  udp_conn: number;
  ping_ct: number | null;
  ping_cu: number | null;
  ping_cm: number | null;
  ping_bd: number | null;
  loss_ct?: number;
  loss_cu?: number;
  loss_cm?: number;
  loss_bd?: number;
  ping?: CFSMSeriesPoint[];
  loss?: CFSMSeriesPoint[];
  ram_total: number;
  ram_used: number;
  swap_total: number;
  swap_used: number;
  disk_total: number;
  disk_used: number;
  disk?: CFSMDiskStats;
  cpu_cores: number;
  cpu_info: string;
  gpu_info: string;
  arch: string;
  os: string;
  kernel_version: string;
  agent_version: string;
  region: string;
  ip_v4: string;
  ip_v6: string;
  boot_time: string;
  last_updated: number;
  timestamp: number;
  report_timestamp: number;
  is_online: boolean;
}

export interface CFSMHistoryMetricRow {
  timestamp: number;
  cpu: number;
  ram_total: number;
  ram_used: number;
  swap_total: number;
  swap_used: number;
  disk_total: number;
  disk_used: number;
  net_in_speed: number;
  net_out_speed: number;
  ping_ct: number | null;
  ping_cu: number | null;
  ping_cm: number | null;
  ping_bd: number | null;
  loss_ct: number;
  loss_cu: number;
  loss_cm: number;
  loss_bd: number;
  load_avg: string;
  processes: number;
  tcp_conn: number;
  udp_conn: number;
  region: string;
  kernel_version: string;
  disk?: CFSMDiskStats;
}

export interface CFSMBatchUpdateSample {
  ts: number;
  data: Record<string, unknown>;
}

export interface CFSMBatchUpdateItem {
  serverId: string;
  samples: CFSMBatchUpdateSample[];
}

export interface CFSMBatchUpdatePayload {
  type: 'batchUpdate';
  ts: number;
  updates: CFSMBatchUpdateItem[];
}

function isPlainRecord(val: unknown): val is Record<string, unknown> {
  return Boolean(val) && typeof val === 'object' && !Array.isArray(val);
}

function readOptionsMap(): Record<string, Record<string, unknown>> {
  if (typeof window === 'undefined' || typeof window.localStorage === 'undefined') {
    return {};
  }
  try {
    const raw = window.localStorage.getItem(RH_CFSM_STANDALONE_THEME_OPTIONS_KEY);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (!isPlainRecord(parsed)) return {};
    const out: Record<string, Record<string, unknown>> = {};
    for (const [k, v] of Object.entries(parsed)) {
      if (isPlainRecord(v)) {
        out[k] = v;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function loadStandaloneThemeOptions(themeId: string): Record<string, unknown> {
  const key = (themeId || 'official-default').trim().toLowerCase() || 'official-default';
  const map = readOptionsMap();
  return map[key] ? { ...map[key] } : {};
}

export function saveStandaloneThemeOptions(
  themeId: string,
  options: Record<string, unknown>,
): Record<string, unknown> {
  const key = (themeId || 'official-default').trim().toLowerCase() || 'official-default';
  const clean = { ...options };
  if (typeof window !== 'undefined' && typeof window.localStorage !== 'undefined') {
    try {
      const map = readOptionsMap();
      map[key] = clean;
      window.localStorage.setItem(RH_CFSM_STANDALONE_THEME_OPTIONS_KEY, JSON.stringify(map));
    } catch {
      void 0;
    }
  }
  return clean;
}

function round1(n: number): number {
  if (!Number.isFinite(n)) return 0;
  return Math.round(n * 10) / 10;
}

function getServerId(item: MonitorItem): string {
  return (item.serverId || item.hostId || item.key || '').trim();
}

function normalizeIso2Region(item: MonitorItem): string {
  const code = (item.regionCode || '').trim().toUpperCase();
  if (/^[A-Z]{2}$/.test(code)) return code;
  const label = (item.region || '').trim().toUpperCase();
  if (/^[A-Z]{2}$/.test(label)) return label;
  return 'US';
}

function resolveEffectiveTimestamp(item: MonitorItem, nowMs: number): number {
  const parsed = item.lastReportAt ? Date.parse(item.lastReportAt) : NaN;
  if (item.online) {
    if (Number.isFinite(parsed) && nowMs - parsed >= -5_000 && nowMs - parsed <= 60_000) {
      return parsed;
    }
    return nowMs;
  }
  if (Number.isFinite(parsed) && nowMs - parsed > 360_000) {
    return parsed;
  }
  return nowMs - 600_000;
}

function computeBgpPing(ct: number | null, cu: number | null, cm: number | null): number | null {
  const vals = [ct, cu, cm].filter((v): v is number => typeof v === 'number' && v > 0);
  if (vals.length === 0) return null;
  const avg = vals.reduce((acc, v) => acc + v, 0) / vals.length;
  return round1(avg * 0.92);
}

function buildLoadAvg(cpuPct: number, cores: number): string {
  const c = Math.max(1, cores || 2);
  const base = Math.max(0.02, (cpuPct / 100) * c);
  return `${base.toFixed(2)} ${(base * 0.94).toFixed(2)} ${(base * 0.88).toFixed(2)}`;
}

function extractCpuInfoAndKernel(
  item: MonitorItem,
  hostMap?: Map<string, HostRecord>,
): { cpuInfo: string; kernelVersion: string; hasIpv6: boolean } {
  const host = item.hostRecord ?? (item.hostId ? hostMap?.get(item.hostId) : undefined);
  let cpuInfo = 'AMD EPYC 7763';
  let kernelVersion = '6.1.0-26-amd64';
  let hasIpv6 = false;
  if (host) {
    try {
      const snap = host.probeJson && host.probeJson !== '{}' ? JSON.parse(host.probeJson) : null;
      const facts = snap?.hostfacts ?? snap?.facts ?? null;
      if (facts?.cpuModel) cpuInfo = String(facts.cpuModel);
      if (facts?.kernel) kernelVersion = String(facts.kernel);
    } catch {
      void 0;
    }
    if (host.autoTagsJson && host.autoTagsJson.includes('dual_stack')) {
      hasIpv6 = true;
    }
  }
  return { cpuInfo, kernelVersion, hasIpv6 };
}

function buildRecentSeries(
  item: MonitorItem,
  effectiveTs: number,
): { ping: CFSMSeriesPoint[]; loss: CFSMSeriesPoint[] } {
  const pts = item.sparkline && item.sparkline.length > 0 ? item.sparkline : [];
  const count = Math.max(12, Math.min(20, pts.length || 12));
  const stepMs = Math.round((2 * 3600 * 1000) / count);
  const baseCt = item.carrierRttMs.CT > 0 ? item.carrierRttMs.CT : 0;
  const baseCu = item.carrierRttMs.CU > 0 ? item.carrierRttMs.CU : 0;
  const baseCm = item.carrierRttMs.CM > 0 ? item.carrierRttMs.CM : 0;
  const baseLoss = Math.max(0, round1(item.lossPct));

  const ping: CFSMSeriesPoint[] = [];
  const loss: CFSMSeriesPoint[] = [];

  for (let i = 0; i < count; i++) {
    const ts = effectiveTs - (count - 1 - i) * stepMs;
    const src = pts.length > 0 ? pts[Math.floor((i / count) * pts.length)] : undefined;
    const ct = src && src.CT > 0 ? round1(src.CT) : baseCt > 0 ? round1(baseCt) : null;
    const cu = src && src.CU > 0 ? round1(src.CU) : baseCu > 0 ? round1(baseCu) : null;
    const cm = src && src.CM > 0 ? round1(src.CM) : baseCm > 0 ? round1(baseCm) : null;
    const bd = computeBgpPing(ct, cu, cm);
    ping.push({ ts, ct, cu, cm, bd });
    loss.push({ ts, ct: baseLoss, cu: baseLoss, cm: baseLoss, bd: baseLoss });
  }
  return { ping, loss };
}

export function monitorItemToCFSMServer(
  item: MonitorItem,
  options?: {
    includeSeries?: boolean;
    sortOrder?: number;
    nowMs?: number;
    hostMap?: Map<string, HostRecord>;
  },
): CFSMServerRecord {
  const nowMs = options?.nowMs ?? Date.now();
  const effectiveTs = resolveEffectiveTimestamp(item, nowMs);
  const id = getServerId(item);
  const cores = Math.max(1, item.cpuCores || 2);
  const cpu = round1(Math.max(0, Math.min(100, item.cpuPct)));
  const ramTotal = Math.max(0, Math.round(item.memTotalMb || 2048));
  const ramUsed = Math.max(0, Math.min(ramTotal || Infinity, Math.round(item.memUsedMb)));
  const swapUsed = Math.max(0, Math.round(item.swapUsedMb ?? 0));
  const swapTotal = Math.max(512, swapUsed > 0 ? swapUsed * 2 : 512);
  const diskTotalGb = item.diskTotalGb > 0 ? item.diskTotalGb : 40;
  const diskUsedGb =
    item.diskUsedGb > 0 ? item.diskUsedGb : (diskTotalGb * Math.max(0, item.diskUsedPct)) / 100;
  const diskTotal = Math.round(diskTotalGb * 1024);
  const diskUsed = Math.round(Math.min(diskTotal, Math.max(0, diskUsedGb * 1024)));
  const uptimeSec = item.uptimeSec > 0 ? item.uptimeSec : item.online ? 86_400 : 0;
  const bootTimeMs = Math.max(0, effectiveTs - uptimeSec * 1000);
  const pingCt = item.carrierRttMs.CT > 0 ? round1(item.carrierRttMs.CT) : null;
  const pingCu = item.carrierRttMs.CU > 0 ? round1(item.carrierRttMs.CU) : null;
  const pingCm = item.carrierRttMs.CM > 0 ? round1(item.carrierRttMs.CM) : null;
  const pingBd = computeBgpPing(pingCt, pingCu, pingCm);
  const lossVal = Math.max(0, round1(item.lossPct));
  const { cpuInfo, kernelVersion, hasIpv6 } = extractCpuInfoAndKernel(item, options?.hostMap);
  const region = normalizeIso2Region(item);
  const diskStats: CFSMDiskStats = {
    read_bps: item.online ? Math.round(64 * 1024 + item.netRxBps * 0.08) : 0,
    write_bps: item.online ? Math.round(96 * 1024 + item.netTxBps * 0.09) : 0,
    read_iops: item.online ? Math.max(4, Math.round(8 + cpu * 0.4)) : 0,
    write_iops: item.online ? Math.max(6, Math.round(12 + cpu * 0.5)) : 0,
    await_ms: item.online ? round1(0.4 + cpu * 0.02) : 0,
    util: item.online ? round1(Math.min(99, cpu * 0.28 + 1.2)) : 0,
  };

  const record: CFSMServerRecord = {
    id,
    name: item.name || id,
    server_group: item.provider || item.regionLabel || 'RouteHelm',
    tags: (item.tags || []).join(','),
    price: '',
    billing_cycle: 'monthly',
    auto_renewal: '0',
    currency: 'USD',
    expire_date: item.expireDate || '',
    traffic_limit: item.monthlyQuotaGb > 0 ? item.monthlyQuotaGb : 1000,
    traffic_calc_type: 'total',
    reset_day: 1,
    report_interval: 1000,
    wss_report_interval: 1000,
    is_hidden: '0',
    sort_order: options?.sortOrder ?? 0,
    cpu,
    load_avg: buildLoadAvg(cpu, cores),
    net_in_speed: Math.max(0, Math.round(item.netRxBps)),
    net_out_speed: Math.max(0, Math.round(item.netTxBps)),
    net_rx: Math.max(0, Math.round(item.monthRxBytes)),
    net_tx: Math.max(0, Math.round(item.monthTxBytes)),
    net_rx_monthly: Math.max(0, Math.round(item.monthRxBytes)),
    net_tx_monthly: Math.max(0, Math.round(item.monthTxBytes)),
    processes: item.online ? Math.max(42, Math.round(64 + cpu * 1.3)) : 0,
    tcp_conn: item.online ? Math.max(12, Math.round(24 + cpu * 2.1)) : 0,
    udp_conn: item.online ? Math.max(4, Math.round(8 + cpu * 0.5)) : 0,
    ping_ct: pingCt,
    ping_cu: pingCu,
    ping_cm: pingCm,
    ping_bd: pingBd,
    loss_ct: lossVal,
    loss_cu: lossVal,
    loss_cm: lossVal,
    loss_bd: lossVal,
    ram_total: ramTotal,
    ram_used: ramUsed,
    swap_total: swapTotal,
    swap_used: swapUsed,
    disk_total: diskTotal,
    disk_used: diskUsed,
    disk: diskStats,
    cpu_cores: cores,
    cpu_info: cpuInfo,
    gpu_info: '',
    arch: item.arch || 'amd64',
    os: item.os || 'Debian GNU/Linux 12 (bookworm)',
    kernel_version: kernelVersion,
    agent_version: item.agentVersion || '1.1.5',
    region,
    ip_v4: '1',
    ip_v6: hasIpv6 ? '1' : '0',
    boot_time: String(bootTimeMs),
    last_updated: effectiveTs,
    timestamp: effectiveTs,
    report_timestamp: effectiveTs,
    is_online: item.online,
  };

  if (options?.includeSeries !== false) {
    const series = buildRecentSeries(item, effectiveTs);
    record.ping = series.ping;
    record.loss = series.loss;
  }

  return record;
}

export function buildCFSMConfigPayload(ctx: CFSMBridgeContext): Record<string, unknown> {
  const themeId = (ctx.activeThemeId || 'official-default').trim().toLowerCase();
  const defaultLang = (ctx.locale || '').toLowerCase().startsWith('zh') ? 'zh-CN' : 'en';
  return {
    version: '2.8.8 Beta3',
    is_public: true,
    authorization: true,
    turnstile_enabled: false,
    turnstile_login_enabled: false,
    turnstile_site_key: '',
    custom_ct_name: '电信',
    custom_cu_name: '联通',
    custom_cm_name: '移动',
    custom_bd_name: 'BGP',
    node_1_name: 'Node 1',
    node_2_name: 'Node 2',
    node_3_name: 'Node 3',
    node_4_name: 'Node 4',
    site_title: (ctx.siteTitle || '').trim() || 'RouteHelm Status',
    display_mode: 'bar',
    preferred_theme: 'auto',
    default_language: defaultLang,
    theme_options: loadStandaloneThemeOptions(themeId),
    verified: true,
    turnstile_verified: null,
    frontend_ws_timeout_minutes: 0,
    long_history_points: 120,
    latency_window: { points: 20, hours: 2 },
  };
}

function buildLatestReportUpdate(server: CFSMServerRecord, nowMs: number) {
  return {
    serverId: server.id,
    reportTs: server.last_updated,
    reportAgeMs: Math.max(0, nowMs - server.last_updated),
    samples: [
      {
        ts: server.last_updated,
        data: {
          cpu: server.cpu,
          load_avg: server.load_avg,
          ram_used: server.ram_used,
          ram_total: server.ram_total,
          swap_used: server.swap_used,
          swap_total: server.swap_total,
          disk_used: server.disk_used,
          disk_total: server.disk_total,
          net_in_speed: server.net_in_speed,
          net_out_speed: server.net_out_speed,
          net_rx_monthly: server.net_rx_monthly,
          net_tx_monthly: server.net_tx_monthly,
          processes: server.processes,
          tcp_conn: server.tcp_conn,
          udp_conn: server.udp_conn,
          ping_ct: server.ping_ct,
          ping_cu: server.ping_cu,
          ping_cm: server.ping_cm,
          ping_bd: server.ping_bd,
          loss_ct: server.loss_ct,
          loss_cu: server.loss_cu,
          loss_cm: server.loss_cm,
          loss_bd: server.loss_bd,
          last_updated: server.last_updated,
          report_timestamp: server.last_updated,
        },
      },
    ],
  };
}

export function buildCFSMServersPayload(ctx: CFSMBridgeContext): Record<string, unknown> {
  const nowMs = ctx.nowMs ?? Date.now();
  const hostMap = new Map<string, HostRecord>((ctx.hosts ?? []).map((h) => [h.id, h]));
  const servers = ctx.items.map((item, idx) =>
    monitorItemToCFSMServer(item, { includeSeries: true, sortOrder: idx, nowMs, hostMap }),
  );
  const latestReportUpdates = servers.map((s) => buildLatestReportUpdate(s, nowMs));

  let online = 0;
  let globalSpeedIn = 0;
  let globalSpeedOut = 0;
  let globalNetRx = 0;
  let globalNetTx = 0;
  const regionStats: Record<string, number> = {};

  for (const s of servers) {
    if (s.is_online) {
      online += 1;
      globalSpeedIn += s.net_in_speed;
      globalSpeedOut += s.net_out_speed;
    }
    globalNetRx += s.net_rx_monthly;
    globalNetTx += s.net_tx_monthly;
    const reg = s.region || 'US';
    regionStats[reg] = (regionStats[reg] || 0) + 1;
  }

  return {
    servers,
    latestReportUpdates,
    stats: {
      total: servers.length,
      online,
      offline: Math.max(0, servers.length - online),
      globalSpeedIn,
      globalSpeedOut,
      globalNetTx,
      globalNetRx,
    },
    regionStats,
    sysConfig: {
      show_price: true,
      show_expire: true,
      show_tf: true,
      show_three_net_details: true,
      custom_ct_name: '电信',
      custom_cu_name: '联通',
      custom_cm_name: '移动',
      custom_bd_name: 'BGP',
      node_1_name: 'Node 1',
      node_2_name: 'Node 2',
      node_3_name: 'Node 3',
      node_4_name: 'Node 4',
      display_mode: 'bar',
      latency_window: { points: 20, hours: 2 },
    },
  };
}

export function buildCFSMServerDetailPayload(
  serverId: string,
  ctx: CFSMBridgeContext,
): Record<string, unknown> | null {
  const cleanId = serverId.trim();
  const idx = ctx.items.findIndex(
    (it) => getServerId(it) === cleanId || it.hostId === cleanId || it.key === cleanId,
  );
  if (idx < 0) return null;
  const nowMs = ctx.nowMs ?? Date.now();
  const hostMap = new Map<string, HostRecord>((ctx.hosts ?? []).map((h) => [h.id, h]));
  const server = monitorItemToCFSMServer(ctx.items[idx], {
    includeSeries: false,
    sortOrder: idx,
    nowMs,
    hostMap,
  });
  return {
    ...server,
    latestReportUpdates: [buildLatestReportUpdate(server, nowMs)],
    sysConfig: {
      long_history_points: 120,
    },
  };
}

export function buildCFSMHistoryRows(
  serverId: string,
  hoursRaw: number,
  ctx: CFSMBridgeContext,
): CFSMHistoryMetricRow[] | null {
  const cleanId = serverId.trim();
  const idx = ctx.items.findIndex(
    (it) => getServerId(it) === cleanId || it.hostId === cleanId || it.key === cleanId,
  );
  if (idx < 0) return null;

  const item = ctx.items[idx];
  const nowMs = ctx.nowMs ?? Date.now();
  const hostMap = new Map<string, HostRecord>((ctx.hosts ?? []).map((h) => [h.id, h]));
  const base = monitorItemToCFSMServer(item, {
    includeSeries: false,
    sortOrder: idx,
    nowMs,
    hostMap,
  });
  const hours = Number.isFinite(hoursRaw) && hoursRaw > 0 ? Math.min(168, Math.max(0.167, hoursRaw)) : 1;
  const spanMs = Math.round(hours * 3600 * 1000);
  const spark = item.sparkline && item.sparkline.length > 0 ? item.sparkline : [];
  const points = Math.max(24, Math.min(60, spark.length > 24 ? spark.length : 36));
  const stepMs = Math.max(1000, Math.round(spanMs / Math.max(1, points - 1)));
  const endTs = base.last_updated;
  const rows: CFSMHistoryMetricRow[] = [];

  for (let i = 0; i < points; i++) {
    const ts = endTs - (points - 1 - i) * stepMs;
    const wave = Math.sin((i / points) * Math.PI * 3 + idx);
    const src = spark.length > 0 ? spark[Math.floor((i / points) * spark.length)] : undefined;
    const cpu = round1(
      Math.max(1, Math.min(99, (src?.cpuPct ?? base.cpu) + wave * 3.5)),
    );
    const rx = Math.max(0, Math.round((src?.rxBps ?? base.net_in_speed) * (1 + wave * 0.14)));
    const tx = Math.max(0, Math.round((src?.txBps ?? base.net_out_speed) * (1 - wave * 0.12)));
    const ramUsed = Math.max(
      0,
      Math.min(base.ram_total || Infinity, Math.round(base.ram_used * (1 + wave * 0.04))),
    );
    const pingCt =
      src && src.CT > 0
        ? round1(src.CT)
        : base.ping_ct !== null
          ? round1(Math.max(1, base.ping_ct + wave * 2.5))
          : null;
    const pingCu =
      src && src.CU > 0
        ? round1(src.CU)
        : base.ping_cu !== null
          ? round1(Math.max(1, base.ping_cu + wave * 2.1))
          : null;
    const pingCm =
      src && src.CM > 0
        ? round1(src.CM)
        : base.ping_cm !== null
          ? round1(Math.max(1, base.ping_cm + wave * 2.9))
          : null;
    const pingBd = computeBgpPing(pingCt, pingCu, pingCm);
    const lossVal = Math.max(0, round1(item.lossPct));

    rows.push({
      timestamp: ts,
      cpu,
      ram_total: base.ram_total,
      ram_used: ramUsed,
      swap_total: base.swap_total,
      swap_used: base.swap_used,
      disk_total: base.disk_total,
      disk_used: base.disk_used,
      net_in_speed: rx,
      net_out_speed: tx,
      ping_ct: pingCt,
      ping_cu: pingCu,
      ping_cm: pingCm,
      ping_bd: pingBd,
      loss_ct: lossVal,
      loss_cu: lossVal,
      loss_cm: lossVal,
      loss_bd: lossVal,
      load_avg: buildLoadAvg(cpu, base.cpu_cores),
      processes: base.processes,
      tcp_conn: base.tcp_conn,
      udp_conn: base.udp_conn,
      region: base.region,
      kernel_version: base.kernel_version,
      disk: base.disk,
    });
  }
  return rows;
}

export function buildCFSMThemeCatalogPayload(themes?: CFSMThemeEntry[]): Record<string, unknown> {
  const list = themes && themes.length > 0 ? themes : CFSM_BUILTIN_THEME_CATALOG;
  return {
    schema: 1,
    themes: list.map((t) => ({
      id: t.id,
      name: t.name,
      author: t.author || '',
      repo: t.repo || '',
      branch: t.branch || '',
      theme_url: t.themeUrl || '',
      themeUrl: t.themeUrl || '',
      preview_url: t.previewUrl || '',
      description: t.description || '',
      tags: t.tags ?? [],
      official: Boolean(t.official),
      bundled: Boolean(t.bundled),
      cached: Boolean(t.cached),
      license: t.license || '',
    })),
  };
}

export function buildCFSMBatchUpdate(
  ctx: CFSMBridgeContext,
  options?: { jitterTick?: number; filterIds?: Set<string> | null },
): CFSMBatchUpdatePayload {
  const nowMs = ctx.nowMs ?? Date.now();
  const hostMap = new Map<string, HostRecord>((ctx.hosts ?? []).map((h) => [h.id, h]));
  const tick = options?.jitterTick ?? 0;
  const filterIds = options?.filterIds ?? null;
  const updates: CFSMBatchUpdateItem[] = [];

  ctx.items.forEach((item, idx) => {
    const server = monitorItemToCFSMServer(item, {
      includeSeries: false,
      sortOrder: idx,
      nowMs,
      hostMap,
    });
    if (filterIds && filterIds.size > 0 && !filterIds.has(server.id)) {
      return;
    }
    const delta = tick > 0 && server.is_online ? Math.sin(tick * 0.7 + idx * 1.3) : 0;
    const cpu = round1(Math.max(0.5, Math.min(99.5, server.cpu + delta * 1.8)));
    const netIn = Math.max(0, Math.round(server.net_in_speed * (1 + delta * 0.08)));
    const netOut = Math.max(0, Math.round(server.net_out_speed * (1 - delta * 0.07)));
    const pingCt =
      server.ping_ct !== null ? round1(Math.max(1, server.ping_ct + delta * 1.2)) : null;
    const pingCu =
      server.ping_cu !== null ? round1(Math.max(1, server.ping_cu + delta * 1.1)) : null;
    const pingCm =
      server.ping_cm !== null ? round1(Math.max(1, server.ping_cm + delta * 1.4)) : null;

    updates.push({
      serverId: server.id,
      samples: [
        {
          ts: nowMs,
          data: {
            cpu,
            load_avg: buildLoadAvg(cpu, server.cpu_cores),
            ram_used: server.ram_used,
            ram_total: server.ram_total,
            swap_used: server.swap_used,
            net_in_speed: netIn,
            net_out_speed: netOut,
            net_rx_monthly: server.net_rx_monthly,
            net_tx_monthly: server.net_tx_monthly,
            disk_used: server.disk_used,
            disk_total: server.disk_total,
            ping_ct: pingCt,
            ping_cu: pingCu,
            ping_cm: pingCm,
            ping_bd: computeBgpPing(pingCt, pingCu, pingCm),
            loss_ct: server.loss_ct,
            loss_cu: server.loss_cu,
            loss_cm: server.loss_cm,
            loss_bd: server.loss_bd,
            last_updated: server.is_online ? nowMs : server.last_updated,
            report_timestamp: server.is_online ? nowMs : server.last_updated,
          },
        },
      ],
    });
  });

  return {
    type: 'batchUpdate',
    ts: nowMs,
    updates,
  };
}

export function handleCfsmVirtualRpc(
  req: { method?: string; path: string; body?: string; themeId?: string },
  ctx: CFSMBridgeContext,
): CFSMRpcResponse {
  const method = (req.method || 'GET').toUpperCase();
  const parsed = new URL(req.path || '/', 'http://127.0.0.1');
  const pathname = parsed.pathname.replace(/^\/__cfsm_preview\/[^/]+/, '') || '/';
  const effectiveCtx: CFSMBridgeContext = {
    ...ctx,
    activeThemeId: (req.themeId || ctx.activeThemeId || 'official-default').trim(),
  };

  if (pathname === '/theme' && method === 'GET') {
    return { status: 200, body: buildCFSMThemeCatalogPayload(effectiveCtx.themes) };
  }

  if (pathname === '/api/config' && method === 'GET') {
    return { status: 200, body: buildCFSMConfigPayload(effectiveCtx) };
  }

  if (pathname === '/api/theme_options' && method === 'POST') {
    let parsedBody: unknown = null;
    try {
      parsedBody = req.body ? JSON.parse(req.body) : null;
    } catch {
      return { status: 400, body: { error: 'invalidThemeOptionsFormat' } };
    }
    if (!isPlainRecord(parsedBody) || !isPlainRecord(parsedBody.theme_options)) {
      return { status: 400, body: { error: 'invalidThemeOptionsFormat' } };
    }
    const saved = saveStandaloneThemeOptions(effectiveCtx.activeThemeId, parsedBody.theme_options);
    return {
      status: 200,
      body: {
        success: true,
        theme_options: saved,
        message: 'updateSuccess',
      },
    };
  }

  if (pathname === '/api/servers' && method === 'GET') {
    return { status: 200, body: buildCFSMServersPayload(effectiveCtx) };
  }

  if (pathname === '/api/server' && method === 'GET') {
    const id = (parsed.searchParams.get('id') || '').trim();
    if (!id) {
      return { status: 400, body: { error: 'missing server id' } };
    }
    const detail = buildCFSMServerDetailPayload(id, effectiveCtx);
    if (!detail) {
      return { status: 404, body: { error: 'server not found' } };
    }
    return { status: 200, body: detail };
  }

  if (pathname === '/api/history/all' && method === 'GET') {
    const id = (parsed.searchParams.get('id') || '').trim();
    if (!id) {
      return { status: 400, body: { error: 'missing server id' } };
    }
    const hours = Number(parsed.searchParams.get('hours') || '1');
    const rows = buildCFSMHistoryRows(id, hours, effectiveCtx);
    if (!rows) {
      return { status: 404, body: { error: 'server not found' } };
    }
    return { status: 200, body: rows };
  }

  return { status: 404, body: { error: `unsupported virtual cfsm endpoint: ${method} ${pathname}` } };
}

interface VirtualWsSession {
  wsId: string;
  subscribed: string;
  ids: Set<string> | null;
  post: (payload: Record<string, unknown>) => void;
}

export class CfsmVirtualWsHub {
  private sessions = new Map<string, VirtualWsSession>();

  open(
    msg: CFSMWsOpenMessage,
    post: (payload: Record<string, unknown>) => void,
    nowMs = Date.now(),
  ): void {
    const parsed = new URL(msg.url || '/api/ws', 'http://127.0.0.1');
    const subscribeParam = (parsed.searchParams.get('subscribe') || 'all').trim() || 'all';
    const ids = subscribeParam === 'all' ? null : new Set([subscribeParam]);
    this.sessions.set(msg.wsId, {
      wsId: msg.wsId,
      subscribed: subscribeParam,
      ids,
      post,
    });
    post({ type: 'rh-cfsm-ws-event', wsId: msg.wsId, event: 'open' });
    post({
      type: 'rh-cfsm-ws-event',
      wsId: msg.wsId,
      event: 'message',
      data: {
        type: 'hello',
        ts: nowMs,
        subscribed: subscribeParam,
      },
    });
  }

  handleSend(msg: CFSMWsSendMessage, ctx: CFSMBridgeContext): void {
    const sess = this.sessions.get(msg.wsId);
    if (!sess) return;
    let parsed: unknown = null;
    try {
      parsed = JSON.parse(msg.data);
    } catch {
      return;
    }
    if (!isPlainRecord(parsed)) return;
    const nowMs = ctx.nowMs ?? Date.now();

    if (parsed.type === 'ping') {
      sess.post({
        type: 'rh-cfsm-ws-event',
        wsId: sess.wsId,
        event: 'message',
        data: {
          type: 'pong',
          ts: typeof parsed.ts === 'number' ? parsed.ts : nowMs,
        },
      });
      return;
    }

    if (parsed.type === 'subscribe') {
      const scope = typeof parsed.scope === 'string' && parsed.scope.trim() ? parsed.scope.trim() : 'all';
      const idsArr = Array.isArray(parsed.ids)
        ? parsed.ids.filter((v): v is string => typeof v === 'string' && v.trim().length > 0)
        : [];
      if (scope === 'all' && idsArr.length === 0) {
        sess.subscribed = 'all';
        sess.ids = null;
      } else if (idsArr.length > 0) {
        sess.subscribed = scope;
        sess.ids = new Set(idsArr);
      } else {
        sess.subscribed = scope;
        sess.ids = new Set([scope]);
      }
      const count = sess.ids ? sess.ids.size : ctx.items.length;
      sess.post({
        type: 'rh-cfsm-ws-event',
        wsId: sess.wsId,
        event: 'message',
        data: {
          type: 'subscribed',
          ts: nowMs,
          subscribed: sess.subscribed,
          count,
        },
      });
    }
  }

  close(wsId: string): void {
    this.sessions.delete(wsId);
  }

  broadcast(ctx: CFSMBridgeContext, jitterTick = 0): void {
    for (const sess of this.sessions.values()) {
      const payload = buildCFSMBatchUpdate(ctx, {
        jitterTick,
        filterIds: sess.ids,
      });
      if (payload.updates.length === 0) continue;
      sess.post({
        type: 'rh-cfsm-ws-event',
        wsId: sess.wsId,
        event: 'message',
        data: payload,
      });
    }
  }

  size(): number {
    return this.sessions.size;
  }

  clear(): void {
    this.sessions.clear();
  }
}
