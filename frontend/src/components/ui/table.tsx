import type * as React from 'react';
import { cn } from './cn';

export function Table({
  className,
  ...props
}: React.ComponentProps<'table'>): React.ReactElement {
  return (
    <div className="rh-table-wrap">
      <table
        data-slot="table"
        className={cn('w-full border-collapse text-[12px]', className)}
        {...props}
      />
    </div>
  );
}

export function TableHeader({
  className,
  ...props
}: React.ComponentProps<'thead'>): React.ReactElement {
  return <thead className={cn('bg-[var(--rh-bg-subtle)]', className)} {...props} />;
}

export function TableBody({
  className,
  ...props
}: React.ComponentProps<'tbody'>): React.ReactElement {
  return <tbody className={cn('', className)} {...props} />;
}

export function TableRow({
  className,
  ...props
}: React.ComponentProps<'tr'>): React.ReactElement {
  return (
    <tr
      className={cn('border-b border-[var(--rh-border-subtle)] hover:bg-[var(--rh-bg-subtle)]/50', className)}
      {...props}
    />
  );
}

export function TableHead({
  className,
  ...props
}: React.ComponentProps<'th'>): React.ReactElement {
  return (
    <th
      className={cn(
        'px-2.5 py-2 text-left text-[11px] font-semibold text-[var(--rh-text-muted)] whitespace-nowrap',
        className,
      )}
      {...props}
    />
  );
}

export function TableCell({
  className,
  ...props
}: React.ComponentProps<'td'>): React.ReactElement {
  return <td className={cn('px-2.5 py-2 text-[var(--rh-text-primary)]', className)} {...props} />;
}
