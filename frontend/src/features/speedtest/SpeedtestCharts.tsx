import type * as React from 'react';
import { memo, useMemo } from 'react';
import { Badge } from '@/components/ui';
import type { RouteHopDTO } from '@/lib/speedtest-types';
import { stripCjkInMono } from '@/lib/i18n';

export interface PingStripProps {
  pings: number[];
  totalBars?: number;
  height?: number;
  compact?: boolean;
}

export const PingStrip = memo(function PingStrip({
  pings,
  totalBars = 40,
  height = 38,
  compact = false,
}: PingStripProps): React.ReactElement {
  const validPings = useMemo(() => pings.filter((v) => v >= 0), [pings]);
  const maxMs = useMemo(() => {
    if (validPings.length === 0) return 100;
    return Math.max(60, ...validPings);
  }, [validPings]);

  const slots = useMemo(() => {
    const arr: Array<number | null> = [];
    for (let i = 0; i < totalBars; i += 1) {
      arr.push(i < pings.length ? pings[i] : null);
    }
    return arr;
  }, [pings, totalBars]);

  return (
    <div
      className="flex w-full items-end gap-[2px] overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1.5"
      style={{ height }}
      data-testid="speedtest-ping-strip"
    >
      {slots.map((val, idx) => {
        if (val === null) {
          return (
            <span
              key={idx}
              className="flex-1 rounded-[1px] bg-[var(--rh-border-default)] opacity-35"
              style={{ height: '18%' }}
            />
          );
        }
        if (val < 0) {
          return (
            <span
              key={idx}
              title={`#${idx + 1}: LOSS`}
              className="flex-1 rounded-[1px] bg-[var(--rh-danger)]"
              style={{ height: '100%' }}
            />
          );
        }
        const ratio = Math.max(0.2, Math.min(1, val / maxMs));
        let barColor = 'var(--rh-success)';
        if (val > 140) barColor = 'var(--rh-warning)';
        else if (val > 65) barColor = 'var(--rh-primary)';
        return (
          <span
            key={idx}
            title={compact ? undefined : `#${idx + 1}: ${val.toFixed(1)} ms`}
            className="flex-1 rounded-[1px] transition-all duration-150"
            style={{
              height: `${Math.round(ratio * 100)}%`,
              backgroundColor: barColor,
            }}
          />
        );
      })}
    </div>
  );
});

/**
 * Converts [x,y] points into a smooth Catmull-Rom cubic Bezier SVG path string.
 */
export function buildCatmullRomPath(points: Array<[number, number]>): string {
  if (points.length === 0) return '';
  if (points.length === 1) {
    const [x, y] = points[0];
    return `M ${x.toFixed(1)} ${y.toFixed(1)}`;
  }
  let d = `M ${points[0][0].toFixed(1)} ${points[0][1].toFixed(1)}`;
  for (let i = 0; i < points.length - 1; i += 1) {
    const p0 = points[i === 0 ? 0 : i - 1];
    const p1 = points[i];
    const p2 = points[i + 1];
    const p3 = points[i + 2 < points.length ? i + 2 : i + 1];

    const cp1x = p1[0] + (p2[0] - p0[0]) / 6;
    const cp1y = p1[1] + (p2[1] - p0[1]) / 6;
    const cp2x = p2[0] - (p3[0] - p1[0]) / 6;
    const cp2y = p2[1] - (p3[1] - p1[1]) / 6;

    d += ` C ${cp1x.toFixed(1)} ${cp1y.toFixed(1)}, ${cp2x.toFixed(1)} ${cp2y.toFixed(1)}, ${p2[0].toFixed(1)} ${p2[1].toFixed(1)}`;
  }
  return d;
}

export interface CatmullRomTrendChartProps {
  downTrend: number[];
  upTrend?: number[];
  height?: number;
  showWarmupMarker?: boolean;
}

export const CatmullRomTrendChart = memo(function CatmullRomTrendChart({
  downTrend,
  upTrend = [],
  height = 128,
  showWarmupMarker = true,
}: CatmullRomTrendChartProps): React.ReactElement {
  const width = 560;
  const padTop = 12;
  const padBottom = 16;
  const plotH = height - padTop - padBottom;

  const { downLine, downArea, upLine, peakMbps, warmupX } = useMemo(() => {
    const allVals = [...downTrend, ...upTrend].filter((v) => Number.isFinite(v) && v >= 0);
    const maxVal = Math.max(50, ...allVals) * 1.12;

    const toPts = (arr: number[]): Array<[number, number]> => {
      if (arr.length === 0) return [];
      const denom = Math.max(1, arr.length - 1);
      return arr.map((v, idx) => {
        const x = (idx / denom) * width;
        const clamped = Math.max(0, Math.min(maxVal, v));
        const y = padTop + plotH - (clamped / maxVal) * plotH;
        return [x, y];
      });
    };

    const dPts = toPts(downTrend);
    const dLine = buildCatmullRomPath(dPts);
    const dArea =
      dPts.length >= 2
        ? `${dLine} L ${dPts[dPts.length - 1][0].toFixed(1)} ${(padTop + plotH).toFixed(1)} L ${dPts[0][0].toFixed(1)} ${(padTop + plotH).toFixed(1)} Z`
        : '';

    const uPts = toPts(upTrend);
    const uLine = buildCatmullRomPath(uPts);
    const wmX = Math.round(width * 0.16);

    return {
      downLine: dLine,
      downArea: dArea,
      upLine: uLine,
      peakMbps: allVals.length > 0 ? Math.max(...allVals) : 0,
      warmupX: wmX,
    };
  }, [downTrend, upTrend, plotH]);

  return (
    <div
      className="relative w-full overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]"
      style={{ height }}
      data-testid="speedtest-trend-chart"
    >
      <svg
        viewBox={`0 0 ${width} ${height}`}
        preserveAspectRatio="none"
        className="block h-full w-full overflow-hidden"
        aria-label="Throughput curve"
      >
        <line
          x1={0}
          y1={padTop + plotH * 0.5}
          x2={width}
          y2={padTop + plotH * 0.5}
          stroke="var(--rh-border-subtle)"
          strokeDasharray="3 3"
        />
        {showWarmupMarker && (
          <line
            x1={warmupX}
            y1={padTop}
            x2={warmupX}
            y2={padTop + plotH}
            stroke="var(--rh-border-strong)"
            strokeDasharray="3 3"
          />
        )}
        {downArea && (
          <path d={downArea} fill="var(--rh-primary)" fillOpacity="0.11" />
        )}
        {downLine && (
          <path
            d={downLine}
            fill="none"
            stroke="var(--rh-primary)"
            strokeWidth="2"
            strokeLinecap="round"
          />
        )}
        {upLine && (
          <path
            d={upLine}
            fill="none"
            stroke="var(--rh-success)"
            strokeWidth="1.75"
            strokeDasharray="4 2"
            strokeLinecap="round"
          />
        )}
      </svg>
      <div className="pointer-events-none absolute inset-x-2 top-1.5 flex items-center justify-between text-[10px] text-[var(--rh-text-muted)]">
        {showWarmupMarker ? (
          <span className="mono">{stripCjkInMono('1.5s WARMUP DISCARDED')}</span>
        ) : (
          <span />
        )}
        {peakMbps > 0 && (
          <span className="mono">{stripCjkInMono(`PEAK ${peakMbps.toFixed(1)} Mbps`)}</span>
        )}
      </div>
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

export const HopTrajectoryTable = memo(function HopTrajectoryTable({
  hops,
  maskHomeIp,
  isZh,
  emptyText,
}: HopTrajectoryTableProps): React.ReactElement {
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
            <th className="w-9 px-2 py-1.5">#</th>
            <th className="px-2 py-1.5">IP / ASN</th>
            <th className="px-2 py-1.5">{isZh ? '骨干线路' : 'Backbone'}</th>
            <th className="px-2 py-1.5 text-right">RTT</th>
            <th className="px-2 py-1.5 text-right">{isZh ? '丢包判定' : 'Loss'}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-[var(--rh-border-subtle)]">
          {hops.map((h) => {
            const shouldMask =
              maskHomeIp &&
              (h.backbone === 'LAN_GW' || h.backbone === 'ISP_EDGE' || h.hop <= 2);
            const displayIp = shouldMask ? h.maskedIp || h.ip : h.ip;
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
                  {h.icmpRateLimited ? (
                    <span
                      className="inline-block max-w-full truncate rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--rh-text-muted)]"
                      title={
                        isZh
                          ? '终点 0% 丢包，中间跳系路由器控制面 CoPP ICMP 限速假丢包'
                          : 'Destination 0% loss; intermediate hop is router CoPP ICMP rate-limited'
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
