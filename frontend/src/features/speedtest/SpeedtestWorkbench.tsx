import {
  BotIcon,
  CheckIcon,
  ClockIcon,
  GaugeIcon,
  HistoryIcon,
  ListChecksIcon,
  Loader2Icon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  RouteIcon,
  SearchIcon,
  ServerIcon,
  SquareIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, Badge, Button, Input, Switch } from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { SpeedtestApi } from '@/lib/bridge/speedtest';
import { SubscriptionsApi } from '@/lib/bridge/subscription';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { isZhLocale } from '@/lib/runbook-utils';
import type {
  RouteTargetDTO,
  RouteTraceRunDTO,
  RouteTraceViewMode,
  SpeedtestAnalyticsDTO,
  SpeedtestMode,
  SpeedtestQueueStateDTO,
  SpeedtestRunDTO,
  SpeedtestScheduleDTO,
  SpeedtestSubTabId,
  SpeedtestTargetGroup,
  SpeedtestV2Progress,
} from '@/lib/speedtest-types';
import type { ProxyNode } from '@/lib/subscription-types';
import { RouteTraceColumn } from './RouteTraceWorkbench';
import { CatmullRomTrendChart, PingStrip } from './SpeedtestCharts';

export interface SpeedtestWorkbenchProps {
  locale: string;
  hosts?: HostRecord[];
  initialTab?: SpeedtestSubTabId;
  initialNodeId?: string;
  initialRouteTargetId?: string;
  initialRouteView?: RouteTraceViewMode;
  onAskAgent?: (payload: { prompt: string; hostIds?: string[] }) => void;
}

type UnifiedTargetKind = 'node' | 'bare_host';

interface UnifiedWorkbenchItem {
  key: string; // "node:<id>" | "bare:<hostId>"
  kind: UnifiedTargetKind;
  label: string;
  subLabel: string;
  node?: ProxyNode;
  routeTarget: RouteTargetDTO | null;
}

function formatMbBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0.0 MB';
  const mb = bytes / (1024 * 1024);
  if (mb >= 1024) {
    return `${(mb / 1024).toFixed(2)} GB`;
  }
  return `${mb.toFixed(1)} MB`;
}

function mbpsToMBps(mbps: number): string {
  if (!mbps || mbps <= 0) return '0.0 MB/s';
  return `${(mbps / 8).toFixed(1)} MB/s`;
}

export function SpeedtestWorkbench({
  locale,
  initialTab = 'live',
  initialNodeId = '',
  initialRouteTargetId = '',
  initialRouteView = 'dual',
  onAskAgent,
}: SpeedtestWorkbenchProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = useCallback(
    (key: string, fallbackZh: string, fallbackEn: string): string => {
      const val = translate(locale, key);
      if (val !== key) return val;
      return isZh ? fallbackZh : fallbackEn;
    },
    [locale, isZh],
  );

  const [subTab, setSubTab] = useState<SpeedtestSubTabId>(initialTab);
  const [nodes, setNodes] = useState<ProxyNode[]>([]);
  const [routeTargets, setRouteTargets] = useState<RouteTargetDTO[]>([]);
  const [sourceFilter, setSourceFilter] = useState<
    'all' | 'self_hosted' | 'bare_host' | 'subscription' | 'manual'
  >('all');
  const [searchQuery, setSearchQuery] = useState<string>('');
  const [selectedKey, setSelectedKey] = useState<string>('');
  const [batchSelectMode, setBatchSelectMode] = useState<boolean>(false);
  const [checkedNodeIds, setCheckedNodeIds] = useState<Set<string>>(new Set());

  const [mode, setMode] = useState<SpeedtestMode>('single');
  const [targetGroup, setTargetGroup] = useState<SpeedtestTargetGroup>('cloudflare');
  const [uploadEnabled, setUploadEnabled] = useState<boolean>(false);

  const [queueState, setQueueState] = useState<SpeedtestQueueStateDTO>({
    running: false,
    active: null,
    queued: [],
  });
  const [liveProgress, setLiveProgress] = useState<SpeedtestV2Progress | null>(null);
  const [runs, setRuns] = useState<SpeedtestRunDTO[]>([]);
  const [routeRuns, setRouteRuns] = useState<RouteTraceRunDTO[]>([]);
  const [analytics, setAnalytics] = useState<SpeedtestAnalyticsDTO | null>(null);
  const [schedules, setSchedules] = useState<SpeedtestScheduleDTO[]>([]);
  const [errorMsg, setErrorMsg] = useState<string>('');

  // New schedule form state
  const [schedName, setSchedName] = useState<string>('');
  const [schedCron, setSchedCron] = useState<string>('0 21 * * *');
  const [schedScope, setSchedScope] = useState<'all_self_hosted' | 'selected_node'>(
    'all_self_hosted',
  );
  const [schedQuotaPct, setSchedQuotaPct] = useState<number>(85);
  const [savingSched, setSavingSched] = useState<boolean>(false);

  useEffect(() => {
    setSubTab(initialTab);
  }, [initialTab]);

  const loadRouteTargets = useCallback(async () => {
    try {
      const list = await SpeedtestApi.listRouteTargets();
      setRouteTargets(list);
    } catch {
      // keep existing targets
    }
  }, []);

  const loadAll = useCallback(async () => {
    const errs: string[] = [];
    const capture = <T,>(p: Promise<T>, fallback: T): Promise<T> =>
      p.catch((err: unknown) => {
        const msg = err instanceof Error ? err.message : String(err);
        if (msg && !errs.includes(msg)) errs.push(msg);
        return fallback;
      });

    const [nodeList, qState, runList, traceRunList, schedList, rtList] = await Promise.all([
      capture(SubscriptionsApi.listNodes(), []),
      capture(SpeedtestApi.getQueueState(), { running: false, active: null, queued: [] }),
      capture(SpeedtestApi.listSpeedtestRuns({ limit: 40 }), []),
      capture(SpeedtestApi.listRouteTraceRuns('', '', 20), []),
      capture(SpeedtestApi.listSchedules(), []),
      capture(SpeedtestApi.listRouteTargets(), []),
    ]);

    const activeNodes = nodeList.filter(
      (n: ProxyNode) => n.status !== 'disabled' && n.tier !== 'disabled',
    );
    setNodes(activeNodes);
    setQueueState(qState);
    setRuns(runList);
    setRouteRuns(traceRunList);
    setSchedules(schedList);
    setRouteTargets(rtList);
    setErrorMsg(errs.join(' · '));
  }, []);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const categoryCounts = useMemo(() => {
    let selfHosted = 0;
    let subscription = 0;
    let manual = 0;
    for (const n of nodes) {
      if (n.sourceType === 'self_hosted') selfHosted += 1;
      else if (n.sourceType === 'subscription') subscription += 1;
      else manual += 1;
    }
    const bare = routeTargets.filter((rt) => rt.isBareHost).length;
    return {
      all: nodes.length + bare,
      self_hosted: selfHosted,
      bare_host: bare,
      subscription,
      manual,
    };
  }, [nodes, routeTargets]);

  // Build unified items combining runnable ProxyNodes + Bare Hosts (0 proxy nodes)
  const unifiedItems = useMemo<UnifiedWorkbenchItem[]>(() => {
    const hostTargetById = new Map<string, RouteTargetDTO>();
    const nodeTargetById = new Map<string, RouteTargetDTO>();
    const bareTargets: RouteTargetDTO[] = [];

    for (const rt of routeTargets) {
      if (rt.targetType === 'host') {
        hostTargetById.set(rt.targetId, rt);
        if (rt.isBareHost) {
          bareTargets.push(rt);
        }
      } else {
        nodeTargetById.set(rt.targetId, rt);
      }
    }

    const q = searchQuery.trim().toLowerCase();
    const matchesSearch = (text: string): boolean => !q || text.toLowerCase().includes(q);

    const items: UnifiedWorkbenchItem[] = [];
    for (const n of nodes) {
      if (
        sourceFilter !== 'all' &&
        sourceFilter !== 'bare_host' &&
        n.sourceType !== sourceFilter
      ) {
        continue;
      }
      if (sourceFilter === 'bare_host') continue;
      if (!matchesSearch(`${n.name} ${n.server} ${n.protocol} ${n.region || ''}`)) {
        continue;
      }

      const hostTarget = n.hostId ? hostTargetById.get(n.hostId) : undefined;
      const nodeTarget = nodeTargetById.get(n.id);
      const linkedRoute: RouteTargetDTO = nodeTarget || {
        targetType: 'node',
        targetId: n.id,
        name: n.name,
        address: n.server,
        port: n.port,
        region: n.region || hostTarget?.region,
        sourceCategory: n.sourceType === 'self_hosted' ? 'self_hosted' : 'external_node',
        hostId: n.hostId,
        nodeId: n.id,
        protocol: n.protocol,
        isBareHost: false,
        canReturn: Boolean(n.hostId && (hostTarget ? hostTarget.canReturn : true)),
        nodeCount: 1,
        lastOutboundGrade: hostTarget?.lastOutboundGrade,
        lastReturnGrade: hostTarget?.lastReturnGrade,
        lastDirectRttMs: n.rttMs || hostTarget?.lastDirectRttMs || 0,
      };

      items.push({
        key: `node:${n.id}`,
        kind: 'node',
        label: n.name,
        subLabel: `${n.protocol.toUpperCase()} · ${n.server}:${n.port}`,
        node: n,
        routeTarget: linkedRoute,
      });
    }

    if (sourceFilter === 'all' || sourceFilter === 'bare_host') {
      for (const bt of bareTargets) {
        if (!matchesSearch(`${bt.name} ${bt.address} ${bt.region || ''}`)) {
          continue;
        }
        items.push({
          key: `bare:${bt.targetId}`,
          kind: 'bare_host',
          label: bt.name,
          subLabel: `${bt.address}:${bt.port}`,
          routeTarget: bt,
        });
      }
    }

    return items;
  }, [nodes, routeTargets, sourceFilter, searchQuery]);

  // Deep-link focus resolution for initialNodeId / initialRouteTargetId
  useEffect(() => {
    if (unifiedItems.length === 0) return;
    if (initialNodeId) {
      const byNode = unifiedItems.find((it) => it.node?.id === initialNodeId);
      if (byNode) {
        setSelectedKey(byNode.key);
        return;
      }
    }
    if (initialRouteTargetId) {
      const byBare = unifiedItems.find(
        (it) =>
          it.kind === 'bare_host' &&
          (it.routeTarget?.targetId === initialRouteTargetId ||
            it.routeTarget?.hostId === initialRouteTargetId),
      );
      if (byBare) {
        setSelectedKey(byBare.key);
        return;
      }
      const byLinkedHost = unifiedItems.find(
        (it) =>
          it.routeTarget?.targetId === initialRouteTargetId ||
          it.routeTarget?.hostId === initialRouteTargetId ||
          it.node?.id === initialRouteTargetId,
      );
      if (byLinkedHost) {
        setSelectedKey(byLinkedHost.key);
        return;
      }
    }
    if (!selectedKey || !unifiedItems.some((it) => it.key === selectedKey)) {
      const firstNode = unifiedItems.find((it) => it.kind === 'node') || unifiedItems[0];
      if (firstNode) setSelectedKey(firstNode.key);
    }
  }, [unifiedItems, initialNodeId, initialRouteTargetId, selectedKey]);

  const activeItem = useMemo(
    () => unifiedItems.find((it) => it.key === selectedKey) ?? unifiedItems[0] ?? null,
    [unifiedItems, selectedKey],
  );

  const selectedNode = activeItem?.kind === 'node' ? activeItem.node ?? null : null;
  const selectedRouteTarget = activeItem?.routeTarget ?? null;

  const runnableNodesInScope = useMemo(
    () =>
      unifiedItems
        .filter((it): it is UnifiedWorkbenchItem & { node: ProxyNode } => Boolean(it.node))
        .map((it) => it.node),
    [unifiedItems],
  );

  useEffect(() => {
    const unsubProg = SpeedtestApi.subscribeSpeedtestProgress((ev) => {
      setLiveProgress(ev);
      if (ev.phase === 'done' || ev.phase === 'error' || ev.phase === 'cancelled') {
        void SpeedtestApi.listSpeedtestRuns({ limit: 40 }).then(setRuns).catch(() => {});
        void SubscriptionsApi.listNodes()
          .then((all) =>
            setNodes(all.filter((n: ProxyNode) => n.status !== 'disabled' && n.tier !== 'disabled')),
          )
          .catch(() => {});
        if (selectedNode?.id) {
          void SpeedtestApi.getSpeedtestAnalytics(selectedNode.id, selectedNode.hostId || '')
            .then(setAnalytics)
            .catch(() => {});
        }
      }
    });
    const unsubQueue = SpeedtestApi.subscribeSpeedtestQueue((st) => {
      setQueueState(st);
    });
    return () => {
      unsubProg();
      unsubQueue();
    };
  }, [selectedNode?.id, selectedNode?.hostId]);

  useEffect(() => {
    if (!selectedNode) {
      setAnalytics(null);
      return;
    }
    void SpeedtestApi.getSpeedtestAnalytics(selectedNode.id, selectedNode.hostId || '')
      .then(setAnalytics)
      .catch(() => {});
  }, [selectedNode]);

  const latestRunByNodeId = useMemo(() => {
    const map = new Map<string, SpeedtestRunDTO>();
    for (const r of runs) {
      if (!map.has(r.nodeId)) {
        map.set(r.nodeId, r);
      }
    }
    return map;
  }, [runs]);

  const totalTrafficBytes = useMemo(() => {
    const persisted = runs.reduce((acc, r) => acc + (r.bytesUsed > 0 ? r.bytesUsed : 0), 0);
    if (queueState.running && liveProgress && liveProgress.bytesUsed > 0) {
      return persisted + liveProgress.bytesUsed;
    }
    return persisted;
  }, [runs, queueState.running, liveProgress]);

  const latestSelectedRun = useMemo(() => {
    if (!selectedNode) return null;
    return latestRunByNodeId.get(selectedNode.id) ?? null;
  }, [latestRunByNodeId, selectedNode]);

  const displayProgress = useMemo(() => {
    if (!liveProgress) return null;
    if (queueState.running) {
      return liveProgress;
    }
    if (
      selectedNode &&
      liveProgress.nodeId === selectedNode.id &&
      !latestRunByNodeId.has(selectedNode.id)
    ) {
      return liveProgress;
    }
    return null;
  }, [liveProgress, queueState.running, selectedNode, latestRunByNodeId]);

  const displayNodeName =
    (queueState.running && (displayProgress?.nodeName || queueState.active?.nodeName)) ||
    selectedNode?.name ||
    latestSelectedRun?.nodeName ||
    '';

  const displayPings = displayProgress?.pings?.length
    ? displayProgress.pings
    : latestSelectedRun?.pings ?? [];
  const displayDownTrend = displayProgress?.downTrend?.length
    ? displayProgress.downTrend
    : latestSelectedRun?.downTrend ?? [];
  const displayUpTrend = displayProgress?.upTrend?.length
    ? displayProgress.upTrend
    : latestSelectedRun?.upTrend ?? [];

  const displayPeakDownMbps = useMemo(() => {
    if (!displayDownTrend.length) return 0;
    return Math.max(...displayDownTrend, 0);
  }, [displayDownTrend]);

  const displayIdleRtt = displayProgress?.idleRttMs ?? latestSelectedRun?.idleRttMs ?? 0;
  const displayJitter = displayProgress?.jitterMs ?? latestSelectedRun?.jitterMs ?? 0;
  const displayColdTtfb = displayProgress?.coldTtfbMs ?? latestSelectedRun?.coldTtfbMs ?? 0;
  const displayWarmTtfb = displayProgress?.warmTtfbMs ?? latestSelectedRun?.warmTtfbMs ?? 0;
  const displayDownMbps =
    displayProgress?.sustainedDownMbps ?? latestSelectedRun?.sustainedDownMbps ?? 0;
  const displayLoadedRtt =
    displayProgress?.loadedDownRttMs ?? latestSelectedRun?.loadedDownRttMs ?? 0;
  const displayBloat =
    displayLoadedRtt > 0 && displayIdleRtt > 0
      ? Math.max(0, displayLoadedRtt - displayIdleRtt)
      : latestSelectedRun?.bufferbloatDownMs ?? 0;
  const displayUpMbps =
    displayProgress?.sustainedUpMbps ?? latestSelectedRun?.sustainedUpMbps ?? 0;
  const displayBytesUsed = displayProgress?.bytesUsed ?? latestSelectedRun?.bytesUsed ?? 0;

  const handleStartSingle = async () => {
    if (!selectedNode) return;
    setErrorMsg('');
    try {
      await SpeedtestApi.enqueueSpeedtests({
        nodeIds: [selectedNode.id],
        mode,
        targetGroup,
        uploadEnabled,
        triggerSource: 'manual',
      });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleBatchEnqueue = async () => {
    const targetIds =
      checkedNodeIds.size > 0
        ? Array.from(checkedNodeIds)
        : runnableNodesInScope.map((n) => n.id);
    if (targetIds.length === 0) return;
    setErrorMsg('');
    try {
      await SpeedtestApi.enqueueSpeedtests({
        nodeIds: targetIds,
        mode,
        targetGroup,
        uploadEnabled,
        triggerSource: 'manual',
      });
      setBatchSelectMode(false);
      setCheckedNodeIds(new Set());
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleCreateSchedule = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!schedCron.trim()) return;
    setSavingSched(true);
    setErrorMsg('');
    try {
      await SpeedtestApi.saveSchedule({
        name:
          schedName.trim() ||
          (isZh ? '晚高峰单线程测速巡检' : 'Evening Peak Single-Thread Check'),
        cronExpr: schedCron.trim(),
        enabled: true,
        scopeMode: schedScope === 'selected_node' && selectedNode ? 'nodes' : 'all_self_hosted',
        nodeIds: schedScope === 'selected_node' && selectedNode ? [selectedNode.id] : [],
        mode,
        targetGroup,
        uploadEnabled: false,
        quotaBreakPct: schedQuotaPct,
      });
      setSchedName('');
      const updated = await SpeedtestApi.listSchedules();
      setSchedules(updated);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingSched(false);
    }
  };

  const handleAskAgentAnalysis = () => {
    if (!onAskAgent) return;
    const nodeLabel = selectedNode?.name || activeItem?.label || (isZh ? '当前目标' : 'current target');
    const prompt = isZh
      ? `请读取节点「${nodeLabel}」最近的测速日志（speedtest_logs_read），对比闲时与晚高峰单线程（Single）持续吞吐衰减及 Bufferbloat 有载延迟膨胀，并结合右列去回程线路情况给出使用与分流建议。`
      : `Please inspect recent speedtest logs (speedtest_logs_read) for "${nodeLabel}", compare daytime vs evening-peak Single-stream throughput drop and Bufferbloat latency inflation, and suggest routing tier placement.`;
    onAskAgent({
      prompt,
      hostIds: selectedNode?.hostId
        ? [selectedNode.hostId]
        : selectedRouteTarget?.hostId
          ? [selectedRouteTarget.hostId]
          : [],
    });
  };

  const nodeTargetItems = useMemo(
    () => unifiedItems.filter((it) => it.kind === 'node'),
    [unifiedItems],
  );
  const bareTargetItems = useMemo(
    () => unifiedItems.filter((it) => it.kind === 'bare_host'),
    [unifiedItems],
  );

  const visibleFilterTabs = useMemo(() => {
    const tabs: Array<{
      key: 'all' | 'self_hosted' | 'bare_host' | 'subscription' | 'manual';
      label: string;
      count: number;
    }> = [
      {
        key: 'all',
        label: isZh ? '全部' : 'All',
        count: categoryCounts.all,
      },
    ];
    if (categoryCounts.self_hosted > 0 || sourceFilter === 'self_hosted') {
      tabs.push({
        key: 'self_hosted',
        label: isZh ? '自建节点' : 'Self-Hosted',
        count: categoryCounts.self_hosted,
      });
    }
    if (categoryCounts.subscription > 0 || sourceFilter === 'subscription') {
      tabs.push({
        key: 'subscription',
        label: isZh ? '外部订阅' : 'Subscription',
        count: categoryCounts.subscription,
      });
    }
    if (categoryCounts.manual > 0 || sourceFilter === 'manual') {
      tabs.push({
        key: 'manual',
        label: isZh ? '链式/手动' : 'Chained/Manual',
        count: categoryCounts.manual,
      });
    }
    if (categoryCounts.bare_host > 0 || sourceFilter === 'bare_host') {
      tabs.push({
        key: 'bare_host',
        label: isZh ? '裸机主机' : 'Bare Hosts',
        count: categoryCounts.bare_host,
      });
    }
    return tabs;
  }, [categoryCounts, isZh, sourceFilter]);

  const toggleCheckedNode = useCallback((nodeId: string) => {
    setCheckedNodeIds((prev) => {
      const cp = new Set(prev);
      if (cp.has(nodeId)) cp.delete(nodeId);
      else cp.add(nodeId);
      return cp;
    });
  }, []);

  return (
    <section
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="speedtest-workbench"
    >
      {/* Top Header & Sub-Tabs */}
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-4 py-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <GaugeIcon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" />
          <h1 className="truncate text-[13.5px] font-semibold text-[var(--rh-text-primary)]">
            {t('core.speedtest.title', '测速与线路工作台', 'Speedtest & Route Workbench')}
          </h1>
          <Badge variant="neutral" data-testid="speedtest-total-traffic-badge">
            {isZh
              ? `测速累计总耗流 ${formatMbBytes(totalTrafficBytes)}`
              : `Total Data Used ${formatMbBytes(totalTrafficBytes)}`}
          </Badge>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            variant={subTab === 'live' ? 'primary' : 'outline'}
            onClick={() => setSubTab('live')}
            data-testid="speedtest-tab-live"
          >
            <GaugeIcon className="h-3 w-3" />
            <span>{t('core.speedtest.tab.live', '实时测速与线路', 'Live Dual Bench')}</span>
          </Button>
          <Button
            size="xs"
            variant={subTab === 'schedules' ? 'primary' : 'outline'}
            onClick={() => setSubTab('schedules')}
            data-testid="speedtest-tab-schedules"
          >
            <ClockIcon className="h-3 w-3" />
            <span>{t('core.speedtest.tab.schedules', '定时测速计划', 'Schedules')}</span>
            {schedules.length > 0 && (
              <span className="mono ml-0.5 text-[10px]">
                {stripCjkInMono(String(schedules.length))}
              </span>
            )}
          </Button>
          <Button
            size="xs"
            variant={subTab === 'logs' ? 'primary' : 'outline'}
            onClick={() => setSubTab('logs')}
            data-testid="speedtest-tab-logs"
          >
            <HistoryIcon className="h-3 w-3" />
            <span>{t('core.speedtest.tab.logs', '测速与轨迹日志', 'History & Logs')}</span>
          </Button>
          <Button
            size="xs"
            variant="ghost"
            onClick={() => void loadAll()}
            aria-label={isZh ? '刷新节点与线路目标' : 'Refresh'}
          >
            <RefreshCwIcon className="h-3 w-3" />
          </Button>
        </div>
      </header>

      {/* Global Single-Flight Queue Status Banner */}
      {(queueState.running || queueState.queued.length > 0) && (
        <div
          className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-4 py-1.5 text-[11.5px]"
          data-testid="speedtest-singleflight-banner"
        >
          <div className="flex min-w-0 items-center gap-2">
            <Loader2Icon className="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--rh-primary)]" />
            <span className="truncate text-[var(--rh-text-primary)]">
              {isZh
                ? `全局网卡互斥单飞队列运行中：正在测 ${queueState.active?.nodeName || '--'} (${(queueState.active?.mode || 'single').toUpperCase()})，排队等待 ${queueState.queued.length} 个`
                : `Global Single-Flight NIC Queue: running ${queueState.active?.nodeName || '--'} (${(queueState.active?.mode || 'single').toUpperCase()}), ${queueState.queued.length} queued`}
            </span>
          </div>
          <Button
            size="xs"
            variant="outline"
            onClick={() => void SpeedtestApi.cancelSpeedtest('all')}
            data-testid="speedtest-cancel-all-btn"
          >
            <SquareIcon className="h-2.5 w-2.5" />
            <span>{isZh ? '取消队列' : 'Cancel All'}</span>
          </Button>
        </div>
      )}

      {errorMsg && (
        <div className="px-4 pt-2">
          <Alert variant="danger">{errorMsg}</Alert>
        </div>
      )}

      {/* Main Scrollable Area */}
      <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
        {/* Streamlined Unified Target Bar (shared across Left Speedtest Column & Right Route Trace Column) */}
        <div
          className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2.5"
          data-testid="unified-target-bar"
        >
          {/* Row 1: Compact Category Tabs + Quick Search + Optional In-Place Multi-Select */}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <div
                className="inline-flex flex-wrap items-center gap-0.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
                role="tablist"
                aria-label={isZh ? '目标分类筛选' : 'Target category filter'}
              >
                {visibleFilterTabs.map((tab) => {
                  const active = sourceFilter === tab.key;
                  return (
                    <button
                      key={tab.key}
                      type="button"
                      role="tab"
                      aria-selected={active}
                      onClick={() => setSourceFilter(tab.key)}
                      data-testid={`unified-filter-${tab.key}`}
                      className={`inline-flex items-center gap-1 rounded-[3px] px-2 py-0.5 text-[11px] font-medium transition-colors ${
                        active
                          ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                          : 'text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                      }`}
                    >
                      <span>{tab.label}</span>
                      {tab.count > 0 && (
                        <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                          {stripCjkInMono(String(tab.count))}
                        </span>
                      )}
                    </button>
                  );
                })}
              </div>

              {batchSelectMode && (
                <span className="text-[11px] text-[var(--rh-text-muted)]">
                  {isZh
                    ? '点击下方代理节点即可勾选加入测速队列'
                    : 'Click node chips below to select for batch queue'}
                </span>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {categoryCounts.all > 4 && (
                <div className="relative flex items-center">
                  <SearchIcon className="pointer-events-none absolute left-2 h-3 w-3 text-[var(--rh-text-muted)]" />
                  <input
                    type="text"
                    value={searchQuery}
                    onChange={(e) => setSearchQuery(e.target.value)}
                    placeholder={isZh ? '筛选名称 / IP...' : 'Filter name / IP...'}
                    aria-label={isZh ? '筛选评测目标' : 'Filter targets'}
                    data-testid="unified-target-search"
                    className="h-6.5 w-38 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] pr-6 pl-6 text-[11px] text-[var(--rh-text-primary)] placeholder:text-[var(--rh-text-muted)] focus:border-[var(--rh-border-strong)] focus:outline-none"
                  />
                  {searchQuery && (
                    <button
                      type="button"
                      onClick={() => setSearchQuery('')}
                      aria-label={isZh ? '清空筛选' : 'Clear filter'}
                      className="absolute right-1.5 rounded p-0.5 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                    >
                      <XIcon className="h-3 w-3" />
                    </button>
                  )}
                </div>
              )}

              {runnableNodesInScope.length > 1 && (
                <>
                  {batchSelectMode ? (
                    <>
                      <Button
                        size="xs"
                        variant="ghost"
                        onClick={() => {
                          if (checkedNodeIds.size === runnableNodesInScope.length) {
                            setCheckedNodeIds(new Set());
                          } else {
                            setCheckedNodeIds(new Set(runnableNodesInScope.map((n) => n.id)));
                          }
                        }}
                      >
                        {checkedNodeIds.size === runnableNodesInScope.length
                          ? isZh
                            ? '清空'
                            : 'Clear'
                          : isZh
                            ? '全选'
                            : 'Select All'}
                      </Button>
                      <Button
                        size="xs"
                        variant="primary"
                        disabled={checkedNodeIds.size === 0}
                        onClick={() => void handleBatchEnqueue()}
                        data-testid="speedtest-batch-btn"
                      >
                        <PlayIcon className="h-3 w-3" />
                        <span>
                          {isZh
                            ? `队列测已选 (${checkedNodeIds.size})`
                            : `Queue Selected (${checkedNodeIds.size})`}
                        </span>
                      </Button>
                      <Button
                        size="xs"
                        variant="outline"
                        onClick={() => {
                          setBatchSelectMode(false);
                          setCheckedNodeIds(new Set());
                        }}
                        data-testid="speedtest-toggle-batch-btn"
                      >
                        {isZh ? '取消多选' : 'Done'}
                      </Button>
                    </>
                  ) : (
                    <Button
                      size="xs"
                      variant="ghost"
                      onClick={() => setBatchSelectMode(true)}
                      data-testid="speedtest-toggle-batch-btn"
                    >
                      <ListChecksIcon className="h-3 w-3" />
                      <span>{isZh ? '多选测速' : 'Multi-Select'}</span>
                    </Button>
                  )}
                </>
              )}
            </div>
          </div>

          {/* Row 2: Clean Grouped Target Chips (ProxyNodes vs Bare Hosts) */}
          {unifiedItems.length === 0 ? (
            <div className="py-1 text-[11px] text-[var(--rh-text-muted)]">
              {searchQuery
                ? isZh
                  ? '没有匹配当前筛选条件的目标'
                  : 'No targets match the current filter'
                : isZh
                  ? '暂无可用节点或主机目标'
                  : 'No nodes or hosts available'}
            </div>
          ) : (
            <div className="flex max-h-[120px] flex-col gap-1.5 overflow-y-auto pt-0.5">
              {/* Lane 1: Runnable ProxyNodes (with inline live/last speed & latency) */}
              {nodeTargetItems.length > 0 && (
                <div className="flex items-start gap-2">
                  {bareTargetItems.length > 0 && (
                    <span className="mt-1 w-13 shrink-0 text-[10.5px] font-medium text-[var(--rh-text-muted)]">
                      {isZh ? '代理节点' : 'Nodes'}
                    </span>
                  )}
                  <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                    {nodeTargetItems.map((it) => {
                      const n = it.node!;
                      const isActive = activeItem?.key === it.key;
                      const isChecked = checkedNodeIds.has(n.id);
                      const isRunningThis =
                        queueState.running && queueState.active?.nodeId === n.id;
                      const isQueuedThis = queueState.queued.some((q) => q.nodeId === n.id);
                      const lastRun = latestRunByNodeId.get(n.id);
                      const downVal = isRunningThis
                        ? liveProgress?.sustainedDownMbps ?? 0
                        : lastRun?.sustainedDownMbps ?? n.throughputMbps ?? 0;
                      const rttVal = isRunningThis
                        ? liveProgress?.idleRttMs ?? 0
                        : lastRun?.idleRttMs ?? n.rttMs ?? 0;

                      return (
                        <button
                          key={it.key}
                          type="button"
                          onClick={() => {
                            if (batchSelectMode) {
                              toggleCheckedNode(n.id);
                            } else {
                              setSelectedKey(it.key);
                            }
                          }}
                          data-testid={`unified-target-${n.id}`}
                          data-target-kind="node"
                          title={it.subLabel}
                          className={`inline-flex max-w-full items-center gap-1.5 rounded-[var(--rh-radius-sm)] border px-2.5 py-1 text-[11px] transition-colors ${
                            batchSelectMode
                              ? isChecked
                                ? 'border-[var(--rh-primary)] bg-[var(--rh-bg-subtle)] font-semibold text-[var(--rh-text-primary)]'
                                : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-default)]'
                              : isActive
                                ? 'border-[var(--rh-primary)] bg-[var(--rh-bg-subtle)] font-semibold text-[var(--rh-text-primary)]'
                                : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-default)]'
                          }`}
                        >
                          {batchSelectMode && (
                            <span
                              className={`inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-[3px] border ${
                                isChecked
                                  ? 'border-[var(--rh-primary)] bg-[var(--rh-primary)] text-white'
                                  : 'border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]'
                              }`}
                            >
                              {isChecked && <CheckIcon className="h-2.5 w-2.5" />}
                            </span>
                          )}
                          {isRunningThis && (
                            <Loader2Icon className="h-3 w-3 shrink-0 animate-spin text-[var(--rh-primary)]" />
                          )}
                          <span className="max-w-[170px] truncate">{it.label}</span>
                          <span className="mono shrink-0 text-[9.5px] uppercase text-[var(--rh-text-muted)]">
                            {stripCjkInMono(n.protocol)}
                          </span>
                          {downVal > 0 ? (
                            <span className="inline-flex shrink-0 items-center gap-1 rounded bg-[var(--rh-bg-surface)] px-1 py-0.2 text-[10px] font-medium text-[var(--rh-primary)]">
                              <span className="mono">
                                {stripCjkInMono(`${downVal.toFixed(1)}M`)}
                              </span>
                              {rttVal > 0 && (
                                <>
                                  <span className="text-[var(--rh-text-muted)]">/</span>
                                  <span className="mono">
                                    {stripCjkInMono(`${Number(rttVal).toFixed(0)}ms`)}
                                  </span>
                                </>
                              )}
                            </span>
                          ) : isQueuedThis ? (
                            <span className="shrink-0 rounded bg-[var(--rh-bg-subtle)] px-1 text-[9.5px] text-[var(--rh-text-muted)]">
                              {isZh ? '排队' : 'Queued'}
                            </span>
                          ) : rttVal > 0 ? (
                            <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(`${Number(rttVal).toFixed(0)}ms`)}
                            </span>
                          ) : null}
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Lane 2: Bare Hosts (Route-Trace Only, calm visual treatment without repeated warning badges) */}
              {bareTargetItems.length > 0 && (
                <div
                  className={`flex items-start gap-2 ${
                    nodeTargetItems.length > 0
                      ? 'border-t border-dashed border-[var(--rh-border-subtle)] pt-1.5'
                      : ''
                  }`}
                >
                  {nodeTargetItems.length > 0 && (
                    <span
                      className="mt-1 w-13 shrink-0 text-[10.5px] font-medium text-[var(--rh-text-muted)]"
                      title={
                        isZh
                          ? '尚未部署代理节点的主机，点击可在右侧直接检测去回程线路'
                          : 'Bare hosts without proxy nodes; click to trace outbound & return routes'
                      }
                    >
                      {isZh ? '裸机线路' : 'Bare'}
                    </span>
                  )}
                  <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                    {bareTargetItems.map((it) => {
                      const isActive = activeItem?.key === it.key;
                      const rawId = it.routeTarget?.targetId || it.key;
                      return (
                        <button
                          key={it.key}
                          type="button"
                          onClick={() => {
                            setBatchSelectMode(false);
                            setSelectedKey(it.key);
                          }}
                          data-testid={`unified-target-${rawId}`}
                          data-target-kind="bare_host"
                          title={
                            isZh
                              ? `${it.subLabel}（裸机未装节点 · 右列直接测去回程线路）`
                              : `${it.subLabel} (Bare host · trace route in right column)`
                          }
                          className={`inline-flex max-w-full items-center gap-1.5 rounded-[var(--rh-radius-sm)] border px-2.5 py-1 text-[11px] transition-colors ${
                            isActive
                              ? 'border-[var(--rh-primary)] bg-[var(--rh-bg-subtle)] font-semibold text-[var(--rh-text-primary)]'
                              : 'border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-canvas)] text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-strong)] hover:text-[var(--rh-text-primary)]'
                          }`}
                        >
                          <ServerIcon className="h-3 w-3 shrink-0 text-[var(--rh-text-muted)]" />
                          <span className="max-w-[180px] truncate">{it.label}</span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>
          )}
        </div>

        {/* Sub-Tab 1: Live Two-Column Split Workbench (Left: Speedtest | Right: Route Detection) */}
        {subTab === 'live' && (
          <div
            className="grid grid-cols-1 items-start gap-3 lg:grid-cols-2"
            data-testid="speedtest-dual-columns"
          >
            {/* LEFT COLUMN: Node Speedtest Benchmark */}
            <section
              className="flex min-w-0 flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3"
              data-testid="panel-col-speedtest"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] pb-2.5">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <GaugeIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                  <h2 className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                    {isZh ? '节点基准测速' : 'Node Speedtest Benchmark'}
                  </h2>
                  {displayNodeName && (
                    <Badge variant="primary" className="max-w-[220px] truncate text-[10.5px]">
                      {queueState.running
                        ? isZh
                          ? `正在测：${displayNodeName}`
                          : `Testing: ${displayNodeName}`
                        : isZh
                          ? `当前节点：${displayNodeName}`
                          : `Node: ${displayNodeName}`}
                    </Badge>
                  )}
                </div>

                {selectedNode && (
                  <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                    {stripCjkInMono(`${selectedNode.server}:${selectedNode.port}`)}
                  </span>
                )}
              </div>

              {activeItem?.kind === 'bare_host' ? (
                <div
                  className="flex flex-col gap-2.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-3.5 text-[12px]"
                  data-testid="speedtest-bare-host-card"
                >
                  <div className="flex items-center gap-2 font-semibold text-[var(--rh-text-primary)]">
                    <ServerIcon className="h-4 w-4 text-[var(--rh-warning)]" />
                    <span>
                      {isZh
                        ? `「${activeItem.label}」为尚未部署代理节点的裸机主机`
                        : `"${activeItem.label}" is a bare host without proxy nodes yet`}
                    </span>
                  </div>
                  <p className="m-0 leading-relaxed text-[var(--rh-text-secondary)]">
                    {isZh
                      ? '代理吞吐测速需经由已部署的节点协议出站。对于刚添加的裸机主机，请直接使用右列「真实去回程线路检测」（零安装、零写入、< 50 KB 耗流）验明去回程骨干网（CN2 GIA / 9929 / CMIN2 / 163）并交给 AI 给出晚高峰与去留建议。'
                      : 'Proxy throughput requires an active ProxyNode outbound. For newly added bare hosts, use the Right Column ("Real Outbound & Return Route Trace", <50 KB zero-write) to verify carrier backbones and get an AI route verdict.'}
                  </p>
                  {runnableNodesInScope.length > 0 && (
                    <div>
                      <Button
                        size="xs"
                        variant="outline"
                        onClick={() => setSelectedKey(`node:${runnableNodesInScope[0].id}`)}
                      >
                        <GaugeIcon className="h-3 w-3" />
                        <span>
                          {isZh
                            ? `切换到可用代理节点 (${runnableNodesInScope[0].name})`
                            : `Switch to ProxyNode (${runnableNodesInScope[0].name})`}
                        </span>
                      </Button>
                    </div>
                  )}
                </div>
              ) : (
                <>
                  {/* Speedtest Controls */}
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <div
                        className="inline-flex rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-0.5"
                        role="group"
                        aria-label="Speedtest stream mode"
                      >
                        <button
                          type="button"
                          onClick={() => setMode('single')}
                          data-testid="speedtest-mode-single"
                          className={`rounded-[3px] px-2 py-1 text-[11px] font-medium transition-colors ${
                            mode === 'single'
                              ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                              : 'text-[var(--rh-text-muted)]'
                          }`}
                        >
                          {isZh ? 'Single (默认单线程)' : 'Single (Default)'}
                        </button>
                        <button
                          type="button"
                          onClick={() => setMode('multi')}
                          data-testid="speedtest-mode-multi"
                          className={`rounded-[3px] px-2 py-1 text-[11px] font-medium transition-colors ${
                            mode === 'multi'
                              ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                              : 'text-[var(--rh-text-muted)]'
                          }`}
                        >
                          {isZh ? 'Multi (多线程)' : 'Multi (Peak)'}
                        </button>
                      </div>

                      <select
                        value={targetGroup}
                        onChange={(e) => setTargetGroup(e.target.value as SpeedtestTargetGroup)}
                        aria-label="Speedtest target CDN"
                        className="h-7 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-canvas)] px-2 text-[11px] text-[var(--rh-text-primary)]"
                      >
                        <option value="cloudflare">Cloudflare</option>
                        <option value="cachefly">CacheFly</option>
                      </select>

                      <label className="inline-flex cursor-pointer items-center gap-1.5 text-[11px] text-[var(--rh-text-secondary)]">
                        <Switch
                          checked={uploadEnabled}
                          onCheckedChange={setUploadEnabled}
                          data-testid="speedtest-upload-switch"
                        />
                        <span>{isZh ? '测上行(默认关)' : 'Upload (Off)'}</span>
                      </label>
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5">
                      {queueState.running ? (
                        <Button
                          size="sm"
                          variant="danger"
                          onClick={() => void SpeedtestApi.cancelSpeedtest('all')}
                          data-testid="speedtest-stop-btn"
                        >
                          <SquareIcon className="h-3 w-3" />
                          <span>{isZh ? '停止测速' : 'Stop'}</span>
                        </Button>
                      ) : (
                        <>
                          <Button
                            size="sm"
                            variant="primary"
                            disabled={!selectedNode}
                            onClick={() => void handleStartSingle()}
                            data-testid="speedtest-start-btn"
                          >
                            <PlayIcon className="h-3 w-3" />
                            <span>{isZh ? '测当前节点' : 'Test Current'}</span>
                          </Button>
                          {runnableNodesInScope.length > 1 && (
                            <Button
                              size="sm"
                              variant="outline"
                              onClick={() => void handleBatchEnqueue()}
                              data-testid="speedtest-run-all-inline-btn"
                            >
                              <ListChecksIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                              <span>
                                {checkedNodeIds.size > 0
                                  ? isZh
                                    ? `测已选 (${checkedNodeIds.size})`
                                    : `Test Selected (${checkedNodeIds.size})`
                                  : isZh
                                    ? `测全部节点 (${runnableNodesInScope.length})`
                                    : `Test All (${runnableNodesInScope.length})`}
                              </span>
                            </Button>
                          )}
                        </>
                      )}

                      {onAskAgent && (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={handleAskAgentAnalysis}
                          data-testid="speedtest-ask-ai-btn"
                        >
                          <BotIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                          <span>{isZh ? 'AI 分析' : 'Ask AI'}</span>
                        </Button>
                      )}
                    </div>
                  </div>

                  {/* 2x2 Metric Cards (Plain Human Labels + MB/s + Prominent Traffic Consumed) */}
                  <div className="grid grid-cols-2 gap-2">
                    <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                      <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '空载延迟 / 波动抖动' : 'Idle Latency / Jitter'}
                      </div>
                      <div className="mono mt-0.5 text-[16px] font-semibold text-[var(--rh-text-primary)]">
                        {stripCjkInMono(
                          displayIdleRtt > 0 ? `${displayIdleRtt.toFixed(1)} ms` : '--',
                        )}
                      </div>
                      <div className="mt-0.5 text-[10px] text-[var(--rh-text-muted)]">
                        {isZh ? '抖动 ' : 'Jitter '}
                        <span className="mono">{stripCjkInMono(`${displayJitter.toFixed(1)}ms`)}</span>
                        {isZh ? ' · 首包 ' : ' · TTFB '}
                        <span className="mono">
                          {stripCjkInMono(`${displayColdTtfb}/${displayWarmTtfb}ms`)}
                        </span>
                      </div>
                    </div>

                    <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                      <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '下载速度（稳态均值）' : 'Download Speed (Sustained)'}
                      </div>
                      <div className="mt-0.5 flex flex-wrap items-baseline gap-1.5">
                        <span className="mono text-[16px] font-semibold text-[var(--rh-primary)]">
                          {stripCjkInMono(
                            displayDownMbps > 0 ? `${displayDownMbps.toFixed(1)} Mbps` : '--',
                          )}
                        </span>
                        {displayDownMbps > 0 && (
                          <span className="mono rounded bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[11px] font-medium text-[var(--rh-text-secondary)]">
                            {stripCjkInMono(`~ ${mbpsToMBps(displayDownMbps)}`)}
                          </span>
                        )}
                      </div>
                      <div className="mt-0.5 text-[10px] text-[var(--rh-text-muted)]">
                        {displayPeakDownMbps > 0 ? (
                          <>
                            {isZh ? '瞬时峰值 ' : 'Peak '}
                            <span className="mono">
                              {stripCjkInMono(
                                `${displayPeakDownMbps.toFixed(1)} Mbps (${mbpsToMBps(displayPeakDownMbps)})`,
                              )}
                            </span>
                          </>
                        ) : mode === 'single' ? (
                          isZh ? (
                            '单线程稳态速度（已剔除慢启动）'
                          ) : (
                            'Single-stream sustained speed'
                          )
                        ) : isZh ? (
                          '多线程并发带宽上限'
                        ) : (
                          'Multi-stream peak bandwidth'
                        )}
                      </div>
                    </div>

                    <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                      <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '下载满载延迟（边下边用抗卡顿）' : 'Loaded Latency (Bufferbloat)'}
                      </div>
                      <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
                        <span className="mono text-[16px] font-semibold text-[var(--rh-text-primary)]">
                          {stripCjkInMono(
                            displayLoadedRtt > 0 ? `${displayLoadedRtt.toFixed(1)} ms` : '--',
                          )}
                        </span>
                        {displayLoadedRtt > 0 && (
                          <Badge
                            variant={
                              displayBloat <= 45
                                ? 'success'
                                : displayBloat <= 110
                                  ? 'warning'
                                  : 'danger'
                            }
                            className="text-[9.5px]"
                          >
                            {displayBloat <= 45
                              ? isZh
                                ? '低膨胀'
                                : 'Low'
                              : displayBloat <= 110
                                ? isZh
                                  ? '轻微膨胀'
                                  : 'Moderate'
                                : isZh
                                  ? '队列拥塞'
                                  : 'Bloated'}
                          </Badge>
                        )}
                      </div>
                      <div className="mt-0.5 text-[10px] text-[var(--rh-text-muted)]">
                        {displayLoadedRtt > 0 ? (
                          <>
                            {isZh ? '较空载升高 ' : 'Inflation '}
                            <span className="mono">
                              {stripCjkInMono(`+${displayBloat.toFixed(1)} ms`)}
                            </span>
                          </>
                        ) : isZh ? (
                          '下载期间每 200ms 实测网页响应'
                        ) : (
                          '200ms HEAD probes under load'
                        )}
                      </div>
                    </div>

                    <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                      <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '本次测速耗流 / 累计总耗流' : 'This Run Traffic / Total Used'}
                      </div>
                      <div className="mono mt-0.5 text-[16px] font-semibold text-[var(--rh-text-primary)]">
                        {stripCjkInMono(formatMbBytes(displayBytesUsed))}
                      </div>
                      <div className="mt-0.5 text-[10px] text-[var(--rh-text-muted)]">
                        {isZh ? '累计共跑 ' : 'Total '}
                        <span className="mono font-medium text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(formatMbBytes(totalTrafficBytes))}
                        </span>
                        {' · '}
                        {displayUpMbps > 0 ? (
                          <>
                            {isZh ? '上传 ' : 'Up '}
                            <span className="mono">
                              {stripCjkInMono(`${displayUpMbps.toFixed(1)} Mbps`)}
                            </span>
                          </>
                        ) : isZh ? (
                          '上传已关(省流)'
                        ) : (
                          'Upload Off'
                        )}
                      </div>
                    </div>
                  </div>

                  {/* 40-Bar PingStrip + Catmull-Rom Spline */}
                  <div className="flex flex-col gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                    <div className="flex items-center justify-between text-[11px] font-medium text-[var(--rh-text-primary)]">
                      <span>
                        {isZh
                          ? '延迟稳定性（连续 40 次探测 · 看有无突然跳 Ping 或断流）'
                          : 'Latency Stability (40 Consecutive Probes · Detects Ping Spikes & Drops)'}
                      </span>
                      {displayProgress?.earlyStopped && (
                        <Badge variant="success" className="text-[9.5px]">
                          {isZh ? '速度稳定已自动早停省流' : 'Steady · Early-Stopped'}
                        </Badge>
                      )}
                    </div>
                    <PingStrip pings={displayPings} height={44} isZh={isZh} />

                    <div className="mt-0.5 text-[11px] font-medium text-[var(--rh-text-primary)]">
                      {isZh
                        ? '吞吐速度趋势曲线（横向虚线为稳态均值 · 悬停查看分时速度）'
                        : 'Throughput Trend Curve (Dashed Line = Sustained Rate)'}
                    </div>
                    <CatmullRomTrendChart
                      downTrend={displayDownTrend}
                      upTrend={displayUpTrend}
                      sustainedDownMbps={displayDownMbps}
                      sustainedUpMbps={displayUpMbps}
                      isRunning={
                        queueState.running &&
                        (displayProgress?.phase === 'download' ||
                          displayProgress?.phase === 'upload')
                      }
                      isZh={isZh}
                      height={132}
                    />
                  </div>
                </>
              )}
            </section>

            {/* RIGHT COLUMN: Real Outbound & Return Route Detection */}
            <RouteTraceColumn
              locale={locale}
              selectedTarget={selectedRouteTarget}
              initialView={initialRouteView}
              onTargetsReload={() => void loadRouteTargets()}
              onAskAgent={onAskAgent}
            />
          </div>
        )}

        {/* Sub-Tab 2: Scheduled Plans (Unified Flow v2 app.speedtest) */}
        {subTab === 'schedules' && (
          <div className="flex flex-col gap-3" data-testid="speedtest-schedules-panel">
            <form
              onSubmit={(e) => void handleCreateSchedule(e)}
              className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  {isZh ? '新建定时测速计划' : 'New Scheduled Speedtest'}
                </span>
              </div>

              <div className="grid grid-cols-1 gap-2 sm:grid-cols-4">
                <Input
                  value={schedName}
                  onChange={(e) => setSchedName(e.target.value)}
                  placeholder={
                    isZh ? '例如：晚高峰 21:00 单线程巡检' : 'e.g. Evening Peak 21:00 Check'
                  }
                  aria-label="Schedule name"
                />
                <Input
                  value={schedCron}
                  onChange={(e) => setSchedCron(e.target.value)}
                  placeholder="0 21 * * *"
                  className="mono"
                  aria-label="Cron expression"
                />
                <select
                  value={schedScope}
                  onChange={(e) =>
                    setSchedScope(e.target.value as 'all_self_hosted' | 'selected_node')
                  }
                  className="h-8 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-canvas)] px-2 text-[12px] text-[var(--rh-text-primary)]"
                  aria-label="Schedule target scope"
                >
                  <option value="all_self_hosted">
                    {isZh ? '全部自建主机节点' : 'All Self-Hosted Nodes'}
                  </option>
                  <option value="selected_node">
                    {isZh
                      ? `仅当前选中节点 (${selectedNode?.name || '--'})`
                      : `Selected Node (${selectedNode?.name || '--'})`}
                  </option>
                </select>
                <div className="flex items-center gap-1.5">
                  <Input
                    type="number"
                    min={50}
                    max={99}
                    value={String(schedQuotaPct)}
                    onChange={(e) => setSchedQuotaPct(Number(e.target.value) || 85)}
                    className="mono w-20"
                    aria-label="Quota circuit breaker percent"
                  />
                  <span className="text-[11px] text-[var(--rh-text-muted)]">
                    {isZh ? '% 配额熔断' : '% Quota Stop'}
                  </span>
                  <Button type="submit" size="sm" variant="primary" disabled={savingSched}>
                    <PlusIcon className="h-3.5 w-3.5" />
                    <span>{isZh ? '添加' : 'Add'}</span>
                  </Button>
                </div>
              </div>
            </form>

            <div className="flex flex-col gap-2">
              {schedules.map((sc) => (
                <div
                  key={sc.id}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2.5 text-[12px]"
                >
                  <div className="flex min-w-0 flex-col gap-0.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate font-semibold text-[var(--rh-text-primary)]">
                        {sc.name}
                      </span>
                      <span className="mono rounded bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[11px] text-[var(--rh-text-secondary)]">
                        {stripCjkInMono(sc.cronExpr)}
                      </span>
                      <Badge variant="primary" className="text-[10px]">
                        {sc.mode === 'multi' ? 'Multi' : isZh ? 'Single 单线程' : 'Single'}
                      </Badge>
                      <Badge variant="neutral" className="text-[10px]">
                        {isZh ? `>= ${sc.quotaBreakPct}% 熔断` : `>= ${sc.quotaBreakPct}% Guard`}
                      </Badge>
                    </div>
                    <div className="text-[11px] text-[var(--rh-text-muted)]">
                      {sc.nextRunAt
                        ? `${isZh ? '下次执行' : 'Next'}: ${new Date(sc.nextRunAt).toLocaleString()}`
                        : isZh
                          ? '按 Cron 计划触发'
                          : 'Scheduled via Flow v2 Cron'}
                    </div>
                  </div>

                  <div className="flex items-center gap-2">
                    <Switch
                      checked={sc.enabled}
                      aria-label={`Toggle ${sc.name}`}
                      onCheckedChange={async (next) => {
                        await SpeedtestApi.toggleSchedule(sc.id, next);
                        setSchedules(await SpeedtestApi.listSchedules());
                      }}
                    />
                    <Button
                      size="xs"
                      variant="outline"
                      onClick={() => void SpeedtestApi.triggerScheduleNow(sc.id)}
                    >
                      <PlayIcon className="h-3 w-3" />
                      <span>{isZh ? '立即跑一次' : 'Run Now'}</span>
                    </Button>
                    <Button
                      size="xs"
                      variant="ghost"
                      aria-label={`Delete ${sc.name}`}
                      onClick={async () => {
                        await SpeedtestApi.deleteSchedule(sc.id);
                        setSchedules(await SpeedtestApi.listSchedules());
                      }}
                    >
                      <Trash2Icon className="h-3.5 w-3.5 text-[var(--rh-danger)]" />
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {/* Sub-Tab 3: Two-Column History & Evening-Peak Logs (Left: Speedtest Logs | Right: Route Logs) */}
        {subTab === 'logs' && (
          <div
            className="grid grid-cols-1 items-start gap-3 lg:grid-cols-2"
            data-testid="speedtest-logs-panel"
          >
            {/* Left Log Column: Speedtest History & Daytime vs Evening-Peak Drop */}
            <div className="flex min-w-0 flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] pb-2">
                <span className="inline-flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  <GaugeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                  <span>{isZh ? '节点测速与晚高峰衰减日志' : 'Speedtest & Evening-Peak Logs'}</span>
                </span>
                {onAskAgent && (
                  <Button
                    size="xs"
                    variant="primary"
                    onClick={handleAskAgentAnalysis}
                    data-testid="speedtest-logs-ask-ai-btn"
                  >
                    <BotIcon className="h-3.5 w-3.5" />
                    <span>{isZh ? 'AI 分析晚高峰表现' : 'Analyze with AI'}</span>
                  </Button>
                )}
              </div>

              {analytics && (
                <div className="flex flex-wrap items-center gap-3 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-canvas)] px-2.5 py-2 text-[11.5px]">
                  <div>
                    <span className="text-[var(--rh-text-muted)]">
                      {isZh ? '闲时(08-20): ' : 'Daytime: '}
                    </span>
                    <span className="mono font-semibold text-[var(--rh-text-primary)]">
                      {stripCjkInMono(`${analytics.daytimeAvgMbps.toFixed(1)} Mbps`)}
                    </span>
                  </div>
                  <div>
                    <span className="text-[var(--rh-text-muted)]">
                      {isZh ? '晚高峰(20-24): ' : 'Evening: '}
                    </span>
                    <span className="mono font-semibold text-[var(--rh-primary)]">
                      {stripCjkInMono(`${analytics.eveningPeakAvgMbps.toFixed(1)} Mbps`)}
                    </span>
                  </div>
                  {analytics.eveningDropPct > 0 && (
                    <Badge
                      variant={analytics.eveningDropPct >= 30 ? 'warning' : 'success'}
                      className="text-[10px]"
                    >
                      {isZh
                        ? `衰减 ${analytics.eveningDropPct.toFixed(1)}%`
                        : `Drop ${analytics.eveningDropPct.toFixed(1)}%`}
                    </Badge>
                  )}
                </div>
              )}

              <div className="overflow-x-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]">
                <table className="w-full border-collapse text-left text-[11px]">
                  <thead>
                    <tr className="border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[10px] font-medium text-[var(--rh-text-muted)]">
                      <th className="px-2 py-1.5">{isZh ? '时间' : 'Time'}</th>
                      <th className="px-2 py-1.5">{isZh ? '节点' : 'Node'}</th>
                      <th className="px-2 py-1.5">{isZh ? '模式' : 'Mode'}</th>
                      <th className="px-2 py-1.5 text-right">RTT</th>
                      <th className="px-2 py-1.5 text-right">{isZh ? '持续下行' : 'Down'}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--rh-border-subtle)]">
                    {runs.map((r) => (
                      <tr key={r.id} className="hover:bg-[var(--rh-bg-subtle)]/50">
                        <td className="mono px-2 py-1.5 text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(
                            new Date(r.createdAt).toLocaleTimeString([], { hour12: false }),
                          )}
                        </td>
                        <td className="max-w-[140px] truncate px-2 py-1.5 font-medium text-[var(--rh-text-primary)]">
                          {r.nodeName}
                        </td>
                        <td className="px-2 py-1.5">
                          <Badge variant="neutral" className="text-[9.5px]">
                            {r.mode === 'multi' ? 'Multi' : 'Single'}
                          </Badge>
                        </td>
                        <td className="mono px-2 py-1.5 text-right text-[var(--rh-text-primary)]">
                          {stripCjkInMono(`${r.idleRttMs.toFixed(1)}ms`)}
                        </td>
                        <td className="mono px-2 py-1.5 text-right font-semibold text-[var(--rh-primary)]">
                          {r.skippedQuota
                            ? 'QUOTA_GUARD'
                            : stripCjkInMono(`${r.sustainedDownMbps.toFixed(1)}M`)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>

            {/* Right Log Column: Route Trajectory History */}
            <div className="flex min-w-0 flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
              <div className="flex items-center justify-between border-b border-[var(--rh-border-subtle)] pb-2">
                <span className="inline-flex items-center gap-1.5 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                  <RouteIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                  <span>{isZh ? '去回程线路检测记录' : 'Route Trajectory History'}</span>
                </span>
              </div>

              <div className="overflow-x-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]">
                <table className="w-full border-collapse text-left text-[11px]">
                  <thead>
                    <tr className="border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[10px] font-medium text-[var(--rh-text-muted)]">
                      <th className="px-2 py-1.5">{isZh ? '目标' : 'Target'}</th>
                      <th className="px-2 py-1.5">{isZh ? '去程骨干' : 'Outbound'}</th>
                      <th className="px-2 py-1.5">{isZh ? '回程骨干' : 'Return'}</th>
                      <th className="px-2 py-1.5 text-right">Direct</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--rh-border-subtle)]">
                    {routeRuns.length === 0 ? (
                      <tr>
                        <td
                          colSpan={4}
                          className="px-3 py-4 text-center text-[var(--rh-text-muted)]"
                        >
                          {isZh
                            ? '暂无历史线路轨迹记录，可在实时工作台右列发起检测'
                            : 'No route trace history yet'}
                        </td>
                      </tr>
                    ) : (
                      routeRuns.map((rr) => (
                        <tr key={rr.id} className="hover:bg-[var(--rh-bg-subtle)]/50">
                          <td className="max-w-[140px] truncate px-2 py-1.5 font-medium text-[var(--rh-text-primary)]">
                            {rr.targetName}
                          </td>
                          <td className="px-2 py-1.5">
                            <Badge variant="primary" className="text-[9.5px]">
                              {rr.outboundGrade || '--'}
                            </Badge>
                          </td>
                          <td className="px-2 py-1.5">
                            <Badge
                              variant={rr.canReturn ? 'success' : 'neutral'}
                              className="text-[9.5px]"
                            >
                              {rr.canReturn ? rr.returnGrade || '--' : 'Out-Only'}
                            </Badge>
                          </td>
                          <td className="mono px-2 py-1.5 text-right text-[var(--rh-text-secondary)]">
                            {stripCjkInMono(rr.directRttMs > 0 ? `${rr.directRttMs}ms` : '--')}
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
              </div>
            </div>
          </div>
        )}
      </div>
    </section>
  );
}
