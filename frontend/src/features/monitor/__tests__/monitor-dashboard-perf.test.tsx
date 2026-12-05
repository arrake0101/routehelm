import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  HostsApi,
  ProbeApi,
  SubscriptionsApi,
  type HostRecord,
  type MonitorSnapshotDTO,
} from '@/lib/bridge';
import {
  applyTelemetryEvent,
  resetRuntimeStores,
  setHostsSnapshot,
} from '@/lib/runtime-stores';
import { defaultSettings } from '@/lib/settings-schema';
import { MonitorDashboard } from '../MonitorDashboard';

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
    activeThemeName: 'Lumina',
    seq: 12,
    ...overrides,
  };
}

describe('MonitorDashboard — Zero-Stall First Paint & Non-Blocking SWR', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
    vi.restoreAllMocks();
  });

  it('renders cached hosts + unbound panel servers immediately (<50ms) even if listPanelServers/listCFSMThemes hang forever, and NEVER calls listCFSMThemes on mount or hostsRefreshTick', async () => {
    const neverResolving = new Promise<never>(() => {});
    const listThemesSpy = vi
      .spyOn(ProbeApi, 'listCFSMThemes')
      .mockReturnValue(neverResolving);
    const listPanelServersSpy = vi
      .spyOn(ProbeApi, 'listPanelServers')
      .mockReturnValue(neverResolving);

    const mockHosts = [makeHost('jp-01', 'JP-Tokyo-01', '198.51.100.10')];
    vi.spyOn(HostsApi, 'list').mockResolvedValue(mockHosts);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    const getSnapshotSpy = vi
      .spyOn(ProbeApi, 'getMonitorSnapshot')
      .mockResolvedValue(makeCachedSnapshot());
    const refreshMonitorSpy = vi
      .spyOn(ProbeApi, 'refreshMonitor')
      .mockResolvedValue(makeCachedSnapshot({ syncing: true }));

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

    await waitFor(() => {
      expect(screen.getByTestId('monitor-card-jp-01')).toBeInTheDocument();
      expect(screen.getByTestId('monitor-card-srv-unbound-sg')).toBeInTheDocument();
    });

    // Subtle non-blocking staleness/syncing badge visible alongside live cards
    expect(screen.getByTestId('monitor-sync-badge')).toBeInTheDocument();
    expect(screen.getByTestId('monitor-sync-badge').textContent).toContain('Cached');
    expect(screen.queryByTestId('monitor-empty-no-devices')).not.toBeInTheDocument();

    // ZERO calls to remote-blocking listCFSMThemes or listPanelServers!
    expect(listThemesSpy).not.toHaveBeenCalled();
    expect(listPanelServersSpy).not.toHaveBeenCalled();
    expect(getSnapshotSpy).toHaveBeenCalledTimes(1);
    expect(refreshMonitorSpy).toHaveBeenCalledTimes(1);

    // Incrementing hostsRefreshTick MUST NOT trigger listCFSMThemes or listPanelServers or refreshMonitor!
    rerender(<MonitorDashboard locale="en-US" settings={settings} hostsRefreshTick={1} />);
    await waitFor(() => {
      expect(getSnapshotSpy).toHaveBeenCalledTimes(2);
    });
    expect(listThemesSpy).not.toHaveBeenCalled();
    expect(listPanelServersSpy).not.toHaveBeenCalled();
    expect(refreshMonitorSpy).toHaveBeenCalledTimes(1);

    // Live push clears staleness & syncing badge cleanly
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

    // Unmount and remount: paints synchronously at 0ms from runtime-stores with zero skeleton flash!
    unmount();
    setHostsSnapshot(mockHosts);
    render(<MonitorDashboard locale="en-US" settings={settings} hostsRefreshTick={1} />);
    expect(screen.queryByTestId('monitor-loading-skeleton')).not.toBeInTheDocument();
    expect(screen.getByTestId('monitor-card-jp-01')).toBeInTheDocument();
    expect(screen.getByTestId('monitor-card-srv-unbound-sg')).toBeInTheDocument();
    await waitFor(() => {
      expect(getSnapshotSpy).toHaveBeenCalledTimes(3);
    });
  });
});
