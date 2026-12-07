import fs from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  CfsmVirtualWsHub,
  RH_CFSM_STANDALONE_THEME_OPTIONS_KEY,
  buildCFSMBatchUpdate,
  handleCfsmVirtualRpc,
  loadStandaloneThemeOptions,
  type CFSMBridgeContext,
  type CFSMHistoryMetricRow,
  type CFSMServerRecord,
} from '../cfsmVirtualBridge';
import type { MonitorItem } from '../monitorUtils';

function makeMonitorItem(overrides: Partial<MonitorItem> = {}): MonitorItem {
  return {
    key: 'jp-tokyo-01',
    bound: true,
    hostId: 'jp-tokyo-01',
    serverId: 'jp-tokyo-01',
    nodes: [],
    name: 'Tokyo Edge 01',
    ip: '203.0.113.42',
    region: 'JP-TYO',
    regionCode: 'JP',
    regionLabel: 'JP-TYO',
    provider: 'DemoCloud',
    os: 'Debian GNU/Linux 12 (bookworm)',
    osShort: 'Debian 12',
    arch: 'amd64',
    virt: 'kvm',
    isSharedContainer: false,
    cpuCores: 2,
    agentVersion: '1.1.5',
    lastReportAt: '2026-12-01T06:55:00Z',
    online: true,
    hasTelemetry: true,
    cpuPct: 23.4,
    memPct: 25,
    memUsedMb: 512,
    memTotalMb: 2048,
    swapUsedMb: 64,
    diskUsedPct: 20,
    diskUsedGb: 8,
    diskTotalGb: 40,
    netRxBps: 4_800_000,
    netTxBps: 6_200_000,
    monthRxBytes: 142 * 1024 * 1024 * 1024,
    monthTxBytes: 170 * 1024 * 1024 * 1024,
    monthlyQuotaGb: 1000,
    quotaPct: 31.2,
    quotaWarn: false,
    expireDate: '2027-03-15',
    expireDaysLeft: 97,
    highLoad: false,
    hasWarning: false,
    uptimeSec: 18 * 86400,
    lossPct: 0.2,
    carrierRttMs: { CT: 41, CU: 37, CM: 48 },
    avgRttMs: 42,
    sparkline: [
      { ts: '2026-12-01T06:00:00Z', CT: 39, CU: 36, CM: 46, cpuPct: 20, rxBps: 4_000_000, txBps: 5_000_000 },
      { ts: '2026-12-01T06:05:00Z', CT: 41, CU: 37, CM: 48, cpuPct: 23.4, rxBps: 4_800_000, txBps: 6_200_000 },
    ],
    tags: ['direct', 'jp'],
    searchHaystack: 'tokyo edge 01 jp 203.0.113.42',
    ...overrides,
  };
}

function makeCtx(overrides: Partial<CFSMBridgeContext> = {}): CFSMBridgeContext {
  return {
    items: [
      makeMonitorItem(),
      makeMonitorItem({
        key: 'sg-offline-02',
        hostId: 'sg-offline-02',
        serverId: 'sg-offline-02',
        name: 'Singapore Offline 02',
        regionCode: 'SG',
        online: false,
        cpuPct: 0,
        netRxBps: 0,
        netTxBps: 0,
      }),
    ],
    activeThemeId: 'luminaplus',
    siteTitle: 'RouteHelm Edge Grid',
    locale: 'zh-CN',
    nowMs: 1_796_700_000_000,
    ...overrides,
  };
}

describe('cfsmVirtualBridge — Exact Upstream CF-Server-Monitor RPC & WS Contract', () => {
  afterEach(() => {
    window.localStorage.removeItem(RH_CFSM_STANDALONE_THEME_OPTIONS_KEY);
    vi.restoreAllMocks();
  });

  it('serves /api/config and persists per-theme /api/theme_options in localStorage', () => {
    const ctx = makeCtx();
    const cfgRes = handleCfsmVirtualRpc({ method: 'GET', path: '/api/config' }, ctx);
    expect(cfgRes.status).toBe(200);
    const cfg = cfgRes.body as Record<string, unknown>;
    expect(cfg.is_public).toBe(true);
    expect(cfg.authorization).toBe(true);
    expect(cfg.turnstile_enabled).toBe(false);
    expect(cfg.verified).toBe(true);
    expect(cfg.site_title).toBe('RouteHelm Edge Grid');
    expect(cfg.latency_window).toEqual({ points: 20, hours: 2 });

    const badOpt = handleCfsmVirtualRpc(
      { method: 'POST', path: '/api/theme_options', body: JSON.stringify({ theme_options: ['bad'] }) },
      ctx,
    );
    expect(badOpt.status).toBe(400);
    expect(badOpt.body).toEqual({ error: 'invalidThemeOptionsFormat' });

    const saveRes = handleCfsmVirtualRpc(
      {
        method: 'POST',
        path: '/api/theme_options',
        body: JSON.stringify({ theme_options: { layout: 'compact', showGlobe: true } }),
      },
      ctx,
    );
    expect(saveRes.status).toBe(200);
    expect(saveRes.body).toEqual({
      success: true,
      theme_options: { layout: 'compact', showGlobe: true },
      message: 'updateSuccess',
    });

    expect(loadStandaloneThemeOptions('luminaplus')).toEqual({
      layout: 'compact',
      showGlobe: true,
    });
    expect(loadStandaloneThemeOptions('crt')).toEqual({});

    const cfgAfter = handleCfsmVirtualRpc({ method: 'GET', path: '/api/config' }, ctx);
    expect((cfgAfter.body as Record<string, unknown>).theme_options).toEqual({
      layout: 'compact',
      showGlobe: true,
    });
  });

  it('serves /api/servers with exact CFSM units, fresh online timestamps, stats, regionStats, and sysConfig', () => {
    const ctx = makeCtx();
    const res = handleCfsmVirtualRpc({ method: 'GET', path: '/api/servers' }, ctx);
    expect(res.status).toBe(200);
    const body = res.body as {
      servers: CFSMServerRecord[];
      latestReportUpdates: Array<{ serverId: string; samples: Array<{ ts: number; data: Record<string, unknown> }> }>;
      stats: { total: number; online: number; offline: number; globalSpeedIn: number; globalSpeedOut: number };
      regionStats: Record<string, number>;
      sysConfig: Record<string, unknown>;
    };

    expect(body.servers).toHaveLength(2);
    const jp = body.servers[0];
    expect(jp.id).toBe('jp-tokyo-01');
    expect(jp.region).toBe('JP');
    expect(jp.billing_cycle).toBe('month');
    expect(jp.traffic_limit).toBe(1000);
    expect(jp.ram_total).toBe(2048);
    expect(jp.ram_used).toBe(512);
    expect(jp.disk_total).toBe(40 * 1024);
    expect(jp.disk_used).toBe(8 * 1024);
    expect(jp.last_updated).toBe(ctx.nowMs);
    expect(ctx.nowMs! - Number(jp.boot_time)).toBe(18 * 86400 * 1000);
    expect(jp.ping?.length).toBeGreaterThanOrEqual(12);
    expect(jp.loss?.length).toBeGreaterThanOrEqual(12);

    const sg = body.servers[1];
    expect(sg.is_online).toBe(false);
    expect(ctx.nowMs! - sg.last_updated).toBeGreaterThan(300_000);

    expect(body.stats.total).toBe(2);
    expect(body.stats.online).toBe(1);
    expect(body.stats.offline).toBe(1);
    expect(body.regionStats).toEqual({ JP: 1, SG: 1 });
    expect(body.latestReportUpdates).toHaveLength(2);
    expect(body.sysConfig.show_three_net_details).toBe(true);
  });

  it('serves /api/server, /api/history/all, and /theme catalog with 19 real themes', () => {
    const ctx = makeCtx();
    expect(handleCfsmVirtualRpc({ method: 'GET', path: '/api/server' }, ctx).status).toBe(400);
    expect(handleCfsmVirtualRpc({ method: 'GET', path: '/api/server?id=missing' }, ctx).status).toBe(404);

    const detailRes = handleCfsmVirtualRpc({ method: 'GET', path: '/api/server?id=jp-tokyo-01' }, ctx);
    expect(detailRes.status).toBe(200);
    const detail = detailRes.body as Record<string, unknown>;
    expect(detail.id).toBe('jp-tokyo-01');
    expect(detail.ping).toBeUndefined();
    expect(detail.loss).toBeUndefined();
    expect(detail.sysConfig).toEqual({ long_history_points: 120 });

    const histRes = handleCfsmVirtualRpc(
      { method: 'GET', path: '/api/history/all?id=jp-tokyo-01&hours=6' },
      ctx,
    );
    expect(histRes.status).toBe(200);
    const rows = histRes.body as CFSMHistoryMetricRow[];
    expect(rows.length).toBeGreaterThanOrEqual(24);
    expect(rows[rows.length - 1].timestamp).toBe(ctx.nowMs);
    expect(rows[0].ping_ct).toBeGreaterThan(0);

    const themeRes = handleCfsmVirtualRpc({ method: 'GET', path: '/theme' }, ctx);
    expect(themeRes.status).toBe(200);
    const catalog = themeRes.body as { schema: number; themes: Array<{ id: string; bundled: boolean }> };
    expect(catalog.schema).toBe(1);
    expect(catalog.themes).toHaveLength(19);
    expect(catalog.themes.filter((t) => t.bundled)).toHaveLength(15);
  });

  it('speaks exact CFSM WebSocket hello, subscribe, ping/pong, and filtered batchUpdate protocol', () => {
    const ctx = makeCtx();
    const hub = new CfsmVirtualWsHub();
    const posted: Array<Record<string, unknown>> = [];

    hub.open(
      { type: 'rh-cfsm-ws-open', wsId: 'ws_1', url: '/api/ws?subscribe=all' },
      (p) => posted.push(p),
      ctx.nowMs,
    );
    expect(posted[0]).toMatchObject({ type: 'rh-cfsm-ws-event', wsId: 'ws_1', event: 'open' });
    expect(posted[1]).toMatchObject({
      type: 'rh-cfsm-ws-event',
      wsId: 'ws_1',
      event: 'message',
      data: { type: 'hello', subscribed: 'all' },
    });

    hub.handleSend(
      {
        type: 'rh-cfsm-ws-send',
        wsId: 'ws_1',
        data: JSON.stringify({ type: 'subscribe', scope: 'all', ids: ['jp-tokyo-01'] }),
      },
      ctx,
    );
    expect(posted[2]).toMatchObject({
      event: 'message',
      data: { type: 'subscribed', subscribed: 'all', count: 1 },
    });

    hub.handleSend(
      {
        type: 'rh-cfsm-ws-send',
        wsId: 'ws_1',
        data: JSON.stringify({ type: 'ping', ts: 123456 }),
      },
      ctx,
    );
    expect(posted[3]).toMatchObject({
      event: 'message',
      data: { type: 'pong', ts: 123456 },
    });

    hub.broadcast(ctx, 2);
    const batch = posted[4].data as ReturnType<typeof buildCFSMBatchUpdate>;
    expect(batch.type).toBe('batchUpdate');
    expect(batch.updates).toHaveLength(1);
    expect(batch.updates[0].serverId).toBe('jp-tokyo-01');
    expect(batch.updates[0].samples[0].data.ram_total).toBe(2048);

    hub.close('ws_1');
    expect(hub.size()).toBe(0);
  });

  it('emits syntactically valid standalone preview shim JS parseable via new Function and enforces parent origin', () => {
    const viteCfgSrc = fs.readFileSync(
      path.resolve(__dirname, '../../../../vite.config.ts'),
      'utf8',
    );
    const fnStart = viteCfgSrc.indexOf('export function buildCfsmStandaloneShim(');
    const fnEnd = viteCfgSrc.indexOf('export function transformCfsmPreviewHtml(');
    expect(fnStart).toBeGreaterThan(-1);
    expect(fnEnd).toBeGreaterThan(fnStart);

    const fnJs = viteCfgSrc
      .slice(fnStart, fnEnd)
      .replace('export function buildCfsmStandaloneShim(themeId: string): string', 'function buildCfsmStandaloneShim(themeId)');
    const buildShim = new Function(`${fnJs}\nreturn buildCfsmStandaloneShim;`)() as (
      id: string,
    ) => string;

    const shimTag = buildShim('official-default');
    const match = /<script data-rh-cfsm-shim="standalone">([\s\S]*?)<\/script>/.exec(shimTag);
    expect(match?.[1]).toBeTruthy();
    expect(() => new Function(match![1])).not.toThrow();
    expect(match![1]).toContain('ev.source!==window.parent||ev.origin!==ORIGIN');
    expect(match![1]).toContain('postMessage(payload,ORIGIN)');
    expect(match![1]).toContain('/^#?\\/?admin(\\/|\\?|#|$)/i');
  });
});
