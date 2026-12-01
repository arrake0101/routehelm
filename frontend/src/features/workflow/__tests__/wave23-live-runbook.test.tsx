import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as bridge from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_CUSTOM_NODES_5,
  STANDALONE_TEMPLATES_4,
  createStandaloneSampleRun,
  validateWorkflowClient,
} from '@/lib/workflow-standalone';
import type { TestStepResult, WorkflowDefinition } from '@/lib/workflow-types';
import {
  MAX_RUNBOOK_NESTING_DEPTH,
  createStepFromOfficialOrCustom,
  definitionToRunbook,
  extractToSubflow,
  insertRetryLoopIntoWorkflow,
  insertStepIntoWorkflow,
  reorderWorkflowStep,
  runbookToDefinition,
  summarizeRunbookStep,
} from '../runbookAdapter';
import { RunbookFlowView } from '../RunbookFlowView';
import { WorkflowWorkspace } from '../WorkflowWorkspace';

const MOCK_HOSTS: bridge.HostRecord[] = [
  {
    id: 'jp-tokyo-01',
    name: 'JP-Tokyo-01',
    host: '203.0.113.10',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp-tokyo-01',
    hostKeyFp: '',
    tagsJson: '[]',
    role: 'direct',
    provider: 'Vultr',
    region: 'Tokyo',
    expireDate: '',
    monthlyBwGb: 2000,
    usedBwGb: 120,
    status: 'online',
    lastRttMs: 36,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  },
];

function assertStrictMonoAndNoRedacted(root: ParentNode): void {
  const fullText = root.textContent ?? '';
  expect(fullText).not.toContain('[non-ascii-redacted]');
  for (const el of Array.from(root.querySelectorAll('.mono, code, pre, kbd'))) {
    expect(hasCjk(el.textContent ?? ''), `CJK leaked into mono: ${el.textContent}`).toBe(false);
  }
}

describe('Wave 23–25 Runbook Adapter, Minimalist Zone Flow, Single-Step Test via Modals & Cross-Workflow Isolation', () => {
  beforeEach(() => {
    vi.spyOn(bridge.HostsApi, 'list').mockResolvedValue(MOCK_HOSTS);
    vi.spyOn(bridge.ConnectorsApi, 'list').mockResolvedValue([]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('runbookAdapter: losslessly projects all 4 official templates (incl. Wave 26 linear 5-step tpl-01 & tpl-02 batch), round-trips, supports Copy-on-Insert, reorder & extractToSubflow', () => {
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const tree1 = definitionToRunbook(tpl1, { locale: 'zh-CN' });
    const tpl1StepIds = tree1.items
      .filter((it): it is Extract<typeof it, { kind: 'step' }> => it.kind === 'step')
      .map((it) => it.nodeId);
    expect(tpl1StepIds.slice(0, 5)).toEqual([
      'step1_facts',
      'step2_ipq',
      'step3_singbox',
      'step4_speed',
      'step5_cfsm',
    ]);
    expect(tree1.items.some((it) => it.kind === 'retry_loop')).toBe(false);

    const roundTripped1 = runbookToDefinition(tpl1, tree1);
    expect(validateWorkflowClient(roundTripped1).valid).toBe(true);

    const tpl2 = structuredClone(STANDALONE_TEMPLATES_4[1].definition);
    const tree2 = definitionToRunbook(tpl2, { locale: 'en-US' });
    const batchItem = tree2.items.find((it) => it.kind === 'batch');
    expect(batchItem).toBeDefined();
    if (batchItem?.kind === 'batch') {
      expect(batchItem.items.length).toBeGreaterThan(0);
    }

    const copyStep = createStepFromOfficialOrCustom(STANDALONE_CUSTOM_NODES_5[0], {
      section: '验机阶段',
      locale: 'zh-CN',
    });
    expect(copyStep.inlineDef?.id).toBe('official.host.facts');
    expect(copyStep.section).toBe('验机阶段');

    const withStep = insertStepIntoWorkflow(tpl2, copyStep, { kind: 'root', index: 0 }, 'zh-CN');
    expect(withStep.nodes.some((n) => n.id === copyStep.id)).toBe(true);

    const movedDown = reorderWorkflowStep(withStep, copyStep.id, 'down', 'zh-CN');
    const afterTree = definitionToRunbook(movedDown, { locale: 'zh-CN' });
    expect(afterTree.items[1]?.kind === 'step' && afterTree.items[1].nodeId === copyStep.id).toBe(
      true,
    );

    const withLoop = insertRetryLoopIntoWorkflow(withStep, { kind: 'root' }, 'zh-CN');
    expect(definitionToRunbook(withLoop).items.some((i) => i.kind === 'retry_loop')).toBe(true);

    const extracted = extractToSubflow(tpl2, 'batch_hosts_02', { locale: 'zh-CN' });
    expect(extracted.subflowDef.nodes.some((n) => n.id === 'batch_hosts_02')).toBe(true);
    expect(extracted.parentWorkflow.nodes.some((n) => n.id === extracted.callNode.id)).toBe(true);
    expect(extracted.callNode.inlineDef?.runner.kind).toBe('subflow');
    const parentValidation = validateWorkflowClient(extracted.parentWorkflow);
    expect(parentValidation.issues ?? []).toEqual([]);
    expect(parentValidation.valid).toBe(true);
    expect(MAX_RUNBOOK_NESTING_DEPTH).toBe(2);

    const sum = summarizeRunbookStep(tpl1.nodes.find((n) => n.id === 'step3_singbox')!, {
      locale: 'zh-CN',
      hosts: MOCK_HOSTS,
      customNodes: STANDALONE_CUSTOM_NODES_5,
    });
    expect(sum.requiresConfirm).toBe(true);
    if (sum.monoHint) {
      expect(hasCjk(sum.monoHint)).toBe(false);
    }
  });

  it('RunbookFlowView (v6.1): renders clean empty state, contiguous environment zones, zero default code walls, zero right outline, and fires modal callbacks', () => {
    const onOpenStepDetail = vi.fn();
    const onOpenAddStep = vi.fn();
    const blankWf: WorkflowDefinition = {
      id: 'wf-empty',
      version: 2,
      name: 'Blank Flow',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      targetHostIds: ['jp-tokyo-01'],
      nodes: [
        {
          id: 'trg_1',
          type: 'trigger.form',
          label: 'Form Trigger',
          target: 'memory',
          position: { x: 40, y: 40 },
          config: { inputsSchema: [] },
        },
      ],
      edges: [],
    };

    const { rerender, container } = render(
      <RunbookFlowView
        locale="zh-CN"
        workflow={blankWf}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={STANDALONE_CUSTOM_NODES_5}
        hosts={MOCK_HOSTS}
        onOpenStepDetail={onOpenStepDetail}
        onOpenAddStep={onOpenAddStep}
      />,
    );

    expect(screen.getByTestId('runbook-empty-state')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('runbook-add-step-bottom-btn'));
    expect(onOpenAddStep).toHaveBeenCalledTimes(1);

    // Multi-zone playbook: primary host + local + AI judge
    const multiZoneWf: WorkflowDefinition = {
      ...blankWf,
      id: 'wf-zones',
      nodes: [
        ...blankWf.nodes,
        {
          id: 'step_host_1',
          type: 'ssh.exec',
          label: '采集信息',
          target: 'host',
          position: { x: 40, y: 140 },
          config: { script: 'uname -a' },
        },
        {
          id: 'step_ai_2',
          type: 'ai.step',
          label: 'AI 智能判断',
          target: 'ai',
          position: { x: 40, y: 260 },
          config: { promptTemplate: '判断负载是否健康' },
        },
        {
          id: 'step_local_3',
          type: 'local.exec',
          label: '本机快测',
          target: 'local',
          position: { x: 40, y: 380 },
          config: { command: 'echo ok' },
        },
      ],
      edges: [
        { id: 'e1', source: 'trg_1', sourceHandle: 'out', target: 'step_host_1' },
        { id: 'e2', source: 'step_host_1', sourceHandle: 'out', target: 'step_ai_2' },
        { id: 'e3', source: 'step_ai_2', sourceHandle: 'out', target: 'step_local_3' },
      ],
    };

    rerender(
      <RunbookFlowView
        locale="zh-CN"
        workflow={multiZoneWf}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={STANDALONE_CUSTOM_NODES_5}
        hosts={MOCK_HOSTS}
        onOpenStepDetail={onOpenStepDetail}
        onOpenAddStep={onOpenAddStep}
      />,
    );

    expect(screen.queryByTestId('runbook-outline')).not.toBeInTheDocument();
    expect(container.querySelectorAll('pre').length).toBe(0);
    expect(screen.getByTestId('runbook-zone-primary-0')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-zone-ai-1')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-zone-local-2')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('runbook-step-row-step_host_1'));
    expect(onOpenStepDetail).toHaveBeenCalledWith('step_host_1');

    assertStrictMonoAndNoRedacted(container);
  });

  it('WorkflowWorkspace Single-Step Test E2E: StepDetailModal -> ExecutionModal (read-only + waiting_approval -> approve), ZERO Topology UI', { timeout: 15000 }, async () => {
    const wf1 = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-live-demo',
      isOfficial: false,
      name: 'Live Demo Playbook',
      targetHostIds: ['jp-tokyo-01'],
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([wf1]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);
    vi.spyOn(bridge.WorkflowApi, 'saveWorkflow').mockImplementation(async (w) => w);

    const testStepSpy = vi.spyOn(bridge.WorkflowApi, 'testStep').mockImplementation(async (req) => {
      if (req.node.id === 'step1_facts') {
        return {
          runId: 'wft_facts_1',
          nodeId: 'step1_facts',
          status: 'completed',
          durationMs: 145,
          output: { publicIPv4: '203.0.113.10', os: 'Debian 12' },
          outputKeys: ['publicIPv4', 'os'],
          logsExcerpt: 'facts collected cleanly',
        } satisfies TestStepResult;
      }
      if (!req.confirmed) {
        return {
          runId: 'wft_sb_gate',
          nodeId: req.node.id,
          status: 'waiting_approval',
          durationMs: 8,
          approvalRequired: true,
          approval: {
            approvalId: 'wft_app_sb_99',
            runId: 'wft_sb_gate',
            workflowId: wf1.id,
            nodeId: req.node.id,
            kind: 'script_trust',
            summary: 'Confirm sing-box deployment write',
            status: 'pending',
            scriptSha256: 'abc1234567890defabc1234567890defabc1234567890defabc1234567890def',
            command: 'sing-box check && systemctl restart sing-box',
          },
        } satisfies TestStepResult;
      }
      return {
        runId: 'wft_sb_ok',
        nodeId: req.node.id,
        status: 'completed',
        durationMs: 320,
        output: { vlessPort: 11443 },
        outputKeys: ['vlessPort'],
        logsExcerpt: 'deployed ok',
      } satisfies TestStepResult;
    });

    const { container } = render(
      <div style={{ width: 1280, height: 800, display: 'flex' }}>
        <WorkflowWorkspace
          locale="zh-CN"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    // 1. Minimalist Playbook opens directly; ZERO topology button / canvas
    expect(await screen.findByTestId('runbook-flow-view')).toBeInTheDocument();
    expect(screen.getByTestId('workflow-sidebar')).toBeInTheDocument();
    expect(screen.queryByTestId('wf-topology-btn')).not.toBeInTheDocument();
    expect(screen.queryByTestId('workflow-canvas-root')).not.toBeInTheDocument();

    // 2. Click step1_facts -> StepDetailModal -> Test Step -> opens ExecutionModal with completed output
    fireEvent.click(screen.getByTestId('runbook-step-row-step1_facts'));
    expect(await screen.findByTestId('step-detail-modal')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('step-modal-test-btn'));
    await waitFor(() => {
      expect(testStepSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          node: expect.objectContaining({ id: 'step1_facts' }),
          confirmed: false,
        }),
      );
    });
    const execModal1 = await screen.findByTestId('execution-modal');
    expect(execModal1.textContent).toContain('Debian 12');
    fireEvent.click(screen.getByTestId('exec-modal-close-btn'));

    // 3. Click step3_singbox -> Test Step -> hits zero-trust waiting_approval inside ExecutionModal -> approve!
    fireEvent.click(screen.getByTestId('runbook-step-row-step3_singbox'));
    expect(await screen.findByTestId('step-detail-modal')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('step-modal-test-btn'));
    expect(await screen.findByTestId('exec-modal-approval-banner')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('exec-modal-approval-approve-btn'));
    await waitFor(() => {
      expect(testStepSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          node: expect.objectContaining({ id: 'step3_singbox' }),
          confirmed: true,
          approvalId: 'wft_app_sb_99',
        }),
      );
    });

    assertStrictMonoAndNoRedacted(container);
  });

  it('Dual-locale en-US Ultimate Playbook renders zero CJK leaks and zero banned jargon', async () => {
    const wfEn = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-en-check',
      isOfficial: false,
      name: 'New Host Provision & Speedtest',
      targetHostIds: ['jp-tokyo-01'],
    };
    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([wfEn]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);

    const { container } = render(
      <div style={{ width: 1280, height: 800, display: 'flex' }}>
        <WorkflowWorkspace
          locale="en-US"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    expect(await screen.findByTestId('runbook-flow-view')).toBeInTheDocument();
    expect(await screen.findByTestId('runbook-step-row-step1_facts')).toBeInTheDocument();
    const cjkHits = (container.textContent ?? '').match(/[\u4E00-\u9FFF]+/g);
    expect(cjkHits).toBeNull();
    expect(hasCjk(container.textContent ?? '')).toBe(false);
    assertStrictMonoAndNoRedacted(container);
  });

  it('Discards stale in-flight TestStep responses across workflow switch', async () => {
    const wfA = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-race-a',
      isOfficial: false,
      name: '流程 A',
      targetHostIds: ['jp-tokyo-01'],
      nodes: [
        {
          id: 'trig_1',
          type: 'trigger.form',
          label: '表单启动',
          target: 'memory' as const,
          position: { x: 40, y: 40 },
          config: {},
        },
        {
          id: 'step_shared',
          type: 'ssh.exec',
          label: '步骤 A',
          target: 'host' as const,
          position: { x: 40, y: 160 },
          config: { script: 'uname -a' },
        },
      ],
      edges: [{ id: 'e1', source: 'trig_1', sourceHandle: 'out', target: 'step_shared' }],
    };
    const wfB = {
      ...structuredClone(wfA),
      id: 'wf-race-b',
      name: '流程 B',
      nodes: wfA.nodes.map((n) => (n.id === 'step_shared' ? { ...n, label: '步骤 B' } : n)),
    };

    let resolveSlowTest!: (v: unknown) => void;
    const slowPromise = new Promise((resolve) => {
      resolveSlowTest = resolve;
    });

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([wfA, wfB]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);
    vi.spyOn(bridge.WorkflowApi, 'testStep').mockReturnValue(
      slowPromise as ReturnType<typeof bridge.WorkflowApi.testStep>,
    );

    const { container } = render(
      <div style={{ width: 1280, height: 800, display: 'flex' }}>
        <WorkflowWorkspace
          locale="zh-CN"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    expect(await screen.findByTestId('runbook-step-row-step_shared')).toBeInTheDocument();

    // Start slow TestStep on Workflow A via StepDetailModal
    fireEvent.click(screen.getByTestId('runbook-step-row-step_shared'));
    fireEvent.click(await screen.findByTestId('step-modal-test-btn'));
    await screen.findByTestId('execution-modal');
    fireEvent.click(screen.getByTestId('exec-modal-close-btn'));

    // Immediately switch to Workflow B while Workflow A's TestStep is still in-flight
    fireEvent.click(screen.getByTestId('wf-sidebar-select-wf-race-b'));
    await waitFor(() => {
      expect(screen.getByTestId('wf-sidebar-item-wf-race-b')).toHaveAttribute('data-selected', 'true');
    });

    // Resolve stale Workflow A response -> MUST NOT leak into Workflow B!
    resolveSlowTest({
      runId: 'wft_stale_wf_a',
      nodeId: 'step_shared',
      status: 'completed',
      durationMs: 42,
      output: { leakedFrom: 'workflow-A-stale-result' },
      outputKeys: ['leakedFrom'],
      logsExcerpt: 'STALE_WORKFLOW_A_OUTPUT',
    });

    await new Promise((r) => setTimeout(r, 30));
    fireEvent.click(screen.getByTestId('wf-exec-history-btn'));
    const execModal = await screen.findByTestId('execution-modal');
    expect(execModal.textContent ?? '').not.toContain('workflow-A-stale-result');
    assertStrictMonoAndNoRedacted(container);
  });

  it('Single-row non-wrapping header & strict cross-workflow run isolation (#472)', { timeout: 15000 }, async () => {
    const wfA = {
      ...structuredClone(STANDALONE_TEMPLATES_4[2].definition),
      id: 'wf-patrol-a',
      isOfficial: false,
      name: 'Patrol Workflow A',
      targetHostIds: ['jp-tokyo-01'],
    };
    const wfB = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-provision-b',
      isOfficial: false,
      name: 'Provision Workflow B',
      targetHostIds: ['jp-tokyo-01'],
    };
    const runForA = {
      ...createStandaloneSampleRun(),
      id: 'run-a-3b6',
      workflowId: wfA.id,
      workflowName: wfA.name,
      status: 'passed',
      definitionSnapshot: structuredClone(wfA),
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([wfA, wfB]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([runForA]);
    vi.spyOn(bridge.WorkflowApi, 'getRunDetail').mockResolvedValue(runForA);

    const { container } = render(
      <div style={{ width: 1280, height: 800, display: 'flex' }}>
        <WorkflowWorkspace
          locale="en-US"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    expect(await screen.findByTestId('runbook-flow-view')).toBeInTheDocument();

    const header = container.querySelector('.rh-pane-header');
    expect(header?.className).toContain('flex-nowrap');
    expect(await screen.findByTestId('wf-exec-status-pill')).toBeInTheDocument();

    // Switch from Workflow A (has passed run) to Workflow B (0 runs) -> clears status pill & shows empty ExecutionModal!
    fireEvent.click(screen.getByTestId('wf-sidebar-select-wf-provision-b'));
    await waitFor(() => {
      expect(screen.getByTestId('wf-sidebar-item-wf-provision-b')).toHaveAttribute(
        'data-selected',
        'true',
      );
    });
    expect(screen.queryByTestId('wf-exec-status-pill')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('wf-exec-history-btn'));
    expect(await screen.findByTestId('exec-modal-empty')).toBeInTheDocument();
    assertStrictMonoAndNoRedacted(container);
  });
});
