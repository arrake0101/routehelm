import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  HostsApi,
  ProbeApi,
  SubscriptionsApi,
  type HostRecord,
  type MonitorSnapshotDTO,
} from '@/lib/bridge';
import { resetRuntimeStores } from '@/lib/runtime-stores';
import { defaultSettings } from '@/lib/settings-schema';
import { CloudThemeStoreDialog } from '../CloudThemeStoreDialog';
import { MonitorDashboard } from '../MonitorDashboard';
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
    factsJson: '{"os":"Debian GNU/Linux 12 (bookworm)","arch":"amd64","cpuCores":4,"ramTotalMb":4096,"diskTotalGb":80,"virt":"kvm"}',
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
      onlineHosts: 3,
      totalHosts: 3,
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
    activeThemeUrl:
      'https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/main/themes/horizon/index.html',
    siteTitle: 'RouteHelm Edge Grid',
    seq: 42,
    ...overrides,
  };
}

describe('Probe Dashboard Multi-Theme 1:1 Engine & Interactive Upgrades', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
    vi.restoreAllMocks();
  });

  it('maps CFSM cloud themes 1:1 to scoped local skins and respects explicit overrides', () => {
    expect(mapCloudThemeToSkin('', 'Official Default', 'official-default')).toBe('routehelm');
    expect(
      mapCloudThemeToSkin(
        'https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/main/themes/luminaplus/index.html',
        'LuminaPlus',
        'luminaplus',
      ),
    ).toBe('lumina');
    expect(
      mapCloudThemeToSkin(
        'https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/main/themes/horizon/index.html',
        'Horizon',
        'horizon',
      ),
    ).toBe('horizon');
    expect(
      mapCloudThemeToSkin(
        'https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/main/themes/atlas/index.html',
        'Atlas',
        'atlas',
      ),
    ).toBe('atlas');
    expect(
      mapCloudThemeToSkin(
        'https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/main/themes/crt/index.html',
        'CRT Terminal',
        'crt',
      ),
    ).toBe('crt');

    expect(resolveMonitorSkin('sync', 'https://example.com/themes/horizon/index.html', 'Horizon')).toBe(
      'horizon',
    );
    expect(resolveMonitorSkin('crt', 'https://example.com/themes/horizon/index.html', 'Horizon')).toBe(
      'crt',
    );
  });

  it('fixes B4 live online/warning/memPct computation for unbound panel servers and enriches fleet KPIs', () => {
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
    expect(unbound).toBeDefined();
    expect(unbound?.online).toBe(true);
    expect(unbound?.memPct).toBeCloseTo(90, 1);
    expect(unbound?.highLoad).toBe(true);
    expect(unbound?.hasWarning).toBe(true);
    expect(unbound?.regionCode).toBe('SG');
    expect(fleet.kpis.onlineRatioPct).toBe(100);
    expect(fleet.kpis.warningCount).toBe(1);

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
        { ...unbound!, key: 'u2', name: 'US-LAX-02', regionCode: 'US', regionLabel: 'US-LAX' },
        { ...unbound!, key: 'd1', name: 'DE-FRA-01', regionCode: 'DE', regionLabel: 'DE' },
      ],
      '其他区域',
      'zh-CN',
    );
    expect(canonicalGroupsZh.find((g) => g.regionCode === 'US')?.label).toBe('美国');
    expect(canonicalGroupsZh.find((g) => g.regionCode === 'DE')?.label).toBe('德国');
  });

  it('syncs 1:1 horizon skin with radial gauges, siteTitle, region bar, group-by-region, NET sparkline, and sortable table', async () => {
    const hosts = [
      makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10', 'Japan'),
      makeHost('us-01', 'US-LosAngeles-01', '198.51.100.20', 'United States'),
    ];
    vi.spyOn(HostsApi, 'list').mockResolvedValue(hosts);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue(makeRichSnapshot());
    vi.spyOn(ProbeApi, 'refreshMonitor').mockResolvedValue(makeRichSnapshot());

    const onSaveDashboardLayout = vi.fn();
    const baseSettings = defaultSettings();
    const settings = {
      ...baseSettings,
      probeHub: {
        ...baseSettings.probeHub,
        mode: 'cfsm' as const,
        endpoint: 'https://panel.example.com',
        dashboardTheme: 'sync' as const,
      },
    };

    render(
      <MonitorDashboard
        locale="en-US"
        settings={settings}
        onSaveDashboardLayout={onSaveDashboardLayout}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('monitor-card-jp-01')).toBeInTheDocument();
      expect(screen.getByTestId('monitor-card-us-01')).toBeInTheDocument();
    });

    expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute('data-monitor-skin', 'horizon');
    expect(screen.getByTestId('monitor-site-title').textContent).toBe('RouteHelm Edge Grid');
    expect(screen.getByTestId('monitor-gauge-cpu-jp-01')).toBeInTheDocument();

    expect(screen.getByTestId('monitor-region-bar')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('monitor-region-JP'));
    expect(screen.getByTestId('monitor-card-jp-01')).toBeInTheDocument();
    expect(screen.queryByTestId('monitor-card-us-01')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('monitor-region-all'));
    expect(screen.getByTestId('monitor-card-us-01')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('monitor-group-region-toggle'));
    expect(screen.getByTestId('monitor-region-group-JP')).toBeInTheDocument();
    expect(screen.getByTestId('monitor-region-group-US')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('monitor-sparkline-net'));
    expect(screen.getByTestId('monitor-sparkline-net')).toHaveAttribute('aria-pressed', 'true');

    fireEvent.click(screen.getByTestId('monitor-kpi-warning-badge'));
    expect(screen.queryByTestId('monitor-card-jp-01')).not.toBeInTheDocument();
    expect(screen.getByTestId('monitor-card-us-01')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('monitor-filter-all'));
    fireEvent.click(screen.getByTestId('monitor-group-region-toggle'));
    fireEvent.click(screen.getByTestId('monitor-view-table'));
    expect(onSaveDashboardLayout).toHaveBeenCalledWith('table');
    expect(screen.getByTestId('monitor-fleet-table')).toBeInTheDocument();
    expect(screen.getByTestId('monitor-fleet-table').textContent).not.toContain('non-ascii-redacted');

    fireEvent.click(screen.getByTestId('monitor-table-sort-cpu'));
    const rows = screen.getAllByTestId(/^monitor-row-/);
    expect(rows[0]).toHaveAttribute('data-testid', 'monitor-row-us-01');
    fireEvent.click(screen.getByTestId('monitor-table-sort-cpu'));
    const rowsAsc = screen.getAllByTestId(/^monitor-row-/);
    expect(rowsAsc[0]).toHaveAttribute('data-testid', 'monitor-row-jp-01');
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

    fireEvent.click(screen.getByTestId('cpu-legend-tx'));
    expect(screen.getByTestId('cpu-legend-tx')).toHaveAttribute('aria-pressed', 'false');
  });

  it('supports search, tag filters, 1:1 compat badges, and offline Apply Locally in CloudThemeStoreDialog', async () => {
    vi.spyOn(ProbeApi, 'listCFSMThemes').mockResolvedValue({
      panelUrl: '',
      activeThemeUrl: '',
      activeThemeName: 'Official Default',
      defaultThemeUrl: '',
      siteTitle: '',
      catalogSource: 'builtin',
      canManage: false,
      themes: [
        {
          id: 'official-default',
          name: 'Official Default',
          themeUrl: '',
          description: 'Default theme',
          author: 'CFSM',
          source: 'builtin',
          official: true,
        },
        {
          id: 'crt',
          name: 'CRT Terminal',
          themeUrl: 'https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/main/themes/crt/index.html',
          description: 'Retro CRT monitor',
          author: 'CFSM',
          source: 'builtin',
          tags: ['terminal', 'crt'],
        },
      ],
    });

    const onApplyLocalSkin = vi.fn();
    render(
      <CloudThemeStoreDialog
        open
        locale="en-US"
        activeLocalTheme="sync"
        resolvedLocalSkin="routehelm"
        onOpenChange={() => {}}
        onApplyLocalSkin={onApplyLocalSkin}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('theme-card-crt')).toBeInTheDocument();
    });

    expect(screen.getByTestId('theme-compat-crt').textContent).toContain('CRT Terminal');
    expect(screen.getByTestId('theme-store-local-skin-badge').textContent).toContain('Local:');
    expect(screen.getByTestId('theme-store-apply-btn')).toBeDisabled();
    expect(screen.getByTestId('theme-store-apply-local-btn')).not.toBeDisabled();

    fireEvent.click(screen.getByTestId('theme-store-tag-terminal'));
    expect(screen.queryByTestId('theme-card-official-default')).not.toBeInTheDocument();
    expect(screen.getByTestId('theme-card-crt')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('theme-card-crt'));
    fireEvent.click(screen.getByTestId('theme-store-apply-local-btn'));
    expect(onApplyLocalSkin).toHaveBeenCalledWith('crt');
    expect(screen.getByTestId('theme-store-notice')).toBeInTheDocument();
  });

  it('respects explicit Official Default reset over stale defaultThemeUrl and does not hijack nested KPI button Enter/Space', async () => {
    const hosts = [
      makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10', 'Japan'),
      makeHost('us-01', 'US-LosAngeles-01', '198.51.100.20', 'United States'),
    ];
    vi.spyOn(HostsApi, 'list').mockResolvedValue(hosts);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue(
      makeRichSnapshot({
        activeThemeUrl: '',
        activeThemeName: 'Official Default',
        siteTitle: '',
      }),
    );
    vi.spyOn(ProbeApi, 'refreshMonitor').mockResolvedValue(
      makeRichSnapshot({
        activeThemeUrl: '',
        activeThemeName: 'Official Default',
        siteTitle: '',
      }),
    );

    const baseSettings = defaultSettings();
    const settings = {
      ...baseSettings,
      probeHub: {
        ...baseSettings.probeHub,
        mode: 'cfsm' as const,
        endpoint: 'https://panel.example.com',
        dashboardTheme: 'sync' as const,
        defaultThemeUrl: 'https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build',
      },
    };

    render(<MonitorDashboard locale="en-US" settings={settings} />);

    await waitFor(() => {
      expect(screen.getByTestId('monitor-card-us-01')).toBeInTheDocument();
    });

    expect(screen.getByTestId('monitor-dashboard')).toHaveAttribute('data-monitor-skin', 'routehelm');

    const warnBtn = screen.getByTestId('monitor-kpi-warning-badge');
    fireEvent.keyDown(warnBtn, { key: 'Enter' });
    expect(screen.getByTestId('monitor-filter-online')).toHaveAttribute('aria-pressed', 'false');
  });
});
