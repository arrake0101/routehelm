import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App, buildWorkflowAgentSeed } from '@/App';
import { HostsApi, LogsApi, SettingsApi, WorkflowApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_TEMPLATES_4,
  createStandaloneSampleRun,
} from '@/lib/workflow-standalone';
import type { RunDetail, StepLogDTO, WorkflowDefinition } from '@/lib/workflow-types';
import { WorkflowArtifactsPanel } from '../WorkflowArtifactsPanel';
import { WorkflowLaunchModal } from '../WorkflowLaunchModal';
import { installReactFlowJsdomMocks } from './reactflow-test-utils';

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

describe('Wave 16 Workflow Hub, React Flow Canvas, 12 Atomic Blocks, Launch Modal, Offline-QR Artifacts & Agent Handoff', () => {
  let restoreMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreMocks = installReactFlowJsdomMocks();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreMocks?.();
    restoreMocks = null;
  });

  it('renders 4 Official Templates, clones to React Flow Canvas, exposes all 12 atomic blocks across 6 categories, and validates DAG cycles', async () => {
    const { container } = render(<App initialRoute="workflows" />);

    const hub = await screen.findByTestId('workflow-hub', undefined, { timeout: 5000 });
    expect(hub).toBeInTheDocument();

    // 4 Wave 17 Official Templates visible after async load
    expect(await screen.findByTestId('wf-template-tpl-01-deploy-speedtest')).toBeInTheDocument();
    expect(screen.getByTestId('wf-template-tpl-02-batch-audit-rank')).toBeInTheDocument();
    expect(screen.getByTestId('wf-template-tpl-03-cron-patrol-heal')).toBeInTheDocument();
    expect(screen.getByTestId('wf-template-tpl-04-host-inspect')).toBeInTheDocument();

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);

    // Clone Template 01 -> jumps to React Flow Canvas + 12-Atomic Palette + 12-Node Inspector
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-01-deploy-speedtest'));
    const canvas = await screen.findByTestId('workflow-canvas-root');
    expect(canvas).toBeInTheDocument();
    expect(screen.getByTestId('workflow-palette-drawer')).toBeInTheDocument();
    expect(screen.getByTestId('workflow-authoring-inspector')).toBeInTheDocument();

    // Expand Wave 19 collapsible Core Primitives tier (defaults collapsed when official custom nodes are loaded)
    const coreToggle = screen.getByTestId('palette-core-primitives-toggle');
    expect(coreToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(coreToggle);
    expect(coreToggle).toHaveAttribute('aria-expanded', 'true');

    // Verify all 6 categories & 12 atomic blocks are present in BlockPaletteDrawer
    expect(STANDALONE_BLOCKS_12).toHaveLength(12);
    expect(screen.getByTestId('palette-cat-trigger')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-remote')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-local')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-logic')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-ai')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-output')).toBeInTheDocument();
    for (const blk of STANDALONE_BLOCKS_12) {
      expect(screen.getByTestId(`palette-block-${blk.type}`)).toBeInTheDocument();
    }

    // Search filters blocks, then clear and add ssh.exec node to canvas
    const searchInput = screen.getByTestId('workflow-palette-search');
    fireEvent.change(searchInput, { target: { value: 'local.exec' } });
    expect(screen.getByTestId('palette-block-local.exec')).toBeInTheDocument();
    expect(screen.queryByTestId('palette-block-trigger.form')).not.toBeInTheDocument();
    fireEvent.change(searchInput, { target: { value: '' } });

    const beforeNodes = canvas.querySelectorAll('[data-slot="base-node"]').length;
    fireEvent.click(screen.getByTestId('palette-add-ssh.exec'));
    await waitFor(() => {
      expect(canvas.querySelectorAll('[data-slot="base-node"]').length).toBe(beforeNodes + 1);
    });

    // Select reachable node step2_ipq, open Advanced Settings, and wire a back-edge to default non-trigger candidate step1_facts -> triggers non-AI DAG cycle alert
    fireEvent.click(screen.getByTestId('rf-node-step2_ipq'));
    await waitFor(() => {
      expect(screen.getByTestId('workflow-authoring-inspector').textContent).toContain('step2_ipq');
    });
    const advToggle = screen.getByTestId('inspector-advanced-toggle');
    if (advToggle.getAttribute('aria-expanded') !== 'true') {
      fireEvent.click(advToggle);
    }
    fireEvent.click(screen.getByTestId('inspector-add-edge-btn'));
    expect(await screen.findByTestId('workflow-error-alert')).toBeInTheDocument();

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
    // Dynamic inputsSchema fields rendered for set 0 (Wave 17 tpl-01 5-step schema)
    const sniInput = screen.getByTestId('launch-field-0-realityServer') as HTMLInputElement;
    expect(sniInput.value).toBe('www.apple.com');
    fireEvent.change(sniInput, { target: { value: 'www.cloudflare.com' } });

    // Submit Single Run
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

    // Switch to Multi-Set Batch Run (auto-creates Set #2 when only 1 set exists), customize Set #2, and launch batch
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

    // 1. Offline pure-JS SVG QR renders data:image/svg+xml (zero external CDN URL!)
    const qrImg = (await screen.findByTestId('artifact-qr-img-art-108-qr')) as HTMLImageElement;
    expect(qrImg.src.startsWith('data:image/svg+xml')).toBe(true);
    expect(qrImg.src).not.toMatch(/https?:\/\//i);

    // 2. url_copy, metrics_table (sortable!), and text_file rendered cleanly
    expect(screen.getByTestId('artifact-url-art-108-url')).toBeInTheDocument();
    expect(screen.getByTestId('artifact-table-art-108-table')).toBeInTheDocument();
    expect(screen.getByTestId('artifact-file-art-108-report')).toBeInTheDocument();

    // Sort metrics table by rttMs descending -> SG-BGP-02 (54) moves ahead of JP-Tokyo-01 (38)
    const sortBtn = screen.getByTestId('artifact-sort-art-108-table-rttMs');
    fireEvent.click(sortBtn); // asc
    fireEvent.click(sortBtn); // desc
    const bodyRows = within(screen.getByTestId('artifact-table-art-108-table'))
      .getAllByRole('row')
      .slice(1);
    expect(bodyRows[0].textContent).toContain('SG-BGP-02');

    // 3. Batch switcher tabs switch active run
    expect(screen.getByTestId('workflow-batch-tabs')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('workflow-batch-tab-1'));
    expect(onSelectRun).toHaveBeenCalledWith(secondRun);

    // 4. Resumable approval card edits tweakFields & calls resolveApproval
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

    // 5. Rerun-from-Node & AI rescue buttons emit exact callbacks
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

  it('end-to-end Workflow -> Agent Context Handoff: failed WorkflowBlockNode & WorkflowArtifactsPanel inject workflow/log/host refs into AgentDrawer and auto-open it', { timeout: 15000 }, async () => {
    // Pure helper unit assertions (including backend GetWorkflow path hydration contract)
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

    // End-to-end inside <App>: Replay failed node -> click AI rescue in WorkflowBlockNode & WorkflowArtifactsPanel -> AgentDrawer opens with context capsules & prompt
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
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([failedRun]);
    vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(failedRun);

    const { container } = render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-deploy-speedtest');

    // Open Replay view
    fireEvent.click(screen.getByTestId('wf-tab-replay'));
    await screen.findByTestId('workflow-artifacts-panel');
    await screen.findByTestId('rf-node-step5_speed');

    // 1. Trigger AI rescue directly from the failed WorkflowBlockNode on Canvas
    fireEvent.click(screen.getByTestId('node-ask-agent-btn-step5_speed'));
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

    // 2. Close drawer, then trigger AI rescue from WorkflowArtifactsPanel failed step row
    fireEvent.click(screen.getByTestId('agent-close-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('agent-drawer')).not.toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('artifacts-rescue-step5_speed'));
    expect(await screen.findByTestId('agent-drawer')).toBeInTheDocument();
    expect(
      (screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement).value,
    ).toContain('local speedtest timeout on local-nic');

    assertNoCjkInMonoElements(container);
  });

  it('supports workflow:draft_preview hot-preview Save/Undo, cross-route hydration, Cron NavRail jump, CommandPalette template jump, and Replay Inspector', { timeout: 15000 }, async () => {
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

    // 1. Cross-route workflow:draft_preview from Hosts route jumps to Workflows Canvas with hot-preview banner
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

    expect(await screen.findByTestId('workflow-draft-preview-banner')).toBeInTheDocument();
    expect(await screen.findByTestId('rf-node-n_sftp')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('wf-draft-undo-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('workflow-draft-preview-banner')).not.toBeInTheDocument();
    });

    // 2. Expand NavRail -> active Cron session jumps to Workflow Canvas; Hub Cron switch calls WorkflowApi.setCronEnabled
    fireEvent.click(screen.getByTestId('rail-hosts'));
    await screen.findByTestId('vps-item-jp-tokyo-01');
    fireEvent.click(await screen.findByRole('button', { name: /Expand navigation rail|展开导航栏/i }));
    fireEvent.click(await screen.findByTestId('rail-session-cron-wf-cron-hourly'));
    await screen.findByTestId('workflow-canvas-root');

    const toggleCronSpy = vi.spyOn(WorkflowApi, 'setCronEnabled');
    fireEvent.click(screen.getByTestId('wf-tab-hub'));
    await screen.findByTestId('wf-cron-toggle-wf-cron-hourly');
    fireEvent.click(screen.getByTestId('wf-cron-toggle-wf-cron-hourly'));
    await waitFor(() => {
      expect(toggleCronSpy).toHaveBeenCalledWith('wf-cron-hourly', '0 * * * *', false);
    });

    // 3. Open CommandPalette (Ctrl+K), search Wave 16 template -> clones onto Canvas
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const paletteInput = await screen.findByTestId('palette-input');
    fireEvent.change(paletteInput, { target: { value: '定时巡检' } });
    const tplItem = await screen.findByRole('button', { name: /03 · 定时巡检/i });
    fireEvent.click(tplItem);
    await screen.findByTestId('workflow-canvas-root');

    // 4. Switch to Replay -> switch right pane to Inspector tab -> verify step JSON & Logs tabs
    fireEvent.click(screen.getByTestId('wf-tab-replay'));
    await screen.findByTestId('workflow-artifacts-panel');
    fireEvent.click(screen.getByTestId('wf-replay-tab-inspector'));
    const replayInspector = await screen.findByTestId('workflow-replay-inspector');
    expect(replayInspector).toBeInTheDocument();
    expect(screen.getByTestId('replay-inspector-json')).toBeInTheDocument();
    fireEvent.click(within(replayInspector).getByRole('tab', { name: /Logs|日志/i }));
    expect(await screen.findByTestId('replay-inspector-logs')).toBeInTheDocument();

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);
  });

  it('normalizes null steps on SSE/RPC, opens Replay from HostFlowsLogsTab with fallback, and cleans activeWorkflow on Hub delete', { timeout: 15000 }, async () => {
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

    // 1. Open exact Replay run from HostFlowsLogsTab -> handles null steps gracefully
    render(<App initialRoute="hosts" />);
    fireEvent.click(await screen.findByTestId('vps-item-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('host-tab-logs'));
    const openBtn = await screen.findByTestId('host-run-open-run-108');
    fireEvent.click(openBtn);

    const panel = await screen.findByTestId('workflow-artifacts-panel');
    expect(panel.textContent).toContain('run-null-steps');

    // Emit SSE workflow:run update for the active run with null steps -> updates summary without crashing
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:run', {
          ...nullStepsRun,
          id: 'run-null-steps',
          summary: 'SSE null-steps update ok',
          steps: null,
        });
      }
    });
    expect(screen.getByTestId('workflow-artifacts-panel').textContent).toContain(
      'SSE null-steps update ok',
    );

    // Emit partial workflow:run SSE payload ({ runId, status } without `id` or `definitionSnapshot`) AND malformed ID-less payload (#313 P0 regression) -> zero crash, preserves existing summary/artifacts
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
    expect(screen.getByTestId('wf-tab-replay').textContent).toContain('teps');
    expect(screen.getByTestId('workflow-artifacts-panel').textContent).toContain(
      'SSE null-steps update ok',
    );

    // 2. Fallback when getRunDetail rejects
    const fallbackRun = createStandaloneSampleRun();
    fallbackRun.id = 'run-fallback-99';
    vi.spyOn(WorkflowApi, 'getRunDetail').mockRejectedValue(new Error('not found'));
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([fallbackRun]);

    fireEvent.click(screen.getByTestId('rail-hosts'));
    fireEvent.click(await screen.findByTestId('vps-item-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('host-tab-logs'));
    fireEvent.click(await screen.findByTestId('host-run-open-run-108'));
    await waitFor(() => {
      expect(screen.getByTestId('workflow-artifacts-panel').textContent).toContain('run-fallback-99');
    });

    // 3. Delete activeWorkflow from Hub requires ConfirmDialog and switches cleanly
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

    // Navigate back to Hub cleanly with our mocked list
    const { unmount } = render(<App initialRoute="workflows" />);
    fireEvent.click(await screen.findByTestId(`wf-delete-btn-${wfA.id}`));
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

    // Fresh workspace with NO prior runs (exact #313 P0 repro preconditions)
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([]);
    const getDetailSpy = vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(fullRun);

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('workflow-hub');

    // 1. Malformed event with neither id nor runId is ignored safely without throwing
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:run', { workflowId: fullRun.workflowId, status: 'running' });
      }
    });
    expect(screen.getByTestId('workflow-workspace')).toBeInTheDocument();

    // 2. Partial event using { runId, workflowId, status } hydrates via getRunDetail and renders Replay tab suffix safely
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
      expect(screen.getByTestId('wf-tab-replay').textContent).toContain('#e-42');
    });

    // 3. Subsequent partial status update merges status/summary without wiping steps or artifacts
    fireEvent.click(screen.getByTestId('wf-tab-replay'));
    await screen.findByTestId('workflow-artifacts-panel');
    expect(screen.getByTestId('artifact-url-art-108-url')).toBeInTheDocument();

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
      expect(screen.getByTestId('workflow-artifacts-panel').textContent).toContain(
        'Awaiting operator approval',
      );
    });
    expect(screen.getByTestId('artifact-url-art-108-url')).toBeInTheDocument();
    expect(screen.getByTestId('artifacts-step-step4_singbox')).toBeInTheDocument();
  });
});
