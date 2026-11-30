import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { HostsApi, LogsApi, SettingsApi, WorkflowApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';
import { STANDALONE_BLOCKS_27, createStandaloneSampleRun } from '@/lib/workflow-standalone';
import type { StepLogDTO } from '@/lib/workflow-types';

function assertNoCjkInMonoElements(container: HTMLElement): void {
  const monoNodes = container.querySelectorAll('.mono, .rh-term, code, pre');
  for (const el of Array.from(monoNodes)) {
    const txt = el.textContent ?? '';
    if (hasCjk(txt)) {
      throw new Error(`Found CJK characters inside monospace element (${el.className || el.tagName}): ${txt}`);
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

describe('Wave 4 Workflow Hub, Canvas, 27 Blocks, Inspector, Replay & Cross-Feature Seams', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders 5 Official Templates, clones to Canvas, exposes all 27 blocks in 6 categories, and validates DAG', async () => {
    const { container } = render(<App initialRoute="workflows" />);

    const hub = await screen.findByTestId('workflow-hub');
    expect(hub).toBeInTheDocument();

    // 5 Official Templates visible after async load
    expect(await screen.findByTestId('wf-template-tpl-01-new-vps-audit')).toBeInTheDocument();
    expect(screen.getByTestId('wf-template-tpl-02-direct-proxy')).toBeInTheDocument();
    expect(screen.getByTestId('wf-template-tpl-03-unlock-landing')).toBeInTheDocument();
    expect(screen.getByTestId('wf-template-tpl-04-linux-harden')).toBeInTheDocument();
    expect(screen.getByTestId('wf-template-tpl-05-cron-log-agent')).toBeInTheDocument();

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);

    // Clone Template 01 -> jumps to Canvas view with 3-part node cards + Palette + Inspector
    fireEvent.click(screen.getByTestId('wf-clone-btn-tpl-01-new-vps-audit'));
    const canvas = await screen.findByTestId('workflow-canvas');
    expect(canvas).toBeInTheDocument();
    expect(screen.getByTestId('workflow-palette-drawer')).toBeInTheDocument();
    expect(screen.getByTestId('workflow-authoring-inspector')).toBeInTheDocument();

    // Verify all 6 categories & 27 blocks are present in BlockPaletteDrawer
    expect(STANDALONE_BLOCKS_27).toHaveLength(27);
    expect(screen.getByTestId('palette-cat-trigger')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-scope')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-inspect')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-gate')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-action')).toBeInTheDocument();
    expect(screen.getByTestId('palette-cat-agent')).toBeInTheDocument();
    for (const blk of STANDALONE_BLOCKS_27) {
      expect(screen.getByTestId(`palette-block-${blk.type}`)).toBeInTheDocument();
    }

    // Search filters blocks, then clear and add gate.if_switch node to canvas
    const searchInput = screen.getByTestId('workflow-palette-search');
    fireEvent.change(searchInput, { target: { value: 'sing-box' } });
    expect(screen.getByTestId('palette-block-action.protocol_deploy')).toBeInTheDocument();
    expect(screen.queryByTestId('palette-block-trigger.manual')).not.toBeInTheDocument();
    fireEvent.change(searchInput, { target: { value: '' } });

    const beforeNodes = canvas.querySelectorAll('[data-testid^="wf-node-"]').length;
    fireEvent.click(screen.getByTestId('palette-add-gate.if_switch'));
    await waitFor(() => {
      expect(canvas.querySelectorAll('[data-testid^="wf-node-"]').length).toBe(beforeNodes + 1);
    });

    // Adding a back-edge from the new gate node to trigger_01 triggers DAG cycle validation alert
    fireEvent.click(screen.getByTestId('inspector-add-edge-btn'));
    await screen.findByTestId('workflow-validation-alert');
    expect(screen.getByTestId('workflow-error-alert')).toBeInTheDocument();

    // Zoom controls work cleanly
    fireEvent.click(screen.getByTestId('wf-zoom-in-btn'));
    expect(screen.getByTestId('wf-zoom-label').textContent).toBe('125%');
    fireEvent.click(screen.getByTestId('wf-canvas-fit-btn'));
    expect(screen.getByTestId('wf-zoom-label').textContent).toBe('100%');

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);
  });

  it('supports workflow:draft_preview hot-preview Save/Undo banner and Replay Matrix + retry + Vault-redacted mono invariant', async () => {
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

    const sampleRun = createStandaloneSampleRun();
    sampleRun.status = 'failed';
    sampleRun.hostStates['sg-bgp-02'] = {
      ...sampleRun.hostStates['sg-bgp-02'],
      status: 'fail',
      error: 'sing-box verify timeout',
      summary: 'Stage 2 rollout FAILED: E2E timeout',
    };
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([sampleRun]);
    vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(sampleRun);
    vi.spyOn(WorkflowApi, 'retryRunHost').mockResolvedValue({
      ...sampleRun,
      status: 'passed',
      hostStates: {
        ...sampleRun.hostStates,
        'sg-bgp-02': {
          ...sampleRun.hostStates['sg-bgp-02'],
          status: 'pass',
          error: undefined,
          summary: 'Single-host retry PASS',
        },
      },
    });

    const { container } = render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');

    // Switch to Canvas
    fireEvent.click(screen.getByTestId('wf-tab-canvas'));
    await screen.findByTestId('workflow-canvas');
    const initialNodesCount = screen
      .getByTestId('workflow-canvas')
      .querySelectorAll('[data-testid^="wf-node-"]').length;

    // Emit Agent workflow:draft_preview event across all subscribers (App + WorkflowWorkspace)
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:draft_preview', {
          summary: 'Add SFTP config render step',
          workflowId: 'wf-draft-test',
          nodes: [
            {
              id: 'n_tr',
              blockType: 'trigger.manual',
              title: 'Manual Trigger',
              posX: 40,
              posY: 80,
              params: {},
            },
            {
              id: 'n_sub',
              blockType: 'action.sftp_render',
              title: 'SFTP Render',
              posX: 300,
              posY: 80,
              params: { remotePath: '/etc/sing-box/note.conf', createBackup: true },
            },
          ],
          edges: [{ id: 'e_tr_sub', fromNodeId: 'n_tr', fromPort: 'pass', toNodeId: 'n_sub' }],
        });
      }
    });

    const banner = await screen.findByTestId('workflow-draft-preview-banner');
    expect(banner).toBeInTheDocument();
    expect(screen.getByTestId('wf-node-n_sub')).toBeInTheDocument();

    // Undo restores original workflow nodes cleanly
    fireEvent.click(screen.getByTestId('wf-draft-undo-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('workflow-draft-preview-banner')).not.toBeInTheDocument();
      expect(
        screen.getByTestId('workflow-canvas').querySelectorAll('[data-testid^="wf-node-"]').length,
      ).toBe(initialNodesCount);
    });

    // Switch to Replay View -> shows Canary Stage 1 PASS & Stage 2 FAIL + single-host retry + per-host mono pills
    fireEvent.click(screen.getByTestId('wf-tab-replay'));
    const replayInspector = await screen.findByTestId('workflow-replay-inspector');
    expect(replayInspector).toBeInTheDocument();
    expect(replayInspector.textContent).toMatch(/Vault|脱敏/);

    const row1 = await screen.findByTestId('replay-host-row-jp-tokyo-01');
    expect(row1.textContent).toContain('PASS');
    const row2 = await screen.findByTestId('replay-host-row-sg-bgp-02');
    expect(row2.textContent).toContain('FAIL');

    fireEvent.click(screen.getByTestId('replay-retry-host-sg-bgp-02'));
    await waitFor(() => {
      expect(screen.getByTestId('replay-host-row-sg-bgp-02').textContent).toContain('PASS');
    });

    // Per-host replay pills and ASCII-only mono logs
    fireEvent.click(screen.getByTestId('replay-host-pill-sg-bgp-02'));
    fireEvent.click(within(replayInspector).getByRole('tab', { name: /Logs|日志/i }));
    await screen.findByTestId('replay-inspector-logs');

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);
  });

  it('wires Cron NavRail session jump, VPS batch -> Workflow, CommandPalette template jump, and Workflow -> AgentDrawer context', async () => {
    const { container } = render(<App initialRoute="hosts" />);

    // 1. Expand NavRail -> active Cron session from standalone seed is visible and navigates to Workflow Canvas
    fireEvent.click(await screen.findByRole('button', { name: /Expand navigation rail|展开导航栏/i }));
    const cronSess = await screen.findByTestId('rail-session-cron-wf-cron-hourly');
    fireEvent.click(cronSess);
    await screen.findByTestId('workflow-canvas');

    // 2. Toggle Cron switch on Hub triggers WorkflowApi.setCronEnabled
    const toggleCronSpy = vi.spyOn(WorkflowApi, 'setCronEnabled');
    fireEvent.click(screen.getByTestId('wf-tab-hub'));
    await screen.findByTestId('wf-cron-toggle-wf-cron-hourly');
    fireEvent.click(screen.getByTestId('wf-cron-toggle-wf-cron-hourly'));
    await waitFor(() => {
      expect(toggleCronSpy).toHaveBeenCalledWith('wf-cron-hourly', '0 * * * *', false);
    });

    // 3. Switch to Hosts -> select 2 hosts via checkboxes -> click batch-workflow-btn -> jumps to Workflow Hub
    fireEvent.click(screen.getByTestId('rail-hosts'));
    const check1 = await screen.findByTestId('vps-check-jp-tokyo-01');
    const check2 = await screen.findByTestId('vps-check-sg-bgp-02');
    fireEvent.click(check1);
    fireEvent.click(check2);
    fireEvent.click(await screen.findByTestId('batch-workflow-btn'));
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');

    // 4. Open CommandPalette (Ctrl+K), search tpl-04 / BBR, select -> clones Template 04 onto Canvas
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const paletteInput = await screen.findByTestId('palette-input');
    fireEvent.change(paletteInput, { target: { value: 'BBR' } });
    const tplItem = await screen.findByRole('button', { name: /04 · 通用 Linux/i });
    fireEvent.click(tplItem);
    await screen.findByTestId('workflow-canvas');

    // 5. Click Ask Agent from Workflow toolbar -> opens AgentDrawer with @workflow context capsule
    fireEvent.click(screen.getByTestId('wf-ask-agent-btn'));
    const drawer = await screen.findByTestId('agent-drawer');
    expect(drawer).toBeInTheDocument();
    expect(screen.getByTestId('agent-context-row').textContent).toContain('@');

    assertNoCjkInMonoElements(container);
    assertExplicitAriaLabels(container);
  });

  it('normalizes null steps on SSE/RPC without crashing Replay Inspector', { timeout: 15000 }, async () => {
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
    vi.spyOn(WorkflowApi, 'runWorkflow').mockResolvedValue(nullStepsRun);

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');

    fireEvent.click(screen.getByTestId('wf-tab-canvas'));
    await screen.findByTestId('workflow-canvas');
    fireEvent.click(screen.getByTestId('wf-run-canary-btn'));

    const matrix = await screen.findByTestId('workflow-replay-matrix');
    expect(matrix.textContent).toContain('run-null-steps');
    const inspector = await screen.findByTestId('workflow-replay-inspector');
    fireEvent.click(within(inspector).getByRole('tab', { name: /Logs|日志/i }));
    expect(await screen.findByTestId('replay-inspector-logs')).toBeInTheDocument();

    await act(async () => {
      for (const h of subscribers) {
        h('workflow:run_updated', { ...nullStepsRun, id: 'run-sse-null', steps: null });
      }
    });
    expect(screen.getByTestId('workflow-replay-matrix').textContent).toContain('run-sse-null');
  });

  it('hydrates cross-route workflow:draft_preview on mount from hosts and clears stale draft on remount', { timeout: 15000 }, async () => {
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

    render(<App initialRoute="hosts" />);
    await screen.findByTestId('vps-item-jp-tokyo-01');

    await act(async () => {
      for (const h of subscribers) {
        h('workflow:draft_preview', {
          summary: 'Cross-route draft preview',
          nodes: [
            {
              id: 'n_tr',
              blockType: 'trigger.manual',
              title: 'Manual Trigger',
              posX: 40,
              posY: 80,
              params: {},
            },
            {
              id: 'n_cross',
              blockType: 'inspect.hostfacts',
              title: 'Cross Inspect',
              posX: 280,
              posY: 80,
              params: {},
            },
          ],
          edges: [{ id: 'e_1', fromNodeId: 'n_tr', fromPort: 'pass', toNodeId: 'n_cross' }],
        });
      }
    });

    expect(await screen.findByTestId('workflow-draft-preview-banner')).toBeInTheDocument();
    expect(await screen.findByTestId('wf-node-n_cross')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('wf-draft-undo-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('workflow-draft-preview-banner')).not.toBeInTheDocument();
    });

    // Navigate away and back -> stale draft must not replay
    fireEvent.click(screen.getByTestId('rail-hosts'));
    await screen.findByTestId('vps-item-jp-tokyo-01');
    fireEvent.click(screen.getByTestId('rail-workflows'));
    await screen.findByTestId('workflow-workspace');
    expect(screen.queryByTestId('workflow-draft-preview-banner')).not.toBeInTheDocument();
  });

  it('opens exact Replay run from HostFlowsLogsTab and falls back to workflowId if getRunDetail rejects', { timeout: 15000 }, async () => {
    render(<App initialRoute="hosts" />);
    fireEvent.click(await screen.findByTestId('vps-item-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('host-tab-logs'));

    const openBtn = await screen.findByTestId('host-run-open-run-108');
    expect(openBtn.getAttribute('aria-label')).toMatch(/Open Replay|查看回放/);
    expect(openBtn.getAttribute('aria-label')).not.toContain('workflow.runs.openReplay');

    fireEvent.click(openBtn);
    const matrix = await screen.findByTestId('workflow-replay-matrix');
    expect(matrix.textContent).toContain('run-108');
    expect(screen.getByTestId('replay-host-row-jp-tokyo-01')).toBeInTheDocument();
    expect(screen.getByTestId('replay-host-row-sg-bgp-02')).toBeInTheDocument();

    // Test fallback when getRunDetail rejects
    const fallbackRun = createStandaloneSampleRun();
    fallbackRun.id = 'run-fallback-99';
    vi.spyOn(WorkflowApi, 'getRunDetail').mockRejectedValue(new Error('not found'));
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([fallbackRun]);

    fireEvent.click(screen.getByTestId('rail-hosts'));
    fireEvent.click(await screen.findByTestId('vps-item-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('host-tab-logs'));
    fireEvent.click(await screen.findByTestId('host-run-open-run-108'));

    await waitFor(() => {
      expect(screen.getByTestId('workflow-replay-matrix').textContent).toContain('run-fallback-99');
    });
  });

  it('supports Replay Mode Node Selector in Canvas and NodeInspector across multi-step hosts', { timeout: 15000 }, async () => {
    const sampleRun = createStandaloneSampleRun();
    sampleRun.definitionSnapshot = {
      id: 'wf-multi-step',
      name: 'Multi Step Replay',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        { id: 'trigger_01', blockType: 'trigger.manual', title: 'Trigger', posX: 0, posY: 0 },
        { id: 'inspect_02', blockType: 'inspect.hostfacts', title: 'HostFacts', posX: 200, posY: 0 },
        { id: 'deploy_05', blockType: 'action.protocol_deploy', title: 'Deploy', posX: 400, posY: 0 },
      ],
      edges: [
        { id: 'e1', fromNodeId: 'trigger_01', fromPort: 'pass', toNodeId: 'inspect_02' },
        { id: 'e2', fromNodeId: 'inspect_02', fromPort: 'pass', toNodeId: 'deploy_05' },
      ],
    };
    sampleRun.steps = [
      {
        id: 'st-t-jp',
        runId: sampleRun.id,
        hostId: 'jp-tokyo-01',
        nodeId: 'trigger_01',
        blockType: 'trigger.manual',
        status: 'pass',
        outPort: 'pass',
        input: { source: 'manual' },
        output: { triggered: true },
        logsText: 'trigger_01 ok on jp',
        zeroWrite: true,
        durationMs: 5,
        attempt: 1,
        startedAt: '2026-11-28T00:00:00Z',
        finishedAt: '2026-11-28T00:00:01Z',
      },
      {
        id: 'st-i-jp',
        runId: sampleRun.id,
        hostId: 'jp-tokyo-01',
        nodeId: 'inspect_02',
        blockType: 'inspect.hostfacts',
        status: 'pass',
        outPort: 'pass',
        input: { probe: 'facts-jp' },
        output: { os: 'Debian 12 JP' },
        logsText: 'inspect_02 jp log line',
        zeroWrite: true,
        durationMs: 120,
        attempt: 1,
        startedAt: '2026-11-28T00:00:01Z',
        finishedAt: '2026-11-28T00:00:02Z',
      },
      {
        id: 'st-i-sg',
        runId: sampleRun.id,
        hostId: 'sg-bgp-02',
        nodeId: 'inspect_02',
        blockType: 'inspect.hostfacts',
        status: 'pass',
        outPort: 'pass',
        input: { probe: 'facts-sg' },
        output: { os: 'Ubuntu 24.04 SG' },
        logsText: 'inspect_02 sg log line',
        zeroWrite: true,
        durationMs: 140,
        attempt: 1,
        startedAt: '2026-11-28T00:00:02Z',
        finishedAt: '2026-11-28T00:00:03Z',
      },
      {
        id: 'st-d-jp',
        runId: sampleRun.id,
        hostId: 'jp-tokyo-01',
        nodeId: 'deploy_05',
        blockType: 'action.protocol_deploy',
        status: 'pass',
        outPort: 'pass',
        input: { port: 443 },
        output: { deployed: 'sing-box-jp' },
        logsText: 'deploy_05 jp restarted',
        zeroWrite: false,
        durationMs: 400,
        attempt: 1,
        startedAt: '2026-11-28T00:00:03Z',
        finishedAt: '2026-11-28T00:00:04Z',
      },
    ];

    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([sampleRun]);
    vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(sampleRun);

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');
    fireEvent.click(screen.getByTestId('wf-tab-replay'));

    await screen.findByTestId('replay-node-selector');
    expect(screen.getByTestId('replay-node-select')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('replay-node-btn-inspect_02'));
    const inspector = screen.getByTestId('workflow-replay-inspector');
    expect(inspector.textContent).toContain('inspect_02');
    expect(screen.getByTestId('replay-inspector-json').textContent).toContain('Debian 12 JP');

    fireEvent.click(screen.getByTestId('replay-host-pill-sg-bgp-02'));
    expect(screen.getByTestId('replay-inspector-json').textContent).toContain('Ubuntu 24.04 SG');

    fireEvent.click(within(inspector).getByRole('tab', { name: /Logs|日志/i }));
    expect(screen.getByTestId('replay-inspector-logs').textContent).toContain('inspect_02 sg log line');

    fireEvent.click(screen.getByTestId('replay-host-pill-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('replay-node-btn-deploy_05'));
    expect(inspector.textContent).toContain('deploy_05');
    expect(screen.getByTestId('replay-inspector-logs').textContent).toContain('deploy_05 jp restarted');
  });

  it('preserves Chinese host names out of .mono, localizes en-US Ask Agent & summary fallback, and clears stale selectedRun on empty replay', { timeout: 15000 }, async () => {
    const enSettings = defaultSettings();
    enSettings.ui.locale = 'en-US';
    vi.spyOn(SettingsApi, 'get').mockResolvedValue(enSettings);

    const realHostsList = await HostsApi.list();
    vi.spyOn(HostsApi, 'list').mockResolvedValue([
      { ...realHostsList[0], id: 'jp-cn-01', name: '东京节点' },
      ...realHostsList.slice(1),
    ]);

    const cnRun = createStandaloneSampleRun();
    cnRun.hostIds = ['jp-cn-01'];
    cnRun.hostStates = {
      'jp-cn-01': {
        ...cnRun.hostStates['jp-tokyo-01'],
        hostId: 'jp-cn-01',
        hostName: '东京节点',
      },
    };
    const wfNoRuleSummary = {
      id: 'wf-en-fallback',
      name: 'Empty Rule Summary Flow',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        { id: 'n_1', blockType: 'inspect.hostfacts', title: 'Inspect Facts', posX: 0, posY: 0 },
      ],
      edges: [],
    };
    vi.spyOn(WorkflowApi, 'listWorkflows').mockResolvedValue([wfNoRuleSummary]);
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([cnRun]);
    vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(cnRun);

    const { container } = render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');

    fireEvent.click(screen.getByTestId('wf-tab-canvas'));
    await screen.findByTestId('workflow-canvas');

    // Chinese host name rendered unredacted outside .mono, and assertNoCjkInMonoElements passes
    expect(screen.getByTestId('wf-target-host-jp-cn-01').textContent).toBe('东京节点');
    const nodeCard = screen.getByTestId('wf-node-n_1');
    expect(nodeCard.textContent).toContain('Read-only OS, kernel, virtualization & NAT check');
    expect(hasCjk(nodeCard.textContent ?? '')).toBe(false);
    assertNoCjkInMonoElements(container);

    // Ask Agent uses en-US prompt under en-US locale
    fireEvent.click(screen.getByTestId('wf-ask-agent-btn'));
    const textarea = (await screen.findByTestId('agent-composer-textarea')) as HTMLTextAreaElement;
    expect(textarea.value).toContain('Create a read-only health check');
    expect(hasCjk(textarea.value)).toBe(false);

    // Replay shows unredacted Chinese host name in row and pill while mono remains pure ASCII
    fireEvent.click(screen.getByTestId('wf-tab-replay'));
    expect((await screen.findByTestId('replay-host-row-jp-cn-01')).textContent).toContain('东京节点');
    expect(screen.getByTestId('replay-host-pill-jp-cn-01').textContent).toBe('东京节点');
    assertNoCjkInMonoElements(container);

    // Viewing Replay on a workflow with no runs clears stale selectedRun
    fireEvent.click(screen.getByTestId('wf-tab-hub'));
    const replayBtn = await screen.findByTestId('wf-replay-btn-wf-en-fallback');
    fireEvent.click(replayBtn);
    await waitFor(() => {
      expect(screen.getByTestId('workflow-replay-matrix').textContent).toContain('No runs recorded yet');
    });
  });

  it('prevents Replay selectedRun badges from leaking onto Canvas, clears activeWorkflow on delete, and preserves NodeInspector edge selection across param edits', { timeout: 15000 }, async () => {
    const tpl = createStandaloneSampleRun();
    const wfA = tpl.definitionSnapshot!;
    const wfB = {
      ...structuredClone(wfA),
      id: 'wf-second-flow',
      name: 'Second Flow',
      nodes: [
        {
          id: 'second_node_01',
          blockType: 'trigger.manual',
          title: 'Second Flow Node',
          posX: 40,
          posY: 120,
        },
      ],
      edges: [],
    };
    const wfList = [wfA, wfB];
    vi.spyOn(WorkflowApi, 'listWorkflows').mockImplementation(async () => structuredClone(wfList));
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([tpl]);
    vi.spyOn(WorkflowApi, 'getRunDetail').mockResolvedValue(tpl);
    const deleteSpy = vi.spyOn(WorkflowApi, 'deleteWorkflow').mockImplementation(async (id) => {
      const idx = wfList.findIndex((w) => w.id === id);
      if (idx >= 0) wfList.splice(idx, 1);
    });

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('wf-template-tpl-01-new-vps-audit');

    // Open Replay for wfA first so selectedRun is populated for wfA
    fireEvent.click(await screen.findByTestId(`wf-replay-btn-${wfA.id}`));
    await screen.findByTestId('workflow-replay-matrix');

    // Switch back to Hub and Edit wfA in Authoring Canvas -> Canvas node card MUST NOT show PASS step badge from Replay
    fireEvent.click(screen.getByTestId('wf-tab-hub'));
    fireEvent.click(await screen.findByTestId(`wf-edit-btn-${wfA.id}`));
    await screen.findByTestId('workflow-canvas');

    const deployNode = screen.getByTestId('wf-node-deploy_05');
    expect(within(deployNode).queryByText('PASS')).not.toBeInTheDocument();

    // Select deploy_05, choose an edge target, edit a parameter, and verify edge target does not reset
    fireEvent.click(within(deployNode).getByRole('button'));
    const targetTrigger = await screen.findByRole('combobox', { name: /目标节点|Target Node/i });
    fireEvent.click(targetTrigger);
    const firstOpt = (await screen.findAllByRole('option'))[0];
    const chosenTarget = firstOpt.textContent ?? '';
    fireEvent.click(firstOpt);
    expect(targetTrigger.textContent).toContain(chosenTarget);

    // Edit parameter on deploy_05 (or switch to Policy tab and modify timeout) -> edge target stays preserved
    fireEvent.click(screen.getByRole('tab', { name: /Policy|策略/i }));
    const timeoutInput = await screen.findByTestId('policy-timeout-input');
    fireEvent.change(timeoutInput, { target: { value: '45' } });
    fireEvent.click(screen.getByRole('tab', { name: /Params|参数/i }));
    expect(screen.getByRole('combobox', { name: /目标节点|Target Node/i }).textContent).toContain(
      chosenTarget,
    );

    // Delete activeWorkflow wfA from Hub -> opens ConfirmDialog; Cancel keeps wfA; Confirm deletes & falls back cleanly to wfB
    fireEvent.click(screen.getByTestId('wf-tab-hub'));
    fireEvent.click(await screen.findByTestId(`wf-delete-btn-${wfA.id}`));
    expect(await screen.findByTestId('wf-delete-confirm-dialog')).toBeInTheDocument();
    expect(deleteSpy).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('wf-delete-confirm-dialog-cancel'));
    await waitFor(() => {
      expect(screen.queryByTestId('wf-delete-confirm-dialog')).not.toBeInTheDocument();
    });
    expect(deleteSpy).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId(`wf-delete-btn-${wfA.id}`));
    expect(await screen.findByTestId('wf-delete-confirm-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('wf-delete-confirm-dialog-confirm'));
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith(wfA.id);
      expect(screen.queryByTestId(`wf-delete-btn-${wfA.id}`)).not.toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('wf-tab-canvas'));
    const canvas = await screen.findByTestId('workflow-canvas');
    expect(within(canvas).getByTestId('wf-node-second_node_01')).toBeInTheDocument();
  });
});
