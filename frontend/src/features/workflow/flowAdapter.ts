import type { Connection, Edge, Node } from '@xyflow/react';
import type { ButtonEdgeData, ButtonEdgeTone } from '@/components/ui/flow';
import {
  ATOMIC_BLOCKS,
  CUSTOM_NODE_BLOCK_META,
  CUSTOM_NODE_DRAG_MIME,
  CUSTOM_NODE_TYPE,
  type BlockMeta,
  type BranchCase,
  type CustomNodeDef,
  createDefaultNodeConfig,
  defaultPortsForNodeType,
  defaultTargetForNodeType,
  normalizeWorkflowDefinition,
  type Point2D,
  type WorkflowDefinition,
  type WorkflowEdge,
  type WorkflowInputField,
  type WorkflowNode,
} from '@/lib/workflow-types';

export const BLOCK_NODE_WIDTH = 272;
export const BLOCK_NODE_HEIGHT = 132;
export const BATCH_MIN_WIDTH = 380;
export const BATCH_MIN_HEIGHT = 240;
export const BATCH_HEADER_HEIGHT = 60;
export const BATCH_PADDING_X = 28;
export const BATCH_PADDING_BOTTOM = 28;

export const WORKFLOW_BLOCK_NODE_TYPE = 'workflowBlock' as const;
export const BATCH_GROUP_NODE_TYPE = 'batchGroup' as const;
export const BUTTON_EDGE_TYPE = 'button' as const;

export const BLOCK_DRAG_MIME = 'application/routehelm-block';
export const BLOCK_DRAG_MIME_LEGACY = 'application/x-routehelm-block';
export { CUSTOM_NODE_DRAG_MIME };

export type PortTone = 'default' | 'success' | 'danger' | 'warning' | 'agent';

export interface WorkflowPortDescriptor {
  id: string;
  label?: string;
  tone: PortTone;
}

export interface WorkflowFlowNodeData extends Record<string, unknown> {
  node: WorkflowNode;
}

export type WorkflowBlockFlowNode = Node<WorkflowFlowNodeData, typeof WORKFLOW_BLOCK_NODE_TYPE>;
export type BatchGroupFlowNode = Node<WorkflowFlowNodeData, typeof BATCH_GROUP_NODE_TYPE>;
export type WorkflowFlowNode = WorkflowBlockFlowNode | BatchGroupFlowNode;

export interface WorkflowFlowEdgeData extends ButtonEdgeData {
  sourceHandle?: string;
  targetHandle?: string;
  isLoopBack?: boolean;
  tone?: ButtonEdgeTone;
}

export type WorkflowFlowEdge = Edge<WorkflowFlowEdgeData>;

export function sanitizeFinitePoint(
  pt: Partial<Point2D> | null | undefined,
  fallback: Point2D = { x: 160, y: 120 },
): Point2D {
  const x = typeof pt?.x === 'number' && Number.isFinite(pt.x) ? Math.round(pt.x) : fallback.x;
  const y = typeof pt?.y === 'number' && Number.isFinite(pt.y) ? Math.round(pt.y) : fallback.y;
  return { x, y };
}

export function isBatchNodeType(type: string): boolean {
  return type === 'logic.batch';
}

export function isTriggerNodeType(type: string): boolean {
  return type === 'trigger.form' || type === 'trigger.cron' || type.startsWith('trg_');
}

export function nodeHasInputPort(type: string): boolean {
  return !isTriggerNodeType(type);
}

export function portToneForId(portId: string, nodeType?: string): PortTone {
  const id = portId.toLowerCase();
  if (id === 'error' || id === 'fail' || id === 'rejected') return 'danger';
  if (id === 'pass' || id === 'clean' || id === 'approved') return 'success';
  if (id === 'default') return 'warning';
  if (nodeType === 'ai.step') return 'agent';
  return 'default';
}

export function getNodeOutputPorts(
  node: Pick<WorkflowNode, 'type' | 'config'>,
  blockMeta?: BlockMeta,
): WorkflowPortDescriptor[] {
  if (node.type === 'output.artifact') {
    return [];
  }
  if (node.type === 'logic.branch') {
    const rawCases = Array.isArray(node.config?.cases) ? (node.config.cases as BranchCase[]) : [];
    const seen = new Set<string>();
    const out: WorkflowPortDescriptor[] = [];
    for (const c of rawCases) {
      const id = (c?.port || '').trim();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      out.push({
        id,
        label: (c.label || '').trim() || undefined,
        tone: portToneForId(id, node.type),
      });
    }
    if (out.length === 0) {
      seen.add('pass');
      out.push({ id: 'pass', tone: 'success' });
    }
    if (!seen.has('default')) {
      out.push({ id: 'default', tone: 'warning' });
    }
    return out;
  }

  const rawPorts =
    blockMeta && blockMeta.ports.length > 0
      ? blockMeta.ports
      : defaultPortsForNodeType(node.type, node.config);

  return rawPorts.map((id) => ({
    id,
    tone: portToneForId(id, node.type),
  }));
}

export function estimateNodeSize(node: WorkflowFlowNode): { width: number; height: number } {
  const measuredW = node.measured?.width;
  const measuredH = node.measured?.height;
  const styleW = typeof node.style?.width === 'number' ? node.style.width : undefined;
  const styleH = typeof node.style?.height === 'number' ? node.style.height : undefined;
  const explicitW = typeof node.width === 'number' ? node.width : undefined;
  const explicitH = typeof node.height === 'number' ? node.height : undefined;

  if (node.type === BATCH_GROUP_NODE_TYPE) {
    return {
      width: Math.max(BATCH_MIN_WIDTH, measuredW ?? styleW ?? explicitW ?? BATCH_MIN_WIDTH),
      height: Math.max(BATCH_MIN_HEIGHT, measuredH ?? styleH ?? explicitH ?? BATCH_MIN_HEIGHT),
    };
  }

  const ports = getNodeOutputPorts(node.data.node);
  const minHeight = BLOCK_NODE_HEIGHT + Math.max(0, ports.length - 1) * 26;
  return {
    width: measuredW ?? styleW ?? explicitW ?? BLOCK_NODE_WIDTH,
    height: Math.max(minHeight, measuredH ?? styleH ?? explicitH ?? minHeight),
  };
}

/** React Flow requires parent group nodes to appear BEFORE their children in the nodes array. */
export function sortFlowNodesParentFirst(nodes: WorkflowFlowNode[]): WorkflowFlowNode[] {
  const batchIds = new Set(
    nodes.filter((n) => n.type === BATCH_GROUP_NODE_TYPE).map((n) => n.id),
  );
  const topLevel: WorkflowFlowNode[] = [];
  const children: WorkflowFlowNode[] = [];

  for (const node of nodes) {
    const validParentId =
      node.type !== BATCH_GROUP_NODE_TYPE && node.parentId && batchIds.has(node.parentId)
        ? node.parentId
        : undefined;

    const normalized: WorkflowFlowNode =
      validParentId === node.parentId && validParentId === node.data.node.parentId
        ? node
        : {
            ...node,
            parentId: validParentId,
            data: {
              ...node.data,
              node: validParentId
                ? { ...node.data.node, parentId: validParentId }
                : omitParentId(node.data.node),
            },
          };

    if (validParentId) {
      children.push(normalized);
    } else {
      topLevel.push(normalized);
    }
  }

  return [...topLevel, ...children];
}

function omitParentId(node: WorkflowNode): WorkflowNode {
  if (!('parentId' in node)) return node;
  const copy = { ...node };
  delete copy.parentId;
  return copy;
}

/** Ensure every batch group container is large enough to enclose all its child nodes. */
export function ensureBatchBounds(nodes: WorkflowFlowNode[]): WorkflowFlowNode[] {
  const ordered = sortFlowNodesParentFirst(nodes);
  const childrenByParent = new Map<string, WorkflowFlowNode[]>();
  const clampedNodes = ordered.map((node) => {
    if (!node.parentId) return node;
    const clampedX = Math.max(16, Math.round(node.position.x));
    const clampedY = Math.max(BATCH_HEADER_HEIGHT, Math.round(node.position.y));
    const updated =
      clampedX === node.position.x && clampedY === node.position.y
        ? node
        : {
            ...node,
            position: { x: clampedX, y: clampedY },
            data: {
              ...node.data,
              node: {
                ...node.data.node,
                position: { x: clampedX, y: clampedY },
              },
            },
          };
    const list = childrenByParent.get(node.parentId) ?? [];
    list.push(updated);
    childrenByParent.set(node.parentId, list);
    return updated;
  });

  return clampedNodes.map((node) => {
    if (node.type !== BATCH_GROUP_NODE_TYPE) return node;
    const kids = childrenByParent.get(node.id) ?? [];
    const current = estimateNodeSize(node);
    let requiredW = Math.max(BATCH_MIN_WIDTH, current.width);
    let requiredH = Math.max(BATCH_MIN_HEIGHT, current.height);

    for (const child of kids) {
      const cSize = estimateNodeSize(child);
      requiredW = Math.max(requiredW, Math.round(child.position.x + cSize.width + BATCH_PADDING_X));
      requiredH = Math.max(
        requiredH,
        Math.round(child.position.y + cSize.height + BATCH_PADDING_BOTTOM),
      );
    }

    const prevW = typeof node.style?.width === 'number' ? node.style.width : node.data.node.width;
    const prevH = typeof node.style?.height === 'number' ? node.style.height : node.data.node.height;
    if (prevW === requiredW && prevH === requiredH) {
      return node;
    }

    return {
      ...node,
      style: {
        ...(node.style ?? {}),
        width: requiredW,
        height: requiredH,
      },
      data: {
        ...node.data,
        node: {
          ...node.data.node,
          width: requiredW,
          height: requiredH,
        },
      },
    };
  });
}

export function getAbsoluteNodePosition(
  node: WorkflowFlowNode,
  nodeMap: Map<string, WorkflowFlowNode>,
): Point2D {
  if (!node.parentId) {
    return { x: node.position.x, y: node.position.y };
  }
  const parent = nodeMap.get(node.parentId);
  if (!parent) {
    return { x: node.position.x, y: node.position.y };
  }
  return {
    x: parent.position.x + node.position.x,
    y: parent.position.y + node.position.y,
  };
}

export function findContainingBatchGroup(
  absPoint: Point2D,
  nodes: WorkflowFlowNode[],
  excludeNodeId?: string,
): BatchGroupFlowNode | null {
  for (const candidate of nodes) {
    if (candidate.type !== BATCH_GROUP_NODE_TYPE) continue;
    if (excludeNodeId && candidate.id === excludeNodeId) continue;
    const { width, height } = estimateNodeSize(candidate);
    const left = candidate.position.x;
    const top = candidate.position.y;
    if (
      absPoint.x >= left &&
      absPoint.x <= left + width &&
      absPoint.y >= top &&
      absPoint.y <= top + height
    ) {
      return candidate;
    }
  }
  return null;
}

/**
 * Determine whether adding an edge from `source` to `target` creates a cycle,
 * and if so whether the cycle contains an `ai.step` node (bounded loop-back allowed).
 */
export function analyzeEdgeCycle(
  nodes: WorkflowFlowNode[],
  edges: WorkflowFlowEdge[],
  sourceId: string,
  targetId: string,
): { createsCycle: boolean; hasAiStepInCycle: boolean } {
  if (sourceId === targetId) {
    return { createsCycle: true, hasAiStepInCycle: false };
  }

  const nodeById = new Map(nodes.map((n) => [n.id, n]));
  const adj = new Map<string, string[]>();
  for (const edge of edges) {
    const list = adj.get(edge.source) ?? [];
    list.push(edge.target);
    adj.set(edge.source, list);
  }

  // BFS from targetId to sourceId tracking if any path contains an ai.step node
  const queue: Array<{ id: string; hasAi: boolean }> = [
    {
      id: targetId,
      hasAi:
        nodeById.get(sourceId)?.data.node.type === 'ai.step' ||
        nodeById.get(targetId)?.data.node.type === 'ai.step',
    },
  ];
  const visitedWithAi = new Set<string>();
  const visitedWithoutAi = new Set<string>();

  let createsCycle = false;
  let hasAiStepInCycle = false;

  while (queue.length > 0) {
    const cur = queue.shift()!;
    if (cur.id === sourceId) {
      createsCycle = true;
      if (cur.hasAi) {
        hasAiStepInCycle = true;
        break;
      }
      continue;
    }
    const bucket = cur.hasAi ? visitedWithAi : visitedWithoutAi;
    if (bucket.has(cur.id)) continue;
    bucket.add(cur.id);

    for (const nextId of adj.get(cur.id) ?? []) {
      const nextHasAi = cur.hasAi || nodeById.get(nextId)?.data.node.type === 'ai.step';
      const nextBucket = nextHasAi ? visitedWithAi : visitedWithoutAi;
      if (!nextBucket.has(nextId)) {
        queue.push({ id: nextId, hasAi: nextHasAi });
      }
    }
  }

  return { createsCycle, hasAiStepInCycle };
}

export function isValidWorkflowConnection(
  connection: Pick<Connection, 'source' | 'target' | 'sourceHandle' | 'targetHandle'>,
  nodes: WorkflowFlowNode[],
  edges: WorkflowFlowEdge[],
): boolean {
  const sourceId = connection.source;
  const targetId = connection.target;
  if (!sourceId || !targetId || sourceId === targetId) return false;

  const nodeById = new Map(nodes.map((n) => [n.id, n]));
  const sourceNode = nodeById.get(sourceId);
  const targetNode = nodeById.get(targetId);
  if (!sourceNode || !targetNode) return false;

  // Trigger nodes do not accept incoming edges
  if (!nodeHasInputPort(targetNode.data.node.type)) return false;

  // Terminal output nodes do not emit outgoing edges
  const outputPorts = getNodeOutputPorts(sourceNode.data.node);
  if (outputPorts.length === 0) return false;

  // Disallow direct parent<->child or cross-batch wiring
  const srcParent = sourceNode.parentId ?? '';
  const dstParent = targetNode.parentId ?? '';
  if (srcParent !== dstParent) return false;

  const srcHandle = connection.sourceHandle || outputPorts[0]?.id || 'out';
  const dstHandle = connection.targetHandle || 'in';

  // Deduplicate exact same edge
  const exists = edges.some(
    (e) =>
      e.source === sourceId &&
      e.target === targetId &&
      (e.sourceHandle || 'out') === srcHandle &&
      (e.targetHandle || 'in') === dstHandle,
  );
  if (exists) return false;

  // Cycle check: only bounded ai.step loop-backs are permitted
  const { createsCycle, hasAiStepInCycle } = analyzeEdgeCycle(nodes, edges, sourceId, targetId);
  if (createsCycle && !hasAiStepInCycle) return false;

  return true;
}

export function buildFlowEdge(
  edge: WorkflowEdge,
  isLoopBack = false,
): WorkflowFlowEdge {
  const sourceHandle = edge.sourceHandle || edge.fromPort || 'out';
  const targetHandle = edge.targetHandle || 'in';
  return {
    id: edge.id,
    source: edge.source,
    sourceHandle,
    target: edge.target,
    targetHandle,
    type: BUTTON_EDGE_TYPE,
    ...(edge.label ? { label: edge.label } : {}),
    data: {
      sourceHandle,
      targetHandle,
      isLoopBack,
    },
  };
}

export function definitionToFlow(rawDef: WorkflowDefinition): {
  nodes: WorkflowFlowNode[];
  edges: WorkflowFlowEdge[];
} {
  const normalized = normalizeWorkflowDefinition(rawDef);

  // Detect unpositioned legacy or freshly-generated definitions where multiple nodes stack at (0,0)
  const needsInitialStagger =
    normalized.nodes.length > 1 &&
    normalized.nodes.every((n) => n.position.x === 0 && n.position.y === 0);

  let topIndex = 0;
  const childIndexByParent = new Map<string, number>();

  const flowNodes: WorkflowFlowNode[] = normalized.nodes.map((node) => {
    let pos: Point2D = sanitizeFinitePoint(node.position, { x: 0, y: 0 });
    if (needsInitialStagger) {
      if (node.parentId) {
        const idx = childIndexByParent.get(node.parentId) ?? 0;
        childIndexByParent.set(node.parentId, idx + 1);
        pos = { x: BATCH_PADDING_X + idx * 316, y: BATCH_HEADER_HEIGHT + 16 };
      } else {
        const col = topIndex % 4;
        const row = Math.floor(topIndex / 4);
        pos = { x: 40 + col * 340, y: 40 + row * 240 };
        topIndex++;
      }
    }

    const updatedNode: WorkflowNode = {
      ...node,
      position: pos,
    };

    if (isBatchNodeType(node.type)) {
      const width = Math.max(BATCH_MIN_WIDTH, node.width ?? BATCH_MIN_WIDTH);
      const height = Math.max(BATCH_MIN_HEIGHT, node.height ?? BATCH_MIN_HEIGHT);
      const groupNode: BatchGroupFlowNode = {
        id: node.id,
        type: BATCH_GROUP_NODE_TYPE,
        position: pos,
        style: { width, height },
        data: {
          node: { ...updatedNode, width, height },
        },
      };
      return groupNode;
    }

    const blockNode: WorkflowBlockFlowNode = {
      id: node.id,
      type: WORKFLOW_BLOCK_NODE_TYPE,
      position: pos,
      ...(node.parentId ? { parentId: node.parentId } : {}),
      data: {
        node: updatedNode,
      },
    };
    return blockNode;
  });

  const orderedNodes = ensureBatchBounds(flowNodes);
  const validNodeIds = new Set(orderedNodes.map((n) => n.id));
  const seenEdges = new Set<string>();
  const flowEdges: WorkflowFlowEdge[] = [];

  for (const edge of normalized.edges) {
    if (!validNodeIds.has(edge.source) || !validNodeIds.has(edge.target)) continue;
    if (edge.source === edge.target) continue;
    const srcHandle = edge.sourceHandle || 'out';
    const dstHandle = edge.targetHandle || 'in';
    const sig = `${edge.source}:${srcHandle}->${edge.target}:${dstHandle}`;
    if (seenEdges.has(sig)) continue;
    seenEdges.add(sig);

    const { createsCycle, hasAiStepInCycle } = analyzeEdgeCycle(
      orderedNodes,
      flowEdges,
      edge.source,
      edge.target,
    );
    flowEdges.push(buildFlowEdge(edge, createsCycle && hasAiStepInCycle));
  }

  return {
    nodes: orderedNodes,
    edges: flowEdges,
  };
}

export function flowToDefinition(
  base: WorkflowDefinition,
  nodes: WorkflowFlowNode[],
  edges: WorkflowFlowEdge[],
): WorkflowDefinition {
  const orderedNodes = sortFlowNodesParentFirst(nodes);
  const validNodeIds = new Set(orderedNodes.map((n) => n.id));

  const outNodes: WorkflowNode[] = orderedNodes.map((fn) => {
    const raw = fn.data.node;
    const pos: Point2D = sanitizeFinitePoint(fn.position, { x: 160, y: 120 });
    const baseNode: WorkflowNode = {
      id: fn.id,
      type: raw.type,
      ...(raw.customNodeId ? { customNodeId: raw.customNodeId } : {}),
      label: raw.label,
      target: raw.target || defaultTargetForNodeType(raw.type),
      position: pos,
      config: raw.config ? { ...raw.config } : {},
      ...(fn.parentId ? { parentId: fn.parentId } : {}),
      ...(raw.concurrencyKey ? { concurrencyKey: raw.concurrencyKey } : {}),
      ...(typeof raw.concurrencyLimit === 'number' ? { concurrencyLimit: raw.concurrencyLimit } : {}),
      ...(raw.ruleSummary ? { ruleSummary: raw.ruleSummary } : {}),
      ...(raw.policy ? { policy: { ...raw.policy } } : {}),
    };

    if (fn.type === BATCH_GROUP_NODE_TYPE) {
      const size = estimateNodeSize(fn);
      baseNode.width = Math.round(size.width);
      baseNode.height = Math.round(size.height);
    }

    return baseNode;
  });

  const seenEdges = new Set<string>();
  const outEdges: WorkflowEdge[] = [];
  for (const fe of edges) {
    if (!validNodeIds.has(fe.source) || !validNodeIds.has(fe.target)) continue;
    if (fe.source === fe.target) continue;
    const sourceHandle = fe.sourceHandle || fe.data?.sourceHandle || 'out';
    const targetHandle = fe.targetHandle || fe.data?.targetHandle;
    const sig = `${fe.source}:${sourceHandle}->${fe.target}:${targetHandle || 'in'}`;
    if (seenEdges.has(sig)) continue;
    seenEdges.add(sig);

    const labelStr = typeof fe.label === 'string' && fe.label.trim() ? fe.label.trim() : undefined;
    outEdges.push({
      id: fe.id,
      source: fe.source,
      ...(sourceHandle ? { sourceHandle } : {}),
      target: fe.target,
      ...(targetHandle && targetHandle !== 'in' ? { targetHandle } : {}),
      ...(labelStr ? { label: labelStr } : {}),
    });
  }

  let inputsSchema = base.inputsSchema;
  const formTrigger = outNodes.find((n) => n.type === 'trigger.form');
  if (formTrigger && Array.isArray(formTrigger.config?.inputsSchema)) {
    inputsSchema = formTrigger.config.inputsSchema as WorkflowInputField[];
  }

  return {
    ...base,
    version: Math.max(2, base.version || 2),
    ...(inputsSchema ? { inputsSchema } : {}),
    nodes: outNodes,
    edges: outEdges,
  };
}

export function createFlowNodeFromBlock(
  block: BlockMeta,
  existingNodes: WorkflowFlowNode[],
  opts?: {
    position?: Point2D;
    parentId?: string;
    locale?: string;
  },
): WorkflowFlowNode {
  const existingIds = new Set(existingNodes.map((n) => n.id));
  const slug = block.type.replace(/[^a-zA-Z0-9]+/g, '_').replace(/^_|_$/g, '') || 'node';
  let seq = existingNodes.length + 1;
  let id = `n_${slug}_${seq}`;
  while (existingIds.has(id)) {
    seq += 1;
    id = `n_${slug}_${seq}`;
  }

  const isZh = (opts?.locale ?? 'zh-CN').toLowerCase().startsWith('zh');
  const label = isZh ? block.titleZh : block.titleEn;
  const summary = isZh ? block.summaryZh : block.summaryEn;
  const target = block.target || defaultTargetForNodeType(block.type);
  const config = block.defaultConfig
    ? (JSON.parse(JSON.stringify(block.defaultConfig)) as Record<string, unknown>)
    : createDefaultNodeConfig(block.type);

  const canNest = !isBatchNodeType(block.type);
  const validParentId =
    canNest &&
    opts?.parentId &&
    existingNodes.some((n) => n.id === opts.parentId && n.type === BATCH_GROUP_NODE_TYPE)
      ? opts.parentId
      : undefined;

  let position: Point2D;
  if (opts?.position) {
    position = sanitizeFinitePoint(opts.position, { x: 160, y: 120 });
  } else if (validParentId) {
    const siblingCount = existingNodes.filter((n) => n.parentId === validParentId).length;
    position = {
      x: BATCH_PADDING_X + siblingCount * 280,
      y: BATCH_HEADER_HEIGHT + 16,
    };
  } else {
    const topNodes = existingNodes.filter((n) => !n.parentId);
    if (topNodes.length === 0) {
      position = { x: 64, y: 120 };
    } else {
      let maxRight = 64;
      let sumY = 0;
      for (const n of topNodes) {
        const sz = estimateNodeSize(n);
        maxRight = Math.max(maxRight, n.position.x + sz.width);
        sumY += n.position.y;
      }
      position = {
        x: Math.round(maxRight + 72),
        y: Math.round(sumY / topNodes.length),
      };
    }
  }

  const workflowNode: WorkflowNode = {
    id,
    type: block.type,
    label,
    target,
    ...(validParentId ? { parentId: validParentId } : {}),
    position,
    config,
    ruleSummary: summary,
  };

  if (isBatchNodeType(block.type)) {
    workflowNode.width = BATCH_MIN_WIDTH;
    workflowNode.height = BATCH_MIN_HEIGHT;
    return {
      id,
      type: BATCH_GROUP_NODE_TYPE,
      position,
      style: { width: BATCH_MIN_WIDTH, height: BATCH_MIN_HEIGHT },
      data: { node: workflowNode },
    };
  }

  return {
    id,
    type: WORKFLOW_BLOCK_NODE_TYPE,
    position,
    ...(validParentId ? { parentId: validParentId } : {}),
    data: { node: workflowNode },
  };
}

export function createFlowNodeFromCustomNode(
  def: CustomNodeDef,
  existingNodes: WorkflowFlowNode[],
  opts?: {
    position?: Point2D;
    parentId?: string;
    locale?: string;
  },
): WorkflowBlockFlowNode {
  const existingIds = new Set(existingNodes.map((n) => n.id));
  const slug =
    def.id
      .replace(/^official\./, '')
      .replace(/^custom\./, '')
      .replace(/[^a-zA-Z0-9]+/g, '_')
      .replace(/^_|_$/g, '') || 'custom';
  let seq = existingNodes.length + 1;
  let id = `n_${slug}_${seq}`;
  while (existingIds.has(id)) {
    seq += 1;
    id = `n_${slug}_${seq}`;
  }

  const isZh = (opts?.locale ?? 'zh-CN').toLowerCase().startsWith('zh');
  const label = (isZh ? def.name : def.nameEn || def.name) || def.id;
  const summary = (isZh ? def.description : def.descriptionEn || def.description) || '';
  const target = def.defaultTarget || 'host';

  const inputValues: Record<string, unknown> = {};
  for (const field of def.inputs ?? []) {
    if (!field?.key) continue;
    inputValues[field.key] = field.defaultValue !== undefined ? field.defaultValue : '';
  }

  const config: Record<string, unknown> = {
    ...inputValues,
    customNodeId: def.id,
    inputValues,
    ...(target === 'host'
      ? {
          hostRef:
            (typeof inputValues.targetHostId === 'string' && inputValues.targetHostId.trim()) ||
            (typeof inputValues.hostRef === 'string' && inputValues.hostRef.trim()) ||
            '{{inputs.targetHostId}}',
        }
      : {}),
    ...(def.riskLevel === 'local_confirm' ? { requiresApproval: true } : {}),
    ...(typeof def.runner?.timeoutSec === 'number' && def.runner.timeoutSec > 0
      ? { timeoutSec: def.runner.timeoutSec }
      : {}),
  };

  const validParentId =
    opts?.parentId &&
    existingNodes.some((n) => n.id === opts.parentId && n.type === BATCH_GROUP_NODE_TYPE)
      ? opts.parentId
      : undefined;

  let position: Point2D;
  if (opts?.position) {
    position = sanitizeFinitePoint(opts.position, { x: 160, y: 120 });
  } else if (validParentId) {
    const siblingCount = existingNodes.filter((n) => n.parentId === validParentId).length;
    position = {
      x: BATCH_PADDING_X + siblingCount * 280,
      y: BATCH_HEADER_HEIGHT + 16,
    };
  } else {
    const topNodes = existingNodes.filter((n) => !n.parentId);
    if (topNodes.length === 0) {
      position = { x: 64, y: 120 };
    } else {
      let maxRight = 64;
      let sumY = 0;
      for (const n of topNodes) {
        const sz = estimateNodeSize(n);
        maxRight = Math.max(maxRight, n.position.x + sz.width);
        sumY += n.position.y;
      }
      position = {
        x: Math.round(maxRight + 72),
        y: Math.round(sumY / topNodes.length),
      };
    }
  }

  const workflowNode: WorkflowNode = {
    id,
    type: CUSTOM_NODE_TYPE,
    customNodeId: def.id,
    label,
    target,
    ...(validParentId ? { parentId: validParentId } : {}),
    ...(def.defaultConcurrencyKey ? { concurrencyKey: def.defaultConcurrencyKey } : {}),
    ...(typeof def.defaultConcurrencyLimit === 'number' && def.defaultConcurrencyLimit > 0
      ? { concurrencyLimit: def.defaultConcurrencyLimit }
      : {}),
    position,
    config,
    ...(summary ? { ruleSummary: summary } : {}),
  };

  return {
    id,
    type: WORKFLOW_BLOCK_NODE_TYPE,
    position,
    ...(validParentId ? { parentId: validParentId } : {}),
    data: { node: workflowNode },
  };
}

export function findBlockMeta(type: string, blocks: BlockMeta[]): BlockMeta | undefined {
  if (type === CUSTOM_NODE_TYPE) {
    return blocks.find((b) => b.type === type) ?? CUSTOM_NODE_BLOCK_META;
  }
  return blocks.find((b) => b.type === type) ?? ATOMIC_BLOCKS.find((b) => b.type === type);
}

/** Stable structural signature of graph state for preventing echo-reload loops. */
export function computeWorkflowGraphSignature(def: Pick<WorkflowDefinition, 'id' | 'nodes' | 'edges'>): string {
  const normalized = normalizeWorkflowDefinition({
    id: def.id,
    nodes: def.nodes,
    edges: def.edges,
  });
  return JSON.stringify({
    id: normalized.id,
    nodes: normalized.nodes.map((n) => ({
      id: n.id,
      type: n.type,
      customNodeId: n.customNodeId ?? '',
      label: n.label,
      target: n.target,
      parentId: n.parentId ?? '',
      w: n.width ?? 0,
      h: n.height ?? 0,
      x: Math.round(n.position.x),
      y: Math.round(n.position.y),
      config: n.config,
      concurrencyKey: n.concurrencyKey ?? '',
      concurrencyLimit: n.concurrencyLimit ?? 0,
      ruleSummary: n.ruleSummary ?? '',
      policy: n.policy ?? null,
    })),
    edges: normalized.edges.map((e) => ({
      id: e.id,
      s: e.source,
      sh: e.sourceHandle ?? 'out',
      t: e.target,
      th: e.targetHandle ?? '',
      l: e.label ?? '',
    })),
  });
}
