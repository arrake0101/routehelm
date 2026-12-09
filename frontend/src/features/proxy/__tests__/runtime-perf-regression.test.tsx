import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type * as React from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { FlowWorkspace } from '@/features/flow/FlowWorkspace';
import { FlowApi, ProxyApi, type ProxyTrafficSample, type RunFlowResponse } from '@/lib/bridge';
import * as i18nMod from '@/lib/i18n';
import { resetStandaloneProxyApi } from '@/lib/proxy-standalone';
import {
  resetRuntimeStores,
  useHasProxyActive,
  useProxyStatus,
} from '@/lib/runtime-stores';

describe('Runtime Performance Regressions (R1, R3, R4, R5, R6, R8)', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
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
});
