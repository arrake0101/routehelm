import { ChevronDownIcon, SearchIcon, Settings2Icon } from 'lucide-react';
import type * as React from 'react';
import { memo, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import {
  Badge,
  Button,
  Input,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  ScrollArea,
} from '@/components/ui';
import type { MagpieStatus, ModelsDevCatalog } from '@/lib/agent-types';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type { Settings } from '@/lib/settings-schema';
import { isImeComposingKeyEvent } from './agentSessionStore';

export interface ModelPickerPopoverProps {
  settings: Settings;
  magpie: MagpieStatus | null;
  catalog: ModelsDevCatalog | null;
  selectedProviderId: string;
  selectedModelId: string;
  locale: string;
  onSelectModel: (providerId: string, modelId: string) => void;
  onConfigureInSettings?: () => void;
}

interface PickerRow {
  providerId: string;
  providerLabel: string;
  modelId: string;
  contextLabel: string;
  toolCall: boolean;
  isLocal: boolean;
  searchText: string;
}

interface ProviderGroup {
  providerId: string;
  providerLabel: string;
  isLocal: boolean;
  rows: PickerRow[];
}

const INITIAL_MODELS_PER_PROVIDER = 10;
const LOAD_MORE_STEP = 15;

function ModelPickerPopoverImpl({
  settings,
  magpie,
  catalog,
  selectedProviderId,
  selectedModelId,
  locale,
  onSelectModel,
  onConfigureInSettings,
}: ModelPickerPopoverProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState('');
  const deferredSearch = useDeferredValue(search);
  const [providerLimits, setProviderLimits] = useState<Record<string, number>>({});
  const [highlightIndex, setHighlightIndex] = useState(0);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);

  useEffect(() => {
    setProviderLimits({});
    setHighlightIndex(0);
  }, [deferredSearch, open]);

  useEffect(() => {
    if (open) {
      const id =
        typeof requestAnimationFrame === 'function'
          ? requestAnimationFrame(() => searchInputRef.current?.focus())
          : null;
      if (id === null) {
        searchInputRef.current?.focus();
      }
      return () => {
        if (id !== null && typeof cancelAnimationFrame === 'function') {
          cancelAnimationFrame(id);
        }
      };
    }
    setSearch('');
    return undefined;
  }, [open]);

  const hasAnyReadyModel = useMemo(() => {
    if (magpie?.detected) return true;
    return Object.values(settings.agent.providers).some((p) => p.kind !== 'magpie' && p.enabled);
  }, [magpie?.detected, settings.agent.providers]);

  const configuredGroups = useMemo<ProviderGroup[]>(() => {
    if (!open) return [];

    const groups: ProviderGroup[] = [];
    const magpieLocalLabel = translate(locale, 'core.agent.model.magpieLocal');

    if (magpie?.detected) {
      const seen = new Set<string>();
      const rawModels = magpie.models.length > 0 ? magpie.models : ['magpie/qwen3-32b'];
      const rows: PickerRow[] = [];
      for (const mid of rawModels) {
        if (!mid || mid === 'magpie-default' || seen.has(mid)) continue;
        seen.add(mid);
        rows.push({
          providerId: 'magpie-local',
          providerLabel: magpieLocalLabel,
          modelId: mid,
          contextLabel: 'LOCAL',
          toolCall: true,
          isLocal: true,
          searchText: `${mid}\0magpie-local\0${magpieLocalLabel}`.toLowerCase(),
        });
      }
      if (rows.length > 0) {
        groups.push({
          providerId: 'magpie-local',
          providerLabel: magpieLocalLabel,
          isLocal: true,
          rows,
        });
      }
    }

    const sortedEntries = Object.entries(settings.agent.providers)
      .filter(([, p]) => p.kind !== 'magpie' && p.enabled)
      .sort(([idA, a], [idB, b]) => {
        if (a.priority !== b.priority) return a.priority - b.priority;
        return idA.localeCompare(idB);
      });

    for (const [pid, p] of sortedEntries) {
      const seen = new Set<string>();
      const rows: PickerRow[] = [];
      const configuredModels = (p.models ?? []).filter((m) => Boolean(m && m.trim()));

      const matchedCatalogProv =
        configuredModels.length === 0 && catalog?.providers
          ? catalog.providers.find((cp) => cp.id === pid)
          : undefined;

      const providerLabel = matchedCatalogProv?.name || pid;
      const provLower = `${pid}\0${providerLabel}`.toLowerCase();

      if (configuredModels.length > 0) {
        for (const mid of configuredModels) {
          if (seen.has(mid)) continue;
          seen.add(mid);
          rows.push({
            providerId: pid,
            providerLabel,
            modelId: mid,
            contextLabel: '',
            toolCall: true,
            isLocal: false,
            searchText: `${mid.toLowerCase()}\0${provLower}`,
          });
        }
      } else if (matchedCatalogProv) {
        for (const cm of matchedCatalogProv.models) {
          if (!cm.id || seen.has(cm.id)) continue;
          seen.add(cm.id);
          const ctxK =
            cm.contextLen >= 1000
              ? `${Math.round(cm.contextLen / 1000)}K`
              : String(cm.contextLen || '');
          rows.push({
            providerId: pid,
            providerLabel,
            modelId: cm.id,
            contextLabel: ctxK,
            toolCall: cm.toolCall,
            isLocal: false,
            searchText: `${cm.id.toLowerCase()}\0${provLower}`,
          });
        }
      }

      if (rows.length > 0) {
        groups.push({
          providerId: pid,
          providerLabel,
          isLocal: false,
          rows,
        });
      }
    }

    return groups;
  }, [open, magpie, settings.agent.providers, catalog, locale]);

  const filteredGroups = useMemo<ProviderGroup[]>(() => {
    if (!open) return [];
    const q = deferredSearch.trim().toLowerCase();
    const out: ProviderGroup[] = [];

    for (const group of configuredGroups) {
      let rows = q ? group.rows.filter((r) => r.searchText.includes(q)) : group.rows;
      if (rows.length === 0) continue;

      if (!q && group.providerId === selectedProviderId && selectedModelId) {
        const selIdx = rows.findIndex((r) => r.modelId === selectedModelId);
        if (selIdx >= INITIAL_MODELS_PER_PROVIDER) {
          rows = [rows[selIdx], ...rows.slice(0, selIdx), ...rows.slice(selIdx + 1)];
        }
      }

      out.push({ ...group, rows });
    }
    return out;
  }, [open, configuredGroups, deferredSearch, selectedProviderId, selectedModelId]);

  const flatVisibleRows = useMemo<PickerRow[]>(() => {
    const flat: PickerRow[] = [];
    for (const g of filteredGroups) {
      const limit = providerLimits[g.providerId] ?? INITIAL_MODELS_PER_PROVIDER;
      flat.push(...g.rows.slice(0, limit));
    }
    return flat;
  }, [filteredGroups, providerLimits]);

  const clampedHighlight =
    flatVisibleRows.length > 0 ? Math.min(highlightIndex, flatVisibleRows.length - 1) : -1;

  useEffect(() => {
    if (!open || clampedHighlight < 0) return;
    optionRefs.current[clampedHighlight]?.scrollIntoView?.({ block: 'nearest' });
  }, [open, clampedHighlight]);

  const selectedProvCfg = settings.agent.providers[selectedProviderId];
  const magpieKnownOffline = Boolean(magpie && !magpie.detected);
  const selectedIsMagpie = selectedProviderId === 'magpie-local' || selectedProvCfg?.kind === 'magpie';
  const selectedIsReady = selectedIsMagpie
    ? magpie === null || Boolean(magpie.detected)
    : Boolean(selectedProvCfg?.enabled);

  const showWarningState = !selectedIsReady;
  const isOfflineZeroReady = magpieKnownOffline && !selectedIsReady && !hasAnyReadyModel;
  const activeLabel = isOfflineZeroReady
    ? t('core.agent.model.offlineLabel')
    : selectedModelId || selectedProviderId || 'magpie-local';
  const showAsciiLabel = !isOfflineZeroReady;

  const hasSearchQuery = deferredSearch.trim().length > 0;
  let runningFlatIdx = 0;

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
      }}
    >
      <PopoverTrigger
        aria-label={`${t('core.agent.model.selectModel')} ${activeLabel}`}
        data-testid="agent-model-picker-trigger"
        render={
          <Button
            size="xs"
            variant="ghost"
            title={activeLabel}
            className={`h-6 min-w-[96px] max-w-[168px] shrink rounded-full px-2 text-[11px] font-medium ${
              showWarningState
                ? 'bg-[var(--rh-warning-soft)] text-[var(--rh-warning)] hover:bg-[var(--rh-warning-soft)]'
                : 'bg-[var(--rh-bg-subtle)] text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-muted)]'
            }`}
          >
            <span
              className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                showWarningState ? 'bg-[var(--rh-warning)]' : 'bg-[var(--rh-success)]'
              }`}
              aria-hidden="true"
            />
            <span className={showAsciiLabel ? 'mono truncate text-[11px]' : 'truncate text-[11px]'}>
              {showAsciiLabel ? stripCjkInMono(activeLabel) : activeLabel}
            </span>
            <ChevronDownIcon className="h-3 w-3 shrink-0 opacity-70" />
          </Button>
        }
      />
      <PopoverPopup
        side="top"
        align="start"
        sideOffset={8}
        className="w-[336px] p-2.5"
        data-testid="agent-model-picker-popover"
      >
        {open && (
          <div className="flex flex-col gap-2">
            <div className="relative flex items-center">
              <SearchIcon className="pointer-events-none absolute left-2 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
              <Input
                ref={searchInputRef}
                autoFocus
                aria-label={t('core.agent.model.searchPlaceholder')}
                data-testid="agent-model-search-input"
                placeholder={t('core.agent.model.searchPlaceholder')}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                onKeyDown={(e) => {
                  if (isImeComposingKeyEvent(e)) return;
                  if (e.key === 'ArrowDown' && flatVisibleRows.length > 0) {
                    e.preventDefault();
                    setHighlightIndex((idx) => (idx + 1) % flatVisibleRows.length);
                  } else if (e.key === 'ArrowUp' && flatVisibleRows.length > 0) {
                    e.preventDefault();
                    setHighlightIndex(
                      (idx) => (idx - 1 + flatVisibleRows.length) % flatVisibleRows.length,
                    );
                  } else if (e.key === 'Enter' && clampedHighlight >= 0) {
                    e.preventDefault();
                    const picked = flatVisibleRows[clampedHighlight];
                    if (picked) {
                      onSelectModel(picked.providerId, picked.modelId);
                      setOpen(false);
                    }
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    e.stopPropagation();
                    setOpen(false);
                  }
                }}
                className="h-7 pl-7 text-[11.5px]"
              />
            </div>

            <ScrollArea className="max-h-[240px]">
              <div className="flex flex-col gap-2 pr-1">
                {filteredGroups.map((group) => {
                  const limit = providerLimits[group.providerId] ?? INITIAL_MODELS_PER_PROVIDER;
                  const visibleRows = group.rows.slice(0, limit);
                  const remaining = Math.max(0, group.rows.length - visibleRows.length);
                  return (
                    <div
                      key={group.providerId}
                      className="flex flex-col gap-0.5"
                      data-testid={`agent-model-group-${group.providerId}`}
                    >
                      <div className="flex items-center justify-between gap-2 px-2 py-0.5 text-[10.5px] font-semibold text-[var(--rh-text-secondary)]">
                        <span className="truncate">{group.providerLabel}</span>
                        <span className="mono shrink-0 text-[10px] font-normal text-[var(--rh-text-muted)]">
                          {group.rows.length}
                        </span>
                      </div>
                      {visibleRows.map((r) => {
                        const flatIdx = runningFlatIdx;
                        runningFlatIdx += 1;
                        const isSel = r.providerId === selectedProviderId && r.modelId === selectedModelId;
                        const isHl = flatIdx === clampedHighlight;
                        return (
                          <button
                            key={`${r.providerId}:${r.modelId}`}
                            ref={(el) => {
                              optionRefs.current[flatIdx] = el;
                            }}
                            type="button"
                            aria-label={`${t('core.agent.model.selectOption')} ${r.providerId} ${r.modelId}`}
                            data-testid={`agent-model-option-${r.providerId}-${r.modelId}`}
                            data-highlighted={isHl ? 'true' : 'false'}
                            onMouseEnter={() => setHighlightIndex(flatIdx)}
                            className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left text-[11.5px] transition-colors motion-reduce:transition-none ${
                              isSel
                                ? 'bg-[var(--rh-agent-soft)] text-[var(--rh-text-primary)]'
                                : isHl
                                  ? 'bg-[var(--rh-bg-muted)] text-[var(--rh-text-primary)]'
                                  : 'text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)]'
                            }`}
                            onClick={() => {
                              onSelectModel(r.providerId, r.modelId);
                              setOpen(false);
                            }}
                          >
                            <div className="min-w-0">
                              <div className="mono truncate font-medium text-[var(--rh-text-primary)]">
                                {stripCjkInMono(r.modelId)}
                              </div>
                              <div className="truncate text-[10.5px] text-[var(--rh-text-muted)]">
                                {r.providerLabel}
                              </div>
                            </div>
                            <div className="flex shrink-0 items-center gap-1">
                              {r.isLocal && (
                                <Badge variant="agent" className="mono text-[10px]">
                                  {t('core.agent.model.localPin')}
                                </Badge>
                              )}
                              {!r.isLocal && r.contextLabel && (
                                <Badge variant="neutral" className="mono text-[10px]">
                                  {stripCjkInMono(r.contextLabel)}
                                </Badge>
                              )}
                              {r.toolCall && (
                                <Badge variant="success" className="mono text-[10px]">
                                  {t('core.agent.model.toolsBadge')}
                                </Badge>
                              )}
                            </div>
                          </button>
                        );
                      })}
                      {remaining > 0 && (
                        <Button
                          size="xs"
                          variant="ghost"
                          data-testid={`agent-model-load-more-${group.providerId}`}
                          onClick={() =>
                            setProviderLimits((prev) => ({
                              ...prev,
                              [group.providerId]:
                                (prev[group.providerId] ?? INITIAL_MODELS_PER_PROVIDER) +
                                LOAD_MORE_STEP,
                            }))
                          }
                          className="mt-0.5 h-6 w-full justify-center text-[11px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                        >
                          {t('core.agent.model.loadMore', { count: remaining })}
                        </Button>
                      )}
                    </div>
                  );
                })}

                {filteredGroups.length === 0 && (
                  <div
                    className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-3 py-4 text-center text-[11.5px] text-[var(--rh-text-muted)]"
                    data-testid={hasSearchQuery ? 'agent-model-empty-search' : 'agent-model-empty-configured'}
                  >
                    {hasSearchQuery
                      ? t('core.agent.model.noResults')
                      : t('core.agent.model.noConfiguredProviders')}
                  </div>
                )}
              </div>
            </ScrollArea>

            {!selectedIsReady && (
              <div
                className="rounded-[var(--rh-radius-md)] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] px-2.5 py-1.5 text-[11px] leading-snug text-[var(--rh-warning)]"
                data-testid="agent-model-unconfigured-notice"
              >
                {selectedIsMagpie && magpieKnownOffline
                  ? t('core.agent.model.magpieOfflineHint')
                  : t('core.agent.model.unconfiguredHint')}
              </div>
            )}

            {onConfigureInSettings && (
              <div className="border-t border-[var(--rh-border-subtle)] pt-1.5">
                <Button
                  size="xs"
                  variant="ghost"
                  data-testid="agent-model-configure-settings-btn"
                  className="h-6 w-full justify-center gap-1.5 text-[11px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                  onClick={() => {
                    setOpen(false);
                    onConfigureInSettings();
                  }}
                >
                  <Settings2Icon className="h-3 w-3 shrink-0" />
                  <span>{t('core.agent.model.configureMoreProviders')}</span>
                </Button>
              </div>
            )}
          </div>
        )}
      </PopoverPopup>
    </Popover>
  );
}

export const ModelPickerPopover = memo(ModelPickerPopoverImpl);
