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
import { memo, useMemo, useState } from 'react';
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
  Popover,
  PopoverPopup,
  PopoverTrigger,
  Tree,
  TreeItem,
} from '@/components/ui';
import {
  getHostDisplayTags,
  getHostMergedTagTokens,
  type AutoTagTone,
  type HostDisplayTag,
} from '@/lib/host-tags';
import type { HostRecord } from '@/lib/bridge/types';
import { formatHostPort } from '@/lib/host-format';
import { resolveEffectiveLocale, translate } from '@/lib/i18n';
import { formatBps, type HostTelemetryFrame } from '@/lib/probe-types';
import { useTelemetryByHost } from '@/lib/runtime-stores';

export type RoleTagFilter = 'all' | 'direct' | 'relay' | 'landing' | 'general';
export type TagFilter = RoleTagFilter | string;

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

const ROLE_CHIPS: Array<{ id: Exclude<RoleTagFilter, 'all'>; key: string; aliases: string[] }> = [
  { id: 'direct', key: 'host.tree.tag.direct', aliases: ['直连', 'direct'] },
  { id: 'relay', key: 'host.tree.tag.relay', aliases: ['中转', 'relay'] },
  { id: 'landing', key: 'host.tree.tag.landing', aliases: ['落地', 'landing'] },
  { id: 'general', key: 'host.tree.tag.general', aliases: ['通用', '通用运维', 'general'] },
];

const ROLE_FILTER_IDS = new Set<string>(['direct', 'relay', 'landing', 'general']);
const MAX_INLINE_DYNAMIC_TAGS = 3;
const MAX_CARD_TAGS_COLLAPSED = 3;

function tFallback(locale: string, key: string, zh: string, en: string): string {
  const translated = translate(locale, key);
  if (translated !== key) return translated;
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? zh : en;
}

function autoTagToneClasses(tone: AutoTagTone): string {
  switch (tone) {
    case 'success':
      return 'border-[var(--rh-success)]/30 bg-[var(--rh-success-soft)]/70 text-[var(--rh-success)]';
    case 'primary':
      return 'border-[var(--rh-primary)]/30 bg-[var(--rh-primary-soft)]/70 text-[var(--rh-brand-text)]';
    case 'warn':
      return 'border-[var(--rh-warning)]/35 bg-[var(--rh-warning-soft)]/75 text-[var(--rh-warning)]';
    case 'danger':
      return 'border-[var(--rh-danger)]/35 bg-[var(--rh-danger-soft)]/75 text-[var(--rh-danger)]';
    case 'neutral':
    default:
      return 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)]';
  }
}

function formatShortUpdatedAt(raw?: string): string {
  if (!raw) return '';
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  return d.toISOString().replace('T', ' ').slice(0, 16);
}

function tagChipTestIdSlug(label: string): string {
  return label
    .trim()
    .toLowerCase()
    .replace(/\s+/g, '-')
    .replace(/[^a-z0-9\u4e00-\u9fff_-]/g, '');
}

export function matchesTagFilter(h: HostRecord, filter: TagFilter): boolean {
  if (!filter || filter === 'all') return true;
  if (ROLE_FILTER_IDS.has(filter)) {
    if (h.role === filter) return true;
    const tokens = getHostMergedTagTokens(h.tagsJson, h.autoTagsJson);
    const rawTags = (h.tagsJson || '').toLowerCase();
    if (filter === 'direct') {
      return tokens.includes('直连') || tokens.includes('direct') || rawTags.includes('直连') || rawTags.includes('direct');
    }
    if (filter === 'relay') {
      return tokens.includes('中转') || tokens.includes('relay') || rawTags.includes('中转') || rawTags.includes('relay');
    }
    if (filter === 'landing') {
      return tokens.includes('落地') || tokens.includes('landing') || rawTags.includes('落地') || rawTags.includes('landing');
    }
    return (
      tokens.includes('通用') ||
      tokens.includes('general') ||
      tokens.includes('nat') ||
      rawTags.includes('通用') ||
      rawTags.includes('general') ||
      rawTags.includes('nat')
    );
  }
  const wanted = (filter.startsWith('tag:') ? filter.slice(4) : filter).trim().toLowerCase();
  if (!wanted) return true;
  const tokens = getHostMergedTagTokens(h.tagsJson, h.autoTagsJson);
  return tokens.includes(wanted);
}

function VpsTreeSidebarImpl({
  hosts,
  selectedHostId,
  checkedHostIds,
  activeSshHostIds,
  telemetryByHost: telemetryByHostProp,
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
  const telemetryByHost = useTelemetryByHost(telemetryByHostProp);
  const [expandedTagHostIds, setExpandedTagHostIds] = useState<Set<string>>(() => new Set());
  const [moreTagsOpen, setMoreTagsOpen] = useState(false);

  const toggleHostTagExpand = (hostId: string) => {
    setExpandedTagHostIds((prev) => {
      const next = new Set(prev);
      if (next.has(hostId)) next.delete(hostId);
      else next.add(hostId);
      return next;
    });
  };

  // Precompute per-host display tags & searchable tag tokens once per (hosts, locale)
  // so search typing, filter clicks, and telemetry ticks perform zero render-loop JSON.parse.
  const hostTagIndex = useMemo(() => {
    const map = new Map<
      string,
      {
        displayTags: HostDisplayTag[];
        tokenSet: Set<string>;
        rawTagsLower: string;
        hayLower: string;
      }
    >();
    for (const h of hosts) {
      const displayTags = getHostDisplayTags(h.tagsJson, h.autoTagsJson, locale);
      const tokens = getHostMergedTagTokens(h.tagsJson, h.autoTagsJson);
      const tokenSet = new Set(tokens);
      const rawTagsLower = (h.tagsJson || '').toLowerCase();
      const hayLower = `${h.name} ${h.host} ${h.provider} ${h.region} ${h.tagsJson} ${tokens.join(' ')}`.toLowerCase();
      map.set(h.id, { displayTags, tokenSet, rawTagsLower, hayLower });
    }
    return map;
  }, [hosts, locale]);

  // Dynamic role + auto/manual tag aggregation sorted by frequency (zero empty-tag noise)
  const { activeRoleChips, dynamicTagChips } = useMemo(() => {
    const roleCounts = new Map<Exclude<RoleTagFilter, 'all'>, number>();
    for (const rc of ROLE_CHIPS) {
      let count = 0;
      for (const h of hosts) {
        if (h.role === rc.id) count += 1;
      }
      if (count > 0 || tagFilter === rc.id) {
        roleCounts.set(rc.id, count);
      }
    }
    const roles = ROLE_CHIPS.filter((rc) => roleCounts.has(rc.id)).sort(
      (a, b) => (roleCounts.get(b.id) ?? 0) - (roleCounts.get(a.id) ?? 0),
    );

    const roleAliasSet = new Set<string>();
    for (const rc of roles) {
      roleAliasSet.add(translate(locale, rc.key).trim().toLowerCase());
      for (const alias of rc.aliases) roleAliasSet.add(alias.toLowerCase());
    }

    const agg = new Map<
      string,
      { filterValue: string; label: string; count: number; isAuto: boolean; tone: AutoTagTone }
    >();
    for (const h of hosts) {
      const tags = hostTagIndex.get(h.id)?.displayTags ?? [];
      const seenPerHost = new Set<string>();
      for (const tag of tags) {
        const key = tag.label.trim().toLowerCase();
        if (!key || seenPerHost.has(key) || roleAliasSet.has(key)) continue;
        seenPerHost.add(key);
        const filterValue = `tag:${key}`;
        const existing = agg.get(key);
        if (existing) {
          existing.count += 1;
          if (tag.isAuto && !existing.isAuto) {
            existing.isAuto = true;
            existing.tone = tag.tone;
          }
        } else {
          agg.set(key, {
            filterValue,
            label: tag.label,
            count: 1,
            isAuto: tag.isAuto,
            tone: tag.tone,
          });
        }
      }
    }

    // Keep currently active dynamic tag filter visible even if count dropped to 0
    if (tagFilter.startsWith('tag:')) {
      const activeKey = tagFilter.slice(4).trim().toLowerCase();
      if (activeKey && !agg.has(activeKey)) {
        agg.set(activeKey, {
          filterValue: tagFilter,
          label: tagFilter.slice(4),
          count: 0,
          isAuto: false,
          tone: 'neutral',
        });
      }
    }

    const sortedTags = Array.from(agg.values()).sort((a, b) => {
      if (b.count !== a.count) return b.count - a.count;
      if (a.isAuto !== b.isAuto) return a.isAuto ? -1 : 1;
      return a.label.localeCompare(b.label);
    });

    return { activeRoleChips: roles, dynamicTagChips: sortedTags };
  }, [hosts, hostTagIndex, locale, tagFilter]);

  const visibleHosts = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const wantedTag =
      tagFilter && tagFilter !== 'all' && !ROLE_FILTER_IDS.has(tagFilter)
        ? (tagFilter.startsWith('tag:') ? tagFilter.slice(4) : tagFilter).trim().toLowerCase()
        : '';

    return hosts.filter((h) => {
      const idx = hostTagIndex.get(h.id);
      if (tagFilter && tagFilter !== 'all') {
        if (ROLE_FILTER_IDS.has(tagFilter)) {
          if (h.role !== tagFilter) {
            const ts = idx?.tokenSet;
            const rawTags = idx?.rawTagsLower ?? '';
            if (tagFilter === 'direct') {
              if (!ts?.has('直连') && !ts?.has('direct') && !rawTags.includes('直连') && !rawTags.includes('direct')) {
                return false;
              }
            } else if (tagFilter === 'relay') {
              if (!ts?.has('中转') && !ts?.has('relay') && !rawTags.includes('中转') && !rawTags.includes('relay')) {
                return false;
              }
            } else if (tagFilter === 'landing') {
              if (!ts?.has('落地') && !ts?.has('landing') && !rawTags.includes('落地') && !rawTags.includes('landing')) {
                return false;
              }
            } else if (
              !ts?.has('通用') &&
              !ts?.has('general') &&
              !ts?.has('nat') &&
              !rawTags.includes('通用') &&
              !rawTags.includes('general') &&
              !rawTags.includes('nat')
            ) {
              return false;
            }
          }
        } else if (wantedTag && !idx?.tokenSet.has(wantedTag)) {
          return false;
        }
      }
      if (!q) return true;
      return (idx?.hayLower ?? '').includes(q);
    });
  }, [hosts, hostTagIndex, tagFilter, searchQuery]);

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

  const visibleIds = visibleHosts.map((h) => h.id);
  const checkedVisibleCount = visibleIds.filter((id) => checkedHostIds.has(id)).length;
  const allVisibleChecked = visibleIds.length > 0 && checkedVisibleCount === visibleIds.length;
  const someVisibleChecked = checkedVisibleCount > 0 && !allVisibleChecked;

  const { displayedDynamicTags, overflowDynamicTags } = useMemo(() => {
    const inline = dynamicTagChips.slice(0, MAX_INLINE_DYNAMIC_TAGS);
    const overflow = dynamicTagChips.slice(MAX_INLINE_DYNAMIC_TAGS);
    if (
      tagFilter.startsWith('tag:') &&
      !inline.some((c) => c.filterValue === tagFilter)
    ) {
      const activeIdx = overflow.findIndex((c) => c.filterValue === tagFilter);
      if (activeIdx >= 0) {
        const [activeChip] = overflow.splice(activeIdx, 1);
        if (inline.length >= MAX_INLINE_DYNAMIC_TAGS) {
          const bumped = inline.pop();
          if (bumped) overflow.unshift(bumped);
        }
        inline.push(activeChip);
      }
    }
    return { displayedDynamicTags: inline, overflowDynamicTags: overflow };
  }, [dynamicTagChips, tagFilter]);
  const hiddenDynamicTagCount = overflowDynamicTags.length;

  const renderTagTooltip = (tag: HostDisplayTag): string => {
    if (!tag.isAuto) return `${t('host.tags.manualGroup')}: ${tag.label}`;
    const parts = [tag.label];
    if (tag.source) parts.push(`${t('host.tags.sourceLabel')}: ${tag.source}`);
    const ts = formatShortUpdatedAt(tag.updatedAt);
    if (ts) parts.push(`${t('host.tags.updatedLabel')}: ${ts}`);
    return parts.join(' · ');
  };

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

        {/* Dynamic Role + Active Auto/Manual Tag Filter Bar (Zero Empty-Tag Noise) */}
        <div className="flex flex-wrap items-center gap-1" data-testid="vps-dynamic-filter-bar">
          <button
            type="button"
            aria-pressed={tagFilter === 'all'}
            aria-label={t('host.tree.tag.all')}
            data-testid="vps-tag-all"
            onClick={() => onTagFilterChange('all')}
            className={`cursor-pointer rounded-full px-2 py-0.5 text-[11px] font-medium transition-colors ${
              tagFilter === 'all'
                ? 'bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                : 'bg-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]'
            }`}
          >
            {t('host.tree.tag.all')}
          </button>

          {activeRoleChips.map((chip) => {
            const active = tagFilter === chip.id;
            return (
              <button
                key={chip.id}
                type="button"
                aria-pressed={active}
                aria-label={t(chip.key)}
                data-testid={`vps-tag-${chip.id}`}
                onClick={() => onTagFilterChange(active ? 'all' : chip.id)}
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

          {displayedDynamicTags.map((chip) => {
            const active = tagFilter === chip.filterValue;
            return (
              <button
                key={chip.filterValue}
                type="button"
                aria-pressed={active}
                aria-label={chip.label}
                data-testid={`vps-tag-dyn-${tagChipTestIdSlug(chip.label)}`}
                data-tag-auto={chip.isAuto ? 'true' : 'false'}
                onClick={() => onTagFilterChange(active ? 'all' : chip.filterValue)}
                className={`inline-flex max-w-[116px] cursor-pointer items-center gap-1 rounded-full border px-2 py-0.5 text-[10.5px] font-medium transition-colors ${
                  active
                    ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                    : chip.isAuto
                      ? `${autoTagToneClasses(chip.tone)} hover:brightness-95`
                      : 'border-[var(--rh-border-subtle)] bg-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                {chip.isAuto && (
                  <span
                    className="h-[5px] w-[5px] shrink-0 rounded-full bg-current opacity-85"
                    aria-hidden="true"
                  />
                )}
                <span className="truncate">{chip.label}</span>
              </button>
            );
          })}

          {hiddenDynamicTagCount > 0 && (
            <Popover open={moreTagsOpen} onOpenChange={setMoreTagsOpen}>
              <PopoverTrigger
                render={
                  <button
                    type="button"
                    data-testid="vps-tag-more-btn"
                    aria-label={tFallback(
                      locale,
                      'host.tree.moreFiltersTitle',
                      '更多标签筛选',
                      'More tag filters',
                    )}
                    className="cursor-pointer rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[10.5px] font-medium text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-strong)] hover:text-[var(--rh-text-primary)]"
                  >
                    {t('host.tags.moreCount', { count: hiddenDynamicTagCount })}
                  </button>
                }
              />
              <PopoverPopup
                side="bottom"
                align="start"
                className="w-[248px] p-2.5"
                data-testid="vps-tag-more-popover"
              >
                <div className="mb-2 flex items-center justify-between gap-2 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                  <span>
                    {tFallback(
                      locale,
                      'host.tree.moreFiltersTitle',
                      '更多标签筛选',
                      'More tag filters',
                    )}
                  </span>
                  <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                    {hiddenDynamicTagCount}
                  </span>
                </div>
                <div className="flex max-h-[200px] flex-wrap gap-1.5 overflow-y-auto">
                  {overflowDynamicTags.map((chip) => {
                    const active = tagFilter === chip.filterValue;
                    return (
                      <button
                        key={chip.filterValue}
                        type="button"
                        aria-pressed={active}
                        aria-label={chip.label}
                        data-testid={`vps-tag-dyn-${tagChipTestIdSlug(chip.label)}`}
                        data-tag-auto={chip.isAuto ? 'true' : 'false'}
                        onClick={() => {
                          onTagFilterChange(active ? 'all' : chip.filterValue);
                          setMoreTagsOpen(false);
                        }}
                        className={`inline-flex max-w-full cursor-pointer items-center gap-1 rounded-full border px-2 py-0.5 text-[10.5px] font-medium transition-colors ${
                          active
                            ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                            : chip.isAuto
                              ? `${autoTagToneClasses(chip.tone)} hover:brightness-95`
                              : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        {chip.isAuto && (
                          <span
                            className="h-[5px] w-[5px] shrink-0 rounded-full bg-current opacity-85"
                            aria-hidden="true"
                          />
                        )}
                        <span className="truncate">{chip.label}</span>
                        <span className="mono text-[9.5px] opacity-75">{chip.count}</span>
                      </button>
                    );
                  })}
                </div>
              </PopoverPopup>
            </Popover>
          )}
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

              const displayTags = hostTagIndex.get(h.id)?.displayTags ?? [];
              const tagsExpanded = expandedTagHostIds.has(h.id);
              const shownTags = tagsExpanded
                ? displayTags
                : displayTags.slice(0, MAX_CARD_TAGS_COLLAPSED);
              const overflowCount = Math.max(0, displayTags.length - shownTags.length);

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
                          {displayTags.length > 0 && (
                            <div
                              className="mt-1 flex flex-wrap items-center gap-1 pl-3"
                              data-testid={`vps-host-tags-${h.id}`}
                            >
                              {shownTags.map((tag, idx) => (
                                <span
                                  key={`${tag.isAuto ? 'auto' : 'man'}-${tag.dim ?? idx}-${tag.label}`}
                                  title={renderTagTooltip(tag)}
                                  data-testid={`vps-host-tag-${h.id}-${tag.isAuto ? (tag.dim || idx) : `manual-${idx}`}`}
                                  data-tag-kind={tag.isAuto ? 'auto' : 'manual'}
                                  className={`inline-flex max-w-[92px] items-center gap-1 rounded-[var(--rh-radius-sm)] border px-1.5 py-0 text-[9.5px] leading-[15px] ${
                                    tag.isAuto
                                      ? autoTagToneClasses(tag.tone)
                                      : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-muted)]'
                                  }`}
                                >
                                  {tag.isAuto && (
                                    <span
                                      className="h-[4.5px] w-[4.5px] shrink-0 rounded-full bg-current opacity-85"
                                      aria-hidden="true"
                                    />
                                  )}
                                  <span className="truncate">{tag.label}</span>
                                </span>
                              ))}
                              {overflowCount > 0 && (
                                <button
                                  type="button"
                                  title={`${t('host.tags.expandAll')}: ${displayTags.map((d) => d.label).join(' · ')}`}
                                  aria-label={t('host.tags.expandAll')}
                                  data-testid={`vps-host-tags-more-${h.id}`}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    toggleHostTagExpand(h.id);
                                  }}
                                  className="cursor-pointer rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-1 py-0 text-[9.5px] leading-[15px] font-medium text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-strong)] hover:text-[var(--rh-text-primary)]"
                                >
                                  {t('host.tags.moreCount', { count: overflowCount })}
                                </button>
                              )}
                              {tagsExpanded && displayTags.length > MAX_CARD_TAGS_COLLAPSED && (
                                <button
                                  type="button"
                                  aria-label={t('host.tags.collapseTags')}
                                  data-testid={`vps-host-tags-collapse-${h.id}`}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    toggleHostTagExpand(h.id);
                                  }}
                                  className="cursor-pointer rounded-[var(--rh-radius-sm)] px-1 py-0 text-[9.5px] leading-[15px] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                                >
                                  {t('host.tags.collapseTags')}
                                </button>
                              )}
                            </div>
                          )}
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

export const VpsTreeSidebar = memo(VpsTreeSidebarImpl);
