import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_TEMPLATES_3,
  createStandaloneSampleRun,
} from '@/lib/workflow-standalone';
import type {
  WorkflowAgentHandoffPayload,
  WorkflowDefinition,
} from '@/lib/workflow-types';
import { layoutWorkflowGraph } from '../elkLayout';
import {
  BATCH_GROUP_NODE_TYPE,
  BLOCK_DRAG_MIME,
  WORKFLOW_BLOCK_NODE_TYPE,
  definitionToFlow,
  ensureBatchBounds,
  flowToDefinition,
  getNodeOutputPorts,
  isValidWorkflowConnection,
} from '../flowAdapter';
import { useWorkflowStore } from '../useWorkflowStore';
import { WorkflowCanvas } from '../WorkflowCanvas';
import { installReactFlowJsdomMocks } from './reactflow-test-utils';

const MOCK_HOST: HostRecord = {
  id: 'jp-01',
  name: 'JP-01',
  host: '203.0.113.10',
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
  networkMode: 'public_ip',
  portRange: '',
  internalIp: '',
  notes: '',
  createdAt: '2026-11-30T00:00:00Z',
  updatedAt: '2026-11-30T00:00:00Z',
};

function makeV2Workflow(): WorkflowDefinition {
  return {
    id: 'wf-rf-canvas-test',
    version: 2,
    name: 'React Flow Canvas Test',
    isOfficial: false,
    cronEnabled: false,
    defaultMode: 'canary',
    defaultFailPolicy: 'stop_on_error',
    nodes: [
      {
        id: 'n_trigger',
        type: 'trigger.form',
        label: 'Launch Form',
        target: 'memory',
        position: { x: 40, y: 120 },
        ruleSummary: 'Form inputs',
        config: { inputsSchema: [] },
      },
      {
        id: 'n_batch',
        type: 'logic.batch',
        label: 'Fleet Batch',
        target: 'memory',
        position: { x: 340, y: 60 },
        width: 400,
        height: 240,
        config: {
          itemsExpr: '{{inputs.hostIds}}',
          strategy: 'canary',
          maxConcurrency: 3,
          continueOnError: true,
        },
      },
      {
        id: 'n_ssh_child',
        type: 'ssh.exec',
        label: 'Probe Host',
        target: 'host',
        parentId: 'n_batch',
        position: { x: 24, y: 72 },
        concurrencyKey: 'host:{{item.hostId}}',
        concurrencyLimit: 1,
        config: { hostRef: '{{item.hostId}}', script: 'uptime' },
      },
      {
        id: 'n_local_speed',
        type: 'local.exec',
        label: 'Local Speedtest',
        target: 'local',
        position: { x: 820, y: 120 },
        concurrencyKey: 'local-nic',
        concurrencyLimit: 1,
        config: { command: 'curl -sS https://example.com', requiresApproval: true },
      },
    ],
    edges: [
      { id: 'e_1', source: 'n_trigger', sourceHandle: 'out', target: 'n_batch' },
      { id: 'e_2', source: 'n_batch', sourceHandle: 'out', target: 'n_local_speed' },
    ],
  };
}

function dispatchKey(target: EventTarget, init: KeyboardEventInit) {
  const ev = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init });
  act(() => {
    target.dispatchEvent(ev);
  });
  return ev;
}

describe('Wave 16 React Flow Canvas, flowAdapter, useWorkflowStore (Zundo), & Offline ELK Layout', () => {
  let restoreMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreMocks = installReactFlowJsdomMocks();
    useWorkflowStore.getState().loadDefinition(makeV2Workflow());
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreMocks?.();
    restoreMocks = null;
  });

  it('flowAdapter: round-trips v2 definitions, sorts logic.batch parents before children, auto-sizes batch bounds, and enforces connection rules', () => {
    const def = makeV2Workflow();
    // Intentionally place child BEFORE parent to test parent-first sorting
    const unordered: WorkflowDefinition = {
      ...def,
      nodes: [def.nodes[2], def.nodes[0], def.nodes[1], def.nodes[3]],
    };

    const { nodes, edges } = definitionToFlow(unordered);
    const parentIdx = nodes.findIndex((n) => n.id === 'n_batch');
    const childIdx = nodes.findIndex((n) => n.id === 'n_ssh_child');
    expect(parentIdx).toBeGreaterThanOrEqual(0);
    expect(childIdx).toBeGreaterThan(parentIdx);
    expect(nodes[parentIdx].type).toBe(BATCH_GROUP_NODE_TYPE);
    expect(nodes[childIdx].type).toBe(WORKFLOW_BLOCK_NODE_TYPE);
    expect(nodes[childIdx].parentId).toBe('n_batch');

    // Oversized child position expands parent batch container bounds automatically
    const shifted = nodes.map((n) =>
      n.id === 'n_ssh_child' ? { ...n, position: { x: 420, y: 180 } } : n,
    );
    const bounded = ensureBatchBounds(shifted);
    const resizedBatch = bounded.find((n) => n.id === 'n_batch')!;
    expect(Number(resizedBatch.style?.width ?? 0)).toBeGreaterThanOrEqual(420 + 248 + 24);
    expect(Number(resizedBatch.style?.height ?? 0)).toBeGreaterThanOrEqual(180 + 112 + 24);

    // Round-trip back to WorkflowDefinition preserves parentId, concurrencyKey, and edges
    const roundTripped = flowToDefinition(def, nodes, edges);
    expect(roundTripped.version).toBe(2);
    const rtChild = roundTripped.nodes.find((n) => n.id === 'n_ssh_child');
    expect(rtChild?.parentId).toBe('n_batch');
    expect(rtChild?.concurrencyKey).toBe('host:{{item.hostId}}');
    expect(roundTripped.edges).toHaveLength(2);

    // Dynamic ports on logic.branch and terminal output.artifact
    expect(
      getNodeOutputPorts({
        type: 'logic.branch',
        config: {
          cases: [
            { port: 'fast', label: 'Fast', expr: 'rtt < 80' },
            { port: 'slow', label: 'Slow', expr: 'rtt >= 80' },
          ],
        },
      }).map((p) => p.id),
    ).toEqual(['fast', 'slow', 'default']);
    expect(getNodeOutputPorts({ type: 'output.artifact', config: {} })).toEqual([]);

    // Connection rules: reject self-loop, trigger target, duplicate edge, cross-batch edge, non-AI cycle
    expect(isValidWorkflowConnection({ source: 'n_batch', target: 'n_batch', sourceHandle: 'out', targetHandle: 'in' }, nodes, edges)).toBe(false);
    expect(isValidWorkflowConnection({ source: 'n_local_speed', target: 'n_trigger', sourceHandle: 'out', targetHandle: 'in' }, nodes, edges)).toBe(false);
    expect(isValidWorkflowConnection({ source: 'n_trigger', target: 'n_batch', sourceHandle: 'out', targetHandle: 'in' }, nodes, edges)).toBe(false);
    expect(isValidWorkflowConnection({ source: 'n_trigger', target: 'n_ssh_child', sourceHandle: 'out', targetHandle: 'in' }, nodes, edges)).toBe(false);
    expect(isValidWorkflowConnection({ source: 'n_local_speed', target: 'n_batch', sourceHandle: 'out', targetHandle: 'in' }, nodes, edges)).toBe(false);

    // Bounded ai.step loop-back IS allowed
    const aiDef = structuredClone(STANDALONE_TEMPLATES_3[0].definition);
    const aiFlow = definitionToFlow(aiDef);
    expect(
      isValidWorkflowConnection(
        { source: 'ai_tune_08', target: 'local_speed_06', sourceHandle: 'out', targetHandle: 'in' },
        aiFlow.nodes,
        aiFlow.edges,
      ),
    ).toBe(true);
  });

  it('useWorkflowStore (Zustand + Zundo): tracks semantic mutations for Undo/Redo, ignores selection noise, and supports Copy/Paste + Batch Strategy updates', () => {
    const store = useWorkflowStore.getState();
    store.loadDefinition(makeV2Workflow());
    expect(useWorkflowStore.temporal.getState().pastStates).toHaveLength(0);

    // Selection-only updates must NOT pollute Zundo history
    useWorkflowStore.getState().setSelectedNodeId('n_local_speed');
    useWorkflowStore.getState().setSelectedNodeId('n_batch');
    expect(useWorkflowStore.temporal.getState().pastStates).toHaveLength(0);

    // Add a new node -> recorded in temporal history
    const aiMeta = STANDALONE_BLOCKS_12.find((b) => b.type === 'ai.step')!;
    const added = useWorkflowStore.getState().addBlockNode(aiMeta, { x: 1120, y: 120 }, undefined, 'en-US');
    expect(useWorkflowStore.getState().nodes.some((n) => n.id === added.id)).toBe(true);
    expect(useWorkflowStore.temporal.getState().pastStates.length).toBeGreaterThanOrEqual(1);

    // Undo removes added node; Redo restores it
    useWorkflowStore.temporal.getState().undo();
    expect(useWorkflowStore.getState().nodes.some((n) => n.id === added.id)).toBe(false);
    useWorkflowStore.temporal.getState().redo();
    expect(useWorkflowStore.getState().nodes.some((n) => n.id === added.id)).toBe(true);

    // Update batch strategy -> recorded cleanly & undoable
    useWorkflowStore.getState().updateBatchStrategy('n_batch', 'parallel');
    expect(
      useWorkflowStore.getState().nodes.find((n) => n.id === 'n_batch')?.data.node.config.strategy,
    ).toBe('parallel');
    useWorkflowStore.temporal.getState().undo();
    expect(
      useWorkflowStore.getState().nodes.find((n) => n.id === 'n_batch')?.data.node.config.strategy,
    ).toBe('canary');

    // Copy & Paste selected node duplicates with offset position
    useWorkflowStore.getState().setSelectedNodeId('n_local_speed');
    expect(useWorkflowStore.getState().copySelected()).toBe(true);
    const pasted = useWorkflowStore.getState().pasteClipboard();
    expect(pasted).toHaveLength(1);
    expect(pasted[0].id).not.toBe('n_local_speed');
    expect(pasted[0].data.node.type).toBe('local.exec');
  });

  it('elkLayout: lays out flat, compound logic.batch, and ai.step loop-back graphs offline with finite non-overlapping boxes', async () => {
    const def = makeV2Workflow();
    // Collapse all coordinates to (0, 0) to verify ELK computes separated layout
    const collapsed: WorkflowDefinition = {
      ...def,
      nodes: def.nodes.map((n) => ({ ...n, position: { x: 0, y: 0 } })),
    };
    const { nodes, edges } = definitionToFlow(collapsed);

    const laidOut = await layoutWorkflowGraph(nodes, edges);
    expect(laidOut).toHaveLength(nodes.length);

    const trigger = laidOut.find((n) => n.id === 'n_trigger')!;
    const batch = laidOut.find((n) => n.id === 'n_batch')!;
    const child = laidOut.find((n) => n.id === 'n_ssh_child')!;
    const localSpeed = laidOut.find((n) => n.id === 'n_local_speed')!;

    for (const n of [trigger, batch, child, localSpeed]) {
      expect(Number.isFinite(n.position.x)).toBe(true);
      expect(Number.isFinite(n.position.y)).toBe(true);
    }

    // Left-to-right topological ordering: trigger -> batch -> localSpeed without horizontal overlap
    expect(batch.position.x).toBeGreaterThan(trigger.position.x + 200);
    expect(localSpeed.position.x).toBeGreaterThan(batch.position.x + 300);

    // Child remains positioned below batch header inside batch bounds
    expect(child.parentId).toBe('n_batch');
    expect(child.position.y).toBeGreaterThanOrEqual(56);
    expect(Number(batch.style?.width ?? 0)).toBeGreaterThanOrEqual(380);
    expect(Number(batch.style?.height ?? 0)).toBeGreaterThanOrEqual(220);

    // Also verify bounded ai.step cycle template lays out without throwing
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_3[0].definition);
    tpl1.edges.push({
      id: 'e_loop',
      source: 'ai_tune_08',
      sourceHandle: 'out',
      target: 'local_speed_06',
    });
    const flow1 = definitionToFlow(tpl1);
    const laidOutLoop = await layoutWorkflowGraph(flow1.nodes, flow1.edges);
    expect(laidOutLoop).toHaveLength(flow1.nodes.length);
  });

  it('WorkflowCanvas: renders React Flow nodes, BatchGroupNode strategy toggle, concurrencyKey lock pill, toolbar Undo/Redo/ELK, and AI rescue / Rerun quick actions', async () => {
    const onRerunFromNode = vi.fn();
    const onOpenAgentRescue = vi.fn<(payload: WorkflowAgentHandoffPayload) => void>();
    const sampleRun = createStandaloneSampleRun();
    sampleRun.workflowId = 'wf-rf-canvas-test';
    sampleRun.nodeStates = {
      n_trigger: { nodeId: 'n_trigger', status: 'passed', durationMs: 8 },
      n_batch: {
        nodeId: 'n_batch',
        status: 'running',
        batchTotal: 3,
        batchDone: 1,
        batchFailed: 0,
      },
      n_local_speed: {
        nodeId: 'n_local_speed',
        status: 'failed',
        durationMs: 1200,
        error: 'local speedtest timeout',
      },
    };
    sampleRun.steps = [
      {
        id: 'st-local-fail',
        runId: sampleRun.id,
        hostId: 'jp-01',
        nodeId: 'n_local_speed',
        blockType: 'local.exec',
        status: 'failed',
        outPort: 'error',
        input: {},
        output: {},
        logsText: 'curl: (28) Operation timed out',
        errorText: 'local speedtest timeout',
        zeroWrite: true,
        durationMs: 1200,
        attempt: 1,
        startedAt: '2026-11-30T00:00:00Z',
        finishedAt: '2026-11-30T00:00:01Z',
      },
    ];

    function CanvasHarness() {
      const [wf, setWf] = useState<WorkflowDefinition>(() => makeV2Workflow());
      const [selId, setSelId] = useState('n_local_speed');
      return (
        <div style={{ width: 1000, height: 700, display: 'flex' }}>
          <WorkflowCanvas
            locale="zh-CN"
            subView="canvas"
            workflow={wf}
            blocks={STANDALONE_BLOCKS_12}
            hosts={[MOCK_HOST]}
            selectedNodeId={selId}
            selectedRun={sampleRun}
            validationIssues={[]}
            onChangeWorkflow={setWf}
            onSelectNode={setSelId}
            onRerunFromNode={onRerunFromNode}
            onOpenAgentRescue={onOpenAgentRescue}
            onTogglePalette={() => {}}
          />
        </div>
      );
    }

    const { container } = render(<CanvasHarness />);

    expect(screen.getByTestId('workflow-canvas-root')).toBeInTheDocument();
    expect(screen.getByTestId('workflow-canvas-toolbar')).toBeInTheDocument();
    expect(await screen.findByTestId('rf-batch-group-n_batch')).toBeInTheDocument();
    expect(screen.getByTestId('rf-node-n_local_speed')).toBeInTheDocument();

    // Concurrency key pill renders pure ASCII inside .mono
    expect(screen.getByTestId('rf-node-n_local_speed').textContent).toContain('local-nic');
    for (const monoEl of Array.from(container.querySelectorAll('.mono, code, pre, kbd'))) {
      expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
    }

    // BatchGroupNode strategy toggle updates data-batch-strategy and records Undo history
    const batchEl = screen.getByTestId('rf-batch-group-n_batch');
    expect(batchEl.getAttribute('data-batch-strategy')).toBe('canary');
    expect(screen.getByTestId('batch-progress-n_batch').textContent).toContain('1/3');

    fireEvent.click(screen.getByTestId('batch-strategy-n_batch-parallel'));
    await waitFor(() => {
      expect(screen.getByTestId('rf-batch-group-n_batch').getAttribute('data-batch-strategy')).toBe(
        'parallel',
      );
    });

    // Toolbar Undo reverts batch strategy to canary, Redo restores parallel
    fireEvent.click(screen.getByTestId('workflow-undo-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('rf-batch-group-n_batch').getAttribute('data-batch-strategy')).toBe(
        'canary',
      );
    });
    fireEvent.click(screen.getByTestId('workflow-redo-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('rf-batch-group-n_batch').getAttribute('data-batch-strategy')).toBe(
        'parallel',
      );
    });

    // Failed node quick actions: Rerun-from-Node & AI Rescue handoff
    fireEvent.click(screen.getByTestId('node-rerun-btn-n_local_speed'));
    expect(onRerunFromNode).toHaveBeenCalledWith(sampleRun, 'n_local_speed');

    fireEvent.click(screen.getByTestId('node-ask-agent-btn-n_local_speed'));
    expect(onOpenAgentRescue).toHaveBeenCalledWith(
      expect.objectContaining({
        workflowId: 'wf-rf-canvas-test',
        runId: sampleRun.id,
        nodeId: 'n_local_speed',
        nodeType: 'local.exec',
        error: 'local speedtest timeout',
        logsExcerpt: 'curl: (28) Operation timed out',
      }),
    );

    // ELK Auto-Layout button runs cleanly without throwing
    fireEvent.click(screen.getByTestId('workflow-auto-layout-btn'));
    await waitFor(() => {
      expect(
        (screen.getByTestId('workflow-auto-layout-btn') as HTMLButtonElement).disabled,
      ).toBe(false);
    });

    // Palette HTML5 drag-and-drop onto canvas creates new node cleanly
    const canvasRoot = screen.getByTestId('workflow-canvas-root');
    const beforeCount = useWorkflowStore.getState().nodes.length;
    const dataTransfer = {
      types: [BLOCK_DRAG_MIME],
      getData: (mime: string) => (mime === BLOCK_DRAG_MIME ? 'connector.http' : ''),
      dropEffect: 'copy',
    };
    const dragOverEv = new MouseEvent('dragover', {
      bubbles: true,
      cancelable: true,
      clientX: 480,
      clientY: 320,
    });
    Object.defineProperty(dragOverEv, 'dataTransfer', { value: dataTransfer });
    const dropEv = new MouseEvent('drop', {
      bubbles: true,
      cancelable: true,
      clientX: 480,
      clientY: 320,
    });
    Object.defineProperty(dropEv, 'dataTransfer', { value: dataTransfer });
    act(() => {
      canvasRoot.dispatchEvent(dragOverEv);
      canvasRoot.dispatchEvent(dropEv);
    });
    await waitFor(() => {
      expect(useWorkflowStore.getState().nodes.length).toBe(beforeCount + 1);
    });
  });

  it('never hijacks Delete / Ctrl+Z / Spacebar inside inputs, dialogs, or AgentDrawer (<aside>)', async () => {
    const onDeleteNode = vi.fn();
    render(
      <div>
        <input data-testid="external-input" defaultValue="hello" />
        <aside data-testid="agent-drawer">
          <div tabIndex={0} data-testid="aside-focusable">
            Drawer
          </div>
        </aside>
        <div style={{ width: 900, height: 600, display: 'flex' }}>
          <WorkflowCanvas
            locale="en-US"
            subView="canvas"
            workflow={makeV2Workflow()}
            blocks={STANDALONE_BLOCKS_12}
            hosts={[MOCK_HOST]}
            selectedNodeId="n_local_speed"
            selectedRun={null}
            validationIssues={[]}
            onChangeWorkflow={() => {}}
            onSelectNode={() => {}}
            onDeleteNode={onDeleteNode}
            onOpenAgentRescue={() => {}}
          />
        </div>
      </div>,
    );

    await screen.findByTestId('rf-node-n_local_speed');
    const beforeNodes = useWorkflowStore.getState().nodes.length;

    // Pressing Delete or Ctrl+Z inside an <input> or inside <aside data-testid="agent-drawer"> must be ignored
    for (const tid of ['external-input', 'aside-focusable']) {
      const el = screen.getByTestId(tid);
      el.focus();
      const delEv = dispatchKey(el, { key: 'Delete', code: 'Delete' });
      expect(delEv.defaultPrevented).toBe(false);
      const undoEv = dispatchKey(el, { key: 'z', code: 'KeyZ', ctrlKey: true });
      expect(undoEv.defaultPrevented).toBe(false);
      const spaceEv = dispatchKey(el, { key: ' ', code: 'Space' });
      expect(spaceEv.defaultPrevented).toBe(false);
    }
    expect(useWorkflowStore.getState().nodes.length).toBe(beforeNodes);
    expect(onDeleteNode).not.toHaveBeenCalled();

    // Blur input -> Delete on canvas removes selected node cleanly
    (document.activeElement as HTMLElement | null)?.blur?.();
    dispatchKey(window, { key: 'Delete', code: 'Delete' });
    await waitFor(() => {
      expect(useWorkflowStore.getState().nodes.length).toBe(beforeNodes - 1);
    });
  });

  it('interpolates output.artifact count placeholder cleanly in zh-CN and en-US with zero raw {{count}} leakage (#313)', async () => {
    const artifactWorkflow: WorkflowDefinition = {
      id: 'wf-artifact-count-i18n',
      version: 2,
      name: 'Artifact Count Flow',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        {
          id: 'n_out_3',
          type: 'output.artifact',
          label: 'Deliverables',
          target: 'memory',
          position: { x: 120, y: 120 },
          config: {
            artifacts: [
              { kind: 'url_copy', title: 'URL', valueTemplate: 'vless://demo' },
              { kind: 'qr', title: 'QR', valueTemplate: 'vless://demo' },
              { kind: 'metrics_table', title: 'Metrics', columns: ['host'] },
            ],
          },
        },
      ],
      edges: [],
    };

    for (const loc of ['en-US', 'zh-CN'] as const) {
      useWorkflowStore.getState().loadDefinition(artifactWorkflow);
      const { container, unmount } = render(
        <div style={{ width: 900, height: 600, display: 'flex' }}>
          <WorkflowCanvas
            locale={loc}
            subView="canvas"
            workflow={artifactWorkflow}
            blocks={STANDALONE_BLOCKS_12}
            hosts={[MOCK_HOST]}
            selectedNodeId="n_out_3"
            selectedRun={null}
            validationIssues={[]}
            onSelectNode={() => {}}
            onOpenAgentRescue={() => {}}
          />
        </div>,
      );

      const nodeCard = await screen.findByTestId('rf-node-n_out_3');
      const text = nodeCard.textContent ?? '';
      expect(text).toContain('3');
      expect(text).not.toContain('{{count}}');
      expect(text).not.toContain('{{');
      for (const monoEl of Array.from(container.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmount();
    }
  });
});
