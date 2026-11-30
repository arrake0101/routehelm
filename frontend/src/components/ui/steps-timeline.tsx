import { AlertCircleIcon, CheckIcon, Loader2Icon } from 'lucide-react';
import type * as React from 'react';
import { cn } from './cn';
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from './collapsible';

export type StepStatus = 'pending' | 'running' | 'completed' | 'error';

export interface StepsTimelineProps extends React.HTMLAttributes<HTMLOListElement> {
  children: React.ReactNode;
}

export function StepsTimeline({
  children,
  className,
  ...props
}: StepsTimelineProps): React.ReactElement {
  return (
    <ol
      data-slot="steps-timeline"
      className={cn('m-0 flex min-w-0 w-full max-w-full list-none flex-col p-0', className)}
      {...props}
    >
      {children}
    </ol>
  );
}

export interface StepsTimelineItemProps extends React.HTMLAttributes<HTMLLIElement> {
  /** Visual state of the timeline status rail and connector */
  status?: StepStatus;
  /** Hide the downward vertical connector bar on the final step */
  isLast?: boolean;
  /** Custom node icon; defaults to a crisp status indicator */
  icon?: React.ReactNode;
  children: React.ReactNode;
}

const NODE_TONE: Record<StepStatus, string> = {
  pending: 'bg-[var(--rh-bg-muted)] text-[var(--rh-text-muted)]',
  running:
    'bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)] ring-1 ring-[var(--rh-primary-border)]',
  completed: 'bg-[var(--rh-success-soft)] text-[var(--rh-success)]',
  error:
    'bg-[var(--rh-danger-soft)] text-[var(--rh-danger)] ring-1 ring-[var(--rh-danger-border)]',
};

const CONNECTOR_TONE: Record<StepStatus, string> = {
  pending: 'bg-[var(--rh-border-subtle)]',
  running: 'bg-[var(--rh-primary-border)]',
  completed: 'bg-[var(--rh-border-default)]/85',
  error: 'bg-[var(--rh-danger-border)]/85',
};

function DefaultStepIcon({ status }: { status: StepStatus }): React.ReactElement {
  switch (status) {
    case 'running':
      return (
        <Loader2Icon
          className="h-2.5 w-2.5 animate-spin motion-reduce:animate-none"
          aria-hidden="true"
        />
      );
    case 'completed':
      return <CheckIcon className="h-2.5 w-2.5 stroke-[2.5]" aria-hidden="true" />;
    case 'error':
      return <AlertCircleIcon className="h-2.5 w-2.5" aria-hidden="true" />;
    default:
      return <span className="h-1.5 w-1.5 rounded-full bg-current" aria-hidden="true" />;
  }
}

export function StepsTimelineItem({
  status = 'completed',
  isLast = false,
  icon,
  children,
  className,
  ...props
}: StepsTimelineItemProps): React.ReactElement {
  return (
    <li
      data-slot="steps-timeline-item"
      data-step-status={status}
      className={cn(
        'relative flex min-w-0 w-full max-w-full gap-2',
        !isLast && 'pb-2',
        className,
      )}
      {...props}
    >
      <div
        data-slot="steps-timeline-rail"
        className="relative flex w-4 shrink-0 flex-col items-center self-stretch"
        aria-hidden="true"
      >
        <span
          className={cn(
            'relative z-[1] mt-[3px] flex h-4 w-4 shrink-0 items-center justify-center rounded-full transition-colors',
            NODE_TONE[status],
          )}
        >
          {icon ?? <DefaultStepIcon status={status} />}
        </span>
        {!isLast && (
          <span
            data-slot="steps-timeline-connector"
            className={cn('mt-1 min-h-[8px] w-px flex-1 rounded-full', CONNECTOR_TONE[status])}
          />
        )}
      </div>
      <div className="flex min-w-0 flex-1 flex-col gap-1 overflow-hidden">{children}</div>
    </li>
  );
}

export interface StepsTimelineHeaderProps extends React.HTMLAttributes<HTMLDivElement> {
  children: React.ReactNode;
}

export function StepsTimelineHeader({
  children,
  className,
  ...props
}: StepsTimelineHeaderProps): React.ReactElement {
  return (
    <div
      data-slot="steps-timeline-header"
      className={cn('flex min-w-0 w-full max-w-full items-center gap-1.5', className)}
      {...props}
    >
      {children}
    </div>
  );
}

export interface StepsTimelineContentProps extends React.HTMLAttributes<HTMLDivElement> {
  children: React.ReactNode;
}

export function StepsTimelineContent({
  children,
  className,
  ...props
}: StepsTimelineContentProps): React.ReactElement {
  return (
    <div
      data-slot="steps-timeline-content"
      className={cn('flex min-w-0 w-full max-w-full flex-col gap-1 overflow-hidden', className)}
      {...props}
    >
      {children}
    </div>
  );
}

export interface StepsTimelineSectionProps {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  trigger: React.ReactNode;
  triggerClassName?: string;
  triggerAriaLabel?: string;
  triggerTestId?: string;
  children: React.ReactNode;
  className?: string;
}

export function StepsTimelineSection({
  open,
  defaultOpen = false,
  onOpenChange,
  trigger,
  triggerClassName,
  triggerAriaLabel,
  triggerTestId,
  children,
  className,
}: StepsTimelineSectionProps): React.ReactElement {
  return (
    <Collapsible open={open} defaultOpen={defaultOpen} onOpenChange={onOpenChange}>
      <div
        data-slot="steps-timeline-section"
        className={cn('min-w-0 w-full max-w-full overflow-hidden', className)}
      >
        <CollapsibleTrigger
          aria-label={triggerAriaLabel}
          data-testid={triggerTestId}
          className={cn(
            'flex w-full min-w-0 items-center justify-between gap-2 text-left',
            triggerClassName,
          )}
        >
          {trigger}
        </CollapsibleTrigger>
        <CollapsiblePanel>
          <div className="min-w-0 w-full max-w-full overflow-hidden">{children}</div>
        </CollapsiblePanel>
      </div>
    </Collapsible>
  );
}
