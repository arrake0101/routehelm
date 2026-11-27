import { Switch as SwitchPrimitive } from '@base-ui/react/switch';
import type * as React from 'react';
import { cn } from './cn';

export interface SwitchProps extends SwitchPrimitive.Root.Props {
  'data-risk-tier'?: 'low' | 'high';
  'data-rh-control'?: string;
}

export function Switch({
  className,
  ...props
}: SwitchProps): React.ReactElement {
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      data-rh-control={props['data-rh-control'] ?? 'switch'}
      className={cn(
        'relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border border-[var(--rh-border-default)] bg-[var(--rh-bg-muted)] p-0.5 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] data-[checked]:border-[var(--rh-primary)] data-[checked]:bg-[var(--rh-primary)] disabled:pointer-events-none disabled:opacity-55',
        className,
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb
        data-slot="switch-thumb"
        className="pointer-events-none block h-3.5 w-3.5 rounded-full bg-white shadow-xs transition-transform data-[checked]:translate-x-4"
      />
    </SwitchPrimitive.Root>
  );
}
