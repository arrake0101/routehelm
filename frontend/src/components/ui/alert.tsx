import { cva, type VariantProps } from 'class-variance-authority';
import type * as React from 'react';
import { cn } from './cn';

const alertVariants = cva(
  'flex flex-wrap items-start justify-between gap-2 rounded-[var(--rh-radius-md)] border px-3 py-2 text-[12px]',
  {
    variants: {
      variant: {
        info: 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-text-primary)]',
        success: 'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] text-[var(--rh-text-primary)]',
        warning: 'border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] text-[var(--rh-text-primary)]',
        danger: 'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] text-[var(--rh-text-primary)]',
      },
    },
    defaultVariants: {
      variant: 'info',
    },
  },
);

export function Alert({
  className,
  variant,
  ...props
}: React.ComponentProps<'div'> & VariantProps<typeof alertVariants>): React.ReactElement {
  return (
    <div
      role="alert"
      data-slot="alert"
      className={cn(alertVariants({ variant }), className)}
      {...props}
    />
  );
}

export function AlertTitle({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return <div className={cn('font-semibold text-[var(--rh-text-primary)]', className)} {...props} />;
}

export function AlertDescription({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return <div className={cn('text-[12px] text-[var(--rh-text-secondary)]', className)} {...props} />;
}

export function AlertAction({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return <div className={cn('flex items-center gap-1.5', className)} {...props} />;
}
