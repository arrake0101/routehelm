import { Handle, type NodeProps, NodeResizer, Position } from '@xyflow/react';
import { AlertTriangleIcon, LayersIcon } from 'lucide-react';
import * as React from 'react';
import { memo } from 'react';
import { Badge } from '@/components/ui';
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
  const statusBorderColor =
    statusBucket === 'failed'
      ? 'var(--rh-danger)'
      : statusBucket === 'succeeded'
        ? 'var(--rh-success)'
        : statusBucket === 'waiting'
          ? 'var(--rh-warning)'
          : statusBucket === 'running'
            ? 'var(--rh-primary)'
            : undefined;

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
    <div
      className={`rh-rf-batch-group relative flex h-full w-full flex-col ${selected ? 'is-selected' : ''} ${isDropTarget ? 'is-drop-target' : ''}`}
      style={statusBorderColor ? { borderColor: statusBorderColor } : undefined}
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
            width: 8,
            height: 8,
            borderRadius: 2,
            borderColor: 'var(--rh-primary)',
            background: 'var(--rh-bg-surface)',
          }}
        />
      )}

      {/* Input & Output Handles for Fan-Out / Fan-In container */}
      <Handle
        type="target"
        position={Position.Left}
        id="in"
        isConnectable={isConnectable}
        style={{ borderColor: 'var(--rh-node-scope)' }}
        data-testid={`rf-handle-in-${id}`}
      />
      <Handle
        type="source"
        position={Position.Right}
        id="out"
        isConnectable={isConnectable}
        style={{ borderColor: 'var(--rh-node-scope)' }}
        data-testid={`rf-handle-out-${id}-out`}
      />

      {/* Top Header Bar: Title + Strategy Toggle + Live Progress */}
      <div className="flex min-h-[44px] flex-wrap items-center justify-between gap-2 rounded-t-[calc(var(--rh-radius-lg)-2px)] border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-1.5">
        <div className="flex min-w-0 items-center gap-1.5">
          <span
            className="flex h-5 w-5 shrink-0 items-center justify-center rounded-[5px]"
            style={{
              color: 'var(--rh-node-scope)',
              background: 'color-mix(in srgb, var(--rh-node-scope) 14%, transparent)',
            }}
          >
            <LayersIcon className="h-3.5 w-3.5" />
          </span>
          <span
            className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]"
            title={title}
          >
            {title}
          </span>
          {itemsExpr && (
            <span
              className="mono hidden max-w-[140px] truncate rounded-[4px] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--rh-text-muted)] sm:inline-block"
              title={itemsExpr}
            >
              {stripCjkInMono(itemsExpr)}
            </span>
          )}
          {issues.length > 0 && (
            <span
              className="inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]"
              title={issues.map((i) => i.message).join('\n')}
            >
              <AlertTriangleIcon className="h-3 w-3" />
            </span>
          )}
        </div>

        <div className="nodrag nopan flex shrink-0 items-center gap-1.5">
          {/* Strategy segmented toggle */}
          <div
            className="inline-flex items-center rounded-[6px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
            role="group"
            aria-label={tCanvas(locale, 'workflow.canvas.batchStrategy', '批量策略', 'Batch strategy')}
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
                  className={`rounded-[4px] px-1.5 py-0.5 text-[10px] font-medium transition-colors ${
                    active
                      ? 'bg-[var(--rh-primary)] text-[var(--rh-text-on-primary)]'
                      : 'text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)] hover:text-[var(--rh-text-primary)]'
                  } ${readOnly ? 'cursor-default opacity-80' : 'cursor-pointer'}`}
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
              className="mono px-1.5 py-0 text-[10px]"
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
            className="rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/75 px-3 py-2 text-center text-[11.5px] text-[var(--rh-text-muted)]"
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
  );
});
