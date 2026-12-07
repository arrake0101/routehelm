import type {
  EnqueueSpeedtestsRequest,
  RouteHopDTO,
  RouteTargetDTO,
  RouteTraceProgress,
  RouteTraceRunDTO,
  RunRouteTraceInput,
  RunSpeedtestRequest,
  SaveSpeedtestScheduleInput,
  SpeedtestAnalyticsDTO,
  SpeedtestQueueItemDTO,
  SpeedtestQueueStateDTO,
  SpeedtestRunDTO,
  SpeedtestRunFilter,
  SpeedtestScheduleDTO,
  SpeedtestV2Progress,
} from './speedtest-types';
import { SubscriptionsApi } from './bridge/subscription';
import { HostsApi } from './bridge/host';

type ProgressListener<T> = (ev: T) => void;

const speedtestProgressListeners = new Set<ProgressListener<SpeedtestV2Progress>>();
const speedtestQueueListeners = new Set<ProgressListener<SpeedtestQueueStateDTO>>();
const routeTraceListeners = new Set<ProgressListener<RouteTraceProgress>>();

const SAMPLE_PINGS = [
  34.2, 35.1, 33.8, 34.0, 35.4, 34.7, 33.9, 34.4, 36.2, 34.1,
  33.7, 34.5, 34.8, 35.0, 33.9, 34.3, 35.1, 34.2, 34.0, 34.6,
  33.8, 34.4, 35.3, 34.1, 33.9, 34.7, 34.5, 34.2, 33.8, 34.9,
  34.1, 34.3, 35.0, 34.4, 33.9, 34.2, 34.6, 34.1, 33.8, 34.3,
];

const SAMPLE_DOWN_TREND = [
  42.0, 96.5, 158.0, 214.5, 256.0, 281.4, 294.2, 302.8, 308.5, 311.0,
  314.2, 312.6, 315.8, 313.9, 316.1, 314.7, 315.2, 314.8, 315.5, 314.9,
  315.1, 314.6, 315.3, 315.0,
];

function createInitialRuns(): SpeedtestRunDTO[] {
  const now = Date.now();
  const dayTs = new Date(now - 6 * 3600 * 1000);
  dayTs.setHours(14, 20, 0, 0);
  const eveTs = new Date(now - 18 * 3600 * 1000);
  eveTs.setHours(21, 30, 0, 0);
  return [
    {
      id: 'spd_demo_day',
      nodeId: 'pnode_self_1',
      nodeName: 'JP-Tokyo-VLESS',
      hostId: 'jp-tokyo-01',
      sourceType: 'self_hosted',
      protocol: 'vless',
      chainSummary: 'JP-Tokyo-VLESS (VLESS)',
      triggerSource: 'manual',
      mode: 'single',
      targetGroup: 'cloudflare',
      uploadEnabled: false,
      physicalNic: 'Ethernet0',
      physicalIp: '192.168.1.18',
      reachable: true,
      idleRttMs: 34.3,
      jitterMs: 0.7,
      lossPct: 0,
      coldTtfbMs: 92,
      warmTtfbMs: 35,
      sustainedDownMbps: 314.8,
      loadedDownRttMs: 56.1,
      bufferbloatDownMs: 21.8,
      sustainedUpMbps: 0,
      loadedUpRttMs: 0,
      bufferbloatUpMs: 0,
      bytesUsed: 46_137_344,
      durationMs: 7400,
      pings: SAMPLE_PINGS,
      downTrend: SAMPLE_DOWN_TREND,
      upTrend: [],
      createdAt: dayTs.toISOString(),
    },
    {
      id: 'spd_demo_eve',
      nodeId: 'pnode_self_1',
      nodeName: 'JP-Tokyo-VLESS',
      hostId: 'jp-tokyo-01',
      sourceType: 'self_hosted',
      protocol: 'vless',
      chainSummary: 'JP-Tokyo-VLESS (VLESS)',
      triggerSource: 'cron',
      mode: 'single',
      targetGroup: 'cloudflare',
      uploadEnabled: false,
      physicalNic: 'Ethernet0',
      physicalIp: '192.168.1.18',
      reachable: true,
      idleRttMs: 36.8,
      jitterMs: 1.4,
      lossPct: 0,
      coldTtfbMs: 108,
      warmTtfbMs: 38,
      sustainedDownMbps: 278.4,
      loadedDownRttMs: 68.2,
      bufferbloatDownMs: 31.4,
      sustainedUpMbps: 0,
      loadedUpRttMs: 0,
      bufferbloatUpMs: 0,
      bytesUsed: 41_943_040,
      durationMs: 7800,
      pings: SAMPLE_PINGS.map((v) => Number((v + 2.5).toFixed(1))),
      downTrend: SAMPLE_DOWN_TREND.map((v) => Number((v * 0.88).toFixed(1))),
      upTrend: [],
      createdAt: eveTs.toISOString(),
    },
  ];
}

function createInitialSchedules(): SpeedtestScheduleDTO[] {
  return [
    {
      id: 'fls_speed_evening',
      slug: 'node-speedtest-scheduled',
      name: '晚高峰自建主力节点单线程巡检',
      cronExpr: '0 21 * * *',
      enabled: true,
      scopeMode: 'all_self_hosted',
      nodeIds: [],
      hostIds: [],
      mode: 'single',
      targetGroup: 'cloudflare',
      uploadEnabled: false,
      quotaBreakPct: 85,
      lastRunAt: new Date(Date.now() - 14 * 3600 * 1000).toISOString(),
      nextRunAt: new Date(Date.now() + 10 * 3600 * 1000).toISOString(),
    },
  ];
}

const SAMPLE_OUTBOUND_HOPS: RouteHopDTO[] = [
  { hop: 1, ip: '192.168.1.1', maskedIp: '192.168.*.*', rttMs: 0.8, lossPct: 0, asn: 'RFC1918', backbone: 'LAN_GW', backboneLabel: '本地网关', tier: 'local', icmpRateLimited: false, realBottleneck: false },
  { hop: 2, ip: '116.230.12.1', maskedIp: '116.230.*.*', rttMs: 4.6, lossPct: 0, asn: 'AS4812', backbone: 'ISP_EDGE', backboneLabel: '城域宽带', tier: 'local', icmpRateLimited: false, realBottleneck: false },
  { hop: 3, ip: '59.43.80.41', maskedIp: '59.43.*.*', rttMs: 7.2, lossPct: 0, asn: 'AS4809', backbone: 'CN2_GIA', backboneLabel: 'CN2 GIA', tier: 'premium', icmpRateLimited: false, realBottleneck: false },
  { hop: 4, ip: '59.43.187.110', maskedIp: '59.43.*.*', rttMs: 9.4, lossPct: 33.3, asn: 'AS4809', backbone: 'CN2_GIA', backboneLabel: 'CN2 GIA', tier: 'premium', icmpRateLimited: true, realBottleneck: false },
  { hop: 5, ip: '59.43.246.202', maskedIp: '59.43.*.*', rttMs: 34.1, lossPct: 0, asn: 'AS4809', backbone: 'CN2_GIA', backboneLabel: 'CN2 GIA', tier: 'premium', icmpRateLimited: false, realBottleneck: false },
  { hop: 6, ip: '203.104.101.25', maskedIp: '203.104.*.*', rttMs: 35.2, lossPct: 0, asn: 'DEST', backbone: 'TRANSIT', backboneLabel: '目标落地机房', tier: 'standard', icmpRateLimited: false, realBottleneck: false },
];

const SAMPLE_RETURN_HOPS: RouteHopDTO[] = [
  { hop: 1, ip: '203.104.101.1', maskedIp: '203.104.*.*', rttMs: 0.6, lossPct: 0, asn: 'ORIGIN', backbone: 'TRANSIT', backboneLabel: 'VPS 机房网关', tier: 'standard', icmpRateLimited: false, realBottleneck: false },
  { hop: 2, ip: '59.43.246.201', maskedIp: '59.43.*.*', rttMs: 2.1, lossPct: 0, asn: 'AS4809', backbone: 'CN2_GIA', backboneLabel: 'CN2 GIA', tier: 'premium', icmpRateLimited: false, realBottleneck: false },
  { hop: 3, ip: '59.43.138.58', maskedIp: '59.43.*.*', rttMs: 28.9, lossPct: 66.7, asn: 'AS4809', backbone: 'CN2_GIA', backboneLabel: 'CN2 GIA', tier: 'premium', icmpRateLimited: true, realBottleneck: false },
  { hop: 4, ip: '59.43.80.18', maskedIp: '59.43.*.*', rttMs: 31.4, lossPct: 0, asn: 'AS4809', backbone: 'CN2_GIA', backboneLabel: 'CN2 GIA', tier: 'premium', icmpRateLimited: false, realBottleneck: false },
  { hop: 5, ip: '116.230.12.1', maskedIp: '116.230.*.*', rttMs: 35.0, lossPct: 0, asn: 'AS4812', backbone: 'ISP_EDGE', backboneLabel: '城域宽带', tier: 'local', icmpRateLimited: false, realBottleneck: false },
];

let standaloneRuns: SpeedtestRunDTO[] = createInitialRuns();
let standaloneSchedules: SpeedtestScheduleDTO[] = createInitialSchedules();
let standaloneQueue: SpeedtestQueueStateDTO = { running: false, active: null, queued: [] };
let standaloneRouteRuns: RouteTraceRunDTO[] = [
  {
    id: 'rtr_demo_1',
    targetType: 'host',
    targetId: 'jp-tokyo-01',
    targetName: 'JP-Tokyo-01',
    targetAddress: '203.104.101.25',
    hostId: 'jp-tokyo-01',
    physicalNic: 'Ethernet0',
    canReturn: true,
    outboundGrade: 'CN2 GIA (AS4809)',
    returnGrade: 'CN2 GIA (AS4809)',
    outboundHops: SAMPLE_OUTBOUND_HOPS,
    returnHops: SAMPLE_RETURN_HOPS,
    summary: 'Outbound=CN2 GIA (AS4809) (6 hops) | Return=CN2 GIA (AS4809) (5 hops) | DirectRTT=35ms',
    directRttMs: 35,
    createdAt: new Date(Date.now() - 3600 * 1000).toISOString(),
  },
];
let standaloneAbortFlag = false;

export function resetStandaloneSpeedtestState(): void {
  standaloneRuns = createInitialRuns();
  standaloneSchedules = createInitialSchedules();
  standaloneQueue = { running: false, active: null, queued: [] };
  standaloneRouteRuns = standaloneRouteRuns.slice(0, 1);
  standaloneAbortFlag = false;
}

export function emitStandaloneSpeedtestProgress(ev: SpeedtestV2Progress): void {
  for (const fn of speedtestProgressListeners) fn(ev);
}

export function emitStandaloneSpeedtestQueue(st: SpeedtestQueueStateDTO): void {
  standaloneQueue = st;
  for (const fn of speedtestQueueListeners) fn(st);
}

export function emitStandaloneRouteTraceProgress(ev: RouteTraceProgress): void {
  for (const fn of routeTraceListeners) fn(ev);
}

export function subscribeStandaloneSpeedtestProgress(fn: ProgressListener<SpeedtestV2Progress>): () => void {
  speedtestProgressListeners.add(fn);
  return () => speedtestProgressListeners.delete(fn);
}

export function subscribeStandaloneSpeedtestQueue(fn: ProgressListener<SpeedtestQueueStateDTO>): () => void {
  speedtestQueueListeners.add(fn);
  return () => speedtestQueueListeners.delete(fn);
}

export function subscribeStandaloneRouteTraceProgress(fn: ProgressListener<RouteTraceProgress>): () => void {
  routeTraceListeners.add(fn);
  return () => routeTraceListeners.delete(fn);
}

export async function getQueueStateStandalone(): Promise<SpeedtestQueueStateDTO> {
  return {
    running: standaloneQueue.running,
    active: standaloneQueue.active ? { ...standaloneQueue.active } : null,
    queued: standaloneQueue.queued.map((q) => ({ ...q })),
  };
}

export async function runSpeedtestStandalone(req: RunSpeedtestRequest): Promise<SpeedtestRunDTO> {
  standaloneAbortFlag = false;
  const nodes = await SubscriptionsApi.listNodes().catch(() => []);
  const node = nodes.find((n) => n.id === req.nodeId);
  const nodeName = node?.name || req.nodeId;
  const protocol = node?.protocol || 'vless';
  const mode = req.mode === 'multi' ? 'multi' : 'single';
  const targetGroup = req.targetGroup || 'cloudflare';
  const uploadEnabled = Boolean(req.uploadEnabled);
  const jobId = `spdj_${Math.random().toString(36).slice(2, 9)}`;

  const activeItem: SpeedtestQueueItemDTO = {
    jobId,
    toolCallId: req.toolCallId,
    nodeId: req.nodeId,
    nodeName,
    hostId: node?.hostId,
    protocol,
    triggerSource: req.triggerSource || 'manual',
    mode,
    targetGroup,
    uploadEnabled,
    status: 'running',
    enqueuedAt: new Date().toISOString(),
  };

  emitStandaloneSpeedtestQueue({
    running: true,
    active: activeItem,
    queued: standaloneQueue.queued.filter((q) => q.nodeId !== req.nodeId),
  });

  emitStandaloneSpeedtestProgress({
    jobId,
    toolCallId: req.toolCallId,
    nodeId: req.nodeId,
    nodeName,
    hostId: node?.hostId,
    protocol,
    triggerSource: activeItem.triggerSource,
    mode,
    targetGroup,
    uploadEnabled,
    phase: 'download',
    progressPct: 60,
    physicalNic: 'Ethernet0',
    idleRttMs: 34.2,
    jitterMs: 0.8,
    lossPct: 0,
    coldTtfbMs: 88,
    warmTtfbMs: 35,
    sustainedDownMbps: mode === 'multi' ? 492.4 : 318.6,
    loadedDownRttMs: 55.4,
    sustainedUpMbps: 0,
    loadedUpRttMs: 0,
    bytesUsed: 25_165_824,
    durationMs: 3200,
    pings: SAMPLE_PINGS,
    downTrend: SAMPLE_DOWN_TREND.slice(0, 14),
  });

  await new Promise((r) => setTimeout(r, 25));

  if (standaloneAbortFlag) {
    emitStandaloneSpeedtestQueue({ running: false, active: null, queued: [] });
    throw new Error('speedtest cancelled');
  }

  const downMbps = mode === 'multi' ? 512.4 : 321.5;
  const upMbps = uploadEnabled ? 118.2 : 0;
  const run: SpeedtestRunDTO = {
    id: `spd_${Math.random().toString(36).slice(2, 10)}`,
    jobId,
    nodeId: req.nodeId,
    nodeName,
    hostId: node?.hostId || '',
    sourceType: node?.sourceType || 'self_hosted',
    protocol,
    chainSummary: `${nodeName} (${protocol.toUpperCase()})`,
    triggerSource: activeItem.triggerSource,
    mode,
    targetGroup,
    uploadEnabled,
    physicalNic: 'Ethernet0',
    physicalIp: '192.168.1.18',
    reachable: true,
    idleRttMs: 34.2,
    jitterMs: 0.8,
    lossPct: 0,
    coldTtfbMs: 88,
    warmTtfbMs: 35,
    sustainedDownMbps: downMbps,
    loadedDownRttMs: 55.4,
    bufferbloatDownMs: 21.2,
    sustainedUpMbps: upMbps,
    loadedUpRttMs: uploadEnabled ? 61.0 : 0,
    bufferbloatUpMs: uploadEnabled ? 26.8 : 0,
    bytesUsed: uploadEnabled ? 68_157_440 : 44_040_192,
    durationMs: 7200,
    pings: SAMPLE_PINGS,
    downTrend: SAMPLE_DOWN_TREND,
    upTrend: uploadEnabled ? [24, 58, 92, 114, 118, 119, 118] : [],
    createdAt: new Date().toISOString(),
  };

  standaloneRuns = [run, ...standaloneRuns];

  emitStandaloneSpeedtestProgress({
    jobId,
    toolCallId: req.toolCallId,
    nodeId: req.nodeId,
    nodeName,
    hostId: node?.hostId,
    protocol,
    triggerSource: activeItem.triggerSource,
    mode,
    targetGroup,
    uploadEnabled,
    phase: 'done',
    progressPct: 100,
    physicalNic: 'Ethernet0',
    idleRttMs: run.idleRttMs,
    jitterMs: run.jitterMs,
    lossPct: 0,
    coldTtfbMs: run.coldTtfbMs,
    warmTtfbMs: run.warmTtfbMs,
    sustainedDownMbps: run.sustainedDownMbps,
    loadedDownRttMs: run.loadedDownRttMs,
    sustainedUpMbps: run.sustainedUpMbps,
    loadedUpRttMs: run.loadedUpRttMs,
    bytesUsed: run.bytesUsed,
    durationMs: run.durationMs,
    pings: run.pings,
    downTrend: run.downTrend,
    upTrend: run.upTrend,
    earlyStopped: true,
  });

  emitStandaloneSpeedtestQueue({
    running: false,
    active: null,
    queued: standaloneQueue.queued,
  });

  return run;
}

export async function enqueueSpeedtestsStandalone(req: EnqueueSpeedtestsRequest): Promise<SpeedtestQueueStateDTO> {
  const ids = (req.nodeIds || []).filter(Boolean);
  if (ids.length === 0) return getQueueStateStandalone();
  const queuedItems: SpeedtestQueueItemDTO[] = ids.slice(1).map((nid, idx) => ({
    jobId: `spdj_q${idx}_${nid}`,
    nodeId: nid,
    nodeName: nid,
    protocol: 'vless',
    triggerSource: req.triggerSource || 'manual',
    mode: req.mode === 'multi' ? 'multi' : 'single',
    targetGroup: req.targetGroup || 'cloudflare',
    uploadEnabled: Boolean(req.uploadEnabled),
    status: 'queued',
    enqueuedAt: new Date().toISOString(),
  }));
  standaloneQueue = {
    running: true,
    active: {
      jobId: `spdj_act_${ids[0]}`,
      nodeId: ids[0],
      nodeName: ids[0],
      protocol: 'vless',
      triggerSource: req.triggerSource || 'manual',
      mode: req.mode === 'multi' ? 'multi' : 'single',
      targetGroup: req.targetGroup || 'cloudflare',
      uploadEnabled: Boolean(req.uploadEnabled),
      status: 'running',
      enqueuedAt: new Date().toISOString(),
    },
    queued: queuedItems,
  };
  emitStandaloneSpeedtestQueue(standaloneQueue);
  void (async () => {
    for (const nid of ids) {
      if (standaloneAbortFlag) break;
      await runSpeedtestStandalone({
        nodeId: nid,
        mode: req.mode,
        targetGroup: req.targetGroup,
        uploadEnabled: req.uploadEnabled,
        triggerSource: req.triggerSource,
      }).catch(() => {});
    }
  })();
  return getQueueStateStandalone();
}

export async function cancelSpeedtestStandalone(jobOrNodeId?: string): Promise<SpeedtestQueueStateDTO> {
  if (jobOrNodeId !== undefined) {
    standaloneAbortFlag = true;
  } else {
    standaloneAbortFlag = true;
  }
  emitStandaloneSpeedtestQueue({ running: false, active: null, queued: [] });
  return getQueueStateStandalone();
}

export async function listSpeedtestRunsStandalone(filter?: SpeedtestRunFilter): Promise<SpeedtestRunDTO[]> {
  let list = [...standaloneRuns];
  if (filter?.nodeId) list = list.filter((r) => r.nodeId === filter.nodeId);
  if (filter?.hostId) list = list.filter((r) => r.hostId === filter.hostId);
  if (filter?.mode) list = list.filter((r) => r.mode === filter.mode);
  return list.slice(0, filter?.limit || 50);
}

export async function getSpeedtestAnalyticsStandalone(nodeId?: string, hostId?: string): Promise<SpeedtestAnalyticsDTO> {
  const runs = await listSpeedtestRunsStandalone({ nodeId, hostId, limit: 100 });
  const day = runs.filter((r) => {
    const h = new Date(r.createdAt).getHours();
    return h >= 8 && h < 20;
  });
  const eve = runs.filter((r) => {
    const h = new Date(r.createdAt).getHours();
    return h >= 20 && h <= 23;
  });
  const avg = (arr: SpeedtestRunDTO[]) =>
    arr.length ? Number((arr.reduce((acc, x) => acc + x.sustainedDownMbps, 0) / arr.length).toFixed(1)) : 0;
  const dayAvg = avg(day);
  const eveAvg = avg(eve);
  return {
    nodeId,
    hostId,
    totalRuns: runs.length,
    reachableRuns: runs.filter((r) => r.reachable).length,
    daytimeRuns: day.length,
    daytimeAvgMbps: dayAvg,
    eveningPeakRuns: eve.length,
    eveningPeakAvgMbps: eveAvg,
    eveningDropPct: dayAvg > 0 && eveAvg > 0 ? Number((((dayAvg - eveAvg) / dayAvg) * 100).toFixed(1)) : 0,
    medianIdleRttMs: runs[0]?.idleRttMs || 34.3,
    avgBufferbloatMs: runs[0]?.bufferbloatDownMs || 21.8,
    totalBytesUsed: runs.reduce((acc, r) => acc + r.bytesUsed, 0),
  };
}

export async function listSpeedtestSchedulesStandalone(): Promise<SpeedtestScheduleDTO[]> {
  return standaloneSchedules.map((s) => ({ ...s }));
}

export async function saveSpeedtestScheduleStandalone(inReq: SaveSpeedtestScheduleInput): Promise<SpeedtestScheduleDTO> {
  const id = inReq.id || `fls_${Math.random().toString(36).slice(2, 9)}`;
  const dto: SpeedtestScheduleDTO = {
    id,
    slug: 'node-speedtest-scheduled',
    name: inReq.name || '定时单线程测速',
    cronExpr: inReq.cronExpr || '0 21 * * *',
    enabled: inReq.enabled,
    scopeMode: inReq.scopeMode || 'all_self_hosted',
    nodeIds: inReq.nodeIds || [],
    hostIds: inReq.hostIds || [],
    mode: inReq.mode === 'multi' ? 'multi' : 'single',
    targetGroup: inReq.targetGroup || 'cloudflare',
    uploadEnabled: Boolean(inReq.uploadEnabled),
    quotaBreakPct: inReq.quotaBreakPct || 85,
    nextRunAt: new Date(Date.now() + 3600 * 1000).toISOString(),
    updatedAt: new Date().toISOString(),
  };
  const idx = standaloneSchedules.findIndex((s) => s.id === id);
  if (idx >= 0) standaloneSchedules[idx] = dto;
  else standaloneSchedules = [dto, ...standaloneSchedules];
  return dto;
}

export async function toggleSpeedtestScheduleStandalone(id: string, enabled: boolean): Promise<SpeedtestScheduleDTO> {
  const found = standaloneSchedules.find((s) => s.id === id);
  if (!found) throw new Error('schedule not found');
  found.enabled = enabled;
  return { ...found };
}

export async function deleteSpeedtestScheduleStandalone(id: string): Promise<void> {
  standaloneSchedules = standaloneSchedules.filter((s) => s.id !== id);
}

export async function listRouteTargetsStandalone(): Promise<RouteTargetDTO[]> {
  const [hosts, nodes] = await Promise.all([
    HostsApi.list().catch(() => []),
    SubscriptionsApi.listNodes().catch(() => []),
  ]);
  const out: RouteTargetDTO[] = [];
  for (const h of hosts) {
    const hNodes = nodes.filter((n) => n.hostId === h.id);
    const isBare = hNodes.length === 0;
    const latest = standaloneRouteRuns.find((r) => r.targetId === h.id);
    out.push({
      targetType: 'host',
      targetId: h.id,
      name: h.name,
      address: h.host,
      port: h.port || 22,
      region: h.region,
      provider: h.provider,
      sourceCategory: isBare ? 'bare_host' : 'self_hosted',
      hostId: h.id,
      nodeId: hNodes[0]?.id,
      protocol: hNodes[0]?.protocol,
      isBareHost: isBare,
      canReturn: true,
      nodeCount: hNodes.length,
      lastOutboundGrade: latest?.outboundGrade || (isBare ? '' : 'CN2 GIA (AS4809)'),
      lastReturnGrade: latest?.returnGrade || (isBare ? '' : 'CN2 GIA (AS4809)'),
      lastDirectRttMs: h.lastRttMs > 0 ? h.lastRttMs : 35,
      lastTestedAt: latest?.createdAt,
    });
  }
  for (const n of nodes) {
    if (n.sourceType === 'self_hosted' && n.hostId) continue;
    out.push({
      targetType: 'node',
      targetId: n.id,
      name: n.name,
      address: n.server,
      port: n.port,
      region: n.region,
      sourceCategory: 'external_node',
      nodeId: n.id,
      protocol: n.protocol,
      isBareHost: false,
      canReturn: false,
      nodeCount: 1,
      lastOutboundGrade: 'CT 163 (AS4134)',
      lastReturnGrade: 'NO_SSH',
      lastDirectRttMs: n.rttMs || 58,
    });
  }
  if (out.every((t) => !t.isBareHost)) {
    out.unshift({
      targetType: 'host',
      targetId: 'bare-us-lax-new',
      name: 'US-LAX-Bare-NewVPS',
      address: '142.171.88.19',
      port: 22,
      region: 'US',
      provider: 'DMIT',
      sourceCategory: 'bare_host',
      hostId: 'bare-us-lax-new',
      isBareHost: true,
      canReturn: true,
      nodeCount: 0,
      lastDirectRttMs: 138,
    });
  }
  return out;
}

export async function runRouteTraceStandalone(inReq: RunRouteTraceInput): Promise<RouteTraceRunDTO> {
  const targets = await listRouteTargetsStandalone();
  const tgt = targets.find((t) => t.targetId === inReq.targetId) || {
    targetType: inReq.targetType || 'host',
    targetId: inReq.targetId,
    name: inReq.targetId,
    address: '203.104.101.25',
    canReturn: !inReq.outboundOnly,
    hostId: inReq.targetId,
  };
  const runId = `rtr_${Math.random().toString(36).slice(2, 9)}`;
  const canReturn = Boolean(tgt.canReturn && !inReq.outboundOnly);

  emitStandaloneRouteTraceProgress({
    runId,
    toolCallId: inReq.toolCallId,
    targetType: tgt.targetType,
    targetId: tgt.targetId,
    targetName: tgt.name,
    targetAddress: tgt.address,
    hostId: tgt.hostId,
    phase: 'outbound',
    progressPct: 45,
    canReturn,
    outboundGrade: 'CN2 GIA (AS4809)',
    outboundHops: SAMPLE_OUTBOUND_HOPS.slice(0, 4),
    directRttMs: 35,
  });

  await new Promise((r) => setTimeout(r, 20));

  const dto: RouteTraceRunDTO = {
    id: runId,
    targetType: tgt.targetType,
    targetId: tgt.targetId,
    targetName: tgt.name,
    targetAddress: tgt.address,
    hostId: tgt.hostId,
    physicalNic: 'Ethernet0',
    canReturn,
    outboundGrade: 'CN2 GIA (AS4809)',
    returnGrade: canReturn ? 'CN2 GIA (AS4809)' : 'NO_SSH',
    outboundHops: inReq.returnOnly ? [] : SAMPLE_OUTBOUND_HOPS,
    returnHops: canReturn ? SAMPLE_RETURN_HOPS : [],
    summary: canReturn
      ? 'Outbound=CN2 GIA (AS4809) (6 hops) | Return=CN2 GIA (AS4809) (5 hops) | DirectRTT=35ms'
      : 'Outbound=CN2 GIA (AS4809) (6 hops) | Return=outbound-only (no SSH)',
    directRttMs: 35,
    createdAt: new Date().toISOString(),
  };
  standaloneRouteRuns = [dto, ...standaloneRouteRuns];

  emitStandaloneRouteTraceProgress({
    runId,
    toolCallId: inReq.toolCallId,
    targetType: dto.targetType,
    targetId: dto.targetId,
    targetName: dto.targetName,
    targetAddress: dto.targetAddress,
    hostId: dto.hostId,
    phase: 'done',
    progressPct: 100,
    canReturn: dto.canReturn,
    outboundGrade: dto.outboundGrade,
    returnGrade: dto.returnGrade,
    outboundHops: dto.outboundHops,
    returnHops: dto.returnHops,
    summary: dto.summary,
    directRttMs: dto.directRttMs,
  });

  return dto;
}

export async function listRouteTraceRunsStandalone(targetId?: string, hostId?: string, limit = 20): Promise<RouteTraceRunDTO[]> {
  let list = [...standaloneRouteRuns];
  if (targetId) list = list.filter((r) => r.targetId === targetId);
  if (hostId) list = list.filter((r) => r.hostId === hostId);
  return list.slice(0, limit);
}
