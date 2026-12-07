import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { AgentMessageList } from '@/features/agent/AgentMessageList';
import { NavRail, type ActiveRoute } from '@/features/shell/NavRail';
import { RouteTraceWorkbench } from '@/features/speedtest/RouteTraceWorkbench';
import { SpeedtestWorkbench } from '@/features/speedtest/SpeedtestWorkbench';
import type { UIMessage } from '@/lib/agent-types';

function assertZeroCjkInMono(container: HTMLElement): void {
  const monoNodes = container.querySelectorAll('.mono, code, pre, kbd');
  for (const el of Array.from(monoNodes)) {
    const txt = el.textContent || '';
    expect(
      /[\u4e00-\u9fff]/.test(txt),
      `Found forbidden CJK inside monospace element: "${txt}"`,
    ).toBe(false);
  }
}

describe('Two-Panel Node Speedtest & Real Route Trajectory Workbench', () => {
  it('renders both independent NavRail panels (speedtest & routetrace) and switches cleanly', () => {
    function Harness() {
      const [route, setRoute] = useState<ActiveRoute>('hosts');
      return (
        <div>
          <NavRail
            activeRoute={route}
            locale="zh-CN"
            activeSshCount={0}
            onSelectRoute={setRoute}
            onOpenPalette={() => {}}
          />
          <span data-testid="current-route">{route}</span>
        </div>
      );
    }

    render(<Harness />);
    const speedBtn = screen.getByTestId('nav-speedtest');
    const traceBtn = screen.getByTestId('nav-routetrace');
    expect(speedBtn).toBeInTheDocument();
    expect(traceBtn).toBeInTheDocument();

    fireEvent.click(speedBtn);
    expect(screen.getByTestId('current-route').textContent).toBe('speedtest');

    fireEvent.click(traceBtn);
    expect(screen.getByTestId('current-route').textContent).toBe('routetrace');
  });

  it('defaults SpeedtestWorkbench to Single mode (Upload Off), switches schedules/logs tabs, and enforces zero CJK in .mono', async () => {
    const onJumpRoute = vi.fn();
    const onAskAgent = vi.fn();

    const { container } = render(
      <SpeedtestWorkbench
        locale="zh-CN"
        onJumpToRouteTrace={onJumpRoute}
        onAskAgent={onAskAgent}
      />,
    );

    // 1. Default Single annotation badge & controls
    const singleBadge = await screen.findByTestId('speedtest-default-single-badge');
    expect(singleBadge.textContent).toContain('单线程');

    // Wait for standalone ProxyNodes to load
    await waitFor(() => {
      expect(screen.getByTestId('speedtest-start-btn')).not.toBeDisabled();
    });

    // Cross-panel jump to Route Trace
    fireEvent.click(screen.getByTestId('speedtest-jump-routetrace-btn'));
    expect(onJumpRoute).toHaveBeenCalledTimes(1);

    // 2. Switch to Scheduled Plans sub-tab (unified Flow v2 Cron)
    fireEvent.click(screen.getByTestId('speedtest-tab-schedules'));
    expect(await screen.findByTestId('speedtest-schedules-panel')).toBeInTheDocument();

    // 3. Switch to History & Logs sub-tab (Daytime vs Evening-Peak analytics)
    fireEvent.click(screen.getByTestId('speedtest-tab-logs'));
    expect(await screen.findByTestId('speedtest-logs-panel')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('speedtest-logs-ask-ai-btn'));
    expect(onAskAgent).toHaveBeenCalledTimes(1);

    assertZeroCjkInMono(container);
  });

  it('supports bare VPS hosts without proxy nodes in RouteTraceWorkbench, masks home IPs, strips CoPP fake loss, and dispatches AI Route Verdict', async () => {
    const onAskAgent = vi.fn();
    const onJumpSpeedtest = vi.fn();

    const { container } = render(
      <RouteTraceWorkbench
        locale="zh-CN"
        onJumpToSpeedtest={onJumpSpeedtest}
        onAskAgent={onAskAgent}
      />,
    );

    // Bare VPS target must appear with explicit "裸机未装节点" badge
    const bareBadges = await screen.findAllByText('裸机未装节点');
    expect(bareBadges.length).toBeGreaterThan(0);
    const bareTargetBtn = bareBadges[0].closest('button');
    expect(bareTargetBtn).not.toBeNull();
    fireEvent.click(bareTargetBtn!);

    // Run real route trace on the bare VPS host
    fireEvent.click(screen.getByTestId('routetrace-start-btn'));

    await waitFor(
      () => {
        expect(container.textContent).toContain('CoPP');
      },
      { timeout: 4000 },
    );

    // Verify masked home IP (192.168.*.*) is shown by default when privacy switch is ON
    expect(container.textContent).toContain('192.168.*.*');

    // 1-click AI Route Verdict sends structured trajectory evidence prompt
    fireEvent.click(screen.getByTestId('routetrace-ask-ai-btn'));
    expect(onAskAgent).toHaveBeenCalledTimes(1);
    const payloadSent = onAskAgent.mock.calls[0][0] as { prompt: string; hostIds?: string[] };
    expect(payloadSent.prompt).toContain('三段式线路诊断');
    expect(payloadSent.prompt).toContain('CoPP');

    assertZeroCjkInMono(container);
  });

  it('renders live ChatSpeedtestCard and ChatRouteTraceCard inline when Agent invokes speedtest_run or route_trace_run', () => {
    const messages: UIMessage[] = [
      {
        id: 'msg-user-1',
        sessionId: 'sess-test-1',
        role: 'user',
        plainText: '帮我测一下香港节点速度和真实回程路由',
        createdAt: new Date().toISOString(),
        parts: [{ type: 'text', text: '帮我测一下香港节点速度和真实回程路由' }],
      },
      {
        id: 'msg-asst-1',
        sessionId: 'sess-test-1',
        role: 'assistant',
        plainText: '香港节点去回程均为双程 CN2 GIA (AS4809)，单线程持续下行 342.8 Mbps，适合作为主力直连节点。',
        createdAt: new Date().toISOString(),
        parts: [
          {
            type: 'tool-call',
            toolCallId: 'tc-speed-1',
            toolName: 'speedtest_run',
            args: { nodeId: 'node-hk-cn2', mode: 'single' },
          },
          {
            type: 'tool-result',
            toolCallId: 'tc-speed-1',
            toolName: 'speedtest_run',
            result: {
              nodeId: 'node-hk-cn2',
              nodeName: 'HK-CN2-GIA-01',
              mode: 'single',
              idleRttMs: 33.4,
              jitterMs: 1.2,
              sustainedDownMbps: 342.8,
              loadedDownRttMs: 46.1,
              pings: [33.1, 33.4, 33.8, 33.2],
              downTrend: [210, 320, 340, 345],
            },
          },
          {
            type: 'tool-call',
            toolCallId: 'tc-route-1',
            toolName: 'route_trace_run',
            args: { targetType: 'host', targetId: 'host-hk-1' },
          },
          {
            type: 'tool-result',
            toolCallId: 'tc-route-1',
            toolName: 'route_trace_run',
            result: {
              trace: {
                targetId: 'host-hk-1',
                targetName: 'HK-CN2-Prod',
                canReturn: true,
                outboundGrade: 'CN2 GIA (AS4809)',
                returnGrade: 'CN2 GIA (AS4809)',
                outboundHops: [
                  {
                    hop: 1,
                    ip: '192.168.*.*',
                    maskedIp: '192.168.*.*',
                    rttMs: 0.8,
                    lossPct: 0,
                    backbone: 'LAN_GW',
                    backboneLabel: '本地网关',
                    tier: 'local',
                    icmpRateLimited: false,
                    realBottleneck: false,
                  },
                  {
                    hop: 2,
                    ip: '59.43.182.10',
                    maskedIp: '59.43.*.*',
                    rttMs: 33.5,
                    lossPct: 50,
                    backbone: 'CN2_GIA',
                    backboneLabel: 'CN2 GIA',
                    tier: 'premium',
                    icmpRateLimited: true,
                    realBottleneck: false,
                  },
                ],
                returnHops: [],
              },
            },
          },
          {
            type: 'text',
            text: '香港节点去回程均为双程 CN2 GIA (AS4809)，单线程持续下行 342.8 Mbps，适合作为主力直连节点。',
          },
        ],
      },
    ];

    const onOpenSpeed = vi.fn();
    const onOpenTrace = vi.fn();

    const { container } = render(
      <AgentMessageList
        messages={messages}
        streaming={false}
        locale="zh-CN"
        onCopy={() => {}}
        onFork={() => {}}
        onApproveHitl={async () => {}}
        onRejectHitl={async () => {}}
        onRetryHost={async () => {}}
        onOpenSpeedtest={onOpenSpeed}
        onOpenRouteTrace={onOpenTrace}
      />,
    );

    expect(screen.getByTestId('chat-speedtest-card')).toBeInTheDocument();
    expect(screen.getByTestId('chat-routetrace-card')).toBeInTheDocument();
    expect(container.textContent).toContain('342.8 Mbps');
    expect(container.textContent).toContain('CN2 GIA (AS4809)');

    fireEvent.click(screen.getByTestId('chat-open-speedtest-btn'));
    expect(onOpenSpeed).toHaveBeenCalledWith('node-hk-cn2');

    fireEvent.click(screen.getByTestId('chat-open-routetrace-btn'));
    expect(onOpenTrace).toHaveBeenCalledWith('host-hk-1');

    assertZeroCjkInMono(container);
  });
});
