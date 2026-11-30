import { type NodeProps, NodeToolbar, Position } from '@xyflow/react';
import {
  AlertTriangleIcon,
  BotIcon,
  CheckCircle2Icon,
  ClockIcon,
  CopyIcon,
  CpuIcon,
  FileCode2Icon,
  FileTextIcon,
  GitBranchIcon,
  GlobeIcon,
  LockIcon,
  PackageCheckIcon,
  RotateCcwIcon,
  ServerIcon,
  ShieldCheckIcon,
  SparklesIcon,
  TerminalIcon,
  Trash2Icon,
  XCircleIcon,
  ZapIcon,
} from 'lucide-react';
import * as React from 'react';
import { createContext, memo, useContext } from 'react';
import {
  BaseHandle,
  BaseNode,
  BaseNodeContent,
  BaseNodeFooter,
  BaseNodeHeader,
  BaseNodeHeaderTitle,
  Button,
  cn,
  LabeledHandle,
  type NodeStatus,
  NodeStatusIndicator,
} from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type {
  ArtifactSpec,
  BatchStrategy,
  BlockMeta,
  NodeRunState,
  RunDetail,
  StepLogDTO,
  ValidationIssue,
  WorkflowAgentHandoffPayload,
  WorkflowInputField,
  WorkflowNode,
  WorkflowTarget,
} from '@/lib/workflow-types';
import {
  findBlockMeta,
  getNodeOutputPorts,
  nodeHasInputPort,
  type WorkflowBlockFlowNode,
} from './flowAdapter';
import {
  isZhLocale,
  localizeNodeSummary,
  localizeNodeTitle,
  localizePortLabel,
  localizeRunStatus,
  localizeWorkflowText,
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
  onDuplicateNode?: (nodeId: string) => void;
  onDeleteNode?: (nodeId: string) => void;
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

/** Translate with bilingual fallback when a key has not yet been merged into locale packs. */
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

export function toIndicatorStatus(
  bucket: ReturnType<typeof resolveNodeStatusBucket>,
): NodeStatus {
  switch (bucket) {
    case 'running':
      return 'loading';
    case 'waiting':
      return 'waiting';
    case 'succeeded':
      return 'success';
    case 'failed':
      return 'error';
    case 'idle':
    default:
      return 'initial';
  }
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

function NodeTypeIcon({
  nodeType,
  target,
}: {
  nodeType: string;
  target: WorkflowTarget;
}): React.ReactElement {
  if (nodeType === 'trigger.form') return <ZapIcon className="h-4 w-4 shrink-0" />;
  if (nodeType === 'trigger.cron') return <ClockIcon className="h-4 w-4 shrink-0" />;
  if (nodeType === 'sftp.render') return <FileCode2Icon className="h-4 w-4 shrink-0" />;
  if (nodeType === 'logic.branch') return <GitBranchIcon className="h-4 w-4 shrink-0" />;
  if (nodeType === 'hitl.approve') return <ShieldCheckIcon className="h-4 w-4 shrink-0" />;
  if (nodeType === 'output.artifact') return <PackageCheckIcon className="h-4 w-4 shrink-0" />;
  if (nodeType === 'data.transform') return <FileTextIcon className="h-4 w-4 shrink-0" />;

  switch (target) {
    case 'connector':
      return <GlobeIcon className="h-4 w-4 shrink-0" />;
    case 'host':
      return <ServerIcon className="h-4 w-4 shrink-0" />;
    case 'local':
      return <TerminalIcon className="h-4 w-4 shrink-0" />;
    case 'ai':
      return <SparklesIcon className="h-4 w-4 shrink-0" />;
    case 'memory':
    default:
      return <CpuIcon className="h-4 w-4 shrink-0" />;
  }
}

function resolvePortDisplayText(locale: string, portId: string, customLabel?: string): string {
  const trimmed = customLabel?.trim() ?? '';
  if (trimmed) {
    const localized = localizeWorkflowText(trimmed, locale);
    if (isZhLocale(locale) || !hasCjk(localized)) {
      return localized;
    }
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

function artifactKindShortCode(kind: ArtifactSpec['kind']): string {
  switch (kind) {
    case 'url_copy':
      return 'URL';
    case 'qr':
      return 'QR';
    case 'metrics_table':
      return 'TABLE';
    case 'text_file':
      return 'FILE';
    default:
      return 'OUT';
  }
}

interface StructuredPreview {
  summaryText: string;
  codeChip?: { prefix?: string; value: string };
  metaChips?: string[];
}

function deriveStructuredPreview(
  node: WorkflowNode,
  locale: string,
  isTemplateDerived: boolean,
  blockMeta?: BlockMeta,
): StructuredPreview {
  const cfg = node.config ?? {};
  const canShowRawTemplateText = (text: string): boolean =>
    !isTemplateDerived || isZhLocale(locale) || !hasCjk(text);

  const fallbackSummary = localizeNodeSummary(node, locale, blockMeta, isTemplateDerived);

  if (node.type === 'connector.http') {
    const method =
      typeof cfg.method === 'string' && cfg.method.trim() ? cfg.method.trim().toUpperCase() : 'GET';
    const path = typeof cfg.path === 'string' && cfg.path.trim() ? cfg.path.trim() : '/';
    return {
      summaryText: fallbackSummary,
      codeChip: { prefix: method, value: path },
    };
  }

  if (node.type === 'sftp.render') {
    const remotePath = typeof cfg.remotePath === 'string' ? cfg.remotePath.trim() : '';
    const hostRef = typeof cfg.hostRef === 'string' ? cfg.hostRef.trim() : '';
    return {
      summaryText: fallbackSummary,
      ...(remotePath ? { codeChip: { value: remotePath } } : {}),
      ...(hostRef ? { metaChips: [hostRef] } : {}),
    };
  }

  if (node.type === 'ssh.exec') {
    const hostRef = typeof cfg.hostRef === 'string' ? cfg.hostRef.trim() : '';
    const rawScript = typeof cfg.script === 'string' ? cfg.script.trim() : '';
    const firstLine = rawScript.split(/\r?\n/)[0]?.trim() ?? '';
    const summaryText =
      node.ruleSummary || !firstLine || !canShowRawTemplateText(firstLine)
        ? fallbackSummary
        : firstLine;
    return {
      summaryText,
      ...(hostRef ? { codeChip: { prefix: 'SSH', value: hostRef } } : {}),
    };
  }

  if (node.type === 'local.exec') {
    const cmd = typeof cfg.command === 'string' ? cfg.command.trim() : '';
    const hasCodeChip = Boolean(cmd && !hasCjk(cmd));
    const summaryText =
      node.ruleSummary || hasCodeChip || !cmd || !canShowRawTemplateText(cmd)
        ? fallbackSummary
        : cmd;
    return {
      summaryText,
      ...(hasCodeChip ? { codeChip: { prefix: '$', value: cmd } } : {}),
    };
  }

  if (node.type === 'trigger.cron') {
    const cronExpr = typeof cfg.cronExpr === 'string' ? cfg.cronExpr.trim() : '';
    return {
      summaryText: fallbackSummary,
      ...(cronExpr ? { codeChip: { prefix: 'CRON', value: cronExpr } } : {}),
    };
  }

  if (node.type === 'trigger.form') {
    const fields = Array.isArray(cfg.inputsSchema)
      ? (cfg.inputsSchema as WorkflowInputField[])
      : [];
    const keys = fields
      .map((f) => (typeof f?.key === 'string' ? f.key.trim() : ''))
      .filter((k) => Boolean(k) && !hasCjk(k))
      .slice(0, 3);
    return {
      summaryText: fallbackSummary,
      ...(keys.length > 0 ? { metaChips: keys } : {}),
    };
  }

  if (node.type === 'hitl.approve') {
    const summaryRaw = typeof cfg.summary === 'string' ? cfg.summary.trim() : '';
    const summaryText =
      summaryRaw && canShowRawTemplateText(summaryRaw)
        ? sanitizeInternalIdentifiers(summaryRaw, locale)
        : fallbackSummary;
    const tweaks = Array.isArray(cfg.tweakFields)
      ? (cfg.tweakFields as WorkflowInputField[])
          .map((f) => (typeof f?.key === 'string' ? f.key.trim() : ''))
          .filter((k) => Boolean(k) && !hasCjk(k))
          .slice(0, 3)
      : [];
    return {
      summaryText,
      ...(tweaks.length > 0 ? { metaChips: tweaks } : {}),
    };
  }

  if (node.type === 'ai.step') {
    const maxLoops = Number(cfg.maxLoopIterations ?? 0);
    return {
      summaryText: fallbackSummary,
      ...(maxLoops > 0 ? { metaChips: [`loop<=${maxLoops}`] } : {}),
    };
  }

  if (node.type === 'output.artifact' && Array.isArray(cfg.artifacts)) {
    const artifacts = cfg.artifacts as ArtifactSpec[];
    const count = artifacts.length;
    const kinds = Array.from(new Set(artifacts.map((a) => artifactKindShortCode(a.kind))));
    const summaryText =
      count > 0 && !node.ruleSummary
        ? tCanvas(
            locale,
            'workflow.canvas.artifactsCount',
            '{{count}} 项交付产物',
            '{{count}} deliverable(s)',
            { count },
          )
        : fallbackSummary;
    return {
      summaryText,
      ...(kinds.length > 0 ? { metaChips: kinds } : {}),
    };
  }

  return { summaryText: fallbackSummary };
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
    readOnly,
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
    onDuplicateNode,
    onDeleteNode,
  } = runtime;

  const node = data.node;
  const blockMeta = findBlockMeta(node.type, blocks);
  const runState = nodeRunStateById.get(id);
  const stepLog = latestStepByNodeId.get(id);
  const issues = issuesByNodeId.get(id) ?? [];

  const statusText = runState?.status || stepLog?.status || '';
  const statusBucket = resolveNodeStatusBucket(statusText);
  const indicatorStatus = toIndicatorStatus(statusBucket);
  const durationLabel = formatDurationMs(runState?.durationMs ?? stepLog?.durationMs);
  const hasInput = nodeHasInputPort(node.type);
  const outputPorts = getNodeOutputPorts(node, blockMeta);
  const accentColor = targetAccentColor(node.target, node.type);
  const title = localizeNodeTitle(node, locale, blockMeta, isTemplateDerived);
  const preview = deriveStructuredPreview(node, locale, isTemplateDerived, blockMeta);
  const requiresApproval = node.type === 'hitl.approve' || Boolean(node.config?.requiresApproval);
  const isDisabled = Boolean(node.policy?.disabled);

  const canRerunHere = Boolean(selectedRun && onRerunFromNode);
  const canAskAgent = Boolean(onOpenAgentRescue);
  const canDuplicate = !readOnly && Boolean(onDuplicateNode);
  const canDelete = !readOnly && Boolean(onDeleteNode);

  const showFloatingToolbar =
    Boolean(selected || statusBucket === 'failed' || statusBucket === 'waiting') &&
    (canRerunHere || canAskAgent || canDuplicate || canDelete);

  const hasFooterContent = Boolean(
    node.concurrencyKey || requiresApproval || statusBucket !== 'idle',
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
    <NodeStatusIndicator status={indicatorStatus} variant="border">
      {/* Native React Flow floating NodeToolbar above selected / attention nodes */}
      <NodeToolbar
        isVisible={showFloatingToolbar}
        position={Position.Top}
        offset={10}
        align="center"
      >
        <div
          className="nodrag nopan flex items-center gap-1 rounded-full border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/95 px-1.5 py-1 shadow-[0_6px_20px_rgba(15,23,42,0.12)] backdrop-blur-md dark:shadow-[0_8px_24px_rgba(0,0,0,0.5)]"
          data-testid={`rf-node-toolbar-${id}`}
          onPointerDown={(e) => e.stopPropagation()}
        >
          {canRerunHere && (
            <Button
              size="xs"
              variant="ghost"
              className="h-6 gap-1 rounded-full px-2 text-[10.5px]"
              aria-label={tCanvas(locale, 'workflow.canvas.rerunFromNode', '从此重跑', 'Rerun from this node')}
              title={tCanvas(locale, 'workflow.canvas.rerunFromNode', '从此重跑', 'Rerun from this node')}
              data-testid={`node-rerun-btn-${id}`}
              onClick={handleRerunClick}
            >
              <RotateCcwIcon className="h-3 w-3" />
              <span>{isZhLocale(locale) ? '重跑' : 'Rerun'}</span>
            </Button>
          )}
          {canAskAgent && (
            <Button
              size="xs"
              variant={statusBucket === 'failed' ? 'danger' : 'ghost'}
              className="h-6 gap-1 rounded-full px-2 text-[10.5px]"
              aria-label={tCanvas(locale, 'workflow.canvas.askAgentRescue', 'AI 排障', 'Ask AI to Diagnose')}
              title={tCanvas(locale, 'workflow.canvas.askAgentRescue', 'AI 排障', 'Ask AI to Diagnose')}
              data-testid={`node-ask-agent-btn-${id}`}
              onClick={handleAskAgentClick}
            >
              <BotIcon className="h-3 w-3" />
              <span>{isZhLocale(locale) ? 'AI 排障' : 'Ask AI'}</span>
            </Button>
          )}
          {canDuplicate && (
            <Button
              size="xs"
              variant="ghost"
              className="h-6 w-6 rounded-full p-0"
              aria-label={tCanvas(locale, 'workflow.canvas.copyNode', '复制节点', 'Duplicate node')}
              title={tCanvas(locale, 'workflow.canvas.copyNode', '复制节点', 'Duplicate node')}
              data-testid={`node-duplicate-btn-${id}`}
              onClick={(e) => {
                e.stopPropagation();
                onDuplicateNode?.(id);
              }}
            >
              <CopyIcon className="h-3 w-3" />
            </Button>
          )}
          {canDelete && (
            <Button
              size="xs"
              variant="ghost"
              className="h-6 w-6 rounded-full p-0 text-[var(--rh-danger)] hover:bg-[var(--rh-danger-soft)]"
              aria-label={tCanvas(locale, 'workflow.action.deleteNode', '删除节点', 'Delete node')}
              title={tCanvas(locale, 'workflow.action.deleteNode', '删除节点', 'Delete node')}
              data-testid={`node-delete-btn-${id}`}
              onClick={(e) => {
                e.stopPropagation();
                onDeleteNode?.(id);
              }}
            >
              <Trash2Icon className="h-3 w-3" />
            </Button>
          )}
        </div>
      </NodeToolbar>

      <BaseNode
        selected={Boolean(selected)}
        className={cn('w-[272px]', isDisabled && 'opacity-60')}
        data-testid={`rf-node-${id}`}
        data-node-type={node.type}
        data-node-target={node.target}
        data-node-status={statusBucket}
      >
        {/* Left Input Handle (omitted on trigger.* nodes) */}
        {hasInput && (
          <BaseHandle
            type="target"
            position={Position.Left}
            id="in"
            isConnectable={isConnectable}
            accentColor={accentColor}
            data-testid={`rf-handle-in-${id}`}
          />
        )}

        {/* Single Output Handle centered vertically on right edge */}
        {outputPorts.length === 1 && (
          <BaseHandle
            type="source"
            position={Position.Right}
            id={outputPorts[0].id}
            isConnectable={isConnectable}
            tone={outputPorts[0].tone}
            data-testid={`rf-handle-out-${id}-${outputPorts[0].id}`}
          />
        )}

        {/* React Flow UI BaseNodeHeader with 28x28 colored squircle icon badge */}
        <BaseNodeHeader>
          <div className="flex min-w-0 flex-1 items-center gap-2.5">
            <span
              className="flex h-7 w-7 shrink-0 items-center justify-center rounded-[9px] border"
              style={{
                color: accentColor,
                background: `color-mix(in srgb, ${accentColor} 13%, transparent)`,
                borderColor: `color-mix(in srgb, ${accentColor} 28%, transparent)`,
              }}
            >
              <NodeTypeIcon nodeType={node.type} target={node.target} />
            </span>

            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <BaseNodeHeaderTitle title={title}>{title}</BaseNodeHeaderTitle>
              <div className="flex items-center gap-1 text-[10px] leading-none text-[var(--rh-text-muted)]">
                {blockMeta?.code && (
                  <span className="mono font-semibold tracking-wide uppercase">
                    {stripCjkInMono(blockMeta.code)}
                  </span>
                )}
                {blockMeta?.code && <span aria-hidden="true">·</span>}
                <span className="truncate font-medium">
                  {targetDisplayLabel(locale, node.target)}
                </span>
              </div>
            </div>
          </div>

          {issues.length > 0 && (
            <span
              className="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]"
              title={issues.map((item) => item.message).join('\n')}
              data-testid={`rf-node-issue-${id}`}
            >
              <AlertTriangleIcon className="h-3.5 w-3.5" />
            </span>
          )}
        </BaseNodeHeader>

        {/* Structured Content Body */}
        <BaseNodeContent>
          {preview.codeChip && (
            <div className="flex items-center gap-1.5 rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1">
              {preview.codeChip.prefix && (
                <span
                  className="mono shrink-0 rounded-[4px] px-1 py-0.5 text-[9.5px] font-semibold uppercase"
                  style={{
                    color: accentColor,
                    background: `color-mix(in srgb, ${accentColor} 12%, transparent)`,
                  }}
                >
                  {stripCjkInMono(preview.codeChip.prefix)}
                </span>
              )}
              <span
                className="mono truncate text-[10.5px] text-[var(--rh-text-primary)]"
                title={preview.codeChip.value}
              >
                {stripCjkInMono(preview.codeChip.value)}
              </span>
            </div>
          )}

          {preview.summaryText &&
            (!preview.codeChip ||
              preview.summaryText.trim() !== preview.codeChip.value.trim()) && (
              <p className="m-0 line-clamp-2 text-[11.5px] leading-[1.42] text-[var(--rh-text-secondary)]">
                {preview.summaryText}
              </p>
            )}

          {preview.metaChips && preview.metaChips.length > 0 && (
            <div className="flex flex-wrap items-center gap-1">
              {preview.metaChips.map((chip) => (
                <span
                  key={chip}
                  className="mono max-w-[140px] truncate rounded-[6px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--rh-text-muted)]"
                  title={chip}
                >
                  {stripCjkInMono(chip)}
                </span>
              ))}
            </div>
          )}
        </BaseNodeContent>

        {/* Multi-Port LabeledHandle Section */}
        {outputPorts.length > 1 && (
          <div className="flex flex-col gap-0.5 border-t border-[var(--rh-border-subtle)] py-1.5">
            {outputPorts.map((port) => (
              <LabeledHandle
                key={port.id}
                type="source"
                position={Position.Right}
                id={port.id}
                title={resolvePortDisplayText(locale, port.id, port.label)}
                tone={port.tone}
                isConnectable={isConnectable}
                handleTestId={`rf-handle-out-${id}-${port.id}`}
                data-testid={`rf-labeled-handle-${id}-${port.id}`}
              />
            ))}
          </div>
        )}

        {/* Footer Metadata & Execution Status Strip */}
        {hasFooterContent && (
          <BaseNodeFooter>
            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
              {node.concurrencyKey && (
                <span
                  className="inline-flex max-w-[152px] items-center gap-1 rounded-full border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2 py-0.5 text-[10px] text-[var(--rh-text-secondary)]"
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
                  className="inline-flex items-center gap-1 rounded-full border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] px-2 py-0.5 text-[10px] font-medium text-[var(--rh-warning)]"
                  data-testid={`rf-node-approval-pill-${id}`}
                >
                  <ShieldCheckIcon className="h-2.5 w-2.5 shrink-0" />
                  <span>{tCanvas(locale, 'core.settings.hitl.badge', '需确认', 'Approval')}</span>
                </span>
              )}
            </div>

            {statusBucket !== 'idle' && (
              <span
                className="ml-auto inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-medium"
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
                {statusBucket === 'succeeded' && <CheckCircle2Icon className="h-3 w-3" />}
                {statusBucket === 'failed' && <XCircleIcon className="h-3 w-3" />}
                {statusBucket === 'waiting' && <ClockIcon className="h-3 w-3" />}
                {statusBucket === 'running' && (
                  <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-current" />
                )}
                <span>{localizeRunStatus(locale, statusText)}</span>
                {durationLabel && (
                  <span className="mono text-[9.5px] opacity-85">{durationLabel}</span>
                )}
              </span>
            )}
          </BaseNodeFooter>
        )}
      </BaseNode>
    </NodeStatusIndicator>
  );
});
