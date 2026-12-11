import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AgentDrawer } from '@/features/agent/AgentDrawer';
import {
  AgentMessageList,
  resolveAssistantTurnStatus,
} from '@/features/agent/AgentMessageList';
import {
  getShikiCacheStats,
  MarkdownMessage,
  normalizeNestedMarkdownFences,
  resolveOpsShikiLang,
  sanitizeMarkdownUrl,
  splitSafeDetailsSegments,
} from '@/features/agent/MarkdownMessage';
import type { UIMessage } from '@/lib/agent-types';
import { AgentApi, FlowApi, HostsApi, LogsApi, VaultApi } from '@/lib/bridge';
import * as i18nModule from '@/lib/i18n';
import { hasCjk } from '@/lib/i18n';
import {
  GITHUB_DARK_DEFAULT_COLORS,
  tokenizeOpsCode,
} from '@/lib/ops-highlighter';
import { defaultSettings } from '@/lib/settings-schema';

function makeAssistantMessage(id: string, text: string): UIMessage {
  return {
    id,
    sessionId: 'sess-md-1',
    seq: 2,
    role: 'assistant',
    parts: [{ type: 'text', text }],
    plainText: text,
    providerId: 'magpie-local',
    modelId: 'magpie/qwen3-32b',
    latencyMs: 420,
    createdAt: '2026-11-30T10:00:00Z',
  };
}

describe('Wave 10 Track 1: Streamdown Markdown + Offline Shiki + Stick-to-Bottom Scroll', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders unclosed streaming code fences with offline Shiki ops highlighting and 1-click Copy feedback', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    // Unclosed streaming code fence (no closing ```)
    const streamingMd = [
      '### 节点配置检查',
      '',
      '正在验证 **JP-Tokyo-01** 配置：',
      '',
      '```bash',
      'sing-box check -c /etc/sing-box/config.json',
      'systemctl reload sing-box',
    ].join('\n');

    const { container } = render(
      <MarkdownMessage text={streamingMd} locale="zh-CN" isStreaming={true} />,
    );

    const codeBlock = screen.getByTestId('agent-md-code-block');
    expect(codeBlock).toHaveAttribute('data-slot', 'code-block');
    expect(codeBlock).toHaveAttribute('data-language', 'bash');
    await waitFor(() => {
      expect(codeBlock).toHaveAttribute('data-highlighted', 'ops');
    });
    expect(codeBlock.className).toContain('bg-[var(--rh-bg-terminal)]');
    expect(codeBlock.querySelector('[data-slot="code-block-group"]')).not.toBeNull();
    expect(codeBlock.querySelector('[data-slot="code-block-code"]')).not.toBeNull();
    expect(codeBlock.textContent).toContain('sing-box check -c /etc/sing-box/config.json');

    // Offline async Shiki produces syntax-colored token spans (zero WASM/network)
    const coloredTokens = Array.from(codeBlock.querySelectorAll('span')).filter(
      (el) => Boolean(el.style.color),
    );
    expect(coloredTokens.length).toBeGreaterThan(0);

    // 1-click Copy button copies exact code and transitions to copied feedback
    const copyBtn = screen.getByTestId('agent-md-code-copy-btn');
    expect(copyBtn).toHaveAttribute('aria-label', '复制代码');
    fireEvent.click(copyBtn);
    expect(writeText).toHaveBeenCalledWith(
      'sing-box check -c /etc/sing-box/config.json\nsystemctl reload sing-box',
    );
    expect(copyBtn).toHaveAttribute('aria-label', '已复制');
    expect(copyBtn.textContent).toContain('已复制');

    // Verify all required ops languages resolve cleanly in our explicit offline subset
    for (const lang of [
      'bash',
      'sh',
      'shell',
      'json',
      'yaml',
      'toml',
      'ini',
      'nginx',
      'go',
      'python',
      'sql',
      'dockerfile',
      'diff',
    ]) {
      expect(resolveOpsShikiLang(lang)).not.toBeNull();
    }
    expect(resolveOpsShikiLang('text')).toBeNull();

    // Strict ASCII-only monospace invariant
    for (const el of Array.from(container.querySelectorAll('.mono, .rh-term, code, pre, kbd'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }
  });

  it('guards CJK characters inside fenced code blocks and inline code so zero CJK enters mono/code/pre', async () => {
    const mdWithCjk = [
      '请检查 `配置路径/节点` 与 `sing-box` 状态：',
      '',
      '```yaml',
      '# 香港节点配置',
      'host: hk-edge-01',
      'port: 443',
      '```',
    ].join('\n');

    const { container } = render(<MarkdownMessage text={mdWithCjk} locale="zh-CN" />);

    expect(container.textContent).toContain('配置路径/节点');
    expect(container.textContent).toContain('# 香港节点配置');
    expect(container.textContent).toContain('hk-edge-01');
    await waitFor(() => {
      expect(screen.getByTestId('agent-md-code-block')).toHaveAttribute('data-highlighted', 'ops');
    });

    // Pure ASCII inline code still renders as <code>
    const codeEls = Array.from(container.querySelectorAll('code'));
    expect(codeEls.some((el) => el.textContent === 'sing-box')).toBe(true);

    // ZERO CJK anywhere in .mono, code, pre, kbd
    for (const el of Array.from(container.querySelectorAll('.mono, .rh-term, code, pre, kbd'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }
  });

  it('wraps wide GFM tables in 376px-safe horizontal scroll container and displays scroll hint on overflow', () => {
    const tableMd = [
      '| Host | Public IP | Region | Direct RTT | Fraud Score | Unlock Status |',
      '| --- | --- | --- | --- | --- | --- |',
      '| JP-Tokyo-01 | 203.0.113.10 | Tokyo | 38ms | 12/100 | OpenAI + Netflix |',
    ].join('\n');

    const { container } = render(<MarkdownMessage text={tableMd} locale="en-US" />);
    const tableContainer = screen.getByTestId('agent-md-table-container');
    expect(tableContainer.className).toContain('min-w-0');
    expect(tableContainer.className).toContain('max-w-full');

    const scrollInner = container.querySelector('.overflow-x-auto') as HTMLDivElement | null;
    expect(scrollInner).not.toBeNull();

    // Simulate horizontal overflow inside narrow 376px drawer
    if (scrollInner) {
      Object.defineProperty(scrollInner, 'scrollWidth', { configurable: true, value: 640 });
      Object.defineProperty(scrollInner, 'clientWidth', { configurable: true, value: 320 });
      Object.defineProperty(scrollInner, 'scrollLeft', { configurable: true, value: 0 });
      fireEvent.scroll(scrollInner);
    }

    expect(screen.getByTestId('agent-md-table-scroll-hint').textContent).toContain(
      'Scroll horizontally',
    );
  });

  it('sanitizes dangerous URL schemes (javascript:, data:, vbscript:) and strips raw script tags', () => {
    expect(sanitizeMarkdownUrl('https://docs.routehelm.dev/guide')).toBe(
      'https://docs.routehelm.dev/guide',
    );
    expect(sanitizeMarkdownUrl('http://example.com/status')).toBe('http://example.com/status');
    expect(sanitizeMarkdownUrl('mailto:ops@example.com')).toBe('mailto:ops@example.com');
    expect(sanitizeMarkdownUrl('#latency-summary')).toBe('#latency-summary');

    expect(sanitizeMarkdownUrl('javascript:alert(1)')).toBe('');
    expect(sanitizeMarkdownUrl('  JAVASCRIPT:alert(1)')).toBe('');
    expect(sanitizeMarkdownUrl('java\nscript:alert(1)')).toBe('');
    expect(sanitizeMarkdownUrl('data:text/html,<script>alert(1)</script>')).toBe('');
    expect(sanitizeMarkdownUrl('vbscript:msgbox(1)')).toBe('');
    expect(sanitizeMarkdownUrl('file:///C:/Windows/win.ini')).toBe('');
    expect(sanitizeMarkdownUrl('//evil.example/phish')).toBe('');
    expect(sanitizeMarkdownUrl('streamdown:incomplete-link')).toBe('');

    const dangerousMd = [
      '[Safe Docs](https://docs.example.com/ops)',
      '[Bad JS](javascript:alert(1))',
      '[Bad Data](data:text/html;base64,PHNjcmlwdD4=)',
      '[Bad VBS](vbscript:msgbox(1))',
      '<script>window.__xss = true</script>',
      '<img src="x" onerror="window.__xssImg = true" />',
    ].join('\n\n');

    const { container } = render(<MarkdownMessage text={dangerousMd} locale="zh-CN" />);

    const anchors = Array.from(container.querySelectorAll('a'));
    expect(anchors).toHaveLength(1);
    expect(anchors[0]).toHaveAttribute('href', 'https://docs.example.com/ops');
    expect(anchors[0]).toHaveAttribute('rel', 'noopener noreferrer');
    expect(anchors[0]).toHaveAttribute('target', '_blank');

    for (const a of anchors) {
      const href = (a.getAttribute('href') ?? '').toLowerCase();
      expect(href.startsWith('javascript:')).toBe(false);
      expect(href.startsWith('data:')).toBe(false);
      expect(href.startsWith('vbscript:')).toBe(false);
    }

    expect(container.querySelector('script')).toBeNull();
    expect(container.querySelector('img')).toBeNull();
    expect(container.textContent).toContain('Bad JS');
  });

  it('shows agent-scroll-to-bottom-btn when scrolled away, yields to user wheel during streaming, and snaps back on click', async () => {
    const initialMsg = makeAssistantMessage('msg-scroll-1', '初始排查摘要内容。');

    const { rerender } = render(
      <AgentMessageList
        sessionId="sess-md-1"
        messages={[initialMsg]}
        streaming={true}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRetry={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    // At bottom initially -> floating scroll button is hidden
    expect(screen.queryByTestId('agent-scroll-to-bottom-btn')).not.toBeInTheDocument();

    const viewport = screen.getByTestId('agent-message-scroll');
    let mockScrollTop = 120;
    Object.defineProperty(viewport, 'scrollHeight', { configurable: true, value: 1400 });
    Object.defineProperty(viewport, 'clientHeight', { configurable: true, value: 400 });
    Object.defineProperty(viewport, 'scrollTop', {
      configurable: true,
      get: () => mockScrollTop,
      set: (val: number) => {
        mockScrollTop = val;
      },
    });

    // User wheels up while streaming -> immediately releases sticky lock & reveals button
    fireEvent.wheel(viewport, { deltaY: -120 });
    fireEvent.scroll(viewport);

    const scrollBtn = await screen.findByTestId('agent-scroll-to-bottom-btn');
    expect(scrollBtn).toHaveAttribute('aria-label', '回到底部');

    // New streaming token arrives while user is scrolled up -> MUST NOT yank scrollTop down
    const streamedMsg = makeAssistantMessage(
      'msg-scroll-1',
      '初始排查摘要内容。\n\n继续流式输出更多诊断明细...',
    );
    rerender(
      <AgentMessageList
        sessionId="sess-md-1"
        messages={[streamedMsg]}
        streaming={true}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRetry={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    expect(mockScrollTop).toBe(120);
    expect(screen.getByTestId('agent-scroll-to-bottom-btn')).toBeInTheDocument();

    // Clicking scroll-to-bottom button returns to bottom and hides button
    await act(async () => {
      fireEvent.click(scrollBtn);
    });

    await waitFor(() => {
      expect(screen.queryByTestId('agent-scroll-to-bottom-btn')).not.toBeInTheDocument();
    });

    // Verify en-US localized aria-label too
    rerender(
      <AgentMessageList
        sessionId="sess-md-1"
        messages={[streamedMsg]}
        streaming={false}
        locale="en-US"
        onCopy={vi.fn()}
        onRetry={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    mockScrollTop = 80;
    fireEvent.wheel(viewport, { deltaY: -80 });
    fireEvent.scroll(viewport);
    const enBtn = await screen.findByTestId('agent-scroll-to-bottom-btn');
    expect(enBtn).toHaveAttribute('aria-label', 'Scroll to bottom');
  });

  it('does not self-cancel smooth scroll-to-bottom on intermediate downward scroll frames, and snaps on session switch', async () => {
    const msgA = makeAssistantMessage('msg-anim-1', '会话 A 诊断报告');
    const msgB = makeAssistantMessage('msg-anim-2', '会话 B 诊断报告');

    const { rerender } = render(
      <AgentMessageList
        sessionId="sess-a"
        messages={[msgA]}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRetry={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const viewport = screen.getByTestId('agent-message-scroll');
    let mockScrollTop = 100;
    Object.defineProperty(viewport, 'scrollHeight', { configurable: true, value: 1400 });
    Object.defineProperty(viewport, 'clientHeight', { configurable: true, value: 400 });
    Object.defineProperty(viewport, 'scrollTop', {
      configurable: true,
      get: () => mockScrollTop,
      set: (val: number) => {
        mockScrollTop = val;
      },
    });

    // Scroll up away from bottom -> button appears
    fireEvent.wheel(viewport, { deltaY: -100 });
    fireEvent.scroll(viewport);
    const btn = await screen.findByTestId('agent-scroll-to-bottom-btn');

    // Click scroll button -> simulate intermediate downward animation scroll frames (100 -> 300 -> 600)
    await act(async () => {
      fireEvent.click(btn);
      await new Promise((r) => setTimeout(r, 25));
      mockScrollTop = 300;
      fireEvent.scroll(viewport);
      mockScrollTop = 600;
      fireEvent.scroll(viewport);
    });

    // Button stays hidden (animation was NOT self-cancelled!)
    expect(screen.queryByTestId('agent-scroll-to-bottom-btn')).not.toBeInTheDocument();

    // Scroll up again, then switch session -> snaps immediately to bottom & hides button
    mockScrollTop = 120;
    fireEvent.wheel(viewport, { deltaY: -120 });
    fireEvent.scroll(viewport);
    await screen.findByTestId('agent-scroll-to-bottom-btn');

    rerender(
      <AgentMessageList
        sessionId="sess-b"
        messages={[msgB]}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRetry={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    await waitFor(() => {
      expect(mockScrollTop).toBe(1000);
      expect(screen.queryByTestId('agent-scroll-to-bottom-btn')).not.toBeInTheDocument();
    });
  });

  it('renders 5 unmistakable Agent turn phases (waiting -> thinking -> tool-calling -> streaming -> completed) with distinct visual chrome', async () => {
    const userMsg: UIMessage = {
      id: 'msg-u-5state',
      sessionId: 'sess-5state',
      seq: 1,
      role: 'user',
      parts: [{ type: 'text', text: '查询独角鲸云实例状态' }],
      plainText: '查询独角鲸云实例状态',
      createdAt: '2026-11-30T10:00:00Z',
    };

    const sharedProps = {
      sessionId: 'sess-5state',
      locale: 'zh-CN',
      onCopy: vi.fn(),
      onRewind: vi.fn(),
      onFork: vi.fn(),
      onApproveHitl: vi.fn().mockResolvedValue(undefined),
      onRejectHitl: vi.fn().mockResolvedValue(undefined),
      onRetryHost: vi.fn().mockResolvedValue(undefined),
    };

    // Phase 1: Waiting for Model (TTFT — streaming started, only user message present)
    const { rerender, container } = render(
      <AgentMessageList {...sharedProps} messages={[userMsg]} streaming={true} />,
    );
    const waitingTurn = screen.getByTestId('agent-msg-waiting-turn');
    expect(waitingTurn).toHaveAttribute('data-message-status', 'waiting');
    const waitingBanner = screen.getByTestId('agent-waiting-indicator');
    expect(waitingBanner.textContent).toContain('等待模型响应');
    expect(waitingBanner.querySelector('[data-loader-variant="typing"]')).not.toBeNull();
    expect(screen.getByTestId('agent-waiting-elapsed').textContent).toMatch(/^\d+\.\ds$/);
    expect(screen.queryByTestId('agent-streaming-footer')).not.toBeInTheDocument();

    // Phase 2: Thinking / Reasoning (collapsed ThinkingBar active with shimmer, NO action bar)
    const thinkingMsg: UIMessage = {
      id: 'msg-a-5state',
      sessionId: 'sess-5state',
      seq: 2,
      role: 'assistant',
      parts: [{ type: 'reasoning', text: '先检查已注册的外部服务连接器端点...' }],
      plainText: '',
      createdAt: '2026-11-30T10:00:01Z',
    };
    expect(resolveAssistantTurnStatus(thinkingMsg, true)).toBe('thinking');
    rerender(
      <AgentMessageList {...sharedProps} messages={[userMsg, thinkingMsg]} streaming={true} />,
    );
    const thinkingCard = screen.getByTestId('agent-msg-assistant-msg-a-5state');
    expect(thinkingCard).toHaveAttribute('data-message-status', 'thinking');
    expect(screen.getByTestId('agent-reasoning-toggle-msg-a-5state')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.queryByTestId('agent-msg-actions-msg-a-5state')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-waiting-indicator')).not.toBeInTheDocument();

    // Phase 3: Calling Tools (default-collapsed compact live tool row, NO action bar)
    const toolCallingMsg: UIMessage = {
      ...thinkingMsg,
      parts: [
        ...thinkingMsg.parts,
        {
          type: 'tool-call',
          toolCallId: 'tc-live-1',
          toolName: 'connector_http_call',
          status: 'running',
          args: { method: 'GET', path: '/vms' },
        },
      ],
    };
    expect(resolveAssistantTurnStatus(toolCallingMsg, true)).toBe('tool-calling');
    rerender(
      <AgentMessageList {...sharedProps} messages={[userMsg, toolCallingMsg]} streaming={true} />,
    );
    expect(screen.getByTestId('agent-msg-assistant-msg-a-5state')).toHaveAttribute(
      'data-message-status',
      'tool-calling',
    );
    expect(await screen.findByTestId('agent-tool-trace-trigger')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByTestId('agent-tool-live-row').textContent).toContain('connector_http_call');
    expect(screen.queryByTestId('agent-msg-actions-msg-a-5state')).not.toBeInTheDocument();

    // Phase 4: Actively Streaming Final Answer (live cursor + streaming footer, action bar HIDDEN)
    const streamingTextMsg: UIMessage = {
      ...thinkingMsg,
      parts: [
        ...thinkingMsg.parts,
        {
          type: 'tool-call',
          toolCallId: 'tc-live-1',
          toolName: 'connector_http_call',
          status: 'ok',
          durationMs: 320,
        },
        {
          type: 'tool-result',
          toolCallId: 'tc-live-1',
          toolName: 'connector_http_call',
          status: 'ok',
          result: { statusCode: 200, method: 'GET' },
        },
        { type: 'text', text: '当前共有 **2 台** 实例正在运行中...' },
      ],
      plainText: '当前共有 **2 台** 实例正在运行中...',
    };
    expect(resolveAssistantTurnStatus(streamingTextMsg, true)).toBe('streaming');
    rerender(
      <AgentMessageList {...sharedProps} messages={[userMsg, streamingTextMsg]} streaming={true} />,
    );
    expect(screen.getByTestId('agent-msg-assistant-msg-a-5state')).toHaveAttribute(
      'data-message-status',
      'streaming',
    );
    expect(screen.getByTestId('agent-streaming-cursor')).toBeInTheDocument();
    const streamingFooter = screen.getByTestId('agent-streaming-footer');
    expect(streamingFooter.textContent).toContain('正在生成回复');
    expect(streamingFooter.querySelector('[data-loader-variant="dots"]')).not.toBeNull();
    expect(screen.queryByTestId('agent-msg-actions-msg-a-5state')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-msg-copy-msg-a-5state')).not.toBeInTheDocument();

    // Phase 5: Completed / Settled (loaders/cursor gone, quiet MessageActionBar visible)
    const completedMsg: UIMessage = {
      ...streamingTextMsg,
      providerId: 'magpie-local',
      modelId: 'magpie/qwen3-32b',
      latencyMs: 1200,
    };
    expect(resolveAssistantTurnStatus(completedMsg, false)).toBe('completed');
    rerender(
      <AgentMessageList {...sharedProps} messages={[userMsg, completedMsg]} streaming={false} />,
    );
    expect(screen.getByTestId('agent-msg-assistant-msg-a-5state')).toHaveAttribute(
      'data-message-status',
      'completed',
    );
    expect(screen.queryByTestId('agent-streaming-cursor')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-streaming-footer')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-waiting-indicator')).not.toBeInTheDocument();
    const actionBar = screen.getByTestId('agent-msg-actions-msg-a-5state');
    expect(actionBar).toBeInTheDocument();
    expect(actionBar.querySelector('[data-slot="message-actions"]')).not.toBeNull();
    expect(screen.getByTestId('agent-msg-copy-msg-a-5state')).toBeInTheDocument();
    expect(screen.getByTestId('agent-msg-rewind-msg-a-5state')).toBeInTheDocument();
    expect(screen.getByTestId('agent-msg-fork-msg-a-5state')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('agent-msg-rewind-msg-a-5state'));
    expect(sharedProps.onRewind).toHaveBeenCalledWith(completedMsg);

    // Zero CJK in .mono/code/pre across all states
    for (const el of Array.from(container.querySelectorAll('.mono, code, pre, kbd'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }
  });

  it('never re-renders completed MessageItem, MarkdownMessage, or Shiki code blocks when streaming deltas arrive on the active turn', () => {
    const completedMsg: UIMessage = {
      ...makeAssistantMessage(
        'msg-done-1',
        '已完成诊断：\n\n```bash\necho completed-turn-sentinel\n```',
      ),
      modelId: 'completed-sentinel-model',
    };
    let streamingMsg = makeAssistantMessage('msg-stream-2', '第 1 段流式文本');

    const stripSpy = vi.spyOn(i18nModule, 'stripCjkInMono');
    const cjkSpy = vi.spyOn(i18nModule, 'hasCjk');

    const { rerender } = render(
      <AgentMessageList
        sessionId="sess-memo-1"
        messages={[completedMsg, streamingMsg]}
        streaming={true}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRetry={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const modelCallsAfterMount = stripSpy.mock.calls.filter(
      (c) => c[0] === 'completed-sentinel-model',
    ).length;
    const codeBlockCallsAfterMount = cjkSpy.mock.calls.filter(
      (c) => typeof c[0] === 'string' && c[0].includes('completed-turn-sentinel'),
    ).length;
    expect(modelCallsAfterMount).toBeGreaterThanOrEqual(1);
    expect(codeBlockCallsAfterMount).toBeGreaterThanOrEqual(1);

    // Stream 5 consecutive deltas on the active turn (even with brand-new inline callbacks!)
    for (let i = 2; i <= 6; i += 1) {
      streamingMsg = makeAssistantMessage(
        'msg-stream-2',
        `${streamingMsg.plainText} + delta-${i}`,
      );
      rerender(
        <AgentMessageList
          sessionId="sess-memo-1"
          messages={[completedMsg, streamingMsg]}
          streaming={true}
          locale="zh-CN"
          onCopy={vi.fn()}
          onRetry={vi.fn()}
          onFork={vi.fn()}
          onApproveHitl={vi.fn().mockResolvedValue(undefined)}
          onRejectHitl={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />,
      );
    }

    // Completed turn's MessageItem / MarkdownMessage / MessageActionBar MUST perform 0 additional renders!
    expect(
      stripSpy.mock.calls.filter((c) => c[0] === 'completed-sentinel-model').length,
    ).toBe(modelCallsAfterMount);
    expect(
      cjkSpy.mock.calls.filter(
        (c) => typeof c[0] === 'string' && c[0].includes('completed-turn-sentinel'),
      ).length,
    ).toBe(codeBlockCallsAfterMount);
    expect(screen.getByTestId('agent-msg-assistant-msg-stream-2').textContent).toContain('delta-6');
  });

  it('batches rapid agent:stream deltas cleanly via rAF without dropping text and avoids redundant catalog fetches when credentials prop changes', async () => {
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      streamHandler = cb;
      return () => {};
    });
    const probeSpy = vi.spyOn(AgentApi, 'probeMagpie');
    const catalogSpy = vi.spyOn(AgentApi, 'listCatalogProviders');
    vi.spyOn(AgentApi, 'sendMessage').mockResolvedValue({
      sessionId: 'sess-raf-1',
      runId: 'run-raf-1',
      messageId: 'msg-u-raf-1',
    });

    const settings = defaultSettings();
    const onClose = vi.fn();
    const onOpenSettings = vi.fn();

    const { rerender } = render(
      <AgentDrawer
        open={true}
        settings={settings}
        locale="zh-CN"
        credentials={[]}
        onClose={onClose}
        onOpenAgentSettings={onOpenSettings}
      />,
    );

    await waitFor(() => {
      expect(probeSpy).toHaveBeenCalledTimes(1);
    });
    // Configured providers already specify models -> ZERO eager 10k-model catalog IPC (#236)
    expect(catalogSpy).not.toHaveBeenCalled();

    // Updating credentials prop reference must NOT re-trigger Magpie discovery or catalog fetch
    rerender(
      <AgentDrawer
        open={true}
        settings={settings}
        locale="zh-CN"
        credentials={[
          {
            ref: 'vault://ssh/demo-1',
            label: 'Demo Key',
            kind: 'ssh_password',
            hint: '***',
            keyVersion: 1,
            refCount: 0,
            createdAt: '2026-11-30T00:00:00Z',
            updatedAt: '2026-11-30T00:00:00Z',
          },
        ]}
        onClose={onClose}
        onOpenAgentSettings={onOpenSettings}
      />,
    );

    expect(catalogSpy).not.toHaveBeenCalled();
    expect(probeSpy).toHaveBeenCalledTimes(1);

    // When an enabled non-Magpie provider has an empty models array, catalog fetches lazily once
    const settingsEmptyModels = defaultSettings();
    settingsEmptyModels.agent.providers.deepseek = {
      kind: 'openai-compat',
      endpoint: 'https://api.deepseek.com/v1',
      secretRef: 'vault://providers/deepseek',
      enabled: true,
      priority: 2,
      models: [],
    };
    rerender(
      <AgentDrawer
        open={true}
        settings={settingsEmptyModels}
        locale="zh-CN"
        credentials={[]}
        onClose={onClose}
        onOpenAgentSettings={onOpenSettings}
      />,
    );
    await waitFor(() => {
      expect(catalogSpy).toHaveBeenCalledTimes(1);
    });
    expect(probeSpy).toHaveBeenCalledTimes(1);

    // Send prompt and emit 8 rapid SSE text deltas within one tick
    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: 'Check batching' },
    });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => expect(AgentApi.sendMessage).toHaveBeenCalledTimes(1));

    await act(async () => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-raf-1',
        runId: 'run-raf-1',
        messageId: 'msg-a-raf-1',
        eventType: 'start',
      });
      for (const chunk of ['Alpha ', 'Beta ', 'Gamma ', 'Delta ', 'Epsilon ', 'Zeta ', 'Eta ', 'Theta']) {
        streamHandler?.('agent:stream', {
          sessionId: 'sess-raf-1',
          runId: 'run-raf-1',
          messageId: 'msg-a-raf-1',
          eventType: 'part',
          part: { type: 'text', text: chunk },
        });
      }
    });

    const assistantNode = await screen.findByTestId('agent-msg-assistant-msg-a-raf-1');
    await waitFor(() => {
      expect(assistantNode.textContent).toContain(
        'Alpha Beta Gamma Delta Epsilon Zeta Eta Theta',
      );
    });
    // Still actively streaming -> streaming footer visible, action bar hidden
    expect(screen.getByTestId('agent-streaming-footer')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-msg-actions-msg-a-raf-1')).not.toBeInTheDocument();
  });

  it('tracks multi-step Round-2 reasoning after tool-result and restores composer draft if sendMessage rejects', async () => {
    // 1. Multi-step turn status: reasoning -> tool-call -> tool-result -> waiting -> Round-2 reasoning -> thinking
    const postToolWaiting: UIMessage = {
      id: 'msg-multi-1',
      sessionId: 'sess-multi',
      seq: 2,
      role: 'assistant',
      parts: [
        { type: 'reasoning', text: 'Round 1 thought' },
        { type: 'tool-call', toolCallId: 'tc-1', toolName: 'host_list', status: 'ok' },
        { type: 'tool-result', toolCallId: 'tc-1', toolName: 'host_list', status: 'ok', result: {} },
      ],
      plainText: '',
      createdAt: '2026-11-30T10:00:00Z',
    };
    expect(resolveAssistantTurnStatus(postToolWaiting, true)).toBe('waiting');

    const round2Thinking: UIMessage = {
      ...postToolWaiting,
      parts: [...postToolWaiting.parts, { type: 'reasoning', text: 'Round 2 reasoning after tool' }],
    };
    expect(resolveAssistantTurnStatus(round2Thinking, true)).toBe('thinking');

    const preamblePostToolWaiting: UIMessage = {
      ...postToolWaiting,
      parts: [
        { type: 'text', text: 'Checking your hosts...' },
        { type: 'tool-call', toolCallId: 'tc-2', toolName: 'host_list', status: 'ok' },
        { type: 'tool-result', toolCallId: 'tc-2', toolName: 'host_list', status: 'ok', result: {} },
      ],
      plainText: 'Checking your hosts...',
    };
    expect(resolveAssistantTurnStatus(preamblePostToolWaiting, true)).toBe('waiting');

    // 2. Failed sendMessage must restore the user's composed draft into the composer textarea
    vi.spyOn(LogsApi, 'subscribe').mockImplementation(() => () => {});
    vi.spyOn(AgentApi, 'sendMessage').mockRejectedValueOnce(new Error('Magpie offline'));

    render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        credentials={[]}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const textarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: '请帮我排查日本节点高延迟原因' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));

    await waitFor(() => {
      expect(screen.getByTestId('agent-stream-error').textContent).toContain('Magpie offline');
      expect(textarea.value).toBe('请帮我排查日本节点高延迟原因');
    });
  });

  it('Wave 14: normalizes nested 3-backtick markdown fences into 1 intact Shiki markdown code block without splitting or leaking', async () => {
    // 1. Non-nested & already-valid 4-backtick blocks are returned byte-for-byte unchanged
    const plainBlock = '```bash\necho "ok"\n```';
    expect(normalizeNestedMarkdownFences(plainBlock)).toBe(plainBlock);

    const alreadyFourTicks = '````markdown\n# Demo\n\n```bash\necho ok\n```\n````';
    expect(normalizeNestedMarkdownFences(alreadyFourTicks)).toBe(alreadyFourTicks);

    const bashContainingMdMarker = '```bash\necho "```markdown"\necho "```"\n```';
    expect(normalizeNestedMarkdownFences(bashContainingMdMarker)).toBe(bashContainingMdMarker);

    // Streaming unclosed nested markdown block promotes opening fence cleanly
    const streamingNested = '```markdown\n# Title\n\n```bash\necho hi';
    expect(normalizeNestedMarkdownFences(streamingNested)).toBe(
      '````markdown\n# Title\n\n```bash\necho hi',
    );

    // 2. Exact user-reported nested ```markdown showcase containing ```bash, ```json, <details>, and ## 提示类文本
    const nestedShowcase = [
      '```markdown',
      '# Markdown 渲染测试',
      '',
      '## 代码块',
      '',
      '```bash',
      'sing-box check -c /etc/sing-box/config.json',
      'systemctl reload sing-box',
      '```',
      '',
      '```json',
      '{',
      '  "host": "jp-tokyo-01",',
      '  "ok": true',
      '}',
      '```',
      '',
      '## 折叠块',
      '',
      '<details>',
      '<summary>点击展开更多说明</summary>',
      '',
      '- 折叠内容 1',
      '- 折叠内容 2',
      '',
      '</details>',
      '',
      '## 提示类文本',
      '',
      '> 注意：这是引用提示。',
      '```',
    ].join('\n');

    const { container } = render(<MarkdownMessage text={nestedShowcase} locale="zh-CN" />);

    const codeBlocks = screen.getAllByTestId('agent-md-code-block');
    expect(codeBlocks).toHaveLength(1);
    expect(codeBlocks[0]).toHaveAttribute('data-language', 'markdown');
    await waitFor(() => {
      expect(codeBlocks[0]).toHaveAttribute('data-highlighted', 'ops');
    });
    expect(codeBlocks[0].textContent).toContain('```bash');
    expect(codeBlocks[0].textContent).toContain('```json');
    expect(codeBlocks[0].textContent).toContain('<details>');
    expect(codeBlocks[0].textContent).toContain('## 提示类文本');

    // Zero leaked <details> or headings outside the markdown code block
    expect(container.querySelector('details')).toBeNull();
    expect(container.querySelector('h2')).toBeNull();
    expect(codeBlocks[0].closest('pre')).toBeNull();

    // Strict ASCII-only monospace invariant
    for (const el of Array.from(container.querySelectorAll('.mono, .rh-term, code, pre, kbd'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }
  });

  it('Wave 14: renders rich GFM showcase (H1-H3, del, task lists without bullets, nested lists, table, Shiki bash/json/js/ts with 0 outer pre, and sanitized details/summary)', async () => {
    const richShowcase = [
      '# 节点体检总览',
      '',
      '## 核心结论',
      '',
      '### 文本样式',
      '',
      '包含 **加粗**、*斜体*、~~删除线~~、`sing-box` 以及 [官方文档](https://docs.routehelm.dev/guide)。',
      '',
      '> 提示：所有写操作均受人工确认保护。',
      '',
      '---',
      '',
      '- 一级无序项',
      '  - 二级嵌套项',
      '    - 三级嵌套项',
      '',
      '1. 第一步检查连通性',
      '2. 第二步验证配置',
      '',
      '- [x] 已完成节点探测',
      '- [ ] 待重启远端服务',
      '',
      '| 节点 | 状态 | 延迟 |',
      '| --- | --- | --- |',
      '| JP-Tokyo-01 | ✅ 正常 | 38ms |',
      '| SG-BGP-02 | ⚠️ 波动 | 145ms |',
      '',
      '```bash',
      'sing-box check -c /etc/sing-box/config.json',
      '```',
      '',
      '```json',
      '{"status": "ok", "rttMs": 38}',
      '```',
      '',
      '```ts',
      'export const maxRttMs: number = 120;',
      '```',
      '',
      '```js',
      'console.log("ready");',
      '```',
      '',
      '<details>',
      '<summary>点击展开更多说明</summary>',
      '',
      '- 折叠条目 **加粗细节**',
      '- 配置命令 `systemctl status sing-box`',
      '',
      '</details>',
    ].join('\n');

    const { container } = render(<MarkdownMessage text={richShowcase} locale="zh-CN" />);

    // Headings & inline formatting
    expect(container.querySelector('h1')?.textContent).toBe('节点体检总览');
    expect(container.querySelector('h2')?.textContent).toBe('核心结论');
    expect(container.querySelector('h3')?.textContent).toBe('文本样式');
    expect(container.querySelector('strong')?.textContent).toBe('加粗');
    expect(container.querySelector('em')?.textContent).toBe('斜体');
    const delEl = container.querySelector('del');
    expect(delEl?.textContent).toBe('删除线');
    expect(delEl?.className).toContain('line-through');
    expect(container.querySelector('blockquote')?.textContent).toContain('人工确认保护');
    expect(container.querySelector('hr')).not.toBeNull();
    expect(container.querySelector('ol')).not.toBeNull();

    // Nested unordered list + GFM task list with ZERO list-disc bullet conflict
    const taskList = container.querySelector('ul.contains-task-list');
    expect(taskList).not.toBeNull();
    expect(taskList?.className).toContain('list-none');
    expect(taskList?.className).not.toContain('list-disc');
    const taskCheckboxes = screen.getAllByTestId('agent-md-task-checkbox');
    expect(taskCheckboxes).toHaveLength(2);
    expect(taskCheckboxes[0]).toHaveAttribute('data-checked', 'true');
    expect(taskCheckboxes[1]).toHaveAttribute('data-checked', 'false');

    // Table with emoji status cells
    expect(screen.getByTestId('agent-md-table-container').textContent).toContain('✅ 正常');

    // Offline Shiki blocks (bash, json, ts, js) with ZERO outer <pre> wrapper around code-block
    const codeBlocks = screen.getAllByTestId('agent-md-code-block');
    expect(codeBlocks).toHaveLength(4);
    expect(codeBlocks.map((b) => b.getAttribute('data-language'))).toEqual([
      'bash',
      'json',
      'ts',
      'js',
    ]);
    await waitFor(() => {
      for (const block of codeBlocks) {
        expect(block).toHaveAttribute('data-highlighted', 'ops');
        expect(block.closest('pre')).toBeNull();
      }
    });
    expect(resolveOpsShikiLang('markdown')).toBe('markdown');
    expect(resolveOpsShikiLang('md')).toBe('md');
    expect(resolveOpsShikiLang('js')).toBe('js');
    expect(resolveOpsShikiLang('javascript')).toBe('javascript');
    expect(resolveOpsShikiLang('ts')).toBe('ts');
    expect(resolveOpsShikiLang('typescript')).toBe('typescript');

    // Real sanitized <details> & <summary> with rendered Markdown inside
    const detailsEl = screen.getByTestId('agent-md-details');
    expect(detailsEl.tagName).toBe('DETAILS');
    const summaryEl = screen.getByTestId('agent-md-summary');
    expect(summaryEl.tagName).toBe('SUMMARY');
    expect(summaryEl.textContent).toContain('点击展开更多说明');
    expect(detailsEl.querySelector('ul')).not.toBeNull();
    expect(detailsEl.querySelector('strong')?.textContent).toBe('加粗细节');
    expect(detailsEl.querySelector('code')?.textContent).toBe('systemctl status sing-box');

    // Strict ASCII-only monospace invariant across the entire showcase
    for (const el of Array.from(container.querySelectorAll('.mono, .rh-term, code, pre, kbd'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }
  });

  it('Wave 14: enforces strict XSS defense with raw + sanitize (strips script/iframe/style/object/on* handlers/javascript hrefs while keeping safe details)', () => {
    const xssPayload = [
      '<script>window.__xssScript = true</script>',
      '<img src="x" onerror="window.__xssImg = true" />',
      '<iframe src="https://evil.example/embed"></iframe>',
      '<style>body { display: none; }</style>',
      '<object data="https://evil.example/obj"></object>',
      '<svg onload="alert(1)"><circle r="10" /></svg>',
      '<math><mi>x</mi></math>',
      '<form action="https://evil.example"><input type="text" value="phish" /></form>',
      '<details open ontoggle="alert(1)"><summary onclick="alert(1)">Safe summary</summary><p onmouseover="alert(1)">Safe body</p></details>',
      '<a href="javascript:alert(1)">Bad HTML link</a>',
      '[Bad MD link](javascript:alert(1))',
      'Press <kbd>回车</kbd> or <kbd>Enter</kbd>',
      '<pre><b>中文日志输出</b></pre>',
    ].join('\n\n');

    const { container } = render(<MarkdownMessage text={xssPayload} locale="zh-CN" />);

    expect(container.querySelector('script')).toBeNull();
    expect(container.querySelector('iframe')).toBeNull();
    expect(container.querySelector('style')).toBeNull();
    expect(container.querySelector('object')).toBeNull();
    expect(container.querySelector('svg:not(.lucide)')).toBeNull();
    expect(container.querySelector('circle')).toBeNull();
    expect(container.querySelector('math')).toBeNull();
    expect(container.querySelector('form')).toBeNull();
    expect(container.querySelector('input')).toBeNull();
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('a')).toBeNull();

    // Verify ZERO inline event handler attributes (on*) survive on ANY rendered DOM node
    for (const el of Array.from(container.querySelectorAll('*'))) {
      for (const attr of Array.from(el.attributes)) {
        expect(attr.name.toLowerCase().startsWith('on')).toBe(false);
      }
    }

    // Strict ASCII-only monospace invariant covers raw HTML <kbd> and <pre> too
    expect(container.textContent).toContain('回车');
    expect(container.textContent).toContain('中文日志输出');
    expect(container.querySelector('kbd')?.textContent).toBe('Enter');
    for (const el of Array.from(container.querySelectorAll('.mono, .rh-term, code, pre, kbd'))) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }

    // Already-valid 4-backtick markdown block containing bash heredoc with ```json must NOT corrupt or swallow trailing text
    const validFourWithHeredoc = [
      '````markdown',
      '# Guide',
      '```bash',
      "cat << 'EOF' > example.md",
      '```json',
      '{"a": 1}',
      'EOF',
      '```',
      '````',
      '',
      'Trailing explanation outside block.',
    ].join('\r\n');
    expect(normalizeNestedMarkdownFences(validFourWithHeredoc)).toBe(validFourWithHeredoc);

    // Safe <details>/<summary> text still renders cleanly
    const detailsEl = screen.getByTestId('agent-md-details');
    expect(detailsEl).toBeInTheDocument();
    expect(screen.getByTestId('agent-md-summary').textContent).toContain('Safe summary');
    expect(detailsEl.textContent).toContain('Safe body');
  });

  it('Wave 27: prevents partial streaming code prefixes from polluting Shiki LRU cache, preserves O(1) memoization across streaming toggles, and defers closed AgentDrawer RPCs with 15s probeMagpie TTL + topic filter', async () => {
    // 1. Streaming code prefixes MUST NOT pollute shikiTokenCache; final completed block DOES cache
    const baseSize = getShikiCacheStats().size;
    const { rerender: rerenderMd } = render(
      <MarkdownMessage
        text={'```bash\necho wave27-stream-prefix-1'}
        locale="zh-CN"
        isStreaming={true}
      />,
    );
    await waitFor(() => {
      expect(screen.getByTestId('agent-md-code-block')).toHaveAttribute('data-highlighted', 'ops');
    });
    expect(getShikiCacheStats().size).toBe(baseSize);

    // Final completed render (isStreaming=false) caches the finished code block once
    rerenderMd(
      <MarkdownMessage
        text={'```bash\necho wave27-stream-prefix-1\necho wave27-stream-final-line\n```'}
        locale="zh-CN"
        isStreaming={false}
      />,
    );
    await waitFor(() => {
      expect(getShikiCacheStats().size).toBe(baseSize + 1);
    });

    // Safe details segment splitter leaves <details> inside fenced blocks untouched
    const fencedWithDetails = '```markdown\n<details><summary>Inside</summary>body</details>\n```';
    expect(splitSafeDetailsSegments(fencedWithDetails)).toEqual([
      { kind: 'markdown', text: fencedWithDetails },
    ]);

    // 2. O(1) historical MessageItem memoization across streaming=false -> true -> false transitions
    const oldTurn = makeAssistantMessage(
      'msg-w27-old',
      '历史回合：\n\n```bash\necho wave27-history-zero-rerender\n```',
    );
    const activeTurn = makeAssistantMessage('msg-w27-active', '正在流式回复...');
    const cjkSpy = vi.spyOn(i18nModule, 'hasCjk');

    const { rerender: rerenderList } = render(
      <AgentMessageList
        sessionId="sess-w27-o1"
        messages={[oldTurn, activeTurn]}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRewind={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    await waitFor(() => {
      expect(screen.getByTestId('agent-msg-assistant-msg-w27-old')).toBeInTheDocument();
    });
    const oldTurnMarkdownCallsAfterMount = cjkSpy.mock.calls.filter(
      (c) => typeof c[0] === 'string' && c[0].includes('wave27-history-zero-rerender'),
    ).length;

    // Flip streaming false -> true -> false: historical MessageItem / MarkdownMessage MUST NOT re-render!
    rerenderList(
      <AgentMessageList
        sessionId="sess-w27-o1"
        messages={[oldTurn, activeTurn]}
        streaming={true}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRewind={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    expect(screen.getByTestId('agent-msg-rewind-msg-w27-old')).toBeDisabled();

    rerenderList(
      <AgentMessageList
        sessionId="sess-w27-o1"
        messages={[oldTurn, activeTurn]}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onRewind={vi.fn()}
        onFork={vi.fn()}
        onApproveHitl={vi.fn().mockResolvedValue(undefined)}
        onRejectHitl={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    expect(screen.getByTestId('agent-msg-rewind-msg-w27-old')).not.toBeDisabled();
    expect(
      cjkSpy.mock.calls.filter(
        (c) => typeof c[0] === 'string' && c[0].includes('wave27-history-zero-rerender'),
      ).length,
    ).toBe(oldTurnMarkdownCallsAfterMount);

    // 3. Closed AgentDrawer RPC deferral, VaultApi skip when credentials provided, 15s probeMagpie TTL & topic filter
    let subscribedHandler: ((ev: string, data: unknown) => void) | null = null;
    let subscribedEvents: readonly string[] | undefined;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb, opts) => {
      subscribedHandler = cb;
      subscribedEvents = opts?.events;
      return () => {};
    });
    const hostsSpy = vi.spyOn(HostsApi, 'list').mockResolvedValue([]);
    const probeSpy = vi.spyOn(AgentApi, 'probeMagpie').mockResolvedValue({
      detected: false,
      endpoint: '',
      models: [],
      latencyMs: 0,
    });
    const wfSpy = vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([]);
    const sessSpy = vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([]);
    const unreadSpy = vi.spyOn(AgentApi, 'unreadCronCount').mockResolvedValue(0);
    const vaultSpy = vi.spyOn(VaultApi, 'list').mockResolvedValue([]);

    const { rerender: rerenderDrawer } = render(
      <AgentDrawer
        open={false}
        settings={defaultSettings()}
        locale="zh-CN"
        credentials={[]}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    // Topic filter MUST be passed to LogsApi.subscribe
    expect(subscribedEvents).toBeDefined();
    expect(subscribedEvents).toContain('agent:stream');
    expect(subscribedEvents).toContain('flow:updated');
    expect(subscribedEvents).not.toContain('probe:telemetry');
    expect(subscribedEvents).not.toContain('ssh:data');

    // While closed, events mark dirty flags with ZERO background RPCs
    await act(async () => {
      subscribedHandler?.('vault:updated', {});
      subscribedHandler?.('flow:updated', {});
      subscribedHandler?.('agent:session', {});
    });
    expect(vaultSpy).not.toHaveBeenCalled();
    expect(wfSpy).not.toHaveBeenCalled();
    expect(sessSpy).not.toHaveBeenCalled();
    expect(unreadSpy).not.toHaveBeenCalled();
    expect(probeSpy).not.toHaveBeenCalled();
    expect(hostsSpy).not.toHaveBeenCalled();

    // First open flushes discovery + dirty flags once (still 0 VaultApi.list because credentials prop was passed)
    rerenderDrawer(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        credentials={[]}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    await waitFor(() => {
      expect(probeSpy).toHaveBeenCalledTimes(1);
      expect(wfSpy).toHaveBeenCalledTimes(1);
      expect(sessSpy).toHaveBeenCalledTimes(1);
      expect(unreadSpy).toHaveBeenCalledTimes(1);
    });
    expect(vaultSpy).not.toHaveBeenCalled();

    // Close & immediately re-open within 15s TTL -> probeMagpie, listWorkflows, listSessions, unreadCronCount MUST NOT re-fire!
    rerenderDrawer(
      <AgentDrawer
        open={false}
        settings={defaultSettings()}
        locale="zh-CN"
        credentials={[]}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    rerenderDrawer(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        credentials={[]}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    await waitFor(() => {
      expect(hostsSpy).toHaveBeenCalledTimes(2);
    });
    expect(probeSpy).toHaveBeenCalledTimes(1);
    expect(wfSpy).toHaveBeenCalledTimes(1);
    expect(sessSpy).toHaveBeenCalledTimes(1);
    expect(unreadSpy).toHaveBeenCalledTimes(1);
    expect(vaultSpy).not.toHaveBeenCalled();

    // Close, trigger dirty flow:updated & agent:session while closed, then reopen -> flushes dirty flags once!
    rerenderDrawer(
      <AgentDrawer
        open={false}
        settings={defaultSettings()}
        locale="zh-CN"
        credentials={[]}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    await act(async () => {
      subscribedHandler?.('flow:updated', {});
      subscribedHandler?.('agent:session', {});
    });
    expect(wfSpy).toHaveBeenCalledTimes(1);
    expect(sessSpy).toHaveBeenCalledTimes(1);

    rerenderDrawer(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        credentials={[]}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    await waitFor(() => {
      expect(wfSpy).toHaveBeenCalledTimes(2);
      expect(sessSpy).toHaveBeenCalledTimes(2);
      expect(unreadSpy).toHaveBeenCalledTimes(2);
    });
    // Still within 15s TTL -> probeMagpie still only called once!
    expect(probeSpy).toHaveBeenCalledTimes(1);
  });

  it('Wave 27 zero-parse5 markdown safely strips event-handler XSS on details/summary/svg and keeps fenced </details> intact', () => {
    const adversarialMd = [
      '<details open ontoggle="window.__xssToggle=1">',
      '<summary onclick="window.__xssClick=1">Diagnostic <img src=x onerror=alert(1)> Output</summary >',
      '',
      '```html',
      '<details><summary>Literal Code Sample</summary></details>',
      '```',
      '',
      'Shortcut: <kbd onclick="alert(1)">Ctrl</kbd > + <kbd>J</kbd>',
      '<svg onload="alert(1)"><script>alert(1)</script></svg>',
      '</details >',
      '',
      '<details><summary>Unclosed Section</summary>',
      'Trailing text safely rendered without crashing.',
    ].join('\n');

    const { container } = render(<MarkdownMessage text={adversarialMd} locale="en-US" />);

    const detailsEls = Array.from(container.querySelectorAll('details'));
    expect(detailsEls).toHaveLength(2);
    expect(detailsEls[0].hasAttribute('open')).toBe(true);
    expect(detailsEls[0].getAttribute('ontoggle')).toBeNull();
    const summary0 = detailsEls[0].querySelector('summary');
    expect(summary0?.getAttribute('onclick')).toBeNull();
    expect(summary0?.textContent).toContain('Diagnostic');
    expect(summary0?.textContent).not.toContain('onerror');
    // Fenced </details> inside the first <details> must remain inside its code block (not prematurely splitting it)
    expect(detailsEls[0].textContent).toContain('<details><summary>Literal Code Sample</summary></details>');
    expect(detailsEls[0].textContent).toContain('Ctrl');
    expect(detailsEls[1].textContent).toContain('Unclosed Section');
    expect(detailsEls[1].textContent).toContain('Trailing text safely rendered');

    // ZERO script / img / svg event handlers anywhere in DOM
    expect(container.querySelector('script')).toBeNull();
    expect(container.querySelector('img')).toBeNull();
    for (const el of Array.from(container.querySelectorAll('*'))) {
      for (const attr of Array.from(el.attributes)) {
        expect(attr.name.toLowerCase().startsWith('on')).toBe(false);
      }
    }
  });

  it('pure-JS ops highlighter covers all 13 language families with exact github-dark-default colors and lossless round-trip', () => {
    const validColors = new Set<string>(Object.values(GITHUB_DARK_DEFAULT_COLORS));
    const samples: Array<[string, string]> = [
      ['bash', '# check\nexport PORT=443\nsing-box check -c "/etc/$PORT/config.json" && echo "ok"'],
      ['json', '{\n  "host": "jp-tokyo-01",\n  "port": 443,\n  "tls": true\n}'],
      ['yaml', '# 香港节点配置\nhost: hk-edge-01\nport: 443\nenabled: true\n- item'],
      ['toml', '[server]\nhost = "127.0.0.1"\nport = 8080\ntls = true'],
      ['ini', '; service\n[Unit]\nDescription=RouteHelm\nPort=443'],
      ['dockerfile', 'FROM alpine:3.20\nRUN apk add --no-cache curl\nEXPOSE 443'],
      ['diff', 'diff --git a/a b/a\n@@ -1,2 +1,2 @@\n-old line\n+new line\n ctx'],
      ['ts', '/* block\ncomment */\nexport const maxRtt: number = 120;\nconsole.log(`ok`);'],
      ['js', '// line\nfunction run(x) { return x === "ok" ? 1 : null; }'],
      ['nginx', 'server {\n  listen 443 ssl;\n  proxy_pass http://$upstream_addr;\n}'],
      ['python', '@cache\ndef probe(host):\n    """doc"""\n    return True if host else None'],
      ['markdown', '# Heading\n> Quote\n- Item `code` [docs](https://example.com)\n```sh\necho 1\n```'],
      ['go', 'package main\nfunc main() {\n\t/* comment */\n\tmsg := `raw`\n\t_ = len(msg)\n}'],
      ['sql', '-- query\nSELECT id, count(*) FROM hosts WHERE active = TRUE LIMIT 10;'],
    ];

    for (const [lang, code] of samples) {
      const lines = tokenizeOpsCode(code, lang);
      expect(lines, `language ${lang}`).not.toBeNull();
      const reconstructed = lines!.map((line) => line.map((t) => t.content).join('')).join('\n');
      expect(reconstructed).toBe(code);
      const colors = new Set(lines!.flat().map((t) => t.color).filter(Boolean));
      expect(colors.size, `language ${lang} should emit multiple syntax colors`).toBeGreaterThanOrEqual(2);
      for (const color of colors) {
        expect(validColors.has(color!), `unexpected color ${color} in ${lang}`).toBe(true);
      }
    }
    expect(tokenizeOpsCode('plain text', 'text')).toBeNull();
  });

  it('closes incomplete streaming links/emphasis safely without clickable partial anchors and decodes entities', () => {
    const { container } = render(
      <MarkdownMessage
        text={'Check **live status &amp; [RouteHelm Docs](https://docs.routehelm.dev/gui'}
        locale="en-US"
        isStreaming={true}
      />,
    );
    expect(container.querySelector('a')).toBeNull();
    const unsafeLink = screen.getByTestId('agent-md-unsafe-link');
    expect(unsafeLink.textContent).toBe('RouteHelm Docs');
    expect(container.querySelector('strong')?.textContent).toContain('live status &');
  });

  it('guards out-of-range and surrogate numeric HTML entities without throwing RangeError', () => {
    const md = [
      '<div>&#x110000; &#xD800; &#xDFFF; &#0;</div>',
      '',
      '![&#9999999999;](https://example.com/chart.png)',
      '',
      'Valid entities: &#65; &#x42; &amp;',
    ].join('\n');

    const { container } = render(<MarkdownMessage text={md} locale="en-US" />);
    const text = container.textContent ?? '';
    expect(text).toContain('\uFFFD');
    expect(text).toContain('Valid entities: A B &');
  });
});
