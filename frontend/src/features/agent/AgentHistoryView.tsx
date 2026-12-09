import {
  ArchiveIcon,
  CheckIcon,
  DownloadIcon,
  ExternalLinkIcon,
  GitForkIcon,
  PencilIcon,
  PinIcon,
  SearchIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, Badge, Button, Input, ScrollArea, Separator } from '@/components/ui';
import type { AgentSession, AgentSessionCategory } from '@/lib/agent-types';
import type { HostRecord } from '@/lib/bridge';
import { translate } from '@/lib/i18n';
import { AgentDateGroupHeader } from './AgentDateGroupHeader';
import {
  formatSessionTimeInGroup,
  groupAgentSessions,
  isImeComposingKeyEvent,
  useAgentSessionStore,
  useAgentStoreSelector,
  type SessionDateGroup,
  type SessionDateGroupKind,
} from './agentSessionStore';

export interface AgentHistoryViewProps {
  sessions: AgentSession[];
  runningRunsBySession?: Record<string, string>;
  hosts?: HostRecord[];
  activeSessionId: string;
  unreadCronCount: number;
  categoryFilter: 'all' | AgentSessionCategory;
  searchQuery: string;
  showArchived?: boolean;
  compacting?: boolean;
  busySessionId?: string;
  errorMessage?: string;
  locale: string;
  collapsedDateGroups?: Record<string, boolean>;
  onToggleDateGroup?: (groupId: string) => void;
  onSelectSession: (sessionId: string) => void;
  onCategoryChange: (cat: 'all' | AgentSessionCategory) => void;
  onSearchChange: (q: string) => void;
  onShowArchivedChange?: (showArchived: boolean) => void;
  onCompactActive?: () => void;
  onPinToggle: (session: AgentSession) => void;
  onRename: (sessionId: string, newTitle: string) => void;
  onArchiveToggle: (session: AgentSession) => void;
  onDelete: (sessionId: string) => void;
  onArchiveGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onUnarchiveGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onUnpinGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onDeleteGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onExport: (sessionId: string, format: 'md' | 'json') => Promise<void>;
  onJumpBack: (session: AgentSession) => string | void | Promise<string | void>;
  onDismissError?: () => void;
}

export function AgentHistoryView({
  sessions,
  runningRunsBySession = {},
  hosts = [],
  activeSessionId,
  unreadCronCount,
  categoryFilter,
  searchQuery,
  showArchived = false,
  busySessionId = '',
  errorMessage = '',
  locale,
  collapsedDateGroups,
  onToggleDateGroup,
  onSelectSession,
  onCategoryChange,
  onSearchChange,
  onShowArchivedChange,
  onPinToggle,
  onRename,
  onArchiveToggle,
  onDelete,
  onArchiveGroup,
  onUnarchiveGroup,
  onUnpinGroup,
  onDeleteGroup,
  onExport,
  onJumpBack,
  onDismissError,
}: AgentHistoryViewProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const store = useAgentSessionStore();
  const storeCollapsedDateGroups = useAgentStoreSelector(store, (s) => s.collapsedDateGroups);
  const effectiveCollapsedDateGroups = collapsedDateGroups ?? storeCollapsedDateGroups;
  const trimmedSearch = searchQuery.trim();
  const isSearchActive = trimmedSearch.length > 0;
  const [selectedId, setSelectedId] = useState(activeSessionId || sessions[0]?.id || '');
  const [editingRowKey, setEditingRowKey] = useState('');
  const [renameDraft, setRenameDraft] = useState('');
  const [renameOrigTitle, setRenameOrigTitle] = useState('');
  const [confirmDeleteRowKey, setConfirmDeleteRowKey] = useState('');
  const [notice, setNotice] = useState('');
  const [searchCollapsedOverrides, setSearchCollapsedOverrides] = useState<Record<string, boolean>>(
    {},
  );

  useEffect(() => {
    setSearchCollapsedOverrides({});
  }, [trimmedSearch]);

  const handleToggleDateGroup = useCallback(
    (groupId: string) => {
      if (isSearchActive) {
        setSearchCollapsedOverrides((prev) => ({
          ...prev,
          [groupId]: !prev[groupId],
        }));
        return;
      }
      if (onToggleDateGroup) {
        onToggleDateGroup(groupId);
      } else {
        store.toggleDateGroupCollapsed(groupId);
      }
    },
    [isSearchActive, onToggleDateGroup, store],
  );

  useEffect(() => {
    if (activeSessionId) {
      setSelectedId(activeSessionId);
    }
  }, [activeSessionId]);

  const targetSessionId =
    selectedId && sessions.some((s) => s.id === selectedId)
      ? selectedId
      : activeSessionId && sessions.some((s) => s.id === activeSessionId)
        ? activeSessionId
        : sessions[0]?.id || '';

  const categories: Array<{ id: 'all' | AgentSessionCategory; label: string; count?: number }> = [
    { id: 'all', label: t('core.agent.history.catAll') },
    { id: 'manual', label: t('core.agent.history.catManual') },
    { id: 'setup', label: t('core.agent.history.catSetup') },
    { id: 'cron_report', label: t('core.agent.history.catCron'), count: unreadCronCount },
    { id: 'auto_diag', label: t('core.agent.history.catDiag') },
    { id: 'multihost', label: t('core.agent.history.catMultihost') },
  ];

  const hostNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const h of hosts) {
      map.set(h.id, h.name || h.host || h.id);
    }
    return map;
  }, [hosts]);

  const hideQuickAccess = isSearchActive || showArchived;
  const grouped = useMemo(
    () =>
      groupAgentSessions(sessions, new Date(), {
        includeRecent: !hideQuickAccess,
        includeEmptyPinned: !hideQuickAccess,
      }),
    [sessions, hideQuickAccess],
  );
  const isQuickAccessGroup = (kind: SessionDateGroupKind): boolean =>
    kind === 'pinned' || kind === 'recent';

  const catLabel = (cat: AgentSessionCategory) => {
    switch (cat) {
      case 'setup':
        return t('core.agent.history.catSetup');
      case 'cron_report':
        return t('core.agent.history.catCron');
      case 'auto_diag':
        return t('core.agent.history.catDiag');
      case 'multihost':
        return t('core.agent.history.catMultihost');
      default:
        return t('core.agent.history.catManual');
    }
  };

  const commitCardRename = (sid: string) => {
    const trimmed = renameDraft.trim();
    if (trimmed && trimmed !== renameOrigTitle) {
      onRename(sid, trimmed);
    }
    setEditingRowKey('');
  };

  const cancelCardRename = () => {
    setEditingRowKey('');
    setRenameDraft('');
    setRenameOrigTitle('');
  };

  const renderCard = (s: AgentSession, grp: SessionDateGroup) => {
    const isRecent = grp.kind === 'recent';
    const rowKey = `${grp.id}:${s.id}`;
    const isSel = s.id === targetSessionId;
    const isRenaming = editingRowKey === rowKey;
    const isConfirmingDelete = confirmDeleteRowKey === rowKey;
    const showActions = isSel || isConfirmingDelete || isRenaming;
    const isBusy = busySessionId === s.id;
    const isRunning = Boolean(runningRunsBySession[s.id] || s.activeRunId);
    const localTime = formatSessionTimeInGroup(s.updatedAt || s.createdAt, grp.kind);
    const pinLabel = s.pinned ? t('core.agent.history.unpin') : t('core.agent.history.pin');
    const pinBtnTestId = isRecent
      ? `agent-recent-pin-btn-${s.id}`
      : `agent-session-pin-btn-${s.id}`;

    return (
      <div
        key={rowKey}
        data-testid={isRecent ? `agent-history-recent-item-${s.id}` : `agent-history-card-${s.id}`}
        onClick={() => {
          if (isRenaming || isConfirmingDelete) return;
          setSelectedId(s.id);
          onSelectSession(s.id);
        }}
        className={`group flex cursor-pointer flex-col gap-1.5 rounded-[var(--rh-radius-md)] border p-2.5 text-[12px] transition-colors ${
          isSel
            ? 'border-[var(--rh-agent-border)] bg-[var(--rh-agent-soft)]/70'
            : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 hover:border-[var(--rh-border-default)]'
        }`}
      >
        <div className="flex items-start justify-between gap-1.5">
          {isRenaming ? (
            <div
              className="flex flex-1 items-center gap-1"
              onClick={(e) => e.stopPropagation()}
            >
              <Input
                autoFocus
                disabled={isBusy}
                aria-label={t('core.agent.history.renameInputLabel')}
                data-testid={
                  isRecent
                    ? `agent-history-recent-rename-input-${s.id}`
                    : `agent-history-rename-input-${s.id}`
                }
                value={renameDraft}
                onChange={(e) => setRenameDraft(e.target.value)}
                onBlur={() => commitCardRename(s.id)}
                onKeyDown={(e) => {
                  if (isImeComposingKeyEvent(e)) return;
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    e.stopPropagation();
                    commitCardRename(s.id);
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    e.stopPropagation();
                    cancelCardRename();
                  }
                }}
                className="h-6 text-[11.5px]"
              />
              <Button
                size="icon"
                variant="ghost"
                disabled={isBusy}
                aria-label={`${t('core.agent.history.saveRename')} ${s.id}`}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => commitCardRename(s.id)}
                className="h-6 w-6 shrink-0 text-[var(--rh-success)]"
              >
                <CheckIcon className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
              <Button
                size="icon"
                variant="ghost"
                disabled={isBusy}
                aria-label={t('core.agent.drawer.cancelRename')}
                data-testid={
                  isRecent
                    ? `agent-history-recent-rename-cancel-${s.id}`
                    : `agent-history-rename-cancel-${s.id}`
                }
                onMouseDown={(e) => e.preventDefault()}
                onClick={cancelCardRename}
                className="h-6 w-6 shrink-0"
              >
                <XIcon className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            </div>
          ) : (
            <button
              type="button"
              aria-label={`${t('core.agent.history.openSession')} ${s.title}`}
              className="min-w-0 flex-1 cursor-pointer text-left font-medium text-[var(--rh-text-primary)] hover:underline"
              onClick={(e) => {
                e.stopPropagation();
                setSelectedId(s.id);
                onSelectSession(s.id);
              }}
            >
              <span className="line-clamp-2 break-words">{s.title}</span>
            </button>
          )}
          <div className="flex shrink-0 items-center gap-1">
            {isRunning && (
              <Badge
                variant="agent"
                data-testid={
                  isRecent ? `agent-history-recent-running-${s.id}` : `agent-history-running-${s.id}`
                }
                className="gap-1"
              >
                <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-[var(--rh-agent)]" />
                <span>{t('agent.sidebar.runningBadge')}</span>
              </Badge>
            )}
            {s.parentSessionId && (
              <Badge
                variant="neutral"
                data-testid={
                  isRecent ? `agent-history-recent-fork-${s.id}` : `agent-history-fork-${s.id}`
                }
                className="gap-0.5"
              >
                <GitForkIcon className="h-2.5 w-2.5" aria-hidden="true" />
                <span>{t('agent.sidebar.forkedBadge')}</span>
              </Badge>
            )}
            {s.unread && <Badge variant="warning">{t('core.agent.history.unreadBadge')}</Badge>}
            <Badge variant="neutral">{catLabel(s.category)}</Badge>
            <button
              type="button"
              disabled={isBusy}
              aria-label={pinLabel}
              title={pinLabel}
              data-testid={pinBtnTestId}
              onClick={(e) => {
                e.stopPropagation();
                if (isBusy) return;
                onPinToggle(s);
              }}
              className={`inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded transition-opacity hover:bg-[var(--rh-bg-muted)] disabled:pointer-events-none disabled:opacity-40 ${
                s.pinned
                  ? 'text-[var(--rh-brand-text)] opacity-85 hover:opacity-100'
                  : 'pointer-events-none text-[var(--rh-text-muted)] opacity-0 hover:text-[var(--rh-text-primary)] group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100 focus-visible:pointer-events-auto focus-visible:opacity-100'
              }`}
            >
              <PinIcon
                className={s.pinned ? 'h-3 w-3 fill-current' : 'h-3 w-3'}
                aria-hidden="true"
              />
            </button>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-1 text-[10.5px] text-[var(--rh-text-muted)]">
          <span className="flex items-center gap-1">
            {localTime && <span className="mono tnum">{localTime}</span>}
            <span>
              {localTime ? '· ' : ''}
              {s.messageCount} {t('core.agent.history.msgsUnit')}
            </span>
          </span>
          {s.hostIds.length > 0 && (
            <span className="truncate" style={{ fontFamily: 'var(--rh-font-sans)' }}>
              @{s.hostIds.map((hid) => hostNameById.get(hid) ?? hid).join(', @')}
            </span>
          )}
        </div>

        <div
          onClick={(e) => e.stopPropagation()}
          className={`flex flex-wrap items-center justify-between gap-1 transition-all ${
            showActions
              ? 'max-h-16 border-t border-[var(--rh-border-subtle)]/70 pt-1.5 opacity-100 pointer-events-auto'
              : 'pointer-events-none max-h-0 overflow-hidden border-t-0 pt-0 opacity-0 group-focus-within:pointer-events-auto group-focus-within:max-h-16 group-focus-within:border-t group-focus-within:border-[var(--rh-border-subtle)]/70 group-focus-within:pt-1.5 group-focus-within:opacity-100 group-hover:pointer-events-auto group-hover:max-h-16 group-hover:border-t group-hover:border-[var(--rh-border-subtle)]/70 group-hover:pt-1.5 group-hover:opacity-100'
          }`}
        >
          <div className="flex flex-wrap items-center gap-0.5">
            {(s.hostIds.length > 0 || s.workflowId) && (
              <Button
                size="xs"
                variant="ghost"
                aria-label={`${t('core.agent.history.jumpBack')} ${s.id}`}
                data-testid={
                  isRecent ? `agent-history-recent-jump-${s.id}` : `agent-history-jump-${s.id}`
                }
                onClick={() => {
                  void Promise.resolve(onJumpBack(s)).then((warn) => {
                    if (warn) setNotice(warn);
                  });
                }}
                className="h-5 px-1.5 text-[10.5px]"
              >
                <ExternalLinkIcon className="h-3 w-3" />
                {t('core.agent.history.jumpBack')}
              </Button>
            )}
            <Button
              size="xs"
              variant="ghost"
              disabled={isBusy}
              aria-label={`${pinLabel} ${s.id}`}
              data-testid={
                isRecent ? `agent-history-recent-pin-${s.id}` : `agent-history-pin-${s.id}`
              }
              onClick={() => onPinToggle(s)}
              className="h-5 px-1.5 text-[10.5px]"
            >
              <PinIcon className="h-3 w-3" />
              {pinLabel}
            </Button>
            <Button
              size="xs"
              variant="ghost"
              disabled={isBusy}
              aria-label={`${t('core.agent.history.rename')} ${s.id}`}
              data-testid={
                isRecent
                  ? `agent-history-recent-rename-btn-${s.id}`
                  : `agent-history-rename-btn-${s.id}`
              }
              onClick={() => {
                setEditingRowKey(rowKey);
                setRenameDraft(s.title);
                setRenameOrigTitle(s.title);
              }}
              className="h-5 px-1.5 text-[10.5px]"
            >
              <PencilIcon className="h-3 w-3" />
              {t('core.agent.history.rename')}
            </Button>
            <Button
              size="xs"
              variant="ghost"
              disabled={isBusy}
              aria-label={`${s.archived ? t('core.agent.history.unarchive') : t('core.agent.history.archive')} ${s.id}`}
              data-testid={
                isRecent ? `agent-history-recent-archive-${s.id}` : `agent-history-archive-${s.id}`
              }
              onClick={() => onArchiveToggle(s)}
              className="h-5 px-1.5 text-[10.5px]"
            >
              <ArchiveIcon className="h-3 w-3" />
              {s.archived ? t('core.agent.history.unarchive') : t('core.agent.history.archive')}
            </Button>
          </div>

          <div className="flex items-center gap-0.5">
            {isConfirmingDelete ? (
              <>
                <Button
                  size="xs"
                  variant="danger"
                  disabled={isBusy}
                  aria-label={`${t('core.agent.history.confirmDelete')} ${s.id}`}
                  data-testid={
                    isRecent
                      ? `agent-history-recent-delete-confirm-${s.id}`
                      : `agent-history-delete-confirm-${s.id}`
                  }
                  onClick={() => {
                    setConfirmDeleteRowKey('');
                    onDelete(s.id);
                  }}
                  className="h-5 px-1.5 text-[10.5px]"
                >
                  {t('core.agent.history.confirmDelete')}
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={`${t('core.agent.history.cancelDelete')} ${s.id}`}
                  onClick={() => setConfirmDeleteRowKey('')}
                  className="h-5 px-1.5 text-[10.5px]"
                >
                  {t('core.agent.history.cancelDelete')}
                </Button>
              </>
            ) : (
              <>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={`${t('core.agent.history.exportMd')} ${s.id}`}
                  data-testid={
                    isRecent
                      ? `agent-history-recent-export-md-${s.id}`
                      : isSel
                        ? 'agent-history-export-md'
                        : `agent-history-export-md-${s.id}`
                  }
                  onClick={() => void onExport(s.id, 'md')}
                  className="h-5 px-1.5 text-[10.5px]"
                >
                  <DownloadIcon className="h-3 w-3" />
                  <span className="mono">{t('core.agent.history.exportMdShort')}</span>
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={`${t('core.agent.history.exportJson')} ${s.id}`}
                  data-testid={
                    isRecent
                      ? `agent-history-recent-export-json-${s.id}`
                      : isSel
                        ? 'agent-history-export-json'
                        : `agent-history-export-json-${s.id}`
                  }
                  onClick={() => void onExport(s.id, 'json')}
                  className="h-5 px-1.5 text-[10.5px]"
                >
                  <span className="mono">{t('core.agent.history.exportJsonShort')}</span>
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={`${t('core.agent.history.delete')} ${s.id}`}
                  data-testid={
                    isRecent
                      ? `agent-history-recent-delete-${s.id}`
                      : isSel
                        ? 'agent-history-delete-btn'
                        : `agent-history-delete-${s.id}`
                  }
                  onClick={() => setConfirmDeleteRowKey(rowKey)}
                  className="h-5 px-1.5 text-[10.5px] text-[var(--rh-danger)] hover:bg-[var(--rh-danger-soft)]"
                >
                  <Trash2Icon className="h-3 w-3" />
                </Button>
              </>
            )}
          </div>
        </div>
      </div>
    );
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col" data-testid="agent-history-view">
      <div className="flex flex-col gap-2 border-b border-[var(--rh-border-subtle)] p-2.5">
        <div className="relative flex min-w-0 items-center">
          <SearchIcon className="pointer-events-none absolute left-2 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
          <Input
            aria-label={t('core.agent.history.searchPlaceholder')}
            data-testid="agent-history-search-input"
            placeholder={t('core.agent.history.searchPlaceholder')}
            value={searchQuery}
            onChange={(e) => onSearchChange(e.target.value)}
            className="h-7 pr-7 pl-7 text-[11.5px]"
          />
          {searchQuery && (
            <button
              type="button"
              aria-label={t('agent.sidebar.clearSearch')}
              data-testid="agent-history-search-clear-btn"
              onClick={() => onSearchChange('')}
              className="absolute right-1.5 inline-flex h-4 w-4 cursor-pointer items-center justify-center rounded text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]"
            >
              <XIcon className="h-3 w-3" aria-hidden="true" />
            </button>
          )}
        </div>

        <div
          className="flex flex-wrap gap-1"
          role="tablist"
          aria-label={t('core.agent.history.filterLabel')}
        >
          {categories.map((c) => {
            const active = categoryFilter === c.id && !showArchived;
            return (
              <button
                key={c.id}
                type="button"
                role="tab"
                aria-selected={active}
                aria-label={c.label}
                data-testid={`agent-history-cat-${c.id}`}
                onClick={() => {
                  onShowArchivedChange?.(false);
                  onCategoryChange(c.id);
                }}
                className={`inline-flex h-6 cursor-pointer items-center gap-1 rounded-full px-2.5 text-[11px] font-medium transition-colors ${
                  active
                    ? 'bg-[var(--rh-agent-soft)] text-[var(--rh-agent-text)]'
                    : 'bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                <span>{c.label}</span>
                {typeof c.count === 'number' && c.count > 0 && (
                  <Badge variant="warning" className="mono px-1 py-0 text-[9.5px]">
                    {c.count}
                  </Badge>
                )}
              </button>
            );
          })}
          {onShowArchivedChange && (
            <button
              type="button"
              role="tab"
              aria-selected={showArchived}
              aria-label={t('core.agent.history.archivedFilter')}
              data-testid="agent-history-cat-archived"
              onClick={() => onShowArchivedChange(!showArchived)}
              className={`inline-flex h-6 cursor-pointer items-center gap-1 rounded-full px-2.5 text-[11px] font-medium transition-colors ${
                showArchived
                  ? 'bg-[var(--rh-agent-soft)] text-[var(--rh-agent-text)]'
                  : 'bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]'
              }`}
            >
              <ArchiveIcon className="h-3 w-3" />
              <span>{t('core.agent.history.archivedFilter')}</span>
            </button>
          )}
        </div>
      </div>

      {errorMessage && (
        <div className="px-2.5 pt-2">
          <Alert
            variant="danger"
            className="flex items-center justify-between gap-2 py-1.5 pr-1.5 pl-2.5 text-[11.5px]"
            data-testid="agent-history-error"
          >
            <span className="min-w-0 truncate">{errorMessage}</span>
            {onDismissError && (
              <button
                type="button"
                aria-label={t('agent.drawer.dismiss')}
                onClick={onDismissError}
                className="inline-flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded hover:bg-black/10"
              >
                <XIcon className="h-3 w-3" aria-hidden="true" />
              </button>
            )}
          </Alert>
        </div>
      )}

      {notice && (
        <div className="px-2.5 pt-2">
          <Alert
            variant="warning"
            className="flex items-center justify-between gap-2 py-1.5 pr-1.5 pl-2.5 text-[11.5px]"
            data-testid="agent-history-notice"
          >
            <span className="min-w-0 truncate">{notice}</span>
            <button
              type="button"
              aria-label={t('agent.drawer.dismiss')}
              onClick={() => setNotice('')}
              className="inline-flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded hover:bg-black/10"
            >
              <XIcon className="h-3 w-3" aria-hidden="true" />
            </button>
          </Alert>
        </div>
      )}

      <ScrollArea className="min-h-0 flex-1">
        <div className="flex flex-col gap-2.5 p-2.5">
          {grouped.length === 0 ? (
            <div
              className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-4 text-center text-[12px] text-[var(--rh-text-muted)]"
              data-testid="agent-history-empty"
            >
              {t('core.agent.history.empty')}
            </div>
          ) : (
            grouped.map((grp, idx) => {
              const isCollapsed = isSearchActive
                ? Boolean(searchCollapsedOverrides[grp.id])
                : Boolean(effectiveCollapsedDateGroups[grp.id]);
              const hasRunning = grp.items.some((s) =>
                Boolean(runningRunsBySession[s.id] || s.activeRunId),
              );
              const hasUnread = grp.items.some((s) => Boolean(s.unread));
              const prevIsQuickAccess = idx > 0 && isQuickAccessGroup(grouped[idx - 1].kind);
              const curIsQuickAccess = isQuickAccessGroup(grp.kind);
              const showTopDivider = idx > 0 && !curIsQuickAccess && prevIsQuickAccess;
              const showSeparator =
                idx > 0 && !showTopDivider && !(curIsQuickAccess && prevIsQuickAccess);
              return (
                <div
                  key={grp.id}
                  className="flex flex-col gap-1.5"
                  data-testid={`agent-history-group-${grp.id}`}
                  data-group-kind={grp.kind}
                >
                  {showSeparator && <Separator />}
                  <AgentDateGroupHeader
                    group={grp}
                    isCollapsed={isCollapsed}
                    hasRunning={hasRunning}
                    hasUnread={hasUnread}
                    runningRunsBySession={runningRunsBySession}
                    locale={locale}
                    variant="history"
                    showTopDivider={showTopDivider}
                    onToggle={() => handleToggleDateGroup(grp.id)}
                    onArchiveGroup={onArchiveGroup}
                    onUnarchiveGroup={onUnarchiveGroup}
                    onUnpinGroup={onUnpinGroup}
                    onDeleteGroup={onDeleteGroup}
                  />
                  {!isCollapsed &&
                    (grp.kind === 'pinned' && grp.items.length === 0 ? (
                      <div
                        data-testid="agent-history-pinned-empty"
                        title={t('agent.history.pinnedEmpty')}
                        className="truncate rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-[11px] text-[var(--rh-text-muted)]"
                      >
                        {t('agent.history.pinnedEmpty')}
                      </div>
                    ) : (
                      grp.items.map((s) => renderCard(s, grp))
                    ))}
                </div>
              );
            })
          )}
        </div>
      </ScrollArea>
    </div>
  );
}
