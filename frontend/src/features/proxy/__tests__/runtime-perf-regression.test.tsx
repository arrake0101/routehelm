import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { FlowWorkspace } from '@/features/flow/FlowWorkspace';
import { VpsTreeSidebar } from '@/features/host/VpsTreeSidebar';
import { MonitorDashboard, resetCachedLocalPanelInfo } from '@/features/monitor/MonitorDashboard';
import * as cfsmBridgeMod from '@/features/monitor/cfsmVirtualBridge';
import {
  FlowApi,
  HostsApi,
  ProbeApi,
  ProxyApi,
  SubscriptionsApi,
  type HostRecord,
  type ProxyTrafficSample,
  type RunFlowResponse,
} from '@/lib/bridge';
import * as hostFormatMod from '@/lib/host-format';
import * as i18nMod from '@/lib/i18n';
import type { HostTelemetryFrame } from '@/lib/probe-types';
import { resetStandaloneProxyApi } from '@/lib/proxy-standalone';
import {
  applyTelemetryEvent,
  resetRuntimeStores,
  useHasProxyActive,
  useProxyStatus,
} from '@/lib/runtime-stores';
import { defaultSettings } from '@/lib/settings-schema';

describe('Runtime Performance Regressions (R1, R3, R4, R5, R6, R8)', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
    resetCachedLocalPanelInfo();
    resetStandaloneProxyApi();
    vi.useRealTimers();
    vi.restoreAllMocks();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
  });

  it('R1: isolates proxyStatus in external store so 10x 1 Hz proxy:traffic ticks trigger 0 App/NavRail re-renders while updating TitlebarProxyChip', async () => {
    let trafficCb: ((s: ProxyTrafficSample) => void) | null = null;
    vi.spyOn(ProxyApi, 'subscribeTraffic').mockImplementation((cb) => {
      trafficCb = cb;
      return () => {
        trafficCb = null;
      };
    });

    let activeHookRenders = 0;
    let statusHookRenders = 0;
    function ActiveProbe(): React.ReactElement {
      const active = useHasProxyActive();
      activeHookRenders += 1;
      return <div data-testid="r1-active-probe">{String(active)}</div>;
    }
    function StatusProbe(): React.ReactElement {
      const st = useProxyStatus();
      statusHookRenders += 1;
      return <div data-testid="r1-status-probe">{st?.downRateBps ?? 0}</div>;
    }

    render(
      <>
        <App />
        <ActiveProbe />
        <StatusProbe />
      </>,
    );

    const metrics = await screen.findByTestId('titlebar-proxy-chip-metrics');
    expect(metrics).toBeInTheDocument();

    // Wait for initial boot hydration effects to settle before counting steady-state ticks
    await act(async () => {
      await new Promise((r) => setTimeout(r, 40));
    });

    const translateSpy = vi.spyOn(i18nMod, 'translate');
    const activeRendersBefore = activeHookRenders;
    const statusRendersBefore = statusHookRenders;

    for (let i = 1; i <= 10; i += 1) {
      act(() => {
        trafficCb?.({
          upRateBps: i * 1024 * 100,
          downRateBps: i * 1024 * 512,
          timestampMs: 2000 + i * 1000,
        });
      });
    }

    await waitFor(() => {
      expect(screen.getByTestId('titlebar-proxy-chip-metrics')).toHaveTextContent(':7897 | 6.0M');
    });

    // App breadcrumb + NavRail both read core.shell.nav.hosts on every render -> 0 calls proves 0 App & NavRail renders
    const appNavHostsCalls = translateSpy.mock.calls.filter(
      (call) => call[1] === 'core.shell.nav.hosts',
    ).length;
    expect(appNavHostsCalls).toBe(0);
    // useHasProxyActive does NOT re-render on traffic ticks when running stays true
    expect(activeHookRenders).toBe(activeRendersBefore);
    // useProxyStatus DID update for each traffic tick
    expect(statusHookRenders).toBeGreaterThanOrEqual(statusRendersBefore + 10);
  });

  it('R3: isolates FlowWorkspace 100ms elapsed clock in leaf components with 0 root re-renders and pauses when hidden', async () => {
    let resolveRun!: (resp: RunFlowResponse) => void;
    vi.spyOn(FlowApi, 'runFlow').mockImplementation(
      () =>
        new Promise<RunFlowResponse>((resolve) => {
          resolveRun = resolve;
        }),
    );

    render(<FlowWorkspace locale="en-US" onAskAgent={vi.fn()} />);

    await screen.findByTestId('flow-run-btn');
    await screen.findByTestId('flow-host-select');
    await waitFor(() => {
      expect((screen.getByTestId('flow-host-select') as HTMLSelectElement).value).not.toBe('');
    });

    vi.useFakeTimers();
    const baseTime = new Date('2026-12-10T00:00:00Z').getTime();
    vi.setSystemTime(baseTime);

    fireEvent.click(screen.getByTestId('flow-run-btn'));
    expect(screen.getByTestId('flow-total-elapsed').textContent).toBe('0.0s');

    const rootRenderSpy = vi.spyOn(i18nMod, 'translateWithFallback');

    // Advance 10 x 100ms ticks -> clock updates to 1.0s with 0 FlowWorkspace root renders
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByTestId('flow-total-elapsed').textContent).toBe('1.0s');
    const rootRendersDuringTicks = rootRenderSpy.mock.calls.filter(
      (call) => call[1] === 'flow.runbook.policyLabel',
    ).length;
    expect(rootRendersDuringTicks).toBe(0);

    // Hide window -> 100ms timer pauses completely (text stays 1.0s)
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(screen.getByTestId('flow-total-elapsed').textContent).toBe('1.0s');

    // Show window -> clock immediately re-syncs to wall-clock elapsed (2.5s) with 0 root renders
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(screen.getByTestId('flow-total-elapsed').textContent).toBe('2.5s');
    const rootRendersAfterWake = rootRenderSpy.mock.calls.filter(
      (call) => call[1] === 'flow.runbook.policyLabel',
    ).length;
    expect(rootRendersAfterWake).toBe(0);

    // Cleanly settle the pending run promise before unmount
    await act(async () => {
      resolveRun({
        run: {
          id: 'run-r3',
          slug: 'vps-onboarding',
          status: 'passed',
          summary: 'done',
          hostIds: [],
          startedAt: new Date(baseTime).toISOString(),
          finishedAt: new Date(baseTime + 2500).toISOString(),
          durationMs: 2500,
        },
        steps: [],
        artifacts: [],
      } as unknown as RunFlowResponse);
      await Promise.resolve();
    });
  });

  it('R4: isolates per-host telemetry rows in VpsTreeSidebar and lazy-inits wsHubRef with 0 root telemetry renders in MonitorDashboard', async () => {
    const makeHost = (id: string, name: string, ip: string): HostRecord => ({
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
      region: 'JP',
      expireDate: '',
      monthlyBwGb: 1000,
      usedBwGb: 10,
      status: 'online',
      lastRttMs: 25,
      factsJson: '{}',
      probeJson: '{}',
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: '',
      createdAt: '2026-12-01T00:00:00Z',
      updatedAt: '2026-12-01T00:00:00Z',
    });
    const makeFrame = (hostId: string, cpuPct: number): HostTelemetryFrame => ({
      hostId,
      reportedAt: '2026-12-10T00:00:00Z',
      online: true,
      uptimeSec: 3600,
      cpuPct,
      memUsedMb: 512,
      memTotalMb: 2048,
      swapUsedMb: 0,
      diskUsedPct: 30,
      netRxBps: 1000,
      netTxBps: 2000,
      monthRxBytes: 10000,
      monthTxBytes: 20000,
      carrierRttMs: { CT: 30, CU: 35, CM: 40 },
      lossPct: 0,
      agentVersion: '1.0.0',
      sparkline: [{ ts: '2026-12-10T00:00:00Z', CT: 30, CU: 35, CM: 40 }],
    });

    const hosts = [
      makeHost('h1', 'Host-1', '198.51.100.1'),
      makeHost('h2', 'Host-2', '198.51.100.2'),
      makeHost('h3', 'Host-3', '198.51.100.3'),
    ];
    const emptySet = new Set<string>();
    const noop = vi.fn();

    render(
      <VpsTreeSidebar
        hosts={hosts}
        selectedHostId="h1"
        checkedHostIds={emptySet}
        activeSshHostIds={emptySet}
        searchQuery=""
        tagFilter="all"
        collapsed={false}
        locale="en-US"
        onToggleCollapse={noop}
        onSelectHost={noop}
        onToggleCheck={noop}
        onToggleCheckAllVisible={noop}
        onSearchChange={noop}
        onTagFilterChange={noop}
        onOpenAddModal={noop}
        onEditHost={noop}
        onProbeHost={noop}
        onOpenSsh={noop}
        onDeleteHost={noop}
        onBatchWorkflow={noop}
        onBatchAgent={noop}
      />,
    );

    const rowFormatSpy = vi.spyOn(hostFormatMod, 'formatHostPort');
    const sidebarTranslateSpy = vi.spyOn(i18nMod, 'translate');

    // Push 5 telemetry_delta ticks ONLY for h2
    for (let i = 1; i <= 5; i += 1) {
      act(() => {
        applyTelemetryEvent({
          eventType: 'telemetry_delta',
          deltaHostId: 'h2',
          seq: i,
          frames: [makeFrame('h2', 20 + i * 10)],
        });
      });
    }

    expect(screen.getByTestId('vps-telemetry-summary-h2').textContent).toContain('70%');
    // Only h2 row re-rendered (5 times); h1, h3, and sidebar root rendered 0 times!
    const h1RowRenders = rowFormatSpy.mock.calls.filter((c) => c[0] === '198.51.100.1').length;
    const h2RowRenders = rowFormatSpy.mock.calls.filter((c) => c[0] === '198.51.100.2').length;
    const h3RowRenders = rowFormatSpy.mock.calls.filter((c) => c[0] === '198.51.100.3').length;
    const sidebarRootRenders = sidebarTranslateSpy.mock.calls.filter(
      (c) => c[1] === 'host.tree.title',
    ).length;
    expect(h1RowRenders).toBe(0);
    expect(h2RowRenders).toBe(5);
    expect(h3RowRenders).toBe(0);
    expect(sidebarRootRenders).toBe(0);

    cleanup();
    resetRuntimeStores();

    // MonitorDashboard: lazy-init wsHubRef (0 allocations across renders) + 0 root renders on telemetry_delta
    const wsHubCtorSpy = vi.spyOn(cfsmBridgeMod, 'CfsmVirtualWsHub');
    vi.spyOn(HostsApi, 'list').mockResolvedValue(hosts);
    vi.spyOn(SubscriptionsApi, 'listNodes').mockResolvedValue([]);
    vi.spyOn(ProbeApi, 'getMonitorSnapshot').mockResolvedValue({
      status: {
        configuredMode: 'cfsm',
        activeBackend: 'cfsm',
        activeEndpoint: 'https://panel.example.com',
        panelUrl: 'https://panel.example.com',
        protocol: 'cfsm',
        connectionState: 'connected',
        lastPushAt: '2026-12-10T00:00:00Z',
        onlineHosts: 1,
        totalHosts: 3,
        lastError: '',
        wsReconnectCount: 0,
      },
      frames: [makeFrame('h1', 20)],
      panelServers: [],
      panelServersUpdatedAt: '2026-12-10T00:00:00Z',
      panelServersStale: false,
      syncing: false,
      activeThemeName: 'LuminaPlus',
      seq: 1,
    });
    vi.spyOn(ProbeApi, 'getLocalPanelInfo').mockResolvedValue({
      baseUrl: '',
      token: '',
      iframeUrl: '/__cfsm_preview/luminaplus/?v=1',
      activeThemeId: 'luminaplus',
      activeThemeUrl: '',
      configuredTheme: 'luminaplus',
      siteTitle: 'Edge',
      themeSource: 'bundled',
      bundledThemes: ['official-default', 'luminaplus'],
      cachedThemes: [],
      revision: 1,
    });

    const settings = defaultSettings();
    const { rerender } = render(
      <MonitorDashboard locale="en-US" settings={settings} hostsRefreshTick={0} />,
    );
    await waitFor(() => {
      expect(screen.getByTestId('monitor-online-badge')).toHaveTextContent('1/1');
    });

    // Re-render MonitorDashboard multiple times -> 0 CfsmVirtualWsHub allocations
    rerender(<MonitorDashboard locale="en-US" settings={settings} hostsRefreshTick={1} />);
    rerender(<MonitorDashboard locale="en-US" settings={settings} hostsRefreshTick={2} />);
    expect(wsHubCtorSpy).toHaveBeenCalledTimes(0);

    // Let async hydrateLocal RPCs triggered by hostsRefreshTick settle before counting telemetry renders
    await act(async () => {
      await new Promise((r) => setTimeout(r, 30));
    });

    // Push 5 live telemetry_delta events -> 0 MonitorDashboard root re-renders
    const monitorTranslateSpy = vi.spyOn(i18nMod, 'translate');
    monitorTranslateSpy.mockClear();
    for (let i = 2; i <= 6; i += 1) {
      act(() => {
        applyTelemetryEvent({
          eventType: 'telemetry_delta',
          deltaHostId: 'h1',
          seq: i,
          frames: [makeFrame('h1', 30 + i * 5)],
        });
      });
    }
    const monitorRootRenders = monitorTranslateSpy.mock.calls.filter(
      (c) => c[1] === 'core.monitor.title',
    ).length;
    expect(monitorRootRenders).toBe(0);
    expect(wsHubCtorSpy).toHaveBeenCalledTimes(0);
  });
});
