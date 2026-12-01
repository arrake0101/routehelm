import { type NodeProps, NodeResizer, Position } from '@xyflow/react';
import { AlertTriangleIcon, LayersIcon } from 'lucide-react';
import * as React from 'react';
import { memo } from 'react';
import { Badge, cn } from '@/components/ui';
import { BaseHandle, NodeStatusIndicator } from '@/components/ui/flow';
import { stripCjkInMono } from '@/lib/i18n';
import type { BatchStrategy } from '@/lib/workflow-types';
import {
  BATCH_MIN_HEIGHT,
  BATCH_MIN_WIDTH,
  type BatchGroupFlowNode,
} from './flowAdapter';
import {
  resolveNodeStatusBucket,
  tCanvas,
  toIndicatorStatus,
  useWorkflowCanvasRuntime,
} from './WorkflowBlockNode';
import { localizeNodeTitle } from './workflowLocalization';

const STRATEGY_ORDER: readonly BatchStrategy[] = ['serial', 'parallel', 'canary'];

export const BatchGroupNode = memo(function BatchGroupNode({
  id,
  data,
  selected,
  isConnectable,
}: NodeProps<BatchGroupFlowNode>): React.ReactElement {
  const runtime = useWorkflowCanvasRuntime();
  const {
    locale,
    readOnly,
    isTemplateDerived,
    blocks,
    selectedRun,
    nodeRunStateById,
    issuesByNodeId,
    childCountByGroupId,
    dropTargetGroupId,
    onChangeBatchStrategy,
  } = runtime;

  const node = data.node;
  const blockMeta = blocks.find((b) => b.type === node.type);
  const title = localizeNodeTitle(node, locale, blockMeta, isTemplateDerived);
  const cfg = node.config ?? {};
  const strategy: BatchStrategy =
    cfg.strategy === 'serial' || cfg.strategy === 'parallel' || cfg.strategy === 'canary'
      ? cfg.strategy
      : 'canary';
  const maxConcurrency =
    typeof cfg.maxConcurrency === 'number' && cfg.maxConcurrency > 0
      ? Math.round(cfg.maxConcurrency)
      : 3;
  const itemsExpr = typeof cfg.itemsExpr === 'string' ? cfg.itemsExpr.trim() : '';

  const runState = nodeRunStateById.get(id);
  const issues = issuesByNodeId.get(id) ?? [];
  const childCount = childCountByGroupId.get(id) ?? 0;
  const isDropTarget = dropTargetGroupId === id;

  // Derive live batch progress from NodeRunState (fallback to RunDetail.hostStates if present)
  let batchTotal = runState?.batchTotal ?? 0;
  let batchDone = runState?.batchDone ?? 0;
  let batchFailed = runState?.batchFailed ?? 0;
  if (batchTotal === 0 && selectedRun && Object.keys(selectedRun.hostStates ?? {}).length > 0) {
    const hosts = Object.values(selectedRun.hostStates);
    batchTotal = hosts.length;
    batchDone = hosts.filter((h) => {
      const b = resolveNodeStatusBucket(h.status);
      return b === 'succeeded' || b === 'failed';
    }).length;
    batchFailed = hosts.filter((h) => resolveNodeStatusBucket(h.status) === 'failed').length;
  }

  const statusBucket = resolveNodeStatusBucket(runState?.status);
  const indicatorStatus = toIndicatorStatus(statusBucket);

  const strategyLabel = (mode: BatchStrategy): string => {
    switch (mode) {
      case 'serial':
        return tCanvas(locale, 'workflow.option.mode.serial', '串行', 'Serial');
      case 'parallel':
        return `${tCanvas(locale, 'workflow.option.mode.parallel', '并行', 'Parallel')}(${maxConcurrency})`;
      case 'canary':
        return tCanvas(locale, 'workflow.option.mode.canary', '先试跑 1 台', '1st Host First');
    }
  };

  return (
    <NodeStatusIndicator
      status={indicatorStatus}
      variant="ring"
      className="h-full w-full rounded-[16px]"
    >
      <div
        className={cn(
          'rh-rf-batch-group relative flex h-full w-full flex-col rounded-[16px] border-2 border-dashed border-[var(--rh-node-scope)]/65 bg-[var(--rh-bg-surface)]/75 shadow-[var(--rh-shadow-card)] backdrop-blur-[2px] transition-[border-color,box-shadow,background-color] duration-150',
          selected &&
            'is-selected border-solid border-[var(--rh-primary)] ring-2 ring-[var(--rh-primary)]/40',
          isDropTarget &&
            'is-drop-target border-solid border-[var(--rh-primary)] bg-[var(--rh-primary-soft)]/50',
        )}
        data-slot="batch-group-node"
        data-testid={`rf-batch-group-${id}`}
        data-batch-strategy={strategy}
      >
        {!readOnly && (
          <NodeResizer
            isVisible={Boolean(selected)}
            minWidth={BATCH_MIN_WIDTH}
            minHeight={BATCH_MIN_HEIGHT}
            lineStyle={{ borderColor: 'var(--rh-primary)' }}
            handleStyle={{
              width: 9,
              height: 9,
              borderRadius: 3,
              borderColor: 'var(--rh-primary)',
              background: 'var(--rh-bg-surface)',
            }}
          />
        )}

        {/* Authentic React Flow UI BaseHandle ports for Fan-Out / Fan-In container */}
        <BaseHandle
          type="target"
          position={Position.Left}
          id="in"
          isConnectable={isConnectable}
          accentColor="var(--rh-node-scope)"
          data-testid={`rf-handle-in-${id}`}
        />
        <BaseHandle
          type="source"
          position={Position.Right}
          id="out"
          isConnectable={isConnectable}
          accentColor="var(--rh-node-scope)"
          data-testid={`rf-handle-out-${id}-out`}
        />

        {/* Elevated Frosted Header Bar: Squircle Icon + Title + Item Count + Strategy Toggle + Progress */}
        <div className="flex min-h-[50px] flex-wrap items-center justify-between gap-2 rounded-t-[14px] border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]/92 px-3.5 py-2 backdrop-blur-sm">
          <div className="flex min-w-0 items-center gap-2">
            <span
              className="flex h-7 w-7 shrink-0 items-center justify-center rounded-[9px] border"
              style={{
                color: 'var(--rh-node-scope)',
                background: 'color-mix(in srgb, var(--rh-node-scope) 14%, transparent)',
                borderColor: 'color-mix(in srgb, var(--rh-node-scope) 28%, transparent)',
              }}
            >
              <LayersIcon className="h-4 w-4" />
            </span>

            <div className="flex min-w-0 flex-col gap-0.5">
              <div className="flex items-center gap-1.5">
                <span
                  className="truncate text-[13px] font-semibold leading-tight text-[var(--rh-text-primary)]"
                  title={title}
                >
                  {title}
                </span>
                <span
                  className="mono shrink-0 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--rh-text-muted)]"
                  data-testid={`batch-child-count-${id}`}
                >
                  {childCount}
                </span>
              </div>
              {itemsExpr && (
                <span
                  className="mono max-w-[160px] truncate text-[10px] text-[var(--rh-text-muted)]"
                  title={itemsExpr}
                >
                  {stripCjkInMono(itemsExpr)}
                </span>
              )}
            </div>

            {issues.length > 0 && (
              <span
                className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]"
                title={issues.map((i) => i.message).join('\n')}
              >
                <AlertTriangleIcon className="h-3.5 w-3.5" />
              </span>
            )}
          </div>

          <div className="nodrag nopan flex shrink-0 items-center gap-1.5">
            {/* Strategy segmented toggle */}
            <div
              className="inline-flex items-center rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
              role="group"
              aria-label={tCanvas(
                locale,
                'workflow.canvas.batchStrategy',
                '批量策略',
                'Batch strategy',
              )}
              onPointerDown={(e) => e.stopPropagation()}
            >
              {STRATEGY_ORDER.map((mode) => {
                const active = strategy === mode;
                return (
                  <button
                    key={mode}
                    type="button"
                    disabled={readOnly}
                    data-testid={`batch-strategy-${id}-${mode}`}
                    aria-pressed={active}
                    onClick={(e) => {
                      e.stopPropagation();
                      if (!readOnly && onChangeBatchStrategy) {
                        onChangeBatchStrategy(id, mode);
                      }
                    }}
                    className={cn(
                      'rounded-[6px] px-2 py-0.5 text-[10.5px] font-medium transition-colors',
                      active
                        ? 'bg-[var(--rh-primary)] text-[var(--rh-text-on-primary)] shadow-xs'
                        : 'text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]',
                      readOnly ? 'cursor-default opacity-80' : 'cursor-pointer',
                    )}
                  >
                    {strategyLabel(mode)}
                  </button>
                );
              })}
            </div>

            {/* Live Fan-Out/Fan-In progress pill */}
            {batchTotal > 0 && (
              <Badge
                variant={
                  batchFailed > 0
                    ? 'danger'
                    : batchDone >= batchTotal
                      ? 'success'
                      : 'primary'
                }
                className="mono px-2 py-0.5 text-[10.5px]"
                data-testid={`batch-progress-${id}`}
              >
                {batchDone}/{batchTotal}
                {batchFailed > 0 ? ` (${batchFailed}!)` : ''}
              </Badge>
            )}
          </div>
        </div>

        {/* Container body: empty drop hint when no child steps are nested yet */}
        <div className="pointer-events-none flex flex-1 items-center justify-center p-4">
          {childCount === 0 && (
            <div
              className="rounded-[10px] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/80 px-3.5 py-2 text-center text-[11.5px] text-[var(--rh-text-muted)]"
              data-testid={`batch-empty-hint-${id}`}
            >
              {tCanvas(
                locale,
                'workflow.canvas.batchEmpty',
                '拖入步骤到此批量容器',
                'Drop steps into this batch group',
              )}
            </div>
          )}
        </div>
      </div>
    </NodeStatusIndicator>
  );
});
