import { mergeProps } from '@base-ui/react/merge-props';
import { useRender } from '@base-ui/react/use-render';
import { cva, type VariantProps } from 'class-variance-authority';
import type * as React from 'react';
import { cn } from './cn';

export const buttonVariants = cva(
  'inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap rounded-[var(--rh-radius-sm)] border font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] disabled:pointer-events-none disabled:opacity-55',
  {
    variants: {
      variant: {
        default:
          'border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)] hover:border-[var(--rh-border-strong)]',
        primary:
          'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-[var(--rh-text-on-primary)] hover:brightness-95',
        agent:
          'border-[var(--rh-agent)] bg-[var(--rh-agent)] text-[var(--rh-text-on-primary)] hover:brightness-95',
        outline:
          'border-[var(--rh-border-default)] bg-transparent text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-muted)]',
        ghost:
          'border-transparent bg-transparent text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]',
        danger:
          'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] text-[var(--rh-danger)] hover:brightness-95',
      },
      size: {
        xs: 'h-6 px-2 text-[11px]',
        sm: 'h-7 px-2.5 text-[11.5px]',
        default: 'h-8 px-3 text-[12px]',
        icon: 'h-7 w-7 p-0',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
);

export interface ButtonProps extends useRender.ComponentProps<'button'> {
  variant?: VariantProps<typeof buttonVariants>['variant'];
  size?: VariantProps<typeof buttonVariants>['size'];
  'data-rh-control'?: string;
  'data-risk-tier'?: 'low' | 'high';
}

export function Button({
  className,
  variant,
  size,
  render,
  children,
  type,
  ...props
}: ButtonProps): React.ReactElement {
  const defaultProps = {
    children,
    className: cn(buttonVariants({ variant, size }), className),
    'data-slot': 'button',
    'data-rh-control': props['data-rh-control'] ?? 'button',
    type: render ? undefined : (type ?? 'button'),
  };

  return useRender({
    defaultTagName: 'button',
    props: mergeProps<'button'>(defaultProps, props),
    render,
  });
}
