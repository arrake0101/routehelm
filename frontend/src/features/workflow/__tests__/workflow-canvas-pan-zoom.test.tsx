import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { STANDALONE_BLOCKS_27 } from '@/lib/workflow-standalone';
import type { WorkflowDefinition } from '@/lib/workflow-types';
import { NODE_H, NODE_W, screenToWorld, zoomAroundPoint, type Point2D } from '../canvasLayout';
import { WorkflowCanvas } from '../WorkflowCanvas';

function dispatchPointer(
  target: EventTarget,
  type: 'pointerdown' | 'pointermove' | 'pointerup' | 'pointercancel',
  init: { clientX?: number; clientY?: number; button?: number; pointerId?: number } = {},
) {
  const ev = new MouseEvent(type, {
    bubbles: true,
    cancelable: true,
    clientX: init.clientX ?? 0,
    clientY: init.clientY ?? 0,
    button: init.button ?? 0,
  });
  Object.defineProperty(ev, 'pointerId', { value: init.pointerId ?? 1 });
  act(() => {
    target.dispatchEvent(ev);
  });
  return ev;
}

function dispatchKey(
  target: EventTarget,
  type: 'keydown' | 'keyup',
  init: KeyboardEventInit,
) {
  const ev = new KeyboardEvent(type, { bubbles: true, cancelable: true, ...init });
  act(() => {
    target.dispatchEvent(ev);
  });
  return ev;
}

function makeSimpleWorkflow(): WorkflowDefinition {
  return {
    id: 'wf-pan-zoom-test',
    name: 'Pan Zoom Test Flow',
    isOfficial: false,
    cronEnabled: false,
    defaultMode: 'canary',
    defaultFailPolicy: 'stop_on_error',
    nodes: [
      {
        id: 'n_trigger',
        blockType: 'trigger.manual',
        title: 'Manual Trigger',
        posX: 100,
        posY: 100,
        ruleSummary: 'Trigger start',
      },
      {
        id: 'n_inspect',
        blockType: 'inspect.hostfacts',
        title: 'Inspect Facts',
        posX: 440,
        posY: 100,
        ruleSummary: 'Read-only facts',
      },
      {
        id: 'n_deploy',
        blockType: 'action.protocol_deploy',
        title: 'Deploy Stack',
        posX: 780,
        posY: 100,
        ruleSummary: 'Deploy sing-box',
      },
    ],
    edges: [
      { id: 'e_1', fromNodeId: 'n_trigger', fromPort: 'pass', toNodeId: 'n_inspect' },
    ],
  };
}

const MOCK_HOST: HostRecord = {
  id: 'jp-01',
  name: 'JP-01',
  host: '1.1.1.1',
  port: 22,
  username: 'root',
  credRef: 'vault://ssh/jp-01',
  hostKeyFp: '',
  tagsJson: '[]',
  role: 'direct',
  provider: 'mock',
  region: 'JP',
  expireDate: '',
  monthlyBwGb: 1000,
  usedBwGb: 100,
  status: 'online',
  lastRttMs: 38,
  factsJson: '{}',
  probeJson: '{}',
  zeroWrite: true,
  mutatingOps: 0,
  lastMutatedAt: '',
  networkMode: 'direct',
  portRange: '',
  internalIp: '',
  notes: '',
  createdAt: '2026-11-28T00:00:00Z',
  updatedAt: '2026-11-28T00:00:00Z',
};

function Harness({
  locale = 'zh-CN',
  initialWorkflow = makeSimpleWorkflow(),
  onDropSpy,
  onAddEdgeSpy,
}: {
  locale?: string;
  initialWorkflow?: WorkflowDefinition;
  onDropSpy?: (blockType: string, worldPos?: Point2D) => void;
  onAddEdgeSpy?: (fromId: string, port: string, toId: string) => void;
}) {
  const [wf, setWf] = useState<WorkflowDefinition>(initialWorkflow);
  const [selectedId, setSelectedId] = useState(initialWorkflow.nodes[0]?.id ?? '');

  return (
    <div style={{ width: 900, height: 640, display: 'flex' }}>
      <WorkflowCanvas
        locale={locale}
        subView="canvas"
        workflow={wf}
        blocks={STANDALONE_BLOCKS_27}
        hosts={[MOCK_HOST]}
        selectedHostIds={['jp-01']}
        selectedNodeId={selectedId}
        selectedRun={null}
        validationIssues={[]}
        onSelectNode={setSelectedId}
        onToggleTargetHost={() => {}}
        onDropBlock={(blockType, worldPos) => {
          onDropSpy?.(blockType, worldPos);
          const pos = worldPos ?? { x: 200, y: 200 };
          setWf((prev) => ({
            ...prev,
            nodes: [
              ...prev.nodes,
              {
                id: `dropped_${prev.nodes.length + 1}`,
                blockType,
                title: blockType,
                posX: pos.x,
                posY: pos.y,
              },
            ],
          }));
        }}
        onCommitNodePositions={(positions) => {
          setWf((prev) => ({
            ...prev,
            nodes: prev.nodes.map((n) =>
              positions[n.id] ? { ...n, posX: positions[n.id].x, posY: positions[n.id].y } : n,
            ),
          }));
        }}
        onAddEdge={(fromId, port, toId) => {
          onAddEdgeSpy?.(fromId, port, toId);
          setWf((prev) => ({
            ...prev,
            edges: [
              ...prev.edges,
              { id: `e_${prev.edges.length + 1}`, fromNodeId: fromId, fromPort: port, toNodeId: toId },
            ],
          }));
        }}
        onRetryRunHost={() => {}}
        onOpenAgentRescue={() => {}}
        onTogglePalette={() => {}}
      />
    </div>
  );
}

function mockViewportRect(el: HTMLElement, rect = { left: 100, top: 50, width: 800, height: 600 }) {
  vi.spyOn(el, 'getBoundingClientRect').mockReturnValue({
    left: rect.left,
    top: rect.top,
    right: rect.left + rect.width,
    bottom: rect.top + rect.height,
    width: rect.width,
    height: rect.height,
    x: rect.left,
    y: rect.top,
    toJSON: () => rect,
  });
}

describe('WorkflowCanvas 2D Pan/Zoom, Space-Drag, World-Space Drag/Drop & Port Wiring', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('supports Space hold + pointer drag panning even starting over a node, and cleanly releases on keyup & window blur', () => {
    render(<Harness />);
    const viewport = screen.getByTestId('wf-canvas-viewport');
    const stage = screen.getByTestId('workflow-dag-chain');
    const node = screen.getByTestId('wf-node-n_trigger');

    expect(viewport.getAttribute('data-space-pan')).toBe('false');
    expect(stage.getAttribute('data-pan-x')).toBe('0');
    expect(stage.getAttribute('data-pan-y')).toBe('0');

    // Hold Space -> enters temporary Pan mode & prevents default scroll
    const spaceDown = dispatchKey(window, 'keydown', { key: ' ', code: 'Space' });
    expect(spaceDown.defaultPrevented).toBe(true);
    expect(viewport.getAttribute('data-space-pan')).toBe('true');
    expect(viewport.style.cursor).toBe('grab');

    // Drag starting directly ON TOP OF a node -> pans canvas instead of moving node!
    dispatchPointer(node, 'pointerdown', { clientX: 200, clientY: 160, button: 0 });
    expect(viewport.getAttribute('data-panning')).toBe('true');
    expect(viewport.style.cursor).toBe('grabbing');

    dispatchPointer(window, 'pointermove', { clientX: 340, clientY: 230, button: 0 });
    dispatchPointer(window, 'pointerup', { clientX: 340, clientY: 230, button: 0 });

    expect(stage.getAttribute('data-pan-x')).toBe('140');
    expect(stage.getAttribute('data-pan-y')).toBe('70');
    expect(stage.style.transform).toContain('translate(140px, 70px) scale(1)');
    expect(viewport.style.backgroundPosition).toBe('140px 70px');

    // Node world coordinates MUST NOT have changed during Space+Pan
    expect(node.getAttribute('data-pos-x')).toBe('100');
    expect(node.getAttribute('data-pos-y')).toBe('100');

    // Release Space -> exits temporary Pan mode cleanly
    dispatchKey(window, 'keyup', { key: ' ', code: 'Space' });
    expect(viewport.getAttribute('data-space-pan')).toBe('false');
    expect(viewport.style.cursor).toBe('default');

    // Hold Space again, then trigger window blur -> Space must never stick!
    dispatchKey(window, 'keydown', { key: ' ', code: 'Space' });
    expect(viewport.getAttribute('data-space-pan')).toBe('true');
    act(() => {
      window.dispatchEvent(new Event('blur'));
    });
    expect(viewport.getAttribute('data-space-pan')).toBe('false');
  });

  it('ignores Space, V, and H shortcuts while typing inside Inspector inputs', async () => {
    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-01-new-vps-audit'));

    const viewport = await screen.findByTestId('wf-canvas-viewport');
    const inspector = await screen.findByTestId('workflow-authoring-inspector');
    const titleInput = inspector.querySelector('input') as HTMLInputElement;
    expect(titleInput).toBeTruthy();

    titleInput.focus();
    const spaceInInput = dispatchKey(titleInput, 'keydown', { key: ' ', code: 'Space' });
    expect(spaceInInput.defaultPrevented).toBe(false);
    expect(viewport.getAttribute('data-space-pan')).toBe('false');

    dispatchKey(titleInput, 'keydown', { key: 'h', code: 'KeyH' });
    expect(viewport.getAttribute('data-tool-mode')).toBe('select');
  });

  it('supports Hand/Select mode toggle (buttons + H/V shortcuts), middle-mouse drag, and empty-background drag', () => {
    render(<Harness />);
    const viewport = screen.getByTestId('wf-canvas-viewport');
    const stage = screen.getByTestId('workflow-dag-chain');
    const node = screen.getByTestId('wf-node-n_trigger');

    // Empty background drag in Select mode pans smoothly (zero dead drag)
    dispatchPointer(viewport, 'pointerdown', { clientX: 50, clientY: 50, button: 0 });
    dispatchPointer(window, 'pointermove', { clientX: 90, clientY: 80, button: 0 });
    dispatchPointer(window, 'pointerup', { clientX: 90, clientY: 80, button: 0 });
    expect(stage.getAttribute('data-pan-x')).toBe('40');
    expect(stage.getAttribute('data-pan-y')).toBe('30');

    // Middle-mouse drag over a node always pans smoothly
    dispatchPointer(node, 'pointerdown', { clientX: 200, clientY: 160, button: 1 });
    dispatchPointer(window, 'pointermove', { clientX: 160, clientY: 120, button: 1 });
    dispatchPointer(window, 'pointerup', { clientX: 160, clientY: 120, button: 1 });
    expect(stage.getAttribute('data-pan-x')).toBe('0');
    expect(stage.getAttribute('data-pan-y')).toBe('-10');
    expect(node.getAttribute('data-pos-x')).toBe('100');

    // Click Hand (Pan) mode toggle button -> dragging a node pans canvas instead of moving node
    fireEvent.click(screen.getByTestId('wf-canvas-mode-pan'));
    expect(viewport.getAttribute('data-tool-mode')).toBe('pan');
    expect(viewport.style.cursor).toBe('grab');

    dispatchPointer(node, 'pointerdown', { clientX: 100, clientY: 100, button: 0 });
    dispatchPointer(window, 'pointermove', { clientX: 150, clientY: 125, button: 0 });
    dispatchPointer(window, 'pointerup', { clientX: 150, clientY: 125, button: 0 });
    expect(stage.getAttribute('data-pan-x')).toBe('50');
    expect(stage.getAttribute('data-pan-y')).toBe('15');
    expect(node.getAttribute('data-pos-x')).toBe('100');

    // Press V -> switches back to Select mode; press H -> switches to Pan mode; click Select button
    dispatchKey(window, 'keydown', { key: 'v', code: 'KeyV' });
    expect(viewport.getAttribute('data-tool-mode')).toBe('select');
    dispatchKey(window, 'keydown', { key: 'h', code: 'KeyH' });
    expect(viewport.getAttribute('data-tool-mode')).toBe('pan');
    fireEvent.click(screen.getByTestId('wf-canvas-mode-select'));
    expect(viewport.getAttribute('data-tool-mode')).toBe('select');
  });

  it('supports Zoom buttons, Ctrl+Wheel zoom-to-cursor, unmodified Wheel pan, and Fit-to-View', () => {
    render(<Harness />);
    const viewport = screen.getByTestId('wf-canvas-viewport');
    const stage = screen.getByTestId('workflow-dag-chain');
    mockViewportRect(viewport, { left: 0, top: 0, width: 800, height: 600 });

    // Zoom In / Zoom Out buttons clamp cleanly between 35% and 200%
    fireEvent.click(screen.getByTestId('wf-zoom-in-btn'));
    expect(screen.getByTestId('wf-zoom-label').textContent).toBe('125%');
    expect(viewport.style.backgroundSize).toBe('25px 25px');

    for (let i = 0; i < 6; i++) fireEvent.click(screen.getByTestId('wf-zoom-in-btn'));
    expect(screen.getByTestId('wf-zoom-label').textContent).toBe('200%');

    for (let i = 0; i < 10; i++) fireEvent.click(screen.getByTestId('wf-zoom-out-btn'));
    expect(screen.getByTestId('wf-zoom-label').textContent).toBe('35%');

    // Fit to View fits & centers the 3-node workflow (x: 100..990, width: 890 > availW 720 -> zooms smoothly)
    fireEvent.click(screen.getByTestId('wf-canvas-fit-btn'));
    const fitZoom = Number(stage.getAttribute('data-zoom'));
    expect(fitZoom).toBeGreaterThan(0.6);
    expect(fitZoom).toBeLessThanOrEqual(1);

    // Unmodified wheel pans smoothly
    const beforePanX = Number(stage.getAttribute('data-pan-x'));
    const beforePanY = Number(stage.getAttribute('data-pan-y'));
    const panWheel = new WheelEvent('wheel', { deltaX: 30, deltaY: 45, cancelable: true });
    act(() => {
      viewport.dispatchEvent(panWheel);
    });
    expect(panWheel.defaultPrevented).toBe(true);
    expect(Number(stage.getAttribute('data-pan-x'))).toBeCloseTo(beforePanX - 30, 1);
    expect(Number(stage.getAttribute('data-pan-y'))).toBeCloseTo(beforePanY - 45, 1);

    // Ctrl+Wheel zooms smoothly toward cursor pointer keeping world point pinned
    const zBefore = Number(stage.getAttribute('data-zoom'));
    const pxBefore = Number(stage.getAttribute('data-pan-x'));
    const pyBefore = Number(stage.getAttribute('data-pan-y'));
    const cursorX = 320;
    const cursorY = 240;
    const worldBefore = screenToWorld(cursorX, cursorY, { left: 0, top: 0 }, pxBefore, pyBefore, zBefore);

    const zoomWheel = new WheelEvent('wheel', {
      deltaY: -100,
      ctrlKey: true,
      clientX: cursorX,
      clientY: cursorY,
      cancelable: true,
    });
    act(() => {
      viewport.dispatchEvent(zoomWheel);
    });
    expect(zoomWheel.defaultPrevented).toBe(true);

    const zAfter = Number(stage.getAttribute('data-zoom'));
    expect(zAfter).toBeGreaterThan(zBefore);
    const worldAfter = screenToWorld(
      cursorX,
      cursorY,
      { left: 0, top: 0 },
      Number(stage.getAttribute('data-pan-x')),
      Number(stage.getAttribute('data-pan-y')),
      zAfter,
    );
    expect(worldAfter.x).toBeCloseTo(worldBefore.x, 1);
    expect(worldAfter.y).toBeCloseTo(worldBefore.y, 1);
  });

  it('keeps node dragging 1:1 glued to pointer under zoomed & panned viewport and updates SVG edges', () => {
    render(<Harness />);
    const viewport = screen.getByTestId('wf-canvas-viewport');
    const stage = screen.getByTestId('workflow-dag-chain');
    const node = screen.getByTestId('wf-node-n_inspect');
    const edgesSvg = screen.getByTestId('workflow-bezier-edges');

    // Zoom out twice -> 50% (0.5x)
    fireEvent.click(screen.getByTestId('wf-zoom-out-btn'));
    fireEvent.click(screen.getByTestId('wf-zoom-out-btn'));
    expect(screen.getByTestId('wf-zoom-label').textContent).toBe('50%');

    // Pan empty background by (+120, +80)
    dispatchPointer(viewport, 'pointerdown', { clientX: 10, clientY: 10, button: 0 });
    dispatchPointer(window, 'pointermove', { clientX: 130, clientY: 90, button: 0 });
    dispatchPointer(window, 'pointerup', { clientX: 130, clientY: 90, button: 0 });
    expect(stage.getAttribute('data-pan-x')).toBe('120');
    expect(stage.getAttribute('data-pan-y')).toBe('80');

    const pathBefore = edgesSvg.querySelector('path')?.getAttribute('d') ?? '';
    expect(node.getAttribute('data-pos-x')).toBe('440');
    expect(node.getAttribute('data-pos-y')).toBe('100');

    // Drag n_inspect by screen delta (+60, +40) at zoom=0.5 -> world delta MUST be (+120, +80)!
    dispatchPointer(node, 'pointerdown', { clientX: 300, clientY: 200, button: 0 });
    dispatchPointer(window, 'pointermove', { clientX: 360, clientY: 240, button: 0 });
    dispatchPointer(window, 'pointerup', { clientX: 360, clientY: 240, button: 0 });

    expect(node.getAttribute('data-pos-x')).toBe('560');
    expect(node.getAttribute('data-pos-y')).toBe('180');

    // Connected Bézier edge dynamically moved to new port coordinates (560, 180 + 44 = 224)
    const pathAfter = edgesSvg.querySelector('path')?.getAttribute('d') ?? '';
    expect(pathAfter).not.toBe(pathBefore);
    expect(pathAfter).toContain('560.0 224.0');

    // Auto Layout reorganizes moved nodes cleanly to DAG coordinates and resets viewport zoom
    fireEvent.click(screen.getByTestId('wf-canvas-autolayout-btn'));
    expect(Number(node.getAttribute('data-pos-x'))).toBe(318);
    expect(Number(node.getAttribute('data-pos-y'))).toBe(78);
    expect(screen.getByTestId('wf-zoom-label').textContent).toBe('100%');
  });

  it('converts Palette drag-and-drop screen coordinates to exact world coordinates under pan & zoom', () => {
    const onDropSpy = vi.fn();
    render(<Harness onDropSpy={onDropSpy} />);
    const viewport = screen.getByTestId('wf-canvas-viewport');
    mockViewportRect(viewport, { left: 100, top: 50, width: 800, height: 600 });

    // Zoom to 50% (around center (400, 300))
    fireEvent.click(screen.getByTestId('wf-zoom-out-btn'));
    fireEvent.click(screen.getByTestId('wf-zoom-out-btn'));
    const stage = screen.getByTestId('workflow-dag-chain');
    const panX = Number(stage.getAttribute('data-pan-x'));
    const panY = Number(stage.getAttribute('data-pan-y'));
    const zoom = Number(stage.getAttribute('data-zoom'));
    expect(zoom).toBe(0.5);

    const clientX = 430;
    const clientY = 290;
    const expectedWorld = screenToWorld(clientX, clientY, { left: 100, top: 50 }, panX, panY, zoom);

    const dropEv = new MouseEvent('drop', {
      bubbles: true,
      cancelable: true,
      clientX,
      clientY,
    });
    Object.defineProperty(dropEv, 'dataTransfer', {
      value: {
        getData: (mime: string) =>
          mime === 'application/x-routehelm-block' ? 'gate.if_switch' : '',
      },
    });
    act(() => {
      viewport.dispatchEvent(dropEv);
    });

    expect(onDropSpy).toHaveBeenCalledTimes(1);
    const [blockType, dropPos] = onDropSpy.mock.calls[0];
    expect(blockType).toBe('gate.if_switch');
    expect(dropPos).toEqual({
      x: Math.round(expectedWorld.x - NODE_W * 0.5),
      y: Math.round(expectedWorld.y - NODE_H * 0.5),
    });
  });

  it('places click-added Palette blocks visibly inside the panned viewport', async () => {
    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-01-new-vps-audit'));

    const viewport = await screen.findByTestId('wf-canvas-viewport');
    mockViewportRect(viewport, { left: 0, top: 0, width: 700, height: 500 });

    // Pan viewport far left so original nodes are off-screen to the left
    dispatchPointer(viewport, 'pointerdown', { clientX: 600, clientY: 200, button: 0 });
    dispatchPointer(window, 'pointermove', { clientX: -1200, clientY: 200, button: 0 });
    dispatchPointer(window, 'pointerup', { clientX: -1200, clientY: 200, button: 0 });

    const stage = screen.getByTestId('workflow-dag-chain');
    const panX = Number(stage.getAttribute('data-pan-x'));
    const panY = Number(stage.getAttribute('data-pan-y'));

    fireEvent.click(screen.getByTestId('palette-add-gate.if_switch'));

    await waitFor(() => {
      const added = screen.getByTestId('wf-node-gate_if_switch_5');
      const nx = Number(added.getAttribute('data-pos-x'));
      const ny = Number(added.getAttribute('data-pos-y'));
      // Verify the added node's screen bounding box sits cleanly inside [0..700] x [0..500]
      const screenX = nx + panX;
      const screenY = ny + panY;
      expect(screenX).toBeGreaterThanOrEqual(0);
      expect(screenX + NODE_W).toBeLessThanOrEqual(700);
      expect(screenY).toBeGreaterThanOrEqual(0);
      expect(screenY + NODE_H).toBeLessThanOrEqual(500);
    });
  });

  it('supports live port-to-port wire preview and connecting two nodes', () => {
    const onAddEdgeSpy = vi.fn();
    render(<Harness onAddEdgeSpy={onAddEdgeSpy} />);
    const viewport = screen.getByTestId('wf-canvas-viewport');
    mockViewportRect(viewport, { left: 0, top: 0, width: 1000, height: 600 });

    const outPort = screen.getByTestId('wf-port-out-n_inspect-pass');
    dispatchPointer(outPort, 'pointerdown', { clientX: 650, clientY: 144, button: 0 });

    // Move toward n_deploy (x=780, y=100) -> renders live preview path
    dispatchPointer(window, 'pointermove', { clientX: 800, clientY: 144, button: 0 });
    expect(screen.getByTestId('wf-connection-preview')).toBeInTheDocument();

    // Release over n_deploy -> creates pass edge n_inspect -> n_deploy
    dispatchPointer(window, 'pointerup', { clientX: 800, clientY: 144, button: 0 });
    expect(screen.queryByTestId('wf-connection-preview')).not.toBeInTheDocument();
    expect(onAddEdgeSpy).toHaveBeenCalledWith('n_inspect', 'pass', 'n_deploy');
  });

  it('keeps zero CJK inside .mono/kbd/code elements and valid math invariants in zoomAroundPoint', () => {
    const { container } = render(<Harness locale="zh-CN" />);
    const monoNodes = container.querySelectorAll('.mono, code, pre, kbd');
    for (const el of Array.from(monoNodes)) {
      expect(hasCjk(el.textContent ?? '')).toBe(false);
    }

    const toolbar = screen.getByTestId('wf-canvas-toolbar');
    expect(toolbar).toBeInTheDocument();
    expect(screen.getByTestId('wf-canvas-mode-select')).toBeInTheDocument();
    expect(screen.getByTestId('wf-canvas-mode-pan')).toBeInTheDocument();
    expect(screen.getByTestId('wf-canvas-fit-btn')).toBeInTheDocument();

    // Verify zoomAroundPoint mathematical invariant directly
    const next = zoomAroundPoint({ panX: 50, panY: -20, zoom: 1.0 }, 1.5, 350, 220);
    const w1 = screenToWorld(350, 220, { left: 0, top: 0 }, 50, -20, 1.0);
    const w2 = screenToWorld(350, 220, { left: 0, top: 0 }, next.panX, next.panY, next.zoom);
    expect(w2.x).toBeCloseTo(w1.x, 5);
    expect(w2.y).toBeCloseTo(w1.y, 5);
  });
});
