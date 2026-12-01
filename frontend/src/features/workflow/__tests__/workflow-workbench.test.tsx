import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App, buildWorkflowAgentSeed } from '@/App';
import { HostsApi, LogsApi, SettingsApi, WorkflowApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_TEMPLATES_4,
  createStandaloneSampleRun,
  validateWorkflowClient,
} from '@/lib/workflow-standalone';
import type { RunDetail, StepLogDTO, WorkflowDefinition } from '@/lib/workflow-types';
import { WorkflowArtifactsPanel } from '../WorkflowArtifactsPanel';
import { WorkflowLaunchModal } from '../WorkflowLaunchModal';

function assertNoCjkInMonoElements(container: HTMLElement): void {
  const monoNodes = container.querySelectorAll('.mono, .rh-term, code, pre, kbd');
  for (const el of Array.from(monoNodes)) {
    const txt = el.textContent ?? '';
    if (hasCjk(txt)) {
      throw new Error(
        `Found CJK characters inside monospace element (${el.className || el.tagName}): ${txt}`,
      );
    }
  }
}

function assertExplicitAriaLabels(container: HTMLElement): void {
  const buttons = container.querySelectorAll('button');
  for (const btn of Array.from(buttons)) {
    const label = btn.getAttribute('aria-label') || btn.textContent?.trim() || '';
    if (!label) {
      throw new Error(`Button missing aria-label or textContent: ${btn.outerHTML}`);
    }
  }
}

describe('Workflow Ultimate Playbook, Templates, Launch Modal, Offline-QR Artifacts & Agent Handoff', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders 4 Official Templates in NewPlaybookModal, clones to v6.1 Zone Playbook, inserts step via Add Step Modal, and validates DAG cycles', async () => {
    const { container } = render(<App initialRoute="workflows" />);

    const sidebar = await screen.findByTestId('workflow-sidebar', undefined, { timeout: 5000 });
    expect(sidebar).toBeInTheDocument();
    expect(await screen.findByTestId('runbook-flow-view')).toBeInTheDocument();
    expect(await screen.findByTestId('playbook-hosts-bar')).toBeInTheDocument();
    expect(screen.queryByTestId('wf-sidebar-template-tpl-01-deploy-speedtest')).not.toBeInTheDocument();
    expect(screen.queryByTestId('wf-topology-btn')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
    expect(await screen.findByTestId('new-playbook-modal')).toBeInTheDocument();

    expect(screen.getByTestId('new-playbook-starter-tpl-01-deploy-speedtest')).toBeInTheDocument();
    expect(screen.getByTestId('new-playbook-starter-tpl-02-batch-audit-rank')).toBeInTheDocument();
    expect(screen.getByTestId('new-playbook-starter-tpl-03-cron-patrol-heal')).toBeInTheDocument();
    expect(screen.getByTestId('new-playbook-starter-tpl-04-host-inspect')).toBeInTheDocument();
    expect(STANDALONE_BLOCKS_12).toHaveLength(12);

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);

    // Clone Template 01 -> opens v6.1 zone-grouped Playbook (0 topology canvas!)
    fireEvent.click(screen.getByTestId('new-playbook-starter-tpl-01-deploy-speedtest'));
    expect(await screen.findByTestId('runbook-step-row-step4_singbox')).toBeInTheDocument();
    expect(screen.queryByTestId('workflow-canvas-root')).not.toBeInTheDocument();

    // Open bottom Add Step Modal (Modal E), search & insert ssh.exec -> immediately opens StepDetailModal
    const beforeRows = container.querySelectorAll('[data-testid^="runbook-step-row-"]').length;
    fireEvent.click(screen.getByTestId('runbook-add-step-bottom-btn'));
    const searchInput = await screen.findByTestId('inline-step-picker-search');
    fireEvent.change(searchInput, { target: { value: 'ssh.exec' } });
    fireEvent.click(await screen.findByTestId('inline-picker-atomic-ssh.exec'));
    expect(await screen.findByTestId('step-detail-modal')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('step-modal-done-btn'));

    await waitFor(() => {
      expect(container.querySelectorAll('[data-testid^="runbook-step-row-"]').length).toBe(
        beforeRows + 1,
      );
    });

    // Verify client-side DAG cycle detection remains enforced on non-AI cycles
    const cyclicDef: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      edges: [
        ...STANDALONE_TEMPLATES_4[0].definition.edges,
        { id: 'e_bad_cycle', source: 'step2_ipq', sourceHandle: 'out', target: 'step1_facts' },
      ],
    };
    const cycleReport = validateWorkflowClient(cyclicDef);
    expect(cycleReport.valid).toBe(false);
    expect((cycleReport.issues ?? []).some((i) => i.code === 'DAG_CYCLE')).toBe(true);

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);
  });

  it('WorkflowLaunchModal: renders dynamic inputsSchema fields and supports Single Run vs Multi-Set Batch Run submission', async () => {
    const hosts = await HostsApi.list();
    const tpl1 = STANDALONE_TEMPLATES_4[0].definition;
    const onLaunchSingle = vi.fn();
    const onLaunchBatch = vi.fn();
    const onOpenChange = vi.fn();

    render(
      <WorkflowLaunchModal
        open={true}
        locale="en-US"
        workflow={tpl1}
        hosts={hosts}
        defaultHostIds={[hosts[0].id]}
        onOpenChange={onOpenChange}
        onLaunchSingle={onLaunchSingle}
        onLaunchBatch={onLaunchBatch}
      />,
    );

    expect(await screen.findByTestId('workflow-launch-modal')).toBeInTheDocument();
    const sniInput = screen.getByTestId('launch-field-0-realityServer') as HTMLInputElement;
    expect(sniInput.value).toBe('www.apple.com');
    fireEvent.change(sniInput, { target: { value: 'www.cloudflare.com' } });

    fireEvent.click(screen.getByTestId('launch-submit-btn'));
    await waitFor(() => {
      expect(onLaunchSingle).toHaveBeenCalledWith(
        expect.objectContaining({
          targetHostId: hosts[0].id,
          realityServer: 'www.cloudflare.com',
          anytlsPort: 10443,
          vlessPort: 11443,
        }),
        expect.arrayContaining([hosts[0].id]),
      );
    });

    fireEvent.click(screen.getByTestId('launch-mode-batch'));
    expect(await screen.findByTestId('launch-input-set-1')).toBeInTheDocument();

    fireEvent.change(screen.getByTestId('launch-field-1-realityServer'), {
      target: { value: 'www.microsoft.com' },
    });
    fireEvent.click(screen.getByTestId('launch-submit-btn'));

    await waitFor(() => {
      expect(onLaunchBatch).toHaveBeenCalledWith([
        expect.objectContaining({ realityServer: 'www.cloudflare.com' }),
        expect.objectContaining({ realityServer: 'www.microsoft.com' }),
      ]);
    });
  });

  it('WorkflowArtifactsPanel: renders pure-JS offline SVG QR (zero CDN), url_copy, sortable metrics_table, text_file, batch switcher, resumable approval tweakFields, Rerun-from-Node, and AI rescue', async () => {
    const sampleRun = createStandaloneSampleRun();
    sampleRun.status = 'waiting_hitl';
    sampleRun.resumable = true;
    sampleRun.pendingApproval = {
      approvalId: 'appr-checkpoint-1',
      runId: sampleRun.id,
      workflowId: sampleRun.workflowId,
      nodeId: 'approve_05',
      nodeLabel: 'Confirm & Tweak Speedtest',
      kind: 'hitl.approve',
      summary: 'Confirm node config before local NIC speedtest',
      status: 'pending',
      tweakFields: [
        { key: 'listenPort', label: 'Listen Port', type: 'number', defaultValue: 443 },
        { key: 'note', label: 'Operator Note', type: 'text', defaultValue: 'ready' },
      ],
      currentValues: { listenPort: 443, note: 'ready' },
    };
    sampleRun.artifacts = [
      ...(sampleRun.artifacts ?? []),
      {
        id: 'art-108-table',
        runId: sampleRun.id,
        kind: 'metrics_table',
        title: 'Protocol Speedtest Comparison',
        value: '',
        columns: ['host', 'rttMs', 'downMbps', 'status'],
        rows: [
          { host: 'JP-Tokyo-01', rttMs: 38, downMbps: 185, status: 'PASS' },
          { host: 'SG-BGP-02', rttMs: 54, downMbps: 162, status: 'PASS' },
        ],
        nodeId: 'art_deliver',
        createdAt: sampleRun.startedAt,
      },
    ];
    sampleRun.steps = [
      ...sampleRun.steps,
      {
        id: 'step-108-fail',
        runId: sampleRun.id,
        hostId: 'jp-tokyo-01',
        nodeId: 'sftp_hub_04',
        blockType: 'sftp.render',
        status: 'failed',
        outPort: 'error',
        input: {},
        output: {},
        logsText: 'sftp upload failed: permission denied',
        errorText: 'permission denied on /etc/sing-box',
        zeroWrite: false,
        durationMs: 92,
        attempt: 1,
        startedAt: sampleRun.startedAt,
        finishedAt: sampleRun.finishedAt,
      },
    ];

    const secondRun: RunDetail = {
      ...structuredClone(sampleRun),
      id: 'run-109',
      status: 'passed',
      pendingApproval: undefined,
    };

    const onSelectRun = vi.fn();
    const onResolveApproval = vi.fn().mockResolvedValue(undefined);
    const onRerunFromNode = vi.fn();
    const onOpenAgentRescue = vi.fn();

    const { container } = render(
      <WorkflowArtifactsPanel
        locale="en-US"
        run={sampleRun}
        batchRuns={[sampleRun, secondRun]}
        onSelectRun={onSelectRun}
        onResolveApproval={onResolveApproval}
        onRerunFromNode={onRerunFromNode}
        onOpenAgentRescue={onOpenAgentRescue}
      />,
    );

    const qrImg = (await screen.findByTestId('artifact-qr-img-art-108-qr')) as HTMLImageElement;
    expect(qrImg.src.startsWith('data:image/svg+xml')).toBe(true);
    expect(qrImg.src).not.toMatch(/https?:\/\//i);

    expect(screen.getByTestId('artifact-url-art-108-url')).toBeInTheDocument();
    expect(screen.getByTestId('artifact-table-art-108-table')).toBeInTheDocument();
    expect(screen.getByTestId('artifact-file-art-108-report')).toBeInTheDocument();

    const sortBtn = screen.getByTestId('artifact-sort-art-108-table-rttMs');
    fireEvent.click(sortBtn);
    fireEvent.click(sortBtn);
    const bodyRows = within(screen.getByTestId('artifact-table-art-108-table'))
      .getAllByRole('row')
      .slice(1);
    expect(bodyRows[0].textContent).toContain('SG-BGP-02');

    expect(screen.getByTestId('workflow-batch-tabs')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('workflow-batch-tab-1'));
    expect(onSelectRun).toHaveBeenCalledWith(secondRun);

    expect(screen.getByTestId('workflow-approval-card-appr-checkpoint-1')).toBeInTheDocument();
    expect(screen.getByTestId('workflow-approval-resumable-badge')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('approval-tweak-listenPort'), { target: { value: '8443' } });
    fireEvent.change(screen.getByTestId('approval-tweak-note'), { target: { value: 'tweaked-ok' } });
    fireEvent.click(screen.getByTestId('workflow-approval-approve-btn'));
    await waitFor(() => {
      expect(onResolveApproval).toHaveBeenCalledWith(
        expect.objectContaining({
          runId: sampleRun.id,
          approvalId: 'appr-checkpoint-1',
          approve: true,
          tweakParams: expect.objectContaining({ listenPort: 8443, note: 'tweaked-ok' }),
        }),
      );
    });

    fireEvent.click(screen.getByTestId('artifacts-rerun-step4_singbox'));
    expect(onRerunFromNode).toHaveBeenCalledWith(sampleRun, 'step4_singbox');

    fireEvent.click(screen.getByTestId('artifacts-rescue-sftp_hub_04'));
    expect(onOpenAgentRescue).toHaveBeenCalledWith(
      expect.objectContaining({
        workflowId: sampleRun.workflowId,
        runId: sampleRun.id,
        nodeId: 'sftp_hub_04',
        error: 'permission denied on /etc/sing-box',
        logsExcerpt: 'sftp upload failed: permission denied',
      }),
    );

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);
  });

  it('end-to-end Workflow -> Agent Context Handoff: failed ExecutionModal injects workflow/log/host refs into AgentDrawer', { timeout: 15000 }, async () => {
    const seed = buildWorkflowAgentSeed(
      {
        hostIds: ['jp-tokyo-01'],
        prompt: 'Troubleshoot failed step',
        workflowId: 'wf-tokyo-direct',
        workflowName: 'Tokyo Deploy Flow',
        runId: 'run-999',
        nodeId: 'local_speed_06',
        nodeLabel: 'Local Speedtest',
        errorExcerpt: 'curl exit 28 timeout',
        startNewChat: true,
      },
      42,
    );
    expect(seed.startNewChat).toBe(true);
    expect(seed.hostIds).toEqual(['jp-tokyo-01']);
    expect(seed.contextRefs).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          type: 'workflow',
          id: 'workflow:wf-tokyo-direct:local_speed_06',
          path: 'wf-tokyo-direct',
          label: 'Tokyo Deploy Flow · Local Speedtest',
        }),
        expect.objectContaining({
          type: 'logs',
          id: 'workflow-log:run-999:local_speed_06',
          excerpt: 'curl exit 28 timeout',
        }),
      ]),
    );

    const failedRun = createStandaloneSampleRun();
    failedRun.status = 'failed';
    failedRun.nodeStates = {
      ...(failedRun.nodeStates ?? {}),
      step5_speed: {
        nodeId: 'step5_speed',
        status: 'failed',
        durationMs: 1450,
        error: 'local speedtest timeout on local-nic',
      },
    };
    failedRun.steps = [
      ...failedRun.steps.filter((s) => s.nodeId !== 'step5_speed'),
      {
        id: 'step-fail-local',
        runId: failedRun.id,
        hostId: 'jp-tokyo-01',
        nodeId: 'step5_speed',
        blockType: 'local.exec',
        status: 'failed',
        outPort: 'error',
        input: { concurrencyKey: 'local-nic' },
        output: { exitCode: 28 },
        logsText: 'curl: (28) Connection timed out after 1450ms',
        errorText: 'local speedtest timeout on local-nic',
        zeroWrite: true,
        durationMs: 1450,
        attempt: 1,
        startedAt: failedRun.startedAt,
        finishedAt: failedRun.finishedAt,
      },
    ];
    const targetWf: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: failedRun.workflowId,
      isOfficial: false,
      name: 'Tokyo Direct Rescue Flow',
    };
    vi.spyOn(WorkflowApi, 'listWorkflows').mockResolvedValue([targetWf]);
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([failedRun]);
    vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(failedRun);

    const { container } = render(<App initialRoute="workflows" />);
    await screen.findByTestId('runbook-flow-view', undefined, { timeout: 5000 });

    // Open ExecutionModal -> click AI rescue on failed step5_speed
    fireEvent.click(await screen.findByTestId('wf-exec-history-btn'));
    await screen.findByTestId('execution-modal');

    fireEvent.click(await screen.findByTestId('exec-modal-rescue-agent-btn'));
    const drawer = await screen.findByTestId('agent-drawer');
    expect(drawer).toBeInTheDocument();

    const contextRow = await screen.findByTestId('agent-context-row');
    expect(
      within(contextRow).getByTestId(`agent-context-capsule-workflow:${failedRun.workflowId}:step5_speed`),
    ).toBeInTheDocument();
    expect(
      within(contextRow).getByTestId(`agent-context-capsule-workflow-log:${failedRun.id}:step5_speed`),
    ).toBeInTheDocument();
    expect(within(contextRow).getByTestId('agent-context-capsule-host:jp-tokyo-01')).toBeInTheDocument();

    const composer = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    expect(composer.value).toContain('local speedtest timeout on local-nic');

    assertNoCjkInMonoElements(container);
  });

  it('supports workflow:draft_preview hot-preview Save/Undo, cross-route hydration, Cron NavRail jump, Sidebar Cron switch, and CommandPalette template jump', { timeout: 15000 }, async () => {
    const subscribers = new Set<(ev: string, data: unknown) => void>();
    const realSubscribe = LogsApi.subscribe.bind(LogsApi);
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.add(cb);
      const unsubReal = realSubscribe(cb);
      return () => {
        subscribers.delete(cb);
        unsubReal();
      };
    });

    const { container } = render(<App initialRoute="hosts" />);
    await screen.findByTestId('vps-item-jp-tokyo-01');

    // 1. Cross-route workflow:draft_preview from Hosts route jumps to Playbook with hot-preview banner
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:draft_preview', {
          summary: 'Add SFTP config render step',
          workflowId: 'wf-draft-v2',
          nodes: [
            {
              id: 'n_tr',
              type: 'trigger.form',
              label: 'Form Launch',
              target: 'memory',
              position: { x: 40, y: 80 },
              config: { inputsSchema: [] },
            },
            {
              id: 'n_sftp',
              type: 'sftp.render',
              label: 'SFTP Render',
              target: 'host',
              position: { x: 340, y: 80 },
              config: { remotePath: '/etc/sing-box/note.conf', rollbackOnFail: true },
            },
          ],
          edges: [{ id: 'e_tr_sftp', source: 'n_tr', sourceHandle: 'out', target: 'n_sftp' }],
        });
      }
    });

    expect(await screen.findByTestId('workflow-draft-preview-banner', undefined, { timeout: 5000 })).toBeInTheDocument();
    expect(await screen.findByTestId('runbook-step-row-n_sftp')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('wf-draft-undo-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('workflow-draft-preview-banner')).not.toBeInTheDocument();
    });

    // 2. Expand NavRail -> active Cron session jumps to Playbook; Sidebar Cron switch calls WorkflowApi.setCronEnabled
    fireEvent.click(screen.getByTestId('rail-hosts'));
    await screen.findByTestId('vps-item-jp-tokyo-01');
    fireEvent.click(await screen.findByRole('button', { name: /Expand navigation rail|展开导航栏/i }));
    fireEvent.click(await screen.findByTestId('rail-session-cron-wf-cron-hourly'));
    await screen.findByTestId('runbook-flow-view');

    const toggleCronSpy = vi.spyOn(WorkflowApi, 'setCronEnabled');
    const cronSwitch = await screen.findByTestId('wf-sidebar-cron-wf-cron-hourly');
    fireEvent.click(cronSwitch);
    await waitFor(() => {
      expect(toggleCronSpy).toHaveBeenCalledWith('wf-cron-hourly', '0 * * * *', false);
    });

    // 3. Open CommandPalette (Ctrl+K), search template -> clones onto Playbook
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const paletteInput = await screen.findByTestId('palette-input');
    fireEvent.change(paletteInput, { target: { value: '定时巡检' } });
    const tplItem = await screen.findByRole('button', { name: /03 · 定时巡检/i });
    fireEvent.click(tplItem);
    await screen.findByTestId('runbook-flow-view');

    // 4. Open ExecutionModal (newly cloned workflow starts with clean empty run state)
    fireEvent.click(screen.getByTestId('wf-exec-history-btn'));
    expect(await screen.findByTestId('execution-modal')).toBeInTheDocument();
    expect(screen.getByTestId('exec-modal-empty')).toBeInTheDocument();

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);
  });

  it('normalizes null steps on SSE/RPC, opens ExecutionModal from HostFlowsLogsTab with fallback, and cleans activeWorkflow on Sidebar delete', { timeout: 15000 }, async () => {
    const subscribers = new Set<(ev: string, data: unknown) => void>();
    const realSubscribe = LogsApi.subscribe.bind(LogsApi);
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.add(cb);
      const unsubReal = realSubscribe(cb);
      return () => {
        subscribers.delete(cb);
        unsubReal();
      };
    });

    const nullStepsRun = createStandaloneSampleRun();
    nullStepsRun.id = 'run-null-steps';
    nullStepsRun.steps = null as unknown as StepLogDTO[];
    const getRunDetailSpy = vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(nullStepsRun);

    // 1. Open exact Replay run from HostFlowsLogsTab -> opens ExecutionModal & handles null steps gracefully
    render(<App initialRoute="hosts" />);
    fireEvent.click(await screen.findByTestId('vps-item-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('host-tab-logs'));
    const openBtn = await screen.findByTestId('host-run-open-run-108');
    fireEvent.click(openBtn);

    const execModal = await screen.findByTestId('execution-modal', undefined, { timeout: 5000 });
    expect(execModal).toBeInTheDocument();

    await act(async () => {
      for (const h of subscribers) {
        h('workflow:run', {
          ...nullStepsRun,
          id: 'run-null-steps',
          status: 'passed',
          summary: 'SSE null-steps update ok',
          steps: null,
        });
      }
    });
    expect(screen.getByTestId('exec-modal-status-badge').textContent).toContain('已通过');

    getRunDetailSpy.mockRejectedValueOnce(new Error('transient refresh'));
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:run', { status: 'running' });
        h('workflow:run', {
          runId: 'run-null-steps',
          workflowId: nullStepsRun.workflowId,
          status: 'running',
        });
      }
    });
    expect(screen.getByTestId('exec-modal-status-badge').textContent).toContain('运行中');

    // Close modal before navigating back to Hosts
    fireEvent.click(screen.getByTestId('exec-modal-close-btn'));

    // 2. Fallback when getRunDetail rejects
    const fallbackRun = createStandaloneSampleRun();
    fallbackRun.id = 'run-fallback-99';
    fallbackRun.status = 'failed';
    vi.spyOn(WorkflowApi, 'getRunDetail').mockRejectedValue(new Error('not found'));
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([fallbackRun]);

    fireEvent.click(screen.getByTestId('rail-hosts'));
    fireEvent.click(await screen.findByTestId('vps-item-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('host-tab-logs'));
    fireEvent.click(await screen.findByTestId('host-run-open-run-108'));
    await waitFor(() => {
      expect(screen.getByTestId('exec-modal-status-badge').textContent).toContain('已失败');
    });

    // 3. Delete activeWorkflow from WorkflowSidebar requires ConfirmDialog and switches cleanly
    const wfA: WorkflowDefinition = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    wfA.id = 'wf-delete-a';
    wfA.isOfficial = false;
    const wfB: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[1].definition),
      id: 'wf-delete-b',
      name: 'Remaining Flow B',
      isOfficial: false,
      nodes: [
        {
          id: 'second_node_01',
          type: 'trigger.form',
          label: 'Second Flow Node',
          target: 'memory',
          position: { x: 40, y: 120 },
          config: { inputsSchema: [] },
        },
      ],
      edges: [],
    };
    const wfList = [wfA, wfB];
    const enSettings = defaultSettings();
    enSettings.ui.locale = 'en-US';
    vi.spyOn(SettingsApi, 'get').mockResolvedValue(enSettings);
    vi.spyOn(WorkflowApi, 'listWorkflows').mockImplementation(async () => structuredClone(wfList));
    const deleteSpy = vi.spyOn(WorkflowApi, 'deleteWorkflow').mockImplementation(async (id) => {
      const idx = wfList.findIndex((w) => w.id === id);
      if (idx >= 0) wfList.splice(idx, 1);
    });

    const { unmount } = render(<App initialRoute="workflows" />);
    fireEvent.click(await screen.findByTestId(`wf-sidebar-delete-${wfA.id}`));
    expect(await screen.findByTestId('wf-delete-confirm-dialog')).toBeInTheDocument();
    expect(deleteSpy).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('wf-delete-confirm-dialog-confirm'));
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith(wfA.id);
    });
    unmount();
  });

  it('handles partial workflow:run SSE payloads without crashing ErrorBoundary or clobbering full RunDetail (#313)', { timeout: 15000 }, async () => {
    const subscribers = new Set<(ev: string, data: unknown) => void>();
    const realSubscribe = LogsApi.subscribe.bind(LogsApi);
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.add(cb);
      const unsubReal = realSubscribe(cb);
      return () => {
        subscribers.delete(cb);
        unsubReal();
      };
    });

    const fullRun = createStandaloneSampleRun();
    fullRun.id = 'run-live-42';
    fullRun.status = 'running';
    fullRun.summary = 'Initial full run';

    const targetWf: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: fullRun.workflowId,
      isOfficial: false,
      name: 'Live SSE Target Flow',
    };
    vi.spyOn(WorkflowApi, 'listWorkflows').mockResolvedValue([targetWf]);
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([]);
    const getDetailSpy = vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(fullRun);

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('runbook-flow-view', undefined, { timeout: 5000 });

    // 1. Malformed event with neither id nor runId is ignored safely without throwing
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:run', { workflowId: fullRun.workflowId, status: 'running' });
      }
    });
    expect(screen.getByTestId('workflow-workspace')).toBeInTheDocument();

    // 2. Partial event using { runId, workflowId, status } hydrates via getRunDetail and shows status pill
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:run', {
          runId: 'run-live-42',
          workflowId: fullRun.workflowId,
          status: 'running',
        });
      }
    });
    await waitFor(() => {
      expect(getDetailSpy).toHaveBeenCalledWith('run-live-42');
      expect(screen.getByTestId('wf-exec-status-pill')).toBeInTheDocument();
    });

    // 3. Open ExecutionModal -> verify artifacts & subsequent partial update merges without wiping steps/artifacts
    fireEvent.click(screen.getByTestId('wf-exec-history-btn'));
    await screen.findByTestId('execution-modal');
    expect(screen.getByTestId('exec-artifact-url-art-108-url')).toBeInTheDocument();

    getDetailSpy.mockRejectedValueOnce(new Error('transient'));
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:run', {
          runId: 'run-live-42',
          status: 'waiting_hitl',
          summary: 'Awaiting operator approval',
        });
      }
    });
    await waitFor(() => {
      expect(screen.getByTestId('exec-modal-status-badge').textContent).toContain('等待人工确认');
    });
    expect(screen.getByTestId('exec-artifact-url-art-108-url')).toBeInTheDocument();
    expect(screen.getByTestId('exec-modal-step-step4_singbox')).toBeInTheDocument();
  });
});
