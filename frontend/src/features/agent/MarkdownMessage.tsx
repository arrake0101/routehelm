import { CheckIcon, CopyIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import { Button } from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';

export interface MarkdownMessageProps {
  text: string;
  locale: string;
}

type MdBlock =
  | { type: 'code'; lang: string; content: string }
  | { type: 'heading'; level: number; content: string }
  | { type: 'blockquote'; lines: string[] }
  | { type: 'ul'; items: string[] }
  | { type: 'ol'; items: string[] }
  | { type: 'table'; headers: string[]; rows: string[][] }
  | { type: 'paragraph'; content: string };

function parseMarkdownBlocks(raw: string): MdBlock[] {
  const lines = raw.replace(/\r\n/g, '\n').split('\n');
  const blocks: MdBlock[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Fenced code block ```lang
    const fenceMatch = line.match(/^```([A-Za-z0-9_+-]*)\s*$/);
    if (fenceMatch) {
      const lang = fenceMatch[1] || 'text';
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].startsWith('```')) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length && lines[i].startsWith('```')) i++;
      blocks.push({ type: 'code', lang, content: codeLines.join('\n') });
      continue;
    }

    if (!line.trim()) {
      i++;
      continue;
    }

    // Heading (# / ## / ###)
    const headingMatch = line.match(/^(#{1,4})\s+(.+)$/);
    if (headingMatch) {
      blocks.push({
        type: 'heading',
        level: headingMatch[1].length,
        content: headingMatch[2].trim(),
      });
      i++;
      continue;
    }

    // Blockquote
    if (line.startsWith('>')) {
      const qLines: string[] = [];
      while (i < lines.length && lines[i].startsWith('>')) {
        qLines.push(lines[i].replace(/^>\s?/, ''));
        i++;
      }
      blocks.push({ type: 'blockquote', lines: qLines });
      continue;
    }

    // Markdown Table (| a | b | followed by |---|---|)
    if (
      line.includes('|') &&
      i + 1 < lines.length &&
      /^\s*\|?[\s:-]+\|[\s|:-]*$/.test(lines[i + 1])
    ) {
      const splitRow = (row: string) =>
        row
          .trim()
          .replace(/^\|/, '')
          .replace(/\|$/, '')
          .split('|')
          .map((c) => c.trim());
      const headers = splitRow(line);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].includes('|') && lines[i].trim()) {
        rows.push(splitRow(lines[i]));
        i++;
      }
      blocks.push({ type: 'table', headers, rows });
      continue;
    }

    // Unordered list
    if (/^\s*[-*•]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*[-*•]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*•]\s+/, ''));
        i++;
      }
      blocks.push({ type: 'ul', items });
      continue;
    }

    // Ordered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+\.\s+/, ''));
        i++;
      }
      blocks.push({ type: 'ol', items });
      continue;
    }

    // Paragraph (coalesce contiguous non-special lines)
    const paraLines: string[] = [line];
    i++;
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !lines[i].startsWith('```') &&
      !lines[i].startsWith('>') &&
      !/^#{1,4}\s+/.test(lines[i]) &&
      !/^\s*[-*•]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i])
    ) {
      paraLines.push(lines[i]);
      i++;
    }
    blocks.push({ type: 'paragraph', content: paraLines.join('\n') });
  }

  return blocks;
}

function renderInline(text: string): React.ReactNode[] {
  const nodes: React.ReactNode[] = [];
  const tokenRe = /(`[^`]+`|\*\*[^*]+\*\*|\*[^*\n]+\*)/g;
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  let keyIdx = 0;

  while ((match = tokenRe.exec(text)) !== null) {
    if (match.index > lastIndex) {
      nodes.push(text.slice(lastIndex, match.index));
    }
    const token = match[0];
    if (token.startsWith('`') && token.endsWith('`')) {
      const inner = token.slice(1, -1);
      // Enforce strict ASCII-only monospace invariant: use sans-styled inline pill if CJK is present
      if (hasCjk(inner)) {
        nodes.push(
          <span
            key={`ic-${keyIdx++}`}
            className="rounded bg-[var(--rh-bg-muted)] px-1 py-0.5 text-[11.5px] text-[var(--rh-text-primary)]"
            style={{ fontFamily: 'var(--rh-font-sans)' }}
          >
            {inner}
          </span>,
        );
      } else {
        nodes.push(
          <code
            key={`ic-${keyIdx++}`}
            className="mono rounded bg-[var(--rh-bg-muted)] px-1 py-0.5 text-[11.5px] text-[var(--rh-text-primary)]"
          >
            {inner}
          </code>,
        );
      }
    } else if (token.startsWith('**') && token.endsWith('**')) {
      nodes.push(
        <strong key={`b-${keyIdx++}`} className="font-semibold text-[var(--rh-text-primary)]">
          {token.slice(2, -2)}
        </strong>,
      );
    } else if (token.startsWith('*') && token.endsWith('*')) {
      nodes.push(
        <em key={`i-${keyIdx++}`} className="italic">
          {token.slice(1, -1)}
        </em>,
      );
    }
    lastIndex = tokenRe.lastIndex;
  }

  if (lastIndex < text.length) {
    nodes.push(text.slice(lastIndex));
  }
  return nodes;
}

function CopyableFenceBlock({
  lang,
  content,
  locale,
}: {
  lang: string;
  content: string;
  locale: string;
}): React.ReactElement {
  const [copied, setCopied] = useState(false);
  const t = (k: string) => translate(locale, k);
  const safeLang = stripCjkInMono(lang || 'text') || 'text';
  const containsCjk = hasCjk(content);

  const handleCopy = () => {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(content).catch(() => {});
    }
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div
      className="min-w-0 max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] text-[var(--rh-term-fg)]"
      data-testid="agent-md-code-block"
    >
      <div className="flex items-center justify-between border-b border-white/10 bg-white/[0.04] px-2.5 py-1">
        <span className="mono text-[10.5px] text-[var(--rh-term-muted)]">{safeLang}</span>
        <Button
          size="xs"
          variant="ghost"
          aria-label={copied ? t('core.agent.action.copied') : t('core.agent.markdown.copyCode')}
          onClick={handleCopy}
          className="h-5 gap-1 px-1.5 text-[10.5px] text-[var(--rh-term-muted)] hover:bg-white/10 hover:text-[var(--rh-term-fg)]"
        >
          {copied ? (
            <CheckIcon className="h-3 w-3 text-[var(--rh-term-green)]" />
          ) : (
            <CopyIcon className="h-3 w-3" />
          )}
          <span>{copied ? t('core.agent.action.copied') : t('core.agent.action.copy')}</span>
        </Button>
      </div>
      {containsCjk ? (
        <div
          className="overflow-x-auto whitespace-pre-wrap break-words px-3 py-2 text-[11.5px] leading-[1.55]"
          style={{ fontFamily: 'var(--rh-font-sans)' }}
        >
          {content}
        </div>
      ) : (
        <pre className="mono m-0 overflow-x-auto whitespace-pre-wrap break-words px-3 py-2 text-[11.5px] leading-[1.55]">
          {content}
        </pre>
      )}
    </div>
  );
}

function ScrollableMarkdownTable({
  headers,
  rows,
  locale,
}: {
  headers: string[];
  rows: string[][];
  locale: string;
}): React.ReactElement {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const [canScrollRight, setCanScrollRight] = useState(false);
  const [canScrollLeft, setCanScrollLeft] = useState(false);

  const updateScrollCue = () => {
    const el = wrapRef.current;
    if (!el) return;
    const maxScroll = el.scrollWidth - el.clientWidth;
    setCanScrollLeft(el.scrollLeft > 2);
    setCanScrollRight(maxScroll > 2 && el.scrollLeft < maxScroll - 2);
  };

  useEffect(() => {
    updateScrollCue();
    const el = wrapRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => updateScrollCue());
    ro.observe(el);
    return () => ro.disconnect();
  }, [headers, rows]);

  return (
    <div
      className="relative min-w-0 max-w-full overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]"
      data-testid="agent-md-table-container"
    >
      <div
        ref={wrapRef}
        onScroll={updateScrollCue}
        className="min-w-0 max-w-full overflow-x-auto [scrollbar-width:thin]"
      >
        <table className="w-full border-collapse text-left text-[11.5px]">
          <thead>
            <tr className="border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]">
              {headers.map((h, hi) => (
                <th key={hi} className="whitespace-nowrap px-2 py-1 font-medium text-[var(--rh-text-secondary)]">
                  {renderInline(h)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((r, ri) => (
              <tr key={ri} className="border-t border-[var(--rh-border-subtle)]">
                {r.map((c, ci) => (
                  <td key={ci} className="px-2 py-1 text-[var(--rh-text-primary)]">
                    {renderInline(c)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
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
}

export function MarkdownMessage({ text, locale }: MarkdownMessageProps): React.ReactElement {
  const blocks = parseMarkdownBlocks(text);

  return (
    <div
      className="flex min-w-0 max-w-full flex-col gap-2 break-words text-[12.5px] leading-[1.6] text-[var(--rh-text-primary)] [overflow-wrap:anywhere]"
      style={{ fontFamily: 'var(--rh-font-sans)' }}
      data-testid="agent-markdown-body"
    >
      {blocks.map((block, idx) => {
        switch (block.type) {
          case 'code':
            return (
              <CopyableFenceBlock
                key={idx}
                lang={block.lang}
                content={block.content}
                locale={locale}
              />
            );
          case 'heading': {
            const sz =
              block.level === 1
                ? 'text-[14px]'
                : block.level === 2
                  ? 'text-[13px]'
                  : 'text-[12.5px]';
            return (
              <div
                key={idx}
                className={`${sz} font-semibold tracking-tight text-[var(--rh-text-primary)]`}
              >
                {renderInline(block.content)}
              </div>
            );
          }
          case 'blockquote':
            return (
              <blockquote
                key={idx}
                className="m-0 border-l-2 border-[var(--rh-agent-border)] bg-[var(--rh-bg-subtle)]/70 py-1 pl-2.5 pr-2 text-[12px] text-[var(--rh-text-secondary)]"
              >
                {block.lines.map((l, li) => (
                  <div key={li}>{renderInline(l)}</div>
                ))}
              </blockquote>
            );
          case 'ul':
            return (
              <ul key={idx} className="m-0 flex list-disc flex-col gap-1 pl-4">
                {block.items.map((it, ii) => (
                  <li key={ii} className="break-words">
                    {renderInline(it)}
                  </li>
                ))}
              </ul>
            );
          case 'ol':
            return (
              <ol key={idx} className="m-0 flex list-decimal flex-col gap-1 pl-4">
                {block.items.map((it, ii) => (
                  <li key={ii} className="break-words">
                    {renderInline(it)}
                  </li>
                ))}
              </ol>
            );
          case 'table':
            return (
              <ScrollableMarkdownTable
                key={idx}
                headers={block.headers}
                rows={block.rows}
                locale={locale}
              />
            );
          default:
            return (
              <p key={idx} className="m-0 whitespace-pre-wrap break-words">
                {renderInline(block.content)}
              </p>
            );
        }
      })}
    </div>
  );
}
