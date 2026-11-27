import { mergeProps } from '@base-ui/react/merge-props';
import { useRender } from '@base-ui/react/use-render';
import { cva, type VariantProps } from 'class-variance-authority';
import type * as React from 'react';
import { cn } from './cn';

export const badgeVariants = cva(
  'inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium leading-[1.35] whitespace-nowrap',
  {
    variants: {
      variant: {
        neutral:
          'border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)]',
        primary:
          'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]',
        success:
          'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] text-[var(--rh-success)]',
        warning:
          'border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]',
        danger:
          'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] text-[var(--rh-danger)]',
        agent:
          'border-[var(--rh-agent-border)] bg-[var(--rh-agent-soft)] text-[var(--rh-agent-text)]',
      },
    },
    defaultVariants: {
      variant: 'neutral',
    },
  },
);

export interface BadgeProps extends useRender.ComponentProps<'span'> {
  variant?: VariantProps<typeof badgeVariants>['variant'];
}

export function Badge({
  className,
  variant,
  render,
  ...props
}: BadgeProps): React.ReactElement {
  const defaultProps = {
    className: cn(badgeVariants({ variant }), className),
    'data-slot': 'badge',
  };
  return useRender({
    defaultTagName: 'span',
    props: mergeProps<'span'>(defaultProps, props),
    render,
  });
}
