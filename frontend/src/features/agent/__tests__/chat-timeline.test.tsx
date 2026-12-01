import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  StepsTimeline,
  StepsTimelineContent,
  StepsTimelineHeader,
  StepsTimelineItem,
  TextShimmer,
} from '@/components/ui';
import { AgentCapabilitiesModal } from '@/features/agent/AgentCapabilitiesModal';
import { AgentDrawer, type AgentUiNavDirective } from '@/features/agent/AgentDrawer';
import { HitlApprovalCard } from '@/features/agent/HitlApprovalCard';
import { ThinkingBar } from '@/features/agent/ThinkingBar';
import { ToolTraceCollapsible } from '@/features/agent/ToolTraceCollapsible';
import type { UIMessagePart } from '@/lib/agent-types';
import { LogsApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';

function assertStrictAsciiMono(container: HTMLElement): void {
  for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
    const text = el.textContent || '';
    expect(hasCjk(text)).toBe(false);
    expect(/[^\x00-\x7f]/.test(text)).toBe(false);
  }
}

describe('Wave 12 Track 4: TextShimmer, StepsTimeline, ThinkingBar & Default-Collapsed ToolTrace', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('renders pure-CSS TextShimmer with reduced-motion-safe styling and idle fallback', () => {
    const { rerender } = render(<TextShimmer duration={1.8}>正在思考...</TextShimmer>);
    const el = screen.getByText('正在思考...');
    expect(el).toHaveAttribute('data-slot', 'text-shimmer');
    expect(el).toHaveAttribute('data-shimmer', 'active');
    expect(el.className).toContain('rh-text-shimmer');
    expect(el.className).toContain('motion-reduce:animate-none');
    expect(el.style.getPropertyValue('--rh-shimmer-duration')).toBe('1.8s');
    // Must not override CSS reduced-motion rule with inline animation/backgroundImage
    expect(el.style.animation).toBe('');
    expect(el.style.backgroundImage).toBe('');

    rerender(<TextShimmer active={false}>已完成</TextShimmer>);
    const idleEl = screen.getByText('已完成');
    expect(idleEl).toHaveAttribute('data-shimmer', 'idle');
    expect(idleEl.className).not.toContain('rh-text-shimmer');
  });

  it('renders vertical StepsTimeline rails with connectors on non-final items only', () => {
    const { container } = render(
      <StepsTimeline>
        <StepsTimelineItem status="completed">
          <StepsTimelineHeader>Step 1</StepsTimelineHeader>
          <StepsTimelineContent>Done</StepsTimelineContent>
        </StepsTimelineItem>
        <StepsTimelineItem status="running">
          <StepsTimelineHeader>Step 2</StepsTimelineHeader>
        </StepsTimelineItem>
        <StepsTimelineItem status="error" isLast={true}>
          <StepsTimelineHeader>Step 3</StepsTimelineHeader>
        </StepsTimelineItem>
      </StepsTimeline>,
    );

    const items = container.querySelectorAll('[data-slot="steps-timeline-item"]');
    expect(items).toHaveLength(3);
    expect(items[0]).toHaveAttribute('data-step-status', 'completed');
    expect(items[1]).toHaveAttribute('data-step-status', 'running');
    expect(items[2]).toHaveAttribute('data-step-status', 'error');

    const connectors = container.querySelectorAll('[data-slot="steps-timeline-connector"]');
    expect(connectors).toHaveLength(2);
  });

  it('keeps ThinkingBar default-collapsed, shows pulsing active dot + 0.1s live timer while thinking, and settles quietly', () => {
    vi.useFakeTimers();

    const { container, rerender } = render(
      <ThinkingBar
        messageId="m-think-1"
        reasoningText="先拉取接口文档，再检查域名白名单与凭据句柄。"
        locale="zh-CN"
        isStreaming={true}
      />,
    );

    const root = screen.getByTestId('agent-reasoning-m-think-1');
    const toggle = screen.getByTestId('agent-reasoning-toggle-m-think-1');
    expect(root).toHaveAttribute('data-slot', 'reasoning');
    expect(root).toHaveAttribute('data-rh-control', 'reasoning');
    expect(root).toHaveAttribute('data-reasoning-state', 'streaming');
    expect(root).toHaveAttribute('data-streaming', 'true');
    expect(toggle).toHaveAttribute('data-slot', 'reasoning-trigger');
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-reasoning-body-m-think-1')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-reasoning-active-dot-m-think-1')).toBeInTheDocument();
    expect(toggle.textContent).toContain('正在思考...');
    expect(toggle.querySelector('[data-shimmer="active"]')).not.toBeNull();

    // Advance live elapsed timer by 1.4s while streaming
    act(() => {
      vi.advanceTimersByTime(1400);
    });
    expect(screen.getByTestId('agent-reasoning-elapsed-m-think-1').textContent).toBe('1.4s');

    // Settled after streaming stops -> remains collapsed, removes pulsing dot & shimmer, switches to settled label
    rerender(
      <ThinkingBar
        messageId="m-think-1"
        reasoningText="先拉取接口文档，再检查域名白名单与凭据句柄。"
        locale="zh-CN"
        isStreaming={false}
        durationMs={2400}
      />,
    );
    expect(screen.getByTestId('agent-reasoning-m-think-1')).toHaveAttribute(
      'data-reasoning-state',
      'settled',
    );
    expect(screen.getByTestId('agent-reasoning-toggle-m-think-1')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-reasoning-body-m-think-1')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-reasoning-active-dot-m-think-1')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-reasoning-toggle-m-think-1').textContent).toContain('思考过程');
    expect(screen.getByTestId('agent-reasoning-toggle-m-think-1').querySelector('[data-shimmer="active"]')).toBeNull();
    expect(screen.getByTestId('agent-reasoning-elapsed-m-think-1').textContent).toBe('2.4s');

    // Clicking expands and reveals reasoning body smoothly
    fireEvent.click(screen.getByTestId('agent-reasoning-toggle-m-think-1'));
    expect(screen.getByTestId('agent-reasoning-toggle-m-think-1')).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('agent-reasoning-body-m-think-1').textContent).toContain('先拉取接口文档');

    // Switching messageId resets collapsed state
    rerender(
      <ThinkingBar
        messageId="m-think-2"
        reasoningText="Next turn reasoning"
        locale="en-US"
        isStreaming={false}
      />,
    );
    expect(screen.getByTestId('agent-reasoning-toggle-m-think-2')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByTestId('agent-reasoning-toggle-m-think-2').textContent).toContain('Reasoning');

    assertStrictAsciiMono(container);
  });

  it('starts ToolTraceCollapsible collapsed while running with exact active tool live row, settles cleanly, and preserves manual open (#227)', () => {
    vi.useFakeTimers();

    const { container, rerender } = render(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={true}
        toolCalls={[
          {
            type: 'tool-call',
            toolCallId: 'tc-1',
            toolName: 'doc_fetch',
            status: 'ok',
            durationMs: 120,
            args: { url: 'https://api.narwhal.test/openapi.yaml' },
          },
          {
            type: 'tool-call',
            toolCallId: 'tc-2',
            toolName: 'connector_http_call',
            status: 'running',
            args: { method: 'POST', url: 'https://api.narwhal.test/v2/vms' },
          },
        ]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'tc-1',
            toolName: 'doc_fetch',
            status: 'ok',
            result: {
              resolvedUrl: 'https://api.narwhal.test/openapi.yaml',
              matchCount: 3,
            },
          },
        ]}
      />,
    );

    // 1. Default collapsed while running (zero layout jump; inner StepsTimeline lazy-unmounted)
    const traceRoot = screen.getByTestId('agent-tool-trace');
    expect(traceRoot).toHaveAttribute('data-slot', 'tool');
    expect(traceRoot).toHaveAttribute('data-rh-control', 'tool');
    expect(traceRoot).toHaveAttribute('data-tool-status', 'running');
    const trigger = screen.getByTestId('agent-tool-trace-trigger');
    expect(trigger).toHaveAttribute('data-slot', 'tool-header');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-tool-trace-steps')).not.toBeInTheDocument();

    // Live single-line pill displays active tool name, ratio, shimmer, and live elapsed timer
    const liveRow = screen.getByTestId('agent-tool-live-row');
    expect(liveRow.textContent).toContain('正在调用');
    expect(liveRow.textContent).toContain('connector_http_call');
    expect(liveRow.textContent).toContain('(2/2)');
    expect(liveRow.querySelector('[data-shimmer="active"]')).not.toBeNull();

    act(() => {
      vi.advanceTimersByTime(1200);
    });
    expect(screen.getByTestId('agent-tool-live-elapsed').textContent).toBe('1.2s');
    assertStrictAsciiMono(container);

    // 2. Manual click expands full vertical StepsTimeline while running
    fireEvent.click(liveRow);
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(container.querySelector('[data-slot="tool-content"]')).not.toBeNull();
    const stepsList = screen.getByTestId('agent-tool-trace-steps');
    const stepItems = stepsList.querySelectorAll('[data-slot="steps-timeline-item"]');
    expect(stepItems).toHaveLength(2);
    expect(stepItems[0]).toHaveAttribute('data-step-status', 'completed');
    expect(stepItems[1]).toHaveAttribute('data-step-status', 'running');
    expect(stepsList.querySelectorAll('[data-slot="steps-timeline-connector"]')).toHaveLength(1);
    expect(within(stepItems[1] as HTMLElement).getByText('connector_http_call')).toHaveAttribute(
      'data-shimmer',
      'active',
    );
    assertStrictAsciiMono(container);

    // 3. Tool finishes with error -> settles header AND keeps panel open since user explicitly expanded it
    rerender(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={true}
        toolCalls={[
          {
            type: 'tool-call',
            toolCallId: 'tc-1',
            toolName: 'doc_fetch',
            status: 'ok',
            durationMs: 120,
          },
          {
            type: 'tool-call',
            toolCallId: 'tc-2',
            toolName: 'connector_http_call',
            status: 'error',
            durationMs: 310,
          },
        ]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'tc-1',
            toolName: 'doc_fetch',
            status: 'ok',
            result: {
              resolvedUrl: 'https://api.narwhal.test/openapi.yaml',
              matchCount: 3,
            },
          },
          {
            type: 'tool-result',
            toolCallId: 'tc-2',
            toolName: 'connector_http_call',
            status: 'error',
            result: { error: '连接超时：远端网关无响应' },
          },
        ]}
      />,
    );

    expect(traceRoot).toHaveAttribute('data-tool-status', 'error');
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(screen.queryByTestId('agent-tool-live-row')).not.toBeInTheDocument();
    const settledRow = screen.getByTestId('agent-tool-settled-row');
    expect(settledRow.textContent).toContain('已调用 2 个工具（1 项异常）');
    expect(settledRow.textContent).toContain('doc_fetch, connector_http_call');
    expect(settledRow.textContent).toContain('0.4s');
    expect(settledRow.querySelector('[data-shimmer="active"]')).toBeNull();

    // Error text stays in sans-serif (never inside .mono)
    const errRow = screen.getByTestId('agent-trace-error-tc-2');
    expect(errRow.textContent).toContain('连接超时：远端网关无响应');
    expect(errRow.className).not.toContain('mono');
    assertStrictAsciiMono(container);

    // 4. User manually collapses it cleanly
    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-tool-trace-steps')).not.toBeInTheDocument();
  });

  it('stays collapsed from running -> settled when untouched and formats en-US multi-tool summary cleanly (#227)', () => {
    const { container, rerender } = render(
      <ToolTraceCollapsible
        locale="en-US"
        isOlderTurn={false}
        isStreaming={true}
        toolCalls={[
          {
            type: 'tool-call',
            toolCallId: 'tc-en-1',
            toolName: 'doc_fetch',
            status: 'running',
          },
        ]}
        toolResults={[]}
      />,
    );

    const trigger = screen.getByTestId('agent-tool-trace-trigger');
    expect(screen.getByTestId('agent-tool-trace')).toHaveAttribute('data-tool-status', 'running');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    const liveRow = screen.getByTestId('agent-tool-live-row');
    expect(liveRow.textContent).toContain('Calling');
    expect(liveRow.textContent).toContain('doc_fetch');
    expect(liveRow.textContent).not.toContain('(1/1)');

    // Finish 3 distinct tools without any user click -> remains collapsed with compact +1 overflow summary
    rerender(
      <ToolTraceCollapsible
        locale="en-US"
        isOlderTurn={false}
        isStreaming={false}
        toolCalls={[
          { type: 'tool-call', toolCallId: 'tc-en-1', toolName: 'doc_fetch', status: 'ok', durationMs: 400 },
          { type: 'tool-call', toolCallId: 'tc-en-2', toolName: 'connector_register', status: 'ok', durationMs: 600 },
          { type: 'tool-call', toolCallId: 'tc-en-3', toolName: 'vps_create_host', status: 'ok', durationMs: 1400 },
        ]}
        toolResults={[
          { type: 'tool-result', toolCallId: 'tc-en-1', toolName: 'doc_fetch', status: 'ok', result: {} },
          { type: 'tool-result', toolCallId: 'tc-en-2', toolName: 'connector_register', status: 'ok', result: {} },
          { type: 'tool-result', toolCallId: 'tc-en-3', toolName: 'vps_create_host', status: 'ok', result: {} },
        ]}
      />,
    );

    expect(screen.getByTestId('agent-tool-trace')).toHaveAttribute('data-tool-status', 'completed');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-tool-live-row')).not.toBeInTheDocument();
    const settledRow = screen.getByTestId('agent-tool-settled-row');
    expect(settledRow.textContent).toContain('Called 3 tool(s)');
    expect(settledRow.textContent).toContain('doc_fetch, connector_register +1');
    expect(settledRow.textContent).toContain('2.4s');
    assertStrictAsciiMono(container);
  });

  it('Wave 21 Track 4: renders friendly bilingual names & structured rows for all new Wave 21 tools + ui_nav with strict ASCII .mono', () => {
    const { container, rerender } = render(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={true}
        toolCalls={[
          {
            type: 'tool-call',
            toolCallId: 'w21-1',
            toolName: 'probe_telemetry_read',
            status: 'running',
            args: { hostId: 'jp-tokyo-01' },
          },
        ]}
        toolResults={[]}
      />,
    );

    const liveRow = screen.getByTestId('agent-tool-live-row');
    expect(liveRow.textContent).toContain('正在调用');
    expect(liveRow.textContent).toContain('读取实时探针遥测');
    expect(liveRow.textContent).toContain('probe_telemetry_read');
    assertStrictAsciiMono(container);

    // Settled multi-tool Wave 21 chain across subscriptions, probe hub, direct NIC, workflow, custom node, and ui_nav
    rerender(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={false}
        toolCalls={[
          { type: 'tool-call', toolCallId: 'w21-1', toolName: 'probe_telemetry_read', status: 'ok', durationMs: 80 },
          { type: 'tool-call', toolCallId: 'w21-2', toolName: 'probe_hub_manage', status: 'ok', durationMs: 220 },
          { type: 'tool-call', toolCallId: 'w21-3', toolName: 'sub_overview_read', status: 'ok', durationMs: 40 },
          { type: 'tool-call', toolCallId: 'w21-4', toolName: 'sub_preview_compile', status: 'ok', durationMs: 140 },
          { type: 'tool-call', toolCallId: 'w21-5', toolName: 'sub_profile_publish', status: 'ok', durationMs: 310 },
          { type: 'tool-call', toolCallId: 'w21-6', toolName: 'vps_direct_nic_probe', status: 'ok', durationMs: 90 },
          { type: 'tool-call', toolCallId: 'w21-7', toolName: 'workflow_save', status: 'ok', durationMs: 60 },
          { type: 'tool-call', toolCallId: 'w21-8', toolName: 'custom_node_manage', status: 'ok', durationMs: 50 },
          { type: 'tool-call', toolCallId: 'w21-9', toolName: 'ui_nav', status: 'ok', durationMs: 10 },
        ]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'w21-1',
            toolName: 'probe_telemetry_read',
            status: 'ok',
            result: { hubStatus: { onlineHosts: 3, totalHosts: 4, activeBackend: 'cloudflare' } },
          },
          {
            type: 'tool-result',
            toolCallId: 'w21-2',
            toolName: 'probe_hub_manage',
            status: 'ok',
            result: { status: 'deployed', action: 'deploy_cloudflare', result: { activeBackend: 'cloudflare' } },
          },
          {
            type: 'tool-result',
            toolCallId: 'w21-3',
            toolName: 'sub_overview_read',
            status: 'ok',
            result: { nodeCount: 6, sourceCount: 2, profileCount: 1 },
          },
          {
            type: 'tool-result',
            toolCallId: 'w21-4',
            toolName: 'sub_preview_compile',
            status: 'ok',
            result: { profileId: 'mobile-main', ok: true, nodeCount: 5 },
          },
          {
            type: 'tool-result',
            toolCallId: 'w21-5',
            toolName: 'sub_profile_publish',
            status: 'ok',
            result: { status: 'published', action: 'publish', profileId: 'mobile-main', result: { sha256: 'abcdef1234567890' } },
          },
          {
            type: 'tool-result',
            toolCallId: 'w21-6',
            toolName: 'vps_direct_nic_probe',
            status: 'ok',
            result: { hostId: 'jp-tokyo-01', nicName: 'eth0', rttMs: 36 },
          },
          {
            type: 'tool-result',
            toolCallId: 'w21-7',
            toolName: 'workflow_save',
            status: 'ok',
            result: { status: 'saved', action: 'save', workflow: { id: 'wf-patrol-1', name: '东京夜间巡检' } },
          },
          {
            type: 'tool-result',
            toolCallId: 'w21-8',
            toolName: 'custom_node_manage',
            status: 'ok',
            result: { status: 'reset', action: 'reset_official', id: 'official.sub.sync_and_publish' },
          },
          {
            type: 'tool-result',
            toolCallId: 'w21-9',
            toolName: 'ui_nav',
            status: 'ok',
            result: { ok: true, nav: { route: 'settings', tab: 'probeHub' } },
          },
        ]}
      />,
    );

    const settledRow = screen.getByTestId('agent-tool-settled-row');
    expect(settledRow.textContent).toContain('已调用 9 个工具');
    expect(settledRow.textContent).toContain('读取实时探针遥测');
    assertStrictAsciiMono(container);

    // Expand vertical timeline and verify every Wave 21 structured row + strict ASCII .mono
    fireEvent.click(screen.getByTestId('agent-tool-trace-trigger'));
    expect(screen.getByTestId('agent-trace-probe-telemetry-row').textContent).toContain('3/4');
    expect(screen.getByTestId('agent-trace-probe-hub-row').textContent).toContain('deploy_cloudflare');
    expect(screen.getByTestId('agent-trace-sub-update-row').textContent).toContain('6 nodes');
    expect(screen.getByTestId('agent-trace-sub-compile-row').textContent).toContain('PASS');
    expect(screen.getByTestId('agent-trace-sub-publish-row').textContent).toContain('sha256:abcdef123456');
    expect(screen.getByTestId('agent-trace-direct-nic-row').textContent).toContain('36ms');
    expect(screen.getByTestId('agent-trace-workflow-saved-row').textContent).toContain('东京夜间巡检');
    expect(screen.getByTestId('agent-trace-custom-node-row').textContent).toContain('official.sub.sync_and_publish');
    expect(screen.getByTestId('agent-trace-ui-nav-row').textContent).toContain('settings / probeHub');
    assertStrictAsciiMono(container);
  });

  it('Wave 21 Track 4: exposes 13 capabilities in AgentCapabilitiesModal, forwards subscriptions & probeHub ui_nav in AgentDrawer, and renders Wave 21 HitlApprovalCard', () => {
    const onToggle = vi.fn();
    const { container, unmount } = render(
      <AgentCapabilitiesModal
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onOpenChange={vi.fn()}
        onToggleCapability={onToggle}
        onOpenFullSettings={vi.fn()}
      />,
    );

    expect(screen.getByTestId('agent-caps-modal-count').textContent).toBe('11/13');
    expect(screen.getByTestId('agent-caps-modal-row-subscriptionRead').textContent).toContain('读取节点与订阅');
    expect(screen.getByTestId('agent-caps-modal-row-subscriptionManage').textContent).toContain('管理与发布订阅');
    fireEvent.click(screen.getByTestId('agent-caps-modal-switch-subscriptionManage'));
    expect(onToggle).toHaveBeenCalledWith('subscriptionManage', false);
    assertStrictAsciiMono(container);
    unmount();

    // AgentDrawer forwards agent:ui_nav for subscriptions+tab and settings+probeHub cleanly via onUiNav
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      streamHandler = cb;
      return () => {};
    });
    const receivedNavs: AgentUiNavDirective[] = [];
    const { unmount: unmountDrawer } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
        onUiNav={(dir) => receivedNavs.push(dir)}
      />,
    );

    act(() => {
      streamHandler?.('agent:ui_nav', { route: 'subscriptions', tab: 'routing' });
      streamHandler?.('agent:ui_nav', { route: 'settings', tab: 'probeHub' });
    });
    expect(receivedNavs).toEqual([
      { route: 'subscriptions', tab: 'routing', hostId: undefined, workflowId: undefined, nodeId: undefined },
      { route: 'settings', tab: 'probeHub', hostId: undefined, workflowId: undefined, nodeId: undefined },
    ]);
    unmountDrawer();

    // HitlApprovalCard renders localized Wave 21 approval fallback titles cleanly
    const { container: hitlContainer } = render(
      <HitlApprovalCard
        locale="en-US"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-w21-probe',
          approvalKind: 'probe_hub_manage' as never,
          approvalStatus: 'pending',
        }}
        onApprove={vi.fn().mockResolvedValue(undefined)}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    expect(screen.getByTestId('agent-hitl-card-hitl-w21-probe').textContent).toContain('Manage probe hub');
    assertStrictAsciiMono(hitlContainer);
  });

  it('renders Wave 22 tool traces (sub_route_test, terminal_snippet_manage, sftp_chmod, clash_mihomo) and HITL cards cleanly with strict ASCII mono', () => {
    const toolCalls: UIMessagePart[] = [
      {
        type: 'tool-call',
        toolCallId: 'w22-tc-1',
        toolName: 'sub_route_test',
        status: 'ok',
        durationMs: 120,
        args: { profileId: 'default-routing', target: 'claude.ai', queryType: 'domain' },
      },
      {
        type: 'tool-call',
        toolCallId: 'w22-tc-2',
        toolName: 'terminal_snippet_manage',
        status: 'ok',
        durationMs: 180,
        args: { action: 'save', id: 'snip-mem', label: '查看内存', command: 'free -h' },
      },
      {
        type: 'tool-call',
        toolCallId: 'w22-tc-3',
        toolName: 'sftp_chmod',
        status: 'ok',
        durationMs: 260,
        args: { hostId: 'jp-tokyo-01', remotePath: '/etc/sing-box/config.json', modeOctal: '0600' },
      },
      {
        type: 'tool-call',
        toolCallId: 'w22-tc-4',
        toolName: 'sub_preview_compile',
        status: 'ok',
        durationMs: 310,
        args: { profileId: 'default-sub', targetFormat: 'clash_mihomo' },
      },
    ];
    const toolResults: UIMessagePart[] = [
      {
        type: 'tool-result',
        toolCallId: 'w22-tc-1',
        toolName: 'sub_route_test',
        status: 'ok',
        result: {
          target: 'claude.ai',
          matchedLayer: 'L1',
          targetSlot: 'strict',
          matchedRule: 'domain_suffix:claude.ai',
        },
      },
      {
        type: 'tool-result',
        toolCallId: 'w22-tc-2',
        toolName: 'terminal_snippet_manage',
        status: 'ok',
        result: { action: 'save', status: 'saved', id: 'snip-mem', label: '查看内存', count: 5 },
      },
      {
        type: 'tool-result',
        toolCallId: 'w22-tc-3',
        toolName: 'sftp_chmod',
        status: 'ok',
        result: {
          status: 'ok',
          hostId: 'jp-tokyo-01',
          remotePath: '/etc/sing-box/config.json',
          modeOctal: '0600',
        },
      },
      {
        type: 'tool-result',
        toolCallId: 'w22-tc-4',
        toolName: 'sub_preview_compile',
        status: 'ok',
        result: { ok: true, profileId: 'default-sub', targetFormat: 'clash_mihomo', nodeCount: 6 },
      },
    ];

    const { container: traceContainer } = render(
      <ToolTraceCollapsible
        toolCalls={toolCalls}
        toolResults={toolResults}
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={false}
      />,
    );

    const trigger = screen.getByTestId('agent-tool-trace-trigger');
    expect(trigger.textContent).toContain('分流命中测试');
    fireEvent.click(trigger);

    const routeRow = screen.getByTestId('agent-trace-sub-route-test-row');
    expect(routeRow.textContent).toContain('命中测试');
    expect(routeRow.textContent).toContain('claude.ai | L1 -> strict | domain_suffix:claude.ai');

    const snippetRow = screen.getByTestId('agent-trace-snippet-row');
    expect(snippetRow.textContent).toContain('快捷指令');
    expect(snippetRow.textContent).toContain('查看内存');
    expect(snippetRow.textContent).toContain('save | saved | snip-mem | 5 snippets');

    const chmodRow = screen.getByTestId('agent-trace-sftp-chmod-row');
    expect(chmodRow.textContent).toContain('权限变更');
    expect(chmodRow.textContent).toContain('chmod 0600 | /etc/sing-box/config.json | jp-tokyo-01 | ok');

    const compileRow = screen.getByTestId('agent-trace-sub-compile-row');
    expect(compileRow.textContent).toContain('clash_mihomo');

    assertStrictAsciiMono(traceContainer);

    // HitlApprovalCard for Wave 22 terminal_snippet_manage & sftp_chmod
    const { container: hitlW22 } = render(
      <>
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-w22-snippet',
            approvalKind: 'terminal_snippet_manage' as never,
            approvalStatus: 'pending',
            command: 'free -h',
          }}
          onApprove={vi.fn().mockResolvedValue(undefined)}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-w22-chmod',
            approvalKind: 'sftp_chmod' as never,
            approvalStatus: 'pending',
            remotePath: '/etc/sing-box/config.json',
            command: 'chmod 0600 /etc/sing-box/config.json',
          }}
          onApprove={vi.fn().mockResolvedValue(undefined)}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />
      </>,
    );

    const snippetCard = screen.getByTestId('agent-hitl-card-hitl-w22-snippet');
    expect(snippetCard.textContent).toContain('管理终端快捷指令');
    expect(screen.getByTestId('agent-hitl-snippet-cmd-hitl-w22-snippet').textContent).toContain('free -h');

    const chmodCard = screen.getByTestId('agent-hitl-card-hitl-w22-chmod');
    expect(chmodCard.textContent).toContain('修改远端文件权限');
    expect(screen.getByTestId('agent-hitl-sftp-chmod-hitl-w22-chmod').textContent).toContain(
      '$ chmod 0600 /etc/sing-box/config.json',
    );
    expect(chmodCard.textContent).not.toContain('SFTP write ->');
    assertStrictAsciiMono(hitlW22);
  });

  it('renders Wave 23 workflow_test_step tool trace row and HITL approval card with strict ASCII mono', () => {
    const toolCalls: UIMessagePart[] = [
      {
        type: 'tool-call',
        toolCallId: 'w23-tc-1',
        toolName: 'workflow_test_step',
        status: 'ok',
        durationMs: 420,
        args: {
          targetHostId: 'jp-tokyo-01',
          node: { id: 'step_host_info', label: '① 主机基本信息采集', type: 'custom.node' },
        },
      },
    ];
    const toolResults: UIMessagePart[] = [
      {
        type: 'tool-result',
        toolCallId: 'w23-tc-1',
        toolName: 'workflow_test_step',
        status: 'ok',
        result: {
          runId: 'test_run_1',
          nodeId: 'step_host_info',
          status: 'completed',
          durationMs: 420,
          outputKeys: ['os', 'cpuCores', 'bbrEnabled'],
        },
      },
    ];

    const { container: traceContainer } = render(
      <ToolTraceCollapsible
        toolCalls={toolCalls}
        toolResults={toolResults}
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={false}
      />,
    );

    const trigger = screen.getByTestId('agent-tool-trace-trigger');
    expect(trigger.textContent).toContain('单步试跑工作流步骤');
    fireEvent.click(trigger);

    const testRow = screen.getByTestId('agent-trace-workflow-test-step-row');
    expect(testRow.textContent).toContain('单步试跑');
    expect(testRow.textContent).toContain('① 主机基本信息采集');
    expect(testRow.textContent).toContain('step_host_info | completed | 3 keys | 420ms');
    assertStrictAsciiMono(traceContainer);

    const { container: hitlW23 } = render(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-w23-teststep',
          approvalKind: 'workflow_test_step' as never,
          approvalStatus: 'pending',
          command: 'systemctl restart sing-box && sha256:abcdef123456',
        }}
        onApprove={vi.fn().mockResolvedValue(undefined)}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const card = screen.getByTestId('agent-hitl-card-hitl-w23-teststep');
    expect(card.textContent).toContain('单步试跑工作流步骤');
    expect(screen.getByTestId('agent-hitl-workflow-test-cmd-hitl-w23-teststep').textContent).toContain(
      'systemctl restart sing-box',
    );
    assertStrictAsciiMono(hitlW23);
  });

  it('renders Wave 24 workflow_preview_plan tool trace row with strict ASCII mono', () => {
    const toolCalls: UIMessagePart[] = [
      {
        type: 'tool-call',
        toolCallId: 'w24-tc-1',
        toolName: 'workflow_preview_plan',
        status: 'ok',
        durationMs: 95,
        args: { workflowId: 'wf-deploy-1', nodeId: 'step_singbox' },
      },
    ];
    const toolResults: UIMessagePart[] = [
      {
        type: 'tool-result',
        toolCallId: 'w24-tc-1',
        toolName: 'workflow_preview_plan',
        status: 'ok',
        result: {
          mode: 'step',
          nodeId: 'step_singbox',
          plan: {
            nodeId: 'step_singbox',
            targetKind: 'host',
            resolvedHosts: [{ id: 'jp-tokyo-01', name: 'JP-Tokyo-01', address: '203.0.113.42:22', sshRouteMode: 'system' }],
            actionSummary: '在 JP-Tokyo-01 上部署 AnyTLS + VLESS Reality',
            exactContentKind: 'shell_script',
            exactContent: 'install sing-box [已加密注入]',
            contentLang: 'sh',
            riskLevel: 'write_confirm',
            requiresApproval: true,
            engineMode: 'native_engine',
          },
        },
      },
    ];

    const { container } = render(
      <ToolTraceCollapsible
        toolCalls={toolCalls}
        toolResults={toolResults}
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={false}
      />,
    );

    const trigger = screen.getByTestId('agent-tool-trace-trigger');
    expect(trigger.textContent).toContain('预览剧本执行计划');
    fireEvent.click(trigger);

    const row = screen.getByTestId('agent-trace-workflow-preview-plan-row');
    expect(row.textContent).toContain('执行计划');
    expect(row.textContent).toContain('在 JP-Tokyo-01 上部署 AnyTLS + VLESS Reality');
    expect(row.textContent).toContain('step_singbox | host | shell_script | 1 host');
    assertStrictAsciiMono(container);
  });
});
