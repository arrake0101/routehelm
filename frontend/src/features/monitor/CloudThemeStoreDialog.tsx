import {
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  Loader2,
  MonitorIcon,
  PaletteIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SearchIcon,
  SparklesIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Checkbox,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Textarea,
  cn,
} from '@/components/ui';
import {
  ProbeApi,
  type ApplyCFSMThemeResult,
  type CFSMThemeEntry,
  type CFSMThemeState,
  type MonitorDashboardLayout,
  type MonitorDashboardTheme,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  getSkinDefinition,
  mapCloudThemeToSkin,
  type ResolvedMonitorSkin,
} from './monitorSkins';
import { isSafeHttpUrl, openExternalUrl } from './monitorUtils';

export interface CloudThemeStoreDialogProps {
  open: boolean;
  locale: string;
  activeLocalTheme?: MonitorDashboardTheme;
  resolvedLocalSkin?: ResolvedMonitorSkin;
  onOpenChange: (open: boolean) => void;
  onThemeApplied?: (result: ApplyCFSMThemeResult) => void;
  onThemeLoaded?: (state: CFSMThemeState) => void;
  onApplyLocalSkin?: (
    skin: MonitorDashboardTheme,
    recommendedLayout?: MonitorDashboardLayout,
  ) => void;
}

type ThemeTagFilter = 'all' | 'official' | 'cards' | 'dial' | 'atlas' | 'terminal';

const THEME_TAG_FILTERS: ThemeTagFilter[] = ['all', 'official', 'cards', 'dial', 'atlas', 'terminal'];

function matchesThemeTag(entry: CFSMThemeEntry, tag: ThemeTagFilter): boolean {
  if (tag === 'all') return true;
  const skin = mapCloudThemeToSkin(entry.themeUrl, entry.name, entry.id);
  const entryTags = (entry.tags ?? []).map((t) => t.toLowerCase()).join(' ');
  const hay = `${entry.id} ${entry.name} ${entry.description ?? ''} ${entryTags}`.toLowerCase();
  if (tag === 'official') return Boolean(entry.official) || !entry.themeUrl;
  if (tag === 'cards') return skin === 'lumina' || skin === 'routehelm' || /card|bento|glass|modern/.test(hay);
  if (tag === 'dial') return skin === 'horizon' || /dial|ring|horizon|flat|gauge/.test(hay);
  if (tag === 'atlas') return skin === 'atlas' || /atlas|minimal|table|ops|emerald/.test(hay);
  if (tag === 'terminal') return skin === 'crt' || /crt|terminal|retro|geek|ascii/.test(hay);
  return true;
}

function ThemeMiniaturePreview({
  entry,
  skin,
}: {
  entry: CFSMThemeEntry;
  skin: ResolvedMonitorSkin;
}): React.ReactElement {
  if (skin === 'lumina') {
    return (
      <div
        data-monitor-skin="lumina"
        className="flex h-[70px] flex-col justify-between overflow-hidden border-b border-[var(--rh-mon-border)] bg-[var(--rh-mon-canvas)] p-2"
      >
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-1.5">
            <span className="h-1.5 w-12 rounded-full bg-[var(--rh-mon-accent)]" />
            <span className="h-1.5 w-6 rounded-full bg-[var(--rh-mon-chip-bg)]" />
          </div>
          <span className="h-2 w-2 rounded-full bg-[var(--rh-success)]" />
        </div>
        <div className="grid grid-cols-3 gap-1.5">
          {[68, 44, 82].map((w, idx) => (
            <div
              key={idx}
              className="flex h-8 flex-col justify-between rounded-[6px] border border-[var(--rh-mon-border)] bg-[var(--rh-mon-surface)] p-1.5 shadow-2xs"
            >
              <span className="h-1 w-6 rounded bg-[var(--rh-text-muted)]/40" />
              <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]">
                <div
                  className="h-full rounded-full bg-[var(--rh-mon-accent)]"
                  style={{ width: `${w}%` }}
                />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (skin === 'crt') {
    return (
      <div
        data-monitor-skin="crt"
        className="mono flex h-[70px] flex-col justify-between overflow-hidden border-b border-[var(--rh-mon-border)] bg-[var(--rh-mon-canvas)] p-2 text-[9px] leading-tight text-[var(--rh-mon-accent)]"
      >
        <div className="flex items-center justify-between border-b border-[var(--rh-mon-border)] pb-0.5">
          <span>SYS://CFSM</span>
          <span>[OK]</span>
        </div>
        <div className="flex flex-col gap-0.5 text-[8.5px] text-[var(--rh-text-secondary)]">
          <span>CPU [######----] 62%</span>
          <span>MEM [####------] 41%</span>
          <span className="text-[var(--rh-mon-rx)]">NET 14.2M / 9.8M</span>
        </div>
      </div>
    );
  }

  if (skin === 'atlas') {
    return (
      <div
        data-monitor-skin="atlas"
        className="flex h-[70px] flex-col justify-between overflow-hidden border-b border-[var(--rh-mon-border)] bg-[var(--rh-mon-canvas)] p-2 text-[var(--rh-text-primary)]"
      >
        <div className="flex items-center justify-between border-b border-[var(--rh-mon-border)] pb-0.5">
          <span className="mono text-[9px] font-semibold tracking-wider text-[var(--rh-mon-accent)]">
            ATLAS
          </span>
          <span className="h-1.5 w-8 bg-[var(--rh-mon-accent)]" />
        </div>
        <div className="grid grid-cols-2 gap-1.5">
          <div className="h-8 border border-[var(--rh-mon-border)] bg-[var(--rh-mon-surface)] p-1">
            <svg viewBox="0 0 80 22" className="h-full w-full" aria-hidden="true">
              <path
                d="M 2 16 L 16 14 L 30 15 L 44 9 L 58 11 L 78 6"
                fill="none"
                stroke="var(--rh-mon-ct)"
                strokeWidth="1.6"
              />
            </svg>
          </div>
          <div className="h-8 border border-[var(--rh-mon-border)] bg-[var(--rh-mon-surface)] p-1">
            <svg viewBox="0 0 80 22" className="h-full w-full" aria-hidden="true">
              <path
                d="M 2 14 L 18 11 L 34 12 L 50 7 L 64 10 L 78 8"
                fill="none"
                stroke="var(--rh-mon-cu)"
                strokeWidth="1.6"
              />
            </svg>
          </div>
        </div>
      </div>
    );
  }

  if (skin === 'horizon') {
    const r = 11;
    const c = 2 * Math.PI * r;
    return (
      <div
        data-monitor-skin="horizon"
        className="flex h-[70px] flex-col justify-between overflow-hidden border-b border-[var(--rh-mon-border)] bg-[var(--rh-mon-canvas)] p-2"
      >
        <div className="flex items-center justify-between">
          <span className="h-1.5 w-12 rounded-full bg-[var(--rh-mon-accent)]" />
          <span className="h-1.5 w-7 rounded-full bg-[var(--rh-mon-chip-bg)]" />
        </div>
        <div className="grid grid-cols-3 gap-1.5">
          {[58, 42, 74].map((pct, idx) => (
            <div
              key={idx}
              className="flex h-9 items-center justify-center rounded-[7px] border border-[var(--rh-mon-border)] bg-[var(--rh-mon-surface)]"
            >
              <svg width="28" height="28" viewBox="0 0 28 28" className="-rotate-90" aria-hidden="true">
                <circle
                  cx="14"
                  cy="14"
                  r={r}
                  fill="none"
                  stroke="var(--rh-bg-muted)"
                  strokeWidth="3"
                />
                <circle
                  cx="14"
                  cy="14"
                  r={r}
                  fill="none"
                  stroke={idx === 2 ? 'var(--rh-mon-tx)' : 'var(--rh-mon-accent)'}
                  strokeWidth="3"
                  strokeLinecap="round"
                  strokeDasharray={c}
                  strokeDashoffset={c * (1 - pct / 100)}
                />
              </svg>
            </div>
          ))}
        </div>
      </div>
    );
  }

  return (
    <div
      data-monitor-skin="routehelm"
      className="flex h-[70px] flex-col justify-between overflow-hidden border-b border-[var(--rh-mon-border)] bg-[var(--rh-mon-canvas)] p-2"
    >
      <div className="flex items-center justify-between">
        <span className="h-1.5 w-14 rounded bg-[var(--rh-text-primary)]/70" />
        <span className="mono text-[9px] text-[var(--rh-text-muted)]">
          {entry.official ? 'OFFICIAL' : 'NATIVE'}
        </span>
      </div>
      <div className="grid grid-cols-3 gap-1.5">
        {[55, 72, 38].map((w, idx) => (
          <div
            key={idx}
            className="flex h-8 flex-col justify-between rounded-[4px] border border-[var(--rh-mon-border)] border-l-2 border-l-[var(--rh-success)] bg-[var(--rh-mon-surface)] p-1.5"
          >
            <span className="h-1 w-7 rounded bg-[var(--rh-text-muted)]/40" />
            <div className="h-1.5 w-full rounded bg-[var(--rh-bg-muted)]">
              <div
                className="h-full rounded bg-[var(--rh-mon-accent)]"
                style={{ width: `${w}%` }}
              />
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

export function CloudThemeStoreDialog({
  open,
  locale,
  activeLocalTheme = 'sync',
  resolvedLocalSkin = 'routehelm',
  onOpenChange,
  onThemeApplied,
  onThemeLoaded,
  onApplyLocalSkin,
}: CloudThemeStoreDialogProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const onThemeLoadedRef = useRef(onThemeLoaded);
  onThemeLoadedRef.current = onThemeLoaded;

  const [themeState, setThemeState] = useState<CFSMThemeState | null>(null);
  const [loading, setLoading] = useState(false);
  const [busyAction, setBusyAction] = useState<'apply' | 'preview' | 'reset' | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  const [searchQuery, setSearchQuery] = useState('');
  const [tagFilter, setTagFilter] = useState<ThemeTagFilter>('all');

  const [selectedUrl, setSelectedUrl] = useState('');
  const [siteTitle, setSiteTitle] = useState('');
  const [showOptions, setShowOptions] = useState(false);
  const [optionsJson, setOptionsJson] = useState('');
  const [saveAsDefault, setSaveAsDefault] = useState(false);
  const [syncLocalOnApply, setSyncLocalOnApply] = useState(true);

  const loadThemes = useCallback(async () => {
    setLoading(true);
    setErrorMsg('');
    try {
      const st = await ProbeApi.listCFSMThemes();
      setThemeState(st);
      onThemeLoadedRef.current?.(st);
      setSelectedUrl(st.activeThemeUrl || '');
      setSiteTitle(st.siteTitle || '');
      if (st.themeOptions && Object.keys(st.themeOptions).length > 0) {
        setOptionsJson(JSON.stringify(st.themeOptions, null, 2));
      } else {
        setOptionsJson('');
      }
      setSaveAsDefault(Boolean(st.defaultThemeUrl && st.defaultThemeUrl === st.activeThemeUrl));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    setNoticeMsg('');
    void loadThemes();
  }, [open, loadThemes]);

  const parsedOptions = useMemo<{
    valid: boolean;
    value?: Record<string, unknown>;
  }>(() => {
    const raw = optionsJson.trim();
    if (!raw) return { valid: true, value: undefined };
    try {
      const parsed: unknown = JSON.parse(raw);
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        return { valid: true, value: parsed as Record<string, unknown> };
      }
      return { valid: false };
    } catch {
      return { valid: false };
    }
  }, [optionsJson]);

  const selectedEntry = useMemo(
    () => themeState?.themes.find((item) => (item.themeUrl || '').trim() === selectedUrl.trim()) ?? null,
    [selectedUrl, themeState?.themes],
  );

  const selectedThemeName = useMemo(() => {
    const trimmed = selectedUrl.trim();
    if (!trimmed) return t('core.monitor.themeStore.officialDefault');
    return selectedEntry?.name || t('core.monitor.themeStore.customThemeLabel');
  }, [selectedUrl, selectedEntry, locale]);

  const selectedMappedSkin = useMemo(
    () => mapCloudThemeToSkin(selectedUrl, selectedEntry?.name, selectedEntry?.id),
    [selectedUrl, selectedEntry],
  );

  const filteredThemes = useMemo(() => {
    const list = themeState?.themes ?? [];
    const q = searchQuery.trim().toLowerCase();
    return list.filter((entry) => {
      if (!matchesThemeTag(entry, tagFilter)) return false;
      if (!q) return true;
      const hay = [
        entry.id,
        entry.name,
        entry.description ?? '',
        entry.author ?? '',
        ...(entry.tags ?? []),
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
  }, [themeState?.themes, searchQuery, tagFilter]);

  const canManage = themeState?.canManage ?? false;
  const activeLocalSkinDef = getSkinDefinition(resolvedLocalSkin);

  const handlePreview = async (targetUrl?: string) => {
    const url = (targetUrl ?? selectedUrl).trim();
    setErrorMsg('');
    setNoticeMsg('');
    setBusyAction('preview');
    try {
      const res = await ProbeApi.previewCFSMTheme(url);
      if (res.previewUrl && isSafeHttpUrl(res.previewUrl)) {
        await openExternalUrl(res.previewUrl);
        setNoticeMsg(t('core.monitor.themeStore.previewOpenedNotice'));
      } else if (themeState?.panelUrl && isSafeHttpUrl(themeState.panelUrl)) {
        await openExternalUrl(themeState.panelUrl);
        setNoticeMsg(t('core.monitor.themeStore.previewOpenedNotice'));
      } else if (res.message) {
        setNoticeMsg(res.message);
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleApplyLocal = () => {
    if (!onApplyLocalSkin) return;
    const def = getSkinDefinition(selectedMappedSkin);
    setErrorMsg('');
    onApplyLocalSkin(selectedMappedSkin);
    setNoticeMsg(
      t('core.monitor.themeStore.appliedLocalNotice', {
        skin: t(def.nameKey),
      }),
    );
  };

  const handleApply = async (overrideUrl?: string) => {
    if (!canManage) return;
    if (!parsedOptions.valid) {
      setErrorMsg(t('core.monitor.themeStore.optionsInvalidJson'));
      return;
    }
    const targetUrl = (overrideUrl !== undefined ? overrideUrl : selectedUrl).trim();
    const isReset = overrideUrl === '';
    setErrorMsg('');
    setNoticeMsg('');
    setBusyAction(isReset ? 'reset' : 'apply');
    try {
      const res = await ProbeApi.applyCFSMTheme({
        themeUrl: targetUrl,
        ...(siteTitle.trim() ? { siteTitle: siteTitle.trim() } : {}),
        ...(parsedOptions.value ? { themeOptions: parsedOptions.value } : {}),
        saveAsDefault,
      });
      setSelectedUrl(res.activeThemeUrl || '');
      const displayName = res.activeThemeName || t('core.monitor.themeStore.officialDefault');
      setNoticeMsg(t('core.monitor.themeStore.appliedNotice', { name: displayName }));
      if (syncLocalOnApply && onApplyLocalSkin) {
        onApplyLocalSkin('sync');
      }
      onThemeApplied?.(res);
      await loadThemes();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="flex max-h-[88vh] w-[94vw] max-w-[900px] flex-col overflow-hidden"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="cloud-theme-store-dialog"
      >
        <DialogHeader>
          <div className="flex flex-wrap items-center gap-2">
            <DialogTitle className="flex items-center gap-2">
              <PaletteIcon className="h-4 w-4 text-[var(--rh-brand-text)]" />
              <span>{t('core.monitor.themeStore.title')}</span>
            </DialogTitle>
            <Badge variant="primary" className="mono text-[10px]">
              CFSM-Theme-Store
            </Badge>
            {themeState?.catalogSource && (
              <Badge variant="neutral" className="mono text-[10px]">
                {stripCjkInMono(themeState.catalogSource)}
              </Badge>
            )}
          </div>
          <DialogDescription>{t('core.monitor.themeStore.subtitle')}</DialogDescription>
        </DialogHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-2.5 overflow-y-auto px-4 py-2.5 text-[12px]">
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[11.5px] text-[var(--rh-text-muted)]">
                {t('core.monitor.themeStore.activeLabel')}:
              </span>
              <span
                className="font-semibold text-[var(--rh-text-primary)]"
                data-testid="theme-store-active-name"
              >
                {themeState?.activeThemeName || t('core.monitor.themeStore.officialDefault')}
              </span>
              <Badge
                variant="neutral"
                data-testid="theme-store-local-skin-badge"
                className="gap-1 px-1.5 py-0 text-[10px]"
              >
                <MonitorIcon className="h-2.5 w-2.5 text-[var(--rh-brand-text)]" />
                <span>
                  {t('core.monitor.themeStore.localSkinPrefix')}:{' '}
                  {activeLocalTheme === 'sync'
                    ? `${t('core.monitor.skin.sync')} · ${t(activeLocalSkinDef.nameKey)}`
                    : t(activeLocalSkinDef.nameKey)}
                </span>
              </Badge>
              {themeState?.panelUrl && isSafeHttpUrl(themeState.panelUrl) && (
                <button
                  type="button"
                  onClick={() => void openExternalUrl(themeState.panelUrl)}
                  className="mono inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-[11px] text-[var(--rh-brand-text)] hover:underline"
                >
                  <span>{stripCjkInMono(themeState.panelUrl)}</span>
                  <ExternalLinkIcon className="h-3 w-3" />
                </button>
              )}
            </div>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={loading || Boolean(busyAction)}
              data-testid="theme-store-refresh-btn"
              onClick={() => void loadThemes()}
            >
              <RefreshCwIcon className={cn('h-3 w-3', loading && 'animate-spin')} />
              <span>{t('core.monitor.themeStore.refreshBtn')}</span>
            </Button>
          </div>

          {!loading && themeState && !canManage && (
            <Alert variant="warning" data-testid="theme-store-readonly-alert">
              <AlertDescription>{t('core.monitor.themeStore.cannotManageHint')}</AlertDescription>
            </Alert>
          )}
          {themeState?.warning && (
            <Alert variant="warning">
              <AlertDescription>{themeState.warning}</AlertDescription>
            </Alert>
          )}
          {errorMsg && (
            <Alert variant="danger" data-testid="theme-store-error">
              <AlertDescription>{errorMsg}</AlertDescription>
            </Alert>
          )}
          {noticeMsg && (
            <Alert variant="success" data-testid="theme-store-notice">
              <AlertDescription>{noticeMsg}</AlertDescription>
            </Alert>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="relative flex w-full max-w-[260px] items-center">
              <SearchIcon className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
              <Input
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder={t('core.monitor.themeStore.searchPlaceholder')}
                aria-label={t('core.monitor.themeStore.searchPlaceholder')}
                data-testid="theme-store-search-input"
                className="h-7 pr-7 pl-8 text-[11.5px]"
              />
              {searchQuery && (
                <button
                  type="button"
                  aria-label={t('core.monitor.searchClear')}
                  onClick={() => setSearchQuery('')}
                  className="absolute right-1.5 inline-flex h-4 w-4 cursor-pointer items-center justify-center rounded border-0 bg-transparent text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                >
                  <XIcon className="h-3 w-3" />
                </button>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-1" data-testid="theme-store-tag-filters">
              {THEME_TAG_FILTERS.map((tag) => {
                const active = tagFilter === tag;
                return (
                  <button
                    key={tag}
                    type="button"
                    aria-pressed={active}
                    data-testid={`theme-store-tag-${tag}`}
                    onClick={() => setTagFilter(tag)}
                    className={cn(
                      'inline-flex h-6 cursor-pointer items-center rounded-full border px-2.5 text-[11px] font-medium transition-colors',
                      active
                        ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                        : 'border-transparent bg-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                    )}
                  >
                    {t(`core.monitor.themeStore.tag.${tag}`)}
                  </button>
                );
              })}
            </div>
          </div>

          {loading && !themeState ? (
            <div className="flex items-center justify-center gap-2 py-10 text-[var(--rh-text-muted)]">
              <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-brand-text)]" />
              <span>{t('core.monitor.themeStore.loading')}</span>
            </div>
          ) : filteredThemes.length === 0 ? (
            <div
              className="flex flex-col items-center justify-center gap-2 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] py-8 text-center text-[var(--rh-text-muted)]"
              data-testid="theme-store-no-match"
            >
              <span>{t('core.monitor.themeStore.noMatch')}</span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => {
                  setSearchQuery('');
                  setTagFilter('all');
                }}
              >
                {t('core.monitor.empty.clearFilterBtn')}
              </Button>
            </div>
          ) : (
            <div
              className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3"
              data-testid="theme-store-grid"
            >
              {filteredThemes.map((entry) => {
                const isSelected = (selectedUrl || '').trim() === (entry.themeUrl || '').trim();
                const isActive =
                  (themeState?.activeThemeUrl || '').trim() === (entry.themeUrl || '').trim();
                const isDefault =
                  Boolean(entry.themeUrl) &&
                  (themeState?.defaultThemeUrl || '').trim() === entry.themeUrl.trim();
                const mappedSkin = mapCloudThemeToSkin(entry.themeUrl, entry.name, entry.id);
                const mappedSkinDef = getSkinDefinition(mappedSkin);

                return (
                  <div
                    key={entry.id}
                    role="button"
                    tabIndex={0}
                    data-testid={`theme-card-${entry.id}`}
                    data-selected={isSelected ? 'true' : undefined}
                    onClick={() => setSelectedUrl(entry.themeUrl || '')}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault();
                        setSelectedUrl(entry.themeUrl || '');
                      }
                    }}
                    className={cn(
                      'flex cursor-pointer flex-col overflow-hidden rounded-[var(--rh-radius-lg)] border bg-[var(--rh-bg-surface)] text-left transition-all outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]',
                      isSelected
                        ? 'border-[var(--rh-primary)] ring-2 ring-[var(--rh-primary-soft)]'
                        : 'border-[var(--rh-border-default)] hover:border-[var(--rh-primary-border)]',
                    )}
                  >
                    <ThemeMiniaturePreview entry={entry} skin={mappedSkin} />
                    <div className="flex flex-1 flex-col gap-1 p-2">
                      <div className="flex items-start justify-between gap-1.5">
                        <span className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                          {entry.official
                            ? t('core.monitor.themeStore.officialDefault')
                            : entry.name}
                        </span>
                        <div className="flex shrink-0 flex-wrap items-center gap-1">
                          {entry.official && (
                            <Badge variant="primary" className="px-1.5 py-0 text-[9.5px]">
                              {t('core.monitor.themeStore.officialBadge')}
                            </Badge>
                          )}
                          {isActive && (
                            <Badge variant="success" className="px-1.5 py-0 text-[9.5px]">
                              {t('core.monitor.themeStore.activeBadge')}
                            </Badge>
                          )}
                          {isDefault && (
                            <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                              {t('core.monitor.themeStore.defaultBadge')}
                            </Badge>
                          )}
                        </div>
                      </div>

                      {entry.description && (
                        <p className="m-0 line-clamp-2 text-[11px] leading-snug text-[var(--rh-text-muted)]">
                          {entry.description}
                        </p>
                      )}

                      <div className="flex flex-wrap items-center gap-1 pt-0.5">
                        <Badge
                          variant="neutral"
                          data-testid={`theme-compat-${entry.id}`}
                          className="gap-1 px-1.5 py-0 text-[9.5px]"
                        >
                          <MonitorIcon className="h-2.5 w-2.5 text-[var(--rh-brand-text)]" />
                          <span>
                            {t('core.monitor.themeStore.localCompatBadge', {
                              skin: t(mappedSkinDef.nameKey),
                            })}
                          </span>
                        </Badge>
                      </div>

                      <div className="mt-auto flex items-center justify-between gap-1 pt-1">
                        <span
                          className={cn(
                            'truncate text-[10.5px] text-[var(--rh-text-muted)]',
                            entry.author && !hasCjk(entry.author) && 'mono',
                          )}
                        >
                          {entry.author
                            ? hasCjk(entry.author)
                              ? entry.author
                              : stripCjkInMono(entry.author)
                            : stripCjkInMono(entry.source)}
                        </span>
                        <span className="inline-flex items-center gap-1 text-[10.5px] font-medium text-[var(--rh-brand-text)]">
                          {isSelected && <CheckIcon className="h-3 w-3" />}
                          <span>{t('core.monitor.themeStore.selectBtn')}</span>
                        </span>
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          )}

          <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2.5">
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('core.monitor.themeStore.customUrlLabel')}</span>
                <Input
                  value={selectedUrl}
                  onChange={(e) => setSelectedUrl(e.target.value)}
                  placeholder={t('core.monitor.themeStore.customUrlPlaceholder')}
                  aria-label={t('core.monitor.themeStore.customUrlLabel')}
                  className="mono text-[11.5px]"
                  data-testid="theme-store-custom-url-input"
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('core.monitor.themeStore.siteTitleLabel')}</span>
                <Input
                  value={siteTitle}
                  onChange={(e) => setSiteTitle(e.target.value)}
                  placeholder={t('core.monitor.themeStore.siteTitlePlaceholder')}
                  aria-label={t('core.monitor.themeStore.siteTitleLabel')}
                  className="text-[12px]"
                  data-testid="theme-store-site-title-input"
                />
              </label>
            </div>

            <div>
              <button
                type="button"
                data-testid="theme-store-options-toggle"
                onClick={() => setShowOptions((v) => !v)}
                className="inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-[11.5px] font-medium text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
              >
                {showOptions ? (
                  <ChevronDownIcon className="h-3.5 w-3.5" />
                ) : (
                  <ChevronRightIcon className="h-3.5 w-3.5" />
                )}
                <span>{t('core.monitor.themeStore.optionsLabel')}</span>
              </button>
              {showOptions && (
                <div className="mt-2 flex flex-col gap-1">
                  <Textarea
                    rows={4}
                    value={optionsJson}
                    onChange={(e) => setOptionsJson(e.target.value)}
                    placeholder={t('core.monitor.themeStore.optionsPlaceholder')}
                    aria-label={t('core.monitor.themeStore.optionsLabel')}
                    spellCheck={false}
                    className="mono text-[11.5px]"
                    data-testid="theme-store-options-textarea"
                  />
                  {!parsedOptions.valid && (
                    <span
                      className="text-[11px] text-[var(--rh-danger)]"
                      data-testid="theme-store-options-invalid"
                    >
                      {t('core.monitor.themeStore.optionsInvalidJson')}
                    </span>
                  )}
                </div>
              )}
            </div>

            <div className="flex flex-col gap-1.5">
              <label className="flex cursor-pointer items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                <Checkbox
                  checked={saveAsDefault}
                  aria-label={t('core.monitor.themeStore.saveAsDefaultLabel')}
                  data-testid="theme-store-save-default-check"
                  onCheckedChange={(checked) => setSaveAsDefault(Boolean(checked))}
                />
                <span>{t('core.monitor.themeStore.saveAsDefaultLabel')}</span>
              </label>
              {onApplyLocalSkin && (
                <label className="flex cursor-pointer items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <Checkbox
                    checked={syncLocalOnApply}
                    aria-label={t('core.monitor.themeStore.syncLocalLabel')}
                    data-testid="theme-store-sync-local-check"
                    onCheckedChange={(checked) => setSyncLocalOnApply(Boolean(checked))}
                  />
                  <span>{t('core.monitor.themeStore.syncLocalLabel')}</span>
                </label>
              )}
            </div>
          </div>
        </div>

        <DialogFooter className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
            <SparklesIcon className="h-3.5 w-3.5 text-[var(--rh-brand-text)]" />
            <span className="font-medium text-[var(--rh-text-primary)]">{selectedThemeName}</span>
            {canManage && Boolean(themeState?.activeThemeUrl) && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                disabled={Boolean(busyAction)}
                data-testid="theme-store-reset-btn"
                onClick={() => void handleApply('')}
              >
                <RotateCcwIcon className="h-3 w-3" />
                <span>{t('core.monitor.themeStore.resetOfficialBtn')}</span>
              </Button>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {onApplyLocalSkin && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={Boolean(busyAction)}
                data-testid="theme-store-apply-local-btn"
                onClick={handleApplyLocal}
              >
                <MonitorIcon className="h-3.5 w-3.5 text-[var(--rh-brand-text)]" />
                <span>{t('core.monitor.themeStore.applyLocalBtn')}</span>
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={Boolean(busyAction) || !themeState?.panelUrl}
              data-testid="theme-store-preview-btn"
              onClick={() => void handlePreview()}
            >
              {busyAction === 'preview' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <ExternalLinkIcon className="h-3.5 w-3.5" />
              )}
              <span>{t('core.monitor.themeStore.previewBtn')}</span>
            </Button>
            <Button
              type="button"
              size="sm"
              variant="primary"
              disabled={!canManage || !parsedOptions.valid || Boolean(busyAction)}
              data-testid="theme-store-apply-btn"
              onClick={() => void handleApply()}
            >
              {busyAction === 'apply' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <CheckIcon className="h-3.5 w-3.5" />
              )}
              <span>
                {busyAction === 'apply'
                  ? t('core.monitor.themeStore.applyingBtn')
                  : t('core.monitor.themeStore.applyBtn')}
              </span>
            </Button>
          </div>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
