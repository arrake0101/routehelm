import {
  ActivityIcon,
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  EyeIcon,
  Grid2x2Icon,
  LayoutGridIcon,
  Link2Icon,
  Loader2,
  PaletteIcon,
  PlayIcon,
  PlusCircleIcon,
  RefreshCwIcon,
  RocketIcon,
  SearchIcon,
  ServerIcon,
  SettingsIcon,
  TableIcon,
  TerminalIcon,
  TerminalSquareIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Card,
  CardContent,
  Input,
  Progress,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  cn,
} from '@/components/ui';
import {
  HostsApi,
  ProbeApi,
  SubscriptionsApi,
  type CFPanelServerDTO,
  type HostRecord,
  type HostTelemetryFrame,
  type MonitorDashboardLayout,
  type ProbeHubStatus,
} from '@/lib/bridge';
import { hasCjk, resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import { formatBps, formatUptimeShort } from '@/lib/probe-types';
import {
  applyTelemetryFramesBatch,
  getTelemetryByHostSnapshot,
  setInitialTelemetry,
  setProbeHubStatus,
  useProbeHubStatus,
  useTelemetryByHost,
} from '@/lib/runtime-stores';
import type { Settings } from '@/lib/settings-schema';
import type { ProxyNode } from '@/lib/subscription-types';
import { AnimatedMetric } from './AnimatedMetric';
import { CloudThemeStoreDialog } from './CloudThemeStoreDialog';
import { MonitorDetailDialog } from './MonitorDetailDialog';
import {
  buildMonitorFleet,
  buildSvgAreaPath,
  buildSvgLinePath,
  formatAsciiBar,
  formatBytesCompact,
  formatShortTime,
  getCpuNetSparklinePoints,
  getRttSparklinePoints,
  getSvgLastPoint,
  isSafeHttpUrl,
  isWsFallbackError,
  openExternalUrl,
  parseTimestampMs,
  pickLatestIso,
  sortMonitorItems,
  type MonitorFilterId,
  type MonitorItem,
  type MonitorSortId,
  type MonitorSparklineMode,
} from './monitorUtils';

export interface MonitorDashboardProps {
  locale: string;
  settings: Settings;
  hosts?: HostRecord[];
  hostsRefreshTick?: number;
  openThemeStoreNonce?: number;
  onOpenHostSsh?: (hostId: string) => void;
  onOpenHostSftp?: (hostId: string) => void;
  onOpenHostOverview?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onOpenSubscriptions?: () => void;
  onOpenProbeSettings?: () => void;
  onAskAgent?: (payload: { hostIds: string[]; prompt: string }) => void;
  onRefreshHosts?: () => void;
  onSaveDashboardLayout?: (layout: MonitorDashboardLayout) => void | Promise<void>;
}

const VALID_LAYOUTS: MonitorDashboardLayout[] = ['cards', 'compact', 'table', 'atlas'];

function normalizeLayout(raw?: string): MonitorDashboardLayout {
  if (raw && (VALID_LAYOUTS as string[]).includes(raw)) {
    return raw as MonitorDashboardLayout;
  }
  return 'cards';
}

function hydrateTelemetryStore(frames: HostTelemetryFrame[] | null | undefined): void {
  if (!Array.isArray(frames) || frames.length === 0) return;
  setInitialTelemetry(frames);
  const current = getTelemetryByHostSnapshot();
  const fresher: HostTelemetryFrame[] = [];
  for (const frame of frames) {
    if (!frame?.hostId) continue;
    const prev = current[frame.hostId];
    if (!prev) continue;
    const prevMs = parseTimestampMs(prev.reportedAt);
    const nextMs = parseTimestampMs(frame.reportedAt);
    const hasMoreSparkline =
      (frame.sparkline?.length ?? 0) > (prev.sparkline?.length ?? 0) &&
      (nextMs === 0 || nextMs >= prevMs);
    if ((nextMs > 0 && nextMs > prevMs) || hasMoreSparkline) {
      fresher.push(frame);
    }
  }
  if (fresher.length > 0) {
    applyTelemetryFramesBatch(fresher, false);
  }
}

function InlineLiveSparkline({
  item,
  mode = 'cpu',
  width = 128,
  height = 28,
}: {
  item: MonitorItem;
  mode?: MonitorSparklineMode;
  width?: number;
  height?: number;
}): React.ReactElement {
  const gradId = useId();

  if (mode === 'rtt') {
    // Filter strictly to positive RTT points so 2s CPU-only ticks never cause false 0ms drops
    const rttPts = getRttSparklinePoints(item, 30);
    const ct = rttPts.map((p) => p.CT);
    const cu = rttPts.map((p) => p.CU);
    const cm = rttPts.map((p) => p.CM);
    const hasCt = ct.some((v) => v > 0);
    const hasCu = cu.some((v) => v > 0);
    const hasCm = cm.some((v) => v > 0);
    if (rttPts.length === 0 || (!hasCt && !hasCu && !hasCm)) {
      return (
        <div
          className="flex items-center justify-center rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] text-[10px] text-[var(--rh-text-muted)]"
          style={{ width, height }}
        >
          <span className="mono">{item.avgRttMs > 0 ? `${item.avgRttMs}ms` : '--'}</span>
        </div>
      );
    }

    const maxVal = Math.max(40, ...ct, ...cu, ...cm);
    const ctPath = hasCt ? buildSvgLinePath(ct, width, height, maxVal, 2, 3) : '';
    const ctArea = hasCt ? buildSvgAreaPath(ct, width, height, maxVal, 2, 3) : '';
    const cuPath = hasCu ? buildSvgLinePath(cu, width, height, maxVal, 2, 3) : '';
    const cmPath = hasCm ? buildSvgLinePath(cm, width, height, maxVal, 2, 3) : '';
    const lastPt = hasCt
      ? getSvgLastPoint(ct, width, height, maxVal, 2, 3)
      : hasCu
        ? getSvgLastPoint(cu, width, height, maxVal, 2, 3)
        : getSvgLastPoint(cm, width, height, maxVal, 2, 3);
    const lastColor = hasCt
      ? 'var(--rh-primary)'
      : hasCu
        ? 'var(--rh-success)'
        : 'var(--rh-warning)';
    return (
      <svg
        viewBox={`0 0 ${width} ${height}`}
        width={width}
        height={height}
        className="shrink-0 overflow-visible"
        data-mode="rtt"
        aria-hidden="true"
      >
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="var(--rh-primary)" stopOpacity="0.22" />
            <stop offset="100%" stopColor="var(--rh-primary)" stopOpacity="0.01" />
          </linearGradient>
        </defs>
        {ctArea && <path d={ctArea} fill={`url(#${gradId})`} />}
        {ctPath && (
          <path
            d={ctPath}
            fill="none"
            stroke="var(--rh-primary)"
            strokeWidth="1.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        )}
        {cuPath && (
          <path
            d={cuPath}
            fill="none"
            stroke="var(--rh-success)"
            strokeWidth="1.3"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        )}
        {cmPath && (
          <path
            d={cmPath}
            fill="none"
            stroke="var(--rh-warning)"
            strokeWidth="1.3"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        )}
        {lastPt && (
          <>
            {item.online && (
              <circle
                cx={lastPt.x}
                cy={lastPt.y}
                r="3.2"
                fill={lastColor}
                className="rh-live-ping-ring"
              />
            )}
            <circle cx={lastPt.x} cy={lastPt.y} r="2.1" fill={lastColor} />
          </>
        )}
      </svg>
    );
  }

  // Default 'cpu' mode: filter strictly to real CPU/Net points so every 2s WSS tick flows smoothly
  const cpuPts = getCpuNetSparklinePoints(item, 30);
  if (cpuPts.length === 0) {
    return (
      <div
        className="flex items-center justify-center rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] text-[10px] text-[var(--rh-text-muted)]"
        style={{ width, height }}
      >
        <span className="mono">{item.hasTelemetry ? `${Math.round(item.cpuPct)}%` : '--'}</span>
      </div>
    );
  }

  const cpuSeries = cpuPts.map((p) => (typeof p.cpuPct === 'number' ? p.cpuPct : 0));
  const rxSeries = cpuPts.map((p) => (typeof p.rxBps === 'number' ? p.rxBps : 0));
  const maxCpu = Math.max(25, Math.min(100, Math.ceil(Math.max(0, ...cpuSeries) / 10) * 10));
  const maxRx = Math.max(1024, ...rxSeries);
  const cpuPath = buildSvgLinePath(cpuSeries, width, height, maxCpu, 2, 3);
  const cpuArea = buildSvgAreaPath(cpuSeries, width, height, maxCpu, 2, 3);
  const rxPath = rxSeries.some((v) => v > 0)
    ? buildSvgLinePath(rxSeries, width, height, maxRx, 2, 3)
    : '';
  const lastCpuPt = getSvgLastPoint(cpuSeries, width, height, maxCpu, 2, 3);
  return (
    <svg
      viewBox={`0 0 ${width} ${height}`}
      width={width}
      height={height}
      className="shrink-0 overflow-visible"
      data-mode="cpu-net"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="var(--rh-primary)" stopOpacity="0.28" />
          <stop offset="100%" stopColor="var(--rh-primary)" stopOpacity="0.01" />
        </linearGradient>
      </defs>
      {cpuArea && <path d={cpuArea} fill={`url(#${gradId})`} />}
      {cpuPath && (
        <path
          d={cpuPath}
          fill="none"
          stroke="var(--rh-primary)"
          strokeWidth="1.5"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      )}
      {rxPath && (
        <path
          d={rxPath}
          fill="none"
          stroke="var(--rh-success)"
          strokeDasharray="3 2"
          strokeWidth="1.2"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      )}
      {lastCpuPt && (
        <>
          {item.online && (
            <circle
              cx={lastCpuPt.x}
              cy={lastCpuPt.y}
              r="3.2"
              fill="var(--rh-primary)"
              className="rh-live-ping-ring"
            />
          )}
          <circle cx={lastCpuPt.x} cy={lastCpuPt.y} r="2.1" fill="var(--rh-primary)" />
        </>
      )}
    </svg>
  );
}

function MonitorDashboardImpl({
  locale,
  settings,
  hosts: hostsProp,
  hostsRefreshTick = 0,
  openThemeStoreNonce = 0,
  onOpenHostSsh,
  onOpenHostSftp,
  onOpenHostOverview,
  onRunHostFlow,
  onOpenSubscriptions,
  onOpenProbeSettings,
  onAskAgent,
  onRefreshHosts,
  onSaveDashboardLayout,
}: MonitorDashboardProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  const telemetryByHost = useTelemetryByHost();
  const storeHubStatus = useProbeHubStatus();
  const [fetchedHubStatus, setFetchedHubStatus] = useState<ProbeHubStatus | null>(null);
  const hubStatus = storeHubStatus ?? fetchedHubStatus;

  const [localHosts, setLocalHosts] = useState<HostRecord[]>(hostsProp ?? []);
  const hosts = hostsProp && hostsProp.length > 0 ? hostsProp : localHosts;

  const [panelServers, setPanelServers] = useState<CFPanelServerDTO[]>([]);
  const [nodes, setNodes] = useState<ProxyNode[]>([]);
  const [activeThemeName, setActiveThemeName] = useState('');
  const [refreshing, setRefreshing] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  const [search, setSearch] = useState('');
  const [filter, setFilter] = useState<MonitorFilterId>('all');
  const [sortBy, setSortBy] = useState<MonitorSortId>('status');
  const [sparklineMode, setSparklineMode] = useState<MonitorSparklineMode>('cpu');
  const [layout, setLayout] = useState<MonitorDashboardLayout>(() =>
    normalizeLayout(settings.probeHub?.dashboardLayout),
  );

  const [detailItemKey, setDetailItemKey] = useState<string | null>(null);
  const [themeStoreOpen, setThemeStoreOpen] = useState(false);

  // Unbound server reconciliation interactive state
  const [adoptingId, setAdoptingId] = useState<string | null>(null);
  const [linkingServerId, setLinkingServerId] = useState<string | null>(null);
  const [linkTargetHostId, setLinkTargetHostId] = useState('');

  // Unmonitored RouteHelm hosts strip (collapsed by default for 1:1 panel parity)
  const [unmonitoredExpanded, setUnmonitoredExpanded] = useState(false);
  const [deployingHostId, setDeployingHostId] = useState<string | null>(null);

  const lastThemeNonceRef = useRef(0);
  const quietPollInFlightRef = useRef(false);

  // Sync persisted dashboard layout from settings
  useEffect(() => {
    if (settings.probeHub?.dashboardLayout) {
      setLayout(normalizeLayout(settings.probeHub.dashboardLayout));
    }
  }, [settings.probeHub?.dashboardLayout]);

  // Open CloudThemeStoreDialog when triggered via Settings -> ProbeHubTab shortcut
  useEffect(() => {
    if (openThemeStoreNonce > 0 && openThemeStoreNonce !== lastThemeNonceRef.current) {
      lastThemeNonceRef.current = openThemeStoreNonce;
      setThemeStoreOpen(true);
    }
  }, [openThemeStoreNonce]);

  const refreshAll = useCallback(async () => {
    setRefreshing(true);
    setErrorMsg('');
    try {
      const [hList, st, srvList, nodeList, themeSt, teleFrames] = await Promise.all([
        HostsApi.list().catch(() => null),
        ProbeApi.getHubStatus().catch(() => null),
        ProbeApi.listPanelServers().catch(() => [] as CFPanelServerDTO[]),
        SubscriptionsApi.listNodes().catch(() => [] as ProxyNode[]),
        ProbeApi.listCFSMThemes().catch(() => null),
        ProbeApi.getAllTelemetry().catch(() => null),
      ]);
      if (hList) setLocalHosts(hList);
      if (st) {
        setFetchedHubStatus(st);
        setProbeHubStatus(st);
      }
      if (teleFrames) {
        hydrateTelemetryStore(teleFrames);
      }
      setPanelServers(srvList);
      setNodes(nodeList);
      if (themeSt?.activeThemeName) {
        setActiveThemeName(themeSt.activeThemeName);
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    void refreshAll();
  }, [refreshAll, hostsRefreshTick]);

  const refreshQuiet = useCallback(async () => {
    if (typeof document !== 'undefined' && document.hidden) return;
    if (quietPollInFlightRef.current) return;
    quietPollInFlightRef.current = true;
    try {
      const [st, srvList, teleFrames] = await Promise.all([
        ProbeApi.getHubStatus().catch(() => null),
        ProbeApi.listPanelServers().catch(() => null),
        ProbeApi.getAllTelemetry().catch(() => null),
      ]);
      if (st) {
        setFetchedHubStatus(st);
        setProbeHubStatus(st);
      }
      if (srvList) {
        setPanelServers(srvList);
      }
      if (teleFrames) {
        hydrateTelemetryStore(teleFrames);
      }
    } finally {
      quietPollInFlightRef.current = false;
    }
  }, []);

  const connState = hubStatus?.connectionState ?? 'disconnected';

  // Pure local Wails IPC push in connected (WSS) mode — zero periodic HTTP polling!
  // Only run 10s fallback polling when remote Worker WSS is unavailable (fallback_http), paused while hidden.
  useEffect(() => {
    if (connState !== 'fallback_http') return;
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      void refreshQuiet();
    }, 10_000);
    const onVisibility = () => {
      if (typeof document !== 'undefined' && !document.hidden) {
        void refreshQuiet();
      }
    };
    if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
      document.addEventListener('visibilitychange', onVisibility);
    }
    return () => {
      window.clearInterval(timer);
      if (typeof document !== 'undefined' && typeof document.removeEventListener === 'function') {
        document.removeEventListener('visibilitychange', onVisibility);
      }
    };
  }, [connState, refreshQuiet]);

  const resolvedPanelUrl = useMemo(() => {
    const candidates = [
      hubStatus?.panelUrl,
      settings.probeHub?.endpoint,
      settings.probeHub?.cfCustomDomain
        ? settings.probeHub.cfCustomDomain.startsWith('http')
          ? settings.probeHub.cfCustomDomain
          : `https://${settings.probeHub.cfCustomDomain}`
        : '',
      settings.probeHub?.cfWorkerUrl,
      hubStatus?.activeEndpoint,
    ];
    for (const c of candidates) {
      if (isSafeHttpUrl(c)) return (c || '').trim();
    }
    return '';
  }, [
    hubStatus?.panelUrl,
    hubStatus?.activeEndpoint,
    settings.probeHub?.endpoint,
    settings.probeHub?.cfCustomDomain,
    settings.probeHub?.cfWorkerUrl,
  ]);

  const { unboundServers, unmonitoredHosts, allItems, kpis } = useMemo(
    () =>
      buildMonitorFleet({
        hosts,
        telemetryByHost,
        panelServers,
        nodes,
        locale,
        monthlyQuotaWarnPct: settings.probeHub?.monthlyQuotaWarnPct,
      }),
    [hosts, telemetryByHost, panelServers, nodes, locale, settings.probeHub?.monthlyQuotaWarnPct],
  );

  const visibleItems = useMemo(() => {
    const q = search.trim().toLowerCase();
    const filtered = allItems.filter((item) => {
      if (filter === 'online' && !item.online) return false;
      if (filter === 'offline' && item.online) return false;
      if (filter === 'warning' && !item.hasWarning) return false;
      if (filter === 'unbound' && item.bound) return false;
      if (q && !item.searchHaystack.includes(q)) return false;
      return true;
    });
    return sortMonitorItems(filtered, sortBy);
  }, [allItems, filter, search, sortBy]);

  const activeDetailItem = useMemo(
    () => (detailItemKey ? allItems.find((it) => it.key === detailItemKey) ?? null : null),
    [allItems, detailItemKey],
  );

  const handleSelectLayout = (next: MonitorDashboardLayout) => {
    setLayout(next);
    void onSaveDashboardLayout?.(next);
  };

  const handleAdoptNewHost = async (srv: CFPanelServerDTO) => {
    if (adoptingId) return;
    setAdoptingId(srv.serverId);
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const res = await ProbeApi.adoptPanelServer({
        serverId: srv.serverId,
        name: srv.name || srv.serverId,
        ip: srv.ip,
        os: srv.os,
      });
      setNoticeMsg(
        t('core.monitor.reconcile.adoptedNotice', { name: res.hostName || srv.name || srv.serverId }),
      );
      onRefreshHosts?.();
      await refreshAll();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setAdoptingId(null);
    }
  };

  const handleConfirmLinkHost = async (srv: CFPanelServerDTO) => {
    if (!linkTargetHostId || adoptingId) return;
    setAdoptingId(srv.serverId);
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const res = await ProbeApi.adoptPanelServer({
        serverId: srv.serverId,
        hostId: linkTargetHostId,
      });
      setNoticeMsg(
        t('core.monitor.reconcile.linkedNotice', { name: res.hostName || linkTargetHostId }),
      );
      setLinkingServerId(null);
      setLinkTargetHostId('');
      onRefreshHosts?.();
      await refreshAll();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setAdoptingId(null);
    }
  };

  const handleDeployProbeToHost = async (host: HostRecord) => {
    if (deployingHostId) return;
    setDeployingHostId(host.id);
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const res = await ProbeApi.deployProbeToHosts({ hostIds: [host.id] });
      const first = res.results?.[0];
      if (first && !first.ok) {
        setErrorMsg(first.error || first.message || res.message || `Deploy failed: ${host.name}`);
      } else {
        setNoticeMsg(
          isZhLocale
            ? `已向 ${host.name} 部署探针${first?.message ? `：${first.message}` : ''}`
            : `Probe deployed to ${host.name}${first?.message ? `: ${first.message}` : ''}`,
        );
        onRefreshHosts?.();
        await refreshAll();
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setDeployingHostId(null);
    }
  };

  const handleAskAgentAboutItem = (item: MonitorItem) => {
    if (!onAskAgent) return;
    const summary = [
      `${item.name} (${item.ip || item.serverId || ''})`,
      `status=${item.online ? 'online' : 'offline'}`,
      `cpu=${item.cpuPct.toFixed(1)}% mem=${item.memPct.toFixed(1)}% disk=${Math.round(item.diskUsedPct)}%`,
      `rtt=CT:${Math.round(item.carrierRttMs.CT)}ms/CU:${Math.round(item.carrierRttMs.CU)}ms/CM:${Math.round(item.carrierRttMs.CM)}ms loss=${item.lossPct.toFixed(1)}%`,
    ].join(' | ');
    onAskAgent({
      hostIds: item.hostId ? [item.hostId] : [],
      prompt: `${item.hostId ? `@${item.name} ` : ''}${t('core.monitor.detail.askAgentBtn')}: ${summary}`,
    });
  };

  const hubConfigured = Boolean(
    resolvedPanelUrl ||
      (hubStatus && hubStatus.activeBackend !== 'none' && connState !== 'disabled'),
  );
  const connBadge =
    connState === 'connected'
      ? { variant: 'success' as const, label: t('core.monitor.livePushBadge') }
      : connState === 'fallback_http'
        ? { variant: 'warning' as const, label: t('core.monitor.httpFallbackBadge') }
        : { variant: 'neutral' as const, label: t('core.monitor.disconnectedBadge') };

  const latestSyncAt = useMemo(() => {
    let best = hubStatus?.lastPushAt || '';
    for (const item of allItems) {
      if (item.lastReportAt) {
        best = pickLatestIso(best, item.lastReportAt);
      }
    }
    return best;
  }, [hubStatus?.lastPushAt, allItems]);

  const isZhLocale = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
  const showWsFallbackBanner =
    connState === 'fallback_http' && isWsFallbackError(hubStatus?.lastError);
  const wsFallbackErrorExcerpt = (hubStatus?.lastError || '').trim().slice(0, 140);

  const filterOptions: Array<{ id: MonitorFilterId; count: number }> = [
    { id: 'all', count: allItems.length },
    { id: 'online', count: kpis.onlineCount },
    { id: 'offline', count: kpis.offlineCount },
    { id: 'warning', count: kpis.warningCount },
    { id: 'unbound', count: kpis.unboundCount },
  ];

  const layoutOptions: Array<{ id: MonitorDashboardLayout; icon: React.ReactNode }> = [
    { id: 'cards', icon: <LayoutGridIcon className="h-3.5 w-3.5" /> },
    { id: 'compact', icon: <Grid2x2Icon className="h-3.5 w-3.5" /> },
    { id: 'table', icon: <TableIcon className="h-3.5 w-3.5" /> },
    { id: 'atlas', icon: <TerminalSquareIcon className="h-3.5 w-3.5" /> },
  ];

  const sortOptions: MonitorSortId[] = ['status', 'cpu', 'memory', 'traffic', 'latency', 'name'];

  return (
    <div
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="monitor-dashboard"
    >
      {/* Top Header Strip */}
      <div className="rh-pane-header flex-wrap gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <ActivityIcon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" />
          <h1 className="m-0 text-[14px] font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.title')}
          </h1>
          <Badge variant={connBadge.variant} data-testid="monitor-conn-badge" className="gap-1.5">
            {connState === 'connected' && (
              <span className="relative inline-flex h-2 w-2 items-center justify-center" aria-hidden="true">
                <span className="rh-live-ping-ring absolute inline-flex h-full w-full rounded-full bg-current" />
                <span className="relative inline-flex h-1.5 w-1.5 rounded-full bg-current" />
              </span>
            )}
            <span>{connBadge.label}</span>
          </Badge>
          {latestSyncAt && (
            <span
              key={latestSyncAt}
              data-testid="monitor-last-sync"
              title={latestSyncAt}
              className="rh-tick-flash hidden text-[11px] text-[var(--rh-text-muted)] sm:inline"
            >
              {t('core.monitor.lastSync', { time: formatShortTime(latestSyncAt) })}
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {resolvedPanelUrl && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="monitor-open-panel-btn"
              onClick={() => void openExternalUrl(resolvedPanelUrl)}
            >
              <ExternalLinkIcon className="h-3 w-3" />
              <span>{t('core.monitor.openWebPanelBtn')}</span>
            </Button>
          )}
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="monitor-theme-store-btn"
            onClick={() => setThemeStoreOpen(true)}
          >
            <PaletteIcon className="h-3 w-3 text-[var(--rh-primary)]" />
            <span>{t('core.monitor.themeStoreBtn')}</span>
            {activeThemeName && (
              <Badge variant="primary" className="ml-0.5 px-1.5 py-0 text-[9.5px]">
                {activeThemeName}
              </Badge>
            )}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={refreshing}
            data-testid="monitor-refresh-btn"
            onClick={() => void refreshAll()}
          >
            <RefreshCwIcon className={cn('h-3 w-3', refreshing && 'animate-spin')} />
            <span>{t('core.monitor.refreshBtn')}</span>
          </Button>
          {onOpenProbeSettings && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="monitor-hub-settings-btn"
              onClick={onOpenProbeSettings}
            >
              <SettingsIcon className="h-3 w-3" />
              <span>{t('core.monitor.hubSettingsBtn')}</span>
            </Button>
          )}
        </div>
      </div>

      {/* Main Scrollable Content */}
      <div className="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto p-4">
        {showWsFallbackBanner && (
          <Alert variant="warning" data-testid="monitor-ws-fallback-banner">
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <AlertTitle>
                {isZhLocale
                  ? '当前使用 HTTP 轮询兜底（远端面板 WebSocket 广播对象未就绪）'
                  : 'Using HTTP Fallback Polling (Remote WebSocket Broadcaster Unavailable)'}
              </AlertTitle>
              <AlertDescription className="flex flex-col gap-0.5">
                <span>
                  {isZhLocale
                    ? 'RouteHelm 桌面端在连接就绪时通过本地 IPC 零轮询实时推送；当前因远端 CF-Server-Monitor Worker 缺少 METRICS_BROADCASTER Durable Object 绑定，暂时以 HTTP 快照维持更新。前往探针中枢设置重新部署云端面板即可恢复 2 秒级全链路实时推送。'
                    : 'RouteHelm desktop uses zero-polling native local IPC push when connected; HTTP fallback only occurs because the remote CF-Server-Monitor Worker lacks the METRICS_BROADCASTER Durable Object binding. Open Probe Hub Settings to re-deploy the cloud panel and restore 2s end-to-end live push.'}
                </span>
                {wsFallbackErrorExcerpt && (
                  <span
                    className={cn(
                      'truncate text-[10.5px] opacity-85',
                      !hasCjk(wsFallbackErrorExcerpt) && 'mono',
                    )}
                  >
                    {hasCjk(wsFallbackErrorExcerpt)
                      ? wsFallbackErrorExcerpt
                      : stripCjkInMono(wsFallbackErrorExcerpt)}
                  </span>
                )}
              </AlertDescription>
            </div>
            {onOpenProbeSettings && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="monitor-ws-fallback-settings-btn"
                onClick={onOpenProbeSettings}
                className="shrink-0"
              >
                <SettingsIcon className="h-3 w-3" />
                <span>{t('core.monitor.hubSettingsBtn')}</span>
              </Button>
            )}
          </Alert>
        )}
        {errorMsg && (
          <Alert variant="danger" data-testid="monitor-error-alert">
            <AlertDescription>{errorMsg}</AlertDescription>
          </Alert>
        )}
        {noticeMsg && (
          <Alert variant="success" data-testid="monitor-notice-alert">
            <AlertDescription>{noticeMsg}</AlertDescription>
          </Alert>
        )}

        {/* 4 KPI Summary Cards */}
        <section
          className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4"
          data-testid="monitor-kpi-grid"
        >
          <Card>
            <CardContent className="flex flex-col gap-1.5 p-3">
              <div className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-muted)]">
                <span>{t('core.monitor.kpi.onlineTotal')}</span>
                {kpis.warningCount > 0 ? (
                  <Badge variant="danger" className="px-1.5 py-0 text-[10px]">
                    {t('core.monitor.kpi.alertsCount', { count: kpis.warningCount })}
                  </Badge>
                ) : (
                  <Badge variant="success" className="px-1.5 py-0 text-[10px]">
                    {t('core.monitor.kpi.allHealthy')}
                  </Badge>
                )}
              </div>
              <div className="mono text-[20px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
                {kpis.onlineCount} / {kpis.totalCount}
              </div>
              <div className="text-[11px] text-[var(--rh-text-muted)]">
                {t('core.monitor.kpi.onlineSub', { total: kpis.totalCount })}
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardContent className="flex flex-col gap-1.5 p-3">
              <div className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-muted)]">
                <span>{t('core.monitor.kpi.avgCpuMem')}</span>
                <span className="mono text-[10.5px]">CPU / MEM</span>
              </div>
              <div className="mono text-[20px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
                <AnimatedMetric value={kpis.avgCpuPct} format={(v) => `${v.toFixed(1)}%`} /> /{' '}
                <AnimatedMetric value={kpis.avgMemPct} format={(v) => `${v.toFixed(1)}%`} />
              </div>
              <div className="text-[11px] text-[var(--rh-text-muted)]">
                {t('core.monitor.kpi.avgCpuMemSub')}
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardContent className="flex flex-col gap-1.5 p-3">
              <div className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-muted)]">
                <span>{t('core.monitor.kpi.totalBandwidth')}</span>
                <span className="mono text-[10.5px]">
                  <AnimatedMetric
                    value={kpis.totalMonthBytes}
                    format={(v) => formatBytesCompact(v)}
                  />
                </span>
              </div>
              <div className="mono flex flex-wrap items-baseline gap-2.5 text-[16px] font-semibold tabular-nums">
                <span className="inline-flex items-center gap-0.5 text-[var(--rh-primary)]">
                  <ArrowDownIcon className="h-3.5 w-3.5" />
                  <AnimatedMetric value={kpis.totalRxBps} format={(v) => formatBps(v)} />
                </span>
                <span className="inline-flex items-center gap-0.5 text-[var(--rh-success)]">
                  <ArrowUpIcon className="h-3.5 w-3.5" />
                  <AnimatedMetric value={kpis.totalTxBps} format={(v) => formatBps(v)} />
                </span>
              </div>
              <div className="text-[11px] text-[var(--rh-text-muted)]">
                {t('core.monitor.kpi.totalBandwidthSub')}
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardContent className="flex flex-col gap-1.5 p-3">
              <div className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-muted)]">
                <span>{t('core.monitor.kpi.avgLatency')}</span>
                <Badge
                  variant={kpis.avgLossPct >= 5 ? 'danger' : kpis.avgLossPct > 0 ? 'warning' : 'success'}
                  className="mono px-1.5 py-0 text-[10px]"
                >
                  LOSS <AnimatedMetric value={kpis.avgLossPct} format={(v) => `${v.toFixed(1)}%`} />
                </Badge>
              </div>
              <div className="mono flex flex-wrap items-baseline gap-2.5 text-[15px] font-semibold tabular-nums">
                <span className="text-[var(--rh-primary)]">
                  CT{' '}
                  {kpis.avgCtMs > 0 ? (
                    <AnimatedMetric value={kpis.avgCtMs} format={(v) => `${Math.round(v)}ms`} />
                  ) : (
                    '--'
                  )}
                </span>
                <span className="text-[var(--rh-success)]">
                  CU{' '}
                  {kpis.avgCuMs > 0 ? (
                    <AnimatedMetric value={kpis.avgCuMs} format={(v) => `${Math.round(v)}ms`} />
                  ) : (
                    '--'
                  )}
                </span>
                <span className="text-[var(--rh-warning)]">
                  CM{' '}
                  {kpis.avgCmMs > 0 ? (
                    <AnimatedMetric value={kpis.avgCmMs} format={(v) => `${Math.round(v)}ms`} />
                  ) : (
                    '--'
                  )}
                </span>
              </div>
              <div className="truncate text-[11px] text-[var(--rh-text-muted)]">
                {t('core.monitor.subtitle')}
              </div>
            </CardContent>
          </Card>
        </section>

        {/* Toolbar: Search + Filter Chips + Sort + 4-Mode Desktop Layout Switcher */}
        <section
          className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2"
          data-testid="monitor-toolbar"
        >
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            <div className="relative flex w-full max-w-[260px] items-center">
              <SearchIcon className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder={t('core.monitor.searchPlaceholder')}
                aria-label={t('core.monitor.searchPlaceholder')}
                data-testid="monitor-search-input"
                className="h-7 pl-8 text-[11.5px]"
              />
            </div>

            <div className="flex flex-wrap items-center gap-1" data-testid="monitor-filter-chips">
              {filterOptions.map((opt) => {
                const active = filter === opt.id;
                return (
                  <button
                    key={opt.id}
                    type="button"
                    aria-pressed={active}
                    data-testid={`monitor-filter-${opt.id}`}
                    onClick={() => setFilter(opt.id)}
                    className={cn(
                      'inline-flex h-6 cursor-pointer items-center gap-1 rounded-full border px-2.5 text-[11px] font-medium transition-colors',
                      active
                        ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                        : 'border-transparent bg-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                    )}
                  >
                    <span>{t(`core.monitor.filter.${opt.id}`)}</span>
                    <span className="mono text-[10px] opacity-80">{opt.count}</span>
                  </button>
                );
              })}
            </div>
          </div>

          <div className="flex shrink-0 flex-wrap items-center gap-2">
            <div className="flex items-center gap-1.5">
              <span className="text-[11px] text-[var(--rh-text-muted)]">
                {t('core.monitor.sortLabel')}
              </span>
              <Select value={sortBy} onValueChange={(v) => v && setSortBy(v as MonitorSortId)}>
                <SelectTrigger
                  aria-label={t('core.monitor.sortLabel')}
                  data-testid="monitor-sort-select"
                  className="h-7 w-[112px] text-[11.5px]"
                >
                  <SelectValue>{t(`core.monitor.sort.${sortBy}`)}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {sortOptions.map((s) => (
                    <SelectItem key={s} value={s}>
                      {t(`core.monitor.sort.${s}`)}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </div>

            {/* Sparkline Metric Switcher (default: live CPU wave, switchable to RTT) */}
            <div
              role="group"
              aria-label={isZhLocale ? '曲线指标切换' : 'Sparkline metric'}
              data-testid="monitor-sparkline-mode-switcher"
              className="inline-flex items-center rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
            >
              <button
                type="button"
                aria-pressed={sparklineMode === 'cpu'}
                data-testid="monitor-sparkline-cpu"
                onClick={() => setSparklineMode('cpu')}
                className={cn(
                  'inline-flex h-6 cursor-pointer items-center rounded-[var(--rh-radius-sm)] px-2 text-[11px] font-medium transition-colors',
                  sparklineMode === 'cpu'
                    ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                    : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
                )}
              >
                <span className="mono">CPU</span>
              </button>
              <button
                type="button"
                aria-pressed={sparklineMode === 'rtt'}
                data-testid="monitor-sparkline-rtt"
                onClick={() => setSparklineMode('rtt')}
                className={cn(
                  'inline-flex h-6 cursor-pointer items-center rounded-[var(--rh-radius-sm)] px-2 text-[11px] font-medium transition-colors',
                  sparklineMode === 'rtt'
                    ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                    : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
                )}
              >
                <span>{isZhLocale ? '延迟 / RTT' : 'RTT'}</span>
              </button>
            </div>

            {/* 4-Mode Desktop View Switcher */}
            <div
              role="tablist"
              aria-label={t('core.monitor.view.label')}
              data-testid="monitor-view-switcher"
              className="inline-flex items-center rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
            >
              {layoutOptions.map((opt) => {
                const active = layout === opt.id;
                return (
                  <button
                    key={opt.id}
                    type="button"
                    role="tab"
                    aria-selected={active}
                    data-testid={`monitor-view-${opt.id}`}
                    onClick={() => handleSelectLayout(opt.id)}
                    className={cn(
                      'inline-flex h-6 cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] px-2 text-[11px] font-medium transition-colors',
                      active
                        ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                        : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
                    )}
                  >
                    {opt.icon}
                    <span className="hidden md:inline">{t(`core.monitor.view.${opt.id}`)}</span>
                  </button>
                );
              })}
            </div>
          </div>
        </section>

        {/* Fleet Content / Empty States */}
        {!hubConfigured && allItems.length === 0 ? (
          <Card data-testid="monitor-empty-no-hub">
            <CardContent className="flex flex-col items-center justify-center gap-3 py-12 text-center">
              <ActivityIcon className="h-8 w-8 text-[var(--rh-primary)]" />
              <div className="text-[14px] font-semibold text-[var(--rh-text-primary)]">
                {t('core.monitor.empty.noHubTitle')}
              </div>
              <p className="m-0 max-w-[460px] text-[12px] text-[var(--rh-text-muted)]">
                {t('core.monitor.empty.noHubDesc')}
              </p>
              {onOpenProbeSettings && (
                <Button size="sm" variant="primary" onClick={onOpenProbeSettings}>
                  <SettingsIcon className="h-3.5 w-3.5" />
                  <span>{t('core.monitor.empty.configureHubBtn')}</span>
                </Button>
              )}
            </CardContent>
          </Card>
        ) : allItems.length === 0 ? (
          <Card data-testid="monitor-empty-no-devices">
            <CardContent className="flex flex-col items-center justify-center gap-3 py-12 text-center">
              <ServerIcon className="h-8 w-8 text-[var(--rh-primary)]" />
              <div className="text-[14px] font-semibold text-[var(--rh-text-primary)]">
                {t('core.monitor.empty.noDevicesTitle')}
              </div>
              <p className="m-0 max-w-[460px] text-[12px] text-[var(--rh-text-muted)]">
                {t('core.monitor.empty.noDevicesDesc')}
              </p>
              {onOpenHostOverview && (
                <Button size="sm" variant="primary" onClick={() => onOpenHostOverview('')}>
                  <ServerIcon className="h-3.5 w-3.5" />
                  <span>{t('core.monitor.empty.goHostsBtn')}</span>
                </Button>
              )}
            </CardContent>
          </Card>
        ) : visibleItems.length === 0 ? (
          <Card data-testid="monitor-empty-no-match">
            <CardContent className="flex flex-col items-center justify-center gap-2.5 py-10 text-center">
              <div className="text-[13px] font-medium text-[var(--rh-text-primary)]">
                {t('core.monitor.empty.noMatchTitle')}
              </div>
              <Button
                size="xs"
                variant="outline"
                onClick={() => {
                  setSearch('');
                  setFilter('all');
                }}
              >
                {t('core.monitor.empty.clearFilterBtn')}
              </Button>
            </CardContent>
          </Card>
        ) : (
          <>
            {/* VIEW 1: Standard Cards */}
            {layout === 'cards' && (
              <section
                className="grid grid-cols-1 gap-3 lg:grid-cols-2 2xl:grid-cols-3"
                data-testid="monitor-fleet-cards"
              >
                {visibleItems.map((item) => (
                  <Card
                    key={item.key}
                    data-testid={`monitor-card-${item.hostId || item.serverId}`}
                    className={cn(
                      'transition-colors hover:border-[var(--rh-primary-border)]',
                      !item.online && 'border-[var(--rh-danger-border)]/70',
                    )}
                  >
                    <CardContent className="flex flex-col gap-2.5 p-3.5">
                      {/* Card Header */}
                      <div className="flex items-start justify-between gap-2">
                        <div className="flex min-w-0 items-center gap-2">
                          <span
                            className="relative inline-flex h-2.5 w-2.5 shrink-0 items-center justify-center"
                            aria-hidden="true"
                          >
                            {item.online && (
                              <span className="rh-live-ping-ring absolute inline-flex h-full w-full rounded-full bg-[var(--rh-success)]" />
                            )}
                            <span
                              className={cn(
                                'relative inline-flex h-2 w-2 rounded-full',
                                item.online ? 'bg-[var(--rh-success)]' : 'bg-[var(--rh-danger)]',
                              )}
                            />
                          </span>
                          <div className="min-w-0">
                            <button
                              type="button"
                              onClick={() => setDetailItemKey(item.key)}
                              className="max-w-full cursor-pointer truncate border-0 bg-transparent p-0 text-left text-[13px] font-semibold text-[var(--rh-text-primary)] hover:text-[var(--rh-primary)]"
                            >
                              {item.name}
                            </button>
                            <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--rh-text-muted)]">
                              {item.ip && <span className="mono">{stripCjkInMono(item.ip)}</span>}
                              {item.region && <span>· {item.region}</span>}
                              {item.os && (
                                <span className={hasCjk(item.os) ? 'truncate' : 'mono truncate'}>
                                  · {hasCjk(item.os) ? item.os : stripCjkInMono(item.os)}
                                </span>
                              )}
                            </div>
                          </div>
                        </div>

                        <div className="flex shrink-0 flex-wrap items-center gap-1">
                          {!item.bound && (
                            <Badge variant="warning" className="px-1.5 py-0 text-[9.5px]">
                              {t('core.monitor.card.unboundBadge')}
                            </Badge>
                          )}
                          {item.quotaWarn && (
                            <Badge variant="danger" className="px-1.5 py-0 text-[9.5px]">
                              {t('core.monitor.card.quotaWarn')}
                            </Badge>
                          )}
                          {item.highLoad && (
                            <Badge variant="warning" className="px-1.5 py-0 text-[9.5px]">
                              {t('core.monitor.card.highLoad')}
                            </Badge>
                          )}
                          <Badge
                            variant={item.online ? 'success' : 'danger'}
                            className="px-1.5 py-0 text-[10px]"
                          >
                            {item.online
                              ? t('core.monitor.card.online')
                              : t('core.monitor.card.offline')}
                          </Badge>
                        </div>
                      </div>

                      {/* CPU / MEM / DISK Bars */}
                      <div className="grid grid-cols-3 gap-2">
                        <div
                          className="flex flex-col gap-1"
                          title={
                            item.isSharedContainer
                              ? isZhLocale
                                ? `共享容器（${item.virt || 'container'}）环境下 /proc/stat 可能反映宿主机波动`
                                : `Shared container (${item.virt || 'container'}) /proc/stat may reflect physical host load`
                              : undefined
                          }
                        >
                          <div className="flex items-center justify-between text-[10.5px]">
                            <span className="text-[var(--rh-text-muted)]">
                              {t('core.monitor.card.cpu')}
                            </span>
                            <span className="mono font-medium">
                              <AnimatedMetric value={item.cpuPct} format={(v) => `${Math.round(v)}%`} />
                            </span>
                          </div>
                          <Progress
                            value={Math.min(100, Math.round(item.cpuPct))}
                            variant={
                              !item.isSharedContainer && item.cpuPct >= 85
                                ? 'danger'
                                : !item.isSharedContainer && item.cpuPct >= 70
                                  ? 'warning'
                                  : 'default'
                            }
                          />
                        </div>
                        <div className="flex flex-col gap-1">
                          <div className="flex items-center justify-between text-[10.5px]">
                            <span className="text-[var(--rh-text-muted)]">
                              {t('core.monitor.card.memory')}
                            </span>
                            <span className="mono font-medium">
                              <AnimatedMetric value={item.memPct} format={(v) => `${Math.round(v)}%`} />
                            </span>
                          </div>
                          <Progress
                            value={Math.min(100, Math.round(item.memPct))}
                            variant={
                              item.memPct >= 88
                                ? 'danger'
                                : item.memPct >= 75
                                  ? 'warning'
                                  : 'default'
                            }
                          />
                        </div>
                        <div className="flex flex-col gap-1">
                          <div className="flex items-center justify-between text-[10.5px]">
                            <span className="text-[var(--rh-text-muted)]">
                              {t('core.monitor.card.disk')}
                            </span>
                            <span className="mono font-medium">
                              <AnimatedMetric
                                value={item.diskUsedPct}
                                format={(v) => `${Math.round(v)}%`}
                              />
                            </span>
                          </div>
                          <Progress
                            value={Math.min(100, Math.round(item.diskUsedPct))}
                            variant={
                              item.diskUsedPct >= 90
                                ? 'danger'
                                : item.diskUsedPct >= 80
                                  ? 'warning'
                                  : 'default'
                            }
                          />
                        </div>
                      </div>

                      {/* Real-time Speed + Inline Ping Sparkline */}
                      <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-2.5 py-1.5">
                        <div className="flex min-w-0 flex-col gap-0.5 text-[11px]">
                          <div className="mono flex items-center gap-2 tabular-nums">
                            <span className="inline-flex items-center gap-0.5 text-[var(--rh-primary)]">
                              <ArrowDownIcon className="h-3 w-3" />
                              <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
                            </span>
                            <span className="inline-flex items-center gap-0.5 text-[var(--rh-success)]">
                              <ArrowUpIcon className="h-3 w-3" />
                              <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
                            </span>
                          </div>
                          <div className="mono flex items-center gap-2 text-[10.5px] text-[var(--rh-text-muted)] tabular-nums">
                            <span>
                              CT{' '}
                              {item.carrierRttMs.CT > 0 ? (
                                <AnimatedMetric
                                  value={item.carrierRttMs.CT}
                                  format={(v) => `${Math.round(v)}ms`}
                                />
                              ) : (
                                '--'
                              )}
                            </span>
                            <span>
                              CU{' '}
                              {item.carrierRttMs.CU > 0 ? (
                                <AnimatedMetric
                                  value={item.carrierRttMs.CU}
                                  format={(v) => `${Math.round(v)}ms`}
                                />
                              ) : (
                                '--'
                              )}
                            </span>
                            <span>
                              CM{' '}
                              {item.carrierRttMs.CM > 0 ? (
                                <AnimatedMetric
                                  value={item.carrierRttMs.CM}
                                  format={(v) => `${Math.round(v)}ms`}
                                />
                              ) : (
                                '--'
                              )}
                            </span>
                          </div>
                        </div>
                        <InlineLiveSparkline item={item} mode={sparklineMode} />
                      </div>

                      {/* Tags + Footer Quick Actions */}
                      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2">
                        <div className="flex min-w-0 flex-wrap items-center gap-1">
                          {item.nodes.length > 0 && (
                            <Badge
                              variant="primary"
                              className="cursor-pointer px-1.5 py-0 text-[10px]"
                              onClick={() => onOpenSubscriptions?.()}
                            >
                              {t('core.monitor.card.nodesCount', { count: item.nodes.length })}
                            </Badge>
                          )}
                          {item.uptimeSec > 0 && (
                            <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                              {formatUptimeShort(item.uptimeSec)}
                            </Badge>
                          )}
                          {item.lastReportAt && (
                            <Badge
                              key={item.lastReportAt}
                              variant="neutral"
                              className="mono rh-tick-flash px-1.5 py-0 text-[10px]"
                              title={item.lastReportAt}
                            >
                              {formatShortTime(item.lastReportAt)}
                            </Badge>
                          )}
                          {item.tags.slice(0, 3).map((tag) => (
                            <Badge key={tag} variant="neutral" className="px-1.5 py-0 text-[10px]">
                              {tag}
                            </Badge>
                          ))}
                        </div>

                        <div className="flex shrink-0 items-center gap-1">
                          {item.bound && item.hostId && onOpenHostSsh && (
                            <Button
                              type="button"
                              size="xs"
                              variant="ghost"
                              aria-label={`${t('core.monitor.detail.openSshBtn')} ${item.name}`}
                              onClick={() => onOpenHostSsh(item.hostId as string)}
                            >
                              <TerminalIcon className="h-3 w-3" />
                            </Button>
                          )}
                          {item.bound && item.hostId && onRunHostFlow && (
                            <Button
                              type="button"
                              size="xs"
                              variant="ghost"
                              aria-label={`${t('core.monitor.detail.runFlowBtn')} ${item.name}`}
                              onClick={() => onRunHostFlow(item.hostId as string)}
                            >
                              <PlayIcon className="h-3 w-3" />
                            </Button>
                          )}
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            data-testid={`monitor-inspect-${item.hostId || item.serverId}`}
                            onClick={() => setDetailItemKey(item.key)}
                          >
                            <EyeIcon className="h-3 w-3" />
                            <span>{t('core.monitor.card.inspectBtn')}</span>
                          </Button>
                        </div>
                      </div>
                    </CardContent>
                  </Card>
                ))}
              </section>
            )}

            {/* VIEW 2: Compact High-Density Grid */}
            {layout === 'compact' && (
              <section
                className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4"
                data-testid="monitor-fleet-compact"
              >
                {visibleItems.map((item) => (
                  <button
                    key={item.key}
                    type="button"
                    data-testid={`monitor-compact-${item.hostId || item.serverId}`}
                    onClick={() => setDetailItemKey(item.key)}
                    className={cn(
                      'flex cursor-pointer flex-col gap-1.5 rounded-[var(--rh-radius-md)] border bg-[var(--rh-bg-surface)] p-2.5 text-left transition-colors hover:border-[var(--rh-primary-border)]',
                      item.online
                        ? 'border-[var(--rh-border-subtle)]'
                        : 'border-[var(--rh-danger-border)]/70',
                    )}
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <div className="flex min-w-0 items-center gap-1.5">
                        <span
                          className="relative inline-flex h-2 w-2 shrink-0 items-center justify-center"
                          aria-hidden="true"
                        >
                          {item.online && (
                            <span className="rh-live-ping-ring absolute inline-flex h-full w-full rounded-full bg-[var(--rh-success)]" />
                          )}
                          <span
                            className={cn(
                              'relative inline-flex h-1.5 w-1.5 rounded-full',
                              item.online ? 'bg-[var(--rh-success)]' : 'bg-[var(--rh-danger)]',
                            )}
                          />
                        </span>
                        <span className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
                          {item.name}
                        </span>
                      </div>
                      <span
                        className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]"
                        title={item.lastReportAt || undefined}
                      >
                        {item.avgRttMs > 0 ? (
                          <AnimatedMetric value={item.avgRttMs} format={(v) => `${Math.round(v)}ms`} />
                        ) : item.lastReportAt ? (
                          formatShortTime(item.lastReportAt)
                        ) : (
                          '--'
                        )}
                      </span>
                    </div>
                    <div className="mono flex items-center justify-between gap-2 text-[10.5px] tabular-nums text-[var(--rh-text-secondary)]">
                      <span>
                        C <AnimatedMetric value={item.cpuPct} format={(v) => `${Math.round(v)}%`} />
                      </span>
                      <span>
                        M <AnimatedMetric value={item.memPct} format={(v) => `${Math.round(v)}%`} />
                      </span>
                      <span>
                        D{' '}
                        <AnimatedMetric value={item.diskUsedPct} format={(v) => `${Math.round(v)}%`} />
                      </span>
                    </div>
                    <div className="mono flex items-center justify-between gap-2 text-[10.5px] tabular-nums text-[var(--rh-text-muted)]">
                      <span className="text-[var(--rh-primary)]">
                        ↓ <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
                      </span>
                      <span className="text-[var(--rh-success)]">
                        ↑ <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
                      </span>
                      {item.lastReportAt && (
                        <span
                          key={item.lastReportAt}
                          className="rh-tick-flash text-[10px] opacity-80"
                          title={item.lastReportAt}
                        >
                          {formatShortTime(item.lastReportAt)}
                        </span>
                      )}
                    </div>
                  </button>
                ))}
              </section>
            )}

            {/* VIEW 3: Operations Table */}
            {layout === 'table' && (
              <Card data-testid="monitor-fleet-table">
                <CardContent className="p-0">
                  <div className="overflow-x-auto">
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>{t('core.monitor.table.host')}</TableHead>
                          <TableHead>{t('core.monitor.table.status')}</TableHead>
                          <TableHead>{t('core.monitor.table.cpu')}</TableHead>
                          <TableHead>{t('core.monitor.table.memory')}</TableHead>
                          <TableHead>{t('core.monitor.table.disk')}</TableHead>
                          <TableHead>{t('core.monitor.table.speed')}</TableHead>
                          <TableHead>{t('core.monitor.table.monthly')}</TableHead>
                          <TableHead>{t('core.monitor.table.latency')}</TableHead>
                          <TableHead>{t('core.monitor.table.uptime')}</TableHead>
                          <TableHead>{t('core.monitor.table.actions')}</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {visibleItems.map((item) => (
                          <TableRow key={item.key} data-testid={`monitor-row-${item.hostId || item.serverId}`}>
                            <TableCell>
                              <div className="flex flex-col">
                                <button
                                  type="button"
                                  onClick={() => setDetailItemKey(item.key)}
                                  className="cursor-pointer border-0 bg-transparent p-0 text-left font-medium text-[var(--rh-text-primary)] hover:text-[var(--rh-primary)]"
                                >
                                  {item.name}
                                </button>
                                <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                                  {[item.region, item.ip].filter(Boolean).join(' · ') || '--'}
                                </span>
                              </div>
                            </TableCell>
                            <TableCell>
                              <div className="flex flex-col items-start gap-0.5">
                                <Badge variant={item.online ? 'success' : 'danger'} className="text-[10px]">
                                  {item.online
                                    ? t('core.monitor.card.online')
                                    : t('core.monitor.card.offline')}
                                </Badge>
                                {item.lastReportAt && (
                                  <span
                                    key={item.lastReportAt}
                                    className="mono rh-tick-flash text-[10px] text-[var(--rh-text-muted)]"
                                    title={item.lastReportAt}
                                  >
                                    {formatShortTime(item.lastReportAt)}
                                  </span>
                                )}
                              </div>
                            </TableCell>
                            <TableCell className="mono tabular-nums">
                              <AnimatedMetric value={item.cpuPct} format={(v) => `${v.toFixed(1)}%`} />
                            </TableCell>
                            <TableCell className="mono tabular-nums">
                              <AnimatedMetric value={item.memPct} format={(v) => `${v.toFixed(1)}%`} />
                            </TableCell>
                            <TableCell className="mono tabular-nums">
                              <AnimatedMetric
                                value={item.diskUsedPct}
                                format={(v) => `${Math.round(v)}%`}
                              />
                            </TableCell>
                            <TableCell className="mono whitespace-nowrap text-[11px] tabular-nums">
                              ↓ <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} /> / ↑{' '}
                              <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
                            </TableCell>
                            <TableCell className="mono whitespace-nowrap text-[11px] tabular-nums">
                              <AnimatedMetric
                                value={item.monthRxBytes + item.monthTxBytes}
                                format={(v) => formatBytesCompact(v)}
                              />
                            </TableCell>
                            <TableCell className="mono whitespace-nowrap text-[11px] tabular-nums">
                              {item.carrierRttMs.CT > 0 ? (
                                <AnimatedMetric
                                  value={item.carrierRttMs.CT}
                                  format={(v) => `${Math.round(v)}`}
                                />
                              ) : (
                                '--'
                              )}
                              /
                              {item.carrierRttMs.CU > 0 ? (
                                <AnimatedMetric
                                  value={item.carrierRttMs.CU}
                                  format={(v) => `${Math.round(v)}`}
                                />
                              ) : (
                                '--'
                              )}
                              /
                              {item.carrierRttMs.CM > 0 ? (
                                <AnimatedMetric
                                  value={item.carrierRttMs.CM}
                                  format={(v) => `${Math.round(v)}`}
                                />
                              ) : (
                                '--'
                              )}
                              ms
                            </TableCell>
                            <TableCell className="mono whitespace-nowrap text-[11px] tabular-nums">
                              {item.uptimeSec > 0 ? formatUptimeShort(item.uptimeSec) : '--'}
                            </TableCell>
                            <TableCell>
                              <div className="flex items-center gap-1">
                                {item.bound && item.hostId && onOpenHostSsh && (
                                  <Button
                                    type="button"
                                    size="xs"
                                    variant="ghost"
                                    aria-label={t('core.monitor.detail.openSshBtn')}
                                    onClick={() => onOpenHostSsh(item.hostId as string)}
                                  >
                                    <TerminalIcon className="h-3 w-3" />
                                  </Button>
                                )}
                                <Button
                                  type="button"
                                  size="xs"
                                  variant="outline"
                                  onClick={() => setDetailItemKey(item.key)}
                                >
                                  <EyeIcon className="h-3 w-3" />
                                </Button>
                              </div>
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </div>
                </CardContent>
              </Card>
            )}

            {/* VIEW 4: Atlas Hairline Monospace Grid */}
            {layout === 'atlas' && (
              <section
                className="grid grid-cols-1 gap-2.5 lg:grid-cols-2"
                data-testid="monitor-fleet-atlas"
              >
                {visibleItems.map((item) => {
                  const peakRtt = Math.max(
                    item.carrierRttMs.CT,
                    item.carrierRttMs.CU,
                    item.carrierRttMs.CM,
                    ...item.sparkline.map((p) => Math.max(p.CT, p.CU, p.CM)),
                  );
                  return (
                    <div
                      key={item.key}
                      data-testid={`monitor-atlas-${item.hostId || item.serverId}`}
                      onClick={() => setDetailItemKey(item.key)}
                      role="button"
                      tabIndex={0}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault();
                          setDetailItemKey(item.key);
                        }
                      }}
                      className="flex cursor-pointer flex-col gap-2 border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-3 transition-colors hover:border-[var(--rh-primary)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]"
                    >
                      <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] pb-1.5">
                        <div className="flex min-w-0 items-center gap-2">
                          <span
                            className={cn(
                              'mono text-[11px] font-semibold',
                              item.online ? 'text-[var(--rh-success)]' : 'text-[var(--rh-danger)]',
                            )}
                          >
                            {item.online ? '[UP]' : '[DN]'}
                          </span>
                          <span className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                            {item.name}
                          </span>
                          {item.ip && (
                            <span className="mono hidden text-[11px] text-[var(--rh-text-muted)] sm:inline">
                              {stripCjkInMono(item.ip)}
                            </span>
                          )}
                        </div>
                        <span
                          key={item.lastReportAt || 'none'}
                          className="mono rh-tick-flash shrink-0 text-[10.5px] text-[var(--rh-text-muted)]"
                          title={item.lastReportAt || undefined}
                        >
                          {`${item.uptimeSec > 0 ? `UP ${formatUptimeShort(item.uptimeSec)}` : 'UP --'}${item.lastReportAt ? ` | ${formatShortTime(item.lastReportAt)}` : ''}`}
                        </span>
                      </div>

                      <div className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_auto]">
                        <div className="mono flex flex-col gap-1 text-[11px] tabular-nums text-[var(--rh-text-secondary)]">
                          <div>
                            <AnimatedMetric
                              value={item.cpuPct}
                              format={(v) =>
                                `CPU ${formatAsciiBar(v)} ${Math.round(v).toString().padStart(3, ' ')}%`
                              }
                            />
                          </div>
                          <div>
                            <AnimatedMetric
                              value={item.memPct}
                              format={(v) =>
                                `MEM ${formatAsciiBar(v)} ${Math.round(v).toString().padStart(3, ' ')}%`
                              }
                            />
                          </div>
                          <div>
                            <AnimatedMetric
                              value={item.diskUsedPct}
                              format={(v) =>
                                `DSK ${formatAsciiBar(v)} ${Math.round(v).toString().padStart(3, ' ')}%`
                              }
                            />
                          </div>
                          <div className="text-[var(--rh-text-muted)]">
                            NET RX <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} /> | TX{' '}
                            <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
                          </div>
                        </div>

                        <div className="flex flex-col items-end justify-between gap-1">
                          <div className="text-[10px] text-[var(--rh-text-muted)]">
                            {sparklineMode === 'cpu'
                              ? isZhLocale
                                ? '实时 CPU / 流量趋势'
                                : 'Live CPU / Net Trend'
                              : t('core.monitor.atlas.sparklineTitle')}
                          </div>
                          <InlineLiveSparkline
                            item={item}
                            mode={sparklineMode}
                            width={150}
                            height={36}
                          />
                          <div className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                            {sparklineMode === 'rtt' ? (
                              peakRtt > 0 ? (
                                <>
                                  PEAK{' '}
                                  <AnimatedMetric
                                    value={peakRtt}
                                    format={(v) => `${Math.round(v)}ms`}
                                  />
                                </>
                              ) : (
                                'PEAK --'
                              )
                            ) : item.hasTelemetry ? (
                              <>
                                CPU{' '}
                                <AnimatedMetric
                                  value={item.cpuPct}
                                  format={(v) => `${v.toFixed(1)}%`}
                                />
                              </>
                            ) : (
                              'CPU --'
                            )}
                          </div>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </section>
            )}
          </>
        )}

        {/* Unbound External Panel Devices Reconciliation Strip */}
        {unboundServers.length > 0 && (
          <Card
            data-testid="monitor-reconcile-panel"
            className="border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)]/25"
          >
            <CardContent className="flex flex-col gap-3 p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <AlertTriangleIcon className="h-4 w-4 shrink-0 text-[var(--rh-warning)]" />
                  <div>
                    <div className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                      {t('core.monitor.reconcile.bannerTitle', { count: unboundServers.length })}
                    </div>
                    <div className="text-[11px] text-[var(--rh-text-muted)]">
                      {t('core.monitor.reconcile.bannerDesc')}
                    </div>
                  </div>
                </div>
              </div>

              <div className="flex flex-col gap-2">
                {unboundServers.map((srv) => {
                  const isBusy = adoptingId === srv.serverId;
                  const isLinking = linkingServerId === srv.serverId;
                  return (
                    <div
                      key={srv.serverId}
                      data-testid={`monitor-unbound-row-${srv.serverId}`}
                      className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2 text-[12px]"
                    >
                      <div className="flex min-w-0 flex-col gap-0.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-semibold text-[var(--rh-text-primary)]">
                            {srv.name || srv.serverId}
                          </span>
                          <Badge variant={srv.online ? 'success' : 'danger'} className="text-[10px]">
                            {srv.online
                              ? t('core.monitor.card.online')
                              : t('core.monitor.card.offline')}
                          </Badge>
                          {srv.ip && (
                            <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(srv.ip)}
                            </span>
                          )}
                        </div>
                        <div className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                          {stripCjkInMono(
                            `${srv.os || 'Linux'} | CPU ${Math.round(srv.cpuPct)}% | MEM ${Math.round(srv.memPct)}% | RX ${formatBps(srv.netInSpeed)}`,
                          )}
                        </div>
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5">
                        {isLinking ? (
                          <>
                            <Select
                              value={linkTargetHostId}
                              onValueChange={(v) => v && setLinkTargetHostId(v)}
                            >
                              <SelectTrigger
                                aria-label={t('core.monitor.reconcile.selectHostPlaceholder')}
                                data-testid={`monitor-link-select-${srv.serverId}`}
                                className="h-7 w-[180px] text-[11.5px]"
                              >
                                <SelectValue>
                                  {hosts.find((h) => h.id === linkTargetHostId)?.name ||
                                    t('core.monitor.reconcile.selectHostPlaceholder')}
                                </SelectValue>
                              </SelectTrigger>
                              <SelectPopup>
                                {hosts.map((h) => (
                                  <SelectItem key={h.id} value={h.id}>
                                    {h.name}
                                  </SelectItem>
                                ))}
                              </SelectPopup>
                            </Select>
                            <Button
                              type="button"
                              size="xs"
                              variant="primary"
                              disabled={!linkTargetHostId || isBusy}
                              data-testid={`monitor-link-confirm-${srv.serverId}`}
                              onClick={() => void handleConfirmLinkHost(srv)}
                            >
                              {isBusy && <Loader2 className="h-3 w-3 animate-spin" />}
                              <span>{t('core.monitor.reconcile.confirmLinkBtn')}</span>
                            </Button>
                            <Button
                              type="button"
                              size="xs"
                              variant="ghost"
                              onClick={() => {
                                setLinkingServerId(null);
                                setLinkTargetHostId('');
                              }}
                            >
                              {t('core.confirm.cancel')}
                            </Button>
                          </>
                        ) : (
                          <>
                            <Button
                              type="button"
                              size="xs"
                              variant="primary"
                              disabled={Boolean(adoptingId)}
                              data-testid={`monitor-adopt-btn-${srv.serverId}`}
                              onClick={() => void handleAdoptNewHost(srv)}
                            >
                              {isBusy ? (
                                <Loader2 className="h-3 w-3 animate-spin" />
                              ) : (
                                <PlusCircleIcon className="h-3 w-3" />
                              )}
                              <span>
                                {isBusy
                                  ? t('core.monitor.reconcile.adoptingBtn')
                                  : t('core.monitor.reconcile.adoptBtn')}
                              </span>
                            </Button>
                            {hosts.length > 0 && (
                              <Button
                                type="button"
                                size="xs"
                                variant="outline"
                                disabled={Boolean(adoptingId)}
                                data-testid={`monitor-link-btn-${srv.serverId}`}
                                onClick={() => {
                                  setLinkingServerId(srv.serverId);
                                  setLinkTargetHostId(hosts[0]?.id || '');
                                }}
                              >
                                <Link2Icon className="h-3 w-3" />
                                <span>{t('core.monitor.reconcile.linkBtn')}</span>
                              </Button>
                            )}
                          </>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            </CardContent>
          </Card>
        )}

        {/* Collapsible Unmonitored RouteHelm Hosts Strip (excluded from 1:1 Web Panel counts & KPIs) */}
        {unmonitoredHosts.length > 0 && (
          <Card
            data-testid="monitor-unmonitored-panel"
            className="border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
          >
            <CardContent className="flex flex-col gap-2.5 p-3">
              <button
                type="button"
                aria-expanded={unmonitoredExpanded}
                data-testid="monitor-unmonitored-toggle"
                onClick={() => setUnmonitoredExpanded((v) => !v)}
                className="flex w-full cursor-pointer items-center justify-between gap-2 border-0 bg-transparent p-0 text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]"
              >
                <div className="flex min-w-0 items-center gap-2">
                  {unmonitoredExpanded ? (
                    <ChevronDownIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                  ) : (
                    <ChevronRightIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                  )}
                  <ServerIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                  <div className="min-w-0">
                    <div className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                      {isZhLocale
                        ? `未安装探针的 RouteHelm 主机（${unmonitoredHosts.length} 台）`
                        : `Unmonitored RouteHelm Hosts (${unmonitoredHosts.length})`}
                    </div>
                    <div className="truncate text-[11px] text-[var(--rh-text-muted)]">
                      {isZhLocale
                        ? '尚未部署监控探针，不计入上方大盘统计；展开可按需一键部署。'
                        : 'Not yet reporting to the probe panel and excluded from fleet counts above.'}
                    </div>
                  </div>
                </div>
                <Badge variant="neutral" className="mono shrink-0 px-2 py-0 text-[10.5px]">
                  {unmonitoredHosts.length}
                </Badge>
              </button>

              {unmonitoredExpanded && (
                <div
                  className="flex flex-col gap-1.5 border-t border-[var(--rh-border-subtle)] pt-2.5"
                  data-testid="monitor-unmonitored-list"
                >
                  {unmonitoredHosts.map((h) => {
                    const isDeploying = deployingHostId === h.id;
                    return (
                      <div
                        key={h.id}
                        data-testid={`monitor-unmonitored-row-${h.id}`}
                        className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-[12px]"
                      >
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          <span className="font-medium text-[var(--rh-text-primary)]">
                            {h.name}
                          </span>
                          {h.host && (
                            <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(h.host)}
                            </span>
                          )}
                          {h.region && (
                            <span className="text-[11px] text-[var(--rh-text-muted)]">
                              · {h.region}
                            </span>
                          )}
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          {onOpenHostOverview && (
                            <Button
                              type="button"
                              size="xs"
                              variant="ghost"
                              onClick={() => onOpenHostOverview(h.id)}
                            >
                              <EyeIcon className="h-3 w-3" />
                              <span>{t('core.monitor.card.inspectBtn')}</span>
                            </Button>
                          )}
                          <Button
                            type="button"
                            size="xs"
                            variant="primary"
                            disabled={Boolean(deployingHostId)}
                            data-testid={`monitor-deploy-probe-${h.id}`}
                            onClick={() => void handleDeployProbeToHost(h)}
                          >
                            {isDeploying ? (
                              <Loader2 className="h-3 w-3 animate-spin" />
                            ) : (
                              <RocketIcon className="h-3 w-3" />
                            )}
                            <span>
                              {isDeploying
                                ? isZhLocale
                                  ? '部署中...'
                                  : 'Deploying...'
                                : isZhLocale
                                  ? '部署探针'
                                  : 'Deploy Probe'}
                            </span>
                          </Button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        )}
      </div>

      {/* Centered Node Detail Dialog (780px) */}
      <MonitorDetailDialog
        item={activeDetailItem}
        panelUrl={resolvedPanelUrl}
        locale={locale}
        onClose={() => setDetailItemKey(null)}
        onOpenHostSsh={onOpenHostSsh}
        onOpenHostSftp={onOpenHostSftp}
        onOpenHostOverview={onOpenHostOverview}
        onRunHostFlow={onRunHostFlow}
        onAskAgent={handleAskAgentAboutItem}
      />

      {/* Cloud CFSM-Theme-Store Dialog (880px) */}
      <CloudThemeStoreDialog
        open={themeStoreOpen}
        locale={locale}
        onOpenChange={setThemeStoreOpen}
        onThemeApplied={(res) => {
          if (res.activeThemeName) {
            setActiveThemeName(res.activeThemeName);
          }
          setNoticeMsg(
            t('core.monitor.themeStore.appliedNotice', {
              name: res.activeThemeName || t('core.monitor.themeStore.officialDefault'),
            }),
          );
        }}
      />
    </div>
  );
}

export const MonitorDashboard = memo(MonitorDashboardImpl);
MonitorDashboard.displayName = 'MonitorDashboard';
