import type * as React from 'react';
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
export function TelemetrySparkline({
  points,
  carrierRttMs,
  locale,
  height = 64,
  className = '',
  'data-testid': testId = 'telemetry-sparkline',
}: TelemetrySparklineProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const safePoints = Array.isArray(points) ? points : [];

  const allValues: number[] = [];
  for (const pt of safePoints) {
    for (const s of SERIES) {
      const v = pt?.[s.key];
      if (typeof v === 'number' && Number.isFinite(v) && v > 0) {
        allValues.push(v);
      }
    }
  }

  const latestOf = (key: 'CT' | 'CU' | 'CM'): number => {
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

  const hasChartData = allValues.length > 0;
  const rawMin = hasChartData ? Math.min(...allValues) : 0;
  const rawMax = hasChartData ? Math.max(...allValues) : 100;
  const minVal = Math.max(0, Math.floor(rawMin * 0.85));
  const maxVal = Math.max(minVal + 10, Math.ceil(rawMax * 1.12));

  return (
    <div
      className={`flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 p-2 ${className}`}
      data-testid={testId}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 text-[10.5px]">
        <div className="flex flex-wrap items-center gap-2.5">
          {SERIES.map((s) => {
            const latest = latestOf(s.key);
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
          {SERIES.map((s) => {
            const coords = buildPolylinePoints(safePoints, s.key, minVal, maxVal);
            if (coords.length === 0) return null;
            const last = coords[coords.length - 1];
            return (
              <g key={s.key} data-carrier={s.key}>
                {coords.length >= 2 && (
                  <polyline
                    fill="none"
                    stroke={s.color}
                    strokeWidth={1.6}
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    points={coords.map((c) => `${c.x},${c.y}`).join(' ')}
                  />
                )}
                <circle cx={last.x} cy={last.y} r={2.2} fill={s.color} />
              </g>
            );
          })}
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
