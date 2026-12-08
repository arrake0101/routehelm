import {
  ArrowUpRightIcon,
  GaugeIcon,
  Loader2Icon,
  RouteIcon,
  SquareIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useMemo, useState } from 'react';
import { Badge, Button } from '@/components/ui';
import type { UIMessagePart } from '@/lib/agent-types';
import {
  SpeedtestApi,
  type RouteHopDTO,
  type RouteTraceProgress,
  type SpeedtestV2Progress,
} from '@/lib/bridge';
import { stripCjkInMono } from '@/lib/i18n';
import { isZhLocale } from '@/lib/runbook-utils';
import {
  BackboneBadge,
  CatmullRomTrendChart,
  PingStrip,
} from '@/features/speedtest/SpeedtestCharts';

export function isChatSpeedtestPart(call: UIMessagePart): boolean {
  return call.toolName === 'speedtest_run';
}

export function isChatRouteTracePart(call: UIMessagePart): boolean {
  return call.toolName === 'route_trace_run';
}

export interface ChatSpeedtestCardProps {
  callPart: UIMessagePart;
  resultPart?: UIMessagePart;
  locale: string;
  onOpenSpeedtest?: (nodeId?: string) => void;
  onOpenRouteTrace?: (targetId?: string) => void;
}

export const ChatSpeedtestCard = memo(function ChatSpeedtestCard({
  callPart,
  resultPart,
  locale,
  onOpenSpeedtest,
  onOpenRouteTrace,
}: ChatSpeedtestCardProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const toolCallId = callPart.toolCallId || '';
  const [liveProgress, setLiveProgress] = useState<SpeedtestV2Progress | null>(null);

  useEffect(() => {
    if (!toolCallId || resultPart) return undefined;
    return SpeedtestApi.subscribeSpeedtestProgress((ev) => {
      if (ev.toolCallId === toolCallId) {
        setLiveProgress(ev);
      }
    });
  }, [toolCallId, resultPart]);

  const parsedResult = useMemo(() => {
    if (!resultPart?.result || typeof resultPart.result !== 'object') return null;
    return resultPart.result as Record<string, unknown>;
  }, [resultPart]);

  const nodeId = String(
    parsedResult?.nodeId || liveProgress?.nodeId || callPart.args?.nodeId || '',
  );
  const nodeName = String(
    parsedResult?.nodeName ||
      liveProgress?.nodeName ||
      callPart.args?.nodeId ||
      callPart.args?.hostId ||
      (isZh ? '目标节点' : 'Target Node'),
  );
  const mode = String(
    parsedResult?.mode || liveProgress?.mode || callPart.args?.mode || 'single',
  ).toLowerCase();
  const phase = resultPart
    ? resultPart.status === 'error'
      ? 'error'
      : 'done'
    : liveProgress?.phase || 'starting';
  const isRunning = !resultPart && phase !== 'done' && phase !== 'error' && phase !== 'cancelled';

  const idleRtt = Number(parsedResult?.idleRttMs ?? liveProgress?.idleRttMs ?? 0);
  const jitter = Number(parsedResult?.jitterMs ?? liveProgress?.jitterMs ?? 0);
  const downMbps = Number(parsedResult?.sustainedDownMbps ?? liveProgress?.sustainedDownMbps ?? 0);
  const loadedRtt = Number(parsedResult?.loadedDownRttMs ?? liveProgress?.loadedDownRttMs ?? 0);
  const bloatDelta =
    Number(parsedResult?.bufferbloatDownMs ?? 0) ||
    (loadedRtt > 0 && idleRtt > 0 ? Math.max(0, loadedRtt - idleRtt) : 0);
  const pings = (
    Array.isArray(parsedResult?.pings)
      ? (parsedResult?.pings as number[])
      : liveProgress?.pings || []
  );
  const downTrend = (
    Array.isArray(parsedResult?.downTrend)
      ? (parsedResult?.downTrend as number[])
      : liveProgress?.downTrend || []
  );
  const upTrend = (
    Array.isArray(parsedResult?.upTrend)
      ? (parsedResult?.upTrend as number[])
      : liveProgress?.upTrend || []
  );
  const errMsg = String(parsedResult?.error || liveProgress?.error || '');

  return (
    <div
      className="my-1.5 flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-3"
      data-testid="chat-speedtest-card"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5">
          <GaugeIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          <span className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
            {nodeName}
          </span>
          <Badge variant="primary" className="text-[10px]">
            {mode === 'multi'
              ? isZh
                ? 'Multi 多线程'
                : 'Multi'
              : isZh
                ? 'Single 单线程'
                : 'Single'}
          </Badge>
        </div>

        <div className="flex items-center gap-1.5">
          {isRunning ? (
            <>
              <span className="inline-flex items-center gap-1 text-[11px] text-[var(--rh-primary)]">
                <Loader2Icon className="h-3 w-3 animate-spin" />
                <span className="mono">{stripCjkInMono(phase.toUpperCase())}</span>
              </span>
              <Button
                size="xs"
                variant="outline"
                onClick={() => void SpeedtestApi.cancelSpeedtest(liveProgress?.jobId || nodeId)}
                data-testid="chat-speedtest-stop-btn"
              >
                <SquareIcon className="h-2.5 w-2.5" />
                <span>{isZh ? '停止' : 'Stop'}</span>
              </Button>
            </>
          ) : (
            <Badge variant={phase === 'error' ? 'danger' : 'success'} className="text-[10px]">
              {phase === 'error' ? (isZh ? '测速异常' : 'Failed') : isZh ? '已完成' : 'Done'}
            </Badge>
          )}
          {onOpenSpeedtest && (
            <Button
              size="xs"
              variant="ghost"
              onClick={() => onOpenSpeedtest(nodeId)}
              data-testid="chat-open-speedtest-btn"
            >
              <span>{isZh ? '测速台' : 'Bench'}</span>
              <ArrowUpRightIcon className="h-3 w-3" />
            </Button>
          )}
          {onOpenRouteTrace && nodeId && (
            <Button
              size="xs"
              variant="ghost"
              onClick={() => onOpenRouteTrace(nodeId)}
              data-testid="chat-open-routetrace-from-speed-btn"
            >
              <span>{isZh ? '看轨迹' : 'Route'}</span>
            </Button>
          )}
        </div>
      </div>

      <div className="grid grid-cols-3 gap-2 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11px]">
        <div>
          <div className="text-[10px] text-[var(--rh-text-muted)]">Idle / Jitter</div>
          <div className="mono font-semibold text-[var(--rh-text-primary)]">
            {stripCjkInMono(
              idleRtt > 0 ? `${idleRtt.toFixed(1)} / ${jitter.toFixed(1)} ms` : '--',
            )}
          </div>
        </div>
        <div>
          <div className="text-[10px] text-[var(--rh-text-muted)]">
            {isZh ? '持续下行' : 'Sustained Down'}
          </div>
          <div className="mono font-semibold text-[var(--rh-primary)]">
            {stripCjkInMono(downMbps > 0 ? `${downMbps.toFixed(1)} Mbps` : '--')}
          </div>
        </div>
        <div>
          <div className="text-[10px] text-[var(--rh-text-muted)]">Bufferbloat</div>
          <div className="mono font-semibold text-[var(--rh-text-primary)]">
            {stripCjkInMono(loadedRtt > 0 ? `+${bloatDelta.toFixed(1)} ms` : '--')}
          </div>
        </div>
      </div>

      {pings.length > 0 && <PingStrip pings={pings} height={26} compact />}
      {downTrend.length > 1 && (
        <CatmullRomTrendChart
          downTrend={downTrend}
          upTrend={upTrend}
          sustainedDownMbps={downMbps}
          height={76}
          showWarmupMarker={false}
        />
      )}
      {errMsg && (
        <div className="text-[11px] text-[var(--rh-warning)]">{errMsg}</div>
      )}
    </div>
  );
});

export interface ChatRouteTraceCardProps {
  callPart: UIMessagePart;
  resultPart?: UIMessagePart;
  locale: string;
  onOpenRouteTrace?: (targetId?: string) => void;
}

export const ChatRouteTraceCard = memo(function ChatRouteTraceCard({
  callPart,
  resultPart,
  locale,
  onOpenRouteTrace,
}: ChatRouteTraceCardProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const toolCallId = callPart.toolCallId || '';
  const [liveProgress, setLiveProgress] = useState<RouteTraceProgress | null>(null);

  useEffect(() => {
    if (!toolCallId || resultPart) return undefined;
    return SpeedtestApi.subscribeRouteTraceProgress((ev) => {
      if (ev.toolCallId === toolCallId) {
        setLiveProgress(ev);
      }
    });
  }, [toolCallId, resultPart]);

  const traceObj = useMemo(() => {
    if (!resultPart?.result || typeof resultPart.result !== 'object') return null;
    const raw = resultPart.result as Record<string, unknown>;
    if (raw.trace && typeof raw.trace === 'object') {
      return raw.trace as Record<string, unknown>;
    }
    return raw;
  }, [resultPart]);

  const targetId = String(
    traceObj?.targetId ||
      liveProgress?.targetId ||
      callPart.args?.hostId ||
      callPart.args?.nodeId ||
      callPart.args?.targetId ||
      '',
  );
  const targetName = String(
    traceObj?.targetName ||
      liveProgress?.targetName ||
      targetId ||
      (isZh ? '目标线路' : 'Route Target'),
  );
  const outGrade = String(traceObj?.outboundGrade || liveProgress?.outboundGrade || '');
  const retGrade = String(traceObj?.returnGrade || liveProgress?.returnGrade || '');
  const canReturn = Boolean(traceObj?.canReturn ?? liveProgress?.canReturn);
  const outHops = (
    Array.isArray(traceObj?.outboundHops)
      ? (traceObj?.outboundHops as RouteHopDTO[])
      : liveProgress?.outboundHops || []
  );
  const retHops = (
    Array.isArray(traceObj?.returnHops)
      ? (traceObj?.returnHops as RouteHopDTO[])
      : liveProgress?.returnHops || []
  );
  const isRunning = !resultPart && liveProgress?.phase !== 'done';
  const coppCount = [...outHops, ...retHops].filter((h) => h.icmpRateLimited).length;

  return (
    <div
      className="my-1.5 flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-3"
      data-testid="chat-routetrace-card"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5">
          <RouteIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          <span className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
            {targetName}
          </span>
          {isRunning && <Loader2Icon className="h-3 w-3 animate-spin text-[var(--rh-primary)]" />}
        </div>
        {onOpenRouteTrace && (
          <Button
            size="xs"
            variant="ghost"
            onClick={() => onOpenRouteTrace(targetId)}
            data-testid="chat-open-routetrace-btn"
          >
            <span>{isZh ? '线路轨迹面板' : 'Route Panel'}</span>
            <ArrowUpRightIcon className="h-3 w-3" />
          </Button>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
        {outGrade && (
          <Badge variant="primary" className="text-[10.5px]">
            {isZh ? `去程: ${outGrade}` : `Out: ${outGrade}`}
          </Badge>
        )}
        {canReturn && retGrade && retGrade !== 'NO_SSH' ? (
          <Badge variant="success" className="text-[10.5px]">
            {isZh ? `回程: ${retGrade}` : `Ret: ${retGrade}`}
          </Badge>
        ) : (
          <Badge variant="neutral" className="text-[10.5px]">
            {isZh ? '仅去程 (无 SSH)' : 'Outbound Only'}
          </Badge>
        )}
        {coppCount > 0 && (
          <span className="text-[10.5px] text-[var(--rh-text-muted)]">
            {isZh ? `已剥离 ${coppCount} 跳 CoPP 假丢包` : `${coppCount} CoPP hop(s) de-noised`}
          </span>
        )}
      </div>

      {outHops.length > 0 && (
        <div className="flex flex-wrap items-center gap-1 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2 py-1.5 text-[10.5px]">
          {outHops.slice(0, 6).map((h) => (
            <span key={`ch-hop-${h.hop}`} className="inline-flex items-center gap-1">
              <span className="mono text-[var(--rh-text-muted)]">
                {stripCjkInMono(`#${h.hop}`)}
              </span>
              <BackboneBadge hop={h} />
            </span>
          ))}
        </div>
      )}
    </div>
  );
});
