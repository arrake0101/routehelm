import {
  AlertTriangleIcon,
  ArrowLeftRightIcon,
  ChevronDownIcon,
  ChevronUpIcon,
  DownloadIcon,
  ExternalLinkIcon,
  FileCodeIcon,
  FileTextIcon,
  FolderOpenIcon,
  GlobeIcon,
  LayoutGridIcon,
  LayersIcon,
  ListFilterIcon,
  Loader2,
  NetworkIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  SquareIcon,
  TerminalIcon,
  UploadIcon,
  WrenchIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  AlertAction,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Progress,
  Switch,
} from '@/components/ui';
import { LogsApi, ProxyApi } from '@/lib/bridge';
import {
  formatBytesAscii,
  formatUptimeAscii,
  getProxyErrorCode,
  isPortConflictError,
  isPureAscii,
  isTunPrivilegeError,
  normalizeKernelVersion,
  safeMonoAscii,
  tFallback,
  type ConnectionsSnapshotDTO,
  type CoreServiceStatus,
  type ExternalProxyProfile,
  type KernelDownloadProgress,
  type ProxyApiBridge,
  type ProxyGroupDTO,
  type ProxyLogEntry,
  type ProxyLogLevel,
  type ProxyMemorySample,
  type ProxyMode,
  type ProxyRuleDTO,
  type ProxyRuntimeStatus,
  type ProxySourceKind,
  type ProxySubscriptionProfileOption,
  type ProxyTrafficSample,
} from '@/lib/proxy-types';
import {
  pushProxyTrafficSample,
  recordProxyStatusTraffic,
} from '@/lib/runtime-stores';
import type { SimulateRouteInput, SimulateRouteResult } from '@/lib/subscription-types';
import { ProxyConnectionsView } from './ProxyConnectionsView';
import { ProxyGroupsView } from './ProxyGroupsView';
import { ProxyLogsView } from './ProxyLogsView';
import {
  DEFAULT_DASHBOARD_CARDS,
  loadDashboardCards,
  ProxyOverviewView,
  saveDashboardCards,
  type DashboardCardConfig,
  type DashboardCardId,
} from './ProxyOverviewView';
import { ProxyRulesView } from './ProxyRulesView';
import { ProxyToolsView } from './ProxyToolsView';

export type ProxySubViewId = 'overview' | 'groups' | 'connections' | 'rules' | 'logs' | 'tools';

export interface ProxyWorkbenchProps {
  locale: string;
  api?: ProxyApiBridge;
  initialView?: ProxySubViewId;
  viewNonce?: number;
  tunPromptNonce?: number;
  tunPromptStartProxy?: boolean;
  subscriptionProfiles?: ProxySubscriptionProfileOption[];
  onOpenGlobalProxySettings?: () => void;
  onEditRoutingPolicy?: () => void;
  onJumpToHost?: (hostId: string) => void;
  onSimulateRoute?: (input: SimulateRouteInput) => Promise<SimulateRouteResult>;
  onStatusChange?: (status: ProxyRuntimeStatus) => void;
}

const INITIAL_STATUS: ProxyRuntimeStatus = {
  running: false,
  state: 'stopped',
  pid: 0,
  uptimeSec: 0,
  kernelVersion: '',
  kernelSource: 'missing',
  kernelPath: '',
  kernelInstalled: false,
  mode: 'Rule',
  modeList: [],
  groupCount: 0,
  hasGroups: false,
  mixedListen: '127.0.0.1:7897',
  mixedPort: 7897,
  allowLan: false,
  systemProxyEnabled: false,
  sysProxyGuardActive: false,
  tunMode: 'disabled',
  activeSourceKind: 'subscription_profile',
  activeProfileId: '',
  activeProfileName: '',
  upRateBps: 0,
  downRateBps: 0,
  upTotalBytes: 0,
  downTotalBytes: 0,
  memoryBytes: 0,
  activeConnections: 0,
  antiLoopHostCount: 0,
};

const EMPTY_CONNECTIONS: ConnectionsSnapshotDTO = {
  uploadTotal: 0,
  downloadTotal: 0,
  active: [],
  closed: [],
};

const MAX_PROXY_LOGS = 1000;

interface ProxyUptimeAnchor {
  baseUptimeSec: number;
  receivedAtMs: number;
  startedAtMs: number;
}

function computeLiveUptimeSec(anchor: ProxyUptimeAnchor, nowMs: number): number {
  const { baseUptimeSec, receivedAtMs, startedAtMs } = anchor;
  if (Number.isFinite(startedAtMs)) {
    const fromStart = Math.floor((nowMs - startedAtMs) / 1000);
    if (fromStart >= 0 && (baseUptimeSec === 0 || Math.abs(fromStart - baseUptimeSec) <= 3600)) {
      return fromStart;
    }
  }
  const delta = Math.max(0, Math.floor((nowMs - receivedAtMs) / 1000));
  return Math.max(0, baseUptimeSec + delta);
}

const ProxyUptimeClock = memo(function ProxyUptimeClock({
  running,
  anchor,
}: {
  running: boolean;
  anchor: ProxyUptimeAnchor;
}): React.ReactElement {
  const [displayUptimeSec, setDisplayUptimeSec] = useState<number>(() =>
    running ? computeLiveUptimeSec(anchor, Date.now()) : 0,
  );

  useEffect(() => {
    if (!running) {
      setDisplayUptimeSec(0);
      return;
    }
    let timerId: number | null = null;
    const syncNow = () => {
      setDisplayUptimeSec(computeLiveUptimeSec(anchor, Date.now()));
    };
    const startTimer = () => {
      if (timerId !== null) return;
      timerId = window.setInterval(syncNow, 1000);
    };
    const stopTimer = () => {
      if (timerId !== null) {
        window.clearInterval(timerId);
        timerId = null;
      }
    };
    const onVisibility = () => {
      if (typeof document !== 'undefined' && document.hidden) {
        stopTimer();
      } else {
        syncNow();
        startTimer();
      }
    };
    if (typeof document === 'undefined' || !document.hidden) {
      syncNow();
      startTimer();
    }
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibility);
    }
    return () => {
      stopTimer();
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibility);
      }
    };
  }, [running, anchor]);

  return (
    <span className="mono" data-testid="proxy-uptime-text">
      {formatUptimeAscii(displayUptimeSec)}
    </span>
  );
});

function ProxyWorkbenchImpl({
  locale,
  api = ProxyApi,
  initialView = 'overview',
  viewNonce,
  tunPromptNonce,
  tunPromptStartProxy = false,
  subscriptionProfiles: propSubscriptionProfiles,
  onOpenGlobalProxySettings,
  onEditRoutingPolicy,
  onJumpToHost,
  onSimulateRoute,
  onStatusChange,
}: ProxyWorkbenchProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const [activeView, setActiveView] = useState<ProxySubViewId>(initialView);
  const [status, setStatus] = useState<ProxyRuntimeStatus>(INITIAL_STATUS);
  const [serviceStatus, setServiceStatus] = useState<CoreServiceStatus | null>(null);
  const [statusLoaded, setStatusLoaded] = useState(false);
  const [uptimeAnchor, setUptimeAnchor] = useState<ProxyUptimeAnchor>(() => ({
    baseUptimeSec: 0,
    receivedAtMs: Date.now(),
    startedAtMs: Number.NaN,
  }));
  const [groups, setGroups] = useState<ProxyGroupDTO[]>([]);
  const [groupsLoaded, setGroupsLoaded] = useState(false);
  const [connections, setConnections] = useState<ConnectionsSnapshotDTO>(EMPTY_CONNECTIONS);
  const [rules, setRules] = useState<ProxyRuleDTO[]>([]);
  const [logs, setLogs] = useState<ProxyLogEntry[]>([]);
  const [logSeq, setLogSeq] = useState<number>(0);
  const [logLevel, setLogLevel] = useState<ProxyLogLevel>('info');
  const [externalProfiles, setExternalProfiles] = useState<ExternalProxyProfile[]>([]);
  const [fetchedSubProfiles, setFetchedSubProfiles] = useState<ProxySubscriptionProfileOption[]>([]);

  const [connPaused, setConnPaused] = useState(false);

  const [dashboardCards, setDashboardCards] = useState<DashboardCardConfig[]>(() =>
    loadDashboardCards(),
  );
  const [dashboardItemsOpen, setDashboardItemsOpen] = useState(false);

  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [refreshingProfileId, setRefreshingProfileId] = useState<string | null>(null);
  const [refreshingBuiltin, setRefreshingBuiltin] = useState(false);
  const [loadingSubView, setLoadingSubView] = useState(false);

  // Edit Built-in Subscription Profile Settings Dialog (SFW-style)
  const [editBuiltinOpen, setEditBuiltinOpen] = useState(false);
  const [editBuiltinAutoUpdate, setEditBuiltinAutoUpdate] = useState(false);
  const [editBuiltinInterval, setEditBuiltinInterval] = useState('60');
  const [editBuiltinSaving, setEditBuiltinSaving] = useState(false);
  const [editBuiltinError, setEditBuiltinError] = useState('');
  const [actionError, setActionError] = useState<string>('');
  const [dismissedLastError, setDismissedLastError] = useState<string>('');
  const [downloadProgress, setDownloadProgress] = useState<KernelDownloadProgress | null>(null);

  // Add/Import Managed Profile Dialog (Remote URL + Local File/JSON)
  const [addProfileOpen, setAddProfileOpen] = useState(false);
  const [addProfileTab, setAddProfileTab] = useState<'remote' | 'local'>('remote');
  const [addProfileLocalMode, setAddProfileLocalMode] = useState<'file' | 'content'>('file');
  const [addProfileName, setAddProfileName] = useState('');
  const [addRemoteUrl, setAddRemoteUrl] = useState('');
  const [addAutoUpdate, setAddAutoUpdate] = useState(true);
  const [addAutoUpdateInterval, setAddAutoUpdateInterval] = useState('60');
  const [addLocalPath, setAddLocalPath] = useState('');
  const [addLocalContent, setAddLocalContent] = useState('');
  const [addProfileError, setAddProfileError] = useState('');
  const [addingProfile, setAddingProfile] = useState(false);

  // Edit Managed Profile Metadata & JSON Dialog
  const [editProfileTarget, setEditProfileTarget] = useState<ExternalProxyProfile | null>(null);
  const [editProfileName, setEditProfileName] = useState('');
  const [editProfileRemoteUrl, setEditProfileRemoteUrl] = useState('');
  const [editProfileAutoUpdate, setEditProfileAutoUpdate] = useState(true);
  const [editProfileInterval, setEditProfileInterval] = useState('60');
  const [editProfileContent, setEditProfileContent] = useState('');
  const [editProfileLoading, setEditProfileLoading] = useState(false);
  const [editProfileSaving, setEditProfileSaving] = useState(false);
  const [editProfileError, setEditProfileError] = useState('');

  const [importKernelOpen, setImportKernelOpen] = useState(false);
  const [importKernelPath, setImportKernelPath] = useState('');
  const [importKernelError, setImportKernelError] = useState('');
  const [importingKernel, setImportingKernel] = useState(false);

  const [tunElevationOpen, setTunElevationOpen] = useState(false);
  const [tunElevationError, setTunElevationError] = useState('');
  const [tunElevationStartProxy, setTunElevationStartProxy] = useState(false);
  const lastHandledTunPromptNonceRef = useRef(0);

  const onStatusChangeRef = useRef(onStatusChange);
  onStatusChangeRef.current = onStatusChange;
  const activeViewRef = useRef<ProxySubViewId>(activeView);
  activeViewRef.current = activeView;
  const connPausedRef = useRef<boolean>(connPaused);
  connPausedRef.current = connPaused;
  const navTabRefs = useRef<Record<string, HTMLButtonElement | null>>({});
  const logBufferActionsRef = useRef<{ flush: () => void; clear: () => void } | null>(null);

  // Sync initialView when parent navigates via directive without remounting
  useEffect(() => {
    setActiveView(initialView);
  }, [initialView, viewNonce]);

  useEffect(() => {
    if (!tunPromptNonce || tunPromptNonce <= lastHandledTunPromptNonceRef.current) {
      return;
    }
    lastHandledTunPromptNonceRef.current = tunPromptNonce;
    setActiveView('overview');
    setTunElevationError('');
    setTunElevationStartProxy(Boolean(tunPromptStartProxy));
    setTunElevationOpen(true);
    if (api.getCoreServiceStatus) {
      void api
        .getCoreServiceStatus()
        .then((nextSvc) => {
          if (nextSvc) setServiceStatus(nextSvc);
        })
        .catch(() => {});
    }
  }, [tunPromptNonce, tunPromptStartProxy, api]);

  // Reset dismissed error when backend lastError changes
  useEffect(() => {
    setDismissedLastError('');
  }, [status.lastError]);

  const applyStatus = useCallback((next: ProxyRuntimeStatus) => {
    setStatus(next);
    setStatusLoaded(true);
    const nowMs = Date.now();
    const startedAtMs = next.startedAt ? Date.parse(next.startedAt) : Number.NaN;
    const baseUptimeSec = Math.max(
      0,
      Math.floor(Number.isFinite(next.uptimeSec) ? next.uptimeSec : 0),
    );
    setUptimeAnchor((prev) => {
      if (
        prev.baseUptimeSec === baseUptimeSec &&
        ((Number.isNaN(prev.startedAtMs) && Number.isNaN(startedAtMs)) ||
          prev.startedAtMs === startedAtMs) &&
        Math.abs(nowMs - prev.receivedAtMs) < 500
      ) {
        return prev;
      }
      return { baseUptimeSec, receivedAtMs: nowMs, startedAtMs };
    });
    recordProxyStatusTraffic(next.upRateBps, next.downRateBps);
    onStatusChangeRef.current?.(next);
  }, []);

  const syncGroups = useCallback(async () => {
    try {
      const nextGroups = await api.getGroups();
      setGroups(nextGroups);
      setGroupsLoaded(true);
    } catch {
      setGroups([]);
      setGroupsLoaded(true);
    }
  }, [api]);

  const refreshCore = useCallback(async () => {
    try {
      const [nextStatus, nextExt, nextSubs, nextSvc] = await Promise.all([
        api.getStatus(),
        api.listExternalProfiles().catch(() => [] as ExternalProxyProfile[]),
        api.listSubscriptionProfiles
          ? api.listSubscriptionProfiles().catch(() => [] as ProxySubscriptionProfileOption[])
          : Promise.resolve([] as ProxySubscriptionProfileOption[]),
        api.getCoreServiceStatus
          ? api.getCoreServiceStatus().catch(() => null as CoreServiceStatus | null)
          : Promise.resolve(null as CoreServiceStatus | null),
      ]);
      applyStatus(nextStatus);
      setExternalProfiles(nextExt);
      setFetchedSubProfiles(nextSubs);
      if (nextSvc) {
        setServiceStatus(nextSvc);
      }
      if (nextStatus.running) {
        await syncGroups();
      } else {
        setGroups([]);
        setGroupsLoaded(false);
      }
    } catch (err) {
      setStatusLoaded(true);
      setActionError(err instanceof Error ? err.message : String(err));
    }
  }, [api, applyStatus, syncGroups]);

  // Whenever running state transitions to true (or reloads/switches profile), sync groups
  useEffect(() => {
    if (!statusLoaded) return;
    if (status.running) {
      void syncGroups();
    } else {
      setGroups([]);
      setGroupsLoaded(false);
    }
  }, [status.running, status.activeProfileId, statusLoaded, syncGroups]);

  const refreshActiveViewData = useCallback(
    async (view: ProxySubViewId) => {
      if (
        !status.running &&
        (view === 'groups' || view === 'connections' || view === 'rules')
      ) {
        return;
      }
      setLoadingSubView(true);
      try {
        if (view === 'groups') {
          const g = await api.getGroups();
          setGroups(g);
          setGroupsLoaded(true);
        } else if (view === 'connections') {
          const c = await api.getConnections();
          setConnections(c);
        } else if (view === 'rules') {
          const r = await api.getRules();
          setRules(r);
        } else if (view === 'logs') {
          const l = await api.getLogs(logLevel);
          setLogs(l);
          setLogSeq((v) => v + 1);
        }
      } catch (err) {
        setActionError(err instanceof Error ? err.message : String(err));
      } finally {
        setLoadingSubView(false);
      }
    },
    [api, logLevel, status.running],
  );

  const statusRunningRef = useRef(status.running);
  statusRunningRef.current = status.running;

  // Initial load + live subscriptions (paused while document.hidden for zero tray-idle CPU)
  useEffect(() => {
    let active = true;
    void refreshCore();

    let pendingStatus: ProxyRuntimeStatus | null = null;
    let pendingTraffic: ProxyTrafficSample | null = null;
    let pendingMemory: ProxyMemorySample | null = null;
    let pendingConnections: ConnectionsSnapshotDTO | null = null;
    let pendingLogs: ProxyLogEntry[] = [];
    let logRafId: number | null = null;
    let pendingSubRefresh = false;
    let subRefreshTimer: number | null = null;

    const cancelLogRaf = () => {
      if (logRafId !== null) {
        if (typeof window !== 'undefined' && typeof window.cancelAnimationFrame === 'function') {
          window.cancelAnimationFrame(logRafId);
        }
        logRafId = null;
      }
    };

    const flushPendingLogs = () => {
      cancelLogRaf();
      if (!active || pendingLogs.length === 0) {
        pendingLogs = [];
        return;
      }
      const batch = pendingLogs;
      pendingLogs = [];
      setLogs((prev) => {
        const total = prev.length + batch.length;
        if (total <= MAX_PROXY_LOGS) return [...prev, ...batch];
        if (batch.length >= MAX_PROXY_LOGS) return batch.slice(-MAX_PROXY_LOGS);
        return [...prev.slice(total - MAX_PROXY_LOGS), ...batch];
      });
      setLogSeq((v) => v + 1);
    };

    const scheduleLogFlush = () => {
      if (logRafId !== null) return;
      if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
        logRafId = window.requestAnimationFrame(() => {
          logRafId = null;
          flushPendingLogs();
        });
      } else {
        flushPendingLogs();
      }
    };

    logBufferActionsRef.current = {
      flush: flushPendingLogs,
      clear: () => {
        cancelLogRaf();
        pendingLogs = [];
      },
    };

    const runSubscriptionRefresh = () => {
      if (!active) return;
      if (api.listSubscriptionProfiles) {
        void api
          .listSubscriptionProfiles()
          .then((nextSubs) => {
            if (active) setFetchedSubProfiles(nextSubs);
          })
          .catch(() => {});
      }
      // Quietly refresh status so latestPublishedVersion updates for inline hint without interrupting proxy
      void api
        .getStatus()
        .then((nextStatus) => {
          if (active) applyStatus(nextStatus);
        })
        .catch(() => {});
    };

    const scheduleSubscriptionRefresh = () => {
      if (!active) return;
      if (typeof document !== 'undefined' && document.hidden) {
        pendingSubRefresh = true;
        return;
      }
      if (subRefreshTimer !== null) {
        window.clearTimeout(subRefreshTimer);
      }
      subRefreshTimer = window.setTimeout(() => {
        subRefreshTimer = null;
        if (!active) return;
        if (typeof document !== 'undefined' && document.hidden) {
          pendingSubRefresh = true;
          return;
        }
        runSubscriptionRefresh();
      }, 250);
    };

    const applyTrafficSample = (sample: ProxyTrafficSample) => {
      setStatus((prev) => ({
        ...prev,
        upRateBps: sample.upRateBps,
        downRateBps: sample.downRateBps,
        upTotalBytes: sample.upTotalBytes ?? prev.upTotalBytes,
        downTotalBytes: sample.downTotalBytes ?? prev.downTotalBytes,
      }));
      pushProxyTrafficSample(sample.upRateBps, sample.downRateBps, sample.timestampMs);
    };

    const applyMemorySample = (sample: ProxyMemorySample) => {
      setStatus((prev) => ({
        ...prev,
        memoryBytes: sample.memoryBytes,
      }));
    };

    const applyConnectionsSnapshot = (snap: ConnectionsSnapshotDTO) => {
      setStatus((prev) => ({
        ...prev,
        activeConnections: snap.active.length,
        upTotalBytes: Math.max(prev.upTotalBytes, snap.uploadTotal),
        downTotalBytes: Math.max(prev.downTotalBytes, snap.downloadTotal),
      }));
      if (activeViewRef.current === 'connections' && !connPausedRef.current) {
        setConnections(snap);
      }
    };

    const unsubs: (() => void)[] = [];
    if (api.subscribeStatus) {
      unsubs.push(
        api.subscribeStatus((next) => {
          if (!active) return;
          if (typeof document !== 'undefined' && document.hidden) {
            pendingStatus = next;
            return;
          }
          applyStatus(next);
        }),
      );
    }
    if (api.subscribeTraffic) {
      unsubs.push(
        api.subscribeTraffic((sample) => {
          if (!active) return;
          if (typeof document !== 'undefined' && document.hidden) {
            pendingTraffic = sample;
            pushProxyTrafficSample(sample.upRateBps, sample.downRateBps, sample.timestampMs);
            return;
          }
          applyTrafficSample(sample);
        }),
      );
    }
    if (api.subscribeMemory) {
      unsubs.push(
        api.subscribeMemory((sample) => {
          if (!active) return;
          if (typeof document !== 'undefined' && document.hidden) {
            pendingMemory = sample;
            return;
          }
          applyMemorySample(sample);
        }),
      );
    }
    if (api.subscribeConnections) {
      unsubs.push(
        api.subscribeConnections((snap) => {
          if (!active) return;
          if (typeof document !== 'undefined' && document.hidden) {
            pendingConnections = snap;
            return;
          }
          applyConnectionsSnapshot(snap);
        }),
      );
    }
    if (api.subscribeLogs) {
      unsubs.push(
        api.subscribeLogs((entry) => {
          if (!active) return;
          pendingLogs.push(entry);
          if (pendingLogs.length > MAX_PROXY_LOGS * 2) {
            pendingLogs = pendingLogs.slice(-MAX_PROXY_LOGS);
          }
          if (
            (typeof document !== 'undefined' && document.hidden) ||
            activeViewRef.current !== 'logs'
          ) {
            return;
          }
          scheduleLogFlush();
        }),
      );
    }
    if (api.subscribeKernelProgress) {
      unsubs.push(
        api.subscribeKernelProgress((progress) => {
          if (!active) return;
          setDownloadProgress(progress.active ? progress : null);
        }),
      );
    }
    // Decoupled: ignore draft node/source edits (`subscription:updated`); only silently sync metadata on publish
    unsubs.push(
      LogsApi.subscribe(
        (ev) => {
          if (!active) return;
          if (ev === 'subscription:published') {
            scheduleSubscriptionRefresh();
          }
        },
        { events: ['subscription:published'] },
      ),
    );

    const handleVisibilityChange = () => {
      if (!active || typeof document === 'undefined' || document.hidden) return;
      if (pendingStatus) {
        const flushed = pendingStatus;
        pendingStatus = null;
        applyStatus(flushed);
      }
      if (pendingTraffic) {
        const flushed = pendingTraffic;
        pendingTraffic = null;
        applyTrafficSample(flushed);
      }
      if (pendingMemory) {
        const flushed = pendingMemory;
        pendingMemory = null;
        applyMemorySample(flushed);
      }
      if (pendingConnections) {
        const flushed = pendingConnections;
        pendingConnections = null;
        applyConnectionsSnapshot(flushed);
      }
      if (activeViewRef.current === 'logs' && pendingLogs.length > 0) {
        flushPendingLogs();
      }
      if (pendingSubRefresh) {
        pendingSubRefresh = false;
        runSubscriptionRefresh();
      }
    };

    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', handleVisibilityChange);
    }

    return () => {
      active = false;
      cancelLogRaf();
      pendingLogs = [];
      logBufferActionsRef.current = null;
      if (subRefreshTimer !== null) {
        window.clearTimeout(subRefreshTimer);
        subRefreshTimer = null;
      }
      for (const u of unsubs) u();
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', handleVisibilityChange);
      }
    };
  }, [api, applyStatus, refreshCore, syncGroups]);

  // Flush any buffered live logs synchronously when switching to the Logs sub-view
  useEffect(() => {
    if (activeView === 'logs' && (typeof document === 'undefined' || !document.hidden)) {
      logBufferActionsRef.current?.flush();
    }
  }, [activeView]);

  // Fetch data when switching sub-views or changing log level
  useEffect(() => {
    if (!statusLoaded) return;
    if (activeView === 'connections' && connPaused) return;
    void refreshActiveViewData(activeView);
  }, [activeView, connPaused, statusLoaded, refreshActiveViewData]);

  const subscriptionProfiles = useMemo(() => {
    if (propSubscriptionProfiles && propSubscriptionProfiles.length > 0) {
      return propSubscriptionProfiles;
    }
    return fetchedSubProfiles;
  }, [propSubscriptionProfiles, fetchedSubProfiles]);

  const totalProfilesCount = subscriptionProfiles.length + externalProfiles.length;

  const hasGroups = useMemo(() => {
    if (!status.running) return false;
    if (status.hasGroups !== undefined) return status.hasGroups;
    if (status.groupCount !== undefined) return status.groupCount > 0;
    return groups.length > 0;
  }, [status.running, status.hasGroups, status.groupCount, groups.length]);

  // Auto-redirect guard when active sub-view becomes hidden
  useEffect(() => {
    if (!statusLoaded) return;
    if (!status.running) {
      if (activeView === 'groups' || activeView === 'connections' || activeView === 'rules') {
        setActiveView('overview');
      }
      return;
    }
    if (activeView === 'groups') {
      const definitelyNoGroups =
        status.hasGroups === false ||
        (status.groupCount !== undefined && status.groupCount === 0) ||
        (groupsLoaded && !hasGroups);
      if (definitelyNoGroups) {
        setActiveView('overview');
      }
    }
  }, [statusLoaded, status.running, status.hasGroups, status.groupCount, groupsLoaded, hasGroups, activeView]);

  const activeRoutingProfileId = useMemo(() => {
    if (status.activeSourceKind === 'subscription_profile' && status.activeProfileId) {
      const matched = subscriptionProfiles.find((p) => p.id === status.activeProfileId);
      if (matched?.routingProfileId) {
        return matched.routingProfileId;
      }
    }
    return 'rp_official_tiered';
  }, [status.activeSourceKind, status.activeProfileId, subscriptionProfiles]);

  const navItems: {
    id: ProxySubViewId;
    label: string;
    headerTitle: string;
    icon: React.ComponentType<{ className?: string }>;
  }[] = useMemo(() => {
    const items: {
      id: ProxySubViewId;
      label: string;
      headerTitle: string;
      icon: React.ComponentType<{ className?: string }>;
    }[] = [
      {
        id: 'overview',
        label: status.running
          ? t('proxy.nav.overview', '概述', 'Overview')
          : t('proxy.nav.dashboard', '仪表', 'Dashboard'),
        headerTitle: t('proxy.header.overview', '仪表', 'Dashboard'),
        icon: LayoutGridIcon,
      },
    ];

    if (status.running) {
      if (hasGroups) {
        items.push({
          id: 'groups',
          label: t('proxy.nav.groups', '组', 'Groups'),
          headerTitle: t('proxy.header.groups', '组', 'Groups'),
          icon: LayersIcon,
        });
      }
      items.push(
        {
          id: 'connections',
          label: t('proxy.nav.connections', '连接', 'Connections'),
          headerTitle: t('proxy.header.connections', '连接', 'Connections'),
          icon: ArrowLeftRightIcon,
        },
        {
          id: 'rules',
          label: t('proxy.nav.rules', '规则', 'Rules'),
          headerTitle: t('proxy.header.rules', '规则', 'Rules'),
          icon: ListFilterIcon,
        },
      );
    }

    items.push(
      {
        id: 'logs',
        label: t('proxy.nav.logs', '日志', 'Logs'),
        headerTitle: t('proxy.header.logs', '日志', 'Logs'),
        icon: FileTextIcon,
      },
      {
        id: 'tools',
        label: t('proxy.nav.tools', '工具', 'Tools'),
        headerTitle: t('proxy.header.tools', '工具', 'Tools'),
        icon: TerminalIcon,
      },
    );

    return items;
  }, [locale, status.running, hasGroups]);

  const currentNav = navItems.find((item) => item.id === activeView) ?? navItems[0];

  const updateDashboardCards = useCallback((next: DashboardCardConfig[]) => {
    setDashboardCards(next);
    saveDashboardCards(next);
  }, []);

  const handleToggleDashboardCard = (id: DashboardCardId, enabled: boolean) => {
    if (id === 'profile') return;
    updateDashboardCards(
      dashboardCards.map((c) => (c.id === id ? { ...c, enabled } : c)),
    );
  };

  const handleMoveDashboardCard = (index: number, delta: -1 | 1) => {
    const target = index + delta;
    if (target < 0 || target >= dashboardCards.length) return;
    const next = [...dashboardCards];
    const [moved] = next.splice(index, 1);
    next.splice(target, 0, moved);
    updateDashboardCards(next);
  };

  const handleResetDashboardCards = () => {
    updateDashboardCards(DEFAULT_DASHBOARD_CARDS.map((c) => ({ ...c })));
  };

  const dashboardCardLabel = (id: DashboardCardId): string => {
    switch (id) {
      case 'uploadTraffic':
        return t('proxy.overview.upload', '上传', 'Upload');
      case 'downloadTraffic':
        return t('proxy.overview.download', '下载', 'Download');
      case 'status':
        return t('proxy.overview.status', '状态', 'Status');
      case 'connections':
        return t('proxy.overview.connections', '连接', 'Connections');
      case 'systemProxy':
        return t('proxy.overview.sysHttpProxy', '系统 HTTP 代理', 'System HTTP Proxy');
      case 'tunMode':
        return t('proxy.tun.cardTitle', 'TUN 模式', 'TUN Mode');
      case 'clashMode':
        return t('proxy.overview.mode', '模式', 'Mode');
      case 'profile':
        return t('proxy.overview.profile', '配置', 'Profile');
    }
  };

  const handleToggleRunning = async () => {
    setActionError('');
    setBusyAction('toggle');
    try {
      const next = status.running ? await api.stop() : await api.start();
      applyStatus(next);
      if (next.running) {
        await syncGroups();
      } else {
        setGroups([]);
        setGroupsLoaded(false);
      }
    } catch (err) {
      if (!status.running && isTunPrivilegeError(err)) {
        if (api.getCoreServiceStatus) {
          const nextSvc = await api.getCoreServiceStatus().catch(() => null);
          if (nextSvc) setServiceStatus(nextSvc);
        }
        setTunElevationError('');
        setTunElevationStartProxy(true);
        setTunElevationOpen(true);
      } else {
        setActionError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      setBusyAction(null);
    }
  };

  const handleReload = async () => {
    setActionError('');
    setBusyAction('reload');
    try {
      const next = await api.reload();
      applyStatus(next);
      if (next.running) {
        await syncGroups();
      }
      await refreshActiveViewData(activeView);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleSetMode = async (mode: ProxyMode) => {
    setActionError('');
    setBusyAction('mode');
    try {
      const next = await api.setMode(mode);
      applyStatus(next);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const formatServiceActionError = (err: unknown): string => {
    const code = getProxyErrorCode(err);
    if (code === 'elevation_canceled') {
      return t(
        'proxy.service.errElevationCanceled',
        '已取消系统权限授权，核心服务未安装。',
        'System privilege elevation was canceled; Core Service was not installed.',
      );
    }
    if (code === 'service_binary_not_found') {
      return t(
        'proxy.service.errBinaryNotFound',
        '未找到 routehelm-service 可执行文件，请检查安装目录下的 bin 子目录。',
        'routehelm-service binary was not found. Check the bundled bin directory.',
      );
    }
    if (code === 'unsupported_platform') {
      return t(
        'proxy.service.errUnsupported',
        '当前平台暂不支持核心服务安装。',
        'Core Service installation is not supported on this platform.',
      );
    }
    return err instanceof Error ? err.message : String(err);
  };

  const handleToggleSysProxy = async (enabled: boolean) => {
    setActionError('');
    setBusyAction('sysproxy');
    try {
      const next = await api.setSystemProxy(enabled);
      applyStatus(next);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleToggleTunMode = async (enabled: boolean) => {
    setActionError('');
    setTunElevationError('');
    setBusyAction('tun');
    try {
      const next = await api.setTunMode(enabled);
      applyStatus(next);
      if (api.getCoreServiceStatus) {
        const nextSvc = await api.getCoreServiceStatus().catch(() => null);
        if (nextSvc) setServiceStatus(nextSvc);
      }
    } catch (err) {
      if (enabled && isTunPrivilegeError(err)) {
        if (api.getCoreServiceStatus) {
          const nextSvc = await api.getCoreServiceStatus().catch(() => null);
          if (nextSvc) setServiceStatus(nextSvc);
        }
        setTunElevationStartProxy(false);
        setTunElevationOpen(true);
      } else {
        setActionError(formatServiceActionError(err));
      }
    } finally {
      setBusyAction(null);
    }
  };

  const handleInstallCoreService = async (andEnableTun = false) => {
    setActionError('');
    setTunElevationError('');
    setBusyAction('service');
    try {
      const nextSvc = await api.installCoreService();
      setServiceStatus(nextSvc);
      if (andEnableTun) {
        const shouldStartProxy = tunElevationStartProxy && !status.running;
        const nextStatus = shouldStartProxy
          ? await api.start({ tunEnabled: true })
          : await api.setTunMode(true);
        applyStatus(nextStatus);
        if (nextStatus.running) {
          await syncGroups();
        }
        setTunElevationStartProxy(false);
        setTunElevationOpen(false);
      } else {
        const nextStatus = await api.getStatus();
        applyStatus(nextStatus);
      }
    } catch (err) {
      const msg = formatServiceActionError(err);
      if (andEnableTun || tunElevationOpen) {
        setTunElevationError(msg);
      } else {
        setActionError(msg);
      }
    } finally {
      setBusyAction(null);
    }
  };

  const handleSelectProfile = async (sourceKind: ProxySourceKind, profileId: string) => {
    setActionError('');
    setBusyAction('profile');
    try {
      const next = await api.selectProfile(sourceKind, profileId);
      applyStatus(next);
      if (next.running) {
        await syncGroups();
      }
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleDownloadKernel = async () => {
    setActionError('');
    setBusyAction('download');
    setDownloadProgress({
      active: true,
      downloadedBytes: 0,
      totalBytes: 0,
      percent: 5,
      stage: 'downloading',
    });
    try {
      const next = await api.downloadKernel({
        onProgress: (p) => setDownloadProgress(p.active ? p : null),
      });
      applyStatus(next);
      setDownloadProgress(null);
    } catch (err) {
      setDownloadProgress(null);
      setActionError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleCancelDownload = async () => {
    try {
      await api.cancelKernelDownload();
    } finally {
      setDownloadProgress(null);
      setBusyAction(null);
    }
  };

  const openAddProfileDialog = () => {
    setAddProfileError('');
    setAddProfileName('');
    setAddRemoteUrl('');
    setAddAutoUpdate(true);
    setAddAutoUpdateInterval('60');
    setAddLocalPath('');
    setAddLocalContent('');
    setAddProfileOpen(true);
  };

  const handleAddProfileSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setAddProfileError('');

    if (addProfileTab === 'remote') {
      const cleanUrl = addRemoteUrl.trim();
      if (!cleanUrl) {
        setAddProfileError(
          t('proxy.profile.remoteUrlRequired', '请输入有效的远程配置 URL', 'Enter a valid remote profile URL'),
        );
        return;
      }
      const parsedInterval = Number.parseInt(addAutoUpdateInterval, 10);
      const intervalMinutes = Number.isFinite(parsedInterval) ? Math.max(15, parsedInterval) : 60;
      setAddingProfile(true);
      try {
        const created = await api.createManagedProfile({
          type: 'remote',
          name: addProfileName.trim() || undefined,
          remoteUrl: cleanUrl,
          autoUpdate: addAutoUpdate,
          autoUpdateIntervalMinutes: intervalMinutes,
        });
        const updatedList = await api.listExternalProfiles();
        setExternalProfiles(updatedList);
        const nextStatus = await api.selectProfile('external_file', created.id);
        applyStatus(nextStatus);
        if (nextStatus.running) {
          await syncGroups();
        }
        setAddProfileOpen(false);
      } catch (err) {
        setAddProfileError(err instanceof Error ? err.message : String(err));
      } finally {
        setAddingProfile(false);
      }
      return;
    }

    // Local profile tab
    const cleanPath = addLocalPath.trim();
    const cleanContent = addLocalContent.trim();
    if (addProfileLocalMode === 'file' && !cleanPath) {
      setAddProfileError(
        t('proxy.profile.pathRequired', '请输入本地 .json 或 .jsonc 文件路径', 'Enter a local .json or .jsonc file path'),
      );
      return;
    }
    if (addProfileLocalMode === 'content' && !cleanContent) {
      setAddProfileError(
        t('proxy.profile.contentRequired', '请粘贴或输入 sing-box JSON 配置内容', 'Paste or enter sing-box JSON config content'),
      );
      return;
    }

    setAddingProfile(true);
    try {
      const created = await api.createManagedProfile({
        type: 'local',
        name: addProfileName.trim() || undefined,
        sourcePath: addProfileLocalMode === 'file' ? cleanPath : undefined,
        content: addProfileLocalMode === 'content' ? cleanContent : undefined,
      });
      const updatedList = await api.listExternalProfiles();
      setExternalProfiles(updatedList);
      const nextStatus = await api.selectProfile('external_file', created.id);
      applyStatus(nextStatus);
      if (nextStatus.running) {
        await syncGroups();
      }
      setAddProfileOpen(false);
    } catch (err) {
      setAddProfileError(err instanceof Error ? err.message : String(err));
    } finally {
      setAddingProfile(false);
    }
  };

  const handleOpenEditProfile = async (profile: ExternalProxyProfile) => {
    setEditProfileTarget(profile);
    setEditProfileName(profile.name);
    setEditProfileRemoteUrl(profile.remoteUrl ?? '');
    setEditProfileAutoUpdate(profile.autoUpdate ?? true);
    setEditProfileInterval(String(Math.max(15, profile.autoUpdateIntervalMinutes ?? 60)));
    setEditProfileContent('');
    setEditProfileError('');
    setEditProfileLoading(true);
    try {
      const content = await api.getProfileContent(profile.id);
      setEditProfileContent(content);
    } catch (err) {
      setEditProfileError(err instanceof Error ? err.message : String(err));
    } finally {
      setEditProfileLoading(false);
    }
  };

  const handleSaveEditProfile = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editProfileTarget) return;
    const trimmedName = editProfileName.trim();
    if (!trimmedName) {
      setEditProfileError(t('proxy.profile.nameRequired', '请输入配置名称', 'Profile name is required'));
      return;
    }
    setEditProfileError('');
    setEditProfileSaving(true);
    try {
      const isRemote = editProfileTarget.type === 'remote';
      const parsedInterval = Number.parseInt(editProfileInterval, 10);
      await api.updateManagedProfile({
        id: editProfileTarget.id,
        name: trimmedName,
        remoteUrl: isRemote ? editProfileRemoteUrl.trim() : undefined,
        autoUpdate: isRemote ? editProfileAutoUpdate : undefined,
        autoUpdateIntervalMinutes: isRemote
          ? Number.isFinite(parsedInterval)
            ? Math.max(15, parsedInterval)
            : 60
          : undefined,
        content: !isRemote ? editProfileContent : undefined,
      });
      const [updatedList, nextStatus] = await Promise.all([
        api.listExternalProfiles(),
        api.getStatus(),
      ]);
      setExternalProfiles(updatedList);
      applyStatus(nextStatus);
      if (nextStatus.running) {
        await syncGroups();
      }
      setEditProfileTarget(null);
    } catch (err) {
      setEditProfileError(err instanceof Error ? err.message : String(err));
    } finally {
      setEditProfileSaving(false);
    }
  };

  const handleRefreshBuiltinProfile = async () => {
    setActionError('');
    setRefreshingBuiltin(true);
    try {
      const next = api.refreshBuiltinProfile
        ? await api.refreshBuiltinProfile(status.activeProfileId)
        : await api.reload();
      applyStatus(next);
      if (next.running) {
        await syncGroups();
      }
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    } finally {
      setRefreshingBuiltin(false);
    }
  };

  const handleOpenEditBuiltinProfile = () => {
    setEditBuiltinAutoUpdate(Boolean(status.activeProfileAutoUpdate));
    setEditBuiltinInterval(String(Math.max(15, status.activeProfileAutoUpdateInterval ?? 60)));
    setEditBuiltinError('');
    setEditBuiltinOpen(true);
  };

  const handleSaveEditBuiltinProfile = async (e: React.FormEvent) => {
    e.preventDefault();
    setEditBuiltinError('');
    const parsedInterval = Number.parseInt(editBuiltinInterval, 10);
    const intervalMinutes = Number.isFinite(parsedInterval) ? Math.max(15, parsedInterval) : 60;
    setEditBuiltinSaving(true);
    try {
      if (api.updateBuiltinProfileSettings) {
        const next = await api.updateBuiltinProfileSettings(
          status.activeProfileId,
          editBuiltinAutoUpdate,
          intervalMinutes,
        );
        applyStatus(next);
      }
      setEditBuiltinOpen(false);
    } catch (err) {
      setEditBuiltinError(err instanceof Error ? err.message : String(err));
    } finally {
      setEditBuiltinSaving(false);
    }
  };

  const handleRefreshRemoteProfile = async (id: string) => {
    setActionError('');
    setRefreshingProfileId(id);
    try {
      await api.refreshRemoteProfile(id);
      const [updatedList, nextStatus] = await Promise.all([
        api.listExternalProfiles(),
        api.getStatus(),
      ]);
      setExternalProfiles(updatedList);
      applyStatus(nextStatus);
      if (nextStatus.running) {
        await syncGroups();
      }
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    } finally {
      setRefreshingProfileId(null);
    }
  };

  const handleImportLocalKernelSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleanPath = importKernelPath.trim();
    if (!cleanPath) {
      setImportKernelError(
        t('proxy.kernel.pathRequired', '请输入本地 sing-box 可执行文件路径', 'Enter path to local sing-box binary'),
      );
      return;
    }
    setImportKernelError('');
    setImportingKernel(true);
    try {
      const next = await api.importLocalKernel(cleanPath);
      applyStatus(next);
      setImportKernelOpen(false);
      setImportKernelPath('');
    } catch (err) {
      setImportKernelError(err instanceof Error ? err.message : String(err));
    } finally {
      setImportingKernel(false);
    }
  };

  const handlePickExternalFile = async () => {
    if (!api.pickLocalFile) return;
    setAddProfileError('');
    try {
      const picked = await api.pickLocalFile({
        title: t('proxy.profile.pickFile', '选择 sing-box JSON/JSONC 配置', 'Select sing-box JSON/JSONC file'),
        filters: ['*.json', '*.jsonc'],
      });
      if (picked) setAddLocalPath(picked);
    } catch (err) {
      setAddProfileError(err instanceof Error ? err.message : String(err));
    }
  };

  const handlePickKernelFile = async () => {
    if (!api.pickLocalFile) return;
    setImportKernelError('');
    try {
      const picked = await api.pickLocalFile({
        title: t('proxy.kernel.pickBinary', '选择 sing-box 二进制文件', 'Select sing-box binary'),
        filters: ['sing-box.exe', 'sing-box', '*'],
      });
      if (picked) setImportKernelPath(picked);
    } catch (err) {
      setImportKernelError(err instanceof Error ? err.message : String(err));
    }
  };

  const effectiveSimulateRoute = onSimulateRoute ?? api.simulateRoute;

  const handleRefreshGroupsView = useCallback(
    () => refreshActiveViewData('groups'),
    [refreshActiveViewData],
  );
  const handleSelectGroupNode = useCallback(
    async (groupName: string, nodeName: string) => {
      setActionError('');
      try {
        const updated = await api.selectGroupNode(groupName, nodeName);
        setGroups(updated);
      } catch (err) {
        setActionError(err instanceof Error ? err.message : String(err));
      }
    },
    [api],
  );
  const handleTestNodeDelay = useCallback(
    async (nodeName: string) => {
      setActionError('');
      try {
        const rtt = await api.testNodeDelay(nodeName);
        setGroups((prev) =>
          prev.map((g) => ({
            ...g,
            nodes: g.nodes.map((n) => (n.name === nodeName ? { ...n, delayMs: rtt } : n)),
          })),
        );
      } catch (err) {
        setActionError(err instanceof Error ? err.message : String(err));
      }
    },
    [api],
  );
  const handleTestGroupDelay = useCallback(
    async (groupName: string) => {
      setActionError('');
      try {
        const delays = await api.testGroupDelay(groupName);
        setGroups((prev) =>
          prev.map((g) =>
            g.name !== groupName
              ? g
              : {
                  ...g,
                  nodes: g.nodes.map((n) =>
                    typeof delays[n.name] === 'number' ? { ...n, delayMs: delays[n.name] } : n,
                  ),
                },
          ),
        );
      } catch (err) {
        setActionError(err instanceof Error ? err.message : String(err));
      }
    },
    [api],
  );
  const handleToggleConnPause = useCallback(() => {
    setConnPaused((v) => !v);
  }, []);
  const handleCloseConnection = useCallback(
    async (id: string) => {
      setActionError('');
      try {
        await api.closeConnection(id);
        const snap = await api.getConnections();
        setConnections(snap);
      } catch (err) {
        setActionError(err instanceof Error ? err.message : String(err));
      }
    },
    [api],
  );
  const handleCloseAllConnections = useCallback(async () => {
    setActionError('');
    try {
      await api.closeAllConnections();
      const snap = await api.getConnections();
      setConnections(snap);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    }
  }, [api]);
  const handleRefreshRulesView = useCallback(
    () => refreshActiveViewData('rules'),
    [refreshActiveViewData],
  );
  const handleChangeLogLevel = useCallback((lv: ProxyLogLevel) => {
    setLogLevel(lv);
  }, []);
  const handleClearLogs = useCallback(async () => {
    setActionError('');
    try {
      logBufferActionsRef.current?.clear();
      await api.clearLogs();
      setLogs([]);
      setLogSeq((v) => v + 1);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    }
  }, [api]);
  const handleRunConnectivityChecks = useCallback(() => api.runConnectivityChecks(), [api]);
  const handleRunStunTest = useCallback(
    (server?: string) => api.runStunTest(server),
    [api],
  );
  const visibleStatusError =
    status.lastError && status.lastError !== dismissedLastError ? status.lastError : '';
  const runtimeErrorText = actionError || visibleStatusError;
  const portConflict = isPortConflictError(runtimeErrorText);
  const normalizedCoreVer = normalizeKernelVersion(status.kernelVersion);

  const isTransitioning =
    status.state === 'starting' || status.state === 'stopping' || busyAction === 'toggle';
  const canStart = status.kernelInstalled && totalProfilesCount > 0;
  const toggleDisabled = isTransitioning || (!status.running && !canStart);

  return (
    <div
      className="flex h-full min-h-0 w-full min-w-0 flex-1 overflow-hidden bg-[var(--rh-bg-canvas)] [container-type:inline-size]"
      data-testid="proxy-workbench"
    >
      <div
        className="flex h-full min-h-0 w-full min-w-0 flex-1 flex-col overflow-hidden @[640px]:flex-row"
        data-testid="proxy-workbench-layout"
      >
        {/* Left 192px SFW Sub-Sidebar (dynamic tabs based on running & hasGroups) */}
        <aside
          aria-label={t('proxy.sidebar.aria', '本机代理导航', 'Local Proxy Navigation')}
          className="flex shrink-0 flex-col justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2.5 @[640px]:w-[192px] @[640px]:min-w-[192px] @[640px]:border-r @[640px]:border-b-0 @[640px]:px-3 @[640px]:pt-4 @[640px]:pb-3.5"
          data-testid="proxy-sidebar"
        >
          <div className="flex flex-col gap-2 @[640px]:gap-3">
            <div className="flex items-center justify-between gap-2 px-1.5 @[640px]:flex-col @[640px]:items-stretch @[640px]:gap-1 @[640px]:px-2.5">
              <div className="flex items-center justify-between gap-2">
                <h1 className="m-0 text-[14.5px] leading-tight font-semibold tracking-[-0.01em] text-[var(--rh-text-primary)]">
                  {t('proxy.sidebar.title', '本机代理', 'Local Proxy')}
                </h1>
                <Badge
                  variant={status.running ? 'success' : status.state === 'error' ? 'danger' : 'neutral'}
                  data-testid="proxy-sidebar-state-badge"
                >
                  {status.running
                    ? t('proxy.state.running', '运行中', 'Running')
                    : status.state === 'error'
                      ? t('proxy.state.error', '异常', 'Error')
                      : t('proxy.state.stopped', '已停止', 'Stopped')}
                </Badge>
              </div>
              <div className="flex items-center gap-1.5 text-[11.5px] text-[var(--rh-text-muted)]">
                <span>{t('proxy.sidebar.kernelLabel', '内核', 'Core')}</span>
                <span className="mono truncate" data-testid="proxy-sidebar-kernel-ver">
                  {status.kernelInstalled
                    ? safeMonoAscii(`sing-box ${normalizedCoreVer || 'ok'}`)
                    : 'sing-box missing'}
                </span>
                <span
                  aria-hidden="true"
                  className={
                    status.running
                      ? 'inline-block h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--rh-success)]'
                      : 'inline-block h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--rh-text-muted)]/50'
                  }
                />
              </div>
            </div>

            <nav
              role="tablist"
              aria-label={t('proxy.sidebar.viewsAria', '本机代理视图', 'Local Proxy Views')}
              className="flex flex-row flex-wrap gap-1 @[640px]:flex-col @[640px]:gap-0.5"
              data-testid="proxy-subnav"
              onKeyDown={(e) => {
                const keys = ['ArrowDown', 'ArrowUp', 'ArrowRight', 'ArrowLeft', 'Home', 'End'];
                if (!keys.includes(e.key)) return;
                const idx = navItems.findIndex((item) => item.id === activeView);
                if (idx < 0) return;
                e.preventDefault();
                let nextIdx = idx;
                if (e.key === 'ArrowDown' || e.key === 'ArrowRight') {
                  nextIdx = (idx + 1) % navItems.length;
                } else if (e.key === 'ArrowUp' || e.key === 'ArrowLeft') {
                  nextIdx = (idx - 1 + navItems.length) % navItems.length;
                } else if (e.key === 'Home') {
                  nextIdx = 0;
                } else if (e.key === 'End') {
                  nextIdx = navItems.length - 1;
                }
                const nextItem = navItems[nextIdx];
                setActiveView(nextItem.id);
                navTabRefs.current[nextItem.id]?.focus();
              }}
            >
              {navItems.map((item) => {
                const Icon = item.icon;
                const isActive = activeView === item.id;
                return (
                  <button
                    key={item.id}
                    ref={(el) => {
                      navTabRefs.current[item.id] = el;
                    }}
                    id={`proxy-tab-${item.id}`}
                    type="button"
                    role="tab"
                    aria-selected={isActive}
                    aria-controls={`proxy-tabpanel-${item.id}`}
                    tabIndex={isActive ? 0 : -1}
                    data-testid={`proxy-nav-${item.id}`}
                    onClick={() => setActiveView(item.id)}
                    className={
                      isActive
                        ? 'flex h-8 cursor-pointer items-center gap-2 rounded-[var(--rh-radius-md)] bg-[var(--rh-bg-muted)] px-2.5 text-left text-[13px] font-semibold text-[var(--rh-text-primary)] transition-colors @[640px]:h-9 @[640px]:w-full @[640px]:px-3'
                        : 'flex h-8 cursor-pointer items-center gap-2 rounded-[var(--rh-radius-md)] bg-transparent px-2.5 text-left text-[13px] font-medium text-[var(--rh-text-secondary)] transition-colors hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)] @[640px]:h-9 @[640px]:w-full @[640px]:px-3'
                    }
                  >
                    <Icon className="h-3.5 w-3.5 shrink-0" />
                    <span className="truncate">{item.label}</span>
                  </button>
                );
              })}
            </nav>
          </div>

          {/* Bottom Anti-Loop SSH Guard Summary Chip */}
          <div
            className="hidden flex-col gap-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)] @[640px]:flex"
            data-testid="proxy-antiloop-chip"
          >
            <div className="flex items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
              <ShieldCheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
              <span className="truncate">
                {t('proxy.sidebar.antiLoopTitle', '防自环 SSH 守护', 'Anti-Loop SSH Guard')}
              </span>
            </div>
            <div className="flex items-center justify-between gap-1">
              <span>{t('proxy.sidebar.exemptHosts', '直连豁免主机', 'Direct hosts')}</span>
              <span className="mono text-[var(--rh-text-secondary)]">
                {status.antiLoopHostCount} IPs
              </span>
            </div>
            <div className="mono truncate text-[10.5px] text-[var(--rh-text-muted)]">
              {safeMonoAscii(status.mixedListen || `127.0.0.1:${status.mixedPort || 7897}`)}
            </div>
          </div>
        </aside>

        {/* Right Main Column with @container for responsive card stacking */}
        <div className="flex min-h-0 min-w-0 flex-1 flex-col bg-[var(--rh-bg-canvas)] [container-type:inline-size]">
          {/* Top 44px Authentic SFW Header */}
          <header
            className="flex min-h-[44px] shrink-0 flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-4 py-1.5"
            data-testid="proxy-header"
          >
            <div className="flex min-w-0 items-center gap-2.5">
              <button
                type="button"
                disabled={toggleDisabled}
                aria-busy={isTransitioning ? 'true' : undefined}
                data-testid="proxy-toggle-btn"
                title={
                  isTransitioning
                    ? t('proxy.header.transitioning', '正在切换内核状态...', 'Updating core state...')
                    : status.running
                      ? t('proxy.header.stopCore', '停止 sing-box 内核', 'Stop sing-box core')
                      : t('proxy.header.startCore', '启动 sing-box 内核', 'Start sing-box core')
                }
                aria-label={
                  isTransitioning
                    ? t('proxy.header.transitioning', '正在切换内核状态...', 'Updating core state...')
                    : status.running
                      ? t('proxy.header.stopCore', '停止 sing-box 内核', 'Stop sing-box core')
                      : t('proxy.header.startCore', '启动 sing-box 内核', 'Start sing-box core')
                }
                onClick={() => void handleToggleRunning()}
                className={
                  isTransitioning
                    ? 'inline-flex h-[30px] w-[30px] cursor-default items-center justify-center rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-muted)] text-[var(--rh-text-secondary)]'
                    : status.running
                      ? 'inline-flex h-[30px] cursor-pointer items-center gap-2 rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-muted)] px-2.5 text-[12px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-border-strong)] hover:text-[var(--rh-text-primary)] disabled:opacity-50'
                      : 'inline-flex h-[30px] w-[30px] cursor-pointer items-center justify-center rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-muted)] text-[var(--rh-text-primary)] transition-colors hover:border-[var(--rh-border-strong)] hover:bg-[var(--rh-bg-subtle)] disabled:cursor-not-allowed disabled:opacity-45'
                }
              >
                {isTransitioning ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" data-testid="proxy-toggle-spinner" />
                ) : status.running ? (
                  <>
                    <ProxyUptimeClock running={status.running} anchor={uptimeAnchor} />
                    <SquareIcon className="h-2.5 w-2.5 fill-current" />
                  </>
                ) : (
                  <PlayIcon className="h-3.5 w-3.5 fill-current" />
                )}
              </button>

              <h2
                className="m-0 truncate text-[14px] font-semibold text-[var(--rh-text-primary)]"
                data-testid="proxy-header-title"
              >
                {currentNav.headerTitle}
              </h2>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {status.running && (
                <div className="flex items-center gap-1.5 text-[12px] text-[var(--rh-text-secondary)]">
                  <span>{t('proxy.header.sysProxy', '系统代理', 'System Proxy')}</span>
                  <Switch
                    checked={status.systemProxyEnabled}
                    disabled={busyAction === 'sysproxy'}
                    aria-label={t('proxy.header.sysProxyAria', '快捷系统代理开关', 'Quick system proxy switch')}
                    data-testid="proxy-header-sysproxy-switch"
                    onCheckedChange={(checked) => void handleToggleSysProxy(checked)}
                  />
                </div>
              )}

              {status.running && (
                <Button
                  size="sm"
                  variant="default"
                  disabled={busyAction === 'reload'}
                  data-testid="proxy-reload-btn"
                  onClick={() => void handleReload()}
                >
                  <RefreshCwIcon className={busyAction === 'reload' ? 'h-3.5 w-3.5 animate-spin' : 'h-3.5 w-3.5'} />
                  <span>{t('proxy.header.reload', '重载配置', 'Reload')}</span>
                </Button>
              )}

              {activeView === 'overview' && status.running && (
                <Button
                  size="icon"
                  variant="ghost"
                  title={t('proxy.dashboardItems.title', '仪表项目', 'Dashboard Items')}
                  aria-label={t('proxy.dashboardItems.title', '仪表项目', 'Dashboard Items')}
                  data-testid="proxy-dashboard-items-btn"
                  onClick={() => setDashboardItemsOpen(true)}
                >
                  <SlidersHorizontalIcon className="h-4 w-4" />
                </Button>
              )}

              {onOpenGlobalProxySettings && (
                <Button
                  size="sm"
                  variant="ghost"
                  data-testid="proxy-open-settings-btn"
                  onClick={onOpenGlobalProxySettings}
                >
                  <span>{t('proxy.header.settings', '代理设置', 'Proxy Settings')}</span>
                  <ExternalLinkIcon className="h-3 w-3" />
                </Button>
              )}
            </div>
          </header>

          {/* Scrollable Content Canvas */}
          <main className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-4 py-4 @[640px]:px-6 @[640px]:py-5">
            <div className="mx-auto flex w-full max-w-[880px] min-w-0 flex-col gap-3.5">
              {/* Missing Kernel Actionable Banner */}
              {!status.kernelInstalled && (
                <Alert variant="warning" data-testid="proxy-missing-kernel-banner">
                  <div className="flex min-w-0 flex-1 flex-col gap-2">
                    <div className="flex items-center gap-2">
                      <AlertTriangleIcon className="h-4 w-4 shrink-0 text-[var(--rh-warning)]" />
                      <AlertTitle>
                        {t(
                          'proxy.banner.missingKernelTitle',
                          '尚未安装托管 sing-box 内核',
                          'Managed sing-box kernel not installed',
                        )}
                      </AlertTitle>
                    </div>
                    <AlertDescription>
                      {t(
                        'proxy.banner.missingKernelDesc',
                        '一键下载官方 SHA-256 校验版内核，或手动导入本地 sing-box 二进制文件以启用本机代理。',
                        'Download the official SHA-256 verified binary in one click, or import a local sing-box executable to start local proxy.',
                      )}
                    </AlertDescription>
                    {downloadProgress && downloadProgress.active && (
                      <div className="flex flex-col gap-1 pt-1" data-testid="proxy-kernel-download-progress">
                        <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-secondary)]">
                          <span>
                            {t('proxy.kernel.downloading', '正在下载并校验内核...', 'Downloading & verifying kernel...')}
                          </span>
                          <span className="mono">
                            {downloadProgress.percent}%
                            {downloadProgress.totalBytes > 0
                              ? ` (${formatBytesAscii(downloadProgress.downloadedBytes)} / ${formatBytesAscii(downloadProgress.totalBytes)})`
                              : ''}
                          </span>
                        </div>
                        <Progress value={downloadProgress.percent} aria-label="Kernel download progress" />
                      </div>
                    )}
                  </div>
                  <AlertAction className="shrink-0 flex-wrap">
                    {downloadProgress && downloadProgress.active ? (
                      <Button
                        size="sm"
                        variant="danger"
                        data-testid="proxy-banner-cancel-download"
                        onClick={() => void handleCancelDownload()}
                      >
                        <XIcon className="h-3.5 w-3.5" />
                        <span>{t('proxy.common.cancel', '取消', 'Cancel')}</span>
                      </Button>
                    ) : (
                      <>
                        <Button
                          size="sm"
                          variant="primary"
                          disabled={busyAction === 'download'}
                          data-testid="proxy-banner-download-kernel"
                          onClick={() => void handleDownloadKernel()}
                        >
                          <DownloadIcon className="h-3.5 w-3.5" />
                          <span>{t('proxy.banner.downloadBtn', '一键下载内核', 'Download Kernel')}</span>
                        </Button>
                        <Button
                          size="sm"
                          variant="default"
                          data-testid="proxy-banner-import-kernel"
                          onClick={() => setImportKernelOpen(true)}
                        >
                          <UploadIcon className="h-3.5 w-3.5" />
                          <span>{t('proxy.banner.importBtn', '导入本地二进制', 'Import Local Binary')}</span>
                        </Button>
                      </>
                    )}
                  </AlertAction>
                </Alert>
              )}

              {/* Runtime / Port Conflict Alert Banner */}
              {runtimeErrorText && (
                <Alert variant="danger" data-testid="proxy-error-banner">
                  <div className="flex min-w-0 flex-1 flex-col gap-1">
                    <AlertTitle>
                      {portConflict
                        ? t('proxy.banner.portConflictTitle', '本地 Mixed 监听端口已被占用', 'Local Mixed Port Conflict')
                        : t('proxy.banner.runtimeErrorTitle', '代理运行异常', 'Proxy Runtime Error')}
                    </AlertTitle>
                    <AlertDescription>
                      <span className={isPureAscii(runtimeErrorText) ? 'mono break-all' : 'break-all'}>
                        {isPureAscii(runtimeErrorText) ? safeMonoAscii(runtimeErrorText) : runtimeErrorText}
                      </span>
                    </AlertDescription>
                  </div>
                  <AlertAction>
                    {portConflict && onOpenGlobalProxySettings && (
                      <Button size="xs" variant="default" onClick={onOpenGlobalProxySettings}>
                        <span>{t('proxy.banner.changePort', '修改端口', 'Change Port')}</span>
                      </Button>
                    )}
                    <Button
                      size="xs"
                      variant="ghost"
                      aria-label={t('proxy.common.dismiss', '关闭提示', 'Dismiss')}
                      data-testid="proxy-error-dismiss"
                      onClick={() => {
                        setActionError('');
                        if (status.lastError) {
                          setDismissedLastError(status.lastError);
                        }
                      }}
                    >
                      <XIcon className="h-3.5 w-3.5" />
                    </Button>
                  </AlertAction>
                </Alert>
              )}

              {/* Active Sub-View */}
              <div
                role="tabpanel"
                id={`proxy-tabpanel-${activeView}`}
                aria-labelledby={`proxy-tab-${activeView}`}
              >
                {activeView === 'overview' && (
                  <ProxyOverviewView
                    locale={locale}
                    status={status}
                    serviceStatus={serviceStatus}
                    subscriptionProfiles={subscriptionProfiles}
                    externalProfiles={externalProfiles}
                    dashboardCards={dashboardCards}
                    busyAction={busyAction}
                    refreshingProfileId={refreshingProfileId}
                    refreshingBuiltin={refreshingBuiltin}
                    onSelectMode={handleSetMode}
                    onSelectProfile={handleSelectProfile}
                    onToggleSystemProxy={handleToggleSysProxy}
                    onToggleTunMode={handleToggleTunMode}
                    onInstallCoreService={() => handleInstallCoreService(false)}
                    onOpenAddProfile={openAddProfileDialog}
                    onRefreshBuiltinProfile={handleRefreshBuiltinProfile}
                    onOpenEditBuiltinProfile={handleOpenEditBuiltinProfile}
                    onEditExternalProfile={(profile) => void handleOpenEditProfile(profile)}
                    onRefreshRemoteProfile={(id) => void handleRefreshRemoteProfile(id)}
                    onDeleteExternalProfile={async (id) => {
                      setActionError('');
                      try {
                        await api.deleteExternalProfile(id);
                        const nextList = await api.listExternalProfiles();
                        setExternalProfiles(nextList);
                        if (status.activeSourceKind === 'external_file' && status.activeProfileId === id) {
                          if (subscriptionProfiles[0]) {
                            const nextStatus = await api.selectProfile(
                              'subscription_profile',
                              subscriptionProfiles[0].id,
                            );
                            applyStatus(nextStatus);
                          } else if (nextList[0]) {
                            const nextStatus = await api.selectProfile('external_file', nextList[0].id);
                            applyStatus(nextStatus);
                          } else {
                            const nextStatus = await api.getStatus();
                            applyStatus(nextStatus);
                          }
                        } else {
                          const nextStatus = await api.getStatus();
                          applyStatus(nextStatus);
                        }
                      } catch (err) {
                        setActionError(err instanceof Error ? err.message : String(err));
                      }
                    }}
                    onEditRoutingPolicy={onEditRoutingPolicy}
                  />
                )}

                {activeView === 'groups' && status.running && (
                  <ProxyGroupsView
                    locale={locale}
                    groups={groups}
                    loading={loadingSubView}
                    onRefresh={handleRefreshGroupsView}
                    onSelectNode={handleSelectGroupNode}
                    onTestNode={handleTestNodeDelay}
                    onTestGroup={handleTestGroupDelay}
                    onJumpToHost={onJumpToHost}
                  />
                )}

                {activeView === 'connections' && status.running && (
                  <ProxyConnectionsView
                    locale={locale}
                    snapshot={connections}
                    paused={connPaused}
                    onTogglePause={handleToggleConnPause}
                    onCloseConnection={handleCloseConnection}
                    onCloseAllConnections={handleCloseAllConnections}
                  />
                )}

                {activeView === 'rules' && status.running && (
                  <ProxyRulesView
                    locale={locale}
                    rules={rules}
                    loading={loadingSubView}
                    onRefresh={handleRefreshRulesView}
                  />
                )}

                {activeView === 'logs' && (
                  <ProxyLogsView
                    locale={locale}
                    logs={logs}
                    logSeq={logSeq}
                    level={logLevel}
                    onChangeLevel={handleChangeLogLevel}
                    onClearLogs={handleClearLogs}
                  />
                )}

                {activeView === 'tools' && (
                  <ProxyToolsView
                    locale={locale}
                    status={status}
                    routingProfileId={activeRoutingProfileId}
                    onRunConnectivityChecks={handleRunConnectivityChecks}
                    onRunStunTest={handleRunStunTest}
                    onSimulateRoute={effectiveSimulateRoute}
                  />
                )}
              </div>
            </div>
          </main>
        </div>
      </div>

      {/* Dialog: Dashboard Items (仪表项目) */}
      <Dialog open={dashboardItemsOpen} onOpenChange={setDashboardItemsOpen}>
        <DialogPopup
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="proxy-dashboard-items-dialog"
        >
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <SlidersHorizontalIcon className="h-4 w-4 text-[var(--rh-primary)]" />
              <span>{t('proxy.dashboardItems.title', '仪表项目', 'Dashboard Items')}</span>
            </DialogTitle>
            <DialogDescription>
              {t(
                'proxy.dashboardItems.desc',
                '控制概述页显示的卡片及其排序；配置卡片始终固定可见。',
                'Toggle visibility and order of Overview cards; the Profile card stays pinned.',
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-1.5 px-4 py-3">
            {dashboardCards.map((card, idx) => {
              const isPermanent = card.id === 'profile';
              return (
                <div
                  key={card.id}
                  data-testid={`proxy-dash-item-${card.id}`}
                  className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12.5px]"
                >
                  <div className="flex items-center gap-2">
                    <div className="flex items-center gap-0.5">
                      <Button
                        size="icon"
                        variant="ghost"
                        disabled={idx === 0}
                        aria-label={t('proxy.dashboardItems.moveUp', '上移', 'Move up')}
                        data-testid={`proxy-dash-up-${card.id}`}
                        className="h-6 w-6"
                        onClick={() => handleMoveDashboardCard(idx, -1)}
                      >
                        <ChevronUpIcon className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        disabled={idx === dashboardCards.length - 1}
                        aria-label={t('proxy.dashboardItems.moveDown', '下移', 'Move down')}
                        data-testid={`proxy-dash-down-${card.id}`}
                        className="h-6 w-6"
                        onClick={() => handleMoveDashboardCard(idx, 1)}
                      >
                        <ChevronDownIcon className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                    <span className="font-medium text-[var(--rh-text-primary)]">
                      {dashboardCardLabel(card.id)}
                    </span>
                    {isPermanent && (
                      <Badge variant="neutral">
                        {t('proxy.dashboardItems.pinned', '固定', 'Pinned')}
                      </Badge>
                    )}
                  </div>
                  <Switch
                    checked={isPermanent ? true : card.enabled}
                    disabled={isPermanent}
                    aria-label={dashboardCardLabel(card.id)}
                    data-testid={`proxy-dash-toggle-${card.id}`}
                    onCheckedChange={(checked) => handleToggleDashboardCard(card.id, checked)}
                  />
                </div>
              );
            })}
          </div>
          <DialogFooter>
            <Button
              size="sm"
              variant="outline"
              data-testid="proxy-dash-reset-btn"
              onClick={handleResetDashboardCards}
            >
              <RotateCcwIcon className="h-3.5 w-3.5" />
              <span>{t('proxy.dashboardItems.reset', '恢复默认', 'Reset Default')}</span>
            </Button>
            <Button size="sm" variant="primary" onClick={() => setDashboardItemsOpen(false)}>
              {t('proxy.common.done', '完成', 'Done')}
            </Button>
          </DialogFooter>
        </DialogPopup>
      </Dialog>

      {/* Dialog: New / Import Managed sing-box Profile (Remote URL + Local File/JSON) */}
      <Dialog open={addProfileOpen} onOpenChange={setAddProfileOpen}>
        <DialogPopup
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="proxy-add-profile-dialog"
        >
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <FileCodeIcon className="h-4 w-4 text-[var(--rh-primary)]" />
              <span>{t('proxy.profile.addDialogTitle', '新建 / 导入 sing-box 配置', 'New / Import sing-box Profile')}</span>
            </DialogTitle>
            <DialogDescription>
              {t(
                'proxy.profile.addDialogDesc',
                '支持远程订阅 URL 自动更新或导入/编写本地 JSON 配置，保存前将执行 sing-box 语法校验。',
                'Supports auto-updating Remote URL configs or local JSON files/content, validated with sing-box check before saving.',
              )}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleAddProfileSubmit(e)}>
            <div className="flex flex-col gap-3 px-4 py-3">
              {/* Type Tabs: Remote URL vs Local File */}
              <div
                className="grid grid-cols-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
                role="tablist"
              >
                <button
                  type="button"
                  role="tab"
                  aria-selected={addProfileTab === 'remote'}
                  data-testid="proxy-add-tab-remote"
                  onClick={() => {
                    setAddProfileTab('remote');
                    setAddProfileError('');
                  }}
                  className={
                    addProfileTab === 'remote'
                      ? 'flex h-8 cursor-pointer items-center justify-center gap-1.5 rounded-[6px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[12.5px] font-semibold text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-card)]'
                      : 'flex h-8 cursor-pointer items-center justify-center gap-1.5 rounded-[6px] border border-transparent text-[12.5px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                  }
                >
                  <GlobeIcon className="h-3.5 w-3.5" />
                  <span>{t('proxy.profile.tabRemote', '远程 URL', 'Remote URL')}</span>
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={addProfileTab === 'local'}
                  data-testid="proxy-add-tab-local"
                  onClick={() => {
                    setAddProfileTab('local');
                    setAddProfileError('');
                  }}
                  className={
                    addProfileTab === 'local'
                      ? 'flex h-8 cursor-pointer items-center justify-center gap-1.5 rounded-[6px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[12.5px] font-semibold text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-card)]'
                      : 'flex h-8 cursor-pointer items-center justify-center gap-1.5 rounded-[6px] border border-transparent text-[12.5px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                  }
                >
                  <FileCodeIcon className="h-3.5 w-3.5" />
                  <span>{t('proxy.profile.tabLocal', '本地文件', 'Local File')}</span>
                </button>
              </div>

              <div className="flex flex-col gap-1">
                <label
                  htmlFor="proxy-add-profile-name-input"
                  className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                >
                  {t('proxy.profile.nameLabel', '配置名称（可选）', 'Profile Name (optional)')}
                </label>
                <Input
                  id="proxy-add-profile-name-input"
                  value={addProfileName}
                  onChange={(e) => setAddProfileName(e.target.value)}
                  placeholder={
                    addProfileTab === 'remote'
                      ? t('proxy.profile.nameAutoPlaceholder', '留空自动从 URL 提取', 'Leave blank to derive from URL')
                      : 'my-singbox.json'
                  }
                  data-testid="proxy-add-name"
                />
              </div>

              {addProfileTab === 'remote' ? (
                <>
                  <div className="flex flex-col gap-1">
                    <label
                      htmlFor="proxy-add-remote-url-input"
                      className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                    >
                      {t('proxy.profile.remoteUrlLabel', '远程配置 URL', 'Remote Config URL')}
                    </label>
                    <Input
                      id="proxy-add-remote-url-input"
                      value={addRemoteUrl}
                      onChange={(e) => setAddRemoteUrl(e.target.value)}
                      placeholder="https://example.com/sing-box.json"
                      data-testid="proxy-add-remote-url"
                    />
                  </div>
                  <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2">
                    <span className="text-[12.5px] text-[var(--rh-text-primary)]">
                      {t('proxy.profile.autoUpdate', '自动更新', 'Auto Update')}
                    </span>
                    <Switch
                      checked={addAutoUpdate}
                      aria-label={t('proxy.profile.autoUpdate', '自动更新', 'Auto Update')}
                      data-testid="proxy-add-auto-update"
                      onCheckedChange={setAddAutoUpdate}
                    />
                  </div>
                  {addAutoUpdate && (
                    <div className="flex flex-col gap-1">
                      <label
                        htmlFor="proxy-add-interval-input"
                        className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                      >
                        {t('proxy.profile.intervalLabel', '更新间隔（分钟，最小 15）', 'Update Interval (minutes, min 15)')}
                      </label>
                      <Input
                        id="proxy-add-interval-input"
                        type="number"
                        min={15}
                        value={addAutoUpdateInterval}
                        onChange={(e) => setAddAutoUpdateInterval(e.target.value)}
                        data-testid="proxy-add-interval"
                      />
                    </div>
                  )}
                </>
              ) : (
                <>
                  <div className="flex items-center gap-2">
                    <Button
                      size="xs"
                      variant={addProfileLocalMode === 'file' ? 'primary' : 'default'}
                      data-testid="proxy-add-local-mode-file"
                      onClick={() => setAddProfileLocalMode('file')}
                    >
                      {t('proxy.profile.pickLocalMode', '选择本地文件', 'Choose Local File')}
                    </Button>
                    <Button
                      size="xs"
                      variant={addProfileLocalMode === 'content' ? 'primary' : 'default'}
                      data-testid="proxy-add-local-mode-content"
                      onClick={() => setAddProfileLocalMode('content')}
                    >
                      {t('proxy.profile.pasteJsonMode', '粘贴/编辑 JSON 内容', 'Paste / Edit JSON')}
                    </Button>
                  </div>

                  {addProfileLocalMode === 'file' ? (
                    <div className="flex flex-col gap-1">
                      <label
                        htmlFor="proxy-add-local-path-input"
                        className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                      >
                        {t('proxy.profile.pathLabel', '本地配置文件路径', 'Local File Path')}
                      </label>
                      <div className="flex items-center gap-2">
                        <Input
                          id="proxy-add-local-path-input"
                          value={addLocalPath}
                          onChange={(e) => setAddLocalPath(e.target.value)}
                          placeholder="C:/path/to/config.jsonc"
                          data-testid="proxy-add-local-path"
                          className="flex-1"
                        />
                        {api.pickLocalFile && (
                          <Button
                            size="default"
                            variant="default"
                            onClick={() => void handlePickExternalFile()}
                          >
                            <FolderOpenIcon className="h-3.5 w-3.5" />
                            <span>{t('proxy.common.browse', '浏览', 'Browse')}</span>
                          </Button>
                        )}
                      </div>
                    </div>
                  ) : (
                    <div className="flex flex-col gap-1">
                      <label
                        htmlFor="proxy-add-local-content-input"
                        className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                      >
                        {t('proxy.profile.jsonContentLabel', 'sing-box JSON 配置内容', 'sing-box JSON Content')}
                      </label>
                      <textarea
                        id="proxy-add-local-content-input"
                        rows={7}
                        value={addLocalContent}
                        onChange={(e) => setAddLocalContent(e.target.value)}
                        placeholder={'{\n  "outbounds": [{ "type": "direct", "tag": "direct" }]\n}'}
                        data-testid="proxy-add-local-content"
                        className="w-full rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 text-[12px] text-[var(--rh-text-primary)] outline-none focus-visible:border-[var(--rh-primary)]"
                      />
                    </div>
                  )}
                </>
              )}

              {addProfileError && (
                <div className="text-[12px] text-[var(--rh-danger)]" data-testid="proxy-add-profile-error">
                  {addProfileError}
                </div>
              )}
            </div>
            <DialogFooter>
              <Button size="sm" variant="outline" onClick={() => setAddProfileOpen(false)}>
                {t('proxy.common.cancel', '取消', 'Cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={addingProfile}
                data-testid="proxy-add-profile-submit"
              >
                {addingProfile && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                <span>
                  {addProfileTab === 'remote'
                    ? t('proxy.profile.confirmCreateRemote', '下载校验并启用', 'Fetch, Check & Activate')
                    : t('proxy.profile.confirmImport', '导入并切换', 'Import & Activate')}
                </span>
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      {/* Dialog: Edit Managed Profile Metadata & JSON Content */}
      <Dialog
        open={Boolean(editProfileTarget)}
        onOpenChange={(open) => {
          if (!open) setEditProfileTarget(null);
        }}
      >
        <DialogPopup
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="proxy-edit-profile-dialog"
        >
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <FileCodeIcon className="h-4 w-4 text-[var(--rh-primary)]" />
              <span>
                {editProfileTarget?.type === 'remote'
                  ? t('proxy.profile.editRemoteTitle', '编辑远程配置 / 查看 JSON', 'Edit Remote Profile / View JSON')
                  : t('proxy.profile.editLocalTitle', '编辑本地配置与 JSON', 'Edit Local Profile & JSON')}
              </span>
            </DialogTitle>
            <DialogDescription>
              {editProfileTarget?.type === 'remote'
                ? t(
                    'proxy.profile.editRemoteDesc',
                    '修改远程 URL 将立即重新拉取并校验缓存；下方 JSON 预览为只读。',
                    'Changing the remote URL immediately refetches and validates the cached JSON (read-only preview below).',
                  )
                : t(
                    'proxy.profile.editLocalDesc',
                    '保存前将自动运行 sing-box check 校验 JSON 合法性。',
                    'JSON changes are validated via sing-box check before saving.',
                  )}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleSaveEditProfile(e)}>
            <div className="flex flex-col gap-3 px-4 py-3">
              <div className="flex flex-col gap-1">
                <label
                  htmlFor="proxy-edit-profile-name-input"
                  className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                >
                  {t('proxy.profile.nameRequiredLabel', '配置名称', 'Profile Name')}
                </label>
                <Input
                  id="proxy-edit-profile-name-input"
                  value={editProfileName}
                  onChange={(e) => setEditProfileName(e.target.value)}
                  data-testid="proxy-edit-name"
                />
              </div>

              {editProfileTarget?.type === 'remote' && (
                <>
                  <div className="flex flex-col gap-1">
                    <label
                      htmlFor="proxy-edit-remote-url-input"
                      className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                    >
                      {t('proxy.profile.remoteUrlLabel', '远程配置 URL', 'Remote Config URL')}
                    </label>
                    <Input
                      id="proxy-edit-remote-url-input"
                      value={editProfileRemoteUrl}
                      onChange={(e) => setEditProfileRemoteUrl(e.target.value)}
                      data-testid="proxy-edit-remote-url"
                    />
                  </div>
                  <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2">
                    <span className="text-[12.5px] text-[var(--rh-text-primary)]">
                      {t('proxy.profile.autoUpdate', '自动更新', 'Auto Update')}
                    </span>
                    <Switch
                      checked={editProfileAutoUpdate}
                      aria-label={t('proxy.profile.autoUpdate', '自动更新', 'Auto Update')}
                      data-testid="proxy-edit-auto-update"
                      onCheckedChange={setEditProfileAutoUpdate}
                    />
                  </div>
                  {editProfileAutoUpdate && (
                    <div className="flex flex-col gap-1">
                      <label
                        htmlFor="proxy-edit-interval-input"
                        className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                      >
                        {t('proxy.profile.intervalLabel', '更新间隔（分钟，最小 15）', 'Update Interval (minutes, min 15)')}
                      </label>
                      <Input
                        id="proxy-edit-interval-input"
                        type="number"
                        min={15}
                        value={editProfileInterval}
                        onChange={(e) => setEditProfileInterval(e.target.value)}
                        data-testid="proxy-edit-interval"
                      />
                    </div>
                  )}
                </>
              )}

              <div className="flex flex-col gap-1">
                <label
                  htmlFor="proxy-edit-content-input"
                  className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                >
                  {editProfileTarget?.type === 'remote'
                    ? t('proxy.profile.cachedJsonReadonly', '缓存 JSON 内容（只读）', 'Cached JSON Content (read-only)')
                    : t('proxy.profile.jsonContentLabel', 'sing-box JSON 配置内容', 'sing-box JSON Content')}
                </label>
                {editProfileLoading ? (
                  <div className="flex h-32 items-center justify-center rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]">
                    <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-text-muted)]" />
                  </div>
                ) : (
                  <textarea
                    id="proxy-edit-content-input"
                    rows={8}
                    readOnly={editProfileTarget?.type === 'remote'}
                    value={editProfileContent}
                    onChange={(e) => setEditProfileContent(e.target.value)}
                    data-testid="proxy-edit-content"
                    className="w-full rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 text-[12px] text-[var(--rh-text-primary)] outline-none focus-visible:border-[var(--rh-primary)]"
                  />
                )}
              </div>

              {editProfileError && (
                <div className="text-[12px] text-[var(--rh-danger)]">{editProfileError}</div>
              )}
            </div>
            <DialogFooter>
              <Button size="sm" variant="outline" onClick={() => setEditProfileTarget(null)}>
                {t('proxy.common.cancel', '取消', 'Cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={editProfileSaving || editProfileLoading}
                data-testid="proxy-edit-profile-submit"
              >
                {editProfileSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                <span>{t('proxy.common.save', '保存', 'Save')}</span>
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      {/* Dialog: Edit Built-in Subscription Profile Settings (SFW-Style) */}
      <Dialog open={editBuiltinOpen} onOpenChange={setEditBuiltinOpen}>
        <DialogPopup
          className="max-w-[440px]"
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="proxy-edit-builtin-dialog"
        >
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <FileCodeIcon className="h-4 w-4 text-[var(--rh-primary)]" />
              <span>{t('proxy.profile.editBuiltinTitle', '编辑订阅配置', 'Edit Subscription Profile')}</span>
            </DialogTitle>
            <DialogDescription>
              {t(
                'proxy.profile.editBuiltinDesc',
                '管理内置订阅方案的自动更新策略，节点编辑不会自动打断当前运行。',
                'Configure auto-update settings for this built-in profile; node edits never interrupt the running proxy.',
              )}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleSaveEditBuiltinProfile(e)}>
            <div className="flex flex-col gap-3 px-4 py-3">
              <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12.5px]">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.profile.nameRequiredLabel', '配置名称', 'Profile Name')}
                </span>
                <span
                  className="truncate font-medium text-[var(--rh-text-primary)]"
                  data-testid="proxy-builtin-modal-name"
                >
                  {status.activeProfileName || status.activeProfileId || '--'}
                </span>
              </div>

              <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12.5px]">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.profile.typeLabel', '配置类型', 'Type')}
                </span>
                <Badge variant="primary">
                  {t('proxy.profile.typeBuiltin', '内置订阅方案', 'Built-in Subscription')}
                </Badge>
              </div>

              <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2">
                <span className="text-[12.5px] text-[var(--rh-text-primary)]">
                  {t('proxy.profile.autoUpdate', '自动更新', 'Auto Update')}
                </span>
                <Switch
                  checked={editBuiltinAutoUpdate}
                  aria-label={t('proxy.profile.autoUpdate', '自动更新', 'Auto Update')}
                  data-testid="proxy-builtin-auto-update"
                  onCheckedChange={setEditBuiltinAutoUpdate}
                />
              </div>

              <div className="flex flex-col gap-1">
                <label
                  htmlFor="proxy-builtin-interval-input"
                  className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                >
                  {t(
                    'proxy.profile.intervalLabel',
                    '更新间隔（分钟，最小 15）',
                    'Update Interval (minutes, min 15)',
                  )}
                </label>
                <Input
                  id="proxy-builtin-interval-input"
                  type="number"
                  min={15}
                  value={editBuiltinInterval}
                  onChange={(e) => setEditBuiltinInterval(e.target.value)}
                  data-testid="proxy-builtin-interval"
                />
              </div>

              <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12px]">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.profile.lastUpdatedShort', '最后更新', 'Last updated')}
                </span>
                <span
                  className="mono text-[var(--rh-text-secondary)]"
                  data-testid="proxy-builtin-modal-last-updated"
                >
                  {status.activeProfileLastUpdated
                    ? safeMonoAscii(
                        status.activeProfileLastUpdated.replace('T', ' ').slice(0, 16),
                      )
                    : '--'}
                </span>
              </div>

              {editBuiltinError && (
                <div className="text-[12px] text-[var(--rh-danger)]">{editBuiltinError}</div>
              )}
            </div>
            <DialogFooter>
              <Button size="sm" variant="outline" onClick={() => setEditBuiltinOpen(false)}>
                {t('proxy.common.cancel', '取消', 'Cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={editBuiltinSaving}
                data-testid="proxy-builtin-edit-submit"
              >
                {editBuiltinSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                <span>{t('proxy.common.save', '保存', 'Save')}</span>
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      {/* Dialog: Import Local sing-box Kernel Binary */}
      <Dialog open={importKernelOpen} onOpenChange={setImportKernelOpen}>
        <DialogPopup
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="proxy-import-kernel-dialog"
        >
          <DialogHeader>
            <DialogTitle>
              {t('proxy.kernel.importDialogTitle', '导入本地 sing-box 内核二进制', 'Import Local sing-box Binary')}
            </DialogTitle>
            <DialogDescription>
              {t(
                'proxy.kernel.importDialogDesc',
                'RouteHelm 将执行版本校验并计算 SHA-256 后复制到托管目录。',
                'RouteHelm validates the binary version and SHA-256 before copying it into the managed directory.',
              )}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleImportLocalKernelSubmit(e)}>
            <div className="flex flex-col gap-3 px-4 py-3">
              <div className="flex flex-col gap-1">
                <label
                  htmlFor="proxy-import-kernel-path-input"
                  className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                >
                  {t('proxy.kernel.pathLabel', '本地 sing-box 二进制路径', 'Local sing-box Binary Path')}
                </label>
                <div className="flex items-center gap-2">
                  <Input
                    id="proxy-import-kernel-path-input"
                    value={importKernelPath}
                    onChange={(e) => setImportKernelPath(e.target.value)}
                    placeholder="C:/Downloads/sing-box.exe"
                    data-testid="proxy-import-kernel-path"
                    className="flex-1"
                  />
                  {api.pickLocalFile && (
                    <Button size="default" variant="default" onClick={() => void handlePickKernelFile()}>
                      <FolderOpenIcon className="h-3.5 w-3.5" />
                      <span>{t('proxy.common.browse', '浏览', 'Browse')}</span>
                    </Button>
                  )}
                </div>
              </div>
              {importKernelError && (
                <div className="text-[12px] text-[var(--rh-danger)]">{importKernelError}</div>
              )}
            </div>
            <DialogFooter>
              <Button size="sm" variant="outline" onClick={() => setImportKernelOpen(false)}>
                {t('proxy.common.cancel', '取消', 'Cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={importingKernel}
                data-testid="proxy-import-kernel-submit"
              >
                {importingKernel && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                <span>{t('proxy.kernel.confirmImport', '校验并导入', 'Verify & Import')}</span>
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      <Dialog
        open={tunElevationOpen}
        onOpenChange={(open) => {
          setTunElevationOpen(open);
          if (!open) setTunElevationError('');
        }}
      >
        <DialogPopup
          className="max-w-[460px]"
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="proxy-tun-elevation-dialog"
        >
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <NetworkIcon className="h-4 w-4 text-[var(--rh-brand-text)]" />
              <span>
                {t(
                  'proxy.tun.elevationDialogTitle',
                  '开启 TUN 模式需要安装轻量核心服务',
                  'Install Lightweight Core Service for TUN Mode',
                )}
              </span>
            </DialogTitle>
            <DialogDescription>
              {t(
                'proxy.tun.elevationDialogDesc',
                'TUN 虚拟网卡需要一次系统授权以注册 routehelm-service 轻量核心服务；安装完成后日常切换 TUN 无需再以管理员身份运行主程序。',
                'Creating a virtual TUN interface requires a one-time elevation to register the lightweight routehelm-service daemon. Once installed, toggling TUN requires no further privilege prompts.',
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-3 px-4 py-3">
            <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12px]">
              <span className="text-[var(--rh-text-muted)]">
                {t('proxy.service.elevationMethodLabel', '系统授权方式', 'Platform Elevation')}
              </span>
              <Badge variant="neutral" data-testid="proxy-tun-elevation-method">
                {serviceStatus?.elevationMethod === 'osascript' || serviceStatus?.platform === 'darwin'
                  ? t('proxy.service.elevationMac', 'macOS 管理员授权 (LaunchDaemon)', 'macOS Administrator (LaunchDaemon)')
                  : serviceStatus?.elevationMethod === 'pkexec' || serviceStatus?.platform === 'linux'
                    ? t('proxy.service.elevationLinux', 'Linux PolicyKit (systemd)', 'Linux PolicyKit (systemd)')
                    : t('proxy.service.elevationWindows', 'Windows UAC (SCM 服务)', 'Windows UAC (SCM Service)')}
              </Badge>
            </div>
            {tunElevationError && (
              <div
                className="text-[12px] text-[var(--rh-danger)]"
                data-testid="proxy-tun-elevation-error"
              >
                {tunElevationError}
              </div>
            )}
          </div>
          <DialogFooter>
            <Button
              size="sm"
              variant="outline"
              disabled={busyAction === 'service'}
              onClick={() => setTunElevationOpen(false)}
            >
              {t('proxy.common.cancel', '取消', 'Cancel')}
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={busyAction === 'service'}
              data-testid="proxy-tun-install-and-enable-btn"
              onClick={() => void handleInstallCoreService(true)}
            >
              {busyAction === 'service' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <WrenchIcon className="h-3.5 w-3.5" />
              )}
              <span>
                {t(
                  'proxy.tun.installAndEnableBtn',
                  '安装轻量服务并开启 TUN',
                  'Install Core Service & Enable TUN',
                )}
              </span>
            </Button>
          </DialogFooter>
        </DialogPopup>
      </Dialog>
    </div>
  );
}

export const ProxyWorkbench = memo(ProxyWorkbenchImpl);
ProxyWorkbench.displayName = 'ProxyWorkbench';
