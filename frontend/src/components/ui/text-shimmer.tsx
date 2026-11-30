import type * as React from 'react';
import { cn } from './cn';

export type TextShimmerElement = 'span' | 'div' | 'p';

export interface TextShimmerProps extends React.HTMLAttributes<HTMLElement> {
  /** Underlying semantic element (default 'span') */
  as?: TextShimmerElement;
  children: React.ReactNode;
  /** Shimmer sweep duration in seconds (default 2.2) */
  duration?: number;
  /** Toggle shimmer sweep cleanly without unmounting (default true) */
  active?: boolean;
}

/**
 * Pure-CSS subtle text shimmer powered by RouteHelm `--rh-*` design tokens
 * (`.rh-text-shimmer` in `styles/app.css`). Disables cleanly under
 * `@media (prefers-reduced-motion: reduce)` without inline style overrides.
 */
export function TextShimmer({
  as = 'span',
  children,
  duration = 2.2,
  active = true,
  className,
  style,
  ...props
}: TextShimmerProps): React.ReactElement {
  const Component = as;
  const clampedDuration = Number.isFinite(duration) && duration > 0 ? duration : 2.2;
  const mergedStyle: React.CSSProperties | undefined = active
    ? ({
        '--rh-shimmer-duration': `${clampedDuration}s`,
        ...style,
      } as React.CSSProperties)
    : style;

  return (
    <Component
      data-slot="text-shimmer"
      data-shimmer={active ? 'active' : 'idle'}
      className={cn(
        'min-w-0 max-w-full',
        active
          ? 'rh-text-shimmer motion-reduce:animate-none'
          : 'inline-block text-[var(--rh-text-secondary)]',
        className,
      )}
      style={mergedStyle}
      {...props}
    >
      {children}
    </Component>
  );
}
