import type * as React from 'react';
import { cn } from './cn';
import { Tooltip, TooltipPopup, TooltipTrigger } from './tooltip';

export type MessageRole = 'user' | 'assistant';
export type MessageTurnStatus = 'waiting' | 'thinking' | 'tool-calling' | 'streaming' | 'completed';

export interface MessageProps extends React.HTMLAttributes<HTMLDivElement> {
  role?: MessageRole;
  status?: MessageTurnStatus;
}

/**
 * Message — prompt-kit composable chat turn container onto RouteHelm `--rh-*` tokens.
 */
export function Message({
  role = 'assistant',
  status = 'completed',
  className,
  ...props
}: MessageProps): React.ReactElement {
  return (
    <div
      data-slot="message"
      data-message-role={role}
      data-message-status={status}
      className={cn(
        'group flex min-w-0 max-w-full flex-col gap-2',
        role === 'user' &&
          'rounded-[10px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2.5 text-[12.5px] text-[var(--rh-text-primary)]',
        className,
      )}
      {...props}
    />
  );
}

export interface MessageContentProps extends React.HTMLAttributes<HTMLDivElement> {
  children: React.ReactNode;
}

export function MessageContent({
  className,
  children,
  ...props
}: MessageContentProps): React.ReactElement {
  return (
    <div
      data-slot="message-content"
      className={cn('min-w-0 max-w-full break-words [overflow-wrap:anywhere]', className)}
      {...props}
    >
      {children}
    </div>
  );
}

export interface MessageActionsProps extends React.HTMLAttributes<HTMLDivElement> {
  children: React.ReactNode;
}

export function MessageActions({
  className,
  children,
  ...props
}: MessageActionsProps): React.ReactElement {
  return (
    <div
      data-slot="message-actions"
      className={cn('flex min-w-0 items-center gap-0.5', className)}
      {...props}
    >
      {children}
    </div>
  );
}

export interface MessageActionProps extends React.HTMLAttributes<HTMLSpanElement> {
  tooltip?: React.ReactNode;
  side?: 'top' | 'bottom' | 'left' | 'right';
  delay?: number;
  children: React.ReactNode;
}

/**
 * MessageAction — wraps message action controls with authentic Route A Base UI Tooltip.
 */
export function MessageAction({
  tooltip,
  side = 'top',
  delay = 250,
  className,
  children,
  ...props
}: MessageActionProps): React.ReactElement {
  if (!tooltip) {
    return (
      <span
        data-slot="message-action"
        className={cn('inline-flex items-center', className)}
        {...props}
      >
        {children}
      </span>
    );
  }

  return (
    <Tooltip>
      <TooltipTrigger
        delay={delay}
        render={
          <span
            data-slot="message-action"
            className={cn('inline-flex items-center', className)}
            {...props}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipPopup side={side} sideOffset={6} className="max-w-[240px] text-[11px] leading-snug">
        {tooltip}
      </TooltipPopup>
    </Tooltip>
  );
}
