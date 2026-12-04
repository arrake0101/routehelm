import {
  AlertTriangleIcon,
  ArrowLeftRightIcon,
  DownloadIcon,
  ExternalLinkIcon,
  FileCodeIcon,
  FileTextIcon,
  FolderOpenIcon,
  LayoutGridIcon,
  LayersIcon,
  ListFilterIcon,
  Loader2,
  PlayIcon,
  RefreshCwIcon,
  ShieldCheckIcon,
  SquareIcon,
  TerminalIcon,
  UploadIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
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
import { hasCjk } from '@/lib/i18n';
import { standaloneProxyApi } from '@/lib/proxy-standalone';
import {
  formatBytesAscii,
  formatUptimeAscii,
  isPortConflictError,
  safeMonoAscii,
  tFallback,
  type ConnectionsSnapshotDTO,
  type ExternalProxyProfile,
  type KernelDownloadProgress,
  type ProxyApiBridge,
  type ProxyGroupDTO,
  type ProxyLogEntry,
  type ProxyLogLevel,
  type ProxyMode,
  type ProxyRuleDTO,
  type ProxyRuntimeStatus,
  type ProxySourceKind,
  type ProxySubscriptionProfileOption,
} from '@/lib/proxy-types';
import type { SimulateRouteInput, SimulateRouteResult } from '@/lib/subscription-types';
import { ProxyConnectionsView } from './ProxyConnectionsView';
import { ProxyGroupsView } from './ProxyGroupsView';
import { ProxyLogsView } from './ProxyLogsView';
import { ProxyOverviewView } from './ProxyOverviewView';
import { ProxyRulesView } from './ProxyRulesView';
import { ProxyToolsView } from './ProxyToolsView';

export type ProxySubViewId = 'overview' | 'groups' | 'connections' | 'rules' | 'logs' | 'tools';

export interface ProxyWorkbenchProps {
  locale: string;
  api?: ProxyApiBridge;
  initialView?: ProxySubViewId;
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
  mode: 'rule',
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

const HISTORY_LIMIT = 60;

function seedHistory(currentBps: number): number[] {
  const base = Math.max(0, currentBps);
  if (base === 0) return [0, 0, 0, 0, 0, 0, 0, 0];
  return [0.22, 0.35, 0.28, 0.85, 0.32, 0.48, 0.4, 0.62, 0.55, 0.72, 0.64, 1.0].map((m) =>
    Math.round(base * m),
  );
}

export function ProxyWorkbench({
  locale,
  api = standaloneProxyApi,
  initialView = 'overview',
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
  const [groups, setGroups] = useState<ProxyGroupDTO[]>([]);
  const [connections, setConnections] = useState<ConnectionsSnapshotDTO>(EMPTY_CONNECTIONS);
  const [rules, setRules] = useState<ProxyRuleDTO[]>([]);
  const [logs, setLogs] = useState<ProxyLogEntry[]>([]);
  const [logLevel, setLogLevel] = useState<ProxyLogLevel>('info');
  const [externalProfiles, setExternalProfiles] = useState<ExternalProxyProfile[]>([]);
  const [fetchedSubProfiles, setFetchedSubProfiles] = useState<ProxySubscriptionProfileOption[]>([]);

  const [upHistory, setUpHistory] = useState<number[]>([0, 0]);
  const [downHistory, setDownHistory] = useState<number[]>([0, 0]);
  const [connPaused, setConnPaused] = useState(false);

  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [loadingSubView, setLoadingSubView] = useState(false);
  const [actionError, setActionError] = useState<string>('');
  const [downloadProgress, setDownloadProgress] = useState<KernelDownloadProgress | null>(null);

  // Import external profile dialog
  const [importExtOpen, setImportExtOpen] = useState(false);
  const [importExtName, setImportExtName] = useState('');
  const [importExtPath, setImportExtPath] = useState('');
  const [importExtError, setImportExtError] = useState('');
  const [importingExt, setImportingExt] = useState(false);

  // Import local kernel dialog
  const [importKernelOpen, setImportKernelOpen] = useState(false);
  const [importKernelPath, setImportKernelPath] = useState('');
  const [importKernelError, setImportKernelError] = useState('');
  const [importingKernel, setImportingKernel] = useState(false);

  const onStatusChangeRef = useRef(onStatusChange);
  onStatusChangeRef.current = onStatusChange;

  const applyStatus = useCallback((next: ProxyRuntimeStatus) => {
    setStatus(next);
    setUpHistory((prev) =>
      prev.length <= 2 && next.upRateBps > 0
        ? seedHistory(next.upRateBps)
        : [...prev.slice(-(HISTORY_LIMIT - 1)), next.upRateBps],
    );
    setDownHistory((prev) =>
      prev.length <= 2 && next.downRateBps > 0
        ? seedHistory(next.downRateBps)
        : [...prev.slice(-(HISTORY_LIMIT - 1)), next.downRateBps],
    );
    onStatusChangeRef.current?.(next);
  }, []);

  const refreshCore = useCallback(async () => {
    try {
      const [nextStatus, nextExt, nextSubs] = await Promise.all([
        api.getStatus(),
        api.listExternalProfiles().catch(() => [] as ExternalProxyProfile[]),
        api.listSubscriptionProfiles
          ? api.listSubscriptionProfiles().catch(() => [] as ProxySubscriptionProfileOption[])
          : Promise.resolve([] as ProxySubscriptionProfileOption[]),
      ]);
      applyStatus(nextStatus);
      setExternalProfiles(nextExt);
      setFetchedSubProfiles(nextSubs);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    }
  }, [api, applyStatus]);

  const refreshActiveViewData = useCallback(
    async (view: ProxySubViewId) => {
      setLoadingSubView(true);
      try {
        if (view === 'groups') {
          const g = await api.getGroups();
          setGroups(g);
        } else if (view === 'connections') {
          const c = await api.getConnections();
          setConnections(c);
        } else if (view === 'rules') {
          const r = await api.getRules();
          setRules(r);
        } else if (view === 'logs') {
          const l = await api.getLogs(logLevel);
          setLogs(l);
        }
      } catch (err) {
        setActionError(err instanceof Error ? err.message : String(err));
      } finally {
        setLoadingSubView(false);
      }
    },
    [api, logLevel],
  );

  // Initial load + subscriptions
  useEffect(() => {
    let active = true;
    void refreshCore();

    const unsubs: (() => void)[] = [];
    if (api.subscribeStatus) {
      unsubs.push(
        api.subscribeStatus((next) => {
          if (active) applyStatus(next);
        }),
      );
    }
    if (api.subscribeTraffic) {
      unsubs.push(
        api.subscribeTraffic((sample) => {
          if (!active) return;
          setStatus((prev) => ({
            ...prev,
            upRateBps: sample.upRateBps,
            downRateBps: sample.downRateBps,
            upTotalBytes: sample.upTotalBytes ?? prev.upTotalBytes,
            downTotalBytes: sample.downTotalBytes ?? prev.downTotalBytes,
          }));
          setUpHistory((prev) => [...prev.slice(-(HISTORY_LIMIT - 1)), sample.upRateBps]);
          setDownHistory((prev) => [...prev.slice(-(HISTORY_LIMIT - 1)), sample.downRateBps]);
        }),
      );
    }
    if (api.subscribeLogs) {
      unsubs.push(
        api.subscribeLogs((entry) => {
          if (!active) return;
          setLogs((prev) => [...prev.slice(-399), entry]);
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

    return () => {
      active = false;
      for (const u of unsubs) u();
    };
  }, [api, applyStatus, refreshCore]);

  // Fetch data when switching sub-views or changing log level
  useEffect(() => {
    if (activeView === 'connections' && connPaused) return;
    void refreshActiveViewData(activeView);
  }, [activeView, connPaused, refreshActiveViewData]);

  const subscriptionProfiles = useMemo(() => {
    if (propSubscriptionProfiles && propSubscriptionProfiles.length > 0) {
      return propSubscriptionProfiles;
    }
    return fetchedSubProfiles;
  }, [propSubscriptionProfiles, fetchedSubProfiles]);

  const navItems: {
    id: ProxySubViewId;
    label: string;
    headerTitle: string;
    icon: React.ComponentType<{ className?: string }>;
  }[] = useMemo(
    () => [
      {
        id: 'overview',
        label: t('proxy.nav.overview', '概述', 'Overview'),
        headerTitle: t('proxy.header.overview', '仪表', 'Dashboard'),
        icon: LayoutGridIcon,
      },
      {
        id: 'groups',
        label: t('proxy.nav.groups', '组', 'Groups'),
        headerTitle: t('proxy.header.groups', '组', 'Groups'),
        icon: LayersIcon,
      },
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
    ],
    [locale],
  );

  const currentNav = navItems.find((item) => item.id === activeView) ?? navItems[0];

  const handleToggleRunning = async () => {
    setActionError('');
    setBusyAction('toggle');
    try {
      const next = status.running ? await api.stop() : await api.start();
      applyStatus(next);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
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

  const handleSelectProfile = async (sourceKind: ProxySourceKind, profileId: string) => {
    setActionError('');
    setBusyAction('profile');
    try {
      const next = await api.selectProfile(sourceKind, profileId);
      applyStatus(next);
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

  const handleImportExternalSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleanPath = importExtPath.trim();
    if (!cleanPath) {
      setImportExtError(t('proxy.profile.pathRequired', '请输入本地 .json 或 .jsonc 文件路径', 'Enter a local .json or .jsonc file path'));
      return;
    }
    setImportExtError('');
    setImportingExt(true);
    try {
      const created = await api.importExternalProfile({
        name: importExtName.trim() || undefined,
        path: cleanPath,
      });
      const updatedList = await api.listExternalProfiles();
      setExternalProfiles(updatedList);
      const nextStatus = await api.selectProfile('external_file', created.id);
      applyStatus(nextStatus);
      setImportExtOpen(false);
      setImportExtName('');
      setImportExtPath('');
    } catch (err) {
      setImportExtError(err instanceof Error ? err.message : String(err));
    } finally {
      setImportingExt(false);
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
    const picked = await api.pickLocalFile({
      title: t('proxy.profile.pickFile', '选择 sing-box JSON/JSONC 配置', 'Select sing-box JSON/JSONC file'),
      filters: ['*.json', '*.jsonc'],
    });
    if (picked) setImportExtPath(picked);
  };

  const handlePickKernelFile = async () => {
    if (!api.pickLocalFile) return;
    const picked = await api.pickLocalFile({
      title: t('proxy.kernel.pickBinary', '选择 sing-box 二进制文件', 'Select sing-box binary'),
      filters: ['sing-box.exe', 'sing-box', '*'],
    });
    if (picked) setImportKernelPath(picked);
  };

  const effectiveSimulateRoute = onSimulateRoute ?? api.simulateRoute;
  const runtimeErrorText = actionError || status.lastError || '';
  const portConflict = isPortConflictError(runtimeErrorText);

  return (
    <div
      className="flex h-full min-h-0 w-full min-w-0 flex-1 overflow-hidden bg-[var(--rh-bg-canvas)] [container-type:inline-size]"
      data-testid="proxy-workbench"
    >
      <div
        className="flex h-full min-h-0 w-full min-w-0 flex-1 flex-col overflow-hidden @[640px]:flex-row"
        data-testid="proxy-workbench-layout"
      >
        {/* Left 192px SFW Sub-Sidebar (6 runtime views ONLY; NO Settings tab) */}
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
                  ? safeMonoAscii(`sing-box ${status.kernelVersion || 'ok'}`)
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
          >
            {navItems.map((item) => {
              const Icon = item.icon;
              const isActive = activeView === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  role="tab"
                  aria-selected={isActive}
                  data-testid={`proxy-nav-${item.id}`}
                  onClick={() => setActiveView(item.id)}
                  className={
                    isActive
                      ? 'flex h-8 cursor-pointer items-center gap-2 rounded-[9px] bg-[var(--rh-bg-muted)] px-2.5 text-left text-[13px] font-semibold text-[var(--rh-text-primary)] transition-colors @[640px]:h-9 @[640px]:w-full @[640px]:px-3'
                      : 'flex h-8 cursor-pointer items-center gap-2 rounded-[9px] bg-transparent px-2.5 text-left text-[13px] font-medium text-[var(--rh-text-secondary)] transition-colors hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)] @[640px]:h-9 @[640px]:w-full @[640px]:px-3'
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
          className="hidden flex-col gap-1 rounded-[10px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)] @[640px]:flex"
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
        {/* Top 44px Action Header */}
        <header
          className="flex min-h-[44px] shrink-0 flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-4 py-1.5"
          data-testid="proxy-header"
        >
          <div className="flex min-w-0 items-center gap-2.5">
            <button
              type="button"
              disabled={busyAction === 'toggle'}
              data-testid="proxy-core-toggle"
              aria-label={
                status.running
                  ? t('proxy.header.stopCore', '停止 sing-box 内核', 'Stop sing-box core')
                  : t('proxy.header.startCore', '启动 sing-box 内核', 'Start sing-box core')
              }
              onClick={() => void handleToggleRunning()}
              className={
                status.running
                  ? 'inline-flex h-[30px] cursor-pointer items-center gap-2 rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-muted)] px-2.5 text-[12px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-border-strong)] hover:text-[var(--rh-text-primary)] disabled:opacity-55'
                  : 'inline-flex h-[30px] cursor-pointer items-center gap-2 rounded-[8px] border border-[var(--rh-primary)] bg-[var(--rh-primary)] px-2.5 text-[12px] font-medium text-[var(--rh-text-on-primary)] transition-colors hover:brightness-95 disabled:opacity-55'
              }
            >
              {busyAction === 'toggle' ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : status.running ? (
                <>
                  <span className="mono" data-testid="proxy-uptime-text">
                    {formatUptimeAscii(status.uptimeSec)}
                  </span>
                  <SquareIcon className="h-2.5 w-2.5 fill-current" />
                </>
              ) : (
                <>
                  <PlayIcon className="h-3 w-3 fill-current" />
                  <span className="mono" data-testid="proxy-uptime-text">
                    Start
                  </span>
                </>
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
                    <span className={hasCjk(runtimeErrorText) ? 'break-all' : 'mono break-all'}>
                      {hasCjk(runtimeErrorText) ? runtimeErrorText : safeMonoAscii(runtimeErrorText)}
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
                    onClick={() => setActionError('')}
                  >
                    <XIcon className="h-3.5 w-3.5" />
                  </Button>
                </AlertAction>
              </Alert>
            )}

            {/* Active Sub-View */}
            {activeView === 'overview' && (
              <ProxyOverviewView
                locale={locale}
                status={status}
                upHistory={upHistory}
                downHistory={downHistory}
                subscriptionProfiles={subscriptionProfiles}
                externalProfiles={externalProfiles}
                busyAction={busyAction}
                onSelectMode={handleSetMode}
                onSelectProfile={handleSelectProfile}
                onToggleSystemProxy={handleToggleSysProxy}
                onOpenImportExternal={() => setImportExtOpen(true)}
                onDeleteExternalProfile={async (id) => {
                  await api.deleteExternalProfile(id);
                  const nextList = await api.listExternalProfiles();
                  setExternalProfiles(nextList);
                  if (subscriptionProfiles[0]) {
                    const nextStatus = await api.selectProfile(
                      'subscription_profile',
                      subscriptionProfiles[0].id,
                    );
                    applyStatus(nextStatus);
                  }
                }}
                onEditRoutingPolicy={onEditRoutingPolicy}
              />
            )}

            {activeView === 'groups' && (
              <ProxyGroupsView
                locale={locale}
                groups={groups}
                loading={loadingSubView}
                onRefresh={() => refreshActiveViewData('groups')}
                onSelectNode={async (groupName, nodeName) => {
                  const updated = await api.selectGroupNode(groupName, nodeName);
                  setGroups(updated);
                }}
                onTestNode={async (nodeName) => {
                  const rtt = await api.testNodeDelay(nodeName);
                  setGroups((prev) =>
                    prev.map((g) => ({
                      ...g,
                      nodes: g.nodes.map((n) => (n.name === nodeName ? { ...n, delayMs: rtt } : n)),
                    })),
                  );
                }}
                onTestGroup={async (groupName) => {
                  const delays = await api.testGroupDelay(groupName);
                  setGroups((prev) =>
                    prev.map((g) =>
                      g.name !== groupName
                        ? g
                        : {
                            ...g,
                            nodes: g.nodes.map((n) =>
                              typeof delays[n.name] === 'number'
                                ? { ...n, delayMs: delays[n.name] }
                                : n,
                            ),
                          },
                    ),
                  );
                }}
                onJumpToHost={onJumpToHost}
              />
            )}

            {activeView === 'connections' && (
              <ProxyConnectionsView
                locale={locale}
                snapshot={connections}
                paused={connPaused}
                onTogglePause={() => setConnPaused((v) => !v)}
                onCloseConnection={async (id) => {
                  await api.closeConnection(id);
                  const snap = await api.getConnections();
                  setConnections(snap);
                }}
                onCloseAllConnections={async () => {
                  await api.closeAllConnections();
                  const snap = await api.getConnections();
                  setConnections(snap);
                }}
              />
            )}

            {activeView === 'rules' && (
              <ProxyRulesView
                locale={locale}
                rules={rules}
                loading={loadingSubView}
                onRefresh={() => refreshActiveViewData('rules')}
              />
            )}

            {activeView === 'logs' && (
              <ProxyLogsView
                locale={locale}
                logs={logs}
                level={logLevel}
                onChangeLevel={(lv) => setLogLevel(lv)}
                onClearLogs={async () => {
                  await api.clearLogs();
                  setLogs([]);
                }}
              />
            )}

            {activeView === 'tools' && (
              <ProxyToolsView
                locale={locale}
                status={status}
                onRunConnectivityChecks={() => api.runConnectivityChecks()}
                onSimulateRoute={effectiveSimulateRoute}
              />
            )}
          </div>
        </main>
      </div>
      </div>

      {/* Dialog: Import External sing-box JSON/JSONC Profile */}
      <Dialog open={importExtOpen} onOpenChange={setImportExtOpen}>
        <DialogPopup
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="proxy-import-external-dialog"
        >
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <FileCodeIcon className="h-4 w-4 text-[var(--rh-primary)]" />
              <span>{t('proxy.profile.importDialogTitle', '导入外部 sing-box 配置文件', 'Import External sing-box Profile')}</span>
            </DialogTitle>
            <DialogDescription>
              {t(
                'proxy.profile.importDialogDesc',
                '支持本地 .json / .jsonc 配置文件。RouteHelm 启动时会自动剥离特权 TUN 并注入防自环 SSH 直连规则。',
                'Supports local .json / .jsonc configs. RouteHelm automatically strips privileged TUN inbounds and injects Anti-Loop SSH Direct rules.',
              )}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleImportExternalSubmit(e)}>
            <div className="flex flex-col gap-3 px-4 py-3">
              <div className="flex flex-col gap-1">
                <label className="text-[12px] font-medium text-[var(--rh-text-secondary)]">
                  {t('proxy.profile.nameLabel', '配置名称（可选）', 'Profile Name (optional)')}
                </label>
                <Input
                  value={importExtName}
                  onChange={(e) => setImportExtName(e.target.value)}
                  placeholder="my-singbox.jsonc"
                  data-testid="proxy-import-ext-name"
                />
              </div>
              <div className="flex flex-col gap-1">
                <label className="text-[12px] font-medium text-[var(--rh-text-secondary)]">
                  {t('proxy.profile.pathLabel', '本地配置文件路径', 'Local File Path')}
                </label>
                <div className="flex items-center gap-2">
                  <Input
                    value={importExtPath}
                    onChange={(e) => setImportExtPath(e.target.value)}
                    placeholder="C:/path/to/config.jsonc"
                    data-testid="proxy-import-ext-path"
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
              {importExtError && (
                <div className="text-[12px] text-[var(--rh-danger)]">{importExtError}</div>
              )}
            </div>
            <DialogFooter>
              <Button size="sm" variant="outline" onClick={() => setImportExtOpen(false)}>
                {t('proxy.common.cancel', '取消', 'Cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={importingExt}
                data-testid="proxy-import-ext-submit"
              >
                {importingExt && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                <span>{t('proxy.profile.confirmImport', '导入并切换', 'Import & Activate')}</span>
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
              <div className="flex items-center gap-2">
                <Input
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
    </div>
  );
}
