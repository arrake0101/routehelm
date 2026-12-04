import { Progress as ProgressPrimitive } from '@base-ui/react/progress';
import type * as React from 'react';
import { cn } from './cn';

export function Progress({
  className,
  value,
  max = 100,
  variant = 'default',
  'aria-label': ariaLabel,
  ...props
}: ProgressPrimitive.Root.Props & {
  variant?: 'default' | 'warning' | 'danger';
  'aria-label'?: string;
}): React.ReactElement {
  const clamped = typeof value === 'number' ? Math.max(0, Math.min(max, value)) : value;
  const barColor =
    variant === 'danger'
      ? 'bg-[var(--rh-danger)]'
      : variant === 'warning'
        ? 'bg-[var(--rh-warning)]'
        : 'bg-[var(--rh-primary)]';

  return (
    <ProgressPrimitive.Root
      value={clamped}
      max={max}
      aria-label={ariaLabel}
      data-slot="progress"
      data-rh-control="progress"
      className={cn('w-full', className)}
      {...props}
    >
      <ProgressPrimitive.Track className="h-2 w-full overflow-hidden rounded-[var(--rh-radius-full)] bg-[var(--rh-bg-muted)]">
        <ProgressPrimitive.Indicator
          className={cn(
            'h-full rounded-[var(--rh-radius-full)] transition-[width] duration-700 ease-out motion-reduce:transition-none',
            barColor,
          )}
        />
      </ProgressPrimitive.Track>
    </ProgressPrimitive.Root>
  );
}
