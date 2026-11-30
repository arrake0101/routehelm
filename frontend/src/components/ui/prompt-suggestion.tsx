import type * as React from 'react';
import { cn } from './cn';

export interface PromptSuggestionProps
  extends Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, 'children'> {
  children: React.ReactNode;
  variant?: 'card' | 'pill';
  size?: 'sm' | 'md';
  icon?: React.ReactNode;
  highlight?: string;
}

function renderHighlighted(content: React.ReactNode, highlight?: string): React.ReactNode {
  if (!highlight || typeof content !== 'string') return content;
  const trimmed = highlight.trim();
  if (!trimmed) return content;
  const lowerContent = content.toLowerCase();
  const lowerHighlight = trimmed.toLowerCase();
  const idx = lowerContent.indexOf(lowerHighlight);
  if (idx < 0) return content;

  const before = content.slice(0, idx);
  const match = content.slice(idx, idx + trimmed.length);
  const after = content.slice(idx + trimmed.length);
  return (
    <>
      {before && <span className="text-[var(--rh-text-muted)]">{before}</span>}
      <span className="font-semibold text-[var(--rh-text-primary)]">{match}</span>
      {after && <span className="text-[var(--rh-text-muted)]">{after}</span>}
    </>
  );
}

/**
 * PromptSuggestion — crisp welcome card or compact suggestion pill (prompt-kit pattern).
 * 100% --rh-* themed, keyboard focusable, and prefers-reduced-motion compliant.
 */
export function PromptSuggestion({
  children,
  variant = 'card',
  size = 'md',
  icon,
  highlight,
  className,
  type = 'button',
  ...props
}: PromptSuggestionProps): React.ReactElement {
  const isPill = variant === 'pill';

  return (
    <button
      type={type}
      data-slot="prompt-suggestion"
      data-rh-control="prompt-suggestion"
      data-variant={variant}
      className={cn(
        'group inline-flex cursor-pointer items-center text-left outline-none',
        'transition-[border-color,background-color,color,box-shadow] duration-150 motion-reduce:transition-none',
        'focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] focus-visible:ring-offset-1 focus-visible:ring-offset-[var(--rh-bg-surface)]',
        'disabled:pointer-events-none disabled:opacity-55',
        isPill
          ? cn(
              'max-w-full gap-1.5 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] shadow-[var(--rh-shadow-card)]',
              'hover:border-[var(--rh-primary-border)] hover:bg-[var(--rh-primary-soft)]/45 hover:text-[var(--rh-text-primary)]',
              size === 'sm' ? 'px-2.5 py-1 text-[11px]' : 'px-3 py-1.5 text-[11.5px]',
            )
          : cn(
              'w-full min-w-0 gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] shadow-[var(--rh-shadow-card)]',
              'hover:border-[var(--rh-primary-border)] hover:bg-[var(--rh-bg-elevated)] hover:text-[var(--rh-text-primary)]',
              size === 'sm' ? 'px-2.5 py-1.5 text-[11px]' : 'px-3 py-2 text-[11.5px]',
            ),
        className,
      )}
      {...props}
    >
      {icon && (
        <span
          aria-hidden="true"
          className="flex shrink-0 items-center justify-center text-[var(--rh-agent-text)] transition-colors duration-150 group-hover:text-[var(--rh-primary)] motion-reduce:transition-none"
        >
          {icon}
        </span>
      )}
      <span className="min-w-0 flex-1 break-words leading-snug [overflow-wrap:anywhere]">
        {renderHighlighted(children, highlight)}
      </span>
    </button>
  );
}

export function PromptSuggestionGroup({
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement>): React.ReactElement {
  return (
    <div
      data-slot="prompt-suggestion-group"
      className={cn('flex min-w-0 flex-col gap-1.5', className)}
      {...props}
    />
  );
}
