import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  HostsApi,
  LogsApi,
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
        data: { type: 'rh-cfsm-open-settings', userInitiated: true },
      }),
    );
    expect(onOpenProbeSettings).not.toHaveBeenCalled();

    // Unsolicited rh-cfsm-open-settings right after mount (e.g. theme boot /admin redirect
    // without any user click inside the iframe) must NEVER jump the user to Settings.
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeIframeWin as unknown as Window,
        data: { type: 'rh-cfsm-open-settings' },
      }),
    );
    expect(onOpenProbeSettings).not.toHaveBeenCalled();

    // Explicit userInitiated=false is always ignored even after interaction.
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeIframeWin as unknown as Window,
        data: { type: 'rh-cfsm-open-settings', userInitiated: false },
      }),
    );
    expect(onOpenProbeSettings).not.toHaveBeenCalled();

    // Explicit user-initiated click on an in-panel /admin link opens Probe Hub Settings.
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeIframeWin as unknown as Window,
        data: { type: 'rh-cfsm-open-settings', userInitiated: true, source: 'admin_link' },
      }),
    );
    expect(onOpenProbeSettings).toHaveBeenCalledTimes(1);

    // Backwards-compatible legacy postMessage without userInitiated is allowed once the user
    // actually interacted with the iframe container.
    fireEvent.pointerDown(iframe.parentElement!);
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeIframeWin as unknown as Window,
        data: { type: 'rh-cfsm-open-settings' },
      }),
    );
    expect(onOpenProbeSettings).toHaveBeenCalledTimes(2);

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
      expect(screen.getByTestId('theme-store-count-badge').textContent).toContain('19 themes · 1 bundled');
    });
    expect(screen.queryByText('CFSM-Theme-Store')).not.toBeInTheDocument();

    expect(screen.getByTestId('theme-status-sao').textContent).toContain('Bundled Offline');
    expect(screen.getByTestId('theme-status-crt').textContent).toContain('On-Demand Fetch');
    expect(screen.getByTestId('theme-status-official-default').textContent).toContain('On-Demand Fetch');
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
    // Non-bundled 'crt' triggers one catalog refresh after local download to update its cached badge,
    // and rerendering with updated activeLocalTheme props must not trigger another fetch.
    expect(screen.getByTestId('theme-store-notice')).toBeInTheDocument();
    expect(listThemesSpy).toHaveBeenCalledTimes(2);
  });

  it('switches themes reliably on manual clicks via bottom-anchored popover, allows sync from custom theme, remounts clean iframe, and lets latest rapid click win', async () => {
    const hosts = [makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10', 'Japan')];
    vi.spyOn(HostsApi, 'list').mockResolvedValue(hosts);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue(makeRichSnapshot());
    vi.spyOn(ProbeApi, 'refreshMonitor').mockResolvedValue(makeRichSnapshot());

    const initialInfo: LocalPanelInfoDTO = {
      baseUrl: 'http://127.0.0.1:45123',
      token: 'tok',
      iframeUrl: 'http://127.0.0.1:45123/?rh_tok=tok&theme=custom&v=1#/',
      activeThemeId: 'custom',
      activeThemeUrl: 'https://github.com/example/custom-theme/tree/dist',
      configuredTheme: 'custom',
      siteTitle: 'RouteHelm Edge Grid',
      themeSource: 'cached',
      bundledThemes: STANDALONE_CFSM_THEMES.filter((t) => t.bundled).map((t) => t.id),
      cachedThemes: ['custom'],
      revision: 1,
    };
    vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue(initialInfo);

    const slowPulse: {
      resolve?: (value: Awaited<ReturnType<typeof ProbeApi.setLocalCFSMTheme>>) => void;
    } = {};
    const setLocalSpy = vi.spyOn(ProbeApi, 'setLocalCFSMTheme').mockImplementation((req) => {
      if (req.themeId === 'sync') {
        return Promise.resolve({
          applied: true,
          info: {
            ...initialInfo,
            iframeUrl: 'http://127.0.0.1:45123/?rh_tok=tok&theme=official-default&v=2#/',
            activeThemeId: 'official-default',
            activeThemeUrl: '',
            configuredTheme: 'sync',
            themeSource: 'official',
            revision: 2,
          },
          message: 'Switched to sync',
        });
      }
      if (req.themeId === 'glyphscape') {
        return Promise.resolve({
          applied: true,
          info: {
            ...initialInfo,
            iframeUrl: 'http://127.0.0.1:45123/?rh_tok=tok&theme=glyphscape&v=3#/',
            activeThemeId: 'glyphscape',
            activeThemeUrl: 'https://github.com/d0zingcat/CFSM-Theme-Glyphscape/tree/dist',
            configuredTheme: 'glyphscape',
            themeSource: 'bundled',
            revision: 3,
          },
          message: 'Switched to Glyphscape',
        });
      }
      if (req.themeId === 'pulse') {
        return new Promise((resolve) => {
          slowPulse.resolve = resolve;
        });
      }
      return Promise.resolve({
        applied: true,
        info: {
          ...initialInfo,
          iframeUrl: 'http://127.0.0.1:45123/?rh_tok=tok&theme=crt&v=4#/',
          activeThemeId: 'crt',
          activeThemeUrl: 'https://github.com/huilang-me/CFSM-CRT/tree/dist',
          configuredTheme: 'crt',
          themeSource: 'bundled',
          revision: 4,
        },
        message: 'Switched to CRT',
      });
    });

    const baseSettings = defaultSettings();
    render(<MonitorDashboard locale="en-US" settings={baseSettings} />);

    await waitFor(() => {
      expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute(
        'src',
        'http://127.0.0.1:45123/?rh_tok=tok&theme=custom&v=1#/',
      );
    });
    const iframeBefore = screen.getByTestId('cfsm-panel-iframe');

    // 1. Open popover via manual click -> iframe gets pointer-events-none so outside clicks work,
    // and clicking "Follow Cloud Theme" (sync) works even when configuredTheme === 'custom'.
    fireEvent.click(screen.getByTestId('monitor-skin-select'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-skin-popover')).toBeInTheDocument();
    });
    expect(screen.getByTestId('cfsm-panel-iframe').className).toContain('pointer-events-none');
    expect(screen.getByTestId('monitor-skin-option-sync')).toHaveAttribute('aria-selected', 'false');

    fireEvent.click(screen.getByTestId('monitor-skin-option-sync'));
    await waitFor(() => {
      expect(setLocalSpy).toHaveBeenCalledWith(
        expect.objectContaining({ themeId: 'sync', persist: true }),
      );
      expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute(
        'data-active-cfsm-theme',
        'official-default',
      );
    });
    const iframeAfterSync = screen.getByTestId('cfsm-panel-iframe');
    expect(iframeAfterSync).not.toBe(iframeBefore);
    expect(iframeAfterSync.className).not.toContain('pointer-events-none');

    // 2. Manually click a lower theme in the list (glyphscape).
    fireEvent.click(screen.getByTestId('monitor-skin-select'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-skin-option-glyphscape')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('monitor-skin-option-glyphscape'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute(
        'data-active-cfsm-theme',
        'glyphscape',
      );
    });

    // 3. Rapid manual click while a slow on-demand theme ('pulse') is still in flight:
    // the second manual click ('crt') must win and ignore the stale 'pulse' resolution.
    fireEvent.click(screen.getByTestId('monitor-skin-select'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-skin-option-pulse')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('monitor-skin-option-pulse'));
    await waitFor(() => {
      expect(setLocalSpy).toHaveBeenCalledWith(
        expect.objectContaining({ themeId: 'pulse', persist: true }),
      );
    });

    fireEvent.click(screen.getByTestId('monitor-skin-select'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-skin-option-crt')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('monitor-skin-option-crt'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute('data-active-cfsm-theme', 'crt');
    });

    // Now resolve the superseded 'pulse' call; active theme must stay 'crt'!
    slowPulse.resolve?.({
      applied: true,
      info: {
        ...initialInfo,
        iframeUrl: 'http://127.0.0.1:45123/?rh_tok=tok&theme=pulse&v=5#/',
        activeThemeId: 'pulse',
        configuredTheme: 'pulse',
        themeSource: 'cached',
        revision: 5,
      },
      message: 'Late pulse',
    });
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute('data-active-cfsm-theme', 'crt');
    expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute(
      'src',
      'http://127.0.0.1:45123/?rh_tok=tok&theme=crt&v=4#/',
    );
  });

  it('paints built-in 19-theme catalog immediately in CloudThemeStoreDialog and preserves manual card clicks while listCFSMThemes resolves', async () => {
    const deferredThemes: {
      resolve?: (v: Awaited<ReturnType<typeof ProbeApi.listCFSMThemes>>) => void;
    } = {};
    vi.spyOn(ProbeApi, 'listCFSMThemes').mockImplementation(
      () =>
        new Promise((resolve) => {
          deferredThemes.resolve = resolve;
        }),
    );

    render(
      <CloudThemeStoreDialog
        open
        locale="en-US"
        activeLocalTheme="official-default"
        activeLocalThemeId="official-default"
        onOpenChange={() => {}}
      />,
    );

    // Built-in catalog renders immediately without waiting for network listCFSMThemes().
    expect(screen.getByTestId('theme-store-grid')).toBeInTheDocument();
    expect(screen.getByTestId('theme-store-count-badge').textContent).toContain('19 themes');

    // User manually clicks 'crt' card while remote catalog is still in flight.
    fireEvent.click(screen.getByTestId('theme-card-crt'));
    expect(screen.getByTestId('theme-card-crt')).toHaveAttribute('data-selected', 'true');

    // When listCFSMThemes resolves, it must NOT overwrite the user's manual selection.
    deferredThemes.resolve?.({
      panelUrl: 'https://panel.example.com',
      activeThemeUrl: '',
      activeThemeName: 'Official Default',
      defaultThemeUrl: '',
      siteTitle: 'My Fleet',
      catalogSource: 'panel',
      canManage: true,
      themes: STANDALONE_CFSM_THEMES,
    });

    await waitFor(() => {
      expect(screen.getByTestId('theme-store-active-name')).toBeInTheDocument();
    });
    expect(screen.getByTestId('theme-card-crt')).toHaveAttribute('data-selected', 'true');
  });

  it('recovers once on rh-cfsm-admin-redirect-blocked without jumping to Settings or looping infinitely', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue([]);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue(makeRichSnapshot());
    const panelInfo: LocalPanelInfoDTO = {
      baseUrl: 'http://127.0.0.1:45555',
      token: 'tok-fresh',
      iframeUrl: 'http://127.0.0.1:45555/?rh_tok=tok-fresh&theme=official-default&v=1#/',
      activeThemeId: 'official-default',
      activeThemeUrl: '',
      configuredTheme: 'official-default',
      siteTitle: 'RouteHelm Status',
      themeSource: 'official',
      bundledThemes: ['official-default'],
      cachedThemes: [],
      revision: 1,
    };
    const getInfoSpy = vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue(panelInfo);
    const onOpenProbeSettings = vi.fn();

    render(
      <MonitorDashboard
        locale="en-US"
        settings={defaultSettings()}
        onOpenProbeSettings={onOpenProbeSettings}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute('src', panelInfo.iframeUrl);
    });

    const iframe1 = screen.getByTestId('cfsm-panel-iframe') as HTMLIFrameElement;
    const fakeWin1 = { postMessage: vi.fn() };
    Object.defineProperty(iframe1, 'contentWindow', { configurable: true, value: fakeWin1 });

    // First blocked auto-redirect triggers a single non-navigating recovery reload.
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeWin1 as unknown as Window,
        data: { type: 'rh-cfsm-admin-redirect-blocked', source: 'admin_redirect' },
      }),
    );

    await waitFor(() => {
      expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute(
        'src',
        'http://127.0.0.1:45555/?rh_tok=tok-fresh&theme=official-default&v=1&_r=1#/',
      );
    });
    expect(onOpenProbeSettings).not.toHaveBeenCalled();
    expect(getInfoSpy).toHaveBeenCalledTimes(2);

    // A second blocked redirect on the same base URL must NOT loop infinitely or jump to Settings.
    const iframe2 = screen.getByTestId('cfsm-panel-iframe') as HTMLIFrameElement;
    const fakeWin2 = { postMessage: vi.fn() };
    Object.defineProperty(iframe2, 'contentWindow', { configurable: true, value: fakeWin2 });
    window.dispatchEvent(
      new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeWin2 as unknown as Window,
        data: { type: 'rh-cfsm-admin-redirect-blocked', source: 'admin_redirect' },
      }),
    );
    await new Promise((r) => setTimeout(r, 20));
    expect(onOpenProbeSettings).not.toHaveBeenCalled();
    expect(getInfoSpy).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute(
      'src',
      'http://127.0.0.1:45555/?rh_tok=tok-fresh&theme=official-default&v=1&_r=1#/',
    );
  });

  it('excludes unprobed SSH hosts from header KPI count and monitored Quick Ops list while retaining probed online, probed offline, and remote servers', async () => {
    const hosts = [
      makeHost('ssh-only-01', 'SSH Only Frankfurt', '198.51.100.11', 'Germany', { status: 'online' }),
      makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10', 'Japan', { status: 'online' }),
      makeHost('sg-off-01', 'SG-Offline-01', '198.51.100.30', 'Singapore', { status: 'offline' }),
    ];
    const baseSnap = makeRichSnapshot();
    const snap: MonitorSnapshotDTO = {
      ...baseSnap,
      status: { ...baseSnap.status, onlineHosts: 2, totalHosts: 3 },
      frames: [
        baseSnap.frames[0], // jp-01 online
        {
          ...baseSnap.frames[0],
          hostId: 'sg-off-01',
          online: false,
          cpuPct: 0,
          netRxBps: 0,
          netTxBps: 0,
          sparkline: [],
        },
      ],
      panelServers: [
        {
          serverId: 'remote-hk-01',
          name: 'Remote HK 01',
          ip: '198.51.100.88',
          os: 'Debian 12',
          arch: 'amd64',
          region: 'HK',
          online: true,
          cpuPct: 12,
          memPct: 20,
          memUsedMb: 400,
          memTotalMb: 2048,
          diskUsedPct: 15,
          netInSpeed: 100_000,
          netOutSpeed: 50_000,
          lastUpdated: baseSnap.frames[0].reportedAt,
        },
      ],
    };

    vi.spyOn(HostsApi, 'list').mockResolvedValue(hosts);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue(snap);
    vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue({
      baseUrl: '',
      token: '',
      iframeUrl: '/__cfsm_preview/official-default/?v=1',
      activeThemeId: 'official-default',
      activeThemeUrl: '',
      configuredTheme: 'official-default',
      siteTitle: 'RouteHelm',
      themeSource: 'official',
      bundledThemes: ['official-default'],
      cachedThemes: [],
      revision: 1,
    });

    render(<MonitorDashboard locale="en-US" settings={defaultSettings()} />);

    // 2 online (jp-01, remote-hk-01) / 3 monitored (jp-01, sg-off-01, remote-hk-01); ssh-only-01 is excluded!
    await waitFor(() => {
      expect(screen.getByTestId('monitor-online-badge').textContent).toBe('2/3');
    });

    fireEvent.click(screen.getByTestId('monitor-quick-ops-btn'));

    await waitFor(() => {
      expect(screen.getByTestId('quick-ops-item-jp-01')).toBeInTheDocument();
      expect(screen.getByTestId('quick-ops-item-sg-off-01')).toBeInTheDocument();
      expect(screen.getByTestId('quick-ops-item-remote-hk-01')).toBeInTheDocument();
    });
    expect(screen.queryByTestId('quick-ops-item-ssh-only-01')).not.toBeInTheDocument();
    expect(screen.getByTestId('quick-ops-deploy-ssh-only-01')).toBeInTheDocument();
  });

  it('auto-refreshes embedded CFSM iframe on probe:telemetry theme_synced events without overriding a newer manual switch', async () => {
    const subscribers: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((handler) => {
      subscribers.push(handler);
      return () => {
        const idx = subscribers.indexOf(handler);
        if (idx >= 0) subscribers.splice(idx, 1);
      };
    });

    vi.spyOn(HostsApi, 'list').mockResolvedValue([]);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    const baseSnap = makeRichSnapshot();
    const getSnapSpy = vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue({
      ...baseSnap,
      activeThemeName: 'Official Default',
      activeThemeUrl: '',
      siteTitle: 'Initial Title',
    });

    const initialInfo: LocalPanelInfoDTO = {
      baseUrl: 'http://127.0.0.1:45556',
      token: 'tok-sync',
      iframeUrl: 'http://127.0.0.1:45556/?rh_tok=tok-sync&theme=official-default&v=1#/',
      activeThemeId: 'official-default',
      activeThemeUrl: '',
      configuredTheme: 'sync',
      siteTitle: 'Initial Title',
      themeSource: 'official',
      bundledThemes: STANDALONE_CFSM_THEMES.filter((t) => t.bundled).map((t) => t.id),
      cachedThemes: [],
      revision: 1,
    };
    const syncedInfo: LocalPanelInfoDTO = {
      ...initialInfo,
      iframeUrl: 'http://127.0.0.1:45556/?rh_tok=tok-sync&theme=horizon&v=2#/',
      activeThemeId: 'horizon',
      activeThemeUrl: 'https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build',
      siteTitle: 'Cloud Synced Grid',
      themeSource: 'bundled',
      revision: 2,
    };
    const getInfoSpy = vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue(initialInfo);

    render(<MonitorDashboard locale="en-US" settings={defaultSettings()} />);

    await waitFor(() => {
      expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute('src', initialInfo.iframeUrl);
      expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute(
        'data-active-cfsm-theme',
        'official-default',
      );
    });

    // Backend cloud -> local auto-sync emits probe:telemetry(theme_synced).
    getInfoSpy.mockResolvedValue(syncedInfo);
    getSnapSpy.mockResolvedValue({
      ...baseSnap,
      activeThemeName: 'Horizon',
      activeThemeUrl: syncedInfo.activeThemeUrl,
      siteTitle: 'Cloud Synced Grid',
    });
    for (const sub of subscribers) {
      sub('probe:telemetry', { eventType: 'theme_synced', frames: [] });
    }

    await waitFor(() => {
      expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute('src', syncedInfo.iframeUrl);
      expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute(
        'data-active-cfsm-theme',
        'horizon',
      );
      expect(screen.getByTestId('monitor-site-title').textContent).toBe('Cloud Synced Grid');
    });

    // Stale theme_synced fetch resolving AFTER a manual user switch must NEVER revert the manual click!
    const deferredStaleInfo: { resolve?: (v: LocalPanelInfoDTO) => void } = {};
    getInfoSpy.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          deferredStaleInfo.resolve = resolve;
        }),
    );
    vi.spyOn(ProbeApi, 'setLocalCFSMTheme').mockResolvedValue({
      applied: true,
      info: {
        ...syncedInfo,
        iframeUrl: 'http://127.0.0.1:45556/?rh_tok=tok-sync&theme=crt&v=3#/',
        activeThemeId: 'crt',
        activeThemeUrl: 'https://github.com/huilang-me/CFSM-CRT/tree/dist',
        configuredTheme: 'crt',
        revision: 3,
      },
      message: 'Switched to CRT',
    });

    for (const sub of subscribers) {
      sub('probe:telemetry', { eventType: 'theme_synced', frames: [] });
    }
    fireEvent.click(screen.getByTestId('monitor-skin-select'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-skin-option-crt')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('monitor-skin-option-crt'));
    await waitFor(() => {
      expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute('data-active-cfsm-theme', 'crt');
    });

    deferredStaleInfo.resolve?.({
      ...syncedInfo,
      iframeUrl: 'http://127.0.0.1:45556/?rh_tok=tok-sync&theme=horizon&v=4#/',
      activeThemeId: 'horizon',
      revision: 4,
    });
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute('data-active-cfsm-theme', 'crt');
  });

  it('reuses backend-synced local panel info on CloudThemeStoreDialog cloud apply without echo setLocalCFSMTheme and updates cloud badge on theme_synced', async () => {
    const subscribers: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((handler) => {
      subscribers.push(handler);
      return () => {
        const idx = subscribers.indexOf(handler);
        if (idx >= 0) subscribers.splice(idx, 1);
      };
    });

    const horizonUrl = 'https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build';
    const crtUrl = 'https://github.com/huilang-me/CFSM-CRT/tree/dist';
    vi.spyOn(ProbeApi, 'listCFSMThemes').mockResolvedValue({
      panelUrl: 'https://panel.example.com',
      activeThemeUrl: '',
      activeThemeName: 'Official Default',
      defaultThemeUrl: '',
      siteTitle: 'Fleet',
      catalogSource: 'panel',
      canManage: true,
      themes: STANDALONE_CFSM_THEMES,
    });
    const applyCloudSpy = vi.spyOn(ProbeApi, 'applyCFSMTheme').mockResolvedValue({
      ok: true,
      activeThemeUrl: horizonUrl,
      activeThemeName: 'Horizon',
      defaultSaved: false,
      message: 'Applied Horizon',
    });
    const syncedLocalInfo: LocalPanelInfoDTO = {
      baseUrl: 'http://127.0.0.1:45557',
      token: 'tok-cloud',
      iframeUrl: 'http://127.0.0.1:45557/?rh_tok=tok-cloud&theme=horizon&v=2#/',
      activeThemeId: 'horizon',
      activeThemeUrl: horizonUrl,
      configuredTheme: 'sync',
      siteTitle: 'Fleet',
      themeSource: 'bundled',
      bundledThemes: STANDALONE_CFSM_THEMES.filter((t) => t.bundled).map((t) => t.id),
      cachedThemes: [],
      revision: 2,
    };
    vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue(syncedLocalInfo);
    const setLocalSpy = vi.spyOn(ProbeApi, 'setLocalCFSMTheme');
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue({
      ...makeRichSnapshot(),
      activeThemeName: 'CRT',
      activeThemeUrl: crtUrl,
      siteTitle: 'Fleet',
    });

    const onLocalThemeApplied = vi.fn();
    render(
      <CloudThemeStoreDialog
        open
        locale="en-US"
        activeLocalTheme="sync"
        activeLocalThemeId="official-default"
        onOpenChange={() => {}}
        onLocalThemeApplied={onLocalThemeApplied}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('theme-store-apply-btn')).not.toBeDisabled();
    });

    fireEvent.click(screen.getByTestId('theme-card-horizon'));
    fireEvent.click(screen.getByTestId('theme-store-apply-btn'));

    await waitFor(() => {
      expect(applyCloudSpy).toHaveBeenCalledTimes(1);
      expect(onLocalThemeApplied).toHaveBeenCalledWith(
        expect.objectContaining({
          applied: true,
          info: syncedLocalInfo,
        }),
      );
    });
    // Because backend ApplyCFSMTheme already synced local panel to horizon, no redundant setLocalCFSMTheme echo!
    expect(setLocalSpy).not.toHaveBeenCalled();

    // Background theme_synced updates cloud active badge live without clobbering user's selected card.
    for (const sub of subscribers) {
      sub('probe:telemetry', { eventType: 'theme_synced', frames: [] });
    }
    await waitFor(() => {
      expect(screen.getByTestId('theme-store-active-name').textContent).toBe('CRT');
    });
    expect(screen.getByTestId('theme-card-horizon')).toHaveAttribute('data-selected', 'true');
  });
});
