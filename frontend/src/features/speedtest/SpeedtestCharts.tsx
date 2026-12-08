import type * as React from 'react';
import { memo, useId, useMemo, useState } from 'react';
import { Badge } from '@/components/ui';
import type { RouteHopDTO } from '@/lib/speedtest-types';
import { stripCjkInMono } from '@/lib/i18n';

export interface PingStripProps {
  pings: number[];
  totalBars?: number;
  height?: number;
  compact?: boolean;
  isZh?: boolean;
}

export const PingStrip = memo(function PingStrip({
  pings,
  totalBars = 40,
  height = 46,
  compact = false,
  isZh = true,
}: PingStripProps): React.ReactElement {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  const stats = useMemo(() => {
    const valid = pings.filter((v) => v >= 0);
    const lossCount = pings.filter((v) => v < 0).length;
    if (valid.length === 0) {
      return { minMs: 0, medMs: 0, maxMs: 100, spikeCount: 0, lossCount };
    }
    const sorted = [...valid].sort((a, b) => a - b);
    const mid = Math.floor(sorted.length / 2);
    const medMs =
      sorted.length % 2 === 1 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
    const minMs = sorted[0];
    const maxVal = sorted[sorted.length - 1];
    const spikeThreshold = Math.max(medMs * 1.35, medMs + 25);
    const spikeCount = valid.filter((v) => v > spikeThreshold).length;
    return {
      minMs,
      medMs,
      maxMs: Math.max(medMs * 1.6, maxVal, 40),
      spikeCount,
      lossCount,
    };
  }, [pings]);

  const slots = useMemo(() => {
    const arr: Array<number | null> = [];
    for (let i = 0; i < totalBars; i += 1) {
      arr.push(i < pings.length ? pings[i] : null);
    }
    return arr;
  }, [pings, totalBars]);

  const spikeThreshold = Math.max(stats.medMs * 1.35, stats.medMs + 25);
  const severeThreshold = Math.max(stats.medMs * 2.2, stats.medMs + 80);
  const medLineBottomPct =
    stats.medMs > 0 ? Math.max(18, Math.min(92, Math.round((stats.medMs / stats.maxMs) * 100))) : 0;

  const hoveredVal = hoverIdx !== null && hoverIdx < pings.length ? pings[hoverIdx] : undefined;

  return (
    <div className="flex flex-col gap-1" data-testid="speedtest-ping-strip">
      <div
        className="relative flex w-full items-end gap-[2px] overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1.5"
        style={{ height }}
        onMouseLeave={() => setHoverIdx(null)}
      >
        {medLineBottomPct > 0 && pings.length > 0 && (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-x-2 border-t border-dashed border-[var(--rh-text-muted)]/35"
            style={{ bottom: `${medLineBottomPct}%` }}
          />
        )}
        {slots.map((val, idx) => {
          if (val === null) {
            return (
              <span
                key={idx}
                className="flex-1 rounded-[1.5px] bg-[var(--rh-border-default)] opacity-30"
                style={{ height: '18%' }}
              />
            );
          }
          if (val < 0) {
            return (
              <span
                key={idx}
                onMouseEnter={compact ? undefined : () => setHoverIdx(idx)}
                title={`#${idx + 1}: LOSS`}
                className="flex-1 cursor-pointer rounded-[1.5px] bg-[var(--rh-danger)]"
                style={{ height: '100%' }}
              />
            );
          }
          const ratio = Math.max(0.2, Math.min(1, val / stats.maxMs));
          // Color relative to this node's own median baseline:
          // - Green: steady near baseline
          // - Amber: noticeable latency spike (跳 Ping)
          // - Red: severe stall (>2.2x baseline)
          let barColor = '#16a34a';
          if (val >= severeThreshold) barColor = 'var(--rh-danger)';
          else if (val > spikeThreshold) barColor = '#d97706';

          return (
            <span
              key={idx}
              onMouseEnter={compact ? undefined : () => setHoverIdx(idx)}
              title={compact ? undefined : `#${idx + 1}: ${val.toFixed(1)} ms`}
              className="flex-1 cursor-pointer rounded-[1.5px] transition-all duration-150 hover:opacity-80"
              style={{
                height: `${Math.round(ratio * 100)}%`,
                backgroundColor: barColor,
              }}
            />
          );
        })}
      </div>

      {!compact && pings.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-[10.5px] text-[var(--rh-text-muted)]">
          {hoveredVal !== undefined && hoverIdx !== null ? (
            <span className="font-medium text-[var(--rh-text-primary)]">
              {hoveredVal < 0
                ? isZh
                  ? `第 ${hoverIdx + 1}/${pings.length} 次探测：超时丢包`
                  : `Probe #${hoverIdx + 1}/${pings.length}: Packet Loss`
                : isZh
                  ? `第 ${hoverIdx + 1}/${pings.length} 次探测：${hoveredVal.toFixed(1)} ms${
                      hoveredVal > spikeThreshold
                        ? `（跳 Ping +${(hoveredVal - stats.medMs).toFixed(0)}ms）`
                        : '（平稳）'
                    }`
                  : `Probe #${hoverIdx + 1}/${pings.length}: ${hoveredVal.toFixed(1)} ms`}
            </span>
          ) : (
            <div className="flex flex-wrap items-center gap-2.5">
              <span>
                {isZh ? '最快 ' : 'Min '}
                <span className="mono text-[var(--rh-text-secondary)]">
                  {stripCjkInMono(`${stats.minMs.toFixed(0)}ms`)}
                </span>
              </span>
              <span>
                {isZh ? '基准虚线 ' : 'Median '}
                <span className="mono text-[var(--rh-text-secondary)]">
                  {stripCjkInMono(`${stats.medMs.toFixed(0)}ms`)}
                </span>
              </span>
              <span>
                {isZh ? '最高尖峰 ' : 'Max Spike '}
                <span className="mono text-[var(--rh-text-secondary)]">
                  {stripCjkInMono(
                    `${Math.max(...pings.filter((v) => v >= 0), 0).toFixed(0)}ms`,
                  )}
                </span>
              </span>
              <span>
                {stats.spikeCount === 0 && stats.lossCount === 0
                  ? isZh
                    ? '全程平稳无跳 Ping'
                    : 'Steady (0 spikes)'
                  : isZh
                    ? `跳 Ping ${stats.spikeCount} 次 · 丢包 ${stats.lossCount} 次`
                    : `${stats.spikeCount} spike(s) · ${stats.lossCount} loss`}
              </span>
            </div>
          )}

          <div className="flex items-center gap-2">
            <span className="inline-flex items-center gap-1">
              <span className="inline-block h-2 w-2 rounded-[1px]" style={{ backgroundColor: '#16a34a' }} />
              <span>{isZh ? '平稳' : 'Steady'}</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <span className="inline-block h-2 w-2 rounded-[1px]" style={{ backgroundColor: '#d97706' }} />
              <span>{isZh ? '跳Ping' : 'Spike'}</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <span className="inline-block h-2 w-2 rounded-[1px] bg-[var(--rh-danger)]" />
              <span>{isZh ? '卡顿/丢包' : 'Loss'}</span>
            </span>
          </div>
        </div>
      )}
    </div>
  );
});

/**
 * Converts [x,y] points into a smooth Catmull-Rom cubic Bezier SVG path string,
 * optionally clamping control-point Y coordinates so curves never overshoot below the 0 baseline.
 */
export function buildCatmullRomPath(
  points: Array<[number, number]>,
  minY?: number,
  maxY?: number,
): string {
  if (points.length === 0) return '';
  if (points.length === 1) {
    const [x, y] = points[0];
    return `M ${x.toFixed(2)} ${y.toFixed(2)}`;
  }
  const clampY = (y: number): number => {
    let v = y;
    if (minY !== undefined && v < minY) v = minY;
    if (maxY !== undefined && v > maxY) v = maxY;
    return v;
  };
  let d = `M ${points[0][0].toFixed(2)} ${points[0][1].toFixed(2)}`;
  for (let i = 0; i < points.length - 1; i += 1) {
    const p0 = points[i === 0 ? 0 : i - 1];
    const p1 = points[i];
    const p2 = points[i + 1];
    const p3 = points[i + 2 < points.length ? i + 2 : i + 1];

    const cp1x = p1[0] + (p2[0] - p0[0]) / 6;
    const cp1y = clampY(p1[1] + (p2[1] - p0[1]) / 6);
    const cp2x = p2[0] - (p3[0] - p1[0]) / 6;
    const cp2y = clampY(p2[1] - (p3[1] - p1[1]) / 6);

    d += ` C ${cp1x.toFixed(2)} ${cp1y.toFixed(2)}, ${cp2x.toFixed(2)} ${cp2y.toFixed(2)}, ${p2[0].toFixed(2)} ${p2[1].toFixed(2)}`;
  }
  return d;
}

/**
 * Applies speed.skk.moe's trimmed-window + exponential polish (`1 - exp(-dt/0.3)`)
 * when rendering legacy unsmoothed 100ms burst arrays from historical SQLite runs,
 * and applies stride-2 point thinning (`POINT_STRIDE = 2`) so curves bend cleanly without micro-wiggles.
 */
function prepareSkkDisplaySeries(raw: number[]): number[] {
  const clean = raw.filter((v) => Number.isFinite(v) && v >= 0);
  if (clean.length <= 2) return clean;

  const sortedAll = [...clean].sort((a, b) => a - b);
  const med = sortedAll[Math.floor(sortedAll.length / 2)] || 1;
  let deltaSum = 0;
  for (let i = 1; i < clean.length; i += 1) {
    deltaSum += Math.abs(clean[i] - clean[i - 1]);
  }
  const meanAbsDelta = deltaSum / (clean.length - 1);

  let series = clean;
  // Detect legacy raw bimodal 100ms socket-read series and smooth with speed.skk.moe's trimmed window + EMA polish
  if (med > 0 && meanAbsDelta / med > 0.16) {
    const winSize = 7;
    const alpha = 0.34;
    const smoothed: number[] = [];
    let chartLine = clean[0];
    for (let i = 0; i < clean.length; i += 1) {
      const start = Math.max(0, i - winSize + 1);
      const win = clean.slice(start, i + 1).sort((a, b) => a - b);
      const lo = Math.floor(win.length * 0.2);
      const hi = Math.max(lo + 1, win.length - Math.floor(win.length * 0.1));
      const kept = win.slice(lo, hi);
      const trimmed = kept.reduce((acc, v) => acc + v, 0) / kept.length;
      chartLine += (trimmed - chartLine) * alpha;
      smoothed.push(chartLine);
    }
    series = smoothed;
  }

  // speed.skk.moe POINT_STRIDE = 2 when dense: fewer control points -> silky curves without high-frequency wiggles
  if (series.length > 42) {
    const strided: number[] = [];
    for (let i = 0; i < series.length; i += 2) {
      strided.push(series[i]);
    }
    if ((series.length - 1) % 2 !== 0) {
      strided.push(series[series.length - 1]);
    }
    return strided;
  }
  return series;
}

function estimateFallbackSustained(series: number[]): number {
  if (series.length === 0) return 0;
  const postWarmup = series.length > 8 ? series.slice(Math.floor(series.length * 0.16)) : series;
  const sorted = [...postWarmup].sort((a, b) => a - b);
  const lo = Math.floor(sorted.length * 0.2);
  const hi = Math.max(lo + 1, sorted.length - Math.floor(sorted.length * 0.1));
  const kept = sorted.slice(lo, hi);
  return kept.reduce((a, b) => a + b, 0) / kept.length;
}

export interface CatmullRomTrendChartProps {
  downTrend: number[];
  upTrend?: number[];
  sustainedDownMbps?: number;
  sustainedUpMbps?: number;
  isRunning?: boolean;
  isZh?: boolean;
  height?: number;
  showWarmupMarker?: boolean;
}

export const CatmullRomTrendChart = memo(function CatmullRomTrendChart({
  downTrend,
  upTrend = [],
  sustainedDownMbps = 0,
  isRunning = false,
  isZh = true,
  height = 128,
}: CatmullRomTrendChartProps): React.ReactElement {
  const uid = useId().replace(/:/g, '');
  const dlGradId = `rh-skk-dl-${uid}`;
  const ulGradId = `rh-skk-ul-${uid}`;
  const [hoverRatio, setHoverRatio] = useState<number | null>(null);

  const width = 100;
  const svgH = 40;
  const padTop = 3.2; // leaves ~8% headroom like speed.skk.moe PEAK_HEIGHT = HEIGHT * 0.92
  const plotBottom = svgH - 0.6;
  const plotH = plotBottom - padTop;
  const compact = height < 96;

  const {
    dlSeries,
    ulSeries,
    dPts,
    downLine,
    downArea,
    upLine,
    upArea,
    peakMbps,
    markerMbps,
    markerY,
    markerTopPct,
  } = useMemo(() => {
    const dl = prepareSkkDisplaySeries(downTrend);
    const ul = prepareSkkDisplaySeries(upTrend);
    const marker =
      sustainedDownMbps > 0
        ? sustainedDownMbps
        : dl.length >= 3
          ? estimateFallbackSustained(dl)
          : 0;

    const allVals = [...dl, ...ul, marker].filter((v) => Number.isFinite(v) && v >= 0);
    const rawPeak = allVals.length > 0 ? Math.max(...allVals) : 0;
    const scaleMax = Math.max(10, rawPeak);

    // While live-running, fill progressively left-to-right like speed.skk.moe capacity slots
    const dlSlots = isRunning ? Math.max(dl.length, 38) : Math.max(2, dl.length);
    const ulSlots = isRunning ? Math.max(ul.length, 38) : Math.max(2, ul.length);

    const toPts = (arr: number[], slots: number): Array<[number, number]> => {
      if (arr.length === 0) return [];
      // Anchor a clean slow-start ramp origin at x=0 when first sample already jumped
      const denom = Math.max(1, slots - 1);
      return arr.map((v, idx) => {
        const x = (idx / denom) * width;
        const clamped = Math.max(0, Math.min(scaleMax, v));
        const y = plotBottom - (clamped / scaleMax) * plotH;
        return [x, y];
      });
    };

    const downPts = toPts(dl, dlSlots);
    const dPath = downPts.length >= 2 ? buildCatmullRomPath(downPts, 0.4, plotBottom) : '';
    const dFill =
      downPts.length >= 2
        ? `${dPath} L ${downPts[downPts.length - 1][0].toFixed(2)} ${plotBottom.toFixed(2)} L ${downPts[0][0].toFixed(2)} ${plotBottom.toFixed(2)} Z`
        : '';

    const upPts = toPts(ul, ulSlots);
    const uPath = upPts.length >= 2 ? buildCatmullRomPath(upPts, 0.4, plotBottom) : '';
    const uFill =
      upPts.length >= 2
        ? `${uPath} L ${upPts[upPts.length - 1][0].toFixed(2)} ${plotBottom.toFixed(2)} L ${upPts[0][0].toFixed(2)} ${plotBottom.toFixed(2)} Z`
        : '';

    const mY =
      marker > 0 && dl.length >= 2
        ? plotBottom - (Math.min(scaleMax, marker) / scaleMax) * plotH
        : null;

    return {
      dlSeries: dl,
      ulSeries: ul,
      dPts: downPts,
      downLine: dPath,
      downArea: dFill,
      upLine: uPath,
      upArea: uFill,
      peakMbps: rawPeak,
      markerMbps: marker,
      markerY: mY,
      markerTopPct: mY !== null ? Math.max(14, Math.min(88, (mY / svgH) * 100)) : null,
    };
  }, [downTrend, upTrend, sustainedDownMbps, isRunning, plotBottom, plotH]);

  const hoveredPoint = useMemo(() => {
    if (hoverRatio === null || dPts.length < 2 || dlSeries.length < 2) return null;
    const targetX = hoverRatio * width;
    let bestIdx = 0;
    let bestDist = Infinity;
    for (let i = 0; i < dPts.length; i += 1) {
      const dist = Math.abs(dPts[i][0] - targetX);
      if (dist < bestDist) {
        bestDist = dist;
        bestIdx = i;
      }
    }
    return {
      idx: bestIdx,
      xPct: (dPts[bestIdx][0] / width) * 100,
      yPct: (dPts[bestIdx][1] / svgH) * 100,
      xSvg: dPts[bestIdx][0],
      ySvg: dPts[bestIdx][1],
      mbps: dlSeries[bestIdx] ?? 0,
      upMbps: bestIdx < ulSeries.length ? ulSeries[bestIdx] : null,
    };
  }, [hoverRatio, dPts, dlSeries, ulSeries]);

  const tipPoint =
    isRunning && dPts.length >= 2
      ? {
          xPct: (dPts[dPts.length - 1][0] / width) * 100,
          yPct: (dPts[dPts.length - 1][1] / svgH) * 100,
        }
      : null;

  // speed.skk.moe signature tones: #2F6FE4 / #4C86F9 cobalt blue for Download, #C8731A amber for Upload
  const dlStroke = '#3474E8';
  const ulStroke = '#C9781D';

  return (
    <div
      className="relative w-full select-none overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]"
      style={{ height }}
      data-testid="speedtest-trend-chart"
      onMouseMove={(e) => {
        if (compact || dPts.length < 2) return;
        const rect = e.currentTarget.getBoundingClientRect();
        if (rect.width <= 0) return;
        const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
        setHoverRatio(ratio);
      }}
      onMouseLeave={() => setHoverRatio(null)}
    >
      {dPts.length < 2 && upLine === '' ? (
        <div className="flex h-full items-center justify-center text-[11px] text-[var(--rh-text-muted)]">
          {isZh ? '点击「测当前节点」绘制实时吞吐曲线' : 'Run speedtest to plot throughput curve'}
        </div>
      ) : (
        <>
          <svg
            viewBox={`0 0 ${width} ${svgH}`}
            preserveAspectRatio="none"
            className="block h-full w-full overflow-visible"
            aria-label="Throughput curve"
          >
            <defs>
              <linearGradient id={dlGradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor={dlStroke} stopOpacity="0.46" />
                <stop offset="100%" stopColor={dlStroke} stopOpacity="0.03" />
              </linearGradient>
              <linearGradient id={ulGradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor={ulStroke} stopOpacity="0.34" />
                <stop offset="100%" stopColor={ulStroke} stopOpacity="0.02" />
              </linearGradient>
            </defs>

            {/* Subtle 50% grid guide + speed.skk.moe bottom 1px baseline */}
            <line
              x1={0}
              y1={padTop + plotH * 0.5}
              x2={width}
              y2={padTop + plotH * 0.5}
              stroke="var(--rh-border-subtle)"
              strokeOpacity="0.55"
              strokeWidth="1"
              strokeDasharray="3 3"
              vectorEffect="non-scaling-stroke"
            />
            <line
              x1={0}
              y1={plotBottom}
              x2={width}
              y2={plotBottom}
              stroke="var(--rh-border-default)"
              strokeWidth="1"
              vectorEffect="non-scaling-stroke"
            />

            {/* Upload area & curve (when upload enabled) */}
            {upArea && <path d={upArea} fill={`url(#${ulGradId})`} />}
            {upLine && (
              <path
                d={upLine}
                fill="none"
                stroke={ulStroke}
                strokeWidth="1.5"
                strokeLinejoin="round"
                strokeLinecap="round"
                vectorEffect="non-scaling-stroke"
              />
            )}

            {/* Download gradient area & crisp non-scaling Catmull-Rom curve */}
            {downArea && <path d={downArea} fill={`url(#${dlGradId})`} />}
            {downLine && (
              <path
                d={downLine}
                fill="none"
                stroke={dlStroke}
                strokeWidth="1.75"
                strokeLinejoin="round"
                strokeLinecap="round"
                vectorEffect="non-scaling-stroke"
              />
            )}

            {/* speed.skk.moe horizontal sustained reference marker line */}
            {markerY !== null && (
              <line
                x1={0}
                y1={markerY}
                x2={width}
                y2={markerY}
                stroke="var(--rh-text-muted)"
                strokeOpacity="0.72"
                strokeWidth="1.25"
                strokeDasharray="4 3"
                vectorEffect="non-scaling-stroke"
              />
            )}

            {/* Hover vertical hairline */}
            {hoveredPoint && (
              <line
                x1={hoveredPoint.xSvg}
                y1={0}
                x2={hoveredPoint.xSvg}
                y2={plotBottom}
                stroke={dlStroke}
                strokeOpacity="0.45"
                strokeWidth="1"
                vectorEffect="non-scaling-stroke"
              />
            )}
          </svg>

          {/* Circular indicator dot outside SVG so preserveAspectRatio="none" keeps it a true circle */}
          {(hoveredPoint || tipPoint) && (
            <span
              aria-hidden="true"
              className="pointer-events-none absolute h-2.5 w-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-[var(--rh-bg-surface)] shadow-xs"
              style={{
                left: `${(hoveredPoint?.xPct ?? tipPoint?.xPct ?? 0).toFixed(2)}%`,
                top: `${(hoveredPoint?.yPct ?? tipPoint?.yPct ?? 0).toFixed(2)}%`,
                backgroundColor: dlStroke,
              }}
            />
          )}

          {/* Top overlay: hover inspection readout OR calm legend & peak */}
          {!compact && (
            <div className="pointer-events-none absolute inset-x-2.5 top-1.5 flex items-center justify-between gap-2 text-[10.5px]">
              {hoveredPoint ? (
                <div className="inline-flex items-center gap-1.5 rounded bg-[var(--rh-bg-surface)]/92 px-1.5 py-0.5 text-[var(--rh-text-primary)] shadow-2xs ring-1 ring-[var(--rh-border-subtle)]">
                  <span
                    className="inline-block h-2 w-2 rounded-full"
                    style={{ backgroundColor: dlStroke }}
                  />
                  <span className="mono font-semibold">
                    {stripCjkInMono(
                      `${hoveredPoint.mbps.toFixed(1)} Mbps (~${(hoveredPoint.mbps / 8).toFixed(1)} MB/s)`,
                    )}
                  </span>
                  {hoveredPoint.upMbps !== null && hoveredPoint.upMbps > 0 && (
                    <>
                      <span
                        className="ml-1 inline-block h-2 w-2 rounded-full"
                        style={{ backgroundColor: ulStroke }}
                      />
                      <span className="mono text-[var(--rh-text-secondary)]">
                        {stripCjkInMono(`${hoveredPoint.upMbps.toFixed(1)} Mbps`)}
                      </span>
                    </>
                  )}
                </div>
              ) : (
                <div className="inline-flex items-center gap-2.5 text-[var(--rh-text-muted)]">
                  <span className="inline-flex items-center gap-1">
                    <span
                      className="inline-block h-2 w-2 rounded-full"
                      style={{ backgroundColor: dlStroke }}
                    />
                    <span>{isZh ? '下行' : 'Download'}</span>
                  </span>
                  {ulSeries.length > 1 && (
                    <span className="inline-flex items-center gap-1">
                      <span
                        className="inline-block h-2 w-2 rounded-full"
                        style={{ backgroundColor: ulStroke }}
                      />
                      <span>{isZh ? '上行' : 'Upload'}</span>
                    </span>
                  )}
                </div>
              )}

              {peakMbps > 0 && (
                <span className="rounded bg-[var(--rh-bg-surface)]/85 px-1.5 py-0.5 text-[10px] text-[var(--rh-text-muted)]">
                  {isZh ? '峰值 ' : 'Peak '}
                  <span className="mono font-medium text-[var(--rh-text-secondary)]">
                    {stripCjkInMono(`${peakMbps.toFixed(1)} Mbps`)}
                  </span>
                </span>
              )}
            </div>
          )}

          {/* speed.skk.moe floating sustained reference label positioned right above the dashed line */}
          {markerTopPct !== null && markerMbps > 0 && !compact && (
            <span
              aria-hidden="true"
              className="pointer-events-none absolute right-2.5 -translate-y-full rounded bg-[var(--rh-bg-surface)]/88 px-1.5 py-0.5 text-[10px] font-medium text-[var(--rh-text-secondary)]"
              style={{ top: `${markerTopPct.toFixed(2)}%` }}
            >
              {isZh ? '稳态 ' : 'Sustained '}
              <span className="mono font-semibold text-[var(--rh-text-primary)]">
                {stripCjkInMono(`${markerMbps.toFixed(1)} Mbps`)}
              </span>
            </span>
          )}
        </>
      )}
    </div>
  );
});

export function BackboneBadge({
  hop,
}: {
  hop: Pick<RouteHopDTO, 'backbone' | 'backboneLabel' | 'tier'>;
}): React.ReactElement {
  let variant: 'success' | 'warning' | 'danger' | 'primary' | 'neutral' = 'neutral';
  if (hop.tier === 'premium') variant = 'success';
  else if (hop.tier === 'congested') variant = 'warning';
  else if (hop.tier === 'standard') variant = 'primary';

  return (
    <Badge variant={variant} className="max-w-full truncate text-[10.5px]">
      {hop.backboneLabel || hop.backbone}
    </Badge>
  );
}

export interface HopTrajectoryTableProps {
  hops: RouteHopDTO[];
  maskHomeIp: boolean;
  isZh: boolean;
  emptyText: string;
}

function maskPrivateOrHomeIp(ip: string, preMasked?: string): string {
  if (preMasked && preMasked !== ip && preMasked.includes('*')) {
    return preMasked;
  }
  if (!ip || ip === '*' || ip.includes('*')) return ip;
  const v4 = ip.split('.');
  if (v4.length === 4) {
    return `${v4[0]}.${v4[1]}.*.*`;
  }
  const v6 = ip.split(':');
  if (v6.length >= 3) {
    return `${v6[0]}:${v6[1]}:*:*`;
  }
  return ip;
}

export const HopTrajectoryTable = memo(function HopTrajectoryTable({
  hops,
  maskHomeIp,
  isZh,
  emptyText,
}: HopTrajectoryTableProps): React.ReactElement {
  const [expandedTimeoutRanges, setExpandedTimeoutRanges] = useState<Set<string>>(new Set());
  const lastRespondedHopNum = useMemo(() => {
    for (let k = hops.length - 1; k >= 0; k -= 1) {
      if (hops[k].ip && hops[k].ip !== '*' && hops[k].backbone !== 'TIMEOUT') {
        return hops[k].hop;
      }
    }
    return -1;
  }, [hops]);

  const displayEntries = useMemo(() => {
    type Entry =
      | { kind: 'hop'; hop: RouteHopDTO }
      | { kind: 'collapsed_timeouts'; key: string; startHop: number; endHop: number; count: number; hops: RouteHopDTO[] };
    if (!hops || hops.length === 0) return [] as Entry[];

    const entries: Entry[] = [];
    let i = 0;
    while (i < hops.length) {
      const h = hops[i];
      const isTimeout = !h.ip || h.ip === '*' || h.backbone === 'TIMEOUT';
      if (!isTimeout) {
        entries.push({ kind: 'hop', hop: h });
        i += 1;
        continue;
      }
      let j = i;
      while (
        j < hops.length &&
        (!hops[j].ip || hops[j].ip === '*' || hops[j].backbone === 'TIMEOUT')
      ) {
        j += 1;
      }
      const runLen = j - i;
      const rangeKey = `${hops[i].hop}-${hops[j - 1].hop}`;
      if (runLen >= 2 && !expandedTimeoutRanges.has(rangeKey)) {
        entries.push({
          kind: 'collapsed_timeouts',
          key: rangeKey,
          startHop: hops[i].hop,
          endHop: hops[j - 1].hop,
          count: runLen,
          hops: hops.slice(i, j),
        });
      } else {
        for (let k = i; k < j; k += 1) {
          entries.push({ kind: 'hop', hop: hops[k] });
        }
      }
      i = j;
    }
    return entries;
  }, [hops, expandedTimeoutRanges]);

  if (!hops || hops.length === 0) {
    return (
      <div className="flex min-h-[140px] items-center justify-center rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-4 text-[12px] text-[var(--rh-text-muted)]">
        {emptyText}
      </div>
    );
  }

  return (
    <div className="overflow-x-auto rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
      <table className="w-full border-collapse text-left text-[11.5px]">
        <thead>
          <tr className="border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[10.5px] font-medium text-[var(--rh-text-muted)]">
            <th className="w-11 px-2 py-1.5">#</th>
            <th className="px-2 py-1.5">IP / ASN</th>
            <th className="px-2 py-1.5">{isZh ? '骨干线路' : 'Backbone'}</th>
            <th className="px-2 py-1.5 text-right">RTT</th>
            <th className="px-2 py-1.5 text-right">{isZh ? '丢包判定' : 'Loss'}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-[var(--rh-border-subtle)]">
          {displayEntries.map((entry) => {
            if (entry.kind === 'collapsed_timeouts') {
              return (
                <tr
                  key={`collapsed-${entry.key}`}
                  className="bg-[var(--rh-bg-subtle)]/45 text-[11px] text-[var(--rh-text-muted)]"
                >
                  <td className="mono px-2 py-1.5 text-[10.5px] text-[var(--rh-text-muted)]">
                    {stripCjkInMono(`${entry.startHop}-${entry.endHop}`)}
                  </td>
                  <td className="px-2 py-1.5" colSpan={2}>
                    <span>
                      {isZh
                        ? `中间 ${entry.count} 跳路由器隐藏了 Ping 回显（数据包已正常转发至后续跳点，非丢包）`
                        : `${entry.count} silent core router hop(s) (packets forwarded normally, ICMP replies disabled)`}
                    </span>
                  </td>
                  <td className="mono px-2 py-1.5 text-right text-[var(--rh-text-muted)]">--</td>
                  <td className="px-2 py-1.5 text-right">
                    <button
                      type="button"
                      onClick={() =>
                        setExpandedTimeoutRanges((prev) => {
                          const next = new Set(prev);
                          next.add(entry.key);
                          return next;
                        })
                      }
                      className="rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-1.5 py-0.5 text-[10px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                    >
                      {isZh ? `展开 ${entry.count} 跳` : `Show ${entry.count}`}
                    </button>
                  </td>
                </tr>
              );
            }
            const h = entry.hop;
            const shouldMask =
              maskHomeIp &&
              (h.backbone === 'LAN_GW' ||
                h.asn === 'RFC1918' ||
                h.asn === 'PRIVATE' ||
                h.asn === 'CGNAT' ||
                (h.backbone === 'ISP_EDGE' && (h.hop === 1 || h.hop === lastRespondedHopNum)));
            const displayIp = shouldMask ? maskPrivateOrHomeIp(h.ip, h.maskedIp) : h.ip;
            return (
              <tr
                key={`${h.hop}-${h.ip}`}
                className={
                  h.realBottleneck
                    ? 'bg-[var(--rh-danger-subtle)]/40'
                    : 'hover:bg-[var(--rh-bg-subtle)]/60'
                }
              >
                <td className="mono px-2 py-1.5 text-[var(--rh-text-muted)]">
                  {stripCjkInMono(String(h.hop))}
                </td>
                <td className="px-2 py-1.5">
                  <div className="flex flex-col">
                    <span className="mono truncate font-medium text-[var(--rh-text-primary)]">
                      {stripCjkInMono(displayIp || '*')}
                    </span>
                    {h.asn && (
                      <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                        {stripCjkInMono(h.asn)}
                      </span>
                    )}
                  </div>
                </td>
                <td className="px-2 py-1.5">
                  <BackboneBadge hop={h} />
                </td>
                <td className="mono px-2 py-1.5 text-right text-[var(--rh-text-primary)]">
                  {h.rttMs >= 0 ? stripCjkInMono(`${h.rttMs.toFixed(1)} ms`) : '*'}
                </td>
                <td className="px-2 py-1.5 text-right">
                  {(!h.ip || h.ip === '*' || h.backbone === 'TIMEOUT') &&
                  lastRespondedHopNum > h.hop ? (
                    <span
                      className="inline-block max-w-full truncate text-[10px] text-[var(--rh-text-muted)]"
                      title={
                        isZh
                          ? '该中间骨干路由器禁用了 ICMP 超时回包，但后续跳点正常可达，说明流量已正常转发并非丢包'
                          : 'Core router disabled ICMP Time-Exceeded replies while forwarding traffic normally'
                      }
                    >
                      {isZh ? '仅禁回显(非丢包)' : 'Forwarded'}
                    </span>
                  ) : h.icmpRateLimited ? (
                    <span
                      className="inline-block max-w-full truncate rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--rh-text-muted)]"
                      title={
                        isZh
                          ? '终点正常可达，中间跳系路由器控制面 CoPP ICMP 限速假丢包'
                          : 'Destination healthy; intermediate hop is router CoPP ICMP rate-limited'
                      }
                    >
                      {isZh ? 'CoPP 限速' : 'CoPP Limit'}
                    </span>
                  ) : h.realBottleneck ? (
                    <Badge variant="danger" className="text-[10px]">
                      {isZh ? `瓶颈 ${h.lossPct.toFixed(0)}%` : `Loss ${h.lossPct.toFixed(0)}%`}
                    </Badge>
                  ) : (
                    <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                      {stripCjkInMono(`${h.lossPct.toFixed(0)}%`)}
                    </span>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
});
