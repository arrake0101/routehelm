import { mergeProps } from '@base-ui/react/merge-props';
import { useRender } from '@base-ui/react/use-render';
import type * as React from 'react';
import { cn } from './cn';

export function Card({
  className,
  render,
  ...props
}: useRender.ComponentProps<'div'>): React.ReactElement {
  const defaultProps = {
    className: cn(
      'rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] shadow-[var(--rh-shadow-card)]',
      className,
    ),
    'data-slot': 'card',
  };
  return useRender({
    defaultTagName: 'div',
    props: mergeProps<'div'>(defaultProps, props),
    render,
  });
}

export function CardHeader({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return (
    <div
      data-slot="card-header"
      className={cn(
        'flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3.5 py-2.5',
        className,
      )}
      {...props}
    />
  );
}

export function CardTitle({
  className,
  ...props
}: React.ComponentProps<'h3'>): React.ReactElement {
  return (
    <h3
      data-slot="card-title"
      className={cn('m-0 text-[13px] font-semibold text-[var(--rh-text-primary)]', className)}
      {...props}
    />
  );
}

export function CardDescription({
  className,
  ...props
}: React.ComponentProps<'p'>): React.ReactElement {
  return (
    <p
      data-slot="card-description"
      className={cn('m-0 text-[12px] text-[var(--rh-text-muted)]', className)}
      {...props}
    />
  );
}

export function CardAction({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return (
    <div
      data-slot="card-action"
      className={cn('flex flex-wrap items-center gap-1.5', className)}
      {...props}
    />
  );
}

export function CardContent({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return (
    <div
      data-slot="card-content"
      className={cn('rh-card-body px-3.5 py-3', className)}
      {...props}
    />
  );
}

export function CardFooter({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return (
    <div
      data-slot="card-footer"
      className={cn(
        'flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] px-3.5 py-2.5',
        className,
      )}
      {...props}
    />
  );
}

export function HitlCard({
  className,
  tone = 'warning',
  ...props
}: React.ComponentProps<'div'> & { tone?: 'warning' | 'agent' }): React.ReactElement {
  return (
    <div
      data-slot="hitl-card"
      className={cn(
        'rh-hitl-card min-w-0 w-full max-w-full overflow-hidden',
        tone === 'agent' && 'border-l-[var(--rh-agent)]',
        className,
      )}
      {...props}
    />
  );
}
