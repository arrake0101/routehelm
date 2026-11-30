import { Handle, Position } from '@xyflow/react';
import type * as React from 'react';
import { cn } from './cn';

export type FlowHandleTone = 'default' | 'success' | 'danger' | 'warning' | 'agent';

function resolveToneAccent(tone: FlowHandleTone): string {
  switch (tone) {
    case 'success':
      return 'var(--rh-success)';
    case 'danger':
      return 'var(--rh-danger)';
    case 'warning':
      return 'var(--rh-warning)';
    case 'agent':
      return 'var(--rh-agent)';
    case 'default':
    default:
      return 'var(--rh-primary)';
  }
}

function resolveTonePillClasses(tone: FlowHandleTone): string {
  switch (tone) {
    case 'success':
      return 'border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] text-[var(--rh-success)]';
    case 'danger':
      return 'border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] text-[var(--rh-danger)]';
    case 'warning':
      return 'border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]';
    case 'agent':
      return 'border-[var(--rh-agent-border)] bg-[var(--rh-agent-soft)] text-[var(--rh-agent-text)]';
    case 'default':
    default:
      return 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)]';
  }
}

export interface BaseHandleProps extends React.ComponentProps<typeof Handle> {
  tone?: FlowHandleTone;
  accentColor?: string;
}

/**
 * Authentic React Flow UI BaseHandle adapted to RouteHelm Route A tokens.
 * 11px circular port handle with a crisp surface halo, semantic accent color,
 * and smooth center-preserving hover scale.
 */
export function BaseHandle({
  className,
  style,
  tone = 'default',
  accentColor,
  ...props
}: BaseHandleProps): React.ReactElement {
  const resolvedAccent = accentColor ?? resolveToneAccent(tone);
  const mergedStyle = {
    '--rh-handle-accent': resolvedAccent,
    borderColor: resolvedAccent,
    ...style,
  } as React.CSSProperties;

  return (
    <Handle
      data-slot="base-handle"
      data-tone={tone}
      className={cn(
        'rh-rf-base-handle !h-[11px] !w-[11px] !rounded-full !border-2 !bg-[var(--rh-bg-surface)] shadow-[0_0_0_2.5px_var(--rh-bg-surface)] transition-[scale,background-color,box-shadow] duration-150',
        className,
      )}
      style={mergedStyle}
      {...props}
    />
  );
}

const LABELED_HANDLE_LAYOUT: Record<Position, string> = {
  [Position.Left]: 'flex-row justify-start pl-3.5 pr-3',
  [Position.Right]: 'flex-row-reverse justify-start pl-3 pr-3.5',
  [Position.Top]: 'flex-col items-center pt-2.5 pb-1',
  [Position.Bottom]: 'flex-col-reverse items-center pt-1 pb-2.5',
};

export interface LabeledHandleProps extends Omit<BaseHandleProps, 'title'> {
  title: React.ReactNode;
  handleClassName?: string;
  labelClassName?: string;
  handleTestId?: string;
  'data-testid'?: string;
}

/**
 * Authentic React Flow UI LabeledHandle row pairing an edge-aligned BaseHandle
 * with a clean semantic pill label (Out / Error / Approved / Rejected / branch cases).
 */
export function LabeledHandle({
  title,
  position,
  tone = 'default',
  accentColor,
  className,
  handleClassName,
  labelClassName,
  handleTestId,
  'data-testid': testId,
  ...handleProps
}: LabeledHandleProps): React.ReactElement {
  return (
    <div
      data-slot="labeled-handle"
      data-position={position}
      data-tone={tone}
      data-testid={testId}
      className={cn(
        'relative flex min-h-[26px] w-full items-center gap-1.5',
        LABELED_HANDLE_LAYOUT[position],
        className,
      )}
    >
      <BaseHandle
        position={position}
        tone={tone}
        accentColor={accentColor}
        className={handleClassName}
        data-testid={handleTestId}
        {...handleProps}
      />
      <span
        className={cn(
          'inline-flex max-w-full items-center truncate rounded-full border px-2 py-0.5 text-[10.5px] font-medium leading-none select-none',
          resolveTonePillClasses(tone),
          labelClassName,
        )}
      >
        {title}
      </span>
    </div>
  );
}
