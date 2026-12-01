import {
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  BotIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ChevronsDownUpIcon,
  ChevronsUpDownIcon,
  CopyIcon,
  FolderOutputIcon,
  GitBranchIcon,
  LayersIcon,
  Loader2,
  PlusIcon,
  Repeat2Icon,
  Settings2Icon,
  SparklesIcon,
  Trash2Icon,
} from 'lucide-react';
import * as React from 'react';
import { useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Tabs,
  TabsList,
  TabsTab,
  cn,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk, translate } from '@/lib/i18n';
import type { ConnectorConfig } from '@/lib/settings-schema';
import type {
  BatchStrategy,
  BlockMeta,
  BranchCase,
  CustomNodeDef,
  LocalScriptMeta,
  NodeRunState,
  OfficialTemplateMeta,
  ResolveApprovalRequest,
  RunDetail,
  StepLogStreamChunk,
  TestStepResult,
  ValidationIssue,
  WorkflowAgentHandoffPayload,
  WorkflowApprovalRequest,
  WorkflowDefinition,
  WorkflowNode,
} from '@/lib/workflow-types';
import { InlineStepPicker } from './InlineStepPicker';
import {
  MAX_RUNBOOK_NESTING_DEPTH,
  definitionToRunbook,
  type RunbookBatchItem,
  type RunbookBranchItem,
  type RunbookInsertLocation,
  type RunbookItem,
  type RunbookRetryLoopItem,
} from './runbookAdapter';
import {
  formatWorkflowText,
  isZhLocale,
  localizeNodeTitle,
  localizeTemplateMeta,
} from './workflowLocalization';
import { WorkflowStepCard } from './WorkflowStepCard';

export interface RunbookFlowViewProps {
  locale: string;
  workflow: WorkflowDefinition;
  blocks: BlockMeta[];
  customNodes: CustomNodeDef[];
  allWorkflows: WorkflowDefinition[];
  templates: OfficialTemplateMeta[];
  hosts: HostRecord[];
  connectors: ConnectorConfig[];
  providers: Array<{ id: string; models: string[] }>;
  readOnly?: boolean;
  selectedNodeId: string;
  expandedNodeIds: Set<string>;
  selectedRun?: RunDetail | null;
  stepTestResults: Record<string, TestStepResult>;
  testingNodeId: string | null;
  liveStepLogs: Record<string, StepLogStreamChunk[]>;
  validationIssues: ValidationIssue[];
  resolvingApproval?: boolean;
  cloningTemplateId?: string | null;
  onToggleExpand: (nodeId: string) => void;
  onExpandAll: () => void;
  onCollapseAll: () => void;
  onFocusNode: (nodeId: string) => void;
  onInsertNode: (node: WorkflowNode, location: RunbookInsertLocation) => void;
  onInsertRetryLoop: (location: RunbookInsertLocation) => void;
  onUpdateNode: (nodeId: string, patch: Partial<WorkflowNode>) => void;
  onDeleteNode: (nodeId: string) => void;
  onDuplicateNode: (node: WorkflowNode) => void;
  onReorderStep: (nodeId: string, direction: 'up' | 'down') => void;
  onMoveStepToIndex: (nodeId: string, targetIndex: number) => void;
  onExtractSubflow: (targetNodeId: string) => Promise<void> | void;
  onTestStep: (
    node: WorkflowNode,
    opts?: {
      targetHostId?: string;
      confirmed?: boolean;
      approvalId?: string;
      tweakValues?: Record<string, unknown>;
    },
  ) => Promise<void> | void;
  onClearTestResult: (nodeId: string) => void;
  onRejectStepApproval: (approvalId: string) => Promise<void> | void;
  onResolveRunApproval: (req: ResolveApprovalRequest) => Promise<void> | void;
  onSaveAsFavorite: (def: CustomNodeDef) => Promise<void> | void;
  onDeleteFavorite: (customNodeId: string) => Promise<void> | void;
  onResetOfficialDefault: (node: WorkflowNode) => Promise<void> | void;
  onInspectLocalPath: (path: string, isDir: boolean) => Promise<LocalScriptMeta>;
  onPickLocalPath: (mode: 'file' | 'dir') => Promise<string>;
  onDropLocalPath: (localPath: string, location: RunbookInsertLocation) => Promise<void> | void;
  onRerunFromNode?: (nodeId: string) => void;
  onAskAgentRescue: (payload: WorkflowAgentHandoffPayload) => void;
  onAskAgentGenerate: (prompt: string) => void;
  onCloneTemplate: (tpl: OfficialTemplateMeta) => Promise<void> | void;
}

function getPendingApprovalForNode(
  run: RunDetail | null | undefined,
  nodeId: string,
): WorkflowApprovalRequest | null {
  if (!run?.pendingApproval) return null;
  if (run.pendingApproval.nodeId === nodeId && run.pendingApproval.status === 'pending') {
    return run.pendingApproval;
  }
  return null;
}

function getStepStatusDotClass(
  testRes: TestStepResult | undefined,
  runState: NodeRunState | undefined,
): string {
  const status = testRes?.status || runState?.status || '';
  if (status === 'completed' || status === 'passed' || status === 'succeeded') {
    return 'bg-[var(--rh-success)]';
  }
  if (status === 'failed' || status === 'error') {
    return 'bg-[var(--rh-danger)]';
  }
  if (status === 'waiting_approval' || status === 'waiting_hitl' || status === 'waiting_gate') {
    return 'bg-[var(--rh-warning)]';
  }
  if (status === 'running') {
    return 'bg-[var(--rh-primary)] animate-pulse';
  }
  return 'bg-[var(--rh-border-strong)]';
}

function renderAsciiMonoOrSpan(value: string, className = ''): React.ReactElement {
  if (!hasCjk(value)) {
    return (
      <code
        className={cn(
          'mono rounded bg-[var(--rh-bg-muted)] px-1.5 py-0.5 text-[11px] text-[var(--rh-text-secondary)]',
          className,
        )}
      >
        {value}
      </code>
    );
  }
  return (
    <span
      className={cn(
        'rounded bg-[var(--rh-bg-muted)] px-1.5 py-0.5 text-[11px] text-[var(--rh-text-secondary)]',
        className,
      )}
    >
      {value}
    </span>
  );
}

export function RunbookFlowView({
  locale,
  workflow,
  blocks,
  customNodes,
  allWorkflows,
  templates,
  hosts,
  connectors,
  providers,
  readOnly = false,
  selectedNodeId,
  expandedNodeIds,
  selectedRun,
  stepTestResults,
  testingNodeId,
  liveStepLogs,
  validationIssues,
  resolvingApproval = false,
  cloningTemplateId = null,
  onToggleExpand,
  onExpandAll,
  onCollapseAll,
  onFocusNode,
  onInsertNode,
  onInsertRetryLoop,
  onUpdateNode,
  onDeleteNode,
  onDuplicateNode,
  onReorderStep,
  onMoveStepToIndex,
  onExtractSubflow,
  onTestStep,
  onClearTestResult,
  onRejectStepApproval,
  onResolveRunApproval,
  onSaveAsFavorite,
  onDeleteFavorite,
  onResetOfficialDefault,
  onInspectLocalPath,
  onPickLocalPath,
  onDropLocalPath,
  onRerunFromNode,
  onAskAgentRescue,
  onAskAgentGenerate,
  onCloneTemplate,
}: RunbookFlowViewProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) =>
    vars ? formatWorkflowText(translate(locale, k, vars), vars) : translate(locale, k);
  const isZh = isZhLocale(locale);

  const [collapsedSections, setCollapsedSections] = useState<Set<string>>(() => new Set());
  const [branchActivePorts, setBranchActivePorts] = useState<Record<string, string>>({});
  const [draggedNodeId, setDraggedNodeId] = useState<string | null>(null);
  const [dropTargetKey, setDropTargetKey] = useState<string | null>(null);
  const [aiIntentDraft, setAiIntentDraft] = useState('');
  const [triggersExpanded, setTriggersExpanded] = useState(false);

  const stepNodeRefs = useRef<Map<string, HTMLDivElement>>(new Map());

  const tree = useMemo(
    () => definitionToRunbook(workflow, { includeTriggers: false, locale }),
    [workflow, locale],
  );

  const existingNodeIds = useMemo(
    () => workflow.nodes.map((n) => n.id),
    [workflow.nodes],
  );

  const stepOrderIndex = useMemo(() => {
    const map = new Map<string, number>();
    let idx = 0;
    for (const nid of tree.flatNodeOrder) {
      const node = workflow.nodes.find((n) => n.id === nid);
      if (!node || node.type === 'trigger.form' || node.type === 'trigger.cron') continue;
      map.set(nid, idx);
      idx += 1;
    }
    return map;
  }, [tree.flatNodeOrder, workflow.nodes]);

  const totalActionSteps = stepOrderIndex.size;

  const issuesByNodeId = useMemo(() => {
    const map = new Map<string, ValidationIssue[]>();
    for (const iss of validationIssues) {
      if (!iss.nodeId) continue;
      const list = map.get(iss.nodeId) ?? [];
      list.push(iss);
      map.set(iss.nodeId, list);
    }
    return map;
  }, [validationIssues]);

  const scrollToNode = (nodeId: string) => {
    onFocusNode(nodeId);
    const el = stepNodeRefs.current.get(nodeId);
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
  };

  const toggleSectionCollapse = (sectionId: string) => {
    setCollapsedSections((prev) => {
      const next = new Set(prev);
      if (next.has(sectionId)) next.delete(sectionId);
      else next.add(sectionId);
      return next;
    });
  };

  const getLiveLogsForNode = (nodeId: string): StepLogStreamChunk[] => {
    const testRunId = stepTestResults[nodeId]?.runId;
    if (testRunId && liveStepLogs[testRunId]?.length) {
      return liveStepLogs[testRunId].filter((c) => !c.nodeId || c.nodeId === nodeId);
    }
    if (selectedRun?.id && liveStepLogs[selectedRun.id]?.length) {
      return liveStepLogs[selectedRun.id].filter((c) => c.nodeId === nodeId);
    }
    return [];
  };

  const renderStepCard = (
    node: WorkflowNode,
    listIdx: number,
    listLen: number,
    opts?: {
      dragSequenceKey?: string;
      dragIndex?: number;
      showReorder?: boolean;
    },
  ): React.ReactElement => {
    const seqIdx = stepOrderIndex.get(node.id) ?? listIdx;
    const isExpanded = expandedNodeIds.has(node.id);
    const runState = selectedRun?.nodeStates?.[node.id] ?? null;
    const pendingApproval = getPendingApprovalForNode(selectedRun, node.id);
    const testResult = stepTestResults[node.id] ?? null;
    const canMoveUp = !readOnly && (opts?.showReorder ?? true) && listIdx > 0;
    const canMoveDown = !readOnly && (opts?.showReorder ?? true) && listIdx < listLen - 1;
    const dropKey = opts?.dragSequenceKey ? `${opts.dragSequenceKey}:${node.id}` : node.id;

    return (
      <div
        key={node.id}
        ref={(el) => {
          if (el) stepNodeRefs.current.set(node.id, el);
          else stepNodeRefs.current.delete(node.id);
        }}
        onDragOver={(e) => {
          if (readOnly || !draggedNodeId || draggedNodeId === node.id) return;
          e.preventDefault();
          e.dataTransfer.dropEffect = 'move';
          setDropTargetKey(dropKey);
        }}
        onDragLeave={() => {
          if (dropTargetKey === dropKey) setDropTargetKey(null);
        }}
        onDrop={(e) => {
          if (readOnly || !draggedNodeId || draggedNodeId === node.id) return;
          e.preventDefault();
          const sourceId = draggedNodeId;
          setDraggedNodeId(null);
          setDropTargetKey(null);
          onMoveStepToIndex(sourceId, opts?.dragIndex ?? listIdx);
        }}
        className={cn(
          'rounded-[var(--rh-radius-md)] transition-all',
          dropTargetKey === dropKey && 'ring-2 ring-[var(--rh-primary)] ring-offset-2 ring-offset-[var(--rh-bg-canvas)]',
        )}
      >
        <WorkflowStepCard
          locale={locale}
          workflow={workflow}
          node={node}
          index={seqIdx}
          totalCount={Math.max(totalActionSteps, 1)}
          isExpanded={isExpanded}
          isSelected={selectedNodeId === node.id}
          readOnly={readOnly}
          canMoveUp={canMoveUp}
          canMoveDown={canMoveDown}
          blocks={blocks}
          hosts={hosts}
          connectors={connectors}
          customNodes={customNodes}
          allWorkflows={allWorkflows}
          providers={providers}
          stepTestResults={stepTestResults}
          latestRun={selectedRun}
          testResult={testResult}
          testRunning={testingNodeId === node.id}
          liveLogChunks={getLiveLogsForNode(node.id)}
          nodeRunState={runState}
          pendingApproval={pendingApproval}
          resolvingApproval={resolvingApproval}
          validationIssues={issuesByNodeId.get(node.id)}
          onToggleExpand={() => onToggleExpand(node.id)}
          onUpdateNode={(patch) => onUpdateNode(node.id, patch)}
          onDeleteNode={() => onDeleteNode(node.id)}
          onDuplicateNode={() => onDuplicateNode(node)}
          onMoveUp={canMoveUp ? () => onReorderStep(node.id, 'up') : undefined}
          onMoveDown={canMoveDown ? () => onReorderStep(node.id, 'down') : undefined}
          onTestStep={onTestStep}
          onClearTestResult={onClearTestResult}
          onRejectStepApproval={onRejectStepApproval}
          onResolveRunApproval={onResolveRunApproval}
          onSaveAsFavorite={onSaveAsFavorite}
          onResetOfficialDefault={onResetOfficialDefault}
          onInspectLocalPath={onInspectLocalPath}
          onPickLocalPath={onPickLocalPath}
          onRerunFromNode={onRerunFromNode}
          onAskAgentRescue={onAskAgentRescue}
          dragHandleProps={
            readOnly
              ? undefined
              : {
                  draggable: true,
                  onDragStart: (e) => {
                    setDraggedNodeId(node.id);
                    e.dataTransfer.effectAllowed = 'move';
                    e.dataTransfer.setData('text/plain', node.id);
                  },
                  onDragEnd: () => {
                    setDraggedNodeId(null);
                    setDropTargetKey(null);
                  },
                }
          }
        />
      </div>
    );
  };

  const renderInsertSlot = (
    location: RunbookInsertLocation,
    opts: {
      testId: string;
      nestingDepth: number;
      compact?: boolean;
      triggerLabel?: string;
      parentId?: string;
      section?: string;
    },
  ): React.ReactElement | null => {
    if (readOnly) return null;
    const insertContext = location.kind;
    return (
      <div className={cn('flex items-center justify-center', opts.compact ? 'py-1' : 'py-1.5')}>
        <InlineStepPicker
          locale={locale}
          blocks={blocks}
          customNodes={customNodes}
          allWorkflows={allWorkflows}
          currentWorkflowId={workflow.id}
          existingNodeIds={existingNodeIds}
          section={opts.section}
          parentId={opts.parentId}
          triggerLabel={opts.triggerLabel}
          triggerTestId={opts.testId}
          compact={opts.compact}
          insertContext={insertContext}
          nestingDepth={opts.nestingDepth}
          onInsertNode={(node) => onInsertNode(node, location)}
          onInsertRetryLoop={() => onInsertRetryLoop(location)}
          onDeleteFavorite={onDeleteFavorite}
          onDropLocalPath={(p) => onDropLocalPath(p, location)}
          onPickLocalPath={onPickLocalPath}
        />
      </div>
    );
  };

  const renderNestingLimitBanner = (containerNodeId: string): React.ReactElement => (
    <div
      className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-warning)]/40 bg-[var(--rh-warning-soft)]/50 px-2.5 py-1.5 text-[11px] text-[var(--rh-text-secondary)]"
      data-testid={`runbook-nesting-limit-${containerNodeId}`}
    >
      <div className="flex min-w-0 items-center gap-1.5">
        <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
        <span>{t('workflow.runbook.nestingLimitHint')}</span>
      </div>
      {!readOnly && (
        <Button
          type="button"
          size="xs"
          variant="outline"
          data-testid={`runbook-extract-limit-${containerNodeId}`}
          onClick={() => void onExtractSubflow(containerNodeId)}
          className="h-6 gap-1 text-[11px]"
        >
          <FolderOutputIcon className="h-3 w-3" />
          <span>{t('workflow.runbook.extractSubflowBtn')}</span>
        </Button>
      )}
    </div>
  );

  const renderBranchContainer = (
    item: RunbookBranchItem,
    listIdx: number,
    listLen: number,
  ): React.ReactElement => {
    const isEditingBranch = expandedNodeIds.has(item.nodeId);
    const useTabs = item.columns.length > 3;
    const activePort =
      branchActivePorts[item.nodeId] &&
      item.columns.some((c) => c.port === branchActivePorts[item.nodeId])
        ? branchActivePorts[item.nodeId]
        : (item.columns[0]?.port ?? 'default');
    const childDepth = item.depth + 1;
    const atNestingLimit = childDepth >= MAX_RUNBOOK_NESTING_DEPTH;

    const handleAddBranchCase = () => {
      const existingCases = Array.isArray(item.node.config?.cases)
        ? ([...(item.node.config.cases as BranchCase[])] as BranchCase[])
        : [];
      const nextNum = existingCases.length + 1;
      const newPort = `case_${nextNum}`;
      existingCases.push({
        port: newPort,
        label: isZh ? `分支 ${nextNum}` : `Branch ${nextNum}`,
        expr: 'true',
      });
      onUpdateNode(item.nodeId, {
        config: {
          ...(item.node.config ?? {}),
          cases: existingCases,
        },
      });
    };

    const renderBranchColumnBody = (col: RunbookBranchItem['columns'][number]) => (
      <div
        key={col.port}
        className="flex min-w-0 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-canvas)]/70 p-2.5"
        data-testid={`runbook-branch-col-${item.nodeId}-${col.port}`}
      >
        <div className="flex flex-wrap items-center justify-between gap-1.5 border-b border-[var(--rh-border-subtle)] pb-1.5">
          <div className="flex min-w-0 items-center gap-1.5">
            <Badge variant={col.isDefault ? 'neutral' : 'primary'} className="shrink-0">
              {col.isDefault ? t('workflow.runbook.branchDefaultLabel') : col.label}
            </Badge>
            {col.expr && renderAsciiMonoOrSpan(col.expr, 'truncate max-w-[180px]')}
          </div>
          <span className="text-[10.5px] text-[var(--rh-text-muted)]">
            {t('workflow.runbook.stepCount', { count: col.items.length })}
          </span>
        </div>

        {col.items.length === 0 ? (
          <div className="py-3 text-center text-[11px] text-[var(--rh-text-muted)]">
            {t('workflow.runbook.branchEmpty')}
          </div>
        ) : (
          <div className="flex flex-col gap-1.5">
            {col.items.map((child, cIdx) =>
              renderItem(child, cIdx, col.items.length, {
                sequenceKey: `branch:${item.nodeId}:${col.port}`,
              }),
            )}
          </div>
        )}

        {renderInsertSlot(
          { kind: 'branch', branchNodeId: item.nodeId, port: col.port },
          {
            testId: `runbook-insert-branch-${item.nodeId}-${col.port}`,
            nestingDepth: childDepth,
            compact: true,
          },
        )}
      </div>
    );

    return (
      <div
        key={item.nodeId}
        ref={(el) => {
          if (el) stepNodeRefs.current.set(item.nodeId, el);
          else stepNodeRefs.current.delete(item.nodeId);
        }}
        data-testid={`runbook-branch-${item.nodeId}`}
        className="flex flex-col gap-2.5 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-3 shadow-[var(--rh-shadow-sm)]"
      >
        {/* Branch Header */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2">
            <span className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-[var(--rh-radius-sm)] bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]">
              <GitBranchIcon className="h-3.5 w-3.5" />
            </span>
            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
              <span className="truncate text-[13px] font-semibold text-[var(--rh-text-primary)]">
                {localizeNodeTitle(item.node, locale)}
              </span>
              <Badge variant="primary">{t('workflow.runbook.branchTitle')}</Badge>
              <Badge variant="neutral">
                <span className="mono">{item.columns.length}</span>
              </Badge>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1">
            {!readOnly && (
              <>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid={`runbook-branch-add-case-${item.nodeId}`}
                  onClick={handleAddBranchCase}
                  className="h-6 gap-1 text-[11px]"
                >
                  <PlusIcon className="h-3 w-3" />
                  <span>{t('workflow.runbook.addBranchCase')}</span>
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid={`runbook-extract-subflow-${item.nodeId}`}
                  onClick={() => void onExtractSubflow(item.nodeId)}
                  className="h-6 gap-1 text-[11px]"
                >
                  <FolderOutputIcon className="h-3 w-3" />
                  <span>{t('workflow.runbook.extractSubflowBtn')}</span>
                </Button>
              </>
            )}
            <Button
              type="button"
              size="xs"
              variant={isEditingBranch ? 'primary' : 'outline'}
              aria-expanded={isEditingBranch}
              data-testid={`runbook-branch-config-${item.nodeId}`}
              onClick={() => onToggleExpand(item.nodeId)}
              className="h-6 gap-1 text-[11px]"
            >
              <Settings2Icon className="h-3 w-3" />
              <span>{isEditingBranch ? t('workflow.step.collapseBtn') : t('workflow.step.expandBtn')}</span>
            </Button>
            {!readOnly && listIdx > 0 && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.moveUp')}
                data-testid={`runbook-branch-up-${item.nodeId}`}
                onClick={() => onReorderStep(item.nodeId, 'up')}
                className="h-6 w-6"
              >
                <ArrowUpIcon className="h-3 w-3" />
              </Button>
            )}
            {!readOnly && listIdx < listLen - 1 && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.moveDown')}
                data-testid={`runbook-branch-down-${item.nodeId}`}
                onClick={() => onReorderStep(item.nodeId, 'down')}
                className="h-6 w-6"
              >
                <ArrowDownIcon className="h-3 w-3" />
              </Button>
            )}
            {!readOnly && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.delete')}
                data-testid={`runbook-branch-delete-${item.nodeId}`}
                onClick={() => onDeleteNode(item.nodeId)}
                className="h-6 w-6 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
              >
                <Trash2Icon className="h-3 w-3" />
              </Button>
            )}
          </div>
        </div>

        {/* Inline Branch Rules Editor when expanded */}
        {isEditingBranch && (
          <div className="pt-1">
            {renderStepCard(item.node, listIdx, listLen, { showReorder: false })}
          </div>
        )}

        {atNestingLimit && renderNestingLimitBanner(item.nodeId)}

        {/* 2-3 columns side-by-side grid, >3 columns auto-switch to Tabs */}
        {useTabs ? (
          <div className="flex flex-col gap-2" data-testid={`runbook-branch-tabs-${item.nodeId}`}>
            <Tabs
              value={activePort}
              onValueChange={(val) =>
                setBranchActivePorts((prev) => ({ ...prev, [item.nodeId]: String(val) }))
              }
            >
              <TabsList className="flex flex-wrap">
                {item.columns.map((col) => (
                  <TabsTab
                    key={col.port}
                    value={col.port}
                    data-testid={`runbook-branch-tab-${item.nodeId}-${col.port}`}
                  >
                    {col.isDefault ? t('workflow.runbook.branchDefaultLabel') : col.label}
                  </TabsTab>
                ))}
              </TabsList>
            </Tabs>
            {item.columns
              .filter((col) => col.port === activePort)
              .map((col) => renderBranchColumnBody(col))}
          </div>
        ) : (
          <div
            data-testid={`runbook-branch-grid-${item.nodeId}`}
            className={cn(
              'grid gap-2.5',
              item.columns.length >= 3 ? 'grid-cols-1 md:grid-cols-3' : 'grid-cols-1 md:grid-cols-2',
            )}
          >
            {item.columns.map((col) => renderBranchColumnBody(col))}
          </div>
        )}
      </div>
    );
  };

  const renderBatchContainer = (
    item: RunbookBatchItem,
    listIdx: number,
    listLen: number,
  ): React.ReactElement => {
    const isEditingBatch = expandedNodeIds.has(item.nodeId);
    const strategy = (String(item.node.config?.strategy || 'canary') as BatchStrategy) || 'canary';
    const itemsExpr = String(item.node.config?.itemsExpr || '{{inputs.hostIds}}');
    const maxConcurrency = Number(item.node.config?.maxConcurrency ?? 3);
    const childDepth = item.depth + 1;
    const atNestingLimit = childDepth >= MAX_RUNBOOK_NESTING_DEPTH;

    return (
      <div
        key={item.nodeId}
        ref={(el) => {
          if (el) stepNodeRefs.current.set(item.nodeId, el);
          else stepNodeRefs.current.delete(item.nodeId);
        }}
        data-testid={`runbook-batch-${item.nodeId}`}
        className="flex flex-col gap-2.5 rounded-[var(--rh-radius-lg)] border border-[var(--rh-primary)]/35 border-l-[3px] border-l-[var(--rh-primary)] bg-[var(--rh-bg-surface)] p-3 shadow-[var(--rh-shadow-sm)]"
      >
        {/* Batch Header with Inline Strategy Selector */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-[var(--rh-radius-sm)] bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]">
              <LayersIcon className="h-3.5 w-3.5" />
            </span>
            <span className="truncate text-[13px] font-semibold text-[var(--rh-text-primary)]">
              {localizeNodeTitle(item.node, locale)}
            </span>
            <Badge variant="primary">{t('workflow.runbook.batchTitle')}</Badge>
            {renderAsciiMonoOrSpan(itemsExpr, 'max-w-[180px] truncate')}
            <Badge variant="neutral" className="gap-1">
              <span>{t('workflow.runbook.batchConcurrencyLabel')}</span>
              <span className="mono">{maxConcurrency}</span>
            </Badge>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {!readOnly && (
              <div className="flex items-center gap-1">
                <span className="text-[11px] text-[var(--rh-text-muted)]">
                  {t('workflow.runbook.batchStrategyLabel')}
                </span>
                <Select
                  value={strategy}
                  onValueChange={(val) => {
                    if (!val) return;
                    onUpdateNode(item.nodeId, {
                      config: {
                        ...(item.node.config ?? {}),
                        strategy: val as BatchStrategy,
                      },
                    });
                  }}
                >
                  <SelectTrigger
                    aria-label={t('workflow.runbook.batchStrategyLabel')}
                    data-testid={`runbook-batch-strategy-${item.nodeId}`}
                    className="h-6 min-w-[104px] px-2 text-[11px]"
                  >
                    <SelectValue>
                      {strategy === 'serial'
                        ? t('workflow.option.mode.serial')
                        : strategy === 'parallel'
                          ? t('workflow.option.mode.parallel')
                          : t('workflow.option.mode.canary')}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="canary">{t('workflow.option.mode.canary')}</SelectItem>
                    <SelectItem value="serial">{t('workflow.option.mode.serial')}</SelectItem>
                    <SelectItem value="parallel">{t('workflow.option.mode.parallel')}</SelectItem>
                  </SelectPopup>
                </Select>
              </div>
            )}

            {!readOnly && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                data-testid={`runbook-extract-subflow-${item.nodeId}`}
                onClick={() => void onExtractSubflow(item.nodeId)}
                className="h-6 gap-1 text-[11px]"
              >
                <FolderOutputIcon className="h-3 w-3" />
                <span>{t('workflow.runbook.extractSubflowBtn')}</span>
              </Button>
            )}
            <Button
              type="button"
              size="xs"
              variant={isEditingBatch ? 'primary' : 'outline'}
              aria-expanded={isEditingBatch}
              data-testid={`runbook-batch-config-${item.nodeId}`}
              onClick={() => onToggleExpand(item.nodeId)}
              className="h-6 gap-1 text-[11px]"
            >
              <Settings2Icon className="h-3 w-3" />
              <span>{isEditingBatch ? t('workflow.step.collapseBtn') : t('workflow.step.expandBtn')}</span>
            </Button>
            {!readOnly && listIdx > 0 && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.moveUp')}
                data-testid={`runbook-batch-up-${item.nodeId}`}
                onClick={() => onReorderStep(item.nodeId, 'up')}
                className="h-6 w-6"
              >
                <ArrowUpIcon className="h-3 w-3" />
              </Button>
            )}
            {!readOnly && listIdx < listLen - 1 && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.moveDown')}
                data-testid={`runbook-batch-down-${item.nodeId}`}
                onClick={() => onReorderStep(item.nodeId, 'down')}
                className="h-6 w-6"
              >
                <ArrowDownIcon className="h-3 w-3" />
              </Button>
            )}
            {!readOnly && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.delete')}
                data-testid={`runbook-batch-delete-${item.nodeId}`}
                onClick={() => onDeleteNode(item.nodeId)}
                className="h-6 w-6 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
              >
                <Trash2Icon className="h-3 w-3" />
              </Button>
            )}
          </div>
        </div>

        {isEditingBatch && (
          <div className="pt-1">
            {renderStepCard(item.node, listIdx, listLen, { showReorder: false })}
          </div>
        )}

        {atNestingLimit && renderNestingLimitBanner(item.nodeId)}

        {/* Batch Child Steps */}
        <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] bg-[var(--rh-bg-canvas)]/70 p-2.5">
          {item.items.length === 0 ? (
            <div className="py-3 text-center text-[11px] text-[var(--rh-text-muted)]">
              {t('workflow.runbook.batchEmpty')}
            </div>
          ) : (
            item.items.map((child, cIdx) =>
              renderItem(child, cIdx, item.items.length, {
                sequenceKey: `batch:${item.nodeId}`,
              }),
            )
          )}
          {renderInsertSlot(
            { kind: 'batch', batchNodeId: item.nodeId },
            {
              testId: `runbook-insert-batch-${item.nodeId}`,
              nestingDepth: childDepth,
              compact: true,
              parentId: item.nodeId,
            },
          )}
        </div>
      </div>
    );
  };

  const renderRetryLoopContainer = (
    item: RunbookRetryLoopItem,
    listIdx: number,
    listLen: number,
  ): React.ReactElement => {
    const childDepth = item.depth + 1;
    const atNestingLimit = childDepth >= MAX_RUNBOOK_NESTING_DEPTH;

    return (
      <div
        key={item.id}
        ref={(el) => {
          if (el) stepNodeRefs.current.set(item.entryNodeId, el);
          else stepNodeRefs.current.delete(item.entryNodeId);
        }}
        data-testid={`runbook-retry-loop-${item.entryNodeId}`}
        className="flex flex-col gap-2.5 rounded-[var(--rh-radius-lg)] border border-[var(--rh-agent-border)] border-l-[3px] border-l-[var(--rh-agent-text)] bg-[var(--rh-bg-surface)] p-3 shadow-[var(--rh-shadow-sm)]"
      >
        {/* Loop Header */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-[var(--rh-radius-sm)] bg-[var(--rh-agent-bg)] text-[var(--rh-agent-text)]">
              <Repeat2Icon className="h-3.5 w-3.5" />
            </span>
            <span className="text-[13px] font-semibold text-[var(--rh-text-primary)]">
              {t('workflow.runbook.retryLoopTitle')}
            </span>
            <Badge variant="agent">
              {t('workflow.runbook.retryLoopMaxIter', { count: item.maxIterations })}
            </Badge>
            <span className="text-[11px] text-[var(--rh-text-muted)]">
              {t('workflow.runbook.retryLoopCondition')}:
            </span>
            {renderAsciiMonoOrSpan(item.passExpr, 'max-w-[260px] truncate')}
          </div>

          <div className="flex items-center gap-1">
            {!readOnly && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                data-testid={`runbook-extract-subflow-${item.entryNodeId}`}
                onClick={() => void onExtractSubflow(item.entryNodeId)}
                className="h-6 gap-1 text-[11px]"
              >
                <FolderOutputIcon className="h-3 w-3" />
                <span>{t('workflow.runbook.extractSubflowBtn')}</span>
              </Button>
            )}
            {!readOnly && listIdx > 0 && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.moveUp')}
                data-testid={`runbook-loop-up-${item.entryNodeId}`}
                onClick={() => onReorderStep(item.entryNodeId, 'up')}
                className="h-6 w-6"
              >
                <ArrowUpIcon className="h-3 w-3" />
              </Button>
            )}
            {!readOnly && listIdx < listLen - 1 && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.moveDown')}
                data-testid={`runbook-loop-down-${item.entryNodeId}`}
                onClick={() => onReorderStep(item.entryNodeId, 'down')}
                className="h-6 w-6"
              >
                <ArrowDownIcon className="h-3 w-3" />
              </Button>
            )}
            {!readOnly && (
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t('workflow.step.delete')}
                data-testid={`runbook-loop-delete-${item.entryNodeId}`}
                onClick={() => onDeleteNode(item.id)}
                className="h-6 w-6 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
              >
                <Trash2Icon className="h-3 w-3" />
              </Button>
            )}
          </div>
        </div>

        {atNestingLimit && renderNestingLimitBanner(item.entryNodeId)}

        {/* Loop Execution Body */}
        <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] bg-[var(--rh-bg-canvas)]/70 p-2.5">
          {item.bodyItems.map((child, cIdx) =>
            renderItem(child, cIdx, item.bodyItems.length, {
              sequenceKey: `loop:${item.entryNodeId}`,
            }),
          )}
          {renderInsertSlot(
            { kind: 'loop', entryNodeId: item.entryNodeId, branchNodeId: item.branchNodeId },
            {
              testId: `runbook-insert-loop-${item.entryNodeId}`,
              nestingDepth: childDepth,
              compact: true,
            },
          )}
        </div>

        {/* Loop Exit Gate & AI Retry Tuner Footer */}
        <div className="flex flex-col gap-1.5 border-t border-dashed border-[var(--rh-agent-border)] pt-2">
          <div className="flex items-center gap-1.5 px-1 text-[11px] font-medium text-[var(--rh-agent-text)]">
            <BotIcon className="h-3.5 w-3.5" />
            <span>{t('workflow.runbook.retryLoopDiagLabel')}</span>
          </div>
          {renderStepCard(item.branchNode, 0, 2, { showReorder: false })}
          {renderStepCard(item.aiNode, 1, 2, { showReorder: false })}
        </div>
      </div>
    );
  };

  const renderItem = (
    item: RunbookItem,
    idx: number,
    len: number,
    opts?: { sequenceKey?: string; flatRootIndex?: number },
  ): React.ReactElement => {
    if (item.kind === 'step') {
      return renderStepCard(item.node, idx, len, {
        dragSequenceKey: opts?.sequenceKey ?? 'root',
        dragIndex: opts?.flatRootIndex ?? idx,
      });
    }
    if (item.kind === 'branch') {
      return renderBranchContainer(item, idx, len);
    }
    if (item.kind === 'batch') {
      return renderBatchContainer(item, idx, len);
    }
    return renderRetryLoopContainer(item, idx, len);
  };

  // Flat root index lookup so drag-and-drop inside sections maps cleanly into tree.items index
  const rootItemIndexMap = useMemo(() => {
    const map = new Map<RunbookItem, number>();
    tree.items.forEach((it, i) => map.set(it, i));
    return map;
  }, [tree.items]);

  const showSectionHeaders =
    tree.sections.length > 1 || (tree.sections.length === 1 && !tree.sections[0].isDefault);

  const outlineEntries = useMemo(() => {
    const entries: Array<{ nodeId: string; title: string; section?: string }> = [];
    for (const nid of tree.flatNodeOrder) {
      const n = workflow.nodes.find((item) => item.id === nid);
      if (!n || n.type === 'trigger.form' || n.type === 'trigger.cron') continue;
      entries.push({
        nodeId: n.id,
        title: localizeNodeTitle(n, locale),
        section: n.section,
      });
    }
    return entries;
  }, [tree.flatNodeOrder, workflow.nodes, locale]);

  const starterTemplates = templates.slice(0, 3);

  const handleEmptyAiSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const prompt = aiIntentDraft.trim();
    if (!prompt) return;
    onAskAgentGenerate(prompt);
    setAiIntentDraft('');
  };

  return (
    <div
      className="flex min-h-0 min-w-0 flex-1 overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="runbook-flow-view"
    >
      {/* Center Vertical Live Runbook Scrollable Canvas */}
      <ScrollArea className="min-h-0 min-w-0 flex-1">
        <div className="mx-auto flex w-full max-w-[820px] flex-col gap-3 px-4 py-3.5 pb-16">
          {/* Validation Issues Strip */}
          {validationIssues.length > 0 && (
            <Alert variant="danger" data-testid="runbook-validation-alert" className="flex flex-col gap-1.5">
              <div className="flex items-center gap-1.5 text-[12px] font-semibold">
                <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" />
                <span>
                  {isZh
                    ? `流程存在 ${validationIssues.length} 处配置待修正`
                    : `${validationIssues.length} workflow validation issue(s) to fix`}
                </span>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {validationIssues.slice(0, 5).map((iss, idx) => (
                  <button
                    key={`${iss.code}_${iss.nodeId ?? idx}`}
                    type="button"
                    onClick={() => {
                      if (iss.nodeId) scrollToNode(iss.nodeId);
                    }}
                    className="inline-flex cursor-pointer items-center gap-1 rounded bg-[var(--rh-bg-surface)]/80 px-2 py-0.5 text-[11px] text-[var(--rh-text-primary)] hover:bg-[var(--rh-bg-surface)]"
                  >
                    <span>{iss.message}</span>
                  </button>
                ))}
              </div>
            </Alert>
          )}

          {/* Optional Compact Triggers Bar (collapsed by default so main steps get 100% focus) */}
          {tree.triggers.length > 0 && (
            <div
              className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]/85 px-3 py-2"
              data-testid="runbook-triggers-bar"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <button
                  type="button"
                  aria-expanded={triggersExpanded}
                  data-testid="runbook-triggers-toggle"
                  onClick={() => setTriggersExpanded((v) => !v)}
                  className="flex min-w-0 cursor-pointer items-center gap-1.5 text-left text-[12px] font-medium text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                >
                  {triggersExpanded ? (
                    <ChevronDownIcon className="h-3.5 w-3.5 shrink-0" />
                  ) : (
                    <ChevronRightIcon className="h-3.5 w-3.5 shrink-0" />
                  )}
                  <span>
                    {isZh ? '触发方式与启动参数' : 'Triggers & Launch Inputs'}
                  </span>
                  <div className="flex flex-wrap items-center gap-1">
                    {tree.triggers.map((tr) => (
                      <Badge key={tr.id} variant="neutral" className="text-[10.5px]">
                        {localizeNodeTitle(tr, locale)}
                      </Badge>
                    ))}
                  </div>
                </button>

                {tree.items.length > 0 && (
                  <div className="flex items-center gap-1">
                    <span className="mr-1 text-[11px] text-[var(--rh-text-muted)]">
                      {t('workflow.runbook.stepCount', { count: totalActionSteps })}
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      data-testid="runbook-expand-all-btn"
                      onClick={onExpandAll}
                      className="h-6 gap-1 px-1.5 text-[11px]"
                    >
                      <ChevronsUpDownIcon className="h-3 w-3" />
                      <span>{t('workflow.runbook.expandAll')}</span>
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      data-testid="runbook-collapse-all-btn"
                      onClick={onCollapseAll}
                      className="h-6 gap-1 px-1.5 text-[11px]"
                    >
                      <ChevronsDownUpIcon className="h-3 w-3" />
                      <span>{t('workflow.runbook.collapseAll')}</span>
                    </Button>
                  </div>
                )}
              </div>

              {triggersExpanded && (
                <div className="flex flex-col gap-2 border-t border-[var(--rh-border-subtle)] pt-2">
                  {tree.triggers.map((trig, tIdx) =>
                    renderStepCard(trig, tIdx, tree.triggers.length, { showReorder: false }),
                  )}
                </div>
              )}
            </div>
          )}

          {/* Empty / New Workflow Hero: AI Natural Language Intent Bar + 3 Official Quick Starters */}
          {tree.items.length === 0 ? (
            <div
              className="flex flex-col gap-4 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-5 shadow-[var(--rh-shadow-sm)]"
              data-testid="runbook-empty-hero"
            >
              {/* AI Intent Generation Bar */}
              <form
                onSubmit={handleEmptyAiSubmit}
                className="flex flex-col gap-2"
                data-testid="runbook-empty-ai-form"
              >
                <div className="flex items-center gap-1.5 text-[13px] font-semibold text-[var(--rh-text-primary)]">
                  <SparklesIcon className="h-4 w-4 text-[var(--rh-agent-text)]" />
                  <span>{t('workflow.action.askAgentGenerate')}</span>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Input
                    value={aiIntentDraft}
                    onChange={(e) => setAiIntentDraft(e.target.value)}
                    placeholder={t('workflow.runbook.emptyAiPromptPlaceholder')}
                    data-testid="runbook-empty-ai-input"
                    className="min-w-[220px] flex-1"
                  />
                  <Button
                    type="submit"
                    size="sm"
                    variant="agent"
                    disabled={!aiIntentDraft.trim()}
                    data-testid="runbook-empty-ai-submit"
                    className="gap-1.5"
                  >
                    <BotIcon className="h-3.5 w-3.5" />
                    <span>{t('workflow.runbook.emptyAiSendBtn')}</span>
                  </Button>
                </div>
              </form>

              {/* 3 High-Frequency Official Starters */}
              {starterTemplates.length > 0 && (
                <div className="flex flex-col gap-2 border-t border-[var(--rh-border-subtle)] pt-3.5">
                  <span className="text-[11.5px] font-medium text-[var(--rh-text-muted)]">
                    {t('workflow.runbook.emptyStartersTitle')}
                  </span>
                  <div className="grid grid-cols-1 gap-2.5 md:grid-cols-3">
                    {starterTemplates.map((tpl) => {
                      const meta = localizeTemplateMeta(tpl, locale);
                      const isCloning = cloningTemplateId === tpl.id;
                      return (
                        <div
                          key={tpl.id}
                          data-testid={`runbook-starter-${tpl.id}`}
                          className="flex flex-col justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-3"
                        >
                          <div className="flex flex-col gap-1">
                            <div className="flex items-start justify-between gap-1.5">
                              <span className="line-clamp-2 text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                                {meta.title}
                              </span>
                              <Badge variant="primary" className="shrink-0 text-[10px]">
                                {meta.badge}
                              </Badge>
                            </div>
                            <p className="m-0 line-clamp-2 text-[11px] leading-relaxed text-[var(--rh-text-muted)]">
                              {meta.desc}
                            </p>
                          </div>
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            disabled={Boolean(cloningTemplateId)}
                            data-testid={`runbook-starter-clone-${tpl.id}`}
                            onClick={() => void onCloneTemplate(tpl)}
                            className="w-full justify-center gap-1"
                          >
                            {isCloning ? (
                              <Loader2 className="h-3 w-3 animate-spin" />
                            ) : (
                              <CopyIcon className="h-3 w-3" />
                            )}
                            <span>{t('workflow.sidebar.cloneStarterBtn')}</span>
                          </Button>
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Add First Step CTA */}
              {!readOnly && (
                <div className="flex items-center justify-center border-t border-dashed border-[var(--rh-border-subtle)] pt-3">
                  <InlineStepPicker
                    locale={locale}
                    blocks={blocks}
                    customNodes={customNodes}
                    allWorkflows={allWorkflows}
                    currentWorkflowId={workflow.id}
                    existingNodeIds={existingNodeIds}
                    triggerLabel={t('workflow.picker.addStepBtn')}
                    triggerTestId="runbook-empty-add-step-btn"
                    insertContext="root"
                    nestingDepth={0}
                    onInsertNode={(node) => onInsertNode(node, { kind: 'root', index: 0 })}
                    onInsertRetryLoop={() => onInsertRetryLoop({ kind: 'root', index: 0 })}
                    onDeleteFavorite={onDeleteFavorite}
                    onDropLocalPath={(p) => onDropLocalPath(p, { kind: 'root', index: 0 })}
                    onPickLocalPath={onPickLocalPath}
                  />
                </div>
              )}
            </div>
          ) : (
            /* Populated Vertical Live Runbook (with optional Section collapse) */
            <div className="flex flex-col gap-2" data-testid="runbook-steps-container">
              {tree.sections.map((sec) => {
                const secCollapsed = collapsedSections.has(sec.id);
                const secLabel = sec.title || t('workflow.runbook.sectionDefault');

                return (
                  <section
                    key={sec.id}
                    data-testid={`runbook-section-${sec.id}`}
                    className="flex flex-col gap-1.5"
                  >
                    {showSectionHeaders && (
                      <div className="flex items-center justify-between gap-2 px-1 pt-1">
                        <button
                          type="button"
                          aria-expanded={!secCollapsed}
                          data-testid={`runbook-section-toggle-${sec.id}`}
                          onClick={() => toggleSectionCollapse(sec.id)}
                          className="flex cursor-pointer items-center gap-1.5 text-[12px] font-semibold text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                        >
                          {secCollapsed ? (
                            <ChevronRightIcon className="h-3.5 w-3.5" />
                          ) : (
                            <ChevronDownIcon className="h-3.5 w-3.5" />
                          )}
                          <span>{secLabel}</span>
                          <Badge variant="neutral" className="text-[10px]">
                            {t('workflow.runbook.stepCount', { count: sec.stepCount })}
                          </Badge>
                        </button>
                        <div className="h-px flex-1 bg-[var(--rh-border-subtle)]" />
                      </div>
                    )}

                    {!secCollapsed && (
                      <div className="flex flex-col">
                        {sec.items.map((item, localIdx) => {
                          const rootIdx = rootItemIndexMap.get(item) ?? localIdx;
                          const itemKey =
                            item.kind === 'retry_loop' ? item.entryNodeId : item.nodeId;
                          return (
                            <React.Fragment key={itemKey}>
                              {renderItem(item, rootIdx, tree.items.length, {
                                sequenceKey: 'root',
                                flatRootIndex: rootIdx,
                              })}
                              {/* Compact Connector + Inline + Insert Point */}
                              <div className="relative flex flex-col items-center">
                                <div
                                  className="h-2.5 w-px bg-[var(--rh-border-default)]"
                                  aria-hidden="true"
                                />
                                {renderInsertSlot(
                                  {
                                    kind: 'root',
                                    afterNodeId: itemKey,
                                    ...(sec.title ? { section: sec.title } : {}),
                                  },
                                  {
                                    testId: `runbook-insert-after-${itemKey}`,
                                    nestingDepth: 0,
                                    compact: true,
                                    section: sec.title || undefined,
                                  },
                                )}
                                {rootIdx < tree.items.length - 1 && (
                                  <div
                                    className="h-2.5 w-px bg-[var(--rh-border-default)]"
                                    aria-hidden="true"
                                  />
                                )}
                              </div>
                            </React.Fragment>
                          );
                        })}
                      </div>
                    )}
                  </section>
                );
              })}

              {/* Prominent Bottom Add Step Button */}
              {!readOnly && (
                <div className="flex justify-center pt-1">
                  <InlineStepPicker
                    locale={locale}
                    blocks={blocks}
                    customNodes={customNodes}
                    allWorkflows={allWorkflows}
                    currentWorkflowId={workflow.id}
                    existingNodeIds={existingNodeIds}
                    triggerLabel={t('workflow.picker.addStepBtn')}
                    triggerTestId="runbook-add-step-bottom-btn"
                    insertContext="root"
                    nestingDepth={0}
                    onInsertNode={(node) => onInsertNode(node, { kind: 'root' })}
                    onInsertRetryLoop={() => onInsertRetryLoop({ kind: 'root' })}
                    onDeleteFavorite={onDeleteFavorite}
                    onDropLocalPath={(p) => onDropLocalPath(p, { kind: 'root' })}
                    onPickLocalPath={onPickLocalPath}
                  />
                </div>
              )}
            </div>
          )}
        </div>
      </ScrollArea>

      {/* Minimal Right Floating Outline Jump Strip (when >= 2 steps) */}
      {outlineEntries.length >= 2 && (
        <aside
          aria-label={t('workflow.runbook.outlineTitle')}
          data-testid="runbook-outline"
          className="hidden w-[184px] shrink-0 flex-col border-l border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)]/75 lg:flex"
        >
          <div className="flex items-center justify-between border-b border-[var(--rh-border-subtle)] px-3 py-2">
            <span className="text-[11px] font-semibold text-[var(--rh-text-muted)]">
              {t('workflow.runbook.outlineTitle')}
            </span>
            <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
              {outlineEntries.length}
            </Badge>
          </div>
          <ScrollArea className="min-h-0 flex-1">
            <nav className="flex flex-col gap-0.5 p-2">
              {outlineEntries.map((entry, idx) => {
                const active = selectedNodeId === entry.nodeId;
                const dotCls = getStepStatusDotClass(
                  stepTestResults[entry.nodeId],
                  selectedRun?.nodeStates?.[entry.nodeId],
                );
                return (
                  <button
                    key={entry.nodeId}
                    type="button"
                    data-testid={`runbook-outline-item-${entry.nodeId}`}
                    onClick={() => scrollToNode(entry.nodeId)}
                    className={cn(
                      'flex w-full cursor-pointer items-center gap-1.5 rounded-[var(--rh-radius-sm)] px-2 py-1 text-left text-[11px] transition-colors',
                      active
                        ? 'bg-[var(--rh-primary-soft)] font-medium text-[var(--rh-primary)]'
                        : 'text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                    )}
                  >
                    <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', dotCls)} aria-hidden="true" />
                    <span className="mono w-4 shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                      {idx + 1}
                    </span>
                    <span className="min-w-0 flex-1 truncate">{entry.title}</span>
                  </button>
                );
              })}
            </nav>
          </ScrollArea>
        </aside>
      )}
    </div>
  );
}
