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

describe('Wave 10 Track 2: TextShimmer, StepsTimeline, ThinkingBar & Vertical ToolTrace', () => {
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

  it('keeps ThinkingBar default-collapsed across streaming/settled/historical phases, shimmers while active, and tracks elapsed time (#166)', () => {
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
    expect(root).toHaveAttribute('data-streaming', 'true');
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-reasoning-body-m-think-1')).not.toBeInTheDocument();
    expect(toggle.textContent).toContain('正在思考...');
    expect(toggle.querySelector('[data-shimmer="active"]')).not.toBeNull();

    // Advance live elapsed timer by 2s while streaming
    act(() => {
      vi.advanceTimersByTime(2100);
    });
    expect(screen.getByTestId('agent-reasoning-elapsed-m-think-1').textContent).toBe('2s');

    // Settled after streaming stops -> remains collapsed, switches to settled label, drops shimmer
    rerender(
      <ThinkingBar
        messageId="m-think-1"
        reasoningText="先拉取接口文档，再检查域名白名单与凭据句柄。"
        locale="zh-CN"
        isStreaming={false}
        durationMs={2400}
      />,
    );
    expect(screen.getByTestId('agent-reasoning-toggle-m-think-1')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-reasoning-body-m-think-1')).not.toBeInTheDocument();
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

    // Strict ASCII invariant across all .mono nodes
    for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
  });

  it('renders ToolTraceCollapsible present-tense shimmer header while running (#180), vertical multi-step timeline, error strip, and strict ASCII .mono', () => {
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

    const trigger = screen.getByTestId('agent-tool-trace-trigger');
    // Auto-expanded while running + present-tense shimmer header (never "已完成")
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(trigger.textContent).toContain('正在执行 2 个步骤');
    expect(trigger.textContent).not.toContain('已完成');
    expect(trigger.textContent).toContain('1/2');
    expect(trigger.querySelector('[data-shimmer="active"]')).not.toBeNull();

    // Vertical StepsTimeline shows completed step 1 + running step 2 with shimmer tool name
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

    // Every .mono element MUST be strict ASCII (even header separator `·` stays outside .mono)
    for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }

    // Transition step 2 to error -> auto-collapses & switches to settled past-tense header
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

    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(trigger.textContent).toContain('已完成 2 个步骤');
    expect(trigger.querySelector('[data-shimmer="active"]')).toBeNull();

    // Manually expand to inspect error step & verify CJK error text is outside .mono
    fireEvent.click(trigger);
    const errRow = screen.getByTestId('agent-trace-error-tc-2');
    expect(errRow.textContent).toContain('连接超时：远端网关无响应');
    expect(errRow.className).not.toContain('mono');

    for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
  });

  it('shows localized present-tense read-only & action running headers in en-US (#180)', () => {
    const { rerender } = render(
      <ToolTraceCollapsible
        locale="en-US"
        isOlderTurn={false}
        isStreaming={true}
        toolCalls={[
          {
            type: 'tool-call',
            toolCallId: 'tc-ro-1',
            toolName: 'vps_facts_read',
            status: 'running',
            readOnly: true,
          },
        ]}
        toolResults={[]}
      />,
    );
    expect(screen.getByTestId('agent-tool-trace-trigger').textContent).toContain(
      'Running 1 read-only check(s)...',
    );

    rerender(
      <ToolTraceCollapsible
        locale="en-US"
        isOlderTurn={false}
        isStreaming={true}
        toolCalls={[
          {
            type: 'tool-call',
            toolCallId: 'tc-act-1',
            toolName: 'vps_create_host',
            status: 'running',
            readOnly: false,
          },
        ]}
        toolResults={[]}
      />,
    );
    expect(screen.getByTestId('agent-tool-trace-trigger').textContent).toContain(
      'Running 1 action step(s)...',
    );
  });
});
