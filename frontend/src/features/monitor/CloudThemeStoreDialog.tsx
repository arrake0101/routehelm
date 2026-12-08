import {
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  CloudIcon,
  DownloadCloudIcon,
  ExternalLinkIcon,
  HardDriveIcon,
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
  CFSM_BUILTIN_THEME_CATALOG,
  LogsApi,
  ProbeApi,
  resolveCanonicalCFSMThemeId,
  type ApplyCFSMThemeResult,
  type CFSMThemeEntry,
  type CFSMThemeState,
  type MonitorCFSMThemeId,
  type MonitorDashboardLayout,
  type MonitorDashboardTheme,
  type SetLocalCFSMThemeResult,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type { ResolvedMonitorSkin } from './monitorSkins';
import { isSafeHttpUrl, openExternalUrl } from './monitorUtils';

export interface CloudThemeStoreDialogProps {
  open: boolean;
  locale: string;
  activeLocalTheme?: MonitorCFSMThemeId;
  activeLocalThemeId?: string;
  activeLocalThemeUrl?: string;
  cachedThemeIds?: string[];
  resolvedLocalSkin?: ResolvedMonitorSkin;
  onOpenChange: (open: boolean) => void;
  onLocalThemeApplied?: (result: SetLocalCFSMThemeResult) => void;
  onThemeApplied?: (result: ApplyCFSMThemeResult) => void;
  onThemeLoaded?: (state: CFSMThemeState) => void;
  onApplyLocalSkin?: (
    skin: MonitorDashboardTheme,
    recommendedLayout?: MonitorDashboardLayout,
  ) => void;
}

function buildBuiltinFallbackThemeState(cachedThemeIds?: string[]): CFSMThemeState {
  const cachedSet = new Set((cachedThemeIds ?? []).map((id) => id.trim().toLowerCase()));
  return {
    panelUrl: '',
    activeThemeUrl: '',
    activeThemeName: 'Official Default',
    defaultThemeUrl: '',
    siteTitle: '',
    catalogSource: 'builtin',
    canManage: false,
    themes: CFSM_BUILTIN_THEME_CATALOG.map((entry) => ({
      ...entry,
      cached:
        Boolean(entry.cached) ||
        cachedSet.has(entry.id.toLowerCase()) ||
        (Boolean(entry.themeUrl) && cachedSet.has(entry.themeUrl.toLowerCase())),
    })),
  };
}

type ThemeTagFilter = 'all' | 'bundled' | 'official' | 'cards' | 'minimal' | 'retro' | 'terminal';

const THEME_TAG_FILTERS: ThemeTagFilter[] = [
  'all',
  'bundled',
  'official',
  'cards',
  'minimal',
  'retro',
  'terminal',
];

function matchesThemeTag(entry: CFSMThemeEntry, tag: ThemeTagFilter): boolean {
  if (tag === 'all') return true;
  if (tag === 'bundled') return Boolean(entry.bundled);
  if (tag === 'official') return Boolean(entry.official) || entry.id === 'official-default';
  const entryTags = (entry.tags ?? []).map((t) => t.toLowerCase()).join(' ');
  const hay = `${entry.id} ${entry.name} ${entry.description ?? ''} ${entryTags}`.toLowerCase();
  if (tag === 'cards') {
    return /card|lumina|glass|shadcn|sao|emerald/.test(hay);
  }
  if (tag === 'minimal') {
    return /minimal|flat|clean|horizon|pulse|light|table/.test(hay);
  }
  if (tag === 'retro') {
    return /retro|classic|win2000|aqua|macos|game|stardew|junimo|pixel|paper|handwritten|pond|koi|glyph/.test(
      hay,
    );
  }
  if (tag === 'terminal') {
    return /crt|terminal|monospace|ascii|glyph|mono/.test(hay);
  }
  return true;
}

type PreviewPalette = {
  bg: string;
  surface: string;
  border: string;
  accent: string;
  secondary: string;
  label: string;
  mono?: boolean;
};

function getThemePreviewPalette(entry: CFSMThemeEntry): PreviewPalette {
  const id = entry.id.toLowerCase();
  if (id === 'crt') {
    return {
      bg: '#0d1512',
      surface: '#14211c',
      border: '#244034',
      accent: '#34d399',
      secondary: '#6ee7b7',
      label: 'CRT://TMUX',
      mono: true,
    };
  }
  if (id === 'ascii-pond' || id === 'glyphscape') {
    return {
      bg: '#f5f2ea',
      surface: '#fffdf8',
      border: '#d6cfc0',
      accent: '#b45309',
      secondary: '#0f766e',
      label: id === 'ascii-pond' ? 'ASCII::KOI' : 'GLYPH::MAP',
      mono: true,
    };
  }
  if (id === 'win2000') {
    return {
      bg: '#3a6ea5',
      surface: '#d4d0c8',
      border: '#808080',
      accent: '#0a246a',
      secondary: '#008080',
      label: 'WIN2000',
      mono: true,
    };
  }
  if (id === 'cfsmonond') {
    return {
      bg: '#dde6f0',
      surface: '#f5f8fc',
      border: '#9db4cc',
      accent: '#2563eb',
      secondary: '#60a5fa',
      label: 'AQUA OS X',
    };
  }
  if (id === 'junimo' || id === 'stardew-monitor') {
    return {
      bg: '#233227',
      surface: '#f6e7c8',
      border: '#8c5a2b',
      accent: '#5ca941',
      secondary: '#d97706',
      label: id === 'junimo' ? 'JUNIMO' : 'STARDEW',
    };
  }
  if (id === 'hahaha') {
    return {
      bg: '#faf6ee',
      surface: '#ffffff',
      border: '#c7b8a1',
      accent: '#e11d48',
      secondary: '#2563eb',
      label: 'SKETCH',
    };
  }
  if (id === 'emerald' || id === 'emerald-light') {
    return {
      bg: id === 'emerald-light' ? '#f0fdf4' : '#0b1d17',
      surface: id === 'emerald-light' ? '#ffffff' : '#112a22',
      border: id === 'emerald-light' ? '#bbf7d0' : '#1d4d3e',
      accent: '#10b981',
      secondary: '#34d399',
      label: 'EMERALD',
    };
  }
  if (id === 'glassmorphism') {
    return {
      bg: '#0f172a',
      surface: 'rgba(148, 163, 184, 0.18)',
      border: 'rgba(148, 163, 184, 0.38)',
      accent: '#38bdf8',
      secondary: '#a78bfa',
      label: 'GLASS 3D',
    };
  }
  if (id === 'horizon') {
    return {
      bg: '#f0fdfa',
      surface: '#ffffff',
      border: '#99f6e4',
      accent: '#0f766e',
      secondary: '#14b8a6',
      label: 'HORIZON',
    };
  }
  if (id === 'shadcn' || id === 'pulse') {
    return {
      bg: '#fafafa',
      surface: '#ffffff',
      border: '#e4e4e7',
      accent: '#18181b',
      secondary: '#52525b',
      label: id === 'shadcn' ? 'SHADCN' : 'PULSE',
    };
  }
  if (id === 'sao' || id === 'luminalite' || id === 'luminaplus' || id === 'anotherluminaplus') {
    return {
      bg: '#f1f5f9',
      surface: '#ffffff',
      border: '#cbd5e1',
      accent: '#0284c7',
      secondary: '#22c55e',
      label: id.toUpperCase().slice(0, 10),
    };
  }
  return {
    bg: '#f4f6f8',
    surface: '#ffffff',
    border: '#d0d7de',
    accent: '#2563eb',
    secondary: '#16a34a',
    label: entry.official ? 'OFFICIAL' : 'CFSM',
  };
}

function ThemeMiniaturePreview({ entry }: { entry: CFSMThemeEntry }): React.ReactElement {
  const p = getThemePreviewPalette(entry);
  return (
    <div
      className={cn(
        'flex h-[62px] flex-col justify-between overflow-hidden border-b p-2',
        p.mono && 'mono',
      )}
      style={{ background: p.bg, borderColor: p.border }}
    >
      <div className="flex items-center justify-between gap-2">
        <span
          className="h-1.5 w-12 rounded-full"
          style={{ background: p.accent }}
        />
        <span
          className="mono text-[9px] font-semibold tracking-wider opacity-85"
          style={{ color: p.accent }}
        >
          {p.label}
        </span>
      </div>
      <div className="grid grid-cols-3 gap-1.5">
        {[64, 42, 78].map((pct, idx) => (
          <div
            key={idx}
            className="flex h-7 flex-col justify-between rounded-[4px] border p-1"
            style={{ background: p.surface, borderColor: p.border }}
          >
            <span
              className="h-1 w-6 rounded-full opacity-45"
              style={{ background: p.accent }}
            />
            <div className="h-1.5 w-full overflow-hidden rounded-full bg-black/10">
              <div
                className="h-full rounded-full"
                style={{
                  width: `${pct}%`,
                  background: idx === 1 ? p.secondary : p.accent,
                }}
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
  activeLocalThemeId = 'official-default',
  activeLocalThemeUrl = '',
  cachedThemeIds,
  onOpenChange,
  onLocalThemeApplied,
  onThemeApplied,
  onThemeLoaded,
  onApplyLocalSkin,
}: CloudThemeStoreDialogProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const onThemeLoadedRef = useRef(onThemeLoaded);
  onThemeLoadedRef.current = onThemeLoaded;
  const activeLocalThemeIdRef = useRef(activeLocalThemeId);
  activeLocalThemeIdRef.current = activeLocalThemeId;
  const activeLocalThemeUrlRef = useRef(activeLocalThemeUrl);
  activeLocalThemeUrlRef.current = activeLocalThemeUrl;
  const cachedThemeIdsRef = useRef(cachedThemeIds);
  cachedThemeIdsRef.current = cachedThemeIds;
  const wasOpenRef = useRef(false);
  const userPickedSelectionRef = useRef(false);

  const [themeState, setThemeState] = useState<CFSMThemeState | null>(() =>
    buildBuiltinFallbackThemeState(cachedThemeIds),
  );
  const [loading, setLoading] = useState(false);
  const [busyAction, setBusyAction] = useState<'local' | 'apply' | 'preview' | 'reset' | null>(
    null,
  );
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  const [searchQuery, setSearchQuery] = useState('');
  const [tagFilter, setTagFilter] = useState<ThemeTagFilter>('all');

  const [selectedThemeId, setSelectedThemeId] = useState<string>(
    resolveCanonicalCFSMThemeId(activeLocalThemeId),
  );
  const [selectedUrl, setSelectedUrl] = useState(() => {
    const trimmed = (activeLocalThemeUrl || '').trim();
    if (trimmed) return trimmed;
    const preferredId = resolveCanonicalCFSMThemeId(activeLocalThemeId);
    const match = CFSM_BUILTIN_THEME_CATALOG.find((item) => item.id === preferredId);
    return match?.themeUrl || '';
  });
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
      if (!userPickedSelectionRef.current) {
        const preferredId = resolveCanonicalCFSMThemeId(activeLocalThemeIdRef.current);
        const preferredUrl = (activeLocalThemeUrlRef.current || '').trim();
        const localMatch =
          st.themes.find((item) => item.id === preferredId) ??
          st.themes.find((item) => (item.themeUrl || '').trim() === preferredUrl) ??
          st.themes.find((item) => (item.themeUrl || '').trim() === (st.activeThemeUrl || '').trim());
        if (localMatch) {
          setSelectedThemeId(localMatch.id);
          setSelectedUrl(localMatch.themeUrl || '');
        } else {
          setSelectedThemeId('custom');
          setSelectedUrl(preferredUrl || st.activeThemeUrl || '');
        }
      }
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
    if (open && !wasOpenRef.current) {
      userPickedSelectionRef.current = false;
      setNoticeMsg('');
      setThemeState((prev) => prev ?? buildBuiltinFallbackThemeState(cachedThemeIdsRef.current));
      const preferredId = resolveCanonicalCFSMThemeId(activeLocalThemeIdRef.current);
      const preferredUrl = (activeLocalThemeUrlRef.current || '').trim();
      const builtinMatch =
        CFSM_BUILTIN_THEME_CATALOG.find((item) => item.id === preferredId) ??
        (preferredUrl
          ? CFSM_BUILTIN_THEME_CATALOG.find((item) => (item.themeUrl || '').trim() === preferredUrl)
          : undefined);
      if (builtinMatch) {
        setSelectedThemeId(builtinMatch.id);
        setSelectedUrl(builtinMatch.themeUrl || '');
      } else if (preferredUrl) {
        setSelectedThemeId('custom');
        setSelectedUrl(preferredUrl);
      }
      void loadThemes();
    }
    wasOpenRef.current = open;
  }, [open, loadThemes]);

  // Keep the cloud active badge live while the dialog is open when background cloud <-> local sync completes.
  useEffect(() => {
    if (!open || typeof LogsApi?.subscribe !== 'function') return;
    let active = true;
    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if (!active || ev !== 'probe:telemetry' || !data || typeof data !== 'object') return;
        if ((data as { eventType?: string }).eventType !== 'theme_synced') return;
        void ProbeApi.getMonitorSnapshot()
          .then((snap) => {
            if (!active || !snap) return;
            setThemeState((prev) => {
              if (!prev) return prev;
              const nextUrl = snap.activeThemeUrl ?? prev.activeThemeUrl;
              const nextName =
                snap.activeThemeName ||
                (nextUrl ? prev.activeThemeName : 'Official Default');
              const nextTitle = snap.siteTitle !== undefined ? snap.siteTitle : prev.siteTitle;
              if (
                nextUrl === prev.activeThemeUrl &&
                nextName === prev.activeThemeName &&
                nextTitle === prev.siteTitle
              ) {
                return prev;
              }
              return {
                ...prev,
                activeThemeUrl: nextUrl,
                activeThemeName: nextName,
                siteTitle: nextTitle,
              };
            });
          })
          .catch(() => null);
      },
      { events: ['probe:telemetry'] },
    );
    return () => {
      active = false;
      unsub();
    };
  }, [open]);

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

  const selectedEntry = useMemo(() => {
    const list = themeState?.themes ?? [];
    if (selectedThemeId && selectedThemeId !== 'custom') {
      const byId = list.find((item) => item.id === selectedThemeId);
      if (byId && (byId.themeUrl || '').trim() === selectedUrl.trim()) {
        return byId;
      }
    }
    return list.find((item) => (item.themeUrl || '').trim() === selectedUrl.trim()) ?? null;
  }, [selectedThemeId, selectedUrl, themeState?.themes]);

  const selectedThemeName = useMemo(() => {
    if (selectedEntry) {
      return selectedEntry.official
        ? t('core.monitor.themeStore.officialDefault')
        : selectedEntry.name;
    }
    if (!selectedUrl.trim()) return t('core.monitor.themeStore.officialDefault');
    return t('core.monitor.themeStore.customThemeLabel');
  }, [selectedEntry, selectedUrl, locale]);

  const activeLocalDisplayName = useMemo(() => {
    const canonical = resolveCanonicalCFSMThemeId(activeLocalThemeId);
    if (canonical === 'official-default') {
      return t('core.monitor.themeStore.officialDefault');
    }
    const found = themeState?.themes.find((item) => item.id === canonical);
    return found?.name || canonical;
  }, [activeLocalThemeId, themeState?.themes, locale]);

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
        entry.license ?? '',
        ...(entry.tags ?? []),
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
  }, [themeState?.themes, searchQuery, tagFilter]);

  const bundledCount = useMemo(
    () => (themeState?.themes ?? []).filter((item) => item.bundled).length,
    [themeState?.themes],
  );
  const canManage = themeState?.canManage ?? false;

  const handleSelectCard = (entry: CFSMThemeEntry) => {
    userPickedSelectionRef.current = true;
    setSelectedThemeId(entry.id);
    setSelectedUrl(entry.themeUrl || '');
  };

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

  const handleApplyLocal = async () => {
    if (!parsedOptions.valid) {
      setErrorMsg(t('core.monitor.themeStore.optionsInvalidJson'));
      return;
    }
    setErrorMsg('');
    setNoticeMsg('');
    setBusyAction('local');
    try {
      const trimmedUrl = selectedUrl.trim();
      const targetThemeId = selectedEntry ? selectedEntry.id : trimmedUrl ? 'custom' : 'official-default';
      const res = await ProbeApi.setLocalCFSMTheme({
        themeId: targetThemeId,
        themeUrl: trimmedUrl,
        ...(siteTitle.trim() ? { siteTitle: siteTitle.trim() } : {}),
        ...(parsedOptions.value ? { themeOptions: parsedOptions.value } : {}),
        persist: true,
      });
      onLocalThemeApplied?.(res);
      if (onApplyLocalSkin) {
        onApplyLocalSkin(targetThemeId as MonitorDashboardTheme);
      }
      const matchedRequested =
        res.info &&
        (targetThemeId === 'custom'
          ? Boolean(res.info.activeThemeUrl)
          : res.info.activeThemeId === resolveCanonicalCFSMThemeId(targetThemeId));
      const baseNotice = matchedRequested
        ? t('core.monitor.themeStore.appliedLocalNotice', { skin: selectedThemeName })
        : res.message ||
          t('core.monitor.themeStore.appliedLocalNotice', { skin: selectedThemeName });
      const downloaded =
        typeof res.downloadedFiles === 'number' && res.downloadedFiles > 0
          ? ` (${t('core.monitor.themeStore.cachedFilesCount', { count: res.downloadedFiles })})`
          : '';
      setNoticeMsg(`${baseNotice}${downloaded}`);
      if (!selectedEntry?.bundled) {
        await loadThemes();
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleApplyCloud = async (overrideUrl?: string) => {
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
      if (syncLocalOnApply) {
        const matched = themeState?.themes.find(
          (item) => (item.themeUrl || '').trim() === (res.activeThemeUrl || '').trim(),
        );
        const expectedLocalId = isReset
          ? 'official-default'
          : matched?.id || (targetUrl ? 'custom' : 'official-default');
        const expectedUrl = (res.activeThemeUrl || '').trim();
        const freshInfo = await ProbeApi.getLocalPanelInfo().catch(() => null);
        const alreadySyncedLocally = Boolean(
          freshInfo &&
            (expectedLocalId === 'official-default'
              ? freshInfo.activeThemeId === 'official-default'
              : expectedLocalId === 'custom'
                ? (freshInfo.activeThemeUrl || '').trim() === expectedUrl
                : freshInfo.activeThemeId === resolveCanonicalCFSMThemeId(expectedLocalId)),
        );
        if (alreadySyncedLocally && freshInfo) {
          onLocalThemeApplied?.({
            applied: true,
            info: freshInfo,
            message: res.message,
          });
        } else {
          const localRes = await ProbeApi.setLocalCFSMTheme({
            themeId: expectedLocalId,
            themeUrl: expectedUrl,
            ...(siteTitle.trim() ? { siteTitle: siteTitle.trim() } : {}),
            ...(parsedOptions.value ? { themeOptions: parsedOptions.value } : {}),
            persist: true,
          });
          onLocalThemeApplied?.(localRes);
        }
        if (onApplyLocalSkin) {
          onApplyLocalSkin('sync');
        }
      }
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
        className="flex max-h-[88vh] w-[95vw] max-w-[960px] flex-col overflow-hidden"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="cloud-theme-store-dialog"
      >
        <DialogHeader>
          <div className="flex flex-wrap items-center gap-2">
            <DialogTitle className="flex items-center gap-2">
              <PaletteIcon className="h-4 w-4 text-[var(--rh-brand-text)]" />
              <span>{t('core.monitor.themeStore.title')}</span>
            </DialogTitle>
            {themeState && (
              <Badge variant="neutral" className="text-[10px]" data-testid="theme-store-count-badge">
                {t('core.monitor.themeStore.countSummary', {
                  total: themeState.themes.length,
                  bundled: bundledCount,
                })}
              </Badge>
            )}
          </div>
          <DialogDescription>{t('core.monitor.themeStore.subtitle')}</DialogDescription>
        </DialogHeader>

        <div className="flex min-h-0 flex-1 flex-col gap-2.5 overflow-y-auto px-4 py-2.5 text-[12px]">
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <Badge
                variant="primary"
                data-testid="theme-store-local-skin-badge"
                className="gap-1 px-1.5 py-0 text-[10.5px]"
              >
                <MonitorIcon className="h-2.5 w-2.5" />
                <span>
                  {t('core.monitor.themeStore.localSkinPrefix')}:{' '}
                  {activeLocalTheme === 'sync'
                    ? `${t('core.monitor.themeSwitcher.followCloud')} · ${activeLocalDisplayName}`
                    : activeLocalDisplayName}
                </span>
              </Badge>
              {themeState?.panelUrl && (
                <div className="flex items-center gap-1.5">
                  <span className="text-[11px] text-[var(--rh-text-muted)]">
                    {t('core.monitor.themeStore.activeLabel')}:
                  </span>
                  <span
                    className="font-semibold text-[var(--rh-text-primary)]"
                    data-testid="theme-store-active-name"
                  >
                    {themeState.activeThemeName || t('core.monitor.themeStore.officialDefault')}
                  </span>
                  {isSafeHttpUrl(themeState.panelUrl) && (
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
                const isSelected = selectedEntry?.id === entry.id;
                const isLocalActive = resolveCanonicalCFSMThemeId(activeLocalThemeId) === entry.id;
                const isCloudActive =
                  Boolean(themeState?.panelUrl) &&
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
                    onClick={() => handleSelectCard(entry)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault();
                        handleSelectCard(entry);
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
                    <div className="flex flex-1 flex-col gap-1 p-2">
                      <div className="flex items-start justify-between gap-1.5">
                        <span className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                          {entry.official
                            ? t('core.monitor.themeStore.officialDefault')
                            : entry.name}
                        </span>
                        <div className="flex shrink-0 flex-wrap items-center gap-1">
                          {isLocalActive && (
                            <Badge
                              variant="success"
                              data-testid={`theme-active-local-${entry.id}`}
                              className="px-1.5 py-0 text-[9.5px]"
                            >
                              {t('core.monitor.themeStore.activeLocalBadge')}
                            </Badge>
                          )}
                          {isCloudActive && !isLocalActive && (
                            <Badge variant="primary" className="px-1.5 py-0 text-[9.5px]">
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
                        {entry.official ? (
                          <Badge
                            variant="primary"
                            data-testid={`theme-status-${entry.id}`}
                            className="gap-1 px-1.5 py-0 text-[9.5px]"
                          >
                            <HardDriveIcon className="h-2.5 w-2.5" />
                            <span>{t('core.monitor.themeStore.officialBadge')}</span>
                          </Badge>
                        ) : entry.bundled ? (
                          <Badge
                            variant="success"
                            data-testid={`theme-status-${entry.id}`}
                            className="gap-1 px-1.5 py-0 text-[9.5px]"
                          >
                            <HardDriveIcon className="h-2.5 w-2.5" />
                            <span>{t('core.monitor.themeStore.bundledBadge')}</span>
                          </Badge>
                        ) : entry.cached ? (
                          <Badge
                            variant="primary"
                            data-testid={`theme-status-${entry.id}`}
                            className="gap-1 px-1.5 py-0 text-[9.5px]"
                          >
                            <HardDriveIcon className="h-2.5 w-2.5" />
                            <span>{t('core.monitor.themeStore.cachedBadge')}</span>
                          </Badge>
                        ) : (
                          <Badge
                            variant="warning"
                            data-testid={`theme-status-${entry.id}`}
                            className="gap-1 px-1.5 py-0 text-[9.5px]"
                          >
                            <DownloadCloudIcon className="h-2.5 w-2.5" />
                            <span>{t('core.monitor.themeStore.onDemandBadge')}</span>
                          </Badge>
                        )}
                        {entry.license && (
                          <Badge
                            variant="neutral"
                            data-testid={`theme-license-${entry.id}`}
                            className="mono px-1.5 py-0 text-[9.5px]"
                          >
                            {stripCjkInMono(entry.license)}
                          </Badge>
                        )}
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
                  onChange={(e) => {
                    userPickedSelectionRef.current = true;
                    setSelectedUrl(e.target.value);
                    const matched = themeState?.themes.find(
                      (item) => (item.themeUrl || '').trim() === e.target.value.trim(),
                    );
                    setSelectedThemeId(matched ? matched.id : 'custom');
                  }}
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
              <label className="flex cursor-pointer items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                <Checkbox
                  checked={syncLocalOnApply}
                  aria-label={t('core.monitor.themeStore.syncLocalLabel')}
                  data-testid="theme-store-sync-local-check"
                  onCheckedChange={(checked) => setSyncLocalOnApply(Boolean(checked))}
                />
                <span>{t('core.monitor.themeStore.syncLocalLabel')}</span>
              </label>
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
                onClick={() => void handleApplyCloud('')}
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
              variant="primary"
              disabled={!parsedOptions.valid || Boolean(busyAction)}
              data-testid="theme-store-apply-local-btn"
              onClick={() => void handleApplyLocal()}
            >
              {busyAction === 'local' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <MonitorIcon className="h-3.5 w-3.5" />
              )}
              <span>
                {busyAction === 'local'
                  ? t('core.monitor.themeStore.applyingLocalBtn')
                  : t('core.monitor.themeStore.applyLocalBtn')}
              </span>
            </Button>

            {themeState?.panelUrl && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={Boolean(busyAction)}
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
            )}

            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={!canManage || !parsedOptions.valid || Boolean(busyAction)}
              data-testid="theme-store-apply-btn"
              onClick={() => void handleApplyCloud()}
            >
              {busyAction === 'apply' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <CloudIcon className="h-3.5 w-3.5" />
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
