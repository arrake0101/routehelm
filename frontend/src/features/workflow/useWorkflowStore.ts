import {
  type Connection,
  type EdgeChange,
  EdgeChangeset,
  type NodeChange,
  NodeChangeset,
} from '@xyflow/react';
import { temporal } from 'zundo';
import { create } from 'zustand';
import type {
  BatchStrategy,
  BlockMeta,
  CustomNodeDef,
  Point2D,
  WorkflowDefinition,
  WorkflowNode,
} from '@/lib/workflow-types';
import { type ElkLayoutConfig, layoutWorkflowGraph } from './elkLayout';
import {
  analyzeEdgeCycle,
  BATCH_GROUP_NODE_TYPE,
  BATCH_HEADER_HEIGHT,
  buildFlowEdge,
  createFlowNodeFromBlock,
  createFlowNodeFromCustomNode,
  definitionToFlow,
  ensureBatchBounds,
  estimateNodeSize,
  findContainingBatchGroup,
  flowToDefinition,
  getAbsoluteNodePosition,
  getNodeOutputPorts,
  isValidWorkflowConnection,
  sortFlowNodesParentFirst,
  type WorkflowFlowEdge,
  type WorkflowFlowNode,
} from './flowAdapter';

export interface WorkflowGraphSnapshot {
  nodes: WorkflowFlowNode[];
  edges: WorkflowFlowEdge[];
}

interface ClipboardPayload {
  nodes: WorkflowFlowNode[];
  edges: WorkflowFlowEdge[];
}

export interface WorkflowStoreState {
  workflowId: string;
  nodes: WorkflowFlowNode[];
  edges: WorkflowFlowEdge[];
  selectedNodeId: string;
  selectedEdgeId: string;
  clipboard: ClipboardPayload | null;
  isDirty: boolean;
  layouting: boolean;

  loadDefinition: (def: WorkflowDefinition) => void;
  syncDefinition: (def: WorkflowDefinition, opts?: { recordHistory?: boolean }) => void;
  toDefinition: (base: WorkflowDefinition) => WorkflowDefinition;

  onNodesChange: (changes: NodeChangeset<WorkflowFlowNode> | NodeChange<WorkflowFlowNode>[]) => void;
  onEdgesChange: (changes: EdgeChangeset<WorkflowFlowEdge> | EdgeChange<WorkflowFlowEdge>[]) => void;
  onConnect: (connection: Connection) => boolean;

  beginNodeDrag: () => void;
  commitNodeDrag: (draggedNodeId?: string) => boolean;

  addBlockNode: (
    block: BlockMeta,
    position?: Point2D,
    parentId?: string,
    locale?: string,
  ) => WorkflowFlowNode;
  addCustomNode: (
    def: CustomNodeDef,
    position?: Point2D,
    parentId?: string,
    locale?: string,
  ) => WorkflowFlowNode;
  updateNode: (nodeId: string, patch: Partial<WorkflowNode>) => void;
  updateBatchStrategy: (nodeId: string, strategy: BatchStrategy) => void;
  removeNode: (nodeId: string) => void;
  removeEdge: (edgeId: string) => void;
  removeSelected: () => boolean;

  setSelectedNodeId: (nodeId: string) => void;
  setSelectedEdgeId: (edgeId: string) => void;

  copySelected: () => boolean;
  pasteClipboard: () => WorkflowFlowNode[];

  applyAutoLayout: (config?: ElkLayoutConfig) => Promise<WorkflowFlowNode[]>;
  resetDirty: () => void;
}

let dragOriginSnapshot: WorkflowGraphSnapshot | null = null;
let dragPausedTemporal = false;

function serializeNodeSemantic(n: WorkflowFlowNode): string {
  const raw = n.data.node;
  const w = typeof n.style?.width === 'number' ? Math.round(n.style.width) : raw.width ?? 0;
  const h = typeof n.style?.height === 'number' ? Math.round(n.style.height) : raw.height ?? 0;
  return JSON.stringify({
    id: n.id,
    type: n.type,
    x: Math.round(n.position.x),
    y: Math.round(n.position.y),
    p: n.parentId ?? '',
    w,
    h,
    node: {
      type: raw.type,
      customNodeId: raw.customNodeId ?? '',
      label: raw.label,
      target: raw.target,
      config: raw.config,
      concurrencyKey: raw.concurrencyKey ?? '',
      concurrencyLimit: raw.concurrencyLimit ?? 0,
      ruleSummary: raw.ruleSummary ?? '',
      policy: raw.policy ?? null,
    },
  });
}

function serializeEdgeSemantic(e: WorkflowFlowEdge): string {
  return `${e.id}|${e.source}|${e.sourceHandle ?? 'out'}|${e.target}|${e.targetHandle ?? 'in'}|${typeof e.label === 'string' ? e.label : ''}`;
}

function areGraphSnapshotsEqual(
  past: WorkflowGraphSnapshot,
  curr: WorkflowGraphSnapshot,
): boolean {
  if (past.nodes === curr.nodes && past.edges === curr.edges) return true;
  if (past.nodes.length !== curr.nodes.length || past.edges.length !== curr.edges.length) {
    return false;
  }
  for (let i = 0; i < past.nodes.length; i++) {
    if (past.nodes[i] === curr.nodes[i]) continue;
    if (serializeNodeSemantic(past.nodes[i]) !== serializeNodeSemantic(curr.nodes[i])) {
      return false;
    }
  }
  for (let i = 0; i < past.edges.length; i++) {
    if (past.edges[i] === curr.edges[i]) continue;
    if (serializeEdgeSemantic(past.edges[i]) !== serializeEdgeSemantic(curr.edges[i])) {
      return false;
    }
  }
  return true;
}

function syncNodePositionIntoData(nodes: WorkflowFlowNode[]): WorkflowFlowNode[] {
  let changed = false;
  const next = nodes.map((n) => {
    const rx = Math.round(n.position.x);
    const ry = Math.round(n.position.y);
    const isBatch = n.type === BATCH_GROUP_NODE_TYPE;
    const rawW =
      typeof n.width === 'number'
        ? Math.round(n.width)
        : typeof n.style?.width === 'number'
          ? Math.round(n.style.width)
          : n.data.node.width;
    const rawH =
      typeof n.height === 'number'
        ? Math.round(n.height)
        : typeof n.style?.height === 'number'
          ? Math.round(n.style.height)
          : n.data.node.height;
    const sizeChanged =
      isBatch && (rawW !== n.data.node.width || rawH !== n.data.node.height);

    if (n.data.node.position.x === rx && n.data.node.position.y === ry && !sizeChanged) {
      return n;
    }
    changed = true;
    return {
      ...n,
      ...(sizeChanged
        ? {
            style: {
              ...(n.style ?? {}),
              ...(typeof rawW === 'number' ? { width: rawW } : {}),
              ...(typeof rawH === 'number' ? { height: rawH } : {}),
            },
          }
        : {}),
      data: {
        ...n.data,
        node: {
          ...n.data.node,
          position: { x: rx, y: ry },
          ...(sizeChanged && typeof rawW === 'number' ? { width: rawW } : {}),
          ...(sizeChanged && typeof rawH === 'number' ? { height: rawH } : {}),
        },
      },
    };
  });
  return changed ? next : nodes;
}

function preserveNodeRuntimeFields(
  incoming: WorkflowFlowNode[],
  existing: WorkflowFlowNode[],
): WorkflowFlowNode[] {
  const existingById = new Map(existing.map((n) => [n.id, n]));
  return incoming.map((node) => {
    const prev = existingById.get(node.id);
    if (!prev) return node;
    return {
      ...node,
      ...(prev.measured ? { measured: prev.measured } : {}),
      ...(typeof prev.selected === 'boolean' ? { selected: prev.selected } : {}),
    };
  });
}

function removeParentId(node: WorkflowNode): WorkflowNode {
  if (!('parentId' in node)) return node;
  const copy = { ...node };
  delete copy.parentId;
  return copy;
}

export const useWorkflowStore = create<WorkflowStoreState>()(
  temporal(
    (set, get) => ({
      workflowId: '',
      nodes: [],
      edges: [],
      selectedNodeId: '',
      selectedEdgeId: '',
      clipboard: null,
      isDirty: false,
      layouting: false,

      loadDefinition: (def) => {
        const temporalApi = useWorkflowStore.temporal.getState();
        const wasTracking = temporalApi.isTracking;
        temporalApi.pause();
        try {
          const { nodes, edges } = definitionToFlow(def);
          const currentSelected = get().selectedNodeId;
          const nextSelected =
            nodes.some((n) => n.id === currentSelected) ? currentSelected : (nodes[0]?.id ?? '');
          set({
            workflowId: def.id,
            nodes,
            edges,
            selectedNodeId: nextSelected,
            selectedEdgeId: '',
            isDirty: false,
          });
          temporalApi.clear();
        } finally {
          dragOriginSnapshot = null;
          dragPausedTemporal = false;
          if (wasTracking) temporalApi.resume();
        }
      },

      syncDefinition: (def, opts) => {
        const state = get();
        if (def.id !== state.workflowId) {
          state.loadDefinition(def);
          return;
        }
        const recordHistory = opts?.recordHistory !== false;
        const temporalApi = useWorkflowStore.temporal.getState();
        const shouldPause = !recordHistory && temporalApi.isTracking;
        if (shouldPause) temporalApi.pause();
        try {
          const { nodes: rawNodes, edges } = definitionToFlow(def);
          const nodes = preserveNodeRuntimeFields(rawNodes, state.nodes);
          const nextSelected = nodes.some((n) => n.id === state.selectedNodeId)
            ? state.selectedNodeId
            : (nodes[0]?.id ?? '');
          set({
            nodes,
            edges,
            selectedNodeId: nextSelected,
          });
        } finally {
          if (shouldPause) temporalApi.resume();
        }
      },

      toDefinition: (base) => {
        const { nodes, edges } = get();
        return flowToDefinition(base, nodes, edges);
      },

      onNodesChange: (inputChanges) => {
        const changeset =
          inputChanges instanceof NodeChangeset
            ? inputChanges
            : new NodeChangeset<WorkflowFlowNode>(inputChanges);
        if (changeset.isEmpty()) return;
        const changes = changeset.toArray();
        const prev = get();
        const nextRaw = changeset.applyTo(prev.nodes);
        const nextSynced = syncNodePositionIntoData(nextRaw);
        const hasSemanticChange = changes.some(
          (c) =>
            c.type === 'remove' ||
            c.type === 'add' ||
            c.type === 'replace' ||
            (c.type === 'position' && !c.dragging),
        );
        const removedIds = new Set(
          changes.filter((c) => c.type === 'remove').map((c) => c.id),
        );

        let finalNodes = nextSynced;
        let finalEdges = prev.edges;
        if (removedIds.size > 0) {
          // Unparent surviving children of removed batch containers to preserve their scripts
          const prevMap = new Map(prev.nodes.map((n) => [n.id, n]));
          finalNodes = finalNodes.map((n) => {
            if (!n.parentId || !removedIds.has(n.parentId)) return n;
            const absPos = getAbsoluteNodePosition(n, prevMap);
            return {
              ...n,
              parentId: undefined,
              position: { x: Math.round(absPos.x), y: Math.round(absPos.y) },
              data: {
                ...n.data,
                node: {
                  ...removeParentId(n.data.node),
                  position: { x: Math.round(absPos.x), y: Math.round(absPos.y) },
                },
              },
            };
          });
          finalNodes = sortFlowNodesParentFirst(finalNodes);
          finalEdges = prev.edges.filter(
            (e) => !removedIds.has(e.source) && !removedIds.has(e.target),
          );
        }

        let nextSelectedNodeId = prev.selectedNodeId;
        for (const c of changes) {
          if (c.type === 'select' && c.selected) {
            nextSelectedNodeId = c.id;
          }
        }
        if (nextSelectedNodeId && !finalNodes.some((n) => n.id === nextSelectedNodeId)) {
          nextSelectedNodeId = finalNodes[0]?.id ?? '';
        }

        set({
          nodes: finalNodes,
          edges: finalEdges,
          selectedNodeId: nextSelectedNodeId,
          ...(hasSemanticChange ? { isDirty: true } : {}),
        });
      },

      onEdgesChange: (inputChanges) => {
        const changeset =
          inputChanges instanceof EdgeChangeset
            ? inputChanges
            : new EdgeChangeset<WorkflowFlowEdge>(inputChanges);
        if (changeset.isEmpty()) return;
        const changes = changeset.toArray();
        const prev = get();
        const nextEdges = changeset.applyTo(prev.edges);
        const hasSemanticChange = changes.some(
          (c) => c.type === 'remove' || c.type === 'add' || c.type === 'replace',
        );
        let nextSelectedEdgeId = prev.selectedEdgeId;
        for (const c of changes) {
          if (c.type === 'select') {
            if (c.selected) {
              nextSelectedEdgeId = c.id;
            } else if (nextSelectedEdgeId === c.id) {
              nextSelectedEdgeId = '';
            }
          }
        }
        if (nextSelectedEdgeId && !nextEdges.some((e: WorkflowFlowEdge) => e.id === nextSelectedEdgeId)) {
          nextSelectedEdgeId = '';
        }

        set({
          edges: nextEdges,
          selectedEdgeId: nextSelectedEdgeId,
          ...(hasSemanticChange ? { isDirty: true } : {}),
        });
      },

      onConnect: (connection) => {
        const { nodes, edges } = get();
        if (!isValidWorkflowConnection(connection, nodes, edges)) {
          return false;
        }
        const sourceId = connection.source!;
        const targetId = connection.target!;
        const sourceNode = nodes.find((n) => n.id === sourceId);
        const defaultPort = sourceNode
          ? (getNodeOutputPorts(sourceNode.data.node)[0]?.id ?? 'out')
          : 'out';
        const sourceHandle = connection.sourceHandle || defaultPort;
        const targetHandle = connection.targetHandle || 'in';

        const { createsCycle, hasAiStepInCycle } = analyzeEdgeCycle(
          nodes,
          edges,
          sourceId,
          targetId,
        );
        const edgeId = `e_${sourceId}_${sourceHandle}_${targetId}_${Date.now().toString(36)}`;
        const newEdge = buildFlowEdge(
          {
            id: edgeId,
            source: sourceId,
            sourceHandle,
            target: targetId,
            ...(targetHandle !== 'in' ? { targetHandle } : {}),
          },
          createsCycle && hasAiStepInCycle,
        );

        set({
          edges: [...edges, newEdge],
          selectedEdgeId: edgeId,
          isDirty: true,
        });
        return true;
      },

      beginNodeDrag: () => {
        const { nodes, edges } = get();
        dragOriginSnapshot = { nodes, edges };
        const temporalApi = useWorkflowStore.temporal.getState();
        if (temporalApi.isTracking) {
          temporalApi.pause();
          dragPausedTemporal = true;
        }
      },

      commitNodeDrag: (draggedNodeId) => {
        const temporalApi = useWorkflowStore.temporal.getState();
        const origin = dragOriginSnapshot;
        dragOriginSnapshot = null;

        const current = get();
        let finalNodes = syncNodePositionIntoData(current.nodes);
        let finalEdges = current.edges;

        // Support dragging non-batch nodes into or out of a logic.batch group container
        if (draggedNodeId) {
          const nodeMap = new Map(finalNodes.map((n) => [n.id, n]));
          const dragged = nodeMap.get(draggedNodeId);
          if (dragged && dragged.type !== BATCH_GROUP_NODE_TYPE) {
            const absPos = getAbsoluteNodePosition(dragged, nodeMap);
            const size = estimateNodeSize(dragged);
            const center = {
              x: absPos.x + size.width / 2,
              y: absPos.y + size.height / 2,
            };
            const targetGroup = findContainingBatchGroup(center, finalNodes, dragged.id);
            const nextParentId = targetGroup?.id;

            if (nextParentId !== dragged.parentId) {
              const nextPos: Point2D = targetGroup
                ? {
                    x: Math.max(16, Math.round(absPos.x - targetGroup.position.x)),
                    y: Math.max(BATCH_HEADER_HEIGHT, Math.round(absPos.y - targetGroup.position.y)),
                  }
                : {
                    x: Math.round(absPos.x),
                    y: Math.round(absPos.y),
                  };

              finalNodes = finalNodes.map((n) => {
                if (n.id !== dragged.id) return n;
                const updatedInner = nextParentId
                  ? { ...n.data.node, parentId: nextParentId, position: nextPos }
                  : { ...removeParentId(n.data.node), position: nextPos };
                return {
                  ...n,
                  parentId: nextParentId,
                  position: nextPos,
                  data: {
                    ...n.data,
                    node: updatedInner,
                  },
                };
              });

              // Drop edges that would illegally cross the batch boundary after reparenting
              const updatedMap = new Map(finalNodes.map((n) => [n.id, n]));
              finalEdges = finalEdges.filter((e) => {
                const src = updatedMap.get(e.source);
                const dst = updatedMap.get(e.target);
                if (!src || !dst) return false;
                return (src.parentId ?? '') === (dst.parentId ?? '');
              });
            }
          }
        }

        finalNodes = ensureBatchBounds(finalNodes);

        if (!origin) {
          if (dragPausedTemporal) {
            temporalApi.resume();
            dragPausedTemporal = false;
          }
          set({ nodes: finalNodes, edges: finalEdges, isDirty: true });
          return true;
        }

        const didChange = !areGraphSnapshotsEqual(origin, {
          nodes: finalNodes,
          edges: finalEdges,
        });

        if (!didChange) {
          if (dragPausedTemporal) {
            temporalApi.resume();
            dragPausedTemporal = false;
          }
          return false;
        }

        // Restore pre-drag state silently, resume temporal, then commit final state so Undo is 1 step
        set({ nodes: origin.nodes, edges: origin.edges });
        if (dragPausedTemporal) {
          temporalApi.resume();
          dragPausedTemporal = false;
        }
        set({
          nodes: finalNodes,
          edges: finalEdges,
          isDirty: true,
        });
        return true;
      },

      addBlockNode: (block, position, parentId, locale) => {
        const prev = get();
        const created = createFlowNodeFromBlock(block, prev.nodes, {
          position,
          parentId,
          locale,
        });
        const nextNodes = ensureBatchBounds([
          ...prev.nodes.map((n) => (n.selected ? { ...n, selected: false } : n)),
          { ...created, selected: true },
        ]);
        set({
          nodes: nextNodes,
          selectedNodeId: created.id,
          selectedEdgeId: '',
          isDirty: true,
        });
        return created;
      },

      addCustomNode: (def, position, parentId, locale) => {
        const prev = get();
        const created = createFlowNodeFromCustomNode(def, prev.nodes, {
          position,
          parentId,
          locale,
        });
        const nextNodes = ensureBatchBounds([
          ...prev.nodes.map((n) => (n.selected ? { ...n, selected: false } : n)),
          { ...created, selected: true },
        ]);
        set({
          nodes: nextNodes,
          selectedNodeId: created.id,
          selectedEdgeId: '',
          isDirty: true,
        });
        return created;
      },

      updateNode: (nodeId, patch) => {
        const prev = get();
        let touched = false;
        let reparented = false;
        const prevMap = new Map(prev.nodes.map((n) => [n.id, n]));
        const hasParentPatch = 'parentId' in patch;

        const updatedNodes = prev.nodes.map((fn) => {
          if (fn.id !== nodeId) return fn;
          touched = true;
          const nextParentId = hasParentPatch
            ? patch.parentId || undefined
            : fn.parentId;
          const parentChanged = hasParentPatch && nextParentId !== fn.parentId;
          let nextPos = patch.position
            ? { x: Math.round(patch.position.x), y: Math.round(patch.position.y) }
            : fn.data.node.position;

          if (parentChanged) {
            reparented = true;
            const absPos = getAbsoluteNodePosition(fn, prevMap);
            if (nextParentId) {
              const targetGroup = prevMap.get(nextParentId);
              nextPos = targetGroup
                ? {
                    x: Math.max(16, Math.round(absPos.x - targetGroup.position.x)),
                    y: Math.max(BATCH_HEADER_HEIGHT, Math.round(absPos.y - targetGroup.position.y)),
                  }
                : { x: 24, y: BATCH_HEADER_HEIGHT + 16 };
            } else {
              nextPos = { x: Math.round(absPos.x), y: Math.round(absPos.y) };
            }
          }

          const baseInner: WorkflowNode = nextParentId
            ? { ...fn.data.node, ...patch, parentId: nextParentId }
            : removeParentId({ ...fn.data.node, ...patch });

          const mergedNode: WorkflowNode = {
            ...baseInner,
            id: fn.id,
            position: nextPos,
            config: patch.config ? { ...patch.config } : fn.data.node.config,
          };

          const nextStyle =
            fn.type === BATCH_GROUP_NODE_TYPE &&
            (typeof patch.width === 'number' || typeof patch.height === 'number')
              ? {
                  ...(fn.style ?? {}),
                  ...(typeof patch.width === 'number' ? { width: Math.round(patch.width) } : {}),
                  ...(typeof patch.height === 'number' ? { height: Math.round(patch.height) } : {}),
                }
              : fn.style;

          return {
            ...fn,
            position: mergedNode.position,
            parentId: nextParentId,
            ...(nextStyle ? { style: nextStyle } : {}),
            data: {
              ...fn.data,
              node: mergedNode,
            },
          };
        });

        if (!touched) return;
        let nextEdges = prev.edges;
        if (reparented) {
          const updatedMap = new Map(updatedNodes.map((n) => [n.id, n]));
          nextEdges = prev.edges.filter((e) => {
            const src = updatedMap.get(e.source);
            const dst = updatedMap.get(e.target);
            if (!src || !dst) return false;
            return (src.parentId ?? '') === (dst.parentId ?? '');
          });
        }
        set({
          nodes: ensureBatchBounds(updatedNodes),
          edges: nextEdges,
          isDirty: true,
        });
      },

      updateBatchStrategy: (nodeId, strategy) => {
        const target = get().nodes.find((n) => n.id === nodeId);
        if (!target || target.type !== BATCH_GROUP_NODE_TYPE) return;
        get().updateNode(nodeId, {
          config: {
            ...target.data.node.config,
            strategy,
          },
        });
      },

      removeNode: (nodeId) => {
        const prev = get();
        if (!prev.nodes.some((n) => n.id === nodeId)) return;
        const prevMap = new Map(prev.nodes.map((n) => [n.id, n]));
        const remaining = prev.nodes
          .filter((n) => n.id !== nodeId)
          .map((n) => {
            if (n.parentId !== nodeId) return n;
            const absPos = getAbsoluteNodePosition(n, prevMap);
            return {
              ...n,
              parentId: undefined,
              position: { x: Math.round(absPos.x), y: Math.round(absPos.y) },
              data: {
                ...n.data,
                node: {
                  ...removeParentId(n.data.node),
                  position: { x: Math.round(absPos.x), y: Math.round(absPos.y) },
                },
              },
            };
          });

        const nextNodes = sortFlowNodesParentFirst(remaining);
        const nextEdges = prev.edges.filter((e) => e.source !== nodeId && e.target !== nodeId);
        const nextSelected =
          prev.selectedNodeId === nodeId ? (nextNodes[0]?.id ?? '') : prev.selectedNodeId;

        set({
          nodes: nextNodes,
          edges: nextEdges,
          selectedNodeId: nextSelected,
          isDirty: true,
        });
      },

      removeEdge: (edgeId) => {
        const prev = get();
        if (!prev.edges.some((e) => e.id === edgeId)) return;
        set({
          edges: prev.edges.filter((e) => e.id !== edgeId),
          selectedEdgeId: prev.selectedEdgeId === edgeId ? '' : prev.selectedEdgeId,
          isDirty: true,
        });
      },

      removeSelected: () => {
        const prev = get();
        const selectedEdgeIds = new Set(
          prev.edges.filter((e) => e.selected).map((e) => e.id),
        );
        if (prev.selectedEdgeId) selectedEdgeIds.add(prev.selectedEdgeId);

        const selectedNodeIds = new Set(
          prev.nodes.filter((n) => n.selected).map((n) => n.id),
        );

        // If an edge is explicitly selected and no nodes are explicitly multi-selected, delete edges first
        if (selectedEdgeIds.size > 0 && selectedNodeIds.size === 0) {
          set({
            edges: prev.edges.filter((e) => !selectedEdgeIds.has(e.id)),
            selectedEdgeId: '',
            isDirty: true,
          });
          return true;
        }

        if (selectedNodeIds.size === 0 && prev.selectedNodeId) {
          selectedNodeIds.add(prev.selectedNodeId);
        }
        if (selectedNodeIds.size === 0 && selectedEdgeIds.size === 0) {
          return false;
        }

        const prevMap = new Map(prev.nodes.map((n) => [n.id, n]));
        const nextNodes = sortFlowNodesParentFirst(
          prev.nodes
            .filter((n) => !selectedNodeIds.has(n.id))
            .map((n) => {
              if (!n.parentId || !selectedNodeIds.has(n.parentId)) return n;
              const absPos = getAbsoluteNodePosition(n, prevMap);
              return {
                ...n,
                parentId: undefined,
                position: { x: Math.round(absPos.x), y: Math.round(absPos.y) },
                data: {
                  ...n.data,
                  node: {
                    ...removeParentId(n.data.node),
                    position: { x: Math.round(absPos.x), y: Math.round(absPos.y) },
                  },
                },
              };
            }),
        );
        const nextEdges = prev.edges.filter(
          (e) =>
            !selectedEdgeIds.has(e.id) &&
            !selectedNodeIds.has(e.source) &&
            !selectedNodeIds.has(e.target),
        );

        set({
          nodes: nextNodes,
          edges: nextEdges,
          selectedNodeId: nextNodes.some((n) => n.id === prev.selectedNodeId)
            ? prev.selectedNodeId
            : (nextNodes[0]?.id ?? ''),
          selectedEdgeId: '',
          isDirty: true,
        });
        return true;
      },

      setSelectedNodeId: (nodeId) => {
        const prev = get();
        const nextNodes = prev.nodes.map((n) => {
          const shouldSelect = n.id === nodeId;
          return Boolean(n.selected) === shouldSelect ? n : { ...n, selected: shouldSelect };
        });
        set({
          nodes: nextNodes,
          selectedNodeId: nodeId,
          ...(nodeId ? { selectedEdgeId: '' } : {}),
        });
      },

      setSelectedEdgeId: (edgeId) => {
        const prev = get();
        const nextEdges = prev.edges.map((e) => {
          const shouldSelect = e.id === edgeId;
          return Boolean(e.selected) === shouldSelect ? e : { ...e, selected: shouldSelect };
        });
        set({
          edges: nextEdges,
          selectedEdgeId: edgeId,
        });
      },

      copySelected: () => {
        const { nodes, edges, selectedNodeId } = get();
        let chosen = nodes.filter((n) => n.selected);
        if (chosen.length === 0 && selectedNodeId) {
          const found = nodes.find((n) => n.id === selectedNodeId);
          if (found) chosen = [found];
        }
        if (chosen.length === 0) return false;

        // If a batch group is copied, automatically include its child nodes too
        const chosenIds = new Set(chosen.map((n) => n.id));
        for (const n of nodes) {
          if (n.parentId && chosenIds.has(n.parentId)) {
            chosenIds.add(n.id);
          }
        }
        const copiedNodes = sortFlowNodesParentFirst(
          nodes.filter((n) => chosenIds.has(n.id)),
        ).map((n) => JSON.parse(JSON.stringify(n)) as WorkflowFlowNode);

        const copiedEdges = edges
          .filter((e) => chosenIds.has(e.source) && chosenIds.has(e.target))
          .map((e) => JSON.parse(JSON.stringify(e)) as WorkflowFlowEdge);

        set({ clipboard: { nodes: copiedNodes, edges: copiedEdges } });
        return true;
      },

      pasteClipboard: () => {
        const { clipboard, nodes, edges } = get();
        if (!clipboard || clipboard.nodes.length === 0) return [];

        const existingIds = new Set(nodes.map((n) => n.id));
        const idMap = new Map<string, string>();

        for (const src of clipboard.nodes) {
          const base = src.id.replace(/_copy_\d+$/, '');
          let seq = 1;
          let candidate = `${base}_copy_${seq}`;
          while (existingIds.has(candidate)) {
            seq += 1;
            candidate = `${base}_copy_${seq}`;
          }
          existingIds.add(candidate);
          idMap.set(src.id, candidate);
        }

        const pastedNodes: WorkflowFlowNode[] = clipboard.nodes.map((src) => {
          const newId = idMap.get(src.id)!;
          const mappedParentId = src.parentId
            ? (idMap.get(src.parentId) ??
              (nodes.some((n) => n.id === src.parentId && n.type === BATCH_GROUP_NODE_TYPE)
                ? src.parentId
                : undefined))
            : undefined;
          const offset = mappedParentId && idMap.has(src.parentId ?? '') ? 0 : 40;
          const pos = {
            x: Math.round(src.position.x + offset),
            y: Math.round(src.position.y + offset),
          };
          const clonedInner: WorkflowNode = {
            ...(JSON.parse(JSON.stringify(src.data.node)) as WorkflowNode),
            id: newId,
            position: pos,
            ...(mappedParentId ? { parentId: mappedParentId } : {}),
          };
          if (!mappedParentId) {
            delete clonedInner.parentId;
          }

          return {
            ...src,
            id: newId,
            position: pos,
            parentId: mappedParentId,
            selected: true,
            data: {
              ...src.data,
              node: clonedInner,
            },
          };
        });

        const pastedEdges: WorkflowFlowEdge[] = [];
        clipboard.edges.forEach((e, idx) => {
          const newSource = idMap.get(e.source);
          const newTarget = idMap.get(e.target);
          if (!newSource || !newTarget) return;
          pastedEdges.push({
            ...e,
            id: `e_paste_${newSource}_${newTarget}_${Date.now().toString(36)}_${idx}`,
            source: newSource,
            target: newTarget,
            selected: false,
          });
        });

        const clearedExisting = nodes.map((n) => (n.selected ? { ...n, selected: false } : n));
        const nextNodes = ensureBatchBounds([...clearedExisting, ...pastedNodes]);

        set({
          nodes: nextNodes,
          edges: [...edges, ...pastedEdges],
          selectedNodeId: pastedNodes[0]?.id ?? get().selectedNodeId,
          selectedEdgeId: '',
          isDirty: true,
        });

        return pastedNodes;
      },

      applyAutoLayout: async (config) => {
        const { nodes, edges } = get();
        if (nodes.length === 0) return [];
        set({ layouting: true });
        try {
          const laidOut = await layoutWorkflowGraph(nodes, edges, config);
          set({
            nodes: laidOut,
            isDirty: true,
            layouting: false,
          });
          return laidOut;
        } catch {
          set({ layouting: false });
          return get().nodes;
        }
      },

      resetDirty: () => set({ isDirty: false }),
    }),
    {
      partialize: (state): WorkflowGraphSnapshot => ({
        nodes: state.nodes,
        edges: state.edges,
      }),
      equality: areGraphSnapshotsEqual,
      limit: 50,
    },
  ),
);
