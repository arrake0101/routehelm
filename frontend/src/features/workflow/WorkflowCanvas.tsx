import '@xyflow/react/dist/style.css';
import {
  Background,
  BackgroundVariant,
  type Connection,
  type Edge,
  EdgeChangeset,
  type EdgeTypes,
  MarkerType,
  MiniMap,
  NodeChangeset,
  type NodeTypes,
  type OnEdgesChange,
  type OnNodeDrag,
  type OnNodesChange,
  Panel,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
} from '@xyflow/react';
import {
  AlertTriangleIcon,
  ClipboardPasteIcon,
  CopyIcon,
  LayoutGridIcon,
  MapIcon,
  PanelLeftIcon,
  Redo2Icon,
  Trash2Icon,
  Undo2Icon,
} from 'lucide-react';
import * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useStore } from 'zustand';
import { Badge, Button } from '@/components/ui';
import { ButtonEdge, type ButtonEdgeTone, ZoomSlider } from '@/components/ui/flow';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import type {
  BatchStrategy,
  BlockMeta,
  CustomNodeDef,
  NodeRunState,
  RunDetail,
  StepLogDTO,
  ValidationIssue,
  WorkflowAgentHandoffPayload,
  WorkflowDefinition,
} from '@/lib/workflow-types';
import { BatchGroupNode } from './BatchGroupNode';
import {
  BATCH_GROUP_NODE_TYPE,
  BATCH_HEADER_HEIGHT,
  BLOCK_DRAG_MIME,
  BLOCK_DRAG_MIME_LEGACY,
  BUTTON_EDGE_TYPE,
  computeWorkflowGraphSignature,
  CUSTOM_NODE_DRAG_MIME,
  estimateNodeSize,
  findBlockMeta,
  findContainingBatchGroup,
  getAbsoluteNodePosition,
  isBatchNodeType,
  isValidWorkflowConnection,
  sanitizeFinitePoint,
  WORKFLOW_BLOCK_NODE_TYPE,
  type WorkflowFlowEdge,
  type WorkflowFlowNode,
} from './flowAdapter';
import { useWorkflowStore } from './useWorkflowStore';
import {
  resolveNodeStatusBucket,
  targetAccentColor,
  tCanvas,
  WorkflowBlockNode,
  WorkflowCanvasRuntimeContext,
  type WorkflowCanvasRuntimeContextValue,
} from './WorkflowBlockNode';
import { isZhLocale, localizePortLabel, localizeWorkflowText } from './workflowLocalization';

export interface WorkflowCanvasProps {
  locale: string;
  subView: 'canvas' | 'replay';
  workflow: WorkflowDefinition;
  blocks: BlockMeta[];
  customNodes?: CustomNodeDef[];
  selectedNodeId: string;
  selectedRun: RunDetail | null;
  validationIssues: ValidationIssue[];
  onChangeWorkflow?: (next: WorkflowDefinition) => void;
  onSelectNode: (nodeId: string) => void;
  onDeleteNode?: (nodeId: string) => void;
  onRerunFromNode?: (run: RunDetail, nodeId: string) => void;
  onOpenAgentRescue: (payload: WorkflowAgentHandoffPayload) => void;
  onEditCustomNode?: (def: CustomNodeDef) => void;
  onTogglePalette?: () => void;
  hosts?: HostRecord[];
}

const NODE_TYPES: NodeTypes = {
  [WORKFLOW_BLOCK_NODE_TYPE]: WorkflowBlockNode,
  [BATCH_GROUP_NODE_TYPE]: BatchGroupNode,
};

const EDGE_TYPES: EdgeTypes = {
  [BUTTON_EDGE_TYPE]: ButtonEdge,
};

/** Fits 3-column pipelines cleanly inside 1280x800 without chopping left/right columns. */
const INITIAL_FIT_VIEW_OPTIONS = {
  padding: 0.1,
  minZoom: 0.45,
  maxZoom: 1.0,
} as const;

const FULL_FIT_VIEW_OPTIONS = {
  padding: 0.14,
  minZoom: 0.25,
  maxZoom: 1.1,
} as const;

const EDITABLE_OR_ASIDE_SELECTOR = [
  'input',
  'textarea',
  'select',
  '[contenteditable="true"]',
  '[role="textbox"]',
  '[role="dialog"]',
  '[role="alertdialog"]',
  'aside',
  '[data-testid="agent-drawer"]',
].join(', ');

function isEditableOrAsideTarget(target: EventTarget | null): boolean {
  const el =
    target instanceof HTMLElement &&
    target !== document.body &&
    target !== document.documentElement
      ? target
      : document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
  if (!el) return false;
  if (el.isContentEditable) return true;
  if (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT') {
    return true;
  }
  return Boolean(el.closest(EDITABLE_OR_ASIDE_SELECTOR));
}

function edgePortLabel(
  locale: string,
  sourceHandle?: string | null,
  explicitLabel?: React.ReactNode,
  isTemplateDerived = false,
): string | undefined {
  if (typeof explicitLabel === 'string' && explicitLabel.trim()) {
    const trimmed = explicitLabel.trim();
    const localized = localizeWorkflowText(trimmed, locale);
    if (!isTemplateDerived || isZhLocale(locale) || !hasCjk(localized)) {
      return localized;
    }
  }
  if (!sourceHandle || sourceHandle === 'out') return undefined;
  switch (sourceHandle) {
    case 'default':
      return tCanvas(locale, 'workflow.port.default', '默认', 'Default');
    case 'approved':
      return tCanvas(locale, 'workflow.port.approved', '已批准', 'Approved');
    case 'rejected':
      return tCanvas(locale, 'workflow.port.rejected', '已拒绝', 'Rejected');
    default:
      return localizePortLabel(locale, sourceHandle);
  }
}

function WorkflowCanvasInner({
  locale,
  subView,
  workflow,
  blocks,
  customNodes = [],
  selectedNodeId,
  selectedRun,
  validationIssues,
  onChangeWorkflow,
  onSelectNode,
  onDeleteNode,
  onRerunFromNode,
  onOpenAgentRescue,
  onEditCustomNode,
  onTogglePalette,
}: WorkflowCanvasProps): React.ReactElement {
  const readOnly = subView === 'replay';
  const reactFlow = useReactFlow<WorkflowFlowNode, WorkflowFlowEdge>();

  const activeDefinition = useMemo<WorkflowDefinition>(() => {
    if (
      subView === 'replay' &&
      selectedRun?.definitionSnapshot &&
      Array.isArray(selectedRun.definitionSnapshot.nodes) &&
      selectedRun.definitionSnapshot.nodes.length > 0
    ) {
      return selectedRun.definitionSnapshot;
    }
    return workflow;
  }, [subView, selectedRun, workflow]);

  const nodes = useWorkflowStore((s) => s.nodes);
  const edges = useWorkflowStore((s) => s.edges);
  const storeSelectedNodeId = useWorkflowStore((s) => s.selectedNodeId);
  const selectedEdgeId = useWorkflowStore((s) => s.selectedEdgeId);
  const layouting = useWorkflowStore((s) => s.layouting);
  const hasClipboard = useWorkflowStore((s) =>
    Boolean(s.clipboard && s.clipboard.nodes.length > 0),
  );

  const pastCount = useStore(useWorkflowStore.temporal, (s) => s.pastStates.length);
  const futureCount = useStore(useWorkflowStore.temporal, (s) => s.futureStates.length);

  const [showMiniMap, setShowMiniMap] = useState(true);
  const [dropTargetGroupId, setDropTargetGroupId] = useState<string | null>(null);

  const workflowRef = useRef(activeDefinition);
  workflowRef.current = activeDefinition;
  const onChangeWorkflowRef = useRef(onChangeWorkflow);
  onChangeWorkflowRef.current = onChangeWorkflow;
  const onSelectNodeRef = useRef(onSelectNode);
  onSelectNodeRef.current = onSelectNode;
  const onDeleteNodeRef = useRef(onDeleteNode);
  onDeleteNodeRef.current = onDeleteNode;
  const lastWorkflowIdRef = useRef<string>('');
  const lastSyncedSigRef = useRef<string>('');
  const prevSubViewRef = useRef<'canvas' | 'replay'>(subView);
  const readOnlyRef = useRef(readOnly);
  readOnlyRef.current = readOnly;

  const emitCommittedDefinition = useCallback(() => {
    if (readOnlyRef.current) return;
    const nextDef = useWorkflowStore.getState().toDefinition(workflowRef.current);
    lastSyncedSigRef.current = computeWorkflowGraphSignature(nextDef);
    onChangeWorkflowRef.current?.(nextDef);
  }, []);

  // Synchronize incoming workflow definition into store without wiping Zundo history on self-echoes
  useEffect(() => {
    const incomingSig = computeWorkflowGraphSignature(activeDefinition);
    const store = useWorkflowStore.getState();
    const subViewChanged = prevSubViewRef.current !== subView;
    prevSubViewRef.current = subView;

    if (activeDefinition.id !== lastWorkflowIdRef.current) {
      lastWorkflowIdRef.current = activeDefinition.id;
      lastSyncedSigRef.current = incomingSig;
      store.loadDefinition(activeDefinition);
      const raf = window.requestAnimationFrame(() => {
        reactFlow.fitView({ ...INITIAL_FIT_VIEW_OPTIONS, duration: 180 }).catch(() => {});
      });
      return () => window.cancelAnimationFrame(raf);
    }

    if (incomingSig !== lastSyncedSigRef.current) {
      lastSyncedSigRef.current = incomingSig;
      // Never pollute Zundo undo stack when switching between authoring canvas and replay snapshot
      store.syncDefinition(activeDefinition, {
        recordHistory: !readOnly && !subViewChanged,
      });
    }
    return undefined;
  }, [activeDefinition, subView, readOnly, reactFlow]);

  // Synchronize external selectedNodeId prop into React Flow selection state
  useEffect(() => {
    if (!selectedNodeId || selectedNodeId === storeSelectedNodeId) return;
    const exists = useWorkflowStore.getState().nodes.some((n) => n.id === selectedNodeId);
    if (exists) {
      useWorkflowStore.getState().setSelectedNodeId(selectedNodeId);
    }
  }, [selectedNodeId, storeSelectedNodeId]);

  // Derive live execution state maps from selectedRun
  const { nodeRunStateById, latestStepByNodeId } = useMemo(() => {
    const stateMap = new Map<string, NodeRunState>();
    const stepMap = new Map<string, StepLogDTO>();
    const relevantRun =
      selectedRun && (subView === 'replay' || selectedRun.workflowId === workflow.id)
        ? selectedRun
        : null;

    if (relevantRun?.nodeStates) {
      for (const [nodeId, st] of Object.entries(relevantRun.nodeStates)) {
        stateMap.set(nodeId, st);
      }
    }
    if (relevantRun?.steps) {
      for (const step of relevantRun.steps) {
        stepMap.set(step.nodeId, step);
        if (!stateMap.has(step.nodeId)) {
          stateMap.set(step.nodeId, {
            nodeId: step.nodeId,
            status: step.status,
            durationMs: step.durationMs,
            attempt: step.attempt,
            error: step.errorText,
          });
        }
      }
    }
    if (relevantRun?.pendingNodeId && !stateMap.has(relevantRun.pendingNodeId)) {
      stateMap.set(relevantRun.pendingNodeId, {
        nodeId: relevantRun.pendingNodeId,
        status: 'waiting_hitl',
        pendingApprovalId: relevantRun.pendingApproval?.approvalId || relevantRun.pendingHitlId,
      });
    }
    return { nodeRunStateById: stateMap, latestStepByNodeId: stepMap };
  }, [selectedRun, subView, workflow.id]);

  const issuesByNodeId = useMemo(() => {
    const map = new Map<string, ValidationIssue[]>();
    for (const issue of validationIssues) {
      if (!issue.nodeId) continue;
      const list = map.get(issue.nodeId) ?? [];
      list.push(issue);
      map.set(issue.nodeId, list);
    }
    return map;
  }, [validationIssues]);

  const childCountByGroupId = useMemo(() => {
    const map = new Map<string, number>();
    for (const node of nodes) {
      if (!node.parentId) continue;
      map.set(node.parentId, (map.get(node.parentId) ?? 0) + 1);
    }
    return map;
  }, [nodes]);

  const handleChangeBatchStrategy = useCallback(
    (nodeId: string, strategy: BatchStrategy) => {
      if (readOnly) return;
      useWorkflowStore.getState().updateBatchStrategy(nodeId, strategy);
      emitCommittedDefinition();
    },
    [readOnly, emitCommittedDefinition],
  );

  const handleDuplicateSingleNode = useCallback(
    (nodeId: string) => {
      if (readOnly) return;
      const store = useWorkflowStore.getState();
      store.setSelectedNodeId(nodeId);
      if (store.copySelected()) {
        const pasted = store.pasteClipboard();
        if (pasted.length > 0) {
          onSelectNodeRef.current(pasted[0].id);
          emitCommittedDefinition();
        }
      }
    },
    [readOnly, emitCommittedDefinition],
  );

  const handleDeleteSingleNode = useCallback(
    (nodeId: string) => {
      if (readOnly) return;
      const store = useWorkflowStore.getState();
      store.removeNode(nodeId);
      onDeleteNodeRef.current?.(nodeId);
      onSelectNodeRef.current(useWorkflowStore.getState().selectedNodeId);
      emitCommittedDefinition();
    },
    [readOnly, emitCommittedDefinition],
  );

  const handleRemoveEdgeById = useCallback(
    (edgeId: string) => {
      if (readOnlyRef.current) return;
      useWorkflowStore.getState().removeEdge(edgeId);
      emitCommittedDefinition();
    },
    [emitCommittedDefinition],
  );

  const customNodesById = useMemo(
    () => new Map(customNodes.map((item) => [item.id, item])),
    [customNodes],
  );

  const runtimeContextValue = useMemo<WorkflowCanvasRuntimeContextValue>(
    () => ({
      locale,
      readOnly,
      workflowId: activeDefinition.id,
      workflowName: activeDefinition.name,
      isTemplateDerived: Boolean(activeDefinition.templateId || activeDefinition.isOfficial),
      blocks,
      customNodesById,
      selectedRun:
        selectedRun && (subView === 'replay' || selectedRun.workflowId === workflow.id)
          ? selectedRun
          : null,
      nodeRunStateById,
      latestStepByNodeId,
      issuesByNodeId,
      childCountByGroupId,
      dropTargetGroupId,
      onRerunFromNode,
      onOpenAgentRescue,
      onChangeBatchStrategy: handleChangeBatchStrategy,
      onDuplicateNode: readOnly ? undefined : handleDuplicateSingleNode,
      onDeleteNode: readOnly ? undefined : handleDeleteSingleNode,
      onEditCustomNode: readOnly ? undefined : onEditCustomNode,
    }),
    [
      locale,
      readOnly,
      activeDefinition.id,
      activeDefinition.name,
      activeDefinition.templateId,
      activeDefinition.isOfficial,
      blocks,
      customNodesById,
      selectedRun,
      subView,
      workflow.id,
      nodeRunStateById,
      latestStepByNodeId,
      issuesByNodeId,
      childCountByGroupId,
      dropTargetGroupId,
      onRerunFromNode,
      onOpenAgentRescue,
      handleChangeBatchStrategy,
      handleDuplicateSingleNode,
      handleDeleteSingleNode,
      onEditCustomNode,
    ],
  );

  const nodePosById = useMemo(() => {
    const map = new Map<string, { x: number; y: number }>();
    const nodeMap = new Map(nodes.map((n) => [n.id, n]));
    for (const node of nodes) {
      map.set(node.id, getAbsoluteNodePosition(node, nodeMap));
    }
    return map;
  }, [nodes]);

  const deleteEdgeAriaLabel = useMemo(
    () => tCanvas(locale, 'workflow.canvas.deleteEdge', '删除连线', 'Delete edge'),
    [locale],
  );

  // Overlay authentic ButtonEdge styling & live execution animations without mutating Zundo history
  const displayEdges = useMemo<WorkflowFlowEdge[]>(() => {
    const isTemplateDerived = Boolean(activeDefinition.templateId || activeDefinition.isOfficial);
    return edges.map((edge) => {
      const srcState = nodeRunStateById.get(edge.source);
      const dstState = nodeRunStateById.get(edge.target);
      const srcStep = latestStepByNodeId.get(edge.source);
      const srcBucket = resolveNodeStatusBucket(srcState?.status ?? srcStep?.status);
      const dstBucket = resolveNodeStatusBucket(dstState?.status);
      const isSelected = Boolean(edge.selected || edge.id === selectedEdgeId);
      const isLoopBack = Boolean(edge.data?.isLoopBack);
      const handleId = edge.sourceHandle || edge.data?.sourceHandle || 'out';
      const isErrorBranch =
        handleId === 'error' || handleId === 'fail' || handleId === 'rejected';
      const isSuccessBranch =
        handleId === 'pass' || handleId === 'approved' || handleId === 'clean';

      const portMatched =
        !srcStep?.outPort || srcStep.outPort === handleId || handleId === 'out';
      const isAnimated =
        dstBucket === 'running' ||
        (srcBucket === 'succeeded' && portMatched && dstBucket === 'waiting');
      const isTraversedSuccess =
        srcBucket === 'succeeded' && portMatched && dstBucket === 'succeeded';

      let stroke = 'var(--rh-border-strong)';
      let strokeWidth = 1.75;
      let tone: ButtonEdgeTone = 'default';

      if (isSelected) {
        stroke = 'var(--rh-primary)';
        strokeWidth = 2.4;
        tone = 'primary';
      } else if (isAnimated) {
        stroke = 'var(--rh-primary)';
        strokeWidth = 2.25;
        tone = 'primary';
      } else if (isTraversedSuccess) {
        stroke = 'var(--rh-success)';
        strokeWidth = 2;
        tone = 'success';
      } else if (isLoopBack) {
        stroke = 'var(--rh-agent)';
        strokeWidth = 1.85;
        tone = 'agent';
      } else if (isErrorBranch) {
        stroke = 'var(--rh-danger)';
        strokeWidth = 1.75;
        tone = 'danger';
      } else if (isSuccessBranch) {
        stroke = 'var(--rh-success)';
        strokeWidth = 1.75;
        tone = 'success';
      }

      const srcPos = nodePosById.get(edge.source);
      const dstPos = nodePosById.get(edge.target);
      // Use rounded smoothstep for row-wrap / backward / loop-back edges, smooth bezier for left-to-right flow
      const isWrapOrBackward =
        isLoopBack ||
        (srcPos && dstPos && (dstPos.x <= srcPos.x + 20 || Math.abs(dstPos.y - srcPos.y) >= 180));

      const labelText = edgePortLabel(locale, handleId, edge.label, isTemplateDerived);

      return {
        ...edge,
        type: BUTTON_EDGE_TYPE,
        animated: isAnimated,
        label: labelText,
        data: {
          ...edge.data,
          sourceHandle: handleId,
          isLoopBack,
          readOnly,
          tone,
          pathType: isWrapOrBackward ? 'smoothstep' : 'bezier',
          deleteLabel: deleteEdgeAriaLabel,
          onDelete: handleRemoveEdgeById,
        },
        style: {
          stroke,
          strokeWidth,
          ...(isLoopBack ? { strokeDasharray: '5 4' } : {}),
        },
        markerEnd: {
          type: MarkerType.ArrowClosed,
          width: 15,
          height: 15,
          color: stroke,
        },
      };
    });
  }, [
    edges,
    nodeRunStateById,
    latestStepByNodeId,
    selectedEdgeId,
    locale,
    readOnly,
    nodePosById,
    deleteEdgeAriaLabel,
    handleRemoveEdgeById,
    activeDefinition.templateId,
    activeDefinition.isOfficial,
  ]);

  const handleNodesChange: OnNodesChange<WorkflowFlowNode> = useCallback(
    (changeset) => {
      const changes = changeset.toArray();
      if (readOnly) {
        const safeChanges = changes.filter(
          (c) => c.type === 'select' || c.type === 'dimensions',
        );
        if (safeChanges.length > 0) {
          useWorkflowStore.getState().onNodesChange(new NodeChangeset(safeChanges));
        }
        return;
      }

      const resizedDone = changes.some((c) => c.type === 'dimensions' && c.resizing === false);
      const removed = changes.some((c) => c.type === 'remove');
      useWorkflowStore.getState().onNodesChange(changeset);
      if (resizedDone || removed) {
        emitCommittedDefinition();
      }
    },
    [readOnly, emitCommittedDefinition],
  );

  const handleEdgesChange: OnEdgesChange<WorkflowFlowEdge> = useCallback(
    (changeset) => {
      const changes = changeset.toArray();
      if (readOnly) {
        const safeChanges = changes.filter((c) => c.type === 'select');
        if (safeChanges.length > 0) {
          useWorkflowStore.getState().onEdgesChange(new EdgeChangeset(safeChanges));
        }
        return;
      }
      const removed = changes.some((c) => c.type === 'remove');
      useWorkflowStore.getState().onEdgesChange(changeset);
      if (removed) {
        emitCommittedDefinition();
      }
    },
    [readOnly, emitCommittedDefinition],
  );

  const handleIsValidConnection = useCallback((connection: Connection | Edge): boolean => {
    if (readOnlyRef.current) return false;
    const { nodes: curNodes, edges: curEdges } = useWorkflowStore.getState();
    return isValidWorkflowConnection(
      {
        source: connection.source,
        target: connection.target,
        sourceHandle: connection.sourceHandle ?? null,
        targetHandle: connection.targetHandle ?? null,
      },
      curNodes,
      curEdges,
    );
  }, []);

  const handleConnect = useCallback(
    (connection: Connection) => {
      if (readOnly) return;
      if (useWorkflowStore.getState().onConnect(connection)) {
        emitCommittedDefinition();
      }
    },
    [readOnly, emitCommittedDefinition],
  );

  const handleNodeDragStart = useCallback(() => {
    if (readOnly) return;
    useWorkflowStore.getState().beginNodeDrag();
  }, [readOnly]);

  const handleNodeDrag: OnNodeDrag<WorkflowFlowNode> = useCallback(
    (_event, draggedNode) => {
      if (readOnly || draggedNode.type === BATCH_GROUP_NODE_TYPE) {
        if (dropTargetGroupId !== null) setDropTargetGroupId(null);
        return;
      }
      const allNodes = useWorkflowStore.getState().nodes;
      const nodeMap = new Map(allNodes.map((n) => [n.id, n]));
      const absPos = getAbsoluteNodePosition(draggedNode, nodeMap);
      const size = estimateNodeSize(draggedNode);
      const center = { x: absPos.x + size.width / 2, y: absPos.y + size.height / 2 };
      const group = findContainingBatchGroup(center, allNodes, draggedNode.id);
      const nextGroupId = group?.id ?? null;
      if (nextGroupId !== dropTargetGroupId) {
        setDropTargetGroupId(nextGroupId);
      }
    },
    [readOnly, dropTargetGroupId],
  );

  const handleNodeDragStop: OnNodeDrag<WorkflowFlowNode> = useCallback(
    (_event, draggedNode) => {
      setDropTargetGroupId(null);
      if (readOnly) return;
      const changed = useWorkflowStore.getState().commitNodeDrag(draggedNode.id);
      if (changed) {
        emitCommittedDefinition();
      }
    },
    [readOnly, emitCommittedDefinition],
  );

  const handleDragOver = useCallback(
    (e: React.DragEvent<HTMLDivElement>) => {
      if (readOnly) return;
      const types = Array.from(e.dataTransfer.types ?? []);
      const hasPayload =
        types.includes(CUSTOM_NODE_DRAG_MIME) ||
        types.includes(BLOCK_DRAG_MIME) ||
        types.includes(BLOCK_DRAG_MIME_LEGACY) ||
        types.includes('text/plain');
      if (!hasPayload) return;

      e.preventDefault();
      e.dataTransfer.dropEffect = 'copy';

      try {
        const rawPos = reactFlow.screenToFlowPosition({ x: e.clientX, y: e.clientY });
        if (Number.isFinite(rawPos.x) && Number.isFinite(rawPos.y)) {
          const group = findContainingBatchGroup(rawPos, useWorkflowStore.getState().nodes);
          const nextId = group?.id ?? null;
          if (nextId !== dropTargetGroupId) {
            setDropTargetGroupId(nextId);
          }
        }
      } catch {
        // Ignore projection errors in non-DOM test environments
      }
    },
    [readOnly, reactFlow, dropTargetGroupId],
  );

  const handleDragLeave = useCallback((e: React.DragEvent<HTMLDivElement>) => {
    if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
      setDropTargetGroupId(null);
    }
  }, []);

  const handleDrop = useCallback(
    (e: React.DragEvent<HTMLDivElement>) => {
      e.preventDefault();
      setDropTargetGroupId(null);
      if (readOnly) return;

      let rawFlowPos: { x: number; y: number } | null = null;
      try {
        rawFlowPos = reactFlow.screenToFlowPosition({ x: e.clientX, y: e.clientY });
      } catch {
        rawFlowPos = null;
      }
      const flowPos = sanitizeFinitePoint(rawFlowPos, { x: 160, y: 120 });
      const curNodes = useWorkflowStore.getState().nodes;

      // Priority 1: Custom Node drag-drop from Tier 1 library
      const plainData = e.dataTransfer.getData('text/plain').trim();
      const customNodeId =
        e.dataTransfer.getData(CUSTOM_NODE_DRAG_MIME).trim() ||
        (plainData.startsWith('custom:') ? plainData.slice('custom:'.length).trim() : '');
      if (customNodeId) {
        const customDef = customNodesById.get(customNodeId);
        if (!customDef) return;
        const targetGroup = findContainingBatchGroup(flowPos, curNodes);
        const insertPos = targetGroup
          ? sanitizeFinitePoint(
              {
                x: Math.max(16, Math.round(flowPos.x - targetGroup.position.x)),
                y: Math.max(BATCH_HEADER_HEIGHT, Math.round(flowPos.y - targetGroup.position.y)),
              },
              { x: 28, y: BATCH_HEADER_HEIGHT + 16 },
            )
          : flowPos;

        const created = useWorkflowStore
          .getState()
          .addCustomNode(customDef, insertPos, targetGroup?.id, locale);
        onSelectNodeRef.current(created.id);
        emitCommittedDefinition();
        return;
      }

      // Priority 2: Core Engine Primitive drag-drop from Tier 2 library
      const blockType = (
        e.dataTransfer.getData(BLOCK_DRAG_MIME) ||
        e.dataTransfer.getData(BLOCK_DRAG_MIME_LEGACY) ||
        plainData
      ).trim();
      if (!blockType) return;

      const block = findBlockMeta(blockType, blocks);
      if (!block) return;

      const targetGroup = !isBatchNodeType(block.type)
        ? findContainingBatchGroup(flowPos, curNodes)
        : null;

      const insertPos = targetGroup
        ? sanitizeFinitePoint(
            {
              x: Math.max(16, Math.round(flowPos.x - targetGroup.position.x)),
              y: Math.max(BATCH_HEADER_HEIGHT, Math.round(flowPos.y - targetGroup.position.y)),
            },
            { x: 28, y: BATCH_HEADER_HEIGHT + 16 },
          )
        : flowPos;

      const created = useWorkflowStore
        .getState()
        .addBlockNode(block, insertPos, targetGroup?.id, locale);
      onSelectNodeRef.current(created.id);
      emitCommittedDefinition();
    },
    [readOnly, blocks, customNodesById, reactFlow, locale, emitCommittedDefinition],
  );

  const handleUndo = useCallback(() => {
    if (readOnly) return;
    const temporalApi = useWorkflowStore.temporal.getState();
    if (temporalApi.pastStates.length === 0) return;
    temporalApi.undo();
    emitCommittedDefinition();
  }, [readOnly, emitCommittedDefinition]);

  const handleRedo = useCallback(() => {
    if (readOnly) return;
    const temporalApi = useWorkflowStore.temporal.getState();
    if (temporalApi.futureStates.length === 0) return;
    temporalApi.redo();
    emitCommittedDefinition();
  }, [readOnly, emitCommittedDefinition]);

  const handleAutoLayout = useCallback(async () => {
    if (readOnly) return;
    await useWorkflowStore.getState().applyAutoLayout();
    emitCommittedDefinition();
    window.requestAnimationFrame(() => {
      reactFlow.fitView({ ...INITIAL_FIT_VIEW_OPTIONS, duration: 220 }).catch(() => {});
    });
  }, [readOnly, emitCommittedDefinition, reactFlow]);

  const handleCopy = useCallback(() => {
    if (readOnly) return;
    useWorkflowStore.getState().copySelected();
  }, [readOnly]);

  const handlePaste = useCallback(() => {
    if (readOnly) return;
    const pasted = useWorkflowStore.getState().pasteClipboard();
    if (pasted.length > 0) {
      onSelectNodeRef.current(pasted[0].id);
      emitCommittedDefinition();
    }
  }, [readOnly, emitCommittedDefinition]);

  const handleDeleteSelected = useCallback(() => {
    if (readOnly) return;
    const before = useWorkflowStore.getState();
    const hadSelectedEdgeOnly =
      (before.selectedEdgeId !== '' || before.edges.some((e) => e.selected)) &&
      !before.nodes.some((n) => n.selected);
    const singleNodeId = !hadSelectedEdgeOnly
      ? (before.nodes.find((n) => n.selected)?.id ?? before.selectedNodeId)
      : '';

    if (useWorkflowStore.getState().removeSelected()) {
      const after = useWorkflowStore.getState();
      if (singleNodeId && !after.nodes.some((n) => n.id === singleNodeId)) {
        onDeleteNodeRef.current?.(singleNodeId);
      }
      onSelectNodeRef.current(after.selectedNodeId);
      emitCommittedDefinition();
    }
  }, [readOnly, emitCommittedDefinition]);

  // Safe Canvas Keyboard Shortcuts (never hijacks inputs, selects, dialogs, or AgentDrawer)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent): void => {
      if (readOnlyRef.current) return;
      if (isEditableOrAsideTarget(e.target)) return;

      const mod = e.ctrlKey || e.metaKey;
      const key = e.key.toLowerCase();

      if (mod && key === 'z' && !e.shiftKey) {
        if (useWorkflowStore.temporal.getState().pastStates.length > 0) {
          e.preventDefault();
          handleUndo();
        }
        return;
      }

      if ((mod && key === 'z' && e.shiftKey) || (mod && key === 'y')) {
        if (useWorkflowStore.temporal.getState().futureStates.length > 0) {
          e.preventDefault();
          handleRedo();
        }
        return;
      }

      if (mod && key === 'c') {
        const textSel = window.getSelection?.()?.toString();
        if (!textSel) {
          if (useWorkflowStore.getState().copySelected()) {
            e.preventDefault();
          }
        }
        return;
      }

      if (mod && key === 'v') {
        const clip = useWorkflowStore.getState().clipboard;
        if (clip && clip.nodes.length > 0) {
          e.preventDefault();
          handlePaste();
        }
        return;
      }

      if (e.key === 'Delete' || e.key === 'Backspace') {
        const st = useWorkflowStore.getState();
        const hasSelection =
          Boolean(st.selectedEdgeId) ||
          st.edges.some((edge) => edge.selected) ||
          st.nodes.some((node) => node.selected);
        if (hasSelection) {
          e.preventDefault();
          handleDeleteSelected();
        }
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [handleUndo, handleRedo, handlePaste, handleDeleteSelected]);

  const hasDeletableSelection =
    !readOnly &&
    (Boolean(selectedEdgeId) ||
      edges.some((e) => e.selected) ||
      nodes.some((n) => n.selected) ||
      Boolean(storeSelectedNodeId));

  const focusFirstValidationIssue = useCallback(() => {
    const first = validationIssues.find((i) => i.nodeId);
    if (!first?.nodeId) return;
    useWorkflowStore.getState().setSelectedNodeId(first.nodeId);
    onSelectNodeRef.current(first.nodeId);
    reactFlow
      .fitView({ nodes: [{ id: first.nodeId }], padding: 0.4, duration: 220 })
      .catch(() => {});
  }, [validationIssues, reactFlow]);

  const miniMapNodeColor = useCallback((node: WorkflowFlowNode): string => {
    if (node.type === BATCH_GROUP_NODE_TYPE) {
      return 'var(--rh-node-scope)';
    }
    return targetAccentColor(node.data.node.target, node.data.node.type);
  }, []);

  return (
    <WorkflowCanvasRuntimeContext.Provider value={runtimeContextValue}>
      <div
        className="relative flex h-full w-full flex-1 flex-col overflow-hidden"
        data-testid="workflow-canvas-root"
        onDragOver={handleDragOver}
        onDragLeave={handleDragLeave}
        onDrop={handleDrop}
      >
        <ReactFlow<WorkflowFlowNode, WorkflowFlowEdge>
          className="rh-rf-canvas h-full w-full"
          nodes={nodes}
          edges={displayEdges}
          nodeTypes={NODE_TYPES}
          edgeTypes={EDGE_TYPES}
          onNodesChange={handleNodesChange}
          onEdgesChange={handleEdgesChange}
          onConnect={handleConnect}
          isValidConnection={handleIsValidConnection}
          onNodeClick={(_e, node) => {
            useWorkflowStore.getState().setSelectedNodeId(node.id);
            onSelectNodeRef.current(node.id);
          }}
          onEdgeClick={(_e, edge) => {
            useWorkflowStore.getState().setSelectedEdgeId(edge.id);
          }}
          onPaneClick={() => {
            useWorkflowStore.getState().setSelectedEdgeId('');
          }}
          onNodeDragStart={handleNodeDragStart}
          onNodeDrag={handleNodeDrag}
          onNodeDragStop={handleNodeDragStop}
          nodesDraggable={!readOnly}
          nodesConnectable={!readOnly}
          elementsSelectable={true}
          panOnDrag={[0, 1]}
          panActivationKeyCode={null}
          deleteKeyCode={null}
          selectionKeyCode="Shift"
          fitView
          fitViewOptions={INITIAL_FIT_VIEW_OPTIONS}
          minZoom={0.25}
          maxZoom={1.8}
          proOptions={{ hideAttribution: true }}
        >
          <Background variant={BackgroundVariant.Dots} gap={20} size={1.25} />

          {/* Authentic React Flow UI ZoomSlider replacing legacy Controls box */}
          <ZoomSlider
            position="bottom-left"
            minZoom={0.25}
            maxZoom={1.8}
            fitViewOptions={FULL_FIT_VIEW_OPTIONS}
            zoomOutLabel={tCanvas(locale, 'workflow.action.zoomOut', '缩小画布', 'Zoom out')}
            zoomInLabel={tCanvas(locale, 'workflow.action.zoomIn', '放大画布', 'Zoom in')}
            resetZoomLabel={isZhLocale(locale) ? '重置缩放 100%' : 'Reset zoom 100%'}
            fitViewLabel={tCanvas(locale, 'workflow.action.fitCanvas', '自适应画布', 'Fit view')}
            sliderLabel={isZhLocale(locale) ? '画布缩放' : 'Canvas zoom'}
          />

          {showMiniMap && (
            <MiniMap
              position="bottom-right"
              pannable
              zoomable
              nodeColor={miniMapNodeColor}
              nodeStrokeWidth={2}
            />
          )}

          {/* Top-Left Canvas HUD: Palette, Auto-Layout (ELK), Undo/Redo, Copy/Paste, Delete, MiniMap */}
          <Panel position="top-left" className="m-2.5">
            <div
              className="flex flex-wrap items-center gap-1 rounded-[12px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/95 p-1 shadow-[var(--rh-shadow-card)] backdrop-blur-md"
              data-testid="workflow-canvas-toolbar"
            >
              {onTogglePalette && !readOnly && (
                <Button
                  size="xs"
                  variant="ghost"
                  className="h-6 gap-1 rounded-[7px] px-1.5 text-[11px]"
                  data-testid="workflow-toggle-palette-btn"
                  onClick={onTogglePalette}
                >
                  <PanelLeftIcon className="h-3.5 w-3.5" />
                  <span>
                    {tCanvas(locale, 'workflow.canvas.togglePalette', '步骤库', 'Palette')}
                  </span>
                </Button>
              )}

              {!readOnly && (
                <>
                  <Button
                    size="xs"
                    variant="outline"
                    className="h-6 gap-1 rounded-[7px] px-2 text-[11px]"
                    disabled={layouting || nodes.length === 0}
                    data-testid="workflow-auto-layout-btn"
                    onClick={() => void handleAutoLayout()}
                  >
                    <LayoutGridIcon className="h-3.5 w-3.5" />
                    <span>
                      {tCanvas(locale, 'workflow.canvas.autoLayout', '自动排版', 'Auto Layout')}
                    </span>
                  </Button>

                  <div className="mx-0.5 h-4 w-px bg-[var(--rh-border-subtle)]" />

                  <Button
                    size="xs"
                    variant="ghost"
                    className="h-6 w-6 rounded-[7px] p-0"
                    disabled={pastCount === 0}
                    aria-label={tCanvas(locale, 'workflow.canvas.undo', '撤销', 'Undo')}
                    title={`${tCanvas(locale, 'workflow.canvas.undo', '撤销', 'Undo')} (Ctrl+Z)`}
                    data-testid="workflow-undo-btn"
                    onClick={handleUndo}
                  >
                    <Undo2Icon className="h-3.5 w-3.5" />
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    className="h-6 w-6 rounded-[7px] p-0"
                    disabled={futureCount === 0}
                    aria-label={tCanvas(locale, 'workflow.canvas.redo', '重做', 'Redo')}
                    title={`${tCanvas(locale, 'workflow.canvas.redo', '重做', 'Redo')} (Ctrl+Shift+Z)`}
                    data-testid="workflow-redo-btn"
                    onClick={handleRedo}
                  >
                    <Redo2Icon className="h-3.5 w-3.5" />
                  </Button>

                  <Button
                    size="xs"
                    variant="ghost"
                    className="h-6 w-6 rounded-[7px] p-0"
                    disabled={nodes.length === 0}
                    aria-label={tCanvas(locale, 'workflow.canvas.copyNode', '复制节点', 'Copy node')}
                    title={`${tCanvas(locale, 'workflow.canvas.copyNode', '复制节点', 'Copy node')} (Ctrl+C)`}
                    data-testid="workflow-copy-btn"
                    onClick={handleCopy}
                  >
                    <CopyIcon className="h-3.5 w-3.5" />
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    className="h-6 w-6 rounded-[7px] p-0"
                    disabled={!hasClipboard}
                    aria-label={tCanvas(
                      locale,
                      'workflow.canvas.pasteNode',
                      '粘贴节点',
                      'Paste node',
                    )}
                    title={`${tCanvas(locale, 'workflow.canvas.pasteNode', '粘贴节点', 'Paste node')} (Ctrl+V)`}
                    data-testid="workflow-paste-btn"
                    onClick={handlePaste}
                  >
                    <ClipboardPasteIcon className="h-3.5 w-3.5" />
                  </Button>

                  {hasDeletableSelection && (
                    <Button
                      size="xs"
                      variant="ghost"
                      className="h-6 gap-1 rounded-[7px] px-1.5 text-[11px] text-[var(--rh-danger)] hover:bg-[var(--rh-danger-soft)]"
                      aria-label={
                        selectedEdgeId
                          ? tCanvas(locale, 'workflow.canvas.deleteEdge', '删除选中连线', 'Delete edge')
                          : tCanvas(locale, 'workflow.canvas.deleteSelected', '删除选中', 'Delete')
                      }
                      data-testid="workflow-delete-selected-btn"
                      onClick={handleDeleteSelected}
                    >
                      <Trash2Icon className="h-3.5 w-3.5" />
                    </Button>
                  )}

                  <div className="mx-0.5 h-4 w-px bg-[var(--rh-border-subtle)]" />
                </>
              )}

              <Button
                size="xs"
                variant={showMiniMap ? 'outline' : 'ghost'}
                className="h-6 w-6 rounded-[7px] p-0"
                aria-label={tCanvas(locale, 'workflow.canvas.minimap', '缩略图', 'MiniMap')}
                title={tCanvas(locale, 'workflow.canvas.minimap', '缩略图', 'MiniMap')}
                data-testid="workflow-minimap-toggle-btn"
                onClick={() => setShowMiniMap((prev) => !prev)}
              >
                <MapIcon className="h-3.5 w-3.5" />
              </Button>
            </div>
          </Panel>

          {/* Top-Right Status Badges: Replay Indicator + Validation Issues Pill */}
          {(readOnly || validationIssues.length > 0) && (
            <Panel position="top-right" className="m-2.5 flex items-center gap-1.5">
              {readOnly && (
                <Badge variant="primary" data-testid="workflow-replay-readonly-badge">
                  {tCanvas(locale, 'workflow.canvas.replayReadOnly', '运行回放', 'Replay')}
                </Badge>
              )}
              {validationIssues.length > 0 && (
                <button
                  type="button"
                  onClick={focusFirstValidationIssue}
                  data-testid="workflow-validation-pill"
                  className="inline-flex cursor-pointer items-center gap-1 rounded-[10px] border border-[var(--rh-warning-border)] bg-[var(--rh-warning-soft)] px-2.5 py-1 text-[11px] font-medium text-[var(--rh-warning)] shadow-[var(--rh-shadow-card)] hover:opacity-90"
                  title={validationIssues.map((i) => i.message).join('\n')}
                >
                  <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" />
                  <span>
                    {tCanvas(
                      locale,
                      'workflow.canvas.validationIssuesCount',
                      '{{count}} 项待完善',
                      '{{count}} issue(s)',
                      { count: validationIssues.length },
                    )}
                  </span>
                </button>
              )}
            </Panel>
          )}
        </ReactFlow>

        {/* Empty Canvas Guidance */}
        {nodes.length === 0 && (
          <div
            className="pointer-events-none absolute inset-0 flex items-center justify-center p-6"
            data-testid="workflow-canvas-empty"
          >
            <div className="pointer-events-auto flex flex-col items-center gap-2 rounded-[14px] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/92 px-5 py-4 text-center shadow-[var(--rh-shadow-card)] backdrop-blur-sm">
              <p className="text-[12px] text-[var(--rh-text-secondary)]">
                {tCanvas(
                  locale,
                  'workflow.canvas.emptyCanvas',
                  '从步骤库拖入或添加节点开始编排',
                  'Drag or add blocks from the palette to start',
                )}
              </p>
              {onTogglePalette && !readOnly && (
                <Button size="xs" variant="outline" onClick={onTogglePalette}>
                  {tCanvas(locale, 'workflow.canvas.togglePalette', '打开步骤库', 'Open Palette')}
                </Button>
              )}
            </div>
          </div>
        )}
      </div>
    </WorkflowCanvasRuntimeContext.Provider>
  );
}

export function WorkflowCanvas(props: WorkflowCanvasProps): React.ReactElement {
  return (
    <ReactFlowProvider>
      <WorkflowCanvasInner {...props} />
    </ReactFlowProvider>
  );
}
