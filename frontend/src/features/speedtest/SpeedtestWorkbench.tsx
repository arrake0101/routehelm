import {
  BotIcon,
  ClockIcon,
  GaugeIcon,
  HistoryIcon,
  Loader2Icon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  RouteIcon,
  SquareIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Checkbox,
  Input,
  Switch,
} from '@/components/ui';
import {
  SpeedtestApi,
  SubscriptionsApi,
  type HostRecord,
  type SpeedtestAnalyticsDTO,
  type SpeedtestMode,
  type SpeedtestQueueStateDTO,
  type SpeedtestRunDTO,
  type SpeedtestScheduleDTO,
  type SpeedtestSubTabId,
  type SpeedtestTargetGroup,
  type SpeedtestV2Progress,
} from '@/lib/bridge';
import type { ProxyNode } from '@/lib/subscription-types';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { isZhLocale } from '@/lib/runbook-utils';
import { CatmullRomTrendChart, PingStrip } from './SpeedtestCharts';

export interface SpeedtestWorkbenchProps {
  locale: string;
  hosts: HostRecord[];
  initialTab?: SpeedtestSubTabId;
  initialNodeId?: string;
  onJumpToRouteTrace?: (targetType: 'host' | 'node', targetId: string) => void;
  onAskAgent?: (payload: { prompt: string; hostIds?: string[] }) => void;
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
  onJumpToRouteTrace,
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
  const [sourceFilter, setSourceFilter] = useState<'all' | 'self_hosted' | 'subscription' | 'manual'>('all');
  const [hostFilter, setHostFilter] = useState<string>('');
  const [selectedNodeId, setSelectedNodeId] = useState<string>(initialNodeId);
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
  const [analytics, setAnalytics] = useState<SpeedtestAnalyticsDTO | null>(null);
  const [schedules, setSchedules] = useState<SpeedtestScheduleDTO[]>([]);
  const [errorMsg, setErrorMsg] = useState<string>('');

  const [schedName, setSchedName] = useState<string>('');
  const [schedCron, setSchedCron] = useState<string>('0 21 * * *');
  const [schedScope, setSchedScope] = useState<'all_self_hosted' | 'selected_node'>('all_self_hosted');
  const [schedQuotaPct, setSchedQuotaPct] = useState<number>(85);
  const [savingSched, setSavingSched] = useState<boolean>(false);

  useEffect(() => {
    setSubTab(initialTab);
  }, [initialTab]);

  useEffect(() => {
    if (initialNodeId) {
      setSelectedNodeId(initialNodeId);
    }
  }, [initialNodeId]);

  const loadAll = useCallback(async () => {
    try {
      const [nodeList, qState, runList, schedList] = await Promise.all([
        SubscriptionsApi.listNodes(),
        SpeedtestApi.getQueueState(),
        SpeedtestApi.listSpeedtestRuns({ limit: 50 }),
        SpeedtestApi.listSchedules(),
      ]);
      const activeNodes = nodeList.filter((n) => n.status !== 'disabled' && n.tier !== 'disabled');
      setNodes(activeNodes);
      setQueueState(qState);
      setRuns(runList);
      setSchedules(schedList);
      setSelectedNodeId((prev) => {
        if (prev && activeNodes.some((n) => n.id === prev)) return prev;
        return activeNodes[0]?.id || '';
      });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  useEffect(() => {
    const unsubProg = SpeedtestApi.subscribeSpeedtestProgress((ev) => {
      setLiveProgress(ev);
      if (ev.phase === 'done' || ev.phase === 'error') {
        void SpeedtestApi.listSpeedtestRuns({ limit: 50 })
          .then(setRuns)
          .catch(() => {});
      }
    });
    const unsubQueue = SpeedtestApi.subscribeSpeedtestQueue((st) => {
      setQueueState(st);
    });
    return () => {
      unsubProg();
      unsubQueue();
    };
  }, []);

  useEffect(() => {
    void SpeedtestApi.getSpeedtestAnalytics(selectedNodeId || '', hostFilter || '')
      .then(setAnalytics)
      .catch(() => {});
  }, [selectedNodeId, hostFilter, runs.length]);

  const filteredNodes = useMemo(() => {
    return nodes.filter((n) => {
      if (sourceFilter !== 'all' && n.sourceType !== sourceFilter) return false;
      if (hostFilter && n.hostId !== hostFilter) return false;
      return true;
    });
  }, [nodes, sourceFilter, hostFilter]);

  const selectedNode = useMemo(
    () => nodes.find((n) => n.id === selectedNodeId) || filteredNodes[0] || null,
    [nodes, filteredNodes, selectedNodeId],
  );

  const latestSelectedRun = useMemo(() => {
    if (!selectedNode) return runs[0] || null;
    return runs.find((r) => r.nodeId === selectedNode.id) || null;
  }, [runs, selectedNode]);

  const isSelectedRunning =
    queueState.running &&
    Boolean(selectedNode && queueState.active?.nodeId === selectedNode.id);

  const displayProgress =
    liveProgress && selectedNode && liveProgress.nodeId === selectedNode.id
      ? liveProgress
      : null;

  const displayPings = displayProgress?.pings?.length
    ? displayProgress.pings
    : latestSelectedRun?.pings || [];
  const displayDownTrend = displayProgress?.downTrend?.length
    ? displayProgress.downTrend
    : latestSelectedRun?.downTrend || [];
  const displayUpTrend = displayProgress?.upTrend?.length
    ? displayProgress.upTrend
    : latestSelectedRun?.upTrend || [];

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
      ? Math.max(0, Number((displayLoadedRtt - displayIdleRtt).toFixed(1)))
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
    const ids =
      checkedNodeIds.size > 0
        ? Array.from(checkedNodeIds)
        : filteredNodes.map((n) => n.id);
    if (ids.length === 0) return;
    setErrorMsg('');
    try {
      await SpeedtestApi.enqueueSpeedtests({
        nodeIds: ids,
        mode,
        targetGroup,
        uploadEnabled,
        triggerSource: 'manual',
      });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleCreateSchedule = async (e: React.FormEvent) => {
    e.preventDefault();
    if (savingSched) return;
    setSavingSched(true);
    setErrorMsg('');
    try {
      const nodeIds =
        schedScope === 'selected_node' && selectedNode ? [selectedNode.id] : [];
      await SpeedtestApi.saveSchedule({
        name:
          schedName.trim() ||
          (isZh ? '晚高峰单线程测速巡检' : 'Evening Peak Single-Stream Check'),
        cronExpr: schedCron.trim() || '0 21 * * *',
        enabled: true,
        scopeMode: nodeIds.length > 0 ? 'nodes' : 'all_self_hosted',
        nodeIds,
        mode,
        targetGroup,
        uploadEnabled,
        quotaBreakPct: schedQuotaPct,
      });
      setSchedName('');
      const nextList = await SpeedtestApi.listSchedules();
      setSchedules(nextList);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingSched(false);
    }
  };

  const handleAskAgentAnalysis = () => {
    if (!onAskAgent) return;
    const nodeLabel = selectedNode ? `${selectedNode.name} (${selectedNode.protocol.toUpperCase()})` : '';
    const prompt = isZh
      ? `请调用 speedtest_logs_read 分析节点 ${nodeLabel || '当前节点池'} 的 Single 单线程测速结果与晚高峰吞吐波动（最新下行 ${displayDownMbps.toFixed(1)} Mbps，Idle RTT ${displayIdleRtt.toFixed(1)} ms，Bufferbloat +${displayBloat.toFixed(1)} ms），判断是否存在晚高峰拥塞或单流限速，并给出路由分流槽位建议。`
      : `Please call speedtest_logs_read to analyze Single-stream speedtest metrics and evening-peak throughput drop for ${nodeLabel || 'the node pool'} (latest Down ${displayDownMbps.toFixed(1)} Mbps, Idle RTT ${displayIdleRtt.toFixed(1)} ms, Bufferbloat +${displayBloat.toFixed(1)} ms), and recommend routing tier placement.`;
    onAskAgent({
      prompt,
      hostIds: selectedNode?.hostId ? [selectedNode.hostId] : [],
    });
  };

  return (
    <section
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="speedtest-workbench"
    >
      {/* Top Header & Sub-Tabs */}
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-4 py-2.5">
        <div className="flex min-w-0 items-center gap-2">
          <GaugeIcon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" />
          <h1 className="truncate text-[13.5px] font-semibold text-[var(--rh-text-primary)]">
            {t('core.speedtest.title', '节点测速工作台', 'Node Speedtest Workbench')}
          </h1>
          <Badge variant="primary" data-testid="speedtest-default-single-badge">
            {t(
              'core.speedtest.defaultSingleNote',
              '默认单线程 (Single) · speed.skk.moe 1:1',
              'Default Single-Stream · speed.skk.moe 1:1',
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
            <span>{t('core.speedtest.tab.live', '实时测速', 'Live Bench')}</span>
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
            <span>{t('core.speedtest.tab.logs', '测速历史日志', 'History & Logs')}</span>
          </Button>
          <Button
            size="xs"
            variant="ghost"
            onClick={() => void loadAll()}
            aria-label={isZh ? '刷新节点与记录' : 'Refresh'}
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

      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto md:flex-row md:overflow-hidden">
        {/* Left Master Node Selector */}
        <aside className="flex w-full shrink-0 flex-col border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] md:w-[272px] md:border-b-0 md:border-r">
          <div className="flex flex-col gap-2 border-b border-[var(--rh-border-subtle)] p-2.5">
            <div className="flex flex-wrap gap-1">
              {(
                [
                  ['all', isZh ? '全部' : 'All'],
                  ['self_hosted', isZh ? '自建' : 'VPS'],
                  ['subscription', isZh ? '订阅' : 'Sub'],
                  ['manual', isZh ? '链式/手动' : 'Manual'],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  onClick={() => setSourceFilter(key)}
                  className={`rounded-[var(--rh-radius-sm)] px-2 py-0.5 text-[11px] font-medium transition-colors ${
                    sourceFilter === key
                      ? 'bg-[var(--rh-primary)] text-white'
                      : 'bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>

            {hosts.length > 0 && (
              <select
                value={hostFilter}
                onChange={(e) => setHostFilter(e.target.value)}
                aria-label={isZh ? '按自建主机筛选' : 'Filter by host'}
                className="h-7 w-full rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-canvas)] px-2 text-[11.5px] text-[var(--rh-text-primary)]"
              >
                <option value="">{isZh ? '全部关联主机' : 'All Hosts'}</option>
                {hosts.map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.name}
                  </option>
                ))}
              </select>
            )}
          </div>

          <div className="flex-1 divide-y divide-[var(--rh-border-subtle)] overflow-y-auto">
            {filteredNodes.length === 0 ? (
              <div className="p-4 text-[11.5px] text-[var(--rh-text-muted)]">
                {isZh
                  ? '暂无可测速的 ProxyNode 节点。若为刚购买尚未部署节点的裸 VPS，请前往左侧「线路轨迹」面板直接测去回程路由。'
                  : 'No runnable ProxyNodes found. For newly bought bare VPS hosts without proxy nodes, use the Route Trace panel.'}
              </div>
            ) : (
              filteredNodes.map((n) => {
                const active = selectedNode?.id === n.id;
                const checked = checkedNodeIds.has(n.id);
                const isChained = Boolean(n.detourNodeId);
                return (
                  <div
                    key={n.id}
                    className={`flex items-center gap-2 px-2.5 py-2 text-[11.5px] transition-colors ${
                      active ? 'bg-[var(--rh-bg-subtle)]' : 'hover:bg-[var(--rh-bg-subtle)]/50'
                    }`}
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
                    <button
                      type="button"
                      onClick={() => setSelectedNodeId(n.id)}
                      data-testid={`speedtest-node-${n.id}`}
                      className="flex min-w-0 flex-1 flex-col text-left"
                    >
                      <div className="flex items-center justify-between gap-1">
                        <span className="truncate font-medium text-[var(--rh-text-primary)]">
                          {n.name}
                        </span>
                        <span className="mono shrink-0 text-[10px] uppercase text-[var(--rh-text-muted)]">
                          {stripCjkInMono(n.protocol)}
                        </span>
                      </div>
                      <div className="mt-0.5 flex items-center justify-between gap-1 text-[10.5px] text-[var(--rh-text-muted)]">
                        <span className="truncate">
                          {isChained
                            ? isZh
                              ? '链式代理出口'
                              : 'Chained Relay'
                            : n.sourceType === 'self_hosted'
                              ? isZh
                                ? '自建主机'
                                : 'Self-Hosted'
                              : isZh
                                ? '外部订阅'
                                : 'Subscription'}
                        </span>
                        <span className="mono shrink-0">
                          {stripCjkInMono(
                            n.throughputMbps > 0
                              ? `${n.throughputMbps.toFixed(0)}M`
                              : n.rttMs > 0
                                ? `${n.rttMs}ms`
                                : '--',
                          )}
                        </span>
                      </div>
                    </button>
                  </div>
                );
              })
            )}
          </div>
        </aside>

        {/* Main Sub-Tab Content */}
        <main className="flex min-w-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
          {subTab === 'live' && (
            <>
              {/* Control Bar */}
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
                <div className="flex flex-wrap items-center gap-2">
                  {/* Single (Default) vs Multi Segmented Control */}
                  <div
                    className="inline-flex rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-0.5"
                    role="group"
                    aria-label="Speedtest stream mode"
                  >
                    <button
                      type="button"
                      onClick={() => setMode('single')}
                      data-testid="speedtest-mode-single"
                      className={`rounded-[3px] px-2.5 py-1 text-[11.5px] font-medium transition-colors ${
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
                      className={`rounded-[3px] px-2.5 py-1 text-[11.5px] font-medium transition-colors ${
                        mode === 'multi'
                          ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                          : 'text-[var(--rh-text-muted)]'
                      }`}
                    >
                      {isZh ? 'Multi (多线程峰值)' : 'Multi (Peak)'}
                    </button>
                  </div>

                  <select
                    value={targetGroup}
                    onChange={(e) => setTargetGroup(e.target.value as SpeedtestTargetGroup)}
                    aria-label="Speedtest target CDN"
                    className="h-7 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-canvas)] px-2 text-[11.5px] text-[var(--rh-text-primary)]"
                  >
                    <option value="cloudflare">Cloudflare Global</option>
                    <option value="cachefly">CacheFly Anycast</option>
                  </select>

                  <label className="inline-flex cursor-pointer items-center gap-1.5 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <Switch
                      checked={uploadEnabled}
                      onCheckedChange={setUploadEnabled}
                      data-testid="speedtest-upload-switch"
                    />
                    <span>{isZh ? '测上行 (默认关·省流)' : 'Test Upload (Default Off)'}</span>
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
                      <span>{isZh ? '停止测速' : 'Stop'}</span>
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

                  <Button
                    size="sm"
                    variant="outline"
                    disabled={filteredNodes.length === 0}
                    onClick={() => void handleBatchEnqueue()}
                    data-testid="speedtest-batch-btn"
                  >
                    <span>
                      {checkedNodeIds.size > 0
                        ? isZh
                          ? `单飞队列测选中 (${checkedNodeIds.size})`
                          : `Queue Selected (${checkedNodeIds.size})`
                        : isZh
                          ? `队列测当前列表 (${filteredNodes.length})`
                          : `Queue All (${filteredNodes.length})`}
                    </span>
                  </Button>

                  {onJumpToRouteTrace && selectedNode && (
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() =>
                        onJumpToRouteTrace(
                          selectedNode.hostId ? 'host' : 'node',
                          selectedNode.hostId || selectedNode.id,
                        )
                      }
                      data-testid="speedtest-jump-routetrace-btn"
                    >
                      <RouteIcon className="h-3.5 w-3.5" />
                      <span>{isZh ? '查看线路轨迹' : 'Route Trace'}</span>
                    </Button>
                  )}

                  {onAskAgent && (
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={handleAskAgentAnalysis}
                      data-testid="speedtest-ask-ai-btn"
                    >
                      <BotIcon className="h-3.5 w-3.5" />
                      <span>{isZh ? 'AI 分析' : 'Ask AI'}</span>
                    </Button>
                  )}
                </div>
              </div>

              {/* 4 Metric Summary Cards (speed.skk.moe 1:1) */}
              <div className="grid grid-cols-2 gap-2.5 lg:grid-cols-4">
                <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
                  <div className="text-[11px] text-[var(--rh-text-muted)]">
                    {isZh ? '空载延迟中位数 / 抖动' : 'Idle Median RTT / Jitter'}
                  </div>
                  <div className="mono mt-1 text-[17px] font-semibold text-[var(--rh-text-primary)]">
                    {stripCjkInMono(
                      displayIdleRtt > 0
                        ? `${displayIdleRtt.toFixed(1)} ms`
                        : '--',
                    )}
                  </div>
                  <div className="mono mt-0.5 text-[10.5px] text-[var(--rh-text-muted)]">
                    {stripCjkInMono(
                      `Jitter ${displayJitter.toFixed(1)}ms | TTFB ${displayColdTtfb}/${displayWarmTtfb}ms`,
                    )}
                  </div>
                </div>

                <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
                  <div className="text-[11px] text-[var(--rh-text-muted)]">
                    {isZh ? '持续下行吞吐 (-20%/+10% 截尾)' : 'Sustained Down (-20%/+10%)'}
                  </div>
                  <div className="mono mt-1 text-[17px] font-semibold text-[var(--rh-primary)]">
                    {stripCjkInMono(
                      displayDownMbps > 0 ? `${displayDownMbps.toFixed(1)} Mbps` : '--',
                    )}
                  </div>
                  <div className="mt-0.5 text-[10.5px] text-[var(--rh-text-muted)]">
                    {mode === 'single'
                      ? isZh
                        ? 'Single 单连接 · 剔除首 1.5s 慢启动'
                        : 'Single stream · 1.5s warmup dropped'
                      : isZh
                        ? 'Multi 并发压测带宽上限'
                        : 'Multi-stream peak bandwidth'}
                  </div>
                </div>

                <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
                  <div className="text-[11px] text-[var(--rh-text-muted)]">
                    {isZh ? '下载有载延迟 (Bufferbloat)' : 'Loaded RTT (Bufferbloat)'}
                  </div>
                  <div className="mono mt-1 text-[17px] font-semibold text-[var(--rh-text-primary)]">
                    {stripCjkInMono(
                      displayLoadedRtt > 0 ? `+${displayBloat.toFixed(1)} ms` : '--',
                    )}
                  </div>
                  <div className="mt-0.5 flex items-center gap-1.5 text-[10.5px] text-[var(--rh-text-muted)]">
                    <span className="mono">
                      {stripCjkInMono(
                        displayLoadedRtt > 0 ? `Loaded ${displayLoadedRtt.toFixed(1)}ms` : '200ms HEAD',
                      )}
                    </span>
                    {displayLoadedRtt > 0 && (
                      <Badge
                        variant={displayBloat <= 45 ? 'success' : displayBloat <= 110 ? 'warning' : 'danger'}
                        className="text-[10px]"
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

                <div className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
                  <div className="text-[11px] text-[var(--rh-text-muted)]">
                    {isZh ? '持续上行 / 本次耗流' : 'Sustained Up / Data Used'}
                  </div>
                  <div className="mono mt-1 text-[17px] font-semibold text-[var(--rh-text-primary)]">
                    {displayUpMbps > 0
                      ? stripCjkInMono(`${displayUpMbps.toFixed(1)} Mbps`)
                      : isZh
                        ? '省流关闭'
                        : 'Skipped (Save Quota)'}
                  </div>
                  <div className="mono mt-0.5 text-[10.5px] text-[var(--rh-text-muted)]">
                    {stripCjkInMono(`Traffic ${formatMbBytes(displayBytesUsed)}`)}
                  </div>
                </div>
              </div>

              {/* 40-Bar PingStrip + Catmull-Rom Throughput Curve */}
              <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
                <div className="flex flex-wrap items-center justify-between gap-1 text-[11.5px]">
                  <span className="font-medium text-[var(--rh-text-primary)]">
                    {isZh
                      ? '40x 50ms 等间隔持续连接延迟柱状序列（首包建连预热已独立剥离）'
                      : '40x 50ms Clock-Paced Persistent HEAD Latency Strip (Warmup Discarded)'}
                  </span>
                  {selectedNode && (
                    <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                      {stripCjkInMono(`${selectedNode.server}:${selectedNode.port}`)}
                    </span>
                  )}
                </div>
                <PingStrip pings={displayPings} height={42} />

                <div className="mt-1 flex items-center justify-between text-[11.5px]">
                  <span className="font-medium text-[var(--rh-text-primary)]">
                    {isZh
                      ? '100ms 采样吞吐曲线（7~15s 自适应稳态早停）'
                      : '100ms Throughput Spline (7~15s Adaptive Early-Stop)'}
                  </span>
                  {displayProgress?.earlyStopped && (
                    <Badge variant="success" className="text-[10px]">
                      {isZh ? '2s 波动 < ±4% 已自适应早停省流' : 'Adaptive Early-Stopped (< ±4%)'}
                    </Badge>
                  )}
                </div>
                <CatmullRomTrendChart
                  downTrend={displayDownTrend}
                  upTrend={displayUpTrend}
                  height={138}
                />
              </div>
            </>
          )}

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
                    {isZh ? '默认 Single 单线程 + 月流量 >= 85% 自动熔断' : 'Default Single + 85% Quota Guard'}
                  </Badge>
                </div>

                <div className="grid grid-cols-1 gap-2 sm:grid-cols-4">
                  <Input
                    value={schedName}
                    onChange={(e) => setSchedName(e.target.value)}
                    placeholder={isZh ? '例如：晚高峰 21:00 单线程巡检' : 'e.g. Evening Peak 21:00 Check'}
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
                    onChange={(e) => setSchedScope(e.target.value as 'all_self_hosted' | 'selected_node')}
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
                      <div className="flex items-center gap-2">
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

          {subTab === 'logs' && (
            <div className="flex flex-col gap-3" data-testid="speedtest-logs-panel">
              {analytics && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3 text-[12px]">
                  <div className="flex flex-wrap items-center gap-4">
                    <div>
                      <span className="text-[var(--rh-text-muted)]">
                        {isZh ? '闲时均值 (08-20点): ' : 'Daytime Avg: '}
                      </span>
                      <span className="mono font-semibold text-[var(--rh-text-primary)]">
                        {stripCjkInMono(`${analytics.daytimeAvgMbps.toFixed(1)} Mbps`)}
                      </span>
                    </div>
                    <div>
                      <span className="text-[var(--rh-text-muted)]">
                        {isZh ? '晚高峰均值 (20-24点): ' : 'Evening Peak Avg: '}
                      </span>
                      <span className="mono font-semibold text-[var(--rh-primary)]">
                        {stripCjkInMono(`${analytics.eveningPeakAvgMbps.toFixed(1)} Mbps`)}
                      </span>
                    </div>
                    {analytics.eveningDropPct > 0 && (
                      <Badge
                        variant={analytics.eveningDropPct >= 30 ? 'warning' : 'success'}
                        className="text-[10.5px]"
                      >
                        {isZh
                          ? `晚高峰衰减 ${analytics.eveningDropPct.toFixed(1)}%`
                          : `Evening Drop ${analytics.eveningDropPct.toFixed(1)}%`}
                      </Badge>
                    )}
                  </div>

                  {onAskAgent && (
                    <Button
                      size="xs"
                      variant="primary"
                      onClick={handleAskAgentAnalysis}
                      data-testid="speedtest-logs-ask-ai-btn"
                    >
                      <BotIcon className="h-3.5 w-3.5" />
                      <span>
                        {isZh ? '将测速日志交给 AI 分析晚高峰表现' : 'Analyze Logs with AI'}
                      </span>
                    </Button>
                  )}
                </div>
              )}

              <div className="overflow-x-auto rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
                <table className="w-full border-collapse text-left text-[11.5px]">
                  <thead>
                    <tr className="border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[10.5px] font-medium text-[var(--rh-text-muted)]">
                      <th className="px-2.5 py-2">{isZh ? '时间 / 来源' : 'Time / Source'}</th>
                      <th className="px-2.5 py-2">{isZh ? '节点' : 'Node'}</th>
                      <th className="px-2.5 py-2">{isZh ? '模式' : 'Mode'}</th>
                      <th className="px-2.5 py-2 text-right">Idle / Jitter</th>
                      <th className="px-2.5 py-2 text-right">{isZh ? '持续下行' : 'Down'}</th>
                      <th className="px-2.5 py-2 text-right">Bufferbloat</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--rh-border-subtle)]">
                    {runs.map((r) => (
                      <tr key={r.id} className="hover:bg-[var(--rh-bg-subtle)]/50">
                        <td className="px-2.5 py-1.5">
                          <div className="flex flex-col">
                            <span className="mono text-[11px] text-[var(--rh-text-primary)]">
                              {stripCjkInMono(new Date(r.createdAt).toLocaleTimeString([], { hour12: false }))}
                            </span>
                            <span className="text-[10px] text-[var(--rh-text-muted)]">
                              {r.triggerSource}
                            </span>
                          </div>
                        </td>
                        <td className="px-2.5 py-1.5">
                          <div className="max-w-[180px] truncate font-medium text-[var(--rh-text-primary)]">
                            {r.nodeName}
                          </div>
                        </td>
                        <td className="px-2.5 py-1.5">
                          <Badge variant="neutral" className="text-[10px]">
                            {r.mode === 'multi' ? 'Multi' : 'Single'}
                          </Badge>
                        </td>
                        <td className="mono px-2.5 py-1.5 text-right text-[var(--rh-text-primary)]">
                          {stripCjkInMono(`${r.idleRttMs.toFixed(1)} / ${r.jitterMs.toFixed(1)}ms`)}
                        </td>
                        <td className="mono px-2.5 py-1.5 text-right font-semibold text-[var(--rh-primary)]">
                          {r.skippedQuota
                            ? 'QUOTA_GUARD'
                            : stripCjkInMono(`${r.sustainedDownMbps.toFixed(1)} Mbps`)}
                        </td>
                        <td className="mono px-2.5 py-1.5 text-right text-[var(--rh-text-secondary)]">
                          {stripCjkInMono(`+${r.bufferbloatDownMs.toFixed(1)} ms`)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}
        </main>
      </div>
    </section>
  );
}
