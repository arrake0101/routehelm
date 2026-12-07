import {
  ActivityIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  CheckIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CopyIcon,
  CpuIcon,
  ExternalLinkIcon,
  FolderOpenIcon,
  HardDriveIcon,
  InfoIcon,
  PlayIcon,
  ServerIcon,
  Share2Icon,
  TerminalIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Progress,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
  cn,
} from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import { formatBps, formatUptimeShort } from '@/lib/probe-types';
import { AnimatedMetric } from './AnimatedMetric';
import type { ResolvedMonitorSkin } from './monitorSkins';
import {
  buildSshCommand,
  buildSvgAreaPath,
  buildSvgCoords,
  buildSvgLinePath,
  computeSeriesStats,
  filterSparklineByWindow,
  formatBytesCompact,
  formatDiskSpec,
  formatMemSpec,
  formatShortTime,
  getCpuNetSparklinePoints,
  getRttSparklinePoints,
  getRttTone,
  getSvgLastPoint,
  openExternalUrl,
  type MonitorChartWindow,
  type MonitorItem,
} from './monitorUtils';

export interface MonitorDetailDialogProps {
  item: MonitorItem | null;
  items?: MonitorItem[];
  skin?: ResolvedMonitorSkin;
  panelUrl?: string;
  locale: string;
  onClose: () => void;
  onSelectItem?: (key: string) => void;
  onOpenHostSsh?: (hostId: string) => void;
  onOpenHostSftp?: (hostId: string) => void;
  onOpenHostOverview?: (hostId: string) => void;
  onRunHostFlow?: (hostId: string) => void;
  onAskAgent?: (item: MonitorItem) => void;
}

function parseStrictHttpUrl(raw?: string): string | null {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
    if (!parsed.hostname) return null;
    return parsed.toString();
  } catch {
    return null;
  }
}

function usageVariant(pct: number): 'default' | 'warning' | 'danger' {
  if (pct >= 85) return 'danger';
  if (pct >= 70) return 'warning';
  return 'default';
}

function rttToneClass(ms: number): string {
  const tone = getRttTone(ms);
  if (tone === 'success') return 'text-[var(--rh-success)]';
  if (tone === 'warning') return 'text-[var(--rh-warning)]';
  if (tone === 'danger') return 'font-semibold text-[var(--rh-danger)]';
  return 'text-[var(--rh-text-muted)]';
}

function ChartWindowSwitcher({
  value,
  locale,
  onChange,
  testIdPrefix,
}: {
  value: MonitorChartWindow;
  locale: string;
  onChange: (next: MonitorChartWindow) => void;
  testIdPrefix: string;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const options: Array<{ id: MonitorChartWindow; label: string }> = [
    { id: '15m', label: t('core.monitor.detail.window15m') },
    { id: '30m', label: t('core.monitor.detail.window30m') },
    { id: 'all', label: t('core.monitor.detail.windowAll') },
  ];
  return (
    <div
      role="group"
      className="inline-flex items-center rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-0.5"
    >
      {options.map((opt) => {
        const active = value === opt.id;
        return (
          <button
            key={opt.id}
            type="button"
            aria-pressed={active}
            data-testid={`${testIdPrefix}-window-${opt.id}`}
            onClick={() => onChange(opt.id)}
            className={cn(
              'inline-flex h-5 cursor-pointer items-center rounded-[4px] px-1.5 text-[10px] font-medium transition-colors',
              active
                ? 'bg-[var(--rh-mon-accent-soft)] text-[var(--rh-mon-accent)]'
                : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]',
            )}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}

function MultiSeriesRttChart({
  item,
  locale,
  chartWindow,
  onChangeWindow,
}: {
  item: MonitorItem;
  locale: string;
  chartWindow: MonitorChartWindow;
  onChangeWindow: (w: MonitorChartWindow) => void;
}): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const gradId = useId();
  const w = 660;
  const h = 122;

  const [visibleSeries, setVisibleSeries] = useState<{ CT: boolean; CU: boolean; CM: boolean }>({
    CT: true,
    CU: true,
    CM: true,
  });
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  const rawRttPoints = useMemo(() => getRttSparklinePoints(item, 120), [item]);
  const rttPoints = useMemo(
    () => filterSparklineByWindow(rawRttPoints, chartWindow),
    [rawRttPoints, chartWindow],
  );

  const ctSeries = rttPoints.map((p) => p.CT);
  const cuSeries = rttPoints.map((p) => p.CU);
  const cmSeries = rttPoints.map((p) => p.CM);
  const hasCt = ctSeries.some((v) => v > 0);
  const hasCu = cuSeries.some((v) => v > 0);
  const hasCm = cmSeries.some((v) => v > 0);
  const hasCarrierRtt = rttPoints.length > 0 && (hasCt || hasCu || hasCm);

  const toggleSeries = (key: 'CT' | 'CU' | 'CM') => {
    setVisibleSeries((prev) => {
      const next = { ...prev, [key]: !prev[key] };
      if (!next.CT && !next.CU && !next.CM) return prev;
      return next;
    });
  };

  if (!hasCarrierRtt) {
    return (
      <div
        className="rh-mon-subpanel flex flex-wrap items-center justify-between gap-2 border border-dashed border-[var(--rh-border-subtle)] px-3 py-2 text-[11.5px]"
        data-testid="monitor-detail-rtt-chart"
        data-mode="summary"
      >
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.card.carrierRtt')} / {t('core.monitor.card.loss')}
          </span>
          <span className="text-[11px] text-[var(--rh-text-muted)]">
            {t('core.monitor.detail.carrierRttPending')}
          </span>
        </div>
        <div className="mono flex flex-wrap items-center gap-3 text-[11px] tabular-nums">
          <span className={rttToneClass(item.carrierRttMs.CT)}>
            CT {item.carrierRttMs.CT > 0 ? `${Math.round(item.carrierRttMs.CT)}ms` : '--'}
          </span>
          <span className={rttToneClass(item.carrierRttMs.CU)}>
            CU {item.carrierRttMs.CU > 0 ? `${Math.round(item.carrierRttMs.CU)}ms` : '--'}
          </span>
          <span className={rttToneClass(item.carrierRttMs.CM)}>
            CM {item.carrierRttMs.CM > 0 ? `${Math.round(item.carrierRttMs.CM)}ms` : '--'}
          </span>
          <span
            className={
              item.lossPct >= 5
                ? 'font-semibold text-[var(--rh-danger)]'
                : 'text-[var(--rh-text-muted)]'
            }
          >
            LOSS <AnimatedMetric value={item.lossPct} format={(v) => `${v.toFixed(1)}%`} />
          </span>
        </div>
      </div>
    );
  }

  const activeVals = [
    ...(visibleSeries.CT ? ctSeries : []),
    ...(visibleSeries.CU ? cuSeries : []),
    ...(visibleSeries.CM ? cmSeries : []),
  ].filter((v) => v > 0);
  const maxRtt = Math.max(40, ...activeVals, 40);

  const ctPath = visibleSeries.CT && hasCt ? buildSvgLinePath(ctSeries, w, h, maxRtt, 8, 10) : '';
  const ctArea = visibleSeries.CT && hasCt ? buildSvgAreaPath(ctSeries, w, h, maxRtt, 8, 10) : '';
  const cuPath = visibleSeries.CU && hasCu ? buildSvgLinePath(cuSeries, w, h, maxRtt, 8, 10) : '';
  const cmPath = visibleSeries.CM && hasCm ? buildSvgLinePath(cmSeries, w, h, maxRtt, 8, 10) : '';
  const primaryRttLast =
    visibleSeries.CT && hasCt
      ? getSvgLastPoint(ctSeries, w, h, maxRtt, 8, 10)
      : visibleSeries.CU && hasCu
        ? getSvgLastPoint(cuSeries, w, h, maxRtt, 8, 10)
        : visibleSeries.CM && hasCm
          ? getSvgLastPoint(cmSeries, w, h, maxRtt, 8, 10)
          : null;
  const primaryRttColor =
    visibleSeries.CT && hasCt
      ? 'var(--rh-mon-ct)'
      : visibleSeries.CU && hasCu
        ? 'var(--rh-mon-cu)'
        : 'var(--rh-mon-cm)';

  const ctCoords = buildSvgCoords(ctSeries, w, h, maxRtt, 8, 10);
  const cuCoords = buildSvgCoords(cuSeries, w, h, maxRtt, 8, 10);
  const cmCoords = buildSvgCoords(cmSeries, w, h, maxRtt, 8, 10);
  const clampedHoverIdx =
    hoverIdx !== null ? Math.max(0, Math.min(rttPoints.length - 1, hoverIdx)) : null;
  const hoverPt = clampedHoverIdx !== null ? rttPoints[clampedHoverIdx] : null;
  const hoverX =
    clampedHoverIdx !== null
      ? (ctCoords[clampedHoverIdx]?.x ??
        cuCoords[clampedHoverIdx]?.x ??
        cmCoords[clampedHoverIdx]?.x ??
        null)
      : null;

  const rttStats = computeSeriesStats(activeVals);

  const handleMouseMove = (e: React.MouseEvent<HTMLDivElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0 || rttPoints.length === 0) return;
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const idx = Math.round(ratio * (rttPoints.length - 1));
    setHoverIdx(idx);
  };

  return (
    <div
      className="rh-mon-subpanel flex flex-col gap-2 border border-[var(--rh-border-subtle)] p-3"
      data-testid="monitor-detail-rtt-chart"
      data-mode="rtt"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px]">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.card.carrierRtt')} / {t('core.monitor.card.loss')}
          </span>
          <span className="mono text-[10px] text-[var(--rh-text-muted)]">
            {`0-${Math.round(maxRtt)}ms`}
          </span>
          <ChartWindowSwitcher
            value={chartWindow}
            locale={locale}
            onChange={onChangeWindow}
            testIdPrefix="rtt-chart"
          />
        </div>
        <div className="mono flex flex-wrap items-center gap-1.5 text-[11px] tabular-nums">
          {(
            [
              { key: 'CT' as const, color: 'var(--rh-mon-ct)', val: item.carrierRttMs.CT },
              { key: 'CU' as const, color: 'var(--rh-mon-cu)', val: item.carrierRttMs.CU },
              { key: 'CM' as const, color: 'var(--rh-mon-cm)', val: item.carrierRttMs.CM },
            ] as const
          ).map((s) => (
            <button
              key={s.key}
              type="button"
              aria-pressed={visibleSeries[s.key]}
              data-testid={`rtt-legend-${s.key.toLowerCase()}`}
              onClick={() => toggleSeries(s.key)}
              className={cn(
                'inline-flex cursor-pointer items-center gap-1 rounded border px-1.5 py-0.5 text-[10.5px] transition-opacity',
                visibleSeries[s.key]
                  ? 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] opacity-100'
                  : 'border-transparent bg-transparent opacity-40',
              )}
              style={{ color: s.color }}
            >
              <span
                className="h-1.5 w-1.5 rounded-full"
                style={{ backgroundColor: s.color }}
                aria-hidden="true"
              />
              <span>
                {s.key}{' '}
                {s.val > 0 ? (
                  <AnimatedMetric value={s.val} format={(v) => `${Math.round(v)}ms`} />
                ) : (
                  '--'
                )}
              </span>
            </button>
          ))}
          <span
            className={cn(
              'px-1 text-[10.5px]',
              item.lossPct >= 5
                ? 'font-semibold text-[var(--rh-danger)]'
                : 'text-[var(--rh-text-muted)]',
            )}
          >
            LOSS <AnimatedMetric value={item.lossPct} format={(v) => `${v.toFixed(1)}%`} />
          </span>
        </div>
      </div>

      <div
        className="relative w-full cursor-crosshair select-none"
        style={{ height: h }}
        data-testid="rtt-chart-canvas"
        onMouseMove={handleMouseMove}
        onMouseLeave={() => setHoverIdx(null)}
      >
        <svg
          viewBox={`0 0 ${w} ${h}`}
          preserveAspectRatio="none"
          className="block h-full w-full overflow-visible"
          role="img"
          aria-label="RTT"
          data-mode="rtt"
        >
          <defs>
            <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--rh-mon-ct)" stopOpacity="0.2" />
              <stop offset="100%" stopColor="var(--rh-mon-ct)" stopOpacity="0.01" />
            </linearGradient>
          </defs>
          {[0.25, 0.5, 0.75].map((ratio) => {
            const y = 10 + (h - 20) * ratio;
            return (
              <line
                key={ratio}
                x1={8}
                y1={y}
                x2={w - 8}
                y2={y}
                stroke="var(--rh-border-subtle)"
                strokeDasharray="3 3"
                strokeWidth="1"
                vectorEffect="non-scaling-stroke"
              />
            );
          })}
          {ctArea && <path d={ctArea} fill={`url(#${gradId})`} />}
          {ctPath && (
            <path
              d={ctPath}
              fill="none"
              stroke="var(--rh-mon-ct)"
              strokeWidth="1.8"
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          )}
          {cuPath && (
            <path
              d={cuPath}
              fill="none"
              stroke="var(--rh-mon-cu)"
              strokeWidth="1.5"
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          )}
          {cmPath && (
            <path
              d={cmPath}
              fill="none"
              stroke="var(--rh-mon-cm)"
              strokeWidth="1.5"
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          )}
          {hoverX !== null && (
            <line
              x1={hoverX}
              y1={6}
              x2={hoverX}
              y2={h - 6}
              stroke="var(--rh-text-muted)"
              strokeDasharray="2 2"
              strokeWidth="1"
              vectorEffect="non-scaling-stroke"
            />
          )}
        </svg>

        {clampedHoverIdx !== null && hoverPt && hoverX !== null ? (
          <>
            {visibleSeries.CT && hasCt && ctCoords[clampedHoverIdx] && (
              <span
                aria-hidden="true"
                className="pointer-events-none absolute h-[7px] w-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
                style={{
                  left: `${(ctCoords[clampedHoverIdx].x / w) * 100}%`,
                  top: `${(ctCoords[clampedHoverIdx].y / h) * 100}%`,
                  backgroundColor: 'var(--rh-mon-ct)',
                }}
              />
            )}
            {visibleSeries.CU && hasCu && cuCoords[clampedHoverIdx] && (
              <span
                aria-hidden="true"
                className="pointer-events-none absolute h-[7px] w-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
                style={{
                  left: `${(cuCoords[clampedHoverIdx].x / w) * 100}%`,
                  top: `${(cuCoords[clampedHoverIdx].y / h) * 100}%`,
                  backgroundColor: 'var(--rh-mon-cu)',
                }}
              />
            )}
            {visibleSeries.CM && hasCm && cmCoords[clampedHoverIdx] && (
              <span
                aria-hidden="true"
                className="pointer-events-none absolute h-[7px] w-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
                style={{
                  left: `${(cmCoords[clampedHoverIdx].x / w) * 100}%`,
                  top: `${(cmCoords[clampedHoverIdx].y / h) * 100}%`,
                  backgroundColor: 'var(--rh-mon-cm)',
                }}
              />
            )}
            <div
              data-testid="rtt-chart-tooltip"
              className="mono pointer-events-none absolute top-1 z-10 flex items-center gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/95 px-2 py-0.5 text-[10px] shadow-sm"
              style={{
                left: hoverX > w * 0.6 ? undefined : `${Math.min(72, (hoverX / w) * 100 + 2)}%`,
                right: hoverX > w * 0.6 ? `${Math.min(72, ((w - hoverX) / w) * 100 + 2)}%` : undefined,
              }}
            >
              <span className="text-[var(--rh-text-muted)]">{formatShortTime(hoverPt.ts)}</span>
              {visibleSeries.CT && (
                <span style={{ color: 'var(--rh-mon-ct)' }}>{`CT ${hoverPt.CT > 0 ? `${Math.round(hoverPt.CT)}ms` : '--'}`}</span>
              )}
              {visibleSeries.CU && (
                <span style={{ color: 'var(--rh-mon-cu)' }}>{`CU ${hoverPt.CU > 0 ? `${Math.round(hoverPt.CU)}ms` : '--'}`}</span>
              )}
              {visibleSeries.CM && (
                <span style={{ color: 'var(--rh-mon-cm)' }}>{`CM ${hoverPt.CM > 0 ? `${Math.round(hoverPt.CM)}ms` : '--'}`}</span>
              )}
            </div>
          </>
        ) : (
          primaryRttLast && (
            <span
              aria-hidden="true"
              className="pointer-events-none absolute h-[7px] w-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
              style={{
                left: `${(primaryRttLast.x / w) * 100}%`,
                top: `${(primaryRttLast.y / h) * 100}%`,
                backgroundColor: primaryRttColor,
              }}
            />
          )
        )}
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)]/70 pt-1.5 text-[10.5px] text-[var(--rh-text-muted)]">
        <span>{t('core.monitor.detail.hoverHint')}</span>
        {rttStats && (
          <div className="flex flex-wrap items-center gap-2.5" data-testid="rtt-chart-stats">
            <span>
              {t('core.monitor.detail.statsMin')}{' '}
              <span className="mono font-medium text-[var(--rh-text-primary)]">{`${Math.round(rttStats.min)}ms`}</span>
            </span>
            <span>
              {t('core.monitor.detail.statsAvg')}{' '}
              <span className="mono font-medium text-[var(--rh-text-primary)]">{`${Math.round(rttStats.avg)}ms`}</span>
            </span>
            <span>
              {t('core.monitor.detail.statsP95')}{' '}
              <span className="mono font-medium text-[var(--rh-text-primary)]">{`${Math.round(rttStats.p95)}ms`}</span>
            </span>
            <span>
              {t('core.monitor.detail.statsMax')}{' '}
              <span className="mono font-medium text-[var(--rh-text-primary)]">{`${Math.round(rttStats.max)}ms`}</span>
            </span>
          </div>
        )}
      </div>
    </div>
  );
}

function CpuNetChart({
  item,
  locale,
  chartWindow,
  onChangeWindow,
}: {
  item: MonitorItem;
  locale: string;
  chartWindow: MonitorChartWindow;
  onChangeWindow: (w: MonitorChartWindow) => void;
}): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const gradId = useId();
  const w = 660;
  const h = 118;

  const [visibleSeries, setVisibleSeries] = useState<{ cpu: boolean; rx: boolean; tx: boolean }>({
    cpu: true,
    rx: true,
    tx: true,
  });
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  const rawCpuPoints = useMemo(() => getCpuNetSparklinePoints(item, 120), [item]);
  const cpuPoints = useMemo(
    () => filterSparklineByWindow(rawCpuPoints, chartWindow),
    [rawCpuPoints, chartWindow],
  );
  const cpuSeries = cpuPoints.map((p) => (typeof p.cpuPct === 'number' ? p.cpuPct : 0));
  const rxSeries = cpuPoints.map((p) => (typeof p.rxBps === 'number' ? p.rxBps : 0));
  const txSeries = cpuPoints.map((p) => (typeof p.txBps === 'number' ? p.txBps : 0));
  const maxCpu = Math.max(25, Math.min(100, Math.ceil(Math.max(0, ...cpuSeries) / 10) * 10));
  const maxNet = Math.max(1024, ...rxSeries, ...txSeries);
  const cpuPath = visibleSeries.cpu ? buildSvgLinePath(cpuSeries, w, h, maxCpu, 8, 10) : '';
  const cpuArea = visibleSeries.cpu ? buildSvgAreaPath(cpuSeries, w, h, maxCpu, 8, 10) : '';
  const rxPath =
    visibleSeries.rx && rxSeries.some((v) => v > 0)
      ? buildSvgLinePath(rxSeries, w, h, maxNet, 8, 10)
      : '';
  const txPath =
    visibleSeries.tx && txSeries.some((v) => v > 0)
      ? buildSvgLinePath(txSeries, w, h, maxNet, 8, 10)
      : '';
  const lastCpuPt = visibleSeries.cpu ? getSvgLastPoint(cpuSeries, w, h, maxCpu, 8, 10) : null;
  const cpuCoords = buildSvgCoords(cpuSeries, w, h, maxCpu, 8, 10);
  const rxCoords = buildSvgCoords(rxSeries, w, h, maxNet, 8, 10);
  const txCoords = buildSvgCoords(txSeries, w, h, maxNet, 8, 10);

  const clampedHoverIdx =
    hoverIdx !== null && cpuPoints.length > 0
      ? Math.max(0, Math.min(cpuPoints.length - 1, hoverIdx))
      : null;
  const hoverPt = clampedHoverIdx !== null ? cpuPoints[clampedHoverIdx] : null;
  const hoverX = clampedHoverIdx !== null ? (cpuCoords[clampedHoverIdx]?.x ?? null) : null;

  const cpuStats = computeSeriesStats(cpuSeries);
  const peakNet = Math.max(0, ...rxSeries, ...txSeries);

  const toggleSeries = (key: 'cpu' | 'rx' | 'tx') => {
    setVisibleSeries((prev) => {
      const next = { ...prev, [key]: !prev[key] };
      if (!next.cpu && !next.rx && !next.tx) return prev;
      return next;
    });
  };

  const handleMouseMove = (e: React.MouseEvent<HTMLDivElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0 || cpuPoints.length === 0) return;
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const idx = Math.round(ratio * (cpuPoints.length - 1));
    setHoverIdx(idx);
  };

  return (
    <div
      className="rh-mon-subpanel flex flex-col gap-2 border border-[var(--rh-border-subtle)] p-3"
      data-testid="monitor-detail-cpu-chart"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px]">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-semibold text-[var(--rh-text-primary)]">
            {t('core.monitor.card.cpu')} / {t('core.monitor.card.network')}
          </span>
          <span className="mono text-[10px] text-[var(--rh-text-muted)]">{`0-${maxCpu}%`}</span>
          <ChartWindowSwitcher
            value={chartWindow}
            locale={locale}
            onChange={onChangeWindow}
            testIdPrefix="cpu-chart"
          />
        </div>
        <div className="mono flex flex-wrap items-center gap-1.5 text-[11px] tabular-nums">
          <button
            type="button"
            aria-pressed={visibleSeries.cpu}
            data-testid="cpu-legend-cpu"
            onClick={() => toggleSeries('cpu')}
            className={cn(
              'inline-flex cursor-pointer items-center gap-1 rounded border px-1.5 py-0.5 text-[10.5px] text-[var(--rh-mon-accent)] transition-opacity',
              visibleSeries.cpu
                ? 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] opacity-100'
                : 'border-transparent bg-transparent opacity-40',
            )}
          >
            <span>
              CPU <AnimatedMetric value={item.cpuPct} format={(v) => `${v.toFixed(1)}%`} />
            </span>
          </button>
          <button
            type="button"
            aria-pressed={visibleSeries.rx}
            data-testid="cpu-legend-rx"
            onClick={() => toggleSeries('rx')}
            className={cn(
              'inline-flex cursor-pointer items-center gap-0.5 rounded border px-1.5 py-0.5 text-[10.5px] text-[var(--rh-mon-rx)] transition-opacity',
              visibleSeries.rx
                ? 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] opacity-100'
                : 'border-transparent bg-transparent opacity-40',
            )}
          >
            <ArrowDownIcon className="h-3 w-3" />
            <AnimatedMetric value={item.netRxBps} format={(v) => formatBps(v)} />
          </button>
          <button
            type="button"
            aria-pressed={visibleSeries.tx}
            data-testid="cpu-legend-tx"
            onClick={() => toggleSeries('tx')}
            className={cn(
              'inline-flex cursor-pointer items-center gap-0.5 rounded border px-1.5 py-0.5 text-[10.5px] text-[var(--rh-mon-tx)] transition-opacity',
              visibleSeries.tx
                ? 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] opacity-100'
                : 'border-transparent bg-transparent opacity-40',
            )}
          >
            <ArrowUpIcon className="h-3 w-3" />
            <AnimatedMetric value={item.netTxBps} format={(v) => formatBps(v)} />
          </button>
        </div>
      </div>

      {cpuPoints.length >= 1 ? (
        <div
          className="relative w-full cursor-crosshair select-none"
          style={{ height: h }}
          data-testid="cpu-chart-canvas"
          onMouseMove={handleMouseMove}
          onMouseLeave={() => setHoverIdx(null)}
        >
          <svg
            viewBox={`0 0 ${w} ${h}`}
            preserveAspectRatio="none"
            className="block h-full w-full overflow-visible"
            role="img"
            aria-label="CPU"
          >
            <defs>
              <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--rh-mon-accent)" stopOpacity="0.24" />
                <stop offset="100%" stopColor="var(--rh-mon-accent)" stopOpacity="0.01" />
              </linearGradient>
            </defs>
            {[0.25, 0.5, 0.75].map((ratio) => {
              const y = 10 + (h - 20) * ratio;
              return (
                <line
                  key={ratio}
                  x1={8}
                  y1={y}
                  x2={w - 8}
                  y2={y}
                  stroke="var(--rh-border-subtle)"
                  strokeDasharray="3 3"
                  strokeWidth="1"
                  vectorEffect="non-scaling-stroke"
                />
              );
            })}
            {cpuArea && <path d={cpuArea} fill={`url(#${gradId})`} />}
            {cpuPath && (
              <path
                d={cpuPath}
                fill="none"
                stroke="var(--rh-mon-accent)"
                strokeWidth="1.8"
                strokeLinecap="round"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
              />
            )}
            {rxPath && (
              <path
                d={rxPath}
                fill="none"
                stroke="var(--rh-mon-rx)"
                strokeDasharray="4 2"
                strokeWidth="1.4"
                strokeLinecap="round"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
              />
            )}
            {txPath && (
              <path
                d={txPath}
                fill="none"
                stroke="var(--rh-mon-tx)"
                strokeDasharray="2 2"
                strokeWidth="1.4"
                strokeLinecap="round"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
              />
            )}
            {hoverX !== null && (
              <line
                x1={hoverX}
                y1={6}
                x2={hoverX}
                y2={h - 6}
                stroke="var(--rh-text-muted)"
                strokeDasharray="2 2"
                strokeWidth="1"
                vectorEffect="non-scaling-stroke"
              />
            )}
          </svg>

          {clampedHoverIdx !== null && hoverPt && hoverX !== null ? (
            <>
              {visibleSeries.cpu && cpuCoords[clampedHoverIdx] && (
                <span
                  aria-hidden="true"
                  className="pointer-events-none absolute h-[7px] w-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
                  style={{
                    left: `${(cpuCoords[clampedHoverIdx].x / w) * 100}%`,
                    top: `${(cpuCoords[clampedHoverIdx].y / h) * 100}%`,
                    backgroundColor: 'var(--rh-mon-accent)',
                  }}
                />
              )}
              {visibleSeries.rx && rxPath && rxCoords[clampedHoverIdx] && (
                <span
                  aria-hidden="true"
                  className="pointer-events-none absolute h-[6px] w-[6px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
                  style={{
                    left: `${(rxCoords[clampedHoverIdx].x / w) * 100}%`,
                    top: `${(rxCoords[clampedHoverIdx].y / h) * 100}%`,
                    backgroundColor: 'var(--rh-mon-rx)',
                  }}
                />
              )}
              {visibleSeries.tx && txPath && txCoords[clampedHoverIdx] && (
                <span
                  aria-hidden="true"
                  className="pointer-events-none absolute h-[6px] w-[6px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
                  style={{
                    left: `${(txCoords[clampedHoverIdx].x / w) * 100}%`,
                    top: `${(txCoords[clampedHoverIdx].y / h) * 100}%`,
                    backgroundColor: 'var(--rh-mon-tx)',
                  }}
                />
              )}
              <div
                data-testid="cpu-chart-tooltip"
                className="mono pointer-events-none absolute top-1 z-10 flex items-center gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/95 px-2 py-0.5 text-[10px] shadow-sm"
                style={{
                  left: hoverX > w * 0.6 ? undefined : `${Math.min(68, (hoverX / w) * 100 + 2)}%`,
                  right:
                    hoverX > w * 0.6
                      ? `${Math.min(68, ((w - hoverX) / w) * 100 + 2)}%`
                      : undefined,
                }}
              >
                <span className="text-[var(--rh-text-muted)]">{formatShortTime(hoverPt.ts)}</span>
                {visibleSeries.cpu && (
                  <span style={{ color: 'var(--rh-mon-accent)' }}>
                    {`CPU ${(hoverPt.cpuPct ?? 0).toFixed(1)}%`}
                  </span>
                )}
                {visibleSeries.rx && (
                  <span style={{ color: 'var(--rh-mon-rx)' }}>
                    {`RX ${formatBps(hoverPt.rxBps ?? 0)}`}
                  </span>
                )}
                {visibleSeries.tx && (
                  <span style={{ color: 'var(--rh-mon-tx)' }}>
                    {`TX ${formatBps(hoverPt.txBps ?? 0)}`}
                  </span>
                )}
              </div>
            </>
          ) : (
            lastCpuPt && (
              <span
                aria-hidden="true"
                className="pointer-events-none absolute h-[7px] w-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--rh-bg-surface)]"
                style={{
                  left: `${(lastCpuPt.x / w) * 100}%`,
                  top: `${(lastCpuPt.y / h) * 100}%`,
                  backgroundColor: 'var(--rh-mon-accent)',
                }}
              />
            )
          )}
          <span className="mono pointer-events-none absolute left-1.5 top-0.5 text-[9.5px] text-[var(--rh-text-muted)]/80">
            {`${maxCpu}%`}
          </span>
          <span className="mono pointer-events-none absolute bottom-0.5 left-1.5 text-[9.5px] text-[var(--rh-text-muted)]/80">
            0%
          </span>
        </div>
      ) : (
        <div className="grid grid-cols-3 gap-2 pt-1">
          <div className="flex flex-col gap-1">
            <div className="flex justify-between text-[11px]">
              <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.cpu')}</span>
              <span className="mono">
                <AnimatedMetric value={item.cpuPct} format={(v) => `${Math.round(v)}%`} />
              </span>
            </div>
            <Progress value={Math.min(100, Math.round(item.cpuPct))} />
          </div>
          <div className="flex flex-col gap-1">
            <div className="flex justify-between text-[11px]">
              <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.memory')}</span>
              <span className="mono">
                <AnimatedMetric value={item.memPct} format={(v) => `${Math.round(v)}%`} />
              </span>
            </div>
            <Progress value={Math.min(100, Math.round(item.memPct))} />
          </div>
          <div className="flex flex-col gap-1">
            <div className="flex justify-between text-[11px]">
              <span className="text-[var(--rh-text-muted)]">{t('core.monitor.card.disk')}</span>
              <span className="mono">
                <AnimatedMetric value={item.diskUsedPct} format={(v) => `${Math.round(v)}%`} />
              </span>
            </div>
            <Progress value={Math.min(100, Math.round(item.diskUsedPct))} />
          </div>
        </div>
      )}

      {cpuStats && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)]/70 pt-1.5 text-[10.5px] text-[var(--rh-text-muted)]">
          <span>{t('core.monitor.detail.hoverHint')}</span>
          <div className="flex flex-wrap items-center gap-2.5">
            <span>
              {t('core.monitor.detail.statsAvg')}{' '}
              <span className="mono font-medium text-[var(--rh-text-primary)]">{`${cpuStats.avg.toFixed(1)}%`}</span>
            </span>
            <span>
              {t('core.monitor.detail.statsMax')}{' '}
              <span className="mono font-medium text-[var(--rh-text-primary)]">{`${cpuStats.max.toFixed(1)}%`}</span>
            </span>
            {peakNet > 0 && (
              <span>
                NET{' '}
                <span className="mono font-medium text-[var(--rh-text-primary)]">
                  {formatBps(peakNet)}
                </span>
              </span>
            )}
          </div>
        </div>
      )}

      {item.isSharedContainer && (
        <div
          data-testid="monitor-container-cpu-hint"
          className="flex items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]/75 px-2 py-1 text-[11px] text-[var(--rh-text-muted)]"
        >
          <InfoIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-brand-text)]" />
          <span>
            {t('core.monitor.sharedContainerDetailHint', { virt: item.virt || 'container' })}
          </span>
        </div>
      )}
    </div>
  );
}

export function MonitorDetailDialog({
  item,
  items = [],
  skin = 'routehelm',
  panelUrl,
  locale,
  onClose,
  onSelectItem,
  onOpenHostSsh,
  onOpenHostSftp,
  onOpenHostOverview,
  onRunHostFlow,
  onAskAgent,
}: MonitorDetailDialogProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [tab, setTab] = useState<'overview' | 'facts' | 'nodes'>('overview');
  const [chartWindow, setChartWindow] = useState<MonitorChartWindow>('all');
  const [copiedIp, setCopiedIp] = useState(false);
  const [copiedSsh, setCopiedSsh] = useState(false);
  const copyIpTimerRef = useRef<number | null>(null);
  const copySshTimerRef = useRef<number | null>(null);

  const itemKey = item?.key ?? '';
  useEffect(() => {
    setTab('overview');
    if (copyIpTimerRef.current !== null) {
      window.clearTimeout(copyIpTimerRef.current);
      copyIpTimerRef.current = null;
    }
    if (copySshTimerRef.current !== null) {
      window.clearTimeout(copySshTimerRef.current);
      copySshTimerRef.current = null;
    }
    setCopiedIp(false);
    setCopiedSsh(false);
    return () => {
      if (copyIpTimerRef.current !== null) {
        window.clearTimeout(copyIpTimerRef.current);
        copyIpTimerRef.current = null;
      }
      if (copySshTimerRef.current !== null) {
        window.clearTimeout(copySshTimerRef.current);
        copySshTimerRef.current = null;
      }
    };
  }, [itemKey]);

  const currentIdx = useMemo(
    () => (item ? items.findIndex((it) => it.key === item.key) : -1),
    [item, items],
  );
  const canNavigate = Boolean(onSelectItem && items.length > 1 && currentIdx >= 0);

  useEffect(() => {
    if (!item || !canNavigate || !onSelectItem) return;
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.isContentEditable ||
          target.getAttribute('role') === 'tab')
      ) {
        return;
      }
      if (e.key === 'ArrowLeft') {
        e.preventDefault();
        const prevIdx = (currentIdx - 1 + items.length) % items.length;
        onSelectItem(items[prevIdx].key);
      } else if (e.key === 'ArrowRight') {
        e.preventDefault();
        const nextIdx = (currentIdx + 1) % items.length;
        onSelectItem(items[nextIdx].key);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [item, canNavigate, currentIdx, items, onSelectItem]);

  const safePanelUrl = parseStrictHttpUrl(panelUrl);
  const safeConsoleUrl = parseStrictHttpUrl(item?.hostRecord?.consoleUrl);
  const hostNotes = item?.hostRecord?.notes?.trim() ?? '';
  const sshCommand = item ? buildSshCommand(item) : '';

  const factsRows = useMemo(() => {
    if (!item) return [];
    const regionProvider = [item.region, item.provider].filter(Boolean).join(' · ') || '--';
    const expireSummary = item.expireDate
      ? item.expireDaysLeft != null
        ? item.expireDaysLeft <= 0
          ? `${item.expireDate} (${t('core.monitor.card.expired')})`
          : `${item.expireDate} (${t('core.monitor.card.expireDays', { days: item.expireDaysLeft })})`
        : item.expireDate
      : '--';
    const monthlySplit =
      item.monthRxBytes > 0 || item.monthTxBytes > 0
        ? `RX ${formatBytesCompact(item.monthRxBytes)} / TX ${formatBytesCompact(item.monthTxBytes)}`
        : '--';
    return [
      { label: t('core.monitor.detail.factOs'), val: item.os || '--', mono: !hasCjk(item.os) },
      { label: t('core.monitor.detail.factArch'), val: item.arch || '--', mono: true },
      { label: t('core.monitor.detail.factVirt'), val: item.virt || '--', mono: !hasCjk(item.virt) },
      { label: t('core.monitor.detail.factIp'), val: item.ip || '--', mono: true },
      { label: t('core.monitor.detail.factRegion'), val: regionProvider, mono: false },
      {
        label: t('core.monitor.detail.factCpuCores'),
        val: item.cpuCores > 0 ? t('core.monitor.card.cores', { count: item.cpuCores }) : '--',
        mono: false,
      },
      {
        label: t('core.monitor.detail.factMemorySpec'),
        val: formatMemSpec(item.memUsedMb, item.memTotalMb),
        mono: true,
      },
      {
        label: t('core.monitor.detail.factSwap'),
        val: (item.swapUsedMb ?? 0) > 0 ? `${Math.round(item.swapUsedMb ?? 0)} MB` : '0 MB',
        mono: true,
      },
      {
        label: t('core.monitor.detail.factDiskSpec'),
        val: formatDiskSpec(item.diskUsedGb, item.diskTotalGb, item.diskUsedPct),
        mono: true,
      },
      {
        label: t('core.monitor.detail.factMonthlySplit'),
        val: monthlySplit,
        mono: true,
      },
      {
        label: t('core.monitor.detail.factExpire'),
        val: expireSummary,
        mono: !hasCjk(expireSummary),
      },
      {
        label: t('core.monitor.detail.factAgentVer'),
        val: item.agentVersion || '--',
        mono: true,
      },
      {
        label: t('core.monitor.detail.factLastReport'),
        val: formatShortTime(item.lastReportAt),
        mono: true,
      },
      {
        label: t('core.monitor.card.uptime'),
        val: item.uptimeSec > 0 ? formatUptimeShort(item.uptimeSec) : '--',
        mono: true,
      },
    ];
  }, [item, locale]);

  const handleCopyIp = (rawIp: string) => {
    const clean = rawIp.trim();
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

  const handleCopySsh = () => {
    if (!sshCommand || typeof navigator === 'undefined' || !navigator.clipboard?.writeText) return;
    void navigator.clipboard
      .writeText(sshCommand)
      .then(() => {
        if (copySshTimerRef.current !== null) {
          window.clearTimeout(copySshTimerRef.current);
        }
        setCopiedSsh(true);
        copySshTimerRef.current = window.setTimeout(() => {
          copySshTimerRef.current = null;
          setCopiedSsh(false);
        }, 1400);
      })
      .catch(() => {});
  };

  return (
    <Dialog
      open={Boolean(item)}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogPopup
        className="flex max-h-[88vh] w-[94vw] max-w-[820px] flex-col overflow-hidden"
        closeLabel={t('core.agent.drawer.close')}
        data-testid="monitor-detail-dialog"
        data-monitor-skin={skin}
      >
        {item && (
          <>
            <DialogHeader className="pb-2">
              <div className="flex flex-wrap items-center justify-between gap-2 pr-7">
                <div className="flex flex-wrap items-center gap-2">
                  <DialogTitle className="flex items-center gap-2">
                    <ActivityIcon className="h-4 w-4 text-[var(--rh-mon-accent)]" />
                    {item.regionCode && (
                      <span className="mono rounded bg-[var(--rh-mon-chip-bg)] px-1.5 py-0.5 text-[10.5px] font-semibold text-[var(--rh-mon-chip-fg)]">
                        {stripCjkInMono(item.regionCode)}
                      </span>
                    )}
                    <span>{item.name}</span>
                  </DialogTitle>
                  <Badge variant={item.online ? 'success' : 'danger'}>
                    {item.online ? t('core.monitor.card.online') : t('core.monitor.card.offline')}
                  </Badge>
                  {!item.bound && (
                    <Badge variant="warning">{t('core.monitor.card.unboundBadge')}</Badge>
                  )}
                  {item.agentVersion && (
                    <Badge variant="neutral" className="mono text-[10px]">
                      {stripCjkInMono(item.agentVersion)}
                    </Badge>
                  )}
                </div>

                {canNavigate && onSelectItem && (
                  <div className="flex items-center gap-1" data-testid="monitor-detail-nav">
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="monitor-detail-prev-btn"
                      aria-label={t('core.monitor.detail.prevNode')}
                      onClick={() => {
                        const prevIdx = (currentIdx - 1 + items.length) % items.length;
                        onSelectItem(items[prevIdx].key);
                      }}
                    >
                      <ChevronLeftIcon className="h-3.5 w-3.5" />
                    </Button>
                    <span className="mono px-1 text-[10.5px] text-[var(--rh-text-muted)]">
                      {`${currentIdx + 1}/${items.length}`}
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="monitor-detail-next-btn"
                      aria-label={t('core.monitor.detail.nextNode')}
                      onClick={() => {
                        const nextIdx = (currentIdx + 1) % items.length;
                        onSelectItem(items[nextIdx].key);
                      }}
                    >
                      <ChevronRightIcon className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                )}
              </div>

              <DialogDescription className="flex flex-wrap items-center gap-2">
                {item.ip && (
                  <button
                    type="button"
                    data-testid="monitor-detail-copy-ip-btn"
                    aria-label={t('core.monitor.detail.copyIp')}
                    title={
                      copiedIp
                        ? t('core.monitor.card.copiedIp')
                        : t('core.monitor.detail.copyIp')
                    }
                    onClick={() => handleCopyIp(item.ip)}
                    className="inline-flex cursor-pointer items-center gap-1 rounded px-1 py-0.5 text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
                  >
                    <span className="mono">{stripCjkInMono(item.ip)}</span>
                    {copiedIp ? (
                      <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                    ) : (
                      <CopyIcon className="h-2.5 w-2.5 opacity-70" />
                    )}
                  </button>
                )}
                {item.region && <span>· {item.region}</span>}
                {item.provider && <span>· {item.provider}</span>}
                {item.lastReportAt && (
                  <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                    · SYNC {formatShortTime(item.lastReportAt)}
                  </span>
                )}
              </DialogDescription>
            </DialogHeader>

            <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 py-3 text-[12px]">
              {!item.bound && (
                <Alert variant="warning">
                  <AlertDescription>{t('core.monitor.detail.unboundNotice')}</AlertDescription>
                </Alert>
              )}

              <Tabs
                value={tab}
                onValueChange={(v) => setTab(v as 'overview' | 'facts' | 'nodes')}
                className="flex flex-col gap-3"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <TabsList variant="segmented" aria-label={t('core.monitor.detail.title')}>
                    <TabsTab
                      value="overview"
                      variant="segmented"
                      data-testid="monitor-detail-tab-overview"
                    >
                      {t('core.monitor.detail.tabOverview')}
                    </TabsTab>
                    <TabsTab
                      value="facts"
                      variant="segmented"
                      data-testid="monitor-detail-tab-facts"
                    >
                      {t('core.monitor.detail.tabFacts')}
                    </TabsTab>
                    <TabsTab
                      value="nodes"
                      variant="segmented"
                      data-testid="monitor-detail-tab-nodes"
                    >
                      {t('core.monitor.detail.tabNodes')} ({item.nodes.length})
                    </TabsTab>
                  </TabsList>

                  <div className="flex flex-wrap items-center gap-1.5">
                    {sshCommand && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="monitor-detail-copy-ssh-btn"
                        title={sshCommand}
                        onClick={handleCopySsh}
                      >
                        {copiedSsh ? (
                          <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                        ) : (
                          <CopyIcon className="h-3 w-3" />
                        )}
                        <span>
                          {copiedSsh
                            ? t('core.monitor.detail.copiedSsh')
                            : t('core.monitor.detail.copySshBtn')}
                        </span>
                      </Button>
                    )}
                    {item.bound && item.hostId && onOpenHostSsh && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="monitor-detail-ssh-btn"
                        onClick={() => {
                          onClose();
                          onOpenHostSsh(item.hostId as string);
                        }}
                      >
                        <TerminalIcon className="h-3 w-3" />
                        <span>{t('core.monitor.detail.openSshBtn')}</span>
                      </Button>
                    )}
                    {item.bound && item.hostId && onOpenHostSftp && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="monitor-detail-sftp-btn"
                        onClick={() => {
                          onClose();
                          onOpenHostSftp(item.hostId as string);
                        }}
                      >
                        <FolderOpenIcon className="h-3 w-3" />
                        <span>{t('core.monitor.detail.openSftpBtn')}</span>
                      </Button>
                    )}
                    {item.bound && item.hostId && onRunHostFlow && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="monitor-detail-flow-btn"
                        onClick={() => {
                          onClose();
                          onRunHostFlow(item.hostId as string);
                        }}
                      >
                        <PlayIcon className="h-3 w-3" />
                        <span>{t('core.monitor.detail.runFlowBtn')}</span>
                      </Button>
                    )}
                    {onAskAgent && (
                      <Button
                        type="button"
                        size="xs"
                        variant="agent"
                        data-testid="monitor-detail-agent-btn"
                        onClick={() => {
                          onClose();
                          onAskAgent(item);
                        }}
                      >
                        <BotIcon className="h-3 w-3" />
                        <span>{t('core.monitor.detail.askAgentBtn')}</span>
                      </Button>
                    )}
                  </div>
                </div>

                <TabsPanel value="overview" className="flex flex-col gap-2.5">
                  <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                    <div className="rh-mon-subpanel flex flex-col justify-between gap-1 border border-[var(--rh-border-subtle)] p-2.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-muted)]">
                        <span className="flex items-center gap-1">
                          <span>{t('core.monitor.card.cpu')}</span>
                          {item.isSharedContainer && (
                            <span
                              className="mono rounded bg-[var(--rh-bg-surface)] px-1 text-[9.5px] text-[var(--rh-text-muted)]"
                              title={t('core.monitor.sharedContainerHint', {
                                virt: item.virt || 'container',
                              })}
                            >
                              {stripCjkInMono(item.virt || 'container')}
                            </span>
                          )}
                        </span>
                        <CpuIcon className="h-3 w-3" />
                      </div>
                      <div className="mono text-[15px] font-semibold">
                        <AnimatedMetric value={item.cpuPct} format={(v) => `${v.toFixed(1)}%`} />
                      </div>
                      <Progress
                        value={Math.min(100, Math.round(item.cpuPct))}
                        variant={item.isSharedContainer ? 'default' : usageVariant(item.cpuPct)}
                      />
                    </div>

                    <div className="rh-mon-subpanel flex flex-col justify-between gap-1 border border-[var(--rh-border-subtle)] p-2.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-muted)]">
                        <span>{t('core.monitor.card.memory')}</span>
                        <ServerIcon className="h-3 w-3" />
                      </div>
                      <div className="flex items-baseline justify-between gap-1">
                        <span className="mono text-[15px] font-semibold">
                          <AnimatedMetric value={item.memPct} format={(v) => `${v.toFixed(1)}%`} />
                        </span>
                        <span className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                          <AnimatedMetric
                            value={item.memUsedMb}
                            format={(v) => formatMemSpec(v, item.memTotalMb)}
                          />
                        </span>
                      </div>
                      <Progress
                        value={Math.min(100, Math.round(item.memPct))}
                        variant={usageVariant(item.memPct)}
                      />
                    </div>

                    <div className="rh-mon-subpanel flex flex-col justify-between gap-1 border border-[var(--rh-border-subtle)] p-2.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-muted)]">
                        <span>{t('core.monitor.card.disk')}</span>
                        <HardDriveIcon className="h-3 w-3" />
                      </div>
                      <div className="flex items-baseline justify-between gap-1">
                        <span className="mono text-[15px] font-semibold">
                          <AnimatedMetric
                            value={item.diskUsedPct}
                            format={(v) => `${Math.round(v)}%`}
                          />
                        </span>
                        <span className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                          {formatDiskSpec(item.diskUsedGb, item.diskTotalGb, item.diskUsedPct)}
                        </span>
                      </div>
                      <Progress
                        value={Math.min(100, Math.round(item.diskUsedPct))}
                        variant={usageVariant(item.diskUsedPct)}
                      />
                    </div>

                    <div className="rh-mon-subpanel flex flex-col justify-between gap-1 border border-[var(--rh-border-subtle)] p-2.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--rh-text-muted)]">
                        <span className="truncate">{t('core.monitor.card.monthlyTraffic')}</span>
                        {item.monthlyQuotaGb > 0 && (
                          <span
                            className={`mono text-[10px] ${
                              item.quotaWarn ? 'font-semibold text-[var(--rh-danger)]' : ''
                            }`}
                          >
                            {item.quotaPct}%
                          </span>
                        )}
                      </div>
                      <div className="flex items-baseline justify-between gap-1">
                        <span className="mono text-[14px] font-semibold">
                          <AnimatedMetric
                            value={item.monthRxBytes + item.monthTxBytes}
                            format={(v) => formatBytesCompact(v)}
                          />
                        </span>
                        <span className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                          {item.monthlyQuotaGb > 0 ? `/ ${item.monthlyQuotaGb} GB` : '--'}
                        </span>
                      </div>
                      <Progress
                        value={item.monthlyQuotaGb > 0 ? Math.min(100, item.quotaPct) : 0}
                        variant={
                          item.quotaWarn || item.quotaPct >= 90
                            ? 'danger'
                            : item.quotaPct >= 75
                              ? 'warning'
                              : 'default'
                        }
                      />
                    </div>
                  </div>

                  <MultiSeriesRttChart
                    item={item}
                    locale={locale}
                    chartWindow={chartWindow}
                    onChangeWindow={setChartWindow}
                  />
                  <CpuNetChart
                    item={item}
                    locale={locale}
                    chartWindow={chartWindow}
                    onChangeWindow={setChartWindow}
                  />
                </TabsPanel>

                <TabsPanel value="facts" className="flex flex-col gap-3">
                  <div
                    className="grid grid-cols-1 gap-2 sm:grid-cols-2"
                    data-testid="monitor-detail-facts-grid"
                  >
                    {factsRows.map((row) => (
                      <div
                        key={row.label}
                        className="rh-mon-subpanel flex flex-col gap-0.5 border border-[var(--rh-border-subtle)] px-3 py-2"
                      >
                        <span className="text-[11px] text-[var(--rh-text-muted)]">{row.label}</span>
                        <span
                          className={`${row.mono ? 'mono ' : ''}truncate text-[12.5px] font-medium text-[var(--rh-text-primary)]`}
                        >
                          {row.mono ? stripCjkInMono(row.val) : row.val}
                        </span>
                      </div>
                    ))}

                    {safeConsoleUrl && (
                      <div className="rh-mon-subpanel flex flex-col gap-0.5 border border-[var(--rh-border-subtle)] px-3 py-2">
                        <span className="text-[11px] text-[var(--rh-text-muted)]">
                          {t('host.route.consoleUrlLabel')}
                        </span>
                        <button
                          type="button"
                          data-testid="monitor-detail-console-url-link"
                          onClick={() => void openExternalUrl(safeConsoleUrl)}
                          className="mono inline-flex min-w-0 cursor-pointer items-center gap-1 truncate text-left text-[12px] font-medium text-[var(--rh-brand-text)] hover:underline"
                        >
                          <ExternalLinkIcon className="h-3 w-3 shrink-0" />
                          <span className="truncate">{stripCjkInMono(safeConsoleUrl)}</span>
                        </button>
                      </div>
                    )}

                    {hostNotes && (
                      <div className="rh-mon-subpanel flex flex-col gap-0.5 border border-[var(--rh-border-subtle)] px-3 py-2">
                        <span className="text-[11px] text-[var(--rh-text-muted)]">
                          {t('host.add.notes')}
                        </span>
                        <span
                          data-testid="monitor-detail-host-notes"
                          className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]"
                          title={hostNotes}
                        >
                          {hostNotes}
                        </span>
                      </div>
                    )}
                  </div>

                  {item.tags.length > 0 && (
                    <div className="flex flex-wrap items-center gap-1.5">
                      {item.tags.map((tag) => (
                        <Badge key={tag} variant="neutral" className="text-[10.5px]">
                          {tag}
                        </Badge>
                      ))}
                    </div>
                  )}
                </TabsPanel>

                <TabsPanel value="nodes" className="flex flex-col gap-2">
                  {item.nodes.length === 0 ? (
                    <div className="rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] py-8 text-center text-[11.5px] text-[var(--rh-text-muted)]">
                      {t('core.monitor.detail.nodesEmpty')}
                    </div>
                  ) : (
                    item.nodes.map((node) => (
                      <div
                        key={node.id}
                        className="rh-mon-subpanel flex flex-wrap items-center justify-between gap-2 border border-[var(--rh-border-subtle)] px-3 py-2"
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <Share2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-mon-accent)]" />
                          <div className="min-w-0">
                            <div className="truncate font-medium text-[var(--rh-text-primary)]">
                              {node.name}
                            </div>
                            <div className="mono truncate text-[10.5px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(`${node.protocol.toUpperCase()} / ${node.server}:${node.port}`)}
                            </div>
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <Badge variant="primary" className="mono text-[10px]">
                            {stripCjkInMono(node.tier)}
                          </Badge>
                          {node.throughputMbps > 0 && (
                            <Badge variant="success" className="mono text-[10px]">
                              {`${node.throughputMbps.toFixed(1)} Mbps`}
                            </Badge>
                          )}
                          {node.rttMs > 0 && (
                            <Badge variant="neutral" className="mono text-[10px]">
                              {`${node.rttMs}ms`}
                            </Badge>
                          )}
                        </div>
                      </div>
                    ))
                  )}
                </TabsPanel>
              </Tabs>
            </div>

            <DialogFooter className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                {item.bound && item.hostId && onOpenHostOverview && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="monitor-detail-open-host-btn"
                    onClick={() => {
                      onClose();
                      onOpenHostOverview(item.hostId as string);
                    }}
                  >
                    <ServerIcon className="h-3 w-3" />
                    <span>{t('core.monitor.detail.openHostBtn')}</span>
                  </Button>
                )}
                {safePanelUrl && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="monitor-detail-open-panel-btn"
                    onClick={() => void openExternalUrl(safePanelUrl)}
                  >
                    <ExternalLinkIcon className="h-3 w-3" />
                    <span>{t('core.monitor.openWebPanelBtn')}</span>
                  </Button>
                )}
              </div>
              <Button type="button" size="sm" variant="primary" onClick={onClose}>
                {t('core.agent.capsModal.close')}
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogPopup>
    </Dialog>
  );
}
