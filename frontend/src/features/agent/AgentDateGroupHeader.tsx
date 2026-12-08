import { ChevronDownIcon, ChevronRightIcon, ClockIcon, PinIcon } from 'lucide-react';
import type * as React from 'react';
import { memo } from 'react';
import { translate } from '@/lib/i18n';
import type { SessionDateGroup } from './agentSessionStore';

export interface AgentDateGroupHeaderProps {
  group: SessionDateGroup;
  isCollapsed: boolean;
  hasRunning: boolean;
  hasUnread: boolean;
  locale: string;
  variant?: 'sidebar' | 'history';
  showTopDivider?: boolean;
  onToggle: () => void;
}

function labelForDateGroup(group: SessionDateGroup, locale: string): string {
  switch (group.kind) {
    case 'pinned':
      return translate(locale, 'agent.sidebar.groupPinned');
    case 'recent':
      return translate(locale, 'agent.history.recent');
    case 'today':
      return translate(locale, 'core.agent.history.today');
    case 'yesterday':
      return translate(locale, 'agent.sidebar.groupYesterday');
    case 'date':
      return group.dateKey ?? group.id;
    default:
      return translate(locale, 'core.agent.history.earlier');
  }
}

function AgentDateGroupHeaderImpl({
  group,
  isCollapsed,
  hasRunning,
  hasUnread,
  locale,
  variant = 'sidebar',
  showTopDivider = false,
  onToggle,
}: AgentDateGroupHeaderProps): React.ReactElement {
  const label = labelForDateGroup(group, locale);
  const shortDateSuffix =
    (group.kind === 'today' || group.kind === 'yesterday') && group.dateKey
      ? group.dateKey.slice(5)
      : '';
  const showActivityDot = isCollapsed && (hasRunning || hasUnread);
  const activityTitle = hasRunning
    ? translate(locale, 'agent.sidebar.runningBadge')
    : translate(locale, 'core.agent.history.unreadBadge');

  const headerButton = (
    <button
      type="button"
      aria-expanded={!isCollapsed}
      title={group.dateKey}
      data-testid={`agent-date-group-toggle-${group.id}`}
      onClick={onToggle}
      className={`flex w-full cursor-pointer items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] text-left font-semibold tracking-[0.01em] text-[var(--rh-text-muted)] transition-colors hover:bg-[var(--rh-bg-muted)]/60 hover:text-[var(--rh-text-secondary)] ${
        variant === 'history' ? 'px-1 py-1 text-[11px]' : 'px-1.5 py-1 text-[10.5px]'
      }`}
    >
      <span className="flex min-w-0 items-center gap-1">
        {isCollapsed ? (
          <ChevronRightIcon className="h-3 w-3 shrink-0 opacity-75" aria-hidden="true" />
        ) : (
          <ChevronDownIcon className="h-3 w-3 shrink-0 opacity-75" aria-hidden="true" />
        )}
        {group.kind === 'pinned' && (
          <PinIcon
            className="h-3 w-3 shrink-0 text-[var(--rh-brand-text)] opacity-85"
            aria-hidden="true"
          />
        )}
        {group.kind === 'recent' && (
          <ClockIcon className="h-3 w-3 shrink-0 opacity-80" aria-hidden="true" />
        )}
        {group.kind === 'date' ? (
          <span className="mono tnum truncate">{label}</span>
        ) : (
          <>
            <span className="truncate">{label}</span>
            {shortDateSuffix && (
              <span className="mono tnum shrink-0 text-[10px] font-normal text-[var(--rh-text-muted)]/80">
                {shortDateSuffix}
              </span>
            )}
          </>
        )}
      </span>
      <span className="flex shrink-0 items-center gap-1.5">
        {showActivityDot && (
          <span
            data-testid={`agent-date-group-activity-${group.id}`}
            data-activity-kind={hasRunning ? 'running' : 'unread'}
            title={activityTitle}
            className={
              hasRunning
                ? 'h-1.5 w-1.5 shrink-0 animate-pulse rounded-full bg-[var(--rh-agent)]'
                : 'h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--rh-warning)]'
            }
          />
        )}
        <span
          data-testid={`agent-date-group-count-${group.id}`}
          className="mono tnum inline-flex min-w-[18px] items-center justify-center rounded-full bg-[var(--rh-bg-muted)]/80 px-1.5 text-[10px] font-medium leading-[16px] text-[var(--rh-text-muted)]"
        >
          {group.items.length}
        </span>
      </span>
    </button>
  );

  if (showTopDivider) {
    return (
      <div
        data-testid={`agent-date-group-divider-${group.id}`}
        className="mt-1 border-t border-border/50 pt-1.5"
      >
        {headerButton}
      </div>
    );
  }

  return headerButton;
}

export const AgentDateGroupHeader = memo(AgentDateGroupHeaderImpl);
AgentDateGroupHeader.displayName = 'AgentDateGroupHeader';
