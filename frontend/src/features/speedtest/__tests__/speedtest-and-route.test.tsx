import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { AgentMessageList } from '@/features/agent/AgentMessageList';
import { NavRail, type ActiveRoute } from '@/features/shell/NavRail';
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

describe('Unified Panel · Side-by-Side Two-Column Speedtest & Route Workbench', () => {
  it('renders ONE unified NavRail entry (nav-speedtest) without a duplicate second routetrace rail icon', () => {
    function Harness() {
      const [route, setRoute] = useState<ActiveRoute>('hosts');
      return (
        <div>
          <NavRail
            expanded={true}
            activeRoute={route}
            agentDrawerOpen={false}
            locale="zh-CN"
            onSelectRoute={setRoute}
            onOpenPalette={() => {}}
            onToggleAgentDrawer={() => {}}
          />
          <span data-testid="current-route">{route}</span>
        </div>
      );
    }

    render(<Harness />);
    const speedBtn = screen.getByTestId('nav-speedtest');
    expect(speedBtn).toBeInTheDocument();
    expect(speedBtn.textContent).toContain('测速与线路');
    expect(screen.queryByTestId('nav-routetrace')).not.toBeInTheDocument();

    fireEvent.click(speedBtn);
    expect(screen.getByTestId('current-route').textContent).toBe('speedtest');
  });

  it('renders Left Speedtest Column and Right Route Trace Column side-by-side in the same panel, defaults to Single, and switches schedules & two-column logs', async () => {
    const onAskAgent = vi.fn();

    const { container } = render(
      <SpeedtestWorkbench locale="zh-CN" onAskAgent={onAskAgent} />,
    );

    // 1. Both columns exist simultaneously inside the unified dual-column grid
    expect(await screen.findByTestId('speedtest-dual-columns')).toBeInTheDocument();
    expect(screen.getByTestId('panel-col-speedtest')).toBeInTheDocument();
    expect(screen.getByTestId('panel-col-routetrace')).toBeInTheDocument();

    // 2. Decorative header remark pills are omitted while Single mode & live controls remain intact
    expect(screen.queryByTestId('speedtest-default-single-badge')).not.toBeInTheDocument();
    expect(container.textContent).not.toContain('真实暴露跨海丢包');
    expect(container.textContent).not.toContain('零流量损耗 (<50 KB)');
    expect(screen.getByTestId('speedtest-mode-single').textContent).toContain('单线程');

    await waitFor(() => {
      expect(screen.getByTestId('speedtest-start-btn')).not.toBeDisabled();
      expect(screen.getByTestId('routetrace-start-btn')).not.toBeDisabled();
    });
    const leftCol = screen.getByTestId('panel-col-speedtest');
    expect(within(leftCol).queryByText('自建协议节点')).not.toBeInTheDocument();
    expect(within(leftCol).queryByText('外部订阅节点')).not.toBeInTheDocument();
    expect(within(leftCol).queryByText('链式代理出口')).not.toBeInTheDocument();
    expect(screen.queryByTestId('speedtest-nodes-comparison-table')).not.toBeInTheDocument();
    expect(screen.queryByTestId('unified-target-select')).not.toBeInTheDocument();

    // 3. Switch to Scheduled Plans sub-tab (unified Flow v2 Cron) — header has no decorative remark pill
    fireEvent.click(screen.getByTestId('speedtest-tab-schedules'));
    const schedulesPanel = await screen.findByTestId('speedtest-schedules-panel');
    expect(schedulesPanel).toBeInTheDocument();
    expect(schedulesPanel.textContent).not.toContain('默认 Single 单线程 + 月流量');
    expect(schedulesPanel.textContent).not.toContain('零独立守护冲突');

    // 4. Switch to Two-Column History & Logs sub-tab
    fireEvent.click(screen.getByTestId('speedtest-tab-logs'));
    expect(await screen.findByTestId('speedtest-logs-panel')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('speedtest-logs-ask-ai-btn'));
    expect(onAskAgent).toHaveBeenCalledTimes(1);

    assertZeroCjkInMono(container);
  });

  it('supports bare hosts without proxy nodes in the unified panel: Left Column shows bare-host guidance while Right Column traces dual outbound/return hops, strips CoPP fake loss, masks home IP, and dispatches AI verdict', async () => {
    const onAskAgent = vi.fn();

    const { container } = render(
      <SpeedtestWorkbench locale="zh-CN" onAskAgent={onAskAgent} />,
    );

    // Select a Bare Host chip from the streamlined Unified Target Bar
    await waitFor(() => {
      expect(
        container.querySelectorAll('button[data-target-kind="bare_host"]').length,
      ).toBeGreaterThan(0);
    });
    const bareTargetBtn = container.querySelector('button[data-target-kind="bare_host"]');
    expect(bareTargetBtn).not.toBeNull();
    fireEvent.click(bareTargetBtn!);

    // Left Column cleanly switches to bare-host guidance card while Right Column stays active for route detection
    expect(await screen.findByTestId('speedtest-bare-host-card')).toBeInTheDocument();
    expect(screen.getByTestId('panel-col-routetrace')).toBeInTheDocument();

    // Run real route trace in Right Column on the bare host
    fireEvent.click(screen.getByTestId('routetrace-start-btn'));

    await waitFor(
      () => {
        expect(container.textContent).toContain('CoPP');
      },
      { timeout: 4000 },
    );

    // Home IP masking is ON by default
    expect(container.textContent).toContain('192.168.*.*');

    // 1-click AI Route Verdict sends structured trajectory evidence prompt
    fireEvent.click(screen.getByTestId('routetrace-ask-ai-btn'));
    expect(onAskAgent).toHaveBeenCalledTimes(1);
    const payloadSent = onAskAgent.mock.calls[0][0] as { prompt: string; hostIds?: string[] };
    expect(payloadSent.prompt).toContain('三段式线路诊断');
    expect(payloadSent.prompt).toContain('CoPP');

    assertZeroCjkInMono(container);
  });

  it('renders live ChatSpeedtestCard and ChatRouteTraceCard inline when Agent invokes speedtest_run or route_trace_run', async () => {
    const messages: UIMessage[] = [
      {
        id: 'msg-user-1',
        sessionId: 'sess-test-1',
        seq: 1,
        role: 'user',
        plainText: '帮我测一下香港节点速度和真实回程路由',
        createdAt: new Date().toISOString(),
        parts: [{ type: 'text', text: '帮我测一下香港节点速度和真实回程路由' }],
      },
      {
        id: 'msg-asst-1',
        sessionId: 'sess-test-1',
        seq: 2,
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

    expect(await screen.findByTestId('chat-speedtest-card')).toBeInTheDocument();
    expect(await screen.findByTestId('chat-routetrace-card')).toBeInTheDocument();
    expect(container.textContent).toContain('342.8 Mbps');
    expect(container.textContent).toContain('CN2 GIA (AS4809)');

    fireEvent.click(screen.getByTestId('chat-open-speedtest-btn'));
    expect(onOpenSpeed).toHaveBeenCalledWith('node-hk-cn2');

    fireEvent.click(screen.getByTestId('chat-open-routetrace-btn'));
    expect(onOpenTrace).toHaveBeenCalledWith('host-hk-1');

    assertZeroCjkInMono(container);
  });
});
