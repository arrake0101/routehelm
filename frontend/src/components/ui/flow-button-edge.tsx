import {
  BaseEdge,
  type Edge,
  EdgeLabelRenderer,
  type EdgeProps,
  getBezierPath,
  getSmoothStepPath,
  useOptionsStore,
  useReactFlow,
} from '@xyflow/react';
import { XIcon } from 'lucide-react';
import * as React from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { cn } from './cn';

export type ButtonEdgeTone = 'default' | 'primary' | 'success' | 'danger' | 'warning' | 'agent';

export interface ButtonEdgeData extends Record<string, unknown> {
  readOnly?: boolean;
  pathType?: 'bezier' | 'smoothstep';
  deleteLabel?: string;
  onDelete?: (edgeId: string) => void;
  tone?: ButtonEdgeTone;
  isLoopBack?: boolean;
}

export type ButtonEdgeType = Edge<ButtonEdgeData, 'button'>;

function resolveLabelToneClasses(tone?: ButtonEdgeTone): string {
  switch (tone) {
    case 'primary':
      return 'border-[var(--rh-primary-border)] bg-[var(--rh-bg-surface)]/95 text-[var(--rh-brand-text)]';
    case 'success':
      return 'border-[var(--rh-success-border)] bg-[var(--rh-bg-surface)]/95 text-[var(--rh-success)]';
    case 'danger':
      return 'border-[var(--rh-danger-border)] bg-[var(--rh-bg-surface)]/95 text-[var(--rh-danger)]';
    case 'warning':
      return 'border-[var(--rh-warning-border)] bg-[var(--rh-bg-surface)]/95 text-[var(--rh-warning)]';
    case 'agent':
      return 'border-[var(--rh-agent-border)] bg-[var(--rh-bg-surface)]/95 text-[var(--rh-agent-text)]';
    case 'default':
    default:
      return 'border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/95 text-[var(--rh-text-secondary)]';
  }
}

/**
 * Authentic React Flow UI ButtonEdge adapted to RouteHelm Route A tokens.
 * Renders a smooth bezier or rounded smoothstep edge with a crisp pill label
 * and an interactive hover/selected midpoint delete button (disabled in readOnly mode).
 */
export function ButtonEdge({
  id,
  sourceX,
  sourceY,
  targetX,
  targetY,
  sourcePosition,
  targetPosition,
  style,
  markerEnd,
  markerStart,
  label,
  labelStyle,
  selected,
  interactionWidth = 22,
  data,
}: EdgeProps<ButtonEdgeType>): React.ReactElement {
  const { deleteElements } = useReactFlow();
  const nodesConnectable = useOptionsStore((s) => s.nodesConnectable);
  const isReadOnly = data?.readOnly ?? !nodesConnectable;
  const pathType = data?.pathType ?? 'bezier';

  const [hovered, setHovered] = useState(false);
  const leaveTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (leaveTimerRef.current !== null) {
        window.clearTimeout(leaveTimerRef.current);
      }
    };
  }, []);

  const handleEnter = useCallback(() => {
    if (leaveTimerRef.current !== null) {
      window.clearTimeout(leaveTimerRef.current);
      leaveTimerRef.current = null;
    }
    setHovered(true);
  }, []);

  const handleLeave = useCallback(() => {
    if (leaveTimerRef.current !== null) {
      window.clearTimeout(leaveTimerRef.current);
    }
    leaveTimerRef.current = window.setTimeout(() => {
      setHovered(false);
      leaveTimerRef.current = null;
    }, 90);
  }, []);

  const isForwardCrossRowWrap =
    pathType === 'smoothstep' &&
    !data?.isLoopBack &&
    sourceX > targetX &&
    targetY > sourceY + 80;
  const wrapCenterY = isForwardCrossRowWrap
    ? Math.round(sourceY + Math.min(46, (targetY - sourceY) * 0.24))
    : undefined;

  const [edgePath, labelX, labelY] =
    pathType === 'smoothstep'
      ? getSmoothStepPath({
          sourceX,
          sourceY,
          sourcePosition,
          targetX,
          targetY,
          targetPosition,
          borderRadius: 14,
          ...(wrapCenterY !== undefined ? { centerY: wrapCenterY } : {}),
        })
      : getBezierPath({
          sourceX,
          sourceY,
          sourcePosition,
          targetX,
          targetY,
          targetPosition,
        });

  const handleDeleteClick = useCallback(
    (e: React.MouseEvent<HTMLButtonElement>) => {
      e.stopPropagation();
      if (isReadOnly) return;
      if (typeof data?.onDelete === 'function') {
        data.onDelete(id);
        return;
      }
      void deleteElements({ edges: [{ id }] }).catch(() => {});
    },
    [isReadOnly, data, id, deleteElements],
  );

  const hasLabel = label !== undefined && label !== null && label !== '';
  const showDeleteButton = !isReadOnly && (Boolean(selected) || hovered);
  const deleteLabel = data?.deleteLabel ?? 'Delete edge';
  const labelColor =
    typeof labelStyle?.fill === 'string'
      ? labelStyle.fill
      : typeof labelStyle?.color === 'string'
        ? labelStyle.color
        : undefined;

  return (
    <>
      <g onMouseEnter={handleEnter} onMouseLeave={handleLeave}>
        <BaseEdge
          id={id}
          path={edgePath}
          markerStart={markerStart}
          markerEnd={markerEnd}
          style={style}
          interactionWidth={interactionWidth}
        />
      </g>

      {(hasLabel || !isReadOnly) && (
        <EdgeLabelRenderer>
          <div
            data-slot="button-edge"
            data-edge-id={id}
            data-selected={selected ? 'true' : undefined}
            data-testid={`rf-button-edge-${id}`}
            onMouseEnter={handleEnter}
            onMouseLeave={handleLeave}
            onPointerDown={(e) => e.stopPropagation()}
            onMouseDown={(e) => e.stopPropagation()}
            style={{
              transform: `translate(-50%, -50%) translate(${labelX}px, ${labelY}px)`,
            }}
            className="nodrag nopan group pointer-events-auto absolute z-10 flex items-center gap-1"
          >
            {hasLabel && (
              <span
                className={cn(
                  'inline-flex max-w-[140px] items-center truncate rounded-full border px-2 py-0.5 text-[10.5px] font-medium leading-tight shadow-[var(--rh-shadow-card)] backdrop-blur-sm select-none',
                  resolveLabelToneClasses(data?.tone),
                  selected && 'border-[var(--rh-primary)] ring-1 ring-[var(--rh-primary)]/35',
                )}
                style={labelColor && !data?.tone ? { color: labelColor } : undefined}
              >
                {label}
              </span>
            )}

            {!isReadOnly && (
              <button
                type="button"
                aria-label={deleteLabel}
                title={deleteLabel}
                data-testid={`rf-edge-delete-${id}`}
                onClick={handleDeleteClick}
                className={cn(
                  'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-full border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-muted)] shadow-[var(--rh-shadow-card)] transition-all duration-150 outline-none',
                  'hover:border-[var(--rh-danger-border)] hover:bg-[var(--rh-danger-soft)] hover:text-[var(--rh-danger)]',
                  'focus-visible:scale-100 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-[var(--rh-danger)]',
                  hasLabel ? 'absolute -top-2 -right-2.5 h-[18px] w-[18px]' : 'h-5 w-5',
                  showDeleteButton
                    ? 'scale-100 opacity-100'
                    : 'scale-90 opacity-0 group-hover:scale-100 group-hover:opacity-100',
                )}
              >
                <XIcon className="h-3 w-3" />
              </button>
            )}
          </div>
        </EdgeLabelRenderer>
      )}
    </>
  );
}
