import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { qrSvg } from '@/lib/qr-svg';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  SUBSCRIPTION_QR_PREF_KEY,
  encodeBase64Utf8,
} from '@/features/subscription/subscriptionQrHelper';
import {
  StepsTimeline,
  StepsTimelineContent,
  StepsTimelineHeader,
  StepsTimelineItem,
  TextShimmer,
} from '@/components/ui';
import { AgentCapabilitiesModal } from '@/features/agent/AgentCapabilitiesModal';
import { AgentComposer } from '@/features/agent/AgentComposer';
import { AgentDrawer, type AgentUiNavDirective } from '@/features/agent/AgentDrawer';
import { AgentMessageList } from '@/features/agent/AgentMessageList';
import { formatCommandPreview, HitlApprovalCard } from '@/features/agent/HitlApprovalCard';
import { ThinkingBar } from '@/features/agent/ThinkingBar';
import { ToolTraceCollapsible } from '@/features/agent/ToolTraceCollapsible';
import { AgentSettingsTab } from '@/features/settings/AgentSettingsTab';
import type { UIMessagePart } from '@/lib/agent-types';
import { AgentApi, FlowApi, LogsApi, SubscriptionsApi } from '@/lib/bridge';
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

    // Advance live elapsed timer by 1.5s while streaming (500ms tick cadence)
    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(screen.getByTestId('agent-reasoning-elapsed-m-think-1').textContent).toBe('1.5s');

    // Wave 27: Skips elapsed timer ticks while document.hidden is true
    const hiddenSpy = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByTestId('agent-reasoning-elapsed-m-think-1').textContent).toBe('1.5s');
    hiddenSpy.mockRestore();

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
      vi.advanceTimersByTime(1500);
    });
    expect(screen.getByTestId('agent-tool-live-elapsed').textContent).toBe('1.5s');

    // Wave 27: Skips live tool elapsed timer ticks while document.hidden is true
    const hiddenSpy = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByTestId('agent-tool-live-elapsed').textContent).toBe('1.5s');
    hiddenSpy.mockRestore();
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

    // AgentDrawer does NOT duplicate the global agent:ui_nav subscription owned by App.tsx
    const subscribedEventLists: Array<readonly string[] | undefined> = [];
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb, opts) => {
      streamHandler = cb;
      subscribedEventLists.push(opts?.events);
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

    expect(subscribedEventLists.some((list) => list?.includes('agent:ui_nav'))).toBe(false);
    act(() => {
      streamHandler?.('agent:ui_nav', { route: 'subscriptions', tab: 'routing' });
      streamHandler?.('agent:ui_nav', { route: 'settings', tab: 'probeHub' });
    });
    expect(receivedNavs).toEqual([]);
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

  it('Wave 25 D7 & D8 + P2: AgentComposer exposes /flow and /init slash commands with keyboard nav, renders distill pill without duplicating /flow, and upgrades autonomy to 3 tiers in Composer & Settings', async () => {
    const onSend = vi.fn();
    const onChangeAutonomy = vi.fn();
    const legacySettings = {
      ...defaultSettings(),
      agent: {
        ...defaultSettings().agent,
        autonomy: 'controlled' as const,
      },
    };

    const { container, unmount } = render(
      <AgentComposer
        settings={legacySettings}
        locale="zh-CN"
        contextRefs={[]}
        hosts={[]}
        magpie={null}
        catalog={null}
        selectedProviderId="magpie-local"
        selectedModelId="magpie-default"
        streaming={false}
        canDistillSession={true}
        onAddContextRef={vi.fn()}
        onRemoveContextRef={vi.fn()}
        onSelectModel={vi.fn()}
        onChangeAutonomy={onChangeAutonomy}
        onOpenCapabilitiesModal={vi.fn()}
        onOpenAgentSettings={vi.fn()}
        onSend={onSend}
        onStop={vi.fn()}
      />,
    );

    // Distill pill renders cleanly without duplicating `/flow /flow`
    const distillPill = screen.getByTestId('agent-distill-flow-pill');
    expect(distillPill.textContent).toContain('/flow');
    expect(distillPill.textContent).not.toMatch(/\/flow.*\/flow/);
    fireEvent.click(distillPill);
    expect(onSend).toHaveBeenCalledWith('/flow');

    // Typing `/` shows slash popup with `/flow` and `/init` (ZERO /edit or /run!)
    const textarea = screen.getByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: '/' } });
    const slashPopover = screen.getByTestId('agent-slash-popover');
    const options = within(slashPopover).getAllByRole('option');
    expect(options).toHaveLength(2);
    expect(options[0]).toHaveAttribute('data-testid', 'agent-slash-option-flow');
    expect(options[1]).toHaveAttribute('data-testid', 'agent-slash-option-init');
    expect(slashPopover.textContent).not.toContain('/edit');
    expect(slashPopover.textContent).not.toContain('/run');

    // Pressing Enter selects and sends `/flow`
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onSend).toHaveBeenCalledTimes(2);
    expect(onSend).toHaveBeenLastCalledWith('/flow');

    // Typing `/` then ArrowDown + Enter selects and sends `/init`
    fireEvent.change(textarea, { target: { value: '/' } });
    fireEvent.keyDown(textarea, { key: 'ArrowDown' });
    expect(screen.getByTestId('agent-slash-option-init')).toHaveAttribute('aria-selected', 'true');
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onSend).toHaveBeenCalledTimes(3);
    expect(onSend).toHaveBeenLastCalledWith('/init');

    // Legacy 'controlled' smoothly maps to '严格确认' in Composer 3-tier selector
    expect(screen.getByTestId('agent-composer-autonomy-select').textContent).toContain('严格确认');
    assertStrictAsciiMono(container);
    unmount();

    // AgentSettingsTab also maps legacy 'controlled' -> '严格确认' and exposes 3 tiers
    const onPropose = vi.fn();
    const { container: settingsContainer } = render(
      <AgentSettingsTab settings={legacySettings} locale="zh-CN" onProposeHighRiskPatch={onPropose} />,
    );
    expect(screen.getByTestId('agent-autonomy-select').textContent).toContain('严格确认');
    assertStrictAsciiMono(settingsContainer);
  });

  it('Wave 25 D7: ToolTraceCollapsible renders workflow_update, workflow_distill_from_chat & workflow_run traces + visible inline Draft Review / Diff / Run cards', () => {
    const onReviewWorkflowDraft = vi.fn();
    const onOpenWorkflowRun = vi.fn();

    const { container } = render(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        isStreaming={false}
        onReviewWorkflowDraft={onReviewWorkflowDraft}
        onOpenWorkflowRun={onOpenWorkflowRun}
        toolCalls={[
          {
            type: 'tool-call',
            toolCallId: 'w25-tc-1',
            toolName: 'workflow_distill_from_chat',
            status: 'ok',
            durationMs: 140,
            args: { sessionId: 'sess-1', name: '对话固化部署流' },
          },
          {
            type: 'tool-call',
            toolCallId: 'w25-tc-2',
            toolName: 'workflow_update',
            status: 'ok',
            durationMs: 90,
            args: { workflowId: 'wf-draft-1', name: '对话固化部署流' },
          },
          {
            type: 'tool-call',
            toolCallId: 'w25-tc-3',
            toolName: 'workflow_run',
            status: 'ok',
            durationMs: 320,
            args: { workflowId: 'wf-draft-1' },
          },
        ]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'w25-tc-1',
            toolName: 'workflow_distill_from_chat',
            status: 'ok',
            result: {
              status: 'distilled',
              isDraftFromChat: true,
              workflowId: 'wf-draft-1',
              workflowName: '对话固化部署流',
              retainedStepCount: 3,
              filteredNoiseCount: 2,
              boundHosts: ['JP-Tokyo-01'],
              steps: ['检查端口占用', '部署 sing-box 双协议', '本机网卡快测'],
            },
          },
          {
            type: 'tool-result',
            toolCallId: 'w25-tc-2',
            toolName: 'workflow_update',
            status: 'ok',
            result: {
              status: 'updated',
              workflowId: 'wf-draft-1',
              name: '对话固化部署流',
              isTrusted: false,
              trustInvalidated: true,
              diffs: ['将 VLESS 端口从 11443 改为 20443'],
              stepCount: 3,
            },
          },
          {
            type: 'tool-result',
            toolCallId: 'w25-tc-3',
            toolName: 'workflow_run',
            status: 'ok',
            result: {
              status: 'passed',
              autoExecuted: true,
              workflowId: 'wf-draft-1',
              workflowName: '对话固化部署流',
              runId: 'run-auto-99',
              hostCount: 2,
              passedHosts: 2,
              failedHosts: 0,
              summary: '2 台主机全部自动完成',
            },
          },
        ]}
      />,
    );

    // Inline cards are immediately visible even while tool trace is collapsed!
    expect(screen.getByTestId('agent-workflow-draft-card')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('agent-workflow-draft-review-btn'));
    expect(onReviewWorkflowDraft).toHaveBeenCalledWith('wf-draft-1');

    expect(screen.getByTestId('agent-workflow-diff-card').textContent).toContain('20443');

    expect(screen.getByTestId('agent-workflow-run-card')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('agent-workflow-run-open-btn'));
    expect(onOpenWorkflowRun).toHaveBeenCalledWith('wf-draft-1', 'run-auto-99');

    // Expand collapsed trace to inspect Wave 25 structured rows
    fireEvent.click(screen.getByTestId('agent-tool-trace-trigger'));
    expect(screen.getByTestId('agent-trace-workflow-distilled-row')).toBeInTheDocument();
    expect(screen.getByTestId('agent-trace-workflow-updated-row')).toBeInTheDocument();
    expect(screen.getByTestId('agent-trace-workflow-run-row')).toBeInTheDocument();
    assertStrictAsciiMono(container);
  });

  it('Wave 25 D8: HitlApprovalCard displays L1/L2 badges and allows session-host grant ONLY on L1 (strictly forbidden on L2)', async () => {
    const onApproveWithScope = vi.fn().mockResolvedValue(undefined);

    const { container } = render(
      <>
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-l1-single',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: '重载 sing-box 服务',
            command: 'systemctl reload sing-box',
            riskTier: 'L1',
            canGrantSessionHost: true,
          }}
          onApprove={vi.fn().mockResolvedValue(undefined)}
          onApproveWithScope={onApproveWithScope}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-l2-danger',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: '高危删除操作',
            command: 'rm -rf /tmp/old-data',
            riskTier: 'L2',
            canGrantSessionHost: true, // Even if mis-flagged true, UI MUST strictly block L2 grant!
          }}
          onApprove={vi.fn().mockResolvedValue(undefined)}
          onApproveWithScope={onApproveWithScope}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />
      </>,
    );

    expect(screen.getByTestId('agent-hitl-risk-tier-hitl-l1-single').textContent).toContain('L1');
    const grantBtn = screen.getByTestId('agent-hitl-grant-session-btn-hitl-l1-single');
    fireEvent.click(grantBtn);
    expect(onApproveWithScope).toHaveBeenCalledWith(
      'hitl-l1-single',
      'systemctl reload sing-box',
      true,
    );

    expect(screen.getByTestId('agent-hitl-risk-tier-hitl-l2-danger').textContent).toContain('L2');
    expect(screen.queryByTestId('agent-hitl-grant-session-btn-hitl-l2-danger')).not.toBeInTheDocument();
    assertStrictAsciiMono(container);

    // Rejected approval must never show stale PENDING on matrix host rows (#533)
    const { container: rejContainer } = render(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-l2-rejected',
          approvalKind: 'ssh_exec',
          approvalStatus: 'rejected',
          summary: '已拒绝的高危命令',
          command: 'rm -rf /tmp/old-data',
          riskTier: 'L2',
          matrix: [
            { hostId: 'jp-tokyo-01', hostName: 'JP-Tokyo-01', status: 'pending', exitCode: 0, durationMs: 0 },
          ],
        }}
        onApprove={vi.fn().mockResolvedValue(undefined)}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    const rejRowBadge = screen.getByTestId('agent-hitl-matrix-status-hitl-l2-rejected-jp-tokyo-01');
    expect(rejRowBadge.textContent).toBe('REJECTED');
    expect(rejRowBadge.textContent).not.toContain('PENDING');
    assertStrictAsciiMono(rejContainer);
  });

  it('Wave 25 D7 & D8: AgentDrawer shows activeWorkflow awareness pill, attaches workflow context on send, and merges >=2 same-turn pending approvals into compact Batch Approval Card', async () => {
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      streamHandler = cb;
      return () => {};
    });
    const sendSpy = vi.spyOn(AgentApi, 'sendMessage').mockResolvedValue({
      sessionId: 'sess-w25',
      messageId: 'msg-u-1',
      runId: 'run-w25',
    });
    const batchApproveSpy = vi.spyOn(AgentApi, 'approveHitlBatch').mockResolvedValue([
      { approvalId: 'b-1', status: 'approved' } as never,
      { approvalId: 'b-2', status: 'approved' } as never,
    ]);

    const { container } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        activeWorkflow={{ id: 'wf-active-1', name: '日本主机每日巡检' }}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    expect(screen.getByTestId('agent-active-workflow-pill').textContent).toContain('日本主机每日巡检');

    // Send a natural language edit message -> activeWorkflow is automatically attached in contextRefs
    const textarea = screen.getByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: '把端口改成 20443' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    expect(sendSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        prompt: '把端口改成 20443',
        contextRefs: expect.arrayContaining([
          expect.objectContaining({
            type: 'flow',
            id: 'flow:wf-active-1',
            label: 'flow:wf-active-1',
            slug: 'wf-active-1',
          }),
        ]),
      }),
    );

    // Emit 2 pending approval requests in the same assistant turn -> merged into ONE Batch Approval Card!
    act(() => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w25',
        runId: 'run-w25',
        messageId: 'msg-a-1',
        eventType: 'part',
        part: {
          type: 'approval-request',
          approvalId: 'b-1',
          approvalKind: 'ssh_exec',
          approvalStatus: 'pending',
          summary: '重载 nginx 配置',
          command: 'systemctl reload nginx',
          riskTier: 'L1',
          canGrantSessionHost: true,
        },
      });
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w25',
        runId: 'run-w25',
        messageId: 'msg-a-1',
        eventType: 'part',
        part: {
          type: 'approval-request',
          approvalId: 'b-2',
          approvalKind: 'ssh_exec',
          approvalStatus: 'pending',
          summary: '重启 sing-box 服务',
          command: 'systemctl restart sing-box',
          riskTier: 'L1',
          canGrantSessionHost: true,
        },
      });
    });

    const batchCard = await screen.findByTestId('agent-batch-hitl-card');
    expect(batchCard).toBeInTheDocument();
    expect(batchCard.textContent).toContain('本轮待执行清单（2 项）');
    // Individual cards are suppressed while merged
    expect(screen.queryByTestId('agent-hitl-card-b-1')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-hitl-card-b-2')).not.toBeInTheDocument();

    // All selected are L1 with canGrantSessionHost -> session grant button is visible
    expect(screen.getByTestId('agent-batch-hitl-grant-session-btn')).toBeInTheDocument();

    // Click Approve All -> calls AgentApi.approveHitlBatch(['b-1', 'b-2'], false)
    fireEvent.click(screen.getByTestId('agent-batch-hitl-approve-btn'));
    await vi.waitFor(() => expect(batchApproveSpy).toHaveBeenCalledWith(['b-1', 'b-2'], false));
    assertStrictAsciiMono(container);
  });

  it('Wave 28 Req 1: Fork-from-here opens Route A ConfirmDialog with preview, cancels safely, and confirms fork cleanly (zh-CN & en-US)', async () => {
    vi.spyOn(LogsApi, 'subscribe').mockImplementation(() => () => {});
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([
      {
        id: 'sess-fork-1',
        title: '节点排障会话',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-12-02T10:00:00Z',
        updatedAt: '2026-12-02T10:00:00Z',
        messageCount: 3,
      },
    ]);
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue({
      session: {
        id: 'sess-fork-1',
        title: '节点排障会话',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-12-02T10:00:00Z',
        updatedAt: '2026-12-02T10:00:00Z',
        messageCount: 3,
      },
      messages: [
        {
          id: 'm-u-1',
          sessionId: 'sess-fork-1',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: '检查日本节点 443 端口' }],
          plainText: '检查日本节点 443 端口',
          createdAt: '2026-12-02T10:00:00Z',
        },
        {
          id: 'm-a-1',
          sessionId: 'sess-fork-1',
          seq: 2,
          role: 'assistant',
          parts: [{ type: 'text', text: 'JP-Tokyo-01 443 端口监听正常，TLS 握手延迟 38ms。' }],
          plainText: 'JP-Tokyo-01 443 端口监听正常，TLS 握手延迟 38ms。',
          modelId: 'qwen3-32b',
          createdAt: '2026-12-02T10:00:05Z',
        },
        {
          id: 'm-u-2',
          sessionId: 'sess-fork-1',
          seq: 3,
          role: 'user',
          parts: [{ type: 'text', text: '再测一次新加坡节点' }],
          plainText: '再测一次新加坡节点',
          createdAt: '2026-12-02T10:01:00Z',
        },
      ],
    });
    const forkSpy = vi.spyOn(AgentApi, 'forkSession').mockResolvedValue({
      session: {
        id: 'sess-fork-branch',
        title: '节点排障会话 (Branch)',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-12-02T10:02:00Z',
        updatedAt: '2026-12-02T10:02:00Z',
        messageCount: 2,
      },
      messages: [
        {
          id: 'm-u-1',
          sessionId: 'sess-fork-branch',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: '检查日本节点 443 端口' }],
          plainText: '检查日本节点 443 端口',
          createdAt: '2026-12-02T10:00:00Z',
        },
        {
          id: 'm-a-1',
          sessionId: 'sess-fork-branch',
          seq: 2,
          role: 'assistant',
          parts: [{ type: 'text', text: 'JP-Tokyo-01 443 端口监听正常，TLS 握手延迟 38ms。' }],
          plainText: 'JP-Tokyo-01 443 端口监听正常，TLS 握手延迟 38ms。',
          modelId: 'qwen3-32b',
          createdAt: '2026-12-02T10:00:05Z',
        },
      ],
    });

    const { container, rerender } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    // Open history and load session
    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    fireEvent.click(await screen.findByTestId('agent-history-card-sess-fork-1'));
    const forkBtn = await screen.findByTestId('agent-msg-fork-m-a-1');

    // Click Fork -> MUST open ConfirmDialog first without calling forkSession!
    fireEvent.click(forkBtn);
    expect(forkSpy).not.toHaveBeenCalled();
    const confirmDlg = screen.getByTestId('agent-fork-confirm-dialog');
    expect(confirmDlg).toBeInTheDocument();
    expect(screen.getByTestId('agent-fork-confirm-preview').textContent).toContain('JP-Tokyo-01 443');
    expect(confirmDlg.textContent).not.toContain('agent.fork.');
    assertStrictAsciiMono(confirmDlg);

    // Cancel closes dialog without calling forkSession
    fireEvent.click(screen.getByTestId('agent-fork-confirm-dialog-cancel'));
    expect(screen.queryByTestId('agent-fork-confirm-dialog')).not.toBeInTheDocument();
    expect(forkSpy).not.toHaveBeenCalled();

    // Switch to en-US and verify zero CJK in Fork ConfirmDialog labels
    rerender(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="en-US"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId('agent-msg-fork-m-a-1'));
    const enDlg = screen.getByTestId('agent-fork-confirm-dialog');
    expect(enDlg.textContent).not.toContain('agent.fork.');
    expect(enDlg.textContent).toContain('Fork');

    // Confirm invokes AgentApi.forkSession and switches to branched session
    fireEvent.click(screen.getByTestId('agent-fork-confirm-dialog-confirm'));
    await vi.waitFor(() => expect(forkSpy).toHaveBeenCalledWith('sess-fork-1', 'm-a-1'));
    await vi.waitFor(() => {
      expect(screen.queryByTestId('agent-fork-confirm-dialog')).not.toBeInTheDocument();
    });
    assertStrictAsciiMono(container);
  });

  it('Wave 28 Req 2A: enforces runId isolation, activeRunId re-attach on loadSession & sse:reconnected, and renders truncated 1-click Continue banner', async () => {
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    let subscribedEvents: readonly string[] | undefined;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb, opts) => {
      streamHandler = cb;
      subscribedEvents = opts?.events;
      return () => {};
    });
    const sendSpy = vi
      .spyOn(AgentApi, 'sendMessage')
      .mockResolvedValueOnce({
        sessionId: 'sess-w28-iso',
        messageId: 'msg-u-1',
        runId: 'run-old',
      })
      .mockResolvedValueOnce({
        sessionId: 'sess-w28-iso',
        messageId: 'msg-u-2',
        runId: 'run-new',
      })
      .mockResolvedValueOnce({
        sessionId: 'sess-w28-iso',
        messageId: 'msg-u-3',
        runId: 'run-cont',
      });

    const getSessionSpy = vi.spyOn(AgentApi, 'getSession').mockResolvedValue({
      session: {
        id: 'sess-w28-iso',
        title: 'Isolation Session',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-12-02T10:00:00Z',
        updatedAt: '2026-12-02T10:00:00Z',
        messageCount: 2,
      },
      messages: [
        {
          id: 'msg-u-2',
          sessionId: 'sess-w28-iso',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: 'Steer now' }],
          plainText: 'Steer now',
          createdAt: '2026-12-02T10:00:01Z',
        },
        {
          id: 'msg-a-2',
          sessionId: 'sess-w28-iso',
          seq: 2,
          role: 'assistant',
          parts: [{ type: 'text', text: 'Partial output before cutoff...' }],
          plainText: 'Partial output before cutoff...',
          createdAt: '2026-12-02T10:00:05Z',
        },
      ],
      activeRunId: 'run-new',
    });

    render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    expect(subscribedEvents).toContain('sse:reconnected');

    // Start run-old
    const textarea = screen.getByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: 'Initial query' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('agent-composer-stop-btn')).toHaveAttribute('data-spinning', 'true');

    // Type new instruction while running and press Ctrl+Enter -> atomic interrupt: true (starts run-new)
    fireEvent.change(textarea, { target: { value: 'Steer now' } });
    fireEvent.keyDown(textarea, { key: 'Enter', ctrlKey: true });
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(2));
    expect(sendSpy.mock.calls[1][0]).toEqual(
      expect.objectContaining({
        sessionId: 'sess-w28-iso',
        prompt: 'Steer now',
        interrupt: true,
      }),
    );

    // Trailing aborted/part event from stale run-old MUST NOT kill run-new or clear spinning Stop button!
    act(() => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w28-iso',
        runId: 'run-old',
        messageId: 'msg-a-old',
        eventType: 'part',
        part: { type: 'text', text: 'STALE-LEAK-TEXT' },
      });
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w28-iso',
        runId: 'run-old',
        eventType: 'aborted',
        stopReason: 'aborted',
      });
    });
    expect(screen.getByTestId('agent-composer-stop-btn')).toBeInTheDocument();
    expect(screen.queryByText(/STALE-LEAK-TEXT/)).not.toBeInTheDocument();

    // sse:reconnected resyncs session and keeps activeRunId ('run-new') attached
    act(() => {
      streamHandler?.('sse:reconnected', { reconnectedAt: Date.now() });
    });
    await vi.waitFor(() => expect(getSessionSpy).toHaveBeenCalledWith('sess-w28-iso'));
    expect(screen.getByTestId('agent-composer-stop-btn')).toBeInTheDocument();

    // Now run-new finishes with truncated=true (stopReason: 'max_tool_rounds') -> shows Continue banner!
    getSessionSpy.mockResolvedValueOnce({
      session: {
        id: 'sess-w28-iso',
        title: 'Isolation Session',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-12-02T10:00:00Z',
        updatedAt: '2026-12-02T10:00:00Z',
        messageCount: 2,
      },
      messages: [
        {
          id: 'msg-u-2',
          sessionId: 'sess-w28-iso',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: 'Steer now' }],
          plainText: 'Steer now',
          createdAt: '2026-12-02T10:00:01Z',
        },
        {
          id: 'msg-a-2',
          sessionId: 'sess-w28-iso',
          seq: 2,
          role: 'assistant',
          parts: [{ type: 'text', text: 'Partial output before cutoff...' }],
          plainText: 'Partial output before cutoff...',
          createdAt: '2026-12-02T10:00:05Z',
        },
      ],
    });
    act(() => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w28-iso',
        runId: 'run-new',
        eventType: 'finish',
        stopReason: 'max_tool_rounds',
        truncated: true,
      });
    });
    const truncBanner = await screen.findByTestId('agent-truncated-banner');
    expect(truncBanner).toBeInTheDocument();
    expect(truncBanner.textContent).not.toContain('agent.truncated.');

    // Click 1-click Continue -> dispatches continuation prompt!
    fireEvent.click(screen.getByTestId('agent-continue-truncated-btn'));
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(3));
    expect(screen.queryByTestId('agent-truncated-banner')).not.toBeInTheDocument();
  });

  it('Wave 28 Req 2B: AGY-style mid-run Queue (Enter), Edit/Remove/Clear, auto-FIFO ONLY on clean finish (paused on waiting_hitl/aborted), and queue-row Send Now (interrupt: true)', async () => {
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      streamHandler = cb;
      return () => {};
    });
    const sendSpy = vi
      .spyOn(AgentApi, 'sendMessage')
      .mockResolvedValueOnce({
        sessionId: 'sess-w28-q',
        messageId: 'msg-q-u1',
        runId: 'run-q-1',
      })
      .mockResolvedValueOnce({
        sessionId: 'sess-w28-q',
        messageId: 'msg-q-u2',
        runId: 'run-q-2',
      })
      .mockResolvedValueOnce({
        sessionId: 'sess-w28-q',
        messageId: 'msg-q-u3',
        runId: 'run-q-3',
      });
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue({
      session: {
        id: 'sess-w28-q',
        title: 'Queue Session',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-12-02T10:00:00Z',
        updatedAt: '2026-12-02T10:00:00Z',
        messageCount: 2,
      },
      messages: [
        {
          id: 'msg-q-u1',
          sessionId: 'sess-w28-q',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: 'Step 1 check' }],
          plainText: 'Step 1 check',
          createdAt: '2026-12-02T10:00:00Z',
        },
        {
          id: 'msg-q-a1',
          sessionId: 'sess-w28-q',
          seq: 2,
          role: 'assistant',
          parts: [{ type: 'text', text: 'Step 1 done.' }],
          plainText: 'Step 1 done.',
          createdAt: '2026-12-02T10:00:03Z',
        },
      ],
    });

    const { container } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="en-US"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const textarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: 'Step 1 check' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(1));

    // While running, typing reveals mid-run Queue & Send Now controls without disabling textarea
    fireEvent.change(textarea, { target: { value: 'Queued follow-up A' } });
    expect(screen.getByTestId('agent-composer-midrun-actions')).toBeInTheDocument();
    expect(screen.getByTestId('agent-composer-queue-btn')).toBeInTheDocument();
    expect(screen.getByTestId('agent-composer-steer-btn')).toBeInTheDocument();

    // Press Enter while running -> queues item A (does NOT call sendMessage yet!)
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(sendSpy).toHaveBeenCalledTimes(1);
    expect(textarea.value).toBe('');
    expect(screen.getByTestId('agent-queue-bar')).toBeInTheDocument();
    expect(screen.getByTestId('agent-queue-bar').textContent).toContain('Queued follow-up A');

    // Queue a second item B and third item C
    fireEvent.change(textarea, { target: { value: 'Queued follow-up B' } });
    fireEvent.click(screen.getByTestId('agent-composer-queue-btn'));
    fireEvent.change(textarea, { target: { value: 'Queued follow-up C' } });
    fireEvent.click(screen.getByTestId('agent-composer-queue-btn'));

    const qItems = screen.getAllByTestId(/^agent-queue-item-/);
    expect(qItems).toHaveLength(3);

    // Zero CJK in en-US queue bar & composer!
    expect(hasCjk(screen.getByTestId('agent-queue-bar').textContent || '')).toBe(false);
    expect(screen.getByTestId('agent-queue-bar').textContent).not.toContain('agent.queue.');
    assertStrictAsciiMono(container);

    // Edit item C -> pulls text back into composer and removes item C from queue
    const itemCId = qItems[2].getAttribute('data-testid')!.replace('agent-queue-item-', '');
    fireEvent.click(screen.getByTestId(`agent-queue-edit-${itemCId}`));
    expect(textarea.value).toBe('Queued follow-up C');
    expect(screen.getAllByTestId(/^agent-queue-item-/)).toHaveLength(2);
    fireEvent.change(textarea, { target: { value: '' } });

    // Clean finish on run-q-1 -> auto-dequeues FIFO head ('Queued follow-up A') and dispatches run-q-2!
    act(() => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w28-q',
        runId: 'run-q-1',
        eventType: 'finish',
        stopReason: 'stop',
      });
    });
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(2));
    expect(sendSpy.mock.calls[1][0]).toEqual(
      expect.objectContaining({
        sessionId: 'sess-w28-q',
        prompt: 'Queued follow-up A',
      }),
    );
    expect(screen.getAllByTestId(/^agent-queue-item-/)).toHaveLength(1);

    // Queue-row Send Now on item B while run-q-2 is running -> interrupts immediately with interrupt: true!
    const remainingItemBId = screen
      .getAllByTestId(/^agent-queue-item-/)[0]
      .getAttribute('data-testid')!
      .replace('agent-queue-item-', '');
    fireEvent.click(screen.getByTestId(`agent-queue-send-now-${remainingItemBId}`));
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(3));
    expect(sendSpy.mock.calls[2][0]).toEqual(
      expect.objectContaining({
        sessionId: 'sess-w28-q',
        prompt: 'Queued follow-up B',
        interrupt: true,
      }),
    );
    expect(screen.queryByTestId('agent-queue-bar')).not.toBeInTheDocument();

    // Queue another item D, then finish with stopReason='waiting_hitl' -> MUST NOT auto-dispatch!
    fireEvent.change(textarea, { target: { value: 'Wait for HITL first' } });
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(screen.getByTestId('agent-queue-bar')).toBeInTheDocument();

    act(() => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w28-q',
        runId: 'run-q-3',
        eventType: 'finish',
        stopReason: 'waiting_hitl',
      });
    });
    await vi.waitFor(() => {
      expect(screen.getByTestId('agent-queue-send-next-btn')).toBeInTheDocument();
    });
    expect(sendSpy).toHaveBeenCalledTimes(3);

    // Clear removes remaining paused queue cleanly
    fireEvent.click(screen.getByTestId('agent-queue-clear-btn'));
    expect(screen.queryByTestId('agent-queue-bar')).not.toBeInTheDocument();
  });

  it('Wave 28 Phase 2 Regression: in-flight interrupt:true ignores untracked background aborted SSE and double-click Send Next never duplicates', async () => {
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      streamHandler = cb;
      return () => {};
    });

    const seedDetail = {
      session: {
        id: 'sess-w28-adv',
        title: 'Interrupt Race',
        category: 'manual' as const,
        createdAt: '2026-12-02T00:00:00Z',
        updatedAt: '2026-12-02T00:00:00Z',
        messageCount: 1,
        hostIds: [],
        pinned: false,
        archived: false,
        unread: false,
      },
      messages: [
        {
          id: 'msg-u-0',
          sessionId: 'sess-w28-adv',
          seq: 1,
          role: 'user' as const,
          parts: [{ type: 'text' as const, text: 'Initial prompt' }],
          plainText: 'Initial prompt',
          createdAt: '2026-12-02T00:00:00Z',
        },
      ],
      activeRunId: 'run-old',
    };
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([seedDetail.session]);
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue(seedDetail);

    let resolveSteer!: (val: { sessionId: string; runId: string; messageId: string }) => void;
    const steerPromise = new Promise<{ sessionId: string; runId: string; messageId: string }>(
      (resolve) => {
        resolveSteer = resolve;
      },
    );
    const sendSpy = vi
      .spyOn(AgentApi, 'sendMessage')
      .mockResolvedValueOnce({ sessionId: 'sess-w28-adv', runId: 'run-old', messageId: 'msg-u-0' })
      .mockReturnValueOnce(steerPromise)
      .mockResolvedValue({ sessionId: 'sess-w28-adv', runId: 'run-q-once', messageId: 'msg-q-once' });

    render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="en-US"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const textarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: 'Initial prompt' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(1));
    await vi.waitFor(() => {
      expect(screen.getByTestId('agent-composer-stop-btn')).toBeInTheDocument();
    });

    // User triggers Ctrl+Enter Send Now (interrupt: true) while an untracked background cont_* is running
    fireEvent.change(textarea, { target: { value: 'Pivot immediately' } });
    fireEvent.keyDown(textarea, { key: 'Enter', ctrlKey: true });
    expect(sendSpy).toHaveBeenCalledTimes(2);
    expect(sendSpy.mock.calls[1][0]).toEqual(
      expect.objectContaining({
        sessionId: 'sess-w28-adv',
        prompt: 'Pivot immediately',
        interrupt: true,
      }),
    );

    // Untracked background cont_* emits aborted BEFORE transport.send resolves -> MUST NOT kill in-flight steer!
    act(() => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w28-adv',
        runId: 'cont_untracked_bg',
        eventType: 'aborted',
        stopReason: 'aborted',
      });
    });

    // Now resolve the steer RPC -> active streaming MUST latch onto run-new-steer!
    await act(async () => {
      resolveSteer({
        sessionId: 'sess-w28-adv',
        runId: 'run-new-steer',
        messageId: 'msg-u-steer',
      });
      await steerPromise;
    });
    expect(screen.getByTestId('agent-composer-stop-btn')).toBeInTheDocument();

    // Queue 1 follow-up, pause on aborted, then click Send Next twice synchronously -> MUST dispatch ONCE!
    fireEvent.change(textarea, { target: { value: 'Single dispatch only' } });
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(screen.getByTestId('agent-queue-bar')).toBeInTheDocument();

    act(() => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-w28-adv',
        runId: 'run-new-steer',
        eventType: 'aborted',
        stopReason: 'aborted',
      });
    });

    const sendNextBtn = await screen.findByTestId('agent-queue-send-next-btn');
    fireEvent.click(sendNextBtn);
    fireEvent.click(sendNextBtn);
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(3));
    expect(sendSpy).toHaveBeenCalledTimes(3);
  });

  it('Wave 29 C3: reverses L1 smart-mode CTA hierarchy (session auto-grant PRIMARY, approve-once secondary) while keeping L2 strictly single-use (zh-CN & en-US)', async () => {
    const onApprove = vi.fn().mockResolvedValue(undefined);
    const onApproveWithScope = vi.fn().mockResolvedValue(undefined);

    const { container, rerender } = render(
      <>
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'w29-l1',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: '重启节点服务',
            command: 'systemctl restart sing-box',
            riskTier: 'L1',
            canGrantSessionHost: true,
          }}
          onApprove={onApprove}
          onApproveWithScope={onApproveWithScope}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'w29-l2',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: '高危目录清理',
            command: 'rm -rf /tmp/stale',
            riskTier: 'L2',
            canGrantSessionHost: true,
          }}
          onApprove={onApprove}
          onApproveWithScope={onApproveWithScope}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />
      </>,
    );

    const l1PrimaryGrant = screen.getByTestId('agent-hitl-grant-session-btn-w29-l1');
    const l1SecondaryOnce = screen.getByTestId('agent-hitl-approve-btn-w29-l1');
    expect(l1PrimaryGrant).toHaveAttribute('data-cta-tier', 'primary');
    expect(l1SecondaryOnce).toHaveAttribute('data-cta-tier', 'secondary');
    expect(l1PrimaryGrant.textContent).toContain('批准并本会话自动执行此主机');
    expect(l1SecondaryOnce.textContent).toContain('仅批本次');

    // L2 card MUST NOT render session auto-grant button
    expect(screen.queryByTestId('agent-hitl-grant-session-btn-w29-l2')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-hitl-approve-btn-w29-l2')).toHaveAttribute('data-cta-tier', 'primary');

    await act(async () => {
      fireEvent.click(l1PrimaryGrant);
    });
    expect(onApproveWithScope).toHaveBeenCalledWith('w29-l1', 'systemctl restart sing-box', true);
    await act(async () => {
      fireEvent.click(l1SecondaryOnce);
    });
    expect(onApprove).toHaveBeenCalledWith('w29-l1', 'systemctl restart sing-box', undefined, undefined);
    assertStrictAsciiMono(container);

    // Switch to en-US and verify zero CJK + exact reversed CTA labels
    rerender(
      <HitlApprovalCard
        locale="en-US"
        part={{
          type: 'approval-request',
          approvalId: 'w29-l1-en',
          approvalKind: 'ssh_exec',
          approvalStatus: 'pending',
          summary: 'Restart sing-box service',
          command: 'systemctl restart sing-box',
          riskTier: 'L1',
          canGrantSessionHost: true,
        }}
        onApprove={onApprove}
        onApproveWithScope={onApproveWithScope}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    const enCard = screen.getByTestId('agent-hitl-card-w29-l1-en');
    expect(hasCjk(enCard.textContent || '')).toBe(false);
    expect(screen.getByTestId('agent-hitl-grant-session-btn-w29-l1-en')).toHaveAttribute('data-cta-tier', 'primary');
    expect(screen.getByTestId('agent-hitl-approve-btn-w29-l1-en')).toHaveAttribute('data-cta-tier', 'secondary');
  });

  it('Wave 29 C3: renders flow_run L2 Line-Level Diff & Declared Effects approval card with strict ASCII mono even when diff contains CJK comments', async () => {
    const onApprove = vi.fn().mockResolvedValue(undefined);
    const diffPayload = {
      slug: '5-step-onboard',
      firstTrust: false,
      trusted: false,
      readOnly: false,
      oldDigest: 'aaa111222333444555',
      newDigest: 'bbb666777888999000',
      declaredEffects: ['host.tags', 'sub.nodes', 'probe.enroll'],
      changedFiles: [
        {
          path: 'scripts/03-deploy-singbox/run.sh',
          status: 'modified',
          lines: [
            { kind: 'context', oldLine: 1, newLine: 1, text: '#!/usr/bin/env bash' },
            { kind: 'remove', oldLine: 2, text: 'PORT=443' },
            { kind: 'add', newLine: 2, text: 'PORT=20443 # 修改监听端口为 20443' },
          ],
        },
      ],
      summary: 'Modified sing-box listen port',
    };

    const { container, rerender } = render(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-flow-diff-1',
          approvalKind: 'flow_run',
          approvalStatus: 'pending',
          summary: '信任并运行流程 5-step-onboard',
          riskTier: 'L2',
          canGrantSessionHost: true, // L2 MUST ignore and forbid session grant
          flowSlug: '5-step-onboard',
          flowTrustDiff: diffPayload,
        }}
        onApprove={onApprove}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    expect(screen.queryByTestId('agent-hitl-grant-session-btn-hitl-flow-diff-1')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-hitl-flow-trust-hitl-flow-diff-1')).toBeInTheDocument();
    const effectsEl = screen.getByTestId('agent-hitl-flow-effects-hitl-flow-diff-1');
    expect(effectsEl.textContent).toContain('host.tags');
    expect(effectsEl.textContent).toContain('sub.nodes');
    expect(effectsEl.textContent).toContain('probe.enroll');
    const diffEl = screen.getByTestId('agent-hitl-flow-diff-hitl-flow-diff-1');
    expect(diffEl.textContent).toContain('scripts/03-deploy-singbox/run.sh');
    expect(diffEl.textContent).toContain('PORT=20443');
    // Crucial: CJK comment inside diff MUST NOT violate strict ASCII .mono!
    assertStrictAsciiMono(container);

    const trustBtn = screen.getByTestId('agent-hitl-approve-btn-hitl-flow-diff-1');
    expect(trustBtn.textContent).toContain('信任此代码版本并运行');
    fireEvent.click(trustBtn);
    await vi.waitFor(() =>
      expect(onApprove).toHaveBeenCalledWith('hitl-flow-diff-1', undefined, undefined, undefined),
    );

    // en-US parity with zero CJK in UI chrome
    rerender(
      <HitlApprovalCard
        locale="en-US"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-flow-diff-en',
          approvalKind: 'flow_run',
          approvalStatus: 'pending',
          summary: 'Trust and run flow 5-step-onboard',
          riskTier: 'L2',
          flowSlug: '5-step-onboard',
          flowTrustDiff: {
            ...diffPayload,
            changedFiles: [
              {
                path: 'scripts/03-deploy-singbox/run.sh',
                status: 'modified',
                lines: [{ kind: 'add', newLine: 2, text: 'PORT=20443' }],
              },
            ],
          },
        }}
        onApprove={onApprove}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    const enFlowCard = screen.getByTestId('agent-hitl-card-hitl-flow-diff-en');
    expect(hasCjk(enFlowCard.textContent || '')).toBe(false);
    expect(screen.getByTestId('agent-hitl-approve-btn-hitl-flow-diff-en').textContent).toContain(
      'Trust This Version & Run',
    );
  });

  it('Wave 29 C3: renders all 5 Flow v2 tools, /flow orphan tool-result draft card, FlowApi @flow:<slug> attachment & agent_rescue handoff', async () => {
    const onReviewDraft = vi.fn();
    const onOpenRun = vi.fn();

    const { container } = render(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={true}
        isStreaming={false}
        onReviewWorkflowDraft={onReviewDraft}
        onOpenWorkflowRun={onOpenRun}
        toolCalls={[
          { type: 'tool-call', toolCallId: 'f1', toolName: 'flow_list', status: 'ok', args: {} },
          { type: 'tool-call', toolCallId: 'f2', toolName: 'flow_inspect', status: 'ok', args: { slug: '5-step-onboard' } },
          {
            type: 'tool-call',
            toolCallId: 'f3',
            toolName: 'flow_upsert',
            status: 'ok',
            args: { slug: '5-step-onboard', files: { 'scripts/03-deploy-singbox/run.sh': 'echo ok' } },
          },
          { type: 'tool-call', toolCallId: 'f4', toolName: 'flow_run', status: 'ok', args: { slug: '5-step-onboard' } },
          { type: 'tool-call', toolCallId: 'f5', toolName: 'flow_runs_read', status: 'ok', args: { slug: '5-step-onboard' } },
        ]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'f1',
            toolName: 'flow_list',
            status: 'ok',
            result: { count: 2, flows: [{ slug: '5-step-onboard' }, { slug: 'daily-inspect' }] },
          },
          {
            type: 'tool-result',
            toolCallId: 'f2',
            toolName: 'flow_inspect',
            status: 'ok',
            result: { summary: { slug: '5-step-onboard', name: '新机 5 步上线', stepCount: 5, fileCount: 6 } },
          },
          {
            type: 'tool-result',
            toolCallId: 'f3',
            toolName: 'flow_upsert',
            status: 'ok',
            result: { summary: { slug: '5-step-onboard', name: '新机 5 步上线', hasUndo: true, readOnly: false } },
          },
          {
            type: 'tool-result',
            toolCallId: 'f4',
            toolName: 'flow_run',
            status: 'ok',
            result: {
              run: { id: 'run-v2-1', slug: '5-step-onboard', flowName: '新机 5 步上线', status: 'passed', summary: '全部 5 步通过' },
              hosts: { 'h-1': { status: 'passed' } },
            },
          },
          {
            type: 'tool-result',
            toolCallId: 'f5',
            toolName: 'flow_runs_read',
            status: 'ok',
            result: { slug: '5-step-onboard', count: 3, runs: [] },
          },
        ]}
      />,
    );

    // Inline Flow upsert & run cards render immediately below collapsed trace
    expect(screen.getByTestId('agent-flow-upsert-files').textContent).toContain('scripts/03-deploy-singbox/run.sh');
    fireEvent.click(screen.getByTestId('agent-flow-upsert-open-btn'));
    expect(onReviewDraft).toHaveBeenCalledWith('5-step-onboard');
    fireEvent.click(screen.getByTestId('agent-workflow-run-open-btn'));
    expect(onOpenRun).toHaveBeenCalledWith('5-step-onboard', 'run-v2-1');

    // Expand trace to verify all 5 Flow v2 structured rows
    fireEvent.click(screen.getByTestId('agent-tool-trace-trigger'));
    expect(screen.getByTestId('agent-trace-flow-list-row')).toBeInTheDocument();
    expect(screen.getByTestId('agent-trace-flow-inspect-row')).toBeInTheDocument();
    expect(screen.getByTestId('agent-trace-flow-upsert-row')).toBeInTheDocument();
    expect(screen.getByTestId('agent-trace-flow-run-row')).toBeInTheDocument();
    expect(screen.getByTestId('agent-trace-flow-runs-read-row')).toBeInTheDocument();
    assertStrictAsciiMono(container);

    // Orphan tool-result from deterministic `/flow` distillation MUST synthesize trace + Draft Review Card!
    render(
      <AgentMessageList
        sessionId="sess-distill"
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
        messages={[
          {
            id: 'msg-distill-1',
            sessionId: 'sess-distill',
            seq: 2,
            role: 'assistant',
            plainText: '已从成功轨迹沉淀流程草稿。',
            createdAt: '2026-12-02T12:00:00Z',
            parts: [
              {
                type: 'tool-result',
                toolCallId: 'flow_distill_a1b2c3d4',
                toolName: 'flow_upsert',
                status: 'ok',
                result: {
                  slug: 'nginx-reload-flow',
                  name: 'Nginx 校验重载流程',
                  stepCount: 2,
                  files: ['flow.yaml', 'scripts/01-check/run.sh'],
                },
              },
              { type: 'text', text: '已从成功轨迹沉淀流程草稿。' },
            ],
          },
        ]}
      />,
    );
    expect(await screen.findByTestId('agent-workflow-draft-card')).toBeInTheDocument();
    expect(screen.getByTestId('agent-workflow-draft-card').textContent).toContain('Nginx 校验重载流程');

    // AgentDrawer uses FlowApi.listFlows(), shows activeFlow @flow:<slug> pill & handles agent_rescue seed!
    const listFlowsSpy = vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([
      {
        slug: '5-step-onboard',
        name: '新机 5 步上线',
        description: '',
        origin: 'template',
        readOnly: false,
        stepCount: 5,
        fileCount: 6,
        codeDigest: 'abc',
        declaredEffects: [],
        hasUndo: false,
        modTime: '2026-12-02T12:00:00Z',
        dirPath: 'flows/5-step-onboard',
        trusted: true,
        schedules: [],
      },
    ]);
    const sendSpy = vi.spyOn(AgentApi, 'sendMessage').mockResolvedValue({
      sessionId: 'sess-rescue',
      messageId: 'm-u-r1',
      runId: 'run-rescue-1',
    });

    const { container: drawerContainer } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        activeFlow={{ slug: '5-step-onboard', name: '新机 5 步上线' }}
        contextSeed={{
          nonce: 901,
          hostIds: ['h-jp-1'],
          contextRefs: [],
          prompt: '步骤 03-deploy-singbox 端口被占用，请诊断并修复',
          flowSlug: '5-step-onboard',
          flowRunId: 'run-fail-9',
          flowStepId: '03-deploy-singbox',
          startNewChat: true,
        }}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    await vi.waitFor(() => expect(listFlowsSpy).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('agent-active-workflow-pill').textContent).toContain('@flow:5-step-onboard');
    const rescueBanner = screen.getByTestId('agent-flow-rescue-banner');
    expect(rescueBanner.textContent).toContain('@flow:5-step-onboard');
    expect(rescueBanner.textContent).toContain('03-deploy-singbox');
    assertStrictAsciiMono(drawerContainer);

    // Sending rescue prompt includes @flow:5-step-onboard ref automatically
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(1));
    expect(sendSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        contextRefs: expect.arrayContaining([
          expect.objectContaining({ type: 'flow', id: 'flow:5-step-onboard', slug: '5-step-onboard' }),
        ]),
      }),
    );
  });

  it('Block 5: HitlApprovalCard renders sub_profile_publish metadata & AgentMessageList renders direct QR Delivery Card via local revealPublishURL', async () => {
    const revealSpy = vi.spyOn(SubscriptionsApi, 'revealPublishURL').mockResolvedValue({
      subscribeUrl: 'https://routehelm-sub.workers.dev/s/local-only-secret-token-xyz',
      singboxImportUrl: 'sing-box://import-remote-profile?url=https%3A%2F%2Froutehelm-sub.workers.dev%2Fs%2Flocal-only-secret-token-xyz',
      clashImportUrl: 'clash://install-config?url=https%3A%2F%2Froutehelm-sub.workers.dev%2Fs%2Flocal-only-secret-token-xyz',
      fileName: 'mobile.json',
      sha256: 'deadbeef1234',
    });
    const onOpenProxy = vi.fn();

    const hitlPart: UIMessagePart = {
      type: 'approval-request',
      approvalId: 'ap-sub-pub-1',
      approvalKind: 'sub_profile_publish',
      approvalStatus: 'pending',
      riskTier: 'L1',
      summary: '发布订阅方案：手机主力',
      subscriptionPreview: {
        action: 'publish',
        profileId: 'sp-mobile-main',
        profileName: '手机主力',
        publishMode: 'cloudflare_worker',
        publishTarget: 'routehelm-sub.workers.dev',
        routingProfileName: '官方分级推荐方案',
        nodeCount: 5,
        externalSourceCount: 1,
        regionAutoGroups: true,
        remoteQuotaHeaderMode: 'auto',
        injectRemoteQuotaNodes: true,
        compileOk: true,
        maskedUrl: 'https://routehelm-sub.workers.dev/s/********',
      },
    };

    const { container: hitlContainer } = render(
      <HitlApprovalCard
        part={hitlPart}
        locale="zh-CN"
        onApprove={vi.fn().mockResolvedValue(undefined)}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const subHitlBox = screen.getByTestId('agent-hitl-sub-publish-ap-sub-pub-1');
    expect(subHitlBox.textContent).toContain('手机主力');
    expect(subHitlBox.textContent).toContain('Cloudflare Workers');
    expect(subHitlBox.textContent).toContain('官方分级推荐方案');
    expect(subHitlBox.textContent).toContain('routehelm-sub.workers.dev');
    assertStrictAsciiMono(hitlContainer);

    const { container: listContainer } = render(
      <AgentMessageList
        sessionId="sess-sub-deliv"
        messages={[
          {
            id: 'm-sub-deliv-1',
            sessionId: 'sess-sub-deliv',
            seq: 1,
            role: 'assistant',
            plainText: '订阅方案已发布完成。',
            createdAt: '2026-12-06T00:00:00Z',
            parts: [
              {
                type: 'tool-call',
                toolCallId: 'tc-sub-pub-1',
                toolName: 'sub_profile_publish',
                status: 'ok',
              },
              {
                type: 'tool-result',
                toolCallId: 'tc-sub-pub-1',
                toolName: 'sub_profile_publish',
                status: 'ok',
                result: {
                  status: 'published',
                  action: 'publish',
                  profileId: 'sp-mobile-main',
                  profileName: '手机主力',
                  publishVersion: 2,
                  publishMode: 'cloudflare_worker',
                  maskedUrl: 'https://routehelm-sub.workers.dev/s/********',
                  nodeCount: 5,
                  verified: true,
                  delivery: {
                    profileId: 'sp-mobile-main',
                    profileName: '手机主力',
                    publishVersion: 2,
                    publishMode: 'cloudflare_worker',
                    maskedUrl: 'https://routehelm-sub.workers.dev/s/********',
                    nodeCount: 5,
                    verified: true,
                  },
                },
              },
            ],
          },
        ]}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onFork={vi.fn()}
        onOpenProxy={onOpenProxy}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const deliveryCard = await screen.findByTestId('agent-sub-delivery-card');
    expect(deliveryCard.textContent).toContain('手机主力');
    expect(deliveryCard.textContent).toContain('v2');
    expect(deliveryCard.textContent).not.toContain('离线二维码');
    expect(deliveryCard.textContent).not.toContain('local-only-secret-token-xyz');

    const qrImg = (await screen.findByTestId('agent-sub-delivery-qr')) as HTMLImageElement;
    expect(qrImg.src).toMatch(/^data:image\/svg\+xml;charset=utf-8,/);
    expect(revealSpy).toHaveBeenCalledWith('sp-mobile-main');

    expect(screen.getByTestId('agent-sub-delivery-copy-btn').textContent).toContain('复制链接');
    fireEvent.click(screen.getByTestId('agent-sub-delivery-open-proxy-btn'));
    expect(onOpenProxy).toHaveBeenCalledTimes(1);
    assertStrictAsciiMono(listContainer);
  });

  it('SubscriptionDeliveryCard: switches 4-mode QR pills with format pinning, persists preference, filters sftp_static pills, and copies bare subscribeUrl', async () => {
    window.localStorage.clear();
    const qrSpy = vi.spyOn(qrSvg, 'toSvg');
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const cfBase = 'https://sub.example.com/s/local-chat-secret-token-777';
    const revealSpy = vi.spyOn(SubscriptionsApi, 'revealPublishURL').mockResolvedValue({
      subscribeUrl: cfBase,
      singboxImportUrl: `sing-box://import-remote-profile?url=${encodeURIComponent(`${cfBase}?format=singbox`)}#Chat%20CF%20Sub`,
      clashImportUrl: `clash://install-config?url=${encodeURIComponent(`${cfBase}?format=clash`)}&name=Chat+CF+Sub`,
      shadowrocketImportUrl: `shadowrocket://add/sub://${encodeBase64Utf8(`${cfBase}?format=uri`)}?remark=Chat+CF+Sub`,
      deployMode: 'cloudflare_worker',
      targetFormat: 'singbox_mobile',
      profileName: 'Chat CF Sub',
      fileName: 'chat-cf',
    });

    const { container, unmount } = render(
      <AgentMessageList
        sessionId="sess-sub-qr-4pill"
        messages={[
          {
            id: 'm-sub-qr-1',
            sessionId: 'sess-sub-qr-4pill',
            seq: 1,
            role: 'assistant',
            plainText: '订阅已更新。',
            createdAt: '2026-12-09T00:00:00Z',
            parts: [
              {
                type: 'tool-call',
                toolCallId: 'tc-sub-qr-1',
                toolName: 'sub_profile_publish',
                status: 'ok',
              },
              {
                type: 'tool-result',
                toolCallId: 'tc-sub-qr-1',
                toolName: 'sub_profile_publish',
                status: 'ok',
                result: {
                  status: 'published',
                  action: 'publish',
                  delivery: {
                    profileId: 'sp-chat-cf',
                    profileName: 'Chat CF Sub',
                    publishVersion: 3,
                    publishMode: 'cloudflare_worker',
                    deployMode: 'cloudflare_worker',
                    targetFormat: 'singbox_mobile',
                    maskedUrl: 'https://sub.example.com/s/****',
                    nodeCount: 4,
                    verified: true,
                  },
                },
              },
            ],
          },
        ]}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const qrImg = await screen.findByTestId('agent-sub-delivery-qr');
    expect(qrImg).toHaveAttribute('data-qr-mode', 'singbox');
    expect(screen.getByTestId('agent-sub-qr-mode-singbox')).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('agent-sub-qr-mode-clash')).toBeInTheDocument();
    expect(screen.getByTestId('agent-sub-qr-mode-shadowrocket').textContent).toBe('小火箭');
    expect(screen.getByTestId('agent-sub-qr-mode-url').textContent).toBe('纯链接');
    expect(qrSpy).toHaveBeenCalledWith(
      expect.stringContaining(`${encodeURIComponent(`${cfBase}?format=singbox`)}#Chat%20CF%20Sub`),
      expect.any(Object),
    );

    fireEvent.click(screen.getByTestId('agent-sub-qr-mode-shadowrocket'));
    await vi.waitFor(() => {
      expect(screen.getByTestId('agent-sub-qr-mode-shadowrocket')).toHaveAttribute('aria-pressed', 'true');
      expect(qrSpy).toHaveBeenCalledWith(
        expect.stringContaining(`shadowrocket://add/sub://${encodeBase64Utf8(`${cfBase}?format=uri`)}`),
        expect.any(Object),
      );
    });
    expect(window.localStorage.getItem(SUBSCRIPTION_QR_PREF_KEY)).toBe('shadowrocket');

    fireEvent.click(screen.getByTestId('agent-sub-delivery-copy-btn'));
    await vi.waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(cfBase);
    });

    expect(screen.getByTestId('agent-sub-delivery-card').textContent).not.toContain('local-chat-secret-token-777');
    assertStrictAsciiMono(container);
    unmount();

    const staticUrl = 'https://static.example.com/s/local-static-token/clash.yaml';
    revealSpy.mockResolvedValue({
      subscribeUrl: staticUrl,
      singboxImportUrl: '',
      clashImportUrl: `clash://install-config?url=${encodeURIComponent(staticUrl)}&name=Clash+Static`,
      deployMode: 'sftp_static',
      targetFormat: 'clash_mihomo',
      profileName: 'Clash Static',
      fileName: 'clash.yaml',
    });

    const staticView = render(
      <AgentMessageList
        sessionId="sess-sub-qr-static"
        messages={[
          {
            id: 'm-sub-qr-2',
            sessionId: 'sess-sub-qr-static',
            seq: 1,
            role: 'assistant',
            plainText: '静态订阅已发布。',
            createdAt: '2026-12-09T00:01:00Z',
            parts: [
              {
                type: 'tool-call',
                toolCallId: 'tc-sub-qr-2',
                toolName: 'sub_profile_publish',
                status: 'ok',
              },
              {
                type: 'tool-result',
                toolCallId: 'tc-sub-qr-2',
                toolName: 'sub_profile_publish',
                status: 'ok',
                result: {
                  status: 'published',
                  action: 'publish',
                  delivery: {
                    profileId: 'sp-chat-static',
                    profileName: 'Clash Static',
                    publishVersion: 1,
                    publishMode: 'sftp_static',
                    targetFormat: 'clash_mihomo',
                    maskedUrl: 'https://static.example.com/s/****/clash.yaml',
                    nodeCount: 2,
                    verified: true,
                  },
                },
              },
            ],
          },
        ]}
        streaming={false}
        locale="en-US"
        onCopy={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const staticQr = await screen.findByTestId('agent-sub-delivery-qr');
    expect(staticQr).toHaveAttribute('data-qr-mode', 'clash');
    expect(screen.getByTestId('agent-sub-qr-mode-clash')).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('agent-sub-qr-mode-url').textContent).toBe('Raw URL');
    expect(screen.queryByTestId('agent-sub-qr-mode-singbox')).toBeNull();
    expect(screen.queryByTestId('agent-sub-qr-mode-shadowrocket')).toBeNull();
    assertStrictAsciiMono(staticView.container);
  });

  it('normalizes legacy SSH/SFTP titles, renders a single risk badge on pending L1/L2, and shows inline single-host pill without nested pending matrix noise', () => {
    const noop = vi.fn().mockResolvedValue(undefined);
    const screenshotCmd =
      'echo "== unit =="; systemctl cat cf-probe.service 2>/dev/null | sed -e \'s/\\(secret=\\|SECRET=\\|token=\\|TOKEN=\\)[^ "]\\+/\\1[REDACTED]/gI\'; echo "== status =="; systemctl is-active cf-probe; systemctl is-enabled cf-probe; echo "== recent log =="; journalctl -u cf-probe -n 15 --no-pager 2>/dev/null | sed -e \'s/[A-Za-z0-9_-]\\{32,\\}/[REDACTED]/g\'; echo "== bin =="; ls -l /usr/local/bin 2>/dev/null | head -20; ls -l /opt 2>/dev/null | head';

    const { container, rerender } = render(
      <>
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-legacy-l2',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: `Run SSH command on 1 host(s): ${screenshotCmd}`,
            command: screenshotCmd,
            riskTier: 'L2',
            matrix: [
              { hostId: 'hkt-01', hostName: 'HKT商宽', status: 'pending', exitCode: 0, durationMs: 0 },
            ],
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-concise-l1',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: 'Run SSH command on HKT商宽',
            command: 'systemctl reload sing-box',
            riskTier: 'L1',
            canGrantSessionHost: true,
            matrix: [
              { hostId: 'hkt-01', hostName: 'HKT商宽', status: 'pending', exitCode: 0, durationMs: 0 },
            ],
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-sftp-clean',
            approvalKind: 'sftp_transfer',
            approvalStatus: 'pending',
            summary: 'Write remote file jp-tokyo-01:/etc/sing-box/config.json (.bak backup enabled)',
            remotePath: '/etc/sing-box/config.json',
            hostIds: ['jp-tokyo-01'],
            riskTier: 'L1',
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
      </>,
    );

    const l2Card = screen.getByTestId('agent-hitl-card-hitl-legacy-l2');
    expect(l2Card.textContent).toContain('SSH 命令执行');
    expect(l2Card.textContent).not.toContain('Run SSH command on 1 host(s)');
    expect(l2Card.textContent).not.toContain('高风险写入');
    expect(l2Card.textContent).not.toContain('PENDING');
    expect(screen.getByTestId('agent-hitl-risk-tier-hitl-legacy-l2').textContent).toContain('L2');
    expect(screen.getByTestId('agent-hitl-host-pill-hitl-legacy-l2').textContent).toContain('HKT商宽');
    expect(screen.queryByTestId('agent-hitl-matrix-hitl-legacy-l2')).not.toBeInTheDocument();

    const l1Card = screen.getByTestId('agent-hitl-card-hitl-concise-l1');
    expect(l1Card.textContent).toContain('SSH 命令执行');
    expect(l1Card.textContent).not.toContain('高风险写入');
    expect(screen.getByTestId('agent-hitl-risk-tier-hitl-concise-l1').textContent).toContain('L1');
    expect(screen.getByTestId('agent-hitl-host-pill-hitl-concise-l1').textContent).toContain('HKT商宽');
    expect(screen.queryByTestId('agent-hitl-matrix-hitl-concise-l1')).not.toBeInTheDocument();

    const sftpCard = screen.getByTestId('agent-hitl-card-hitl-sftp-clean');
    expect(sftpCard.textContent).toContain('SFTP 文件写入');
    expect(sftpCard.textContent).not.toContain('高风险写入');
    expect(screen.getByTestId('agent-hitl-host-pill-hitl-sftp-clean').textContent).toContain('jp-tokyo-01');
    expect(sftpCard.textContent?.match(/\/etc\/sing-box\/config\.json/g)?.length).toBe(1);
    assertStrictAsciiMono(container);

    rerender(
      <HitlApprovalCard
        locale="en-US"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-mh-en',
          approvalKind: 'workflow_multihost',
          approvalStatus: 'pending',
          summary: 'Multi-host command (canary / stop_on_error) on 2 host(s): systemctl restart sing-box',
          command: 'systemctl restart sing-box',
          riskTier: 'L2',
          matrix: [
            { hostId: 'jp-01', hostName: 'JP-01', status: 'pending', exitCode: 0, durationMs: 0 },
            { hostId: 'sg-02', hostName: 'SG-02', status: 'pending', exitCode: 0, durationMs: 0 },
          ],
        }}
        onApprove={noop}
        onReject={noop}
        onRetryHost={noop}
      />,
    );
    const mhCard = screen.getByTestId('agent-hitl-card-hitl-mh-en');
    expect(mhCard.textContent).toContain('Multi-host SSH Command (2 hosts)');
    expect(mhCard.textContent).not.toContain('HIGH-RISK WRITE');
    expect(hasCjk(mhCard.textContent || '')).toBe(false);
    assertStrictAsciiMono(container);

    rerender(
      <>
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-mh-concise',
            approvalKind: 'workflow_multihost',
            approvalStatus: 'pending',
            summary: 'Run SSH command on 2 hosts (canary / stop_on_error)',
            command: 'systemctl reload sing-box',
            riskTier: 'L2',
            matrix: [
              { hostId: 'jp-01', hostName: 'JP-01', status: 'pending', exitCode: 0, durationMs: 0 },
              { hostId: 'sg-02', hostName: 'SG-02', status: 'pending', exitCode: 0, durationMs: 0 },
            ],
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-sftp-concise',
            approvalKind: 'sftp_transfer',
            approvalStatus: 'pending',
            summary: 'Write remote file on HKT商宽 (config.json)',
            remotePath: '/etc/sing-box/config.json',
            riskTier: 'L1',
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
      </>,
    );
    expect(screen.getByTestId('agent-hitl-card-hitl-mh-concise').textContent).toContain('多机 SSH 命令（2 台）');
    const strategyLabel = within(screen.getByTestId('agent-hitl-card-hitl-mh-concise')).getByText('策略:');
    const failPolicyLabel = within(screen.getByTestId('agent-hitl-card-hitl-mh-concise')).getByText('失败策略:');
    expect(strategyLabel.className).toContain('whitespace-nowrap');
    expect(strategyLabel.className).toContain('shrink-0');
    expect(failPolicyLabel.className).toContain('whitespace-nowrap');
    expect(failPolicyLabel.className).toContain('shrink-0');
    const mhSelects = within(screen.getByTestId('agent-hitl-card-hitl-mh-concise')).getAllByRole('combobox');
    for (const sel of mhSelects) {
      expect(sel.className).toContain('w-auto');
      expect(sel.className).toContain('shrink-0');
    }
    expect(screen.getByTestId('agent-hitl-card-hitl-sftp-concise').textContent).toContain('SFTP 文件写入');
    expect(screen.getByTestId('agent-hitl-host-pill-hitl-sftp-concise').textContent).toContain('HKT商宽');
    assertStrictAsciiMono(container);
  });

  it('formats long chained commands quote-safely, collapses to 4 lines on pending / 1 line on resolved, copies raw command, preserves raw command on edit/approve, and renders CJK commands safely', async () => {
    const rawLongCmd =
      'echo "== unit =="; systemctl cat cf-probe.service 2>/dev/null | sed -e \'s/\\(secret=\\|SECRET=\\|token=\\|TOKEN=\\)[^ "]\\+/\\1[REDACTED]/gI\'; echo "== status =="; systemctl is-active cf-probe; systemctl is-enabled cf-probe; echo "== recent log =="; journalctl -u cf-probe -n 15 --no-pager 2>/dev/null | sed -e \'s/[A-Za-z0-9_-]\\{32,\\}/[REDACTED]/g\'; echo "== bin =="; ls -l /usr/local/bin 2>/dev/null | head -20; ls -l /opt 2>/dev/null | head';

    const formatted = formatCommandPreview(rawLongCmd);
    const formattedLines = formatted.split('\n');
    expect(formattedLines.length).toBe(10);
    expect(formattedLines[1]).toContain("'s/\\(secret=\\|SECRET=\\|token=\\|TOKEN=\\)[^ \"]\\+/\\1[REDACTED]/gI'");

    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    });

    const onApprove = vi.fn().mockResolvedValue(undefined);
    const noop = vi.fn().mockResolvedValue(undefined);

    const { container, rerender, unmount } = render(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-long-pending',
          approvalKind: 'ssh_exec',
          approvalStatus: 'pending',
          summary: `Run SSH command on 1 host(s): ${rawLongCmd}`,
          command: rawLongCmd,
          riskTier: 'L1',
          matrix: [
            { hostId: 'hkt-01', hostName: 'HKT商宽', status: 'pending', exitCode: 0, durationMs: 0 },
          ],
        }}
        onApprove={onApprove}
        onReject={noop}
        onRetryHost={noop}
      />,
    );

    const previewEl = screen.getByTestId('agent-hitl-cmd-preview-hitl-long-pending');
    expect((previewEl.textContent || '').split('\n').length).toBe(4);
    expect(previewEl.textContent).not.toContain('ls -l /opt');
    expect(previewEl.className).toContain('p-0');
    expect(previewEl.className).toContain('max-h-[64px]');
    expect(previewEl.className).toContain('leading-[16px]');
    expect(previewEl.querySelector('code')?.className).toContain('line-clamp-4');
    expect(previewEl.parentElement?.className).toContain('py-2');

    const toggleBtn = screen.getByTestId('agent-hitl-cmd-toggle-hitl-long-pending');
    expect(toggleBtn.textContent).toContain('展开全部（10 行）');
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(toggleBtn);
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');
    expect(toggleBtn.textContent).toContain('收起');
    expect(screen.getByTestId('agent-hitl-cmd-preview-hitl-long-pending').textContent).toContain('ls -l /opt');

    await act(async () => {
      fireEvent.click(screen.getByTestId('agent-hitl-copy-cmd-hitl-long-pending'));
    });
    expect(writeText).toHaveBeenCalledWith(rawLongCmd);

    fireEvent.click(screen.getByTestId('agent-hitl-edit-btn-hitl-long-pending'));
    expect((screen.getByTestId('agent-hitl-edit-input-hitl-long-pending') as HTMLTextAreaElement).value).toBe(
      rawLongCmd,
    );
    fireEvent.click(screen.getByTestId('agent-hitl-edit-btn-hitl-long-pending'));

    await act(async () => {
      fireEvent.click(screen.getByTestId('agent-hitl-approve-btn-hitl-long-pending'));
    });
    expect(onApprove).toHaveBeenCalledWith('hitl-long-pending', rawLongCmd, undefined, undefined);
    assertStrictAsciiMono(container);

    rerender(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-long-resolved',
          approvalKind: 'ssh_exec',
          approvalStatus: 'completed',
          summary: `Run SSH command on 1 host(s): ${rawLongCmd}`,
          command: rawLongCmd,
          riskTier: 'L1',
          matrix: [
            { hostId: 'hkt-01', hostName: 'HKT商宽', status: 'pass', exitCode: 0, durationMs: 420 },
          ],
        }}
        onApprove={onApprove}
        onReject={noop}
        onRetryHost={noop}
      />,
    );

    const resolvedPreview = screen.getByTestId('agent-hitl-cmd-preview-hitl-long-resolved');
    expect((resolvedPreview.textContent || '').split('\n').length).toBe(1);
    const resolvedToggle = screen.getByTestId('agent-hitl-cmd-toggle-hitl-long-resolved');
    expect(resolvedToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(resolvedToggle);
    expect(screen.getByTestId('agent-hitl-cmd-preview-hitl-long-resolved').textContent).toContain('ls -l /opt');
    expect(screen.getByTestId('agent-hitl-matrix-status-hitl-long-resolved-hkt-01').textContent).toContain('PASS');
    assertStrictAsciiMono(container);

    const cjkCmd = 'echo "检查节点状态"; systemctl status sing-box';
    rerender(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-cjk-cmd',
          approvalKind: 'ssh_exec',
          approvalStatus: 'pending',
          summary: '检查服务状态',
          command: cjkCmd,
          riskTier: 'L1',
        }}
        onApprove={onApprove}
        onReject={noop}
        onRetryHost={noop}
      />,
    );
    const cjkPreview = screen.getByTestId('agent-hitl-cmd-preview-hitl-cjk-cmd');
    expect(cjkPreview.textContent).toContain('检查节点状态');
    expect(cjkPreview.textContent).not.toContain('[non-ascii-redacted]');
    assertStrictAsciiMono(container);
    unmount();
  });

  it('shows localized L2 riskReason hint only on pending L2 cards without leaking raw codes', () => {
    const noop = vi.fn(async () => undefined);
    const { container, rerender } = render(
      <>
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-l2-reason-zh',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: 'Run SSH command on HKT商宽',
            command: 'ls -la /root/*',
            riskTier: 'L2',
            riskReason: 'sensitive_credential_path',
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-l2-resolved',
            approvalKind: 'ssh_exec',
            approvalStatus: 'completed',
            summary: 'Run SSH command on HKT商宽',
            command: 'dmesg -C',
            riskTier: 'L2',
            riskReason: 'kernel_log_tamper',
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-l1-no-reason',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: 'Run SSH command on HKT商宽',
            command: 'systemctl reload sing-box',
            riskTier: 'L1',
            riskReason: 'reversible_single_host_ssh',
            canGrantSessionHost: true,
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-l2-unknown',
            approvalKind: 'ssh_exec',
            approvalStatus: 'pending',
            summary: 'Run SSH command on HKT商宽',
            command: 'custom-danger',
            riskTier: 'L2',
            riskReason: 'unmapped_internal_code',
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
      </>,
    );

    const zhHint = screen.getByTestId('agent-hitl-l2-reason-hitl-l2-reason-zh');
    expect(zhHint.textContent).toContain('涉及敏感凭据、密钥或系统认证路径');
    expect(zhHint.textContent).not.toContain('sensitive_credential_path');
    expect(screen.queryByTestId('agent-hitl-l2-reason-hitl-l2-resolved')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-hitl-l2-reason-hitl-l1-no-reason')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-hitl-l2-reason-hitl-l2-unknown')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-hitl-card-hitl-l2-unknown').textContent).not.toContain('unmapped_internal_code');
    assertStrictAsciiMono(container);

    rerender(
      <HitlApprovalCard
        locale="en-US"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-l2-reason-en',
          approvalKind: 'ssh_exec',
          approvalStatus: 'pending',
          summary: 'Run SSH command on JP-01',
          command: 'dmesg -C',
          riskTier: 'L2',
          riskReason: 'kernel_log_tamper',
        }}
        onApprove={noop}
        onReject={noop}
        onRetryHost={noop}
      />,
    );
    const enHint = screen.getByTestId('agent-hitl-l2-reason-hitl-l2-reason-en');
    expect(enHint.textContent).toContain('Clears kernel ring buffer or alters console log level');
    expect(hasCjk(enHint.textContent || '')).toBe(false);
    assertStrictAsciiMono(container);
  });

  it('DSH ToolLoopGuard: renders distinct localized tool_loop pause banner in zh-CN and en-US with Continue button', async () => {
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      streamHandler = cb;
      return () => {};
    });
    const sendSpy = vi
      .spyOn(AgentApi, 'sendMessage')
      .mockResolvedValueOnce({
        sessionId: 'sess-loop-1',
        messageId: 'msg-loop-u1',
        runId: 'run-loop-1',
      })
      .mockResolvedValueOnce({
        sessionId: 'sess-loop-1',
        messageId: 'msg-loop-u2',
        runId: 'run-loop-2',
      });
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue({
      session: {
        id: 'sess-loop-1',
        title: 'Loop Guard Session',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-12-09T06:00:00Z',
        updatedAt: '2026-12-09T06:00:00Z',
        messageCount: 2,
      },
      messages: [
        {
          id: 'msg-loop-u1',
          sessionId: 'sess-loop-1',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: 'Diagnose service' }],
          plainText: 'Diagnose service',
          createdAt: '2026-12-09T06:00:00Z',
        },
        {
          id: 'msg-loop-a1',
          sessionId: 'sess-loop-1',
          seq: 2,
          role: 'assistant',
          parts: [{ type: 'text', text: 'Paused after repeating the same check.' }],
          plainText: 'Paused after repeating the same check.',
          createdAt: '2026-12-09T06:00:05Z',
        },
      ],
    });

    const { container, rerender } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const textarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: 'Diagnose service' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(1));

    act(() => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-loop-1',
        runId: 'run-loop-1',
        eventType: 'finish',
        stopReason: 'tool_loop',
        truncated: true,
      });
    });

    const zhBanner = await screen.findByTestId('agent-truncated-banner');
    expect(zhBanner.textContent).toContain('检测到重复空转或连续报错，已自动暂停以防死循环');
    expect(zhBanner.textContent).not.toContain('agent.truncated.');
    assertStrictAsciiMono(container);

    rerender(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="en-US"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    const enBanner = await screen.findByTestId('agent-truncated-banner');
    expect(enBanner.textContent).toContain(
      'Paused after detecting a repetitive tool loop — refine instructions or click Continue',
    );
    expect(hasCjk(enBanner.textContent || '')).toBe(false);
    assertStrictAsciiMono(container);

    fireEvent.click(screen.getByTestId('agent-continue-truncated-btn'));
    await vi.waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(2));
    expect(screen.queryByTestId('agent-truncated-banner')).not.toBeInTheDocument();
  });
});
