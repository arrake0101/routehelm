import {
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronUpIcon,
  CopyIcon,
  EyeIcon,
  PlayIcon,
  TerminalIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  Badge,
  Button,
  Card,
  CardContent,
  Progress,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  cn,
} from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import { formatBps, formatUptimeShort } from '@/lib/probe-types';
import { AnimatedMetric } from './AnimatedMetric';
import { RadialMetricGauge, type ResolvedMonitorSkin } from './monitorSkins';
import {
  buildSvgAreaPath,
  buildSvgLinePath,
  formatAsciiBar,
  formatBytesCompact,
  formatDiskCompact,
  formatHardwareSpec,
  formatMemCompact,
  formatShortTime,
  getCpuNetSparklinePoints,
  getNetSparklinePoints,
  getRttSparklinePoints,
  getRttTone,
  getSvgLastPoint,
  type MonitorItem,
  type MonitorSortDir,
  type MonitorSortId,
  type MonitorSparklineMode,
} from './monitorUtils';

function rttToneClass(ms: number): string {
  const tone = getRttTone(ms);
  if (tone === 'success') return 'text-[var(--rh-success)]';
  if (tone === 'warning') return 'text-[var(--rh-warning)]';
  if (tone === 'danger') return 'font-semibold text-[var(--rh-danger)]';
  return 'text-[var(--rh-text-muted)]';
}

function usageVariant(pct: number, warnAt: number, dangerAt: number): 'default' | 'warning' | 'danger' {
  if (pct >= dangerAt) return 'danger';
  if (pct >= warnAt) return 'warning';
  return 'default';
}

function barFillClass(variant: 'default' | 'warning' | 'danger'): string {
  if (variant === 'danger') return 'bg-[var(--rh-danger)]';
  if (variant === 'warning') return 'bg-[var(--rh-warning)]';
  return 'bg-[var(--rh-mon-accent)]';
}

function statusBorderStripeClass(item: MonitorItem): string {
  if (!item.online) return 'border-l-[var(--rh-danger)]';
  if (item.hasWarning) return 'border-l-[var(--rh-warning)]';
  return 'border-l-[var(--rh-success)]';
}

function MicroProgressBar({
  value,
  variant = 'default',
  className,
}: {
  value: number;
  variant?: 'default' | 'warning' | 'danger';
  className?: string;
}): React.ReactElement {
  const pct = Math.max(0, Math.min(100, Number.isFinite(value) ? value : 0));
  return (
    <div
      className={cn(
        'h-1.5 w-full overflow-hidden rounded-full bg-[var(--rh-bg-muted)]',
        className,
      )}
      aria-hidden="true"
    >
      <div
        className={cn('rh-bar-fill h-full rounded-full', barFillClass(variant))}
        style={{ width: `${pct}%` }}
      />
    </div>
  );
}

export const InlineLiveSparkline = memo(function InlineLiveSparkline({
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
      ? 'var(--rh-mon-ct)'
      : hasCu
        ? 'var(--rh-mon-cu)'
        : 'var(--rh-mon-cm)';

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
            <stop offset="0%" stopColor="var(--rh-mon-ct)" stopOpacity="0.22" />
            <stop offset="100%" stopColor="var(--rh-mon-ct)" stopOpacity="0.01" />
          </linearGradient>
        </defs>
        {ctArea && <path d={ctArea} fill={`url(#${gradId})`} />}
        {ctPath && (
          <path
            d={ctPath}
            fill="none"
            stroke="var(--rh-mon-ct)"
            strokeWidth="1.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        )}
        {cuPath && (
          <path
            d={cuPath}
            fill="none"
            stroke="var(--rh-mon-cu)"
            strokeWidth="1.3"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        )}
        {cmPath && (
          <path
            d={cmPath}
            fill="none"
            stroke="var(--rh-mon-cm)"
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

  if (mode === 'net') {
    const netPts = getNetSparklinePoints(item, 30);
    if (netPts.length === 0) {
      return (
        <div
          className="flex items-center justify-center rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] text-[10px] text-[var(--rh-text-muted)]"
          style={{ width, height }}
        >
          <span className="mono">{formatBps(item.netRxBps)}</span>
        </div>
      );
    }
    const rxSeries = netPts.map((p) => (typeof p.rxBps === 'number' ? p.rxBps : 0));
    const txSeries = netPts.map((p) => (typeof p.txBps === 'number' ? p.txBps : 0));
    const maxBps = Math.max(1024, ...rxSeries, ...txSeries);
    const rxPath = buildSvgLinePath(rxSeries, width, height, maxBps, 2, 3);
    const rxArea = buildSvgAreaPath(rxSeries, width, height, maxBps, 2, 3);
    const txPath = txSeries.some((v) => v > 0)
      ? buildSvgLinePath(txSeries, width, height, maxBps, 2, 3)
      : '';
    const lastPt = getSvgLastPoint(rxSeries, width, height, maxBps, 2, 3);
    return (
      <svg
        viewBox={`0 0 ${width} ${height}`}
        width={width}
        height={height}
        className="shrink-0 overflow-visible"
        data-mode="net"
        aria-hidden="true"
      >
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="var(--rh-mon-rx)" stopOpacity="0.26" />
            <stop offset="100%" stopColor="var(--rh-mon-rx)" stopOpacity="0.01" />
          </linearGradient>
        </defs>
        {rxArea && <path d={rxArea} fill={`url(#${gradId})`} />}
        {rxPath && (
          <path
            d={rxPath}
            fill="none"
            stroke="var(--rh-mon-rx)"
            strokeWidth="1.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        )}
        {txPath && (
          <path
            d={txPath}
            fill="none"
            stroke="var(--rh-mon-tx)"
            strokeDasharray="3 2"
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
                fill="var(--rh-mon-rx)"
                className="rh-live-ping-ring"
              />
            )}
            <circle cx={lastPt.x} cy={lastPt.y} r="2.1" fill="var(--rh-mon-rx)" />
          </>
        )}
      </svg>
    );
  }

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
          <stop offset="0%" stopColor="var(--rh-mon-accent)" stopOpacity="0.28" />
          <stop offset="100%" stopColor="var(--rh-mon-accent)" stopOpacity="0.01" />
        </linearGradient>
      </defs>
      {cpuArea && <path d={cpuArea} fill={`url(#${gradId})`} />}
      {cpuPath && (
        <path
          d={cpuPath}
          fill="none"
          stroke="var(--rh-mon-accent)"
          strokeWidth="1.5"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      )}
      {rxPath && (
        <path
          d={rxPath}
          fill="none"
          stroke="var(--rh-mon-tx)"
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
              fill="var(--rh-mon-accent)"
              className="rh-live-ping-ring"
            />
          )}
          <circle cx={lastCpuPt.x} cy={lastCpuPt.y} r="2.1" fill="var(--rh-mon-accent)" />
        </>
      )}
    </svg>
  );
});

export interface FleetItemViewProps {
  item: MonitorItem;
  locale: string;
  skin: ResolvedMonitorSkin;
  sparklineMode: MonitorSparklineMode;
  onInspect: (key: string) => void;
  onOpenHostSsh?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onAskAgent?: (item: MonitorItem) => void;
  onOpenSubscriptions?: () => void;
}

export const MonitorCardItem = memo(function MonitorCardItem({
  item,
  locale,
  skin,
  sparklineMode,
  onInspect,
  onOpenHostSsh,
  onRunHostFlow,
  onAskAgent,
  onOpenSubscriptions,
}: FleetItemViewProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [copiedIp, setCopiedIp] = useState(false);
  const copyIpTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (copyIpTimerRef.current !== null) {
        window.clearTimeout(copyIpTimerRef.current);
      }
    };
  }, []);

  const hardwareSpec = useMemo(
    () => formatHardwareSpec(item.cpuCores, item.memTotalMb, item.diskTotalGb),
    [item.cpuCores, item.memTotalMb, item.diskTotalGb],
  );
  const memCompact = formatMemCompact(item.memUsedMb, item.memTotalMb);
  const diskCompact = formatDiskCompact(item.diskUsedGb, item.diskTotalGb);
  const totalMonthBytes = item.monthRxBytes + item.monthTxBytes;
  const cpuVar = item.isSharedContainer ? 'default' : usageVariant(item.cpuPct, 70, 85);
  const memVar = usageVariant(item.memPct, 75, 88);
  const diskVar = usageVariant(item.diskUsedPct, 80, 90);
  const quotaVar = item.quotaWarn || item.quotaPct >= 90
    ? 'danger'
    : item.quotaPct >= 75
      ? 'warning'
      : 'default';

  const handleCopyIp = (e: React.MouseEvent) => {
    e.stopPropagation();
    const clean = item.ip.trim();
    if (!clean || typeof navigator === 'undefined' || !navigator.clipboard?.writeText) return;
    void navigator.clipboard
      .writeText(clean)
      .then(() => {
        if (copyIpTimerRef.current !== null) {
          window.clearTimeout(copyIpTimerRef.current);
        }
        setCopiedIp(true);
        copyIpTimerRef.current = window.setTimeout(() => {
          copyIpTimerRef.current = null;
          setCopiedIp(false);
        }, 1400);
      })
      .catch(() => {});
  };

  const containerHint = item.isSharedContainer
    ? t('core.monitor.sharedContainerHint', { virt: item.virt || 'container' })
    : undefined;

  return (
    <Card
      data-testid={`monitor-card-${item.hostId || item.serverId}`}
      onClick={() => onInspect(item.key)}
      className={cn(
        'rh-mon-surface rh-mon-stripe group cursor-pointer transition-all',
        statusBorderStripeClass(item),
        !item.online && 'border-[var(--rh-danger-border)]/80',
      )}
    >
      <CardContent className="flex flex-col gap-2.5 p-3.5">
        <div className="flex items-start justify-between gap-2">
          <div className="flex min-w-0 items-start gap-2">
            {skin === 'crt' ? (
              <span
                className={cn(
                  'mono mt-0.5 shrink-0 text-[10.5px] font-semibold',
                  item.online ? 'text-[var(--rh-success)]' : 'text-[var(--rh-danger)]',
                )}
              >
                {item.online ? '[UP]' : '[DN]'}
              </span>
            ) : (
              <span
                className="relative mt-1 inline-flex h-2.5 w-2.5 shrink-0 items-center justify-center"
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
            )}

            <div className="min-w-0 flex-1">
              <div className="flex min-w-0 items-center gap-1.5">
                {item.regionCode && (
                  <span
                    className="mono inline-flex shrink-0 items-center rounded-[4px] border border-[var(--rh-mon-accent-border)] bg-[var(--rh-mon-chip-bg)] px-1.5 py-0 text-[10px] font-semibold leading-[16px] text-[var(--rh-mon-chip-fg)]"
                    title={item.regionLabel || item.regionCode}
                  >
                    {stripCjkInMono(item.regionCode)}
                  </span>
                )}
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onInspect(item.key);
                  }}
                  className="max-w-full cursor-pointer truncate border-0 bg-transparent p-0 text-left text-[13px] font-semibold text-[var(--rh-text-primary)] group-hover:text-[var(--rh-mon-accent)]"
                >
                  {item.name}
                </button>
              </div>

              <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px] text-[var(--rh-text-muted)]">
                {item.ip && (
                  <button
                    type="button"
                    onClick={handleCopyIp}
                    title={copiedIp ? t('core.monitor.card.copiedIp') : t('core.monitor.card.copyIp')}
                    aria-label={`${t('core.monitor.card.copyIp')} ${item.ip}`}
                    className="inline-flex cursor-pointer items-center gap-1 rounded border-0 bg-transparent px-0.5 py-0 text-[11px] text-[var(--rh-text-muted)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
                  >
                    <span className="mono">{stripCjkInMono(item.ip)}</span>
                    {copiedIp ? (
                      <CheckIcon className="h-2.5 w-2.5 text-[var(--rh-success)]" />
                    ) : (
                      <CopyIcon className="h-2.5 w-2.5 opacity-55 transition-opacity group-hover:opacity-100" />
                    )}
                  </button>
                )}
                {item.osShort && (
                  <span className="inline-flex min-w-0 items-center gap-1 truncate">
                    <span aria-hidden="true">·</span>
                    <span className={hasCjk(item.osShort) ? 'truncate' : 'mono truncate'}>
                      {hasCjk(item.osShort) ? item.osShort : stripCjkInMono(item.osShort)}
                    </span>
                  </span>
                )}
                {item.arch && (
                  <span className="mono text-[10px] opacity-85">
                    {stripCjkInMono(item.arch)}
                  </span>
                )}
                {hardwareSpec && (
                  <span className="inline-flex items-center gap-1 text-[10px] text-[var(--rh-text-secondary)]">
                    <span aria-hidden="true">·</span>
                    <span className="mono">{hardwareSpec}</span>
                  </span>
                )}
              </div>
            </div>
          </div>

          <div className="flex shrink-0 flex-wrap items-center justify-end gap-1">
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
              {item.online ? t('core.monitor.card.online') : t('core.monitor.card.offline')}
            </Badge>
          </div>
        </div>

        {skin === 'horizon' ? (
          <div className="rh-mon-subpanel grid grid-cols-3 gap-2 border border-[var(--rh-border-subtle)] px-2 py-2">
            <RadialMetricGauge
              value={item.cpuPct}
              label={t('core.monitor.card.cpu')}
              sublabel={item.cpuCores > 0 ? `${item.cpuCores}C` : undefined}
              variant={cpuVar}
              title={containerHint}
              testId={`monitor-gauge-cpu-${item.hostId || item.serverId}`}
            />
            <RadialMetricGauge
              value={item.memPct}
              label={t('core.monitor.card.memory')}
              sublabel={memCompact !== '--' ? memCompact : undefined}
              variant={memVar}
              testId={`monitor-gauge-mem-${item.hostId || item.serverId}`}
            />
            <RadialMetricGauge
              value={item.diskUsedPct}
              label={t('core.monitor.card.disk')}
              sublabel={diskCompact !== '--' ? diskCompact : undefined}
              variant={diskVar}
              testId={`monitor-gauge-disk-${item.hostId || item.serverId}`}
            />
          </div>
        ) : skin === 'crt' ? (
          <div className="rh-mon-subpanel mono flex flex-col gap-1 border border-[var(--rh-border-subtle)] px-2.5 py-2 text-[11px] tabular-nums text-[var(--rh-text-secondary)]">
            <div className="flex items-center justify-between gap-2" title={containerHint}>
              <span>
                CPU <AnimatedMetric value={item.cpuPct} format={(v) => `${formatAsciiBar(v, 10)} ${Math.round(v).toString().padStart(3, ' ')}%`} />
              </span>
              {item.cpuCores > 0 && <span className="text-[10px] text-[var(--rh-text-muted)]">{`${item.cpuCores}C`}</span>}
            </div>
            <div className="flex items-center justify-between gap-2">
              <span>
                MEM <AnimatedMetric value={item.memPct} format={(v) => `${formatAsciiBar(v, 10)} ${Math.round(v).toString().padStart(3, ' ')}%`} />
              </span>
              <span className="text-[10px] text-[var(--rh-text-muted)]">{memCompact}</span>
            </div>
            <div className="flex items-center justify-between gap-2">
              <span>
                DSK <AnimatedMetric value={item.diskUsedPct} format={(v) => `${formatAsciiBar(v, 10)} ${Math.round(v).toString().padStart(3, ' ')}%`} />
              </span>
              <span className="text-[10px] text-[var(--rh-text-muted)]">{diskCompact}</span>
            </div>
          </div>
        ) : (
          <div className="grid grid-cols-3 gap-2">
            <div className="flex flex-col gap-1" title={containerHint}>
              <div className="flex items-center justify-between gap-1 text-[10.5px]">
                <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.cpu')}</span>
                <span className="mono font-medium text-[var(--rh-text-primary)]">
                  <AnimatedMetric value={item.cpuPct} format={(v) => `${Math.round(v)}%`} />
                </span>
              </div>
              <Progress value={Math.min(100, Math.round(item.cpuPct))} variant={cpuVar} />
            </div>
            <div className="flex flex-col gap-1" title={memCompact !== '--' ? memCompact : undefined}>
              <div className="flex items-center justify-between gap-1 text-[10.5px]">
                <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.memory')}</span>
                <span className="mono font-medium text-[var(--rh-text-primary)]">
                  <AnimatedMetric value={item.memPct} format={(v) => `${Math.round(v)}%`} />
                </span>
              </div>
              <Progress value={Math.min(100, Math.round(item.memPct))} variant={memVar} />
              {memCompact !== '--' && (
                <span className="mono truncate text-[9.5px] text-[var(--rh-text-muted)]">
                  {memCompact}
                </span>
              )}
            </div>
            <div className="flex flex-col gap-1" title={diskCompact !== '--' ? diskCompact : undefined}>
              <div className="flex items-center justify-between gap-1 text-[10.5px]">
                <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.disk')}</span>
                <span className="mono font-medium text-[var(--rh-text-primary)]">
                  <AnimatedMetric value={item.diskUsedPct} format={(v) => `${Math.round(v)}%`} />
                </span>
              </div>
              <Progress value={Math.min(100, Math.round(item.diskUsedPct))} variant={diskVar} />
              {diskCompact !== '--' && (
                <span className="mono truncate text-[9.5px] text-[var(--rh-text-muted)]">
                  {diskCompact}
                </span>
              )}
            </div>
          </div>
        )}

        <div className="rh-mon-subpanel flex items-center justify-between gap-2 border border-[var(--rh-border-subtle)] px-2.5 py-1.5">
          <div className="flex min-w-0 flex-col gap-1 text-[11px]">
            <div className="mono flex flex-wrap items-center gap-2 tabular-nums">
              <span className="inline-flex items-center gap-0.5 text-[var(--rh-mon-rx)]">
                <ArrowDownIcon className="h-3 w-3" />
                <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
              </span>
              <span className="inline-flex items-center gap-0.5 text-[var(--rh-mon-tx)]">
                <ArrowUpIcon className="h-3 w-3" />
                <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
              </span>
            </div>
            <div className="mono flex flex-wrap items-center gap-1.5 text-[10.5px] tabular-nums">
              <span className={rttToneClass(item.carrierRttMs.CT)}>
                CT{' '}
                {item.carrierRttMs.CT > 0 ? (
                  <AnimatedMetric value={item.carrierRttMs.CT} format={(v) => `${Math.round(v)}ms`} />
                ) : (
                  '--'
                )}
              </span>
              <span className={rttToneClass(item.carrierRttMs.CU)}>
                CU{' '}
                {item.carrierRttMs.CU > 0 ? (
                  <AnimatedMetric value={item.carrierRttMs.CU} format={(v) => `${Math.round(v)}ms`} />
                ) : (
                  '--'
                )}
              </span>
              <span className={rttToneClass(item.carrierRttMs.CM)}>
                CM{' '}
                {item.carrierRttMs.CM > 0 ? (
                  <AnimatedMetric value={item.carrierRttMs.CM} format={(v) => `${Math.round(v)}ms`} />
                ) : (
                  '--'
                )}
              </span>
              {item.lossPct >= 1 && (
                <span
                  className={cn(
                    'rounded px-1 text-[9.5px] font-semibold',
                    item.lossPct >= 5
                      ? 'bg-[var(--rh-danger-soft)] text-[var(--rh-danger)]'
                      : 'bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]',
                  )}
                >
                  {`LOSS ${item.lossPct.toFixed(1)}%`}
                </span>
              )}
            </div>
          </div>
          <div className="flex shrink-0 flex-col items-end gap-0.5">
            <InlineLiveSparkline item={item} mode={sparklineMode} />
            <span className="mono text-[9px] text-[var(--rh-text-muted)]">
              {sparklineMode === 'rtt'
                ? 'CT / CU / CM'
                : sparklineMode === 'net'
                  ? 'RX / TX'
                  : 'CPU / RX'}
            </span>
          </div>
        </div>

        {(totalMonthBytes > 0 || item.monthlyQuotaGb > 0) && (
          <div className="flex flex-col gap-1">
            <div className="flex items-center justify-between gap-2 text-[10.5px]">
              <span className="text-[var(--rh-text-muted)]">
                {t('core.monitor.card.monthlyTraffic')}
              </span>
              <span className="mono tabular-nums text-[var(--rh-text-secondary)]">
                <AnimatedMetric value={totalMonthBytes} format={(v) => formatBytesCompact(v)} />
                {item.monthlyQuotaGb > 0 ? ` / ${item.monthlyQuotaGb} GB (${item.quotaPct}%)` : ''}
              </span>
            </div>
            {item.monthlyQuotaGb > 0 && (
              <MicroProgressBar value={item.quotaPct} variant={quotaVar} />
            )}
          </div>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1">
            {item.nodes.length > 0 && (
              <Badge
                variant="primary"
                className="cursor-pointer px-1.5 py-0 text-[10px]"
                onClick={(e) => {
                  e.stopPropagation();
                  onOpenSubscriptions?.();
                }}
              >
                {t('core.monitor.card.nodesCount', { count: item.nodes.length })}
              </Badge>
            )}
            {item.uptimeSec > 0 && (
              <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                {formatUptimeShort(item.uptimeSec)}
              </Badge>
            )}
            {item.expireDaysLeft != null && (
              <Badge
                variant={
                  item.expireDaysLeft <= 3
                    ? 'danger'
                    : item.expireDaysLeft <= 14
                      ? 'warning'
                      : 'neutral'
                }
                className="px-1.5 py-0 text-[10px]"
                title={item.expireDate}
              >
                {item.expireDaysLeft <= 0
                  ? t('core.monitor.card.expired')
                  : t('core.monitor.card.expireDays', { days: item.expireDaysLeft })}
              </Badge>
            )}
            {item.lastReportAt && (
              <Badge
                variant="neutral"
                className="mono px-1.5 py-0 text-[10px]"
                title={item.lastReportAt}
              >
                {formatShortTime(item.lastReportAt)}
              </Badge>
            )}
            {item.tags.slice(0, 2).map((tag) => (
              <Badge key={tag} variant="neutral" className="px-1.5 py-0 text-[10px]">
                {tag}
              </Badge>
            ))}
          </div>

          <div
            className="flex shrink-0 items-center gap-1"
            onClick={(e) => e.stopPropagation()}
          >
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
            {onAskAgent && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                aria-label={`${t('core.monitor.detail.askAgentBtn')} ${item.name}`}
                onClick={() => onAskAgent(item)}
              >
                <BotIcon className="h-3 w-3" />
              </Button>
            )}
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid={`monitor-inspect-${item.hostId || item.serverId}`}
              onClick={() => onInspect(item.key)}
            >
              <EyeIcon className="h-3 w-3" />
              <span>{t('core.monitor.card.inspectBtn')}</span>
            </Button>
          </div>
        </div>
      </CardContent>
    </Card>
  );
});

export const MonitorCompactItem = memo(function MonitorCompactItem({
  item,
  locale,
  onInspect,
  onOpenHostSsh,
}: {
  item: MonitorItem;
  locale: string;
  onInspect: (key: string) => void;
  onOpenHostSsh?: (hostId: string) => void;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const cpuVar = item.isSharedContainer ? 'default' : usageVariant(item.cpuPct, 70, 85);
  const memVar = usageVariant(item.memPct, 75, 88);
  const diskVar = usageVariant(item.diskUsedPct, 80, 90);

  return (
    <div
      role="button"
      tabIndex={0}
      data-testid={`monitor-compact-${item.hostId || item.serverId}`}
      onClick={() => onInspect(item.key)}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) return;
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onInspect(item.key);
        }
      }}
      className={cn(
        'rh-mon-surface rh-mon-stripe group flex cursor-pointer flex-col gap-1.5 border p-2.5 text-left transition-all outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]',
        statusBorderStripeClass(item),
        !item.online && 'border-[var(--rh-danger-border)]/80',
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
          {item.regionCode && (
            <span className="mono shrink-0 rounded bg-[var(--rh-mon-chip-bg)] px-1 text-[9.5px] font-semibold text-[var(--rh-mon-chip-fg)]">
              {stripCjkInMono(item.regionCode)}
            </span>
          )}
          <span className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
            {item.name}
          </span>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          <span
            className={cn('mono text-[10.5px]', rttToneClass(item.avgRttMs))}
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
          {item.bound && item.hostId && onOpenHostSsh && (
            <button
              type="button"
              aria-label={`${t('core.monitor.detail.openSshBtn')} ${item.name}`}
              onClick={(e) => {
                e.stopPropagation();
                onOpenHostSsh(item.hostId as string);
              }}
              className="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded border-0 bg-transparent text-[var(--rh-text-muted)] opacity-75 transition-opacity hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)] hover:opacity-100 focus-visible:opacity-100"
            >
              <TerminalIcon className="h-3 w-3" />
            </button>
          )}
        </div>
      </div>

      <div className="grid grid-cols-3 gap-1.5">
        <div className="flex flex-col gap-0.5">
          <div className="mono flex items-center justify-between text-[10px] tabular-nums text-[var(--rh-text-secondary)]">
            <span>C</span>
            <AnimatedMetric value={item.cpuPct} format={(v) => `${Math.round(v)}%`} />
          </div>
          <MicroProgressBar value={item.cpuPct} variant={cpuVar} />
        </div>
        <div className="flex flex-col gap-0.5">
          <div className="mono flex items-center justify-between text-[10px] tabular-nums text-[var(--rh-text-secondary)]">
            <span>M</span>
            <AnimatedMetric value={item.memPct} format={(v) => `${Math.round(v)}%`} />
          </div>
          <MicroProgressBar value={item.memPct} variant={memVar} />
        </div>
        <div className="flex flex-col gap-0.5">
          <div className="mono flex items-center justify-between text-[10px] tabular-nums text-[var(--rh-text-secondary)]">
            <span>D</span>
            <AnimatedMetric value={item.diskUsedPct} format={(v) => `${Math.round(v)}%`} />
          </div>
          <MicroProgressBar value={item.diskUsedPct} variant={diskVar} />
        </div>
      </div>

      <div className="mono flex items-center justify-between gap-2 text-[10px] tabular-nums text-[var(--rh-text-muted)]">
        <span className="text-[var(--rh-mon-rx)]">
          ↓ <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
        </span>
        <span className="text-[var(--rh-mon-tx)]">
          ↑ <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
        </span>
        {item.lastReportAt && (
          <span className="text-[9.5px] opacity-80" title={item.lastReportAt}>
            {formatShortTime(item.lastReportAt)}
          </span>
        )}
      </div>
    </div>
  );
});

const MonitorTableRowItem = memo(function MonitorTableRowItem({
  item,
  locale,
  sparklineMode,
  onInspect,
  onOpenHostSsh,
  onRunHostFlow,
  onAskAgent,
}: {
  item: MonitorItem;
  locale: string;
  sparklineMode: MonitorSparklineMode;
  onInspect: (key: string) => void;
  onOpenHostSsh?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onAskAgent?: (item: MonitorItem) => void;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const cpuVar = item.isSharedContainer ? 'default' : usageVariant(item.cpuPct, 70, 85);
  const memVar = usageVariant(item.memPct, 75, 88);
  const diskVar = usageVariant(item.diskUsedPct, 80, 90);
  const memSpec = formatMemCompact(item.memUsedMb, item.memTotalMb);
  const diskSpec = formatDiskCompact(item.diskUsedGb, item.diskTotalGb);

  return (
    <TableRow
      data-testid={`monitor-row-${item.hostId || item.serverId}`}
      onClick={() => onInspect(item.key)}
      className="cursor-pointer transition-colors hover:bg-[var(--rh-bg-subtle)]/70"
    >
      <TableCell>
        <div className="flex items-center gap-2">
          {item.regionCode && (
            <span className="mono shrink-0 rounded bg-[var(--rh-mon-chip-bg)] px-1.5 py-0.5 text-[10px] font-semibold text-[var(--rh-mon-chip-fg)]">
              {stripCjkInMono(item.regionCode)}
            </span>
          )}
          <div className="flex min-w-0 flex-col">
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                onInspect(item.key);
              }}
              className="cursor-pointer truncate border-0 bg-transparent p-0 text-left font-medium text-[var(--rh-text-primary)] hover:text-[var(--rh-mon-accent)]"
            >
              {item.name}
            </button>
            <span className="mono truncate text-[10.5px] text-[var(--rh-text-muted)]">
              {stripCjkInMono([item.ip, item.osShort].filter(Boolean).join(' / ') || '--')}
            </span>
          </div>
        </div>
      </TableCell>
      <TableCell>
        <div className="flex flex-col items-start gap-0.5">
          <Badge variant={item.online ? 'success' : 'danger'} className="text-[10px]">
            {item.online ? t('core.monitor.card.online') : t('core.monitor.card.offline')}
          </Badge>
          {item.lastReportAt && (
            <span
              className="mono text-[10px] text-[var(--rh-text-muted)]"
              title={item.lastReportAt}
            >
              {formatShortTime(item.lastReportAt)}
            </span>
          )}
        </div>
      </TableCell>
      <TableCell className="min-w-[82px]">
        <div className="flex flex-col gap-1">
          <span className="mono text-[11px] tabular-nums">
            <AnimatedMetric value={item.cpuPct} format={(v) => `${v.toFixed(1)}%`} />
          </span>
          <MicroProgressBar value={item.cpuPct} variant={cpuVar} />
        </div>
      </TableCell>
      <TableCell className="min-w-[88px]" title={memSpec !== '--' ? memSpec : undefined}>
        <div className="flex flex-col gap-1">
          <span className="mono text-[11px] tabular-nums">
            <AnimatedMetric value={item.memPct} format={(v) => `${v.toFixed(1)}%`} />
          </span>
          <MicroProgressBar value={item.memPct} variant={memVar} />
        </div>
      </TableCell>
      <TableCell className="min-w-[78px]" title={diskSpec !== '--' ? diskSpec : undefined}>
        <div className="flex flex-col gap-1">
          <span className="mono text-[11px] tabular-nums">
            <AnimatedMetric value={item.diskUsedPct} format={(v) => `${Math.round(v)}%`} />
          </span>
          <MicroProgressBar value={item.diskUsedPct} variant={diskVar} />
        </div>
      </TableCell>
      <TableCell className="mono whitespace-nowrap text-[11px] tabular-nums">
        <div className="flex flex-col leading-tight">
          <span className="text-[var(--rh-mon-rx)]">
            ↓ <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
          </span>
          <span className="text-[var(--rh-mon-tx)]">
            ↑ <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
          </span>
        </div>
      </TableCell>
      <TableCell className="mono whitespace-nowrap text-[11px] tabular-nums">
        <div className="flex flex-col gap-0.5">
          <span>
            <AnimatedMetric
              value={item.monthRxBytes + item.monthTxBytes}
              format={(v) => formatBytesCompact(v)}
            />
          </span>
          {item.monthlyQuotaGb > 0 && (
            <MicroProgressBar
              value={item.quotaPct}
              variant={item.quotaWarn ? 'danger' : item.quotaPct >= 75 ? 'warning' : 'default'}
            />
          )}
        </div>
      </TableCell>
      <TableCell className="mono whitespace-nowrap text-[11px] tabular-nums">
        <div className="flex items-center gap-1">
          <span className={rttToneClass(item.carrierRttMs.CT)}>
            {item.carrierRttMs.CT > 0 ? Math.round(item.carrierRttMs.CT) : '--'}
          </span>
          <span className="text-[var(--rh-text-muted)]">/</span>
          <span className={rttToneClass(item.carrierRttMs.CU)}>
            {item.carrierRttMs.CU > 0 ? Math.round(item.carrierRttMs.CU) : '--'}
          </span>
          <span className="text-[var(--rh-text-muted)]">/</span>
          <span className={rttToneClass(item.carrierRttMs.CM)}>
            {item.carrierRttMs.CM > 0 ? Math.round(item.carrierRttMs.CM) : '--'}
          </span>
          <span className="text-[10px] text-[var(--rh-text-muted)]">ms</span>
        </div>
      </TableCell>
      <TableCell className="hidden xl:table-cell">
        <InlineLiveSparkline item={item} mode={sparklineMode} width={88} height={22} />
      </TableCell>
      <TableCell className="mono whitespace-nowrap text-[11px] tabular-nums">
        {item.uptimeSec > 0 ? formatUptimeShort(item.uptimeSec) : '--'}
      </TableCell>
      <TableCell onClick={(e) => e.stopPropagation()}>
        <div className="flex items-center gap-0.5">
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
          {item.bound && item.hostId && onRunHostFlow && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-label={t('core.monitor.detail.runFlowBtn')}
              onClick={() => onRunHostFlow(item.hostId as string)}
            >
              <PlayIcon className="h-3 w-3" />
            </Button>
          )}
          {onAskAgent && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-label={t('core.monitor.detail.askAgentBtn')}
              onClick={() => onAskAgent(item)}
            >
              <BotIcon className="h-3 w-3" />
            </Button>
          )}
          <Button
            type="button"
            size="xs"
            variant="outline"
            aria-label={t('core.monitor.card.inspectBtn')}
            onClick={() => onInspect(item.key)}
          >
            <EyeIcon className="h-3 w-3" />
          </Button>
        </div>
      </TableCell>
    </TableRow>
  );
});

export function MonitorTableView({
  items,
  locale,
  sparklineMode,
  sortBy,
  sortDir,
  onToggleSort,
  onInspect,
  onOpenHostSsh,
  onRunHostFlow,
  onAskAgent,
  testId = 'monitor-fleet-table',
}: {
  items: MonitorItem[];
  locale: string;
  sparklineMode: MonitorSparklineMode;
  sortBy: MonitorSortId;
  sortDir: MonitorSortDir;
  onToggleSort: (id: MonitorSortId) => void;
  onInspect: (key: string) => void;
  onOpenHostSsh?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onAskAgent?: (item: MonitorItem) => void;
  testId?: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const renderSortHead = (colId: MonitorSortId, label: string) => {
    const active = sortBy === colId;
    return (
      <TableHead aria-sort={active ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
        <button
          type="button"
          data-testid={`monitor-table-sort-${colId}`}
          onClick={() => onToggleSort(colId)}
          className={cn(
            'inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-left text-inherit font-medium hover:text-[var(--rh-text-primary)]',
            active && 'text-[var(--rh-mon-accent)]',
          )}
        >
          <span>{label}</span>
          {active &&
            (sortDir === 'asc' ? (
              <ChevronUpIcon className="h-3 w-3" />
            ) : (
              <ChevronDownIcon className="h-3 w-3" />
            ))}
        </button>
      </TableHead>
    );
  };

  return (
    <Card className="rh-mon-surface" data-testid={testId}>
      <CardContent className="p-0">
        <div className="overflow-x-auto">
          <Table>
            <TableHeader>
              <TableRow>
                {renderSortHead('name', t('core.monitor.table.host'))}
                {renderSortHead('status', t('core.monitor.table.status'))}
                {renderSortHead('cpu', t('core.monitor.table.cpu'))}
                {renderSortHead('memory', t('core.monitor.table.memory'))}
                {renderSortHead('disk', t('core.monitor.table.disk'))}
                {renderSortHead('traffic', t('core.monitor.table.speed'))}
                <TableHead>{t('core.monitor.table.monthly')}</TableHead>
                {renderSortHead('latency', t('core.monitor.table.latency'))}
                <TableHead className="hidden xl:table-cell">
                  {t('core.monitor.table.trend')}
                </TableHead>
                {renderSortHead('uptime', t('core.monitor.table.uptime'))}
                <TableHead>{t('core.monitor.table.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => (
                <MonitorTableRowItem
                  key={item.key}
                  item={item}
                  locale={locale}
                  sparklineMode={sparklineMode}
                  onInspect={onInspect}
                  onOpenHostSsh={onOpenHostSsh}
                  onRunHostFlow={onRunHostFlow}
                  onAskAgent={onAskAgent}
                />
              ))}
            </TableBody>
          </Table>
        </div>
      </CardContent>
    </Card>
  );
}

export const MonitorAtlasItem = memo(function MonitorAtlasItem({
  item,
  locale,
  sparklineMode,
  onInspect,
  onOpenHostSsh,
  onRunHostFlow,
  onAskAgent,
}: {
  item: MonitorItem;
  locale: string;
  sparklineMode: MonitorSparklineMode;
  onInspect: (key: string) => void;
  onOpenHostSsh?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onAskAgent?: (item: MonitorItem) => void;
}): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const peakRtt = useMemo(() => {
    let best = Math.max(item.carrierRttMs.CT, item.carrierRttMs.CU, item.carrierRttMs.CM);
    for (const p of item.sparkline) {
      const m = Math.max(p.CT, p.CU, p.CM);
      if (m > best) best = m;
    }
    return best;
  }, [item.carrierRttMs.CT, item.carrierRttMs.CU, item.carrierRttMs.CM, item.sparkline]);

  const totalMonthBytes = item.monthRxBytes + item.monthTxBytes;

  return (
    <div
      data-testid={`monitor-atlas-${item.hostId || item.serverId}`}
      onClick={() => onInspect(item.key)}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) return;
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onInspect(item.key);
        }
      }}
      className={cn(
        'rh-mon-surface rh-mon-stripe flex cursor-pointer flex-col gap-2 border p-3 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]',
        statusBorderStripeClass(item),
      )}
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
          {item.regionCode && (
            <span className="mono rounded bg-[var(--rh-mon-chip-bg)] px-1 text-[10px] font-semibold text-[var(--rh-mon-chip-fg)]">
              {stripCjkInMono(item.regionCode)}
            </span>
          )}
          <span className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
            {item.name}
          </span>
          {item.ip && (
            <span className="mono hidden text-[11px] text-[var(--rh-text-muted)] sm:inline">
              {stripCjkInMono(item.ip)}
            </span>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1.5" onClick={(e) => e.stopPropagation()}>
          <span
            className="mono text-[10.5px] text-[var(--rh-text-muted)]"
            title={item.lastReportAt || undefined}
          >
            {`${item.uptimeSec > 0 ? `UP ${formatUptimeShort(item.uptimeSec)}` : 'UP --'}${item.lastReportAt ? ` | ${formatShortTime(item.lastReportAt)}` : ''}`}
          </span>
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
          {onAskAgent && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              aria-label={`${t('core.monitor.detail.askAgentBtn')} ${item.name}`}
              onClick={() => onAskAgent(item)}
            >
              <BotIcon className="h-3 w-3" />
            </Button>
          )}
        </div>
      </div>

      <div className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_auto]">
        <div className="mono flex flex-col gap-1 text-[11px] tabular-nums text-[var(--rh-text-secondary)]">
          <div>
            <AnimatedMetric
              value={item.cpuPct}
              format={(v) => `CPU ${formatAsciiBar(v)} ${Math.round(v).toString().padStart(3, ' ')}%`}
            />
          </div>
          <div>
            <AnimatedMetric
              value={item.memPct}
              format={(v) => `MEM ${formatAsciiBar(v)} ${Math.round(v).toString().padStart(3, ' ')}%`}
            />
          </div>
          <div>
            <AnimatedMetric
              value={item.diskUsedPct}
              format={(v) => `DSK ${formatAsciiBar(v)} ${Math.round(v).toString().padStart(3, ' ')}%`}
            />
          </div>
          <div className="flex flex-wrap items-center gap-x-2 text-[var(--rh-text-muted)]">
            <span className="text-[var(--rh-mon-rx)]">
              RX <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
            </span>
            <span className="text-[var(--rh-mon-tx)]">
              TX <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
            </span>
            {totalMonthBytes > 0 && (
              <span>
                MO <AnimatedMetric value={totalMonthBytes} format={(v) => formatBytesCompact(v)} />
              </span>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-x-2 text-[10.5px]">
            <span className={rttToneClass(item.carrierRttMs.CT)}>
              {`CT ${item.carrierRttMs.CT > 0 ? `${Math.round(item.carrierRttMs.CT)}ms` : '--'}`}
            </span>
            <span className={rttToneClass(item.carrierRttMs.CU)}>
              {`CU ${item.carrierRttMs.CU > 0 ? `${Math.round(item.carrierRttMs.CU)}ms` : '--'}`}
            </span>
            <span className={rttToneClass(item.carrierRttMs.CM)}>
              {`CM ${item.carrierRttMs.CM > 0 ? `${Math.round(item.carrierRttMs.CM)}ms` : '--'}`}
            </span>
          </div>
        </div>

        <div className="flex flex-col items-end justify-between gap-1">
          <div className="text-[10px] text-[var(--rh-text-muted)]">
            {sparklineMode === 'cpu'
              ? t('core.monitor.sparkline.cpuNetTitle')
              : sparklineMode === 'net'
                ? t('core.monitor.sparkline.netTitle')
                : t('core.monitor.atlas.sparklineTitle')}
          </div>
          <InlineLiveSparkline item={item} mode={sparklineMode} width={150} height={36} />
          <div className="mono text-[10.5px] text-[var(--rh-text-muted)]">
            {sparklineMode === 'rtt' ? (
              peakRtt > 0 ? (
                <>
                  PEAK <AnimatedMetric value={peakRtt} format={(v) => `${Math.round(v)}ms`} />
                </>
              ) : (
                'PEAK --'
              )
            ) : sparklineMode === 'net' ? (
              <>
                RX <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
              </>
            ) : item.hasTelemetry ? (
              <>
                CPU <AnimatedMetric value={item.cpuPct} format={(v) => `${v.toFixed(1)}%`} />
              </>
            ) : (
              'CPU --'
            )}
          </div>
        </div>
      </div>
    </div>
  );
});
