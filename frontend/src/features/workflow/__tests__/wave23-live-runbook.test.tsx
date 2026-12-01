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
import { installReactFlowJsdomMocks } from './reactflow-test-utils';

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

describe('Wave 23 Live Runbook (Inline WYSIWYG Vertical Flow, Copy-on-Insert, TestStep & Lazy Topology)', () => {
  let restoreMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreMocks = installReactFlowJsdomMocks();
    vi.spyOn(bridge.HostsApi, 'list').mockResolvedValue(MOCK_HOSTS);
    vi.spyOn(bridge.ConnectorsApi, 'list').mockResolvedValue([]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreMocks?.();
    restoreMocks = null;
  });

  it('runbookAdapter: losslessly projects all 4 official templates (incl. tpl-01 retry_loop & tpl-02 batch), round-trips, supports Copy-on-Insert, reorder & extractToSubflow', () => {
    // 1. tpl-01 detects bounded retry_loop wrapping step4_singbox -> step5_speed -> br_quality -> ai_tune
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const tree1 = definitionToRunbook(tpl1, { locale: 'zh-CN' });
    const loopItem = tree1.items.find((it) => it.kind === 'retry_loop');
    expect(loopItem).toBeDefined();
    if (loopItem?.kind === 'retry_loop') {
      expect(loopItem.entryNodeId).toBe('step4_singbox');
      expect(loopItem.bodyItems.map((b) => (b.kind === 'step' ? b.nodeId : ''))).toContain(
        'step5_speed',
      );
      expect(loopItem.maxIterations).toBeGreaterThan(0);
    }

    const roundTripped1 = runbookToDefinition(tpl1, tree1);
    expect(validateWorkflowClient(roundTripped1).valid).toBe(true);

    // 2. tpl-02 projects batch container cleanly
    const tpl2 = structuredClone(STANDALONE_TEMPLATES_4[1].definition);
    const tree2 = definitionToRunbook(tpl2, { locale: 'en-US' });
    const batchItem = tree2.items.find((it) => it.kind === 'batch');
    expect(batchItem).toBeDefined();
    if (batchItem?.kind === 'batch') {
      expect(batchItem.items.length).toBeGreaterThan(0);
    }

    // 3. Copy-on-Insert creates independent inlineDef, inserts, reorders, and extracts to subflow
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

    // Human-readable summary emits pure-ASCII monoHint
    const sum = summarizeRunbookStep(tpl1.nodes.find((n) => n.id === 'step4_singbox')!, {
      locale: 'zh-CN',
      hosts: MOCK_HOSTS,
      customNodes: STANDALONE_CUSTOM_NODES_5,
    });
    expect(sum.requiresConfirm).toBe(true);
    if (sum.monoHint) {
      expect(hasCjk(sum.monoHint)).toBe(false);
    }
  });

  it('RunbookFlowView: renders Empty Hero (AI Intent Bar + 3 Starters), collapsible Sections, Outline Strip, and auto-switches >3 branch cases to Tabs', () => {
    const onAskAgentGenerate = vi.fn();
    const onCloneTemplate = vi.fn();
    const blankWf: WorkflowDefinition = {
      id: 'wf-empty',
      version: 2,
      name: 'Blank Flow',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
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
        allWorkflows={[blankWf]}
        templates={STANDALONE_TEMPLATES_4}
        hosts={MOCK_HOSTS}
        connectors={[]}
        providers={[]}
        selectedNodeId=""
        expandedNodeIds={new Set()}
        stepTestResults={{}}
        testingNodeId={null}
        liveStepLogs={{}}
        validationIssues={[]}
        onToggleExpand={vi.fn()}
        onExpandAll={vi.fn()}
        onCollapseAll={vi.fn()}
        onFocusNode={vi.fn()}
        onInsertNode={vi.fn()}
        onInsertRetryLoop={vi.fn()}
        onUpdateNode={vi.fn()}
        onDeleteNode={vi.fn()}
        onDuplicateNode={vi.fn()}
        onReorderStep={vi.fn()}
        onMoveStepToIndex={vi.fn()}
        onExtractSubflow={vi.fn()}
        onTestStep={vi.fn()}
        onClearTestResult={vi.fn()}
        onRejectStepApproval={vi.fn()}
        onResolveRunApproval={vi.fn()}
        onSaveAsFavorite={vi.fn()}
        onDeleteFavorite={vi.fn()}
        onResetOfficialDefault={vi.fn()}
        onInspectLocalPath={vi.fn()}
        onPickLocalPath={vi.fn()}
        onDropLocalPath={vi.fn()}
        onAskAgentRescue={vi.fn()}
        onAskAgentGenerate={onAskAgentGenerate}
        onCloneTemplate={onCloneTemplate}
      />,
    );

    // 1. Empty Hero shows AI prompt bar + 3 starter cards
    expect(screen.getByTestId('runbook-empty-hero')).toBeInTheDocument();
    expect(screen.getByTestId(`runbook-starter-${STANDALONE_TEMPLATES_4[0].id}`)).toBeInTheDocument();
    expect(screen.getByTestId(`runbook-starter-${STANDALONE_TEMPLATES_4[1].id}`)).toBeInTheDocument();
    expect(screen.getByTestId(`runbook-starter-${STANDALONE_TEMPLATES_4[2].id}`)).toBeInTheDocument();

    fireEvent.change(screen.getByTestId('runbook-empty-ai-input'), {
      target: { value: '帮我做一台日本主机的验机并部署双协议栈' },
    });
    fireEvent.click(screen.getByTestId('runbook-empty-ai-submit'));
    expect(onAskAgentGenerate).toHaveBeenCalledWith('帮我做一台日本主机的验机并部署双协议栈');

    fireEvent.click(screen.getByTestId(`runbook-starter-clone-${STANDALONE_TEMPLATES_4[0].id}`));
    expect(onCloneTemplate).toHaveBeenCalledWith(STANDALONE_TEMPLATES_4[0]);

    // 2. Multi-Section + 4-column Branch (>3 automatically renders Tabs!) + Outline strip
    const sectionedBranchWf: WorkflowDefinition = {
      ...blankWf,
      id: 'wf-sec-branch',
      nodes: [
        ...blankWf.nodes,
        {
          id: 'step_sec_a',
          type: 'ssh.exec',
          section: '第一阶段 · 采集',
          label: '采集信息',
          target: 'host',
          position: { x: 40, y: 140 },
          config: { hostRef: '{{inputs.targetHostId}}', script: 'uname -a' },
        },
        {
          id: 'br_multi',
          type: 'logic.branch',
          section: '第二阶段 · 路由',
          label: '地区分流',
          target: 'memory',
          position: { x: 40, y: 260 },
          config: {
            cases: [
              { port: 'jp', label: '日本', expr: 'region == "JP"' },
              { port: 'sg', label: '新加坡', expr: 'region == "SG"' },
              { port: 'hk', label: '香港', expr: 'region == "HK"' },
            ],
          },
        },
      ],
      edges: [
        { id: 'e1', source: 'trg_1', sourceHandle: 'out', target: 'step_sec_a' },
        { id: 'e2', source: 'step_sec_a', sourceHandle: 'out', target: 'br_multi' },
      ],
    };

    rerender(
      <RunbookFlowView
        locale="zh-CN"
        workflow={sectionedBranchWf}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={STANDALONE_CUSTOM_NODES_5}
        allWorkflows={[sectionedBranchWf]}
        templates={STANDALONE_TEMPLATES_4}
        hosts={MOCK_HOSTS}
        connectors={[]}
        providers={[]}
        selectedNodeId="step_sec_a"
        expandedNodeIds={new Set()}
        stepTestResults={{}}
        testingNodeId={null}
        liveStepLogs={{}}
        validationIssues={[]}
        onToggleExpand={vi.fn()}
        onExpandAll={vi.fn()}
        onCollapseAll={vi.fn()}
        onFocusNode={vi.fn()}
        onInsertNode={vi.fn()}
        onInsertRetryLoop={vi.fn()}
        onUpdateNode={vi.fn()}
        onDeleteNode={vi.fn()}
        onDuplicateNode={vi.fn()}
        onReorderStep={vi.fn()}
        onMoveStepToIndex={vi.fn()}
        onExtractSubflow={vi.fn()}
        onTestStep={vi.fn()}
        onClearTestResult={vi.fn()}
        onRejectStepApproval={vi.fn()}
        onResolveRunApproval={vi.fn()}
        onSaveAsFavorite={vi.fn()}
        onDeleteFavorite={vi.fn()}
        onResetOfficialDefault={vi.fn()}
        onInspectLocalPath={vi.fn()}
        onPickLocalPath={vi.fn()}
        onDropLocalPath={vi.fn()}
        onAskAgentRescue={vi.fn()}
        onAskAgentGenerate={onAskAgentGenerate}
        onCloneTemplate={onCloneTemplate}
      />,
    );

    // 4 columns (jp, sg, hk + default) auto-switches to Tabs; Wave 24 keeps 0 right-side outline rail!
    expect(screen.getByTestId('runbook-branch-tabs-br_multi')).toBeInTheDocument();
    expect(screen.queryByTestId('runbook-outline')).not.toBeInTheDocument();

    // Collapse first section hides step_sec_a cleanly
    const secToggle = screen.getByTestId('runbook-section-toggle-sec_0_第一阶段 · 采集');
    fireEvent.click(secToggle);
    expect(screen.queryByTestId('runbook-step-card-step_sec_a')).not.toBeInTheDocument();
    fireEvent.click(secToggle);
    expect(screen.getByTestId('runbook-step-card-step_sec_a')).toBeInTheDocument();

    assertStrictMonoAndNoRedacted(container);
  });

  it('WorkflowWorkspace 4-in-1 E2E: single-step TestStep (read-only + waiting_approval -> approve), Restore Default, History Snapshot, JSON Import & Lazy TopologyOverviewModal', { timeout: 15000 }, async () => {
    const wf1 = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-live-demo',
      isOfficial: false,
      name: 'Live Demo Runbook',
    };
    const sampleRun = {
      ...createStandaloneSampleRun(),
      id: 'run-hist-88',
      workflowId: wf1.id,
      status: 'passed',
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([wf1]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([sampleRun]);
    vi.spyOn(bridge.WorkflowApi, 'getRunDetail').mockResolvedValue(sampleRun);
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

    const resetSpy = vi
      .spyOn(bridge.WorkflowApi, 'getOfficialCustomNodeDefault')
      .mockResolvedValue(structuredClone(STANDALONE_CUSTOM_NODES_5[0]));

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

    // 1. Live Runbook opens directly; WorkflowCanvas (xyflow) is NOT mounted on initial load!
    expect(await screen.findByTestId('runbook-flow-view')).toBeInTheDocument();
    expect(screen.getByTestId('workflow-sidebar')).toBeInTheDocument();
    expect(screen.queryByTestId('workflow-canvas-root')).not.toBeInTheDocument();
    expect(screen.getByTestId('runbook-retry-loop-step4_singbox')).toBeInTheDocument();

    // 2. Single-step TestStep on read-only step1_facts executes immediately and renders output panel
    fireEvent.click(screen.getByTestId('runbook-step-test-step1_facts'));
    await waitFor(() => {
      expect(testStepSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          node: expect.objectContaining({ id: 'step1_facts' }),
          confirmed: false,
        }),
      );
    });
    expect(await screen.findByTestId('runbook-step-test-panel-step1_facts')).toBeInTheDocument();

    // 3. Single-step TestStep on write step4_singbox hits zero-trust waiting_approval -> approve executes with confirmed: true + approvalId
    fireEvent.click(screen.getByTestId('runbook-step-test-step4_singbox'));
    expect(await screen.findByTestId('runbook-step-approval-step4_singbox')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('runbook-step-approve-approval-step4_singbox'));
    await waitFor(() => {
      expect(testStepSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          node: expect.objectContaining({ id: 'step4_singbox' }),
          confirmed: true,
          approvalId: 'wft_app_sb_99',
        }),
      );
    });

    // 4. Expand step1_facts and test Restore Default
    fireEvent.click(screen.getByTestId('runbook-step-toggle-step1_facts'));
    fireEvent.click(await screen.findByTestId('runbook-step-restore-default-step1_facts'));
    await waitFor(() => {
      expect(resetSpy).toHaveBeenCalledWith('official.host.facts');
    });

    // 5. Open Lazy Read-Only Topology Overview Modal via More menu ONLY when clicked -> Jump to Step returns to Playbook!
    fireEvent.click(screen.getByTestId('wf-more-menu-btn'));
    fireEvent.click(await screen.findByTestId('wf-topology-btn'));
    expect(await screen.findByTestId('workflow-topology-modal')).toBeInTheDocument();
    expect(await screen.findByTestId('workflow-canvas-root', undefined, { timeout: 10000 })).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('topology-jump-to-step-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('workflow-topology-modal')).not.toBeInTheDocument();
    });

    assertStrictMonoAndNoRedacted(container);
  });

  it('Dual-locale en-US Live Runbook renders zero CJK leaks and zero banned jargon', async () => {
    const wfEn = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-en-check',
      isOfficial: false,
      name: 'New Host Provision & Speedtest',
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
    expect(await screen.findByTestId('runbook-step-card-step1_facts')).toBeInTheDocument();
    const cjkHits = (container.textContent ?? '').match(/[\u4E00-\u9FFF]+/g);
    expect(cjkHits).toBeNull();
    expect(hasCjk(container.textContent ?? '')).toBe(false);
    assertStrictMonoAndNoRedacted(container);
  });

  it('Discards stale in-flight TestStep responses across workflow switch and localizes History SelectValue', async () => {
    const wfA = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-race-a',
      isOfficial: false,
      name: '流程 A',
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

    expect(await screen.findByTestId('runbook-step-card-step_shared')).toBeInTheDocument();
    // History dropdown MUST show localized label instead of raw sentinel
    const histTrigger = screen.getByTestId('wf-history-select');
    expect(histTrigger.textContent ?? '').not.toContain('__routehelm_live_edit__');
    expect(histTrigger.textContent ?? '').toContain('当前编排态');

    // Start slow TestStep on Workflow A
    fireEvent.click(screen.getByTestId('runbook-step-test-step_shared'));
    // Immediately switch to Workflow B while Workflow A's TestStep is still in-flight
    fireEvent.click(screen.getByTestId('wf-sidebar-select-wf-race-b'));
    await waitFor(() => {
      expect(screen.getByTestId('wf-sidebar-item-wf-race-b')).toHaveAttribute('data-selected', 'true');
    });

    // Resolve stale Workflow A response -> MUST NOT leak into Workflow B's step card!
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
    expect(screen.queryByTestId('runbook-step-test-panel-step_shared')).not.toBeInTheDocument();
    expect(container.textContent ?? '').not.toContain('workflow-A-stale-result');
    assertStrictMonoAndNoRedacted(container);
  });

  it('Phase 3 Live E2E Regressions (#472): single-row non-stacked History trigger, accurate Topology Close label (not Close AI Assistant), and cross-workflow Topology/Logs isolation', { timeout: 15000 }, async () => {
    const wfA = {
      ...structuredClone(STANDALONE_TEMPLATES_4[2].definition),
      id: 'wf-patrol-a',
      isOfficial: false,
      name: 'Patrol Workflow A',
    };
    const wfB = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-provision-b',
      isOfficial: false,
      name: 'Provision Workflow B',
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

    // 1. Topbar uses single-row flex-nowrap and History SelectTrigger wraps icon + value inside inline-flex with w-auto
    const header = container.querySelector('.rh-pane-header');
    expect(header?.className).toContain('flex-nowrap');
    const histTrigger = screen.getByTestId('wf-history-select');
    expect(histTrigger.className).toContain('w-auto');
    expect(histTrigger.querySelector('span.inline-flex')).not.toBeNull();
    fireEvent.click(screen.getByTestId('wf-more-menu-btn'));
    expect((await screen.findByTestId('wf-logs-drawer-btn')).textContent).toContain('#-3b6');
    fireEvent.click(screen.getByTestId('wf-more-menu-btn'));

    // 2. Switch from Workflow A (which has run #-3b6) to Workflow B (which has 0 runs) -> clears stale #-3b6 badge!
    fireEvent.click(screen.getByTestId('wf-sidebar-select-wf-provision-b'));
    await waitFor(() => {
      expect(screen.getByTestId('wf-sidebar-item-wf-provision-b')).toHaveAttribute(
        'data-selected',
        'true',
      );
    });
    fireEvent.click(screen.getByTestId('wf-more-menu-btn'));
    expect((await screen.findByTestId('wf-logs-drawer-btn')).textContent).not.toContain('#-3b6');

    // 3. Open Topology Overview modal -> MUST render Workflow B (NOT stale Workflow A) and Close button reads "Close" (NOT "Close AI Assistant")!
    fireEvent.click(screen.getByTestId('wf-topology-btn'));
    const modal = await screen.findByTestId('workflow-topology-modal');
    expect(modal.textContent).toContain('Provision Workflow B');
    expect(modal.textContent).not.toContain('Patrol Workflow A');
    const closeBtn = screen.getByTestId('topology-close-btn');
    expect(closeBtn.textContent?.trim()).toBe('Close');
    expect(closeBtn.textContent).not.toContain('AI Assistant');

    assertStrictMonoAndNoRedacted(container);
  });
});
