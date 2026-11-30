import { createHighlighterCoreSync, type HighlighterCore, type ThemedToken } from '@shikijs/core';
import { createJavaScriptRegexEngine } from '@shikijs/engine-javascript';
import langDiff from '@shikijs/langs/diff';
import langDocker from '@shikijs/langs/docker';
import langGo from '@shikijs/langs/go';
import langIni from '@shikijs/langs/ini';
import langJson from '@shikijs/langs/json';
import langNginx from '@shikijs/langs/nginx';
import langPython from '@shikijs/langs/python';
import langBash from '@shikijs/langs/shellscript';
import langSql from '@shikijs/langs/sql';
import langToml from '@shikijs/langs/toml';
import langYaml from '@shikijs/langs/yaml';
import themeGithubDarkDefault from '@shikijs/themes/github-dark-default';
import { CheckIcon, CopyIcon } from 'lucide-react';
import type * as React from 'react';
import {
  isValidElement,
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  type Components,
  defaultRehypePlugins,
  Streamdown,
} from 'streamdown';
import { Button } from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';

export interface MarkdownMessageProps {
  text: string;
  locale: string;
  isStreaming?: boolean;
}

const SHIKI_THEME_NAME = 'github-dark-default';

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
};

let cachedOpsHighlighter: HighlighterCore | null = null;
let highlighterInitFailed = false;

function getOpsHighlighter(): HighlighterCore | null {
  if (cachedOpsHighlighter) return cachedOpsHighlighter;
  if (highlighterInitFailed) return null;
  try {
    cachedOpsHighlighter = createHighlighterCoreSync({
      themes: [themeGithubDarkDefault],
      langs: [
        langBash,
        langJson,
        langYaml,
        langToml,
        langIni,
        langNginx,
        langGo,
        langPython,
        langSql,
        langDocker,
        langDiff,
      ],
      engine: createJavaScriptRegexEngine({ forgiving: true }),
    });
    return cachedOpsHighlighter;
  } catch {
    highlighterInitFailed = true;
    return null;
  }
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

function highlightOpsCode(code: string, rawLang: string): ThemedToken[][] | null {
  const lang = resolveOpsShikiLang(rawLang);
  if (!lang || !code) return null;
  const cacheKey = `${lang}\0${code}`;
  const cached = shikiTokenCache.get(cacheKey);
  if (cached) {
    // Refresh LRU position
    shikiTokenCache.delete(cacheKey);
    shikiTokenCache.set(cacheKey, cached);
    return cached;
  }
  const hl = getOpsHighlighter();
  if (!hl) return null;
  try {
    const result = hl.codeToTokens(code, {
      lang,
      theme: SHIKI_THEME_NAME,
    });
    if (shikiTokenCache.size >= SHIKI_CACHE_LIMIT) {
      const oldestKey = shikiTokenCache.keys().next().value;
      if (oldestKey !== undefined) {
        shikiTokenCache.delete(oldestKey);
      }
    }
    shikiTokenCache.set(cacheKey, result.tokens);
    return result.tokens;
  } catch {
    return null;
  }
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

const CopyableShikiCodeBlock = memo(function CopyableShikiCodeBlock({
  lang,
  code,
  locale,
}: {
  lang: string;
  code: string;
  locale: string;
}): React.ReactElement {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const t = (k: string) => translate(locale, k);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
      }
    };
  }, []);

  // Trim single trailing newline appended by markdown fenced blocks
  const normalizedCode = code.endsWith('\n') ? code.slice(0, -1) : code;
  const safeLang = /^[A-Za-z0-9_+-]+$/.test(lang) ? lang : stripCjkInMono(lang || 'text') || 'text';
  const containsCjk = hasCjk(normalizedCode);

  const tokens = useMemo(
    () => highlightOpsCode(normalizedCode, lang),
    [normalizedCode, lang],
  );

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

  const renderedBody = tokens ? (
    tokens.map((line, lineIdx) => (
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
    ))
  ) : (
    normalizedCode
  );

  return (
    <div
      className="min-w-0 max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] text-[var(--rh-term-fg)]"
      data-testid="agent-md-code-block"
      data-language={safeLang}
      data-highlighted={tokens ? 'shiki' : 'plain'}
    >
      <div className="flex items-center justify-between gap-2 border-b border-white/10 bg-white/[0.04] px-2.5 py-1">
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
      </div>
      {containsCjk ? (
        // Strict ASCII-only monospace invariant: keep Shiki token colors in sans-serif container when CJK is present
        <div
          className="overflow-x-auto whitespace-pre-wrap break-words px-3 py-2 text-[11.5px] leading-[1.55] [scrollbar-width:thin]"
          style={{ fontFamily: 'var(--rh-font-sans)' }}
        >
          {renderedBody}
        </div>
      ) : (
        <pre
          className="mono m-0 overflow-x-auto whitespace-pre-wrap break-words px-3 py-2 text-[11.5px] leading-[1.55] [scrollbar-width:thin]"
          style={{
            background: 'transparent',
            border: 'none',
            borderRadius: 0,
            fontFamily: 'var(--rh-font-mono)',
          }}
        >
          <code
            className="mono block bg-transparent p-0 text-inherit"
            style={{ fontFamily: 'var(--rh-font-mono)' }}
          >
            {renderedBody}
          </code>
        </pre>
      )}
    </div>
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

const SAFE_REHYPE_PLUGINS = [defaultRehypePlugins.sanitize];
const LINK_SAFETY_DISABLED = { enabled: false } as const;

function MarkdownMessageImpl({
  text,
  locale,
  isStreaming = false,
}: MarkdownMessageProps): React.ReactElement {
  const components = useMemo<Components>(
    () => ({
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
      ul: ({ children }) => (
        <ul className="m-0 flex list-disc flex-col gap-1 pl-4 leading-[1.6]">{children}</ul>
      ),
      ol: ({ children }) => (
        <ol className="m-0 flex list-decimal flex-col gap-1 pl-4 leading-[1.6]">{children}</ol>
      ),
      li: ({ children }) => (
        <li className="min-w-0 break-words [overflow-wrap:anywhere]">{children}</li>
      ),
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
        return (
          <a
            href={safeHref}
            target={isHash ? undefined : '_blank'}
            rel={isHash ? undefined : 'noopener noreferrer'}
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
      code: ({ className, children, ...rest }) => {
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
      },
    }),
    [locale],
  );

  return (
    <div
      className="rh-streamdown flex min-w-0 max-w-full flex-col gap-2 break-words text-[12.5px] leading-[1.6] text-[var(--rh-text-primary)] [overflow-wrap:anywhere]"
      style={{ fontFamily: 'var(--rh-font-sans)' }}
      data-testid="agent-markdown-body"
      data-streaming={isStreaming ? 'true' : 'false'}
    >
      <Streamdown
        mode="streaming"
        parseIncompleteMarkdown={true}
        isAnimating={false}
        controls={false}
        linkSafety={LINK_SAFETY_DISABLED}
        rehypePlugins={SAFE_REHYPE_PLUGINS}
        urlTransform={sanitizeMarkdownUrl}
        components={components}
        className="flex min-w-0 max-w-full flex-col gap-2"
      >
        {text}
      </Streamdown>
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
  );
}

export const MarkdownMessage = memo(MarkdownMessageImpl);
MarkdownMessage.displayName = 'MarkdownMessage';
