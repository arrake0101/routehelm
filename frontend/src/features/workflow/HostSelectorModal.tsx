import {
  CheckIcon,
  GlobeIcon,
  Loader2,
  RotateCcwIcon,
  SearchIcon,
  ServerIcon,
  SparklesIcon,
  TagIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  ScrollArea,
  Switch,
} from '@/components/ui';
import {
  WorkflowApi,
  detectRuntimeMode,
  getActiveAutoTags,
  getHostMergedTagTokens,
  type HostRecord,
} from '@/lib/bridge';
import { formatHostPort } from '@/lib/host-format';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { standaloneResolveHostSelector } from '@/lib/workflow-client-utils';
import type {
  HostSelector,
  HostSelectorMode,
  ResolvedHostTarget,
} from '@/lib/workflow-types';
import { formatWorkflowText, isZhLocale } from './workflowLocalization';

export interface HostSelectorModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  locale: string;
  hosts: HostRecord[];
  /** 'playbook' supports static multi-select + dynamic tag/region matching; 'step-override' picks 1 host or resets to inherit. */
  mode?: 'playbook' | 'step-override';
  selector?: HostSelector;
  selectedHostIds?: string[];
  overrideHostId?: string;
  onApplySelector?: (
    sel: HostSelector,
    resolved: ResolvedHostTarget[],
  ) => void | Promise<void>;
  onSelectOverrideHost?: (hostId: string | null) => void | Promise<void>;
}

const ALL_REGION_KEY = '__all__';
const EMPTY_STRING_ARRAY: string[] = [];

function parseHostTags(tagsJson?: string): string[] {
  if (!tagsJson) return [];
  try {
    const parsed = JSON.parse(tagsJson);
    if (Array.isArray(parsed)) {
      return parsed
        .map((item) => String(item).trim())
        .filter(Boolean);
    }
  } catch {
    // Ignore malformed JSON
  }
  return [];
}

function isHostOnline(host: HostRecord): boolean {
  const status = (host.status || '').trim().toLowerCase();
  if (!status) return true;
  return status !== 'offline' && status !== 'error' && status !== 'unreachable';
}

/**
 * Wave 25 Modal A: Scalable 30-100+ Host Selector & Step Host Override Picker.
 * Route A compliant; zero CJK in `.mono`.
 */
export function HostSelectorModal({
  open,
  onOpenChange,
  locale,
  hosts,
  mode = 'playbook',
  selector,
  selectedHostIds = EMPTY_STRING_ARRAY,
  overrideHostId = '',
  onApplySelector,
  onSelectOverrideHost,
}: HostSelectorModalProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const isStepOverride = mode === 'step-override';
  const t = (k: string, vars?: Record<string, string | number>) =>
    vars ? formatWorkflowText(translate(locale, k, vars), vars) : translate(locale, k);

  const [selectorMode, setSelectorMode] = useState<HostSelectorMode>('static');
  const [search, setSearch] = useState('');
  const [regionFilter, setRegionFilter] = useState<string>(ALL_REGION_KEY);
  const [draftIds, setDraftIds] = useState<Set<string>>(new Set());
  const [draftTags, setDraftTags] = useState<string[]>([]);
  const [draftRegions, setDraftRegions] = useState<string[]>([]);
  const [draftOnlineOnly, setDraftOnlineOnly] = useState<boolean>(true);
  const [backendDynamicResolved, setBackendDynamicResolved] = useState<
    ResolvedHostTarget[] | null
  >(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const selectedIdsKey = selectedHostIds.join('\u0001');
  const selectorKey = selector ? JSON.stringify(selector) : '';

  useEffect(() => {
    if (!open) return;
    setSearch('');
    setRegionFilter(ALL_REGION_KEY);
    setError(null);
    setSaving(false);
    setBackendDynamicResolved(null);

    if (isStepOverride) {
      setSelectorMode('static');
      setDraftIds(new Set(overrideHostId ? [overrideHostId] : []));
      setDraftTags([]);
      setDraftRegions([]);
      setDraftOnlineOnly(false);
    } else {
      const initialMode: HostSelectorMode =
        selector?.mode === 'dynamic' ? 'dynamic' : 'static';
      setSelectorMode(initialMode);
      const initialIds =
        selector?.mode === 'static' && selector.hostIds?.length
          ? selector.hostIds
          : selectedHostIds;
      setDraftIds(new Set(initialIds));
      setDraftTags(Array.isArray(selector?.tags) ? [...selector.tags] : []);
      setDraftRegions(Array.isArray(selector?.regions) ? [...selector.regions] : []);
      setDraftOnlineOnly(
        selector?.onlineOnly !== undefined ? Boolean(selector.onlineOnly) : true,
      );
    }
    // Keyed on primitive serializations so inline array/object props never reset user edits or loop.
  }, [open, isStepOverride, overrideHostId, selectorKey, selectedIdsKey]);

  const availableRegions = useMemo(() => {
    const set = new Set<string>();
    for (const h of hosts) {
      const r = (h.region || '').trim();
      if (r) set.add(r);
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [hosts]);

  const availableTagChips = useMemo(() => {
    const byKey = new Map<
      string,
      { label: string; isAuto: boolean; count: number }
    >();
    const bump = (rawLabel: string, isAuto: boolean) => {
      const label = rawLabel.trim();
      const key = label.toLowerCase();
      if (!label) return;
      const existing = byKey.get(key);
      if (existing) {
        existing.count += 1;
        if (isAuto) existing.isAuto = true;
      } else {
        byKey.set(key, { label, isAuto, count: 1 });
      }
    };
    for (const h of hosts) {
      const seenOnHost = new Set<string>();
      for (const item of getActiveAutoTags(h.autoTagsJson, locale)) {
        const key = item.label.trim().toLowerCase();
        if (!key || seenOnHost.has(key)) continue;
        seenOnHost.add(key);
        bump(item.label, true);
      }
      for (const tag of parseHostTags(h.tagsJson)) {
        const key = tag.trim().toLowerCase();
        if (!key || seenOnHost.has(key)) continue;
        seenOnHost.add(key);
        bump(tag, false);
      }
      if (h.role && h.role.trim()) {
        const key = h.role.trim().toLowerCase();
        if (!seenOnHost.has(key)) {
          seenOnHost.add(key);
          bump(h.role.trim(), false);
        }
      }
    }
    return Array.from(byKey.values()).sort(
      (a, b) => b.count - a.count || a.label.localeCompare(b.label),
    );
  }, [hosts, locale]);

  const filteredStaticHosts = useMemo(() => {
    const q = search.trim().toLowerCase();
    return hosts.filter((h) => {
      if (regionFilter !== ALL_REGION_KEY && (h.region || '').trim() !== regionFilter) {
        return false;
      }
      if (!q) return true;
      const mergedTags = getHostMergedTagTokens(h.tagsJson, h.autoTagsJson).join(' ');
      const haystack = `${h.name} ${h.host} ${h.port} ${h.region || ''} ${h.role || ''} ${h.provider || ''} ${mergedTags}`.toLowerCase();
      return haystack.includes(q);
    });
  }, [hosts, search, regionFilter]);

  const draftSelector = useMemo<HostSelector>(() => {
    if (selectorMode === 'dynamic' && !isStepOverride) {
      return {
        mode: 'dynamic',
        tags: draftTags,
        regions: draftRegions,
        onlineOnly: draftOnlineOnly,
      };
    }
    return {
      mode: 'static',
      hostIds: Array.from(draftIds),
      onlineOnly: false,
    };
  }, [selectorMode, isStepOverride, draftTags, draftRegions, draftOnlineOnly, draftIds]);

  const localResolved = useMemo(
    () => standaloneResolveHostSelector(draftSelector, hosts),
    [draftSelector, hosts],
  );

  // Sync dynamic matches with backend when running in Wails/HTTP mode
  useEffect(() => {
    if (!open || isStepOverride || selectorMode !== 'dynamic') {
      setBackendDynamicResolved(null);
      return;
    }
    if (detectRuntimeMode() === 'standalone') {
      setBackendDynamicResolved(null);
      return;
    }
    let cancelled = false;
    void WorkflowApi.resolveHostSelector(draftSelector)
      .then((list) => {
        if (!cancelled) setBackendDynamicResolved(list);
      })
      .catch(() => {
        if (!cancelled) setBackendDynamicResolved(null);
      });
    return () => {
      cancelled = true;
    };
  }, [open, isStepOverride, selectorMode, draftSelector]);

  const effectiveResolved =
    selectorMode === 'dynamic' && backendDynamicResolved
      ? backendDynamicResolved
      : localResolved;

  const toggleStaticHost = (hostId: string) => {
    setError(null);
    if (isStepOverride) {
      setDraftIds(new Set([hostId]));
      return;
    }
    setDraftIds((prev) => {
      const next = new Set(prev);
      if (next.has(hostId)) next.delete(hostId);
      else next.add(hostId);
      return next;
    });
  };

  const handleSelectAllVisible = () => {
    setError(null);
    setDraftIds((prev) => {
      const next = new Set(prev);
      for (const h of filteredStaticHosts) next.add(h.id);
      return next;
    });
  };

  const handleClearSelection = () => {
    setError(null);
    setDraftIds(new Set());
  };

  const toggleDynamicTag = (tag: string) => {
    setError(null);
    const lower = tag.toLowerCase();
    setDraftTags((prev) =>
      prev.some((item) => item.toLowerCase() === lower)
        ? prev.filter((item) => item.toLowerCase() !== lower)
        : [...prev, tag],
    );
  };

  const toggleDynamicRegion = (region: string) => {
    setError(null);
    setDraftRegions((prev) =>
      prev.includes(region) ? prev.filter((item) => item !== region) : [...prev, region],
    );
  };

  const handleApply = async () => {
    if (saving) return;
    setError(null);
    if (isStepOverride) {
      const picked = Array.from(draftIds)[0] || null;
      if (!picked) {
        setError(t('workflow.hostModal.needOneHost'));
        return;
      }
      setSaving(true);
      try {
        await onSelectOverrideHost?.(picked);
        onOpenChange(false);
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        setSaving(false);
      }
      return;
    }

    if (selectorMode === 'static' && draftIds.size === 0) {
      setError(t('workflow.hostModal.needOneHost'));
      return;
    }

    setSaving(true);
    try {
      await onApplySelector?.(draftSelector, effectiveResolved);
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleResetInherit = async () => {
    if (saving) return;
    setError(null);
    setSaving(true);
    try {
      await onSelectOverrideHost?.(null);
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const titleText = isStepOverride
    ? t('workflow.hostModal.titleStepOverride', { count: hosts.length })
    : t('workflow.hostModal.titlePlaybook', { count: hosts.length });
  const subtitleText = isStepOverride
    ? t('workflow.hostModal.subtitleStepOverride')
    : t('workflow.hostModal.subtitlePlaybook');

  return (
    <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
      <DialogPopup
        className="flex max-h-[86vh] w-[min(640px,94vw)] flex-col overflow-hidden"
        data-testid="host-selector-modal"
        aria-label={titleText}
        closeLabel={t('core.confirm.cancel')}
      >
        <DialogHeader className="shrink-0">
          <DialogTitle className="flex items-center gap-2">
            <ServerIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <span>{titleText}</span>
          </DialogTitle>
          <DialogDescription>{subtitleText}</DialogDescription>
        </DialogHeader>

        {/* Mode toggle bar (playbook mode only) */}
        {!isStepOverride && (
          <div className="flex shrink-0 items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-4 py-2">
            <div className="inline-flex rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5">
              <button
                type="button"
                data-testid="host-selector-mode-static"
                onClick={() => setSelectorMode('static')}
                className={`cursor-pointer rounded-[var(--rh-radius-sm)] px-3 py-1 text-[12px] font-medium transition-colors ${
                  selectorMode === 'static'
                    ? 'bg-[var(--rh-primary)] text-[var(--rh-primary-fg)]'
                    : 'text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                {t('workflow.hostModal.modeStatic')}
              </button>
              <button
                type="button"
                data-testid="host-selector-mode-dynamic"
                onClick={() => setSelectorMode('dynamic')}
                className={`cursor-pointer rounded-[var(--rh-radius-sm)] px-3 py-1 text-[12px] font-medium transition-colors ${
                  selectorMode === 'dynamic'
                    ? 'bg-[var(--rh-primary)] text-[var(--rh-primary-fg)]'
                    : 'text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                {t('workflow.hostModal.modeDynamic')}
              </button>
            </div>

            <span
              className="text-[11.5px] font-medium text-[var(--rh-text-muted)]"
              data-testid="host-selector-summary"
            >
              {selectorMode === 'dynamic'
                ? t('workflow.hostModal.dynamicMatchedCount', {
                    count: effectiveResolved.length,
                  })
                : t('workflow.hostModal.selectedCount', { count: draftIds.size })}
            </span>
          </div>
        )}

        {/* Body */}
        <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 py-3">
          {error && (
            <Alert variant="danger" data-testid="host-selector-error">
              {error}
            </Alert>
          )}

          {!isStepOverride && selectorMode === 'dynamic' ? (
            <div className="flex flex-col gap-3" data-testid="host-selector-dynamic-panel">
              {/* Tag selector pills (merged manual + unmuted auto-tags) */}
              <div className="flex flex-col gap-1.5">
                <div className="flex items-center gap-1.5 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                  <TagIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                  <span>{t('workflow.hostModal.dynamicTagsLabel')}</span>
                </div>
                <p className="text-[11px] text-[var(--rh-text-muted)]">
                  {t('workflow.hostModal.dynamicAutoTagsHint')}
                </p>
                <div className="flex flex-wrap gap-1.5">
                  {availableTagChips.length === 0 ? (
                    <span className="text-[11.5px] text-[var(--rh-text-muted)]">
                      {isZh ? '当前主机尚未配置标签，将按区域与在线状态匹配。' : 'No host tags configured yet; matching by region and online status.'}
                    </span>
                  ) : (
                    availableTagChips.map((chip) => {
                      const active = draftTags.some(
                        (item) => item.toLowerCase() === chip.label.toLowerCase(),
                      );
                      return (
                        <button
                          key={chip.label}
                          type="button"
                          data-testid={`host-selector-tag-${chip.label}`}
                          data-tag-source={chip.isAuto ? 'auto' : 'manual'}
                          aria-pressed={active}
                          onClick={() => toggleDynamicTag(chip.label)}
                          className={`inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-md)] border px-2.5 py-1 text-[12px] font-medium transition-colors ${
                            active
                              ? 'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-[var(--rh-primary-fg)]'
                              : chip.isAuto
                                ? 'border-[var(--rh-primary)]/35 bg-[var(--rh-primary-soft)]/45 text-[var(--rh-text-primary)] hover:border-[var(--rh-primary)]'
                                : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] text-[var(--rh-text-primary)] hover:border-[var(--rh-primary)]'
                          }`}
                        >
                          {chip.isAuto && (
                            <SparklesIcon
                              aria-hidden="true"
                              className={`h-3 w-3 shrink-0 ${
                                active ? 'text-[var(--rh-primary-fg)]' : 'text-[var(--rh-primary)]'
                              }`}
                            />
                          )}
                          <span>{chip.label}</span>
                          <span
                            className={`mono text-[10px] ${
                              active ? 'opacity-85' : 'text-[var(--rh-text-muted)]'
                            }`}
                          >
                            {chip.count}
                          </span>
                        </button>
                      );
                    })
                  )}
                </div>
              </div>

              {/* Region selector pills */}
              {availableRegions.length > 0 && (
                <div className="flex flex-col gap-1.5">
                  <div className="flex items-center gap-1.5 text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                    <GlobeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                    <span>{t('workflow.hostModal.dynamicRegionsLabel')}</span>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {availableRegions.map((reg) => {
                      const active = draftRegions.includes(reg);
                      return (
                        <button
                          key={reg}
                          type="button"
                          data-testid={`host-selector-dyn-region-${reg}`}
                          aria-pressed={active}
                          onClick={() => toggleDynamicRegion(reg)}
                          className={`cursor-pointer rounded-full border px-2.5 py-0.5 text-[11.5px] font-medium transition-colors ${
                            active
                              ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]'
                              : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-strong)]'
                          }`}
                        >
                          {reg}
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Online-only switch */}
              <label className="flex cursor-pointer items-center justify-between gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-2">
                <span className="text-[12px] text-[var(--rh-text-primary)]">
                  {t('workflow.hostModal.dynamicOnlineOnly')}
                </span>
                <Switch
                  checked={draftOnlineOnly}
                  aria-label={t('workflow.hostModal.dynamicOnlineOnly')}
                  data-testid="host-selector-online-only"
                  onCheckedChange={setDraftOnlineOnly}
                />
              </label>

              {/* Live matched preview grid */}
              <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 p-3">
                <div className="flex items-center justify-between gap-2 text-[11.5px]">
                  <span className="font-semibold text-[var(--rh-text-primary)]">
                    {t('workflow.hostModal.dynamicPreviewTitle', {
                      count: effectiveResolved.length,
                    })}
                  </span>
                </div>
                {effectiveResolved.length === 0 ? (
                  <div
                    className="py-5 text-center text-[11.5px] text-[var(--rh-text-muted)]"
                    data-testid="host-selector-dynamic-empty"
                  >
                    {t('workflow.hostModal.dynamicEmpty')}
                  </div>
                ) : (
                  <ScrollArea className="max-h-[200px]">
                    <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
                      {effectiveResolved.map((h) => (
                        <div
                          key={h.id}
                          className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] px-2.5 py-1.5 text-[11.5px]"
                        >
                          <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
                            {h.name}
                          </span>
                          {h.address && (
                            <span className="mono shrink-0 text-[11px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(h.address)}
                            </span>
                          )}
                        </div>
                      ))}
                    </div>
                  </ScrollArea>
                )}
              </div>
            </div>
          ) : (
            <div className="flex flex-col gap-2.5" data-testid="host-selector-static-panel">
              {/* Instant search + Select Visible / Clear */}
              <div className="flex flex-wrap items-center gap-2">
                <div className="relative min-w-[200px] flex-1">
                  <SearchIcon className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--rh-text-muted)]" />
                  <Input
                    type="text"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    placeholder={t('workflow.hostModal.searchPlaceholder')}
                    aria-label={t('workflow.hostModal.searchPlaceholder')}
                    data-testid="host-selector-search"
                    className="h-8 pl-8 text-[12px]"
                  />
                </div>
                {!isStepOverride && (
                  <>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="host-selector-select-visible"
                      onClick={handleSelectAllVisible}
                      disabled={filteredStaticHosts.length === 0}
                    >
                      {t('workflow.hostModal.selectAllVisible', {
                        count: filteredStaticHosts.length,
                      })}
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      data-testid="host-selector-clear"
                      onClick={handleClearSelection}
                      disabled={draftIds.size === 0}
                    >
                      {t('workflow.hostModal.clearAll')}
                    </Button>
                  </>
                )}
              </div>

              {/* Region filter pills */}
              {availableRegions.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  <button
                    type="button"
                    data-testid="host-selector-region-all"
                    onClick={() => setRegionFilter(ALL_REGION_KEY)}
                    className={`cursor-pointer rounded-full border px-2.5 py-0.5 text-[11.5px] transition-colors ${
                      regionFilter === ALL_REGION_KEY
                        ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-primary)]'
                        : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                    }`}
                  >
                    {t('workflow.hostModal.allRegions')}
                  </button>
                  {availableRegions.map((reg) => (
                    <button
                      key={reg}
                      type="button"
                      data-testid={`host-selector-region-${reg}`}
                      onClick={() => setRegionFilter(reg)}
                      className={`cursor-pointer rounded-full border px-2.5 py-0.5 text-[11.5px] transition-colors ${
                        regionFilter === reg
                          ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-primary)]'
                          : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                      }`}
                    >
                      {reg}
                    </button>
                  ))}
                </div>
              )}

              {/* Host list */}
              <ScrollArea className="max-h-[290px] rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)]">
                {filteredStaticHosts.length === 0 ? (
                  <div
                    className="px-4 py-8 text-center text-[12px] text-[var(--rh-text-muted)]"
                    data-testid="host-selector-static-empty"
                  >
                    {t('workflow.hostModal.dynamicEmpty')}
                  </div>
                ) : (
                  <div className="divide-y divide-[var(--rh-border-subtle)]">
                    {filteredStaticHosts.map((h) => {
                      const checked = draftIds.has(h.id);
                      const online = isHostOnline(h);
                      const addr = formatHostPort(h.host, h.port);
                      const metaBadge = [h.region, h.role].filter(Boolean).join(' · ');
                      return (
                        <button
                          key={h.id}
                          type="button"
                          role={isStepOverride ? 'radio' : 'checkbox'}
                          aria-checked={checked}
                          data-testid={`host-selector-row-${h.id}`}
                          onClick={() => toggleStaticHost(h.id)}
                          className={`flex w-full cursor-pointer items-center justify-between gap-3 px-3 py-2 text-left text-[12px] transition-colors hover:bg-[var(--rh-bg-subtle)] ${
                            checked ? 'bg-[var(--rh-primary-soft)]/45' : ''
                          }`}
                        >
                          <div className="flex min-w-0 items-center gap-2.5">
                            <span
                              className={`inline-flex h-4 w-4 shrink-0 items-center justify-center rounded border transition-colors ${
                                checked
                                  ? 'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-[var(--rh-primary-fg)]'
                                  : 'border-[var(--rh-border-strong)] bg-[var(--rh-bg-elevated)]'
                              }`}
                            >
                              {checked && <CheckIcon className="h-3 w-3" />}
                            </span>
                            <span
                              aria-hidden="true"
                              className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                                online ? 'bg-[var(--rh-success)]' : 'bg-[var(--rh-danger)]'
                              }`}
                            />
                            <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
                              {h.name}
                            </span>
                            {metaBadge && (
                              <Badge
                                variant="neutral"
                                className="shrink-0 px-1.5 py-0 text-[10px]"
                              >
                                {metaBadge}
                              </Badge>
                            )}
                          </div>
                          <div className="flex shrink-0 items-center gap-2">
                            <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(addr)}
                            </span>
                            {!online && (
                              <Badge variant="danger" className="px-1.5 py-0 text-[10px]">
                                {isZh ? '离线' : 'Offline'}
                              </Badge>
                            )}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                )}
              </ScrollArea>
            </div>
          )}
        </div>

        <DialogFooter className="shrink-0 flex-wrap justify-between gap-2 border-t border-[var(--rh-border-subtle)] px-4 py-3">
          <div className="flex items-center gap-2">
            {isStepOverride && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={saving}
                data-testid="host-selector-reset-inherit-btn"
                onClick={() => void handleResetInherit()}
              >
                <RotateCcwIcon className="h-3.5 w-3.5" />
                <span>{t('workflow.hostModal.resetInheritBtn')}</span>
              </Button>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={saving}
              data-testid="host-selector-cancel-btn"
              onClick={() => onOpenChange(false)}
            >
              {t('core.confirm.cancel')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="primary"
              disabled={saving}
              data-testid="host-selector-apply-btn"
              onClick={() => void handleApply()}
            >
              {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              <span>{t('workflow.hostModal.applyBtn')}</span>
            </Button>
          </div>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
