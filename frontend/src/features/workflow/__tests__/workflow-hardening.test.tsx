import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { type HostRecord, SettingsApi, WorkflowApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_TEMPLATES_3,
  createStandaloneSampleRun,
} from '@/lib/workflow-standalone';
import type { BlockMeta, WorkflowDefinition } from '@/lib/workflow-types';
import { BlockPaletteDrawer } from '../BlockPaletteDrawer';
import { NodeInspector } from '../NodeInspector';
import { VariablePicker, insertVariableAtCursor } from '../VariablePicker';
import { WorkflowArtifactsPanel } from '../WorkflowArtifactsPanel';
import { WorkflowCanvas } from '../WorkflowCanvas';
import { WorkflowHub } from '../WorkflowHub';
import { WorkflowLaunchModal } from '../WorkflowLaunchModal';
import { useWorkflowStore } from '../useWorkflowStore';
import { localizeWorkflowDescription, localizeWorkflowText } from '../workflowLocalization';
import { installReactFlowJsdomMocks } from './reactflow-test-utils';

function makeWorkflow(): WorkflowDefinition {
  return {
    id: 'wf-hardening-test',
    version: 2,
    name: 'Hardening Flow',
    isOfficial: false,
    cronEnabled: false,
    defaultMode: 'canary',
    defaultFailPolicy: 'stop_on_error',
    inputsSchema: [
      { key: 'targetHostId', label: 'Target Host', type: 'host', required: true },
      { key: 'listenPort', label: 'Listen Port', type: 'number', defaultValue: 443 },
    ],
    nodes: [
      {
        id: 'n_trigger',
        type: 'trigger.form',
        label: 'Form Launch',
        target: 'memory',
        position: { x: 80, y: 100 },
        ruleSummary: 'Entry trigger',
        config: {
          inputsSchema: [
            { key: 'targetHostId', label: 'Target Host', type: 'host', required: true },
            { key: 'listenPort', label: 'Listen Port', type: 'number', defaultValue: 443 },
          ],
        },
      },
      {
        id: 'n_custom',
        type: 'custom.ext_probe',
        label: 'Custom Probe',
        target: 'memory',
        position: { x: 400, y: 100 },
        ruleSummary: 'Custom JSON block',
        config: {},
      },
      {
        id: 'n_schema',
        type: 'custom.schema_filter',
        label: 'Schema Filter',
        target: 'memory',
        position: { x: 720, y: 100 },
        ruleSummary: 'Filter hosts',
        config: { role: '', networkMode: 'public_ip', maxRttMs: 120 },
      },
    ],
    edges: [
      { id: 'e_1', source: 'n_trigger', sourceHandle: 'out', target: 'n_custom' },
      { id: 'e_2', source: 'n_custom', sourceHandle: 'out', target: 'n_schema' },
    ],
  };
}

const BLOCK_WITH_SCHEMA_SELECTS: BlockMeta = {
  type: 'custom.schema_filter',
  code: 'FLT',
  category: 'logic',
  target: 'memory',
  riskBadge: 'read-only',
  titleZh: '主机筛选',
  titleEn: 'Host Filter',
  summaryZh: '按条件筛选主机',
  summaryEn: 'Filter hosts by rule',
  ports: ['pass', 'default'],
  zeroWrite: true,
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
  defaultConfig: { role: '', networkMode: 'public_ip', maxRttMs: 120 },
};

describe('Wave 16 Workflow Hardening Regression Suite (P0 / P1 / P2)', () => {
  let restoreMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreMocks = installReactFlowJsdomMocks();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreMocks?.();
    restoreMocks = null;
  });

  it('P0: allows free typing in NodeInspector fallback JSON params textarea, shows inline validation error on invalid JSON, and commits valid JSON cleanly', () => {
    const onUpdateNode = vi.fn();
    function InspectorHarness() {
      const [wf, setWf] = useState<WorkflowDefinition>(makeWorkflow);
      const [selId, setSelId] = useState('n_custom');
      const selectedNode = wf.nodes.find((n) => n.id === selId) ?? null;
      return (
        <div>
          <button type="button" data-testid="switch-to-second" onClick={() => setSelId('n_trigger')}>
            Switch
          </button>
          <NodeInspector
            locale="en-US"
            mode="authoring"
            workflow={wf}
            blocks={STANDALONE_BLOCKS_12}
            selectedNode={selectedNode}
            blockMeta={null}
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
        id: 'n_custom',
        config: { timeout: 42, tag: 'jp' },
      }),
    );

    // Blur formats valid JSON cleanly
    fireEvent.blur(textarea);
    expect(textarea.value).toBe(JSON.stringify({ timeout: 42, tag: 'jp' }, null, 2));
  });

  it('P0: allows clearing numeric param and Policy timeout inputs without snapping back to 0 while typing', () => {
    function NumericHarness() {
      const [wf, setWf] = useState<WorkflowDefinition>(() => {
        const base = makeWorkflow();
        base.nodes[2].policy = { timeoutSec: 45, retries: 2 };
        return base;
      });
      const selectedNode = wf.nodes[2];
      return (
        <NodeInspector
          locale="en-US"
          mode="authoring"
          workflow={wf}
          blocks={[...STANDALONE_BLOCKS_12, BLOCK_WITH_SCHEMA_SELECTS]}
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

    // Wave 19 Advanced Settings collapsible: starts collapsed, expanding exposes timeoutSec with fallback 60 on empty blur
    const advToggle = screen.getByTestId('inspector-advanced-toggle');
    expect(advToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(advToggle);
    expect(advToggle).toHaveAttribute('aria-expanded', 'true');
    const timeoutInput = screen.getByTestId('inspector-policy-timeout') as HTMLInputElement;
    expect(timeoutInput.value).toBe('45');
    fireEvent.focus(timeoutInput);
    fireEvent.change(timeoutInput, { target: { value: '' } });
    expect(timeoutInput.value).toBe('');
    fireEvent.blur(timeoutInput);
    expect(timeoutInput.value).toBe('60');
  });

  it('P1: VariablePicker surfaces inputs.*, item.* (inside logic.batch), and upstream steps.<id>.output.* tokens and inserts at cursor', async () => {
    const batchWf = structuredClone(STANDALONE_TEMPLATES_3[1].definition);
    const onInsert = vi.fn();
    render(
      <VariablePicker
        locale="en-US"
        workflow={batchWf}
        currentNodeId="ssh_check_03"
        onInsert={onInsert}
      />,
    );

    fireEvent.click(screen.getByTestId('variable-picker-trigger'));
    const popover = await screen.findByTestId('variable-picker-popover');
    expect(popover).toBeInTheDocument();

    // Includes inputs.*, batch item.*, and upstream trigger output.*
    expect(screen.getByTestId('var-option-{{inputs.hostIds}}')).toBeInTheDocument();
    expect(screen.getByTestId('var-option-{{item.hostId}}')).toBeInTheDocument();
    expect(screen.getByTestId('var-option-{{steps.trigger_form_01.output.inputs}}')).toBeInTheDocument();

    // Search filters cleanly
    const search = screen.getByTestId('variable-picker-search');
    fireEvent.change(search, { target: { value: 'item.host' } });
    expect(screen.getByTestId('var-option-{{item.hostId}}')).toBeInTheDocument();
    expect(screen.queryByTestId('var-option-{{inputs.hostIds}}')).not.toBeInTheDocument();

    // Clicking option emits token and closes popover
    fireEvent.click(screen.getByTestId('var-option-{{item.hostId}}'));
    expect(onInsert).toHaveBeenCalledWith('{{item.hostId}}');

    // Cursor-position insertion helper splices right between prefix and suffix
    const input = document.createElement('input');
    input.value = 'ssh root@ --port 22';
    input.setSelectionRange(9, 9);
    let result = '';
    insertVariableAtCursor(input, input.value, '{{item.hostId}}', (next) => {
      result = next;
    });
    expect(result).toBe('ssh root@{{item.hostId}} --port 22');
  });

  it('P1: localizes NodeInspector selects, excludes selectedNode from edgeTarget, and applies concurrencyKey presets cleanly', async () => {
    const onUpdateNode = vi.fn();
    const wf = makeWorkflow();
    render(
      <NodeInspector
        locale="zh-CN"
        mode="authoring"
        workflow={wf}
        blocks={[...STANDALONE_BLOCKS_12, BLOCK_WITH_SCHEMA_SELECTS]}
        selectedNode={wf.nodes[2]}
        blockMeta={BLOCK_WITH_SCHEMA_SELECTS}
        selectedRun={null}
        validationIssues={[]}
        onUpdateNode={onUpdateNode}
        onAddEdge={() => {}}
        onRemoveEdge={() => {}}
        onDeleteNode={() => {}}
        onOpenAgentRescue={() => {}}
      />,
    );

    const roleTrigger = screen.getByTestId('inspector-param-role');
    expect(roleTrigger.textContent).toContain('不限');
    expect(roleTrigger.textContent).not.toContain('(any)');

    const netTrigger = screen.getByTestId('inspector-param-networkMode');
    expect(netTrigger.textContent).toContain('公网 IP');
    expect(netTrigger.textContent).not.toContain('public_ip');

    // Expand Wave 19 default-collapsed Advanced Settings to inspect outgoing edges & concurrency presets
    const advToggle = screen.getByTestId('inspector-advanced-toggle');
    expect(advToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(advToggle);

    // Edge port select shows localized label, not raw 'pass'
    const portTrigger = screen.getByTestId('inspector-edge-port-select');
    expect(portTrigger.textContent).toContain('通过');

    // Edge target select displays valid non-trigger target ('Custom Probe') and excludes selectedNode ('Schema Filter') & triggers ('Form Launch')
    const targetTrigger = screen.getByTestId('inspector-edge-target-select');
    expect(targetTrigger.textContent).toContain('Custom Probe');
    expect(targetTrigger.textContent).not.toContain('Schema Filter');
    expect(targetTrigger.textContent).not.toContain('Form Launch');

    fireEvent.click(targetTrigger);
    const options = await screen.findAllByRole('option');
    const optionTexts = options.map((o) => o.textContent ?? '');
    expect(optionTexts).toContain('Custom Probe');
    expect(optionTexts).not.toContain('Form Launch');
    expect(optionTexts).not.toContain('Schema Filter');

    // Concurrency lock preset inside Advanced Settings writes `local-nic` with limit 1
    fireEvent.click(screen.getByTestId('inspector-lock-preset-local-nic'));
    expect(onUpdateNode).toHaveBeenCalledWith(
      expect.objectContaining({
        id: 'n_schema',
        concurrencyKey: 'local-nic',
        concurrencyLimit: 1,
      }),
    );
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
    await screen.findByTestId('wf-template-tpl-01-deploy-speedtest');
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-01-deploy-speedtest'));
    await screen.findByTestId('workflow-canvas-root');

    // Freshly cloned workflow is clean (no dirty badge)
    expect(screen.queryByTestId('wf-dirty-badge')).not.toBeInTheDocument();

    // Edit node title -> dirty badge appears
    const titleInput = screen.getByTestId('inspector-node-title-input');
    fireEvent.change(titleInput, { target: { value: 'Edited Step Title' } });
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

  it('P1/P2: localizes built-in cloned template nodes & descriptions in en-US with zero CJK and zero patch_blocked_lxc leak', async () => {
    const enSettings = defaultSettings();
    enSettings.ui.locale = 'en-US';
    vi.spyOn(SettingsApi, 'get').mockResolvedValue(enSettings);

    const goStyleTemplates = STANDALONE_TEMPLATES_3.map((tpl, idx) =>
      idx === 0
        ? {
            ...tpl,
            descEn:
              'New host deploy + BBR (LXC safe patch_blocked_lxc) + Probe + Local NIC speedtest',
          }
        : tpl,
    );
    vi.spyOn(WorkflowApi, 'listTemplates').mockResolvedValue(goStyleTemplates);

    render(<App initialRoute="workflows" />);
    const tpl01Card = await screen.findByTestId('wf-template-tpl-01-deploy-speedtest');
    expect(tpl01Card.textContent).not.toContain('patch_blocked_lxc');
    expect(tpl01Card.textContent).toContain('LXC safe skip');

    // Clone tpl-02-batch-audit-rank in en-US mode -> zero Chinese leaked in Canvas nodes or Inspector
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-02-batch-audit-rank'));
    const canvas = await screen.findByTestId('workflow-canvas-root');
    const inspector = await screen.findByTestId('workflow-authoring-inspector');

    const nodeCards = canvas.querySelectorAll('[data-testid^="rf-node-"], [data-testid^="rf-batch-group-"]');
    expect(nodeCards.length).toBeGreaterThanOrEqual(4);
    for (const card of Array.from(nodeCards)) {
      expect(hasCjk(card.textContent ?? '')).toBe(false);
    }

    expect(hasCjk(inspector.textContent ?? '')).toBe(false);
    const titleInput = screen.getByTestId('inspector-node-title-input') as HTMLInputElement;
    expect(hasCjk(titleInput.value)).toBe(false);
  });

  it('P0/P1/P2: WorkflowHub controlled Cron input, ConfirmDialog active Cron warning, Palette 12-step empty state, and Replay status badges across zh-CN & en-US', async () => {
    const onToggleCron = vi.fn();
    const onDeleteWorkflow = vi.fn();
    const onCreateBlank = vi.fn();

    const cronWf: WorkflowDefinition = {
      ...makeWorkflow(),
      id: 'wf-cron-ctrl',
      name: 'Hourly Patrol',
      cronExpr: '0 * * * *',
      cronEnabled: true,
    };

    const { rerender, unmount } = render(
      <WorkflowHub
        locale="en-US"
        workflows={[cronWf]}
        templates={STANDALONE_TEMPLATES_3}
        runs={[]}
        onCreateBlank={onCreateBlank}
        onCloneTemplate={() => {}}
        onEditWorkflow={() => {}}
        onViewReplay={() => {}}
        onToggleCron={onToggleCron}
        onTriggerCronNow={() => {}}
        onDeleteWorkflow={onDeleteWorkflow}
      />,
    );

    // New Blank Workflow button works
    fireEvent.click(screen.getByTestId('wf-create-blank-btn'));
    expect(onCreateBlank).toHaveBeenCalledTimes(1);

    const cronInput = screen.getByTestId('wf-cron-input-wf-cron-ctrl') as HTMLInputElement;
    expect(cronInput.value).toBe('0 * * * *');

    // Save on Enter
    fireEvent.change(cronInput, { target: { value: '*/15 * * * *' } });
    fireEvent.keyDown(cronInput, { key: 'Enter' });
    expect(onToggleCron).toHaveBeenCalledWith(cronWf, true, '*/15 * * * *');

    // Syncs cleanly when external workflow event updates wf.cronExpr
    rerender(
      <WorkflowHub
        locale="en-US"
        workflows={[{ ...cronWf, cronExpr: '30 2 * * *' }]}
        templates={STANDALONE_TEMPLATES_3}
        runs={[]}
        onCreateBlank={onCreateBlank}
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
    unmount();

    // BlockPaletteDrawer 0-hits empty state + clear search + 12-step count badge
    const { unmount: unmountPalette } = render(
      <BlockPaletteDrawer
        locale="en-US"
        blocks={STANDALONE_BLOCKS_12}
        onAddBlock={() => {}}
      />,
    );
    expect(screen.getByTestId('palette-steps-count').textContent).toContain('12');
    const search = screen.getByTestId('workflow-palette-search');
    fireEvent.change(search, { target: { value: 'nonexistent-xyz-block' } });
    expect(screen.getByTestId('palette-empty-state')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('palette-clear-search-btn'));
    expect(screen.queryByTestId('palette-empty-state')).not.toBeInTheDocument();
    unmountPalette();

    // Run status badges across WorkflowHub & WorkflowArtifactsPanel in both locales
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

      const { container: hubContainer, rerender: rerenderHub, unmount: unmountHub } = render(
        <WorkflowHub
          locale="en-US"
          workflows={[wf]}
          templates={STANDALONE_TEMPLATES_3}
          runs={[run]}
          onCloneTemplate={() => {}}
          onEditWorkflow={() => {}}
          onViewReplay={() => {}}
          onToggleCron={() => {}}
          onTriggerCronNow={() => {}}
          onDeleteWorkflow={() => {}}
        />,
      );
      expect(screen.getByTestId(`wf-run-status-${wf.id}`).getAttribute('data-variant')).toBe(variant);
      expect(screen.getByTestId(`wf-run-status-${wf.id}`).textContent).toBe(enLabel);

      rerenderHub(
        <WorkflowHub
          locale="zh-CN"
          workflows={[wf]}
          templates={STANDALONE_TEMPLATES_3}
          runs={[run]}
          onCloneTemplate={() => {}}
          onEditWorkflow={() => {}}
          onViewReplay={() => {}}
          onToggleCron={() => {}}
          onTriggerCronNow={() => {}}
          onDeleteWorkflow={() => {}}
        />,
      );
      expect(screen.getByTestId(`wf-run-status-${wf.id}`).textContent).toBe(zhLabel);
      for (const monoEl of Array.from(hubContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountHub();

      const { container: artContainer, rerender: rerenderArt, unmount: unmountArt } = render(
        <WorkflowArtifactsPanel locale="en-US" run={run} />,
      );
      expect(screen.getByTestId('artifacts-run-status').textContent).toBe(enLabel);
      rerenderArt(<WorkflowArtifactsPanel locale="zh-CN" run={run} />);
      expect(screen.getByTestId('artifacts-run-status').textContent).toBe(zhLabel);
      for (const monoEl of Array.from(artContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountArt();
    }
  });

  it('Wave 16 Commercial Copy: enforces jargon-free copy across all 3 official templates, 12 atomic blocks, and Canvas in zh-CN & en-US', () => {
    const bannedJargonRe =
      /\bVPS\b|\bHostFacts\b|\bHITL\b|金丝雀|积木|验货|落盘|硬熔断|物理网卡真连|22\+5|patch_blocked_lxc/;

    for (const loc of ['zh-CN', 'en-US'] as const) {
      // 1. BlockPaletteDrawer renders 12 atomic blocks cleanly
      const { container: palContainer, unmount: unmountPal } = render(
        <BlockPaletteDrawer locale={loc} blocks={STANDALONE_BLOCKS_12} onAddBlock={() => {}} />,
      );
      expect(screen.getByTestId('palette-steps-count').textContent).toContain('12');
      expect(palContainer.textContent ?? '').not.toMatch(bannedJargonRe);
      for (const monoEl of Array.from(palContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountPal();

      // 2. WorkflowHub renders all 3 official templates cleanly
      const { container: hubContainer, unmount: unmountHub } = render(
        <WorkflowHub
          locale={loc}
          workflows={[]}
          templates={STANDALONE_TEMPLATES_3}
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

      // 3. WorkflowCanvas renders Official Template 01 cleanly
      const { container: canvasContainer, unmount: unmountCanvas } = render(
        <div style={{ width: 1000, height: 700, display: 'flex' }}>
          <WorkflowCanvas
            locale={loc}
            subView="canvas"
            workflow={STANDALONE_TEMPLATES_3[0].definition}
            blocks={STANDALONE_BLOCKS_12}
            hosts={[]}
            selectedNodeId="trigger_form_01"
            selectedRun={null}
            validationIssues={[]}
            onSelectNode={() => {}}
            onOpenAgentRescue={() => {}}
          />
        </div>,
      );
      expect(canvasContainer.textContent ?? '').not.toMatch(bannedJargonRe);
      if (loc === 'en-US') {
        expect(hasCjk(canvasContainer.textContent ?? '')).toBe(false);
      }
      for (const monoEl of Array.from(canvasContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountCanvas();
    }

    // Template descriptions localize cleanly to zh-CN without banned jargon
    for (const tpl of STANDALONE_TEMPLATES_3) {
      const zhDesc = localizeWorkflowDescription(tpl.definition, 'zh-CN', STANDALONE_TEMPLATES_3);
      expect(zhDesc).not.toMatch(bannedJargonRe);
    }
  });

  it('Wave 16 Review Hardening: InputFieldsEditor & logic.branch preserve input DOM element and focus while typing keys/ports', () => {
    const wfWithBranch: WorkflowDefinition = {
      ...makeWorkflow(),
      nodes: [
        ...makeWorkflow().nodes,
        {
          id: 'n_branch',
          type: 'logic.branch',
          label: 'Route Check',
          target: 'memory',
          position: { x: 1000, y: 100 },
          config: {
            cases: [{ port: 'pass', label: 'Pass', expr: 'true' }],
          },
        },
      ],
    };

    function FocusHarness() {
      const [wf, setWf] = useState<WorkflowDefinition>(wfWithBranch);
      const [selId, setSelId] = useState('n_trigger');
      const selectedNode = wf.nodes.find((n) => n.id === selId) ?? null;
      const meta = STANDALONE_BLOCKS_12.find((b) => b.type === selectedNode?.type) ?? null;
      return (
        <div>
          <button type="button" data-testid="select-branch" onClick={() => setSelId('n_branch')}>
            Select Branch
          </button>
          <NodeInspector
            locale="en-US"
            mode="authoring"
            workflow={wf}
            blocks={STANDALONE_BLOCKS_12}
            selectedNode={selectedNode}
            blockMeta={meta}
            selectedRun={null}
            validationIssues={[]}
            onUpdateNode={(next) =>
              setWf((prev) => ({
                ...prev,
                nodes: prev.nodes.map((n) => (n.id === next.id ? next : n)),
              }))
            }
            onAddEdge={() => {}}
            onRemoveEdge={() => {}}
            onDeleteNode={() => {}}
            onOpenAgentRescue={() => {}}
          />
        </div>
      );
    }

    render(<FocusHarness />);
    const keyInput = screen.getByTestId('inspector-form-inputs-key-0') as HTMLInputElement;
    keyInput.focus();
    expect(document.activeElement).toBe(keyInput);
    fireEvent.change(keyInput, { target: { value: 'targetHostIdX' } });
    expect(screen.getByTestId('inspector-form-inputs-key-0')).toBe(keyInput);
    expect(document.activeElement).toBe(keyInput);

    // Switch to logic.branch and verify port input never remounts on keystroke
    fireEvent.click(screen.getByTestId('select-branch'));
    const portInput = screen.getByTestId('inspector-branch-case-port-0') as HTMLInputElement;
    portInput.focus();
    expect(document.activeElement).toBe(portInput);
    fireEvent.change(portInput, { target: { value: 'pass_ok' } });
    expect(screen.getByTestId('inspector-branch-case-port-0')).toBe(portInput);
    expect(document.activeElement).toBe(portInput);
  });

  it('Wave 16 Review Hardening: WorkflowLaunchModal preserves user edits & batch mode across background host refreshes and localizes Go Chinese labels in en-US', () => {
    const hostA: HostRecord = {
      id: 'h-1',
      name: 'JP-Tokyo-01',
      host: '198.51.100.1',
      port: 22,
      username: 'root',
      credRef: '',
      hostKeyFp: '',
      tagsJson: '[]',
      role: 'direct',
      provider: '',
      region: 'JP',
      expireDate: '',
      monthlyBwGb: 1000,
      usedBwGb: 10,
      status: 'online',
      lastRttMs: 32,
      factsJson: '{}',
      probeJson: '{}',
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      notes: '',
      createdAt: '',
      updatedAt: '',
    };
    const wfGoZh: WorkflowDefinition = {
      ...makeWorkflow(),
      inputsSchema: [
        { key: 'domain', label: '服务域名', type: 'text', required: true, defaultValue: 'edge.example.com' },
      ],
    };

    const { rerender } = render(
      <WorkflowLaunchModal
        open={true}
        locale="en-US"
        workflow={wfGoZh}
        hosts={[hostA]}
        onOpenChange={() => {}}
        onLaunchSingle={() => {}}
        onLaunchBatch={() => {}}
      />,
    );

    // Go Chinese label "服务域名" must localize cleanly in en-US
    expect(localizeWorkflowText('服务域名', 'en-US')).toBe('Service Domain');
    expect(screen.getByTestId('workflow-launch-modal').textContent ?? '').not.toMatch(/服务域名/);

    // Switch to batch mode and edit domain in set 0
    fireEvent.click(screen.getByTestId('launch-mode-batch'));
    const domainInput = screen.getByTestId('launch-field-0-domain') as HTMLInputElement;
    fireEvent.change(domainInput, { target: { value: 'custom.prod.example' } });
    expect(domainInput.value).toBe('custom.prod.example');

    // Simulate background hosts refresh with new array reference while modal stays open
    rerender(
      <WorkflowLaunchModal
        open={true}
        locale="en-US"
        workflow={{ ...wfGoZh }}
        hosts={[{ ...hostA, lastRttMs: 28 }]}
        onOpenChange={() => {}}
        onLaunchSingle={() => {}}
        onLaunchBatch={() => {}}
      />,
    );

    // User's batch mode and edited domain MUST NOT be wiped!
    expect((screen.getByTestId('launch-field-0-domain') as HTMLInputElement).value).toBe('custom.prod.example');
    expect(screen.getByTestId('launch-field-1-domain')).toBeInTheDocument();
  });

  it('Wave 16 Review Hardening: useWorkflowStore.updateNode clears parentId: undefined, converts coords to absolute, and prunes cross-batch edges', () => {
    const batchDef: WorkflowDefinition = {
      id: 'wf-reparent-test',
      version: 2,
      name: 'Reparent Test',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        { id: 'trg', type: 'trigger.form', label: 'Trigger', target: 'memory', position: { x: 40, y: 80 }, config: {} },
        {
          id: 'batch_1',
          type: 'logic.batch',
          label: 'Batch',
          target: 'memory',
          position: { x: 300, y: 120 },
          width: 380,
          height: 220,
          config: { itemsExpr: '{{inputs.hostIds}}', strategy: 'parallel' },
        },
        {
          id: 'child_1',
          type: 'ssh.exec',
          label: 'Child 1',
          target: 'host',
          parentId: 'batch_1',
          position: { x: 30, y: 70 },
          config: { hostRef: '{{item.hostId}}', script: 'echo 1' },
        },
        {
          id: 'child_2',
          type: 'ssh.exec',
          label: 'Child 2',
          target: 'host',
          parentId: 'batch_1',
          position: { x: 200, y: 70 },
          config: { hostRef: '{{item.hostId}}', script: 'echo 2' },
        },
      ],
      edges: [
        { id: 'e_top', source: 'trg', sourceHandle: 'out', target: 'batch_1' },
        { id: 'e_inner', source: 'child_1', sourceHandle: 'out', target: 'child_2' },
      ],
    };

    act(() => {
      useWorkflowStore.getState().loadDefinition(batchDef);
      useWorkflowStore.getState().updateNode('child_1', { parentId: undefined });
    });

    const state = useWorkflowStore.getState();
    const child1 = state.nodes.find((n) => n.id === 'child_1');
    expect(child1?.parentId).toBeUndefined();
    expect(child1?.data.node.parentId).toBeUndefined();
    expect(child1?.position.x).toBe(330);
    expect(child1?.position.y).toBe(190);
    // Cross-batch edge child_1 (top-level) -> child_2 (inside batch_1) must be pruned automatically
    expect(state.edges.some((e) => e.id === 'e_inner')).toBe(false);
    expect(state.edges.some((e) => e.id === 'e_top')).toBe(true);
  });

  it('Wave 16 Review Hardening: WorkflowArtifactsPanel renders CJK artifacts legibly with 0 CJK in .mono/code/pre/kbd', () => {
    const baseRun = createStandaloneSampleRun();
    const cjkRun = {
      ...baseRun,
      status: 'passed' as const,
      artifacts: [
        {
          id: 'art_cjk_url',
          kind: 'url_copy' as const,
          title: '中文备注链接',
          value: 'https://edge.example.com/sub#东京高速节点',
          nodeId: 'art_deliver',
          createdAt: new Date().toISOString(),
        },
        {
          id: 'art_cjk_text',
          kind: 'text_file' as const,
          title: '巡检总结',
          value: '状态：全部通过\n主机：东京主节点',
          filename: 'patrol-summary.txt',
          nodeId: 'art_deliver',
          createdAt: new Date().toISOString(),
        },
      ],
    };

    const { container } = render(<WorkflowArtifactsPanel locale="zh-CN" run={cjkRun} />);
    expect(container.textContent ?? '').toContain('东京高速节点');
    expect(container.textContent ?? '').toContain('状态：全部通过');
    for (const monoEl of Array.from(container.querySelectorAll('.mono, code, pre, kbd'))) {
      expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
    }
  });

  it('Wave 17 Review Hardening: NodeInspector renders secret & unknown input field types without crashing and WorkflowLaunchModal localizes tpl-04 select options in en-US', () => {
    const wfWithSecret: WorkflowDefinition = {
      ...makeWorkflow(),
      nodes: [
        {
          id: 'n_trigger',
          type: 'trigger.form',
          label: 'Form Launch',
          target: 'memory',
          position: { x: 80, y: 100 },
          config: {
            inputsSchema: [
              { key: 'cfsmSecretRef', label: '探针接入密钥引用', type: 'secret' },
              { key: 'futureField', label: 'Future', type: 'future_unknown' as unknown as 'text' },
            ],
          },
        },
      ],
      edges: [],
    };
    const { unmount } = render(
      <NodeInspector
        locale="en-US"
        mode="authoring"
        workflow={wfWithSecret}
        blocks={STANDALONE_BLOCKS_12}
        selectedNode={wfWithSecret.nodes[0]}
        blockMeta={STANDALONE_BLOCKS_12.find((b) => b.type === 'trigger.form') ?? null}
        selectedRun={null}
        validationIssues={[]}
        onUpdateNode={() => {}}
        onAddEdge={() => {}}
        onRemoveEdge={() => {}}
        onDeleteNode={() => {}}
        onOpenAgentRescue={() => {}}
      />,
    );
    expect(screen.getByTestId('inspector-form-inputs-type-0').textContent).toContain('Secret Ref');
    expect(screen.getByTestId('inspector-form-inputs-type-1').textContent).toContain('Text');
    unmount();

    const tpl04 = STANDALONE_TEMPLATES_3.find((t) => t.id === 'tpl-04-host-inspect');
    expect(tpl04).toBeDefined();
    render(
      <WorkflowLaunchModal
        open={true}
        locale="en-US"
        workflow={tpl04!.definition}
        hosts={[]}
        onOpenChange={() => {}}
        onLaunchSingle={() => {}}
        onLaunchBatch={() => {}}
      />,
    );
    const ipVerTrigger = screen.getByTestId('launch-field-0-ipVersion');
    expect(hasCjk(ipVerTrigger.textContent ?? '')).toBe(false);
  });
});
