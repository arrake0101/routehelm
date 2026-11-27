import { Input as InputPrimitive } from '@base-ui/react/input';
import type * as React from 'react';
import { cn } from './cn';

export function Input({
  className,
  ...props
}: InputPrimitive.Props): React.ReactElement {
  return (
    <InputPrimitive
      data-slot="input"
      data-rh-control="input"
      className={cn(
        'h-8 w-full rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-input)] px-2.5 text-[12.5px] text-[var(--rh-text-primary)] placeholder:text-[var(--rh-text-muted)] outline-none focus:border-[var(--rh-primary)] focus:ring-2 focus:ring-[var(--rh-primary-border)] disabled:opacity-55',
        className,
      )}
      {...props}
    />
  );
}

export function Textarea({
  className,
  ...props
}: React.ComponentProps<'textarea'>): React.ReactElement {
  return (
    <textarea
      data-slot="textarea"
      data-rh-control="textarea"
      className={cn(
        'w-full rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-input)] px-2.5 py-2 text-[12.5px] text-[var(--rh-text-primary)] placeholder:text-[var(--rh-text-muted)] outline-none focus:border-[var(--rh-primary)] focus:ring-2 focus:ring-[var(--rh-primary-border)] disabled:opacity-55',
        className,
      )}
      {...props}
    />
  );
}
