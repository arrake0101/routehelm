import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import { cn } from '@/components/ui';

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false;
  }
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

/**
 * Lightweight rAF cubic ease-out number interpolator (default 680ms).
 * - Stops cleanly once settled (0% idle CPU).
 * - Snaps immediately when `document.hidden` or `prefers-reduced-motion: reduce`.
 */
export function useSmoothNumber(target: number, durationMs = 680): number {
  const safeTarget = Number.isFinite(target) ? target : 0;
  const [display, setDisplay] = useState<number>(safeTarget);
  const displayRef = useRef<number>(safeTarget);
  const rafRef = useRef<number | null>(null);

  useEffect(() => {
    const cancelPending = () => {
      if (rafRef.current !== null && typeof cancelAnimationFrame === 'function') {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
    };

    const from = displayRef.current;
    const delta = safeTarget - from;
    if (Math.abs(delta) < 1e-4) {
      cancelPending();
      if (from !== safeTarget) {
        displayRef.current = safeTarget;
        setDisplay(safeTarget);
      }
      return;
    }

    const hidden = typeof document !== 'undefined' && Boolean(document.hidden);
    if (
      hidden ||
      durationMs <= 0 ||
      prefersReducedMotion() ||
      typeof requestAnimationFrame !== 'function'
    ) {
      cancelPending();
      displayRef.current = safeTarget;
      setDisplay(safeTarget);
      return;
    }

    cancelPending();
    const startTs = typeof performance !== 'undefined' ? performance.now() : Date.now();

    const step = (now: number) => {
      if (typeof document !== 'undefined' && document.hidden) {
        rafRef.current = null;
        displayRef.current = safeTarget;
        setDisplay(safeTarget);
        return;
      }
      const elapsed = Math.max(0, now - startTs);
      const t = Math.min(1, elapsed / durationMs);
      const eased = 1 - (1 - t) ** 3;
      const nextVal = t >= 1 ? safeTarget : from + delta * eased;
      displayRef.current = nextVal;
      setDisplay(nextVal);
      if (t < 1) {
        rafRef.current = requestAnimationFrame(step);
      } else {
        rafRef.current = null;
      }
    };

    rafRef.current = requestAnimationFrame(step);
    return cancelPending;
  }, [safeTarget, durationMs]);

  return display;
}

export interface AnimatedMetricProps {
  value: number;
  format?: (val: number) => string;
  durationMs?: number;
  className?: string;
  title?: string;
}

export function AnimatedMetric({
  value,
  format = (v) => String(Math.round(v)),
  durationMs = 680,
  className,
  title,
}: AnimatedMetricProps): React.ReactElement {
  const smoothed = useSmoothNumber(value, durationMs);
  return (
    <span className={cn('tabular-nums', className)} title={title}>
      {format(smoothed)}
    </span>
  );
}
