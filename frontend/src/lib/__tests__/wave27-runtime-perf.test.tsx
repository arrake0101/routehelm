import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { UpdaterApi, WorkflowApi, type LogEntry } from '@/lib/bridge';
import type { HostTelemetryFrame, ProbeHubStatus, ProbeTelemetryEvent } from '@/lib/probe-types';
import {
  applyTelemetryEvent,
  applyTelemetryEventsBatch,
  getHostTelemetrySnapshot,
  pushLogEntries,
  resetRuntimeStores,
  setProbeHubStatus,
  useHostTelemetry,
  useLiveLogs,
  useProbeHubStatus,
} from '@/lib/runtime-stores';
import {
  disconnectHostTerminal,
  getOrCreateEntry,
  resetHostTerminal,
} from '@/features/host/sshSessionPool';
import { WorkflowWorkspace } from '@/features/workflow/WorkflowWorkspace';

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

  it('does not re-trigger previewWorkflowPlan or getTrustOverview on cosmetic workflow title edits', async () => {
    const previewSpy = vi.spyOn(WorkflowApi, 'previewWorkflowPlan');
    const trustSpy = vi.spyOn(WorkflowApi, 'getTrustOverview');

    render(
      <WorkflowWorkspace
        locale="en-US"
        seed={null}
        onClearSeed={() => {}}
        onAskAgent={() => {}}
      />,
    );

    const titleInput = (await screen.findByTestId('wf-title-input')) as HTMLInputElement;
    // If initial active workflow is an official template (readOnly), create a blank editable playbook
    if (titleInput.readOnly) {
      fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
      const blankBtn = await screen.findByTestId('new-playbook-blank-btn');
      fireEvent.click(blankBtn);
    }

    await waitFor(() => {
      expect(previewSpy).toHaveBeenCalled();
      expect(trustSpy).toHaveBeenCalled();
    });

    // Wait briefly for any initial settled preview/trust calls
    await new Promise((resolve) => setTimeout(resolve, 260));
    const previewCountBefore = previewSpy.mock.calls.length;
    const trustCountBefore = trustSpy.mock.calls.length;

    const editableInput = screen.getByTestId('wf-title-input') as HTMLInputElement;
    fireEvent.change(editableInput, { target: { value: 'Renamed Playbook A' } });
    fireEvent.change(editableInput, { target: { value: 'Renamed Playbook AB' } });
    fireEvent.change(editableInput, { target: { value: 'Renamed Playbook ABC' } });

    // Wait past the 200ms debounce window — cosmetic rename MUST NOT trigger plan/trust RPCs
    await new Promise((resolve) => setTimeout(resolve, 320));
    expect(previewSpy.mock.calls.length).toBe(previewCountBefore);
    expect(trustSpy.mock.calls.length).toBe(trustCountBefore);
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
});
