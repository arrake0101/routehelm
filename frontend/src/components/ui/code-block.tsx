import type * as React from 'react';
import { stripCjkInMono } from '@/lib/i18n';
import { cn } from './cn';

export interface CodeBlockProps extends React.HTMLAttributes<HTMLDivElement> {
  code: string;
  stripCjk?: boolean;
}

export function CodeBlock({
  code,
  stripCjk = true,
  className,
  ...props
}: CodeBlockProps): React.ReactElement {
  const safeCode = stripCjk ? stripCjkInMono(code) : code;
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
