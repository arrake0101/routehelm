import {
  BotIcon,
  CheckSquareIcon,
  ClockIcon,
  GaugeIcon,
  HistoryIcon,
  ListChecksIcon,
  Loader2Icon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  RouteIcon,
  ServerIcon,
  SquareIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, Badge, Button, Checkbox, Input, Switch } from '@/components/ui';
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
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function SpeedtestWorkbench({
  locale,
  hosts = [],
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
  const [hostFilter, setHostFilter] = useState<string>('');
  const [selectedKey, setSelectedKey] = useState<string>('');
  const [batchDrawerOpen, setBatchDrawerOpen] = useState<boolean>(false);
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
    try {
      const [nodeList, qState, runList, traceRunList, schedList, rtList] = await Promise.all([
        SubscriptionsApi.listNodes(),
        SpeedtestApi.getQueueState(),
        SpeedtestApi.listSpeedtestRuns({ limit: 40 }),
        SpeedtestApi.listRouteTraceRuns('', '', 20),
        SpeedtestApi.listSchedules(),
        SpeedtestApi.listRouteTargets(),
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
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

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

    const items: UnifiedWorkbenchItem[] = [];
    for (const n of nodes) {
      if (hostFilter && n.hostId !== hostFilter) continue;
      if (
        sourceFilter !== 'all' &&
        sourceFilter !== 'bare_host' &&
        n.sourceType !== sourceFilter
      ) {
        continue;
      }
      if (sourceFilter === 'bare_host') continue;

      const linkedRoute: RouteTargetDTO =
        (n.hostId && hostTargetById.get(n.hostId)) ||
        nodeTargetById.get(n.id) || {
          targetType: n.hostId ? 'host' : 'node',
          targetId: n.hostId || n.id,
          name: n.name,
          address: n.server,
          port: n.hostId ? 22 : n.port,
          region: n.region,
          sourceCategory: n.sourceType === 'self_hosted' ? 'self_hosted' : 'external_node',
          hostId: n.hostId,
          nodeId: n.id,
          protocol: n.protocol,
          isBareHost: false,
          canReturn: Boolean(n.hostId),
          nodeCount: 1,
          lastDirectRttMs: n.rttMs || 0,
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
        if (hostFilter && bt.hostId !== hostFilter && bt.targetId !== hostFilter) continue;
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
  }, [nodes, routeTargets, sourceFilter, hostFilter]);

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

  const latestSelectedRun = useMemo(() => {
    if (!selectedNode) return null;
    return runs.find((r) => r.nodeId === selectedNode.id) ?? null;
  }, [runs, selectedNode]);

  const displayProgress = useMemo(() => {
    if (
      liveProgress &&
      (queueState.running || liveProgress.nodeId === selectedNode?.id) &&
      (!selectedNode || liveProgress.nodeId === selectedNode.id || queueState.running)
    ) {
      return liveProgress;
    }
    return null;
  }, [liveProgress, queueState.running, selectedNode]);

  const displayPings = displayProgress?.pings?.length
    ? displayProgress.pings
    : latestSelectedRun?.pings ?? [];
  const displayDownTrend = displayProgress?.downTrend?.length
    ? displayProgress.downTrend
    : latestSelectedRun?.downTrend ?? [];
  const displayUpTrend = displayProgress?.upTrend?.length
    ? displayProgress.upTrend
    : latestSelectedRun?.upTrend ?? [];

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

  const isSelectedRunning =
    queueState.running &&
    Boolean(selectedNode && queueState.active?.nodeId === selectedNode.id);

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
      setBatchDrawerOpen(false);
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

  const bareHostCount = useMemo(
    () => routeTargets.filter((rt) => rt.isBareHost).length,
    [routeTargets],
  );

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
          <Badge variant="primary" data-testid="speedtest-default-single-badge">
            {t(
              'core.speedtest.defaultSingleNote',
              '默认单线程 Single（真实暴露跨海丢包与晚高峰限速）',
              'Default: Single-Thread (Exposes real international packet loss & throttling)',
            )}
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
        {/* Unified Target & Batch Selector Bar (shared across Left Speedtest Column & Right Route Trace Column) */}
        <div
          className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3"
          data-testid="unified-target-bar"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                {isZh ? '评测目标：' : 'Target:'}
              </span>
              {(
                [
                  ['all', isZh ? '全部' : 'All'],
                  ['self_hosted', isZh ? '自建节点' : 'Self-Hosted'],
                  [
                    'bare_host',
                    isZh
                      ? `裸机主机${bareHostCount > 0 ? ` (${bareHostCount})` : ''}`
                      : `Bare Hosts${bareHostCount > 0 ? ` (${bareHostCount})` : ''}`,
                  ],
                  ['subscription', isZh ? '外部订阅' : 'Subscription'],
                  ['manual', isZh ? '链式/手动' : 'Chained/Manual'],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  onClick={() => setSourceFilter(key)}
                  data-testid={`unified-filter-${key}`}
                  className={`rounded-[var(--rh-radius-sm)] px-2 py-0.5 text-[11px] font-medium transition-colors ${
                    sourceFilter === key
                      ? 'bg-[var(--rh-primary)] text-white'
                      : 'bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                  }`}
                >
                  {label}
                </button>
              ))}

              {hosts.length > 0 && (
                <select
                  value={hostFilter}
                  onChange={(e) => setHostFilter(e.target.value)}
                  aria-label={isZh ? '按主机筛选' : 'Filter by host'}
                  className="h-7 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-canvas)] px-2 text-[11.5px] text-[var(--rh-text-primary)]"
                >
                  <option value="">{isZh ? '全部主机' : 'All Hosts'}</option>
                  {hosts.map((h) => (
                    <option key={h.id} value={h.id}>
                      {h.name}
                    </option>
                  ))}
                </select>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {unifiedItems.length > 0 && (
                <select
                  value={activeItem?.key || ''}
                  onChange={(e) => setSelectedKey(e.target.value)}
                  aria-label={isZh ? '快速切换目标' : 'Select target'}
                  data-testid="unified-target-select"
                  className="h-7 max-w-[240px] rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-canvas)] px-2 text-[11.5px] text-[var(--rh-text-primary)]"
                >
                  {unifiedItems.map((it) => (
                    <option key={it.key} value={it.key}>
                      {it.kind === 'bare_host'
                        ? `[${isZh ? '裸机' : 'Bare'}] ${it.label}`
                        : `${it.label} (${it.node?.protocol.toUpperCase()})`}
                    </option>
                  ))}
                </select>
              )}

              <Button
                size="xs"
                variant="outline"
                onClick={() => setBatchDrawerOpen((v) => !v)}
                data-testid="speedtest-toggle-batch-btn"
              >
                <ListChecksIcon className="h-3 w-3" />
                <span>
                  {isZh
                    ? `批量选节点${checkedNodeIds.size > 0 ? ` (${checkedNodeIds.size})` : ''}`
                    : `Batch Select${checkedNodeIds.size > 0 ? ` (${checkedNodeIds.size})` : ''}`}
                </span>
              </Button>

              <Button
                size="xs"
                variant="outline"
                disabled={runnableNodesInScope.length === 0}
                onClick={() => void handleBatchEnqueue()}
                data-testid="speedtest-batch-btn"
              >
                <CheckSquareIcon className="h-3 w-3" />
                <span>
                  {checkedNodeIds.size > 0
                    ? isZh
                      ? `单飞队列测选中 (${checkedNodeIds.size})`
                      : `Queue Selected (${checkedNodeIds.size})`
                    : isZh
                      ? `队列测当前列表 (${runnableNodesInScope.length})`
                      : `Queue All (${runnableNodesInScope.length})`}
                </span>
              </Button>
            </div>
          </div>

          {/* Quick Clickable Target Pills (Nodes + Bare Hosts) */}
          {unifiedItems.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
              {unifiedItems.slice(0, 12).map((it) => {
                const isActive = activeItem?.key === it.key;
                const rawId = it.kind === 'bare_host' ? it.routeTarget?.targetId : it.node?.id;
                return (
                  <button
                    key={it.key}
                    type="button"
                    onClick={() => setSelectedKey(it.key)}
                    data-testid={`unified-target-${rawId || it.key}`}
                    className={`inline-flex max-w-full items-center gap-1.5 rounded-[var(--rh-radius-sm)] border px-2.5 py-1 text-[11px] transition-colors ${
                      isActive
                        ? 'border-[var(--rh-primary)] bg-[var(--rh-bg-subtle)] font-semibold text-[var(--rh-text-primary)]'
                        : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-default)]'
                    }`}
                  >
                    <span className="truncate">{it.label}</span>
                    {it.kind === 'bare_host' ? (
                      <Badge variant="warning" className="shrink-0 text-[9.5px]">
                        {isZh ? '裸机未装节点' : 'Bare Host'}
                      </Badge>
                    ) : (
                      <span className="mono shrink-0 text-[10px] uppercase text-[var(--rh-text-muted)]">
                        {stripCjkInMono(it.node?.protocol || '')}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          )}

          {/* Optional Collapsible Batch Node Checklist */}
          {batchDrawerOpen && runnableNodesInScope.length > 0 && (
            <div
              className="mt-1 flex flex-wrap items-center gap-2 border-t border-[var(--rh-border-subtle)] pt-2 text-[11px]"
              data-testid="speedtest-batch-drawer"
            >
              {runnableNodesInScope.map((n) => {
                const checked = checkedNodeIds.has(n.id);
                return (
                  <label
                    key={n.id}
                    className="inline-flex cursor-pointer items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] px-2 py-1"
                  >
                    <Checkbox
                      checked={checked}
                      aria-label={`Select ${n.name}`}
                      onCheckedChange={(next) => {
                        setCheckedNodeIds((prev) => {
                          const cp = new Set(prev);
                          if (next) cp.add(n.id);
                          else cp.delete(n.id);
                          return cp;
                        });
                      }}
                    />
                    <span className="truncate text-[var(--rh-text-primary)]">{n.name}</span>
                  </label>
                );
              })}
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
                  {selectedNode && (
                    <Badge variant="neutral" className="text-[10px]">
                      {selectedNode.detourNodeId
                        ? isZh
                          ? '链式代理出口'
                          : 'Chained Relay'
                        : selectedNode.sourceType === 'self_hosted'
                          ? isZh
                            ? '自建协议节点'
                            : 'Self-Hosted'
                          : isZh
                            ? '外部订阅节点'
                            : 'Subscription'}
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
                      {isSelectedRunning ? (
                        <Button
                          size="sm"
                          variant="danger"
                          onClick={() =>
                            void SpeedtestApi.cancelSpeedtest(
                              queueState.active?.jobId || selectedNode?.id || '',
                            )
                          }
                          data-testid="speedtest-stop-btn"
                        >
                          <SquareIcon className="h-3 w-3" />
                          <span>{isZh ? '停止' : 'Stop'}</span>
                        </Button>
                      ) : (
                        <Button
                          size="sm"
                          variant="primary"
                          disabled={!selectedNode}
                          onClick={() => void handleStartSingle()}
                          data-testid="speedtest-start-btn"
                        >
                          <PlayIcon className="h-3 w-3" />
                          <span>{isZh ? '开始测速' : 'Run Speedtest'}</span>
                        </Button>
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

                  {/* 2x2 Metric Cards */}
                  <div className="grid grid-cols-2 gap-2">
                    <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                      <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '空载中位数 / 抖动' : 'Idle Median / Jitter'}
                      </div>
                      <div className="mono mt-0.5 text-[16px] font-semibold text-[var(--rh-text-primary)]">
                        {stripCjkInMono(
                          displayIdleRtt > 0 ? `${displayIdleRtt.toFixed(1)} ms` : '--',
                        )}
                      </div>
                      <div className="mono mt-0.5 text-[10px] text-[var(--rh-text-muted)]">
                        {stripCjkInMono(
                          `Jitter ${displayJitter.toFixed(1)}ms | TTFB ${displayColdTtfb}/${displayWarmTtfb}ms`,
                        )}
                      </div>
                    </div>

                    <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                      <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '持续下行 (-20%/+10% 截尾)' : 'Sustained Down (-20%/+10%)'}
                      </div>
                      <div className="mono mt-0.5 text-[16px] font-semibold text-[var(--rh-primary)]">
                        {stripCjkInMono(
                          displayDownMbps > 0 ? `${displayDownMbps.toFixed(1)} Mbps` : '--',
                        )}
                      </div>
                      <div className="mt-0.5 text-[10px] text-[var(--rh-text-muted)]">
                        {mode === 'single'
                          ? isZh
                            ? 'Single 单连接 · 剔除首 1.5s 慢启动'
                            : 'Single stream · 1.5s warmup dropped'
                          : isZh
                            ? 'Multi 并发压测带宽上限'
                            : 'Multi-stream peak bandwidth'}
                      </div>
                    </div>

                    <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                      <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '下载有载延迟 (Bufferbloat)' : 'Loaded RTT (Bufferbloat)'}
                      </div>
                      <div className="mono mt-0.5 text-[16px] font-semibold text-[var(--rh-text-primary)]">
                        {stripCjkInMono(
                          displayLoadedRtt > 0 ? `+${displayBloat.toFixed(1)} ms` : '--',
                        )}
                      </div>
                      <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-[var(--rh-text-muted)]">
                        <span className="mono">
                          {stripCjkInMono(
                            displayLoadedRtt > 0
                              ? `Loaded ${displayLoadedRtt.toFixed(1)}ms`
                              : '200ms HEAD',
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
                    </div>

                    <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                      <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                        {isZh ? '持续上行 / 本次耗流' : 'Sustained Up / Data Used'}
                      </div>
                      <div className="mono mt-0.5 text-[16px] font-semibold text-[var(--rh-text-primary)]">
                        {displayUpMbps > 0
                          ? stripCjkInMono(`${displayUpMbps.toFixed(1)} Mbps`)
                          : isZh
                            ? '省流关闭'
                            : 'Off (Save Quota)'}
                      </div>
                      <div className="mono mt-0.5 text-[10px] text-[var(--rh-text-muted)]">
                        {stripCjkInMono(`Traffic ${formatMbBytes(displayBytesUsed)}`)}
                      </div>
                    </div>
                  </div>

                  {/* 40-Bar PingStrip + Catmull-Rom Spline */}
                  <div className="flex flex-col gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] p-2.5">
                    <div className="flex items-center justify-between text-[11px] font-medium text-[var(--rh-text-primary)]">
                      <span>
                        {isZh
                          ? '40x 50ms 持续延迟柱状序列（首包建连已剥离）'
                          : '40x 50ms Persistent HEAD Latency Strip'}
                      </span>
                      {displayProgress?.earlyStopped && (
                        <Badge variant="success" className="text-[9.5px]">
                          {isZh ? '2s < ±4% 自适应早停' : 'Early-Stopped (< ±4%)'}
                        </Badge>
                      )}
                    </div>
                    <PingStrip pings={displayPings} height={38} />

                    <div className="mt-0.5 text-[11px] font-medium text-[var(--rh-text-primary)]">
                      {isZh
                        ? '100ms 采样吞吐曲线（7~15s 自适应稳态收敛）'
                        : '100ms Throughput Spline (7~15s Adaptive Convergence)'}
                    </div>
                    <CatmullRomTrendChart
                      downTrend={displayDownTrend}
                      upTrend={displayUpTrend}
                      height={128}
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
                  {isZh
                    ? '新建定时测速计划（复用 Flow v2 app.speedtest · 零独立守护冲突）'
                    : 'New Scheduled Speedtest (Unified Flow v2 app.speedtest)'}
                </span>
                <Badge variant="neutral">
                  {isZh
                    ? '默认 Single 单线程 + 月流量 >= 85% 自动熔断'
                    : 'Default Single + 85% Quota Guard'}
                </Badge>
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
