import {
  ActivityIcon,
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowDownWideNarrowIcon,
  ArrowUpIcon,
  ArrowUpNarrowWideIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  EyeIcon,
  GlobeIcon,
  Grid2x2Icon,
  LayersIcon,
  LayoutGridIcon,
  Link2Icon,
  Loader2,
  PaletteIcon,
  PlusCircleIcon,
  RefreshCwIcon,
  RocketIcon,
  SearchIcon,
  ServerIcon,
  SettingsIcon,
  SparklesIcon,
  TableIcon,
  TerminalSquareIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { lazy, memo, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Card,
  CardContent,
  Input,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  cn,
} from '@/components/ui';
import {
  HostsApi,
  ProbeApi,
  SubscriptionsApi,
  type CFPanelServerDTO,
  type HostRecord,
  type MonitorDashboardLayout,
  type MonitorDashboardTheme,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import { formatBps } from '@/lib/probe-types';
import {
  applyMonitorSnapshot,
  getPanelServersSnapshot,
  getTelemetryByHostSnapshot,
  setHostsSnapshot,
  setMonitorMeta,
  useHostsSnapshot,
  useMonitorMeta,
  usePanelServers,
  useProbeHubStatus,
  useTelemetryByHost,
} from '@/lib/runtime-stores';
import type { Settings } from '@/lib/settings-schema';
import type { ProxyNode } from '@/lib/subscription-types';
import { AnimatedMetric } from './AnimatedMetric';
import {
  MonitorAtlasItem,
  MonitorCardItem,
  MonitorCompactItem,
  MonitorTableView,
} from './MonitorFleetViews';
import {
  getSkinDefinition,
  MONITOR_SKIN_CATALOG,
  normalizeMonitorTheme,
  resolveMonitorSkin,
} from './monitorSkins';
import {
  buildHostStaticMetaMap,
  buildMonitorFleet,
  defaultSortDirFor,
  formatBytesCompact,
  formatShortTime,
  getRttTone,
  groupMonitorItemsByRegion,
  isSafeHttpUrl,
  isWsFallbackError,
  openExternalUrl,
  pickLatestIso,
  sortMonitorItems,
  type MonitorFilterId,
  type MonitorItem,
  type MonitorSortDir,
  type MonitorSortId,
  type MonitorSparklineMode,
} from './monitorUtils';

const LazyCloudThemeStoreDialog = lazy(() =>
  import('./CloudThemeStoreDialog').then((m) => ({ default: m.CloudThemeStoreDialog })),
);
const LazyMonitorDetailDialog = lazy(() =>
  import('./MonitorDetailDialog').then((m) => ({ default: m.MonitorDetailDialog })),
);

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
  onSaveDashboardTheme?: (theme: MonitorDashboardTheme) => void | Promise<void>;
}

const VALID_LAYOUTS: MonitorDashboardLayout[] = ['cards', 'compact', 'table', 'atlas'];

function normalizeLayout(raw?: string): MonitorDashboardLayout {
  if (raw && (VALID_LAYOUTS as string[]).includes(raw)) {
    return raw as MonitorDashboardLayout;
  }
  return 'cards';
}

function kpiRttToneClass(ms: number): string {
  const tone = getRttTone(ms);
  if (tone === 'success') return 'text-[var(--rh-success)]';
  if (tone === 'warning') return 'text-[var(--rh-warning)]';
  if (tone === 'danger') return 'text-[var(--rh-danger)]';
  return 'text-[var(--rh-text-muted)]';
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
  onSaveDashboardTheme,
}: MonitorDashboardProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  const telemetryByHost = useTelemetryByHost();
  const hubStatus = useProbeHubStatus();
  const storeHosts = useHostsSnapshot();
  const panelServers = usePanelServers();
  const monitorMeta = useMonitorMeta();

  const hosts = hostsProp && hostsProp.length > 0 ? hostsProp : storeHosts;
  const activeThemeName = monitorMeta.activeThemeName;

  const [nodes, setNodes] = useState<ProxyNode[]>([]);
  const [localHydrated, setLocalHydrated] = useState<boolean>(
    () =>
      monitorMeta.hydrated ||
      Object.keys(getTelemetryByHostSnapshot()).length > 0 ||
      getPanelServersSnapshot().length > 0,
  );
  const [refreshing, setRefreshing] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  const [search, setSearch] = useState('');
  const [filter, setFilter] = useState<MonitorFilterId>('all');
  const [regionFilter, setRegionFilter] = useState<string>('all');
  const [groupByRegion, setGroupByRegion] = useState(false);
  const [collapsedRegions, setCollapsedRegions] = useState<Record<string, boolean>>({});
  const [sortBy, setSortBy] = useState<MonitorSortId>('status');
  const [sortDir, setSortDir] = useState<MonitorSortDir>(() => defaultSortDirFor('status'));
  const [sparklineMode, setSparklineMode] = useState<MonitorSparklineMode>('cpu');
  const [layout, setLayout] = useState<MonitorDashboardLayout>(() =>
    normalizeLayout(settings.probeHub?.dashboardLayout),
  );
  const [themePref, setThemePref] = useState<MonitorDashboardTheme>(() =>
    normalizeMonitorTheme(settings.probeHub?.dashboardTheme),
  );

  const [detailItemKey, setDetailItemKey] = useState<string | null>(null);
  const [themeStoreOpen, setThemeStoreOpen] = useState(false);

  const [adoptingId, setAdoptingId] = useState<string | null>(null);
  const [linkingServerId, setLinkingServerId] = useState<string | null>(null);
  const [linkTargetHostId, setLinkTargetHostId] = useState('');

  const [unmonitoredExpanded, setUnmonitoredExpanded] = useState(false);
  const [deployingHostId, setDeployingHostId] = useState<string | null>(null);

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const lastThemeNonceRef = useRef(0);
  const lastHostsRefreshTickRef = useRef(hostsRefreshTick);

  useEffect(() => {
    if (settings.probeHub?.dashboardLayout) {
      setLayout(normalizeLayout(settings.probeHub.dashboardLayout));
    }
  }, [settings.probeHub?.dashboardLayout]);

  useEffect(() => {
    if (settings.probeHub?.dashboardTheme) {
      setThemePref(normalizeMonitorTheme(settings.probeHub.dashboardTheme));
    }
  }, [settings.probeHub?.dashboardTheme]);

  useEffect(() => {
    if (openThemeStoreNonce > 0 && openThemeStoreNonce !== lastThemeNonceRef.current) {
      lastThemeNonceRef.current = openThemeStoreNonce;
      setThemeStoreOpen(true);
    }
  }, [openThemeStoreNonce]);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey) return;
      if (detailItemKey !== null || themeStoreOpen) return;
      const target = e.target as HTMLElement | null;
      const tag = target?.tagName?.toLowerCase();
      if (tag === 'input' || tag === 'textarea' || tag === 'select' || target?.isContentEditable) {
        return;
      }
      e.preventDefault();
      searchInputRef.current?.focus();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [detailItemKey, themeStoreOpen]);

  const hydrateLocal = useCallback(async (triggerBackgroundRefreshIfStale = false) => {
    setErrorMsg('');
    try {
      const [hList, nodeList, snap] = await Promise.all([
        HostsApi.list().catch(() => null),
        SubscriptionsApi.listNodes().catch(() => [] as ProxyNode[]),
        ProbeApi.getMonitorSnapshot().catch(() => null),
      ]);
      if (Array.isArray(hList)) {
        setHostsSnapshot(hList);
      }
      if (Array.isArray(nodeList)) {
        setNodes(nodeList);
      }
      if (snap) {
        applyMonitorSnapshot(snap);
      }
      setLocalHydrated(true);

      if (triggerBackgroundRefreshIfStale && snap?.panelServersStale) {
        setMonitorMeta({ syncing: true });
        void ProbeApi.refreshMonitor()
          .then((nextSnap) => {
            if (nextSnap) applyMonitorSnapshot(nextSnap);
          })
          .catch(() => {
            setMonitorMeta({ syncing: false });
          });
      }
    } catch (err) {
      setLocalHydrated(true);
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  }, []);

  const refreshManual = useCallback(async () => {
    setRefreshing(true);
    setErrorMsg('');
    try {
      const [hList, nodeList, snap] = await Promise.all([
        HostsApi.list().catch(() => null),
        SubscriptionsApi.listNodes().catch(() => [] as ProxyNode[]),
        ProbeApi.refreshMonitor().catch(() => null),
      ]);
      if (Array.isArray(hList)) {
        setHostsSnapshot(hList);
      }
      if (Array.isArray(nodeList)) {
        setNodes(nodeList);
      }
      if (snap) {
        applyMonitorSnapshot(snap);
      }
      setLocalHydrated(true);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    void hydrateLocal(true);
  }, [hydrateLocal]);

  useEffect(() => {
    if (hostsRefreshTick === lastHostsRefreshTickRef.current) return;
    lastHostsRefreshTickRef.current = hostsRefreshTick;
    void hydrateLocal(false);
  }, [hostsRefreshTick, hydrateLocal]);

  useEffect(() => {
    if (typeof document === 'undefined' || typeof document.addEventListener !== 'function') {
      return;
    }
    const onVisibility = () => {
      if (!document.hidden) {
        void ProbeApi.getMonitorSnapshot()
          .then((snap) => {
            if (snap) applyMonitorSnapshot(snap);
          })
          .catch(() => {});
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, []);

  const connState = hubStatus?.connectionState ?? 'disconnected';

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

  const resolvedSkin = useMemo(() => {
    const hasMetaTheme = Boolean(monitorMeta.activeThemeUrl || monitorMeta.activeThemeName);
    const effectiveUrl = hasMetaTheme
      ? monitorMeta.activeThemeUrl
      : settings.probeHub?.defaultThemeUrl;
    return resolveMonitorSkin(themePref, effectiveUrl, monitorMeta.activeThemeName);
  }, [
    themePref,
    monitorMeta.activeThemeUrl,
    monitorMeta.activeThemeName,
    settings.probeHub?.defaultThemeUrl,
  ]);
  const resolvedSkinDef = getSkinDefinition(resolvedSkin);

  const staticMetaByHost = useMemo(() => buildHostStaticMetaMap(hosts, locale), [hosts, locale]);

  const { unboundServers, unmonitoredHosts, allItems, kpis } = useMemo(
    () =>
      buildMonitorFleet({
        hosts,
        telemetryByHost,
        panelServers,
        nodes,
        locale,
        monthlyQuotaWarnPct: settings.probeHub?.monthlyQuotaWarnPct,
        staticMetaByHost,
      }),
    [
      hosts,
      telemetryByHost,
      panelServers,
      nodes,
      locale,
      settings.probeHub?.monthlyQuotaWarnPct,
      staticMetaByHost,
    ],
  );

  const regionCatalog = useMemo(
    () => groupMonitorItemsByRegion(allItems, t('core.monitor.region.other'), locale),
    [allItems, locale],
  );
  const showRegionBar = regionCatalog.length >= 2;

  useEffect(() => {
    if (regionFilter !== 'all' && !regionCatalog.some((g) => g.regionKey === regionFilter)) {
      setRegionFilter('all');
    }
  }, [regionCatalog, regionFilter]);

  const visibleItems = useMemo(() => {
    const q = search.trim().toLowerCase();
    const filtered = allItems.filter((item) => {
      if (filter === 'online' && !item.online) return false;
      if (filter === 'offline' && item.online) return false;
      if (filter === 'warning' && !item.hasWarning) return false;
      if (filter === 'unbound' && item.bound) return false;
      if (regionFilter !== 'all') {
        const key = item.regionCode || item.regionLabel || '__other__';
        if (key !== regionFilter) return false;
      }
      if (q && !item.searchHaystack.includes(q)) return false;
      return true;
    });
    return sortMonitorItems(filtered, sortBy, sortDir);
  }, [allItems, filter, regionFilter, search, sortBy, sortDir]);

  const groupedVisibleItems = useMemo(
    () =>
      groupByRegion
        ? groupMonitorItemsByRegion(visibleItems, t('core.monitor.region.other'), locale)
        : [],
    [groupByRegion, visibleItems, locale],
  );

  const activeDetailItem = useMemo(
    () => (detailItemKey ? allItems.find((it) => it.key === detailItemKey) ?? null : null),
    [allItems, detailItemKey],
  );

  const handleInspectItem = useCallback((key: string) => {
    setDetailItemKey(key);
  }, []);

  const handleCloseDetail = useCallback(() => {
    setDetailItemKey(null);
  }, []);

  const handleSelectLayout = useCallback(
    (next: MonitorDashboardLayout) => {
      setLayout(next);
      void onSaveDashboardLayout?.(next);
    },
    [onSaveDashboardLayout],
  );

  const handleSelectTheme = useCallback(
    (next: MonitorDashboardTheme) => {
      setThemePref(next);
      void onSaveDashboardTheme?.(next);
    },
    [onSaveDashboardTheme],
  );

  const handleSelectSort = useCallback((next: MonitorSortId) => {
    setSortBy(next);
    setSortDir(defaultSortDirFor(next));
  }, []);

  const handleToggleTableSort = useCallback(
    (colId: MonitorSortId) => {
      if (colId === sortBy) {
        setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'));
      } else {
        setSortBy(colId);
        setSortDir(defaultSortDirFor(colId));
      }
    },
    [sortBy],
  );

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
      await hydrateLocal(false);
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
      await hydrateLocal(false);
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
          first?.message
            ? `${t('core.monitor.deployProbeSuccess', { name: host.name })} (${first.message})`
            : t('core.monitor.deployProbeSuccess', { name: host.name }),
        );
        onRefreshHosts?.();
        await refreshManual();
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setDeployingHostId(null);
    }
  };

  const handleAskAgentAboutItem = useCallback(
    (item: MonitorItem) => {
      if (!onAskAgent) return;
      const summary = [
        `${item.name} (${item.ip || item.serverId || ''})`,
        `status=${item.online ? 'online' : 'offline'}`,
        `cpu=${item.cpuPct.toFixed(1)}% mem=${item.memPct.toFixed(1)}% disk=${Math.round(item.diskUsedPct)}%`,
        `rtt=CT:${Math.round(item.carrierRttMs.CT)}ms/CU:${Math.round(item.carrierRttMs.CU)}ms/CM:${Math.round(item.carrierRttMs.CM)}ms loss=${item.lossPct.toFixed(1)}%`,
      ].join(' | ');
      onAskAgent({
        hostIds: item.hostId ? [item.hostId] : [],
        prompt: `${item.hostId ? `@${item.name} ` : ''}${translate(locale, 'core.monitor.detail.askAgentBtn')}: ${summary}`,
      });
    },
    [locale, onAskAgent],
  );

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

  const isBackgroundSyncing = monitorMeta.syncing || connState === 'connecting';
  const showSyncBadge =
    hubConfigured && (isBackgroundSyncing || (monitorMeta.panelServersStale && allItems.length > 0));
  const syncBadgeLabel =
    allItems.length > 0 && isBackgroundSyncing
      ? t('core.monitor.cachedSyncingBadge')
      : allItems.length > 0 && monitorMeta.panelServersStale
        ? t('core.monitor.cachedStaleBadge')
        : t('core.monitor.syncingBadge');

  const latestSyncAt = useMemo(() => {
    let best = hubStatus?.lastPushAt || monitorMeta.panelServersUpdatedAt || '';
    for (const item of allItems) {
      if (item.lastReportAt) {
        best = pickLatestIso(best, item.lastReportAt);
      }
    }
    return best;
  }, [hubStatus?.lastPushAt, monitorMeta.panelServersUpdatedAt, allItems]);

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

  const sortOptions: MonitorSortId[] = [
    'status',
    'cpu',
    'memory',
    'disk',
    'traffic',
    'latency',
    'uptime',
    'name',
  ];

  const aggregateQuotaPct =
    kpis.totalQuotaGb > 0
      ? Math.min(100, Math.round((kpis.totalMonthBytes / (1024 * 1024 * 1024) / kpis.totalQuotaGb) * 100))
      : 0;

  const renderFleetItems = (items: MonitorItem[], groupSuffix?: string) => {
    if (layout === 'cards') {
      return (
        <section
          className="grid grid-cols-1 gap-3 lg:grid-cols-2 2xl:grid-cols-3"
          data-testid={groupSuffix ? `monitor-fleet-cards-${groupSuffix}` : 'monitor-fleet-cards'}
        >
          {items.map((item) => (
            <MonitorCardItem
              key={item.key}
              item={item}
              locale={locale}
              skin={resolvedSkin}
              sparklineMode={sparklineMode}
              onInspect={handleInspectItem}
              onOpenHostSsh={onOpenHostSsh}
              onRunHostFlow={onRunHostFlow}
              onAskAgent={onAskAgent ? handleAskAgentAboutItem : undefined}
              onOpenSubscriptions={onOpenSubscriptions}
            />
          ))}
        </section>
      );
    }

    if (layout === 'compact') {
      return (
        <section
          className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4"
          data-testid={groupSuffix ? `monitor-fleet-compact-${groupSuffix}` : 'monitor-fleet-compact'}
        >
          {items.map((item) => (
            <MonitorCompactItem
              key={item.key}
              item={item}
              locale={locale}
              onInspect={handleInspectItem}
              onOpenHostSsh={onOpenHostSsh}
            />
          ))}
        </section>
      );
    }

    if (layout === 'table') {
      return (
        <MonitorTableView
          items={items}
          locale={locale}
          sparklineMode={sparklineMode}
          sortBy={sortBy}
          sortDir={sortDir}
          onToggleSort={handleToggleTableSort}
          onInspect={handleInspectItem}
          onOpenHostSsh={onOpenHostSsh}
          onRunHostFlow={onRunHostFlow}
          onAskAgent={onAskAgent ? handleAskAgentAboutItem : undefined}
          testId={groupSuffix ? `monitor-fleet-table-${groupSuffix}` : 'monitor-fleet-table'}
        />
      );
    }

    return (
      <section
        className="grid grid-cols-1 gap-2.5 lg:grid-cols-2"
        data-testid={groupSuffix ? `monitor-fleet-atlas-${groupSuffix}` : 'monitor-fleet-atlas'}
      >
        {items.map((item) => (
          <MonitorAtlasItem
            key={item.key}
            item={item}
            locale={locale}
            sparklineMode={sparklineMode}
            onInspect={handleInspectItem}
            onOpenHostSsh={onOpenHostSsh}
            onRunHostFlow={onRunHostFlow}
            onAskAgent={onAskAgent ? handleAskAgentAboutItem : undefined}
          />
        ))}
      </section>
    );
  };

  return (
    <div
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-[var(--rh-mon-canvas)]"
      data-testid="monitor-dashboard"
      data-monitor-skin={resolvedSkin}
    >
      <div className="rh-pane-header flex-wrap gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <ActivityIcon className="h-4 w-4 shrink-0 text-[var(--rh-mon-accent)]" />
          <h1 className="m-0 text-[14px] font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.title')}
          </h1>
          {monitorMeta.siteTitle && (
            <Badge
              variant="neutral"
              data-testid="monitor-site-title"
              className="hidden max-w-[180px] truncate px-1.5 py-0 text-[10.5px] sm:inline-flex"
              title={monitorMeta.siteTitle}
            >
              {monitorMeta.siteTitle}
            </Badge>
          )}
          <Badge variant={connBadge.variant} data-testid="monitor-conn-badge" className="gap-1.5">
            {connState === 'connected' && (
              <span
                className="relative inline-flex h-2 w-2 items-center justify-center"
                aria-hidden="true"
              >
                <span className="rh-live-ping-ring absolute inline-flex h-full w-full rounded-full bg-current" />
                <span className="relative inline-flex h-1.5 w-1.5 rounded-full bg-current" />
              </span>
            )}
            <span>{connBadge.label}</span>
          </Badge>
          {showSyncBadge && (
            <Badge
              variant="neutral"
              data-testid="monitor-sync-badge"
              className="gap-1 px-1.5 py-0 text-[10.5px] text-[var(--rh-text-muted)]"
            >
              {isBackgroundSyncing && <Loader2 className="h-2.5 w-2.5 animate-spin" />}
              <span>{syncBadgeLabel}</span>
            </Badge>
          )}
          {latestSyncAt && (
            <span
              data-testid="monitor-last-sync"
              title={latestSyncAt}
              className="hidden text-[11px] text-[var(--rh-text-muted)] md:inline"
            >
              {t('core.monitor.lastSync', { time: formatShortTime(latestSyncAt) })}
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <Select
            value={themePref}
            onValueChange={(v) => v && handleSelectTheme(v as MonitorDashboardTheme)}
          >
            <SelectTrigger
              aria-label={t('core.monitor.skin.label')}
              data-testid="monitor-skin-select"
              className="h-7 w-auto min-w-[168px] max-w-[232px] gap-1.5 text-[11px]"
            >
              <SelectValue>
                <span className="inline-flex min-w-0 items-center gap-1.5 pr-1">
                  <SparklesIcon className="h-3 w-3 shrink-0 text-[var(--rh-mon-accent)]" />
                  <span className="truncate">
                    {themePref === 'sync'
                      ? `1:1 · ${t(resolvedSkinDef.nameKey)}`
                      : t(resolvedSkinDef.nameKey)}
                  </span>
                </span>
              </SelectValue>
            </SelectTrigger>
            <SelectPopup>
              <SelectItem value="sync">
                <span className="inline-flex items-center gap-1.5">
                  <SparklesIcon className="h-3 w-3 text-[var(--rh-brand-text)]" />
                  <span>{t('core.monitor.skin.sync')}</span>
                </span>
              </SelectItem>
              {MONITOR_SKIN_CATALOG.map((skinDef) => (
                <SelectItem key={skinDef.id} value={skinDef.id}>
                  <span className="inline-flex items-center gap-1.5">
                    <span
                      className="inline-block h-2.5 w-2.5 shrink-0 rounded-full border border-black/15"
                      style={{ backgroundColor: skinDef.accentLight }}
                      aria-hidden="true"
                    />
                    <span>{t(skinDef.nameKey)}</span>
                  </span>
                </SelectItem>
              ))}
            </SelectPopup>
          </Select>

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
            <PaletteIcon className="h-3 w-3 text-[var(--rh-mon-accent)]" />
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
            onClick={() => void refreshManual()}
          >
            <RefreshCwIcon
              className={cn('h-3 w-3', (refreshing || isBackgroundSyncing) && 'animate-spin')}
            />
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

      <div className="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto p-4">
        {showWsFallbackBanner && (
          <Alert variant="warning" data-testid="monitor-ws-fallback-banner">
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <AlertTitle>{t('core.monitor.wsFallbackTitle')}</AlertTitle>
              <AlertDescription className="flex flex-col gap-0.5">
                <span>{t('core.monitor.wsFallbackDesc')}</span>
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

        <section
          className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4"
          data-testid="monitor-kpi-grid"
        >
          <Card
            role="button"
            tabIndex={0}
            data-testid="monitor-kpi-online"
            onClick={() => setFilter((prev) => (prev === 'online' ? 'all' : 'online'))}
            onKeyDown={(e) => {
              if (e.target !== e.currentTarget) return;
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                setFilter((prev) => (prev === 'online' ? 'all' : 'online'));
              }
            }}
            className={cn(
              'rh-mon-surface cursor-pointer transition-all outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]',
              filter === 'online' && 'border-[var(--rh-mon-accent)] ring-1 ring-[var(--rh-mon-accent)]/35',
            )}
          >
            <CardContent className="flex flex-col gap-1.5 p-3">
              <div className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-muted)]">
                <span>{t('core.monitor.kpi.onlineTotal')}</span>
                {kpis.warningCount > 0 ? (
                  <button
                    type="button"
                    data-testid="monitor-kpi-warning-badge"
                    onClick={(e) => {
                      e.stopPropagation();
                      setFilter((prev) => (prev === 'warning' ? 'all' : 'warning'));
                    }}
                    className="cursor-pointer border-0 bg-transparent p-0"
                  >
                    <Badge variant="danger" className="px-1.5 py-0 text-[10px]">
                      {t('core.monitor.kpi.alertsCount', { count: kpis.warningCount })}
                    </Badge>
                  </button>
                ) : (
                  <Badge variant="success" className="px-1.5 py-0 text-[10px]">
                    {t('core.monitor.kpi.allHealthy')}
                  </Badge>
                )}
              </div>
              <div className="flex items-baseline justify-between gap-2">
                <span className="mono text-[20px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
                  {kpis.onlineCount} / {kpis.totalCount}
                </span>
                <span className="mono text-[11px] font-medium text-[var(--rh-success)]">
                  {t('core.monitor.kpi.onlineRatio', { pct: kpis.onlineRatioPct })}
                </span>
              </div>
              <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]">
                <div
                  className={cn(
                    'rh-bar-fill h-full rounded-full',
                    kpis.onlineRatioPct >= 90
                      ? 'bg-[var(--rh-success)]'
                      : kpis.onlineRatioPct >= 60
                        ? 'bg-[var(--rh-warning)]'
                        : 'bg-[var(--rh-danger)]',
                  )}
                  style={{ width: `${kpis.onlineRatioPct}%` }}
                />
              </div>
              <div className="text-[11px] text-[var(--rh-text-muted)]">
                {t('core.monitor.kpi.onlineSub', { total: kpis.totalCount })}
              </div>
            </CardContent>
          </Card>

          <Card className="rh-mon-surface" data-testid="monitor-kpi-compute">
            <CardContent className="flex flex-col gap-1.5 p-3">
              <div className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-muted)]">
                <span>{t('core.monitor.kpi.avgCpuMem')}</span>
                <span className="mono text-[10.5px]">CPU / MEM</span>
              </div>
              <div className="mono text-[20px] font-semibold tracking-tight text-[var(--rh-text-primary)]">
                <AnimatedMetric value={kpis.avgCpuPct} format={(v) => `${v.toFixed(1)}%`} /> /{' '}
                <AnimatedMetric value={kpis.avgMemPct} format={(v) => `${v.toFixed(1)}%`} />
              </div>
              <div className="grid grid-cols-2 gap-1.5" aria-hidden="true">
                <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]">
                  <div
                    className={cn(
                      'rh-bar-fill h-full rounded-full',
                      kpis.avgCpuPct >= 85
                        ? 'bg-[var(--rh-danger)]'
                        : kpis.avgCpuPct >= 70
                          ? 'bg-[var(--rh-warning)]'
                          : 'bg-[var(--rh-mon-accent)]',
                    )}
                    style={{ width: `${Math.min(100, Math.round(kpis.avgCpuPct))}%` }}
                  />
                </div>
                <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]">
                  <div
                    className={cn(
                      'rh-bar-fill h-full rounded-full',
                      kpis.avgMemPct >= 88
                        ? 'bg-[var(--rh-danger)]'
                        : kpis.avgMemPct >= 75
                          ? 'bg-[var(--rh-warning)]'
                          : 'bg-[var(--rh-mon-tx)]',
                    )}
                    style={{ width: `${Math.min(100, Math.round(kpis.avgMemPct))}%` }}
                  />
                </div>
              </div>
              <div className="truncate text-[11px] text-[var(--rh-text-muted)]">
                {kpis.totalCpuCores > 0 || kpis.totalMemMb > 0
                  ? t('core.monitor.kpi.fleetCapacity', {
                      cores: kpis.totalCpuCores,
                      mem: formatBytesCompact(kpis.totalMemMb * 1024 * 1024),
                    })
                  : t('core.monitor.kpi.avgCpuMemSub')}
              </div>
            </CardContent>
          </Card>

          <Card className="rh-mon-surface" data-testid="monitor-kpi-bandwidth">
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
                <span className="inline-flex items-center gap-0.5 text-[var(--rh-mon-rx)]">
                  <ArrowDownIcon className="h-3.5 w-3.5" />
                  <AnimatedMetric value={kpis.totalRxBps} format={(v) => formatBps(v)} />
                </span>
                <span className="inline-flex items-center gap-0.5 text-[var(--rh-mon-tx)]">
                  <ArrowUpIcon className="h-3.5 w-3.5" />
                  <AnimatedMetric value={kpis.totalTxBps} format={(v) => formatBps(v)} />
                </span>
              </div>
              {kpis.totalQuotaGb > 0 ? (
                <>
                  <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]">
                    <div
                      className={cn(
                        'rh-bar-fill h-full rounded-full',
                        aggregateQuotaPct >= 90
                          ? 'bg-[var(--rh-danger)]'
                          : aggregateQuotaPct >= 75
                            ? 'bg-[var(--rh-warning)]'
                            : 'bg-[var(--rh-mon-accent)]',
                      )}
                      style={{ width: `${aggregateQuotaPct}%` }}
                    />
                  </div>
                  <div className="truncate text-[11px] text-[var(--rh-text-muted)]">
                    {t('core.monitor.kpi.quotaUsage', {
                      pct: aggregateQuotaPct,
                      quota: `${Math.round(kpis.totalQuotaGb)} GB`,
                    })}
                  </div>
                </>
              ) : (
                <div className="text-[11px] text-[var(--rh-text-muted)]">
                  {t('core.monitor.kpi.totalBandwidthSub')}
                </div>
              )}
            </CardContent>
          </Card>

          <Card
            role="button"
            tabIndex={0}
            data-testid="monitor-kpi-latency"
            onClick={() => {
              if (kpis.warningCount > 0) {
                setFilter((prev) => (prev === 'warning' ? 'all' : 'warning'));
              } else {
                setSparklineMode('rtt');
              }
            }}
            onKeyDown={(e) => {
              if (e.target !== e.currentTarget) return;
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                if (kpis.warningCount > 0) {
                  setFilter((prev) => (prev === 'warning' ? 'all' : 'warning'));
                } else {
                  setSparklineMode('rtt');
                }
              }
            }}
            className="rh-mon-surface cursor-pointer transition-all outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]"
          >
            <CardContent className="flex flex-col gap-1.5 p-3">
              <div className="flex items-center justify-between gap-2 text-[11.5px] text-[var(--rh-text-muted)]">
                <span>{t('core.monitor.kpi.avgLatency')}</span>
                <Badge
                  variant={
                    kpis.avgLossPct >= 5 ? 'danger' : kpis.avgLossPct > 0 ? 'warning' : 'success'
                  }
                  className="mono px-1.5 py-0 text-[10px]"
                >
                  LOSS <AnimatedMetric value={kpis.avgLossPct} format={(v) => `${v.toFixed(1)}%`} />
                </Badge>
              </div>
              <div className="mono flex flex-wrap items-baseline gap-2.5 text-[15px] font-semibold tabular-nums">
                <span className={kpiRttToneClass(kpis.avgCtMs)}>
                  CT{' '}
                  {kpis.avgCtMs > 0 ? (
                    <AnimatedMetric value={kpis.avgCtMs} format={(v) => `${Math.round(v)}ms`} />
                  ) : (
                    '--'
                  )}
                </span>
                <span className={kpiRttToneClass(kpis.avgCuMs)}>
                  CU{' '}
                  {kpis.avgCuMs > 0 ? (
                    <AnimatedMetric value={kpis.avgCuMs} format={(v) => `${Math.round(v)}ms`} />
                  ) : (
                    '--'
                  )}
                </span>
                <span className={kpiRttToneClass(kpis.avgCmMs)}>
                  CM{' '}
                  {kpis.avgCmMs > 0 ? (
                    <AnimatedMetric value={kpis.avgCmMs} format={(v) => `${Math.round(v)}ms`} />
                  ) : (
                    '--'
                  )}
                </span>
              </div>
              <div className="truncate text-[11px] text-[var(--rh-text-muted)]">
                {t('core.monitor.kpi.latencyHealthySub')}
              </div>
            </CardContent>
          </Card>
        </section>

        <section
          className="rh-mon-toolbar flex flex-col gap-2 px-3 py-2"
          data-testid="monitor-toolbar"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
              <div className="relative flex w-full max-w-[260px] items-center">
                <SearchIcon className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                <Input
                  ref={searchInputRef}
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Escape' && search) {
                      e.preventDefault();
                      setSearch('');
                    }
                  }}
                  placeholder={t('core.monitor.searchPlaceholder')}
                  aria-label={t('core.monitor.searchPlaceholder')}
                  data-testid="monitor-search-input"
                  className="h-7 pr-7 pl-8 text-[11.5px]"
                />
                {search ? (
                  <button
                    type="button"
                    aria-label={t('core.monitor.searchClear')}
                    data-testid="monitor-search-clear"
                    onClick={() => setSearch('')}
                    className="absolute right-1.5 inline-flex h-4 w-4 cursor-pointer items-center justify-center rounded border-0 bg-transparent text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                  >
                    <XIcon className="h-3 w-3" />
                  </button>
                ) : (
                  <kbd className="mono pointer-events-none absolute right-2 hidden rounded border border-[var(--rh-border-subtle)] px-1 text-[9.5px] text-[var(--rh-text-muted)] sm:inline">
                    /
                  </kbd>
                )}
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
                          ? 'border-[var(--rh-primary-border)] bg-[var(--rh-mon-chip-bg)] text-[var(--rh-mon-chip-fg)]'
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
              <div className="flex items-center gap-1">
                <span className="text-[11px] text-[var(--rh-text-muted)]">
                  {t('core.monitor.sortLabel')}
                </span>
                <Select value={sortBy} onValueChange={(v) => v && handleSelectSort(v as MonitorSortId)}>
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
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="monitor-sort-dir-btn"
                  aria-label={
                    sortDir === 'asc'
                      ? t('core.monitor.sortDirAsc')
                      : t('core.monitor.sortDirDesc')
                  }
                  title={
                    sortDir === 'asc'
                      ? t('core.monitor.sortDirAsc')
                      : t('core.monitor.sortDirDesc')
                  }
                  onClick={() => setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'))}
                  className="h-7 px-1.5"
                >
                  {sortDir === 'asc' ? (
                    <ArrowUpNarrowWideIcon className="h-3.5 w-3.5" />
                  ) : (
                    <ArrowDownWideNarrowIcon className="h-3.5 w-3.5" />
                  )}
                </Button>
              </div>

              <div
                role="group"
                aria-label={t('core.monitor.sparkline.label')}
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
                  <span className="mono">{t('core.monitor.sparkline.cpu')}</span>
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
                  <span>{t('core.monitor.sparkline.rtt')}</span>
                </button>
                <button
                  type="button"
                  aria-pressed={sparklineMode === 'net'}
                  data-testid="monitor-sparkline-net"
                  onClick={() => setSparklineMode('net')}
                  className={cn(
                    'inline-flex h-6 cursor-pointer items-center rounded-[var(--rh-radius-sm)] px-2 text-[11px] font-medium transition-colors',
                    sparklineMode === 'net'
                      ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                      : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
                  )}
                >
                  <span className="mono">{t('core.monitor.sparkline.net')}</span>
                </button>
              </div>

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
          </div>

          {showRegionBar && (
            <div
              className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2"
              data-testid="monitor-region-bar"
            >
              <div className="flex min-w-0 flex-wrap items-center gap-1">
                <GlobeIcon className="mr-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                <button
                  type="button"
                  aria-pressed={regionFilter === 'all'}
                  data-testid="monitor-region-all"
                  onClick={() => setRegionFilter('all')}
                  className={cn(
                    'inline-flex h-6 cursor-pointer items-center gap-1 rounded-full border px-2 text-[11px] font-medium transition-colors',
                    regionFilter === 'all'
                      ? 'border-[var(--rh-primary-border)] bg-[var(--rh-mon-chip-bg)] text-[var(--rh-mon-chip-fg)]'
                      : 'border-transparent bg-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                  )}
                >
                  <span>{t('core.monitor.region.all')}</span>
                  <span className="mono text-[10px] opacity-80">{allItems.length}</span>
                </button>
                {regionCatalog.map((group) => {
                  const active = regionFilter === group.regionKey;
                  const testKey = group.regionCode || group.regionKey;
                  return (
                    <button
                      key={group.regionKey}
                      type="button"
                      aria-pressed={active}
                      data-testid={`monitor-region-${testKey}`}
                      onClick={() =>
                        setRegionFilter((prev) => (prev === group.regionKey ? 'all' : group.regionKey))
                      }
                      className={cn(
                        'inline-flex h-6 cursor-pointer items-center gap-1 rounded-full border px-2 text-[11px] font-medium transition-colors',
                        active
                          ? 'border-[var(--rh-primary-border)] bg-[var(--rh-mon-chip-bg)] text-[var(--rh-mon-chip-fg)]'
                          : 'border-transparent bg-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                      )}
                    >
                      {group.regionCode && (
                        <span className="mono text-[10px] font-semibold">
                          {stripCjkInMono(group.regionCode)}
                        </span>
                      )}
                      {group.label !== group.regionCode && (
                        <span className="max-w-[90px] truncate">{group.label}</span>
                      )}
                      <span className="mono text-[10px] opacity-80">{group.items.length}</span>
                    </button>
                  );
                })}
              </div>

              <button
                type="button"
                aria-pressed={groupByRegion}
                data-testid="monitor-group-region-toggle"
                onClick={() => setGroupByRegion((v) => !v)}
                className={cn(
                  'inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] border px-2 text-[11px] font-medium transition-colors',
                  groupByRegion
                    ? 'border-[var(--rh-primary-border)] bg-[var(--rh-mon-chip-bg)] text-[var(--rh-mon-chip-fg)]'
                    : 'border-[var(--rh-border-subtle)] bg-transparent text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                )}
              >
                <LayersIcon className="h-3 w-3" />
                <span>{t('core.monitor.region.groupToggle')}</span>
              </button>
            </div>
          )}
        </section>

        {!localHydrated && allItems.length === 0 ? (
          <section
            className="grid grid-cols-1 gap-3 lg:grid-cols-2 2xl:grid-cols-3"
            data-testid="monitor-loading-skeleton"
            aria-busy="true"
          >
            {[0, 1, 2].map((idx) => (
              <Card key={idx} className="rh-mon-surface">
                <CardContent className="flex flex-col gap-3 p-3.5">
                  <div className="flex items-center justify-between gap-2">
                    <div className="h-4 w-32 animate-pulse rounded bg-[var(--rh-bg-subtle)]" />
                    <div className="h-4 w-12 animate-pulse rounded bg-[var(--rh-bg-subtle)]" />
                  </div>
                  <div className="grid grid-cols-3 gap-2">
                    <div className="h-6 animate-pulse rounded bg-[var(--rh-bg-subtle)]" />
                    <div className="h-6 animate-pulse rounded bg-[var(--rh-bg-subtle)]" />
                    <div className="h-6 animate-pulse rounded bg-[var(--rh-bg-subtle)]" />
                  </div>
                  <div className="h-11 animate-pulse rounded bg-[var(--rh-bg-subtle)]/70" />
                </CardContent>
              </Card>
            ))}
          </section>
        ) : !hubConfigured && allItems.length === 0 ? (
          <Card className="rh-mon-surface" data-testid="monitor-empty-no-hub">
            <CardContent className="flex flex-col items-center justify-center gap-3 py-12 text-center">
              <ActivityIcon className="h-8 w-8 text-[var(--rh-mon-accent)]" />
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
          <Card className="rh-mon-surface" data-testid="monitor-empty-no-devices">
            <CardContent className="flex flex-col items-center justify-center gap-3 py-12 text-center">
              <ServerIcon className="h-8 w-8 text-[var(--rh-mon-accent)]" />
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
          <Card className="rh-mon-surface" data-testid="monitor-empty-no-match">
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
                  setRegionFilter('all');
                }}
              >
                {t('core.monitor.empty.clearFilterBtn')}
              </Button>
            </CardContent>
          </Card>
        ) : groupByRegion ? (
          <div className="flex flex-col gap-3" data-testid={`monitor-fleet-${layout}`}>
            {groupedVisibleItems.map((group) => {
              const testKey = group.regionCode || group.regionKey;
              const isCollapsed = Boolean(collapsedRegions[group.regionKey]);
              return (
                <section
                  key={group.regionKey}
                  data-testid={`monitor-region-group-${testKey}`}
                  className="flex flex-col gap-2"
                >
                  <button
                    type="button"
                    aria-expanded={!isCollapsed}
                    onClick={() =>
                      setCollapsedRegions((prev) => ({
                        ...prev,
                        [group.regionKey]: !prev[group.regionKey],
                      }))
                    }
                    className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-mon-border)] bg-[var(--rh-mon-subpanel)] px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary-border)]"
                  >
                    <div className="flex items-center gap-2">
                      {isCollapsed ? (
                        <ChevronRightIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                      ) : (
                        <ChevronDownIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                      )}
                      {group.regionCode && (
                        <span className="mono rounded bg-[var(--rh-mon-chip-bg)] px-1.5 py-0.5 text-[10px] font-semibold text-[var(--rh-mon-chip-fg)]">
                          {stripCjkInMono(group.regionCode)}
                        </span>
                      )}
                      {group.label !== group.regionCode && (
                        <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                          {group.label}
                        </span>
                      )}
                    </div>
                    <Badge variant="neutral" className="px-1.5 py-0 text-[10px]">
                      {t('core.monitor.region.onlineCount', {
                        online: group.onlineCount,
                        total: group.items.length,
                      })}
                    </Badge>
                  </button>
                  {!isCollapsed && renderFleetItems(group.items, testKey)}
                </section>
              );
            })}
          </div>
        ) : (
          renderFleetItems(visibleItems)
        )}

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

        {unmonitoredHosts.length > 0 && (
          <Card
            data-testid="monitor-unmonitored-panel"
            className="rh-mon-surface"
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
                      {t('core.monitor.unmonitoredTitle', { count: unmonitoredHosts.length })}
                    </div>
                    <div className="truncate text-[11px] text-[var(--rh-text-muted)]">
                      {t('core.monitor.unmonitoredDesc')}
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
                                ? t('core.monitor.deployingProbeBtn')
                                : t('core.monitor.deployProbeBtn')}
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

      {activeDetailItem !== null && (
        <Suspense fallback={null}>
          <LazyMonitorDetailDialog
            item={activeDetailItem}
            items={visibleItems}
            skin={resolvedSkin}
            panelUrl={resolvedPanelUrl}
            locale={locale}
            onClose={handleCloseDetail}
            onSelectItem={handleInspectItem}
            onOpenHostSsh={onOpenHostSsh}
            onOpenHostSftp={onOpenHostSftp}
            onOpenHostOverview={onOpenHostOverview}
            onRunHostFlow={onRunHostFlow}
            onAskAgent={handleAskAgentAboutItem}
          />
        </Suspense>
      )}

      {themeStoreOpen && (
        <Suspense fallback={null}>
          <LazyCloudThemeStoreDialog
            open={themeStoreOpen}
            locale={locale}
            activeLocalTheme={themePref}
            resolvedLocalSkin={resolvedSkin}
            onOpenChange={setThemeStoreOpen}
            onApplyLocalSkin={(nextSkin) => handleSelectTheme(nextSkin)}
            onThemeLoaded={(st) => {
              setMonitorMeta({
                activeThemeName: st.activeThemeName || '',
                activeThemeUrl: st.activeThemeUrl || '',
                siteTitle: st.siteTitle || '',
              });
            }}
            onThemeApplied={(res) => {
              setMonitorMeta({
                activeThemeName: res.activeThemeName || '',
                activeThemeUrl: res.activeThemeUrl || '',
              });
              setNoticeMsg(
                t('core.monitor.themeStore.appliedNotice', {
                  name: res.activeThemeName || t('core.monitor.themeStore.officialDefault'),
                }),
              );
            }}
          />
        </Suspense>
      )}
    </div>
  );
}

export const MonitorDashboard = memo(MonitorDashboardImpl);
MonitorDashboard.displayName = 'MonitorDashboard';
