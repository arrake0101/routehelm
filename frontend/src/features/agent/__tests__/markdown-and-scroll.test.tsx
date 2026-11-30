import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AgentMessageList } from '@/features/agent/AgentMessageList';
import {
  MarkdownMessage,
  resolveOpsShikiLang,
  sanitizeMarkdownUrl,
} from '@/features/agent/MarkdownMessage';
import type { UIMessage } from '@/lib/agent-types';
import { hasCjk } from '@/lib/i18n';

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
    expect(codeBlock).toHaveAttribute('data-language', 'bash');
    expect(codeBlock).toHaveAttribute('data-highlighted', 'shiki');
    expect(codeBlock.textContent).toContain('sing-box check -c /etc/sing-box/config.json');

    // Offline Shiki produces syntax-colored token spans synchronously (zero WASM/network)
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

  it('guards CJK characters inside fenced code blocks and inline code so zero CJK enters mono/code/pre', () => {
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
    expect(screen.getByTestId('agent-md-code-block')).toHaveAttribute('data-highlighted', 'shiki');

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
});
