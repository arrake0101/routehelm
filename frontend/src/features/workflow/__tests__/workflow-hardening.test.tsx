import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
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
import type { WorkflowDefinition } from '@/lib/workflow-types';
import { InlineStepPicker } from '../InlineStepPicker';
import { VariablePicker, insertVariableAtCursor } from '../VariablePicker';
import { WorkflowArtifactsPanel } from '../WorkflowArtifactsPanel';
import { WorkflowCanvas } from '../WorkflowCanvas';
import { WorkflowLaunchModal } from '../WorkflowLaunchModal';
import { WorkflowSidebar } from '../WorkflowSidebar';
import { WorkflowStepCard } from '../WorkflowStepCard';
import { useWorkflowStore } from '../useWorkflowStore';
import { localizeTemplateMeta, localizeWorkflowDescription, localizeWorkflowText } from '../workflowLocalization';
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
        id: 'n_ssh',
        type: 'ssh.exec',
        label: 'Remote Diagnostic',
        target: 'host',
        position: { x: 400, y: 100 },
        ruleSummary: 'Run uptime',
        config: { hostRef: '{{inputs.targetHostId}}', script: 'uptime' },
      },
    ],
    edges: [{ id: 'e_1', source: 'n_trigger', sourceHandle: 'out', target: 'n_ssh' }],
  };
}

describe('Workflow Hardening Regression Suite (P0 / P1 / P2)', () => {
  let restoreMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreMocks = installReactFlowJsdomMocks();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreMocks?.();
    restoreMocks = null;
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

    expect(screen.getByTestId('var-option-{{inputs.hostIds}}')).toBeInTheDocument();
    expect(screen.getByTestId('var-option-{{item.hostId}}')).toBeInTheDocument();
    expect(screen.getByTestId('var-option-{{steps.trigger_form_01.output.inputs}}')).toBeInTheDocument();

    const search = screen.getByTestId('variable-picker-search');
    fireEvent.change(search, { target: { value: 'item.host' } });
    expect(screen.getByTestId('var-option-{{item.hostId}}')).toBeInTheDocument();
    expect(screen.queryByTestId('var-option-{{inputs.hostIds}}')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('var-option-{{item.hostId}}'));
    expect(onInsert).toHaveBeenCalledWith('{{item.hostId}}');

    const input = document.createElement('input');
    input.value = 'ssh root@ --port 22';
    input.setSelectionRange(9, 9);
    let result = '';
    insertVariableAtCursor(input, input.value, '{{item.hostId}}', (next) => {
      result = next;
    });
    expect(result).toBe('ssh root@{{item.hostId}} --port 22');
  });

  it('P1/P2: shows dirty badge on Live Runbook edit, disables Save during in-flight save, and shows saved badge on completion', async () => {
    let resolveSave!: (wf: WorkflowDefinition) => void;
    const saveSpy = vi.spyOn(WorkflowApi, 'saveWorkflow').mockImplementation(
      (wf) =>
        new Promise<WorkflowDefinition>((resolve) => {
          resolveSave = () => resolve(wf);
        }),
    );

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-sidebar-new-btn', undefined, { timeout: 5000 });
    fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
    await screen.findByTestId('new-playbook-modal');
    fireEvent.click(screen.getByTestId('new-playbook-starter-tpl-01-deploy-speedtest'));
    await screen.findByTestId('runbook-step-card-step1_facts');

    expect(screen.queryByTestId('wf-dirty-badge')).not.toBeInTheDocument();

    // Expand step1_facts and edit title inline -> dirty badge appears
    fireEvent.click(screen.getByTestId('runbook-step-toggle-step1_facts'));
    const titleInput = await screen.findByTestId('runbook-step-title-input-step1_facts');
    fireEvent.change(titleInput, { target: { value: 'Edited Step Title' } });
    expect(screen.getByTestId('wf-dirty-badge')).toBeInTheDocument();

    // Click Save twice rapidly -> second click is guarded while in-flight
    const saveBtn = screen.getByTestId('wf-save-btn') as HTMLButtonElement;
    fireEvent.click(saveBtn);
    expect(saveBtn.disabled).toBe(true);
    fireEvent.click(saveBtn);
    expect(saveSpy).toHaveBeenCalledTimes(1);

    await act(async () => {
      resolveSave(makeWorkflow());
    });
    await waitFor(() => {
      expect(screen.queryByTestId('wf-dirty-badge')).not.toBeInTheDocument();
      expect(screen.getByTestId('wf-saved-badge')).toBeInTheDocument();
    });
  });

  it('P1/P2: localizes built-in cloned template steps & descriptions in en-US with zero CJK and zero patch_blocked_lxc leak', async () => {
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

    const localizedMeta = localizeTemplateMeta(goStyleTemplates[0], 'en-US');
    expect(localizedMeta.desc).not.toContain('patch_blocked_lxc');
    expect(localizedMeta.desc).toContain('LXC safe skip');

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-sidebar-new-btn', undefined, { timeout: 5000 });
    fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
    const newModal = await screen.findByTestId('new-playbook-modal');
    expect(newModal.textContent).not.toContain('patch_blocked_lxc');
    expect(hasCjk(newModal.textContent ?? '')).toBe(false);

    // Clone tpl-02-batch-audit-rank in en-US mode -> zero Chinese leaked in Transparent Playbook
    fireEvent.click(screen.getByTestId('new-playbook-starter-tpl-02-batch-audit-rank'));
    const runbook = await screen.findByTestId('runbook-flow-view');
    await screen.findByTestId('runbook-batch-batch_hosts_02');
    expect(hasCjk(runbook.textContent ?? '')).toBe(false);
  });

  it('P0/P1/P2: WorkflowSidebar Cron toggle, ConfirmDialog delete, InlineStepPicker empty search, and Replay status badges across zh-CN & en-US', async () => {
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

    const { unmount } = render(
      <WorkflowSidebar
        locale="en-US"
        workflows={[cronWf]}
        templates={STANDALONE_TEMPLATES_3}
        runs={[]}
        selectedWorkflowId={cronWf.id}
        onSelectWorkflow={() => {}}
        onCreateBlank={onCreateBlank}
        onCloneTemplate={() => {}}
        onToggleCron={onToggleCron}
        onDeleteWorkflow={onDeleteWorkflow}
      />,
    );

    fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
    expect(onCreateBlank).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('wf-sidebar-cron-wf-cron-ctrl'));
    expect(onToggleCron).toHaveBeenCalledWith(cronWf, false, '0 * * * *');

    fireEvent.click(screen.getByTestId('wf-sidebar-delete-wf-cron-ctrl'));
    expect(await screen.findByTestId('wf-delete-confirm-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('wf-delete-confirm-dialog-confirm'));
    await waitFor(() => {
      expect(onDeleteWorkflow).toHaveBeenCalledTimes(1);
    });
    unmount();

    // InlineStepPicker 0-hits empty search state
    const { unmount: unmountPicker } = render(
      <InlineStepPicker
        locale="en-US"
        blocks={STANDALONE_BLOCKS_12}
        customNodes={[]}
        allWorkflows={[]}
        onInsertNode={() => {}}
      />,
    );
    fireEvent.click(screen.getByTestId('inline-step-picker-trigger'));
    const search = await screen.findByTestId('inline-step-picker-search');
    fireEvent.change(search, { target: { value: 'nonexistent-xyz-block' } });
    expect(screen.getByTestId('inline-step-picker-popup').textContent).toContain('No matching');
    unmountPicker();

    // Run status badges across WorkflowSidebar & WorkflowArtifactsPanel in both locales
    const baseRun = createStandaloneSampleRun();
    const statuses: Array<{
      status: string;
      enLabel: string;
      zhLabel: string;
    }> = [
      { status: 'partial', enLabel: 'Partial', zhLabel: '部分通过' },
      { status: 'aborted', enLabel: 'Aborted', zhLabel: '已中止' },
      { status: 'failed', enLabel: 'Failed', zhLabel: '已失败' },
      { status: 'passed', enLabel: 'Passed', zhLabel: '已通过' },
      { status: 'succeeded', enLabel: 'Passed', zhLabel: '已通过' },
    ];
    const wf = { ...makeWorkflow(), id: 'wf-status-check' };

    for (const { status, enLabel, zhLabel } of statuses) {
      const run = { ...baseRun, id: `run-${status}`, workflowId: wf.id, status };

      const { container: sbContainer, rerender: rerenderSb, unmount: unmountSb } = render(
        <WorkflowSidebar
          locale="en-US"
          workflows={[wf]}
          templates={STANDALONE_TEMPLATES_3}
          runs={[run]}
          selectedWorkflowId={wf.id}
          onSelectWorkflow={() => {}}
          onCreateBlank={() => {}}
          onCloneTemplate={() => {}}
          onToggleCron={() => {}}
          onDeleteWorkflow={() => {}}
        />,
      );
      expect(screen.getByTestId(`wf-sidebar-item-${wf.id}`).textContent).toContain(enLabel);

      rerenderSb(
        <WorkflowSidebar
          locale="zh-CN"
          workflows={[wf]}
          templates={STANDALONE_TEMPLATES_3}
          runs={[run]}
          selectedWorkflowId={wf.id}
          onSelectWorkflow={() => {}}
          onCreateBlank={() => {}}
          onCloneTemplate={() => {}}
          onToggleCron={() => {}}
          onDeleteWorkflow={() => {}}
        />,
      );
      expect(screen.getByTestId(`wf-sidebar-item-${wf.id}`).textContent).toContain(zhLabel);
      for (const monoEl of Array.from(sbContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountSb();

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

  it('Commercial Copy: enforces jargon-free copy across WorkflowSidebar, InlineStepPicker, and WorkflowCanvas in zh-CN & en-US', async () => {
    const bannedJargonRe =
      /\bVPS\b|\bHostFacts\b|\bHITL\b|金丝雀|积木|验货|落盘|硬熔断|物理网卡真连|22\+5|patch_blocked_lxc/;

    for (const loc of ['zh-CN', 'en-US'] as const) {
      const { container: sbContainer, unmount: unmountSb } = render(
        <WorkflowSidebar
          locale={loc}
          workflows={[]}
          templates={STANDALONE_TEMPLATES_3}
          runs={[]}
          selectedWorkflowId=""
          onSelectWorkflow={() => {}}
          onCreateBlank={() => {}}
          onCloneTemplate={() => {}}
          onToggleCron={() => {}}
          onDeleteWorkflow={() => {}}
        />,
      );
      expect(sbContainer.textContent ?? '').not.toMatch(bannedJargonRe);
      for (const monoEl of Array.from(sbContainer.querySelectorAll('.mono, code, pre, kbd'))) {
        expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
      }
      unmountSb();

      const { container: canvasContainer, unmount: unmountCanvas } = render(
        <div style={{ width: 1000, height: 700, display: 'flex' }}>
          <WorkflowCanvas
            locale={loc}
            subView="replay"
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

    for (const tpl of STANDALONE_TEMPLATES_3) {
      const zhDesc = localizeWorkflowDescription(tpl.definition, 'zh-CN', STANDALONE_TEMPLATES_3);
      expect(zhDesc).not.toMatch(bannedJargonRe);
    }
  });

  it('WorkflowLaunchModal preserves user edits & batch mode across background host refreshes and localizes Go Chinese labels in en-US', () => {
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

    expect(localizeWorkflowText('服务域名', 'en-US')).toBe('Service Domain');
    expect(screen.getByTestId('workflow-launch-modal').textContent ?? '').not.toMatch(/服务域名/);

    fireEvent.click(screen.getByTestId('launch-mode-batch'));
    const domainInput = screen.getByTestId('launch-field-0-domain') as HTMLInputElement;
    fireEvent.change(domainInput, { target: { value: 'custom.prod.example' } });
    expect(domainInput.value).toBe('custom.prod.example');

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

    expect((screen.getByTestId('launch-field-0-domain') as HTMLInputElement).value).toBe('custom.prod.example');
    expect(screen.getByTestId('launch-field-1-domain')).toBeInTheDocument();
  });

  it('useWorkflowStore.updateNode clears parentId: undefined, converts coords to absolute, and prunes cross-batch edges', () => {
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
    expect(state.edges.some((e) => e.id === 'e_inner')).toBe(false);
    expect(state.edges.some((e) => e.id === 'e_top')).toBe(true);
  });

  it('WorkflowArtifactsPanel renders CJK artifacts legibly with 0 CJK in .mono/code/pre/kbd', () => {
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

  it('WorkflowStepCard renders trigger.form secret/unknown inputs safely and WorkflowLaunchModal localizes tpl-04 select options in en-US', () => {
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
    const { container, unmount } = render(
      <WorkflowStepCard
        locale="en-US"
        workflow={wfWithSecret}
        node={wfWithSecret.nodes[0]}
        index={0}
        totalCount={1}
        isExpanded={true}
        blocks={STANDALONE_BLOCKS_12}
        onToggleExpand={() => {}}
        onUpdateNode={() => {}}
        onDeleteNode={() => {}}
      />,
    );
    expect(screen.getByTestId('runbook-step-editor-n_trigger')).toBeInTheDocument();
    for (const monoEl of Array.from(container.querySelectorAll('.mono, code, pre, kbd'))) {
      expect(hasCjk(monoEl.textContent ?? '')).toBe(false);
    }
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
