import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  StepsTimeline,
  StepsTimelineContent,
  StepsTimelineHeader,
  StepsTimelineItem,
  TextShimmer,
} from '@/components/ui';
import { ThinkingBar } from '@/features/agent/ThinkingBar';
import { ToolTraceCollapsible } from '@/features/agent/ToolTraceCollapsible';
import { hasCjk } from '@/lib/i18n';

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
});
