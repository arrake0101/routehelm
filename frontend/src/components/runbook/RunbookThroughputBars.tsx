import type * as React from 'react';
import { translateWithFallback } from '@/lib/i18n';
import { toStrictAsciiMono, type SpeedtestBarRow } from '@/lib/runbook-utils';

export interface RunbookThroughputBarsProps {
  rows: SpeedtestBarRow[];
  locale: string;
  testId?: string;
  barHeightClass?: string;
}

export function RunbookThroughputBars({
  rows,
  locale,
  testId = 'flow-speedtest-bars',
  barHeightClass = 'h-1.5',
}: RunbookThroughputBarsProps): React.ReactElement | null {
  if (rows.length === 0) return null;
  const maxMbps = rows.reduce((m, r) => Math.max(m, r.multiMbps, r.singleMbps, 500), 500);

  return (
    <div data-testid={testId}>
      {rows.map((row, idx) => {
        const peak = Math.max(row.multiMbps, row.singleMbps, 0);
        const pct = row.reachable
          ? Math.max(8, Math.min(100, Math.round((peak / maxMbps) * 100)))
          : 4;
        return (
          <div
            key={`${row.protocol}-${idx}`}
            className="space-y-1.5 border-b border-[var(--rh-border-subtle)] py-2.5 last:border-b-0"
          >
            <div className="flex items-center justify-between gap-4">
              <div className="flex min-w-0 items-center gap-2 text-[13px]">
                <span className="truncate font-medium text-[var(--rh-text-primary)]">
                  {row.displayName}
                </span>
                {row.port ? (
                  <span className="mono tnum text-[12px] text-[var(--rh-text-muted)]">
                    {toStrictAsciiMono(`:${row.port}`)}
                  </span>
                ) : null}
                {row.recommended && (
                  <span className="text-[12px] font-medium text-[var(--rh-success)]">
                    {translateWithFallback(
                      locale,
                      'flow.runbook.recommended',
                      '推荐',
                      'Recommended',
                    )}
                  </span>
                )}
              </div>

              <div className="mono tnum flex shrink-0 items-center gap-4 text-[12px]">
                {row.reachable ? (
                  <>
                    <span className="text-[var(--rh-text-muted)]">
                      {toStrictAsciiMono(`${row.ttfbMs.toFixed(0)} ms`)}
                    </span>
                    <span className="w-[76px] text-right font-medium text-[var(--rh-text-primary)]">
                      {toStrictAsciiMono(`${peak.toFixed(0)} Mbps`)}
                    </span>
                  </>
                ) : (
                  <span className="text-[var(--rh-danger)]">timeout</span>
                )}
              </div>
            </div>

            <div
              className={`${barHeightClass} w-full overflow-hidden rounded-full bg-[var(--rh-border-default)]/50`}
            >
              <div
                className={`rh-bar-fill h-full rounded-full ${
                  !row.reachable
                    ? 'bg-[var(--rh-danger)]'
                    : row.recommended
                      ? 'bg-[var(--rh-success)]'
                      : 'bg-[var(--rh-text-muted)]/50'
                }`}
                style={{ width: `${pct}%` }}
              />
            </div>
          </div>
        );
      })}
    </div>
  );
}
