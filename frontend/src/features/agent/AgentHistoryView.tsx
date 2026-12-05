import {
  ArchiveIcon,
  DownloadIcon,
  ExternalLinkIcon,
  Minimize2Icon,
  PencilIcon,
  PinIcon,
  SearchIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useMemo, useState } from 'react';
import { Alert, Badge, Button, Input, ScrollArea, Separator } from '@/components/ui';
import type { AgentSession, AgentSessionCategory } from '@/lib/agent-types';
import type { HostRecord } from '@/lib/bridge';
import { translate } from '@/lib/i18n';

export interface AgentHistoryViewProps {
  sessions: AgentSession[];
  hosts?: HostRecord[];
  activeSessionId: string;
  unreadCronCount: number;
  categoryFilter: 'all' | AgentSessionCategory;
  searchQuery: string;
  showArchived?: boolean;
  compacting?: boolean;
  busySessionId?: string;
  locale: string;
  onSelectSession: (sessionId: string) => void;
  onCategoryChange: (cat: 'all' | AgentSessionCategory) => void;
  onSearchChange: (q: string) => void;
  onShowArchivedChange?: (showArchived: boolean) => void;
  onCompactActive: () => void;
  onPinToggle: (session: AgentSession) => void;
  onRename: (sessionId: string, newTitle: string) => void;
  onArchiveToggle: (session: AgentSession) => void;
  onDelete: (sessionId: string) => void;
  onExport: (sessionId: string, format: 'md' | 'json') => Promise<void>;
  onJumpBack: (session: AgentSession) => string | void | Promise<string | void>;
}

function toLocalYmd(date: Date): string {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, '0');
  const d = String(date.getDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

export function AgentHistoryView({
  sessions,
  hosts = [],
  activeSessionId,
  unreadCronCount,
  categoryFilter,
  searchQuery,
  showArchived = false,
  compacting = false,
  busySessionId = '',
  locale,
  onSelectSession,
  onCategoryChange,
  onSearchChange,
  onShowArchivedChange,
  onCompactActive,
  onPinToggle,
  onRename,
  onArchiveToggle,
  onDelete,
  onExport,
  onJumpBack,
}: AgentHistoryViewProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [selectedId, setSelectedId] = useState(activeSessionId || sessions[0]?.id || '');
  const [renamingId, setRenamingId] = useState('');
  const [renameDraft, setRenameDraft] = useState('');
  const [confirmDeleteId, setConfirmDeleteId] = useState('');
  const [notice, setNotice] = useState('');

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

  const grouped = useMemo(() => {
    const todayLocal = toLocalYmd(new Date());
    const today: AgentSession[] = [];
    const earlier: AgentSession[] = [];
    for (const s of sessions) {
      const ts = s.updatedAt || s.createdAt;
      const parsed = ts ? new Date(ts) : null;
      const isToday =
        parsed && !Number.isNaN(parsed.getTime())
          ? toLocalYmd(parsed) === todayLocal
          : ts.startsWith(todayLocal);
      if (isToday) {
        today.push(s);
      } else {
        earlier.push(s);
      }
    }
    return { today, earlier };
  }, [sessions]);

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

  const renderCard = (s: AgentSession) => {
    const isSel = s.id === targetSessionId;
    const isRenaming = renamingId === s.id;
    const isConfirmingDelete = confirmDeleteId === s.id;
    const showActions = isSel || isConfirmingDelete || isRenaming;

    const isBusy = busySessionId === s.id;
    return (
      <div
        key={s.id}
        data-testid={`agent-history-card-${s.id}`}
        className={`group flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border p-2.5 text-[12px] transition-colors ${
          isSel
            ? 'border-[var(--rh-agent-border)] bg-[var(--rh-agent-soft)]/70'
            : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 hover:border-[var(--rh-border-default)]'
        }`}
      >
        <div className="flex items-start justify-between gap-1.5">
          {isRenaming ? (
            <div className="flex flex-1 items-center gap-1">
              <Input
                aria-label={t('core.agent.history.renameInputLabel')}
                data-testid={`agent-history-rename-input-${s.id}`}
                value={renameDraft}
                onChange={(e) => setRenameDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    e.stopPropagation();
                    if (!e.nativeEvent.isComposing && renameDraft.trim()) {
                      onRename(s.id, renameDraft.trim());
                      setRenamingId('');
                    }
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    e.stopPropagation();
                    setRenamingId('');
                  }
                }}
                className="h-6 text-[11.5px]"
              />
              <Button
                size="xs"
                variant="primary"
                aria-label={`${t('core.agent.history.saveRename')} ${s.id}`}
                onClick={() => {
                  if (renameDraft.trim()) {
                    onRename(s.id, renameDraft.trim());
                  }
                  setRenamingId('');
                }}
              >
                {t('core.agent.history.saveRenameOk')}
              </Button>
            </div>
          ) : (
            <button
              type="button"
              aria-label={`${t('core.agent.history.openSession')} ${s.title}`}
              className="min-w-0 flex-1 cursor-pointer text-left font-medium text-[var(--rh-text-primary)] hover:underline"
              onClick={() => {
                setSelectedId(s.id);
                onSelectSession(s.id);
              }}
            >
              <span className="line-clamp-2 break-words">{s.title}</span>
            </button>
          )}
          <div className="flex shrink-0 items-center gap-1">
            {s.pinned && <Badge variant="agent">{t('core.agent.history.pin')}</Badge>}
            {s.unread && <Badge variant="warning">{t('core.agent.history.unreadBadge')}</Badge>}
            <Badge variant="neutral">{catLabel(s.category)}</Badge>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-1 text-[10.5px] text-[var(--rh-text-muted)]">
          <span className="flex items-center gap-1">
            <span className="mono">{(s.updatedAt || s.createdAt).slice(0, 16).replace('T', ' ')}</span>
            <span>· {s.messageCount} {t('core.agent.history.msgsUnit')}</span>
          </span>
          {s.hostIds.length > 0 && (
            <span className="truncate" style={{ fontFamily: 'var(--rh-font-sans)' }}>
              @{s.hostIds.map((hid) => hostNameById.get(hid) ?? hid).join(', @')}
            </span>
          )}
        </div>

        {/* Per-Card Actions including Export MD/JSON & Inline 2-Step Delete Confirm (Hover-Reveal on unselected cards) */}
        <div
          className={`flex flex-wrap items-center justify-between gap-1 border-t border-[var(--rh-border-subtle)]/70 pt-1.5 transition-opacity ${
            showActions
              ? 'opacity-100'
              : 'opacity-0 group-focus-within:opacity-100 group-hover:opacity-100'
          }`}
        >
          <div className="flex flex-wrap items-center gap-0.5">
            {(s.hostIds.length > 0 || s.workflowId) && (
              <Button
                size="xs"
                variant="ghost"
                aria-label={`${t('core.agent.history.jumpBack')} ${s.id}`}
                data-testid={`agent-history-jump-${s.id}`}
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
              aria-label={`${s.pinned ? t('core.agent.history.unpin') : t('core.agent.history.pin')} ${s.id}`}
              data-testid={`agent-history-pin-${s.id}`}
              onClick={() => onPinToggle(s)}
              className="h-5 px-1.5 text-[10.5px]"
            >
              <PinIcon className="h-3 w-3" />
              {s.pinned ? t('core.agent.history.unpin') : t('core.agent.history.pin')}
            </Button>
            <Button
              size="xs"
              variant="ghost"
              disabled={isBusy}
              aria-label={`${t('core.agent.history.rename')} ${s.id}`}
              data-testid={`agent-history-rename-btn-${s.id}`}
              onClick={() => {
                setRenamingId(s.id);
                setRenameDraft(s.title);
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
              data-testid={`agent-history-archive-${s.id}`}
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
                  data-testid={`agent-history-delete-confirm-${s.id}`}
                  onClick={() => {
                    setConfirmDeleteId('');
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
                  onClick={() => setConfirmDeleteId('')}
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
                  data-testid={isSel ? 'agent-history-export-md' : `agent-history-export-md-${s.id}`}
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
                  data-testid={isSel ? 'agent-history-export-json' : `agent-history-export-json-${s.id}`}
                  onClick={() => void onExport(s.id, 'json')}
                  className="h-5 px-1.5 text-[10.5px]"
                >
                  <span className="mono">{t('core.agent.history.exportJsonShort')}</span>
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={`${t('core.agent.history.delete')} ${s.id}`}
                  data-testid={isSel ? 'agent-history-delete-btn' : `agent-history-delete-${s.id}`}
                  onClick={() => setConfirmDeleteId(s.id)}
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
      {/* Unified Search + Compact + Category Filter Chips (No Double Header) */}
      <div className="flex flex-col gap-2 border-b border-[var(--rh-border-subtle)] p-2.5">
        <div className="flex items-center gap-1.5">
          <div className="relative flex min-w-0 flex-1 items-center">
            <SearchIcon className="pointer-events-none absolute left-2 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
            <Input
              aria-label={t('core.agent.history.searchPlaceholder')}
              data-testid="agent-history-search-input"
              placeholder={t('core.agent.history.searchPlaceholder')}
              value={searchQuery}
              onChange={(e) => onSearchChange(e.target.value)}
              className="h-7 pl-7 text-[11.5px]"
            />
          </div>
          <Button
            size="xs"
            variant="outline"
            disabled={!activeSessionId || compacting}
            aria-label={t('core.agent.drawer.compact')}
            data-testid="agent-history-compact-btn"
            onClick={onCompactActive}
            className="h-7 shrink-0 px-2 text-[11px]"
          >
            <Minimize2Icon className="h-3 w-3" />
            <span>{t('core.agent.drawer.compact')}</span>
          </Button>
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

      {notice && (
        <div className="px-2.5 pt-2">
          <Alert variant="warning" className="py-1.5 text-[11.5px]" data-testid="agent-history-notice">
            {notice}
          </Alert>
        </div>
      )}

      <ScrollArea className="flex-1 min-h-0">
        <div className="flex flex-col gap-2.5 p-2.5">
          {sessions.length === 0 ? (
            <div
              className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-4 text-center text-[12px] text-[var(--rh-text-muted)]"
              data-testid="agent-history-empty"
            >
              {t('core.agent.history.empty')}
            </div>
          ) : (
            <>
              {grouped.today.length > 0 && (
                <div className="flex flex-col gap-1.5">
                  <div className="px-0.5 text-[10.5px] font-semibold uppercase tracking-wide text-[var(--rh-text-muted)]">
                    {t('core.agent.history.today')}
                  </div>
                  {grouped.today.map(renderCard)}
                </div>
              )}
              {grouped.earlier.length > 0 && (
                <div className="flex flex-col gap-1.5">
                  {grouped.today.length > 0 && <Separator />}
                  <div className="px-0.5 text-[10.5px] font-semibold uppercase tracking-wide text-[var(--rh-text-muted)]">
                    {t('core.agent.history.earlier')}
                  </div>
                  {grouped.earlier.map(renderCard)}
                </div>
              )}
            </>
          )}
        </div>
      </ScrollArea>
    </div>
  );
}
