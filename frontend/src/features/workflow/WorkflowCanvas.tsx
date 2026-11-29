import {
  BotIcon,
  HandIcon,
  LayersIcon,
  LayoutGridIcon,
  Maximize2Icon,
  MinusIcon,
  MousePointer2Icon,
  PlusIcon,
  RotateCcwIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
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
} from '@/lib/workflow-types';
import {
  GRID_SPACING,
  NODE_H,
  NODE_W,
  ZOOM_STEP,
  clampZoom,
  computeAutoDagPositions,
  computeEdgesFromPositioned,
  computeFitViewport,
  computePreviewEdgePath,
  computeVisibleInsertPosition,
  getInputPortWorldPoint,
  getOutputPortWorldPoint,
  resolveNodePositions,
  screenToWorld,
  zoomAroundPoint,
  type ComputedEdge,
  type Point2D,
  type PositionedNode,
  type ViewportTransform,
} from './canvasLayout';
import {
  localizeExecMode,
  localizeNodeSummary,
  localizeNodeTitle,
  localizeRunStatus,
  runStatusBadgeVariant,
} from './workflowLocalization';

export interface WorkflowCanvasHandle {
  getVisibleInsertPosition: () => Point2D;
  getMaterializedPositions: () => Record<string, Point2D>;
}

export interface WorkflowCanvasProps {
  locale: string;
  subView: 'canvas' | 'replay';
  workflow: WorkflowDefinition;
  blocks: BlockMeta[];
  hosts: HostRecord[];
  selectedHostIds: string[];
  selectedNodeId: string;
  selectedRun: RunDetail | null;
  validationIssues: ValidationIssue[];
  retryingHostKey?: string | null;
  onSelectNode: (nodeId: string) => void;
  onToggleTargetHost: (hostId: string) => void;
  onDropBlock: (
    blockType: string,
    worldPos?: Point2D,
    materializedPositions?: Record<string, Point2D>,
  ) => void;
  onCommitNodePositions?: (positions: Record<string, Point2D>) => void;
  onAddEdge?: (fromNodeId: string, fromPort: string, toNodeId: string) => void;
  onRemoveEdge?: (edgeId: string) => void;
  onRetryRunHost: (runId: string, hostId: string) => void;
  onOpenAgentRescue: (run: RunDetail, nodeId: string) => void;
  onTogglePalette?: () => void;
  canvasHandleRef?: React.MutableRefObject<WorkflowCanvasHandle | null>;
}

type ToolMode = 'select' | 'pan';

interface ConnectingState {
  fromNodeId: string;
  fromPort: string;
  startX: number;
  startY: number;
  curX: number;
  curY: number;
  targetNodeId: string | null;
}

type ActiveInteraction =
  | {
      kind: 'pan';
      pointerId: number;
      startClientX: number;
      startClientY: number;
      startPanX: number;
      startPanY: number;
      moved: boolean;
    }
  | {
      kind: 'node-drag';
      pointerId: number;
      nodeId: string;
      startClientX: number;
      startClientY: number;
      startNodeX: number;
      startNodeY: number;
      moved: boolean;
    }
  | {
      kind: 'connect';
      pointerId: number;
      fromNodeId: string;
      fromPort: string;
      startX: number;
      startY: number;
    };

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

const SPACE_INTERACTIVE_SELECTOR = [
  'button',
  'a',
  'summary',
  '[role="button"]',
  '[role="switch"]',
  '[role="combobox"]',
  '[role="tab"]',
  '[role="checkbox"]',
  '[role="menuitem"]',
  '[role="menuitemcheckbox"]',
  '[role="menuitemradio"]',
  '[role="option"]',
  '[role="radio"]',
  '[role="listbox"]',
  '[role="menu"]',
].join(', ');

function resolveKeyboardElement(target: EventTarget | null): HTMLElement | null {
  if (target instanceof HTMLElement && target !== document.body && target !== document.documentElement) {
    return target;
  }
  const active = typeof document !== 'undefined' ? document.activeElement : null;
  if (active instanceof HTMLElement && active !== document.body && active !== document.documentElement) {
    return active;
  }
  return target instanceof HTMLElement ? target : null;
}

function isEditableOrAsideTarget(target: EventTarget | null): boolean {
  const el = resolveKeyboardElement(target);
  if (!el) return false;
  if (el.isContentEditable) return true;
  const tag = el.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  return Boolean(el.closest(EDITABLE_OR_ASIDE_SELECTOR));
}

function isSpaceReservedTarget(target: EventTarget | null): boolean {
  if (isEditableOrAsideTarget(target)) return true;
  const el = resolveKeyboardElement(target);
  if (!el) return false;
  return Boolean(el.closest(SPACE_INTERACTIVE_SELECTOR));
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
  validationIssues,
  retryingHostKey,
  onSelectNode,
  onToggleTargetHost,
  onDropBlock,
  onCommitNodePositions,
  onAddEdge,
  onRemoveEdge,
  onRetryRunHost,
  onOpenAgentRescue,
  onTogglePalette,
  canvasHandleRef,
}: WorkflowCanvasProps): React.ReactElement {
  const t = useCallback((k: string) => translate(locale, k), [locale]);
  const isTemplateDerived = Boolean(
    workflow.templateId || workflow.isOfficial || selectedRun?.definitionSnapshot?.templateId,
  );

  const blockByType = useMemo(() => new Map(blocks.map((b) => [b.type, b])), [blocks]);

  // 2D Viewport transform & interactive modes
  const [viewport, setViewport] = useState<ViewportTransform>({ panX: 0, panY: 0, zoom: 1 });
  const [toolMode, setToolMode] = useState<ToolMode>('select');
  const [spacePressed, setSpacePressed] = useState(false);
  const [isPanning, setIsPanning] = useState(false);
  const [draggingNodeId, setDraggingNodeId] = useState<string | null>(null);
  const [dragOverrides, setDragOverrides] = useState<Map<string, Point2D>>(() => new Map());
  const [connecting, setConnecting] = useState<ConnectingState | null>(null);
  const [selectedEdgeId, setSelectedEdgeId] = useState<string | null>(null);
  const [viewportSize, setViewportSize] = useState<{ width: number; height: number }>({
    width: 0,
    height: 0,
  });

  const viewportElRef = useRef<HTMLDivElement | null>(null);
  const viewportRef = useRef(viewport);
  viewportRef.current = viewport;
  const toolModeRef = useRef(toolMode);
  toolModeRef.current = toolMode;
  const spacePressedRef = useRef(spacePressed);
  spacePressedRef.current = spacePressed;
  const dragOverridesRef = useRef(dragOverrides);
  dragOverridesRef.current = dragOverrides;
  const selectedEdgeIdRef = useRef(selectedEdgeId);
  selectedEdgeIdRef.current = selectedEdgeId;
  const interactionRef = useRef<ActiveInteraction | null>(null);
  const suppressNextClickRef = useRef(false);
  const suppressClickTimerRef = useRef<number | null>(null);
  const onCommitNodePositionsRef = useRef(onCommitNodePositions);
  onCommitNodePositionsRef.current = onCommitNodePositions;
  const onAddEdgeRef = useRef(onAddEdge);
  onAddEdgeRef.current = onAddEdge;
  const onRemoveEdgeRef = useRef(onRemoveEdge);
  onRemoveEdgeRef.current = onRemoveEdge;

  const armSuppressNextClick = useCallback(() => {
    suppressNextClickRef.current = true;
    if (suppressClickTimerRef.current !== null) {
      window.clearTimeout(suppressClickTimerRef.current);
    }
    suppressClickTimerRef.current = window.setTimeout(() => {
      suppressNextClickRef.current = false;
      suppressClickTimerRef.current = null;
    }, 0);
  }, []);

  const consumeSuppressedClick = useCallback((): boolean => {
    if (!suppressNextClickRef.current) return false;
    suppressNextClickRef.current = false;
    if (suppressClickTimerRef.current !== null) {
      window.clearTimeout(suppressClickTimerRef.current);
      suppressClickTimerRef.current = null;
    }
    return true;
  }, []);

  useEffect(() => {
    return () => {
      if (suppressClickTimerRef.current !== null) {
        window.clearTimeout(suppressClickTimerRef.current);
        suppressClickTimerRef.current = null;
      }
    };
  }, []);

  // Reset transient drag/pan/selection state when switching to a different workflow
  const prevWorkflowIdRef = useRef(workflow.id);
  useEffect(() => {
    if (prevWorkflowIdRef.current !== workflow.id) {
      prevWorkflowIdRef.current = workflow.id;
      setViewport({ panX: 0, panY: 0, zoom: 1 });
      setDragOverrides(new Map());
      setDraggingNodeId(null);
      setConnecting(null);
      setSelectedEdgeId(null);
      setIsPanning(false);
      interactionRef.current = null;
    }
  }, [workflow.id]);

  // Clear selectedEdgeId if that edge was deleted externally (e.g. from NodeInspector)
  useEffect(() => {
    if (selectedEdgeId && !(workflow.edges ?? []).some((e) => e.id === selectedEdgeId)) {
      setSelectedEdgeId(null);
    }
  }, [workflow.edges, selectedEdgeId]);

  // Observe viewport dimensions for responsive HUD & Fit-to-View math
  useEffect(() => {
    const el = viewportElRef.current;
    if (!el || subView !== 'canvas') return;
    const syncSize = () => {
      const rect = el.getBoundingClientRect();
      setViewportSize((prev) =>
        Math.abs(prev.width - rect.width) < 1 && Math.abs(prev.height - rect.height) < 1
          ? prev
          : { width: rect.width, height: rect.height },
      );
    };
    syncSize();
    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(syncSize);
      ro.observe(el);
      return () => ro.disconnect();
    }
    return undefined;
  }, [subView]);

  const positioned = useMemo(
    () => resolveNodePositions(workflow.nodes, workflow.edges ?? [], dragOverrides),
    [workflow.nodes, workflow.edges, dragOverrides],
  );
  const positionedRef = useRef(positioned);
  positionedRef.current = positioned;

  const computedEdges = useMemo(
    () => computeEdgesFromPositioned(positioned, workflow.edges ?? [], t),
    [positioned, workflow.edges, t],
  );

  const svgBounds = useMemo(() => {
    if (positioned.length === 0) return { width: 640, height: 300 };
    const maxX = positioned.reduce((acc, p) => Math.max(acc, p.x + NODE_W), 480) + 64;
    const maxY = positioned.reduce((acc, p) => Math.max(acc, p.y + NODE_H), 260) + 64;
    return { width: Math.max(480, maxX), height: Math.max(260, maxY) };
  }, [positioned]);

  const getMaterializedPositions = useCallback((): Record<string, Point2D> => {
    const out: Record<string, Point2D> = {};
    for (const p of positionedRef.current) {
      out[p.node.id] = { x: Math.round(p.x), y: Math.round(p.y) };
    }
    return out;
  }, []);

  const getVisibleInsertPosition = useCallback((): Point2D => {
    const rect = viewportElRef.current?.getBoundingClientRect();
    return computeVisibleInsertPosition(
      positionedRef.current,
      viewportRef.current,
      rect?.width ?? 0,
      rect?.height ?? 0,
    );
  }, []);

  useEffect(() => {
    if (!canvasHandleRef) return;
    canvasHandleRef.current = {
      getVisibleInsertPosition,
      getMaterializedPositions,
    };
    return () => {
      canvasHandleRef.current = null;
    };
  }, [canvasHandleRef, getVisibleInsertPosition, getMaterializedPositions]);

  // Global keyboard shortcuts: Space hold-to-pan, V (Select), H (Pan), Delete/Backspace (delete edge), Escape
  useEffect(() => {
    if (subView !== 'canvas') {
      spacePressedRef.current = false;
      setSpacePressed(false);
      return;
    }

    const releaseSpace = () => {
      if (spacePressedRef.current) {
        spacePressedRef.current = false;
        setSpacePressed(false);
      }
    };

    const handleKeyDown = (e: KeyboardEvent) => {
      if ((e.code === 'Space' || e.key === ' ') && !e.ctrlKey && !e.metaKey && !e.altKey) {
        if (isSpaceReservedTarget(e.target)) return;
        e.preventDefault();
        if (!spacePressedRef.current) {
          spacePressedRef.current = true;
          setSpacePressed(true);
        }
        return;
      }

      if (isEditableOrAsideTarget(e.target)) return;
      if (e.ctrlKey || e.metaKey || e.altKey) return;

      if ((e.key === 'Delete' || e.key === 'Backspace') && selectedEdgeIdRef.current) {
        e.preventDefault();
        const edgeId = selectedEdgeIdRef.current;
        setSelectedEdgeId(null);
        onRemoveEdgeRef.current?.(edgeId);
        return;
      }

      const lower = e.key.toLowerCase();
      if (lower === 'v') {
        setToolMode('select');
      } else if (lower === 'h') {
        setToolMode('pan');
      } else if (e.key === 'Escape') {
        if (interactionRef.current?.kind === 'connect') {
          interactionRef.current = null;
        }
        setConnecting(null);
        setSelectedEdgeId(null);
      }
    };

    const handleKeyUp = (e: KeyboardEvent) => {
      if (e.code === 'Space' || e.key === ' ') {
        releaseSpace();
      }
    };

    const handleBlur = () => {
      releaseSpace();
      interactionRef.current = null;
      setIsPanning(false);
      setDraggingNodeId(null);
      setConnecting(null);
    };

    const handleVisibilityChange = () => {
      if (document.hidden) handleBlur();
    };

    window.addEventListener('keydown', handleKeyDown);
    window.addEventListener('keyup', handleKeyUp);
    window.addEventListener('blur', handleBlur);
    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => {
      window.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('keyup', handleKeyUp);
      window.removeEventListener('blur', handleBlur);
      document.removeEventListener('visibilitychange', handleVisibilityChange);
      releaseSpace();
    };
  }, [subView]);

  // Native non-passive wheel listener: Ctrl/Cmd+Wheel zooms toward pointer; unmodified wheel pans
  useEffect(() => {
    const el = viewportElRef.current;
    if (!el || subView !== 'canvas') return;

    const handleWheel = (e: WheelEvent) => {
      e.preventDefault();
      if (e.ctrlKey || e.metaKey) {
        const rect = el.getBoundingClientRect();
        const localX = rect.width > 0 ? e.clientX - rect.left : 0;
        const localY = rect.height > 0 ? e.clientY - rect.top : 0;
        const clampedDelta = Math.max(-140, Math.min(140, e.deltaY));
        const factor = Math.exp(-clampedDelta * 0.0022);
        setViewport((prev) => zoomAroundPoint(prev, prev.zoom * factor, localX, localY));
      } else {
        const dx = e.shiftKey && e.deltaX === 0 ? e.deltaY : e.deltaX;
        const dy = e.shiftKey && e.deltaX === 0 ? 0 : e.deltaY;
        setViewport((prev) => ({
          ...prev,
          panX: prev.panX - dx,
          panY: prev.panY - dy,
        }));
      }
    };

    el.addEventListener('wheel', handleWheel, { passive: false });
    return () => {
      el.removeEventListener('wheel', handleWheel);
    };
  }, [subView]);

  // Global pointermove / pointerup / pointercancel coordinator for pan, node drag & port connect
  useEffect(() => {
    if (subView !== 'canvas') return;

    const findNodeAtWorld = (worldX: number, worldY: number, excludeId: string): PositionedNode | null => {
      for (const p of positionedRef.current) {
        if (p.node.id === excludeId) continue;
        if (
          worldX >= p.x - 16 &&
          worldX <= p.x + NODE_W + 16 &&
          worldY >= p.y - 12 &&
          worldY <= p.y + NODE_H + 12
        ) {
          return p;
        }
      }
      return null;
    };

    const handlePointerMove = (e: PointerEvent) => {
      const act = interactionRef.current;
      if (!act) return;

      if (act.kind === 'pan') {
        const dx = e.clientX - act.startClientX;
        const dy = e.clientY - act.startClientY;
        if (!act.moved && Math.hypot(dx, dy) >= 2) {
          act.moved = true;
        }
        setViewport((prev) => ({
          ...prev,
          panX: act.startPanX + dx,
          panY: act.startPanY + dy,
        }));
        return;
      }

      if (act.kind === 'node-drag') {
        const dxScreen = e.clientX - act.startClientX;
        const dyScreen = e.clientY - act.startClientY;
        if (!act.moved && Math.hypot(dxScreen, dyScreen) < 3) {
          return;
        }
        act.moved = true;
        setDraggingNodeId(act.nodeId);
        const currentZoom = viewportRef.current.zoom || 1;
        const nextX = Math.round(act.startNodeX + dxScreen / currentZoom);
        const nextY = Math.round(act.startNodeY + dyScreen / currentZoom);
        setDragOverrides((prev) => {
          const next = new Map(prev);
          next.set(act.nodeId, { x: nextX, y: nextY });
          return next;
        });
        return;
      }

      if (act.kind === 'connect') {
        const el = viewportElRef.current;
        const rect = el?.getBoundingClientRect() ?? { left: 0, top: 0 };
        const vp = viewportRef.current;
        const world = screenToWorld(e.clientX, e.clientY, rect, vp.panX, vp.panY, vp.zoom);
        const hit = findNodeAtWorld(world.x, world.y, act.fromNodeId);
        const snappedEnd = hit ? getInputPortWorldPoint(hit) : world;
        setConnecting({
          fromNodeId: act.fromNodeId,
          fromPort: act.fromPort,
          startX: act.startX,
          startY: act.startY,
          curX: snappedEnd.x,
          curY: snappedEnd.y,
          targetNodeId: hit?.node.id ?? null,
        });
      }
    };

    const finishInteraction = (e?: PointerEvent) => {
      const act = interactionRef.current;
      if (!act) return;
      interactionRef.current = null;

      if (act.kind === 'pan') {
        setIsPanning(false);
        if (act.moved) {
          armSuppressNextClick();
        }
        return;
      }

      if (act.kind === 'node-drag') {
        setDraggingNodeId(null);
        if (act.moved) {
          armSuppressNextClick();
          const commitFn = onCommitNodePositionsRef.current;
          if (commitFn) {
            const finalPos = dragOverridesRef.current.get(act.nodeId);
            const materialized: Record<string, Point2D> = {};
            for (const p of positionedRef.current) {
              materialized[p.node.id] = { x: Math.round(p.x), y: Math.round(p.y) };
            }
            if (finalPos) {
              materialized[act.nodeId] = { x: Math.round(finalPos.x), y: Math.round(finalPos.y) };
            }
            commitFn(materialized);
            setDragOverrides(new Map());
          }
        }
        return;
      }

      if (act.kind === 'connect') {
        let targetNodeId: string | null = null;
        if (e) {
          if (e.target instanceof HTMLElement) {
            const closest = e.target.closest<HTMLElement>('[data-wf-node-id]');
            const domNodeId = closest?.dataset.wfNodeId;
            if (domNodeId && domNodeId !== act.fromNodeId) {
              targetNodeId = domNodeId;
            }
          }
          if (!targetNodeId) {
            const el = viewportElRef.current;
            const rect = el?.getBoundingClientRect() ?? { left: 0, top: 0 };
            const vp = viewportRef.current;
            const world = screenToWorld(e.clientX, e.clientY, rect, vp.panX, vp.panY, vp.zoom);
            const hit = findNodeAtWorld(world.x, world.y, act.fromNodeId);
            targetNodeId = hit?.node.id ?? null;
          }
        }
        setConnecting(null);
        if (targetNodeId && targetNodeId !== act.fromNodeId) {
          onAddEdgeRef.current?.(act.fromNodeId, act.fromPort, targetNodeId);
        }
      }
    };

    const handlePointerCancel = () => finishInteraction();

    window.addEventListener('pointermove', handlePointerMove);
    window.addEventListener('pointerup', finishInteraction);
    window.addEventListener('pointercancel', handlePointerCancel);
    return () => {
      window.removeEventListener('pointermove', handlePointerMove);
      window.removeEventListener('pointerup', finishInteraction);
      window.removeEventListener('pointercancel', handlePointerCancel);
    };
  }, [subView, armSuppressNextClick]);

  const startPan = useCallback((e: React.PointerEvent) => {
    e.preventDefault();
    const vp = viewportRef.current;
    interactionRef.current = {
      kind: 'pan',
      pointerId: e.pointerId,
      startClientX: e.clientX,
      startClientY: e.clientY,
      startPanX: vp.panX,
      startPanY: vp.panY,
      moved: false,
    };
    setIsPanning(true);
  }, []);

  const handleViewportPointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      // Middle mouse OR left mouse on empty canvas (in either Select or Pan mode) always pans smoothly
      if (e.button === 1 || e.button === 0) {
        viewportElRef.current?.focus({ preventScroll: true });
        if (e.button === 0 && !spacePressedRef.current && toolModeRef.current !== 'pan') {
          setSelectedEdgeId(null);
        }
        startPan(e);
      }
    },
    [startPan],
  );

  const handleNodePointerDown = useCallback(
    (e: React.PointerEvent<HTMLElement>, pos: PositionedNode) => {
      // Middle-click OR Space-held OR Hand/Pan mode overrides node drag to pan the canvas smoothly!
      if (
        e.button === 1 ||
        (e.button === 0 && (spacePressedRef.current || toolModeRef.current === 'pan'))
      ) {
        e.stopPropagation();
        startPan(e);
        return;
      }

      if (e.button !== 0) return;
      e.stopPropagation();
      setSelectedEdgeId(null);
      onSelectNode(pos.node.id);
      interactionRef.current = {
        kind: 'node-drag',
        pointerId: e.pointerId,
        nodeId: pos.node.id,
        startClientX: e.clientX,
        startClientY: e.clientY,
        startNodeX: pos.x,
        startNodeY: pos.y,
        moved: false,
      };
    },
    [onSelectNode, startPan],
  );

  const handlePortPointerDown = useCallback(
    (e: React.PointerEvent<HTMLSpanElement>, pos: PositionedNode, port: string) => {
      if (
        e.button === 1 ||
        (e.button === 0 && (spacePressedRef.current || toolModeRef.current === 'pan'))
      ) {
        e.stopPropagation();
        startPan(e);
        return;
      }
      if (e.button !== 0) return;
      e.stopPropagation();
      e.preventDefault();
      setSelectedEdgeId(null);
      const startPt = getOutputPortWorldPoint(pos, port);
      interactionRef.current = {
        kind: 'connect',
        pointerId: e.pointerId,
        fromNodeId: pos.node.id,
        fromPort: port,
        startX: startPt.x,
        startY: startPt.y,
      };
      setConnecting({
        fromNodeId: pos.node.id,
        fromPort: port,
        startX: startPt.x,
        startY: startPt.y,
        curX: startPt.x,
        curY: startPt.y,
        targetNodeId: null,
      });
    },
    [startPan],
  );

  const handleZoomStep = useCallback((delta: number) => {
    const rect = viewportElRef.current?.getBoundingClientRect();
    const localX = rect && rect.width > 0 ? rect.width * 0.5 : 0;
    const localY = rect && rect.height > 0 ? rect.height * 0.5 : 0;
    setViewport((prev) => {
      const targetZoom = clampZoom(Math.round((prev.zoom + delta) * 100) / 100);
      return zoomAroundPoint(prev, targetZoom, localX, localY);
    });
  }, []);

  const handleFitCanvas = useCallback(() => {
    const rect = viewportElRef.current?.getBoundingClientRect();
    setViewport(
      computeFitViewport(positionedRef.current, rect?.width ?? 0, rect?.height ?? 0),
    );
  }, []);

  const handleAutoLayout = useCallback(() => {
    const autoMap = computeAutoDagPositions(workflow.nodes, workflow.edges ?? []);
    const nextPositions: Record<string, Point2D> = {};
    for (const [id, pt] of autoMap.entries()) {
      nextPositions[id] = { x: Math.round(pt.x), y: Math.round(pt.y) };
    }
    setDragOverrides(new Map());
    onCommitNodePositionsRef.current?.(nextPositions);
    const nextPositioned: PositionedNode[] = workflow.nodes.map((n) => ({
      node: n,
      x: nextPositions[n.id]?.x ?? n.posX,
      y: nextPositions[n.id]?.y ?? n.posY,
    }));
    const rect = viewportElRef.current?.getBoundingClientRect();
    setViewport(computeFitViewport(nextPositioned, rect?.width ?? 0, rect?.height ?? 0));
  }, [workflow.nodes, workflow.edges]);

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

  const isPanActive = toolMode === 'pan' || spacePressed;
  const zoomPct = Math.round(viewport.zoom * 100);
  const showLegend = viewportSize.width >= 820;

  const viewportCursor = isPanning
    ? 'grabbing'
    : isPanActive
      ? 'grab'
      : connecting
        ? 'crosshair'
        : 'default';

  const scaledGrid = GRID_SPACING * viewport.zoom;
  const dotRadius = Math.max(0.85, Math.min(1.45, viewport.zoom));

  const renderNodeCard = (pos: PositionedNode) => {
    const { node } = pos;
    const meta = blockByType.get(node.blockType);
    const displayTitle = localizeNodeTitle(node, locale, meta ?? null, isTemplateDerived);
    const displaySummary = localizeNodeSummary(node, locale, meta ?? null, isTemplateDerived);
    const isSelected = selectedNodeId === node.id;
    const isDragging = draggingNodeId === node.id;
    const isConnectTarget = connecting?.targetNodeId === node.id;
    const stepLog =
      subView === 'replay' && selectedRun?.workflowId === workflow.id
        ? (selectedRun.steps ?? []).find((s) => s.nodeId === node.id)
        : undefined;
    const hasWiredError = wiredErrorSources.has(node.id);
    const hasWiredFail = wiredFailSources.has(node.id);
    const supportsFail = Boolean(meta?.ports.includes('fail'));
    const supportsError = Boolean(meta?.ports.includes('error'));
    const isDualGate = Boolean(meta?.ports.includes('fail') && meta?.ports.includes('pass'));
    const isTrigger = meta?.category === 'trigger' || node.blockType.startsWith('trigger.');
    const accent = portColor(meta?.category);
    const bottomPortKind: 'error' | 'fail' | null = hasWiredError
      ? 'error'
      : hasWiredFail
        ? 'fail'
        : supportsFail
          ? 'fail'
          : supportsError
            ? 'error'
            : null;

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

    const nodeCursor = isPanning
      ? 'grabbing'
      : isPanActive
        ? 'grab'
        : isDragging
          ? 'grabbing'
          : 'grab';

    return (
      <article
        key={node.id}
        className={isSelected ? 'wf-node is-selected' : 'wf-node'}
        style={{
          position: 'absolute',
          left: `${pos.x}px`,
          top: `${pos.y}px`,
          zIndex: isDragging ? 20 : isSelected ? 6 : 3,
          cursor: nodeCursor,
          userSelect: 'none',
          boxShadow: isDragging
            ? '0 10px 26px rgba(15, 23, 42, 0.22)'
            : isConnectTarget
              ? '0 0 0 2.5px var(--rh-primary), var(--rh-shadow-card)'
              : undefined,
        }}
        data-testid={`wf-node-${node.id}`}
        data-wf-node-id={node.id}
        data-pos-x={pos.x}
        data-pos-y={pos.y}
        onPointerDown={(e) => handleNodePointerDown(e, pos)}
      >
        {!isTrigger && (
          <span
            className="wf-port is-in"
            data-testid={`wf-port-in-${node.id}`}
            style={{
              borderColor: isConnectTarget ? 'var(--rh-primary)' : accent,
              transform: isConnectTarget ? 'translateY(-50%) scale(1.35)' : undefined,
            }}
            aria-hidden="true"
          />
        )}
        <span
          className="wf-port is-out"
          data-testid={`wf-port-out-${node.id}-pass`}
          title={t('workflow.canvas.connectPort')}
          style={{
            borderColor: accent,
            pointerEvents: isPanActive ? 'none' : 'auto',
            cursor: isPanActive ? 'grab' : 'crosshair',
          }}
          onPointerDown={(e) => handlePortPointerDown(e, pos, 'pass')}
          aria-hidden="true"
        />
        {bottomPortKind && (
          <span
            className="wf-port is-out-bottom"
            data-testid={`wf-port-out-${node.id}-${bottomPortKind}`}
            title={t('workflow.canvas.connectPort')}
            style={{
              borderColor:
                bottomPortKind === 'error' ? 'var(--rh-node-agent)' : 'var(--rh-node-gate)',
              opacity: hasWiredError || hasWiredFail || isSelected ? 1 : 0.65,
              pointerEvents: isPanActive ? 'none' : 'auto',
              cursor: isPanActive ? 'grab' : 'crosshair',
            }}
            onPointerDown={(e) => handlePortPointerDown(e, pos, bottomPortKind)}
            aria-hidden="true"
          />
        )}
        <div className="wf-node-inner">
          <button
            type="button"
            className="w-full text-left"
            style={{ cursor: nodeCursor }}
            aria-label={`${t('workflow.canvas.selectNode')} ${displayTitle} (${node.id})`}
            onClick={(e) => {
              if (consumeSuppressedClick() || spacePressedRef.current || toolModeRef.current === 'pan') {
                e.preventDefault();
                return;
              }
              setSelectedEdgeId(null);
              onSelectNode(node.id);
            }}
          >
            <div className={headClass(meta?.category)}>
              <span className="min-w-0 truncate text-[12px] font-semibold text-[var(--rh-text-primary)]">
                {displayTitle}
              </span>
              <Badge variant={riskBadgeVariant(meta?.riskBadge)} className="shrink-0 text-[10px]">
                {riskLabel(meta?.riskBadge)}
              </Badge>
            </div>
            <div className="wf-node-mid truncate">{displaySummary}</div>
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
    { key: 'trigger', label: t('workflow.legend.trigger'), color: 'var(--rh-node-trigger)' },
    { key: 'scope', label: t('workflow.legend.scope'), color: 'var(--rh-node-scope)' },
    { key: 'inspect', label: t('workflow.legend.inspect'), color: 'var(--rh-node-inspect)' },
    { key: 'gate', label: t('workflow.legend.gate'), color: 'var(--rh-node-gate)' },
    { key: 'action', label: t('workflow.legend.action'), color: 'var(--rh-node-action)' },
    { key: 'agent', label: t('workflow.legend.agent'), color: 'var(--rh-node-agent)' },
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

  const previewStroke =
    connecting?.fromPort === 'error'
      ? 'var(--rh-node-agent)'
      : connecting?.fromPort === 'fail'
        ? 'var(--rh-node-gate)'
        : 'var(--rh-primary)';

  const selectedComputedEdge = selectedEdgeId
    ? computedEdges.find((ce) => ce.edge.id === selectedEdgeId) ?? null
    : null;

  return (
    <section
      className="wf-canvas"
      aria-label={t('workflow.tab.canvas')}
      data-testid="workflow-canvas"
    >
      {/* Pinned top strip: Validation Banner + Target Hosts Pill Selector (never drifts during pan) */}
      <div className="flex shrink-0 flex-col gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]/95 px-3.5 py-2 backdrop-blur-sm">
        {validationIssues.length > 0 && (
          <Alert variant="danger" data-testid="workflow-validation-alert">
            <div className="flex flex-col gap-0.5 text-[12px]">
              {validationIssues.map((iss, idx) => (
                <div key={idx}>{iss.message}</div>
              ))}
            </div>
          </Alert>
        )}

        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
            {t('workflow.multihost.targets')}:
          </span>
          {hosts.length === 0 ? (
            <span
              data-testid="wf-no-hosts-empty"
              className="text-[11.5px] text-[var(--rh-text-muted)]"
            >
              {t('workflow.canvas.noHosts')}
            </span>
          ) : (
            hosts.map((h) => {
              const active = selectedHostIds.includes(h.id);
              return (
                <Button
                  key={h.id}
                  size="xs"
                  variant={active ? 'primary' : 'outline'}
                  aria-label={`${t('workflow.canvas.toggleTargetHost')} ${h.name || h.id}`}
                  aria-pressed={active}
                  data-testid={`wf-target-host-${h.id}`}
                  onClick={() => onToggleTargetHost(h.id)}
                >
                  {h.name || h.id}
                </Button>
              );
            })
          )}
        </div>
      </div>

      {/* Authoring Interactive 2D Pan & Zoom Viewport */}
      {subView === 'canvas' && (
        <div
          ref={viewportElRef}
          tabIndex={-1}
          className="relative min-h-0 min-w-0 flex-1 overflow-hidden outline-none select-none"
          data-testid="wf-canvas-viewport"
          data-tool-mode={toolMode}
          data-space-pan={spacePressed ? 'true' : 'false'}
          data-panning={isPanning ? 'true' : 'false'}
          style={{
            cursor: viewportCursor,
            touchAction: 'none',
            backgroundColor: 'var(--rh-bg-canvas)',
            backgroundImage: `radial-gradient(var(--rh-border-default) ${dotRadius.toFixed(2)}px, transparent 0)`,
            backgroundSize: `${scaledGrid.toFixed(2)}px ${scaledGrid.toFixed(2)}px`,
            backgroundPosition: `${viewport.panX.toFixed(2)}px ${viewport.panY.toFixed(2)}px`,
          }}
          onPointerDown={handleViewportPointerDown}
          onAuxClick={(e) => {
            if (e.button === 1) e.preventDefault();
          }}
          onDragOver={(e) => {
            e.preventDefault();
            if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
          }}
          onDrop={(e) => {
            const blockType = e.dataTransfer?.getData('application/x-routehelm-block');
            if (!blockType) return;
            e.preventDefault();
            const rect = viewportElRef.current?.getBoundingClientRect();
            const vp = viewportRef.current;
            let dropPos: Point2D | undefined;
            if (
              rect &&
              rect.width > 0 &&
              rect.height > 0 &&
              Number.isFinite(e.clientX) &&
              Number.isFinite(e.clientY)
            ) {
              const world = screenToWorld(e.clientX, e.clientY, rect, vp.panX, vp.panY, vp.zoom);
              dropPos = {
                x: Math.round(world.x - NODE_W * 0.5),
                y: Math.round(world.y - NODE_H * 0.5),
              };
            } else {
              dropPos = getVisibleInsertPosition();
            }
            onDropBlock(blockType, dropPos, getMaterializedPositions());
          }}
        >
          {/* Transformed 2D World Layer (Nodes + SVG Bézier Edges + Live Wire Preview + Pills) */}
          <div
            className="wf-dag-stage"
            data-testid="workflow-dag-chain"
            data-pan-x={Math.round(viewport.panX * 100) / 100}
            data-pan-y={Math.round(viewport.panY * 100) / 100}
            data-zoom={viewport.zoom}
            style={{
              position: 'absolute',
              left: 0,
              top: 0,
              width: `${svgBounds.width}px`,
              height: `${svgBounds.height}px`,
              overflow: 'visible',
              transform: `translate(${viewport.panX}px, ${viewport.panY}px) scale(${viewport.zoom})`,
              transformOrigin: '0 0',
              willChange: 'transform',
            }}
          >
            <svg
              className="wf-edges-svg"
              width={svgBounds.width}
              height={svgBounds.height}
              style={{ overflow: 'visible' }}
              data-testid="workflow-bezier-edges"
            >
              {computedEdges.map((ce) => {
                const isEdgeSelected = selectedEdgeId === ce.edge.id;
                const baseStrokeWidth =
                  ce.kind === 'gate-pass' || ce.kind === 'error' || ce.kind === 'fail' ? 2 : 1.75;
                return (
                  <g key={ce.edge.id}>
                    <path
                      data-testid={`wf-edge-${ce.edge.id}`}
                      data-selected={isEdgeSelected ? 'true' : 'false'}
                      d={ce.path}
                      fill="none"
                      stroke={isEdgeSelected ? 'var(--rh-primary)' : edgeStroke(ce.kind)}
                      strokeWidth={isEdgeSelected ? 3.25 : baseStrokeWidth}
                      strokeDasharray={
                        ce.kind === 'error' || ce.kind === 'fail' ? '6 4' : undefined
                      }
                      strokeLinecap="round"
                    />
                    <path
                      data-testid={`wf-edge-hit-${ce.edge.id}`}
                      d={ce.path}
                      fill="none"
                      stroke="transparent"
                      strokeWidth={14}
                      strokeLinecap="round"
                      style={{
                        pointerEvents: isPanActive ? 'none' : 'stroke',
                        cursor: isPanActive ? 'grab' : 'pointer',
                      }}
                      onPointerDown={(e) => {
                        if (
                          e.button === 1 ||
                          (e.button === 0 && (spacePressedRef.current || toolModeRef.current === 'pan'))
                        ) {
                          return;
                        }
                        if (e.button === 0) {
                          e.stopPropagation();
                        }
                      }}
                      onClick={(e) => {
                        if (
                          consumeSuppressedClick() ||
                          spacePressedRef.current ||
                          toolModeRef.current === 'pan'
                        ) {
                          return;
                        }
                        e.stopPropagation();
                        viewportElRef.current?.focus({ preventScroll: true });
                        setSelectedEdgeId((prev) => (prev === ce.edge.id ? null : ce.edge.id));
                      }}
                    />
                  </g>
                );
              })}

              {connecting && (
                <path
                  data-testid="wf-connection-preview"
                  d={computePreviewEdgePath(
                    connecting.startX,
                    connecting.startY,
                    connecting.curX,
                    connecting.curY,
                    connecting.fromPort,
                  )}
                  fill="none"
                  stroke={previewStroke}
                  strokeWidth={2}
                  strokeDasharray="5 4"
                  strokeLinecap="round"
                />
              )}
            </svg>

            {computedEdges
              .filter((ce) => Boolean(ce.pillText))
              .map((ce) => {
                const isEdgeSelected = selectedEdgeId === ce.edge.id;
                return (
                  <span
                    key={`pill-${ce.edge.id}`}
                    className={`wf-edge-pill ${
                      ce.kind === 'error'
                        ? 'is-error'
                        : ce.kind === 'fail'
                          ? 'is-fail'
                          : 'is-pass'
                    }`}
                    style={{
                      left: `${ce.labelX}px`,
                      top: `${ce.labelY}px`,
                      pointerEvents: isPanActive ? 'none' : 'auto',
                      cursor: isPanActive ? 'grab' : 'pointer',
                      boxShadow: isEdgeSelected ? '0 0 0 2px var(--rh-primary)' : undefined,
                    }}
                    onPointerDown={(e) => {
                      if (
                        e.button === 0 &&
                        !spacePressedRef.current &&
                        toolModeRef.current !== 'pan'
                      ) {
                        e.stopPropagation();
                      }
                    }}
                    onClick={(e) => {
                      if (
                        consumeSuppressedClick() ||
                        spacePressedRef.current ||
                        toolModeRef.current === 'pan'
                      ) {
                        return;
                      }
                      e.stopPropagation();
                      viewportElRef.current?.focus({ preventScroll: true });
                      setSelectedEdgeId((prev) => (prev === ce.edge.id ? null : ce.edge.id));
                    }}
                  >
                    {ce.pillText}
                  </span>
                );
              })}

            {selectedComputedEdge && onRemoveEdge && (
              <div
                style={{
                  position: 'absolute',
                  left: `${selectedComputedEdge.labelX}px`,
                  top: `${selectedComputedEdge.pillText ? selectedComputedEdge.labelY - 24 : selectedComputedEdge.labelY}px`,
                  transform: 'translate(-50%, -50%)',
                  zIndex: 14,
                }}
                onPointerDown={(e) => e.stopPropagation()}
              >
                <Button
                  size="xs"
                  variant="danger"
                  aria-label={`${t('workflow.canvas.deleteEdge')} (${selectedComputedEdge.edge.id})`}
                  title={t('workflow.canvas.deleteEdge')}
                  data-testid={`wf-edge-delete-${selectedComputedEdge.edge.id}`}
                  className="h-6 gap-1 px-1.5 shadow-sm"
                  onClick={(e) => {
                    e.stopPropagation();
                    const idToRemove = selectedComputedEdge.edge.id;
                    setSelectedEdgeId(null);
                    onRemoveEdge(idToRemove);
                  }}
                >
                  <Trash2Icon className="h-3 w-3" />
                </Button>
              </div>
            )}

            {positioned.map(renderNodeCard)}
          </div>
        </div>
      )}

      {/* Multi-Host Replay Matrix (scrollable pane) */}
      {subView === 'replay' && (
        <div className="wf-canvas-viewport">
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
                    const displayTitle = localizeNodeTitle(
                      n,
                      locale,
                      blockByType.get(n.blockType) ?? null,
                      isTemplateDerived,
                    );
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
                        aria-label={`${t('workflow.replay.selectNode')} ${displayTitle} (${n.id})`}
                        data-testid={`replay-node-btn-${n.id}`}
                        onClick={() => onSelectNode(n.id)}
                      >
                        <span>{displayTitle}</span>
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
                    variant={runStatusBadgeVariant(selectedRun.status)}
                    data-testid="replay-run-status-badge"
                    data-variant={runStatusBadgeVariant(selectedRun.status)}
                  >
                    {localizeExecMode(locale, selectedRun.mode)} ·{' '}
                    {localizeRunStatus(locale, selectedRun.status)}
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
                      hs.status === 'pass' || hs.status === 'passed' || hs.status === 'succeeded'
                        ? 'var(--rh-success)'
                        : hs.status === 'waiting_hitl' || hs.status === 'waiting_gate'
                          ? 'var(--rh-agent)'
                          : hs.status === 'partial'
                            ? 'var(--rh-warning)'
                            : hs.status === 'skipped'
                              ? 'var(--rh-border-default)'
                              : 'var(--rh-danger)';
                    const isRetryingHost = retryingHostKey === `${selectedRun.id}:${hid}`;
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
                                hs.status === 'pass' ||
                                hs.status === 'passed' ||
                                hs.status === 'succeeded'
                                  ? 'success'
                                  : hs.status === 'waiting_hitl' || hs.status === 'waiting_gate'
                                    ? 'agent'
                                    : hs.status === 'partial'
                                      ? 'warning'
                                      : hs.status === 'skipped'
                                        ? 'neutral'
                                        : 'danger'
                              }
                              className="mono"
                            >
                              {hs.status.toUpperCase()}
                              {hs.durationMs > 0 ? ` ${(hs.durationMs / 1000).toFixed(1)}s` : ''}
                            </Badge>
                            {(hs.status === 'fail' ||
                              hs.status === 'failed' ||
                              hs.status === 'rolled_back' ||
                              hs.status === 'aborted' ||
                              hs.status === 'circuit_broken') && (
                              <Button
                                size="xs"
                                variant="outline"
                                disabled={isRetryingHost}
                                aria-label={`${t('workflow.replay.retryHost')} ${hs.hostName}`}
                                data-testid={`replay-retry-host-${hid}`}
                                onClick={() => onRetryRunHost(selectedRun.id, hid)}
                              >
                                <RotateCcwIcon
                                  className={`h-3 w-3 ${isRetryingHost ? 'animate-spin' : ''}`}
                                />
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
        </div>
      )}

      {/* Floating Bottom Canvas HUD (Palette toggle + Legend + Pan/Select Mode + Space Hint + Zoom/Fit) */}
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
            {showLegend && (
              <div className="flex items-center gap-2.5 pl-1" data-testid="wf-canvas-legend">
                {legendItems.map((item) => (
                  <span
                    key={item.key}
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
            )}
          </div>

          <div className="wf-floating-pill gap-1" data-testid="wf-canvas-toolbar">
            {/* Pointer (Select) / Hand (Pan) mode toggle */}
            <div className="inline-flex items-center gap-0.5 rounded-[6px] bg-[var(--rh-bg-subtle)] p-0.5">
              <Button
                size="xs"
                variant={!isPanActive ? 'primary' : 'ghost'}
                aria-label={t('workflow.canvas.modeSelect')}
                aria-pressed={!isPanActive}
                title={t('workflow.canvas.modeSelect')}
                data-testid="wf-canvas-mode-select"
                onClick={() => setToolMode('select')}
                className="h-6 w-6 p-0"
              >
                <MousePointer2Icon className="h-3.5 w-3.5" />
              </Button>
              <Button
                size="xs"
                variant={isPanActive ? 'primary' : 'ghost'}
                aria-label={t('workflow.canvas.modePan')}
                aria-pressed={isPanActive}
                title={t('workflow.canvas.modePan')}
                data-testid="wf-canvas-mode-pan"
                onClick={() => setToolMode('pan')}
                className="h-6 w-6 p-0"
              >
                <HandIcon className="h-3.5 w-3.5" />
              </Button>
            </div>

            <span className="mx-0.5 h-4 w-px bg-[var(--rh-border-subtle)]" aria-hidden="true" />

            {/* Space + Drag hint pill (strictly ASCII inside kbd) */}
            <span
              data-testid="wf-canvas-space-hint"
              title={t('workflow.canvas.spacePanHint')}
              className={`hidden items-center gap-1 rounded-[6px] border px-1.5 py-0.5 text-[10.5px] transition-colors sm:inline-flex ${
                spacePressed
                  ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                  : 'border-transparent text-[var(--rh-text-muted)]'
              }`}
            >
              <kbd className="mono rounded border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-1 text-[10px] leading-4 text-[var(--rh-text-secondary)]">
                Space
              </kbd>
              <span>{t('workflow.canvas.panActionShort')}</span>
            </span>

            <span
              className="mx-0.5 hidden h-4 w-px bg-[var(--rh-border-subtle)] sm:inline-block"
              aria-hidden="true"
            />

            {/* Zoom Controls + Fit + Auto Layout */}
            <Button
              size="xs"
              variant="ghost"
              aria-label={t('workflow.action.zoomOut')}
              title={t('workflow.action.zoomOut')}
              data-testid="wf-zoom-out-btn"
              onClick={() => handleZoomStep(-ZOOM_STEP)}
              className="h-6 w-6 p-0"
            >
              <MinusIcon className="h-3 w-3" />
            </Button>
            <span
              className="mono min-w-[40px] text-center text-[11px] text-[var(--rh-text-secondary)]"
              data-testid="wf-zoom-label"
            >
              {zoomPct}%
            </span>
            <Button
              size="xs"
              variant="ghost"
              aria-label={t('workflow.action.zoomIn')}
              title={t('workflow.action.zoomIn')}
              data-testid="wf-zoom-in-btn"
              onClick={() => handleZoomStep(ZOOM_STEP)}
              className="h-6 w-6 p-0"
            >
              <PlusIcon className="h-3 w-3" />
            </Button>
            <Button
              size="xs"
              variant="ghost"
              aria-label={t('workflow.action.fitCanvas')}
              title={t('workflow.action.fitCanvas')}
              data-testid="wf-canvas-fit-btn"
              onClick={handleFitCanvas}
              className="h-6 gap-1 px-2 text-[11px]"
            >
              <Maximize2Icon className="h-3 w-3" />
              <span>{t('workflow.canvas.fitLabel')}</span>
            </Button>
            <Button
              size="xs"
              variant="ghost"
              aria-label={t('workflow.canvas.autoLayout')}
              title={t('workflow.canvas.autoLayout')}
              data-testid="wf-canvas-autolayout-btn"
              onClick={handleAutoLayout}
              className="h-6 w-6 p-0"
            >
              <LayoutGridIcon className="h-3.5 w-3.5" />
            </Button>
          </div>
        </div>
      )}
    </section>
  );
}
