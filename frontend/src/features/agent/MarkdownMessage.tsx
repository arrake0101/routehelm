import {
  createHighlighterCore,
  type HighlighterCore,
  type LanguageRegistration,
  type ThemedToken,
} from '@shikijs/core';
import { createJavaScriptRegexEngine } from '@shikijs/engine-javascript';
import langDiff from '@shikijs/langs/diff';
import langDocker from '@shikijs/langs/docker';
import langIni from '@shikijs/langs/ini';
import langJson from '@shikijs/langs/json';
import langBash from '@shikijs/langs/shellscript';
import langToml from '@shikijs/langs/toml';
import langYaml from '@shikijs/langs/yaml';
import themeGithubDarkDefault from '@shikijs/themes/github-dark-default';
import { CheckIcon, ChevronRightIcon, CopyIcon } from 'lucide-react';
import type * as React from 'react';
import {
  cloneElement,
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
import {
  type Components,
  defaultRehypePlugins,
  defaultRemarkPlugins,
  Streamdown,
} from 'streamdown';
import { Button, CodeBlock, CodeBlockCode, CodeBlockGroup } from '@/components/ui';
import { openExternalURL } from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';

export interface MarkdownMessageProps {
  text: string;
  locale: string;
  isStreaming?: boolean;
}

const SHIKI_THEME_NAME = 'github-dark-default';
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

type LazyLangModule = { default: LanguageRegistration | LanguageRegistration[] };
type LazyLangLoader = () => Promise<LazyLangModule>;

const LAZY_LANG_LOADERS: Record<string, LazyLangLoader> = {
  nginx: () => import('@shikijs/langs/nginx') as Promise<LazyLangModule>,
  go: () => import('@shikijs/langs/go') as Promise<LazyLangModule>,
  python: () => import('@shikijs/langs/python') as Promise<LazyLangModule>,
  sql: () => import('@shikijs/langs/sql') as Promise<LazyLangModule>,
  markdown: () => import('@shikijs/langs/markdown') as Promise<LazyLangModule>,
  javascript: () => import('@shikijs/langs/javascript') as Promise<LazyLangModule>,
  typescript: () => import('@shikijs/langs/typescript') as Promise<LazyLangModule>,
};

const ALIAS_TO_LAZY_BUNDLE: Record<string, string> = {
  nginx: 'nginx',
  go: 'go',
  python: 'python',
  py: 'python',
  sql: 'sql',
  markdown: 'markdown',
  md: 'markdown',
  javascript: 'javascript',
  js: 'javascript',
  mjs: 'javascript',
  cjs: 'javascript',
  typescript: 'typescript',
  ts: 'typescript',
  mts: 'typescript',
  cts: 'typescript',
};

let cachedOpsHighlighter: HighlighterCore | null = null;
let highlighterInitPromise: Promise<HighlighterCore | null> | null = null;
let highlighterInitFailed = false;
const loadedLazyBundles = new Set<string>();
const pendingLazyBundleLoads = new Map<string, Promise<boolean>>();

function getOrCreateOpsHighlighter(): Promise<HighlighterCore | null> {
  if (cachedOpsHighlighter) return Promise.resolve(cachedOpsHighlighter);
  if (highlighterInitFailed) return Promise.resolve(null);
  if (!highlighterInitPromise) {
    highlighterInitPromise = createHighlighterCore({
      themes: [themeGithubDarkDefault],
      // Only the 7 lightweight core Ops grammars (~72 KB total, zero transitive c/lua bloat) load eagerly
      langs: [langBash, langJson, langYaml, langToml, langIni, langDocker, langDiff],
      engine: createJavaScriptRegexEngine({ forgiving: true }),
    })
      .then((hl) => {
        cachedOpsHighlighter = hl;
        return hl;
      })
      .catch(() => {
        highlighterInitFailed = true;
        highlighterInitPromise = null;
        return null;
      });
  }
  return highlighterInitPromise;
}

async function ensureOpsHighlighterForLang(lang: string): Promise<HighlighterCore | null> {
  const hl = await getOrCreateOpsHighlighter();
  if (!hl) return null;
  const lazyBundle = ALIAS_TO_LAZY_BUNDLE[lang];
  if (!lazyBundle || loadedLazyBundles.has(lazyBundle)) {
    return hl;
  }
  const loader = LAZY_LANG_LOADERS[lazyBundle];
  if (!loader) return hl;
  let loadPromise = pendingLazyBundleLoads.get(lazyBundle);
  if (!loadPromise) {
    loadPromise = loader()
      .then(async (mod) => {
        const reg = mod.default;
        await hl.loadLanguage(reg);
        loadedLazyBundles.add(lazyBundle);
        return true;
      })
      .catch(() => false)
      .finally(() => {
        pendingLazyBundleLoads.delete(lazyBundle);
      });
    pendingLazyBundleLoads.set(lazyBundle, loadPromise);
  }
  const ok = await loadPromise;
  return ok ? hl : null;
}

function isLangReadySync(lang: string): boolean {
  if (!cachedOpsHighlighter) return false;
  const lazyBundle = ALIAS_TO_LAZY_BUNDLE[lang];
  return !lazyBundle || loadedLazyBundles.has(lazyBundle);
}

export function resolveOpsShikiLang(rawLang: string): string | null {
  const normalized = rawLang.trim().toLowerCase();
  if (!normalized || normalized === 'text' || normalized === 'plaintext' || normalized === 'txt') {
    return null;
  }
  return OPS_LANG_ALIASES[normalized] ?? null;
}

const SHIKI_CACHE_LIMIT = 64;
const shikiTokenCache = new Map<string, ThemedToken[][]>();

/** Exposed for Wave 27 regression tests verifying streaming prefixes never pollute the LRU cache. */
export function getShikiCacheStats(): { size: number; loadedLazyBundles: string[] } {
  return {
    size: shikiTokenCache.size,
    loadedLazyBundles: Array.from(loadedLazyBundles),
  };
}

function runCodeToTokens(
  hl: HighlighterCore,
  code: string,
  lang: string,
  cacheResult: boolean,
): ThemedToken[][] | null {
  const cacheKey = `${lang}\0${code}`;
  const cached = shikiTokenCache.get(cacheKey);
  if (cached) {
    // Refresh LRU position
    shikiTokenCache.delete(cacheKey);
    shikiTokenCache.set(cacheKey, cached);
    return cached;
  }
  try {
    const result = hl.codeToTokens(code, {
      lang,
      theme: SHIKI_THEME_NAME,
    });
    if (cacheResult) {
      if (shikiTokenCache.size >= SHIKI_CACHE_LIMIT) {
        const oldestKey = shikiTokenCache.keys().next().value;
        if (oldestKey !== undefined) {
          shikiTokenCache.delete(oldestKey);
        }
      }
      shikiTokenCache.set(cacheKey, result.tokens);
    }
    return result.tokens;
  } catch {
    return null;
  }
}

function tryHighlightOpsCodeSync(
  code: string,
  rawLang: string,
  cacheResult: boolean,
): ThemedToken[][] | null {
  const lang = resolveOpsShikiLang(rawLang);
  if (!lang || !code) return null;
  const cacheKey = `${lang}\0${code}`;
  const cached = shikiTokenCache.get(cacheKey);
  if (cached) {
    shikiTokenCache.delete(cacheKey);
    shikiTokenCache.set(cacheKey, cached);
    return cached;
  }
  if (!cachedOpsHighlighter || !isLangReadySync(lang)) return null;
  return runCodeToTokens(cachedOpsHighlighter, code, lang, cacheResult);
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
  tokens: ThemedToken[][];
}

const CopyableShikiCodeBlock = memo(function CopyableShikiCodeBlock({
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

      void ensureOpsHighlighterForLang(resolvedLang).then((hl) => {
        if (cancelled || !hl) return;
        const toks = runCodeToTokens(hl, normalizedCode, resolvedLang, cacheResult);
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
      data-highlighted={activeTokens ? 'shiki' : 'plain'}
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

interface MdastNodeLike {
  type: string;
  value?: string;
  children?: MdastNodeLike[];
  data?: Record<string, unknown>;
}

const DANGEROUS_BLOCK_TAG_RE = /^<(script|style|iframe|object|svg|math|form|img|input)\b/i;
const SAFE_TEXT_WRAPPER_BLOCK_RE = /^<(pre|p|div|blockquote|span|b|strong|i|em|a)\b[^>]*>([\s\S]*)<\/\1\s*>$/i;
const KBD_OPEN_RE = /^<kbd(?:\s+[^>]*)?>$/i;
const KBD_CLOSE_RE = /^<\/kbd\s*>$/i;
const BR_TAG_RE = /^<br\s*\/?>$/i;
const INLINE_DROP_PAIR_OPEN_RE = /^<(script|style|iframe|object|svg|math|form)\b[^>]*>$/i;
const INLINE_VOID_DROP_RE = /^<(img|input|meta|link|embed|source)\b[^>]*\/?>$/i;
const ANY_HTML_TAG_RE = /^<\/?[a-z][a-z0-9-]*(?:\s+[^>]*)?\/?>$/i;

function sanitizeMdastChildren(children: MdastNodeLike[], isBlockLevel: boolean): MdastNodeLike[] {
  const out: MdastNodeLike[] = [];
  for (let i = 0; i < children.length; i += 1) {
    const node = children[i];
    if (node.type === 'html') {
      const raw = (node.value || '').trim();
      if (!raw) continue;

      if (isBlockLevel) {
        if (DANGEROUS_BLOCK_TAG_RE.test(raw)) {
          continue;
        }
        if (BR_TAG_RE.test(raw)) {
          continue;
        }
        const wrapperMatch = raw.match(SAFE_TEXT_WRAPPER_BLOCK_RE);
        if (wrapperMatch) {
          const textVal = stripHtmlTagsPlain(wrapperMatch[2] || '');
          if (textVal) {
            out.push({
              type: 'paragraph',
              children: [{ type: 'text', value: textVal }],
            });
          }
          continue;
        }
        // Any other raw HTML block: strip tags safely; drop if nothing safe remains
        const safeFallback = stripHtmlTagsPlain(raw);
        if (safeFallback) {
          out.push({
            type: 'paragraph',
            children: [{ type: 'text', value: safeFallback }],
          });
        }
        continue;
      }

      // Inline HTML inside paragraphs/lists/cells:
      if (KBD_OPEN_RE.test(raw)) {
        let closeIdx = -1;
        for (let j = i + 1; j < children.length; j += 1) {
          if (children[j].type === 'html' && KBD_CLOSE_RE.test((children[j].value || '').trim())) {
            closeIdx = j;
            break;
          }
        }
        if (closeIdx > i) {
          const inner = sanitizeMdastChildren(children.slice(i + 1, closeIdx), false);
          out.push({
            type: 'routehelmKbd',
            data: { hName: 'kbd', hProperties: {} },
            children: inner,
          });
          i = closeIdx;
          continue;
        }
      }

      if (BR_TAG_RE.test(raw)) {
        out.push({ type: 'break' });
        continue;
      }

      const dangerPair = raw.match(INLINE_DROP_PAIR_OPEN_RE);
      if (dangerPair) {
        const tagName = dangerPair[1].toLowerCase();
        const closeRe = new RegExp(`^</${tagName}>$`, 'i');
        let closeIdx = -1;
        for (let j = i + 1; j < children.length; j += 1) {
          if (children[j].type === 'html' && closeRe.test((children[j].value || '').trim())) {
            closeIdx = j;
            break;
          }
        }
        if (closeIdx > i) {
          i = closeIdx;
        }
        continue;
      }

      if (INLINE_VOID_DROP_RE.test(raw) || ANY_HTML_TAG_RE.test(raw)) {
        // Strip raw inline HTML tags (including `<a href="javascript:...">` & `</a>`) cleanly
        continue;
      }

      continue;
    }

    if (Array.isArray(node.children)) {
      const nextIsBlock =
        node.type === 'root' || node.type === 'blockquote' || node.type === 'listItem';
      out.push({
        ...node,
        children: sanitizeMdastChildren(node.children, nextIsBlock),
      });
    } else {
      out.push(node);
    }
  }
  return out;
}

/**
 * Zero-dependency MDAST sanitizer replacing `rehype-raw` (`parse5`):
 * drops dangerous HTML tags (`script`/`iframe`/`style`/`svg`/`form`/`img`/`a`),
 * preserves safe `<kbd>` and `<br>`, and unwraps safe text blocks without any HTML parser.
 */
function remarkSafeHtmlNoParse5() {
  return (tree: MdastNodeLike) => {
    if (Array.isArray(tree.children)) {
      tree.children = sanitizeMdastChildren(tree.children, true);
    }
  };
}

const SAFE_REMARK_PLUGINS = [
  defaultRemarkPlugins.gfm,
  defaultRemarkPlugins.codeMeta,
  remarkSafeHtmlNoParse5,
];
// Wave 27: Removed `defaultRehypePlugins.raw` (`parse5`, ~165-200 KB) completely!
const SAFE_REHYPE_PLUGINS = [defaultRehypePlugins.sanitize];
const LINK_SAFETY_DISABLED = { enabled: false } as const;

function MarkdownMessageImpl({
  text,
  locale,
  isStreaming = false,
}: MarkdownMessageProps): React.ReactElement {
  const normalizedText = useMemo(() => normalizeNestedMarkdownFences(text), [text]);
  const segments = useMemo(() => splitSafeDetailsSegments(normalizedText), [normalizedText]);

  const components = useMemo<Components>(() => {
    const CodeComponent: NonNullable<Components['code']> = ({ className, children, ...rest }) => {
      const isBlock = 'data-block' in (rest as Record<string, unknown>);
      const codeText = extractNodeText(children);

      if (isBlock) {
        const langMatch = className?.match(/language-([A-Za-z0-9_+-]+)/);
        const lang = langMatch?.[1] || 'text';
        return <CopyableShikiCodeBlock lang={lang} code={codeText} locale={locale} />;
      }

      // Inline code: strict ASCII-only monospace invariant
      if (hasCjk(codeText)) {
        return (
          <span
            className="rounded bg-[var(--rh-bg-muted)] px-1 py-0.5 text-[11.5px] text-[var(--rh-text-primary)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
          >
            {children}
          </span>
        );
      }

      return (
        <code className="mono rounded bg-[var(--rh-bg-muted)] px-1 py-0.5 text-[11.5px] text-[var(--rh-text-primary)]">
          {children}
        </code>
      );
    };

    return {
      h1: ({ children }) => (
        <h1 className="m-0 text-[14px] font-semibold leading-snug tracking-tight text-[var(--rh-text-primary)]">
          {children}
        </h1>
      ),
      h2: ({ children }) => (
        <h2 className="m-0 text-[13px] font-semibold leading-snug tracking-tight text-[var(--rh-text-primary)]">
          {children}
        </h2>
      ),
      h3: ({ children }) => (
        <h3 className="m-0 text-[12.5px] font-semibold leading-snug tracking-tight text-[var(--rh-text-primary)]">
          {children}
        </h3>
      ),
      h4: ({ children }) => (
        <h4 className="m-0 text-[12px] font-semibold leading-snug text-[var(--rh-text-primary)]">
          {children}
        </h4>
      ),
      p: ({ children }) => (
        <p className="m-0 whitespace-pre-wrap break-words leading-[1.6] [overflow-wrap:anywhere]">
          {children}
        </p>
      ),
      strong: ({ children }) => (
        <strong className="font-semibold text-[var(--rh-text-primary)]">{children}</strong>
      ),
      em: ({ children }) => <em className="italic">{children}</em>,
      del: ({ children }) => (
        <del className="line-through text-[var(--rh-text-muted)]">{children}</del>
      ),
      ul: ({ className, children }) => {
        const isTaskList = Boolean(className?.includes('contains-task-list'));
        return (
          <ul
            className={
              isTaskList
                ? 'contains-task-list m-0 flex list-none flex-col gap-1.5 pl-0 leading-[1.6] [&_ul]:mt-1 [&_ul]:pl-5 [&_ol]:mt-1 [&_ol]:pl-5'
                : 'm-0 flex list-disc flex-col gap-1 pl-4 leading-[1.6] [&_ul]:mt-1 [&_ul]:list-[circle] [&_ul_ul]:list-[square] [&_ol]:mt-1'
            }
          >
            {children}
          </ul>
        );
      },
      ol: ({ children }) => (
        <ol className="m-0 flex list-decimal flex-col gap-1 pl-4 leading-[1.6] [&_ul]:mt-1 [&_ol]:mt-1">
          {children}
        </ol>
      ),
      li: ({ className, children }) => {
        const isTaskItem = Boolean(className?.includes('task-list-item'));
        return (
          <li
            className={
              isTaskItem
                ? 'task-list-item min-w-0 list-none break-words [overflow-wrap:anywhere]'
                : 'min-w-0 break-words [overflow-wrap:anywhere]'
            }
          >
            {children}
          </li>
        );
      },
      input: ({ type, checked }) => {
        if (type !== 'checkbox') return null;
        const isChecked = Boolean(checked);
        return (
          <span
            role="checkbox"
            aria-checked={isChecked}
            aria-disabled="true"
            data-testid="agent-md-task-checkbox"
            data-checked={isChecked ? 'true' : 'false'}
            className={`mr-1.5 inline-flex h-3.5 w-3.5 shrink-0 translate-y-[2px] items-center justify-center rounded-[3px] border align-baseline ${
              isChecked
                ? 'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-[var(--rh-text-on-primary)]'
                : 'border-[var(--rh-border-strong)] bg-[var(--rh-bg-input)] text-transparent'
            }`}
          >
            {isChecked && <CheckIcon className="h-2.5 w-2.5 stroke-[3]" aria-hidden="true" />}
          </span>
        );
      },
      details: ({ children, open }) => (
        <details
          open={open}
          data-testid="agent-md-details"
          className="group/details min-w-0 max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-2.5 text-[12px] open:pb-2 [&>:not(summary)]:my-1.5"
        >
          {children}
        </details>
      ),
      summary: ({ children }) => (
        <summary
          data-testid="agent-md-summary"
          className="-mx-2.5 flex cursor-pointer list-none items-center gap-1.5 bg-[var(--rh-bg-subtle)]/80 px-2.5 py-1.5 font-medium text-[var(--rh-text-primary)] select-none transition-colors hover:bg-[var(--rh-bg-muted)]/70 group-open/details:mb-1.5 group-open/details:border-b group-open/details:border-[var(--rh-border-subtle)]/70 [&::-webkit-details-marker]:hidden"
        >
          <ChevronRightIcon
            aria-hidden="true"
            className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)] transition-transform duration-150 group-open/details:rotate-90 motion-reduce:transition-none"
          />
          <span className="min-w-0 flex-1 break-words [overflow-wrap:anywhere]">{children}</span>
        </summary>
      ),
      kbd: ({ children }) => {
        const kbdText = extractNodeText(children);
        if (hasCjk(kbdText)) {
          return (
            <span
              className="inline-block rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-1 py-0.5 text-[11px] font-medium text-[var(--rh-text-primary)]"
              style={{ fontFamily: 'var(--rh-font-sans)' }}
            >
              {children}
            </span>
          );
        }
        return (
          <kbd className="mono inline-block rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-1 py-0.5 text-[11px] font-medium text-[var(--rh-text-primary)]">
            {children}
          </kbd>
        );
      },
      blockquote: ({ children }) => (
        <blockquote className="m-0 flex flex-col gap-1 rounded-r-[var(--rh-radius-sm)] border-l-2 border-[var(--rh-agent-border)] bg-[var(--rh-bg-subtle)]/70 py-1.5 pl-2.5 pr-2 text-[12px] text-[var(--rh-text-secondary)]">
          {children}
        </blockquote>
      ),
      hr: () => <hr className="my-1 border-0 border-t border-[var(--rh-border-subtle)]" />,
      a: ({ href, children }) => {
        const safeHref = sanitizeMarkdownUrl(href);
        if (!safeHref) {
          return (
            <span
              data-testid="agent-md-unsafe-link"
              className="text-[var(--rh-text-muted)] underline decoration-dotted underline-offset-2"
            >
              {children}
            </span>
          );
        }
        const isHash = safeHref.startsWith('#');
        const isHttp = /^https?:\/\//i.test(safeHref);
        return (
          <a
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
          </a>
        );
      },
      img: ({ alt }) => {
        const label = typeof alt === 'string' && alt.trim() ? alt.trim() : '';
        if (!label) return null;
        return (
          <span className="inline-block rounded bg-[var(--rh-bg-muted)] px-1.5 py-0.5 text-[11px] text-[var(--rh-text-secondary)]">
            [{label}]
          </span>
        );
      },
      table: ({ children }) => (
        <ScrollableMarkdownTable locale={locale}>{children}</ScrollableMarkdownTable>
      ),
      thead: ({ children }) => <thead>{children}</thead>,
      tbody: ({ children }) => <tbody>{children}</tbody>,
      tr: ({ children }) => (
        <tr className="border-t border-[var(--rh-border-subtle)] first:border-t-0">{children}</tr>
      ),
      th: ({ children }) => (
        <th className="whitespace-nowrap border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1 font-medium text-[var(--rh-text-secondary)]">
          {children}
        </th>
      ),
      td: ({ children }) => (
        <td className="px-2 py-1 align-top text-[var(--rh-text-primary)]">{children}</td>
      ),
      pre: ({ children }) => {
        if (
          isValidElement<Record<string, unknown>>(children) &&
          (children.type === 'code' || children.type === CodeComponent)
        ) {
          return cloneElement(children, { 'data-block': 'true' });
        }
        const rawText = extractNodeText(children);
        if (!rawText) return null;
        if (hasCjk(rawText)) {
          return (
            <div
              className="min-w-0 max-w-full overflow-x-auto whitespace-pre-wrap break-words rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] px-3 py-2 text-[11.5px] leading-[1.55] text-[var(--rh-term-fg)]"
              style={{ fontFamily: 'var(--rh-font-sans)' }}
            >
              {rawText}
            </div>
          );
        }
        return (
          <pre
            className="mono m-0 min-w-0 max-w-full overflow-x-auto whitespace-pre-wrap break-words rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] px-3 py-2 text-[11.5px] leading-[1.55] text-[var(--rh-term-fg)]"
            style={{ fontFamily: 'var(--rh-font-mono)' }}
          >
            {rawText}
          </pre>
        );
      },
      code: CodeComponent,
    };
  }, [locale]);

  const streamdownMode = isStreaming ? 'streaming' : 'static';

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
                <Streamdown
                  mode={streamdownMode}
                  parseIncompleteMarkdown={isStreaming}
                  isAnimating={false}
                  controls={false}
                  linkSafety={LINK_SAFETY_DISABLED}
                  remarkPlugins={SAFE_REMARK_PLUGINS}
                  rehypePlugins={SAFE_REHYPE_PLUGINS}
                  urlTransform={sanitizeMarkdownUrl}
                  components={components}
                  className="flex min-w-0 max-w-full flex-col gap-2"
                >
                  {seg.body}
                </Streamdown>
              )}
            </details>
          ) : (
            <Streamdown
              key={`md-${idx}`}
              mode={streamdownMode}
              parseIncompleteMarkdown={isStreaming}
              isAnimating={false}
              controls={false}
              linkSafety={LINK_SAFETY_DISABLED}
              remarkPlugins={SAFE_REMARK_PLUGINS}
              rehypePlugins={SAFE_REHYPE_PLUGINS}
              urlTransform={sanitizeMarkdownUrl}
              components={components}
              className="flex min-w-0 max-w-full flex-col gap-2"
            >
              {seg.text}
            </Streamdown>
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
