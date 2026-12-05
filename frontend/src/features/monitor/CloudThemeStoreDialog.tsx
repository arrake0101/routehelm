import {
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  LayoutGridIcon,
  Loader2,
  PaletteIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SparklesIcon,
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
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import { isSafeHttpUrl, openExternalUrl } from './monitorUtils';

export interface CloudThemeStoreDialogProps {
  open: boolean;
  locale: string;
  onOpenChange: (open: boolean) => void;
  onThemeApplied?: (result: ApplyCFSMThemeResult) => void;
  onThemeLoaded?: (state: CFSMThemeState) => void;
}

type ThemeVisualPreset = 'official' | 'lumina' | 'atlas' | 'crt' | 'horizon' | 'community';

function resolveThemeVisualPreset(entry: CFSMThemeEntry): ThemeVisualPreset {
  const hay = `${entry.id} ${entry.name} ${entry.themeUrl}`.toLowerCase();
  if (entry.official || !entry.themeUrl) return 'official';
  if (hay.includes('lumina')) return 'lumina';
  if (hay.includes('atlas')) return 'atlas';
  if (hay.includes('crt') || hay.includes('terminal') || hay.includes('retro')) return 'crt';
  if (hay.includes('horizon') || hay.includes('glass')) return 'horizon';
  return 'community';
}

function ThemeMiniaturePreview({ entry }: { entry: CFSMThemeEntry }): React.ReactElement {
  const preset = resolveThemeVisualPreset(entry);

  if (preset === 'lumina') {
    return (
      <div className="flex h-[88px] flex-col justify-between overflow-hidden border-b border-[var(--rh-border-subtle)] bg-[#0f172a] p-2.5 text-[#e2e8f0]">
        <div className="flex items-center justify-between">
          <span className="h-1.5 w-14 rounded-full bg-[#38bdf8]/80" />
          <span className="h-2 w-2 rounded-full bg-[#34d399]" />
        </div>
        <div className="grid grid-cols-3 gap-1.5">
          {[68, 44, 82].map((w, idx) => (
            <div
              key={idx}
              className="flex h-9 flex-col justify-between rounded-[4px] border border-white/10 bg-white/5 p-1.5"
            >
              <span className="h-1 w-6 rounded bg-white/30" />
              <div className="h-1 w-full rounded bg-white/10">
                <div className="h-full rounded bg-[#38bdf8]" style={{ width: `${w}%` }} />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (preset === 'crt') {
    return (
      <div className="mono flex h-[88px] flex-col justify-between overflow-hidden border-b border-[var(--rh-border-subtle)] bg-[#090d0a] p-2.5 text-[9.5px] leading-tight text-[#34d399]">
        <div className="flex items-center justify-between opacity-90">
          <span>SYS://CFSM</span>
          <span>[OK]</span>
        </div>
        <div className="flex flex-col gap-0.5 text-[9px] opacity-85">
          <span>CPU [######----] 62%</span>
          <span>MEM [####------] 41%</span>
          <span>NET 14.2M / 9.8M</span>
        </div>
      </div>
    );
  }

  if (preset === 'atlas') {
    return (
      <div className="flex h-[88px] flex-col justify-between overflow-hidden border-b border-[var(--rh-border-subtle)] bg-[#ffffff] p-2.5 text-[#0f172a]">
        <div className="flex items-center justify-between border-b border-[#e2e8f0] pb-1">
          <span className="mono text-[9px] font-semibold tracking-wider text-[#334155]">ATLAS</span>
          <span className="h-1.5 w-8 bg-[#0f172a]" />
        </div>
        <div className="grid grid-cols-2 gap-1.5">
          <div className="h-10 border border-[#cbd5e1] p-1.5">
            <svg viewBox="0 0 80 22" className="h-full w-full" aria-hidden="true">
              <path
                d="M 2 16 L 16 14 L 30 15 L 44 9 L 58 11 L 78 6"
                fill="none"
                stroke="#0369a1"
                strokeWidth="1.5"
              />
            </svg>
          </div>
          <div className="h-10 border border-[#cbd5e1] p-1.5">
            <svg viewBox="0 0 80 22" className="h-full w-full" aria-hidden="true">
              <path
                d="M 2 14 L 18 11 L 34 12 L 50 7 L 64 10 L 78 8"
                fill="none"
                stroke="#0d9488"
                strokeWidth="1.5"
              />
            </svg>
          </div>
        </div>
      </div>
    );
  }

  if (preset === 'horizon') {
    return (
      <div className="flex h-[88px] flex-col justify-between overflow-hidden border-b border-[var(--rh-border-subtle)] bg-gradient-to-br from-[#e0f2fe] via-[#f8fafc] to-[#dcfce7] p-2.5">
        <div className="flex items-center gap-1.5">
          <span className="h-2 w-12 rounded-full bg-[#0284c7]/70" />
          <span className="h-2 w-6 rounded-full bg-[#059669]/50" />
        </div>
        <div className="grid grid-cols-2 gap-1.5">
          <div className="h-10 rounded-[6px] border border-white/80 bg-white/75 p-1.5 shadow-sm">
            <div className="h-1.5 w-10 rounded bg-[#0369a1]/45" />
            <div className="mt-2 h-1.5 w-full rounded-full bg-[#bae6fd]">
              <div className="h-full w-2/3 rounded-full bg-[#0284c7]" />
            </div>
          </div>
          <div className="h-10 rounded-[6px] border border-white/80 bg-white/75 p-1.5 shadow-sm">
            <div className="h-1.5 w-8 rounded bg-[#059669]/45" />
            <div className="mt-2 h-1.5 w-full rounded-full bg-[#bbf7d0]">
              <div className="h-full w-1/2 rounded-full bg-[#059669]" />
            </div>
          </div>
        </div>
      </div>
    );
  }

  if (preset === 'official') {
    return (
      <div className="flex h-[88px] flex-col justify-between overflow-hidden border-b border-[var(--rh-border-subtle)] bg-[#f8fafc] p-2.5">
        <div className="flex items-center justify-between">
          <span className="h-2 w-14 rounded bg-[#0f172a]/75" />
          <span className="h-2 w-6 rounded-full bg-[#10b981]" />
        </div>
        <div className="grid grid-cols-3 gap-1.5">
          {[55, 72, 38].map((w, idx) => (
            <div
              key={idx}
              className="flex h-9 flex-col justify-between rounded-[4px] border border-[#cbd5e1] bg-white p-1.5"
            >
              <span className="h-1 w-7 rounded bg-[#64748b]/45" />
              <div className="h-1 w-full rounded bg-[#e2e8f0]">
                <div className="h-full rounded bg-[#0369a1]" style={{ width: `${w}%` }} />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }

  return (
    <div className="flex h-[88px] flex-col justify-between overflow-hidden border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5">
      <div className="flex items-center justify-between">
        <span className="h-2 w-12 rounded bg-[var(--rh-primary)]/50" />
        <LayoutGridIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
      </div>
      <div className="grid grid-cols-2 gap-1.5">
        <div className="h-9 rounded-[4px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-1.5">
          <div className="h-1 w-10 rounded bg-[var(--rh-text-muted)]/35" />
          <div className="mt-2 h-1.5 w-3/4 rounded bg-[var(--rh-primary)]/60" />
        </div>
        <div className="h-9 rounded-[4px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-1.5">
          <div className="h-1 w-8 rounded bg-[var(--rh-text-muted)]/35" />
          <div className="mt-2 h-1.5 w-1/2 rounded bg-[var(--rh-success)]/60" />
        </div>
      </div>
    </div>
  );
}

export function CloudThemeStoreDialog({
  open,
  locale,
  onOpenChange,
  onThemeApplied,
  onThemeLoaded,
}: CloudThemeStoreDialogProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const onThemeLoadedRef = useRef(onThemeLoaded);
  onThemeLoadedRef.current = onThemeLoaded;

  const [themeState, setThemeState] = useState<CFSMThemeState | null>(null);
  const [loading, setLoading] = useState(false);
  const [busyAction, setBusyAction] = useState<'apply' | 'preview' | 'reset' | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  const [selectedUrl, setSelectedUrl] = useState('');
  const [siteTitle, setSiteTitle] = useState('');
  const [showOptions, setShowOptions] = useState(false);
  const [optionsJson, setOptionsJson] = useState('');
  const [saveAsDefault, setSaveAsDefault] = useState(false);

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

  const selectedThemeName = useMemo(() => {
    const trimmed = selectedUrl.trim();
    if (!trimmed) return t('core.monitor.themeStore.officialDefault');
    const matched = themeState?.themes.find((item) => item.themeUrl === trimmed);
    return matched?.name || t('core.monitor.themeStore.customThemeLabel');
  }, [selectedUrl, themeState?.themes, locale]);

  const canManage = themeState?.canManage ?? false;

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
        className="flex max-h-[88vh] w-[94vw] max-w-[880px] flex-col overflow-hidden"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="cloud-theme-store-dialog"
      >
        <DialogHeader>
          <div className="flex flex-wrap items-center gap-2">
            <DialogTitle className="flex items-center gap-2">
              <PaletteIcon className="h-4 w-4 text-[var(--rh-primary)]" />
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

        <div className="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto px-4 py-3.5 text-[12px]">
          {/* Active theme strip + Refresh */}
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-2">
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
              {themeState?.panelUrl && isSafeHttpUrl(themeState.panelUrl) && (
                <button
                  type="button"
                  onClick={() => void openExternalUrl(themeState.panelUrl)}
                  className="mono inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-[11px] text-[var(--rh-primary)] hover:underline"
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

          {/* Theme Catalog Grid */}
          {loading && !themeState ? (
            <div className="flex items-center justify-center gap-2 py-10 text-[var(--rh-text-muted)]">
              <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
              <span>{t('core.monitor.themeStore.loading')}</span>
            </div>
          ) : (
            <div
              className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3"
              data-testid="theme-store-grid"
            >
              {(themeState?.themes ?? []).map((entry) => {
                const isSelected = (selectedUrl || '').trim() === (entry.themeUrl || '').trim();
                const isActive =
                  (themeState?.activeThemeUrl || '').trim() === (entry.themeUrl || '').trim();
                const isDefault =
                  Boolean(entry.themeUrl) &&
                  (themeState?.defaultThemeUrl || '').trim() === entry.themeUrl.trim();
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
                    <ThemeMiniaturePreview entry={entry} />
                    <div className="flex flex-1 flex-col gap-1.5 p-2.5">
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
                        <span className="inline-flex items-center gap-1 text-[10.5px] font-medium text-[var(--rh-primary)]">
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

          {/* Custom Theme URL, Site Title & Collapsible theme_options JSON */}
          <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-3">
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

            <label className="flex cursor-pointer items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
              <Checkbox
                checked={saveAsDefault}
                aria-label={t('core.monitor.themeStore.saveAsDefaultLabel')}
                data-testid="theme-store-save-default-check"
                onCheckedChange={(checked) => setSaveAsDefault(Boolean(checked))}
              />
              <span>{t('core.monitor.themeStore.saveAsDefaultLabel')}</span>
            </label>
          </div>
        </div>

        <DialogFooter className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
            <SparklesIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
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
