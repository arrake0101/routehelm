import {
  AlertTriangleIcon,
  ArrowDownLeftIcon,
  ArrowUpRightIcon,
  BotIcon,
  Loader2Icon,
  PlayIcon,
  RouteIcon,
  ShieldCheckIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Alert, Badge, Button, Switch } from '@/components/ui';
import { SpeedtestApi } from '@/lib/bridge/speedtest';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { isZhLocale } from '@/lib/runbook-utils';
import type {
  RouteHopDTO,
  RouteTargetDTO,
  RouteTraceProgress,
  RouteTraceRunDTO,
  RouteTraceViewMode,
} from '@/lib/speedtest-types';
import { HopTrajectoryTable } from './SpeedtestCharts';

export interface RouteTraceColumnProps {
  locale: string;
  selectedTarget: RouteTargetDTO | null;
  initialView?: RouteTraceViewMode;
  onTargetsReload?: () => void;
  onAskAgent?: (payload: { prompt: string; hostIds?: string[] }) => void;
}

export function RouteTraceColumn({
  locale,
  selectedTarget,
  initialView = 'dual',
  onTargetsReload,
  onAskAgent,
}: RouteTraceColumnProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = useCallback(
    (key: string, fallbackZh: string, fallbackEn: string): string => {
      const val = translate(locale, key);
      if (val !== key) return val;
      return isZh ? fallbackZh : fallbackEn;
    },
    [locale, isZh],
  );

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
    if (!selectedTarget) {
      setLatestRun(null);
      return;
    }
    if (!selectedTarget.canReturn && viewMode === 'return') {
      setViewMode('outbound');
    }
    void SpeedtestApi.listRouteTraceRuns(selectedTarget.targetId, '', 5)
      .then((list) => {
        setLatestRun(list[0] ?? null);
      })
      .catch(() => {});
  }, [selectedTarget, viewMode]);

  useEffect(() => {
    return SpeedtestApi.subscribeRouteTraceProgress((ev) => {
      setLiveProgress(ev);
    });
  }, []);

  const activeTraceProgress =
    liveProgress && selectedTarget && liveProgress.targetId === selectedTarget.targetId
      ? liveProgress
      : null;

  const outboundHops: RouteHopDTO[] = useMemo(() => {
    if (running && activeTraceProgress?.outboundHops?.length) {
      return activeTraceProgress.outboundHops;
    }
    return latestRun?.outboundHops ?? [];
  }, [running, activeTraceProgress, latestRun]);

  const returnHops: RouteHopDTO[] = useMemo(() => {
    if (running && activeTraceProgress?.returnHops?.length) {
      return activeTraceProgress.returnHops;
    }
    return latestRun?.returnHops ?? [];
  }, [running, activeTraceProgress, latestRun]);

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
    (running && activeTraceProgress?.directRttMs) ||
    latestRun?.directRttMs ||
    selectedTarget?.lastDirectRttMs ||
    0;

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
      onTargetsReload?.();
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
        ? `请基于目标「${selectedTarget.name}」(${selectedTarget.isBareHost ? '刚添加尚未装节点的裸机主机' : selectedTarget.targetType}) 的真实逐跳路由轨迹给出三段式线路诊断（1. 实际跑的去回程骨干网定级与晚高峰表现；2. 剥离 CoPP 假丢包后的真实瓶颈跳；3. 实操部署与去留建议）：\n- 去程 (${outboundGrade || '待定'}): ${outBrief || '未采集'}\n- 回程 (${selectedTarget.canReturn ? returnGrade || '待定' : '无 SSH 仅去程'}): ${retBrief || '无'}`
        : `请调用 route_trace_run 追踪目标「${selectedTarget.name}」(${selectedTarget.targetType}=${selectedTarget.targetId}) 的真实去回程逐跳路由轨迹，并给出三段式线路诊断（去回程实际跑的骨干网定级与晚高峰预期、真实瓶颈跳分析、部署或退换建议）。`
      : hasExistingTrace
        ? `Please analyze the real hop-by-hop route trajectory for "${selectedTarget.name}" and provide a 3-part route verdict (1. Outbound & return carrier backbone grade & evening-peak expectation; 2. True bottleneck hop after CoPP fake-loss stripping; 3. Deployment / keep-or-replace recommendation):\n- Outbound (${outboundGrade || 'N/A'}): ${outBrief || 'N/A'}\n- Return (${selectedTarget.canReturn ? returnGrade || 'N/A' : 'Outbound-only'}): ${retBrief || 'N/A'}`
        : `Please call route_trace_run for "${selectedTarget.name}" (${selectedTarget.targetType}=${selectedTarget.targetId}) and provide a 3-part route quality verdict.`;

    onAskAgent({
      prompt,
      hostIds: selectedTarget.hostId ? [selectedTarget.hostId] : [],
    });
  };

  return (
    <section
      className="flex min-w-0 flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3"
      data-testid="panel-col-routetrace"
    >
      {/* Column Header */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] pb-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <RouteIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          <h2 className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            {t(
              'core.routetrace.title',
              '真实去回程线路检测',
              'Real Outbound & Return Route Trace',
            )}
          </h2>
          <Badge variant="neutral" className="text-[10px]">
            {t(
              'core.routetrace.zeroTrafficBadge',
              '零流量损耗 (<50 KB) · 支持裸机主机与节点入口',
              'Zero-Traffic (<50 KB) · Bare Host & Node Entry Ready',
            )}
          </Badge>
        </div>

        <label className="inline-flex cursor-pointer items-center gap-1.5 text-[11px] text-[var(--rh-text-secondary)]">
          <Switch
            checked={maskHomeIp}
            onCheckedChange={setMaskHomeIp}
            data-testid="routetrace-mask-ip-switch"
          />
          <ShieldCheckIcon className="h-3.5 w-3.5 text-[var(--rh-success)]" />
          <span>{isZh ? '宽带 IP 脱敏' : 'Mask Home IP'}</span>
        </label>
      </div>

      {errorMsg && <Alert variant="danger">{errorMsg}</Alert>}

      {/* Controls Row */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div
          className="inline-flex flex-wrap rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-0.5"
          role="group"
          aria-label="Trajectory direction view"
        >
          <button
            type="button"
            onClick={() => setViewMode('dual')}
            data-testid="routetrace-view-dual"
            className={`rounded-[3px] px-2 py-1 text-[11px] font-medium ${
              viewMode === 'dual'
                ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                : 'text-[var(--rh-text-muted)]'
            }`}
          >
            {isZh ? '去回程对比' : 'Dual Trace'}
          </button>
          <button
            type="button"
            disabled={!selectedTarget?.canReturn}
            onClick={() => setViewMode('return')}
            data-testid="routetrace-view-return"
            className={`rounded-[3px] px-2 py-1 text-[11px] font-medium disabled:opacity-40 ${
              viewMode === 'return'
                ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                : 'text-[var(--rh-text-muted)]'
            }`}
          >
            {isZh ? '仅回程' : 'Return'}
          </button>
          <button
            type="button"
            onClick={() => setViewMode('outbound')}
            data-testid="routetrace-view-outbound"
            className={`rounded-[3px] px-2 py-1 text-[11px] font-medium ${
              viewMode === 'outbound'
                ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                : 'text-[var(--rh-text-muted)]'
            }`}
          >
            {isZh ? '仅去程' : 'Outbound'}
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
            <span>{isZh ? '检测线路' : 'Trace Route'}</span>
          </Button>

          {onAskAgent && selectedTarget && (
            <Button
              size="sm"
              variant="outline"
              onClick={handleDiagnoseWithAi}
              data-testid="routetrace-ask-ai-btn"
            >
              <BotIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span>{isZh ? '交给 AI 诊断线路' : 'AI Verdict'}</span>
            </Button>
          )}
        </div>
      </div>

      {/* Backbone Grade Summary Ribbon */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)] px-3 py-2 text-[11.5px]">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[var(--rh-text-muted)]">{isZh ? '去程:' : 'Out:'}</span>
          <Badge variant="primary" className="text-[10.5px]">
            {outboundGrade || (isZh ? '待检测' : 'Pending')}
          </Badge>

          <span className="ml-1.5 text-[var(--rh-text-muted)]">
            {isZh ? '回程(晚高峰关键):' : 'Return:'}
          </span>
          {selectedTarget?.canReturn ? (
            <Badge variant="success" className="text-[10.5px]">
              {returnGrade || (isZh ? '待检测' : 'Pending')}
            </Badge>
          ) : (
            <Badge variant="neutral" className="text-[10.5px]">
              {isZh ? '外部节点无 SSH (仅去程)' : 'Outbound Only'}
            </Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2 text-[10.5px] text-[var(--rh-text-muted)]">
          {selectedTarget && (
            <span className="mono">
              {stripCjkInMono(`${selectedTarget.address}:${selectedTarget.port}`)}
            </span>
          )}
          {directRtt > 0 && (
            <span className="mono">{stripCjkInMono(`TCP ${directRtt}ms`)}</span>
          )}
          {coppFakeLossCount > 0 && (
            <span>
              {isZh
                ? `已剥离 ${coppFakeLossCount} 跳 CoPP 假丢包`
                : `${coppFakeLossCount} CoPP hop(s) stripped`}
            </span>
          )}
        </div>
      </div>

      {detourAnomaly && (
        <Alert variant="warning" className="flex items-center gap-2 text-[11.5px]">
          <AlertTriangleIcon className="h-4 w-4 shrink-0" />
          <span>{detourAnomaly}</span>
        </Alert>
      )}

      {/* Outbound & Return Trajectory Tables (stacked inside half-width column, 2-col on >= 2xl) */}
      <div
        className={`grid gap-2.5 ${
          viewMode === 'dual' && selectedTarget?.canReturn
            ? 'grid-cols-1 2xl:grid-cols-2'
            : 'grid-cols-1'
        }`}
      >
        {(viewMode === 'dual' || viewMode === 'outbound' || !selectedTarget?.canReturn) && (
          <div className="flex min-w-0 flex-col gap-1.5">
            <div className="flex items-center justify-between text-[11.5px] font-medium text-[var(--rh-text-primary)]">
              <span className="inline-flex items-center gap-1">
                <ArrowUpRightIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span>
                  {isZh
                    ? '去程跳点轨迹（本机直连 -> 目标入口）'
                    : 'Outbound Trajectory (Local NIC -> Target)'}
                </span>
              </span>
              <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                {stripCjkInMono(`${outboundHops.length} HOPS`)}
              </span>
            </div>
            <HopTrajectoryTable
              hops={outboundHops}
              maskHomeIp={maskHomeIp}
              isZh={isZh}
              emptyText={
                isZh
                  ? '点击上方「检测线路」采集真实去程逐跳路由与运营商骨干网跳点'
                  : 'Click "Trace Route" to capture real outbound carrier hops'
              }
            />
          </div>
        )}

        {(viewMode === 'dual' || viewMode === 'return') && selectedTarget?.canReturn && (
          <div className="flex min-w-0 flex-col gap-1.5">
            <div className="flex items-center justify-between text-[11.5px] font-medium text-[var(--rh-text-primary)]">
              <span className="inline-flex items-center gap-1">
                <ArrowDownLeftIcon className="h-3.5 w-3.5 text-[var(--rh-success)]" />
                <span>
                  {isZh
                    ? '回程跳点轨迹（远端只读 SSH -> 本机宽带出口）'
                    : 'Return Trajectory (Read-Only SSH -> Home Broadband)'}
                </span>
              </span>
              <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                {stripCjkInMono(`${returnHops.length} HOPS`)}
              </span>
            </div>
            <HopTrajectoryTable
              hops={returnHops}
              maskHomeIp={maskHomeIp}
              isZh={isZh}
              emptyText={
                isZh
                  ? '点击「检测线路」通过免安装只读 SSH 采集远端真实回程跳点'
                  : 'Click "Trace Route" to run zero-install read-only SSH return trace'
              }
            />
          </div>
        )}
      </div>
    </section>
  );
}
