import {
  type FitViewOptions,
  Panel,
  type PanelProps,
  useOptionsStore,
  useReactFlow,
  useViewport,
} from '@xyflow/react';
import { Maximize2Icon, MinusIcon, PlusIcon } from 'lucide-react';
import * as React from 'react';
import { Button } from './button';
import { cn } from './cn';

export interface ZoomSliderProps extends Omit<PanelProps, 'children'> {
  orientation?: 'horizontal' | 'vertical';
  minZoom?: number;
  maxZoom?: number;
  fitViewOptions?: FitViewOptions;
  zoomOutLabel?: string;
  zoomInLabel?: string;
  resetZoomLabel?: string;
  fitViewLabel?: string;
  sliderLabel?: string;
}

/**
 * Authentic React Flow UI ZoomSlider floating toolbar adapted to RouteHelm Route A tokens.
 * Replaces the legacy stacked Controls box with `-`, smooth range slider (0.25-1.8),
 * `+`, clickable live `100%` reset pill, and `Fit View`.
 */
export function ZoomSlider({
  position = 'bottom-left',
  orientation = 'horizontal',
  minZoom = 0.25,
  maxZoom = 1.8,
  fitViewOptions,
  zoomOutLabel = 'Zoom out',
  zoomInLabel = 'Zoom in',
  resetZoomLabel = 'Reset zoom to 100%',
  fitViewLabel = 'Fit view',
  sliderLabel = 'Zoom level',
  className,
  ...props
}: ZoomSliderProps): React.ReactElement {
  const { zoom } = useViewport();
  const { zoomIn, zoomOut, zoomTo, fitView } = useReactFlow();
  const storeMinZoom = useOptionsStore((s) => s.minZoom);
  const storeMaxZoom = useOptionsStore((s) => s.maxZoom);

  const effectiveMin = Math.max(minZoom, Number.isFinite(storeMinZoom) ? storeMinZoom : minZoom);
  const effectiveMax = Math.max(
    effectiveMin + 0.1,
    Math.min(maxZoom, Number.isFinite(storeMaxZoom) ? storeMaxZoom : maxZoom),
  );
  const safeZoom = Number.isFinite(zoom) && zoom > 0 ? zoom : 1;
  const clampedZoom = Math.min(effectiveMax, Math.max(effectiveMin, safeZoom));
  const fillPercent = Math.round(
    ((clampedZoom - effectiveMin) / (effectiveMax - effectiveMin)) * 100,
  );
  const zoomPercentText = `${Math.round(safeZoom * 100)}%`;

  const rangeStyle = {
    '--rh-zoom-pct': `${Math.min(100, Math.max(0, fillPercent))}%`,
  } as React.CSSProperties;

  return (
    <Panel
      position={position}
      data-slot="zoom-slider"
      data-testid="rf-zoom-slider"
      onPointerDown={(e) => e.stopPropagation()}
      className={cn(
        'nodrag nopan m-2.5 flex items-center gap-1 rounded-[12px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/95 px-1.5 py-1 text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-card)] backdrop-blur-md',
        orientation === 'vertical' && 'flex-col px-1 py-1.5',
        className,
      )}
      {...props}
    >
      <Button
        variant="ghost"
        size="icon"
        className="h-6 w-6 rounded-[7px]"
        aria-label={zoomOutLabel}
        title={zoomOutLabel}
        data-testid="rf-zoom-out-btn"
        onClick={() => {
          void zoomOut({ duration: 180 }).catch(() => {});
        }}
      >
        <MinusIcon className="h-3.5 w-3.5" />
      </Button>

      <input
        type="range"
        min={effectiveMin}
        max={effectiveMax}
        step={0.01}
        value={clampedZoom}
        aria-label={sliderLabel}
        title={sliderLabel}
        data-testid="rf-zoom-range"
        style={rangeStyle}
        onChange={(e) => {
          const next = Number(e.target.value);
          if (Number.isFinite(next)) {
            void zoomTo(next).catch(() => {});
          }
        }}
        className={cn(
          'nodrag nopan rh-rf-zoom-range cursor-pointer',
          orientation === 'horizontal' ? 'mx-1 w-[92px]' : 'my-1 h-[92px] w-4',
        )}
      />

      <Button
        variant="ghost"
        size="icon"
        className="h-6 w-6 rounded-[7px]"
        aria-label={zoomInLabel}
        title={zoomInLabel}
        data-testid="rf-zoom-in-btn"
        onClick={() => {
          void zoomIn({ duration: 180 }).catch(() => {});
        }}
      >
        <PlusIcon className="h-3.5 w-3.5" />
      </Button>

      <div
        aria-hidden="true"
        className={cn(
          'bg-[var(--rh-border-subtle)]',
          orientation === 'horizontal' ? 'mx-0.5 h-3.5 w-px' : 'my-0.5 h-px w-4',
        )}
      />

      <Button
        variant="ghost"
        size="xs"
        className="mono h-6 min-w-[44px] rounded-[7px] px-1.5 text-[11px] font-medium tabular-nums text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
        aria-label={resetZoomLabel}
        title={resetZoomLabel}
        data-testid="rf-zoom-reset-btn"
        onClick={() => {
          void zoomTo(1, { duration: 200 }).catch(() => {});
        }}
      >
        {zoomPercentText}
      </Button>

      <Button
        variant="ghost"
        size="icon"
        className="h-6 w-6 rounded-[7px]"
        aria-label={fitViewLabel}
        title={fitViewLabel}
        data-testid="rf-zoom-fit-btn"
        onClick={() => {
          void fitView({ padding: 0.16, duration: 220, ...fitViewOptions }).catch(() => {});
        }}
      >
        <Maximize2Icon className="h-3.5 w-3.5" />
      </Button>
    </Panel>
  );
}
