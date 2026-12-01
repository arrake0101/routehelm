import {
  ChevronLeftIcon,
  ChevronRightIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  TerminalIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import {
  Badge,
  Button,
  Checkbox,
  ContextMenu,
  ContextMenuItem,
  ContextMenuPopup,
  ContextMenuSeparator,
  ContextMenuTrigger,
  Input,
  Tree,
  TreeItem,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { formatHostPort } from '@/lib/host-format';
import { translate } from '@/lib/i18n';
import { formatBps, type HostTelemetryFrame } from '@/lib/probe-types';

export type TagFilter = 'all' | 'direct' | 'relay' | 'landing' | 'general';

export interface VpsTreeSidebarProps {
  hosts: HostRecord[];
  selectedHostId: string;
  checkedHostIds: Set<string>;
  activeSshHostIds: Set<string>;
  telemetryByHost?: Record<string, HostTelemetryFrame>;
  searchQuery: string;
  tagFilter: TagFilter;
  collapsed: boolean;
  locale: string;
  onToggleCollapse: () => void;
  onSelectHost: (hostId: string) => void;
  onToggleCheck: (hostId: string) => void;
  onToggleCheckAllVisible: (visibleIds: string[]) => void;
  onSearchChange: (q: string) => void;
  onTagFilterChange: (tag: TagFilter) => void;
  onOpenAddModal: () => void;
  onEditHost: (host: HostRecord) => void;
  onProbeHost: (hostId: string) => void;
  onOpenSsh: (hostId: string) => void;
  onDeleteHost: (hostId: string) => void;
  onBatchWorkflow: (hostIds: string[]) => void;
  onBatchAgent: (hostIds: string[]) => void;
}

const TAG_CHIPS: Array<{ id: TagFilter; key: string }> = [
  { id: 'all', key: 'host.tree.tag.all' },
  { id: 'direct', key: 'host.tree.tag.direct' },
  { id: 'relay', key: 'host.tree.tag.relay' },
  { id: 'landing', key: 'host.tree.tag.landing' },
  { id: 'general', key: 'host.tree.tag.general' },
];

export function matchesTagFilter(h: HostRecord, filter: TagFilter): boolean {
  if (filter === 'all') return true;
  if (h.role === filter) return true;
  const tags = h.tagsJson.toLowerCase();
  if (filter === 'direct') return tags.includes('直连') || tags.includes('direct');
  if (filter === 'relay') return tags.includes('中转') || tags.includes('relay');
  if (filter === 'landing') return tags.includes('落地') || tags.includes('landing');
  return tags.includes('通用') || tags.includes('general') || tags.includes('nat');
}

export function VpsTreeSidebar({
  hosts,
  selectedHostId,
  checkedHostIds,
  activeSshHostIds,
  telemetryByHost,
  searchQuery,
  tagFilter,
  collapsed,
  locale,
  onToggleCollapse,
  onSelectHost,
  onToggleCheck,
  onToggleCheckAllVisible,
  onSearchChange,
  onTagFilterChange,
  onOpenAddModal,
  onEditHost,
  onProbeHost,
  onOpenSsh,
  onDeleteHost,
  onBatchWorkflow,
  onBatchAgent,
}: VpsTreeSidebarProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  if (collapsed) {
    return (
      <aside className="rh-tree is-collapsed" aria-label={t('host.tree.title')} data-testid="vps-tree">
        <Button
          size="icon"
          variant="ghost"
          aria-label={t('host.tree.expand')}
          data-testid="vps-tree-toggle"
          onClick={onToggleCollapse}
        >
          <ChevronRightIcon className="h-4 w-4" />
        </Button>
      </aside>
    );
  }

  const q = searchQuery.trim().toLowerCase();
  const visibleHosts = hosts.filter((h) => {
    if (!matchesTagFilter(h, tagFilter)) return false;
    if (!q) return true;
    const hay = `${h.name} ${h.host} ${h.provider} ${h.region} ${h.tagsJson}`.toLowerCase();
    return hay.includes(q);
  });

  const visibleIds = visibleHosts.map((h) => h.id);
  const checkedVisibleCount = visibleIds.filter((id) => checkedHostIds.has(id)).length;
  const allVisibleChecked = visibleIds.length > 0 && checkedVisibleCount === visibleIds.length;
  const someVisibleChecked = checkedVisibleCount > 0 && !allVisibleChecked;

  return (
    <aside className="rh-tree" aria-label={t('host.tree.title')} data-testid="vps-tree">
      <div className="rh-tree-header">
        <div className="flex min-w-0 items-center gap-1.5">
          <Button
            size="icon"
            variant="ghost"
            className="h-6 w-6"
            aria-label={t('host.tree.collapse')}
            data-testid="vps-tree-toggle"
            onClick={onToggleCollapse}
          >
            <ChevronLeftIcon className="h-3.5 w-3.5" />
          </Button>
          <span className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
            {t('host.tree.title')} ({hosts.length})
          </span>
        </div>
        <Button
          size="xs"
          variant="default"
          aria-label={t('host.tree.add')}
          data-testid="add-host-btn"
          onClick={onOpenAddModal}
          className="h-6 px-2 text-[11px]"
        >
          <PlusIcon className="h-3 w-3" />
          <span>{t('host.tree.add').replace(/^\+\s*/, '')}</span>
        </Button>
      </div>

      <div className="flex flex-col gap-2 border-b border-[var(--rh-border-subtle)] px-2.5 py-2">
        <div className="relative flex items-center">
          <SearchIcon className="pointer-events-none absolute left-2 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
          <Input
            aria-label={t('host.tree.searchPlaceholder')}
            placeholder={t('host.tree.searchPlaceholder')}
            value={searchQuery}
            onChange={(e) => onSearchChange(e.target.value)}
            className="h-7 bg-[var(--rh-bg-subtle)]/70 pl-7 text-[11.5px] border-[var(--rh-border-subtle)]"
            data-testid="vps-search-input"
          />
        </div>
        <div className="flex flex-wrap items-center gap-1">
          {TAG_CHIPS.map((chip) => {
            const active = tagFilter === chip.id;
            return (
              <button
                key={chip.id}
                type="button"
                aria-pressed={active}
                aria-label={t(chip.key)}
                data-testid={`vps-tag-${chip.id}`}
                onClick={() => onTagFilterChange(chip.id)}
                className={`cursor-pointer rounded-full px-2 py-0.5 text-[11px] font-medium transition-colors ${
                  active
                    ? 'bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                    : 'bg-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                {t(chip.key)}
              </button>
            );
          })}
        </div>
        {visibleHosts.length > 0 && (
          <div className="flex items-center gap-1.5 px-0.5 pt-0.5">
            <Checkbox
              aria-label={t('host.tree.selectAll')}
              checked={allVisibleChecked}
              indeterminate={someVisibleChecked}
              onCheckedChange={() => onToggleCheckAllVisible(visibleIds)}
            />
            <span className="text-[11px] text-[var(--rh-text-muted)]">
              {t('host.tree.selectAll')}
            </span>
          </div>
        )}
      </div>

      <div className="rh-tree-list">
        {visibleHosts.length === 0 ? (
          <div className="flex flex-col items-center gap-2 px-2 py-6 text-center text-[11.5px] text-[var(--rh-text-muted)]">
            <span>{hosts.length === 0 ? t('host.tree.emptyFleet') : t('host.tree.empty')}</span>
            {(searchQuery || tagFilter !== 'all') && (
              <Button
                size="xs"
                variant="outline"
                aria-label={t('host.tree.clearSearch')}
                onClick={() => {
                  onSearchChange('');
                  onTagFilterChange('all');
                }}
              >
                {t('host.tree.clearSearch')}
              </Button>
            )}
          </div>
        ) : (
          <Tree aria-label={t('host.tree.title')}>
            {visibleHosts.map((h) => {
              const selected = h.id === selectedHostId;
              const checked = checkedHostIds.has(h.id);
              const activePty = activeSshHostIds.has(h.id);
              const tele = telemetryByHost?.[h.id];
              const isTeleOnline = Boolean(tele?.online);
              const dotClass = tele
                ? isTeleOnline
                  ? 'bg-[var(--rh-success)] ring-2 ring-[var(--rh-success-soft)] animate-pulse motion-reduce:animate-none'
                  : 'bg-[var(--rh-danger)]'
                : h.status === 'online'
                  ? 'bg-[var(--rh-success)]'
                  : h.status === 'offline' || h.status === 'auth_failed' || h.status === 'error'
                    ? 'bg-[var(--rh-danger)]'
                    : 'bg-[var(--rh-warning)]';
              const roleLabel =
                h.role === 'direct'
                  ? t('host.tree.tag.direct')
                  : h.role === 'relay'
                    ? t('host.tree.tag.relay')
                    : h.role === 'landing'
                      ? t('host.tree.tag.landing')
                      : t('host.tree.tag.general');
              const subMeta = h.region ? `${roleLabel} · ${h.region}` : roleLabel;
              const teleCompact = isTeleOnline && tele
                ? `${Math.round(tele.cpuPct)}% | ${formatBps(tele.netRxBps + tele.netTxBps)}`
                : '';

              return (
                <ContextMenu key={h.id}>
                  <ContextMenuTrigger
                    render={
                      <div
                        data-selected={selected ? 'true' : undefined}
                        className={`group flex items-start gap-1.5 rounded-[var(--rh-radius-md)] border border-transparent px-2 py-2 text-[12px] transition-colors ${
                          selected
                            ? 'bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                            : 'text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        <div className="mt-0.5 flex shrink-0 items-center">
                          <Checkbox
                            aria-label={t('host.tree.selectHost', { name: h.name })}
                            checked={checked}
                            data-testid={`vps-check-${h.id}`}
                            onCheckedChange={() => onToggleCheck(h.id)}
                          />
                        </div>
                        <TreeItem
                          selected={selected}
                          title={formatHostPort(h.host, h.port)}
                          data-testid={`vps-item-${h.id}`}
                          className="min-w-0 flex-1 flex-col items-stretch gap-0.5 border-0 bg-transparent p-0 hover:bg-transparent"
                          onClick={() => onSelectHost(h.id)}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter' || e.key === ' ') {
                              e.preventDefault();
                              onSelectHost(h.id);
                            }
                          }}
                        >
                          <div className="flex items-center justify-between gap-1.5">
                            <div className="flex min-w-0 items-center gap-1.5">
                              <span
                                className={`h-1.5 w-1.5 shrink-0 rounded-full ${dotClass}`}
                                data-testid={`vps-live-dot-${h.id}`}
                                data-live={isTeleOnline ? 'true' : 'false'}
                                aria-hidden="true"
                              />
                              <span className="truncate text-[12.5px] font-medium leading-tight">
                                {h.name}
                              </span>
                            </div>
                            {activePty && (
                              <Badge
                                variant="success"
                                className="mono shrink-0 px-1.5 py-0 text-[10px]"
                                data-testid={`vps-pty-badge-${h.id}`}
                              >
                                &gt;_
                              </Badge>
                            )}
                          </div>
                          <div className="flex h-[15px] items-center justify-between gap-1.5 pl-3 text-[11px] text-[var(--rh-text-muted)]">
                            <span className="truncate">{subMeta}</span>
                            {teleCompact ? (
                              <span
                                className="mono shrink-0 tabular-nums text-[10px] text-[var(--rh-text-secondary)]"
                                data-testid={`vps-telemetry-summary-${h.id}`}
                              >
                                {teleCompact}
                              </span>
                            ) : h.lastRttMs >= 0 ? (
                              <span className="mono shrink-0 tabular-nums text-[10.5px]">
                                {h.lastRttMs}ms
                              </span>
                            ) : null}
                          </div>
                        </TreeItem>
                        <button
                          type="button"
                          aria-label={`${t('host.tree.context.editHost')} ${h.name}`}
                          data-testid={`host-tree-edit-${h.id}`}
                          onClick={() => onEditHost(h)}
                          className="inline-flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded-[var(--rh-radius-sm)] text-[var(--rh-text-muted)] opacity-0 transition-opacity hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)] group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100"
                        >
                          <PencilIcon className="h-3 w-3" />
                        </button>
                      </div>
                    }
                  />
                  <ContextMenuPopup>
                    <ContextMenuItem
                      data-testid={`host-tree-ctx-edit-${h.id}`}
                      onClick={() => onEditHost(h)}
                    >
                      <PencilIcon className="h-3.5 w-3.5" />
                      <span>{t('host.tree.context.editHost')}</span>
                    </ContextMenuItem>
                    <ContextMenuItem onClick={() => onOpenSsh(h.id)}>
                      <TerminalIcon className="h-3.5 w-3.5" />
                      <span>{t('host.tab.ssh')}</span>
                    </ContextMenuItem>
                    <ContextMenuItem onClick={() => onProbeHost(h.id)}>
                      <RefreshCwIcon className="h-3.5 w-3.5" />
                      <span>{t('host.header.refreshProbe')}</span>
                    </ContextMenuItem>
                    <ContextMenuSeparator />
                    <ContextMenuItem variant="danger" onClick={() => onDeleteHost(h.id)}>
                      <Trash2Icon className="h-3.5 w-3.5" />
                      <span>{t('host.header.deleteHost')}</span>
                    </ContextMenuItem>
                  </ContextMenuPopup>
                </ContextMenu>
              );
            })}
          </Tree>
        )}
      </div>

      {checkedHostIds.size > 0 && (
        <div className="rh-batch-bar" data-testid="vps-batch-bar">
          <div className="flex items-center justify-between text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
            <span>{t('host.tree.selectedCount', { count: checkedHostIds.size })}</span>
          </div>
          <div className="flex flex-wrap gap-1.5">
            <Button
              size="xs"
              variant="default"
              aria-label={t('host.tree.batchWorkflow')}
              data-testid="batch-workflow-btn"
              onClick={() => onBatchWorkflow(Array.from(checkedHostIds))}
              className="flex-1"
            >
              {t('host.tree.batchWorkflow')}
            </Button>
            <Button
              size="xs"
              variant="agent"
              aria-label={t('host.tree.batchAgent')}
              data-testid="batch-agent-btn"
              onClick={() => onBatchAgent(Array.from(checkedHostIds))}
              className="flex-1"
            >
              {t('host.tree.batchAgent')}
            </Button>
          </div>
        </div>
      )}
    </aside>
  );
}
