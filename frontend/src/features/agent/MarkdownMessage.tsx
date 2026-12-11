import { CheckIcon, ChevronRightIcon, CopyIcon } from 'lucide-react';
import { Lexer, type Token, type Tokens } from 'marked';
import type * as React from 'react';
import {
  createContext,
  isValidElement,
  memo,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { Button, CodeBlock, CodeBlockCode, CodeBlockGroup } from '@/components/ui';
import { openExternalURL } from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type { OpsThemedToken } from '@/lib/ops-highlighter';

export interface MarkdownMessageProps {
  text: string;
  locale: string;
  isStreaming?: boolean;
}

const STREAM_HIGHLIGHT_THROTTLE_MS = 150;

const OPS_LANG_ALIASES: Record<string, string> = {
  bash: 'bash',
  sh: 'sh',
  shell: 'shell',
  zsh: 'zsh',
  shellscript: 'shellscript',
  json: 'json',
  jsonc: 'json',
  yaml: 'yaml',
  yml: 'yml',
  toml: 'toml',
  ini: 'ini',
  conf: 'ini',
  properties: 'properties',
  nginx: 'nginx',
  go: 'go',
  golang: 'go',
  python: 'python',
  py: 'py',
  sql: 'sql',
  dockerfile: 'dockerfile',
  docker: 'docker',
  diff: 'diff',
  patch: 'diff',
  markdown: 'markdown',
  md: 'md',
  javascript: 'javascript',
  js: 'js',
  mjs: 'mjs',
  cjs: 'cjs',
  typescript: 'typescript',
  ts: 'ts',
  mts: 'mts',
  cts: 'cts',
};

type OpsTokenizerFn = (code: string, rawLang: string) => OpsThemedToken[][] | null;

let cachedOpsTokenizer: OpsTokenizerFn | null = null;
let opsTokenizerPromise: Promise<OpsTokenizerFn | null> | null = null;
let opsTokenizerFailed = false;
const loadedLazyBundles = new Set<string>();

function loadOpsHighlighter(): Promise<OpsTokenizerFn | null> {
  if (cachedOpsTokenizer) return Promise.resolve(cachedOpsTokenizer);
  if (opsTokenizerFailed) return Promise.resolve(null);
  if (!opsTokenizerPromise) {
    opsTokenizerPromise = import('@/lib/ops-highlighter')
      .then((mod) => {
        cachedOpsTokenizer = mod.tokenizeOpsCode;
        loadedLazyBundles.add('ops-highlighter');
        return cachedOpsTokenizer;
      })
      .catch(() => {
        opsTokenizerFailed = true;
        opsTokenizerPromise = null;
        return null;
      });
  }
  return opsTokenizerPromise;
}

export function resolveOpsLang(rawLang: string): string | null {
  const normalized = rawLang.trim().toLowerCase();
  if (!normalized || normalized === 'text' || normalized === 'plaintext' || normalized === 'txt') {
    return null;
  }
  return OPS_LANG_ALIASES[normalized] ?? null;
}

/** Backwards-compatible alias preserved for existing callers and regression tests. */
export const resolveOpsShikiLang = resolveOpsLang;

const HIGHLIGHT_CACHE_LIMIT = 64;
const opsTokenCache = new Map<string, OpsThemedToken[][]>();

/** Exposed for Wave 27 regression tests verifying streaming prefixes never pollute the LRU cache. */
export function getOpsHighlightCacheStats(): { size: number; loadedLazyBundles: string[] } {
  return {
    size: opsTokenCache.size,
    loadedLazyBundles: Array.from(loadedLazyBundles),
  };
}

/** Backwards-compatible alias preserved for existing callers and regression tests. */
export const getShikiCacheStats = getOpsHighlightCacheStats;

function runCodeToTokens(
  tokenizer: OpsTokenizerFn,
  code: string,
  lang: string,
  cacheResult: boolean,
): OpsThemedToken[][] | null {
  const cacheKey = `${lang}\0${code}`;
  const cached = opsTokenCache.get(cacheKey);
  if (cached) {
    // Refresh LRU position
    opsTokenCache.delete(cacheKey);
    opsTokenCache.set(cacheKey, cached);
    return cached;
  }
  try {
    const tokens = tokenizer(code, lang);
    if (!tokens) return null;
    if (cacheResult) {
      if (opsTokenCache.size >= HIGHLIGHT_CACHE_LIMIT) {
        const oldestKey = opsTokenCache.keys().next().value;
        if (oldestKey !== undefined) {
          opsTokenCache.delete(oldestKey);
        }
      }
      opsTokenCache.set(cacheKey, tokens);
    }
    return tokens;
  } catch {
    return null;
  }
}

function tryHighlightOpsCodeSync(
  code: string,
  rawLang: string,
  cacheResult: boolean,
): OpsThemedToken[][] | null {
  const lang = resolveOpsLang(rawLang);
  if (!lang || !code) return null;
  const cacheKey = `${lang}\0${code}`;
  const cached = opsTokenCache.get(cacheKey);
  if (cached) {
    opsTokenCache.delete(cacheKey);
    opsTokenCache.set(cacheKey, cached);
    return cached;
  }
  if (!cachedOpsTokenizer) return null;
  return runCodeToTokens(cachedOpsTokenizer, code, lang, cacheResult);
}

/**
 * Strict URL sanitizer for Agent Markdown links.
 * Permits only https://, http://, mailto:, and in-page # anchors.
 * Blocks javascript:, data:, vbscript:, file:, blob:, protocol-relative //, and control-char obfuscation.
 */
export function sanitizeMarkdownUrl(rawUrl: string | undefined | null): string {
  if (!rawUrl || typeof rawUrl !== 'string') return '';
  // Strip ASCII control characters and surrounding whitespace that can disguise dangerous schemes
  const cleaned = rawUrl.replace(/[\u0000-\u001f\u007f]+/g, '').trim();
  if (!cleaned || cleaned === 'streamdown:incomplete-link') return '';
  if (cleaned.startsWith('//')) return '';
  if (cleaned.startsWith('#')) return cleaned;

  const lower = cleaned.toLowerCase();
  if (lower.startsWith('https://') || lower.startsWith('http://')) {
    try {
      const parsed = new URL(cleaned);
      if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
        return cleaned;
      }
    } catch {
      return '';
    }
    return '';
  }

  if (lower.startsWith('mailto:')) {
    return cleaned.length > 'mailto:'.length ? cleaned : '';
  }

  return '';
}

function extractNodeText(node: React.ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') {
    return String(node);
  }
  if (Array.isArray(node)) {
    return node.map(extractNodeText).join('');
  }
  if (isValidElement<{ children?: React.ReactNode }>(node)) {
    return extractNodeText(node.props.children);
  }
  return '';
}

const MarkdownStreamingContext = createContext<boolean>(false);

interface HighlightedTokenSnapshot {
  code: string;
  lang: string;
  tokens: OpsThemedToken[][];
}

const CopyableOpsCodeBlock = memo(function CopyableOpsCodeBlock({
  lang,
  code,
  locale,
}: {
  lang: string;
  code: string;
  locale: string;
}): React.ReactElement {
  const isStreaming = useContext(MarkdownStreamingContext);
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const throttleTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const lastHighlightAtRef = useRef<number>(0);
  const t = (k: string) => translate(locale, k);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
      }
      if (throttleTimerRef.current !== null) {
        clearTimeout(throttleTimerRef.current);
      }
    };
  }, []);

  // Trim single trailing newline appended by markdown fenced blocks
  const normalizedCode = code.endsWith('\n') ? code.slice(0, -1) : code;
  const safeLang = /^[A-Za-z0-9_+-]+$/.test(lang) ? lang : stripCjkInMono(lang || 'text') || 'text';
  const resolvedLang = resolveOpsShikiLang(lang);

  const [highlighted, setHighlighted] = useState<HighlightedTokenSnapshot | null>(() => {
    const syncTokens = tryHighlightOpsCodeSync(normalizedCode, lang, !isStreaming);
    return syncTokens ? { code: normalizedCode, lang, tokens: syncTokens } : null;
  });

  useEffect(() => {
    if (!resolvedLang || !normalizedCode) {
      setHighlighted(null);
      return;
    }

    let cancelled = false;
    const cacheResult = !isStreaming;

    const executeHighlight = () => {
      if (cancelled) return;
      const syncTokens = tryHighlightOpsCodeSync(normalizedCode, lang, cacheResult);
      if (syncTokens) {
        lastHighlightAtRef.current = Date.now();
        setHighlighted((prev) =>
          prev && prev.code === normalizedCode && prev.lang === lang && prev.tokens === syncTokens
            ? prev
            : { code: normalizedCode, lang, tokens: syncTokens },
        );
        return;
      }

      void loadOpsHighlighter().then((tokenizer) => {
        if (cancelled || !tokenizer) return;
        const toks = runCodeToTokens(tokenizer, normalizedCode, resolvedLang, cacheResult);
        if (!cancelled && toks) {
          lastHighlightAtRef.current = Date.now();
          setHighlighted({ code: normalizedCode, lang, tokens: toks });
        }
      });
    };

    if (throttleTimerRef.current !== null) {
      clearTimeout(throttleTimerRef.current);
      throttleTimerRef.current = null;
    }

    if (!isStreaming) {
      executeHighlight();
    } else {
      const now = Date.now();
      const elapsed = now - lastHighlightAtRef.current;
      if (lastHighlightAtRef.current === 0 || elapsed >= STREAM_HIGHLIGHT_THROTTLE_MS) {
        lastHighlightAtRef.current = now;
        executeHighlight();
      } else {
        throttleTimerRef.current = setTimeout(() => {
          throttleTimerRef.current = null;
          lastHighlightAtRef.current = Date.now();
          executeHighlight();
        }, STREAM_HIGHLIGHT_THROTTLE_MS - elapsed);
      }
    }

    return () => {
      cancelled = true;
      if (throttleTimerRef.current !== null) {
        clearTimeout(throttleTimerRef.current);
        throttleTimerRef.current = null;
      }
    };
  }, [normalizedCode, lang, resolvedLang, isStreaming]);

  const handleCopy = () => {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(normalizedCode).catch(() => {});
    }
    setCopied(true);
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
    }
    timerRef.current = setTimeout(() => {
      setCopied(false);
      timerRef.current = null;
    }, 1500);
  };

  const hasExactTokens = Boolean(
    highlighted && highlighted.code === normalizedCode && highlighted.lang === lang,
  );
  const hasStreamingPrefixTokens = Boolean(
    !hasExactTokens &&
      isStreaming &&
      highlighted &&
      highlighted.lang === lang &&
      normalizedCode.startsWith(highlighted.code),
  );
  const activeTokens = hasExactTokens || hasStreamingPrefixTokens ? highlighted!.tokens : null;
  const streamingTail = hasStreamingPrefixTokens
    ? normalizedCode.slice(highlighted!.code.length)
    : '';

  const renderedBody = activeTokens ? (
    <>
      {activeTokens.map((line, lineIdx) => (
        <span key={lineIdx} className="block">
          {line.length === 0 ? (
            '\n'
          ) : (
            line.map((tok, tokIdx) => (
              <span
                key={tokIdx}
                style={tok.color ? { color: tok.color } : undefined}
              >
                {tok.content}
              </span>
            ))
          )}
        </span>
      ))}
      {streamingTail ? <span className="whitespace-pre-wrap">{streamingTail}</span> : null}
    </>
  ) : (
    normalizedCode
  );

  return (
    <CodeBlock
      data-testid="agent-md-code-block"
      data-language={safeLang}
      data-highlighted={activeTokens ? 'ops' : 'plain'}
    >
      <CodeBlockGroup>
        <span className="mono truncate text-[10.5px] text-[var(--rh-term-fg)]/75">
          {safeLang}
        </span>
        <Button
          size="xs"
          variant="ghost"
          data-testid="agent-md-code-copy-btn"
          aria-label={copied ? t('core.agent.code.copied') : t('core.agent.code.copy')}
          onClick={handleCopy}
          className="h-5 shrink-0 gap-1 px-1.5 text-[10.5px] text-[var(--rh-term-fg)]/80 hover:bg-white/10 hover:text-[var(--rh-term-fg)]"
        >
          {copied ? (
            <CheckIcon className="h-3 w-3 text-[#4ade80]" aria-hidden="true" />
          ) : (
            <CopyIcon className="h-3 w-3" aria-hidden="true" />
          )}
          <span>{copied ? t('core.agent.code.copied') : t('core.agent.action.copy')}</span>
        </Button>
      </CodeBlockGroup>
      <CodeBlockCode code={normalizedCode} language={safeLang}>
        {renderedBody}
      </CodeBlockCode>
    </CodeBlock>
  );
});

const ScrollableMarkdownTable = memo(function ScrollableMarkdownTable({
  children,
  locale,
}: {
  children?: React.ReactNode;
  locale: string;
}): React.ReactElement {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const [canScrollRight, setCanScrollRight] = useState(false);
  const [canScrollLeft, setCanScrollLeft] = useState(false);

  const updateScrollCue = useCallback(() => {
    const el = wrapRef.current;
    if (!el) return;
    const maxScroll = el.scrollWidth - el.clientWidth;
    setCanScrollLeft(el.scrollLeft > 2);
    setCanScrollRight(maxScroll > 2 && el.scrollLeft < maxScroll - 2);
  }, []);

  useEffect(() => {
    updateScrollCue();
    const el = wrapRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => updateScrollCue());
    ro.observe(el);
    return () => ro.disconnect();
  }, [children, updateScrollCue]);

  return (
    <div
      className="relative min-w-0 max-w-full overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
      data-testid="agent-md-table-container"
    >
      <div
        ref={wrapRef}
        onScroll={updateScrollCue}
        className="min-w-0 max-w-full overflow-x-auto [scrollbar-width:thin]"
      >
        <table className="w-full border-collapse text-left text-[11.5px]">{children}</table>
      </div>
      {canScrollLeft && (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-y-0 left-0 w-4 bg-gradient-to-r from-[var(--rh-bg-surface)] to-transparent"
        />
      )}
      {canScrollRight && (
        <>
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 right-0 w-6 bg-gradient-to-l from-[var(--rh-bg-surface)] to-transparent"
          />
          <div
            data-testid="agent-md-table-scroll-hint"
            className="border-t border-[var(--rh-border-subtle)]/70 bg-[var(--rh-bg-subtle)]/80 px-2 py-0.5 text-right text-[10px] text-[var(--rh-text-muted)]"
          >
            {translate(locale, 'core.agent.markdown.scrollTableHint')}
          </div>
        </>
      )}
    </div>
  );
});

interface ParsedFenceLine {
  char: '`' | '~';
  indent: number;
  count: number;
  lang: string; // empty string => bare closing fence (or untagged opening fence)
}

function parseFenceLine(rawLine: string): ParsedFenceLine | null {
  const line = rawLine.endsWith('\r') ? rawLine.slice(0, -1) : rawLine;
  let indent = 0;
  while (indent < line.length && indent < 4 && line.charCodeAt(indent) === 32) {
    indent += 1;
  }
  if (indent > 3 || indent >= line.length) return null;

  const ch = line[indent];
  if (ch !== '`' && ch !== '~') return null;

  let count = 0;
  while (indent + count < line.length && line[indent + count] === ch) {
    count += 1;
  }
  if (count < 3) return null;

  const rest = line.slice(indent + count).trim();
  // CommonMark: backtick fence info strings cannot contain backticks
  if (ch === '`' && rest.includes('`')) return null;

  if (!rest) {
    return { char: ch, indent, count, lang: '' };
  }

  let tokEnd = 0;
  while (tokEnd < rest.length && rest.charCodeAt(tokEnd) > 32) {
    tokEnd += 1;
  }
  return {
    char: ch,
    indent,
    count,
    lang: rest.slice(0, tokEnd).toLowerCase(),
  };
}

function promoteFenceLine(rawLine: string, indent: number, oldCount: number, newCount: number): string {
  return `${rawLine.slice(0, indent)}${'`'.repeat(newCount)}${rawLine.slice(indent + oldCount)}`;
}

/**
 * Single-pass O(N) normalizer for LLM-emitted nested ` ```markdown ` / ` ```md ` code fences.
 * When an outer backtick `markdown`/`md` block of length N contains inner language-tagged backtick
 * fences (e.g., ` ```bash `, ` ```json `) of length <= N, promotes ONLY that outer block's opening
 * and matching closing fences to `maxInnerTicks + 1` backticks so CommonMark parses the block intact.
 * Non-nested and already-valid blocks are returned byte-for-byte unchanged.
 */
export function normalizeNestedMarkdownFences(text: string): string {
  if (!text || !text.includes('```')) return text;

  const lines = text.split('\n');
  let changed = false;

  type InnerFence = {
    count: number;
    isMarkdown: boolean;
  };

  type ScanState =
    | { mode: 'normal' }
    | { mode: 'other'; char: '`' | '~'; count: number }
    | {
        mode: 'md';
        startIdx: number;
        startIndent: number;
        outerTicks: number;
        innerStack: InnerFence[];
        maxInnerTicks: number;
        hadNested: boolean;
      };

  let state: ScanState = { mode: 'normal' };

  for (let i = 0; i < lines.length; i += 1) {
    const parsed = parseFenceLine(lines[i]);
    if (!parsed) continue;

    if (state.mode === 'normal') {
      if (parsed.char === '`' && (parsed.lang === 'markdown' || parsed.lang === 'md')) {
        state = {
          mode: 'md',
          startIdx: i,
          startIndent: parsed.indent,
          outerTicks: parsed.count,
          innerStack: [],
          maxInnerTicks: 0,
          hadNested: false,
        };
      } else {
        state = { mode: 'other', char: parsed.char, count: parsed.count };
      }
      continue;
    }

    if (state.mode === 'other') {
      if (parsed.char === state.char && parsed.lang === '' && parsed.count >= state.count) {
        state = { mode: 'normal' };
      }
      continue;
    }

    // Inside backtick markdown/md outer block
    if (parsed.char !== '`') continue;

    if (parsed.lang !== '') {
      // Only push a nested fence when at markdown root or inside an inner markdown/md fence;
      // non-markdown inner blocks (e.g., bash heredoc containing ```json) cannot open nested fences.
      const top = state.innerStack[state.innerStack.length - 1];
      if (!top || top.isMarkdown) {
        state.innerStack.push({
          count: parsed.count,
          isMarkdown: parsed.lang === 'markdown' || parsed.lang === 'md',
        });
        state.hadNested = true;
        if (parsed.count > state.maxInnerTicks) {
          state.maxInnerTicks = parsed.count;
        }
      }
      continue;
    }

    // Bare backtick closing fence line
    if (state.innerStack.length > 0) {
      // If an already-valid >=4-tick outer markdown block encounters a bare >=outerTicks closing fence
      // while all observed inner fences are strictly shorter, close the outer block cleanly without mutation.
      if (
        state.outerTicks > 3 &&
        parsed.count >= state.outerTicks &&
        state.maxInnerTicks < state.outerTicks
      ) {
        state = { mode: 'normal' };
        continue;
      }
      const top = state.innerStack[state.innerStack.length - 1];
      if (parsed.count > state.maxInnerTicks) {
        state.maxInnerTicks = parsed.count;
      }
      if (parsed.count >= top.count) {
        state.innerStack.pop();
      }
      continue;
    }

    if (parsed.count >= state.outerTicks) {
      // Closing fence of the outer markdown/md block
      if (state.hadNested && state.maxInnerTicks >= state.outerTicks) {
        const promotedTicks = state.maxInnerTicks + 1;
        lines[state.startIdx] = promoteFenceLine(
          lines[state.startIdx],
          state.startIndent,
          state.outerTicks,
          promotedTicks,
        );
        lines[i] = promoteFenceLine(lines[i], parsed.indent, parsed.count, promotedTicks);
        changed = true;
      }
      state = { mode: 'normal' };
    }
  }

  // Streaming / unclosed outer markdown block with nested fences observed so far
  if (state.mode === 'md' && state.hadNested && state.maxInnerTicks >= state.outerTicks) {
    const promotedTicks = state.maxInnerTicks + 1;
    lines[state.startIdx] = promoteFenceLine(
      lines[state.startIdx],
      state.startIndent,
      state.outerTicks,
      promotedTicks,
    );
    changed = true;
  }

  return changed ? lines.join('\n') : text;
}

type SafeMarkdownSegment =
  | { kind: 'markdown'; text: string }
  | { kind: 'details'; open: boolean; summary: string; body: string };

const DETAILS_OPEN_RE = /<details(?:\s+([^>]*))?>/i;
const DETAILS_CLOSE_RE = /<\/details\s*>/i;
const SUMMARY_BLOCK_RE = /<summary(?:\s+[^>]*)?>([\s\S]*?)<\/summary\s*>/i;

function stripHtmlTagsPlain(input: string): string {
  return input
    .replace(/<(script|style|iframe|object|svg|math|form)\b[^>]*>[\s\S]*?<\/\1>/gi, '')
    .replace(/<[^>]+>/g, '')
    .trim();
}

function parseDetailsInner(openAttrs: string, innerRaw: string): SafeMarkdownSegment {
  const isOpen = /\bopen\b/i.test(openAttrs);
  const summaryMatch = innerRaw.match(SUMMARY_BLOCK_RE);
  let summary = '';
  let body = innerRaw;
  if (summaryMatch && summaryMatch.index !== undefined) {
    summary = stripHtmlTagsPlain(summaryMatch[1] || '');
    body = `${innerRaw.slice(0, summaryMatch.index)}${innerRaw.slice(summaryMatch.index + summaryMatch[0].length)}`;
  }
  return {
    kind: 'details',
    open: isOpen,
    summary: summary || 'Details',
    body: body.trim(),
  };
}

/**
 * Fence-aware zero-dependency `<details><summary>` extractor (zero `parse5` / `rehype-raw`).
 * Preserves `<details>` verbatim inside fenced code blocks while safely rendering top-level
 * collapsible sections with all unsafe attributes (`ontoggle`, `onclick`, etc.) stripped.
 */
export function splitSafeDetailsSegments(text: string): SafeMarkdownSegment[] {
  if (!text || (!text.includes('<details') && !text.includes('<DETAILS') && !/<details\b/i.test(text))) {
    return [{ kind: 'markdown', text }];
  }

  const lines = text.split('\n');
  const segments: SafeMarkdownSegment[] = [];
  let mdBuf: string[] = [];
  let activeFence: { char: '`' | '~'; count: number } | null = null;
  let inDetails: { openAttrs: string; lines: string[]; fence: { char: '`' | '~'; count: number } | null } | null = null;

  const flushMd = () => {
    if (mdBuf.length > 0) {
      const joined = mdBuf.join('\n');
      if (joined.trim().length > 0) {
        segments.push({ kind: 'markdown', text: joined });
      }
      mdBuf = [];
    }
  };

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];

    if (inDetails) {
      const innerFence = parseFenceLine(line);
      if (innerFence) {
        if (!inDetails.fence) {
          inDetails.fence = { char: innerFence.char, count: innerFence.count };
        } else if (
          innerFence.char === inDetails.fence.char &&
          innerFence.lang === '' &&
          innerFence.count >= inDetails.fence.count
        ) {
          inDetails.fence = null;
        }
        inDetails.lines.push(line);
        continue;
      }
      if (inDetails.fence) {
        inDetails.lines.push(line);
        continue;
      }
      const closeMatch = line.match(DETAILS_CLOSE_RE);
      if (closeMatch && closeMatch.index !== undefined) {
        const beforeClose = line.slice(0, closeMatch.index);
        if (beforeClose) inDetails.lines.push(beforeClose);
        segments.push(parseDetailsInner(inDetails.openAttrs, inDetails.lines.join('\n')));
        const afterClose = line.slice(closeMatch.index + closeMatch[0].length);
        inDetails = null;
        if (afterClose.trim()) {
          mdBuf.push(afterClose);
        }
      } else {
        inDetails.lines.push(line);
      }
      continue;
    }

    const fence = parseFenceLine(line);
    if (fence) {
      if (!activeFence) {
        activeFence = { char: fence.char, count: fence.count };
      } else if (fence.char === activeFence.char && fence.lang === '' && fence.count >= activeFence.count) {
        activeFence = null;
      }
      mdBuf.push(line);
      continue;
    }

    if (activeFence) {
      mdBuf.push(line);
      continue;
    }

    const openMatch = line.match(DETAILS_OPEN_RE);
    if (openMatch && openMatch.index !== undefined) {
      const beforeOpen = line.slice(0, openMatch.index);
      if (beforeOpen.trim()) mdBuf.push(beforeOpen);
      flushMd();

      const openAttrs = openMatch[1] || '';
      const afterOpen = line.slice(openMatch.index + openMatch[0].length);
      const closeMatch = afterOpen.match(DETAILS_CLOSE_RE);
      if (closeMatch && closeMatch.index !== undefined) {
        const inner = afterOpen.slice(0, closeMatch.index);
        segments.push(parseDetailsInner(openAttrs, inner));
        const afterClose = afterOpen.slice(closeMatch.index + closeMatch[0].length);
        if (afterClose.trim()) mdBuf.push(afterClose);
      } else {
        inDetails = { openAttrs, lines: afterOpen ? [afterOpen] : [], fence: null };
      }
      continue;
    }

    mdBuf.push(line);
  }

  if (inDetails) {
    segments.push(parseDetailsInner(inDetails.openAttrs, inDetails.lines.join('\n')));
  }
  flushMd();

  return segments.length > 0 ? segments : [{ kind: 'markdown', text }];
}

const DANGEROUS_BLOCK_TAG_RE = /^<(script|style|iframe|object|svg|math|form|img|input)\b/i;
const SAFE_TEXT_WRAPPER_BLOCK_RE = /^<(pre|p|div|blockquote|span|b|strong|i|em|a)\b[^>]*>([\s\S]*)<\/\1\s*>$/i;
const KBD_OPEN_RE = /^<kbd(?:\s+[^>]*)?>$/i;
const KBD_CLOSE_RE = /^<\/kbd\s*>$/i;
const BR_TAG_RE = /^<br\s*\/?>$/i;
const INLINE_DROP_PAIR_OPEN_RE = /^<(script|style|iframe|object|svg|math|form)\b[^>]*>$/i;
const HTML_ENTITY_RE = /&(?:#x([0-9a-fA-F]+)|#(\d+)|(amp|lt|gt|quot|apos|nbsp));/g;

function safeFromCodePoint(cp: number): string {
  if (!Number.isFinite(cp) || cp <= 0 || cp > 0x10ffff || (cp >= 0xd800 && cp <= 0xdfff)) {
    return '\uFFFD';
  }
  return String.fromCodePoint(cp);
}

function decodeHtmlEntities(input: string): string {
  if (!input.includes('&')) return input;
  return input.replace(HTML_ENTITY_RE, (match, hex?: string, dec?: string, named?: string) => {
    if (hex) {
      return safeFromCodePoint(Number.parseInt(hex, 16));
    }
    if (dec) {
      return safeFromCodePoint(Number.parseInt(dec, 10));
    }
    switch (named) {
      case 'amp':
        return '&';
      case 'lt':
        return '<';
      case 'gt':
        return '>';
      case 'quot':
        return '"';
      case 'apos':
        return "'";
      case 'nbsp':
        return '\u00a0';
      default:
        return match;
    }
  });
}

/**
 * Lightweight streaming completer for incomplete Markdown tokens at EOF
 * (replaces `remend` with zero external deps): leaves fenced code blocks intact
 * (handled natively by `marked`) and closes dangling links, images, inline code,
 * bold, and strikethrough spans so streaming output never flickers raw syntax.
 */
export function completeStreamingMarkdown(text: string): string {
  if (!text) return text;
  // Determine whether EOF is inside an open fenced code block and locate tail after last fence
  const lines = text.split('\n');
  let activeFence: { char: '`' | '~'; count: number } | null = null;
  let lastFenceEndLine = -1;
  for (let i = 0; i < lines.length; i += 1) {
    const parsed = parseFenceLine(lines[i]);
    if (!parsed) continue;
    if (!activeFence) {
      activeFence = { char: parsed.char, count: parsed.count };
    } else if (
      parsed.char === activeFence.char &&
      parsed.lang === '' &&
      parsed.count >= activeFence.count
    ) {
      activeFence = null;
      lastFenceEndLine = i;
    }
  }
  if (activeFence) return text;

  const prefix = lastFenceEndLine >= 0 ? `${lines.slice(0, lastFenceEndLine + 1).join('\n')}\n` : '';
  let tail = lastFenceEndLine >= 0 ? lines.slice(lastFenceEndLine + 1).join('\n') : text;
  if (!tail) return text;

  // Complete dangling inline link or image: `[label](partial-url` or `![alt](partial-url`
  const incompleteLinkRe = /(!?\[[^\]\n]+\])\(([^)\n]*)$/;
  if (incompleteLinkRe.test(tail)) {
    tail = tail.replace(incompleteLinkRe, '$1(streamdown:incomplete-link)');
  }

  // Close odd unescaped single backtick inline code on the final line
  const lastNl = tail.lastIndexOf('\n');
  const finalLine = lastNl >= 0 ? tail.slice(lastNl + 1) : tail;
  let backtickCount = 0;
  for (let i = 0; i < finalLine.length; i += 1) {
    if (finalLine[i] === '\\') {
      i += 1;
      continue;
    }
    if (finalLine[i] === '`') backtickCount += 1;
  }
  if (backtickCount % 2 === 1) {
    tail += '`';
  }

  // Close dangling `**` or `~~` on the final line (outside inline code spans)
  const strippedFinal = (lastNl >= 0 ? tail.slice(lastNl + 1) : tail).replace(/`[^`]*`/g, '');
  const boldMatches = strippedFinal.match(/\*\*/g);
  if (boldMatches && boldMatches.length % 2 === 1 && !/\*\*\s*$/.test(strippedFinal)) {
    tail += '**';
  }
  const delMatches = strippedFinal.match(/~~/g);
  if (delMatches && delMatches.length % 2 === 1 && !/~~\s*$/.test(strippedFinal)) {
    tail += '~~';
  }

  return prefix + tail;
}

const MARKED_LEX_OPTIONS = { gfm: true, breaks: false } as const;

function renderTaskCheckbox(checked: boolean, key: string): React.ReactElement {
  return (
    <span
      key={key}
      role="checkbox"
      aria-checked={checked}
      aria-disabled="true"
      data-testid="agent-md-task-checkbox"
      data-checked={checked ? 'true' : 'false'}
      className={`mr-1.5 inline-flex h-3.5 w-3.5 shrink-0 translate-y-[2px] items-center justify-center rounded-[3px] border align-baseline ${
        checked
          ? 'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-[var(--rh-text-on-primary)]'
          : 'border-[var(--rh-border-strong)] bg-[var(--rh-bg-input)] text-transparent'
      }`}
    >
      {checked && <CheckIcon className="h-2.5 w-2.5 stroke-[3]" aria-hidden="true" />}
    </span>
  );
}

function renderInlineCode(codeText: string, key: string): React.ReactElement {
  if (hasCjk(codeText)) {
    return (
      <span
        key={key}
        className="rounded bg-[var(--rh-bg-muted)] px-1 py-0.5 text-[11.5px] text-[var(--rh-text-primary)]"
        style={{ fontFamily: 'var(--rh-font-sans)' }}
      >
        {codeText}
      </span>
    );
  }
  return (
    <code
      key={key}
      className="mono rounded bg-[var(--rh-bg-muted)] px-1 py-0.5 text-[11.5px] text-[var(--rh-text-primary)]"
    >
      {codeText}
    </code>
  );
}

function renderKbd(children: React.ReactNode, key: string): React.ReactElement {
  const kbdText = extractNodeText(children);
  if (hasCjk(kbdText)) {
    return (
      <span
        key={key}
        className="inline-block rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-1 py-0.5 text-[11px] font-medium text-[var(--rh-text-primary)]"
        style={{ fontFamily: 'var(--rh-font-sans)' }}
      >
        {children}
      </span>
    );
  }
  return (
    <kbd
      key={key}
      className="mono inline-block rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-1 py-0.5 text-[11px] font-medium text-[var(--rh-text-primary)]"
    >
      {children}
    </kbd>
  );
}

function renderInlineTokens(
  tokens: Token[] | undefined,
  keyPrefix: string,
  locale: string,
): React.ReactNode[] {
  if (!tokens || tokens.length === 0) return [];
  const out: React.ReactNode[] = [];

  for (let i = 0; i < tokens.length; i += 1) {
    const tok = tokens[i];
    const key = `${keyPrefix}-${i}`;

    switch (tok.type) {
      case 'text': {
        const textTok = tok as Tokens.Text;
        if (textTok.tokens && textTok.tokens.length > 0) {
          out.push(...renderInlineTokens(textTok.tokens, key, locale));
        } else {
          out.push(decodeHtmlEntities(textTok.text));
        }
        break;
      }
      case 'escape': {
        const escTok = tok as Tokens.Escape;
        out.push(decodeHtmlEntities(escTok.text));
        break;
      }
      case 'strong': {
        const strongTok = tok as Tokens.Strong;
        out.push(
          <strong key={key} className="font-semibold text-[var(--rh-text-primary)]">
            {renderInlineTokens(strongTok.tokens, key, locale)}
          </strong>,
        );
        break;
      }
      case 'em': {
        const emTok = tok as Tokens.Em;
        out.push(
          <em key={key} className="italic">
            {renderInlineTokens(emTok.tokens, key, locale)}
          </em>,
        );
        break;
      }
      case 'del': {
        const delTok = tok as Tokens.Del;
        out.push(
          <del key={key} className="line-through text-[var(--rh-text-muted)]">
            {renderInlineTokens(delTok.tokens, key, locale)}
          </del>,
        );
        break;
      }
      case 'codespan': {
        const codeTok = tok as Tokens.Codespan;
        out.push(renderInlineCode(codeTok.text, key));
        break;
      }
      case 'br': {
        out.push(<br key={key} />);
        break;
      }
      case 'checkbox': {
        const cbTok = tok as Tokens.Checkbox;
        out.push(renderTaskCheckbox(Boolean(cbTok.checked), key));
        break;
      }
      case 'link': {
        const linkTok = tok as Tokens.Link;
        const safeHref = sanitizeMarkdownUrl(linkTok.href);
        const children =
          linkTok.tokens && linkTok.tokens.length > 0
            ? renderInlineTokens(linkTok.tokens, key, locale)
            : decodeHtmlEntities(linkTok.text);
        if (!safeHref) {
          out.push(
            <span
              key={key}
              data-testid="agent-md-unsafe-link"
              className="text-[var(--rh-text-muted)] underline decoration-dotted underline-offset-2"
            >
              {children}
            </span>,
          );
          break;
        }
        const isHash = safeHref.startsWith('#');
        const isHttp = /^https?:\/\//i.test(safeHref);
        out.push(
          <a
            key={key}
            href={safeHref}
            target={isHash ? undefined : '_blank'}
            rel={isHash ? undefined : 'noopener noreferrer'}
            onClick={
              isHttp
                ? (e) => {
                    e.preventDefault();
                    void openExternalURL(safeHref);
                  }
                : undefined
            }
            className="break-all font-medium text-[var(--rh-brand-text)] underline underline-offset-2 transition-opacity hover:opacity-85"
          >
            {children}
          </a>,
        );
        break;
      }
      case 'image': {
        const imgTok = tok as Tokens.Image;
        const label = decodeHtmlEntities(imgTok.text || '').trim();
        if (label) {
          out.push(
            <span
              key={key}
              className="inline-block rounded bg-[var(--rh-bg-muted)] px-1.5 py-0.5 text-[11px] text-[var(--rh-text-secondary)]"
            >
              [{label}]
            </span>,
          );
        }
        break;
      }
      case 'html': {
        const htmlTok = tok as Tokens.HTML | Tokens.Tag;
        const raw = (htmlTok.raw || htmlTok.text || '').trim();
        if (!raw) break;
        if (KBD_OPEN_RE.test(raw)) {
          let closeIdx = -1;
          for (let j = i + 1; j < tokens.length; j += 1) {
            if (
              tokens[j].type === 'html' &&
              KBD_CLOSE_RE.test(((tokens[j] as Tokens.HTML).raw || '').trim())
            ) {
              closeIdx = j;
              break;
            }
          }
          if (closeIdx > i) {
            const inner = renderInlineTokens(tokens.slice(i + 1, closeIdx), key, locale);
            out.push(renderKbd(inner, key));
            i = closeIdx;
            break;
          }
        }
        if (BR_TAG_RE.test(raw)) {
          out.push(<br key={key} />);
          break;
        }
        const dangerPair = raw.match(INLINE_DROP_PAIR_OPEN_RE);
        if (dangerPair) {
          const tagName = dangerPair[1].toLowerCase();
          const closeRe = new RegExp(`^</${tagName}\\s*>$`, 'i');
          for (let j = i + 1; j < tokens.length; j += 1) {
            if (
              tokens[j].type === 'html' &&
              closeRe.test(((tokens[j] as Tokens.HTML).raw || '').trim())
            ) {
              i = j;
              break;
            }
          }
          break;
        }
        // Drop all other raw inline HTML tags (zero dangerouslySetInnerHTML, zero on* handlers)
        break;
      }
      default: {
        if ('tokens' in tok && Array.isArray(tok.tokens)) {
          out.push(...renderInlineTokens(tok.tokens, key, locale));
        } else if ('text' in tok && typeof tok.text === 'string') {
          out.push(decodeHtmlEntities(tok.text));
        }
        break;
      }
    }
  }

  return out;
}

function listItemHasCheckboxToken(tokens: Token[]): boolean {
  for (const tok of tokens) {
    if (tok.type === 'checkbox') return true;
    if (
      (tok.type === 'paragraph' || tok.type === 'text') &&
      'tokens' in tok &&
      Array.isArray(tok.tokens) &&
      tok.tokens.some((child) => child.type === 'checkbox')
    ) {
      return true;
    }
  }
  return false;
}

function renderBlockTokens(
  tokens: Token[],
  keyPrefix: string,
  locale: string,
): React.ReactNode[] {
  const out: React.ReactNode[] = [];

  for (let i = 0; i < tokens.length; i += 1) {
    const tok = tokens[i];
    const key = `${keyPrefix}-${i}`;

    switch (tok.type) {
      case 'space':
      case 'def':
        break;
      case 'heading': {
        const hTok = tok as Tokens.Heading;
        const children = renderInlineTokens(hTok.tokens, key, locale);
        if (hTok.depth === 1) {
          out.push(
            <h1
              key={key}
              className="m-0 text-[14px] font-semibold leading-snug tracking-tight text-[var(--rh-text-primary)]"
            >
              {children}
            </h1>,
          );
        } else if (hTok.depth === 2) {
          out.push(
            <h2
              key={key}
              className="m-0 text-[13px] font-semibold leading-snug tracking-tight text-[var(--rh-text-primary)]"
            >
              {children}
            </h2>,
          );
        } else if (hTok.depth === 3) {
          out.push(
            <h3
              key={key}
              className="m-0 text-[12.5px] font-semibold leading-snug tracking-tight text-[var(--rh-text-primary)]"
            >
              {children}
            </h3>,
          );
        } else {
          out.push(
            <h4
              key={key}
              className="m-0 text-[12px] font-semibold leading-snug text-[var(--rh-text-primary)]"
            >
              {children}
            </h4>,
          );
        }
        break;
      }
      case 'paragraph': {
        const pTok = tok as Tokens.Paragraph;
        const children = renderInlineTokens(pTok.tokens, key, locale);
        if (children.length === 0) break;
        out.push(
          <p
            key={key}
            className="m-0 whitespace-pre-wrap break-words leading-[1.6] [overflow-wrap:anywhere]"
          >
            {children}
          </p>,
        );
        break;
      }
      case 'text': {
        const textTok = tok as Tokens.Text;
        if (textTok.tokens && textTok.tokens.length > 0) {
          out.push(...renderInlineTokens(textTok.tokens, key, locale));
        } else {
          out.push(decodeHtmlEntities(textTok.text));
        }
        break;
      }
      case 'checkbox': {
        const cbTok = tok as Tokens.Checkbox;
        out.push(renderTaskCheckbox(Boolean(cbTok.checked), key));
        break;
      }
      case 'code': {
        const codeTok = tok as Tokens.Code;
        const rawLang = (codeTok.lang || '').trim().split(/\s+/)[0] || 'text';
        out.push(
          <CopyableOpsCodeBlock key={key} lang={rawLang} code={codeTok.text} locale={locale} />,
        );
        break;
      }
      case 'blockquote': {
        const bqTok = tok as Tokens.Blockquote;
        out.push(
          <blockquote
            key={key}
            className="m-0 flex flex-col gap-1 rounded-r-[var(--rh-radius-sm)] border-l-2 border-[var(--rh-agent-border)] bg-[var(--rh-bg-subtle)]/70 py-1.5 pl-2.5 pr-2 text-[12px] text-[var(--rh-text-secondary)]"
          >
            {renderBlockTokens(bqTok.tokens, key, locale)}
          </blockquote>,
        );
        break;
      }
      case 'hr': {
        out.push(
          <hr key={key} className="my-1 border-0 border-t border-[var(--rh-border-subtle)]" />,
        );
        break;
      }
      case 'list': {
        const listTok = tok as Tokens.List;
        const isTaskList = !listTok.ordered && listTok.items.some((item) => item.task);
        const listChildren = listTok.items.map((item, itemIdx) => {
          const itemKey = `${key}-li-${itemIdx}`;
          const renderedTokens = renderBlockTokens(item.tokens, itemKey, locale);
          const needsFallbackCheckbox = item.task && !listItemHasCheckboxToken(item.tokens);
          return (
            <li
              key={itemKey}
              className={
                item.task
                  ? 'task-list-item min-w-0 list-none break-words [overflow-wrap:anywhere]'
                  : 'min-w-0 break-words [overflow-wrap:anywhere]'
              }
            >
              {needsFallbackCheckbox && renderTaskCheckbox(Boolean(item.checked), `${itemKey}-cb`)}
              {renderedTokens}
            </li>
          );
        });
        if (listTok.ordered) {
          out.push(
            <ol
              key={key}
              start={typeof listTok.start === 'number' && listTok.start !== 1 ? listTok.start : undefined}
              className="m-0 flex list-decimal flex-col gap-1 pl-4 leading-[1.6] [&_ul]:mt-1 [&_ol]:mt-1"
            >
              {listChildren}
            </ol>,
          );
        } else {
          out.push(
            <ul
              key={key}
              className={
                isTaskList
                  ? 'contains-task-list m-0 flex list-none flex-col gap-1.5 pl-0 leading-[1.6] [&_ul]:mt-1 [&_ul]:pl-5 [&_ol]:mt-1 [&_ol]:pl-5'
                  : 'm-0 flex list-disc flex-col gap-1 pl-4 leading-[1.6] [&_ul]:mt-1 [&_ul]:list-[circle] [&_ul_ul]:list-[square] [&_ol]:mt-1'
              }
            >
              {listChildren}
            </ul>,
          );
        }
        break;
      }
      case 'table': {
        const tableTok = tok as Tokens.Table;
        out.push(
          <ScrollableMarkdownTable key={key} locale={locale}>
            <thead>
              <tr className="border-t border-[var(--rh-border-subtle)] first:border-t-0">
                {tableTok.header.map((cell, cIdx) => (
                  <th
                    key={`${key}-th-${cIdx}`}
                    style={cell.align ? { textAlign: cell.align } : undefined}
                    className="whitespace-nowrap border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1 font-medium text-[var(--rh-text-secondary)]"
                  >
                    {renderInlineTokens(cell.tokens, `${key}-th-${cIdx}`, locale)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {tableTok.rows.map((row, rIdx) => (
                <tr
                  key={`${key}-tr-${rIdx}`}
                  className="border-t border-[var(--rh-border-subtle)] first:border-t-0"
                >
                  {row.map((cell, cIdx) => (
                    <td
                      key={`${key}-td-${rIdx}-${cIdx}`}
                      style={cell.align ? { textAlign: cell.align } : undefined}
                      className="px-2 py-1 align-top text-[var(--rh-text-primary)]"
                    >
                      {renderInlineTokens(cell.tokens, `${key}-td-${rIdx}-${cIdx}`, locale)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </ScrollableMarkdownTable>,
        );
        break;
      }
      case 'html': {
        const htmlTok = tok as Tokens.HTML;
        const raw = (htmlTok.raw || htmlTok.text || '').trim();
        if (!raw || DANGEROUS_BLOCK_TAG_RE.test(raw) || BR_TAG_RE.test(raw)) {
          break;
        }
        const wrapperMatch = raw.match(SAFE_TEXT_WRAPPER_BLOCK_RE);
        const textVal = decodeHtmlEntities(
          stripHtmlTagsPlain(wrapperMatch ? wrapperMatch[2] || '' : raw),
        );
        if (textVal) {
          out.push(
            <p
              key={key}
              className="m-0 whitespace-pre-wrap break-words leading-[1.6] [overflow-wrap:anywhere]"
            >
              {textVal}
            </p>,
          );
        }
        break;
      }
      default: {
        if ('tokens' in tok && Array.isArray(tok.tokens)) {
          out.push(...renderBlockTokens(tok.tokens, key, locale));
        }
        break;
      }
    }
  }

  return out;
}

const MarkedMarkdownSegment = memo(function MarkedMarkdownSegment({
  text,
  locale,
  isStreaming,
}: {
  text: string;
  locale: string;
  isStreaming: boolean;
}): React.ReactElement {
  const tokens = useMemo(() => {
    const source = isStreaming ? completeStreamingMarkdown(text) : text;
    return Lexer.lex(source, MARKED_LEX_OPTIONS);
  }, [text, isStreaming]);

  return (
    <div className="flex min-w-0 max-w-full flex-col gap-2">
      {renderBlockTokens(tokens, 'md', locale)}
    </div>
  );
});

function MarkdownMessageImpl({
  text,
  locale,
  isStreaming = false,
}: MarkdownMessageProps): React.ReactElement {
  const normalizedText = useMemo(() => normalizeNestedMarkdownFences(text), [text]);
  const segments = useMemo(() => splitSafeDetailsSegments(normalizedText), [normalizedText]);

  return (
    <MarkdownStreamingContext.Provider value={isStreaming}>
      <div
        className="rh-streamdown flex min-w-0 max-w-full flex-col gap-2 break-words text-[12.5px] leading-[1.6] text-[var(--rh-text-primary)] [overflow-wrap:anywhere]"
        style={{ fontFamily: 'var(--rh-font-sans)' }}
        data-testid="agent-markdown-body"
        data-streaming={isStreaming ? 'true' : 'false'}
      >
        {segments.map((seg, idx) =>
          seg.kind === 'details' ? (
            <details
              key={`details-${idx}`}
              open={seg.open || undefined}
              data-testid="agent-md-details"
              className="group/details min-w-0 max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-2.5 text-[12px] open:pb-2 [&>:not(summary)]:my-1.5"
            >
              <summary
                data-testid="agent-md-summary"
                className="-mx-2.5 flex cursor-pointer list-none items-center gap-1.5 bg-[var(--rh-bg-subtle)]/80 px-2.5 py-1.5 font-medium text-[var(--rh-text-primary)] select-none transition-colors hover:bg-[var(--rh-bg-muted)]/70 group-open/details:mb-1.5 group-open/details:border-b group-open/details:border-[var(--rh-border-subtle)]/70 [&::-webkit-details-marker]:hidden"
              >
                <ChevronRightIcon
                  aria-hidden="true"
                  className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)] transition-transform duration-150 group-open/details:rotate-90 motion-reduce:transition-none"
                />
                <span className="min-w-0 flex-1 break-words [overflow-wrap:anywhere]">
                  {seg.summary}
                </span>
              </summary>
              {seg.body && (
                <MarkedMarkdownSegment
                  text={seg.body}
                  locale={locale}
                  isStreaming={isStreaming}
                />
              )}
            </details>
          ) : (
            <MarkedMarkdownSegment
              key={`md-${idx}`}
              text={seg.text}
              locale={locale}
              isStreaming={isStreaming}
            />
          ),
        )}
        {isStreaming && (
          <span
            aria-hidden="true"
            data-testid="agent-streaming-cursor"
            className="inline-flex items-center gap-1 pt-0.5"
          >
            <span className="inline-block h-3.5 w-[2.5px] rounded-full bg-[var(--rh-agent-text)] animate-pulse motion-reduce:animate-none" />
          </span>
        )}
      </div>
    </MarkdownStreamingContext.Provider>
  );
}

export const MarkdownMessage = memo(MarkdownMessageImpl);
MarkdownMessage.displayName = 'MarkdownMessage';
