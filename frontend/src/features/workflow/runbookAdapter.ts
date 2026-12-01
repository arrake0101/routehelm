import { hasCjk, translate } from '@/lib/i18n';
import { getOfficialCustomNodeDefault } from '@/lib/workflow-standalone';
import {
  ATOMIC_BLOCKS,
  CUSTOM_NODE_TYPE,
  createDefaultNodeConfig,
  defaultTargetForNodeType,
  isCustomNode,
  normalizeCustomNodeDef,
  normalizeWorkflowDefinition,
  normalizeWorkflowNode,
  type ArtifactSpec,
  type BlockMeta,
  type BranchCase,
  type CustomNodeDef,
  type ResolvedHostTarget,
  type ScriptInterpreter,
  type StepExecutionPlan,
  type WorkflowDefinition,
  type WorkflowEdge,
  type WorkflowNode,
} from '@/lib/workflow-types';
import { isZhLocale, localizeNodeTitle, localizeWorkflowText } from './workflowLocalization';

/** Maximum visual nesting depth before prompting to extract a subflow. */
export const MAX_RUNBOOK_NESTING_DEPTH = 2;

export type RunbookItemKind = 'step' | 'branch' | 'batch' | 'retry_loop';

export interface RunbookStepItem {
  kind: 'step';
  nodeId: string;
  node: WorkflowNode;
  section?: string;
  depth: number;
}

export interface RunbookBranchColumn {
  port: string;
  label: string;
  expr?: string;
  isDefault: boolean;
  items: RunbookItem[];
}

export interface RunbookBranchItem {
  kind: 'branch';
  nodeId: string;
  node: WorkflowNode;
  section?: string;
  depth: number;
  columns: RunbookBranchColumn[];
  joinNodeId?: string;
}

export interface RunbookBatchItem {
  kind: 'batch';
  nodeId: string;
  node: WorkflowNode;
  section?: string;
  depth: number;
  items: RunbookItem[];
}

export interface RunbookRetryLoopItem {
  kind: 'retry_loop';
  id: string;
  entryNodeId: string;
  branchNodeId: string;
  branchNode: WorkflowNode;
  aiNodeId: string;
  aiNode: WorkflowNode;
  passPort: string;
  retryPort: string;
  passExpr: string;
  maxIterations: number;
  section?: string;
  depth: number;
  bodyItems: RunbookItem[];
  exitTargetId?: string;
}

export type RunbookItem =
  | RunbookStepItem
  | RunbookBranchItem
  | RunbookBatchItem
  | RunbookRetryLoopItem;

export interface RunbookSectionGroup {
  id: string;
  title: string;
  isDefault: boolean;
  items: RunbookItem[];
  stepCount: number;
}

export interface RunbookTree {
  triggers: WorkflowNode[];
  items: RunbookItem[];
  sections: RunbookSectionGroup[];
  flatNodeOrder: string[];
  maxNestingDepth: number;
}

export type RunbookInsertLocation =
  | {
      kind: 'root';
      index?: number;
      afterNodeId?: string;
      beforeNodeId?: string;
      section?: string;
    }
  | {
      kind: 'branch';
      branchNodeId: string;
      port: string;
      index?: number;
    }
  | {
      kind: 'batch';
      batchNodeId: string;
      index?: number;
    }
  | {
      kind: 'loop';
      entryNodeId: string;
      branchNodeId: string;
      index?: number;
    };

export interface StepCardSummary {
  title: string;
  primaryLine: string;
  secondaryLine?: string;
  sourceBadge?: string;
  riskLevel: 'read_only' | 'write_confirm' | 'local_confirm' | 'gate' | 'ai' | 'trigger' | 'output';
  requiresConfirm: boolean;
  isOfficialDerived: boolean;
  officialOriginId?: string;
  targetLabel: string;
  /** Pure ASCII hint safe for .mono rendering (e.g. command, path, port, or cron expression). */
  monoHint?: string;
}

interface DetectedRetryLoop {
  id: string;
  entryNodeId: string;
  branchNodeId: string;
  aiNodeId: string;
  passPort: string;
  retryPort: string;
  passExpr: string;
  maxIterations: number;
  bodyNodeIds: string[];
  exitTargetId?: string;
}

const MUTATING_SHELL_SUMMARY_RE =
  /\b(rm|chmod|chown|systemctl|service|apt|apt-get|yum|dnf|apk|pacman|tee|mv|cp|mkdir|rmdir|useradd|usermod|passwd|iptables|ufw|nft|reboot|shutdown|kill|pkill|sing-box|docker|podman|install)\b|sed\s+-i|>>?|\|\s*(sh|bash)\b/i;

function deepClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function makeUniqueId(prefix: string, existingIds: Set<string>): string {
  const clean = prefix.replace(/[^a-zA-Z0-9_]+/g, '_').replace(/^_+|_+$/g, '') || 'step';
  let seq = 1;
  while (existingIds.has(`${clean}_${seq}`)) {
    seq += 1;
  }
  const id = `${clean}_${seq}`;
  existingIds.add(id);
  return id;
}

function makeEdgeId(source: string, handle: string | undefined, target: string, used: Set<string>): string {
  const base = `e_${source}_${handle || 'out'}_${target}`.replace(/[^a-zA-Z0-9_]+/g, '_');
  if (!used.has(base)) {
    used.add(base);
    return base;
  }
  let seq = 2;
  while (used.has(`${base}_${seq}`)) seq += 1;
  const id = `${base}_${seq}`;
  used.add(id);
  return id;
}

function detectInterpreterFromPath(scriptPath: string): ScriptInterpreter {
  const lower = scriptPath.trim().toLowerCase();
  if (lower.endsWith('.ps1')) return 'pwsh';
  if (lower.endsWith('.py')) return 'python3';
  if (lower.endsWith('.js') || lower.endsWith('.mjs') || lower.endsWith('.cjs')) return 'node';
  if (lower.endsWith('.bash')) return 'bash';
  if (lower.endsWith('.sh')) return 'sh';
  return 'auto';
}

function basenameOfPath(rawPath: string): string {
  const trimmed = rawPath.trim().replace(/[\\/]+$/, '');
  const parts = trimmed.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] || trimmed || 'local-script';
}

function isTriggerNode(node: WorkflowNode): boolean {
  return node.type === 'trigger.form' || node.type === 'trigger.cron';
}

function getBranchCases(node: WorkflowNode): BranchCase[] {
  const raw = Array.isArray(node.config?.cases) ? (node.config.cases as BranchCase[]) : [];
  return raw.filter((c) => c && typeof c.port === 'string' && c.port.trim().length > 0);
}

/** Detect bounded Retry / AI Tuning loops (e.g. tpl-01: step4 -> step5 -> br_quality -> ai_tune -> step4). */
function detectRetryLoops(
  nodes: WorkflowNode[],
  byId: Map<string, WorkflowNode>,
  outEdges: Map<string, WorkflowEdge[]>,
  inEdges: Map<string, WorkflowEdge[]>,
): Map<string, DetectedRetryLoop> {
  const loopsByEntry = new Map<string, DetectedRetryLoop>();
  const claimedNodes = new Set<string>();

  for (const aiNode of nodes) {
    if (aiNode.parentId) continue;
    const maxIter = Number(aiNode.config?.maxLoopIterations ?? 0);
    if (aiNode.type !== 'ai.step' || maxIter <= 0) continue;

    const aiOuts = outEdges.get(aiNode.id) ?? [];
    const backEdge = aiOuts.find((e) => e.target && e.target !== aiNode.id && byId.has(e.target));
    if (!backEdge) continue;
    const entryNodeId = backEdge.target;
    const entryNode = byId.get(entryNodeId);
    if (!entryNode || entryNode.parentId) continue;

    const aiIns = inEdges.get(aiNode.id) ?? [];
    const branchEdge = aiIns.find((e) => byId.get(e.source)?.type === 'logic.branch');
    if (!branchEdge) continue;
    const branchNode = byId.get(branchEdge.source);
    if (!branchNode || branchNode.parentId) continue;

    // Walk forward from entryNodeId to branchNode.id to collect loop body nodes
    const bodyNodeIds: string[] = [];
    const visited = new Set<string>();
    let cur: string | undefined = entryNodeId;
    let reachedBranch = false;
    let guard = 0;
    while (cur && guard < 64) {
      guard += 1;
      if (cur === branchNode.id) {
        reachedBranch = true;
        break;
      }
      if (visited.has(cur) || cur === aiNode.id) break;
      visited.add(cur);
      bodyNodeIds.push(cur);
      const nextEdge: WorkflowEdge | undefined = (outEdges.get(cur) ?? []).find(
        (e) => e.sourceHandle !== 'error' && e.target !== aiNode.id,
      );
      cur = nextEdge?.target;
    }
    if (!reachedBranch || bodyNodeIds.length === 0) continue;
    if (
      claimedNodes.has(branchNode.id) ||
      claimedNodes.has(aiNode.id) ||
      bodyNodeIds.some((id) => claimedNodes.has(id))
    ) {
      continue;
    }

    const retryPort = branchEdge.sourceHandle || 'default';
    const branchOuts = outEdges.get(branchNode.id) ?? [];
    const passEdge = branchOuts.find((e) => e.target !== aiNode.id && e.sourceHandle !== retryPort);
    const cases = getBranchCases(branchNode);
    const passPort = passEdge?.sourceHandle || cases[0]?.port || 'pass';
    const passCase = cases.find((c) => c.port === passPort) ?? cases[0];

    const loop: DetectedRetryLoop = {
      id: `loop:${entryNodeId}:${branchNode.id}`,
      entryNodeId,
      branchNodeId: branchNode.id,
      aiNodeId: aiNode.id,
      passPort,
      retryPort,
      passExpr: passCase?.expr || 'true',
      maxIterations: maxIter,
      bodyNodeIds,
      exitTargetId: passEdge?.target,
    };
    loopsByEntry.set(entryNodeId, loop);
    claimedNodes.add(branchNode.id);
    claimedNodes.add(aiNode.id);
    bodyNodeIds.forEach((id) => claimedNodes.add(id));
  }

  return loopsByEntry;
}

function collectReachableSet(
  startId: string,
  outEdges: Map<string, WorkflowEdge[]>,
  stopIds: Set<string>,
): string[] {
  const ordered: string[] = [];
  const seen = new Set<string>();
  const queue = [startId];
  while (queue.length > 0) {
    const cur = queue.shift()!;
    if (seen.has(cur) || stopIds.has(cur)) continue;
    seen.add(cur);
    ordered.push(cur);
    for (const e of outEdges.get(cur) ?? []) {
      if (e.target && !seen.has(e.target) && !stopIds.has(e.target)) {
        queue.push(e.target);
      }
    }
  }
  return ordered;
}

function findBranchJoinNode(
  armStarts: string[],
  outEdges: Map<string, WorkflowEdge[]>,
  stopIds: Set<string>,
): string | undefined {
  const nonEmpty = armStarts.filter((id) => Boolean(id) && !stopIds.has(id));
  if (nonEmpty.length < 2) return undefined;
  const reachLists = nonEmpty.map((start) => collectReachableSet(start, outEdges, stopIds));
  const reachSets = reachLists.map((list) => new Set(list));
  for (const candidate of reachLists[0]) {
    if (reachSets.every((s) => s.has(candidate))) {
      return candidate;
    }
  }
  return undefined;
}

function countStepsInItem(item: RunbookItem): number {
  if (item.kind === 'step') return 1;
  if (item.kind === 'batch') {
    return 1 + item.items.reduce((acc, child) => acc + countStepsInItem(child), 0);
  }
  if (item.kind === 'branch') {
    return (
      1 +
      item.columns.reduce(
        (acc, col) => acc + col.items.reduce((s, child) => s + countStepsInItem(child), 0),
        0,
      )
    );
  }
  // retry_loop: body steps + branch + ai step
  return 2 + item.bodyItems.reduce((acc, child) => acc + countStepsInItem(child), 0);
}

function collectFlatOrder(items: RunbookItem[], out: string[], maxDepthRef: { value: number }): void {
  for (const item of items) {
    if (item.depth > maxDepthRef.value) maxDepthRef.value = item.depth;
    if (item.kind === 'step') {
      out.push(item.nodeId);
    } else if (item.kind === 'batch') {
      out.push(item.nodeId);
      collectFlatOrder(item.items, out, maxDepthRef);
    } else if (item.kind === 'branch') {
      out.push(item.nodeId);
      for (const col of item.columns) {
        collectFlatOrder(col.items, out, maxDepthRef);
      }
    } else if (item.kind === 'retry_loop') {
      collectFlatOrder(item.bodyItems, out, maxDepthRef);
      out.push(item.branchNodeId);
      out.push(item.aiNodeId);
    }
  }
}

/**
 * Losslessly project a `WorkflowDefinition` (nodes + edges + parentId) into a structured vertical `RunbookTree`.
 * Pure logic — ZERO `@xyflow/react` dependency.
 */
export function definitionToRunbook(
  rawDef: WorkflowDefinition,
  opts?: { includeTriggers?: boolean; locale?: string },
): RunbookTree {
  const def = normalizeWorkflowDefinition(rawDef);
  const includeTriggers = Boolean(opts?.includeTriggers);
  const isZh = isZhLocale(opts?.locale || 'zh-CN');

  const byId = new Map<string, WorkflowNode>(def.nodes.map((n) => [n.id, n]));
  const outEdges = new Map<string, WorkflowEdge[]>();
  const inEdges = new Map<string, WorkflowEdge[]>();
  for (const n of def.nodes) {
    outEdges.set(n.id, []);
    inEdges.set(n.id, []);
  }
  for (const e of def.edges) {
    if (!byId.has(e.source) || !byId.has(e.target) || e.source === e.target) continue;
    outEdges.get(e.source)!.push(e);
    inEdges.get(e.target)!.push(e);
  }

  const triggers = def.nodes.filter((n) => !n.parentId && isTriggerNode(n));
  const triggerIds = new Set(triggers.map((t) => t.id));
  const retryLoops = detectRetryLoops(def.nodes, byId, outEdges, inEdges);
  const loopBackTargets = new Set(Array.from(retryLoops.values()).map((l) => l.aiNodeId));

  const visited = new Set<string>();

  const buildBatchChildren = (batchId: string, depth: number): RunbookItem[] => {
    const children = def.nodes.filter((n) => n.parentId === batchId);
    if (children.length === 0) return [];
    const childIdSet = new Set(children.map((c) => c.id));
    const childInCount = new Map<string, number>();
    for (const c of children) childInCount.set(c.id, 0);
    for (const e of def.edges) {
      if (childIdSet.has(e.source) && childIdSet.has(e.target)) {
        childInCount.set(e.target, (childInCount.get(e.target) ?? 0) + 1);
      }
    }
    const childRoots = children
      .filter((c) => (childInCount.get(c.id) ?? 0) === 0)
      .sort((a, b) => a.position.y - b.position.y || a.position.x - b.position.x);

    const items: RunbookItem[] = [];
    for (const r of childRoots) {
      items.push(...walkChain(r.id, depth, new Set(), childIdSet));
    }
    // Append any unvisited children (cycle/disconnected safety)
    for (const c of children) {
      if (!visited.has(c.id)) {
        visited.add(c.id);
        items.push({ kind: 'step', nodeId: c.id, node: c, section: c.section, depth });
      }
    }
    return items;
  };

  const walkChain = (
    startId: string | undefined,
    depth: number,
    stopIds: Set<string>,
    allowedScope?: Set<string>,
  ): RunbookItem[] => {
    const items: RunbookItem[] = [];
    let curId = startId;
    let guard = 0;

    while (curId && guard < 256) {
      guard += 1;
      if (stopIds.has(curId) || visited.has(curId)) break;
      if (allowedScope && !allowedScope.has(curId)) break;

      const node = byId.get(curId);
      if (!node) break;
      if (!includeTriggers && triggerIds.has(curId)) {
        visited.add(curId);
        const nextAfterTrigger = (outEdges.get(curId) ?? []).find((e) => e.sourceHandle !== 'error');
        curId = nextAfterTrigger?.target;
        continue;
      }

      // 1. Bounded Retry / AI Tuning Loop
      const retryLoop = retryLoops.get(curId);
      if (retryLoop && !visited.has(retryLoop.branchNodeId) && !visited.has(retryLoop.aiNodeId)) {
        const bodyItems: RunbookItem[] = [];
        for (const bodyId of retryLoop.bodyNodeIds) {
          const bNode = byId.get(bodyId);
          if (!bNode || visited.has(bodyId)) continue;
          visited.add(bodyId);
          if (bNode.type === 'logic.batch') {
            bodyItems.push({
              kind: 'batch',
              nodeId: bNode.id,
              node: bNode,
              section: bNode.section,
              depth: depth + 1,
              items: buildBatchChildren(bNode.id, depth + 2),
            });
          } else {
            bodyItems.push({
              kind: 'step',
              nodeId: bNode.id,
              node: bNode,
              section: bNode.section,
              depth: depth + 1,
            });
          }
        }
        visited.add(retryLoop.branchNodeId);
        visited.add(retryLoop.aiNodeId);
        const branchNode = byId.get(retryLoop.branchNodeId)!;
        const aiNode = byId.get(retryLoop.aiNodeId)!;
        items.push({
          kind: 'retry_loop',
          id: retryLoop.id,
          entryNodeId: retryLoop.entryNodeId,
          branchNodeId: retryLoop.branchNodeId,
          branchNode,
          aiNodeId: retryLoop.aiNodeId,
          aiNode,
          passPort: retryLoop.passPort,
          retryPort: retryLoop.retryPort,
          passExpr: retryLoop.passExpr,
          maxIterations: retryLoop.maxIterations,
          section: node.section || branchNode.section,
          depth,
          bodyItems,
          exitTargetId: retryLoop.exitTargetId,
        });
        curId = retryLoop.exitTargetId;
        continue;
      }

      // 2. Batch Container
      if (node.type === 'logic.batch') {
        visited.add(node.id);
        const batchChildren = buildBatchChildren(node.id, depth + 1);
        items.push({
          kind: 'batch',
          nodeId: node.id,
          node,
          section: node.section,
          depth,
          items: batchChildren,
        });
        const nextEdge = (outEdges.get(node.id) ?? []).find(
          (e) => e.sourceHandle !== 'error' && (!allowedScope || allowedScope.has(e.target)),
        );
        curId = nextEdge?.target;
        continue;
      }

      // 3. Conditional Branch
      if (node.type === 'logic.branch') {
        visited.add(node.id);
        const cases = getBranchCases(node);
        const outs = (outEdges.get(node.id) ?? []).filter((e) => !allowedScope || allowedScope.has(e.target));
        const portOrder: Array<{ port: string; label: string; expr?: string; isDefault: boolean }> = [];
        const seenPorts = new Set<string>();
        const loc = opts?.locale || 'zh-CN';
        for (const c of cases) {
          const port = c.port.trim();
          if (!port || seenPorts.has(port)) continue;
          seenPorts.add(port);
          const rawLabel = c.label || port;
          const localizedLabel = localizeWorkflowText(rawLabel, loc);
          portOrder.push({
            port,
            label: !isZh && hasCjk(localizedLabel) ? port : localizedLabel,
            expr: c.expr,
            isDefault: port === 'default',
          });
        }
        for (const e of outs) {
          const port = (e.sourceHandle || 'default').trim();
          if (!seenPorts.has(port)) {
            seenPorts.add(port);
            const fallbackLabel = port === 'default' ? (isZh ? '默认兜底' : 'Default') : port;
            const rawEdgeLabel = e.label || fallbackLabel;
            const localizedEdgeLabel = localizeWorkflowText(rawEdgeLabel, loc);
            portOrder.push({
              port,
              label: !isZh && hasCjk(localizedEdgeLabel) ? fallbackLabel : localizedEdgeLabel,
              isDefault: port === 'default',
            });
          }
        }
        if (!seenPorts.has('default')) {
          portOrder.push({
            port: 'default',
            label: isZh ? '默认兜底' : 'Default',
            isDefault: true,
          });
        }

        const armStarts = portOrder
          .map((p) => outs.find((e) => (e.sourceHandle || 'default') === p.port)?.target || '')
          .filter(Boolean);
        const joinNodeId = findBranchJoinNode(armStarts, outEdges, stopIds);
        const armStopIds = new Set(stopIds);
        if (joinNodeId) armStopIds.add(joinNodeId);

        const columns: RunbookBranchColumn[] = portOrder.map((p) => {
          const edge = outs.find((e) => (e.sourceHandle || 'default') === p.port);
          const colItems = edge?.target
            ? walkChain(edge.target, depth + 1, armStopIds, allowedScope)
            : [];
          return {
            port: p.port,
            label: p.label,
            ...(p.expr ? { expr: p.expr } : {}),
            isDefault: p.isDefault,
            items: colItems,
          };
        });

        items.push({
          kind: 'branch',
          nodeId: node.id,
          node,
          section: node.section,
          depth,
          columns,
          ...(joinNodeId ? { joinNodeId } : {}),
        });
        curId = joinNodeId;
        continue;
      }

      // 4. Standard Step
      visited.add(node.id);
      items.push({
        kind: 'step',
        nodeId: node.id,
        node,
        section: node.section,
        depth,
      });

      const outs = (outEdges.get(node.id) ?? []).filter(
        (e) => (!allowedScope || allowedScope.has(e.target)) && !loopBackTargets.has(e.source),
      );
      const primary =
        outs.find((e) => e.sourceHandle === 'out' || e.sourceHandle === 'approved') ??
        outs.find((e) => e.sourceHandle !== 'error') ??
        outs[0];
      curId = primary?.target;
    }

    return items;
  };

  // Start traversal from triggers (if present), else top-level root nodes with 0 non-loop incoming edges
  const topNodes = def.nodes.filter((n) => !n.parentId);
  const topItems: RunbookItem[] = [];

  if (triggers.length > 0) {
    for (const trig of triggers) {
      if (includeTriggers) {
        topItems.push(...walkChain(trig.id, 0, new Set()));
      } else {
        visited.add(trig.id);
        const outs = outEdges.get(trig.id) ?? [];
        for (const e of outs) {
          topItems.push(...walkChain(e.target, 0, new Set()));
        }
      }
    }
  }

  // Pick up any remaining top-level roots (e.g. blank workflow without trigger, or detached blocks)
  const remainingRoots = topNodes
    .filter((n) => !visited.has(n.id) && !triggerIds.has(n.id))
    .filter((n) => {
      const incomingNonLoop = (inEdges.get(n.id) ?? []).filter((e) => !loopBackTargets.has(e.source));
      return incomingNonLoop.length === 0;
    })
    .sort((a, b) => a.position.y - b.position.y || a.position.x - b.position.x);

  for (const r of remainingRoots) {
    topItems.push(...walkChain(r.id, 0, new Set()));
  }

  // Final lossless safety pass: append any node still unvisited so zero nodes are ever dropped
  const leftover = topNodes
    .filter((n) => !visited.has(n.id) && (!triggerIds.has(n.id) || includeTriggers))
    .sort((a, b) => a.position.y - b.position.y || a.position.x - b.position.x);
  for (const n of leftover) {
    topItems.push(...walkChain(n.id, 0, new Set()));
  }

  // Group top-level items into contiguous section groups
  const sections: RunbookSectionGroup[] = [];
  for (const item of topItems) {
    const secTitle = (item.section || '').trim();
    const prev = sections[sections.length - 1];
    if (prev && prev.title === secTitle) {
      prev.items.push(item);
      prev.stepCount += countStepsInItem(item);
    } else {
      sections.push({
        id: secTitle ? `sec_${sections.length}_${secTitle}` : `sec_${sections.length}_default`,
        title: secTitle,
        isDefault: secTitle === '',
        items: [item],
        stepCount: countStepsInItem(item),
      });
    }
  }

  const flatNodeOrder: string[] = [];
  const maxDepthRef = { value: 0 };
  if (includeTriggers) {
    collectFlatOrder(topItems, flatNodeOrder, maxDepthRef);
  } else {
    triggers.forEach((t) => flatNodeOrder.push(t.id));
    collectFlatOrder(topItems, flatNodeOrder, maxDepthRef);
  }

  return {
    triggers,
    items: topItems,
    sections,
    flatNodeOrder,
    maxNestingDepth: maxDepthRef.value,
  };
}

/**
 * Recompute clean, non-overlapping topological coordinates for all nodes in a `WorkflowDefinition`
 * so the lazy Read-Only Topology Overview (`TopologyOverviewModal`) always renders neatly.
 */
export function assignCleanRunbookPositions(def: WorkflowDefinition): WorkflowDefinition {
  const tree = definitionToRunbook(def, { includeTriggers: true });
  const posById = new Map<string, { x: number; y: number; width?: number; height?: number }>();

  const ROW_STEP_Y = 176;
  const COL_STEP_X = 340;

  const placeItems = (items: RunbookItem[], startX: number, startY: number): number => {
    let y = startY;
    for (const item of items) {
      if (item.kind === 'step') {
        posById.set(item.nodeId, { x: startX, y });
        y += ROW_STEP_Y;
      } else if (item.kind === 'batch') {
        const innerCount = Math.max(1, item.items.length);
        const batchHeight = Math.max(200, 96 + innerCount * 140);
        const batchWidth = 380;
        posById.set(item.nodeId, { x: startX, y, width: batchWidth, height: batchHeight });
        let cy = 68;
        for (const child of item.items) {
          if (child.kind === 'step') {
            posById.set(child.nodeId, { x: 36, y: cy });
            cy += 136;
          } else {
            cy = placeItems([child], 36, cy);
          }
        }
        y += batchHeight + 60;
      } else if (item.kind === 'branch') {
        posById.set(item.nodeId, { x: startX, y });
        const branchStartY = y + ROW_STEP_Y;
        let maxColEndY = branchStartY + 40;
        item.columns.forEach((col, colIdx) => {
          const colX = startX + colIdx * COL_STEP_X;
          const endY = placeItems(col.items, colX, branchStartY);
          if (endY > maxColEndY) maxColEndY = endY;
        });
        y = maxColEndY + 24;
      } else if (item.kind === 'retry_loop') {
        const bodyEndY = placeItems(item.bodyItems, startX, y);
        posById.set(item.branchNodeId, { x: startX, y: bodyEndY });
        posById.set(item.aiNodeId, { x: startX + COL_STEP_X, y: bodyEndY });
        y = bodyEndY + ROW_STEP_Y;
      }
    }
    return y;
  };

  placeItems(tree.items, 48, 40);

  return {
    ...def,
    nodes: def.nodes.map((n) => {
      const p = posById.get(n.id);
      if (!p) return n;
      return {
        ...n,
        position: { x: p.x, y: p.y },
        ...(typeof p.width === 'number' ? { width: p.width } : {}),
        ...(typeof p.height === 'number' ? { height: p.height } : {}),
      };
    }),
  };
}

/**
 * Rebuild a normalized `WorkflowDefinition` from a `RunbookTree` (used after structural edits),
 * keeping valid edges and clean coordinates without importing `@xyflow/react`.
 */
export function runbookToDefinition(
  baseDef: WorkflowDefinition,
  tree: RunbookTree,
): WorkflowDefinition {
  const existingErrorEdges = baseDef.edges.filter((e) => e.sourceHandle === 'error');
  const nodes: WorkflowNode[] = [];
  const seenNodeIds = new Set<string>();
  const edges: WorkflowEdge[] = [];
  const usedEdgeIds = new Set<string>();

  const pushNode = (n: WorkflowNode) => {
    if (seenNodeIds.has(n.id)) return;
    seenNodeIds.add(n.id);
    nodes.push(n);
  };

  const pushEdge = (source: string, sourceHandle: string | undefined, target: string, label?: string) => {
    if (!source || !target || source === target) return;
    if (edges.some((e) => e.source === source && (e.sourceHandle || 'out') === (sourceHandle || 'out') && e.target === target)) {
      return;
    }
    edges.push({
      id: makeEdgeId(source, sourceHandle, target, usedEdgeIds),
      source,
      sourceHandle: sourceHandle || 'out',
      target,
      ...(label ? { label } : {}),
    });
  };

  const entryOf = (item: RunbookItem): string => {
    if (item.kind === 'retry_loop') return item.entryNodeId;
    return item.nodeId;
  };

  const wireSequence = (
    items: RunbookItem[],
    nextAfterSeq?: string,
  ): Array<{ nodeId: string; handle: string }> => {
    let prevExits: Array<{ nodeId: string; handle: string }> = [];

    for (let i = 0; i < items.length; i++) {
      const item = items[i];
      const nextItem = items[i + 1];
      const nextTargetId = nextItem ? entryOf(nextItem) : nextAfterSeq;
      const curEntry = entryOf(item);

      for (const prev of prevExits) {
        pushEdge(prev.nodeId, prev.handle, curEntry);
      }

      if (item.kind === 'step') {
        pushNode(item.node);
        const exitHandle = item.node.type === 'hitl.approve' ? 'approved' : 'out';
        prevExits = [{ nodeId: item.nodeId, handle: exitHandle }];
      } else if (item.kind === 'batch') {
        pushNode(item.node);
        const childItems = item.items.map((c) =>
          c.kind === 'step' ? { ...c, node: { ...c.node, parentId: item.nodeId } } : c,
        );
        wireSequence(childItems);
        prevExits = [{ nodeId: item.nodeId, handle: 'out' }];
      } else if (item.kind === 'branch') {
        pushNode(item.node);
        const collectedExits: Array<{ nodeId: string; handle: string }> = [];
        for (const col of item.columns) {
          if (col.items.length > 0) {
            pushEdge(item.nodeId, col.port, entryOf(col.items[0]), col.label);
            const armExits = wireSequence(col.items, nextTargetId);
            collectedExits.push(...armExits);
          } else if (nextTargetId) {
            collectedExits.push({ nodeId: item.nodeId, handle: col.port });
          }
        }
        prevExits = collectedExits;
      } else if (item.kind === 'retry_loop') {
        const bodyExits = wireSequence(item.bodyItems, item.branchNodeId);
        for (const be of bodyExits) {
          pushEdge(be.nodeId, be.handle, item.branchNodeId);
        }
        pushNode(item.branchNode);
        pushNode(item.aiNode);
        pushEdge(item.branchNodeId, item.retryPort, item.aiNodeId);
        pushEdge(item.aiNodeId, 'out', item.entryNodeId);
        prevExits = [{ nodeId: item.branchNodeId, handle: item.passPort }];
      }
    }

    if (nextAfterSeq) {
      for (const prev of prevExits) {
        pushEdge(prev.nodeId, prev.handle, nextAfterSeq);
      }
      return [];
    }
    return prevExits;
  };

  for (const trig of tree.triggers) {
    pushNode(trig);
  }
  const firstMain = tree.items[0];
  if (firstMain) {
    for (const trig of tree.triggers) {
      pushEdge(trig.id, 'out', entryOf(firstMain));
    }
  }
  wireSequence(tree.items);

  // Preserve valid error fallback edges from baseDef
  for (const errEdge of existingErrorEdges) {
    if (seenNodeIds.has(errEdge.source) && seenNodeIds.has(errEdge.target)) {
      pushEdge(errEdge.source, 'error', errEdge.target, errEdge.label);
    }
  }

  return assignCleanRunbookPositions(
    normalizeWorkflowDefinition({
      ...baseDef,
      nodes,
      edges,
    }),
  );
}

// ---------------------------------------------------------------------------
// Copy-on-Insert Step Factories (Zero Reference Coupling)
// ---------------------------------------------------------------------------

export function createStepFromOfficialOrCustom(
  def: CustomNodeDef,
  opts?: {
    id?: string;
    section?: string;
    parentId?: string;
    hostId?: string;
    locale?: string;
    existingIds?: Set<string>;
  },
): WorkflowNode {
  const normalizedDef = normalizeCustomNodeDef(deepClone(def));
  const isZh = isZhLocale(opts?.locale || 'zh-CN');
  const existing = opts?.existingIds ?? new Set<string>();
  const slugBase = normalizedDef.id.replace(/^official\./, 'step_').replace(/[^a-zA-Z0-9]+/g, '_');
  const id = opts?.id || makeUniqueId(slugBase, existing);

  const inputValues: Record<string, unknown> = {};
  for (const inp of normalizedDef.inputs) {
    if (!inp.key) continue;
    // Wave 24: avoid stuffing legacy `{{inputs.targetHostId}}` into new steps; inherit Definition.targetHostIds or node.hostId instead
    if (
      inp.key === 'targetHostId' &&
      !opts?.parentId &&
      typeof inp.defaultValue === 'string' &&
      inp.defaultValue.includes('{{inputs.targetHostId}}')
    ) {
      continue;
    }
    inputValues[inp.key] = inp.defaultValue !== undefined ? inp.defaultValue : '';
  }

  const label = isZh
    ? normalizedDef.name || normalizedDef.id
    : normalizedDef.nameEn || normalizedDef.name || normalizedDef.id;

  const cfg: Record<string, unknown> = {
    customNodeId: normalizedDef.id,
    inputValues,
    timeoutSec: normalizedDef.runner?.timeoutSec ?? 90,
  };
  if (opts?.parentId) {
    cfg.hostRef = '{{item.hostId}}';
  }

  return normalizeWorkflowNode({
    id,
    type: CUSTOM_NODE_TYPE,
    customNodeId: normalizedDef.id,
    inlineDef: normalizedDef,
    ...(opts?.section ? { section: opts.section } : {}),
    ...(opts?.parentId ? { parentId: opts.parentId } : {}),
    ...(opts?.hostId ? { hostId: opts.hostId } : {}),
    label,
    target: normalizedDef.defaultTarget || 'host',
    position: { x: 48, y: 40 },
    ...(normalizedDef.defaultConcurrencyKey
      ? { concurrencyKey: normalizedDef.defaultConcurrencyKey }
      : {}),
    ...(typeof normalizedDef.defaultConcurrencyLimit === 'number'
      ? { concurrencyLimit: normalizedDef.defaultConcurrencyLimit }
      : {}),
    ruleSummary: isZh
      ? normalizedDef.description || ''
      : normalizedDef.descriptionEn || normalizedDef.description || '',
    config: cfg,
  });
}

export function createStepFromAtomicBlock(
  block: BlockMeta,
  opts?: {
    id?: string;
    section?: string;
    parentId?: string;
    hostId?: string;
    locale?: string;
    existingIds?: Set<string>;
  },
): WorkflowNode {
  const isZh = isZhLocale(opts?.locale || 'zh-CN');
  const existing = opts?.existingIds ?? new Set<string>();
  const prefix = block.type.replace(/[^a-zA-Z0-9]+/g, '_');
  const id = opts?.id || makeUniqueId(prefix, existing);
  const cfg = createDefaultNodeConfig(block.type);
  if (block.type === 'ssh.exec' || block.type === 'sftp.render') {
    if (opts?.parentId) {
      cfg.hostRef = '{{item.hostId}}';
    } else if (cfg.hostRef === '{{inputs.targetHostId}}') {
      delete cfg.hostRef;
    }
  }
  return normalizeWorkflowNode({
    id,
    type: block.type,
    ...(opts?.section ? { section: opts.section } : {}),
    ...(opts?.parentId ? { parentId: opts.parentId } : {}),
    ...(opts?.hostId ? { hostId: opts.hostId } : {}),
    label: isZh ? block.titleZh : block.titleEn,
    target: block.target || defaultTargetForNodeType(block.type),
    position: { x: 48, y: 40 },
    ...(block.isContainer ? { width: 380, height: 220 } : {}),
    ruleSummary: isZh ? block.summaryZh : block.summaryEn,
    config: cfg,
  });
}

export function createStepFromLocalPath(
  localPath: string,
  opts?: {
    isDir?: boolean;
    sha256?: string;
    interpreter?: ScriptInterpreter;
    section?: string;
    parentId?: string;
    hostId?: string;
    locale?: string;
    existingIds?: Set<string>;
  },
): WorkflowNode {
  const cleanPath = localPath.trim();
  const baseName = basenameOfPath(cleanPath);
  const isDir = Boolean(opts?.isDir);
  const interpreter = opts?.interpreter || (isDir ? 'sh' : detectInterpreterFromPath(cleanPath));
  const existing = opts?.existingIds ?? new Set<string>();
  const id = makeUniqueId(`local_${baseName}`, existing);
  const isZh = isZhLocale(opts?.locale || 'zh-CN');

  const inlineDef: CustomNodeDef = normalizeCustomNodeDef({
    id: `inline.${id}`,
    version: 1,
    name: baseName,
    nameEn: baseName,
    description: isZh ? `来自本地路径 ${cleanPath}` : `From local path ${cleanPath}`,
    descriptionEn: `From local path ${cleanPath}`,
    category: 'remote',
    origin: 'user',
    riskLevel: 'write_confirm',
    defaultTarget: 'host',
    inputs: [],
    runner: {
      kind: 'script_remote',
      source: isDir
        ? {
            kind: 'local_bundle',
            localDir: cleanPath,
            entryCommand: 'sh deploy.sh',
            interpreter,
            convertCrlfToLf: true,
          }
        : {
            kind: 'local_file',
            localPath: cleanPath,
            interpreter,
            trustedSha256: opts?.sha256 || '',
            convertCrlfToLf: true,
          },
      args: [],
      envMap: {},
      timeoutSec: 90,
    },
    outputs: [
      { key: 'stdout', label: '标准输出', labelEn: 'Standard Output', type: 'string', extractor: 'stdout' },
      { key: 'exitCode', label: '退出码', labelEn: 'Exit Code', type: 'number', extractor: 'exit_code' },
    ],
  });

  return createStepFromOfficialOrCustom(inlineDef, {
    id,
    section: opts?.section,
    parentId: opts?.parentId,
    hostId: opts?.hostId,
    locale: opts?.locale,
    existingIds: existing,
  });
}

/**
 * Wave 24: Bind real default target hosts onto a newly created or cloned playbook,
 * cleaning legacy `{{inputs.targetHostId}}` placeholders so steps transparently inherit `targetHostIds`.
 */
export function bindPlaybookDefaultHosts(
  rawDef: WorkflowDefinition,
  hostIds: string[],
): WorkflowDefinition {
  const def = normalizeWorkflowDefinition(rawDef);
  const cleanHostIds = Array.from(
    new Set(hostIds.map((h) => h.trim()).filter(Boolean)),
  );
  const cleanedNodes = def.nodes.map((node) => {
    const nextCfg = { ...node.config };
    if (nextCfg.hostRef === '{{inputs.targetHostId}}') {
      delete nextCfg.hostRef;
    }
    if (nextCfg.targetHostId === '{{inputs.targetHostId}}') {
      delete nextCfg.targetHostId;
    }
    if (
      nextCfg.inputValues &&
      typeof nextCfg.inputValues === 'object' &&
      !Array.isArray(nextCfg.inputValues)
    ) {
      const iv = { ...(nextCfg.inputValues as Record<string, unknown>) };
      if (iv.targetHostId === '{{inputs.targetHostId}}') {
        delete iv.targetHostId;
      }
      nextCfg.inputValues = iv;
    }
    return normalizeWorkflowNode({ ...node, config: nextCfg });
  });
  return normalizeWorkflowDefinition({
    ...def,
    targetHostIds: cleanHostIds,
    nodes: cleanedNodes,
  });
}

/**
 * Wave 24: Resolve the effective real host target(s) for a step (`node.hostId` override > legacy concrete `hostRef` > `workflow.targetHostIds`).
 */
export function resolveStepHostTargets(
  workflow: Pick<WorkflowDefinition, 'targetHostIds'>,
  node: Pick<WorkflowNode, 'hostId' | 'config'>,
  hosts: Array<{ id: string; name: string; host?: string; port?: number; sshRouteMode?: string }>,
): ResolvedHostTarget[] {
  const makeTarget = (hid: string, inherited: boolean): ResolvedHostTarget => {
    const clean = hid.trim();
    const hit = hosts.find((h) => h.id === clean);
    if (!hit) {
      return {
        id: clean,
        name: clean,
        address: '',
        sshRouteMode: 'system',
        missing: true,
        inherited,
      };
    }
    const hostAddr = hit.host
      ? hit.host.includes(':') && !hit.host.startsWith('[')
        ? `[${hit.host}]:${hit.port || 22}`
        : `${hit.host}:${hit.port || 22}`
      : '';
    return {
      id: hit.id,
      name: hit.name || hit.id,
      address: hostAddr,
      sshRouteMode: hit.sshRouteMode || 'system',
      missing: false,
      inherited,
    };
  };

  if (node.hostId && node.hostId.trim()) {
    return [makeTarget(node.hostId, false)];
  }
  const cfgHostRef = typeof node.config?.hostRef === 'string' ? node.config.hostRef.trim() : '';
  if (cfgHostRef && !cfgHostRef.includes('{{')) {
    return [makeTarget(cfgHostRef, false)];
  }
  const wfHosts = Array.isArray(workflow.targetHostIds)
    ? workflow.targetHostIds.map((h) => h.trim()).filter(Boolean)
    : [];
  return wfHosts.map((hid) => makeTarget(hid, true));
}

export function createStepCopiedFromNode(
  sourceNode: WorkflowNode,
  opts?: {
    customNodes?: CustomNodeDef[];
    section?: string;
    parentId?: string;
    existingIds?: Set<string>;
  },
): WorkflowNode {
  const existing = opts?.existingIds ?? new Set<string>();
  const cloned = normalizeWorkflowNode(deepClone(sourceNode));
  const id = makeUniqueId(cloned.id.replace(/_\d+$/, ''), existing);

  // Materialize inlineDef on copy so the pasted step is 100% self-contained
  let inlineDef = cloned.inlineDef;
  if (!inlineDef && isCustomNode(cloned) && cloned.customNodeId) {
    const matched =
      opts?.customNodes?.find((c) => c.id === cloned.customNodeId) ??
      getOfficialCustomNodeDefault(cloned.customNodeId);
    if (matched) {
      inlineDef = normalizeCustomNodeDef(deepClone(matched));
    }
  }

  return normalizeWorkflowNode({
    ...cloned,
    id,
    ...(inlineDef ? { inlineDef } : {}),
    ...(opts?.section !== undefined ? { section: opts.section } : {}),
    parentId: opts?.parentId,
  });
}

export function createSubflowCallStep(
  targetWorkflow: WorkflowDefinition,
  opts?: {
    section?: string;
    parentId?: string;
    locale?: string;
    existingIds?: Set<string>;
  },
): WorkflowNode {
  const existing = opts?.existingIds ?? new Set<string>();
  const id = makeUniqueId(`subflow_${targetWorkflow.id}`, existing);
  const isZh = isZhLocale(opts?.locale || 'zh-CN');
  const subflowInputMap: Record<string, string> = {};
  for (const field of targetWorkflow.inputsSchema ?? []) {
    if (field.key) {
      subflowInputMap[field.key] = `{{inputs.${field.key}}}`;
    }
  }
  const inlineDef: CustomNodeDef = normalizeCustomNodeDef({
    id: `subflow.${targetWorkflow.id}`,
    version: 1,
    name: isZh ? `调用子流程 · ${targetWorkflow.name}` : `Call Subflow · ${targetWorkflow.name}`,
    nameEn: `Call Subflow · ${targetWorkflow.name}`,
    description: targetWorkflow.description || targetWorkflow.name,
    descriptionEn: targetWorkflow.description || targetWorkflow.name,
    category: 'logic',
    origin: 'user',
    riskLevel: 'read_only',
    defaultTarget: 'memory',
    inputs: (targetWorkflow.inputsSchema ?? []).map((f) => ({ ...f })),
    runner: {
      kind: 'subflow',
      subflowWorkflowId: targetWorkflow.id,
      subflowInputMap,
      timeoutSec: 300,
    },
    outputs: [
      { key: 'summary', label: '子流程摘要', labelEn: 'Subflow Summary', type: 'string', extractor: 'stdout' },
    ],
  });
  return createStepFromOfficialOrCustom(inlineDef, {
    id,
    section: opts?.section,
    parentId: opts?.parentId,
    locale: opts?.locale,
    existingIds: existing,
  });
}

// ---------------------------------------------------------------------------
// Nesting Depth Guard & One-Click "Extract to Subflow"
// ---------------------------------------------------------------------------

/** Compute the nesting depth (0 = root, 1 = inside 1 container, 2 = inside 2 containers). */
export function computeNodeNestingDepth(def: WorkflowDefinition, nodeId: string): number {
  const tree = definitionToRunbook(def);
  const search = (items: RunbookItem[]): number => {
    for (const item of items) {
      if (item.kind === 'step' && item.nodeId === nodeId) return item.depth;
      if (item.kind === 'batch') {
        if (item.nodeId === nodeId) return item.depth;
        const found = search(item.items);
        if (found >= 0) return found;
      }
      if (item.kind === 'branch') {
        if (item.nodeId === nodeId) return item.depth;
        for (const col of item.columns) {
          const found = search(col.items);
          if (found >= 0) return found;
        }
      }
      if (item.kind === 'retry_loop') {
        if (
          item.entryNodeId === nodeId ||
          item.branchNodeId === nodeId ||
          item.aiNodeId === nodeId
        ) {
          return item.depth;
        }
        const found = search(item.bodyItems);
        if (found >= 0) return found;
      }
    }
    return -1;
  };
  const found = search(tree.items);
  return found >= 0 ? found : 0;
}

export function isNestingLimitReached(
  def: WorkflowDefinition,
  containerNodeId?: string,
): boolean {
  if (!containerNodeId) return false;
  const depth = computeNodeNestingDepth(def, containerNodeId);
  return depth + 1 >= MAX_RUNBOOK_NESTING_DEPTH;
}

function collectSubtreeNodeIds(item: RunbookItem, out: Set<string>): void {
  if (item.kind === 'step') {
    out.add(item.nodeId);
  } else if (item.kind === 'batch') {
    out.add(item.nodeId);
    item.items.forEach((c) => collectSubtreeNodeIds(c, out));
  } else if (item.kind === 'branch') {
    out.add(item.nodeId);
    item.columns.forEach((col) => col.items.forEach((c) => collectSubtreeNodeIds(c, out)));
  } else if (item.kind === 'retry_loop') {
    item.bodyItems.forEach((c) => collectSubtreeNodeIds(c, out));
    out.add(item.branchNodeId);
    out.add(item.aiNodeId);
  }
}

function findRunbookItemByNodeId(items: RunbookItem[], targetNodeId: string): RunbookItem | null {
  for (const item of items) {
    if (
      (item.kind === 'step' && item.nodeId === targetNodeId) ||
      (item.kind === 'batch' && item.nodeId === targetNodeId) ||
      (item.kind === 'branch' && item.nodeId === targetNodeId) ||
      (item.kind === 'retry_loop' &&
        (item.entryNodeId === targetNodeId ||
          item.branchNodeId === targetNodeId ||
          item.id === targetNodeId))
    ) {
      return item;
    }
    if (item.kind === 'batch') {
      const hit = findRunbookItemByNodeId(item.items, targetNodeId);
      if (hit) return hit;
    } else if (item.kind === 'branch') {
      for (const col of item.columns) {
        const hit = findRunbookItemByNodeId(col.items, targetNodeId);
        if (hit) return hit;
      }
    } else if (item.kind === 'retry_loop') {
      const hit = findRunbookItemByNodeId(item.bodyItems, targetNodeId);
      if (hit) return hit;
    }
  }
  return null;
}

/**
 * Extract a branch, batch, retry_loop, or step into a standalone reusable subflow `WorkflowDefinition`
 * and replace it in the parent workflow with a single `subflow` call step.
 */
export function extractToSubflow(
  rawDef: WorkflowDefinition,
  targetNodeId: string,
  opts?: { subflowName?: string; locale?: string },
): { subflowDef: WorkflowDefinition; parentWorkflow: WorkflowDefinition; callNode: WorkflowNode } {
  const def = normalizeWorkflowDefinition(rawDef);
  const tree = definitionToRunbook(def);
  const isZh = isZhLocale(opts?.locale || 'zh-CN');
  const foundItem = findRunbookItemByNodeId(tree.items, targetNodeId);
  const extractedIds = new Set<string>();
  if (foundItem) {
    collectSubtreeNodeIds(foundItem, extractedIds);
  } else {
    extractedIds.add(targetNodeId);
  }

  const targetNode = def.nodes.find((n) => n.id === targetNodeId) ?? def.nodes[0];
  const subflowId = `wf-sub-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 5)}`;
  const subflowName =
    opts?.subflowName?.trim() ||
    (isZh ? `${targetNode?.label || '子流程'} (提取)` : `${targetNode?.label || 'Subflow'} (Extracted)`);

  const triggerNode: WorkflowNode = normalizeWorkflowNode({
    id: 'trg_subflow_form',
    type: 'trigger.form',
    label: isZh ? '子流程参数入口' : 'Subflow Inputs',
    target: 'memory',
    position: { x: 48, y: 40 },
    config: { inputsSchema: deepClone(def.inputsSchema ?? []) },
  });

  const subNodes = def.nodes
    .filter((n) => extractedIds.has(n.id))
    .map((n) => {
      const cloned = deepClone(n);
      if (cloned.parentId && !extractedIds.has(cloned.parentId)) {
        delete cloned.parentId;
      }
      return cloned;
    });
  const subEdges = def.edges
    .filter((e) => extractedIds.has(e.source) && extractedIds.has(e.target))
    .map((e) => deepClone(e));

  const entryId =
    foundItem?.kind === 'retry_loop'
      ? foundItem.entryNodeId
      : foundItem
        ? foundItem.nodeId
        : targetNodeId;
  if (entryId) {
    subEdges.unshift({
      id: `e_sub_entry_${entryId}`,
      source: triggerNode.id,
      sourceHandle: 'out',
      target: entryId,
    });
  }

  const subflowDef = assignCleanRunbookPositions(
    normalizeWorkflowDefinition({
      id: subflowId,
      version: 2,
      name: subflowName,
      description: isZh
        ? `从「${def.name}」提取的可复用子流程`
        : `Reusable subflow extracted from "${def.name}"`,
      isOfficial: false,
      cronEnabled: false,
      defaultMode: def.defaultMode || 'serial',
      defaultFailPolicy: def.defaultFailPolicy || 'stop_on_error',
      inputsSchema: deepClone(def.inputsSchema ?? []),
      nodes: [triggerNode, ...subNodes],
      edges: subEdges,
    }),
  );

  const existingIds = new Set(def.nodes.map((n) => n.id));
  const callNode = createSubflowCallStep(subflowDef, {
    section: targetNode?.section,
    parentId: targetNode?.parentId && !extractedIds.has(targetNode.parentId) ? targetNode.parentId : undefined,
    locale: opts?.locale,
    existingIds,
  });

  // Replace extracted nodes in parent workflow with callNode & rewire incoming/outgoing edges
  const incomingToSubtree = def.edges.filter(
    (e) => !extractedIds.has(e.source) && extractedIds.has(e.target),
  );
  const outgoingFromSubtree = def.edges.filter(
    (e) => extractedIds.has(e.source) && !extractedIds.has(e.target),
  );

  // Rewrite any downstream `steps.<extractedId>` references to `steps.<callNode.id>`
  // so the parent workflow remains 100% valid after extracting a subtree into a subflow.
  const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const extractedList = Array.from(extractedIds).filter(Boolean);
  const stepRefRe =
    extractedList.length > 0
      ? new RegExp(
          `(?<![a-zA-Z0-9_-])steps\\.(?:${extractedList.map(escapeRegExp).join('|')})(?=[.\\s}'\\"\\]]|$)`,
          'g',
        )
      : null;

  const rewriteRefs = <T,>(val: T): T => {
    if (!stepRefRe) return val;
    if (typeof val === 'string') {
      return val.replace(stepRefRe, `steps.${callNode.id}`) as unknown as T;
    }
    if (Array.isArray(val)) {
      return val.map((item) => rewriteRefs(item)) as unknown as T;
    }
    if (val && typeof val === 'object') {
      const nextObj: Record<string, unknown> = {};
      for (const [k, v] of Object.entries(val as Record<string, unknown>)) {
        nextObj[k] = rewriteRefs(v);
      }
      return nextObj as T;
    }
    return val;
  };

  const remainingNodes = def.nodes
    .filter((n) => !extractedIds.has(n.id))
    .map((n) =>
      normalizeWorkflowNode({
        ...n,
        config: rewriteRefs(deepClone(n.config)),
        ...(n.concurrencyKey ? { concurrencyKey: rewriteRefs(n.concurrencyKey) } : {}),
        ...(n.ruleSummary ? { ruleSummary: rewriteRefs(n.ruleSummary) } : {}),
        ...(n.inlineDef ? { inlineDef: rewriteRefs(deepClone(n.inlineDef)) } : {}),
      }),
    );
  remainingNodes.push(callNode);

  const usedEdges = new Set<string>();
  const nextEdges: WorkflowEdge[] = [];
  for (const e of def.edges) {
    if (!extractedIds.has(e.source) && !extractedIds.has(e.target)) {
      usedEdges.add(e.id);
      nextEdges.push(e);
    }
  }
  for (const inc of incomingToSubtree) {
    nextEdges.push({
      id: makeEdgeId(inc.source, inc.sourceHandle, callNode.id, usedEdges),
      source: inc.source,
      sourceHandle: inc.sourceHandle || 'out',
      target: callNode.id,
      ...(inc.label ? { label: inc.label } : {}),
    });
  }
  const wiredTargets = new Set<string>();
  for (const out of outgoingFromSubtree) {
    if (wiredTargets.has(out.target)) continue;
    wiredTargets.add(out.target);
    nextEdges.push({
      id: makeEdgeId(callNode.id, 'out', out.target, usedEdges),
      source: callNode.id,
      sourceHandle: 'out',
      target: out.target,
    });
  }

  const parentWorkflow = assignCleanRunbookPositions(
    normalizeWorkflowDefinition({
      ...def,
      nodes: remainingNodes,
      edges: nextEdges,
    }),
  );

  return { subflowDef, parentWorkflow, callNode };
}

// ---------------------------------------------------------------------------
// Structural Runbook Mutations (Insert, Reorder, Delete, Update, Retry Loop)
// ---------------------------------------------------------------------------

function spliceItemAt<T>(arr: T[], item: T, index?: number): T[] {
  const next = [...arr];
  if (typeof index === 'number' && index >= 0 && index <= next.length) {
    next.splice(index, 0, item);
  } else {
    next.push(item);
  }
  return next;
}

function insertIntoTree(
  items: RunbookItem[],
  newItem: RunbookItem,
  loc: RunbookInsertLocation,
): RunbookItem[] {
  if (loc.kind === 'root') {
    if (loc.afterNodeId) {
      const idx = items.findIndex((it) =>
        it.kind === 'retry_loop'
          ? it.entryNodeId === loc.afterNodeId || it.branchNodeId === loc.afterNodeId || it.id === loc.afterNodeId
          : it.nodeId === loc.afterNodeId,
      );
      if (idx >= 0) return spliceItemAt(items, newItem, idx + 1);
    }
    if (loc.beforeNodeId) {
      const idx = items.findIndex((it) =>
        it.kind === 'retry_loop'
          ? it.entryNodeId === loc.beforeNodeId || it.branchNodeId === loc.beforeNodeId || it.id === loc.beforeNodeId
          : it.nodeId === loc.beforeNodeId,
      );
      if (idx >= 0) return spliceItemAt(items, newItem, idx);
    }
    return spliceItemAt(items, newItem, loc.index);
  }

  return items.map((item) => {
    if (loc.kind === 'batch' && item.kind === 'batch' && item.nodeId === loc.batchNodeId) {
      const childItem: RunbookItem =
        newItem.kind === 'step'
          ? { ...newItem, depth: item.depth + 1, node: { ...newItem.node, parentId: item.nodeId } }
          : { ...newItem, depth: item.depth + 1 };
      return {
        ...item,
        items: spliceItemAt(item.items, childItem, loc.index),
      };
    }
    if (loc.kind === 'branch' && item.kind === 'branch' && item.nodeId === loc.branchNodeId) {
      return {
        ...item,
        columns: item.columns.map((col) =>
          col.port === loc.port
            ? { ...col, items: spliceItemAt(col.items, { ...newItem, depth: item.depth + 1 }, loc.index) }
            : col,
        ),
      };
    }
    if (
      loc.kind === 'loop' &&
      item.kind === 'retry_loop' &&
      (item.entryNodeId === loc.entryNodeId || item.branchNodeId === loc.branchNodeId)
    ) {
      const nextBody = spliceItemAt(item.bodyItems, { ...newItem, depth: item.depth + 1 }, loc.index);
      const firstBody = nextBody[0];
      return {
        ...item,
        entryNodeId: firstBody?.kind === 'step' ? firstBody.nodeId : item.entryNodeId,
        bodyItems: nextBody,
      };
    }

    // Recurse into nested containers
    if (item.kind === 'batch') {
      return { ...item, items: insertIntoTree(item.items, newItem, loc) };
    }
    if (item.kind === 'branch') {
      return {
        ...item,
        columns: item.columns.map((col) => ({
          ...col,
          items: insertIntoTree(col.items, newItem, loc),
        })),
      };
    }
    if (item.kind === 'retry_loop') {
      return { ...item, bodyItems: insertIntoTree(item.bodyItems, newItem, loc) };
    }
    return item;
  });
}

function buildRunbookItemForNewNode(node: WorkflowNode, locale = 'zh-CN'): RunbookItem {
  const isZh = isZhLocale(locale);
  if (node.type === 'logic.batch') {
    return { kind: 'batch', nodeId: node.id, node, section: node.section, depth: 0, items: [] };
  }
  if (node.type === 'logic.branch') {
    const cases = getBranchCases(node);
    const cols: RunbookBranchColumn[] = cases.map((c) => ({
      port: c.port,
      label: c.label || c.port,
      expr: c.expr,
      isDefault: c.port === 'default',
      items: [],
    }));
    if (!cols.some((c) => c.port === 'default')) {
      cols.push({
        port: 'default',
        label: isZh ? '默认兜底' : 'Default',
        isDefault: true,
        items: [],
      });
    }
    return { kind: 'branch', nodeId: node.id, node, section: node.section, depth: 0, columns: cols };
  }
  return { kind: 'step', nodeId: node.id, node, section: node.section, depth: 0 };
}

/** Insert a newly constructed `WorkflowNode` into a Runbook location and automatically rewire edges & coordinates. */
export function insertStepIntoWorkflow(
  rawDef: WorkflowDefinition,
  rawNode: WorkflowNode,
  location: RunbookInsertLocation = { kind: 'root' },
  locale = 'zh-CN',
): WorkflowDefinition {
  const def = normalizeWorkflowDefinition(rawDef);
  const existingIds = new Set(def.nodes.map((n) => n.id));
  const node = normalizeWorkflowNode({
    ...deepClone(rawNode),
    id: existingIds.has(rawNode.id) ? makeUniqueId(rawNode.id, existingIds) : rawNode.id,
    ...(location.kind === 'root' && location.section && !rawNode.section
      ? { section: location.section }
      : {}),
    ...(location.kind === 'batch' ? { parentId: location.batchNodeId } : {}),
  });

  // Ensure workflow has a trigger.form node so DAG validation stays happy even starting from empty
  const tree = definitionToRunbook(def, { locale });
  if (tree.triggers.length === 0 && !isTriggerNode(node)) {
    const isZh = isZhLocale(locale);
    tree.triggers = [
      normalizeWorkflowNode({
        id: makeUniqueId('trg_form', existingIds),
        type: 'trigger.form',
        label: isZh ? '表单参数启动' : 'Form Launch Trigger',
        target: 'memory',
        position: { x: 48, y: 40 },
        config: { inputsSchema: deepClone(def.inputsSchema ?? []) },
      }),
    ];
  }

  if (isTriggerNode(node)) {
    tree.triggers = [...tree.triggers, node];
    return runbookToDefinition(def, tree);
  }

  const newItem = buildRunbookItemForNewNode(node, locale);
  const nextTree: RunbookTree = {
    ...tree,
    items: insertIntoTree(tree.items, newItem, location),
  };
  return runbookToDefinition(def, nextTree);
}

/** Insert a pre-wired bounded Retry / AI Tuning Loop container at `location`. */
export function insertRetryLoopIntoWorkflow(
  rawDef: WorkflowDefinition,
  location: RunbookInsertLocation = { kind: 'root' },
  locale = 'zh-CN',
): WorkflowDefinition {
  const def = normalizeWorkflowDefinition(rawDef);
  const isZh = isZhLocale(locale);
  const existingIds = new Set(def.nodes.map((n) => n.id));
  const section = location.kind === 'root' ? location.section : undefined;

  const actionNode = createStepFromAtomicBlock(
    ATOMIC_BLOCKS.find((b) => b.type === 'ssh.exec')!,
    {
      id: makeUniqueId('loop_action', existingIds),
      section,
      locale,
      existingIds,
    },
  );
  const branchNode = normalizeWorkflowNode({
    id: makeUniqueId('loop_check', existingIds),
    type: 'logic.branch',
    label: isZh ? '达标判定' : 'Quality Check',
    target: 'memory',
    position: { x: 48, y: 200 },
    ...(section ? { section } : {}),
    config: {
      cases: [
        {
          port: 'pass',
          label: isZh ? '达标继续' : 'Pass',
          expr: `steps.${actionNode.id}.output.exitCode == 0`,
        },
      ],
    },
  });
  const aiNode = normalizeWorkflowNode({
    id: makeUniqueId('loop_ai_tune', existingIds),
    type: 'ai.step',
    label: isZh ? 'AI 诊断调优' : 'AI Diagnose & Tune',
    target: 'ai',
    position: { x: 380, y: 200 },
    ...(section ? { section } : {}),
    config: {
      promptTemplate: isZh
        ? '步骤执行未达标，请分析输出并给出重试参数建议。'
        : 'Step check did not pass. Diagnose the output and suggest tuning for the next retry.',
      allowedTools: ['vps_facts_read', 'logs_search'],
      maxToolSteps: 3,
      maxLoopIterations: 2,
    },
  });

  const loopItem: RunbookRetryLoopItem = {
    kind: 'retry_loop',
    id: `loop:${actionNode.id}:${branchNode.id}`,
    entryNodeId: actionNode.id,
    branchNodeId: branchNode.id,
    branchNode,
    aiNodeId: aiNode.id,
    aiNode,
    passPort: 'pass',
    retryPort: 'default',
    passExpr: `steps.${actionNode.id}.output.exitCode == 0`,
    maxIterations: 2,
    section,
    depth: 0,
    bodyItems: [{ kind: 'step', nodeId: actionNode.id, node: actionNode, section, depth: 1 }],
  };

  const tree = definitionToRunbook(def, { locale });
  if (tree.triggers.length === 0) {
    tree.triggers = [
      normalizeWorkflowNode({
        id: makeUniqueId('trg_form', existingIds),
        type: 'trigger.form',
        label: isZh ? '表单参数启动' : 'Form Launch Trigger',
        target: 'memory',
        position: { x: 48, y: 40 },
        config: { inputsSchema: deepClone(def.inputsSchema ?? []) },
      }),
    ];
  }
  const nextTree: RunbookTree = {
    ...tree,
    items: insertIntoTree(tree.items, loopItem, location),
  };
  return runbookToDefinition(def, nextTree);
}

function reorderInList(items: RunbookItem[], nodeId: string, delta: -1 | 1): { items: RunbookItem[]; moved: boolean } {
  const idx = items.findIndex((it) =>
    it.kind === 'retry_loop'
      ? it.entryNodeId === nodeId || it.branchNodeId === nodeId || it.id === nodeId
      : it.nodeId === nodeId,
  );
  if (idx >= 0) {
    const nextIdx = idx + delta;
    if (nextIdx < 0 || nextIdx >= items.length) return { items, moved: false };
    const next = [...items];
    const [picked] = next.splice(idx, 1);
    next.splice(nextIdx, 0, picked);
    return { items: next, moved: true };
  }

  let moved = false;
  const next = items.map((item) => {
    if (moved) return item;
    if (item.kind === 'batch') {
      const res = reorderInList(item.items, nodeId, delta);
      if (res.moved) {
        moved = true;
        return { ...item, items: res.items };
      }
    } else if (item.kind === 'branch') {
      const nextCols = item.columns.map((col) => {
        if (moved) return col;
        const res = reorderInList(col.items, nodeId, delta);
        if (res.moved) {
          moved = true;
          return { ...col, items: res.items };
        }
        return col;
      });
      if (moved) return { ...item, columns: nextCols };
    } else if (item.kind === 'retry_loop') {
      const res = reorderInList(item.bodyItems, nodeId, delta);
      if (res.moved) {
        moved = true;
        const first = res.items[0];
        return {
          ...item,
          entryNodeId: first?.kind === 'step' ? first.nodeId : item.entryNodeId,
          bodyItems: res.items,
        };
      }
    }
    return item;
  });
  return { items: next, moved };
}

/** Move a step (or container) up or down within its immediate sequence and rewire edges automatically. */
export function reorderWorkflowStep(
  rawDef: WorkflowDefinition,
  nodeId: string,
  direction: 'up' | 'down',
  locale = 'zh-CN',
): WorkflowDefinition {
  const def = normalizeWorkflowDefinition(rawDef);
  const tree = definitionToRunbook(def, { locale });
  const delta = direction === 'up' ? -1 : 1;
  const res = reorderInList(tree.items, nodeId, delta);
  if (!res.moved) return def;
  return runbookToDefinition(def, { ...tree, items: res.items });
}

/** Move a step (or container) to a specific index within its immediate sequence (for drag-and-drop). */
export function moveWorkflowStepToIndex(
  rawDef: WorkflowDefinition,
  nodeId: string,
  targetIndex: number,
  locale = 'zh-CN',
): WorkflowDefinition {
  const def = normalizeWorkflowDefinition(rawDef);
  const tree = definitionToRunbook(def, { locale });

  const moveInList = (items: RunbookItem[]): { items: RunbookItem[]; moved: boolean } => {
    const idx = items.findIndex((it) =>
      it.kind === 'retry_loop'
        ? it.entryNodeId === nodeId || it.branchNodeId === nodeId || it.id === nodeId
        : it.nodeId === nodeId,
    );
    if (idx >= 0) {
      const clamped = Math.max(0, Math.min(items.length - 1, targetIndex));
      if (clamped === idx) return { items, moved: false };
      const next = [...items];
      const [picked] = next.splice(idx, 1);
      next.splice(clamped, 0, picked);
      return { items: next, moved: true };
    }
    let moved = false;
    const next = items.map((item) => {
      if (moved) return item;
      if (item.kind === 'batch') {
        const res = moveInList(item.items);
        if (res.moved) {
          moved = true;
          return { ...item, items: res.items };
        }
      } else if (item.kind === 'branch') {
        const nextCols = item.columns.map((col) => {
          if (moved) return col;
          const res = moveInList(col.items);
          if (res.moved) {
            moved = true;
            return { ...col, items: res.items };
          }
          return col;
        });
        if (moved) return { ...item, columns: nextCols };
      } else if (item.kind === 'retry_loop') {
        const res = moveInList(item.bodyItems);
        if (res.moved) {
          moved = true;
          const first = res.items[0];
          return {
            ...item,
            entryNodeId: first?.kind === 'step' ? first.nodeId : item.entryNodeId,
            bodyItems: res.items,
          };
        }
      }
      return item;
    });
    return { items: next, moved };
  };

  const res = moveInList(tree.items);
  if (!res.moved) return def;
  return runbookToDefinition(def, { ...tree, items: res.items });
}

function removeFromTree(items: RunbookItem[], nodeId: string): RunbookItem[] {
  const out: RunbookItem[] = [];
  for (const item of items) {
    if (item.kind === 'step' && item.nodeId === nodeId) continue;
    if (item.kind === 'batch') {
      if (item.nodeId === nodeId) continue;
      out.push({ ...item, items: removeFromTree(item.items, nodeId) });
      continue;
    }
    if (item.kind === 'branch') {
      if (item.nodeId === nodeId) continue;
      out.push({
        ...item,
        columns: item.columns.map((col) => ({
          ...col,
          items: removeFromTree(col.items, nodeId),
        })),
      });
      continue;
    }
    if (item.kind === 'retry_loop') {
      if (item.id === nodeId || item.branchNodeId === nodeId || item.aiNodeId === nodeId) {
        // Removing the loop wrapper/check keeps remaining body steps intact in place!
        out.push(...item.bodyItems.map((b) => ({ ...b, depth: item.depth })));
        continue;
      }
      const nextBody = removeFromTree(item.bodyItems, nodeId);
      if (nextBody.length === 0) continue;
      const first = nextBody[0];
      out.push({
        ...item,
        entryNodeId: first?.kind === 'step' ? first.nodeId : item.entryNodeId,
        bodyItems: nextBody,
      });
      continue;
    }
    out.push(item);
  }
  return out;
}

/** Delete a step (or container) from the Runbook and cleanly splice neighboring edges. */
export function deleteStepFromWorkflow(
  rawDef: WorkflowDefinition,
  nodeId: string,
  locale = 'zh-CN',
): WorkflowDefinition {
  const def = normalizeWorkflowDefinition(rawDef);
  const tree = definitionToRunbook(def, { locale });
  const nextTriggers = tree.triggers.filter((t) => t.id !== nodeId);
  const nextItems = removeFromTree(tree.items, nodeId);
  return runbookToDefinition(def, {
    ...tree,
    triggers: nextTriggers,
    items: nextItems,
  });
}

/** Immutably patch one node inside a `WorkflowDefinition` while preserving all edges and normalization. */
export function updateStepInWorkflow(
  rawDef: WorkflowDefinition,
  nodeId: string,
  patch: Partial<WorkflowNode>,
): WorkflowDefinition {
  const def = normalizeWorkflowDefinition(rawDef);
  let nextInputsSchema = def.inputsSchema;
  const nextNodes = def.nodes.map((n) => {
    if (n.id !== nodeId) return n;
    const merged: WorkflowNode = normalizeWorkflowNode({
      ...n,
      ...patch,
      id: n.id,
      config: patch.config ? { ...patch.config } : n.config,
      ...(patch.policy !== undefined ? { policy: patch.policy ? { ...patch.policy } : undefined } : {}),
      ...(patch.inlineDef !== undefined
        ? { inlineDef: patch.inlineDef ? normalizeCustomNodeDef(patch.inlineDef) : undefined }
        : {}),
    });
    if (merged.type === 'trigger.form' && Array.isArray(merged.config?.inputsSchema)) {
      nextInputsSchema = merged.config.inputsSchema as WorkflowDefinition['inputsSchema'];
    }
    return merged;
  });

  return normalizeWorkflowDefinition({
    ...def,
    ...(nextInputsSchema ? { inputsSchema: nextInputsSchema } : {}),
    nodes: nextNodes,
  });
}

// ---------------------------------------------------------------------------
// Human-Readable 1-2 Line Step Summary Generator (Zero CJK in monoHint)
// ---------------------------------------------------------------------------

function resolveHostLabel(
  hostRef: unknown,
  hosts: Array<{ id: string; name: string; host?: string; port?: number }>,
  isZh: boolean,
  explicitHostId?: string,
  workflowTargetHostIds?: string[],
  plan?: StepExecutionPlan | null,
): string {
  if (plan?.resolvedHosts && plan.resolvedHosts.length > 0) {
    const first = plan.resolvedHosts[0];
    if (first.missing) {
      return isZh ? `缺失主机 (${first.id})` : `Missing host (${first.id})`;
    }
    const base = first.address ? `${first.name} · ${first.address}` : first.name;
    return plan.resolvedHosts.length > 1 ? `${base} +${plan.resolvedHosts.length - 1}` : base;
  }
  const formatHost = (id: string): string => {
    const hit = hosts.find((h) => h.id === id);
    if (!hit) return id;
    if (hit.host) {
      const addr = hit.host.includes(':') && !hit.host.startsWith('[')
        ? `[${hit.host}]:${hit.port || 22}`
        : `${hit.host}:${hit.port || 22}`;
      return `${hit.name} · ${addr}`;
    }
    return hit.name;
  };
  if (explicitHostId && explicitHostId.trim()) {
    return formatHost(explicitHostId.trim());
  }
  const raw = typeof hostRef === 'string' ? hostRef.trim() : '';
  if (raw === '{{item.hostId}}') return isZh ? '当前批次主机' : 'Current Batch Host';
  if (raw && !raw.includes('{{')) {
    return formatHost(raw);
  }
  const wfHosts = (workflowTargetHostIds ?? []).map((h) => h.trim()).filter(Boolean);
  if (wfHosts.length > 0) {
    const first = formatHost(wfHosts[0]);
    return wfHosts.length > 1 ? `${first} +${wfHosts.length - 1}` : first;
  }
  return isZh ? '未绑定主机' : 'Host Unbound';
}

function firstNonEmptyLine(text: string, maxLen = 68): string {
  const line =
    text
      .split(/\r?\n/)
      .map((l) => l.trim())
      .find((l) => l.length > 0 && !l.startsWith('#')) || '';
  return line.length > maxLen ? `${line.slice(0, maxLen - 1)}...` : line;
}

function asciiOnlyOrUndefined(raw: string | undefined): string | undefined {
  if (!raw) return undefined;
  const trimmed = raw.trim();
  if (!trimmed || hasCjk(trimmed)) return undefined;
  return trimmed;
}

export function summarizeRunbookStep(
  node: WorkflowNode,
  opts: {
    locale: string;
    hosts?: Array<{ id: string; name: string; host?: string; port?: number }>;
    connectors?: Array<{ id: string; name: string }>;
    customNodes?: CustomNodeDef[];
    isTemplateDerived?: boolean;
    workflowTargetHostIds?: string[];
    plan?: StepExecutionPlan | null;
  },
): StepCardSummary {
  const {
    locale,
    hosts = [],
    connectors = [],
    customNodes = [],
    isTemplateDerived = false,
    workflowTargetHostIds,
    plan,
  } = opts;
  const isZh = isZhLocale(locale);
  const t = (k: string) => translate(locale, k);
  const blockMeta = ATOMIC_BLOCKS.find((b) => b.type === node.type) ?? null;

  const customDef =
    node.inlineDef ??
    (node.customNodeId
      ? customNodes.find((c) => c.id === node.customNodeId) ?? getOfficialCustomNodeDefault(node.customNodeId)
      : null);

  const officialOriginId =
    (node.customNodeId?.startsWith('official.') ? node.customNodeId : undefined) ??
    (customDef?.id?.startsWith('official.') ? customDef.id : undefined);
  const isOfficialDerived = Boolean(officialOriginId);

  let title = localizeNodeTitle(node, locale, blockMeta, isTemplateDerived);
  if (customDef && !isZh && customDef.nameEn && (hasCjk(title) || node.label === customDef.name)) {
    title = customDef.nameEn;
  } else if (customDef && isZh && customDef.name && node.label === customDef.nameEn) {
    title = customDef.name;
  }

  // Determine sourceBadge, targetLabel, riskLevel, primaryLine, secondaryLine, monoHint
  if (isCustomNode(node) && customDef) {
    const src = customDef.runner?.source;
    const rKind = customDef.runner?.kind || 'script_remote';
    const sourceBadge =
      rKind === 'subflow'
        ? t('workflow.custom.source.subflow')
        : rKind === 'connector_http'
          ? t('workflow.custom.source.connectorHttp')
          : rKind === 'sftp_render'
            ? t('workflow.custom.source.sftpRender')
            : src?.kind === 'local_bundle'
              ? t('workflow.custom.source.localBundle')
              : src?.kind === 'local_file'
                ? t('workflow.custom.source.localFile')
                : src?.kind === 'remote_url'
                  ? src.remoteKind === 'git_repo'
                    ? t('workflow.custom.source.gitRepo')
                    : t('workflow.custom.source.remoteUrl')
                  : t('workflow.custom.source.inline');

    const riskLevel =
      customDef.riskLevel === 'local_confirm'
        ? 'local_confirm'
        : customDef.riskLevel === 'write_confirm'
          ? 'write_confirm'
          : 'read_only';
    const untrustedLocalFile = src?.kind === 'local_file' && !src.trustedSha256;
    const requiresConfirm = riskLevel !== 'read_only' || untrustedLocalFile;

    const targetLabel =
      customDef.defaultTarget === 'local'
        ? isZh
          ? '本机网卡/沙箱'
          : 'Local Host'
        : customDef.defaultTarget === 'memory'
          ? isZh
            ? '本机内存'
            : 'Local Memory'
          : resolveHostLabel(
              node.config?.hostRef ?? node.config?.targetHostId,
              hosts,
              isZh,
              node.hostId,
              workflowTargetHostIds,
              plan,
            );

    const inputVals = (node.config?.inputValues as Record<string, unknown> | undefined) ?? {};
    let detail = isZh
      ? customDef.description || node.ruleSummary || ''
      : customDef.descriptionEn ||
        (() => {
          const localized = localizeWorkflowText(customDef.description || '', locale);
          return hasCjk(localized) ? '' : localized;
        })();
    let monoHint: string | undefined;

    if (customDef.id === 'official.protocol.singbox') {
      const vp = String(inputVals.vlessPort ?? node.config?.vlessPort ?? 11443);
      const ap = String(inputVals.anytlsPort ?? node.config?.anytlsPort ?? 10443);
      const sni = String(inputVals.realityServer ?? node.config?.realityServer ?? 'www.apple.com');
      detail = isZh ? `VLESS + AnyTLS 双协议栈（${targetLabel}）` : `VLESS + AnyTLS Dual Stack (${targetLabel})`;
      monoHint = asciiOnlyOrUndefined(`VLESS:${vp} AnyTLS:${ap} SNI:${sni}`);
    } else if (src?.kind === 'local_file' && src.localPath) {
      detail = isZh ? `执行本地脚本 · ${targetLabel}` : `Run local script on ${targetLabel}`;
      monoHint = asciiOnlyOrUndefined(src.localPath);
    } else if (src?.kind === 'local_bundle' && src.localDir) {
      detail = isZh ? `上传目录包并执行 · ${targetLabel}` : `Upload bundle & run on ${targetLabel}`;
      monoHint = asciiOnlyOrUndefined(src.entryCommand || src.localDir);
    } else if (src?.kind === 'remote_url' && src.url) {
      detail = isZh ? `拉取远程脚本 · ${targetLabel}` : `Fetch remote script on ${targetLabel}`;
      monoHint = asciiOnlyOrUndefined(src.url);
    } else if (rKind === 'subflow' && customDef.runner?.subflowWorkflowId) {
      detail = isZh ? '调用已保存子流程' : 'Invoke saved subflow';
      monoHint = asciiOnlyOrUndefined(customDef.runner.subflowWorkflowId);
    } else if (src?.inlineScript) {
      monoHint = asciiOnlyOrUndefined(firstNonEmptyLine(src.inlineScript, 54));
    }

    const secondaryParts: string[] = [];
    if (node.concurrencyKey) {
      secondaryParts.push(isZh ? `互斥锁: ${node.concurrencyKey}` : `Lock: ${node.concurrencyKey}`);
    }
    if (node.policy?.onFail === 'continue') {
      secondaryParts.push(t('workflow.inspector.onFailContinue'));
    }

    return {
      title,
      primaryLine: (plan?.actionSummary && (isZh || !hasCjk(plan.actionSummary)) ? plan.actionSummary : detail) || targetLabel,
      ...(secondaryParts.length > 0 ? { secondaryLine: secondaryParts.join(' · ') } : {}),
      sourceBadge,
      riskLevel,
      requiresConfirm: plan ? plan.requiresApproval : requiresConfirm,
      isOfficialDerived,
      ...(officialOriginId ? { officialOriginId } : {}),
      targetLabel,
      ...(monoHint ? { monoHint } : {}),
    };
  }

  // Atomic node summaries
  if (node.type === 'ssh.exec') {
    const targetLabel = resolveHostLabel(
      node.config?.hostRef,
      hosts,
      isZh,
      node.hostId,
      workflowTargetHostIds,
      plan,
    );
    const script = String(node.config?.script || '');
    const requiresConfirm = plan
      ? plan.requiresApproval
      : Boolean(node.config?.requiresApproval) || MUTATING_SHELL_SUMMARY_RE.test(script);
    return {
      title,
      primaryLine:
        plan?.actionSummary && (isZh || !hasCjk(plan.actionSummary))
          ? plan.actionSummary
          : isZh
            ? `在「${targetLabel}」执行远端命令`
            : `Run SSH command on ${targetLabel}`,
      riskLevel: requiresConfirm ? 'write_confirm' : 'read_only',
      requiresConfirm,
      isOfficialDerived: false,
      targetLabel,
      monoHint: asciiOnlyOrUndefined(firstNonEmptyLine(plan?.exactContent || script, 64)),
    };
  }

  if (node.type === 'sftp.render') {
    const targetLabel = resolveHostLabel(
      node.config?.hostRef,
      hosts,
      isZh,
      node.hostId,
      workflowTargetHostIds,
      plan,
    );
    const remotePath = String(plan?.targetPath || node.config?.remotePath || '/etc/sing-box/config.json');
    const mode = String(node.config?.mode || '0644');
    return {
      title,
      primaryLine:
        plan?.actionSummary && (isZh || !hasCjk(plan.actionSummary))
          ? plan.actionSummary
          : isZh
            ? `渲染并原子写入配置至「${targetLabel}」`
            : `Render and upload config to ${targetLabel}`,
      riskLevel: 'write_confirm',
      requiresConfirm: true,
      isOfficialDerived: false,
      targetLabel,
      monoHint: asciiOnlyOrUndefined(`${remotePath} (${mode})`),
    };
  }

  if (node.type === 'local.exec') {
    const cmd = String(node.config?.command || '');
    const readOnlyProbe = Boolean(node.config?.readOnlyProbe) && node.config?.requiresApproval === false;
    return {
      title,
      primaryLine: isZh ? '在本机受控边界内执行命令' : 'Execute local sandboxed command',
      riskLevel: readOnlyProbe ? 'read_only' : 'local_confirm',
      requiresConfirm: !readOnlyProbe,
      isOfficialDerived: false,
      targetLabel: isZh ? '本机' : 'Local',
      monoHint: asciiOnlyOrUndefined(firstNonEmptyLine(cmd, 64)),
    };
  }

  if (node.type === 'connector.http') {
    const connId = String(node.config?.connectorId || '');
    const conn = connectors.find((c) => c.id === connId);
    const method = String(node.config?.method || 'GET').toUpperCase();
    const path = String(node.config?.path || '/');
    const mutating = method !== 'GET' && method !== 'HEAD';
    return {
      title,
      primaryLine: conn
        ? isZh
          ? `调用外部服务「${conn.name}」`
          : `Call connector "${conn.name}"`
        : isZh
          ? '调用已配置的外部服务接口'
          : 'Invoke external API connector',
      riskLevel: mutating ? 'write_confirm' : 'read_only',
      requiresConfirm: mutating,
      isOfficialDerived: false,
      targetLabel: conn?.name || (isZh ? '外部服务' : 'Connector'),
      monoHint: asciiOnlyOrUndefined(`${method} ${path}`),
    };
  }

  if (node.type === 'hitl.approve') {
    const rawSummary = String(node.config?.summary || '').trim();
    const localizedSummary = rawSummary ? localizeWorkflowText(rawSummary, locale) : '';
    const fallbackApprove = isZh
      ? '暂停等待人工核对参数后放行'
      : 'Pause for operator approval & parameter check';
    const primaryLine =
      localizedSummary && (isZh || !hasCjk(localizedSummary))
        ? localizedSummary
        : fallbackApprove;
    const tweakCount = Array.isArray(node.config?.tweakFields) ? node.config.tweakFields.length : 0;
    return {
      title,
      primaryLine,
      ...(tweakCount > 0
        ? {
            secondaryLine: isZh
              ? `支持确认前微调 ${tweakCount} 项参数`
              : `${tweakCount} editable parameter(s) before approval`,
          }
        : {}),
      riskLevel: 'gate',
      requiresConfirm: true,
      isOfficialDerived: false,
      targetLabel: isZh ? '安全确认' : 'Approval',
    };
  }

  if (node.type === 'logic.branch') {
    const cases = getBranchCases(node);
    const first = cases[0];
    return {
      title,
      primaryLine: isZh
        ? `${cases.length} 条条件分支 + 默认兜底`
        : `${cases.length} conditional branch(es) + default`,
      riskLevel: 'gate',
      requiresConfirm: false,
      isOfficialDerived: false,
      targetLabel: isZh ? '条件路由' : 'Branch',
      monoHint: asciiOnlyOrUndefined(first?.expr),
    };
  }

  if (node.type === 'logic.batch') {
    const strategy = String(node.config?.strategy || 'canary');
    const stratLabel =
      strategy === 'parallel'
        ? isZh
          ? '并行'
          : 'Parallel'
        : strategy === 'serial'
          ? isZh
            ? '串行'
            : 'Serial'
          : isZh
            ? '先试跑 1 台再全量'
            : '1st-Host-First';
    const maxC = Number(node.config?.maxConcurrency ?? 3);
    return {
      title,
      primaryLine: isZh
        ? `批量多机执行 · 策略：${stratLabel}（并发上限 ${maxC}）`
        : `Batch execution · ${stratLabel} (max ${maxC})`,
      riskLevel: 'gate',
      requiresConfirm: false,
      isOfficialDerived: false,
      targetLabel: isZh ? '多机批量' : 'Batch Fleet',
      monoHint: asciiOnlyOrUndefined(String(node.config?.itemsExpr || '{{inputs.hostIds}}')),
    };
  }

  if (node.type === 'ai.step') {
    const rawPrompt = String(node.config?.promptTemplate || '').trim();
    const localizedPrompt = rawPrompt ? localizeWorkflowText(rawPrompt, locale) : '';
    const fallbackAi = isZh
      ? '结合上游输出诊断异常并输出建议'
      : 'Analyze upstream outputs and suggest next steps';
    const primaryLine =
      localizedPrompt && (isZh || !hasCjk(localizedPrompt))
        ? localizedPrompt.slice(0, 72)
        : fallbackAi;
    const maxLoop = Number(node.config?.maxLoopIterations ?? 0);
    return {
      title,
      primaryLine,
      ...(maxLoop > 0
        ? {
            secondaryLine: isZh ? `最大自动调优重试 ${maxLoop} 轮` : `Max ${maxLoop} tuning loop iterations`,
          }
        : {}),
      riskLevel: 'ai',
      requiresConfirm: false,
      isOfficialDerived: false,
      targetLabel: 'AI',
    };
  }

  if (node.type === 'output.artifact') {
    const arts = Array.isArray(node.config?.artifacts) ? (node.config.artifacts as ArtifactSpec[]) : [];
    const titles = arts
      .map((a) => (a?.title ? localizeWorkflowText(a.title, locale) : ''))
      .filter((x): x is string => Boolean(x) && (isZh || !hasCjk(x)))
      .slice(0, 2);
    return {
      title,
      primaryLine:
        titles.length > 0
          ? titles.join(' · ')
          : isZh
            ? `交付 ${arts.length || 1} 项产物（链接 / 二维码 / 报表）`
            : `Deliver ${arts.length || 1} artifact(s) (URL / QR / table)`,
      riskLevel: 'output',
      requiresConfirm: false,
      isOfficialDerived: false,
      targetLabel: isZh ? '交付产物' : 'Artifacts',
    };
  }

  if (node.type === 'trigger.cron') {
    const expr = String(node.config?.cronExpr || '0 * * * *');
    return {
      title,
      primaryLine: isZh ? '按本地时间定时触发流程' : 'Trigger workflow on local schedule',
      riskLevel: 'trigger',
      requiresConfirm: false,
      isOfficialDerived: false,
      targetLabel: isZh ? '定时触发' : 'Schedule',
      monoHint: asciiOnlyOrUndefined(expr),
    };
  }

  if (node.type === 'trigger.form') {
    const fields = Array.isArray(node.config?.inputsSchema) ? node.config.inputsSchema.length : 0;
    return {
      title,
      primaryLine: isZh ? `启动参数表单（${fields} 项输入）` : `Launch form (${fields} input field(s))`,
      riskLevel: 'trigger',
      requiresConfirm: false,
      isOfficialDerived: false,
      targetLabel: isZh ? '表单触发' : 'Form Trigger',
    };
  }

  // data.transform or fallback
  const fallbackSummary = blockMeta
    ? isZh
      ? blockMeta.summaryZh
      : blockMeta.summaryEn
    : node.type;
  const localizedRuleSummary = node.ruleSummary
    ? localizeWorkflowText(node.ruleSummary, locale)
    : '';
  return {
    title,
    primaryLine:
      localizedRuleSummary && (isZh || !hasCjk(localizedRuleSummary))
        ? localizedRuleSummary
        : fallbackSummary,
    riskLevel: 'read_only',
    requiresConfirm: false,
    isOfficialDerived: false,
    targetLabel: isZh ? '本机内存' : 'Memory',
  };
}

// ============================================================================
// Wave 25: Execution Environment Zone Grouping (6 contiguous environment zones)
// ============================================================================

export type RunbookZoneKind = 'primary' | 'override' | 'local' | 'api' | 'ai' | 'control';

export interface RunbookZoneStepEntry {
  node: WorkflowNode;
  /** 0-based index across the visible steps list */
  index: number;
  /** 1-based display step number */
  stepNumber: number;
  plan?: StepExecutionPlan;
}

export interface RunbookZoneGroup {
  /** Stable contiguous group key (e.g. 'primary', 'override:jp-02', 'local', 'api', 'ai', 'control') */
  key: string;
  zoneKind: RunbookZoneKind;
  title: string;
  /** Localized non-mono subtitle/meta */
  meta: string;
  /** Optional pure-ASCII metadata safe for `.mono` styling (e.g. IP:port · route) */
  monoMeta?: string;
  overrideHost?: ResolvedHostTarget;
  items: RunbookZoneStepEntry[];
}

export interface GroupRunbookZonesOptions {
  locale: string;
  resolvedPrimaryHosts?: ResolvedHostTarget[];
  hosts?: Array<{
    id: string;
    name: string;
    host?: string;
    port?: number;
    sshRouteMode?: string;
    region?: string;
  }>;
}

function resolveRouteHintAscii(routeMode?: string): string {
  switch ((routeMode || '').trim().toLowerCase()) {
    case 'proxy':
      return 'proxy';
    case 'jump':
      return 'jump';
    case 'direct_nic':
      return 'direct-nic';
    default:
      return 'direct';
  }
}

function asciiHostMeta(host: ResolvedHostTarget): string | undefined {
  const parts = [host.address, resolveRouteHintAscii(host.sshRouteMode)].filter(Boolean);
  const joined = parts.join(' · ');
  return joined && !hasCjk(joined) ? joined : undefined;
}

/**
 * Group ordered runbook steps into contiguous execution environment zones matching Wave 25 v6.1:
 * `primary` (workflow-level hosts / dynamic tag fleet), `override` (per-step cross-host override),
 * `local` (local workstation sandbox), `api` (external HTTP connector), `ai` (AI step), `control` (manual gate / branch / output).
 * Pure logic — ZERO `@xyflow/react` dependency.
 */
export function groupRunbookStepsByZone(
  steps: WorkflowNode[],
  plansByNodeId: Record<string, StepExecutionPlan | undefined>,
  workflow: WorkflowDefinition,
  opts: GroupRunbookZonesOptions,
): RunbookZoneGroup[] {
  const isZh = isZhLocale(opts.locale || 'zh-CN');
  const hostLookup = new Map((opts.hosts ?? []).map((h) => [h.id, h]));

  const primaryHosts: ResolvedHostTarget[] =
    opts.resolvedPrimaryHosts && opts.resolvedPrimaryHosts.length > 0
      ? opts.resolvedPrimaryHosts
      : (workflow.hostSelector?.mode === 'static' && workflow.hostSelector.hostIds?.length
          ? workflow.hostSelector.hostIds
          : (workflow.targetHostIds ?? [])
        )
          .map((id): ResolvedHostTarget | null => {
            const h = hostLookup.get(id);
            if (!h) {
              return { id, name: id, address: '', sshRouteMode: 'system', inherited: true };
            }
            const addr = h.host ? (h.port && h.port !== 22 ? `${h.host}:${h.port}` : h.host) : '';
            return {
              id: h.id,
              name: h.name || h.id,
              address: addr,
              sshRouteMode: h.sshRouteMode || 'system',
              region: h.region,
              inherited: true,
            };
          })
          .filter((h): h is ResolvedHostTarget => Boolean(h));

  const primaryHostIdSet = new Set(primaryHosts.map((h) => h.id));
  const groups: RunbookZoneGroup[] = [];

  steps.forEach((node, index) => {
    const plan = plansByNodeId[node.id];
    const targetKind = plan?.targetKind;

    let zoneKind: RunbookZoneKind;
    let key: string;
    let title: string;
    let meta = '';
    let monoMeta: string | undefined;
    let overrideHost: ResolvedHostTarget | undefined;

    if (targetKind === 'local' || node.type === 'local.exec' || node.target === 'local') {
      zoneKind = 'local';
      key = 'local';
      title = translate(opts.locale, 'workflow.zone.local');
      meta = translate(opts.locale, 'workflow.zone.localMeta');
    } else if (
      targetKind === 'connector' ||
      node.type === 'connector.http' ||
      node.target === 'connector'
    ) {
      zoneKind = 'api';
      key = 'api';
      title = translate(opts.locale, 'workflow.zone.api');
      meta = translate(opts.locale, 'workflow.zone.apiMeta');
    } else if (targetKind === 'ai' || node.type === 'ai.step' || node.target === 'ai') {
      zoneKind = 'ai';
      key = 'ai';
      title = translate(opts.locale, 'workflow.zone.ai');
      meta = translate(opts.locale, 'workflow.zone.aiMeta');
    } else if (
      targetKind === 'control' ||
      node.type === 'hitl.approve' ||
      node.type === 'logic.branch' ||
      node.type === 'data.transform' ||
      node.type === 'output.artifact' ||
      node.type.startsWith('trigger.')
    ) {
      zoneKind = 'control';
      key = 'control';
      title = translate(opts.locale, 'workflow.zone.control');
      meta = translate(opts.locale, 'workflow.zone.controlMeta');
    } else {
      // Host-targeted step: detect explicit per-step cross-host override vs workflow primary hosts
      const rawHostRef = String(
        node.hostId || node.config?.hostRef || node.config?.targetHostId || '',
      ).trim();
      const explicitNonTemplateRef =
        Boolean(rawHostRef) && !rawHostRef.includes('{{') ? rawHostRef : '';
      const planHost = plan?.resolvedHosts?.[0];
      const isExplicitOverride = Boolean(
        (planHost && planHost.inherited === false && (primaryHosts.length !== 1 || planHost.id !== primaryHosts[0].id)) ||
          (explicitNonTemplateRef &&
            (primaryHosts.length !== 1 || !primaryHostIdSet.has(explicitNonTemplateRef))),
      );

      if (isExplicitOverride) {
        const resolvedOverride: ResolvedHostTarget =
          planHost ??
          (() => {
            const h = hostLookup.get(explicitNonTemplateRef);
            const addr = h?.host
              ? h.port && h.port !== 22
                ? `${h.host}:${h.port}`
                : h.host
              : '';
            return {
              id: explicitNonTemplateRef,
              name: h?.name || explicitNonTemplateRef,
              address: addr,
              sshRouteMode: h?.sshRouteMode || 'system',
              region: h?.region,
              inherited: false,
            };
          })();
        zoneKind = 'override';
        key = `override:${resolvedOverride.id}`;
        overrideHost = resolvedOverride;
        title = translate(opts.locale, 'workflow.zone.override', {
          name: resolvedOverride.name,
        });
        monoMeta = asciiHostMeta(resolvedOverride);
        meta = monoMeta ? '' : isZh ? '独立指定主机' : 'Step override host';
      } else {
        zoneKind = 'primary';
        key = 'primary';
        const effectiveHosts =
          primaryHosts.length > 0 ? primaryHosts : (plan?.resolvedHosts ?? []);
        if (workflow.hostSelector?.mode === 'dynamic') {
          const selectorTags = [
            ...(workflow.hostSelector.tags ?? []),
            ...(workflow.hostSelector.regions ?? []),
          ];
          const ruleText =
            selectorTags.length > 0
              ? selectorTags.join(' + ')
              : isZh
                ? '全部在线主机'
                : 'All Online';
          title = translate(opts.locale, 'workflow.zone.primaryDynamic', {
            rule: ruleText,
            count: effectiveHosts.length,
          });
          meta =
            effectiveHosts.length > 1
              ? translate(opts.locale, 'workflow.zone.multiMeta')
              : '';
          if (effectiveHosts.length === 1) {
            monoMeta = asciiHostMeta(effectiveHosts[0]);
          }
        } else if (effectiveHosts.length > 1) {
          title = translate(opts.locale, 'workflow.zone.primaryMulti', {
            count: effectiveHosts.length,
            first: effectiveHosts[0].name,
          });
          meta = translate(opts.locale, 'workflow.zone.multiMeta');
        } else if (effectiveHosts.length === 1) {
          title = translate(opts.locale, 'workflow.zone.primarySingle', {
            name: effectiveHosts[0].name,
          });
          monoMeta = asciiHostMeta(effectiveHosts[0]);
        } else {
          title = translate(opts.locale, 'workflow.zone.primaryUnbound');
          meta = '';
        }
      }
    }

    const entry: RunbookZoneStepEntry = {
      node,
      index,
      stepNumber: index + 1,
      plan,
    };
    const prev = groups[groups.length - 1];
    if (prev && prev.key === key) {
      prev.items.push(entry);
    } else {
      groups.push({
        key,
        zoneKind,
        title,
        meta,
        monoMeta,
        overrideHost,
        items: [entry],
      });
    }
  });

  return groups;
}
