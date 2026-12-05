import type * as React from 'react';
import { memo, useId, useMemo } from 'react';
import { resolveEffectiveLocale, translate } from '@/lib/i18n';
import { formatBps, type CarrierRttMs, type TelemetrySparklinePoint } from '@/lib/probe-types';

export interface TelemetrySparklineProps {
  points: TelemetrySparklinePoint[];
  carrierRttMs?: CarrierRttMs;
  locale: string;
  height?: number;
  borderless?: boolean;
  className?: string;
  'data-testid'?: string;
}

const VIEW_W = 420;
const VIEW_H = 64;
const PAD_X = 6;
const PAD_Y = 7;

interface SeriesSpec {
  key: 'CT' | 'CU' | 'CM';
  labelKey: string;
  color: string;
}

const SERIES: SeriesSpec[] = [
  { key: 'CT', labelKey: 'host.telemetry.carrierCT', color: 'var(--rh-primary)' },
  { key: 'CU', labelKey: 'host.telemetry.carrierCU', color: 'var(--rh-success)' },
  { key: 'CM', labelKey: 'host.telemetry.carrierCM', color: 'var(--rh-warning)' },
];

function tFallback(locale: string, key: string, zh: string, en: string): string {
  const translated = translate(locale, key);
  if (translated !== key) return translated;
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? zh : en;
}

function buildPolylineCoords(
  values: Array<number | null>,
  minVal: number,
  maxVal: number,
): Array<{ x: number; y: number; v: number }> {
  const usableW = VIEW_W - PAD_X * 2;
  const usableH = VIEW_H - PAD_Y * 2;
  const span = Math.max(1, maxVal - minVal);
  const count = values.length;
  const out: Array<{ x: number; y: number; v: number }> = [];

  for (let i = 0; i < count; i += 1) {
    const raw = values[i];
    if (typeof raw !== 'number' || !Number.isFinite(raw)) continue;
    const ratioX = count === 1 ? 0.5 : i / (count - 1);
    const ratioY = Math.max(0, Math.min(1, (raw - minVal) / span));
    const x = Number((PAD_X + ratioX * usableW).toFixed(1));
    const y = Number((VIEW_H - PAD_Y - ratioY * usableH).toFixed(1));
    out.push({ x, y, v: raw });
  }
  return out;
}

function coordsToPointsAttr(coords: Array<{ x: number; y: number }>): string {
  if (coords.length < 2) return '';
  const parts = new Array<string>(coords.length);
  for (let i = 0; i < coords.length; i += 1) {
    parts[i] = `${coords[i].x},${coords[i].y}`;
  }
  return parts.join(' ');
}

function coordsToAreaPath(coords: Array<{ x: number; y: number }>): string {
  if (coords.length < 2) return '';
  const baseY = VIEW_H - PAD_Y;
  const segs = coords.map((pt, i) => `${i === 0 ? 'M' : 'L'}${pt.x},${pt.y}`).join(' ');
  return `${segs} L${coords[coords.length - 1].x},${baseY} L${coords[0].x},${baseY} Z`;
}

/**
 * Zero-dependency pure SVG 3-carrier (CT/CU/CM) RTT sparkline with automatic CPU/RX fallback
 * when carrier ping targets are unconfigured. Uses non-scaling strokes and unstretched CSS endpoint
 * indicators so wide viewports never distort circular dots into ovals.
 */
function TelemetrySparklineImpl({
  points,
  carrierRttMs,
  locale,
  height = 64,
  borderless = false,
  className = '',
  'data-testid': testId = 'telemetry-sparkline',
}: TelemetrySparklineProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const gradId = useId();
  const safePoints = Array.isArray(points) ? points : [];

  const rttChart = useMemo(() => {
    let min = Infinity;
    let max = -Infinity;
    let found = false;
    for (let i = 0; i < safePoints.length; i += 1) {
      const pt = safePoints[i];
      if (!pt) continue;
      for (let j = 0; j < SERIES.length; j += 1) {
        const v = pt[SERIES[j].key];
        if (typeof v === 'number' && Number.isFinite(v) && v > 0) {
          found = true;
          if (v < min) min = v;
          if (v > max) max = v;
        }
      }
    }
    if (!found) {
      return {
        hasChartData: false,
        rawMin: 0,
        rawMax: 100,
        areaPath: '',
        seriesPaths: [] as Array<{
          key: 'CT' | 'CU' | 'CM';
          color: string;
          pointsAttr: string;
          last: { x: number; y: number };
        }>,
      };
    }
    const minVal = Math.max(0, Math.floor(min * 0.85));
    const maxVal = Math.max(minVal + 10, Math.ceil(max * 1.12));
    const paths: Array<{
      key: 'CT' | 'CU' | 'CM';
      color: string;
      pointsAttr: string;
      last: { x: number; y: number };
    }> = [];
    let primaryArea = '';
    for (let j = 0; j < SERIES.length; j += 1) {
      const s = SERIES[j];
      const vals = safePoints.map((pt) => {
        const v = pt?.[s.key];
        return typeof v === 'number' && Number.isFinite(v) && v > 0 ? v : null;
      });
      const coords = buildPolylineCoords(vals, minVal, maxVal);
      if (coords.length === 0) continue;
      const last = coords[coords.length - 1];
      if (!primaryArea && coords.length >= 2) {
        primaryArea = coordsToAreaPath(coords);
      }
      paths.push({
        key: s.key,
        color: s.color,
        pointsAttr: coordsToPointsAttr(coords),
        last: { x: last.x, y: last.y },
      });
    }
    return {
      hasChartData: true,
      rawMin: min,
      rawMax: max,
      areaPath: primaryArea,
      seriesPaths: paths,
    };
  }, [safePoints]);

  const cpuFallbackChart = useMemo(() => {
    if (rttChart.hasChartData) {
      return {
        hasCpuData: false,
        cpuPointsAttr: '',
        cpuAreaPath: '',
        rxPointsAttr: '',
        lastCpu: null as { x: number; y: number; v: number } | null,
        latestRx: 0,
        maxCpu: 100,
      };
    }
    const cpuVals: Array<number | null> = [];
    const rxVals: Array<number | null> = [];
    let maxCpuRaw = 0;
    let maxRxRaw = 0;
    let hasCpu = false;
    let hasRx = false;
    let latestRx = 0;
    for (let i = 0; i < safePoints.length; i += 1) {
      const pt = safePoints[i];
      if (!pt) continue;
      const c =
        typeof pt.cpuPct === 'number' && Number.isFinite(pt.cpuPct) && pt.cpuPct >= 0
          ? pt.cpuPct
          : null;
      const r =
        typeof pt.rxBps === 'number' && Number.isFinite(pt.rxBps) && pt.rxBps >= 0
          ? pt.rxBps
          : null;
      if (c === null && r === null) continue;
      cpuVals.push(c);
      rxVals.push(r);
      if (c !== null) {
        hasCpu = true;
        if (c > maxCpuRaw) maxCpuRaw = c;
      }
      if (r !== null) {
        if (r > 0) hasRx = true;
        if (r > maxRxRaw) maxRxRaw = r;
        latestRx = r;
      }
    }
    if (!hasCpu && !hasRx) {
      return {
        hasCpuData: false,
        cpuPointsAttr: '',
        cpuAreaPath: '',
        rxPointsAttr: '',
        lastCpu: null as { x: number; y: number; v: number } | null,
        latestRx: 0,
        maxCpu: 100,
      };
    }
    const maxCpu = Math.max(25, Math.min(100, Math.ceil(maxCpuRaw / 10) * 10 || 25));
    const maxRx = Math.max(1024, maxRxRaw * 1.15);
    const cpuCoords = hasCpu ? buildPolylineCoords(cpuVals, 0, maxCpu) : [];
    const rxCoords = hasRx ? buildPolylineCoords(rxVals, 0, maxRx) : [];
    return {
      hasCpuData: true,
      cpuPointsAttr: coordsToPointsAttr(cpuCoords),
      cpuAreaPath: coordsToAreaPath(cpuCoords),
      rxPointsAttr: coordsToPointsAttr(rxCoords),
      lastCpu: cpuCoords.length > 0 ? cpuCoords[cpuCoords.length - 1] : null,
      latestRx,
      maxCpu,
    };
  }, [rttChart.hasChartData, safePoints]);

  const latestByCarrier = useMemo(() => {
    const pick = (key: 'CT' | 'CU' | 'CM'): number => {
      const direct = carrierRttMs?.[key];
      if (typeof direct === 'number' && Number.isFinite(direct) && direct > 0) {
        return Math.round(direct);
      }
      for (let i = safePoints.length - 1; i >= 0; i -= 1) {
        const v = safePoints[i]?.[key];
        if (typeof v === 'number' && Number.isFinite(v) && v > 0) {
          return Math.round(v);
        }
      }
      return 0;
    };
    return {
      CT: pick('CT'),
      CU: pick('CU'),
      CM: pick('CM'),
    };
  }, [safePoints, carrierRttMs]);

  const wrapperCls = borderless
    ? `flex min-w-0 flex-col gap-1.5 ${className}`
    : `flex min-w-0 flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-2 ${className}`;

  const renderEndpointDot = (
    key: string,
    pt: { x: number; y: number },
    color: string,
  ): React.ReactElement => (
    <span
      key={key}
      aria-hidden="true"
      className="pointer-events-none absolute h-[5.5px] w-[5.5px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-[1.5px] ring-[var(--rh-bg-surface)]"
      style={{
        left: `${(pt.x / VIEW_W) * 100}%`,
        top: `${(pt.y / VIEW_H) * 100}%`,
        backgroundColor: color,
      }}
    />
  );

  return (
    <div className={wrapperCls} data-testid={testId}>
      <div className="flex flex-wrap items-center justify-between gap-2 text-[10.5px]">
        {cpuFallbackChart.hasCpuData ? (
          <>
            <div className="flex flex-wrap items-center gap-2.5">
              <span className="inline-flex items-center gap-1 text-[var(--rh-text-secondary)]">
                <span
                  className="inline-block h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--rh-primary)]"
                  aria-hidden="true"
                />
                <span>
                  {tFallback(
                    locale,
                    'host.telemetry.cpuNetTrendTitle',
                    '实时 CPU / 下行趋势',
                    'Live CPU / RX Trend',
                  )}
                </span>
              </span>
              {cpuFallbackChart.lastCpu && (
                <span className="mono tabular-nums font-medium text-[var(--rh-text-primary)]">
                  {`CPU ${Math.round(cpuFallbackChart.lastCpu.v)}%`}
                </span>
              )}
              {cpuFallbackChart.latestRx > 0 && (
                <span className="mono tabular-nums text-[var(--rh-success)]">
                  {`RX ${formatBps(cpuFallbackChart.latestRx)}`}
                </span>
              )}
            </div>
            <span className="mono tabular-nums text-[10px] text-[var(--rh-text-muted)]">
              {`0-${cpuFallbackChart.maxCpu}%`}
            </span>
          </>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2.5">
              {SERIES.map((s) => {
                const latest = latestByCarrier[s.key];
                return (
                  <span
                    key={s.key}
                    className="inline-flex items-center gap-1 text-[var(--rh-text-secondary)]"
                    data-testid={`${testId}-legend-${s.key}`}
                  >
                    <span
                      className="inline-block h-1.5 w-1.5 shrink-0 rounded-full"
                      style={{ backgroundColor: s.color }}
                      aria-hidden="true"
                    />
                    <span>{t(s.labelKey)}</span>
                    <span className="mono tabular-nums font-medium text-[var(--rh-text-primary)]">
                      {latest > 0 ? `${latest}ms` : '--'}
                    </span>
                  </span>
                );
              })}
            </div>
            {rttChart.hasChartData && (
              <span
                className="mono tabular-nums text-[10px] text-[var(--rh-text-muted)]"
                data-testid={`${testId}-range`}
              >
                {Math.round(rttChart.rawMin)}-{Math.round(rttChart.rawMax)}ms
              </span>
            )}
          </>
        )}
      </div>

      {rttChart.hasChartData ? (
        <div className="relative w-full" style={{ height }}>
          <svg
            viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
            preserveAspectRatio="none"
            role="img"
            aria-label={t('host.telemetry.sparklineTitle')}
            className="block h-full w-full overflow-visible"
            data-testid={`${testId}-svg`}
            data-mode="rtt"
          >
            <defs>
              <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--rh-primary)" stopOpacity="0.16" />
                <stop offset="100%" stopColor="var(--rh-primary)" stopOpacity="0.01" />
              </linearGradient>
            </defs>
            <line
              x1={PAD_X}
              y1={PAD_Y}
              x2={VIEW_W - PAD_X}
              y2={PAD_Y}
              stroke="var(--rh-border-subtle)"
              strokeWidth={1}
              strokeDasharray="2 3"
              vectorEffect="non-scaling-stroke"
            />
            <line
              x1={PAD_X}
              y1={VIEW_H / 2}
              x2={VIEW_W - PAD_X}
              y2={VIEW_H / 2}
              stroke="var(--rh-border-subtle)"
              strokeWidth={1}
              strokeDasharray="2 3"
              vectorEffect="non-scaling-stroke"
            />
            <line
              x1={PAD_X}
              y1={VIEW_H - PAD_Y}
              x2={VIEW_W - PAD_X}
              y2={VIEW_H - PAD_Y}
              stroke="var(--rh-border-subtle)"
              strokeWidth={1}
              vectorEffect="non-scaling-stroke"
            />
            {rttChart.areaPath && <path d={rttChart.areaPath} fill={`url(#${gradId})`} />}
            {rttChart.seriesPaths.map((sp) => (
              <g key={sp.key} data-carrier={sp.key}>
                {sp.pointsAttr && (
                  <polyline
                    fill="none"
                    stroke={sp.color}
                    strokeWidth={1.6}
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    vectorEffect="non-scaling-stroke"
                    points={sp.pointsAttr}
                  />
                )}
              </g>
            ))}
          </svg>
          {rttChart.seriesPaths.map((sp) => renderEndpointDot(sp.key, sp.last, sp.color))}
        </div>
      ) : cpuFallbackChart.hasCpuData ? (
        <div className="relative w-full" style={{ height }}>
          <svg
            viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
            preserveAspectRatio="none"
            role="img"
            aria-label={tFallback(
              locale,
              'host.telemetry.cpuNetTrendTitle',
              '实时 CPU / 下行趋势',
              'Live CPU / RX Trend',
            )}
            className="block h-full w-full overflow-visible"
            data-testid={`${testId}-svg`}
            data-mode="cpu-net"
          >
            <defs>
              <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--rh-primary)" stopOpacity="0.2" />
                <stop offset="100%" stopColor="var(--rh-primary)" stopOpacity="0.01" />
              </linearGradient>
            </defs>
            <line
              x1={PAD_X}
              y1={PAD_Y}
              x2={VIEW_W - PAD_X}
              y2={PAD_Y}
              stroke="var(--rh-border-subtle)"
              strokeWidth={1}
              strokeDasharray="2 3"
              vectorEffect="non-scaling-stroke"
            />
            <line
              x1={PAD_X}
              y1={VIEW_H / 2}
              x2={VIEW_W - PAD_X}
              y2={VIEW_H / 2}
              stroke="var(--rh-border-subtle)"
              strokeWidth={1}
              strokeDasharray="2 3"
              vectorEffect="non-scaling-stroke"
            />
            <line
              x1={PAD_X}
              y1={VIEW_H - PAD_Y}
              x2={VIEW_W - PAD_X}
              y2={VIEW_H - PAD_Y}
              stroke="var(--rh-border-subtle)"
              strokeWidth={1}
              vectorEffect="non-scaling-stroke"
            />
            {cpuFallbackChart.cpuAreaPath && (
              <path d={cpuFallbackChart.cpuAreaPath} fill={`url(#${gradId})`} />
            )}
            {cpuFallbackChart.cpuPointsAttr && (
              <polyline
                fill="none"
                stroke="var(--rh-primary)"
                strokeWidth={1.6}
                strokeLinecap="round"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
                points={cpuFallbackChart.cpuPointsAttr}
              />
            )}
            {cpuFallbackChart.rxPointsAttr && (
              <polyline
                fill="none"
                stroke="var(--rh-success)"
                strokeWidth={1.3}
                strokeDasharray="4 2"
                strokeLinecap="round"
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
                points={cpuFallbackChart.rxPointsAttr}
              />
            )}
          </svg>
          {cpuFallbackChart.lastCpu &&
            renderEndpointDot('cpu', cpuFallbackChart.lastCpu, 'var(--rh-primary)')}
        </div>
      ) : (
        <div
          className="flex items-center justify-center rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] text-[11px] text-[var(--rh-text-muted)]"
          style={{ height }}
          data-testid="telemetry-sparkline-empty"
        >
          {t('host.telemetry.noDataTitle')}
        </div>
      )}
    </div>
  );
}

export const TelemetrySparkline = memo(TelemetrySparklineImpl);
