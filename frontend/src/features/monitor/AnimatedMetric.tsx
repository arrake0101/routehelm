import type * as React from 'react';
import { memo, useEffect, useRef, useState } from 'react';
import { cn } from '@/components/ui';

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false;
  }
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

// Single shared rAF coordinator (~30fps / 33ms step) across all mounted AnimatedMetric instances.
// Eliminates N*60Hz per-component rAF scheduling overhead and stops cleanly at 0% idle CPU.
type FrameTick = (now: number) => boolean; // returns true while animation is still active

const activeTickers = new Set<FrameTick>();
let sharedRafId: number | null = null;
let lastFrameDispatchTs = 0;
const FRAME_INTERVAL_MS = 33;

function pumpSharedRaf(now: number): void {
  sharedRafId = null;
  if (activeTickers.size === 0) return;

  const hidden = typeof document !== 'undefined' && Boolean(document.hidden);
  if (!hidden && lastFrameDispatchTs > 0 && now - lastFrameDispatchTs < FRAME_INTERVAL_MS) {
    sharedRafId = requestAnimationFrame(pumpSharedRaf);
    return;
  }
  lastFrameDispatchTs = now;

  for (const tick of Array.from(activeTickers)) {
    const keepRunning = tick(now);
    if (!keepRunning) {
      activeTickers.delete(tick);
    }
  }

  if (activeTickers.size > 0 && typeof requestAnimationFrame === 'function') {
    sharedRafId = requestAnimationFrame(pumpSharedRaf);
  } else {
    lastFrameDispatchTs = 0;
  }
}

function registerTicker(tick: FrameTick): () => void {
  activeTickers.add(tick);
  if (sharedRafId === null && typeof requestAnimationFrame === 'function') {
    sharedRafId = requestAnimationFrame(pumpSharedRaf);
  }
  return () => {
    activeTickers.delete(tick);
    if (activeTickers.size === 0 && sharedRafId !== null && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(sharedRafId);
      sharedRafId = null;
      lastFrameDispatchTs = 0;
    }
  };
}

/**
 * Lightweight shared-rAF cubic ease-out number interpolator (default 680ms, ~30fps step).
 * - Shares a single requestAnimationFrame loop across all metrics on the Monitor Wall.
 * - Stops cleanly once settled (0% idle CPU).
 * - Snaps immediately when `document.hidden` or `prefers-reduced-motion: reduce`.
 */
export function useSmoothNumber(target: number, durationMs = 680): number {
  const safeTarget = Number.isFinite(target) ? target : 0;
  const [display, setDisplay] = useState<number>(safeTarget);
  const displayRef = useRef<number>(safeTarget);

  useEffect(() => {
    const from = displayRef.current;
    const delta = safeTarget - from;
    if (Math.abs(delta) < 1e-4) {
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
      displayRef.current = safeTarget;
      setDisplay(safeTarget);
      return;
    }

    const startTs = typeof performance !== 'undefined' ? performance.now() : Date.now();
    const tick: FrameTick = (now: number) => {
      if (typeof document !== 'undefined' && document.hidden) {
        displayRef.current = safeTarget;
        setDisplay(safeTarget);
        return false;
      }
      const elapsed = Math.max(0, now - startTs);
      const t = Math.min(1, elapsed / durationMs);
      const eased = 1 - (1 - t) ** 3;
      const nextVal = t >= 1 ? safeTarget : from + delta * eased;
      displayRef.current = nextVal;
      setDisplay(nextVal);
      return t < 1;
    };

    return registerTicker(tick);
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

export const AnimatedMetric = memo(function AnimatedMetric({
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
});
