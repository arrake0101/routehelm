import {
  ArchiveIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  DownloadIcon,
  GitForkIcon,
  Loader2Icon,
  MoreHorizontalIcon,
  PanelLeftCloseIcon,
  PencilIcon,
  PinIcon,
  PlusIcon,
  SearchIcon,
  ServerIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Input,
  Menu,
  MenuItem,
  MenuPopup,
  MenuSeparator,
  MenuTrigger,
} from '@/components/ui';
import type { AgentSession, AgentSessionCategory } from '@/lib/agent-types';
import type { HostRecord } from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import { sanitizeCommercialFlowText, toStrictAsciiMono } from '@/lib/runbook-utils';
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

export interface AgentSessionSidebarProps {
  sessions: AgentSession[];
  runningRunsBySession: Record<string, string>;
  activeSessionId: string;
  loadingSessionId: string;
  unreadCronCount: number;
  categoryFilter: 'all' | AgentSessionCategory;
  searchQuery: string;
  showArchived: boolean;
  busySessionId: string;
  errorMessage: string;
  hosts: HostRecord[];
  selectedHostId: string;
  locale: string;
  isMobileOverlay?: boolean;
  collapsedDateGroups?: Record<string, boolean>;
  onToggleDateGroup?: (groupId: string) => void;
  onNewChat: () => void;
  onCollapseDesktop?: () => void;
  onCloseMobile?: () => void;
  onSelectSession: (sessionId: string) => void;
  onCategoryChange: (cat: 'all' | AgentSessionCategory) => void;
  onSearchChange: (q: string) => void;
  onShowArchivedChange: (show: boolean) => void;
  onPinToggle: (session: AgentSession) => void;
  onRename: (sessionId: string, newTitle: string) => void;
  onArchiveToggle: (session: AgentSession) => void;
  onDelete: (sessionId: string) => void;
  onArchiveGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onUnarchiveGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onUnpinGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onDeleteGroup?: (group: SessionDateGroup) => void | Promise<void>;
  onExport: (sessionId: string, format: 'md' | 'json') => Promise<void>;
  onDismissError: () => void;
  onSelectHost: (host: HostRecord) => void;
}

function extractHostMetricAscii(host: HostRecord): string {
  if (host.probeJson) {
    try {
      const parsed = JSON.parse(host.probeJson) as {
        speedtest?: {
          bestMbps?: number;
          protocols?: Array<{ multiMbps?: number; singleMbps?: number }>;
          results?: Array<{ multiMbps?: number; singleMbps?: number }>;
        };
      };
      const st = parsed?.speedtest;
      if (st) {
        if (typeof st.bestMbps === 'number' && st.bestMbps > 0) {
          return toStrictAsciiMono(`${Math.round(st.bestMbps)} Mbps`);
        }
        const list = Array.isArray(st.protocols)
          ? st.protocols
          : Array.isArray(st.results)
            ? st.results
            : [];
        let peak = 0;
        for (const item of list) {
          const val = Math.max(item?.multiMbps ?? 0, item?.singleMbps ?? 0);
          if (val > peak) peak = val;
        }
        if (peak > 0) {
          return toStrictAsciiMono(`${Math.round(peak)} Mbps`);
        }
      }
    } catch {
    }
  }
  if (typeof host.lastRttMs === 'number' && host.lastRttMs > 0) {
    return toStrictAsciiMono(`${Math.round(host.lastRttMs)} ms`);
  }
  return toStrictAsciiMono(host.host || host.id);
}

function statusDotClass(status: string): string {
  const s = (status || '').toLowerCase();
  if (s === 'online' || s === 'ok' || s === 'ready' || s === 'passed' || s === 'succeeded') {
    return 'bg-[var(--rh-success)]';
  }
  if (s === 'probing' || s === 'running' || s === 'pending' || s === 'warning') {
    return 'bg-[var(--rh-warning)]';
  }
  if (s === 'offline' || s === 'error' || s === 'failed') {
    return 'bg-[var(--rh-danger)]';
  }
  return 'bg-[var(--rh-text-muted)]';
}

function AgentSessionSidebarImpl({
  sessions,
  runningRunsBySession,
  activeSessionId,
  loadingSessionId,
  unreadCronCount,
  categoryFilter,
  searchQuery,
  showArchived,
  busySessionId,
  errorMessage,
  hosts,
  selectedHostId,
  locale,
  isMobileOverlay = false,
  collapsedDateGroups,
  onToggleDateGroup,
  onNewChat,
  onCollapseDesktop,
  onCloseMobile,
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
  onDismissError,
  onSelectHost,
}: AgentSessionSidebarProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const store = useAgentSessionStore();
  const storeCollapsedDateGroups = useAgentStoreSelector(store, (s) => s.collapsedDateGroups);
  const effectiveCollapsedDateGroups = collapsedDateGroups ?? storeCollapsedDateGroups;
  const trimmedSearch = searchQuery.trim();
  const isSearchActive = trimmedSearch.length > 0;
  const [editingRowKey, setEditingRowKey] = useState('');
  const [renameDraft, setRenameDraft] = useState('');
  const [renameOrigTitle, setRenameOrigTitle] = useState('');
  const [confirmDeleteRowKey, setConfirmDeleteRowKey] = useState('');
  const [hostsExpanded, setHostsExpanded] = useState(true);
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

  const hideQuickAccess = isSearchActive || showArchived;
  const groups = useMemo(
    () =>
      groupAgentSessions(sessions, new Date(), {
        includeRecent: !hideQuickAccess,
        includeEmptyPinned: !hideQuickAccess,
      }),
    [sessions, hideQuickAccess],
  );
  const isQuickAccessGroup = (kind: SessionDateGroupKind): boolean =>
    kind === 'pinned' || kind === 'recent';

  const categories: Array<{ id: 'all' | AgentSessionCategory; label: string; count?: number }> = [
    { id: 'all', label: t('core.agent.history.catAll') },
    { id: 'manual', label: t('core.agent.history.catManual') },
    { id: 'setup', label: t('core.agent.history.catSetup') },
    { id: 'cron_report', label: t('core.agent.history.catCron'), count: unreadCronCount },
    { id: 'auto_diag', label: t('core.agent.history.catDiag') },
  ];

  const footerSealedLabel = translateWithFallback(
    locale,
    'core.agent.convSidebar.vaultSealedFooter',
    '凭据本地加密封存',
    'Local credentials sealed',
  );
  const hostUnitLabel =
    hosts.length === 1
      ? translateWithFallback(locale, 'core.agent.convSidebar.hostUnitSingular', '台', 'host')
      : translateWithFallback(locale, 'core.agent.convSidebar.hostUnitPlural', '台', 'hosts');

  const commitInlineRename = (sid: string) => {
    const trimmed = renameDraft.trim();
    if (trimmed && trimmed !== renameOrigTitle) {
      onRename(sid, trimmed);
    }
    setEditingRowKey('');
  };

  const cancelInlineRename = () => {
    setEditingRowKey('');
    setRenameDraft('');
    setRenameOrigTitle('');
  };

  const hostTestIdPrefix = isMobileOverlay ? 'agent-workspace-mobile-host-' : 'agent-workspace-host-';

  return (
    <div
      className="flex min-h-0 flex-1 flex-col"
      data-testid={isMobileOverlay ? 'agent-session-sidebar-mobile' : 'agent-session-sidebar'}
    >
      <div className="flex shrink-0 items-center justify-between gap-1.5 px-1.5 pt-0.5 pb-2">
        <span className="truncate text-[13.5px] font-semibold tracking-[-0.01em] text-[var(--rh-text-primary)]">
          {t('agent.sidebar.sessionsTitle')}
        </span>
        <div className="flex shrink-0 items-center gap-1">
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid={isMobileOverlay ? 'agent-workspace-mobile-new-chat-btn' : 'agent-workspace-new-chat-btn'}
            onClick={onNewChat}
            className="h-7 gap-1 px-2 text-[11.5px]"
          >
            <PlusIcon className="h-3.5 w-3.5" aria-hidden="true" />
            <span>{t('core.agent.drawer.newChat')}</span>
          </Button>
          {isMobileOverlay ? (
            <Button
              type="button"
              size="icon"
              variant="ghost"
              aria-label={t('core.agent.drawer.close')}
              data-testid="agent-workspace-mobile-hosts-close"
              onClick={onCloseMobile}
              className="h-7 w-7"
            >
              <XIcon className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          ) : (
            onCollapseDesktop && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('agent.sidebar.collapse')}
                title={t('agent.sidebar.collapse')}
                data-testid="agent-workspace-sidebar-collapse-btn"
                onClick={onCollapseDesktop}
                className="h-7 w-7 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
              >
                <PanelLeftCloseIcon className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            )
          )}
        </div>
      </div>

      <div className="flex shrink-0 flex-col gap-1.5 pb-2">
        <div className="relative flex items-center">
          <SearchIcon
            className="pointer-events-none absolute left-2 h-3.5 w-3.5 text-[var(--rh-text-muted)]"
            aria-hidden="true"
          />
          <Input
            aria-label={t('agent.sidebar.searchPlaceholder')}
            data-testid={isMobileOverlay ? 'agent-sidebar-mobile-search-input' : 'agent-sidebar-search-input'}
            placeholder={t('agent.sidebar.searchPlaceholder')}
            value={searchQuery}
            onChange={(e) => onSearchChange(e.target.value)}
            className="h-7 pr-6 pl-7 text-[11.5px]"
          />
          {searchQuery && (
            <button
              type="button"
              aria-label={t('agent.sidebar.clearSearch')}
              data-testid="agent-sidebar-search-clear-btn"
              onClick={() => onSearchChange('')}
              className="absolute right-1.5 inline-flex h-4 w-4 cursor-pointer items-center justify-center rounded text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]"
            >
              <XIcon className="h-3 w-3" aria-hidden="true" />
            </button>
          )}
        </div>

        <div className="flex flex-wrap gap-1" role="tablist" aria-label={t('core.agent.history.filterLabel')}>
          {categories.map((c) => {
            const active = categoryFilter === c.id && !showArchived;
            return (
              <button
                key={c.id}
                type="button"
                role="tab"
                aria-selected={active}
                data-testid={`agent-sidebar-cat-${c.id}`}
                onClick={() => {
                  onShowArchivedChange(false);
                  onCategoryChange(c.id);
                }}
                className={`inline-flex h-5.5 cursor-pointer items-center gap-1 rounded-full px-2 text-[10.5px] font-medium transition-colors ${
                  active
                    ? 'bg-[var(--rh-agent-soft)] text-[var(--rh-agent-text)]'
                    : 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                <span>{c.label}</span>
                {typeof c.count === 'number' && c.count > 0 && (
                  <span
                    className="h-1.5 w-1.5 rounded-full bg-[var(--rh-warning)]"
                    aria-label={translate(locale, 'core.agent.drawer.unreadCronAria', { count: c.count })}
                  />
                )}
              </button>
            );
          })}
          <button
            type="button"
            role="tab"
            aria-selected={showArchived}
            data-testid="agent-sidebar-cat-archived"
            onClick={() => onShowArchivedChange(!showArchived)}
            className={`inline-flex h-5.5 cursor-pointer items-center gap-1 rounded-full px-2 text-[10.5px] font-medium transition-colors ${
              showArchived
                ? 'bg-[var(--rh-agent-soft)] text-[var(--rh-agent-text)]'
                : 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]'
            }`}
          >
            <ArchiveIcon className="h-2.5 w-2.5" aria-hidden="true" />
            <span>{t('core.agent.history.archivedFilter')}</span>
          </button>
        </div>
      </div>

      {errorMessage && (
        <div className="shrink-0 pb-2">
          <Alert
            variant="danger"
            className="flex items-center justify-between gap-1.5 py-1 pr-1.5 pl-2 text-[11px]"
            data-testid="agent-sidebar-error"
          >
            <span className="min-w-0 truncate">{errorMessage}</span>
            <button
              type="button"
              aria-label={t('agent.drawer.dismiss')}
              onClick={onDismissError}
              className="inline-flex h-4 w-4 shrink-0 cursor-pointer items-center justify-center rounded hover:bg-black/10"
            >
              <XIcon className="h-3 w-3" aria-hidden="true" />
            </button>
          </Alert>
        </div>
      )}

      <div
        className="min-h-0 flex-1 space-y-2.5 overflow-y-auto pr-0.5"
        data-testid="agent-sidebar-session-list"
      >
        {groups.length === 0 ? (
          <div
            className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]/70 px-2.5 py-3 text-center text-[11.5px] text-[var(--rh-text-muted)]"
            data-testid="agent-sidebar-empty"
          >
            {t('core.agent.history.empty')}
          </div>
        ) : (
          groups.map((grp, idx) => {
            const isCollapsed = isSearchActive
              ? Boolean(searchCollapsedOverrides[grp.id])
              : Boolean(effectiveCollapsedDateGroups[grp.id]);
            const hasRunning = grp.items.some((s) =>
              Boolean(runningRunsBySession[s.id] || s.activeRunId),
            );
            const hasUnread = grp.items.some((s) => Boolean(s.unread));
            const showTopDivider =
              idx > 0 && !isQuickAccessGroup(grp.kind) && isQuickAccessGroup(groups[idx - 1].kind);
            const isRecent = grp.kind === 'recent';
            return (
              <div
                key={grp.id}
                className="flex flex-col gap-0.5"
                data-testid={`agent-sidebar-group-${grp.id}`}
                data-group-kind={grp.kind}
              >
                <AgentDateGroupHeader
                  group={grp}
                  isCollapsed={isCollapsed}
                  hasRunning={hasRunning}
                  hasUnread={hasUnread}
                  runningRunsBySession={runningRunsBySession}
                  locale={locale}
                  variant="sidebar"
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
                      data-testid="agent-sidebar-pinned-empty"
                      title={t('agent.history.pinnedEmpty')}
                      className="truncate px-2 py-1 text-[11px] text-[var(--rh-text-muted)]"
                    >
                      {t('agent.history.pinnedEmpty')}
                    </div>
                  ) : (
                    grp.items.map((s) => {
                      const rowKey = `${grp.id}:${s.id}`;
                      const isActive = s.id === activeSessionId;
                      const isLoading = loadingSessionId === s.id;
                      const isRunning = Boolean(runningRunsBySession[s.id] || s.activeRunId);
                      const isRenaming = editingRowKey === rowKey;
                      const isConfirmingDelete = confirmDeleteRowKey === rowKey;
                      const isBusy = busySessionId === s.id;
                      const timeLabel = formatSessionTimeInGroup(s.updatedAt || s.createdAt, grp.kind);
                      const rowTestId = isRecent
                        ? `agent-recent-session-item-${s.id}`
                        : `agent-sidebar-session-${s.id}`;
                      const pinBtnTestId = isRecent
                        ? `agent-recent-pin-btn-${s.id}`
                        : `agent-session-pin-btn-${s.id}`;
                      const pinLabel = s.pinned
                        ? t('core.agent.history.unpin')
                        : t('core.agent.history.pin');

                      if (isRenaming) {
                        return (
                          <div
                            key={rowKey}
                            data-testid={rowTestId}
                            className="flex items-center gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)] bg-[var(--rh-bg-surface)] p-1"
                          >
                            <Input
                              autoFocus
                              disabled={isBusy}
                              aria-label={t('core.agent.history.renameInputLabel')}
                              data-testid={
                                isRecent
                                  ? `agent-recent-rename-input-${s.id}`
                                  : `agent-sidebar-rename-input-${s.id}`
                              }
                              value={renameDraft}
                              onChange={(e) => setRenameDraft(e.target.value)}
                              onBlur={() => commitInlineRename(s.id)}
                              onKeyDown={(e) => {
                                if (isImeComposingKeyEvent(e)) return;
                                if (e.key === 'Enter') {
                                  e.preventDefault();
                                  e.stopPropagation();
                                  commitInlineRename(s.id);
                                } else if (e.key === 'Escape') {
                                  e.preventDefault();
                                  e.stopPropagation();
                                  cancelInlineRename();
                                }
                              }}
                              className="h-6 min-w-0 flex-1 px-1.5 text-[11.5px]"
                            />
                            <Button
                              type="button"
                              size="icon"
                              variant="ghost"
                              disabled={isBusy}
                              aria-label={`${t('core.agent.history.saveRename')} ${s.id}`}
                              onMouseDown={(e) => e.preventDefault()}
                              onClick={() => commitInlineRename(s.id)}
                              className="h-6 w-6 shrink-0 text-[var(--rh-success)]"
                            >
                              <CheckIcon className="h-3 w-3" aria-hidden="true" />
                            </Button>
                            <Button
                              type="button"
                              size="icon"
                              variant="ghost"
                              disabled={isBusy}
                              aria-label={t('core.agent.drawer.cancelRename')}
                              onMouseDown={(e) => e.preventDefault()}
                              onClick={cancelInlineRename}
                              className="h-6 w-6 shrink-0"
                            >
                              <XIcon className="h-3 w-3" aria-hidden="true" />
                            </Button>
                          </div>
                        );
                      }

                      if (isConfirmingDelete) {
                        return (
                          <div
                            key={rowKey}
                            data-testid={rowTestId}
                            className="flex items-center justify-between gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] px-2 py-1.5 text-[11.5px]"
                          >
                            <span className="min-w-0 flex-1 truncate font-medium text-[var(--rh-text-primary)]">
                              {s.title}
                            </span>
                            <div className="flex shrink-0 items-center gap-1">
                              <Button
                                type="button"
                                size="xs"
                                variant="danger"
                                disabled={isBusy}
                                data-testid={
                                  isRecent
                                    ? `agent-recent-delete-confirm-${s.id}`
                                    : `agent-sidebar-delete-confirm-${s.id}`
                                }
                                onClick={() => {
                                  setConfirmDeleteRowKey('');
                                  onDelete(s.id);
                                }}
                                className="h-5.5 px-1.5 text-[10.5px]"
                              >
                                {t('core.agent.history.confirmDelete')}
                              </Button>
                              <Button
                                type="button"
                                size="xs"
                                variant="ghost"
                                onClick={() => setConfirmDeleteRowKey('')}
                                className="h-5.5 px-1.5 text-[10.5px]"
                              >
                                {t('core.agent.history.cancelDelete')}
                              </Button>
                            </div>
                          </div>
                        );
                      }

                      return (
                        <div
                          key={rowKey}
                          data-testid={rowTestId}
                          data-active={isActive ? 'true' : 'false'}
                          onClick={() => onSelectSession(s.id)}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter' || e.key === ' ') {
                              e.preventDefault();
                              onSelectSession(s.id);
                            }
                          }}
                          role="button"
                          tabIndex={0}
                          className={`group relative flex cursor-pointer flex-col gap-0.5 rounded-[var(--rh-radius-md)] px-2 py-1.5 text-left transition-colors ${
                            isActive
                              ? 'bg-[var(--rh-bg-muted)] text-[var(--rh-text-primary)]'
                              : 'text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)]/60 hover:text-[var(--rh-text-primary)]'
                          }`}
                        >
                          <div className="flex items-center justify-between gap-1.5">
                            <div className="flex min-w-0 flex-1 items-center gap-1.5">
                              {isLoading ? (
                                <Loader2Icon
                                  className="h-3 w-3 shrink-0 animate-spin text-[var(--rh-agent)]"
                                  aria-label={t('agent.sidebar.loadingSession')}
                                />
                              ) : isRunning ? (
                                <span
                                  data-testid={
                                    isRecent
                                      ? `agent-recent-session-running-${s.id}`
                                      : `agent-sidebar-session-running-${s.id}`
                                  }
                                  title={t('agent.sidebar.runningBadge')}
                                  aria-label={t('agent.sidebar.runningBadge')}
                                  className="h-2 w-2 shrink-0 animate-pulse rounded-full bg-[var(--rh-agent)]"
                                />
                              ) : s.unread ? (
                                <span
                                  data-testid={
                                    isRecent
                                      ? `agent-recent-session-unread-${s.id}`
                                      : `agent-sidebar-session-unread-${s.id}`
                                  }
                                  title={t('core.agent.history.unreadBadge')}
                                  className="h-2 w-2 shrink-0 rounded-full bg-[var(--rh-warning)]"
                                />
                              ) : null}
                              <span
                                className={`min-w-0 flex-1 truncate text-[12.5px] leading-snug ${
                                  isActive ? 'font-medium text-[var(--rh-text-primary)]' : 'font-normal'
                                }`}
                              >
                                {s.title}
                              </span>
                            </div>

                            <div
                              className="flex shrink-0 items-center gap-0.5"
                              onClick={(e) => e.stopPropagation()}
                              onKeyDown={(e) => e.stopPropagation()}
                            >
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
                                className={`inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded transition-opacity hover:bg-[var(--rh-bg-surface)] disabled:pointer-events-none disabled:opacity-40 ${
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
                              <Menu>
                                <MenuTrigger
                                  render={
                                    <button
                                      type="button"
                                      aria-label={`${t('agent.sidebar.moreActions')} ${s.title}`}
                                      data-testid={
                                        isRecent
                                          ? `agent-recent-session-menu-${s.id}`
                                          : `agent-sidebar-session-menu-${s.id}`
                                      }
                                      disabled={isBusy}
                                      className={`inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded text-[var(--rh-text-muted)] transition-opacity hover:bg-[var(--rh-bg-surface)] hover:text-[var(--rh-text-primary)] ${
                                        isActive
                                          ? 'opacity-100'
                                          : 'pointer-events-none opacity-0 group-focus-within:pointer-events-auto group-focus-within:opacity-100 group-hover:pointer-events-auto group-hover:opacity-100'
                                      }`}
                                    />
                                  }
                                >
                                  <MoreHorizontalIcon className="h-3.5 w-3.5" aria-hidden="true" />
                                </MenuTrigger>
                                <MenuPopup align="end" side="bottom" className="min-w-[144px]">
                                  <MenuItem
                                    data-testid={
                                      isRecent
                                        ? `agent-recent-action-pin-${s.id}`
                                        : `agent-sidebar-action-pin-${s.id}`
                                    }
                                    onClick={() => onPinToggle(s)}
                                  >
                                    <PinIcon className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span>{pinLabel}</span>
                                  </MenuItem>
                                  <MenuItem
                                    data-testid={
                                      isRecent
                                        ? `agent-recent-action-rename-${s.id}`
                                        : `agent-sidebar-action-rename-${s.id}`
                                    }
                                    onClick={() => {
                                      setEditingRowKey(rowKey);
                                      setRenameDraft(s.title);
                                      setRenameOrigTitle(s.title);
                                    }}
                                  >
                                    <PencilIcon className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span>{t('core.agent.history.rename')}</span>
                                  </MenuItem>
                                  <MenuItem
                                    data-testid={
                                      isRecent
                                        ? `agent-recent-action-export-md-${s.id}`
                                        : `agent-sidebar-action-export-md-${s.id}`
                                    }
                                    onClick={() => void onExport(s.id, 'md')}
                                  >
                                    <DownloadIcon className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span>{t('core.agent.history.exportMd')}</span>
                                  </MenuItem>
                                  <MenuItem
                                    data-testid={
                                      isRecent
                                        ? `agent-recent-action-export-json-${s.id}`
                                        : `agent-sidebar-action-export-json-${s.id}`
                                    }
                                    onClick={() => void onExport(s.id, 'json')}
                                  >
                                    <DownloadIcon className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span>{t('core.agent.history.exportJson')}</span>
                                  </MenuItem>
                                  <MenuItem
                                    data-testid={
                                      isRecent
                                        ? `agent-recent-action-archive-${s.id}`
                                        : `agent-sidebar-action-archive-${s.id}`
                                    }
                                    onClick={() => onArchiveToggle(s)}
                                  >
                                    <ArchiveIcon className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span>
                                      {s.archived
                                        ? t('core.agent.history.unarchive')
                                        : t('core.agent.history.archive')}
                                    </span>
                                  </MenuItem>
                                  <MenuSeparator />
                                  <MenuItem
                                    variant="danger"
                                    data-testid={
                                      isRecent
                                        ? `agent-recent-action-delete-${s.id}`
                                        : `agent-sidebar-action-delete-${s.id}`
                                    }
                                    onClick={() => setConfirmDeleteRowKey(rowKey)}
                                  >
                                    <Trash2Icon className="h-3.5 w-3.5" aria-hidden="true" />
                                    <span>{t('core.agent.history.delete')}</span>
                                  </MenuItem>
                                </MenuPopup>
                              </Menu>
                            </div>
                          </div>

                          <div className="flex items-center justify-between gap-1.5 text-[10.5px] text-[var(--rh-text-muted)]">
                            <div className="flex min-w-0 items-center gap-1">
                              {timeLabel && <span className="mono tnum">{timeLabel}</span>}
                              {s.parentSessionId && (
                                <span
                                  data-testid={
                                    isRecent
                                      ? `agent-recent-session-fork-${s.id}`
                                      : `agent-sidebar-session-fork-${s.id}`
                                  }
                                  title={t('agent.sidebar.forkedBadge')}
                                  className="inline-flex items-center gap-0.5 text-[var(--rh-agent-text)]"
                                >
                                  <GitForkIcon className="h-2.5 w-2.5" aria-hidden="true" />
                                </span>
                              )}
                            </div>
                            {s.category !== 'manual' && (
                              <Badge variant="neutral" className="px-1 py-0 text-[9.5px]">
                                {s.category === 'setup'
                                  ? t('core.agent.history.catSetup')
                                  : s.category === 'cron_report'
                                    ? t('core.agent.history.catCron')
                                    : s.category === 'auto_diag'
                                      ? t('core.agent.history.catDiag')
                                      : t('core.agent.history.catMultihost')}
                              </Badge>
                            )}
                          </div>
                        </div>
                      );
                    })
                  ))}
              </div>
            );
          })
        )}
      </div>

      <div className="mt-2 shrink-0 border-t border-[var(--rh-border-subtle)] pt-2">
        <button
          type="button"
          aria-expanded={hostsExpanded}
          data-testid={
            isMobileOverlay
              ? 'agent-workspace-mobile-hosts-accordion-btn'
              : 'agent-workspace-hosts-accordion-btn'
          }
          onClick={() => setHostsExpanded((v) => !v)}
          className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-md px-1.5 py-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)] transition-colors hover:bg-[var(--rh-bg-muted)]/60 hover:text-[var(--rh-text-primary)]"
        >
          <span className="flex min-w-0 items-center gap-1.5">
            {hostsExpanded ? (
              <ChevronDownIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
            ) : (
              <ChevronRightIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
            )}
            <ServerIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
            <span className="truncate">{t('agent.sidebar.hostsToggle')}</span>
          </span>
          <span className="inline-flex shrink-0 items-center gap-1 text-[11px] text-[var(--rh-text-muted)]">
            <span
              className="mono tnum"
              data-testid={isMobileOverlay ? undefined : 'agent-workspace-host-count'}
            >
              {hosts.length}
            </span>
            <span>{hostUnitLabel}</span>
          </span>
        </button>

        {hostsExpanded && (
          <div
            data-testid={isMobileOverlay ? 'agent-workspace-mobile-host-list' : 'agent-workspace-host-list'}
            className="mt-1 max-h-[144px] space-y-0.5 overflow-y-auto pr-0.5"
          >
            {hosts.length === 0 ? (
              <div className="px-2 py-2 text-[11.5px] leading-relaxed text-[var(--rh-text-muted)]">
                {t('core.agent.convSidebar.emptyHosts')}
              </div>
            ) : (
              hosts.map((h) => {
                const isSelected = selectedHostId === h.id;
                const metricAscii = extractHostMetricAscii(h);
                const displayName = sanitizeCommercialFlowText(h.name, locale) || h.name;
                return (
                  <button
                    key={h.id}
                    type="button"
                    aria-pressed={isSelected}
                    data-testid={`${hostTestIdPrefix}${h.id}`}
                    aria-label={`${t('core.agent.composer.attachHost')} ${displayName}`}
                    onClick={() => onSelectHost(h)}
                    className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-[12px] transition-colors ${
                      isSelected
                        ? 'bg-[var(--rh-bg-muted)] font-medium text-[var(--rh-text-primary)]'
                        : 'font-normal text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-muted)]/70'
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span
                        className={`h-1.5 w-1.5 shrink-0 rounded-full ${statusDotClass(h.status)}`}
                        aria-hidden="true"
                      />
                      <span className="truncate">{displayName}</span>
                    </div>
                    <span className="mono tnum shrink-0 text-[11px] font-normal text-[var(--rh-text-muted)]">
                      {metricAscii}
                    </span>
                  </button>
                );
              })
            )}
          </div>
        )}
      </div>

      <div
        data-testid={isMobileOverlay ? undefined : 'agent-workspace-sidebar-footer'}
        className="mt-2 flex shrink-0 items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] px-1.5 pt-2 text-[11px] text-[var(--rh-text-muted)]"
      >
        <span className="truncate">{footerSealedLabel}</span>
      </div>
    </div>
  );
}

export const AgentSessionSidebar = memo(AgentSessionSidebarImpl);
AgentSessionSidebar.displayName = 'AgentSessionSidebar';
