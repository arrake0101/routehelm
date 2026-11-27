import { Checkbox as CheckboxPrimitive } from '@base-ui/react/checkbox';
import { CheckIcon, MinusIcon } from 'lucide-react';
import type * as React from 'react';
import { cn } from './cn';

export function Checkbox({
  className,
  indeterminate,
  ...props
}: CheckboxPrimitive.Root.Props): React.ReactElement {
  return (
    <CheckboxPrimitive.Root
      data-slot="checkbox"
      data-rh-control="checkbox"
      indeterminate={indeterminate}
      className={cn(
        'inline-flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded-[4px] border border-[var(--rh-border-strong)] bg-[var(--rh-bg-input)] text-[var(--rh-text-on-primary)] transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] data-[checked]:border-[var(--rh-primary)] data-[checked]:bg-[var(--rh-primary)] data-[indeterminate]:border-[var(--rh-primary)] data-[indeterminate]:bg-[var(--rh-primary)] disabled:pointer-events-none disabled:opacity-55',
        className,
      )}
      {...props}
    >
      <CheckboxPrimitive.Indicator className="flex items-center justify-center">
        {indeterminate ? <MinusIcon className="h-3 w-3" /> : <CheckIcon className="h-3 w-3" />}
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  );
}
