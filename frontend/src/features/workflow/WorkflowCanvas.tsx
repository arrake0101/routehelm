import {
  BotIcon,
  CopyIcon,
  LayersIcon,
  Maximize2Icon,
  MinusIcon,
  PlusIcon,
  RotateCcwIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useMemo } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type {
  BlockMeta,
  RunDetail,
  ValidationIssue,
  WorkflowDefinition,
  WorkflowEdge,
  WorkflowNode,
} from '@/lib/workflow-types';

export interface WorkflowCanvasProps {
  locale: string;
  subView: 'canvas' | 'replay';
  workflow: WorkflowDefinition;
  blocks: BlockMeta[];
  hosts: HostRecord[];
  selectedHostIds: string[];
  selectedNodeId: string;
  selectedRun: RunDetail | null;
  zoomPct: number;
  validationIssues: ValidationIssue[];
  onSelectNode: (nodeId: string) => void;
  onToggleTargetHost: (hostId: string) => void;
  onDropBlock: (blockType: string) => void;
  onRetryRunHost: (runId: string, hostId: string) => void;
  onOpenAgentRescue: (run: RunDetail, nodeId: string) => void;
  onCopyRefund: (text: string) => void;
  onTogglePalette?: () => void;
  onZoomIn?: () => void;
  onZoomOut?: () => void;
  onFitCanvas?: () => void;
}

const NODE_W = 210;
const NODE_H = 88;
const COL_GAP = 84;
const ROW_GAP = 68;
const PAD_X = 24;
const PAD_Y = 16;
const MAX_COLS_PER_BAND = 3;

interface PositionedNode {
  node: WorkflowNode;
  x: number;
  y: number;
  band: number;
  col: number;
  isBranchLane: boolean;
}

interface ComputedEdge {
  edge: WorkflowEdge;
  path: string;
  labelX: number;
  labelY: number;
  kind: 'pass' | 'gate-pass' | 'fail' | 'error';
  pillText?: string;
}

function cubicBezierPoint(
  t: number,
  x0: number,
  y0: number,
  cx1: number,
  cy1: number,
  cx2: number,
  cy2: number,
  x3: number,
  y3: number,
): { x: number; y: number } {
  const mt = 1 - t;
  const mt2 = mt * mt;
  const t2 = t * t;
  return {
    x: mt2 * mt * x0 + 3 * mt2 * t * cx1 + 3 * mt * t2 * cx2 + t2 * t * x3,
    y: mt2 * mt * y0 + 3 * mt2 * t * cy1 + 3 * mt * t2 * cy2 + t2 * t * y3,
  };
}

function computeDagLayout(
  nodes: WorkflowNode[],
  edges: WorkflowEdge[],
  t: (k: string) => string,
): {
  positioned: PositionedNode[];
  computedEdges: ComputedEdge[];
  stageWidth: number;
  stageHeight: number;
} {
  if (nodes.length === 0) {
    return { positioned: [], computedEdges: [], stageWidth: 640, stageHeight: 300 };
  }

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
  // Fallback for any disconnected/cyclic main nodes
  let fallbackCol = 0;
  for (const n of nodes) {
    if (!branchOnlyIds.has(n.id) && !visited.has(n.id)) {
      depth.set(n.id, fallbackCol++);
    }
  }

  // Group main nodes into wrapped horizontal bands (max 3 columns per band for crisp 1280x800 fit)
  const mainNodes = nodes.filter((n) => !branchOnlyIds.has(n.id));
  const maxMainDepth = mainNodes.reduce((acc, n) => Math.max(acc, depth.get(n.id) ?? 0), 0);
  const colsPerBand = maxMainDepth >= 4 ? MAX_COLS_PER_BAND : Math.max(maxMainDepth + 1, 1);

  // Track rows inside each (band, col) cell for parallel nodes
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

  // Also check if any band needs a branch sub-lane below it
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

  // Compute Y offsets for each band
  const totalBands = Math.max(
    ...Array.from(bandMaxStack.keys()),
    ...Array.from(bandHasBranch.keys()),
    0,
  ) + 1;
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

  const posMap = new Map<string, PositionedNode>();
  const positioned: PositionedNode[] = [];

  for (const n of nodes) {
    if (branchOnlyIds.has(n.id)) {
      const bp = branchParents.get(n.id) ?? { band: 0, col: 0 };
      const x = PAD_X + bp.col * (NODE_W + COL_GAP);
      const y = bandBranchY.get(bp.band) ?? curY;
      const item: PositionedNode = { node: n, x, y, band: bp.band, col: bp.col, isBranchLane: true };
      posMap.set(n.id, item);
      positioned.push(item);
    } else {
      const mm = mainMeta.get(n.id) ?? { band: 0, col: 0, stackIdx: 0 };
      const stacksInCell = cellCounts.get(`${mm.band}:${mm.col}`) ?? 1;
      const maxStacksInBand = bandMaxStack.get(mm.band) ?? 1;
      const bandTop = bandStartY.get(mm.band) ?? PAD_Y;
      const totalBandH = maxStacksInBand * NODE_H + Math.max(0, maxStacksInBand - 1) * 28;
      const cellH = stacksInCell * NODE_H + Math.max(0, stacksInCell - 1) * 28;
      const yOffset = (totalBandH - cellH) / 2;
      const x = PAD_X + mm.col * (NODE_W + COL_GAP);
      const y = bandTop + yOffset + mm.stackIdx * (NODE_H + 28);
      const item: PositionedNode = { node: n, x, y, band: mm.band, col: mm.col, isBranchLane: false };
      posMap.set(n.id, item);
      positioned.push(item);
    }
  }

  // Precompute outer right bound of main nodes for collision-free outer-right arcs
  const maxMainRight = positioned.reduce((acc, p) => Math.max(acc, p.x + NODE_W), PAD_X + NODE_W);

  // Compute smooth SVG cubic Bézier & corridor-routed connectors with zero port/pill collisions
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
      // Drop dead-center from the bottom port dot of source into target
      const x1 = src.x + NODE_W * 0.5;
      const y1 = src.y + NODE_H;
      const spansMultipleBands = dst.y - y1 > ROW_GAP + 48;

      if (spansMultipleBands) {
        // Route cleanly around the outer right canvas margin (matching Figma Screen 03's outer amber arc)
        // on its own upper corridor (yFailTop) cleanly separated from band-wrap pass lanes!
        const yFailTop = y1 + 18;
        const xOuterRight = maxMainRight + 30;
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
        // Place semantic pill cleanly in the open corridor above the band-wrap lane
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
    } else {
      // Band-wrap pass edge: MUST exit source RIGHT output port, route cleanly through the
      // dedicated lower inter-band horizontal lane, and enter target LEFT input port!
      const x1 = src.x + NODE_W;
      const y1 = src.y + NODE_H * 0.5;
      const x2 = dst.x;
      const y2 = dst.y + NODE_H * 0.5;
      const xOut = x1 + 16;
      const xIn = Math.max(8, x2 - 16);
      const yLane = src.y + NODE_H + ROW_GAP * 0.64;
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

  const maxX = Math.max(
    positioned.reduce((acc, p) => Math.max(acc, p.x + NODE_W), 480) + 42,
    maxMainRight + 42,
  );
  const maxY = positioned.reduce((acc, p) => Math.max(acc, p.y + NODE_H), 260);
  return {
    positioned,
    computedEdges,
    stageWidth: maxX + PAD_X,
    stageHeight: maxY + 84,
  };
}

export function WorkflowCanvas({
  locale,
  subView,
  workflow,
  blocks,
  hosts,
  selectedHostIds,
  selectedNodeId,
  selectedRun,
  zoomPct,
  validationIssues,
  onSelectNode,
  onToggleTargetHost,
  onDropBlock,
  onRetryRunHost,
  onOpenAgentRescue,
  onCopyRefund,
  onTogglePalette,
  onZoomIn,
  onZoomOut,
  onFitCanvas,
}: WorkflowCanvasProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = locale.toLowerCase().startsWith('zh');
  const blockByType = useMemo(() => new Map(blocks.map((b) => [b.type, b])), [blocks]);

  const layout = useMemo(
    () => computeDagLayout(workflow.nodes, workflow.edges ?? [], (k) => translate(locale, k)),
    [workflow.nodes, workflow.edges, locale],
  );

  const headClass = (cat?: BlockMeta['category']): string => {
    switch (cat) {
      case 'scope':
        return 'wf-node-head is-scope';
      case 'inspect':
        return 'wf-node-head is-inspect';
      case 'gate':
        return 'wf-node-head is-gate';
      case 'action':
        return 'wf-node-head is-action';
      case 'agent':
        return 'wf-node-head is-agent';
      default:
        return 'wf-node-head';
    }
  };

  const portColor = (cat?: BlockMeta['category']): string => {
    switch (cat) {
      case 'scope':
        return 'var(--rh-node-scope)';
      case 'inspect':
        return 'var(--rh-node-inspect)';
      case 'gate':
        return 'var(--rh-node-gate)';
      case 'action':
        return 'var(--rh-node-action)';
      case 'agent':
        return 'var(--rh-node-agent)';
      default:
        return 'var(--rh-node-trigger)';
    }
  };

  const riskBadgeVariant = (risk?: BlockMeta['riskBadge']) => {
    switch (risk) {
      case 'read-only':
        return 'primary';
      case 'gate':
        return 'warning';
      case 'remote-write':
        return 'danger';
      case 'ai':
        return 'agent';
      default:
        return 'neutral';
    }
  };

  const riskLabel = (risk?: BlockMeta['riskBadge']) => {
    switch (risk) {
      case 'trigger':
        return t('workflow.risk.trigger');
      case 'scope':
        return t('workflow.risk.scope');
      case 'read-only':
        return t('workflow.risk.readonly');
      case 'gate':
        return t('workflow.risk.gate');
      case 'remote-write':
        return t('workflow.risk.write');
      case 'ai':
        return t('workflow.risk.ai');
      default:
        return t('workflow.risk.trigger');
    }
  };

  const wiredErrorSources = useMemo(
    () => new Set(workflow.edges.filter((e) => e.fromPort === 'error').map((e) => e.fromNodeId)),
    [workflow.edges],
  );
  const wiredFailSources = useMemo(
    () => new Set(workflow.edges.filter((e) => e.fromPort === 'fail').map((e) => e.fromNodeId)),
    [workflow.edges],
  );
  const wiredOutgoingSources = useMemo(
    () => new Set(workflow.edges.map((e) => e.fromNodeId)),
    [workflow.edges],
  );

  const renderNodeCard = (pos: PositionedNode) => {
    const { node } = pos;
    const meta = blockByType.get(node.blockType);
    const isSelected = selectedNodeId === node.id;
    const stepLog =
      subView === 'replay' && selectedRun?.workflowId === workflow.id
        ? (selectedRun.steps ?? []).find((s) => s.nodeId === node.id)
        : undefined;
    const hasWiredError = wiredErrorSources.has(node.id);
    const hasWiredFail = wiredFailSources.has(node.id);
    const hasOutgoingRight = wiredOutgoingSources.has(node.id);
    const isDualGate = Boolean(meta?.ports.includes('fail') && meta?.ports.includes('pass'));
    const isTrigger = meta?.category === 'trigger' || node.blockType.startsWith('trigger.');
    const accent = portColor(meta?.category);

    let footStatus = 'READY';
    let footTone: 'neutral' | 'success' | 'warning' | 'danger' | 'agent' = 'neutral';
    if (node.policy?.disabled) {
      footStatus = 'SKIPPED';
      footTone = 'warning';
    } else if (stepLog) {
      footStatus = stepLog.status.toUpperCase();
      footTone =
        stepLog.status === 'pass'
          ? 'success'
          : stepLog.status === 'waiting_hitl' || stepLog.status === 'waiting_gate'
            ? 'agent'
            : 'danger';
    } else if (isDualGate && hasWiredFail) {
      footStatus = 'PASS/FAIL';
      footTone = 'warning';
    } else if (hasWiredError) {
      footStatus = 'ERR_PORT';
      footTone = 'agent';
    }

    return (
      <article
        key={node.id}
        className={isSelected ? 'wf-node is-selected' : 'wf-node'}
        style={{ position: 'absolute', left: `${pos.x}px`, top: `${pos.y}px` }}
        data-testid={`wf-node-${node.id}`}
      >
        {!isTrigger && (
          <span
            className="wf-port is-in"
            style={{ borderColor: accent }}
            aria-hidden="true"
          />
        )}
        {hasOutgoingRight && (
          <span
            className="wf-port is-out"
            style={{ borderColor: accent }}
            aria-hidden="true"
          />
        )}
        {(hasWiredError || hasWiredFail) && (
          <span
            className="wf-port is-out-bottom"
            style={{ borderColor: hasWiredError ? 'var(--rh-node-agent)' : 'var(--rh-node-gate)' }}
            aria-hidden="true"
          />
        )}
        <div className="wf-node-inner">
          <button
            type="button"
            className="w-full cursor-pointer text-left"
            aria-label={`Select node ${node.title} (${node.id})`}
            onClick={() => onSelectNode(node.id)}
          >
            <div className={headClass(meta?.category)}>
              <span className="min-w-0 truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
                {node.title}
              </span>
              <Badge variant={riskBadgeVariant(meta?.riskBadge)} className="shrink-0 text-[10px]">
                {riskLabel(meta?.riskBadge)}
              </Badge>
            </div>
            <div className="wf-node-mid truncate">
              {node.ruleSummary || ((isZh ? meta?.summaryZh : meta?.summaryEn) ?? meta?.summaryEn ?? node.blockType)}
            </div>
            <div className="wf-node-foot">
              <span className="mono truncate text-[var(--rh-text-muted)]">
                {stripCjkInMono(node.id) || node.id}
              </span>
              <Badge variant={footTone} className="mono text-[10px]">
                {footStatus}
              </Badge>
            </div>
          </button>
        </div>
      </article>
    );
  };

  const legendItems = [
    { label: 'Trigger', color: 'var(--rh-node-trigger)' },
    { label: 'Scope', color: 'var(--rh-node-scope)' },
    { label: 'Inspect', color: 'var(--rh-node-inspect)' },
    { label: 'Gate', color: 'var(--rh-node-gate)' },
    { label: 'Action', color: 'var(--rh-node-action)' },
    { label: 'Agent', color: 'var(--rh-node-agent)' },
  ];

  const edgeStroke = (kind: ComputedEdge['kind']): string => {
    switch (kind) {
      case 'error':
        return 'var(--rh-node-agent)';
      case 'fail':
        return 'var(--rh-node-gate)';
      case 'gate-pass':
        return 'var(--rh-node-action)';
      default:
        return 'var(--rh-node-scope)';
    }
  };

  return (
    <section
      className="wf-canvas"
      aria-label={t('workflow.tab.canvas')}
      data-testid="workflow-canvas"
      onDragOver={(e) => e.preventDefault()}
      onDrop={(e) => {
        const blockType = e.dataTransfer?.getData('application/x-routehelm-block');
        if (blockType) {
          e.preventDefault();
          onDropBlock(blockType);
        }
      }}
    >
      <div className="wf-canvas-viewport">
        {/* Validation Banner */}
        {validationIssues.length > 0 && (
          <Alert variant="danger" data-testid="workflow-validation-alert">
            <div className="flex flex-col gap-0.5 text-[12px]">
              {validationIssues.map((iss, idx) => (
                <div key={idx}>{iss.message}</div>
              ))}
            </div>
          </Alert>
        )}

        {/* Target Hosts Pill Selector */}
        <div className="flex flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-1.5 shadow-[var(--rh-shadow-card)]">
          <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
            {t('workflow.multihost.targets')}:
          </span>
          {hosts.map((h) => {
            const active = selectedHostIds.includes(h.id);
            return (
              <Button
                key={h.id}
                size="xs"
                variant={active ? 'primary' : 'outline'}
                aria-label={`Toggle target host ${h.name || h.id}`}
                data-testid={`wf-target-host-${h.id}`}
                onClick={() => onToggleTargetHost(h.id)}
              >
                {h.name || h.id}
              </Button>
            );
          })}
        </div>

        {/* Authoring Layered n8n DAG Stage with Curved SVG Bézier Edges */}
        {subView === 'canvas' && (
          <div
            className="wf-dag-stage"
            style={{
              width: `${layout.stageWidth}px`,
              height: `${layout.stageHeight}px`,
              transform: zoomPct === 100 ? undefined : `scale(${zoomPct / 100})`,
              transformOrigin: 'top left',
            }}
            data-testid="workflow-dag-chain"
          >
            <svg
              className="wf-edges-svg"
              width={layout.stageWidth}
              height={layout.stageHeight}
              aria-hidden="true"
              data-testid="workflow-bezier-edges"
            >
              {layout.computedEdges.map((ce) => (
                <path
                  key={ce.edge.id}
                  d={ce.path}
                  fill="none"
                  stroke={edgeStroke(ce.kind)}
                  strokeWidth={ce.kind === 'gate-pass' || ce.kind === 'error' || ce.kind === 'fail' ? 2 : 1.75}
                  strokeDasharray={ce.kind === 'error' || ce.kind === 'fail' ? '6 4' : undefined}
                  strokeLinecap="round"
                />
              ))}
            </svg>

            {layout.computedEdges
              .filter((ce) => Boolean(ce.pillText))
              .map((ce) => (
                <span
                  key={`pill-${ce.edge.id}`}
                  className={`wf-edge-pill ${
                    ce.kind === 'error'
                      ? 'is-error'
                      : ce.kind === 'fail'
                        ? 'is-fail'
                        : 'is-pass'
                  }`}
                  style={{ left: `${ce.labelX}px`, top: `${ce.labelY}px` }}
                >
                  {ce.pillText}
                </span>
              ))}

            {layout.positioned.map(renderNodeCard)}
          </div>
        )}

        {/* Multi-Host Replay Matrix */}
        {subView === 'replay' && (
          <div className="flex flex-col gap-3" data-testid="workflow-replay-matrix">
            {(() => {
              const replayNodes =
                selectedRun?.definitionSnapshot?.nodes?.length
                  ? selectedRun.definitionSnapshot.nodes
                  : workflow.nodes;
              const steps = selectedRun?.steps ?? [];
              if (replayNodes.length === 0) return null;
              return (
                <div
                  className="flex flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5"
                  data-testid="replay-node-selector"
                >
                  <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                    {t('workflow.replay.selectNode')}:
                  </span>
                  {replayNodes.map((n) => {
                    const nodeSteps = steps.filter((s) => s.nodeId === n.id);
                    const active = (selectedNodeId || replayNodes[0]?.id) === n.id;
                    const statusTone = nodeSteps.some(
                      (s) => s.status === 'fail' || s.status === 'error' || s.status === 'circuit_broken',
                    )
                      ? 'danger'
                      : nodeSteps.some((s) => s.status === 'waiting_hitl' || s.status === 'waiting_gate')
                        ? 'agent'
                        : nodeSteps.some((s) => s.status === 'pass')
                          ? 'success'
                          : 'neutral';
                    return (
                      <Button
                        key={n.id}
                        size="xs"
                        variant={active ? 'primary' : 'outline'}
                        aria-label={`${t('workflow.replay.selectNode')} ${n.title} (${n.id})`}
                        data-testid={`replay-node-btn-${n.id}`}
                        onClick={() => onSelectNode(n.id)}
                      >
                        <span>{n.title}</span>
                        {nodeSteps.length > 0 && (
                          <Badge variant={statusTone} className="mono text-[9.5px]">
                            {nodeSteps[0].status.toUpperCase()}
                          </Badge>
                        )}
                      </Button>
                    );
                  })}
                </div>
              );
            })()}

            {!selectedRun ? (
              <Card className="p-5 text-center text-[12px] text-[var(--rh-text-muted)]">
                {t('workflow.replay.emptyRuns')}
              </Card>
            ) : (
              <Card>
                <CardHeader>
                  <CardTitle>
                    {t('workflow.replay.matrixTitle')} ·{' '}
                    <span className="mono">{stripCjkInMono(selectedRun.id)}</span>
                  </CardTitle>
                  <Badge
                    variant={
                      selectedRun.status === 'passed'
                        ? 'success'
                        : selectedRun.status === 'waiting_hitl'
                          ? 'agent'
                          : 'warning'
                    }
                    className="mono"
                  >
                    {selectedRun.mode.toUpperCase()} · {selectedRun.status.toUpperCase()}
                  </Badge>
                </CardHeader>
                <CardContent className="flex flex-col gap-2">
                  {(selectedRun.hostIds ?? []).map((hid, idx) => {
                    const hs = selectedRun.hostStates?.[hid];
                    if (!hs) return null;
                    const stageLabel =
                      hs.stage === 'canary'
                        ? t('workflow.replay.stageCanary')
                        : hs.stage === 'rollout'
                          ? t('workflow.replay.stageRollout')
                          : `#${idx + 1}`;
                    const borderColor =
                      hs.status === 'pass'
                        ? 'var(--rh-success)'
                        : hs.status === 'waiting_hitl'
                          ? 'var(--rh-agent)'
                          : hs.status === 'skipped'
                            ? 'var(--rh-border-default)'
                            : 'var(--rh-danger)';
                    const refund = hs.refundEvidence ?? selectedRun.refundEvidence?.[hid];
                    return (
                      <div
                        key={hid}
                        className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2.5"
                        style={{ borderLeft: `3px solid ${borderColor}` }}
                        data-testid={`replay-host-row-${hid}`}
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <span className="text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                            {stageLabel}: {hs.hostName || hid}
                          </span>
                          <div className="flex items-center gap-1.5">
                            <Badge
                              variant={
                                hs.status === 'pass'
                                  ? 'success'
                                  : hs.status === 'waiting_hitl'
                                    ? 'agent'
                                    : hs.status === 'skipped'
                                      ? 'neutral'
                                      : 'danger'
                              }
                              className="mono"
                            >
                              {hs.status.toUpperCase()}
                              {hs.durationMs > 0 ? ` ${(hs.durationMs / 1000).toFixed(1)}s` : ''}
                            </Badge>
                            {(hs.status === 'fail' || hs.status === 'rolled_back' || hs.status === 'aborted') && (
                              <Button
                                size="xs"
                                variant="outline"
                                aria-label={`${t('workflow.replay.retryHost')} ${hs.hostName}`}
                                data-testid={`replay-retry-host-${hid}`}
                                onClick={() => onRetryRunHost(selectedRun.id, hid)}
                              >
                                <RotateCcwIcon className="h-3 w-3" />
                                {t('workflow.replay.retryHost')}
                              </Button>
                            )}
                            {hs.status === 'waiting_hitl' && (
                              <Button
                                size="xs"
                                variant="agent"
                                aria-label={`${t('workflow.inspector.openAgentRescue')} ${hs.hostName}`}
                                onClick={() => onOpenAgentRescue(selectedRun, hs.pendingNodeId || '')}
                              >
                                <BotIcon className="h-3 w-3" />
                                {t('workflow.inspector.openAgentRescue')}
                              </Button>
                            )}
                            {refund?.plainText && (
                              <Button
                                size="xs"
                                variant="outline"
                                aria-label={`${t('workflow.replay.copyRefund')} ${hs.hostName}`}
                                data-testid={`replay-copy-refund-${hid}`}
                                onClick={() => onCopyRefund(refund.plainText)}
                              >
                                <CopyIcon className="h-3 w-3" />
                                {t('workflow.replay.copyRefund')}
                              </Button>
                            )}
                          </div>
                        </div>
                        <div className="mt-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                          {hs.summary || hs.error}
                        </div>
                      </div>
                    );
                  })}
                </CardContent>
              </Card>
            )}
          </div>
        )}
      </div>

      {/* Figma v2 Floating Bottom Canvas Toolbar */}
      {subView === 'canvas' && (
        <div className="wf-floating-bar" data-testid="workflow-floating-toolbar">
          <div className="wf-floating-pill">
            {onTogglePalette && (
              <Button
                size="xs"
                variant="primary"
                aria-label={t('workflow.action.addBlock')}
                data-testid="wf-toggle-palette-btn"
                onClick={onTogglePalette}
              >
                <LayersIcon className="h-3 w-3" />
                <span>{t('workflow.canvas.addStep')}</span>
              </Button>
            )}
            <div className="hidden flex-wrap items-center gap-2.5 pl-1 sm:flex">
              {legendItems.map((item) => (
                <span
                  key={item.label}
                  className="inline-flex items-center gap-1 text-[11px] text-[var(--rh-text-secondary)]"
                >
                  <span
                    className="h-2 w-2 rounded-full"
                    style={{ background: item.color }}
                    aria-hidden="true"
                  />
                  <span>{item.label}</span>
                </span>
              ))}
            </div>
          </div>

          <div className="wf-floating-pill gap-1">
            {onZoomOut && (
              <Button
                size="xs"
                variant="ghost"
                aria-label={t('workflow.action.zoomOut')}
                data-testid="wf-zoom-out-btn"
                onClick={onZoomOut}
                className="h-6 w-6 p-0"
              >
                <MinusIcon className="h-3 w-3" />
              </Button>
            )}
            <span className="mono min-w-[38px] text-center text-[11px] text-[var(--rh-text-secondary)]" data-testid="wf-zoom-label">
              {zoomPct}%
            </span>
            {onZoomIn && (
              <Button
                size="xs"
                variant="ghost"
                aria-label={t('workflow.action.zoomIn')}
                data-testid="wf-zoom-in-btn"
                onClick={onZoomIn}
                className="h-6 w-6 p-0"
              >
                <PlusIcon className="h-3 w-3" />
              </Button>
            )}
            {onFitCanvas && (
              <Button
                size="xs"
                variant="ghost"
                aria-label={t('workflow.action.fitCanvas')}
                data-testid="wf-fit-canvas-btn"
                onClick={onFitCanvas}
                className="h-6 gap-1 px-2 text-[11px]"
              >
                <Maximize2Icon className="h-3 w-3" />
                <span>{t('workflow.canvas.fitLabel')}</span>
              </Button>
            )}
          </div>
        </div>
      )}
    </section>
  );
}
