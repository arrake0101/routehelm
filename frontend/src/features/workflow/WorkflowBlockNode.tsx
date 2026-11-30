import { Handle, type NodeProps, Position } from '@xyflow/react';
import {
  AlertTriangleIcon,
  BotIcon,
  CheckCircle2Icon,
  ClockIcon,
  CpuIcon,
  GlobeIcon,
  LockIcon,
  RotateCcwIcon,
  ServerIcon,
  ShieldCheckIcon,
  SparklesIcon,
  TerminalIcon,
  XCircleIcon,
} from 'lucide-react';
import * as React from 'react';
import { createContext, memo, useContext } from 'react';
import { Badge, Button } from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type {
  BatchStrategy,
  BlockMeta,
  NodeRunState,
  RunDetail,
  StepLogDTO,
  ValidationIssue,
  WorkflowAgentHandoffPayload,
  WorkflowNode,
  WorkflowTarget,
} from '@/lib/workflow-types';
import {
  findBlockMeta,
  getNodeOutputPorts,
  nodeHasInputPort,
  type PortTone,
  type WorkflowBlockFlowNode,
} from './flowAdapter';
import {
  isZhLocale,
  localizeNodeSummary,
  localizeNodeTitle,
  localizePortLabel,
  localizeRunStatus,
  sanitizeInternalIdentifiers,
} from './workflowLocalization';

export interface WorkflowCanvasRuntimeContextValue {
  locale: string;
  readOnly: boolean;
  workflowId: string;
  workflowName: string;
  isTemplateDerived: boolean;
  blocks: BlockMeta[];
  selectedRun: RunDetail | null;
  nodeRunStateById: Map<string, NodeRunState>;
  latestStepByNodeId: Map<string, StepLogDTO>;
  issuesByNodeId: Map<string, ValidationIssue[]>;
  childCountByGroupId: Map<string, number>;
  dropTargetGroupId: string | null;
  onRerunFromNode?: (run: RunDetail, nodeId: string) => void;
  onOpenAgentRescue?: (payload: WorkflowAgentHandoffPayload) => void;
  onChangeBatchStrategy?: (nodeId: string, strategy: BatchStrategy) => void;
}

const DEFAULT_RUNTIME: WorkflowCanvasRuntimeContextValue = {
  locale: 'zh-CN',
  readOnly: false,
  workflowId: '',
  workflowName: '',
  isTemplateDerived: false,
  blocks: [],
  selectedRun: null,
  nodeRunStateById: new Map(),
  latestStepByNodeId: new Map(),
  issuesByNodeId: new Map(),
  childCountByGroupId: new Map(),
  dropTargetGroupId: null,
};

export const WorkflowCanvasRuntimeContext =
  createContext<WorkflowCanvasRuntimeContextValue>(DEFAULT_RUNTIME);

export function useWorkflowCanvasRuntime(): WorkflowCanvasRuntimeContextValue {
  return useContext(WorkflowCanvasRuntimeContext);
}

/** Translate with bilingual fallback when a Wave 16 key has not yet been merged into locale packs. */
export function tCanvas(
  locale: string,
  key: string,
  fallbackZh: string,
  fallbackEn: string,
  vars?: Record<string, string | number>,
): string {
  const translated = translate(locale, key, vars);
  if (translated !== key) return translated;
  let out = isZhLocale(locale) ? fallbackZh : fallbackEn;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      out = out.replaceAll(`{{${k}}}`, String(v));
    }
  }
  return out;
}

export function resolveNodeStatusBucket(
  status?: string,
): 'idle' | 'running' | 'waiting' | 'succeeded' | 'failed' {
  if (!status) return 'idle';
  const s = status.toLowerCase();
  if (s === 'running' || s === 'in_progress') return 'running';
  if (s === 'waiting_hitl' || s === 'waiting_gate' || s === 'waiting' || s === 'paused') {
    return 'waiting';
  }
  if (s === 'succeeded' || s === 'success' || s === 'passed' || s === 'pass') {
    return 'succeeded';
  }
  if (
    s === 'failed' ||
    s === 'fail' ||
    s === 'error' ||
    s === 'aborted' ||
    s === 'circuit_broken' ||
    s === 'rolled_back' ||
    s === 'interrupted'
  ) {
    return 'failed';
  }
  return 'idle';
}

export function targetAccentColor(target: WorkflowTarget, nodeType: string): string {
  if (nodeType === 'trigger.form' || nodeType === 'trigger.cron' || nodeType.startsWith('trg_')) {
    return 'var(--rh-node-trigger)';
  }
  if (nodeType === 'hitl.approve' || nodeType === 'logic.branch') {
    return 'var(--rh-node-gate)';
  }
  if (nodeType === 'output.artifact') {
    return 'var(--rh-success)';
  }
  switch (target) {
    case 'connector':
      return 'var(--rh-node-inspect)';
    case 'host':
      return 'var(--rh-node-action)';
    case 'local':
      return 'var(--rh-node-gate)';
    case 'ai':
      return 'var(--rh-node-agent)';
    case 'memory':
    default:
      return 'var(--rh-node-scope)';
  }
}

export function targetDisplayLabel(locale: string, target: WorkflowTarget): string {
  switch (target) {
    case 'connector':
      return tCanvas(locale, 'workflow.target.connector', '外部服务', 'Connector');
    case 'host':
      return tCanvas(locale, 'workflow.target.host', '远端主机', 'Host');
    case 'local':
      return tCanvas(locale, 'workflow.target.local', '本机', 'Local');
    case 'ai':
      return tCanvas(locale, 'workflow.target.ai', 'AI', 'AI');
    case 'memory':
    default:
      return tCanvas(locale, 'workflow.target.memory', '内存', 'Memory');
  }
}

function TargetIcon({ target }: { target: WorkflowTarget }): React.ReactElement {
  switch (target) {
    case 'connector':
      return <GlobeIcon className="h-3.5 w-3.5 shrink-0" />;
    case 'host':
      return <ServerIcon className="h-3.5 w-3.5 shrink-0" />;
    case 'local':
      return <TerminalIcon className="h-3.5 w-3.5 shrink-0" />;
    case 'ai':
      return <SparklesIcon className="h-3.5 w-3.5 shrink-0" />;
    case 'memory':
    default:
      return <CpuIcon className="h-3.5 w-3.5 shrink-0" />;
  }
}

function portToneColor(tone: PortTone): string {
  switch (tone) {
    case 'success':
      return 'var(--rh-success)';
    case 'danger':
      return 'var(--rh-danger)';
    case 'warning':
      return 'var(--rh-warning)';
    case 'agent':
      return 'var(--rh-agent)';
    default:
      return 'var(--rh-primary)';
  }
}

function resolvePortDisplayText(locale: string, portId: string, customLabel?: string): string {
  const trimmed = customLabel?.trim() ?? '';
  if (trimmed && (isZhLocale(locale) || !hasCjk(trimmed))) {
    return trimmed;
  }
  switch (portId) {
    case 'out':
      return tCanvas(locale, 'workflow.port.out', '输出', 'Out');
    case 'default':
      return tCanvas(locale, 'workflow.port.default', '默认', 'Default');
    case 'approved':
      return tCanvas(locale, 'workflow.port.approved', '已批准', 'Approved');
    case 'rejected':
      return tCanvas(locale, 'workflow.port.rejected', '已拒绝', 'Rejected');
    default:
      return localizePortLabel(locale, portId);
  }
}

function formatDurationMs(ms?: number): string {
  if (typeof ms !== 'number' || ms <= 0) return '';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(ms >= 10_000 ? 0 : 1)}s`;
}

function deriveNodePreview(
  node: WorkflowNode,
  locale: string,
  isTemplateDerived: boolean,
  blockMeta?: BlockMeta,
): { text: string; isAsciiSnippet: boolean } {
  const cfg = node.config ?? {};
  if (node.type === 'connector.http') {
    const method = typeof cfg.method === 'string' && cfg.method.trim() ? cfg.method.trim().toUpperCase() : 'GET';
    const path = typeof cfg.path === 'string' && cfg.path.trim() ? cfg.path.trim() : '/';
    return { text: `${method} ${path}`, isAsciiSnippet: true };
  }
  if (node.type === 'sftp.render' && typeof cfg.remotePath === 'string' && cfg.remotePath.trim()) {
    return { text: cfg.remotePath.trim(), isAsciiSnippet: true };
  }
  if (node.type === 'trigger.cron' && typeof cfg.cronExpr === 'string' && cfg.cronExpr.trim()) {
    return { text: cfg.cronExpr.trim(), isAsciiSnippet: true };
  }
  const canShowRawTemplateText = (text: string): boolean =>
    !isTemplateDerived || isZhLocale(locale) || !hasCjk(text);

  if (node.type === 'ssh.exec' && typeof cfg.script === 'string' && cfg.script.trim()) {
    const firstLine = cfg.script.trim().split(/\r?\n/)[0]?.trim() ?? '';
    if (firstLine && !node.ruleSummary && canShowRawTemplateText(firstLine)) {
      return { text: firstLine, isAsciiSnippet: false };
    }
  }
  if (node.type === 'local.exec' && typeof cfg.command === 'string' && cfg.command.trim() && !node.ruleSummary) {
    const cmd = cfg.command.trim();
    if (canShowRawTemplateText(cmd)) {
      return { text: cmd, isAsciiSnippet: false };
    }
  }
  if (node.type === 'hitl.approve' && typeof cfg.summary === 'string' && cfg.summary.trim()) {
    const summaryText = cfg.summary.trim();
    if (canShowRawTemplateText(summaryText)) {
      return { text: sanitizeInternalIdentifiers(summaryText, locale), isAsciiSnippet: false };
    }
  }
  if (node.type === 'output.artifact' && Array.isArray(cfg.artifacts)) {
    const count = cfg.artifacts.length;
    if (count > 0 && !node.ruleSummary) {
      return {
        text: tCanvas(
          locale,
          'workflow.canvas.artifactsCount',
          '{{count}} 项交付产物',
          '{{count}} deliverable(s)',
          { count },
        ),
        isAsciiSnippet: false,
      };
    }
  }

  const localized = localizeNodeSummary(node, locale, blockMeta, isTemplateDerived);
  return { text: localized, isAsciiSnippet: false };
}

export const WorkflowBlockNode = memo(function WorkflowBlockNode({
  id,
  data,
  selected,
  isConnectable,
}: NodeProps<WorkflowBlockFlowNode>): React.ReactElement {
  const runtime = useWorkflowCanvasRuntime();
  const {
    locale,
    workflowId,
    workflowName,
    isTemplateDerived,
    blocks,
    selectedRun,
    nodeRunStateById,
    latestStepByNodeId,
    issuesByNodeId,
    onRerunFromNode,
    onOpenAgentRescue,
  } = runtime;

  const node = data.node;
  const blockMeta = findBlockMeta(node.type, blocks);
  const runState = nodeRunStateById.get(id);
  const stepLog = latestStepByNodeId.get(id);
  const issues = issuesByNodeId.get(id) ?? [];

  const statusText = runState?.status || stepLog?.status || '';
  const statusBucket = resolveNodeStatusBucket(statusText);
  const durationLabel = formatDurationMs(runState?.durationMs ?? stepLog?.durationMs);
  const hasInput = nodeHasInputPort(node.type);
  const outputPorts = getNodeOutputPorts(node, blockMeta);
  const accentColor = targetAccentColor(node.target, node.type);
  const title = localizeNodeTitle(node, locale, blockMeta, isTemplateDerived);
  const preview = deriveNodePreview(node, locale, isTemplateDerived, blockMeta);
  const requiresApproval =
    node.type === 'hitl.approve' ||
    Boolean(node.config?.requiresApproval);
  const isDisabled = Boolean(node.policy?.disabled);

  const statusClass =
    statusBucket !== 'idle' ? `is-${statusBucket}` : '';

  const showQuickActions =
    Boolean(selected) ||
    statusBucket === 'failed' ||
    statusBucket === 'waiting' ||
    (Boolean(selectedRun) && statusBucket === 'succeeded');

  const canRerunHere = Boolean(selectedRun && onRerunFromNode);
  const canAskAgent = Boolean(
    onOpenAgentRescue && (statusBucket === 'failed' || statusBucket === 'waiting' || selected),
  );

  const handleRerunClick = (e: React.MouseEvent): void => {
    e.stopPropagation();
    if (selectedRun && onRerunFromNode) {
      onRerunFromNode(selectedRun, id);
    }
  };

  const handleAskAgentClick = (e: React.MouseEvent): void => {
    e.stopPropagation();
    if (!onOpenAgentRescue) return;
    const errMsg = runState?.error || stepLog?.errorText || undefined;
    const logsExcerpt = stepLog?.logsText ? stepLog.logsText.slice(-1200) : undefined;
    const hostId = stepLog?.hostId || undefined;
    const hostName = hostId ? selectedRun?.hostStates?.[hostId]?.hostName : undefined;
    onOpenAgentRescue({
      workflowId: selectedRun?.workflowId || workflowId,
      workflowName: selectedRun?.workflowName || workflowName,
      runId: selectedRun?.id,
      nodeId: id,
      nodeLabel: title,
      nodeType: node.type,
      hostId,
      hostName,
      error: errMsg,
      logsExcerpt,
    });
  };

  return (
    <div
      className={`rh-rf-node-card relative flex flex-col overflow-visible ${selected ? 'is-selected' : ''} ${statusClass} ${isDisabled ? 'opacity-60' : ''}`}
      data-testid={`rf-node-${id}`}
      data-node-type={node.type}
      data-node-target={node.target}
      data-node-status={statusBucket}
    >
      {/* Target top accent bar */}
      <div
        className="h-[3px] w-full rounded-t-[calc(var(--rh-radius-lg)-1px)]"
        style={{ background: accentColor }}
      />

      {/* Input handle (omitted on trigger.* nodes) */}
      {hasInput && (
        <Handle
          type="target"
          position={Position.Left}
          id="in"
          isConnectable={isConnectable}
          style={{ borderColor: accentColor }}
          data-testid={`rf-handle-in-${id}`}
        />
      )}

      {/* Single output handle centered on right edge */}
      {outputPorts.length === 1 && (
        <Handle
          type="source"
          position={Position.Right}
          id={outputPorts[0].id}
          isConnectable={isConnectable}
          style={{ borderColor: portToneColor(outputPorts[0].tone) }}
          data-testid={`rf-handle-out-${id}-${outputPorts[0].id}`}
        />
      )}

      {/* Header */}
      <div className="flex items-center justify-between gap-1.5 px-2.5 pt-2 pb-1">
        <div className="flex min-w-0 items-center gap-1.5">
          <span
            className="flex h-5 w-5 shrink-0 items-center justify-center rounded-[5px]"
            style={{
              color: accentColor,
              background: `color-mix(in srgb, ${accentColor} 12%, transparent)`,
            }}
          >
            <TargetIcon target={node.target} />
          </span>
          <span
            className="truncate text-[12px] font-semibold text-[var(--rh-text-primary)]"
            title={title}
          >
            {title}
          </span>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {issues.length > 0 && (
            <span
              className="inline-flex h-4 w-4 items-center justify-center rounded-full bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]"
              title={issues.map((item) => item.message).join('\n')}
              data-testid={`rf-node-issue-${id}`}
            >
              <AlertTriangleIcon className="h-3 w-3" />
            </span>
          )}
          <Badge variant="neutral" className="px-1.5 py-0 text-[10px]">
            {targetDisplayLabel(locale, node.target)}
          </Badge>
        </div>
      </div>

      {/* Preview / Rule Summary */}
      <div className="px-2.5 pb-1.5">
        {preview.isAsciiSnippet ? (
          <div className="mono truncate rounded-[4px] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[10.5px] text-[var(--rh-text-secondary)]">
            {stripCjkInMono(preview.text)}
          </div>
        ) : (
          <p className="line-clamp-2 text-[11px] leading-[1.35] text-[var(--rh-text-secondary)]">
            {preview.text}
          </p>
        )}
      </div>

      {/* Metadata Pills: Concurrency Lock + Approval Gate + Execution Status */}
      {(node.concurrencyKey || requiresApproval || statusBucket !== 'idle' || blockMeta?.code) && (
        <div className="flex flex-wrap items-center gap-1 border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1">
          {blockMeta?.code && (
            <span className="mono text-[9.5px] font-semibold text-[var(--rh-text-muted)]">
              {stripCjkInMono(blockMeta.code)}
            </span>
          )}

          {node.concurrencyKey && (
            <span
              className="inline-flex max-w-[140px] items-center gap-0.5 rounded-[4px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-1 py-0 text-[9.5px] text-[var(--rh-text-secondary)]"
              title={`${tCanvas(locale, 'workflow.canvas.concurrencyLock', '并发互斥锁', 'Concurrency lock')}: ${node.concurrencyKey}`}
              data-testid={`rf-node-lock-${id}`}
            >
              <LockIcon className="h-2.5 w-2.5 shrink-0 text-[var(--rh-warning)]" />
              <span className="mono truncate">
                {stripCjkInMono(node.concurrencyKey)}
                {typeof node.concurrencyLimit === 'number' && node.concurrencyLimit > 0
                  ? `:${node.concurrencyLimit}`
                  : ''}
              </span>
            </span>
          )}

          {requiresApproval && (
            <span
              className="inline-flex items-center gap-0.5 rounded-[4px] bg-[var(--rh-warning-soft)] px-1 py-0 text-[9.5px] font-medium text-[var(--rh-warning)]"
              data-testid={`rf-node-approval-pill-${id}`}
            >
              <ShieldCheckIcon className="h-2.5 w-2.5 shrink-0" />
              <span>{tCanvas(locale, 'core.settings.hitl.badge', '需确认', 'Approval')}</span>
            </span>
          )}

          {statusBucket !== 'idle' && (
            <span
              className="ml-auto inline-flex items-center gap-1 rounded-[4px] px-1 py-0 text-[10px] font-medium"
              style={{
                color:
                  statusBucket === 'succeeded'
                    ? 'var(--rh-success)'
                    : statusBucket === 'failed'
                      ? 'var(--rh-danger)'
                      : statusBucket === 'waiting'
                        ? 'var(--rh-warning)'
                        : 'var(--rh-primary)',
                background:
                  statusBucket === 'succeeded'
                    ? 'var(--rh-success-soft)'
                    : statusBucket === 'failed'
                      ? 'var(--rh-danger-soft)'
                      : statusBucket === 'waiting'
                        ? 'var(--rh-warning-soft)'
                        : 'var(--rh-primary-soft)',
              }}
              data-testid={`rf-node-status-${id}`}
            >
              {statusBucket === 'succeeded' && <CheckCircle2Icon className="h-2.5 w-2.5" />}
              {statusBucket === 'failed' && <XCircleIcon className="h-2.5 w-2.5" />}
              {statusBucket === 'waiting' && <ClockIcon className="h-2.5 w-2.5" />}
              {statusBucket === 'running' && (
                <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-current" />
              )}
              <span>{localizeRunStatus(locale, statusText)}</span>
              {durationLabel && <span className="mono text-[9.5px] opacity-85">{durationLabel}</span>}
            </span>
          )}
        </div>
      )}

      {/* Multi-Port Output Strip with aligned right-edge Handles */}
      {outputPorts.length > 1 && (
        <div className="flex flex-col border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] py-0.5">
          {outputPorts.map((port) => (
            <div
              key={port.id}
              className="relative flex h-[22px] w-full items-center justify-end pr-3 pl-2.5 text-[10px]"
            >
              <span
                className="truncate font-medium"
                style={{ color: portToneColor(port.tone) }}
              >
                {resolvePortDisplayText(locale, port.id, port.label)}
              </span>
              <Handle
                type="source"
                position={Position.Right}
                id={port.id}
                isConnectable={isConnectable}
                style={{
                  borderColor: portToneColor(port.tone),
                  top: '50%',
                  right: -5,
                }}
                data-testid={`rf-handle-out-${id}-${port.id}`}
              />
            </div>
          ))}
        </div>
      )}

      {/* Quick Actions: Rerun From Here + Ask AI Rescue */}
      {showQuickActions && (canRerunHere || canAskAgent) && (
        <div
          className="nodrag nopan flex items-center justify-end gap-1 rounded-b-[calc(var(--rh-radius-lg)-1px)] border-t border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 py-1"
          onPointerDown={(e) => e.stopPropagation()}
        >
          {canRerunHere && (
            <Button
              size="xs"
              variant="outline"
              className="h-5 gap-1 px-1.5 text-[10px]"
              data-testid={`node-rerun-btn-${id}`}
              onClick={handleRerunClick}
            >
              <RotateCcwIcon className="h-2.5 w-2.5" />
              <span>
                {tCanvas(locale, 'workflow.canvas.rerunFromNode', '从此重跑', 'Rerun here')}
              </span>
            </Button>
          )}
          {canAskAgent && (
            <Button
              size="xs"
              variant={statusBucket === 'failed' ? 'danger' : 'ghost'}
              className="h-5 gap-1 px-1.5 text-[10px]"
              data-testid={`node-ask-agent-btn-${id}`}
              onClick={handleAskAgentClick}
            >
              <BotIcon className="h-2.5 w-2.5" />
              <span>
                {tCanvas(locale, 'workflow.canvas.askAgentRescue', 'AI 排障', 'Ask AI')}
              </span>
            </Button>
          )}
        </div>
      )}
    </div>
  );
});
