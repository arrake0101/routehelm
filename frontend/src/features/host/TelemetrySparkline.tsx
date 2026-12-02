import type * as React from 'react';
import { memo, useMemo } from 'react';
import { translate } from '@/lib/i18n';
import type { CarrierRttMs, TelemetrySparklinePoint } from '@/lib/probe-types';

export interface TelemetrySparklineProps {
  points: TelemetrySparklinePoint[];
  carrierRttMs?: CarrierRttMs;
  locale: string;
  height?: number;
  className?: string;
  'data-testid'?: string;
}

const VIEW_W = 260;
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

function buildPolylinePoints(
  points: TelemetrySparklinePoint[],
  key: 'CT' | 'CU' | 'CM',
  minVal: number,
  maxVal: number,
): Array<{ x: number; y: number; v: number }> {
  const usableW = VIEW_W - PAD_X * 2;
  const usableH = VIEW_H - PAD_Y * 2;
  const span = Math.max(1, maxVal - minVal);
  const count = points.length;
  const out: Array<{ x: number; y: number; v: number }> = [];

  for (let i = 0; i < count; i += 1) {
    const raw = points[i]?.[key];
    if (typeof raw !== 'number' || !Number.isFinite(raw) || raw <= 0) continue;
    const ratioX = count === 1 ? 0.5 : i / (count - 1);
    const ratioY = (raw - minVal) / span;
    const x = Number((PAD_X + ratioX * usableW).toFixed(1));
    const y = Number((VIEW_H - PAD_Y - ratioY * usableH).toFixed(1));
    out.push({ x, y, v: raw });
  }
  return out;
}

/**
 * Zero-dependency pure SVG 3-carrier (CT/CU/CM) RTT sparkline.
 * Uses only `.spec/tokens.css` variables for Light/Dark parity and strict-ASCII `.mono` figures.
 */
function TelemetrySparklineImpl({
  points,
  carrierRttMs,
  locale,
  height = 64,
  className = '',
  'data-testid': testId = 'telemetry-sparkline',
}: TelemetrySparklineProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const safePoints = Array.isArray(points) ? points : [];

  const { hasChartData, rawMin, rawMax, seriesPaths } = useMemo(() => {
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
    for (let j = 0; j < SERIES.length; j += 1) {
      const s = SERIES[j];
      const coords = buildPolylinePoints(safePoints, s.key, minVal, maxVal);
      if (coords.length === 0) continue;
      const last = coords[coords.length - 1];
      let pointsAttr = '';
      if (coords.length >= 2) {
        const parts = new Array<string>(coords.length);
        for (let k = 0; k < coords.length; k += 1) {
          parts[k] = `${coords[k].x},${coords[k].y}`;
        }
        pointsAttr = parts.join(' ');
      }
      paths.push({
        key: s.key,
        color: s.color,
        pointsAttr,
        last: { x: last.x, y: last.y },
      });
    }
    return {
      hasChartData: true,
      rawMin: min,
      rawMax: max,
      seriesPaths: paths,
    };
  }, [safePoints]);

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

  return (
    <div
      className={`flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-2 ${className}`}
      data-testid={testId}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-[10.5px]">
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
        {hasChartData && (
          <span
            className="mono tabular-nums text-[10px] text-[var(--rh-text-muted)]"
            data-testid={`${testId}-range`}
          >
            {Math.round(rawMin)}-{Math.round(rawMax)}ms
          </span>
        )}
      </div>

      {hasChartData ? (
        <svg
          viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
          preserveAspectRatio="none"
          role="img"
          aria-label={t('host.telemetry.sparklineTitle')}
          className="block w-full overflow-visible"
          style={{ height }}
          data-testid={`${testId}-svg`}
        >
          <line
            x1={PAD_X}
            y1={PAD_Y}
            x2={VIEW_W - PAD_X}
            y2={PAD_Y}
            stroke="var(--rh-border-subtle)"
            strokeWidth={0.75}
            strokeDasharray="2 3"
          />
          <line
            x1={PAD_X}
            y1={VIEW_H / 2}
            x2={VIEW_W - PAD_X}
            y2={VIEW_H / 2}
            stroke="var(--rh-border-subtle)"
            strokeWidth={0.75}
            strokeDasharray="2 3"
          />
          <line
            x1={PAD_X}
            y1={VIEW_H - PAD_Y}
            x2={VIEW_W - PAD_X}
            y2={VIEW_H - PAD_Y}
            stroke="var(--rh-border-subtle)"
            strokeWidth={0.75}
          />
          {seriesPaths.map((sp) => (
            <g key={sp.key} data-carrier={sp.key}>
              {sp.pointsAttr && (
                <polyline
                  fill="none"
                  stroke={sp.color}
                  strokeWidth={1.6}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  points={sp.pointsAttr}
                />
              )}
              <circle cx={sp.last.x} cy={sp.last.y} r={2.2} fill={sp.color} />
            </g>
          ))}
        </svg>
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
