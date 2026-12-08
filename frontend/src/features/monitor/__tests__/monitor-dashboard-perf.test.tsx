import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  HostsApi,
  ProbeApi,
  SubscriptionsApi,
  type HostRecord,
  type LocalPanelInfoDTO,
  type MonitorSnapshotDTO,
} from '@/lib/bridge';
import {
  applyTelemetryEvent,
  resetRuntimeStores,
  setHostsSnapshot,
} from '@/lib/runtime-stores';
import { defaultSettings } from '@/lib/settings-schema';
import { MonitorDashboard, resetCachedLocalPanelInfo } from '../MonitorDashboard';

function makeHost(id: string, name: string, ip: string): HostRecord {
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
    region: 'Tokyo',
    expireDate: '',
    monthlyBwGb: 1000,
    usedBwGb: 120,
    status: 'online',
    lastRttMs: 32,
    factsJson: '{"os":"Debian 12","cpuCores":2,"virt":"kvm"}',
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
  };
}

function makeLocalPanelInfo(overrides: Partial<LocalPanelInfoDTO> = {}): LocalPanelInfoDTO {
  return {
    baseUrl: '',
    token: '',
    iframeUrl: '/__cfsm_preview/luminaplus/?v=1',
    activeThemeId: 'luminaplus',
    activeThemeUrl: 'https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist',
    configuredTheme: 'luminaplus',
    siteTitle: 'RouteHelm Edge',
    themeSource: 'bundled',
    bundledThemes: ['official-default', 'luminaplus', 'crt'],
    cachedThemes: [],
    revision: 1,
    ...overrides,
  };
}

function makeCachedSnapshot(overrides: Partial<MonitorSnapshotDTO> = {}): MonitorSnapshotDTO {
  return {
    status: {
      configuredMode: 'cfsm',
      activeBackend: 'cfsm',
      activeEndpoint: 'https://panel.example.com',
      panelUrl: 'https://panel.example.com',
      protocol: 'cfsm',
      connectionState: 'connecting',
      lastPushAt: '2026-12-04T02:00:00Z',
      onlineHosts: 2,
      totalHosts: 2,
      lastError: '',
      wsReconnectCount: 0,
    },
    frames: [
      {
        hostId: 'jp-01',
        reportedAt: '2026-12-04T02:00:00Z',
        online: true,
        uptimeSec: 7200,
        cpuPct: 24.5,
        memUsedMb: 512,
        memTotalMb: 2048,
        swapUsedMb: 0,
        diskUsedPct: 40,
        netRxBps: 125_000,
        netTxBps: 64_000,
        monthRxBytes: 500_000_000,
        monthTxBytes: 250_000_000,
        carrierRttMs: { CT: 34, CU: 38, CM: 41 },
        lossPct: 0,
        agentVersion: '1.2.0',
        sparkline: [{ ts: '2026-12-04T02:00:00Z', CT: 34, CU: 38, CM: 41, cpuPct: 24.5 }],
      },
    ],
    panelServers: [
      {
        serverId: 'srv-jp-01',
        name: 'JP-Tokyo-01',
        ip: '198.51.100.10',
        online: true,
        cpuPct: 24.5,
        memUsedMb: 512,
        memTotalMb: 2048,
        memPct: 25,
        diskUsedPct: 40,
        netInSpeed: 125_000,
        netOutSpeed: 64_000,
        lastUpdated: '2026-12-04T02:00:00Z',
        boundHostId: 'jp-01',
        boundHostName: 'JP-Tokyo-01',
      },
      {
        serverId: 'srv-unbound-sg',
        name: 'SG-External',
        ip: '198.51.100.88',
        online: true,
        cpuPct: 11.2,
        memUsedMb: 256,
        memTotalMb: 1024,
        memPct: 25,
        diskUsedPct: 18,
        netInSpeed: 32_000,
        netOutSpeed: 16_000,
        lastUpdated: '2026-12-04T02:00:00Z',
      },
    ],
    panelServersUpdatedAt: '2026-12-04T02:00:00Z',
    panelServersStale: true,
    syncing: true,
    activeThemeName: 'LuminaPlus',
    seq: 12,
    ...overrides,
  };
}

describe('MonitorDashboard — Zero-Stall Embedded CFSM Iframe & Non-Blocking SWR', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
    resetCachedLocalPanelInfo();
    vi.restoreAllMocks();
  });

  it('paints embedded CFSM iframe synchronously without blocking on listCFSMThemes or listPanelServers and supports Quick Ops adoption', async () => {
    const neverResolving = new Promise<never>(() => {});
    const listThemesSpy = vi.spyOn(ProbeApi, 'listCFSMThemes').mockReturnValue(neverResolving);
    const listPanelServersSpy = vi.spyOn(ProbeApi, 'listPanelServers').mockReturnValue(neverResolving);

    const mockHosts = [makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10')];
    vi.spyOn(HostsApi, 'list').mockResolvedValue(mockHosts);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    const getSnapshotSpy = vi
      .spyOn(ProbeApi, 'getMonitorSnapshot')
      .mockResolvedValue(makeCachedSnapshot());
    const refreshMonitorSpy = vi
      .spyOn(ProbeApi, 'refreshMonitor')
      .mockResolvedValue(makeCachedSnapshot({ syncing: true }));
    vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue(makeLocalPanelInfo());

    const baseSettings = defaultSettings();
    const settings = {
      ...baseSettings,
      probeHub: {
        ...baseSettings.probeHub,
        mode: 'cfsm' as const,
        endpoint: 'https://panel.example.com',
      },
    };

    const { rerender, unmount } = render(
      <MonitorDashboard locale="en-US" settings={settings} hostsRefreshTick={0} />,
    );

    expect(screen.getByTestId('cfsm-panel-iframe')).toBeInTheDocument();

    await waitFor(() => {
      expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute(
        'src',
        '/__cfsm_preview/luminaplus/?v=1',
      );
      expect(screen.getByTestId('monitor-online-badge').textContent).toBe('2/2');
    });

    expect(screen.getByTestId('monitor-sync-badge')).toBeInTheDocument();
    expect(screen.getByTestId('monitor-sync-badge').textContent).toContain('Cached');

    expect(listThemesSpy).not.toHaveBeenCalled();
    expect(listPanelServersSpy).not.toHaveBeenCalled();
    expect(getSnapshotSpy).toHaveBeenCalledTimes(1);
    expect(refreshMonitorSpy).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('monitor-quick-ops-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('quick-ops-item-jp-01')).toBeInTheDocument();
      expect(screen.getByTestId('quick-ops-unbound-srv-unbound-sg')).toBeInTheDocument();
    });

    rerender(<MonitorDashboard locale="en-US" settings={settings} hostsRefreshTick={1} />);
    await waitFor(() => {
      expect(getSnapshotSpy).toHaveBeenCalledTimes(2);
    });
    expect(listThemesSpy).not.toHaveBeenCalled();
    expect(listPanelServersSpy).not.toHaveBeenCalled();
    expect(refreshMonitorSpy).toHaveBeenCalledTimes(1);

    act(() => {
      applyTelemetryEvent({
        eventType: 'snapshot_init',
        seq: 20,
        status: {
          ...makeCachedSnapshot().status,
          connectionState: 'connected',
        },
        frames: makeCachedSnapshot().frames,
        panelServers: makeCachedSnapshot().panelServers,
        panelServersUpdatedAt: '2026-12-04T02:00:05Z',
      });
    });
    await waitFor(() => {
      expect(screen.queryByTestId('monitor-sync-badge')).not.toBeInTheDocument();
    });

    unmount();
    setHostsSnapshot(mockHosts);
    render(<MonitorDashboard locale="en-US" settings={settings} hostsRefreshTick={1} />);
    expect(screen.queryByTestId('cfsm-panel-connecting')).not.toBeInTheDocument();
    expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute(
      'src',
      '/__cfsm_preview/luminaplus/?v=1',
    );
    await waitFor(() => {
      expect(getSnapshotSpy).toHaveBeenCalledTimes(3);
    });
  });

  it('mounts CFSM iframe as soon as getLocalPanelInfo resolves without waiting on slow HostsApi/snapshot RPCs, and defers listNodes until Quick Ops opens', async () => {
    const neverResolvingHosts = new Promise<HostRecord[]>(() => {});
    const neverResolvingSnap = new Promise<MonitorSnapshotDTO>(() => {});

    vi.spyOn(HostsApi, 'list').mockReturnValue(neverResolvingHosts);
    const listNodesSpy = vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockReturnValue(neverResolvingSnap);
    vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue(
      makeLocalPanelInfo({
        iframeUrl: 'http://127.0.0.1:43210/?rh_tok=tok1&theme=crt&v=3#/',
        baseUrl: 'http://127.0.0.1:43210',
        activeThemeId: 'crt',
        configuredTheme: 'crt',
        revision: 3,
      }),
    );

    const baseSettings = defaultSettings();
    render(<MonitorDashboard locale="en-US" settings={baseSettings} hostsRefreshTick={0} />);

    // Even though HostsApi.list and getMonitorSnapshot never resolve, the iframe immediately
    // receives the resolved local panel URL instead of stalling behind Promise.all.
    await waitFor(() => {
      expect(screen.getByTestId('cfsm-panel-iframe')).toHaveAttribute(
        'src',
        'http://127.0.0.1:43210/?rh_tok=tok1&theme=crt&v=3#/',
      );
    });

    // SubscriptionsApi.listNodes is deferred on initial mount to eliminate unnecessary mount RPCs.
    expect(listNodesSpy).not.toHaveBeenCalled();

    // Opening Quick Ops triggers lazy loading of proxy nodes.
    fireEvent.click(screen.getByTestId('monitor-quick-ops-btn'));
    await waitFor(() => {
      expect(listNodesSpy).toHaveBeenCalledTimes(1);
    });
  });
});
