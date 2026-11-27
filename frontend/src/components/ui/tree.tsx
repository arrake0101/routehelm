import { ChevronDownIcon, ChevronRightIcon } from 'lucide-react';
import type * as React from 'react';
import { cn } from './cn';

export function Tree({
  className,
  'aria-label': ariaLabel,
  children,
  ...props
}: React.ComponentProps<'div'> & { 'aria-label': string }): React.ReactElement {
  return (
    <div
      role="tree"
      aria-label={ariaLabel}
      data-slot="tree"
      data-rh-control="tree"
      className={cn('flex flex-col gap-0.5 outline-none', className)}
      onKeyDown={(e) => {
        if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
        const container = e.currentTarget;
        const items = Array.from(container.querySelectorAll<HTMLElement>('[role="treeitem"]'));
        const active = document.activeElement as HTMLElement | null;
        const idx = active ? items.indexOf(active) : -1;
        if (items.length === 0) return;
        e.preventDefault();
        const nextIdx =
          e.key === 'ArrowDown'
            ? (idx + 1) % items.length
            : (idx - 1 + items.length) % items.length;
        items[nextIdx]?.focus();
      }}
      {...props}
    >
      {children}
    </div>
  );
}

export function TreeGroup({
  label,
  expanded = true,
  onToggle,
  leading,
  children,
  className,
}: {
  label: React.ReactNode;
  expanded?: boolean;
  onToggle?: () => void;
  leading?: React.ReactNode;
  children?: React.ReactNode;
  className?: string;
}): React.ReactElement {
  return (
    <div role="group" data-slot="tree-group" className={cn('flex flex-col gap-0.5', className)}>
      <div className="flex items-center gap-1 px-1.5 py-1 text-[11px] font-semibold text-[var(--rh-text-muted)]">
        {leading}
        {onToggle ? (
          <button
            type="button"
            aria-expanded={expanded}
            onClick={onToggle}
            className="flex min-w-0 flex-1 cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-left text-[11px] font-semibold text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
          >
            {expanded ? (
              <ChevronDownIcon className="h-3 w-3 shrink-0" />
            ) : (
              <ChevronRightIcon className="h-3 w-3 shrink-0" />
            )}
            <span className="truncate">{label}</span>
          </button>
        ) : (
          <span className="truncate">{label}</span>
        )}
      </div>
      {expanded && <div className="flex flex-col gap-0.5">{children}</div>}
    </div>
  );
}

export function TreeItem({
  selected = false,
  expanded,
  className,
  children,
  ...props
}: React.ComponentProps<'div'> & {
  selected?: boolean;
  expanded?: boolean;
}): React.ReactElement {
  return (
    <div
      role="treeitem"
      aria-selected={selected}
      aria-expanded={expanded}
      tabIndex={0}
      data-slot="tree-item"
      data-rh-control="tree-item"
      data-selected={selected ? 'true' : undefined}
      className={cn(
        'flex cursor-pointer items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-transparent px-2 py-1.5 text-[12px] text-[var(--rh-text-secondary)] transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]',
        selected &&
          'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]',
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}
