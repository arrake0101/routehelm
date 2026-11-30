import type * as React from 'react';
import { cn } from './cn';

export interface BaseNodeProps extends React.ComponentProps<'div'> {
  selected?: boolean;
}

/**
 * Authentic React Flow UI BaseNode surface adapted to RouteHelm Route A tokens.
 * Modern elevated rounded-[14px] card with crisp Light/Dark elevation & selection ring.
 */
export function BaseNode({
  className,
  selected,
  ...props
}: BaseNodeProps): React.ReactElement {
  return (
    <div
      data-slot="base-node"
      data-selected={selected ? 'true' : undefined}
      className={cn(
        'relative flex flex-col rounded-[14px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-card)] outline-none transition-[border-color,box-shadow] duration-150',
        'hover:border-[var(--rh-border-strong)] hover:shadow-[0_6px_20px_rgba(15,23,42,0.08)] dark:hover:shadow-[0_6px_22px_rgba(0,0,0,0.45)]',
        'focus-visible:border-[var(--rh-primary)] focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]/45',
        selected &&
          'border-[var(--rh-primary)] ring-2 ring-[var(--rh-primary)]/45 shadow-[0_6px_20px_rgba(3,105,161,0.12)] dark:shadow-[0_6px_24px_rgba(2,119,181,0.28)]',
        className,
      )}
      {...props}
    />
  );
}

/**
 * Header container for BaseNode with clean spacing and subtle bottom divider.
 */
export function BaseNodeHeader({
  className,
  ...props
}: React.ComponentProps<'header'>): React.ReactElement {
  return (
    <header
      data-slot="base-node-header"
      className={cn(
        'flex items-center justify-between gap-2.5 border-b border-[var(--rh-border-subtle)] px-3.5 py-2.5',
        className,
      )}
      {...props}
    />
  );
}

/**
 * Primary title inside BaseNodeHeader with refined modern typography hierarchy.
 */
export function BaseNodeHeaderTitle({
  className,
  ...props
}: React.ComponentProps<'h3'>): React.ReactElement {
  return (
    <h3
      data-slot="base-node-title"
      className={cn(
        'm-0 min-w-0 flex-1 truncate text-[13px] font-semibold leading-tight tracking-[-0.01em] text-[var(--rh-text-primary)] select-none',
        className,
      )}
      {...props}
    />
  );
}

/**
 * Structured content body inside BaseNode.
 */
export function BaseNodeContent({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return (
    <div
      data-slot="base-node-content"
      className={cn(
        'flex flex-col gap-2 px-3.5 py-2.5 text-[12px] text-[var(--rh-text-secondary)]',
        className,
      )}
      {...props}
    />
  );
}

/**
 * Footer metadata / status strip at the bottom of BaseNode.
 */
export function BaseNodeFooter({
  className,
  ...props
}: React.ComponentProps<'footer'>): React.ReactElement {
  return (
    <footer
      data-slot="base-node-footer"
      className={cn(
        'flex flex-wrap items-center justify-between gap-1.5 rounded-b-[13px] border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 px-3.5 py-2 text-[11px] text-[var(--rh-text-secondary)]',
        className,
      )}
      {...props}
    />
  );
}
