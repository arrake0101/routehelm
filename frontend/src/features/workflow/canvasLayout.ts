import type { WorkflowEdge, WorkflowNode } from '@/lib/workflow-types';

export const NODE_W = 210;
export const NODE_H = 88;
export const COL_GAP = 84;
export const ROW_GAP = 68;
export const PAD_X = 24;
export const PAD_Y = 20;
export const MAX_COLS_PER_BAND = 3;

export const MIN_ZOOM = 0.35;
export const MAX_ZOOM = 2.0;
export const ZOOM_STEP = 0.25;
export const GRID_SPACING = 20;

export interface Point2D {
  x: number;
  y: number;
}

export interface ViewportTransform {
  panX: number;
  panY: number;
  zoom: number;
}

export interface PositionedNode {
  node: WorkflowNode;
  x: number;
  y: number;
}

export interface ComputedEdge {
  edge: WorkflowEdge;
  path: string;
  labelX: number;
  labelY: number;
  kind: 'pass' | 'gate-pass' | 'fail' | 'error';
  pillText?: string;
}

export function clampZoom(zoom: number): number {
  if (!Number.isFinite(zoom)) return 1;
  const clamped = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom));
  return Math.round(clamped * 1000) / 1000;
}

export function screenToWorld(
  clientX: number,
  clientY: number,
  rect: Pick<DOMRect, 'left' | 'top'>,
  panX: number,
  panY: number,
  zoom: number,
): Point2D {
  const safeZoom = zoom > 0 ? zoom : 1;
  return {
    x: (clientX - rect.left - panX) / safeZoom,
    y: (clientY - rect.top - panY) / safeZoom,
  };
}

export function zoomAroundPoint(
  current: ViewportTransform,
  nextZoomRaw: number,
  localX: number,
  localY: number,
): ViewportTransform {
  const nextZoom = clampZoom(nextZoomRaw);
  if (nextZoom === current.zoom) return current;
  const worldX = (localX - current.panX) / current.zoom;
  const worldY = (localY - current.panY) / current.zoom;
  return {
    zoom: nextZoom,
    panX: localX - worldX * nextZoom,
    panY: localY - worldY * nextZoom,
  };
}

export function cubicBezierPoint(
  t: number,
  x0: number,
  y0: number,
  cx1: number,
  cy1: number,
  cx2: number,
  cy2: number,
  x3: number,
  y3: number,
): Point2D {
  const mt = 1 - t;
  const mt2 = mt * mt;
  const t2 = t * t;
  return {
    x: mt2 * mt * x0 + 3 * mt2 * t * cx1 + 3 * mt * t2 * cx2 + t2 * t * x3,
    y: mt2 * mt * y0 + 3 * mt2 * t * cy1 + 3 * mt * t2 * cy2 + t2 * t * y3,
  };
}

/**
 * Computes crisp n8n-style wrapped-band DAG world coordinates for nodes.
 * Main chains of 5+ steps wrap into 3-column bands with dedicated error/fail branch lanes.
 */
export function computeAutoDagPositions(
  nodes: WorkflowNode[],
  edges: WorkflowEdge[],
): Map<string, Point2D> {
  const result = new Map<string, Point2D>();
  if (nodes.length === 0) return result;

  const nodeById = new Map(nodes.map((n) => [n.id, n]));
  const incoming = new Map<string, WorkflowEdge[]>();
  const outgoing = new Map<string, WorkflowEdge[]>();
  for (const n of nodes) {
    incoming.set(n.id, []);
    outgoing.set(n.id, []);
  }
  for (const e of edges) {
    if (nodeById.has(e.fromNodeId) && nodeById.has(e.toNodeId)) {
      outgoing.get(e.fromNodeId)!.push(e);
      incoming.get(e.toNodeId)!.push(e);
    }
  }

  // Classify nodes reached exclusively via error/fail ports into dedicated branch lanes
  const branchOnlyIds = new Set<string>();
  for (const n of nodes) {
    const inc = incoming.get(n.id) ?? [];
    if (inc.length > 0 && inc.every((e) => e.fromPort === 'error' || e.fromPort === 'fail')) {
      branchOnlyIds.add(n.id);
    }
  }

  // Compute topological depth on main-flow edges (cycle-safe)
  const depth = new Map<string, number>();
  const indeg = new Map<string, number>();
  for (const n of nodes) {
    depth.set(n.id, 0);
    indeg.set(n.id, 0);
  }
  for (const e of edges) {
    if (!nodeById.has(e.fromNodeId) || !nodeById.has(e.toNodeId)) continue;
    if (branchOnlyIds.has(e.toNodeId) || branchOnlyIds.has(e.fromNodeId)) continue;
    indeg.set(e.toNodeId, (indeg.get(e.toNodeId) ?? 0) + 1);
  }

  const queue: string[] = [];
  for (const n of nodes) {
    if (!branchOnlyIds.has(n.id) && (indeg.get(n.id) ?? 0) === 0) {
      queue.push(n.id);
    }
  }
  const visited = new Set<string>();
  while (queue.length > 0) {
    const cur = queue.shift()!;
    visited.add(cur);
    const curDepth = depth.get(cur) ?? 0;
    for (const e of outgoing.get(cur) ?? []) {
      if (branchOnlyIds.has(e.toNodeId)) continue;
      const nextDepth = Math.max(depth.get(e.toNodeId) ?? 0, curDepth + 1);
      depth.set(e.toNodeId, nextDepth);
      const rem = (indeg.get(e.toNodeId) ?? 1) - 1;
      indeg.set(e.toNodeId, rem);
      if (rem <= 0 && !visited.has(e.toNodeId)) {
        queue.push(e.toNodeId);
      }
    }
  }
  let fallbackCol = 0;
  for (const n of nodes) {
    if (!branchOnlyIds.has(n.id) && !visited.has(n.id)) {
      depth.set(n.id, fallbackCol++);
    }
  }

  const mainNodes = nodes.filter((n) => !branchOnlyIds.has(n.id));
  const maxMainDepth = mainNodes.reduce((acc, n) => Math.max(acc, depth.get(n.id) ?? 0), 0);
  const colsPerBand = maxMainDepth >= 4 ? MAX_COLS_PER_BAND : Math.max(maxMainDepth + 1, 1);

  const cellCounts = new Map<string, number>();
  const bandMaxStack = new Map<number, number>();
  const mainMeta = new Map<string, { band: number; col: number; stackIdx: number }>();

  for (const n of mainNodes) {
    const d = depth.get(n.id) ?? 0;
    const band = Math.floor(d / colsPerBand);
    const col = d % colsPerBand;
    const cellKey = `${band}:${col}`;
    const stackIdx = cellCounts.get(cellKey) ?? 0;
    cellCounts.set(cellKey, stackIdx + 1);
    bandMaxStack.set(band, Math.max(bandMaxStack.get(band) ?? 1, stackIdx + 1));
    mainMeta.set(n.id, { band, col, stackIdx });
  }

  const branchParents = new Map<string, { band: number; col: number }>();
  const bandHasBranch = new Map<number, number>();
  for (const n of nodes) {
    if (!branchOnlyIds.has(n.id)) continue;
    const inc = incoming.get(n.id) ?? [];
    const parentId = inc[0]?.fromNodeId;
    const pMeta = parentId ? mainMeta.get(parentId) : undefined;
    const band = pMeta?.band ?? 0;
    const col = pMeta?.col ?? 1;
    const idx = bandHasBranch.get(band) ?? 0;
    bandHasBranch.set(band, idx + 1);
    branchParents.set(n.id, { band, col: Math.min(col + idx, Math.max(colsPerBand - 1, col)) });
  }

  const totalBands =
    Math.max(...Array.from(bandMaxStack.keys()), ...Array.from(bandHasBranch.keys()), 0) + 1;
  const bandStartY = new Map<number, number>();
  const bandBranchY = new Map<number, number>();
  let curY = PAD_Y;
  for (let b = 0; b < totalBands; b++) {
    bandStartY.set(b, curY);
    const stacks = bandMaxStack.get(b) ?? 1;
    curY += stacks * NODE_H + Math.max(0, stacks - 1) * 28;
    if ((bandHasBranch.get(b) ?? 0) > 0) {
      curY += 46;
      bandBranchY.set(b, curY);
      curY += NODE_H;
    }
    curY += ROW_GAP;
  }

  for (const n of nodes) {
    if (branchOnlyIds.has(n.id)) {
      const bp = branchParents.get(n.id) ?? { band: 0, col: 0 };
      result.set(n.id, {
        x: PAD_X + bp.col * (NODE_W + COL_GAP),
        y: bandBranchY.get(bp.band) ?? curY,
      });
    } else {
      const mm = mainMeta.get(n.id) ?? { band: 0, col: 0, stackIdx: 0 };
      const stacksInCell = cellCounts.get(`${mm.band}:${mm.col}`) ?? 1;
      const maxStacksInBand = bandMaxStack.get(mm.band) ?? 1;
      const bandTop = bandStartY.get(mm.band) ?? PAD_Y;
      const totalBandH = maxStacksInBand * NODE_H + Math.max(0, maxStacksInBand - 1) * 28;
      const cellH = stacksInCell * NODE_H + Math.max(0, stacksInCell - 1) * 28;
      const yOffset = (totalBandH - cellH) / 2;
      result.set(n.id, {
        x: PAD_X + mm.col * (NODE_W + COL_GAP),
        y: bandTop + yOffset + mm.stackIdx * (NODE_H + 28),
      });
    }
  }

  return result;
}

/**
 * Detects whether a workflow's nodes have uninitialized (all 0,0) coordinates or come from
 * the legacy cramped single-strip official template format (y=120, pitch 240px).
 * Once any node is dragged, dropped, or auto-laid-out and saved, this returns false so custom
 * 2D world positions are always preserved verbatim.
 */
export function needsInitialAutoLayout(nodes: WorkflowNode[]): boolean {
  if (nodes.length <= 1) return false;
  if (nodes.some((n) => !Number.isFinite(n.posX) || !Number.isFinite(n.posY))) return true;

  // All nodes stacked on the exact same coordinate (e.g., all 0,0)
  const first = nodes[0];
  if (nodes.every((n) => n.posX === first.posX && n.posY === first.posY)) {
    return true;
  }

  // Legacy official template linear strip signature: starts at (40, 120), >=3 nodes on y=120 with 240px pitch
  const stripNodes = nodes
    .filter((n) => n.posY === 120)
    .sort((a, b) => a.posX - b.posX);
  if (stripNodes.length >= 3 && stripNodes[0].posX === 40) {
    let crampedPairs = 0;
    for (let i = 1; i < stripNodes.length; i++) {
      const dx = stripNodes[i].posX - stripNodes[i - 1].posX;
      if (dx >= 220 && dx <= 260) crampedPairs++;
    }
    if (crampedPairs >= stripNodes.length - 1) {
      return true;
    }
  }

  return false;
}

/**
 * Resolves live world coordinates for every node, applying optional in-flight drag overrides.
 */
export function resolveNodePositions(
  nodes: WorkflowNode[],
  edges: WorkflowEdge[],
  dragOverrides?: ReadonlyMap<string, Point2D>,
): PositionedNode[] {
  const autoMap = needsInitialAutoLayout(nodes) ? computeAutoDagPositions(nodes, edges) : null;
  return nodes.map((node) => {
    const override = dragOverrides?.get(node.id);
    if (override) {
      return { node, x: override.x, y: override.y };
    }
    const auto = autoMap?.get(node.id);
    if (auto) {
      return { node, x: auto.x, y: auto.y };
    }
    return {
      node,
      x: Number.isFinite(node.posX) ? node.posX : PAD_X,
      y: Number.isFinite(node.posY) ? node.posY : PAD_Y,
    };
  });
}

export function getOutputPortWorldPoint(pos: Point2D, port: string): Point2D {
  if (port === 'error' || port === 'fail') {
    return { x: pos.x + NODE_W * 0.5, y: pos.y + NODE_H };
  }
  return { x: pos.x + NODE_W, y: pos.y + NODE_H * 0.5 };
}

export function getInputPortWorldPoint(pos: Point2D): Point2D {
  return { x: pos.x, y: pos.y + NODE_H * 0.5 };
}

/**
 * Computes smooth cubic Bézier / corridor SVG paths between any arbitrary freeform node positions.
 */
export function computeEdgesFromPositioned(
  positioned: PositionedNode[],
  edges: WorkflowEdge[],
  t: (k: string) => string,
): ComputedEdge[] {
  const posMap = new Map(positioned.map((p) => [p.node.id, p]));
  const maxMainRight = positioned.reduce((acc, p) => Math.max(acc, p.x + NODE_W), PAD_X + NODE_W);
  const computedEdges: ComputedEdge[] = [];

  for (const e of edges) {
    const src = posMap.get(e.fromNodeId);
    const dst = posMap.get(e.toNodeId);
    if (!src || !dst) continue;

    const isError = e.fromPort === 'error';
    const isFail = e.fromPort === 'fail';
    const isGatePass = !isError && !isFail && src.node.blockType.startsWith('gate.');
    const kind: ComputedEdge['kind'] = isError
      ? 'error'
      : isFail
        ? 'fail'
        : isGatePass
          ? 'gate-pass'
          : 'pass';

    let pillText = e.label;
    if (!pillText) {
      if (isError) pillText = t('workflow.edge.error');
      else if (isFail) pillText = t('workflow.edge.fail');
      else if (isGatePass) pillText = t('workflow.edge.pass');
    }

    let path = '';
    let labelX = 0;
    let labelY = 0;

    if (isError || isFail) {
      const x1 = src.x + NODE_W * 0.5;
      const y1 = src.y + NODE_H;
      const spansMultipleBands = dst.y - y1 > ROW_GAP + 48;

      if (spansMultipleBands) {
        const yFailTop = y1 + 18;
        const xOuterRight = Math.max(maxMainRight, src.x + NODE_W, dst.x + NODE_W) + 30;
        const yEntry = dst.y + NODE_H * 0.72;
        const x2 = dst.x + NODE_W;
        const r = 12;

        path = [
          `M ${x1.toFixed(1)} ${y1.toFixed(1)}`,
          `L ${x1.toFixed(1)} ${(yFailTop - r).toFixed(1)}`,
          `Q ${x1.toFixed(1)} ${yFailTop.toFixed(1)}, ${(x1 + r).toFixed(1)} ${yFailTop.toFixed(1)}`,
          `L ${(xOuterRight - r).toFixed(1)} ${yFailTop.toFixed(1)}`,
          `Q ${xOuterRight.toFixed(1)} ${yFailTop.toFixed(1)}, ${xOuterRight.toFixed(1)} ${(yFailTop + r).toFixed(1)}`,
          `L ${xOuterRight.toFixed(1)} ${(yEntry - r).toFixed(1)}`,
          `Q ${xOuterRight.toFixed(1)} ${yEntry.toFixed(1)}, ${(xOuterRight - r).toFixed(1)} ${yEntry.toFixed(1)}`,
          `L ${x2.toFixed(1)} ${yEntry.toFixed(1)}`,
        ].join(' ');
        labelX = src.x + NODE_W + COL_GAP * 0.5;
        labelY = yFailTop;
      } else if (dst.y > src.y + NODE_H * 0.5) {
        const x2 = dst.x + NODE_W * 0.5;
        const y2 = dst.y;
        const dy = Math.max(36, Math.abs(y2 - y1));
        const cx1 = x1;
        const cy1 = y1 + dy * 0.55;
        const cx2 = x2;
        const cy2 = y2 - dy * 0.55;
        const mid = cubicBezierPoint(0.5, x1, y1, cx1, cy1, cx2, cy2, x2, y2);
        path = `M ${x1.toFixed(1)} ${y1.toFixed(1)} C ${cx1.toFixed(1)} ${cy1.toFixed(1)}, ${cx2.toFixed(1)} ${cy2.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`;
        labelX = mid.x;
        labelY = mid.y;
      } else {
        const x2 = dst.x;
        const y2 = dst.y + NODE_H * 0.5;
        const cx1 = x1;
        const cy1 = y1 + 44;
        const cx2 = x2 - 48;
        const cy2 = y2;
        const mid = cubicBezierPoint(0.5, x1, y1, cx1, cy1, cx2, cy2, x2, y2);
        path = `M ${x1.toFixed(1)} ${y1.toFixed(1)} C ${cx1.toFixed(1)} ${cy1.toFixed(1)}, ${cx2.toFixed(1)} ${cy2.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`;
        labelX = mid.x;
        labelY = mid.y;
      }
    } else if (dst.x >= src.x + NODE_W * 0.5) {
      // Forward left-to-right S-curve from RIGHT output port to LEFT input port
      const x1 = src.x + NODE_W;
      const y1 = src.y + NODE_H * 0.5;
      const x2 = dst.x;
      const y2 = dst.y + NODE_H * 0.5;
      const dx = Math.max(44, Math.abs(x2 - x1) * 0.52);
      const cx1 = x1 + dx;
      const cy1 = y1;
      const cx2 = x2 - dx;
      const cy2 = y2;
      const mid = cubicBezierPoint(0.5, x1, y1, cx1, cy1, cx2, cy2, x2, y2);
      path = `M ${x1.toFixed(1)} ${y1.toFixed(1)} C ${cx1.toFixed(1)} ${cy1.toFixed(1)}, ${cx2.toFixed(1)} ${cy2.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`;
      labelX = mid.x;
      labelY = mid.y;
    } else if (dst.y > src.y + NODE_H * 0.75) {
      // Lower-row band-wrap edge: exits right port, routes through inter-row corridor, enters left port
      const x1 = src.x + NODE_W;
      const y1 = src.y + NODE_H * 0.5;
      const x2 = dst.x;
      const y2 = dst.y + NODE_H * 0.5;
      const xOut = x1 + 16;
      const xIn = x2 - 16;
      const midGapY = (src.y + NODE_H + dst.y) * 0.5;
      const yLane = Math.max(src.y + NODE_H + 18, Math.min(dst.y - 18, midGapY));
      const r = 10;

      path = [
        `M ${x1.toFixed(1)} ${y1.toFixed(1)}`,
        `L ${(xOut - r).toFixed(1)} ${y1.toFixed(1)}`,
        `Q ${xOut.toFixed(1)} ${y1.toFixed(1)}, ${xOut.toFixed(1)} ${(y1 + r).toFixed(1)}`,
        `L ${xOut.toFixed(1)} ${(yLane - r).toFixed(1)}`,
        `Q ${xOut.toFixed(1)} ${yLane.toFixed(1)}, ${(xOut - r).toFixed(1)} ${yLane.toFixed(1)}`,
        `L ${(xIn + r).toFixed(1)} ${yLane.toFixed(1)}`,
        `Q ${xIn.toFixed(1)} ${yLane.toFixed(1)}, ${xIn.toFixed(1)} ${(yLane + r).toFixed(1)}`,
        `L ${xIn.toFixed(1)} ${(y2 - r).toFixed(1)}`,
        `Q ${xIn.toFixed(1)} ${y2.toFixed(1)}, ${(xIn + r).toFixed(1)} ${y2.toFixed(1)}`,
        `L ${x2.toFixed(1)} ${y2.toFixed(1)}`,
      ].join(' ');
      labelX = (xOut + xIn) * 0.5;
      labelY = yLane;
    } else {
      // Backward/same-row wrap-around curve above the cards
      const x1 = src.x + NODE_W;
      const y1 = src.y + NODE_H * 0.5;
      const x2 = dst.x;
      const y2 = dst.y + NODE_H * 0.5;
      const xOut = x1 + 18;
      const xIn = x2 - 18;
      const yArc = Math.min(src.y, dst.y) - 32;
      const r = 10;

      path = [
        `M ${x1.toFixed(1)} ${y1.toFixed(1)}`,
        `L ${(xOut - r).toFixed(1)} ${y1.toFixed(1)}`,
        `Q ${xOut.toFixed(1)} ${y1.toFixed(1)}, ${xOut.toFixed(1)} ${(y1 - r).toFixed(1)}`,
        `L ${xOut.toFixed(1)} ${(yArc + r).toFixed(1)}`,
        `Q ${xOut.toFixed(1)} ${yArc.toFixed(1)}, ${(xOut - r).toFixed(1)} ${yArc.toFixed(1)}`,
        `L ${(xIn + r).toFixed(1)} ${yArc.toFixed(1)}`,
        `Q ${xIn.toFixed(1)} ${yArc.toFixed(1)}, ${xIn.toFixed(1)} ${(yArc + r).toFixed(1)}`,
        `L ${xIn.toFixed(1)} ${(y2 - r).toFixed(1)}`,
        `Q ${xIn.toFixed(1)} ${y2.toFixed(1)}, ${(xIn + r).toFixed(1)} ${y2.toFixed(1)}`,
        `L ${x2.toFixed(1)} ${y2.toFixed(1)}`,
      ].join(' ');
      labelX = (xOut + xIn) * 0.5;
      labelY = yArc;
    }

    computedEdges.push({
      edge: e,
      path,
      labelX,
      labelY,
      kind,
      pillText,
    });
  }

  return computedEdges;
}

export function computePreviewEdgePath(
  startX: number,
  startY: number,
  endX: number,
  endY: number,
  fromPort: string,
): string {
  if (fromPort === 'error' || fromPort === 'fail') {
    const dy = Math.max(42, Math.abs(endY - startY) * 0.55);
    return `M ${startX.toFixed(1)} ${startY.toFixed(1)} C ${startX.toFixed(1)} ${(startY + dy).toFixed(1)}, ${(endX - 42).toFixed(1)} ${endY.toFixed(1)}, ${endX.toFixed(1)} ${endY.toFixed(1)}`;
  }
  const dx = Math.max(44, Math.abs(endX - startX) * 0.5);
  return `M ${startX.toFixed(1)} ${startY.toFixed(1)} C ${(startX + dx).toFixed(1)} ${startY.toFixed(1)}, ${(endX - dx).toFixed(1)} ${endY.toFixed(1)}, ${endX.toFixed(1)} ${endY.toFixed(1)}`;
}

export function computeFitViewport(
  positioned: PositionedNode[],
  viewportWidth: number,
  viewportHeight: number,
): ViewportTransform {
  if (positioned.length === 0 || viewportWidth < 40 || viewportHeight < 40) {
    return { panX: 0, panY: 0, zoom: 1 };
  }

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const p of positioned) {
    if (p.x < minX) minX = p.x;
    if (p.y < minY) minY = p.y;
    if (p.x + NODE_W > maxX) maxX = p.x + NODE_W;
    if (p.y + NODE_H > maxY) maxY = p.y + NODE_H;
  }

  const contentW = Math.max(NODE_W, maxX - minX);
  const contentH = Math.max(NODE_H, maxY - minY);
  const padX = 40;
  const padTop = 28;
  const padBottom = 76; // clear the bottom floating HUD bar
  const availW = Math.max(120, viewportWidth - padX * 2);
  const availH = Math.max(120, viewportHeight - padTop - padBottom);

  const fitZoom = clampZoom(Math.min(availW / contentW, availH / contentH, 1));
  const scaledW = contentW * fitZoom;
  const scaledH = contentH * fitZoom;

  const panX = Math.round((viewportWidth - scaledW) / 2 - minX * fitZoom);
  const panY = Math.round(padTop + Math.max(0, (availH - scaledH) / 2) - minY * fitZoom);

  return { panX, panY, zoom: fitZoom };
}

/**
 * Computes a guaranteed-visible world coordinate inside the active viewport for click-added blocks.
 */
export function computeVisibleInsertPosition(
  positioned: PositionedNode[],
  viewport: ViewportTransform,
  viewportWidth: number,
  viewportHeight: number,
): Point2D {
  const safeZoom = viewport.zoom > 0 ? viewport.zoom : 1;
  const hasViewport = viewportWidth >= 40 && viewportHeight >= 40;

  const last = positioned[positioned.length - 1];
  const candidate: Point2D = last
    ? { x: Math.round(last.x + NODE_W + COL_GAP), y: Math.round(last.y) }
    : { x: PAD_X, y: PAD_Y };

  if (!hasViewport) {
    return candidate;
  }

  const pad = 24;
  const bottomReserve = 76;
  const viewLeft = (pad - viewport.panX) / safeZoom;
  const viewTop = (pad - viewport.panY) / safeZoom;
  const viewRight = (viewportWidth - pad - viewport.panX) / safeZoom;
  const viewBottom = (viewportHeight - bottomReserve - viewport.panY) / safeZoom;

  const isInside = (pt: Point2D) =>
    pt.x >= viewLeft &&
    pt.x + NODE_W <= viewRight &&
    pt.y >= viewTop &&
    pt.y + NODE_H <= viewBottom;

  const isNearExisting = (pt: Point2D) =>
    positioned.some((p) => Math.abs(p.x - pt.x) < 40 && Math.abs(p.y - pt.y) < 32);

  if (isInside(candidate) && !isNearExisting(candidate)) {
    return candidate;
  }

  const maxAllowedX = Math.max(viewLeft, viewRight - NODE_W);
  const maxAllowedY = Math.max(viewTop, viewBottom - NODE_H);
  const center: Point2D = {
    x: Math.round(Math.min(maxAllowedX, Math.max(viewLeft, (viewLeft + viewRight - NODE_W) * 0.5))),
    y: Math.round(Math.min(maxAllowedY, Math.max(viewTop, (viewTop + viewBottom - NODE_H) * 0.5))),
  };

  for (let step = 0; step < 10; step++) {
    const offset = step * 28;
    const trial: Point2D = {
      x: Math.round(Math.min(maxAllowedX, Math.max(viewLeft, center.x + offset))),
      y: Math.round(Math.min(maxAllowedY, Math.max(viewTop, center.y + offset))),
    };
    if (!isNearExisting(trial)) {
      return trial;
    }
  }

  return center;
}
