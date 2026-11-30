import type * as React from 'react';
import { cn } from './cn';
import { TextShimmer } from './text-shimmer';

export type LoaderVariant = 'typing' | 'wave' | 'dots' | 'text-shimmer';
export type LoaderSize = 'sm' | 'md' | 'lg';

export interface LoaderProps extends React.HTMLAttributes<HTMLSpanElement> {
  variant?: LoaderVariant;
  size?: LoaderSize;
  text?: string;
}

const DOT_SIZE: Record<LoaderSize, string> = {
  sm: 'h-1 w-1',
  md: 'h-1.5 w-1.5',
  lg: 'h-2 w-2',
};

const BAR_SIZE: Record<LoaderSize, string> = {
  sm: 'h-2.5 w-[2px]',
  md: 'h-3.5 w-[2.5px]',
  lg: 'h-4 w-[3px]',
};

/**
 * Loader — prompt-kit inspired pure-CSS indicators (`typing`, `wave`, `dots`, `text-shimmer`).
 * 100% --rh-* themed (Light & Dark) and disabled cleanly under `prefers-reduced-motion`.
 */
export function Loader({
  variant = 'typing',
  size = 'md',
  text,
  className,
  ...props
}: LoaderProps): React.ReactElement {
  if (variant === 'text-shimmer') {
    return (
      <span
        data-slot="loader"
        data-loader-variant={variant}
        className={cn('inline-flex min-w-0 items-center', className)}
        {...props}
      >
        <TextShimmer className={size === 'sm' ? 'text-[11px]' : size === 'lg' ? 'text-[13px]' : 'text-[11.5px]'}>
          {text || '...'}
        </TextShimmer>
      </span>
    );
  }

  if (variant === 'wave') {
    return (
      <span
        data-slot="loader"
        data-loader-variant={variant}
        aria-hidden={props['aria-label'] ? undefined : true}
        className={cn('inline-flex items-center gap-[2.5px]', className)}
        {...props}
      >
        {[0, 1, 2, 3].map((idx) => (
          <span
            key={idx}
            className={cn(
              'rh-loader-wave-bar rounded-full bg-[var(--rh-agent-text)]',
              BAR_SIZE[size],
            )}
            style={{ animationDelay: `${idx * 0.12}s` }}
          />
        ))}
      </span>
    );
  }

  if (variant === 'dots') {
    return (
      <span
        data-slot="loader"
        data-loader-variant={variant}
        aria-hidden={props['aria-label'] ? undefined : true}
        className={cn('inline-flex items-center gap-1', className)}
        {...props}
      >
        {[0, 1, 2].map((idx) => (
          <span
            key={idx}
            className={cn(
              'rh-loader-dot rounded-full bg-[var(--rh-primary)]',
              DOT_SIZE[size],
            )}
            style={{ animationDelay: `${idx * 0.16}s` }}
          />
        ))}
      </span>
    );
  }

  // Default: 'typing' — 3 bouncing dots
  return (
    <span
      data-slot="loader"
      data-loader-variant="typing"
      aria-hidden={props['aria-label'] ? undefined : true}
      className={cn('inline-flex items-center gap-1', className)}
      {...props}
    >
      {[0, 1, 2].map((idx) => (
        <span
          key={idx}
          className={cn(
            'rh-loader-typing-dot rounded-full bg-[var(--rh-agent-text)]',
            DOT_SIZE[size],
          )}
          style={{ animationDelay: `${idx * 0.15}s` }}
        />
      ))}
    </span>
  );
}
