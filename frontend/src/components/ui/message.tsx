import type * as React from 'react';
import { cn } from './cn';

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
  tooltip?: string;
  children: React.ReactNode;
}

export function MessageAction({
  tooltip,
  className,
  children,
  ...props
}: MessageActionProps): React.ReactElement {
  return (
    <span
      data-slot="message-action"
      title={tooltip}
      className={cn('inline-flex items-center', className)}
      {...props}
    >
      {children}
    </span>
  );
}
