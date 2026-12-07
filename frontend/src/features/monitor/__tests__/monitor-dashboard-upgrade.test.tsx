import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  HostsApi,
  ProbeApi,
  SubscriptionsApi,
  type HostRecord,
  type LocalPanelInfoDTO,
  type MonitorSnapshotDTO,
} from '@/lib/bridge';
import { STANDALONE_CFSM_THEMES, resetStandaloneProbeState } from '@/lib/probe-standalone';
import { resetRuntimeStores } from '@/lib/runtime-stores';
import { defaultSettings } from '@/lib/settings-schema';
import { CloudThemeStoreDialog } from '../CloudThemeStoreDialog';
import {
  MonitorDashboard,
  appendReloadNonce,
  resetCachedLocalPanelInfo,
} from '../MonitorDashboard';
import { MonitorDetailDialog } from '../MonitorDetailDialog';
import { mapCloudThemeToSkin, resolveMonitorSkin } from '../monitorSkins';
import { buildMonitorFleet, groupMonitorItemsByRegion, sortMonitorItems } from '../monitorUtils';

function makeHost(
  id: string,
  name: string,
  ip: string,
  region: string,
  overrides: Partial<HostRecord> = {},
): HostRecord {
  return {
    id,
    name,
    host: ip,
    port: 22,
    username: 'root',
    credRef: '',
    hostKeyFp: '',
    tagsJson: '["prod"]',
    role: 'direct',
    provider: 'Vultr',
    region,
    expireDate: '2026-12-20',
    monthlyBwGb: 1000,
    usedBwGb: 120,
    status: 'online',
    lastRttMs: 32,
    factsJson:
      '{"os":"Debian GNU/Linux 12 (bookworm)","arch":"amd64","cpuCores":4,"ramTotalMb":4096,"diskTotalGb":80,"virt":"kvm"}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-04T00:00:00Z',
    ...overrides,
  };
}

function makeRichSnapshot(overrides: Partial<MonitorSnapshotDTO> = {}): MonitorSnapshotDTO {
  const now = Date.now();
  const ts1 = new Date(now - 24 * 60_000).toISOString();
  const ts2 = new Date(now - 8 * 60_000).toISOString();
  const ts3 = new Date(now - 1 * 60_000).toISOString();
  return {
    status: {
      configuredMode: 'cfsm',
      activeBackend: 'cfsm',
      activeEndpoint: 'https://panel.example.com',
      panelUrl: 'https://panel.example.com',
      protocol: 'cfsm',
      connectionState: 'connected',
      lastPushAt: ts3,
      onlineHosts: 2,
      totalHosts: 2,
      lastError: '',
      wsReconnectCount: 0,
    },
    frames: [
      {
        hostId: 'jp-01',
        reportedAt: ts3,
        online: true,
        uptimeSec: 172_800,
        cpuPct: 35,
        memUsedMb: 1024,
        memTotalMb: 4096,
        swapUsedMb: 128,
        diskUsedPct: 45,
        netRxBps: 2_500_000,
        netTxBps: 1_200_000,
        monthRxBytes: 200_000_000_000,
        monthTxBytes: 100_000_000_000,
        carrierRttMs: { CT: 36, CU: 42, CM: 48 },
        lossPct: 0,
        agentVersion: '1.3.0',
        sparkline: [
          { ts: ts1, CT: 40, CU: 44, CM: 52, cpuPct: 20, rxBps: 1_000_000, txBps: 500_000 },
          { ts: ts2, CT: 38, CU: 41, CM: 50, cpuPct: 30, rxBps: 1_800_000, txBps: 900_000 },
          { ts: ts3, CT: 36, CU: 42, CM: 48, cpuPct: 35, rxBps: 2_500_000, txBps: 1_200_000 },
        ],
      },
      {
        hostId: 'us-01',
        reportedAt: ts3,
        online: true,
        uptimeSec: 86_400,
        cpuPct: 88,
        memUsedMb: 3200,
        memTotalMb: 4096,
        swapUsedMb: 256,
        diskUsedPct: 72,
        netRxBps: 6_000_000,
        netTxBps: 3_000_000,
        monthRxBytes: 400_000_000_000,
        monthTxBytes: 250_000_000_000,
        carrierRttMs: { CT: 165, CU: 152, CM: 188 },
        lossPct: 1.5,
        agentVersion: '1.3.0',
        sparkline: [
          { ts: ts1, CT: 160, CU: 150, CM: 180, cpuPct: 75, rxBps: 4_000_000, txBps: 2_000_000 },
          { ts: ts3, CT: 165, CU: 152, CM: 188, cpuPct: 88, rxBps: 6_000_000, txBps: 3_000_000 },
        ],
      },
    ],
    panelServers: [
      {
        serverId: 'srv-jp-01',
        name: 'JP-Tokyo-01',
        ip: '198.51.100.10',
        region: 'Japan',
        online: true,
        cpuPct: 35,
        memUsedMb: 1024,
        memTotalMb: 4096,
        memPct: 25,
        diskUsedPct: 45,
        netInSpeed: 2_500_000,
        netOutSpeed: 1_200_000,
        lastUpdated: ts3,
        boundHostId: 'jp-01',
      },
      {
        serverId: 'srv-us-01',
        name: 'US-LosAngeles-01',
        ip: '198.51.100.20',
        region: 'United States',
        online: true,
        cpuPct: 88,
        memUsedMb: 3200,
        memTotalMb: 4096,
        memPct: 78,
        diskUsedPct: 72,
        netInSpeed: 6_000_000,
        netOutSpeed: 3_000_000,
        lastUpdated: ts3,
        boundHostId: 'us-01',
      },
    ],
    panelServersUpdatedAt: ts3,
    panelServersStale: false,
    syncing: false,
    activeThemeName: 'Horizon',
    activeThemeUrl: 'https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build',
    siteTitle: 'RouteHelm Edge Grid',
    seq: 42,
    ...overrides,
  };
}

describe('1:1 Embedded CF-Server-Monitor Shell, 19-Theme Store & Quick Ops', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
    resetCachedLocalPanelInfo();
    resetStandaloneProbeState();
    vi.restoreAllMocks();
  });

  it('preserves legacy skin helpers alongside canonical fleet metrics & region grouping', () => {
    expect(mapCloudThemeToSkin('', 'Official Default', 'official-default')).toBe('routehelm');
    expect(resolveMonitorSkin('crt', 'https://example.com/themes/horizon/index.html', 'Horizon')).toBe('crt');

    const fleet = buildMonitorFleet({
      hosts: [makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10', 'Tokyo')],
      telemetryByHost: {
        'srv-ext-sg': {
          hostId: 'srv-ext-sg',
          reportedAt: new Date().toISOString(),
          online: true,
          uptimeSec: 3600,
          cpuPct: 92,
          memUsedMb: 900,
          memTotalMb: 1000,
          swapUsedMb: 64,
          diskUsedPct: 55,
          netRxBps: 500_000,
          netTxBps: 250_000,
          monthRxBytes: 1_000_000,
          monthTxBytes: 500_000,
          carrierRttMs: { CT: 55, CU: 60, CM: 65 },
          lossPct: 0,
          agentVersion: '1.3.0',
          sparkline: [],
        },
      },
      panelServers: [
        {
          serverId: 'srv-ext-sg',
          name: 'SG-External',
          ip: '203.0.113.9',
          region: 'Singapore',
          online: false,
          cpuPct: 10,
          memUsedMb: 100,
          memTotalMb: 1000,
          memPct: 10,
          diskUsedPct: 20,
          netInSpeed: 1000,
          netOutSpeed: 1000,
          lastUpdated: '2026-12-01T00:00:00Z',
        },
      ],
      nodes: [],
      locale: 'en-US',
    });

    const unbound = fleet.allItems.find((it) => it.serverId === 'srv-ext-sg');
    expect(unbound?.online).toBe(true);
    expect(unbound?.memPct).toBeCloseTo(90, 1);
    expect(unbound?.regionCode).toBe('SG');

    const sortedDesc = sortMonitorItems(
      [
        { ...unbound!, key: 'a', name: 'A', diskUsedPct: 20 },
        { ...unbound!, key: 'b', name: 'B', diskUsedPct: 80 },
      ],
      'disk',
      'desc',
    );
    expect(sortedDesc.map((x) => x.key)).toEqual(['b', 'a']);

    const canonicalGroupsZh = groupMonitorItemsByRegion(
      [
        { ...unbound!, key: 'u1', name: 'US-MIA-01', regionCode: 'US', regionLabel: 'US-MIA' },
        { ...unbound!, key: 'd1', name: 'DE-FRA-01', regionCode: 'DE', regionLabel: 'DE' },
      ],
      '其他区域',
      'zh-CN',
    );
    expect(canonicalGroupsZh.find((g) => g.regionCode === 'US')?.label).toBe('美国');
    expect(canonicalGroupsZh.find((g) => g.regionCode === 'DE')?.label).toBe('德国');
  });

  it('renders full-bleed 1:1 CFSM iframe decoupled from RouteHelm skins, handles postMessage RPC & settings, and opens MonitorDetailDialog from Quick Ops', async () => {
    const hosts = [
      makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10', 'Japan'),
      makeHost('us-01', 'US-LosAngeles-01', '198.51.100.20', 'United States'),
    ];
    const panelInfo: LocalPanelInfoDTO = {
      baseUrl: '',
      token: '',
      iframeUrl: '/__cfsm_preview/horizon/?v=2',
      activeThemeId: 'horizon',
      activeThemeUrl: 'https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build',
      configuredTheme: 'horizon',
      siteTitle: 'RouteHelm Edge Grid',
      themeSource: 'bundled',
      bundledThemes: STANDALONE_CFSM_THEMES.filter((t) => t.bundled).map((t) => t.id),
      cachedThemes: [],
      revision: 2,
    };

    vi.spyOn(HostsApi, 'list').mockResolvedValue(hosts);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue(makeRichSnapshot());
    vi.spyOn(ProbeApi, 'refreshMonitor').mockResolvedValue(makeRichSnapshot());
    vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue(panelInfo);

    const onOpenProbeSettings = vi.fn();
    const onOpenHostSsh = vi.fn();
    const baseSettings = defaultSettings();
    const settings = {
      ...baseSettings,
      probeHub: {
        ...baseSettings.probeHub,
        mode: 'cfsm' as const,
        endpoint: 'https://panel.example.com',
        dashboardTheme: 'horizon',
      },
    };

    render(
      <MonitorDashboard
        locale="en-US"
        settings={settings}
        onOpenProbeSettings={onOpenProbeSettings}
        onOpenHostSsh={onOpenHostSsh}
      />,
    );

    const dashboard = screen.getByTestId('monitor-dashboard');
    expect(dashboard).not.toHaveAttribute('data-monitor-skin');

    await waitFor(() => {
      expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute(
        'src',
        '/__cfsm_preview/horizon/?v=2',
      );
      expect(screen.getByTestId('monitor-site-title').textContent).toBe('RouteHelm Edge Grid');
      expect(screen.getByTestId('monitor-online-badge').textContent).toBe('2/2');
    });

    const iframe = screen.getByTestId('cfsm-panel-iframe') as HTMLIFrameElement;
    const fakeIframeWin = { postMessage: vi.fn() };
    Object.defineProperty(iframe, 'contentWindow', {
      configurable: true,
      value: fakeIframeWin,
    });

    expect(appendReloadNonce('http://127.0.0.1:9999/?rh_tok=abc&v=1#/', 2)).toBe(
      'http://127.0.0.1:9999/?rh_tok=abc&v=1&_r=2#/',
    );
    expect(appendReloadNonce('/__cfsm_preview/crt/#/', 1)).toBe('/__cfsm_preview/crt/?_r=1#/');

    window.dispatchEvent(
      new MessageEvent('message', {
        origin: 'https://evil.example',
        source: fakeIframeWin as unknown as Window,
        data: { type: 'rh-cfsm-open-settings' },
      }),
    );
    expect(onOpenProbeSettings).not.toHaveBeenCalled();

    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeIframeWin as unknown as Window,
        data: { type: 'rh-cfsm-open-settings' },
      }),
    );
    expect(onOpenProbeSettings).toHaveBeenCalledTimes(1);

    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeIframeWin as unknown as Window,
        data: { type: 'rh-cfsm-rpc', id: 'rpc_99', method: 'GET', path: '/api/servers' },
      }),
    );
    expect(fakeIframeWin.postMessage).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'rh-cfsm-rpc-response',
        id: 'rpc_99',
        status: 200,
      }),
      window.location.origin,
    );

    fireEvent.click(screen.getByTestId('monitor-quick-ops-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('quick-ops-detail-jp-01')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('quick-ops-ssh-jp-01'));
    expect(onOpenHostSsh).toHaveBeenCalledWith('jp-01');

    fireEvent.click(screen.getByTestId('monitor-quick-ops-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('quick-ops-detail-jp-01')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('quick-ops-detail-jp-01'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-detail-dialog')).toBeInTheDocument();
    });
  });

  it('renders interactive MonitorDetailDialog with Prev/Next navigation, window toggle, hover crosshair, and Copy SSH', async () => {
    const hosts = [
      makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10', 'Japan'),
      makeHost('us-01', 'US-LosAngeles-01', '198.51.100.20', 'United States'),
    ];
    const snap = makeRichSnapshot();
    const fleet = buildMonitorFleet({
      hosts,
      telemetryByHost: Object.fromEntries(snap.frames.map((f) => [f.hostId, f])),
      panelServers: snap.panelServers,
      nodes: [],
      locale: 'en-US',
    });

    const onSelectItem = vi.fn();
    render(
      <MonitorDetailDialog
        item={fleet.allItems[0]}
        items={fleet.allItems}
        skin="lumina"
        panelUrl="https://panel.example.com"
        locale="en-US"
        onClose={() => {}}
        onSelectItem={onSelectItem}
      />,
    );

    expect(screen.getByTestId('monitor-detail-dialog')).toHaveAttribute('data-monitor-skin', 'lumina');
    expect(screen.getByTestId('monitor-detail-copy-ssh-btn')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('monitor-detail-next-btn'));
    expect(onSelectItem).toHaveBeenCalledWith(fleet.allItems[1].key);

    fireEvent.click(screen.getByTestId('rtt-chart-window-15m'));
    expect(screen.getByTestId('rtt-chart-window-15m')).toHaveAttribute('aria-pressed', 'true');

    const rttCanvas = screen.getByTestId('rtt-chart-canvas');
    Object.defineProperty(rttCanvas, 'getBoundingClientRect', {
      value: () => ({ left: 0, width: 640, top: 0, height: 132, right: 640, bottom: 132 }),
    });
    fireEvent.mouseMove(rttCanvas, { clientX: 200 });
    await waitFor(() => {
      expect(screen.getByTestId('rtt-chart-tooltip')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('rtt-legend-ct'));
    expect(screen.getByTestId('rtt-legend-ct')).toHaveAttribute('aria-pressed', 'false');
  });

  it('lists all 19 real CFSM themes in CloudThemeStoreDialog with status/license badges and applies locally without remote Cloudflare Worker', async () => {
    const listThemesSpy = vi.spyOn(ProbeApi, 'listCFSMThemes').mockResolvedValue({
      panelUrl: '',
      activeThemeUrl: '',
      activeThemeName: 'Official Default',
      defaultThemeUrl: '',
      siteTitle: '',
      catalogSource: 'builtin',
      canManage: false,
      themes: STANDALONE_CFSM_THEMES,
    });

    const setLocalSpy = vi.spyOn(ProbeApi, 'setLocalCFSMTheme').mockResolvedValue({
      applied: true,
      info: {
        baseUrl: '',
        token: '',
        iframeUrl: '/__cfsm_preview/crt/?v=2',
        activeThemeId: 'crt',
        activeThemeUrl: 'https://github.com/huilang-me/CFSM-CRT/tree/dist',
        configuredTheme: 'crt',
        siteTitle: '',
        themeSource: 'bundled',
        bundledThemes: STANDALONE_CFSM_THEMES.filter((t) => t.bundled).map((t) => t.id),
        cachedThemes: [],
        revision: 2,
      },
      message: 'Switched local probe panel to CRT',
    });

    const onLocalThemeApplied = vi.fn();
    const { rerender } = render(
      <CloudThemeStoreDialog
        open
        locale="en-US"
        activeLocalTheme="official-default"
        activeLocalThemeId="official-default"
        onOpenChange={() => {}}
        onLocalThemeApplied={onLocalThemeApplied}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('theme-store-count-badge').textContent).toContain('19 themes · 15 bundled');
    });

    expect(screen.getByTestId('theme-status-crt').textContent).toContain('Bundled Offline');
    expect(screen.getByTestId('theme-license-crt').textContent).toBe('MIT');
    expect(screen.getByTestId('theme-status-pulse').textContent).toContain('On-Demand Fetch');
    expect(screen.getByTestId('theme-store-apply-btn')).toBeDisabled();
    expect(screen.getByTestId('theme-store-apply-local-btn')).not.toBeDisabled();

    fireEvent.click(screen.getByTestId('theme-store-tag-terminal'));
    expect(screen.queryByTestId('theme-card-official-default')).not.toBeInTheDocument();
    expect(screen.getByTestId('theme-card-crt')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('theme-card-crt'));
    fireEvent.click(screen.getByTestId('theme-store-apply-local-btn'));

    await waitFor(() => {
      expect(setLocalSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          themeId: 'crt',
          themeUrl: 'https://github.com/huilang-me/CFSM-CRT/tree/dist',
          persist: true,
        }),
      );
      expect(onLocalThemeApplied).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('theme-store-notice')).toBeInTheDocument();
    });

    rerender(
      <CloudThemeStoreDialog
        open
        locale="en-US"
        activeLocalTheme="crt"
        activeLocalThemeId="crt"
        activeLocalThemeUrl="https://github.com/huilang-me/CFSM-CRT/tree/dist"
        onOpenChange={() => {}}
        onLocalThemeApplied={onLocalThemeApplied}
      />,
    );
    expect(screen.getByTestId('theme-store-notice')).toBeInTheDocument();
    expect(listThemesSpy).toHaveBeenCalledTimes(1);
  });
});
