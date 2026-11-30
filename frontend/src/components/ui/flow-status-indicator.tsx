import type * as React from 'react';
import { cn } from './cn';

export type NodeStatus = 'initial' | 'loading' | 'waiting' | 'success' | 'error';

export interface NodeStatusIndicatorProps extends React.ComponentProps<'div'> {
  status?: NodeStatus;
  variant?: 'border' | 'ring';
}

/**
 * Authentic React Flow UI NodeStatusIndicator adapted to RouteHelm Route A tokens.
 * Uses an isolated stacking context so the outer 2px animated conic-gradient / semantic
 * status frame never clips protruding React Flow <Handle> ports or <NodeToolbar> portals.
 */
export function NodeStatusIndicator({
  status = 'initial',
  variant = 'border',
  className,
  children,
  ...props
}: NodeStatusIndicatorProps): React.ReactElement {
  return (
    <div
      data-slot="node-status-indicator"
      data-status={status}
      data-variant={variant}
      className={cn('relative isolate rounded-[14px]', className)}
      {...props}
    >
      {status === 'loading' && variant === 'border' && (
        <div
          aria-hidden="true"
          className="rh-rf-status-spinner-frame pointer-events-none absolute -inset-[2px] -z-10 overflow-hidden rounded-[16px]"
        >
          <div className="rh-rf-status-spinner-gradient" />
        </div>
      )}

      {status === 'loading' && variant === 'ring' && (
        <div
          aria-hidden="true"
          className="rh-rf-status-pulse-ring pointer-events-none absolute -inset-[2px] -z-10 rounded-[16px] border-2 border-[var(--rh-primary)] shadow-[0_0_0_3px_var(--rh-primary-soft)]"
        />
      )}

      {status === 'waiting' && (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -inset-[2px] -z-10 rounded-[16px] border-2 border-[var(--rh-warning)] shadow-[0_0_0_3px_var(--rh-warning-soft)]"
        />
      )}

      {status === 'success' && (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -inset-[2px] -z-10 rounded-[16px] border-2 border-[var(--rh-success)]/80 shadow-[0_0_0_3px_var(--rh-success-soft)]"
        />
      )}

      {status === 'error' && (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -inset-[2px] -z-10 rounded-[16px] border-2 border-[var(--rh-danger)] shadow-[0_0_0_3px_var(--rh-danger-soft)]"
        />
      )}

      {children}
    </div>
  );
}
