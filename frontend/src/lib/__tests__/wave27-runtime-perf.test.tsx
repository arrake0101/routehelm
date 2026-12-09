import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { FlowApi, LogsApi, UpdaterApi, type LogEntry } from '@/lib/bridge';
import { defaultSettings } from '@/lib/settings-schema';
import type { HostTelemetryFrame, ProbeHubStatus, ProbeTelemetryEvent } from '@/lib/probe-types';
import {
  applyMonitorSnapshot,
  applyTelemetryEvent,
  applyTelemetryEventsBatch,
  clearHostProbeStage,
  getHostProbeStage,
  getHostsSnapshot,
  getHostTelemetrySnapshot,
  getMonitorMetaSnapshot,
  getPanelServersSnapshot,
  pushLogEntries,
  resetRuntimeStores,
  setHostProbeStage,
  setHostsSnapshot,
  setProbeHubStatus,
  useHostProbeStage,
  useHostTelemetry,
  useLiveLogs,
  useProbeHubStatus,
} from '@/lib/runtime-stores';
import {
  disconnectHostTerminal,
  getOrCreateEntry,
  resetHostTerminal,
} from '@/features/host/sshSessionPool';
import { FlowWorkspace } from '@/features/flow/FlowWorkspace';

function makeStatus(overrides: Partial<ProbeHubStatus> = {}): ProbeHubStatus {
  return {
    configuredMode: 'auto',
    activeBackend: 'host',
    activeEndpoint: 'ws://127.0.0.1:19080/ws',
    connectionState: 'connected',
    lastPushAt: '2026-12-02T07:00:00Z',
    onlineHosts: 2,
    totalHosts: 2,
    lastError: '',
    wsReconnectCount: 0,
    ...overrides,
  };
}

function makeFrame(
  hostId: string,
  overrides: Partial<HostTelemetryFrame> = {},
): HostTelemetryFrame {
  return {
    hostId,
    reportedAt: '2026-12-02T07:00:00Z',
    online: true,
    uptimeSec: 86400,
    cpuPct: 22,
    memUsedMb: 512,
    memTotalMb: 2048,
    swapUsedMb: 0,
    diskUsedPct: 35,
    netRxBps: 10240,
    netTxBps: 20480,
    monthRxBytes: 1024 * 1024 * 100,
    monthTxBytes: 1024 * 1024 * 200,
    carrierRttMs: { CT: 32, CU: 35, CM: 41 },
    lossPct: 0,
    agentVersion: '1.0.0',
    sparkline: [
      { ts: '2026-12-02T07:00:00Z', CT: 30, CU: 33, CM: 40 },
      { ts: '2026-12-02T07:01:00Z', CT: 32, CU: 35, CM: 41 },
    ],
    ...overrides,
  };
}

function makeLog(id: string, message: string): LogEntry {
  return {
    id,
    timestamp: '2026-12-02T07:00:00Z',
    level: 'info',
    category: 'system',
    source: 'probe-hub',
    message,
  };
}

describe('Wave 27 Track 5 — External Runtime Stores, Tray-Idle Suspension, Lazy Agent & SSH RAM Reclaim', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
    vi.restoreAllMocks();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
  });

  it('isolates per-host telemetry subscriptions and handles delta merge + host_offline + status_change wire contracts', () => {
    let h1Renders = 0;
    let h2Renders = 0;

    function HostChip({ hostId, onRender }: { hostId: string; onRender: () => void }): React.ReactElement {
      onRender();
      const frame = useHostTelemetry(hostId);
      return (
        <div data-testid={`chip-${hostId}`}>
          {frame ? `${frame.online ? 'on' : 'off'}:${frame.cpuPct}:${frame.sparkline.length}` : 'none'}
        </div>
      );
    }

    render(
      <>
        <HostChip hostId="h1" onRender={() => (h1Renders += 1)} />
        <HostChip hostId="h2" onRender={() => (h2Renders += 1)} />
      </>,
    );

    expect(h1Renders).toBe(1);
    expect(h2Renders).toBe(1);

    // 1. snapshot_init populates both h1 and h2
    act(() => {
      applyTelemetryEvent({
        eventType: 'snapshot_init',
        status: makeStatus(),
        frames: [makeFrame('h1', { cpuPct: 15 }), makeFrame('h2', { cpuPct: 40 })],
      });
    });
    expect(screen.getByTestId('chip-h1').textContent).toBe('on:15:2');
    expect(screen.getByTestId('chip-h2').textContent).toBe('on:40:2');
    const h1AfterInit = h1Renders;
    const h2AfterInit = h2Renders;

    // 2. telemetry_delta for h2 with 1-point sparkline: h1 MUST NOT re-render, h2 merges sparkline -> 3 points
    act(() => {
      applyTelemetryEvent({
        eventType: 'telemetry_delta',
        deltaHostId: 'h2',
        status: makeStatus(),
        frames: [
          makeFrame('h2', {
            cpuPct: 55,
            sparkline: [{ ts: '2026-12-02T07:02:00Z', CT: 28, CU: 31, CM: 39 }],
          }),
        ],
      });
    });
    expect(h1Renders).toBe(h1AfterInit);
    expect(h2Renders).toBe(h2AfterInit + 1);
    expect(screen.getByTestId('chip-h2').textContent).toBe('on:55:3');
    expect(getHostTelemetrySnapshot('h2')?.sparkline.map((p) => p.ts)).toEqual([
      '2026-12-02T07:00:00Z',
      '2026-12-02T07:01:00Z',
      '2026-12-02T07:02:00Z',
    ]);

    // 3. host_offline with empty sparkline preserves existing 3-point sparkline
    act(() => {
      applyTelemetryEvent({
        eventType: 'host_offline',
        deltaHostId: 'h2',
        status: makeStatus({ onlineHosts: 1 }),
        frames: [makeFrame('h2', { online: false, cpuPct: 0, sparkline: [] })],
      });
    });
    expect(h1Renders).toBe(h1AfterInit);
    expect(screen.getByTestId('chip-h2').textContent).toBe('off:0:3');

    // 4. status_change with frames: [] preserves all host frames and causes 0 telemetry re-renders
    const h2BeforeStatus = h2Renders;
    act(() => {
      applyTelemetryEvent({
        eventType: 'status_change',
        status: makeStatus({ connectionState: 'fallback_http', onlineHosts: 1 }),
        frames: [],
      });
    });
    expect(h1Renders).toBe(h1AfterInit);
    expect(h2Renders).toBe(h2BeforeStatus);
    expect(getHostTelemetrySnapshot('h1')?.cpuPct).toBe(15);
    expect(getHostTelemetrySnapshot('h2')?.sparkline.length).toBe(3);

    // 5. applyTelemetryEventsBatch preserves snapshot_init -> telemetry_delta order in a single notification
    const h1BeforeBatch = h1Renders;
    act(() => {
      const batch: ProbeTelemetryEvent[] = [
        {
          eventType: 'snapshot_init',
          status: makeStatus(),
          frames: [makeFrame('h1', { cpuPct: 20 })],
        },
        {
          eventType: 'telemetry_delta',
          deltaHostId: 'h1',
          status: makeStatus(),
          frames: [
            makeFrame('h1', {
              cpuPct: 33,
              sparkline: [{ ts: '2026-12-02T07:02:00Z', CT: 25, CU: 29, CM: 35 }],
            }),
          ],
        },
      ];
      applyTelemetryEventsBatch(batch);
    });
    expect(h1Renders).toBe(h1BeforeBatch + 1);
    expect(screen.getByTestId('chip-h1').textContent).toBe('on:33:3');
  });

  it('guards ProbeHubStatus with structural equality and suspends UI notifications while document.hidden is true', () => {
    let statusRenders = 0;
    let logsRenders = 0;

    function StatusAndLogsProbe(): React.ReactElement {
      const status = useProbeHubStatus();
      statusRenders += 1;
      const logs = useLiveLogs();
      logsRenders += 1;
      return (
        <div data-testid="probe-state">
          {status?.connectionState ?? 'none'}|{logs.length}
        </div>
      );
    }

    render(<StatusAndLogsProbe />);
    expect(statusRenders).toBe(1);

    act(() => {
      setProbeHubStatus(makeStatus({ connectionState: 'connected' }));
    });
    expect(statusRenders).toBe(2);

    // Identical ProbeHubStatus object (new reference, same fields) -> 0 re-renders
    act(() => {
      setProbeHubStatus(makeStatus({ connectionState: 'connected' }));
    });
    expect(statusRenders).toBe(2);

    // Hide window (minimized to tray) -> mutations coalesce in memory with 0 React re-renders
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    const rendersBeforeHidden = logsRenders;
    act(() => {
      setProbeHubStatus(makeStatus({ connectionState: 'connecting', wsReconnectCount: 1 }));
      pushLogEntries([makeLog('l1', 'tick-1'), makeLog('l2', 'tick-2')]);
      pushLogEntries([makeLog('l3', 'tick-3')]);
    });
    expect(logsRenders).toBe(rendersBeforeHidden);

    // Restore window visibility -> single flush delivers latest coalesced status + all 3 logs
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(screen.getByTestId('probe-state').textContent).toBe('connecting|3');
    expect(logsRenders).toBe(rendersBeforeHidden + 1);
  });

  it('keeps AgentDrawer unmounted and UpdaterApi.listSnapshots deferred on cold boot, then lazy-mounts AgentDrawer on Ctrl+J', async () => {
    const listSnapshotsSpy = vi.spyOn(UpdaterApi, 'listSnapshots');

    render(<App />);

    await waitFor(() => {
      expect(screen.getByTestId('host-workbench')).toBeInTheDocument();
    });

    // AgentDrawer is lazy and NOT mounted on cold boot
    expect(screen.queryByTestId('agent-drawer')).not.toBeInTheDocument();
    // Updater snapshots are deferred until Settings -> General is visited
    expect(listSnapshotsSpy).not.toHaveBeenCalled();

    // Pressing Ctrl+J lazy-mounts and opens AgentDrawer
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    await waitFor(() => {
      expect(screen.getByTestId('agent-drawer')).toBeInTheDocument();
    });
  });

  it('disposes xterm instance and caps rawTail to 4 KB on explicit SSH disconnect', async () => {
    const hostId = 'wave27-ram-reclaim-host';
    resetHostTerminal(hostId);
    const entry = getOrCreateEntry(hostId);
    const disposeSpy = vi.fn();
    entry.term = {
      dispose: disposeSpy,
      write: vi.fn(),
      options: {},
    } as unknown as typeof entry.term;
    entry.rawTail = 'A'.repeat(24_000);

    await disconnectHostTerminal(hostId);

    expect(disposeSpy).toHaveBeenCalledTimes(1);
    expect(entry.term).toBeNull();
    expect(entry.fitAddon).toBeNull();
    expect(entry.rawTail.length).toBeLessThanOrEqual(4096);
    resetHostTerminal(hostId);
  });

  it('does not invalidate codeDigest or trigger trust review on host selection or reconcile policy binding changes', async () => {
    const trustDiffSpy = vi.spyOn(FlowApi, 'getTrustDiff');
    const trustSpy = vi.spyOn(FlowApi, 'trustFlow');
    const updateBindingSpy = vi.spyOn(FlowApi, 'updateBinding');

    render(
      <FlowWorkspace
        locale="en-US"
        seed={null}
        onClearSeed={() => {}}
        onAskAgent={() => {}}
      />,
    );

    const hostSelect = (await screen.findByTestId('flow-host-select')) as HTMLSelectElement;
    const policySelect = (await screen.findByTestId('flow-policy-select')) as HTMLSelectElement;
    const trustDiffCountBefore = trustDiffSpy.mock.calls.length;

    // Switching target host or reconcile policy calls updateBinding ONLY and never invalidates trust
    fireEvent.change(hostSelect, { target: { value: 'sg-bgp-02' } });
    await waitFor(() => {
      expect(updateBindingSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          hostIds: ['sg-bgp-02'],
        }),
      );
    });

    fireEvent.change(policySelect, { target: { value: 'unattended' } });
    await waitFor(() => {
      expect(updateBindingSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          params: expect.objectContaining({ reconcile_action: 'unattended' }),
        }),
      );
    });

    expect(trustDiffSpy.mock.calls.length).toBe(trustDiffCountBefore);
    expect(trustSpy).not.toHaveBeenCalled();
  });

  it('merges out-of-order and duplicate non-tail sparkline points in chronological order', () => {
    act(() => {
      applyTelemetryEvent({
        eventType: 'snapshot_init',
        status: makeStatus(),
        frames: [
          makeFrame('h-order', {
            sparkline: [
              { ts: '2026-12-02T07:00:00Z', CT: 20, CU: 22, CM: 25 },
              { ts: '2026-12-02T07:02:00Z', CT: 24, CU: 26, CM: 29 },
              { ts: '2026-12-02T07:04:00Z', CT: 28, CU: 30, CM: 33 },
            ],
          }),
        ],
      });
      // Out-of-order insertion at 07:01 + duplicate non-tail replacement at 07:02
      applyTelemetryEvent({
        eventType: 'telemetry_delta',
        deltaHostId: 'h-order',
        status: makeStatus(),
        frames: [
          makeFrame('h-order', {
            sparkline: [
              { ts: '2026-12-02T07:01:00Z', CT: 21, CU: 23, CM: 26 },
              { ts: '2026-12-02T07:02:00Z', CT: 88, CU: 89, CM: 90 },
            ],
          }),
        ],
      });
    });
    const sp = getHostTelemetrySnapshot('h-order')?.sparkline ?? [];
    expect(sp.map((p) => p.ts)).toEqual([
      '2026-12-02T07:00:00Z',
      '2026-12-02T07:01:00Z',
      '2026-12-02T07:02:00Z',
      '2026-12-02T07:04:00Z',
    ]);
    expect(sp[2].CT).toBe(88);
  });

  it('lazily hydrates en-US locale pack on demand without bundling it into initial zh-CN boot', async () => {
    const i18nMod = await import('@/lib/i18n');
    const pack = await i18nMod.ensureLocaleLoaded('en-US');
    expect(i18nMod.isLocaleLoaded('en-US')).toBe(true);
    expect(Object.keys(pack).length).toBeGreaterThan(1000);
    expect(i18nMod.translate('en-US', 'core.shell.nav.hosts')).toBe('Hosts');
    expect(i18nMod.hasCjk(i18nMod.translate('en-US', 'core.shell.nav.hosts'))).toBe(false);
  });

  it('guards telemetry scalars with monotonic seq + history_backfill, atomically prunes migrated keys, and enforces monotonic probeStageByHost', () => {
    // 1. Monotonic seq & history_backfill guard
    act(() => {
      applyTelemetryEvent({
        eventType: 'telemetry_delta',
        seq: 20,
        status: makeStatus(),
        frames: [
          makeFrame('h-seq', {
            cpuPct: 64,
            reportedAt: '2026-12-04T02:00:10Z',
            sparkline: [{ ts: '2026-12-04T02:00:10Z', CT: 28, CU: 31, CM: 35, cpuPct: 64 }],
          }),
        ],
      });
      // Stale lower-seq event must NOT regress live cpuPct (64), while still merging older sparkline
      applyTelemetryEvent({
        eventType: 'snapshot_init',
        seq: 15,
        status: makeStatus(),
        frames: [
          makeFrame('h-seq', {
            cpuPct: 11,
            reportedAt: '2026-12-04T02:00:02Z',
            sparkline: [{ ts: '2026-12-04T02:00:02Z', CT: 30, CU: 34, CM: 38, cpuPct: 11 }],
          }),
        ],
      });
      // history_backfill with higher seq must ONLY merge sparklines chronologically and preserve live cpuPct (64)
      applyTelemetryEvent({
        eventType: 'history_backfill',
        seq: 25,
        status: makeStatus(),
        frames: [
          makeFrame('h-seq', {
            cpuPct: 5,
            reportedAt: '2026-12-04T01:55:00Z',
            sparkline: [{ ts: '2026-12-04T01:55:00Z', CT: 40, CU: 42, CM: 45, cpuPct: 5 }],
          }),
        ],
      });
    });
    const seqFrame = getHostTelemetrySnapshot('h-seq');
    expect(seqFrame?.cpuPct).toBe(64);
    expect(seqFrame?.sparkline.map((p) => p.ts)).toEqual([
      '2026-12-04T01:55:00Z',
      '2026-12-04T02:00:02Z',
      '2026-12-04T02:00:10Z',
    ]);

    // 2. Atomic prunedHostIds + panelServers update in a single event (AdoptPanelServer zero-ghost swap)
    act(() => {
      applyTelemetryEvent({
        eventType: 'snapshot_init',
        seq: 30,
        status: makeStatus(),
        frames: [makeFrame('srv-unbound-1', { cpuPct: 33 })],
      });
      applyTelemetryEvent({
        eventType: 'snapshot_init',
        seq: 31,
        status: makeStatus(),
        prunedHostIds: ['srv-unbound-1'],
        frames: [makeFrame('host-adopted-1', { cpuPct: 33 })],
        panelServers: [
          {
            serverId: 'srv-unbound-1',
            name: 'SG-Node',
            ip: '198.51.100.5',
            online: true,
            cpuPct: 33,
            memUsedMb: 128,
            memTotalMb: 512,
            memPct: 25,
            diskUsedPct: 20,
            netInSpeed: 1000,
            netOutSpeed: 2000,
            lastUpdated: '2026-12-04T02:00:15Z',
            boundHostId: 'host-adopted-1',
            boundHostName: 'SG-Node',
          },
        ],
        panelServersUpdatedAt: '2026-12-04T02:00:15Z',
      });
    });
    expect(getHostTelemetrySnapshot('srv-unbound-1')).toBeNull();
    expect(getHostTelemetrySnapshot('host-adopted-1')?.cpuPct).toBe(33);
    expect(getPanelServersSnapshot()).toHaveLength(1);
    expect(getMonitorMetaSnapshot().panelServersStale).toBe(false);

    // 3. applyMonitorSnapshot + hostsSnapshot
    setHostsSnapshot([]);
    expect(getHostsSnapshot()).toEqual([]);
    act(() => {
      applyMonitorSnapshot({
        status: makeStatus({ connectionState: 'connecting' }),
        frames: [makeFrame('host-adopted-1', { cpuPct: 12 })], // older seq=10 must not regress seq=31!
        panelServers: getPanelServersSnapshot(),
        panelServersUpdatedAt: '2026-12-04T02:00:15Z',
        panelServersStale: true,
        syncing: true,
        activeThemeName: 'Lumina',
        seq: 10,
      });
    });
    expect(getHostTelemetrySnapshot('host-adopted-1')?.cpuPct).toBe(33);
    expect(getMonitorMetaSnapshot().activeThemeName).toBe('Lumina');
    expect(getMonitorMetaSnapshot().panelServersStale).toBe(true);

    // 4. probeStageByHost contract (Wave 1 shared slice for @host-ux)
    function StageProbe({ hostId }: { hostId: string }): React.ReactElement {
      const stage = useHostProbeStage(hostId);
      return (
        <div data-testid="stage-probe">
          {stage ? `${stage.stage}:${stage.probing}:${stage.probeSeq}` : 'idle'}
        </div>
      );
    }
    render(<StageProbe hostId="h-stage" />);
    expect(screen.getByTestId('stage-probe').textContent).toBe('idle');

    act(() => {
      setHostProbeStage('h-stage', {
        stage: 'direct_and_facts',
        probing: true,
        probeSeq: 5,
        updatedAt: 1000,
      });
      // Stale probeSeq=3 must be ignored
      setHostProbeStage('h-stage', {
        stage: 'started',
        probing: true,
        probeSeq: 3,
        updatedAt: 900,
      });
    });
    expect(screen.getByTestId('stage-probe').textContent).toBe('direct_and_facts:true:5');
    expect(getHostProbeStage('h-stage')?.probeSeq).toBe(5);

    act(() => {
      clearHostProbeStage('h-stage');
    });
    expect(getHostProbeStage('h-stage')).toBeNull();
    expect(screen.getByTestId('stage-probe').textContent).toBe('idle');
  });

  it('collapses cold-boot shell IPC calls into 1 ShellService.GetBootstrapState RPC in desktop/HTTP mode', async () => {
    const win = window as unknown as { __ROUTEHELM_HTTP_API__?: string };
    const prevApi = win.__ROUTEHELM_HTTP_API__;
    win.__ROUTEHELM_HTTP_API__ = 'http://127.0.0.1:18490';

    const rpcMethods: string[] = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation(() => () => {});
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
      const rpcIdx = url.indexOf('/api/rpc/');
      const method = rpcIdx >= 0 ? url.slice(rpcIdx + '/api/rpc/'.length) : url;
      rpcMethods.push(method);

      let result: unknown = {};
      if (method === 'ShellService.GetBootstrapState') {
        result = {
          settings: defaultSettings(),
          effectiveLocale: 'zh-CN',
          locales: [
            { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
            { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
          ],
          recentLogs: [],
          themePresets: [],
          credentials: [],
          unreadCronCount: 0,
          cronSessions: [
            {
              scheduleId: 'sch-1',
              slug: 'nightly-check',
              name: 'Nightly Check',
              cronExpr: '0 3 * * *',
              kind: 'CRON',
            },
          ],
          updaterStatus: {
            currentVersion: '1.1.0',
            channel: 'stable',
            checkInterval: 'daily',
            downloadPolicy: 'notify-only',
            proxyMode: 'system',
            state: 'idle',
            updateAvailable: false,
            skipped: false,
            assetSize: 0,
            downloadedBytes: 0,
            totalBytes: 0,
            progressPercent: 0,
            verified: false,
            installOnQuit: false,
            restartPending: false,
          },
          setupInbox: {
            llmReady: true,
            llmProvider: 'openai',
            pendingCount: 0,
            expiredCount: 0,
            items: [],
            probePanel: {
              configured: false,
              activeBackend: 'none',
              targetLabel: '',
              endpoint: '',
              eligibleHosts: [],
              excludedHosts: [],
            },
          },
          proxyStatus: {
            running: false,
            state: 'stopped',
            mode: 'rule',
            mixedListen: '127.0.0.1:7897',
            mixedPort: 7897,
            allowLan: false,
            systemProxyEnabled: false,
            tunEnabled: false,
            tunMode: 'disabled',
            tunStack: 'system',
            tunInterface: 'utun-rh',
            runningViaService: false,
            serviceInstalled: false,
            serviceRunning: false,
            serviceVersion: '',
            kernelInstalled: false,
            kernelPath: '',
            kernelSource: 'missing',
            kernelVersion: '',
            activeSourceKind: '',
            activeProfileId: '',
            activeProfileName: '',
            upRateBps: 0,
            downRateBps: 0,
            antiLoopHostCount: 0,
            antiLoopProbeDomain: '',
            cachedRuleSets: 0,
          },
          monitorSnapshot: {
            status: makeStatus({ connectionState: 'disconnected' }),
            frames: [],
            panelServers: [],
            panelServersUpdatedAt: '',
            panelServersStale: false,
            syncing: false,
            seq: 1,
          },
          homeDir: '/tmp/rh',
          dataDir: '/tmp/rh/data',
          cacheDir: '/tmp/rh/cache',
        };
      } else if (method === 'HostService.ListHosts') {
        result = [];
      } else if (method === 'SSHService.ListActiveSessions') {
        result = [];
      }
      return new Response(JSON.stringify({ result }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    try {
      const { unmount } = render(<App initialRoute="hosts" />);
      await waitFor(() => {
        expect(screen.getByTestId('host-workbench')).toBeInTheDocument();
        expect(rpcMethods).toContain('ShellService.GetBootstrapState');
      });
      await act(async () => {
        await new Promise((r) => setTimeout(r, 40));
      });
      unmount();

      const shellBootRpcs = rpcMethods.filter((m) =>
        [
          'ShellService.GetBootstrapState',
          'SettingsService.GetSettings',
          'I18nService.ListLocales',
          'LogService.List',
          'VaultService.ListCredentials',
          'AgentService.UnreadCronCount',
          'FlowService.ListFlows',
          'UpdaterService.GetStatus',
          'SettingsService.GetSetupInboxStatus',
          'ProxyService.GetStatus',
          'ProbeService.GetMonitorSnapshot',
        ].includes(m),
      );
      expect(shellBootRpcs).toEqual(['ShellService.GetBootstrapState']);
      expect(fetchSpy).toHaveBeenCalled();
    } finally {
      if (prevApi === undefined) {
        delete win.__ROUTEHELM_HTTP_API__;
      } else {
        win.__ROUTEHELM_HTTP_API__ = prevApi;
      }
    }
  });
});
