import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { SettingsApi, WorkflowApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';
import {
  STANDALONE_BLOCKS_27,
  STANDALONE_TEMPLATES_5,
  createStandaloneSampleRun,
} from '@/lib/workflow-standalone';
import type { BlockMeta, WorkflowDefinition } from '@/lib/workflow-types';
import { BlockPaletteDrawer } from '../BlockPaletteDrawer';
import { NodeInspector } from '../NodeInspector';
import { WorkflowCanvas } from '../WorkflowCanvas';
import { WorkflowHub } from '../WorkflowHub';
import { localizeWorkflowDescription } from '../workflowLocalization';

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

function dispatchKey(target: EventTarget, type: 'keydown' | 'keyup', init: KeyboardEventInit) {
  const ev = new KeyboardEvent(type, { bubbles: true, cancelable: true, ...init });
  act(() => {
    target.dispatchEvent(ev);
  });
  return ev;
}

function makeWorkflow(): WorkflowDefinition {
  return {
    id: 'wf-hardening-test',
    name: 'Hardening Flow',
    isOfficial: false,
    cronEnabled: false,
    defaultMode: 'canary',
    defaultFailPolicy: 'stop_on_error',
    nodes: [
      {
        id: 'n_trigger',
        blockType: 'trigger.manual',
        title: 'Trigger Start',
        posX: 80,
        posY: 100,
        ruleSummary: 'Entry trigger',
        params: {},
      },
      {
        id: 'n_inspect',
        blockType: 'inspect.hostfacts',
        title: 'Inspect HostFacts',
        posX: 400,
        posY: 100,
        ruleSummary: 'Collect facts',
        params: {},
      },
      {
        id: 'n_filter',
        blockType: 'target.host_filter',
        title: 'Host Filter',
        posX: 720,
        posY: 100,
        ruleSummary: 'Filter hosts',
        params: { role: '', networkMode: 'public_ip' },
      },
    ],
    edges: [
      { id: 'e_1', fromNodeId: 'n_trigger', fromPort: 'pass', toNodeId: 'n_inspect' },
      { id: 'e_2', fromNodeId: 'n_inspect', fromPort: 'pass', toNodeId: 'n_filter' },
    ],
  };
}

const BLOCK_WITH_SCHEMA_SELECTS: BlockMeta = {
  ...STANDALONE_BLOCKS_27.find((b) => b.type === 'target.host_filter')!,
  fields: [
    {
      key: 'role',
      labelZh: '角色过滤',
      labelEn: 'Role Filter',
      kind: 'select',
      options: ['', 'direct', 'relay', 'landing', 'general', 'fixed_host'],
    },
    {
      key: 'networkMode',
      labelZh: '网络模式',
      labelEn: 'Network Mode',
      kind: 'select',
      options: ['', 'public_ip', 'nat', 'ipv6_only'],
    },
    {
      key: 'maxRttMs',
      labelZh: '最大延迟 (ms)',
      labelEn: 'Max RTT (ms)',
      kind: 'number',
    },
  ],
  defaultParams: { role: '', networkMode: 'public_ip', maxRttMs: 120 },
};

describe('Workflow Hardening Regression Suite (P0 / P1 / P2)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('P0: allows free typing in NodeInspector JSON params textarea, shows inline validation error on invalid JSON, and commits valid JSON cleanly', () => {
    const onUpdateNode = vi.fn();
    function InspectorHarness() {
      const [wf, setWf] = useState<WorkflowDefinition>(makeWorkflow);
      const [selId, setSelId] = useState('n_inspect');
      const selectedNode = wf.nodes.find((n) => n.id === selId) ?? null;
      const blockMeta =
        STANDALONE_BLOCKS_27.find((b) => b.type === selectedNode?.blockType) ?? null;
      return (
        <div>
          <button type="button" data-testid="switch-to-trigger" onClick={() => setSelId('n_trigger')}>
            Switch
          </button>
          <NodeInspector
            locale="en-US"
            mode="authoring"
            workflow={wf}
            blocks={STANDALONE_BLOCKS_27}
            selectedNode={selectedNode}
            blockMeta={blockMeta}
            selectedRun={null}
            validationIssues={[]}
            onUpdateNode={(next) => {
              onUpdateNode(next);
              setWf((prev) => ({
                ...prev,
                nodes: prev.nodes.map((n) => (n.id === next.id ? next : n)),
              }));
            }}
            onAddEdge={() => {}}
            onRemoveEdge={() => {}}
            onDeleteNode={() => {}}
            onOpenAgentRescue={() => {}}
          />
        </div>
      );
    }

    render(<InspectorHarness />);
    const textarea = screen.getByTestId('inspector-params-json') as HTMLTextAreaElement;
    expect(textarea.value).toBe('{}');

    // Type invalid partial JSON -> must NOT snap back to '{}' and must show inline error
    fireEvent.change(textarea, { target: { value: '{"timeout": ' } });
    expect(textarea.value).toBe('{"timeout": ');
    expect(textarea.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByTestId('inspector-params-json-error')).toBeInTheDocument();
    expect(onUpdateNode).not.toHaveBeenCalled();

    // Non-object JSON array is rejected cleanly
    fireEvent.change(textarea, { target: { value: '[1, 2, 3]' } });
    expect(textarea.value).toBe('[1, 2, 3]');
    expect(screen.getByTestId('inspector-params-json-error')).toBeInTheDocument();
    expect(onUpdateNode).not.toHaveBeenCalled();

    // Complete valid JSON object -> clears error & commits parsed object
    fireEvent.change(textarea, { target: { value: '{"timeout": 42, "tag": "jp"}' } });
    expect(textarea.value).toBe('{"timeout": 42, "tag": "jp"}');
    expect(screen.queryByTestId('inspector-params-json-error')).not.toBeInTheDocument();
    expect(onUpdateNode).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'n_inspect',
        params: { timeout: 42, tag: 'jp' },
      }),
    );

    // Blur formats valid JSON cleanly
    fireEvent.blur(textarea);
    expect(textarea.value).toBe(JSON.stringify({ timeout: 42, tag: 'jp' }, null, 2));

    // Introduce invalid JSON, then switch node -> error and draft reset cleanly for new node
    fireEvent.change(textarea, { target: { value: '{broken' } });
    expect(screen.getByTestId('inspector-params-json-error')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('switch-to-trigger'));
    expect((screen.getByTestId('inspector-params-json') as HTMLTextAreaElement).value).toBe('{}');
    expect(screen.queryByTestId('inspector-params-json-error')).not.toBeInTheDocument();
  });

  it('P0: allows clearing numeric param and policy inputs without snapping back to 0 while typing', () => {
    function NumericHarness() {
      const [wf, setWf] = useState<WorkflowDefinition>(() => {
        const base = makeWorkflow();
        base.nodes[2].params = { role: '', networkMode: 'public_ip', maxRttMs: 120 };
        base.nodes[2].policy = { timeoutSec: 30, retries: 2 };
        return base;
      });
      const selectedNode = wf.nodes[2];
      return (
        <NodeInspector
          locale="en-US"
          mode="authoring"
          workflow={wf}
          blocks={[...STANDALONE_BLOCKS_27.filter((b) => b.type !== 'target.host_filter'), BLOCK_WITH_SCHEMA_SELECTS]}
          selectedNode={selectedNode}
          blockMeta={BLOCK_WITH_SCHEMA_SELECTS}
          selectedRun={null}
          validationIssues={[]}
          onUpdateNode={(next) => {
            setWf((prev) => ({
              ...prev,
              nodes: prev.nodes.map((n) => (n.id === next.id ? next : n)),
            }));
          }}
          onAddEdge={() => {}}
          onRemoveEdge={() => {}}
          onDeleteNode={() => {}}
          onOpenAgentRescue={() => {}}
        />
      );
    }

    render(<NumericHarness />);
    const rttInput = screen.getByTestId('inspector-param-maxRttMs') as HTMLInputElement;
    expect(rttInput.value).toBe('120');

    // Clear input completely while focused -> stays empty instead of snapping to "0"
    fireEvent.focus(rttInput);
    fireEvent.change(rttInput, { target: { value: '' } });
    expect(rttInput.value).toBe('');

    // Type new number cleanly
    fireEvent.change(rttInput, { target: { value: '85' } });
    expect(rttInput.value).toBe('85');
    fireEvent.blur(rttInput);
    expect(rttInput.value).toBe('85');

    // Policy tab: clearing timeoutSec stays empty while editing, restores fallback 30 on empty blur
    fireEvent.click(screen.getByRole('tab', { name: /Policy/i }));
    const timeoutInput = screen.getByTestId('policy-timeout-input') as HTMLInputElement;
    fireEvent.focus(timeoutInput);
    fireEvent.change(timeoutInput, { target: { value: '' } });
    expect(timeoutInput.value).toBe('');
    fireEvent.blur(timeoutInput);
    expect(timeoutInput.value).toBe('30');
  });

  it('P1: localizes all NodeInspector <SelectValue> labels and excludes selectedNode from edgeTarget to prevent self-loops', async () => {
    const wf = makeWorkflow();
    render(
      <NodeInspector
        locale="zh-CN"
        mode="authoring"
        workflow={wf}
        blocks={[...STANDALONE_BLOCKS_27.filter((b) => b.type !== 'target.host_filter'), BLOCK_WITH_SCHEMA_SELECTS]}
        selectedNode={wf.nodes[2]}
        blockMeta={BLOCK_WITH_SCHEMA_SELECTS}
        selectedRun={null}
        validationIssues={[]}
        onUpdateNode={() => {}}
        onAddEdge={() => {}}
        onRemoveEdge={() => {}}
        onDeleteNode={() => {}}
        onOpenAgentRescue={() => {}}
      />,
    );

    // Block param selects show exact localized labels (not raw 'public_ip' or '(any)')
    const roleTrigger = screen.getByTestId('inspector-param-role');
    expect(roleTrigger.textContent).toContain('不限');
    expect(roleTrigger.textContent).not.toContain('(any)');

    const netTrigger = screen.getByTestId('inspector-param-networkMode');
    expect(netTrigger.textContent).toContain('公网 IP');
    expect(netTrigger.textContent).not.toContain('public_ip');

    // Edge port select shows localized label, not raw 'pass'
    const portTrigger = screen.getByTestId('inspector-edge-port-select');
    expect(portTrigger.textContent).toContain('通过');
    expect(portTrigger.textContent).not.toBe('pass');

    // Edge target select displays node title (not raw id) and excludes selectedNode ('n_filter' / 'Host Filter')
    const targetTrigger = screen.getByTestId('inspector-edge-target-select');
    expect(targetTrigger.textContent).toContain('Trigger Start');
    expect(targetTrigger.textContent).not.toContain('n_trigger');
    expect(targetTrigger.textContent).not.toContain('Host Filter');

    fireEvent.click(targetTrigger);
    const options = await screen.findAllByRole('option');
    const optionTexts = options.map((o) => o.textContent ?? '');
    expect(optionTexts).toContain('Trigger Start');
    expect(optionTexts).toContain('Inspect HostFacts');
    expect(optionTexts).not.toContain('Host Filter');
    expect(optionTexts).not.toContain('n_filter');
  });

  it('P1: never hijacks Spacebar on <button>, <Switch>, [role="combobox"], or inside <aside> / AgentDrawer, and suppresses click after Space+Drag pan', async () => {
    const onSelectNode = vi.fn();
    const wf = makeWorkflow();
    render(
      <div>
        <button type="button" data-testid="external-btn">
          Toolbar Action
        </button>
        <div role="switch" aria-checked="false" tabIndex={0} data-testid="external-switch">
          Toggle
        </div>
        <div role="combobox" aria-expanded="false" tabIndex={0} data-testid="external-combo">
          Combo
        </div>
        <aside data-testid="agent-drawer">
          <div tabIndex={0} data-testid="aside-focusable">
            Drawer body
          </div>
        </aside>
        <WorkflowCanvas
          locale="en-US"
          subView="canvas"
          workflow={wf}
          blocks={STANDALONE_BLOCKS_27}
          hosts={[]}
          selectedHostIds={[]}
          selectedNodeId="n_trigger"
          selectedRun={null}
          validationIssues={[]}
          onSelectNode={onSelectNode}
          onToggleTargetHost={() => {}}
          onDropBlock={() => {}}
          onRetryRunHost={() => {}}
          onOpenAgentRescue={() => {}}
        />
      </div>,
    );

    const viewport = screen.getByTestId('wf-canvas-viewport');

    // 1. Space on <button>, [role="switch"], [role="combobox"], and inside <aside> must NEVER hijack
    for (const id of ['external-btn', 'external-switch', 'external-combo', 'aside-focusable']) {
      const el = screen.getByTestId(id);
      el.focus();
      const ev = dispatchKey(el, 'keydown', { key: ' ', code: 'Space' });
      expect(ev.defaultPrevented).toBe(false);
      expect(viewport.getAttribute('data-space-pan')).toBe('false');
    }

    // 2. Empty hosts state is shown when hosts=[]
    expect(screen.getByTestId('wf-no-hosts-empty')).toBeInTheDocument();

    // 3. Space+Drag over a node suppresses the browser click even AFTER microtasks flush
    (document.activeElement as HTMLElement | null)?.blur?.();
    const spaceDown = dispatchKey(window, 'keydown', { key: ' ', code: 'Space' });
    expect(spaceDown.defaultPrevented).toBe(true);
    expect(viewport.getAttribute('data-space-pan')).toBe('true');

    const nodeCard = screen.getByTestId('wf-node-n_inspect');
    const nodeBtn = within(nodeCard).getByRole('button');
    dispatchPointer(nodeCard, 'pointerdown', { clientX: 200, clientY: 140, button: 0 });
    dispatchPointer(window, 'pointermove', { clientX: 280, clientY: 190, button: 0 });
    dispatchPointer(window, 'pointerup', { clientX: 280, clientY: 190, button: 0 });
    dispatchKey(window, 'keyup', { key: ' ', code: 'Space' });

    // Flush microtasks (the old queueMicrotask bug cleared suppressNextClickRef here!)
    await Promise.resolve();
    fireEvent.click(nodeBtn);
    expect(onSelectNode).not.toHaveBeenCalled();

    // After macrotask completes, a genuine click selects the node cleanly
    await new Promise((r) => setTimeout(r, 15));
    fireEvent.click(nodeBtn);
    expect(onSelectNode).toHaveBeenCalledWith('n_inspect');
  });

  it('P1: deduplicates edges, skips auto-wiring trigger.* blocks, and supports clicking & deleting edges on Canvas (button + Delete key)', async () => {
    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-01-new-vps-audit'));
    const canvas = await screen.findByTestId('workflow-canvas');

    // Count initial edges on cloned tpl-01 (3 edges: e1, e2, e3)
    const countEdges = () =>
      canvas.querySelectorAll('[data-testid^="wf-edge-hit-"]').length;
    const initialEdgeCount = countEdges();
    expect(initialEdgeCount).toBe(3);

    // 1. Adding a trigger.* block from palette must NOT auto-wire lastNode.pass -> newTrigger
    fireEvent.click(screen.getByTestId('palette-add-trigger.cron'));
    await waitFor(() => {
      expect(screen.getByTestId('wf-node-trigger_cron_5')).toBeInTheDocument();
    });
    expect(countEdges()).toBe(initialEdgeCount);

    // 2. Wiring an already-existing edge (trigger_01 --pass--> inspect_02) must deduplicate (count unchanged)
    const outPort = screen.getByTestId('wf-port-out-trigger_01-pass');
    const inspectNode = screen.getByTestId('wf-node-inspect_02');
    dispatchPointer(outPort, 'pointerdown', { clientX: 250, clientY: 164, button: 0 });
    dispatchPointer(inspectNode, 'pointerup', { clientX: 280, clientY: 164, button: 0 });
    expect(countEdges()).toBe(initialEdgeCount);

    // 3. Clicking an edge selects it and reveals delete button -> clicking delete button removes it
    fireEvent.click(screen.getByTestId('wf-edge-hit-e1'));
    expect(screen.getByTestId('wf-edge-e1').getAttribute('data-selected')).toBe('true');
    const edgeDeleteBtn = await screen.findByTestId('wf-edge-delete-e1');
    fireEvent.click(edgeDeleteBtn);
    await waitFor(() => {
      expect(screen.queryByTestId('wf-edge-e1')).not.toBeInTheDocument();
    });
    expect(countEdges()).toBe(initialEdgeCount - 1);

    // 4. Clicking another edge and pressing Delete while focused inside Inspector input MUST NOT delete the edge
    fireEvent.click(screen.getByTestId('wf-edge-hit-e2'));
    expect(screen.getByTestId('wf-edge-e2').getAttribute('data-selected')).toBe('true');
    const titleInput = screen.getByTestId('inspector-node-title-input');
    titleInput.focus();
    dispatchKey(titleInput, 'keydown', { key: 'Delete', code: 'Delete' });
    expect(screen.getByTestId('wf-edge-e2')).toBeInTheDocument();

    // Blur input and press Delete on canvas -> removes selected edge e2 cleanly
    titleInput.blur();
    dispatchKey(window, 'keydown', { key: 'Delete', code: 'Delete' });
    await waitFor(() => {
      expect(screen.queryByTestId('wf-edge-e2')).not.toBeInTheDocument();
    });
    expect(countEdges()).toBe(initialEdgeCount - 2);
  });

  it('P1/P2: shows dirty badge on edit, disables Save during in-flight save, and shows saved badge on completion', async () => {
    let resolveSave!: (wf: WorkflowDefinition) => void;
    const saveSpy = vi.spyOn(WorkflowApi, 'saveWorkflow').mockImplementation(
      (wf) =>
        new Promise<WorkflowDefinition>((resolve) => {
          resolveSave = () => resolve(wf);
        }),
    );

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-01-new-vps-audit'));
    await screen.findByTestId('workflow-canvas');

    // Freshly cloned workflow is clean (no dirty badge)
    expect(screen.queryByTestId('wf-dirty-badge')).not.toBeInTheDocument();

    // Edit node title -> dirty badge appears
    const titleInput = screen.getByTestId('inspector-node-title-input');
    fireEvent.change(titleInput, { target: { value: 'Edited Title' } });
    expect(screen.getByTestId('wf-dirty-badge')).toBeInTheDocument();

    // Click Save twice rapidly -> second click is guarded while in-flight
    const saveBtn = screen.getByTestId('wf-save-btn') as HTMLButtonElement;
    fireEvent.click(saveBtn);
    expect(saveBtn.disabled).toBe(true);
    fireEvent.click(saveBtn);
    expect(saveSpy).toHaveBeenCalledTimes(1);

    // Resolve save -> dirty badge clears and saved confirmation badge appears
    await act(async () => {
      resolveSave(makeWorkflow());
    });
    await waitFor(() => {
      expect(screen.queryByTestId('wf-dirty-badge')).not.toBeInTheDocument();
      expect(screen.getByTestId('wf-saved-badge')).toBeInTheDocument();
    });
  });

  it('P1/P2: localizes built-in cloned template node titles & summaries in en-US with zero CJK and zero patch_blocked_lxc leak', async () => {
    const enSettings = defaultSettings();
    enSettings.ui.locale = 'en-US';
    vi.spyOn(SettingsApi, 'get').mockResolvedValue(enSettings);

    // Simulate Go backend returning raw Chinese template nodes + patch_blocked_lxc in tpl-04 description
    const goStyleTemplates = STANDALONE_TEMPLATES_5.map((tpl) =>
      tpl.id === 'tpl-04-linux-harden'
        ? {
            ...tpl,
            descEn:
              'OS update + BBR (LXC safe patch_blocked_lxc) + Firewall + Probe deploy + Aggregator',
          }
        : tpl,
    );
    vi.spyOn(WorkflowApi, 'listTemplates').mockResolvedValue(goStyleTemplates);

    render(<App initialRoute="workflows" />);
    const tpl04Card = await screen.findByTestId('wf-template-tpl-04-linux-harden');
    expect(tpl04Card.textContent).not.toContain('patch_blocked_lxc');
    expect(tpl04Card.textContent).toContain('LXC safe skip');

    // Clone tpl-02-direct-proxy in en-US mode -> zero Chinese leaked in Canvas nodes or Inspector!
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-02-direct-proxy'));
    const canvas = await screen.findByTestId('workflow-canvas');
    const inspector = await screen.findByTestId('workflow-authoring-inspector');

    const nodeCards = canvas.querySelectorAll('[data-testid^="wf-node-"]');
    expect(nodeCards.length).toBeGreaterThanOrEqual(5);
    for (const card of Array.from(nodeCards)) {
      expect(hasCjk(card.textContent ?? '')).toBe(false);
      expect(card.textContent ?? '').not.toContain('patch_blocked_lxc');
    }

    // Inspector header & inputs are also in English with zero CJK
    expect(hasCjk(inspector.textContent ?? '')).toBe(false);
    const titleInput = screen.getByTestId('inspector-node-title-input') as HTMLInputElement;
    expect(hasCjk(titleInput.value)).toBe(false);
  });

  it('P0/P1/P2: WorkflowHub controlled Cron input syncs externally + saves on Enter/Blur, ConfirmDialog warns on active Cron, Palette shows empty state, and Replay failed/aborted badge uses danger tone', async () => {
    const onToggleCron = vi.fn();
    const onDeleteWorkflow = vi.fn();

    const cronWf: WorkflowDefinition = {
      ...makeWorkflow(),
      id: 'wf-cron-ctrl',
      name: 'Hourly Patrol',
      cronExpr: '0 * * * *',
      cronEnabled: true,
    };

    const { rerender } = render(
      <WorkflowHub
        locale="en-US"
        workflows={[cronWf]}
        templates={STANDALONE_TEMPLATES_5}
        runs={[]}
        onCloneTemplate={() => {}}
        onEditWorkflow={() => {}}
        onViewReplay={() => {}}
        onToggleCron={onToggleCron}
        onTriggerCronNow={() => {}}
        onDeleteWorkflow={onDeleteWorkflow}
      />,
    );

    const cronInput = screen.getByTestId('wf-cron-input-wf-cron-ctrl') as HTMLInputElement;
    expect(cronInput.value).toBe('0 * * * *');

    // Save on Enter
    fireEvent.change(cronInput, { target: { value: '*/15 * * * *' } });
    fireEvent.keyDown(cronInput, { key: 'Enter' });
    expect(onToggleCron).toHaveBeenCalledWith(cronWf, true, '*/15 * * * *');

    // Syncs cleanly when external workflow:event updates wf.cronExpr
    rerender(
      <WorkflowHub
        locale="en-US"
        workflows={[{ ...cronWf, cronExpr: '30 2 * * *' }]}
        templates={STANDALONE_TEMPLATES_5}
        runs={[]}
        onCloneTemplate={() => {}}
        onEditWorkflow={() => {}}
        onViewReplay={() => {}}
        onToggleCron={onToggleCron}
        onTriggerCronNow={() => {}}
        onDeleteWorkflow={onDeleteWorkflow}
      />,
    );
    expect((screen.getByTestId('wf-cron-input-wf-cron-ctrl') as HTMLInputElement).value).toBe(
      '30 2 * * *',
    );

    // Delete active Cron workflow shows Cron warning inside ConfirmDialog
    fireEvent.click(screen.getByTestId('wf-delete-btn-wf-cron-ctrl'));
    expect(await screen.findByTestId('wf-delete-confirm-dialog')).toBeInTheDocument();
    expect(screen.getByTestId('wf-delete-cron-warning')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('wf-delete-confirm-dialog-confirm'));
    await waitFor(() => {
      expect(onDeleteWorkflow).toHaveBeenCalledTimes(1);
    });

    // BlockPaletteDrawer 0-hits empty state + clear search
    render(
      <BlockPaletteDrawer
        locale="en-US"
        blocks={STANDALONE_BLOCKS_27}
        onAddBlock={() => {}}
      />,
    );
    const search = screen.getByTestId('workflow-palette-search');
    fireEvent.change(search, { target: { value: 'nonexistent-xyz-block' } });
    expect(screen.getByTestId('palette-empty-state')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('palette-clear-search-btn'));
    expect(screen.queryByTestId('palette-empty-state')).not.toBeInTheDocument();

    // Replay Header failed & aborted run badges use danger variant
    const failedRun = { ...createStandaloneSampleRun(), status: 'failed' };
    const { rerender: rerenderCanvas } = render(
      <WorkflowCanvas
        locale="en-US"
        subView="replay"
        workflow={makeWorkflow()}
        blocks={STANDALONE_BLOCKS_27}
        hosts={[]}
        selectedHostIds={[]}
        selectedNodeId="n_trigger"
        selectedRun={failedRun}
        validationIssues={[]}
        onSelectNode={() => {}}
        onToggleTargetHost={() => {}}
        onDropBlock={() => {}}
        onRetryRunHost={() => {}}
        onOpenAgentRescue={() => {}}
      />,
    );
    expect(screen.getByTestId('replay-run-status-badge').getAttribute('data-variant')).toBe(
      'danger',
    );

    rerenderCanvas(
      <WorkflowCanvas
        locale="en-US"
        subView="replay"
        workflow={makeWorkflow()}
        blocks={STANDALONE_BLOCKS_27}
        hosts={[]}
        selectedHostIds={[]}
        selectedNodeId="n_trigger"
        selectedRun={{ ...failedRun, status: 'aborted' }}
        validationIssues={[]}
        onSelectNode={() => {}}
        onToggleTargetHost={() => {}}
        onDropBlock={() => {}}
        onRetryRunHost={() => {}}
        onOpenAgentRescue={() => {}}
      />,
    );
    expect(screen.getByTestId('replay-run-status-badge').getAttribute('data-variant')).toBe(
      'danger',
    );
  });

  it('supports partial (warning), aborted/failed (danger), and passed/succeeded (success) run statuses across WorkflowHub & Replay Header with zero CJK in .mono', () => {
    const baseRun = createStandaloneSampleRun();
    const statuses: Array<{
      status: string;
      variant: string;
      enLabel: string;
      zhLabel: string;
    }> = [
      { status: 'partial', variant: 'warning', enLabel: 'Partial', zhLabel: '部分通过' },
      { status: 'aborted', variant: 'danger', enLabel: 'Aborted', zhLabel: '已中止' },
      { status: 'failed', variant: 'danger', enLabel: 'Failed', zhLabel: '已失败' },
      { status: 'passed', variant: 'success', enLabel: 'Passed', zhLabel: '已通过' },
      { status: 'succeeded', variant: 'success', enLabel: 'Passed', zhLabel: '已通过' },
    ];

    const wf = { ...makeWorkflow(), id: 'wf-status-check' };

    for (const { status, variant, enLabel, zhLabel } of statuses) {
      const run = { ...baseRun, id: `run-${status}`, workflowId: wf.id, status };

      // WorkflowHub in en-US and zh-CN
      const { container: hubContainer, rerender: rerenderHub, unmount: unmountHub } = render(
        <WorkflowHub
          locale="en-US"
          workflows={[wf]}
          templates={STANDALONE_TEMPLATES_5}
          runs={[run]}
          onCloneTemplate={() => {}}
          onEditWorkflow={() => {}}
          onViewReplay={() => {}}
          onToggleCron={() => {}}
          onTriggerCronNow={() => {}}
          onDeleteWorkflow={() => {}}
        />,
      );
      const hubBadgeEn = screen.getByTestId(`wf-run-status-${wf.id}`);
      expect(hubBadgeEn.getAttribute('data-variant')).toBe(variant);
      expect(hubBadgeEn.textContent).toBe(enLabel);

      rerenderHub(
        <WorkflowHub
          locale="zh-CN"
          workflows={[wf]}
          templates={STANDALONE_TEMPLATES_5}
          runs={[run]}
          onCloneTemplate={() => {}}
          onEditWorkflow={() => {}}
          onViewReplay={() => {}}
          onToggleCron={() => {}}
          onTriggerCronNow={() => {}}
          onDeleteWorkflow={() => {}}
        />,
      );
      const hubBadgeZh = screen.getByTestId(`wf-run-status-${wf.id}`);
      expect(hubBadgeZh.getAttribute('data-variant')).toBe(variant);
      expect(hubBadgeZh.textContent).toBe(zhLabel);
      for (const monoEl of Array.from(hubContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountHub();

      // WorkflowCanvas Replay Header in en-US and zh-CN
      const { container: canvasContainer, rerender: rerenderCanvas, unmount: unmountCanvas } =
        render(
          <WorkflowCanvas
            locale="en-US"
            subView="replay"
            workflow={wf}
            blocks={STANDALONE_BLOCKS_27}
            hosts={[]}
            selectedHostIds={[]}
            selectedNodeId="n_trigger"
            selectedRun={run}
            validationIssues={[]}
            onSelectNode={() => {}}
            onToggleTargetHost={() => {}}
            onDropBlock={() => {}}
            onRetryRunHost={() => {}}
            onOpenAgentRescue={() => {}}
          />,
        );
      const replayBadgeEn = screen.getByTestId('replay-run-status-badge');
      expect(replayBadgeEn.getAttribute('data-variant')).toBe(variant);
      expect(replayBadgeEn.textContent).toContain(enLabel);

      rerenderCanvas(
        <WorkflowCanvas
          locale="zh-CN"
          subView="replay"
          workflow={wf}
          blocks={STANDALONE_BLOCKS_27}
          hosts={[]}
          selectedHostIds={[]}
          selectedNodeId="n_trigger"
          selectedRun={run}
          validationIssues={[]}
          onSelectNode={() => {}}
          onToggleTargetHost={() => {}}
          onDropBlock={() => {}}
          onRetryRunHost={() => {}}
          onOpenAgentRescue={() => {}}
        />,
      );
      const replayBadgeZh = screen.getByTestId('replay-run-status-badge');
      expect(replayBadgeZh.getAttribute('data-variant')).toBe(variant);
      expect(replayBadgeZh.textContent).toContain(zhLabel);
      for (const monoEl of Array.from(canvasContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountCanvas();
    }
  });

  it('Wave 9: enforces natural jargon-free copy across all 5 built-in templates, BlockPaletteDrawer, and legacy persisted workflow definitions in zh-CN & en-US', () => {
    const bannedJargonRe = /\bVPS\b|\bHostFacts\b|\bHITL\b|金丝雀|积木|验货|落盘|物理网卡真连|22\+5|patch_blocked_lxc/;

    for (const loc of ['zh-CN', 'en-US'] as const) {
      // 1. BlockPaletteDrawer renders clean Step Library + step count badge (no 22+5 / 积木 jargon)
      const { container: palContainer, unmount: unmountPal } = render(
        <BlockPaletteDrawer locale={loc} blocks={STANDALONE_BLOCKS_27} onAddBlock={() => {}} />,
      );
      const stepsCountBadge = screen.getByTestId('palette-steps-count');
      expect(stepsCountBadge.textContent).toContain('27');
      expect(palContainer.textContent ?? '').not.toMatch(/22\+5|积木|变体|PRD/);
      for (const monoEl of Array.from(palContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountPal();

      // 2. WorkflowHub renders all 5 templates cleanly (even when fed legacy pre-Wave-9 Go strings)
      const legacyTemplates = STANDALONE_TEMPLATES_5.map((tpl) =>
        tpl.id === 'tpl-01-new-vps-audit'
          ? {
              ...tpl,
              nameZh: '01 · 新机无痕验货与硬熔断审计',
              nameEn: '01 · New VPS Zero-Write Audit & Circuit Breaker',
              descZh: 'HostFacts + 延迟丢包 + 欺诈分与解锁 + 回程 + 限额测速 → 红线不达标硬熔断拦截',
              descEn: 'HostFacts + RTT/Loss + Fraud/Unlock + Return Route + Capped Speedtest -> Hard Circuit-Breaker Gate',
              badgeZh: '只读验货',
              badgeEn: 'Zero-Write',
            }
          : tpl,
      );
      const { container: hubContainer, unmount: unmountHub } = render(
        <WorkflowHub
          locale={loc}
          workflows={[]}
          templates={legacyTemplates}
          runs={[]}
          onCloneTemplate={() => {}}
          onEditWorkflow={() => {}}
          onViewReplay={() => {}}
          onToggleCron={() => {}}
          onTriggerCronNow={() => {}}
          onDeleteWorkflow={() => {}}
        />,
      );
      expect(hubContainer.textContent ?? '').not.toMatch(bannedJargonRe);
      for (const monoEl of Array.from(hubContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountHub();

      // 3. WorkflowCanvas renders a legacy persisted tpl-02 clone with polished Wave 9 titles/summaries
      const legacyClonedTpl02: WorkflowDefinition = {
        id: 'wf-legacy-tpl02',
        name: '02 · 翻墙直连主机开荒上线',
        description: 'Direct proxy provisioning with circuit breaker and Agent HITL rescue',
        isOfficial: false,
        templateId: 'tpl-02-direct-proxy',
        cronEnabled: false,
        defaultMode: 'canary',
        defaultFailPolicy: 'stop_on_error',
        nodes: [
          { id: 'trigger_01', blockType: 'trigger.manual', title: '选机触发', posX: 40, posY: 120, ruleSummary: '目标直连主机' },
          { id: 'inspect_facts', blockType: 'inspect.hostfacts', title: 'HostFacts 画像', posX: 280, posY: 120, ruleSummary: '只读主机画像' },
          { id: 'gate_risk_04', blockType: 'gate.circuit_breaker', title: '硬熔断红线门控', posX: 520, posY: 120, ruleSummary: 'rtt <= 120ms · fraud <= 45' },
          { id: 'agent_fix_07', blockType: 'agent.rescue_hitl', title: 'Agent 异常修复审批', posX: 760, posY: 120, ruleSummary: '异常出口命中 -> HITL 断点续跑' },
          { id: 'verify_08', blockType: 'action.e2e_verify', title: '物理网卡真连验收', posX: 1000, posY: 120, ruleSummary: 'ss/pgrep 真连校验（失败回滚 .prev）' },
        ],
        edges: [],
      };
      const { container: canvasContainer, unmount: unmountCanvas } = render(
        <WorkflowCanvas
          locale={loc}
          subView="canvas"
          workflow={legacyClonedTpl02}
          blocks={STANDALONE_BLOCKS_27}
          hosts={[]}
          selectedHostIds={[]}
          selectedNodeId="inspect_facts"
          selectedRun={null}
          validationIssues={[]}
          onSelectNode={() => {}}
          onToggleTargetHost={() => {}}
          onDropBlock={() => {}}
          onRetryRunHost={() => {}}
          onOpenAgentRescue={() => {}}
        />,
      );
      expect(canvasContainer.textContent ?? '').not.toMatch(bannedJargonRe);
      if (loc === 'zh-CN') {
        expect(canvasContainer.textContent).toContain('系统与硬件信息');
        expect(canvasContainer.textContent).toContain('风险阈值拦截');
        expect(canvasContainer.textContent).toContain('人工介入修复');
        expect(canvasContainer.textContent).toContain('直连连通性验证');
      } else {
        expect(canvasContainer.textContent).toContain('System & Hardware');
        expect(canvasContainer.textContent).toContain('Risk Threshold Gate');
        expect(canvasContainer.textContent).toContain('Assisted Recovery');
        expect(canvasContainer.textContent).toContain('Direct Connectivity Check');
        expect(hasCjk(canvasContainer.textContent ?? '')).toBe(false);
      }
      for (const monoEl of Array.from(canvasContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountCanvas();
    }

    // Verify all 5 Go backend templates.go Wave 9 Definition.Description strings localize cleanly into zh-CN (no raw English leakage on clone)
    const goTemplateDescriptions = [
      'Read-only new host health check with automatic risk threshold gating prior to configuration.',
      'Direct node provisioning with risk threshold gate, Komari probe (--disable-web-ssh), sing-box deploy, assisted recovery approval, and direct connectivity check.',
      'Landing node workflow skipping direct latency/return-route gates and prioritizing fraud score <= 45 + ChatGPT/Netflix unlock.',
      'Cross-distro Linux init & hardening adapting Debian/Ubuntu/Alpine and KVM/LXC safely.',
      'Hourly scheduled log patrol with 0-Token rule prefilter and AI patrol summary.',
    ];
    for (const desc of goTemplateDescriptions) {
      const zhDesc = localizeWorkflowDescription({ description: desc }, 'zh-CN', STANDALONE_TEMPLATES_5);
      expect(hasCjk(zhDesc)).toBe(true);
      expect(zhDesc).not.toMatch(bannedJargonRe);
    }
  });
});
