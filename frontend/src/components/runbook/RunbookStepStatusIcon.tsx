import type * as React from 'react';

export type RunbookStepVisualState =
  | 'idle'
  | 'pending'
  | 'running'
  | 'passed'
  | 'checkpoint'
  | 'waiting_choice'
  | 'failed'
  | 'skipped'
  | 'disabled';

export interface RunbookStepStatusIconProps {
  state: RunbookStepVisualState;
  warn?: boolean;
  size?: 15 | 16;
  className?: string;
}

export function RunbookStepStatusIcon({
  state,
  warn = false,
  size = 16,
  className = '',
}: RunbookStepStatusIconProps): React.ReactElement {
  const sizeCls = size === 15 ? 'h-[15px] w-[15px]' : 'h-4 w-4';
  const baseCls = `${sizeCls} shrink-0 ${className}`.trim();

  if (state === 'running') {
    return (
      <svg
        className={`rh-spin ${baseCls} text-[var(--rh-text-primary)]`}
        viewBox="0 0 16 16"
        fill="none"
        aria-hidden="true"
      >
        <circle
          cx="8"
          cy="8"
          r="6"
          stroke="currentColor"
          strokeOpacity="0.2"
          strokeWidth="1.75"
        />
        <path
          d="M14 8a6 6 0 0 0-6-6"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
        />
      </svg>
    );
  }

  if (state === 'passed' || state === 'checkpoint') {
    if (warn) {
      return (
        <svg
          className={`${baseCls} text-[var(--rh-warning)]`}
          viewBox="0 0 16 16"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          aria-hidden="true"
        >
          <circle cx="8" cy="8" r="6.2" />
          <path d="M8 5v3.5M8 11h.01" strokeLinecap="round" />
        </svg>
      );
    }
    return (
      <svg
        className={`${baseCls} text-[var(--rh-success)]`}
        viewBox="0 0 16 16"
        fill="none"
        aria-hidden="true"
      >
        <circle cx="8" cy="8" r="6.8" fill="currentColor" fillOpacity="0.14" />
        <path
          d="M5.2 8.2l1.9 1.9 3.8-4"
          stroke="currentColor"
          strokeWidth="1.65"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    );
  }

  if (state === 'waiting_choice') {
    return (
      <span
        className={`inline-flex ${baseCls} items-center justify-center`}
        aria-hidden="true"
      >
        <span className="h-2.5 w-2.5 rounded-full bg-[var(--rh-warning)]" />
      </span>
    );
  }

  if (state === 'failed') {
    return (
      <svg
        className={`${baseCls} text-[var(--rh-danger)]`}
        viewBox="0 0 16 16"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.65"
        aria-hidden="true"
      >
        <circle cx="8" cy="8" r="6.2" />
        <path d="M5.8 5.8l4.4 4.4M10.2 5.8l-4.4 4.4" strokeLinecap="round" />
      </svg>
    );
  }

  if (state === 'skipped' || state === 'disabled') {
    return (
      <span
        className={`inline-block ${baseCls} rounded-full border border-dashed border-[var(--rh-border-strong)]`}
        aria-hidden="true"
      />
    );
  }

  return (
    <span
      className={`inline-block ${baseCls} rounded-full border border-[var(--rh-border-default)]`}
      aria-hidden="true"
    />
  );
}
