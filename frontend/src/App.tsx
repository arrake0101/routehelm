import { FolderOpenIcon, Loader2, XIcon } from 'lucide-react';
import type * as React from 'react';
import { lazy, startTransition, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  TooltipProvider,
} from '@/components/ui';
import { detectRuntimeMode, LogsApi } from '@/lib/bridge/shared';
import { HostsApi, ProbeApi, SshApi } from '@/lib/bridge/host';
import { ProxyApi } from '@/lib/bridge/proxy';
import { I18nApi, SettingsApi, VaultApi } from '@/lib/bridge/settings';
import { ShellApi, UpdaterApi } from '@/lib/bridge/system';
import type {
  ActiveSessionInfo,
  BackupSnapshotInfo,
  CredentialMeta,
  GuardChoice,
  HostRecord,
  LogEntry,
  QuitGuardStatus,
  SshStreamChunk,
  UpdaterStatus,
} from '@/lib/bridge/types';
import type { FlowListItemDTO } from '@/lib/flow-types';
import type { MonitorCFSMThemeId, MonitorDashboardLayout } from '@/lib/probe-types';
import type { ProxyRuntimeStatus, ProxyTrafficSample } from '@/lib/proxy-types';
import type { SetupInboxStatus } from '@/lib/settings-schema';
import {
  ensureLocaleLoaded,
  hasCjk,
  isLocaleLoaded,
  readCachedLocaleHint,
  resolveEffectiveLocale,
  stripCjkInMono,
  translate,
  type LocaleInfo,
} from '@/lib/i18n';
import {
  defaultSettings,
  type HITLApprovalCard,
  type Settings,
  type TerminalSnippet,
} from '@/lib/settings-schema';
import { applyThemeState, resolveEffectiveMode } from '@/lib/theme';
import {
  AgentSessionStoreProvider,
  useAgentSessionStore,
  useAgentStoreSelector,
} from '@/features/agent/agentSessionStore';
import {
  applyMonitorSnapshot,
  applyProxyTrafficSample,
  applyTelemetryEventsBatch,
  pushLogEntries,
  pushProxyTrafficSample,
  recordProxyStatusTraffic,
  setHostProbeStage,
  setInitialLogs,
  setInitialTelemetry,
  setProbeHubStatus,
  setProxyStatus,
  useHasProxyActive,
  useProbeHubStatus,
  type HostProbeStage,
} from '@/lib/runtime-stores';
import { SetupConfigActionsContext } from '@/features/agent/setupConfigContext';
import {
  SetupInboxBar,
  type ConfigDrawerOpenRequest,
} from '@/features/agent/SetupInboxBar';
import {
  HostWorkbench,
  prefetchSshTerminalTab,
  type HostTabId,
} from '@/features/host/HostWorkbench';
import {
  handleSshDataFromWsOrEvent,
  preloadTerminalEngine,
  updateAllTerminalsTheme,
} from '@/features/host/sshSessionPool';
import type { SettingsTabId, SettingsWorkspaceProps } from '@/features/settings/SettingsWorkspace';
import { LiveLogBar } from '@/features/shell/LiveLogBar';
import {
  NavRail,
  type ActiveRoute,
  type ActiveSessionItem,
  type NavRailProps,
} from '@/features/shell/NavRail';
import { Titlebar, type TitlebarProps } from '@/features/shell/Titlebar';
import type { ProxySubViewId } from '@/features/proxy/ProxyWorkbench';
import type { SubscriptionTabKey } from '@/features/subscription/SubscriptionWorkbench';
import type { RouteTraceViewMode, SpeedtestSubTabId } from '@/lib/speedtest-types';
import type { ActiveFlowMeta, FlowWorkspaceProps } from '@/features/flow/FlowWorkspace';
import type { FlowAskAgentPayload, FlowWorkspaceSeed } from '@/features/flow/flowUtils';
import type { AgentContextRef, AgentContextSeed } from '@/lib/agent-types';
import type { SimulateRouteInput, SubscriptionProfile } from '@/lib/subscription-types';
import {
  normalizeProbeTelemetryEvent,
  type ProbeTelemetryEvent,
} from '@/lib/probe-types';

type ExtendedFlowWorkspaceProps = FlowWorkspaceProps & {
  agentDrawerOpen?: boolean;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
};

const loadAgentApi = () => import('@/lib/bridge/agent').then((m) => m.AgentApi);
const loadFlowApi = () => import('@/lib/bridge/flow').then((m) => m.FlowApi);
const loadSubscriptionsApi = () =>
  import('@/lib/bridge/subscription').then((m) => m.SubscriptionsApi);

const loadMonitorDashboard = () =>
  import('@/features/monitor/MonitorDashboard').then((m) => ({
    default: m.MonitorDashboard,
  }));
const loadFlowWorkspace = (): Promise<{
  default: React.ComponentType<ExtendedFlowWorkspaceProps>;
}> =>
  import('@/features/flow/FlowWorkspace').then((m) => ({
    default: m.FlowWorkspace as React.ComponentType<ExtendedFlowWorkspaceProps>,
  }));
const loadSubscriptionWorkbench = () =>
  import('@/features/subscription/SubscriptionWorkbench').then((m) => ({
    default: m.SubscriptionWorkbench,
  }));
const loadSpeedtestWorkbench = () =>
  import('@/features/speedtest/SpeedtestWorkbench').then((m) => ({
    default: m.SpeedtestWorkbench,
  }));
const loadProxyWorkbench = () =>
  import('@/features/proxy/ProxyWorkbench').then((m) => ({
    default: m.ProxyWorkbench,
  }));
const loadSettingsWorkspace = () =>
  import('@/features/settings/SettingsWorkspace').then((m) => ({ default: m.SettingsWorkspace }));
const loadAgentWorkspacePanel = () =>
  import('@/features/agent/AgentWorkspacePanel').then((m) => ({
    default: m.AgentWorkspacePanel,
  }));
const loadAgentDrawer = () =>
  import('@/features/agent/AgentDrawer').then((m) => ({ default: m.AgentDrawer }));
const loadCommandPalette = () =>
  import('@/features/shell/CommandPalette').then((m) => ({ default: m.CommandPalette }));
const loadHitlDiffModal = () =>
  import('@/features/settings/HitlDiffModal').then((m) => ({ default: m.HitlDiffModal }));
const loadAntiKillGuardModal = () =>
  import('@/features/shell/AntiKillGuardModal').then((m) => ({
    default: m.AntiKillGuardModal,
  }));

const LazyMonitorDashboard = lazy(loadMonitorDashboard);
const LazyFlowWorkspace = lazy(loadFlowWorkspace);
const LazySubscriptionWorkbench = lazy(loadSubscriptionWorkbench);
const LazySpeedtestWorkbench = lazy(loadSpeedtestWorkbench);
const LazyProxyWorkbench = lazy(loadProxyWorkbench);
const LazySettingsWorkspace = lazy(loadSettingsWorkspace);
const LazyAgentWorkspacePanel = lazy(loadAgentWorkspacePanel);
const LazyAgentDrawer = lazy(loadAgentDrawer);
const LazyCommandPalette = lazy(loadCommandPalette);
const LazyHitlDiffModal = lazy(loadHitlDiffModal);
const LazyAntiKillGuardModal = lazy(loadAntiKillGuardModal);

export function prefetchRouteWorkspace(route: ActiveRoute): void {
  if (route === 'agent') {
    void loadAgentWorkspacePanel().catch(() => {});
  } else if (route === 'monitor') {
    void loadMonitorDashboard().catch(() => {});
  } else if (route === 'workflows') {
    void loadFlowWorkspace().catch(() => {});
  } else if (route === 'subscriptions') {
    void loadSubscriptionWorkbench().catch(() => {});
  } else if (route === 'speedtest') {
    void loadSpeedtestWorkbench().catch(() => {});
  } else if (route === 'proxy') {
    void loadProxyWorkbench().catch(() => {});
  } else if (route === 'settings') {
    void loadSettingsWorkspace().catch(() => {});
  }
}

export function prefetchAgentDrawer(): void {
  void loadAgentDrawer().catch(() => {});
}

export function prefetchLazyWorkspaces(): void {
  void loadMonitorDashboard().catch(() => {});
  void loadFlowWorkspace().catch(() => {});
  void loadSubscriptionWorkbench().catch(() => {});
  void loadProxyWorkbench().catch(() => {});
  void loadSettingsWorkspace().catch(() => {});
  prefetchSshTerminalTab();
  void preloadTerminalEngine().catch(() => {});
}

function TitlebarWithAgentStatus(
  props: Omit<TitlebarProps, 'agentRunning'>,
): React.ReactElement {
  const store = useAgentSessionStore();
  const agentRunning = useAgentStoreSelector(
    store,
    (s) => Object.values(s.runningRunsBySession).some(Boolean),
  );
  return <Titlebar {...props} agentRunning={agentRunning} />;
}

function NavRailWithMonitorAlert(
  props: Omit<NavRailProps, 'hasMonitorOfflineAlert' | 'hasProxyActive'>,
): React.ReactElement {
  const probeHubStatus = useProbeHubStatus();
  const hasProxyActive = useHasProxyActive();
  const hasMonitorOfflineAlert = Boolean(
    probeHubStatus &&
      probeHubStatus.totalHosts > 0 &&
      probeHubStatus.onlineHosts < probeHubStatus.totalHosts,
  );
  return (
    <NavRail
      {...props}
      hasMonitorOfflineAlert={hasMonitorOfflineAlert}
      hasProxyActive={hasProxyActive}
    />
  );
}

function SettingsWorkspaceWithProbeStatus(
  props: Omit<SettingsWorkspaceProps, 'probeHubStatus'>,
): React.ReactElement {
  const probeHubStatus = useProbeHubStatus();
  return <LazySettingsWorkspace {...props} probeHubStatus={probeHubStatus} />;
}

interface CronSessionItem {
  scheduleId: string;
  slug: string;
  name: string;
  cronExpr: string;
  kind: string;
}

function extractCronSessionsFromFlows(flows: FlowListItemDTO[]): CronSessionItem[] {
  const out: CronSessionItem[] = [];
  for (const flow of flows) {
    const schedules = flow.schedules ?? [];
    for (let idx = 0; idx < schedules.length; idx += 1) {
      const sch = schedules[idx];
      if (sch.enabled) {
        out.push({
          scheduleId: sch.id || `${idx}`,
          slug: flow.slug,
          name: sch.name || flow.name || flow.slug,
          cronExpr: sch.cronExpr,
          kind: 'CRON',
        });
      }
    }
  }
  return out;
}

function normalizePaletteTemplateId(raw: string): string {
  if (raw === 'tpl-01-deploy-speedtest') return 'vps-onboarding';
  if (raw === 'tpl-02-readonly-audit') return 'read-only-inspect';
  return raw;
}

export function buildFlowAgentSeed(
  payload: FlowAskAgentPayload,
  nonce: number,
): AgentContextSeed {
  const contextRefs: AgentContextRef[] = [];
  if (payload.flowSlug) {
    const flowDisplay = (payload.flowName || '').trim() || payload.flowSlug;
    const stepSuffix = (payload.stepTitle || payload.flowStepId || '').trim();
    const label = stepSuffix ? `${flowDisplay} · ${stepSuffix}` : flowDisplay;
    const metaLines: string[] = [`flowSlug: ${payload.flowSlug}`];
    if (payload.flowRunId) metaLines.push(`runId: ${payload.flowRunId}`);
    if (payload.flowStepId) metaLines.push(`stepId: ${payload.flowStepId}`);
    if (payload.stepTitle) metaLines.push(`stepTitle: ${payload.stepTitle}`);
    if (payload.errorExcerpt && payload.errorExcerpt.trim()) {
      metaLines.push(`error:\n${payload.errorExcerpt.trim().slice(0, 800)}`);
    }
    contextRefs.push({
      type: 'flow',
      id: payload.flowStepId
        ? `flow:${payload.flowSlug}:${payload.flowStepId}`
        : `flow:${payload.flowSlug}`,
      slug: payload.flowSlug,
      label,
      path: payload.flowSlug,
      excerpt: metaLines.join('\n'),
    });
  }
  if (payload.errorExcerpt && payload.errorExcerpt.trim()) {
    const trimmedExcerpt = payload.errorExcerpt.trim();
    const logLabel = payload.stepTitle
      ? `${payload.stepTitle} · log`
      : payload.flowRunId
        ? `run-${payload.flowRunId.slice(-6)} · log`
        : 'flow-error';
    contextRefs.push({
      type: 'logs',
      id: payload.flowRunId
        ? `flow-log:${payload.flowRunId}:${payload.flowStepId || 'error'}`
        : `flow-log:${payload.flowStepId || 'error'}`,
      label: logLabel,
      path: payload.flowRunId
        ? `${payload.flowRunId}/${payload.flowStepId || 'error'}`
        : payload.flowStepId || undefined,
      excerpt: trimmedExcerpt.slice(0, 1200),
    });
  }
  return {
    nonce,
    hostIds: Array.isArray(payload.hostIds) ? payload.hostIds.filter(Boolean) : [],
    contextRefs,
    prompt: payload.prompt,
    flowSlug: payload.flowSlug || undefined,
    flowRunId: payload.flowRunId || undefined,
    flowStepId: payload.flowStepId || undefined,
    startNewChat: payload.startNewChat,
    suppressSeedCard: payload.suppressSeedCard,
  };
}

function initialSettingsWithCachedLocale(): Settings {
  const base = defaultSettings();
  const hint = readCachedLocaleHint();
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

export function App({ initialRoute = 'hosts' }: { initialRoute?: ActiveRoute } = {}): React.ReactElement {
  const [savedSettings, setSavedSettings] = useState<Settings>(() => initialSettingsWithCachedLocale());
  const [settings, setSettings] = useState<Settings>(() => initialSettingsWithCachedLocale());
  const [dirtyPreview, setDirtyPreview] = useState(false);
  const savedSettingsRef = useRef<Settings>(savedSettings);
  const settingsRef = useRef<Settings>(settings);
  const dirtyPreviewRef = useRef(false);
  const userToggledRailRef = useRef(false);
  const userToggledLogRef = useRef(false);
  const userCommittedSettingsRef = useRef(false);
  const userDirtyPreviewRef = useRef(false);
  const settingsQueueRef = useRef<Promise<void>>(Promise.resolve());
  const inFlightSettingsOpsRef = useRef(0);
  const [catalogVersion, setCatalogVersion] = useState(0);
  const [pendingHitlCard, setPendingHitlCard] = useState<HITLApprovalCard | null>(null);
  const pendingHitlCardRef = useRef<HITLApprovalCard | null>(null);
  pendingHitlCardRef.current = pendingHitlCard;
  const hitlRejectCleanupRef = useRef<Map<string, () => Promise<void>>>(new Map());
  const [hitlError, setHitlError] = useState('');
  const [activeRoute, setActiveRouteRaw] = useState<ActiveRoute>(initialRoute);
  const setActiveRoute = useCallback((next: React.SetStateAction<ActiveRoute>) => {
    startTransition(() => {
      setActiveRouteRaw(next);
    });
  }, []);
  const activeRouteRef = useRef<ActiveRoute>(activeRoute);
  activeRouteRef.current = activeRoute;
  const [settingsTab, setSettingsTabRaw] = useState<SettingsTabId>('appearance');
  const setSettingsTab = useCallback((next: React.SetStateAction<SettingsTabId>) => {
    startTransition(() => {
      setSettingsTabRaw(next);
    });
  }, []);
  const [selectedHostId, setSelectedHostId] = useState('');
  const [checkedHostIds, setCheckedHostIds] = useState<Set<string>>(() => new Set());
  const [hostTab, setHostTabRaw] = useState<HostTabId>('overview');
  const setHostTab = useCallback((next: React.SetStateAction<HostTabId>) => {
    startTransition(() => {
      setHostTabRaw(next);
    });
  }, []);
  const [addHostTick, setAddHostTick] = useState(0);
  const [hostsRefreshTick, setHostsRefreshTick] = useState(0);
  const [subscriptionHosts, setSubscriptionHosts] = useState<HostRecord[]>([]);
  const [subscriptionTab, setSubscriptionTab] = useState<SubscriptionTabKey>('nodes');
  const [subscriptionTabNonce, setSubscriptionTabNonce] = useState(0);
  const [speedtestTab, setSpeedtestTab] = useState<SpeedtestSubTabId>('live');
  const [speedtestNodeId, setSpeedtestNodeId] = useState<string>('');
  const [routeTraceView, setRouteTraceView] = useState<RouteTraceViewMode>('dual');
  const [routeTraceTargetId, setRouteTraceTargetId] = useState<string>('');
  const [proxyView, setProxyView] = useState<ProxySubViewId>('overview');
  const [proxyViewNonce, setProxyViewNonce] = useState(0);
  const [proxyTunPrompt, setProxyTunPrompt] = useState<{ nonce: number; startProxy: boolean }>({
    nonce: 0,
    startProxy: false,
  });
  const [monitorThemeStoreNonce, setMonitorThemeStoreNonce] = useState(0);
  const [activeSessions, setActiveSessions] = useState<ActiveSessionInfo[]>([]);
  const [railExpanded, setRailExpanded] = useState(false);
  const railExpandedRef = useRef(false);
  const [logExpanded, setLogExpanded] = useState(false);
  const logExpandedRef = useRef(false);
  const [systemThemeTick, setSystemThemeTick] = useState(0);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [paletteMounted, setPaletteMounted] = useState(false);
  const [hitlModalMounted, setHitlModalMounted] = useState(false);
  const [guardModalMounted, setGuardModalMounted] = useState(false);
  const [agentOpen, setAgentOpen] = useState(false);
  const [agentMounted, setAgentMounted] = useState(false);
  const [setupInbox, setSetupInbox] = useState<SetupInboxStatus | null>(null);
  const [setupInboxRefreshing, setSetupInboxRefreshing] = useState(false);
  const [agentSeed, setAgentSeed] = useState<AgentContextSeed | null>(null);
  const [sharedAgentSessionId, setSharedAgentSessionId] = useState('');
  const [sharedAgentSessionSyncNonce, setSharedAgentSessionSyncNonce] = useState(0);
  const sharedAgentDraftRef = useRef('');
  const [sharedAgentContextRefs, setSharedAgentContextRefs] = useState<AgentContextRef[]>([]);
  const [agentWorkspaceFocusTick, setAgentWorkspaceFocusTick] = useState(0);
  const knownHostIdsRef = useRef<Set<string> | null>(null);
  const [shellError, setShellError] = useState('');
  const agentSeedNonceRef = useRef(0);
  const nextAgentSeedNonce = useCallback(() => {
    const next = Math.max(Date.now(), agentSeedNonceRef.current + 1);
    agentSeedNonceRef.current = next;
    return next;
  }, []);
  const handleConsumeAgentSeed = useCallback((nonce: number) => {
    setAgentSeed((prev) => (prev?.nonce === nonce ? null : prev));
  }, []);
  const handleAgentDraftChange = useCallback((draft: string) => {
    sharedAgentDraftRef.current = draft;
  }, []);
  const handleHostsLoaded = useCallback((list: HostRecord[]) => {
    knownHostIdsRef.current = new Set(list.map((h) => h.id));
  }, []);
  const handleOpenSubscriptions = useCallback(() => {
    setSubscriptionTab('nodes');
    setActiveRoute('subscriptions');
  }, []);
  const [unreadCronCount, setUnreadCronCount] = useState(0);
  const [activeFlowMeta, setActiveFlowMeta] = useState<ActiveFlowMeta | null>(null);
  const [flowSeed, setFlowSeed] = useState<FlowWorkspaceSeed | null>(null);
  const flowSeedNonceRef = useRef(0);
  const nextFlowSeedNonce = useCallback(() => {
    const next = Math.max(Date.now(), flowSeedNonceRef.current + 1);
    flowSeedNonceRef.current = next;
    return next;
  }, []);
  const [dataDirConfirmOpen, setDataDirConfirmOpen] = useState(false);
  const [dataDirDraft, setDataDirDraft] = useState('');
  const [dataDirConfirming, setDataDirConfirming] = useState(false);
  const [dataDirConfirmError, setDataDirConfirmError] = useState('');
  const [cronSessions, setCronSessions] = useState<CronSessionItem[]>([]);
  const [locales, setLocales] = useState<LocaleInfo[]>([
    { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
    { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
  ]);
  const [credentials, setCredentials] = useState<CredentialMeta[]>([]);
  const [updaterStatus, setUpdaterStatus] = useState<UpdaterStatus>(() => ({
    currentVersion: '1.0.0',
    channel: 'stable',
    checkInterval: 'daily',
    downloadPolicy: 'notify-only',
    proxyMode: 'system',
    state: 'idle',
    updateAvailable: false,
    skipped: false,
    assetSize: 0,
    downloadedBytes: 0,
    totalBytes: 0,
    progressPercent: 0,
    verified: false,
    installOnQuit: false,
    restartPending: false,
  }));
  const [snapshots, setSnapshots] = useState<BackupSnapshotInfo[]>([]);
  const [updaterBusy, setUpdaterBusy] = useState(false);
  const [updaterError, setUpdaterError] = useState('');
  const [guardModalOpen, setGuardModalOpen] = useState(false);
  const [guardStatus, setGuardStatus] = useState<QuitGuardStatus | null>(null);
  const [guardError, setGuardError] = useState('');
  const [quitWaiting, setQuitWaiting] = useState(false);

  // catalogVersion is read via state re-render after external pack registration
  const effectiveLocale = catalogVersion >= 0 ? resolveEffectiveLocale(settings.ui.locale) : 'en-US';
  const effectiveMode = useMemo(() => {
    void systemThemeTick;
    return resolveEffectiveMode(settings.appearance.mode);
  }, [settings.appearance.mode, systemThemeTick]);

  useEffect(() => {
    if (
      settings.appearance.mode !== 'auto' ||
      typeof window === 'undefined' ||
      typeof window.matchMedia !== 'function'
    ) {
      return;
    }
    const mql = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => setSystemThemeTick((v) => v + 1);
    if (typeof mql.addEventListener === 'function') {
      mql.addEventListener('change', onChange);
      return () => mql.removeEventListener('change', onChange);
    }
    mql.addListener(onChange);
    return () => mql.removeListener(onChange);
  }, [settings.appearance.mode]);

  useEffect(() => {
    applyThemeState(settings.appearance);
    updateAllTerminalsTheme(effectiveMode, settings.terminal.fontSize);
  }, [settings.appearance, settings.terminal.fontSize, effectiveMode]);

  useEffect(() => {
    if (typeof document !== 'undefined') {
      document.documentElement.lang = effectiveLocale;
    }
  }, [effectiveLocale]);

  useEffect(() => {
    if (paletteOpen) setPaletteMounted(true);
  }, [paletteOpen]);

  useEffect(() => {
    if (pendingHitlCard) setHitlModalMounted(true);
  }, [pendingHitlCard]);

  useEffect(() => {
    if (guardModalOpen) setGuardModalMounted(true);
  }, [guardModalOpen]);

  const applyCommittedSettings = useCallback((next: Settings) => {
    savedSettingsRef.current = next;
    settingsRef.current = next;
    dirtyPreviewRef.current = false;
    setSavedSettings(next);
    setSettings(next);
    setDirtyPreview(false);
  }, []);

  const enqueueSettingsMutation = useCallback((task: () => Promise<void>): Promise<void> => {
    inFlightSettingsOpsRef.current += 1;
    const run = settingsQueueRef.current.then(
      () => task(),
      () => task(),
    );
    const settled = run.then(
      () => {
        inFlightSettingsOpsRef.current = Math.max(0, inFlightSettingsOpsRef.current - 1);
      },
      () => {
        inFlightSettingsOpsRef.current = Math.max(0, inFlightSettingsOpsRef.current - 1);
      },
    );
    settingsQueueRef.current = settled;
    return settled;
  }, []);

  useEffect(() => {
    if (
      activeRoute !== 'subscriptions' &&
      activeRoute !== 'speedtest' &&
      !(activeRoute === 'settings' && settingsTab === 'probeHub')
    ) {
      return;
    }
    let active = true;
    void HostsApi.list()
      .then((list) => {
        if (active) {
          setSubscriptionHosts(list);
          handleHostsLoaded(list);
        }
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [activeRoute, settingsTab, hostsRefreshTick, handleHostsLoaded]);

  useEffect(() => {
    const wanted = settings.ui.locale;
    let cancelled = false;
    if (!isLocaleLoaded(effectiveLocale)) {
      void ensureLocaleLoaded(effectiveLocale)
        .then(() => {
          if (!cancelled) setCatalogVersion((v) => v + 1);
        })
        .catch(() => {
          // fallback silently if built-in lazy locale chunk fails to load
        });
    }
    let target = '';
    if (wanted && wanted !== 'zh-CN' && wanted !== 'en-US') {
      if (wanted === 'auto') {
        const nav = typeof navigator !== 'undefined' ? navigator.language.toLowerCase() : '';
        const match = locales.find(
          (l) =>
            !l.builtIn &&
            l.valid &&
            (l.code.toLowerCase() === nav || nav.startsWith(`${l.code.toLowerCase().split('-')[0]}-`)),
        );
        if (match) target = match.code;
      } else {
        target = wanted;
      }
    }
    if (!target) {
      return () => {
        cancelled = true;
      };
    }
    void I18nApi.getPack(target)
      .then(() => {
        if (!cancelled) setCatalogVersion((v) => v + 1);
      })
      .catch(() => {
        // fallback to en-US silently if external pack cannot be fetched
      });
    return () => {
      cancelled = true;
    };
  }, [settings.ui.locale, effectiveLocale, locales]);

  const refreshVault = useCallback(async () => {
    try {
      const list = await VaultApi.list();
      setCredentials(list);
    } catch {
      // ignore initial transient errors
    }
  }, []);

  const refreshCronSessions = useCallback(async () => {
    try {
      const flowApi = await loadFlowApi();
      const flows = await flowApi.listFlows();
      setCronSessions(extractCronSessionsFromFlows(flows));
    } catch {
      // ignore initial transient errors
    }
  }, []);

  const handleClearFlowSeed = useCallback(() => {
    setFlowSeed(null);
  }, []);

  const handleLaunchFiveStepProvision = useCallback(
    (host: HostRecord) => {
      setFlowSeed({
        nonce: nextFlowSeedNonce(),
        templateId: 'vps-onboarding',
        hostIds: [host.id],
      });
      setActiveRoute('workflows');
    },
    [nextFlowSeedNonce],
  );

  const handleLaunchReadOnlyInspect = useCallback(
    (host: HostRecord) => {
      setFlowSeed({
        nonce: nextFlowSeedNonce(),
        templateId: 'read-only-inspect',
        hostIds: [host.id],
      });
      setActiveRoute('workflows');
    },
    [nextFlowSeedNonce],
  );

  const handleCronSessionsChanged = useCallback(() => {
    void refreshCronSessions();
  }, [refreshCronSessions]);

  const handleCloseAgent = useCallback(() => {
    setAgentOpen(false);
  }, []);

  const refreshSetupInbox = useCallback(async (forceHealth = false) => {
    if (forceHealth) setSetupInboxRefreshing(true);
    try {
      const next = forceHealth
        ? await SettingsApi.refreshConnectorHealth(true)
        : await SettingsApi.getSetupInboxStatus();
      setSetupInbox(next);
    } catch {
      // ignore transient setup inbox errors
    } finally {
      if (forceHealth) setSetupInboxRefreshing(false);
    }
  }, []);

  const handleRefreshSetupHealth = useCallback(() => {
    void refreshSetupInbox(true);
  }, [refreshSetupInbox]);

  const setupOpenSeqRef = useRef(0);

  const handleOpenSetupSession = useCallback(
    (req: ConfigDrawerOpenRequest) => {
      if (req.mode === 'use') {
        setAgentMounted(true);
        setAgentSeed({
          nonce: nextAgentSeedNonce(),
          hostIds: [],
          contextRefs: [],
          prompt: req.actionPrompt || '',
          startNewChat: false,
          suppressSeedCard: true,
        });
        if (activeRouteRef.current !== 'agent') {
          setAgentOpen(true);
        } else {
          setAgentWorkspaceFocusTick((v) => v + 1);
        }
        return;
      }
      const targetKind: 'connector' | 'probe_panel' =
        req.targetKind ?? (req.targetId === 'probe_panel' ? 'probe_panel' : 'connector');
      const normalizedMode: 'setup' | 'rotate' | 'migrate' =
        req.mode === 'rotate'
          ? 'rotate'
          : req.mode === 'migrate'
            ? 'migrate'
            : 'setup';
      const localeCode = resolveEffectiveLocale(settingsRef.current.ui.locale);
      const seq = ++setupOpenSeqRef.current;
      void loadAgentApi()
        .then((agentApi) =>
          agentApi.openOrResumeSetupSession({
            targetKind,
            targetId: req.targetId,
            mode: normalizedMode,
            locale: localeCode,
          }),
        )
        .then((res) => {
          if (setupOpenSeqRef.current !== seq) return;
          setSharedAgentSessionId(res.sessionId);
          setSharedAgentSessionSyncNonce((v) => v + 1);
          setAgentMounted(true);
          if (req.actionPrompt) {
            setAgentSeed({
              nonce: nextAgentSeedNonce(),
              hostIds: [],
              contextRefs: [],
              prompt: req.actionPrompt,
              startNewChat: false,
              suppressSeedCard: true,
            });
          }
          if (activeRouteRef.current !== 'agent') {
            setAgentOpen(true);
          } else {
            setAgentWorkspaceFocusTick((v) => v + 1);
          }
        })
        .catch((err) => {
          if (setupOpenSeqRef.current !== seq) return;
          setShellError(err instanceof Error ? err.message : String(err));
        });
    },
    [nextAgentSeedNonce],
  );

  const handleClearSetupConnectorKey = useCallback(
    async (id: string) => {
      try {
        const next = await SettingsApi.clearConnectorKey(id);
        setSetupInbox(next);
        void refreshVault();
      } catch {
        // ignore clear error
      }
    },
    [refreshVault],
  );

  const handleToggleAgentDrawer = useCallback(() => {
    if (activeRouteRef.current === 'agent') {
      setAgentOpen(false);
      setAgentWorkspaceFocusTick((v) => v + 1);
      return;
    }
    setAgentOpen((v) => !v);
  }, []);

  const handleExpandToWorkspace = useCallback(() => {
    setAgentOpen(false);
    setActiveRoute('agent');
  }, []);

  const handleOpenFlowRunFromAgent = useCallback(
    (slug: string, runId: string) => {
      setFlowSeed({
        nonce: nextFlowSeedNonce(),
        slug,
        runId,
      });
      setActiveRoute('workflows');
    },
    [nextFlowSeedNonce],
  );

  const handleFlowAskAgent = useCallback(
    (payload: FlowAskAgentPayload) => {
      setAgentSeed(buildFlowAgentSeed(payload, nextAgentSeedNonce()));
      if (activeRouteRef.current !== 'agent') {
        setAgentOpen(true);
      }
    },
    [nextAgentSeedNonce],
  );

  const handleAgentSettingsHitlRequired = useCallback((card: HITLApprovalCard) => {
    setHitlError('');
    setPendingHitlCard(card);
  }, []);

  const handleOpenAgentSettings = useCallback(() => {
    setActiveRoute('settings');
    setSettingsTab('agent');
  }, []);

  const handleOpenProbeHubSettings = useCallback(() => {
    setActiveRoute('settings');
    setSettingsTab('probeHub');
  }, []);

  const setupConfigActions = useMemo(
    () => ({
      openConfigDrawer: handleOpenSetupSession,
      openSettingsAi: handleOpenAgentSettings,
      openProbeHubSettings: handleOpenProbeHubSettings,
      inbox: setupInbox,
      onInboxUpdated: setSetupInbox,
    }),
    [handleOpenSetupSession, handleOpenAgentSettings, handleOpenProbeHubSettings, setupInbox],
  );

  const handleJumpToHost = useCallback((hostId: string) => {
    const cleanId = (hostId || '').trim();
    if (!cleanId) return false;
    if (knownHostIdsRef.current !== null && !knownHostIdsRef.current.has(cleanId)) {
      return false;
    }
    setActiveRoute('hosts');
    setSelectedHostId(cleanId);
    setHostTab('overview');
    return true;
  }, []);

  const handleJumpToFlow = useCallback(
    async (slug: string, stepId?: string) => {
      try {
        const flowApi = await loadFlowApi();
        await flowApi.getFlow(slug);
      } catch {
        return false;
      }
      setFlowSeed({
        nonce: nextFlowSeedNonce(),
        slug,
        stepId,
      });
      setActiveRoute('workflows');
      return true;
    },
    [nextFlowSeedNonce],
  );

  const applyUiNavDirective = useCallback(
    (nav: {
      route?: string;
      hostId?: string;
      tab?: string;
      workflowId?: string;
      flowSlug?: string;
      nodeId?: string;
      stepId?: string;
    }) => {
      const route = typeof nav.route === 'string' ? nav.route.trim() : '';
      const hostId = typeof nav.hostId === 'string' ? nav.hostId.trim() : '';
      const tab = typeof nav.tab === 'string' ? nav.tab.trim() : '';
      const flowSlug = typeof nav.flowSlug === 'string' ? nav.flowSlug.trim() : '';
      const workflowId = typeof nav.workflowId === 'string' ? nav.workflowId.trim() : '';
      const stepId = typeof nav.stepId === 'string' ? nav.stepId.trim() : '';
      const nodeId = typeof nav.nodeId === 'string' ? nav.nodeId.trim() : '';
      if (hostId) {
        setSelectedHostId(hostId);
      }
      if (route === 'hosts') {
        setActiveRoute('hosts');
        if (tab === 'overview' || tab === 'ssh' || tab === 'sftp' || tab === 'logs') {
          setHostTab(tab);
        }
      } else if (route === 'agent') {
        setAgentOpen(false);
        setActiveRoute('agent');
      } else if (route === 'monitor') {
        setActiveRoute('monitor');
        if (tab === 'themes' || tab === 'themeStore') {
          setMonitorThemeStoreNonce((v) => v + 1);
        }
      } else if (route === 'workflows' || route === 'flows') {
        const targetSlug = flowSlug || workflowId;
        if (targetSlug) {
          setFlowSeed({
            nonce: nextFlowSeedNonce(),
            slug: targetSlug,
            stepId: stepId || nodeId || undefined,
          });
        }
        setActiveRoute('workflows');
      } else if (route === 'subscriptions') {
        if (
          tab === 'nodes' ||
          tab === 'sources' ||
          tab === 'routing' ||
          tab === 'publish'
        ) {
          setSubscriptionTab(tab);
          setSubscriptionTabNonce((v) => v + 1);
        }
        setActiveRoute('subscriptions');
      } else if (route === 'speedtest') {
        if (tab === 'live' || tab === 'schedules' || tab === 'logs') {
          setSpeedtestTab(tab);
        }
        if (nodeId) {
          setSpeedtestNodeId(nodeId);
          setRouteTraceTargetId('');
        } else if (hostId) {
          setRouteTraceTargetId(hostId);
          setSpeedtestNodeId('');
        }
        setActiveRoute('speedtest');
      } else if (route === 'routetrace') {
        setSpeedtestTab('live');
        if (tab === 'dual' || tab === 'return' || tab === 'outbound') {
          setRouteTraceView(tab);
        }
        if (hostId || nodeId) {
          setRouteTraceTargetId(hostId || nodeId);
          setSpeedtestNodeId('');
        }
        setActiveRoute('speedtest');
      } else if (route === 'proxy') {
        if (
          tab === 'overview' ||
          tab === 'groups' ||
          tab === 'connections' ||
          tab === 'rules' ||
          tab === 'logs' ||
          tab === 'tools'
        ) {
          setProxyView(tab);
          setProxyViewNonce((v) => v + 1);
        }
        setActiveRoute('proxy');
      } else if (route === 'settings') {
        setActiveRoute('settings');
        if (
          tab === 'appearance' ||
          tab === 'agent' ||
          tab === 'connectors' ||
          tab === 'probeHub' ||
          tab === 'localProxy' ||
          tab === 'vault' ||
          tab === 'general'
        ) {
          setSettingsTab(tab);
        }
      } else if (hostId) {
        setActiveRoute('hosts');
        if (tab === 'overview' || tab === 'ssh' || tab === 'sftp' || tab === 'logs') {
          setHostTab(tab);
        }
      }
    },
    [nextFlowSeedNonce],
  );

  const handleOpenProxy = useCallback(() => {
    setActiveRoute('proxy');
  }, []);

  const handleSubscriptionAskAgent = useCallback(
    (profile: SubscriptionProfile) => {
      const isZh = resolveEffectiveLocale(settingsRef.current.ui.locale)
        .toLowerCase()
        .startsWith('zh');
      const label = isZh ? `发布方案: ${profile.name}` : `Profile: ${profile.name}`;
      setAgentMounted(true);
      setAgentSeed({
        nonce: nextAgentSeedNonce(),
        hostIds: [],
        contextRefs: [
          {
            type: 'subscription_profile',
            id: profile.id,
            label,
            path: profile.id,
            excerpt: `profileId: ${profile.id}\nname: ${profile.name}\npublishMode: ${profile.publishMode}`,
          },
        ],
        prompt: '',
        startNewChat: false,
        suppressSeedCard: true,
      });
      if (activeRouteRef.current !== 'agent') {
        setAgentOpen(true);
      } else {
        setAgentWorkspaceFocusTick((v) => v + 1);
      }
    },
    [nextAgentSeedNonce],
  );

  const handleOpenLocalProxySettings = useCallback(() => {
    setActiveRoute('settings');
    setSettingsTab('localProxy');
  }, []);

  const handleEditProxyRoutingPolicy = useCallback(() => {
    setSubscriptionTab('routing');
    setSubscriptionTabNonce((v) => v + 1);
    setActiveRoute('subscriptions');
  }, []);

  const handleProxySimulateRoute = useCallback(
    (input: SimulateRouteInput) =>
      loadSubscriptionsApi().then((subApi) => subApi.simulateRoute(input)),
    [],
  );

  const handleOpenMonitorDashboard = useCallback(() => {
    setActiveRoute('monitor');
  }, []);

  const handleOpenThemeStore = useCallback(() => {
    setActiveRoute('monitor');
    setMonitorThemeStoreNonce((v) => v + 1);
  }, []);

  const handleMonitorOpenHostSsh = useCallback((hostId: string) => {
    if (hostId) setSelectedHostId(hostId);
    setHostTab('ssh');
    setActiveRoute('hosts');
  }, []);

  const handleMonitorOpenHostSftp = useCallback((hostId: string) => {
    if (hostId) setSelectedHostId(hostId);
    setHostTab('sftp');
    setActiveRoute('hosts');
  }, []);

  const handleMonitorOpenHostOverview = useCallback((hostId: string) => {
    if (hostId) setSelectedHostId(hostId);
    setHostTab('overview');
    setActiveRoute('hosts');
  }, []);

  const handleMonitorRunHostFlow = useCallback(
    (hostId: string) => {
      setFlowSeed({
        nonce: nextFlowSeedNonce(),
        hostIds: hostId ? [hostId] : [],
      });
      setActiveRoute('workflows');
    },
    [nextFlowSeedNonce],
  );

  const handleMonitorOpenSubscriptions = useCallback(() => {
    setActiveRoute('subscriptions');
  }, []);

  const handleRefreshHosts = useCallback(() => {
    setHostsRefreshTick((v) => v + 1);
  }, []);

  const handleSaveMonitorDashboardLayout = useCallback(
    async (layout: MonitorDashboardLayout) => {
      await enqueueSettingsMutation(async () => {
        const res = await SettingsApi.patch({
          caller: 'user',
          ops: [{ path: 'probeHub.dashboardLayout', value: layout }],
        });
        if (res.applied && res.settings) {
          userCommittedSettingsRef.current = true;
          userDirtyPreviewRef.current = false;
          applyCommittedSettings(res.settings);
        }
      });
    },
    [applyCommittedSettings, enqueueSettingsMutation],
  );

  const handleSaveMonitorDashboardTheme = useCallback(
    async (theme: MonitorCFSMThemeId, localThemeUrl?: string) => {
      await enqueueSettingsMutation(async () => {
        const ops: Array<{ path: string; value: string }> = [
          { path: 'probeHub.dashboardTheme', value: theme },
        ];
        if (localThemeUrl !== undefined) {
          ops.push({ path: 'probeHub.localThemeUrl', value: localThemeUrl });
        }
        const res = await SettingsApi.patch({
          caller: 'user',
          ops,
        });
        if (res.applied && res.settings) {
          userCommittedSettingsRef.current = true;
          userDirtyPreviewRef.current = false;
          applyCommittedSettings(res.settings);
        }
      });
    },
    [applyCommittedSettings, enqueueSettingsMutation],
  );

  useEffect(() => {
    if (activeRoute !== 'monitor' && monitorThemeStoreNonce > 0) {
      setMonitorThemeStoreNonce(0);
    }
  }, [activeRoute, monitorThemeStoreNonce]);

  const handleSaveTerminalSnippets = useCallback(
    async (nextSnippets: TerminalSnippet[]) => {
      await enqueueSettingsMutation(async () => {
        const res = await SettingsApi.patch({
          caller: 'user',
          ops: [{ path: 'terminal.snippets', value: nextSnippets }],
        });
        if (res.settings) {
          userCommittedSettingsRef.current = true;
          userDirtyPreviewRef.current = false;
          applyCommittedSettings(res.settings);
        }
      });
    },
    [applyCommittedSettings, enqueueSettingsMutation],
  );

  useEffect(() => {
    if (activeRoute === 'agent') {
      setAgentOpen(false);
    }
    setShellError('');
  }, [activeRoute]);

  // Mount LazyAgentDrawer on first open or incoming context seed (zero cold-boot Agent/Markdown/Shiki parse)
  useEffect(() => {
    if (agentOpen || (agentSeed && activeRoute !== 'agent')) {
      setAgentMounted(true);
    }
  }, [agentOpen, agentSeed, activeRoute]);

  // Subscribe to Local Proxy status & live traffic; pause high-frequency updates while hidden/minimized to tray and re-sync on wake
  const receivedLiveProxyStatusRef = useRef(false);
  useEffect(() => {
    let active = true;
    let pendingStatus: ProxyRuntimeStatus | null = null;
    let pendingTraffic: ProxyTrafficSample | null = null;
    let pausedWhileHidden = false;

    const applyTrafficToStatus = (sample: ProxyTrafficSample) => {
      applyProxyTrafficSample(sample);
    };

    const syncStatus = () => {
      void ProxyApi.getStatus()
        .then((st) => {
          if (!active) return;
          setProxyStatus(st);
          recordProxyStatusTraffic(st.upRateBps, st.downRateBps);
        })
        .catch(() => {});
    };

    const unsubStatus = ProxyApi.subscribeStatus
      ? ProxyApi.subscribeStatus((next) => {
          if (!active) return;
          receivedLiveProxyStatusRef.current = true;
          recordProxyStatusTraffic(next.upRateBps, next.downRateBps);
          if (typeof document !== 'undefined' && document.hidden) {
            pendingStatus = next;
            pausedWhileHidden = true;
            return;
          }
          setProxyStatus(next);
        })
      : undefined;

    const unsubTraffic = ProxyApi.subscribeTraffic
      ? ProxyApi.subscribeTraffic((sample) => {
          if (!active) return;
          pushProxyTrafficSample(sample.upRateBps, sample.downRateBps, sample.timestampMs);
          if (typeof document !== 'undefined' && document.hidden) {
            pendingTraffic = sample;
            pausedWhileHidden = true;
            return;
          }
          applyTrafficToStatus(sample);
        })
      : undefined;

    const handleVisibilityChange = () => {
      if (!active || typeof document === 'undefined' || document.hidden) return;
      if (pendingStatus) {
        const flushed = pendingStatus;
        pendingStatus = null;
        setProxyStatus(flushed);
      }
      if (pendingTraffic) {
        const flushedTraffic = pendingTraffic;
        pendingTraffic = null;
        applyTrafficToStatus(flushedTraffic);
      }
      if (pausedWhileHidden) {
        pausedWhileHidden = false;
      }
      syncStatus();
    };

    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibilityChange);
    }

    return () => {
      active = false;
      unsubStatus?.();
      unsubTraffic?.();
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibilityChange);
      }
    };
  }, []);

  // Defer UpdaterApi.listSnapshots() until Settings -> General is actually visited
  const snapshotsLoadedRef = useRef(false);
  useEffect(() => {
    if (activeRoute !== 'settings' || settingsTab !== 'general') return;
    if (snapshotsLoadedRef.current) return;
    snapshotsLoadedRef.current = true;
    let active = true;
    void UpdaterApi.listSnapshots()
      .then((snapList) => {
        if (active) setSnapshots(snapList);
      })
      .catch(() => {
        snapshotsLoadedRef.current = false;
      });
    return () => {
      active = false;
    };
  }, [activeRoute, settingsTab]);

  useEffect(() => {
    let active = true;
    const isStandalone = detectRuntimeMode() === 'standalone';
    // Keep standalone mode calling getAllTelemetry/getHubStatus so existing standalone test spies stay green.
    if (isStandalone) {
      void (async () => {
        try {
          const [teleFrames, hubSt] = await Promise.all([
            ProbeApi.getAllTelemetry().catch(() => []),
            ProbeApi.getHubStatus().catch(() => null),
          ]);
          if (!active) return;
          if (Array.isArray(teleFrames) && teleFrames.length > 0) {
            setInitialTelemetry(teleFrames);
          }
          if (hubSt) {
            setProbeHubStatus(hubSt, true);
          }
        } catch {
          // ignore probe bootstrap failure
        }
      })();
    }

    // Single lean cold-boot IPC call: ShellService.GetBootstrapState carries settings, locales,
    // vault metadata, recent logs, unread cron count, SQLite-backed cron schedules, updater status,
    // setup inbox, proxy status, and monitor snapshot without scanning flow YAML or marshaling Catalog.
    void (async () => {
      try {
        const bootstrap = await ShellApi.getBootstrapState();
        if (!active || !bootstrap) return;
        const s = bootstrap.settings;
        if (s) {
          if (!userCommittedSettingsRef.current) {
            savedSettingsRef.current = s;
            setSavedSettings(s);
            if (!userDirtyPreviewRef.current) {
              settingsRef.current = s;
              dirtyPreviewRef.current = false;
              setSettings(s);
              setDirtyPreview(false);
            }
          }
          if (!userToggledRailRef.current) {
            railExpandedRef.current = s.ui.railExpanded;
            setRailExpanded(s.ui.railExpanded);
          }
          if (!userToggledLogRef.current) {
            logExpandedRef.current = s.ui.logBarExpanded;
            setLogExpanded(s.ui.logBarExpanded);
          }
        }
        if (Array.isArray(bootstrap.locales)) {
          setLocales(bootstrap.locales);
        }
        if (Array.isArray(bootstrap.credentials)) {
          setCredentials(bootstrap.credentials);
        }
        if (Array.isArray(bootstrap.recentLogs)) {
          setInitialLogs(bootstrap.recentLogs);
        }
        if (typeof bootstrap.unreadCronCount === 'number') {
          setUnreadCronCount(bootstrap.unreadCronCount);
        }
        if (Array.isArray(bootstrap.cronSessions)) {
          setCronSessions(bootstrap.cronSessions);
        }
        if (bootstrap.updaterStatus) {
          setUpdaterStatus(bootstrap.updaterStatus);
        }
        if (bootstrap.setupInbox) {
          setSetupInbox(bootstrap.setupInbox);
        } else {
          void refreshSetupInbox(false);
        }
        if (bootstrap.proxyStatus) {
          if (!receivedLiveProxyStatusRef.current) {
            setProxyStatus(bootstrap.proxyStatus);
            recordProxyStatusTraffic(
              bootstrap.proxyStatus.upRateBps,
              bootstrap.proxyStatus.downRateBps,
            );
          }
        } else if (!receivedLiveProxyStatusRef.current) {
          void ProxyApi.getStatus()
            .then((st) => {
              if (!active || receivedLiveProxyStatusRef.current) return;
              setProxyStatus(st);
              recordProxyStatusTraffic(st.upRateBps, st.downRateBps);
            })
            .catch(() => {});
        }
        if (!isStandalone) {
          if (bootstrap.monitorSnapshot) {
            applyMonitorSnapshot(bootstrap.monitorSnapshot);
          } else {
            void ProbeApi.getMonitorSnapshot()
              .then((snap) => {
                if (active && snap) {
                  applyMonitorSnapshot(snap);
                }
              })
              .catch(() => {});
          }
        }
        if (bootstrap.needsDataDirConfirm || bootstrap.needsConfirm) {
          setDataDirDraft(bootstrap.recommendedDataDir || bootstrap.dataDir || '');
          setDataDirConfirmOpen(true);
        }
      } catch {
        // fallback defaults already hydrated
      }
    })();

    let pendingLogs: LogEntry[] = [];
    let logsRafId: number | null = null;
    const flushPendingLogs = () => {
      logsRafId = null;
      if (!active || pendingLogs.length === 0) return;
      const batch = pendingLogs;
      pendingLogs = [];
      pushLogEntries(batch);
    };

    let pendingTelemetryEvents: ProbeTelemetryEvent[] = [];
    let telemetryRafId: number | null = null;
    const flushPendingTelemetry = () => {
      telemetryRafId = null;
      if (!active || pendingTelemetryEvents.length === 0) return;
      const batch = pendingTelemetryEvents;
      pendingTelemetryEvents = [];
      applyTelemetryEventsBatch(batch);
    };

    // Coalesce bursty vps:updated / probe:updated / ssh:state events into 1 host refresh per 150ms
    let hostsRefreshTimer: number | null = null;
    const scheduleHostsRefresh = () => {
      if (hostsRefreshTimer !== null) return;
      hostsRefreshTimer = window.setTimeout(() => {
        hostsRefreshTimer = null;
        if (active) {
          setHostsRefreshTick((v) => v + 1);
        }
      }, 150);
    };

    const APP_SUBSCRIBED_EVENTS = [
      'logs:entry',
      'probe:telemetry',
      'sse:reconnected',
      'settings:updated',
      'settings:preview',
      'agent:ui_nav',
      'settings:hitl_required',
      'vault:updated',
      'setup:updated',
      'connector:updated',
      'i18n:updated',
      'ssh:data',
      'ssh:state',
      'vps:updated',
      'probe:updated',
      'agent:session',
      'flow:updated',
      'updater:event',
      'shell:quit_blocked',
      'proxy:tun_privilege_required',
    ] as const;

    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if (ev === 'logs:entry' && data) {
          pendingLogs.push(data as LogEntry);
          if (pendingLogs.length > 200) {
            pendingLogs = pendingLogs.slice(-200);
          }
          const isHidden = typeof document !== 'undefined' && document.hidden;
          if (isHidden || typeof requestAnimationFrame !== 'function') {
            if (logsRafId !== null && typeof cancelAnimationFrame === 'function') {
              cancelAnimationFrame(logsRafId);
            }
            flushPendingLogs();
          } else if (logsRafId === null) {
            logsRafId = requestAnimationFrame(flushPendingLogs);
          }
        } else if (ev === 'probe:telemetry' && data && typeof data === 'object') {
          const parsed = normalizeProbeTelemetryEvent(data as ProbeTelemetryEvent);
          pendingTelemetryEvents.push(parsed);
          if (pendingTelemetryEvents.length > 256) {
            pendingTelemetryEvents = pendingTelemetryEvents.slice(-256);
          }
          const isHidden = typeof document !== 'undefined' && document.hidden;
          if (isHidden || typeof requestAnimationFrame !== 'function') {
            if (telemetryRafId !== null && typeof cancelAnimationFrame === 'function') {
              cancelAnimationFrame(telemetryRafId);
            }
            flushPendingTelemetry();
          } else if (telemetryRafId === null) {
            telemetryRafId = requestAnimationFrame(flushPendingTelemetry);
          }
        } else if (ev === 'sse:reconnected') {
          void ProbeApi.getMonitorSnapshot()
            .then((snap) => {
              if (active && snap) {
                applyMonitorSnapshot(snap);
              }
            })
            .catch(() => {});
        } else if (ev === 'settings:updated' && data) {
          if (inFlightSettingsOpsRef.current > 0) {
            return;
          }
          const next = data as Settings;
          const appearanceUnchanged =
            JSON.stringify(next.appearance) === JSON.stringify(savedSettingsRef.current.appearance);
          if (dirtyPreviewRef.current && appearanceUnchanged) {
            savedSettingsRef.current = next;
            setSavedSettings(next);
            const mergedPreview: Settings = {
              ...next,
              appearance: settingsRef.current.appearance,
            };
            settingsRef.current = mergedPreview;
            setSettings(mergedPreview);
          } else {
            userCommittedSettingsRef.current = true;
            userDirtyPreviewRef.current = false;
            applyCommittedSettings(next);
          }
          setHitlError('');
          setPendingHitlCard(null);
          void refreshSetupInbox(false);
        } else if (ev === 'setup:updated' || ev === 'connector:updated') {
          void refreshSetupInbox(false);
        } else if (ev === 'settings:preview' && data && typeof data === 'object') {
          const next = data as Settings;
          userDirtyPreviewRef.current = true;
          settingsRef.current = next;
          dirtyPreviewRef.current = true;
          setSettings(next);
          setDirtyPreview(true);
        } else if (ev === 'agent:ui_nav' && data && typeof data === 'object') {
          applyUiNavDirective(
            data as {
              route?: string;
              hostId?: string;
              tab?: string;
              workflowId?: string;
              flowSlug?: string;
              nodeId?: string;
              stepId?: string;
            },
          );
        } else if (ev === 'proxy:tun_privilege_required') {
          const payload =
            data && typeof data === 'object' ? (data as { startProxy?: boolean }) : null;
          setProxyView('overview');
          setProxyViewNonce((v) => v + 1);
          setActiveRoute('proxy');
          setProxyTunPrompt((prev) => ({
            nonce: prev.nonce + 1,
            startProxy: Boolean(payload?.startProxy),
          }));
        } else if (ev === 'settings:hitl_required' && data) {
          const incoming = data as HITLApprovalCard;
          const incomingTokenValid = Boolean(incoming.token && incoming.token !== '[REDACTED_SECRET]');
          const cur = pendingHitlCardRef.current;
          if (!incomingTokenValid && cur?.token && cur.token !== '[REDACTED_SECRET]') {
            return;
          }
          setHitlError('');
          setPendingHitlCard(incoming);
        } else if (ev === 'vault:updated') {
          void refreshVault();
          void refreshSetupInbox(false);
        } else if (ev === 'i18n:updated' && Array.isArray(data)) {
          setLocales(data as LocaleInfo[]);
        } else if (ev === 'ssh:data' && data) {
          handleSshDataFromWsOrEvent(data as SshStreamChunk, false);
        } else if (ev === 'ssh:state' && data) {
          handleSshDataFromWsOrEvent(data as SshStreamChunk, false);
          void SshApi.listActiveSessions().then(setActiveSessions).catch(() => {});
          scheduleHostsRefresh();
        } else if (ev === 'vps:updated') {
          scheduleHostsRefresh();
          void refreshSetupInbox(false);
        } else if (ev === 'probe:updated') {
          const payload = data && typeof data === 'object' ? (data as Record<string, unknown>) : null;
          const stageRaw = typeof payload?.probeStage === 'string' ? payload.probeStage : '';
          const hostId = typeof payload?.hostId === 'string' ? payload.hostId : '';
          if (
            hostId &&
            (stageRaw === 'started' ||
              stageRaw === 'direct_and_facts' ||
              stageRaw === 'ip_quality' ||
              stageRaw === 'done')
          ) {
            setHostProbeStage(hostId, {
              stage: stageRaw as HostProbeStage,
              probing: Boolean(payload?.probing),
              probeSeq: typeof payload?.probeSeq === 'number' ? payload.probeSeq : 0,
              updatedAt: Date.now(),
            });
          }
          if (stageRaw !== 'started') {
            scheduleHostsRefresh();
          }
        } else if (ev === 'agent:session') {
          void loadAgentApi()
            .then((agentApi) => agentApi.unreadCronCount())
            .then(setUnreadCronCount)
            .catch(() => {});
        } else if (ev === 'flow:updated') {
          void refreshCronSessions();
        } else if (ev === 'updater:event' && data && typeof data === 'object') {
          const nextUpd = data as UpdaterStatus;
          setUpdaterStatus(nextUpd);
          if (nextUpd.guardStatus && nextUpd.state === 'waiting_guard') {
            setGuardStatus(nextUpd.guardStatus);
          }
          if (nextUpd.state === 'applied') {
            setGuardModalOpen(false);
            setGuardError('');
            void UpdaterApi.listSnapshots().then(setSnapshots).catch(() => {});
          }
        } else if (ev === 'shell:quit_blocked' && data && typeof data === 'object') {
          setGuardStatus(data as QuitGuardStatus);
          setGuardError('');
          setGuardModalOpen(true);
        }
      },
      { events: APP_SUBSCRIBED_EVENTS },
    );

    return () => {
      active = false;
      if (logsRafId !== null && typeof cancelAnimationFrame === 'function') {
        cancelAnimationFrame(logsRafId);
        logsRafId = null;
      }
      if (telemetryRafId !== null && typeof cancelAnimationFrame === 'function') {
        cancelAnimationFrame(telemetryRafId);
        telemetryRafId = null;
      }
      if (hostsRefreshTimer !== null) {
        window.clearTimeout(hostsRefreshTimer);
        hostsRefreshTimer = null;
      }
      pendingLogs = [];
      pendingTelemetryEvents = [];
      unsub();
    };
  }, [refreshVault, refreshCronSessions, refreshSetupInbox, applyCommittedSettings, applyUiNavDirective]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const mod = e.ctrlKey || e.metaKey;
      if (!mod) return;
      const key = e.key.toLowerCase();
      if (key === 'k') {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      } else if (key === 'j') {
        e.preventDefault();
        handleToggleAgentDrawer();
      } else if (key === ',') {
        e.preventDefault();
        setActiveRoute('settings');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [handleToggleAgentDrawer]);

  useEffect(() => {
    if (!quitWaiting) return;
    let active = true;
    const poll = async () => {
      try {
        const guard = await ShellApi.canQuit();
        if (!active) return;
        setGuardStatus(guard);
        if (guard.allowed) {
          setQuitWaiting(false);
          setGuardModalOpen(false);
          setGuardError('');
          // Same reasoning as handleRequestClose: quit the app, not just the
          // window, or the process lingers headless behind the tray.
          await ShellApi.quitApp();
        }
      } catch (e) {
        if (!active) return;
        setGuardError(e instanceof Error ? e.message : String(e));
        setQuitWaiting(false);
      }
    };
    const timer = window.setInterval(() => {
      void poll();
    }, 450);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [quitWaiting]);

  const handleToggleTheme = useCallback(() => {
    userCommittedSettingsRef.current = true;
    userDirtyPreviewRef.current = false;
    return enqueueSettingsMutation(async () => {
      const next = await ShellApi.toggleThemeMode();
      applyCommittedSettings(next);
    });
  }, [applyCommittedSettings, enqueueSettingsMutation]);

  const handleSetLocale = useCallback(
    (nextLoc: string) => {
      userCommittedSettingsRef.current = true;
      userDirtyPreviewRef.current = false;
      return enqueueSettingsMutation(async () => {
        const next = await I18nApi.setLocale(nextLoc);
        applyCommittedSettings(next);
      });
    },
    [applyCommittedSettings, enqueueSettingsMutation],
  );

  const handleToggleRail = useCallback(() => {
    const nextExp = !railExpandedRef.current;
    railExpandedRef.current = nextExp;
    userToggledRailRef.current = true;
    userCommittedSettingsRef.current = true;
    setRailExpanded(nextExp);
    return enqueueSettingsMutation(async () => {
      try {
        const next = await ShellApi.setRailExpanded(nextExp);
        applyCommittedSettings(next);
      } catch {
        // keep local UI state
      }
    });
  }, [applyCommittedSettings, enqueueSettingsMutation]);

  const handleToggleLogBar = useCallback(() => {
    const nextExp = !logExpandedRef.current;
    logExpandedRef.current = nextExp;
    userToggledLogRef.current = true;
    userCommittedSettingsRef.current = true;
    setLogExpanded(nextExp);
    return enqueueSettingsMutation(async () => {
      try {
        const out = await SettingsApi.patch({
          caller: 'user',
          ops: [{ path: 'ui.logBarExpanded', value: nextExp }],
        });
        if (out.applied && out.settings) {
          applyCommittedSettings(out.settings);
        }
      } catch {
        // keep local UI state
      }
    });
  }, [applyCommittedSettings, enqueueSettingsMutation]);

  const handleCheckUpdates = useCallback(async () => {
    setUpdaterBusy(true);
    setUpdaterError('');
    try {
      const next = await UpdaterApi.checkNow();
      setUpdaterStatus(next);
    } catch (e) {
      const latest = await UpdaterApi.getStatus().catch(() => null);
      if (latest) {
        setUpdaterStatus(latest);
      } else {
        setUpdaterError(e instanceof Error ? e.message : String(e));
      }
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleDownloadUpdate = useCallback(async () => {
    setUpdaterBusy(true);
    setUpdaterError('');
    try {
      const next = await UpdaterApi.startDownload();
      setUpdaterStatus(next);
    } catch (e) {
      const latest = await UpdaterApi.getStatus().catch(() => null);
      if (latest) {
        setUpdaterStatus(latest);
      } else {
        setUpdaterError(e instanceof Error ? e.message : String(e));
      }
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleCancelDownload = useCallback(async () => {
    setUpdaterError('');
    try {
      const next = await UpdaterApi.cancelDownload();
      setUpdaterStatus(next);
    } catch (e) {
      setUpdaterError(e instanceof Error ? e.message : String(e));
    }
  }, []);

  const handleSkipVersion = useCallback(async (version?: string) => {
    setUpdaterBusy(true);
    setUpdaterError('');
    try {
      await enqueueSettingsMutation(async () => {
        const next = await UpdaterApi.skipVersion(version);
        setUpdaterStatus(next);
        const freshSettings = await SettingsApi.get();
        userCommittedSettingsRef.current = true;
        userDirtyPreviewRef.current = false;
        applyCommittedSettings(freshSettings);
      });
    } catch (e) {
      setUpdaterError(e instanceof Error ? e.message : String(e));
    } finally {
      setUpdaterBusy(false);
    }
  }, [applyCommittedSettings, enqueueSettingsMutation]);

  const handleToggleInstallOnQuit = useCallback(async (enabled: boolean) => {
    setUpdaterBusy(true);
    setUpdaterError('');
    try {
      await enqueueSettingsMutation(async () => {
        const next = await UpdaterApi.setInstallOnQuit(enabled);
        setUpdaterStatus(next);
        const freshSettings = await SettingsApi.get();
        userCommittedSettingsRef.current = true;
        userDirtyPreviewRef.current = false;
        applyCommittedSettings(freshSettings);
      });
    } catch (e) {
      setUpdaterError(e instanceof Error ? e.message : String(e));
    } finally {
      setUpdaterBusy(false);
    }
  }, [applyCommittedSettings, enqueueSettingsMutation]);

  const handleRestartAndUpdate = useCallback(async () => {
    setUpdaterBusy(true);
    setGuardError('');
    setUpdaterError('');
    try {
      const guard = await UpdaterApi.checkRestartGuard();
      if (!guard.allowed) {
        setGuardStatus(guard);
        setGuardModalOpen(true);
        return;
      }
      const next = await UpdaterApi.prepareInstall('');
      setUpdaterStatus(next);
      const snaps = await UpdaterApi.listSnapshots().catch(() => []);
      setSnapshots(snaps);
    } catch (e) {
      const typedErr = e as Error & { code?: string; details?: UpdaterStatus };
      if (typedErr.code === 'guard_blocked' && typedErr.details?.guardStatus) {
        setUpdaterStatus(typedErr.details);
        setGuardStatus(typedErr.details.guardStatus);
        setGuardModalOpen(true);
        return;
      }
      const guard = await UpdaterApi.checkRestartGuard().catch(() => null);
      if (guard && !guard.allowed) {
        setGuardStatus(guard);
        setGuardModalOpen(true);
      } else {
        setUpdaterError(e instanceof Error ? e.message : String(e));
      }
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleGuardChoice = useCallback(async (choice: Exclude<GuardChoice, ''>) => {
    setUpdaterBusy(true);
    setGuardError('');
    try {
      if (updaterStatus.verified && updaterStatus.stagedPath) {
        if (choice === 'install_on_quit') {
          await enqueueSettingsMutation(async () => {
            try {
              const next = await UpdaterApi.prepareInstall(choice);
              setUpdaterStatus(next);
              setGuardModalOpen(false);
              const freshSettings = await SettingsApi.get();
              userCommittedSettingsRef.current = true;
              userDirtyPreviewRef.current = false;
              applyCommittedSettings(freshSettings);
            } catch (e) {
              setGuardError(e instanceof Error ? e.message : String(e));
            }
          });
        } else {
          const next = await UpdaterApi.prepareInstall(choice);
          setUpdaterStatus(next);
          if (choice === 'force_snapshot_restart') {
            setGuardModalOpen(false);
            const snaps = await UpdaterApi.listSnapshots().catch(() => []);
            setSnapshots(snaps);
          }
        }
      } else {
        // Window quit blocked when no staged update exists
        if (choice === 'wait_completion') {
          setQuitWaiting(true);
        } else if (choice === 'install_on_quit') {
          setQuitWaiting(false);
          setGuardModalOpen(false);
        } else if (choice === 'force_snapshot_restart') {
          setQuitWaiting(false);
          await UpdaterApi.createSnapshot('force_quit');
          setGuardModalOpen(false);
          // Quit the entire app so the staged update can hand over; a bare
          // window close would leave the process alive and never apply.
          await ShellApi.quitApp();
        }
      }
    } catch (e) {
      setGuardError(e instanceof Error ? e.message : String(e));
    } finally {
      setUpdaterBusy(false);
    }
  }, [updaterStatus.verified, updaterStatus.stagedPath, applyCommittedSettings, enqueueSettingsMutation]);

  const handleCancelWait = useCallback(async () => {
    setQuitWaiting(false);
    try {
      if (updaterStatus.state === 'waiting_guard' || updaterStatus.pendingChoice === 'wait_completion') {
        const next = await UpdaterApi.cancelWait();
        setUpdaterStatus(next);
      }
    } catch {
      // Ensure modal still closes cleanly even if cancelWait rejects in HTTP RPC mode
    } finally {
      setGuardModalOpen(false);
    }
  }, [updaterStatus.state, updaterStatus.pendingChoice]);

  const handleCreateSnapshot = useCallback(async () => {
    setUpdaterBusy(true);
    setUpdaterError('');
    try {
      await UpdaterApi.createSnapshot('manual');
      const list = await UpdaterApi.listSnapshots();
      setSnapshots(list);
    } catch (e) {
      setUpdaterError(e instanceof Error ? e.message : String(e));
    } finally {
      setUpdaterBusy(false);
    }
  }, []);

  const handleRollbackSnapshot = useCallback(async (snapshotId: string) => {
    setUpdaterBusy(true);
    setUpdaterError('');
    try {
      await enqueueSettingsMutation(async () => {
        await UpdaterApi.rollbackSnapshot(snapshotId);
        const [freshSettings, creds] = await Promise.all([
          SettingsApi.get(),
          VaultApi.list().catch(() => []),
        ]);
        userCommittedSettingsRef.current = true;
        userDirtyPreviewRef.current = false;
        applyCommittedSettings(freshSettings);
        setCredentials(creds);
        setHostsRefreshTick((v) => v + 1);
      });
    } catch (e) {
      setUpdaterError(e instanceof Error ? e.message : String(e));
    } finally {
      setUpdaterBusy(false);
    }
  }, [applyCommittedSettings, enqueueSettingsMutation]);

  const handleMinimizeToTray = useCallback(async () => {
    setQuitWaiting(false);
    setGuardError('');
    try {
      await ShellApi.minimizeToTray();
      setGuardModalOpen(false);
    } catch (e) {
      setGuardError(e instanceof Error ? e.message : String(e));
    }
  }, []);

  const handleRequestClose = useCallback(async () => {
    try {
      if (settingsRef.current.ui.closeToTray) {
        await ShellApi.minimizeToTray();
        return;
      }
      // Route the close button through QuitApp (which runs the active-task
      // guard server-side and emits shell:quit_blocked when blocked) instead of
      // rt.Window.Close(): the window manager sets DisableQuitOnLastWindowClosed
      // =true for the tray popover, so closing only the window would leave a
      // headless process running — which reads to the user as "the close button
      // does nothing".
      await ShellApi.quitApp();
    } catch (e) {
      // Do NOT swallow: a silent failure here is indistinguishable from a frozen
      // window, which is exactly how the "clicking close does nothing" symptom
      // presents. Surface it through the shell error banner instead.
      setShellError(e instanceof Error ? e.message : String(e));
    }
  }, []);

  const handlePaletteAction = (action: string) => {
    if (action === 'route:hosts') setActiveRoute('hosts');
    else if (action === 'route:agent') {
      setAgentOpen(false);
      setActiveRoute('agent');
    } else if (action === 'route:monitor') setActiveRoute('monitor');
    else if (action === 'action:add-host') {
      setActiveRoute('hosts');
      setAddHostTick((v) => v + 1);
    } else if (action.startsWith('host:')) {
      const [, hid, tab] = action.split(':');
      if (hid) setSelectedHostId(hid);
      if (tab === 'overview' || tab === 'ssh' || tab === 'sftp' || tab === 'logs') {
        setHostTab(tab);
      }
      setActiveRoute('hosts');
    } else if (action === 'route:workflows') setActiveRoute('workflows');
    else if (action === 'route:subscriptions') setActiveRoute('subscriptions');
    else if (action === 'route:speedtest' || action === 'route:routetrace')
      setActiveRoute('speedtest');
    else if (action === 'route:proxy') setActiveRoute('proxy');
    else if (action.startsWith('flow:template:') || action.startsWith('workflow:template:')) {
      const rawTpl = action.startsWith('flow:template:')
        ? action.slice('flow:template:'.length)
        : action.slice('workflow:template:'.length);
      const templateId = normalizePaletteTemplateId(rawTpl);
      setFlowSeed({ nonce: nextFlowSeedNonce(), templateId });
      setActiveRoute('workflows');
    } else if (action.startsWith('flow:open:') || action.startsWith('workflow:open:')) {
      const slug = action.startsWith('flow:open:')
        ? action.slice('flow:open:'.length)
        : action.slice('workflow:open:'.length);
      setFlowSeed({ nonce: nextFlowSeedNonce(), slug });
      setActiveRoute('workflows');
    } else if (action === 'workflow:generate' || action === 'flow:generate') {
      setActiveRoute('workflows');
      setAgentSeed({
        nonce: nextAgentSeedNonce(),
        hostIds: Array.from(checkedHostIds),
        contextRefs: [],
        prompt: translate(effectiveLocale, 'core.palette.workflowGeneratePrompt'),
      });
      setAgentOpen(true);
    } else if (action.startsWith('settings:')) {
      setActiveRoute('settings');
      setSettingsTab(action.split(':')[1] as SettingsTabId);
    } else if (action.startsWith('locale:set:')) {
      const nextLoc = action.slice('locale:set:'.length);
      if (nextLoc) {
        void handleSetLocale(nextLoc);
      }
    } else if (action === 'action:toggle-theme') {
      void handleToggleTheme();
    } else if (action === 'action:check-updates') {
      void handleCheckUpdates();
    } else if (action === 'action:toggle-agent') {
      handleToggleAgentDrawer();
    } else if (action === 'action:toggle-logs') {
      void handleToggleLogBar();
    }
  };

  const navActiveSessions = useMemo<ActiveSessionItem[]>(
    () => [
      ...activeSessions.map((s) => ({
        sessionId: s.sessionId,
        hostId: s.hostId,
        hostName: s.hostName,
        kind: s.kind,
      })),
      ...cronSessions.map((c) => ({
        sessionId: `cron-${c.slug}-${c.scheduleId}`,
        hostId: c.slug,
        hostName: c.name,
        kind: 'CRON',
      })),
    ],
    [activeSessions, cronSessions],
  );

  const handleNavSelectSession = useCallback(
    (sess: ActiveSessionItem) => {
      if (sess.kind === 'CRON' || sess.kind === 'WORKFLOW') {
        setFlowSeed({ nonce: nextFlowSeedNonce(), slug: sess.hostId });
        setActiveRoute('workflows');
        return;
      }
      setActiveRoute('hosts');
      setSelectedHostId(sess.hostId);
      setHostTab(sess.kind === 'SFTP' ? 'sftp' : 'ssh');
    },
    [nextFlowSeedNonce],
  );

  const handleOpenPalette = useCallback(() => {
    setPaletteOpen(true);
  }, []);

  const handleRefreshVaultClick = useCallback(() => {
    void refreshVault();
  }, [refreshVault]);

  const handleOpenVaultSettings = useCallback(() => {
    setActiveRoute('settings');
    setSettingsTab('vault');
  }, []);

  const handleHostRunWorkflow = useCallback(
    (hostIds: string[]) => {
      setFlowSeed({
        nonce: nextFlowSeedNonce(),
        hostIds,
      });
      setActiveRoute('workflows');
    },
    [nextFlowSeedNonce],
  );

  const handleHostOpenWorkflowRun = useCallback(
    (slug: string, runId: string, hostId: string) => {
      setFlowSeed({
        nonce: nextFlowSeedNonce(),
        slug,
        runId,
        hostIds: hostId ? [hostId] : undefined,
      });
      setActiveRoute('workflows');
    },
    [nextFlowSeedNonce],
  );

  const handleConfirmFirstLaunchDataDir = useCallback(
    async (e?: React.FormEvent) => {
      e?.preventDefault();
      if (dataDirConfirming) return;
      setDataDirConfirmError('');
      setDataDirConfirming(true);
      try {
        await SettingsApi.confirmDataDir(dataDirDraft.trim());
        setDataDirConfirmOpen(false);
      } catch (err) {
        setDataDirConfirmError(err instanceof Error ? err.message : String(err));
      } finally {
        setDataDirConfirming(false);
      }
    },
    [dataDirConfirming, dataDirDraft],
  );

  const handleHostAskAgent = useCallback(
    ({
      hostIds,
      prompt,
      startNewChat,
      suppressSeedCard,
    }: {
      hostIds: string[];
      prompt: string;
      startNewChat?: boolean;
      suppressSeedCard?: boolean;
    }) => {
      setAgentSeed({
        nonce: nextAgentSeedNonce(),
        hostIds,
        contextRefs: [],
        prompt,
        startNewChat,
        suppressSeedCard,
      });
      if (activeRouteRef.current !== 'agent') {
        setAgentOpen(true);
      }
    },
    [nextAgentSeedNonce],
  );

  const handleLogBarAskAgent = useCallback(
    (summary: string) => {
      const nonce = nextAgentSeedNonce();
      setAgentSeed({
        nonce,
        hostIds: [],
        contextRefs: [
          {
            type: 'logs',
            id: `logs-${nonce}`,
            label: 'live-logs',
            excerpt: summary,
          },
        ],
        prompt: `Diagnose log entry:\n${summary}`,
      });
      if (activeRouteRef.current !== 'agent') {
        setAgentOpen(true);
      }
    },
    [nextAgentSeedNonce],
  );

  const handleToggleRailSync = useCallback(() => {
    void handleToggleRail();
  }, [handleToggleRail]);

  const handleToggleThemeSync = useCallback(() => {
    void handleToggleTheme();
  }, [handleToggleTheme]);

  const handleSelectLocaleSync = useCallback(
    (code: string) => {
      void handleSetLocale(code);
    },
    [handleSetLocale],
  );

  const handleRequestCloseSync = useCallback(() => {
    void handleRequestClose();
  }, [handleRequestClose]);

  const handleToggleLogBarSync = useCallback(() => {
    void handleToggleLogBar();
  }, [handleToggleLogBar]);

  const breadcrumb =
    activeRoute === 'hosts'
      ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.hosts')}`
      : activeRoute === 'agent'
        ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.agentWorkspace')}`
        : activeRoute === 'monitor'
          ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.monitor')}`
          : activeRoute === 'workflows'
            ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.workflows')}`
            : activeRoute === 'subscriptions'
              ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.subscriptions')}`
              : activeRoute === 'speedtest'
                ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.speedtest')}`
                : activeRoute === 'proxy'
                  ? `RouteHelm / ${translate(effectiveLocale, 'core.shell.nav.proxy')}`
                  : `RouteHelm / ${translate(effectiveLocale, 'core.settings.title')} / ${translate(effectiveLocale, `core.settings.tab.${settingsTab}`)}`;

  return (
    <TooltipProvider>
      <SetupConfigActionsContext.Provider value={setupConfigActions}>
      <AgentSessionStoreProvider>
      <div className="rh-app" data-testid="rh-app">
        <TitlebarWithAgentStatus
          breadcrumb={breadcrumb}
          setupInboxSlot={
            <SetupInboxBar
              status={setupInbox}
              locale={effectiveLocale}
              refreshing={setupInboxRefreshing}
              onRefreshHealth={handleRefreshSetupHealth}
              onOpenSettingsAi={handleOpenAgentSettings}
              onOpenConfigDrawer={handleOpenSetupSession}
              onClearConnectorKey={handleClearSetupConnectorKey}
            />
          }
          effectiveMode={effectiveMode}
          locale={effectiveLocale}
          locales={locales}
          railExpanded={railExpanded}
          agentOpen={activeRoute !== 'agent' && agentOpen}
          isAgentWorkspace={activeRoute === 'agent'}
          agentUnreadCount={unreadCronCount}
          onToggleRail={handleToggleRailSync}
          onToggleTheme={handleToggleThemeSync}
          onSelectLocale={handleSelectLocaleSync}
          onOpenProxy={handleOpenProxy}
          onToggleAgentDrawer={handleToggleAgentDrawer}
          onPrefetchAgent={prefetchAgentDrawer}
          onRequestClose={handleRequestCloseSync}
        />

        <div className="rh-shell-body">
          <NavRailWithMonitorAlert
            expanded={railExpanded}
            activeRoute={activeRoute}
            agentDrawerOpen={activeRoute !== 'agent' && agentOpen}
            locale={effectiveLocale}
            hasAgentUnread={unreadCronCount > 0}
            hasUpdateNotice={Boolean(updaterStatus.updateAvailable && !updaterStatus.skipped)}
            activeSessions={navActiveSessions}
            onSelectRoute={setActiveRoute}
            onSelectSession={handleNavSelectSession}
            onOpenPalette={handleOpenPalette}
            onToggleAgentDrawer={handleToggleAgentDrawer}
            onPrefetchRoute={prefetchRouteWorkspace}
            onPrefetchAgent={prefetchAgentDrawer}
          />

          <div className="rh-main-col">
            {hitlError && !pendingHitlCard && (
              <div className="px-3 pt-2">
                <Alert variant="danger" data-testid="app-hitl-error">
                  <span>{hitlError}</span>
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={translate(effectiveLocale, 'core.agent.drawer.close')}
                    data-testid="app-hitl-error-dismiss"
                    onClick={() => setHitlError('')}
                  >
                    <XIcon className="h-3.5 w-3.5" />
                  </Button>
                </Alert>
              </div>
            )}
            {updaterError && !(activeRoute === 'settings' && settingsTab === 'general') && (
              <div className="px-3 pt-2">
                <Alert variant="danger" data-testid="app-updater-error">
                  <span>{updaterError}</span>
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={translate(effectiveLocale, 'core.agent.drawer.close')}
                    data-testid="app-updater-error-dismiss"
                    onClick={() => setUpdaterError('')}
                  >
                    <XIcon className="h-3.5 w-3.5" />
                  </Button>
                </Alert>
              </div>
            )}
            {shellError && (
              <div className="px-3 pt-2">
                <Alert variant="danger" data-testid="app-shell-error">
                  <span>{shellError}</span>
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={translate(effectiveLocale, 'core.agent.drawer.close')}
                    data-testid="app-shell-error-dismiss"
                    onClick={() => setShellError('')}
                  >
                    <XIcon className="h-3.5 w-3.5" />
                  </Button>
                </Alert>
              </div>
            )}
            <div className="rh-workspace">
              {activeRoute === 'hosts' && (
                <HostWorkbench
                  locale={effectiveLocale}
                  effectiveMode={effectiveMode}
                  settings={settings}
                  credentials={credentials}
                  selectedHostId={selectedHostId}
                  checkedHostIds={checkedHostIds}
                  activeTab={hostTab}
                  addModalRequestTick={addHostTick}
                  refreshTick={hostsRefreshTick}
                  onSelectHost={setSelectedHostId}
                  onCheckedHostIdsChange={setCheckedHostIds}
                  onChangeTab={setHostTab}
                  onHostsLoaded={handleHostsLoaded}
                  onActiveSessionsChange={setActiveSessions}
                  onRefreshVault={handleRefreshVaultClick}
                  onOpenVaultSettings={handleOpenVaultSettings}
                  onOpenProbeHubSettings={handleOpenProbeHubSettings}
                  onSaveTerminalSnippets={handleSaveTerminalSnippets}
                  onRunWorkflow={handleHostRunWorkflow}
                  onLaunchFiveStepProvision={handleLaunchFiveStepProvision}
                  onLaunchReadOnlyInspect={handleLaunchReadOnlyInspect}
                  onOpenWorkflowRun={handleHostOpenWorkflowRun}
                  onAskAgent={handleHostAskAgent}
                />
              )}
              {activeRoute === 'agent' && (
                <Suspense
                  fallback={
                    <div
                      className="flex flex-1 items-center justify-center gap-2 p-6 text-[12px] text-[var(--rh-text-muted)]"
                      data-testid="workspace-lazy-fallback"
                    >
                      <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
                      <span>{translate(effectiveLocale, 'core.shell.lazyLoading')}</span>
                    </div>
                  }
                >
                  <LazyAgentWorkspacePanel
                    settings={settings}
                    locale={effectiveLocale}
                    credentials={credentials}
                    hostsRefreshTick={hostsRefreshTick}
                    contextSeed={agentSeed}
                    sharedSessionId={sharedAgentSessionId}
                    sharedSessionSyncNonce={sharedAgentSessionSyncNonce}
                    initialDraft={sharedAgentDraftRef.current}
                    sharedContextRefs={sharedAgentContextRefs}
                    composerFocusTick={agentWorkspaceFocusTick}
                    onOpenAgentSettings={handleOpenAgentSettings}
                    onJumpToHost={handleJumpToHost}
                    onOpenSubscriptions={handleOpenSubscriptions}
                    onOpenProxy={handleOpenProxy}
                    onJumpToFlow={handleJumpToFlow}
                    onOpenFlowRun={handleOpenFlowRunFromAgent}
                    onUiNav={applyUiNavDirective}
                    onUnreadCronChange={setUnreadCronCount}
                    onSettingsHitlRequired={handleAgentSettingsHitlRequired}
                    onActiveSessionChange={setSharedAgentSessionId}
                    onDraftChange={handleAgentDraftChange}
                    onContextRefsChange={setSharedAgentContextRefs}
                    onConsumeSeed={handleConsumeAgentSeed}
                    onHostsLoaded={handleHostsLoaded}
                  />
                </Suspense>
              )}
              {activeRoute === 'monitor' && (
                <Suspense
                  fallback={
                    <div
                      className="flex flex-1 items-center justify-center gap-2 p-6 text-[12px] text-[var(--rh-text-muted)]"
                      data-testid="workspace-lazy-fallback"
                    >
                      <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
                      <span>{translate(effectiveLocale, 'core.shell.lazyLoading')}</span>
                    </div>
                  }
                >
                  <LazyMonitorDashboard
                    locale={effectiveLocale}
                    settings={settings}
                    hostsRefreshTick={hostsRefreshTick}
                    openThemeStoreNonce={monitorThemeStoreNonce}
                    onOpenHostSsh={handleMonitorOpenHostSsh}
                    onOpenHostSftp={handleMonitorOpenHostSftp}
                    onOpenHostOverview={handleMonitorOpenHostOverview}
                    onRunHostFlow={handleMonitorRunHostFlow}
                    onOpenSubscriptions={handleMonitorOpenSubscriptions}
                    onOpenProbeSettings={handleOpenProbeHubSettings}
                    onAskAgent={handleHostAskAgent}
                    onRefreshHosts={handleRefreshHosts}
                    onSaveDashboardLayout={handleSaveMonitorDashboardLayout}
                    onSaveDashboardTheme={handleSaveMonitorDashboardTheme}
                  />
                </Suspense>
              )}
              {activeRoute === 'workflows' && (
                <Suspense
                  fallback={
                    <div
                      className="flex flex-1 items-center justify-center gap-2 p-6 text-[12px] text-[var(--rh-text-muted)]"
                      data-testid="workspace-lazy-fallback"
                    >
                      <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
                      <span>{translate(effectiveLocale, 'core.shell.lazyLoading')}</span>
                    </div>
                  }
                >
                  <LazyFlowWorkspace
                    locale={effectiveLocale}
                    seed={flowSeed}
                    agentDrawerOpen={agentOpen}
                    onActiveFlowChange={setActiveFlowMeta}
                    onClearSeed={handleClearFlowSeed}
                    onAskAgent={handleFlowAskAgent}
                    onSchedulesChanged={handleCronSessionsChanged}
                    onJumpToHost={handleJumpToHost}
                    onOpenSubscriptions={handleOpenSubscriptions}
                  />
                </Suspense>
              )}
              {activeRoute === 'subscriptions' && (
                <Suspense
                  fallback={
                    <div
                      className="flex flex-1 items-center justify-center gap-2 p-6 text-[12px] text-[var(--rh-text-muted)]"
                      data-testid="workspace-lazy-fallback"
                    >
                      <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
                      <span>{translate(effectiveLocale, 'core.shell.lazyLoading')}</span>
                    </div>
                  }
                >
                  <LazySubscriptionWorkbench
                    key={`sub-${subscriptionTabNonce}`}
                    locale={effectiveLocale}
                    hosts={subscriptionHosts}
                    initialTab={subscriptionTab}
                    onJumpToHost={handleJumpToHost}
                    onAskAgentForProfile={handleSubscriptionAskAgent}
                  />
                </Suspense>
              )}
              {activeRoute === 'speedtest' && (
                <Suspense
                  fallback={
                    <div
                      className="flex flex-1 items-center justify-center gap-2 p-6 text-[12px] text-[var(--rh-text-muted)]"
                      data-testid="workspace-lazy-fallback"
                    >
                      <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
                      <span>{translate(effectiveLocale, 'core.shell.lazyLoading')}</span>
                    </div>
                  }
                >
                  <LazySpeedtestWorkbench
                    locale={effectiveLocale}
                    hosts={subscriptionHosts}
                    initialTab={speedtestTab}
                    initialNodeId={speedtestNodeId}
                    initialRouteTargetId={routeTraceTargetId}
                    initialRouteView={routeTraceView}
                    onAskAgent={({ prompt, hostIds }) => {
                      setAgentSeed({
                        nonce: nextAgentSeedNonce(),
                        hostIds: hostIds ?? [],
                        contextRefs: [],
                        prompt,
                      });
                      setAgentOpen(true);
                    }}
                  />
                </Suspense>
              )}
              {activeRoute === 'proxy' && (
                <Suspense
                  fallback={
                    <div
                      className="flex flex-1 items-center justify-center gap-2 p-6 text-[12px] text-[var(--rh-text-muted)]"
                      data-testid="workspace-lazy-fallback"
                    >
                      <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
                      <span>{translate(effectiveLocale, 'core.shell.lazyLoading')}</span>
                    </div>
                  }
                >
                  <LazyProxyWorkbench
                    locale={effectiveLocale}
                    api={ProxyApi}
                    initialView={proxyView}
                    viewNonce={proxyViewNonce}
                    tunPromptNonce={proxyTunPrompt.nonce}
                    tunPromptStartProxy={proxyTunPrompt.startProxy}
                    onOpenGlobalProxySettings={handleOpenLocalProxySettings}
                    onEditRoutingPolicy={handleEditProxyRoutingPolicy}
                    onJumpToHost={handleJumpToHost}
                    onSimulateRoute={handleProxySimulateRoute}
                    onStatusChange={setProxyStatus}
                  />
                </Suspense>
              )}
              {activeRoute === 'settings' && (
                <Suspense
                  fallback={
                    <div
                      className="flex flex-1 items-center justify-center gap-2 p-6 text-[12px] text-[var(--rh-text-muted)]"
                      data-testid="workspace-lazy-fallback"
                    >
                      <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
                      <span>{translate(effectiveLocale, 'core.shell.lazyLoading')}</span>
                    </div>
                  }
                >
                  <SettingsWorkspaceWithProbeStatus
                    settings={settings}
                    savedSettings={savedSettings}
                    dirtyPreview={dirtyPreview}
                    externalHitlCard={pendingHitlCard}
                    hitlManagedByParent={true}
                    activeTab={settingsTab}
                    effectiveLocale={effectiveLocale}
                    locales={locales}
                    credentials={credentials}
                    hosts={subscriptionHosts}
                    updaterStatus={updaterStatus}
                    snapshots={snapshots}
                    updaterBusy={updaterBusy}
                    updaterError={updaterError}
                    onClearUpdaterError={() => setUpdaterError('')}
                    onChangeTab={setSettingsTab}
                    runCommittedSettingsMutation={enqueueSettingsMutation}
                    onSettingsUpdated={(next, previewOnly) => {
                      if (previewOnly) {
                        userDirtyPreviewRef.current = true;
                        settingsRef.current = next;
                        dirtyPreviewRef.current = true;
                        setSettings(next);
                        setDirtyPreview(true);
                      } else {
                        userCommittedSettingsRef.current = true;
                        userDirtyPreviewRef.current = false;
                        applyCommittedSettings(next);
                        void refreshSetupInbox(false);
                      }
                    }}
                    onRequestHitlCard={(card, onRejectCleanup) => {
                      setHitlError('');
                      if (onRejectCleanup) {
                        hitlRejectCleanupRef.current.set(card.token, onRejectCleanup);
                      }
                      setPendingHitlCard(card);
                    }}
                    onClearExternalHitlCard={() => {
                      setHitlError('');
                      setPendingHitlCard(null);
                    }}
                    onRefreshVault={handleRefreshVaultClick}
                    onRefreshHosts={handleRefreshHosts}
                    onLocalesReloaded={setLocales}
                    onCheckUpdates={() => void handleCheckUpdates()}
                    onDownloadUpdate={() => void handleDownloadUpdate()}
                    onCancelDownload={() => void handleCancelDownload()}
                    onSkipVersion={(ver) => void handleSkipVersion(ver)}
                    onToggleInstallOnQuit={(enabled) => void handleToggleInstallOnQuit(enabled)}
                    onRestartAndUpdate={() => void handleRestartAndUpdate()}
                    onCancelWait={() => void handleCancelWait()}
                    onCreateSnapshot={() => void handleCreateSnapshot()}
                    onRollbackSnapshot={(id) => handleRollbackSnapshot(id)}
                    onOpenMonitorDashboard={handleOpenMonitorDashboard}
                    onOpenThemeStore={handleOpenThemeStore}
                    onProxyStatusMutated={setProxyStatus}
                  />
                </Suspense>
              )}

              {activeRoute !== 'agent' && agentMounted && (
                <Suspense fallback={null}>
                  <LazyAgentDrawer
                    open={agentOpen}
                    settings={settings}
                    locale={effectiveLocale}
                    credentials={credentials}
                    hostsRefreshTick={hostsRefreshTick}
                    focusedHostId={activeRoute === 'hosts' ? selectedHostId : ''}
                    activeFlow={
                      activeRoute === 'workflows' && activeFlowMeta
                        ? { slug: activeFlowMeta.slug, name: activeFlowMeta.name }
                        : null
                    }
                    activeWorkflow={
                      activeRoute === 'workflows' && activeFlowMeta
                        ? { id: activeFlowMeta.slug, name: activeFlowMeta.name }
                        : null
                    }
                    contextSeed={agentSeed}
                    sharedSessionId={sharedAgentSessionId}
                    sharedSessionSyncNonce={sharedAgentSessionSyncNonce}
                    initialDraft={sharedAgentDraftRef.current}
                    sharedContextRefs={sharedAgentContextRefs}
                    onClose={handleCloseAgent}
                    onExpandToWorkspace={handleExpandToWorkspace}
                    onUnreadCronChange={setUnreadCronCount}
                    onSettingsHitlRequired={handleAgentSettingsHitlRequired}
                    onOpenAgentSettings={handleOpenAgentSettings}
                    onJumpToHost={handleJumpToHost}
                    onOpenSubscriptions={handleOpenSubscriptions}
                    onOpenProxy={handleOpenProxy}
                    onJumpToFlow={handleJumpToFlow}
                    onJumpToWorkflow={handleJumpToFlow}
                    onOpenFlowRun={handleOpenFlowRunFromAgent}
                    onOpenWorkflowRun={handleOpenFlowRunFromAgent}
                    onUiNav={applyUiNavDirective}
                    onActiveSessionChange={setSharedAgentSessionId}
                    onDraftChange={handleAgentDraftChange}
                    onContextRefsChange={setSharedAgentContextRefs}
                    onConsumeSeed={handleConsumeAgentSeed}
                    onHostsLoaded={handleHostsLoaded}
                  />
                </Suspense>
              )}
            </div>

            <LiveLogBar
              expanded={logExpanded}
              locale={effectiveLocale}
              onToggleExpanded={handleToggleLogBarSync}
              onAskAgent={handleLogBarAskAgent}
            />
          </div>
        </div>

        {(paletteOpen || paletteMounted) && (
          <Suspense fallback={null}>
            <LazyCommandPalette
              open={paletteOpen}
              locale={effectiveLocale}
              onOpenChange={setPaletteOpen}
              onExecuteAction={handlePaletteAction}
            />
          </Suspense>
        )}

        {(Boolean(pendingHitlCard) || hitlModalMounted) && (
          <Suspense fallback={null}>
            <LazyHitlDiffModal
              card={pendingHitlCard}
              locale={effectiveLocale}
              error={hitlError}
              onForceClose={() => {
                if (pendingHitlCard) {
                  const cleanup = hitlRejectCleanupRef.current.get(pendingHitlCard.token);
                  hitlRejectCleanupRef.current.delete(pendingHitlCard.token);
                  if (cleanup) void cleanup();
                }
                setPendingHitlCard(null);
                setHitlError('');
              }}
              onApprove={(token) => {
                setHitlError('');
                return enqueueSettingsMutation(async () => {
                  try {
                    const next = await SettingsApi.approvePatch(token);
                    hitlRejectCleanupRef.current.delete(token);
                    setPendingHitlCard(null);
                    userCommittedSettingsRef.current = true;
                    userDirtyPreviewRef.current = false;
                    applyCommittedSettings(next);
                    void refreshVault();
                    void refreshSetupInbox(false);
                  } catch (e: unknown) {
                    setHitlError(e instanceof Error ? e.message : String(e));
                  }
                });
              }}
              onReject={(token) => {
                setHitlError('');
                return enqueueSettingsMutation(async () => {
                  const cleanup = hitlRejectCleanupRef.current.get(token);
                  hitlRejectCleanupRef.current.delete(token);
                  try {
                    await SettingsApi.rejectPatch(token);
                    if (cleanup) await cleanup();
                    setPendingHitlCard(null);
                    const saved = await SettingsApi.get();
                    userCommittedSettingsRef.current = true;
                    userDirtyPreviewRef.current = false;
                    applyCommittedSettings(saved);
                  } catch (e: unknown) {
                    if (cleanup) await cleanup();
                    setPendingHitlCard(null);
                    setHitlError(e instanceof Error ? e.message : String(e));
                  }
                });
              }}
            />
          </Suspense>
        )}

        {(guardModalOpen || guardModalMounted) && (
          <Suspense fallback={null}>
            <LazyAntiKillGuardModal
              open={guardModalOpen}
              locale={effectiveLocale}
              guardStatus={guardStatus}
              waiting={
                quitWaiting ||
                (updaterStatus.state === 'waiting_guard' && updaterStatus.pendingChoice === 'wait_completion')
              }
              busy={updaterBusy}
              error={guardError}
              onClose={() => {
                setQuitWaiting(false);
                setGuardModalOpen(false);
              }}
              onChoose={(choice) => void handleGuardChoice(choice)}
              onCancelWait={() => void handleCancelWait()}
              onMinimizeToTray={() => void handleMinimizeToTray()}
            />
          </Suspense>
        )}

        <Dialog
          open={dataDirConfirmOpen}
          onOpenChange={(next) => {
            if (!next && !dataDirConfirming) {
              setDataDirConfirmOpen(false);
            }
          }}
        >
          <DialogPopup
            showCloseButton={!dataDirConfirming}
            closeLabel={translate(effectiveLocale, 'core.confirm.cancel')}
            className="max-w-[520px]"
            data-testid="first-launch-datadir-dialog"
          >
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <FolderOpenIcon className="h-4 w-4 text-[var(--rh-primary)]" />
                <span>{translate(effectiveLocale, 'storage.firstLaunchTitle')}</span>
              </DialogTitle>
              <DialogDescription>
                {translate(effectiveLocale, 'storage.firstLaunchDesc')}
              </DialogDescription>
            </DialogHeader>
            <form
              onSubmit={(e) => void handleConfirmFirstLaunchDataDir(e)}
              className="flex flex-col gap-3 p-4"
            >
              {dataDirConfirmError && (
                <Alert variant="danger" data-testid="first-launch-datadir-error">
                  {dataDirConfirmError}
                </Alert>
              )}
              <label className="flex flex-col gap-1.5 text-[12px]">
                <span className="font-medium text-[var(--rh-text-secondary)]">
                  {translate(effectiveLocale, 'storage.dataDirLabel')}
                </span>
                <Input
                  value={dataDirDraft}
                  onChange={(e) => setDataDirDraft(e.target.value)}
                  aria-label={translate(effectiveLocale, 'storage.dataDirLabel')}
                  placeholder={translate(effectiveLocale, 'storage.migrateTargetPlaceholder')}
                  className={hasCjk(dataDirDraft) ? '' : 'mono'}
                  data-testid="first-launch-datadir-input"
                />
                {dataDirDraft.trim() && (
                  <span
                    className={`${hasCjk(dataDirDraft) ? '' : 'mono '}truncate text-[11px] text-[var(--rh-text-muted)]`}
                  >
                    {hasCjk(dataDirDraft)
                      ? `${dataDirDraft.trim()}/flows`
                      : stripCjkInMono(`${dataDirDraft.trim()}/flows`)}
                  </span>
                )}
              </label>
              <DialogFooter className="border-t-0 px-0 pb-0 pt-2">
                <Button
                  type="submit"
                  size="sm"
                  variant="primary"
                  disabled={dataDirConfirming || !dataDirDraft.trim()}
                  data-testid="first-launch-datadir-confirm-btn"
                >
                  {dataDirConfirming && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  <span>{translate(effectiveLocale, 'storage.firstLaunchConfirmBtn')}</span>
                </Button>
              </DialogFooter>
            </form>
          </DialogPopup>
        </Dialog>
      </div>
      </AgentSessionStoreProvider>
      </SetupConfigActionsContext.Provider>
    </TooltipProvider>
  );
}

export default App;
