import {
  AlertTriangleIcon,
  BotIcon,
  GaugeIcon,
  Loader2Icon,
  PlayIcon,
  RefreshCwIcon,
  RouteIcon,
  ShieldCheckIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, Badge, Button, Switch } from '@/components/ui';
import {
  SpeedtestApi,
  type RouteTargetDTO,
  type RouteTraceProgress,
  type RouteTraceRunDTO,
  type RouteTraceViewMode,
} from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { isZhLocale } from '@/lib/runbook-utils';
import { HopTrajectoryTable } from './SpeedtestCharts';

export interface RouteTraceWorkbenchProps {
  locale: string;
  initialView?: RouteTraceViewMode;
  initialTargetId?: string;
  onJumpToSpeedtest?: (nodeId: string) => void;
  onAskAgent?: (payload: { prompt: string; hostIds?: string[] }) => void;
}

export function RouteTraceWorkbench({
  locale,
  initialView = 'dual',
  initialTargetId = '',
  onJumpToSpeedtest,
  onAskAgent,
}: RouteTraceWorkbenchProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = useCallback(
    (key: string, fallbackZh: string, fallbackEn: string): string => {
      const val = translate(locale, key);
      if (val !== key) return val;
      return isZh ? fallbackZh : fallbackEn;
    },
    [locale, isZh],
  );

  const [targets, setTargets] = useState<RouteTargetDTO[]>([]);
  const [catFilter, setCatFilter] = useState<'all' | 'hosts' | 'external'>('all');
  const [selectedTargetId, setSelectedTargetId] = useState<string>(initialTargetId);
  const [viewMode, setViewMode] = useState<RouteTraceViewMode>(initialView);
  const [maskHomeIp, setMaskHomeIp] = useState<boolean>(true);
  const [running, setRunning] = useState<boolean>(false);
  const [liveProgress, setLiveProgress] = useState<RouteTraceProgress | null>(null);
  const [latestRun, setLatestRun] = useState<RouteTraceRunDTO | null>(null);
  const [errorMsg, setErrorMsg] = useState<string>('');

  useEffect(() => {
    setViewMode(initialView);
  }, [initialView]);

  useEffect(() => {
    if (initialTargetId) {
      setSelectedTargetId(initialTargetId);
    }
  }, [initialTargetId]);

  const loadTargets = useCallback(async () => {
    try {
      const list = await SpeedtestApi.listRouteTargets();
      setTargets(list);
      setSelectedTargetId((prev) => {
        if (prev && list.some((x) => x.targetId === prev)) return prev;
        return list[0]?.targetId || '';
      });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    void loadTargets();
  }, [loadTargets]);

  useEffect(() => {
    return SpeedtestApi.subscribeRouteTraceProgress((ev) => {
      setLiveProgress(ev);
    });
  }, []);

  const filteredTargets = useMemo(() => {
    return targets.filter((item) => {
      if (catFilter === 'hosts') return item.targetType === 'host';
      if (catFilter === 'external') return item.targetType === 'node';
      return true;
    });
  }, [targets, catFilter]);

  const selectedTarget = useMemo(
    () =>
      targets.find((item) => item.targetId === selectedTargetId) ||
      filteredTargets[0] ||
      null,
    [targets, filteredTargets, selectedTargetId],
  );

  useEffect(() => {
    if (!selectedTarget) return;
    void SpeedtestApi.listRouteTraceRuns(selectedTarget.targetId, '', 1)
      .then((list) => setLatestRun(list[0] || null))
      .catch(() => {});
  }, [selectedTarget]);

  const activeTraceProgress =
    liveProgress && selectedTarget && liveProgress.targetId === selectedTarget.targetId
      ? liveProgress
      : null;

  const outboundHops =
    running && activeTraceProgress?.outboundHops?.length
      ? activeTraceProgress.outboundHops
      : latestRun?.outboundHops || [];
  const returnHops =
    running && activeTraceProgress?.returnHops?.length
      ? activeTraceProgress.returnHops
      : latestRun?.returnHops || [];

  const outboundGrade =
    (running && activeTraceProgress?.outboundGrade) ||
    latestRun?.outboundGrade ||
    selectedTarget?.lastOutboundGrade ||
    '';
  const returnGrade =
    (running && activeTraceProgress?.returnGrade) ||
    latestRun?.returnGrade ||
    selectedTarget?.lastReturnGrade ||
    '';
  const directRtt =
    latestRun?.directRttMs && latestRun.directRttMs > 0
      ? latestRun.directRttMs
      : selectedTarget?.lastDirectRttMs || -1;
  const detourAnomaly =
    (running && activeTraceProgress?.detourAnomaly) || latestRun?.detourAnomaly || '';

  const coppFakeLossCount = useMemo(
    () => [...outboundHops, ...returnHops].filter((h) => h.icmpRateLimited).length,
    [outboundHops, returnHops],
  );

  const handleRunTrace = async () => {
    if (!selectedTarget || running) return;
    setRunning(true);
    setErrorMsg('');
    try {
      const res = await SpeedtestApi.runRouteTrace({
        targetType: selectedTarget.targetType,
        targetId: selectedTarget.targetId,
        outboundOnly: viewMode === 'outbound' || !selectedTarget.canReturn,
        returnOnly: viewMode === 'return' && selectedTarget.canReturn,
      });
      setLatestRun(res);
      void loadTargets();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setRunning(false);
    }
  };

  const handleDiagnoseWithAi = () => {
    if (!onAskAgent || !selectedTarget) return;
    const outBrief = outboundHops
      .map(
        (h) =>
          `#${h.hop} ${h.maskedIp || h.ip} [${h.backboneLabel}${h.asn ? ` ${h.asn}` : ''}] ${h.rttMs >= 0 ? `${h.rttMs}ms` : '*'}${h.icmpRateLimited ? ' (CoPP-limit)' : h.realBottleneck ? ` (LOSS ${h.lossPct}%)` : ''}`,
      )
      .join(' -> ');
    const retBrief = returnHops
      .map(
        (h) =>
          `#${h.hop} ${h.maskedIp || h.ip} [${h.backboneLabel}${h.asn ? ` ${h.asn}` : ''}] ${h.rttMs >= 0 ? `${h.rttMs}ms` : '*'}${h.icmpRateLimited ? ' (CoPP-limit)' : h.realBottleneck ? ` (LOSS ${h.lossPct}%)` : ''}`,
      )
      .join(' -> ');

    const hasExistingTrace = outboundHops.length > 0 || returnHops.length > 0;
    const prompt = isZh
      ? hasExistingTrace
        ? `请基于目标「${selectedTarget.name}」(${selectedTarget.isBareHost ? '刚添加尚未装节点的裸 VPS' : selectedTarget.targetType}) 的真实逐跳路由轨迹给出三段式线路诊断（1. 实际跑的去回程骨干网定级；2. 剥离 CoPP 假丢包后的真实瓶颈跳；3. 实操部署与去留建议）：\n- 去程 (${outboundGrade || '待定'}): ${outBrief || '未采集'}\n- 回程 (${selectedTarget.canReturn ? returnGrade || '待定' : '无 SSH 仅去程'}): ${retBrief || '无'}`
        : `请调用 route_trace_run 追踪目标「${selectedTarget.name}」(${selectedTarget.targetType}=${selectedTarget.targetId}) 的真实去回程逐跳路由轨迹，并给出三段式线路验真结论（去回程实际跑的骨干网定级、真实瓶颈跳分析、部署或退换建议）。`
      : hasExistingTrace
        ? `Please analyze the real hop-by-hop route trajectory for "${selectedTarget.name}" and provide a 3-part route verdict (1. Outbound & return carrier backbone grade; 2. True bottleneck hop after CoPP fake-loss stripping; 3. Deployment / keep-or-replace recommendation):\n- Outbound (${outboundGrade || 'N/A'}): ${outBrief || 'N/A'}\n- Return (${selectedTarget.canReturn ? returnGrade || 'N/A' : 'Outbound-only'}): ${retBrief || 'N/A'}`
        : `Please call route_trace_run for "${selectedTarget.name}" (${selectedTarget.targetType}=${selectedTarget.targetId}) and provide a 3-part route quality verdict.`;

    onAskAgent({
      prompt,
      hostIds: selectedTarget.hostId ? [selectedTarget.hostId] : [],
    });
  };

  return (
    <section
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="routetrace-workbench"
    >
      {/* Top Header */}
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-4 py-2.5">
        <div className="flex min-w-0 items-center gap-2">
          <RouteIcon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" />
          <h1 className="truncate text-[13.5px] font-semibold text-[var(--rh-text-primary)]">
            {t('core.routetrace.title', '线路轨迹与去回程验真', 'Route Trajectory & Backbone Verdict')}
          </h1>
          <Badge variant="neutral">
            {t(
              'core.routetrace.zeroTrafficBadge',
              '支持裸机无节点直测回程 · < 50 KB 零流量负担',
              'Supports Bare VPS Return Trace · < 50 KB',
            )}
          </Badge>
        </div>

        <div className="flex items-center gap-1.5">
          <label className="inline-flex cursor-pointer items-center gap-1.5 text-[11.5px] text-[var(--rh-text-secondary)]">
            <Switch
              checked={maskHomeIp}
              onCheckedChange={setMaskHomeIp}
              data-testid="routetrace-mask-ip-switch"
            />
            <ShieldCheckIcon className="h-3.5 w-3.5 text-[var(--rh-success)]" />
            <span>{isZh ? '家庭宽带 IP 末段脱敏' : 'Mask Home IP'}</span>
          </label>
          <Button
            size="xs"
            variant="ghost"
            onClick={() => void loadTargets()}
            aria-label={isZh ? '刷新线路目标' : 'Refresh targets'}
          >
            <RefreshCwIcon className="h-3 w-3" />
          </Button>
        </div>
      </header>

      {errorMsg && (
        <div className="px-4 pt-2">
          <Alert variant="danger">{errorMsg}</Alert>
        </div>
      )}

      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto md:flex-row md:overflow-hidden">
        {/* Left Target List (Hosts incl. Bare VPS + External Node Entries) */}
        <aside className="flex w-full shrink-0 flex-col border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] md:w-[276px] md:border-b-0 md:border-r">
          <div className="flex flex-wrap gap-1 border-b border-[var(--rh-border-subtle)] p-2.5">
            {(
              [
                ['all', isZh ? '全部目标' : 'All'],
                ['hosts', isZh ? '自建 VPS (含裸机)' : 'VPS (Incl. Bare)'],
                ['external', isZh ? '外部入口节点' : 'External Entries'],
              ] as const
            ).map(([key, label]) => (
              <button
                key={key}
                type="button"
                onClick={() => setCatFilter(key)}
                data-testid={`routetrace-filter-${key}`}
                className={`rounded-[var(--rh-radius-sm)] px-2 py-0.5 text-[11px] font-medium transition-colors ${
                  catFilter === key
                    ? 'bg-[var(--rh-primary)] text-white'
                    : 'bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          <div className="flex-1 divide-y divide-[var(--rh-border-subtle)] overflow-y-auto">
            {filteredTargets.map((item) => {
              const active = selectedTarget?.targetId === item.targetId;
              return (
                <button
                  key={`${item.targetType}-${item.targetId}`}
                  type="button"
                  onClick={() => setSelectedTargetId(item.targetId)}
                  data-testid={`routetrace-target-${item.targetId}`}
                  className={`flex w-full flex-col gap-1 px-3 py-2.5 text-left text-[11.5px] transition-colors ${
                    active ? 'bg-[var(--rh-bg-subtle)]' : 'hover:bg-[var(--rh-bg-subtle)]/50'
                  }`}
                >
                  <div className="flex items-center justify-between gap-1.5">
                    <span className="truncate font-medium text-[var(--rh-text-primary)]">
                      {item.name}
                    </span>
                    {item.isBareHost ? (
                      <Badge variant="warning" className="shrink-0 text-[10px]">
                        {isZh ? '裸机未装节点' : 'Bare VPS'}
                      </Badge>
                    ) : item.canReturn ? (
                      <Badge variant="success" className="shrink-0 text-[10px]">
                        {isZh ? '去回程双向' : 'Dual SSH'}
                      </Badge>
                    ) : (
                      <Badge variant="neutral" className="shrink-0 text-[10px]">
                        {isZh ? '仅去程' : 'Out-Only'}
                      </Badge>
                    )}
                  </div>
                  <div className="flex items-center justify-between gap-1 text-[10.5px] text-[var(--rh-text-muted)]">
                    <span className="mono truncate">
                      {stripCjkInMono(`${item.address}:${item.port}`)}
                    </span>
                    {item.lastDirectRttMs > 0 && (
                      <span className="mono shrink-0">
                        {stripCjkInMono(`${item.lastDirectRttMs}ms`)}
                      </span>
                    )}
                  </div>
                </button>
              );
            })}
          </div>
        </aside>

        {/* Main Dual / Return / Outbound Trajectory Workspace */}
        <main className="flex min-w-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
          {/* Action & View Bar */}
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
            <div
              className="inline-flex flex-wrap rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-0.5"
              role="group"
              aria-label="Trajectory direction view"
            >
              <button
                type="button"
                onClick={() => setViewMode('dual')}
                data-testid="routetrace-view-dual"
                className={`rounded-[3px] px-2.5 py-1 text-[11.5px] font-medium ${
                  viewMode === 'dual'
                    ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                    : 'text-[var(--rh-text-muted)]'
                }`}
              >
                {isZh ? '去回程并排对比' : 'Side-by-Side Dual'}
              </button>
              <button
                type="button"
                disabled={!selectedTarget?.canReturn}
                onClick={() => setViewMode('return')}
                data-testid="routetrace-view-return"
                className={`rounded-[3px] px-2.5 py-1 text-[11.5px] font-medium disabled:opacity-40 ${
                  viewMode === 'return'
                    ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                    : 'text-[var(--rh-text-muted)]'
                }`}
              >
                {isZh ? '仅回程 (VPS -> 本机)' : 'Return Only'}
              </button>
              <button
                type="button"
                onClick={() => setViewMode('outbound')}
                data-testid="routetrace-view-outbound"
                className={`rounded-[3px] px-2.5 py-1 text-[11.5px] font-medium ${
                  viewMode === 'outbound'
                    ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                    : 'text-[var(--rh-text-muted)]'
                }`}
              >
                {isZh ? '仅去程 (本机 -> 目标)' : 'Outbound Only'}
              </button>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              <Button
                size="sm"
                variant="primary"
                disabled={!selectedTarget || running}
                onClick={() => void handleRunTrace()}
                data-testid="routetrace-start-btn"
              >
                {running ? (
                  <Loader2Icon className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <PlayIcon className="h-3.5 w-3.5" />
                )}
                <span>{isZh ? '追踪真实路由' : 'Trace Route'}</span>
              </Button>

              {onAskAgent && selectedTarget && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={handleDiagnoseWithAi}
                  data-testid="routetrace-ask-ai-btn"
                >
                  <BotIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                  <span>{isZh ? '将真实轨迹交给 AI 诊断线路' : 'AI Route Verdict'}</span>
                </Button>
              )}

              {onJumpToSpeedtest && selectedTarget?.nodeId && (
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => onJumpToSpeedtest(selectedTarget.nodeId!)}
                  data-testid="routetrace-jump-speedtest-btn"
                >
                  <GaugeIcon className="h-3.5 w-3.5" />
                  <span>{isZh ? '去测该节点吞吐' : 'Speedtest Node'}</span>
                </Button>
              )}
            </div>
          </div>

          {/* Backbone Grade Summary Ribbon */}
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3.5 py-2.5 text-[12px]">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[var(--rh-text-muted)]">{isZh ? '去程实际跑:' : 'Outbound:'}</span>
              <Badge variant="primary">{outboundGrade || (isZh ? '待追踪' : 'Pending')}</Badge>

              <span className="ml-2 text-[var(--rh-text-muted)]">
                {isZh ? '回程实际跑 (决定晚高峰):' : 'Return (Evening Peak Key):'}
              </span>
              {selectedTarget?.canReturn ? (
                <Badge variant="success">{returnGrade || (isZh ? '待追踪' : 'Pending')}</Badge>
              ) : (
                <Badge variant="neutral">
                  {isZh ? '外部节点无 SSH (仅去程)' : 'No SSH (Outbound Only)'}
                </Badge>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2 text-[11px] text-[var(--rh-text-muted)]">
              {directRtt > 0 && (
                <span className="mono">{stripCjkInMono(`Direct TCP ${directRtt}ms`)}</span>
              )}
              {coppFakeLossCount > 0 && (
                <span>
                  {isZh
                    ? `已自动识别 ${coppFakeLossCount} 跳路由器 CoPP ICMP 限速假丢包`
                    : `${coppFakeLossCount} router CoPP rate-limited hop(s) identified`}
                </span>
              )}
            </div>
          </div>

          {detourAnomaly && (
            <Alert variant="warning" className="flex items-center gap-2 text-[12px]">
              <AlertTriangleIcon className="h-4 w-4 shrink-0" />
              <span>{detourAnomaly}</span>
            </Alert>
          )}

          {/* Trajectory Tables */}
          <div
            className={
              viewMode === 'dual'
                ? 'grid grid-cols-1 gap-3 xl:grid-cols-2'
                : 'flex flex-col gap-3'
            }
          >
            {viewMode !== 'return' && (
              <div className="flex min-w-0 flex-col gap-1.5">
                <div className="flex items-center justify-between px-0.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                  <span>
                    {isZh
                      ? '去程轨迹（本机物理网卡直连 -> 目标入口）'
                      : 'Outbound Trajectory (Local Physical NIC -> Target)'}
                  </span>
                  <span className="mono text-[11px] font-normal text-[var(--rh-text-muted)]">
                    {stripCjkInMono(`${outboundHops.length} HOPS`)}
                  </span>
                </div>
                <HopTrajectoryTable
                  hops={outboundHops}
                  maskHomeIp={maskHomeIp}
                  isZh={isZh}
                  emptyText={
                    isZh
                      ? '点击上方「追踪真实路由」采集本机物理网卡去程逐跳轨迹'
                      : 'Click "Trace Route" to capture local physical-NIC outbound hops'
                  }
                />
              </div>
            )}

            {viewMode !== 'outbound' && (
              <div className="flex min-w-0 flex-col gap-1.5">
                <div className="flex items-center justify-between px-0.5 text-[12px] font-semibold text-[var(--rh-text-primary)]">
                  <span>
                    {isZh
                      ? '回程轨迹（远端 VPS 只读 SSH -> 本机真实宽带出口）'
                      : 'Return Trajectory (Remote VPS Read-Only SSH -> Local Broadband)'}
                  </span>
                  <span className="mono text-[11px] font-normal text-[var(--rh-text-muted)]">
                    {stripCjkInMono(
                      selectedTarget?.canReturn ? `${returnHops.length} HOPS` : 'NO_SSH',
                    )}
                  </span>
                </div>
                <HopTrajectoryTable
                  hops={returnHops}
                  maskHomeIp={maskHomeIp}
                  isZh={isZh}
                  emptyText={
                    selectedTarget?.canReturn
                      ? isZh
                        ? '点击「追踪真实路由」，通过只读免装软件 SSH 采集 VPS 回程骨干网轨迹（裸机同样支持）'
                        : 'Click "Trace Route" to run zero-install read-only SSH return trace'
                      : isZh
                        ? '当前目标为无 SSH 凭据的外部订阅/跳板节点，仅支持采集本机去程轨迹'
                        : 'External node has no SSH credentials; outbound trajectory only'
                  }
                />
              </div>
            )}
          </div>
        </main>
      </div>
    </section>
  );
}
