import type { ELK as ElkInstance, ElkExtendedEdge, ElkNode } from 'elkjs/lib/elk.bundled.js';
import {
  BATCH_GROUP_NODE_TYPE,
  BATCH_HEADER_HEIGHT,
  BATCH_MIN_HEIGHT,
  BATCH_MIN_WIDTH,
  BATCH_PADDING_BOTTOM,
  BATCH_PADDING_X,
  ensureBatchBounds,
  estimateNodeSize,
  sortFlowNodesParentFirst,
  type WorkflowFlowEdge,
  type WorkflowFlowNode,
} from './flowAdapter';

let sharedElkPromise: Promise<ElkInstance> | null = null;

async function getElk(): Promise<ElkInstance> {
  if (!sharedElkPromise) {
    sharedElkPromise = import('elkjs/lib/elk.bundled.js').then((mod) => {
      const ElkCtor = mod.default;
      return new ElkCtor();
    });
  }
  return sharedElkPromise;
}

export interface ElkLayoutConfig {
  direction?: 'RIGHT' | 'DOWN';
  nodeSpacing?: number;
  layerSpacing?: number;
}

/**
 * Lay out React Flow workflow nodes (including nested `logic.batch` compound groups
 * and `ai.step` bounded loop-back cycles) using offline `elkjs` layered algorithm.
 */
export async function layoutWorkflowGraph(
  rawNodes: WorkflowFlowNode[],
  edges: WorkflowFlowEdge[],
  config?: ElkLayoutConfig,
): Promise<WorkflowFlowNode[]> {
  if (rawNodes.length === 0) return [];

  const orderedNodes = sortFlowNodesParentFirst(rawNodes);
  const direction = config?.direction ?? 'RIGHT';
  const nodeSpacing = String(config?.nodeSpacing ?? 48);
  const layerSpacing = String(config?.layerSpacing ?? 84);

  const nodeMap = new Map(orderedNodes.map((n) => [n.id, n]));
  const childrenByParent = new Map<string, WorkflowFlowNode[]>();
  const topLevelNodes: WorkflowFlowNode[] = [];

  for (const node of orderedNodes) {
    if (node.parentId && nodeMap.has(node.parentId)) {
      const list = childrenByParent.get(node.parentId) ?? [];
      list.push(node);
      childrenByParent.set(node.parentId, list);
    } else {
      topLevelNodes.push(node);
    }
  }

  // Bucket edges by their enclosing container (intra-group vs root)
  const rootEdges: ElkExtendedEdge[] = [];
  const groupEdges = new Map<string, ElkExtendedEdge[]>();

  for (const edge of edges) {
    const srcNode = nodeMap.get(edge.source);
    const dstNode = nodeMap.get(edge.target);
    if (!srcNode || !dstNode || edge.source === edge.target) continue;

    const elkEdge: ElkExtendedEdge = {
      id: edge.id,
      sources: [edge.source],
      targets: [edge.target],
    };

    if (srcNode.parentId && srcNode.parentId === dstNode.parentId) {
      const list = groupEdges.get(srcNode.parentId) ?? [];
      list.push(elkEdge);
      groupEdges.set(srcNode.parentId, list);
    } else {
      rootEdges.push(elkEdge);
    }
  }

  const elkChildren: ElkNode[] = topLevelNodes.map((node) => {
    const size = estimateNodeSize(node);

    if (node.type === BATCH_GROUP_NODE_TYPE) {
      const kids = childrenByParent.get(node.id) ?? [];
      if (kids.length === 0) {
        return {
          id: node.id,
          width: Math.max(BATCH_MIN_WIDTH, size.width),
          height: Math.max(BATCH_MIN_HEIGHT, size.height),
        };
      }

      const elkKids: ElkNode[] = kids.map((child) => {
        const cSize = estimateNodeSize(child);
        return {
          id: child.id,
          width: Math.round(cSize.width),
          height: Math.round(cSize.height),
        };
      });

      return {
        id: node.id,
        layoutOptions: {
          'elk.algorithm': 'layered',
          'elk.direction': direction,
          'elk.spacing.nodeNode': '40',
          'elk.layered.spacing.nodeNodeBetweenLayers': '72',
          'elk.padding': `[top=${BATCH_HEADER_HEIGHT + 12},left=${BATCH_PADDING_X},bottom=${BATCH_PADDING_BOTTOM},right=${BATCH_PADDING_X}]`,
          'elk.nodeSize.constraints': 'MINIMUM_SIZE',
          'elk.nodeSize.minimum': `(${BATCH_MIN_WIDTH},${BATCH_MIN_HEIGHT})`,
        },
        children: elkKids,
        edges: groupEdges.get(node.id) ?? [],
      };
    }

    return {
      id: node.id,
      width: Math.round(size.width),
      height: Math.round(size.height),
    };
  });

  const elkGraph: ElkNode = {
    id: 'workflow-root',
    layoutOptions: {
      'elk.algorithm': 'layered',
      'elk.direction': direction,
      'elk.hierarchyHandling': 'INCLUDE_CHILDREN',
      'elk.spacing.nodeNode': nodeSpacing,
      'elk.layered.spacing.nodeNodeBetweenLayers': layerSpacing,
      'elk.layered.spacing.edgeNodeBetweenLayers': '36',
      'elk.layered.crossingMinimization.strategy': 'LAYER_SWEEP',
      'elk.layered.nodePlacement.strategy': 'NETWORK_SIMPLEX',
      'elk.padding': '[top=36,left=36,bottom=36,right=36]',
    },
    children: elkChildren,
    edges: rootEdges,
  };

  try {
    const elk = await getElk();
    const laidOut = await elk.layout(elkGraph);
    const positionById = new Map<string, { x: number; y: number; width?: number; height?: number }>();

    const collectPositions = (container?: ElkNode): void => {
      if (!container?.children) return;
      for (const child of container.children) {
        positionById.set(child.id, {
          x: Math.round(child.x ?? 0),
          y: Math.round(child.y ?? 0),
          ...(typeof child.width === 'number' ? { width: Math.round(child.width) } : {}),
          ...(typeof child.height === 'number' ? { height: Math.round(child.height) } : {}),
        });
        if (child.children && child.children.length > 0) {
          collectPositions(child);
        }
      }
    };
    collectPositions(laidOut);

    const updated: WorkflowFlowNode[] = orderedNodes.map((node) => {
      const box = positionById.get(node.id);
      if (!box) return node;
      const pos = { x: box.x, y: box.y };

      if (node.type === BATCH_GROUP_NODE_TYPE) {
        const width = Math.max(BATCH_MIN_WIDTH, box.width ?? BATCH_MIN_WIDTH);
        const height = Math.max(BATCH_MIN_HEIGHT, box.height ?? BATCH_MIN_HEIGHT);
        return {
          ...node,
          position: pos,
          style: {
            ...(node.style ?? {}),
            width,
            height,
          },
          data: {
            ...node.data,
            node: {
              ...node.data.node,
              position: pos,
              width,
              height,
            },
          },
        };
      }

      return {
        ...node,
        position: pos,
        data: {
          ...node.data,
          node: {
            ...node.data.node,
            position: pos,
          },
        },
      };
    });

    return ensureBatchBounds(updated);
  } catch {
    return fallbackLinearLayout(orderedNodes);
  }
}

function fallbackLinearLayout(nodes: WorkflowFlowNode[]): WorkflowFlowNode[] {
  let topX = 48;
  const childOffsetByParent = new Map<string, number>();

  const nextNodes = nodes.map((node) => {
    if (node.parentId) {
      const idx = childOffsetByParent.get(node.parentId) ?? 0;
      childOffsetByParent.set(node.parentId, idx + 1);
      const pos = { x: BATCH_PADDING_X + idx * 290, y: BATCH_HEADER_HEIGHT + 16 };
      return {
        ...node,
        position: pos,
        data: { ...node.data, node: { ...node.data.node, position: pos } },
      };
    }

    const size = estimateNodeSize(node);
    const pos = { x: topX, y: 120 };
    topX += Math.round(size.width) + 76;
    return {
      ...node,
      position: pos,
      data: { ...node.data, node: { ...node.data.node, position: pos } },
    };
  });

  return ensureBatchBounds(nextNodes);
}
