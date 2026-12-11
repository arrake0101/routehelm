import {
  ArrowDownIcon,
  ArrowUpIcon,
  ExternalLinkIcon,
  GitBranchIcon,
  GlobeIcon,
  Loader2,
  LogOutIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { LogsApi } from '@/lib/bridge/shared';
import { ProxyApi } from '@/lib/bridge/proxy';
import { SettingsApi } from '@/lib/bridge/settings';
import { ShellApi } from '@/lib/bridge/system';
import type { LogSubscribeOptions } from '@/lib/bridge/types';
import {
  formatCompactSpeedAscii,
  isTunPrivilegeError,
  safeMonoAscii,
  type CoreServiceStatus,
  type ProxyApiBridge,
  type ProxyGroupDTO,
  type ProxyRuntimeStatus,
  type ProxyTrafficSample,
} from '@/lib/proxy-types';
import {
  ensureLocaleLoaded,
  isLocaleLoaded,
  readCachedLocaleHint,
  resolveEffectiveLocale,
  translate,
} from '@/lib/i18n';
import { defaultSettings, type Settings } from '@/lib/settings-schema';
import { applyThemeState } from '@/lib/theme';

export interface TrayShellBridge {
  openMainWindow(route?: string): Promise<void>;
  hideTrayPopover(): Promise<void>;
  quitApp(): Promise<void>;
  promptTunPrivilege(errMsg?: string, startProxy?: boolean): Promise<void>;
}

export interface TraySettingsBridge {
  get(): Promise<Settings>;
}

export interface TrayPopoverAppProps {
  api?: ProxyApiBridge;
  shellApi?: TrayShellBridge;
  settingsApi?: TraySettingsBridge;
  subscribeEvents?: (
    handler: (ev: string, data: unknown) => void,
    options?: LogSubscribeOptions,
  ) => () => void;
  initialLocale?: string;
}

const DEFAULT_MODES = ['Rule', 'Global', 'Direct'] as const;

function initialTraySettings(overrideLocale?: string): Settings {
  const base = defaultSettings();
  const hint = overrideLocale || readCachedLocaleHint();
  if (hint && hint !== base.ui.locale) {
    return {
      ...base,
      ui: {
        ...base.ui,
        locale: hint,
      },
    };
  }
  return base;
}

function resolvePortPillAscii(status: ProxyRuntimeStatus | null): string {
  const listen = (status?.mixedListen ?? '').trim();
  if (listen) {
    const idx = listen.lastIndexOf(':');
    if (idx >= 0 && idx < listen.length - 1) {
      return safeMonoAscii(`:${listen.slice(idx + 1)}`);
    }
  }
  const port = status?.mixedPort && status.mixedPort > 0 ? status.mixedPort : 7897;
  return safeMonoAscii(`:${port}`);
}

function delayToneClass(delayMs: number): string {
  if (delayMs <= 0) return 'text-[var(--rh-text-muted)]';
  if (delayMs < 120) return 'text-[var(--rh-success)]';
  if (delayMs < 260) return 'text-[var(--rh-warning)]';
  return 'text-[var(--rh-danger)]';
}

export function TrayPopoverApp({
  api = ProxyApi,
  shellApi = ShellApi,
  settingsApi = SettingsApi,
  subscribeEvents = LogsApi.subscribe,
  initialLocale,
}: TrayPopoverAppProps): React.ReactElement {
  const [settings, setSettings] = useState<Settings>(() => initialTraySettings(initialLocale));
  const [catalogVersion, setCatalogVersion] = useState(0);
  const [status, setStatus] = useState<ProxyRuntimeStatus | null>(null);
  const [coreService, setCoreService] = useState<CoreServiceStatus | null>(null);
  const [groups, setGroups] = useState<ProxyGroupDTO[]>([]);
  const [traffic, setTraffic] = useState<{ upRateBps: number; downRateBps: number }>({
    upRateBps: 0,
    downRateBps: 0,
  });
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [actionError, setActionError] = useState('');
  const [selectOpen, setSelectOpen] = useState(false);

  const mountedRef = useRef(true);
  const selectOpenRef = useRef(false);
  selectOpenRef.current = selectOpen;

  const effectiveLocale =
    catalogVersion >= 0 ? resolveEffectiveLocale(settings.ui.locale) : 'zh-CN';

  const t = useCallback(
    (key: string, vars?: Record<string, string | number>) => translate(effectiveLocale, key, vars),
    [effectiveLocale],
  );

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    applyThemeState(settings.appearance);
    if (
      settings.appearance.mode !== 'auto' ||
      typeof window === 'undefined' ||
      typeof window.matchMedia !== 'function'
    ) {
      return;
    }
    const mql = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => applyThemeState(settings.appearance);
    if (typeof mql.addEventListener === 'function') {
      mql.addEventListener('change', onChange);
      return () => mql.removeEventListener('change', onChange);
    }
    mql.addListener(onChange);
    return () => mql.removeListener(onChange);
  }, [settings.appearance]);

  useEffect(() => {
    if (typeof document !== 'undefined') {
      document.documentElement.lang = effectiveLocale;
    }
    if (isLocaleLoaded(effectiveLocale)) return;
    let cancelled = false;
    void ensureLocaleLoaded(effectiveLocale)
      .then(() => {
        if (!cancelled) setCatalogVersion((v) => v + 1);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [effectiveLocale]);

  const applyStatusSnapshot = useCallback((next: ProxyRuntimeStatus) => {
    setStatus(next);
    setTraffic((prev) => ({
      upRateBps: next.running ? (next.upRateBps ?? prev.upRateBps) : 0,
      downRateBps: next.running ? (next.downRateBps ?? prev.downRateBps) : 0,
    }));
  }, []);

  const refreshGroups = useCallback(
    async (running: boolean) => {
      if (!running) {
        if (mountedRef.current) setGroups([]);
        return;
      }
      try {
        const list = await api.getGroups();
        if (mountedRef.current) {
          setGroups(Array.isArray(list) ? list : []);
        }
      } catch {
        if (mountedRef.current) setGroups([]);
      }
    },
    [api],
  );

  const refreshAll = useCallback(async () => {
    const [stRes, svcRes] = await Promise.allSettled([
      api.getStatus(),
      api.getCoreServiceStatus(),
    ]);
    if (!mountedRef.current) return;
    if (stRes.status === 'fulfilled' && stRes.value) {
      applyStatusSnapshot(stRes.value);
      void refreshGroups(Boolean(stRes.value.running));
    }
    if (svcRes.status === 'fulfilled' && svcRes.value) {
      setCoreService(svcRes.value);
    }
  }, [api, applyStatusSnapshot, refreshGroups]);

  useEffect(() => {
    let active = true;
    void settingsApi
      .get()
      .then(async (next) => {
        if (!active || !next) return;
        await ensureLocaleLoaded(next.ui.locale).catch(() => undefined);
        if (!active) return;
        setSettings(next);
        setCatalogVersion((v) => v + 1);
      })
      .catch(() => undefined);
    void refreshAll();
    return () => {
      active = false;
    };
  }, [settingsApi, refreshAll]);

  useEffect(() => {
    const unsubSys = subscribeEvents(
      (ev, data) => {
        if (ev === 'settings:updated' && data && typeof data === 'object') {
          const next = data as Settings;
          void ensureLocaleLoaded(next.ui?.locale)
            .catch(() => undefined)
            .finally(() => {
              if (!mountedRef.current) return;
              setSettings(next);
              setCatalogVersion((v) => v + 1);
            });
        } else if (ev === 'i18n:updated') {
          setCatalogVersion((v) => v + 1);
        }
      },
      { events: ['settings:updated', 'i18n:updated'] },
    );

    const unsubStatus = api.subscribeStatus?.((next) => {
      if (!mountedRef.current) return;
      applyStatusSnapshot(next);
      void refreshGroups(Boolean(next.running));
    });

    const unsubTraffic = api.subscribeTraffic?.((sample: ProxyTrafficSample) => {
      if (!mountedRef.current) return;
      setTraffic({
        upRateBps: Number.isFinite(sample.upRateBps) ? Math.max(0, sample.upRateBps) : 0,
        downRateBps: Number.isFinite(sample.downRateBps) ? Math.max(0, sample.downRateBps) : 0,
      });
    });

    const handleRefreshOnShow = () => {
      if (typeof document !== 'undefined' && document.hidden) return;
      void refreshAll();
    };
    window.addEventListener('focus', handleRefreshOnShow);
    document.addEventListener('visibilitychange', handleRefreshOnShow);

    return () => {
      unsubSys();
      unsubStatus?.();
      unsubTraffic?.();
      window.removeEventListener('focus', handleRefreshOnShow);
      document.removeEventListener('visibilitychange', handleRefreshOnShow);
    };
  }, [api, subscribeEvents, applyStatusSnapshot, refreshGroups, refreshAll]);

  useEffect(() => {
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape' && !ev.defaultPrevented && !selectOpenRef.current) {
        ev.preventDefault();
        void shellApi.hideTrayPopover();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [shellApi]);

  const running = Boolean(status?.running);
  const runtimeState = status?.state ?? (running ? 'running' : 'stopped');
  const sysProxyEnabled = Boolean(status?.systemProxyEnabled);
  const tunActive = Boolean(running && status?.tunEnabled);
  const tunPending = Boolean(!running && status?.tunMode === 'enabled');
  const serviceReady = Boolean(
    status?.runningViaService ||
      status?.serviceRunning ||
      coreService?.running ||
      coreService?.healthy,
  );
  const serviceInstalled = Boolean(
    serviceReady || status?.serviceInstalled || coreService?.installed,
  );

  const modes = useMemo(() => {
    if (running && Array.isArray(status?.modeList) && status.modeList.length > 1) {
      return status.modeList;
    }
    return [...DEFAULT_MODES];
  }, [running, status?.modeList]);

  const activeMode = (status?.mode || 'Rule').trim();

  const primarySelectorGroup = useMemo(() => {
    if (!running || groups.length === 0) return null;
    const selector = groups.find(
      (g) => g.type.toLowerCase() === 'selector' && Array.isArray(g.all) && g.all.length > 0,
    );
    return selector ?? null;
  }, [running, groups]);

  const selectedNodeDelayMs = useMemo(() => {
    if (!primarySelectorGroup) return 0;
    const found = primarySelectorGroup.nodes.find((n) => n.name === primarySelectorGroup.now);
    return found?.delayMs ?? 0;
  }, [primarySelectorGroup]);

  const modeShortLabel = useCallback(
    (mode: string) => {
      switch (mode.trim().toLowerCase()) {
        case 'rule':
          return t('core.tray.modeShortRule');
        case 'global':
          return t('core.tray.modeShortGlobal');
        case 'direct':
          return t('core.tray.modeShortDirect');
        default:
          return mode.trim();
      }
    },
    [t],
  );

  const stateText = useMemo(() => {
    if (busyAction === 'power' && !running) return t('core.tray.stateStarting');
    if (busyAction === 'power' && running) return t('core.tray.stateStopping');
    switch (runtimeState) {
      case 'running':
        return t('core.tray.proxyRunning');
      case 'starting':
        return t('core.tray.stateStarting');
      case 'stopping':
        return t('core.tray.stateStopping');
      case 'error':
        return t('core.tray.stateError');
      default:
        return t('core.tray.proxyStopped');
    }
  }, [busyAction, running, runtimeState, t]);

  const statusDotClass = useMemo(() => {
    if (busyAction === 'power' || runtimeState === 'starting' || runtimeState === 'stopping') {
      return 'bg-[var(--rh-warning)]';
    }
    if (runtimeState === 'error') {
      return 'bg-[var(--rh-danger)]';
    }
    if (running) {
      return 'bg-emerald-500';
    }
    return 'bg-[var(--rh-text-muted)]/60';
  }, [busyAction, runtimeState, running]);

  const handlePowerToggle = useCallback(
    async (nextRunning: boolean) => {
      if (busyAction) return;
      setActionError('');
      setBusyAction('power');
      try {
        if (!nextRunning) {
          const next = await api.stop();
          if (mountedRef.current) {
            applyStatusSnapshot(next);
            setGroups([]);
          }
        } else {
          const next = await api.start({});
          if (mountedRef.current) {
            applyStatusSnapshot(next);
            void refreshGroups(Boolean(next.running));
          }
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        if (isTunPrivilegeError(err)) {
          await shellApi.promptTunPrivilege(msg, true);
        } else if (mountedRef.current) {
          setActionError(msg);
        }
      } finally {
        if (mountedRef.current) setBusyAction(null);
      }
    },
    [api, shellApi, busyAction, applyStatusSnapshot, refreshGroups],
  );

  const handleToggleSystemProxy = useCallback(
    async (checked: boolean) => {
      if (busyAction) return;
      setActionError('');
      setBusyAction('sysproxy');
      try {
        const next =
          !running && checked
            ? await api.start({ systemProxy: true })
            : await api.setSystemProxy(checked);
        if (mountedRef.current) {
          applyStatusSnapshot(next);
          if (next.running) {
            void refreshGroups(true);
          }
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        if (isTunPrivilegeError(err)) {
          await shellApi.promptTunPrivilege(msg, !running);
        } else if (mountedRef.current) {
          setActionError(msg);
        }
      } finally {
        if (mountedRef.current) setBusyAction(null);
      }
    },
    [api, shellApi, busyAction, running, applyStatusSnapshot, refreshGroups],
  );

  const handleToggleTun = useCallback(
    async (checked: boolean) => {
      if (busyAction) return;
      setActionError('');
      setBusyAction('tun');
      try {
        if (running) {
          const next = await api.setTunMode(checked);
          if (mountedRef.current) {
            applyStatusSnapshot(next);
          }
        } else if (checked) {
          const next = await api.start({ tunEnabled: true });
          if (mountedRef.current) {
            applyStatusSnapshot(next);
            void refreshGroups(Boolean(next.running));
          }
        } else {
          const next = await api.setTunMode(false);
          if (mountedRef.current) {
            applyStatusSnapshot(next);
          }
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        if (checked && isTunPrivilegeError(err)) {
          await shellApi.promptTunPrivilege(msg, !running);
        } else if (mountedRef.current) {
          setActionError(msg);
        }
      } finally {
        if (mountedRef.current) setBusyAction(null);
      }
    },
    [api, shellApi, busyAction, running, applyStatusSnapshot, refreshGroups],
  );

  const handleSelectMode = useCallback(
    async (mode: string) => {
      if (busyAction || activeMode.toLowerCase() === mode.toLowerCase()) return;
      setActionError('');
      setBusyAction('mode');
      try {
        const next = await api.setMode(mode);
        if (mountedRef.current) {
          applyStatusSnapshot(next);
        }
      } catch (err) {
        if (mountedRef.current) {
          setActionError(err instanceof Error ? err.message : String(err));
        }
      } finally {
        if (mountedRef.current) setBusyAction(null);
      }
    },
    [api, busyAction, activeMode, applyStatusSnapshot],
  );

  const handleSelectNode = useCallback(
    async (nodeName: string) => {
      if (!primarySelectorGroup || !nodeName || nodeName === primarySelectorGroup.now) return;
      setActionError('');
      setBusyAction('node');
      try {
        const nextGroups = await api.selectGroupNode(primarySelectorGroup.name, nodeName);
        if (mountedRef.current && Array.isArray(nextGroups)) {
          setGroups(nextGroups);
        }
      } catch (err) {
        if (mountedRef.current) {
          setActionError(err instanceof Error ? err.message : String(err));
        }
      } finally {
        if (mountedRef.current) setBusyAction(null);
      }
    },
    [api, primarySelectorGroup],
  );

  const portPill = resolvePortPillAscii(status);
  const tunStack = (status?.tunStack || 'mixed').trim();
  const activeProfileLabel = status?.activeProfileName || t('core.tray.noProfile');

  return (
    <div
      data-testid="tray-popover-root"
      className="h-screen w-screen overflow-hidden flex flex-col justify-between bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] border border-[var(--rh-border-default)] p-1.5 select-none"
    >
      <div className="flex flex-col gap-1 min-w-0">
        <header className="px-2.5 py-1.5 flex items-center justify-between gap-2 shrink-0">
          <div className="min-w-0 flex flex-col">
            <div className="flex items-center gap-1.5 min-w-0">
              <span
                data-testid="tray-status-dot"
                className={`h-2 w-2 rounded-full shrink-0 ${statusDotClass}`}
              />
              <span
                data-testid="tray-state-text"
                className="text-[12.5px] font-semibold leading-tight truncate"
              >
                {stateText}
              </span>
              <span
                data-testid="tray-port-pill"
                className="mono text-[11px] leading-tight text-[var(--rh-text-muted)] shrink-0"
              >
                {portPill}
              </span>
            </div>
            {running ? (
              <div
                data-testid="tray-speed-line"
                className="mt-0.5 flex items-center gap-2.5 text-[11px] leading-tight text-[var(--rh-text-muted)]"
              >
                <span className="inline-flex items-center gap-0.5 min-w-0">
                  <ArrowUpIcon className="h-2.5 w-2.5 shrink-0" />
                  <span data-testid="tray-up-rate" className="mono truncate">
                    {safeMonoAscii(`${formatCompactSpeedAscii(traffic.upRateBps)}/s`)}
                  </span>
                </span>
                <span className="inline-flex items-center gap-0.5 min-w-0">
                  <ArrowDownIcon className="h-2.5 w-2.5 shrink-0" />
                  <span data-testid="tray-down-rate" className="mono truncate">
                    {safeMonoAscii(`${formatCompactSpeedAscii(traffic.downRateBps)}/s`)}
                  </span>
                </span>
              </div>
            ) : (
              <span
                data-testid="tray-service-subtitle"
                className="mt-0.5 text-[11px] leading-tight text-[var(--rh-text-muted)] truncate"
              >
                {serviceReady ? t('core.tray.serviceReady') : t('core.tray.serviceNotInstalled')}
              </span>
            )}
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            {busyAction === 'power' && (
              <Loader2
                data-testid="tray-power-spinner"
                className="h-3.5 w-3.5 animate-spin text-[var(--rh-text-muted)] shrink-0"
              />
            )}
            <Switch
              checked={running}
              onCheckedChange={(checked) => void handlePowerToggle(checked)}
              disabled={busyAction !== null}
              aria-label={running ? t('core.tray.proxyStop') : t('core.tray.proxyStart')}
              data-testid="tray-power-switch"
            />
          </div>
        </header>

        <div className="mx-1.5 h-px bg-[var(--rh-border-subtle)] shrink-0" />

        <section className="flex flex-col gap-0.5 py-0.5 shrink-0">
          <div
            data-testid="tray-sysproxy-row"
            onClick={() => {
              if (busyAction === null) {
                void handleToggleSystemProxy(!sysProxyEnabled);
              }
            }}
            className={`px-2.5 py-1.5 rounded-lg flex items-center justify-between gap-2 hover:bg-[var(--rh-bg-subtle)] transition-colors ${
              busyAction !== null ? 'opacity-65 pointer-events-none' : 'cursor-pointer'
            }`}
          >
            <div className="flex items-center gap-2 min-w-0">
              <GlobeIcon
                className={`h-4 w-4 shrink-0 ${
                  sysProxyEnabled ? 'text-[var(--rh-brand-text)]' : 'text-[var(--rh-text-muted)]'
                }`}
              />
              <span className="text-[12.5px] font-medium leading-tight truncate">
                {t('core.tray.systemProxy')}
              </span>
            </div>
            <span className="inline-flex shrink-0" onClick={(e) => e.stopPropagation()}>
              <Switch
                checked={sysProxyEnabled}
                onCheckedChange={(checked) => void handleToggleSystemProxy(checked)}
                disabled={busyAction !== null}
                aria-label={t('core.tray.systemProxy')}
                data-testid="tray-sysproxy-switch"
              />
            </span>
          </div>

          <div
            data-testid="tray-tun-row"
            onClick={() => {
              if (busyAction === null) {
                void handleToggleTun(!tunActive);
              }
            }}
            className={`px-2.5 py-1.5 rounded-lg flex items-center justify-between gap-2 hover:bg-[var(--rh-bg-subtle)] transition-colors ${
              busyAction !== null ? 'opacity-65 pointer-events-none' : 'cursor-pointer'
            }`}
          >
            <div className="flex items-center gap-2 min-w-0">
              <ShieldCheckIcon
                className={`h-4 w-4 shrink-0 ${
                  tunActive ? 'text-[var(--rh-brand-text)]' : 'text-[var(--rh-text-muted)]'
                }`}
              />
              <div className="min-w-0 flex flex-col">
                <span className="text-[12.5px] font-medium leading-tight truncate">
                  {t('core.tray.tunMode')}
                </span>
                {tunActive ? (
                  <span
                    data-testid="tray-tun-sublabel"
                    className="mono text-[10.5px] leading-tight mt-0.5 text-[var(--rh-brand-text)] truncate"
                  >
                    {safeMonoAscii(status?.runningViaService ? `${tunStack} | Service` : tunStack)}
                  </span>
                ) : (
                  <span
                    data-testid="tray-tun-sublabel"
                    className="text-[10.5px] leading-tight mt-0.5 text-[var(--rh-text-muted)] truncate"
                  >
                    {tunPending
                      ? t('core.tray.statusPending')
                      : !serviceInstalled
                        ? t('core.tray.serviceRequired')
                        : t('core.tray.statusOff')}
                  </span>
                )}
              </div>
            </div>
            <span className="inline-flex shrink-0" onClick={(e) => e.stopPropagation()}>
              <Switch
                checked={tunActive}
                onCheckedChange={(checked) => void handleToggleTun(checked)}
                disabled={busyAction !== null}
                aria-label={t('core.tray.tunMode')}
                data-testid="tray-tun-switch"
              />
            </span>
          </div>
        </section>

        <section className="px-1.5 py-1 shrink-0">
          <div
            role="radiogroup"
            aria-label={t('core.tray.routingMode')}
            data-testid="tray-mode-segmented"
            style={{ gridTemplateColumns: `repeat(${modes.length}, minmax(0, 1fr))` }}
            className="bg-[var(--rh-bg-subtle)] p-0.5 rounded-lg grid gap-1"
          >
            {modes.map((m) => {
              const selected = activeMode.toLowerCase() === m.toLowerCase();
              return (
                <button
                  key={m}
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  disabled={busyAction !== null}
                  onClick={() => void handleSelectMode(m)}
                  data-testid={`tray-mode-btn-${m.toLowerCase()}`}
                  className={`h-7 px-2 rounded-md text-[12px] transition-all cursor-pointer truncate border ${
                    selected
                      ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-brand-text)] font-semibold shadow-xs border-[var(--rh-border-subtle)]'
                      : 'bg-transparent text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)] border-transparent'
                  } disabled:opacity-55 disabled:pointer-events-none`}
                >
                  {modeShortLabel(m)}
                </button>
              );
            })}
          </div>
        </section>

        <section className="px-1.5 py-0.5 shrink-0">
          {primarySelectorGroup ? (
            <Select
              value={primarySelectorGroup.now}
              open={selectOpen}
              onOpenChange={setSelectOpen}
              onValueChange={(value) => {
                if (value) void handleSelectNode(value);
              }}
              disabled={busyAction !== null}
            >
              <SelectTrigger
                aria-label={primarySelectorGroup.name}
                data-testid="tray-node-select"
                className="h-8 bg-[var(--rh-bg-subtle)] border-[var(--rh-border-subtle)] rounded-lg px-2.5 text-[12px]"
              >
                <span className="flex items-center justify-between gap-2 w-full min-w-0">
                  <span className="flex items-center gap-1.5 min-w-0">
                    <GitBranchIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-brand-text)]" />
                    <span className="truncate font-medium text-[var(--rh-text-primary)]">
                      <SelectValue>
                        {primarySelectorGroup.now || t('core.tray.nodeSelectPlaceholder')}
                      </SelectValue>
                    </span>
                  </span>
                  {selectedNodeDelayMs > 0 && (
                    <span
                      data-testid="tray-selected-node-delay"
                      className={`mono text-[11px] font-medium shrink-0 ${delayToneClass(selectedNodeDelayMs)}`}
                    >
                      {safeMonoAscii(`${selectedNodeDelayMs}ms`)}
                    </span>
                  )}
                </span>
              </SelectTrigger>
              <SelectPopup className="max-h-[140px]">
                {primarySelectorGroup.all.map((nodeName) => {
                  const meta = primarySelectorGroup.nodes.find((n) => n.name === nodeName);
                  const delay = meta?.delayMs ?? 0;
                  return (
                    <SelectItem key={nodeName} value={nodeName}>
                      <span className="flex items-center justify-between gap-2 w-full min-w-0">
                        <span className="truncate">{nodeName}</span>
                        {delay > 0 && (
                          <span className={`mono text-[10.5px] shrink-0 ${delayToneClass(delay)}`}>
                            {safeMonoAscii(`${delay}ms`)}
                          </span>
                        )}
                      </span>
                    </SelectItem>
                  );
                })}
              </SelectPopup>
            </Select>
          ) : (
            <div
              data-testid="tray-profile-row"
              className="h-8 px-2.5 rounded-lg bg-[var(--rh-bg-subtle)]/65 flex items-center justify-between gap-2 min-w-0"
            >
              <div className="flex items-center gap-1.5 min-w-0">
                <SlidersHorizontalIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                <span
                  data-testid="tray-active-profile"
                  className="text-[12px] text-[var(--rh-text-secondary)] truncate"
                  title={activeProfileLabel}
                >
                  {activeProfileLabel}
                </span>
              </div>
              <span className="text-[10.5px] text-[var(--rh-text-muted)] shrink-0">
                {running ? t('core.tray.stateRunning') : t('core.tray.stateStopped')}
              </span>
            </div>
          )}
        </section>
      </div>

      <div className="flex flex-col gap-1 min-w-0 shrink-0">
        {actionError && (
          <div
            role="alert"
            data-testid="tray-action-error"
            className="mx-1.5 px-2 py-1 rounded-md border border-[var(--rh-danger-border)] bg-[var(--rh-danger-soft)] text-[10.5px] leading-tight text-[var(--rh-danger)] flex items-center justify-between gap-1.5"
            title={actionError}
          >
            <span className="truncate">{actionError}</span>
            <button
              type="button"
              onClick={() => setActionError('')}
              aria-label={t('agent.drawer.dismiss')}
              className="shrink-0 opacity-75 hover:opacity-100 cursor-pointer"
            >
              <XIcon className="h-3 w-3" />
            </button>
          </div>
        )}

        <div className="mx-1.5 h-px bg-[var(--rh-border-subtle)] shrink-0" />

        <footer className="flex flex-col gap-0.5 shrink-0">
          <button
            type="button"
            onClick={() => void shellApi.openMainWindow('')}
            data-testid="tray-open-main-btn"
            className="w-full px-2.5 py-1.5 rounded-lg flex items-center gap-2 text-[12.5px] text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-subtle)] transition-colors cursor-pointer text-left"
          >
            <ExternalLinkIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-secondary)]" />
            <span className="truncate">{t('core.tray.openWindow')}</span>
          </button>
          <button
            type="button"
            onClick={() => void shellApi.quitApp()}
            data-testid="tray-quit-btn"
            className="w-full px-2.5 py-1.5 rounded-lg flex items-center gap-2 text-[12.5px] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-danger-soft)] hover:text-[var(--rh-danger)] transition-colors cursor-pointer text-left"
          >
            <LogOutIcon className="h-3.5 w-3.5 shrink-0" />
            <span className="truncate">{t('core.tray.quit')}</span>
          </button>
        </footer>
      </div>
    </div>
  );
}
