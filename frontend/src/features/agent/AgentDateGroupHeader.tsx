import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ClockIcon,
  PinIcon,
  PinOffIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useMemo, useState } from 'react';
import {
  ConfirmDialog,
  ContextMenu,
  ContextMenuItem,
  ContextMenuPopup,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@/components/ui';
import { translate, translateWithFallback } from '@/lib/i18n';
import type { SessionDateGroup } from './agentSessionStore';

export interface AgentDateGroupHeaderProps {
  group: SessionDateGroup;
  isCollapsed: boolean;
  hasRunning: boolean;
  hasUnread: boolean;
  runningRunsBySession?: Record<string, string>;
  locale: string;
  variant?: 'sidebar' | 'history';
  showTopDivider?: boolean;
  onToggle: () => void;
  onArchiveGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onUnarchiveGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onUnpinGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onDeleteGroup?: (group: SessionDateGroup) => void | Promise<void>;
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

export function formatDateGroupDisplayLabel(group: SessionDateGroup, locale: string): string {
  const base = labelForDateGroup(group, locale);
  if ((group.kind === 'today' || group.kind === 'yesterday') && group.dateKey) {
    return `${base} ${group.dateKey.slice(5)}`;
  }
  return base;
}

function AgentDateGroupHeaderImpl({
  group,
  isCollapsed,
  hasRunning,
  hasUnread,
  runningRunsBySession,
  locale,
  variant = 'sidebar',
  showTopDivider = false,
  onToggle,
  onArchiveGroup,
  onUnarchiveGroup,
  onUnpinGroup,
  onDeleteGroup,
}: AgentDateGroupHeaderProps): React.ReactElement {
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const label = labelForDateGroup(group, locale);
  const fullDisplayLabel = formatDateGroupDisplayLabel(group, locale);
  const shortDateSuffix =
    (group.kind === 'today' || group.kind === 'yesterday') && group.dateKey
      ? group.dateKey.slice(5)
      : '';
  const showActivityDot = isCollapsed && (hasRunning || hasUnread);
  const activityTitle = hasRunning
    ? translate(locale, 'agent.sidebar.runningBadge')
    : translate(locale, 'core.agent.history.unreadBadge');

  const { itemCount, unarchivedCount, archivedCount, pinnedCount, runningCount } = useMemo(() => {
    let unarchived = 0;
    let archived = 0;
    let pinned = 0;
    let running = 0;
    for (const s of group.items) {
      if (s.archived) archived += 1;
      else unarchived += 1;
      if (s.pinned) pinned += 1;
      if (runningRunsBySession?.[s.id] || s.activeRunId) running += 1;
    }
    return {
      itemCount: group.items.length,
      unarchivedCount: unarchived,
      archivedCount: archived,
      pinnedCount: pinned,
      runningCount: running,
    };
  }, [group.items, runningRunsBySession]);

  const canUnpin = group.kind === 'pinned' && itemCount > 0 && Boolean(onUnpinGroup);
  const canArchive = unarchivedCount > 0 && Boolean(onArchiveGroup);
  const canUnarchive = !canArchive && archivedCount > 0 && Boolean(onUnarchiveGroup);
  const canDelete = itemCount > 0 && Boolean(onDeleteGroup);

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
          {itemCount}
        </span>
      </span>
    </button>
  );

  const handleConfirmDelete = async () => {
    if (!onDeleteGroup) return;
    setDeleteError(null);
    try {
      await onDeleteGroup(group);
      setConfirmDeleteOpen(false);
    } catch (e) {
      setDeleteError(e instanceof Error ? e.message : String(e));
    }
  };

  const wrappedHeader = (
    <>
      <ContextMenu>
        <ContextMenuTrigger render={headerButton} />
        <ContextMenuPopup data-testid={`agent-date-group-ctx-menu-${group.id}`}>
          <ContextMenuItem
            data-testid={`agent-date-group-ctx-toggle-${group.id}`}
            onClick={onToggle}
          >
            {isCollapsed ? (
              <ChevronDownIcon className="h-3.5 w-3.5 opacity-80" aria-hidden="true" />
            ) : (
              <ChevronRightIcon className="h-3.5 w-3.5 opacity-80" aria-hidden="true" />
            )}
            <span>
              {isCollapsed
                ? translateWithFallback(locale, 'agent.dateGroup.ctxExpand', '展开分组', 'Expand group')
                : translateWithFallback(
                    locale,
                    'agent.dateGroup.ctxCollapse',
                    '折叠分组',
                    'Collapse group',
                  )}
            </span>
          </ContextMenuItem>
          {canUnpin && (
            <ContextMenuItem
              data-testid={`agent-date-group-ctx-unpin-${group.id}`}
              onClick={() => void onUnpinGroup?.(group)}
            >
              <PinOffIcon className="h-3.5 w-3.5 opacity-80" aria-hidden="true" />
              <span>
                {translateWithFallback(
                  locale,
                  'agent.dateGroup.ctxUnpinAll',
                  '取消全部置顶 ({{count}})',
                  'Unpin all ({{count}})',
                  { count: itemCount },
                )}
              </span>
            </ContextMenuItem>
          )}
          {canArchive && (
            <ContextMenuItem
              data-testid={`agent-date-group-ctx-archive-${group.id}`}
              onClick={() => void onArchiveGroup?.(group)}
            >
              <ArchiveIcon className="h-3.5 w-3.5 opacity-80" aria-hidden="true" />
              <span>
                {translateWithFallback(
                  locale,
                  'agent.dateGroup.ctxArchiveAll',
                  '归档全部会话 ({{count}})',
                  'Archive all ({{count}})',
                  { count: unarchivedCount },
                )}
              </span>
            </ContextMenuItem>
          )}
          {canUnarchive && (
            <ContextMenuItem
              data-testid={`agent-date-group-ctx-unarchive-${group.id}`}
              onClick={() => void onUnarchiveGroup?.(group)}
            >
              <ArchiveRestoreIcon className="h-3.5 w-3.5 opacity-80" aria-hidden="true" />
              <span>
                {translateWithFallback(
                  locale,
                  'agent.dateGroup.ctxUnarchiveAll',
                  '取消归档全部 ({{count}})',
                  'Unarchive all ({{count}})',
                  { count: archivedCount },
                )}
              </span>
            </ContextMenuItem>
          )}
          {canDelete && (
            <>
              <ContextMenuSeparator />
              <ContextMenuItem
                variant="danger"
                data-testid={`agent-date-group-ctx-delete-${group.id}`}
                onClick={() => {
                  setDeleteError(null);
                  setConfirmDeleteOpen(true);
                }}
              >
                <Trash2Icon className="h-3.5 w-3.5" aria-hidden="true" />
                <span>
                  {translateWithFallback(
                    locale,
                    'agent.dateGroup.ctxDeleteAll',
                    '删除全部会话 ({{count}})',
                    'Delete all ({{count}})',
                    { count: itemCount },
                  )}
                </span>
              </ContextMenuItem>
            </>
          )}
        </ContextMenuPopup>
      </ContextMenu>

      {confirmDeleteOpen && (
        <ConfirmDialog
          open={confirmDeleteOpen}
          onOpenChange={(next) => {
            setConfirmDeleteOpen(next);
            if (!next) setDeleteError(null);
          }}
          title={translateWithFallback(
            locale,
            'agent.dateGroup.deleteConfirmTitle',
            '删除「{{label}}」的全部 {{count}} 条会话？',
            'Delete all {{count}} sessions in "{{label}}"?',
            { label: fullDisplayLabel, count: itemCount },
          )}
          description={translateWithFallback(
            locale,
            'agent.dateGroup.deleteConfirmDesc',
            '此操作将永久删除该分组下的全部对话与历史消息，无法恢复。',
            'This permanently deletes all conversations and message history in this group. This action cannot be undone.',
          )}
          detail={
            pinnedCount > 0 || runningCount > 0 ? (
              <div className="space-y-1">
                {pinnedCount > 0 && (
                  <div className="text-[var(--rh-warning)]">
                    {translateWithFallback(
                      locale,
                      'agent.dateGroup.deleteConfirmPinnedHint',
                      '其中包含 {{count}} 条置顶会话，也会一并删除。',
                      'Includes {{count}} pinned conversation(s), which will also be deleted.',
                      { count: pinnedCount },
                    )}
                  </div>
                )}
                {runningCount > 0 && (
                  <div className="text-[var(--rh-warning)]">
                    {translateWithFallback(
                      locale,
                      'agent.dateGroup.deleteConfirmRunningHint',
                      '其中有 {{count}} 条会话正在运行中，删除将立即中断当前输出。',
                      '{{count}} conversation(s) currently running will be interrupted.',
                      { count: runningCount },
                    )}
                  </div>
                )}
              </div>
            ) : undefined
          }
          confirmLabel={translateWithFallback(
            locale,
            'agent.dateGroup.deleteConfirmBtn',
            '删除 {{count}} 条会话',
            'Delete {{count}} sessions',
            { count: itemCount },
          )}
          cancelLabel={translateWithFallback(locale, 'core.common.cancel', '取消', 'Cancel')}
          confirmVariant="danger"
          error={deleteError}
          onConfirm={handleConfirmDelete}
          testId={`agent-date-group-delete-dialog-${group.id}`}
        />
      )}
    </>
  );

  if (showTopDivider) {
    return (
      <div
        data-testid={`agent-date-group-divider-${group.id}`}
        className="mt-1 border-t border-border/50 pt-1.5"
      >
        {wrappedHeader}
      </div>
    );
  }

  return wrappedHeader;
}

export const AgentDateGroupHeader = memo(AgentDateGroupHeaderImpl);
AgentDateGroupHeader.displayName = 'AgentDateGroupHeader';
