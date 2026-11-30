import type * as React from 'react';
import { hasCjk, stripCjkInMono } from '@/lib/i18n';
import { cn } from './cn';

export interface CodeBlockProps extends React.HTMLAttributes<HTMLDivElement> {
  /** Simple inline terminal snippet mode (legacy callers like HitlApprovalCard) */
  code?: string;
  stripCjk?: boolean;
  /** Composable prompt-kit mode (`<CodeBlock><CodeBlockGroup>...</CodeBlockGroup><CodeBlockCode ... /></CodeBlock>`) */
  children?: React.ReactNode;
}

/**
 * CodeBlock — supports both simple terminal snippet rendering (`code="..."`)
 * and composable prompt-kit `<CodeBlock><CodeBlockGroup>...</CodeBlockGroup><CodeBlockCode ... /></CodeBlock>` layout.
 */
export function CodeBlock({
  code,
  stripCjk = true,
  className,
  children,
  ...props
}: CodeBlockProps): React.ReactElement {
  if (children !== undefined) {
    return (
      <div
        data-slot="code-block"
        className={cn(
          'flex min-w-0 max-w-full flex-col overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] text-[var(--rh-term-fg)]',
          className,
        )}
        {...props}
      >
        {children}
      </div>
    );
  }

  const safeCode = stripCjk ? stripCjkInMono(code ?? '') : (code ?? '');
  return (
    <div
      data-slot="code-block"
      className={cn(
        'rh-term mono text-[11px] leading-[1.5] whitespace-pre-wrap break-words',
        className,
      )}
      {...props}
    >
      <pre>{safeCode}</pre>
    </div>
  );
}

export interface CodeBlockGroupProps extends React.HTMLAttributes<HTMLDivElement> {
  children: React.ReactNode;
}

/**
 * CodeBlockGroup — authentic prompt-kit header/toolbar row inside `<CodeBlock>`.
 */
export function CodeBlockGroup({
  className,
  children,
  ...props
}: CodeBlockGroupProps): React.ReactElement {
  return (
    <div
      data-slot="code-block-group"
      className={cn(
        'flex items-center justify-between gap-2 border-b border-white/10 bg-white/[0.04] px-2.5 py-1',
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}

export interface CodeBlockCodeProps extends React.HTMLAttributes<HTMLDivElement> {
  code: string;
  language?: string;
  children?: React.ReactNode;
}

/**
 * CodeBlockCode — authentic prompt-kit code body enforcing RouteHelm's strict ASCII-only
 * `.mono`/`code`/`pre` invariant (falling back to sans-serif container when CJK comments appear).
 */
export function CodeBlockCode({
  code,
  language,
  className,
  children,
  ...props
}: CodeBlockCodeProps): React.ReactElement {
  if (hasCjk(code)) {
    return (
      <div
        data-slot="code-block-code"
        data-language={language}
        className={cn(
          'max-w-full overflow-x-auto px-3 py-2 text-[11.5px] leading-[1.55] whitespace-pre-wrap break-words text-[var(--rh-term-fg)] [scrollbar-width:thin]',
          className,
        )}
        style={{ fontFamily: 'var(--rh-font-sans)' }}
        {...props}
      >
        {children ?? code}
      </div>
    );
  }

  return (
    <div
      data-slot="code-block-code"
      data-language={language}
      className={cn('min-w-0 max-w-full', className)}
      {...props}
    >
      <pre
        className="mono m-0 max-w-full overflow-x-auto whitespace-pre-wrap break-words px-3 py-2 text-[11.5px] leading-[1.55] text-[var(--rh-term-fg)] [scrollbar-width:thin]"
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
          {children ?? code}
        </code>
      </pre>
    </div>
  );
}

export interface DiffBlockProps extends React.HTMLAttributes<HTMLDivElement> {
  diff: string;
  stripCjk?: boolean;
}

export function DiffBlock({
  diff,
  stripCjk = true,
  className,
  ...props
}: DiffBlockProps): React.ReactElement {
  const safeDiff = stripCjk ? stripCjkInMono(diff) : diff;
  const lines = safeDiff.split('\n');
  return (
    <div
      data-slot="diff-block"
      className={cn(
        'rh-term mono flex flex-col text-[11px] leading-[1.45] whitespace-pre-wrap break-words',
        className,
      )}
      {...props}
    >
      {lines.map((line, idx) => {
        const isAdd = line.startsWith('+') && !line.startsWith('+++');
        const isDel = line.startsWith('-') && !line.startsWith('---');
        const isHunk = line.startsWith('@@');
        return (
          <div
            key={idx}
            className={cn(
              'px-1 rounded-[2px]',
              isAdd && 'bg-[rgba(52,211,153,0.16)] text-[#6ee7b7]',
              isDel && 'bg-[rgba(248,113,113,0.16)] text-[#fca5a5]',
              isHunk && 'text-[#93c5fd]',
            )}
          >
            {line || ' '}
          </div>
        );
      })}
    </div>
  );
}
