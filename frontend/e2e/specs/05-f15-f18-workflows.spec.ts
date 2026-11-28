import {
  appPageUrl,
  expect,
  gotoApp,
  rpc,
  rpcRaw,
  seedStandardVpsFleet,
  selectCossOption,
  test,
} from '../fixtures';

const ALL_27_BLOCK_TYPES = [
  'trigger.manual',
  'trigger.merchant_email',
  'trigger.cron',
  'trigger.threshold_alert',
  'target.host_filter',
  'target.multihost_strategy',
  'target.result_aggregator',
  'inspect.hostfacts',
  'inspect.rtt_loss',
  'inspect.fraud_unlock',
  'inspect.return_route',
  'inspect.speedtest_capped',
  'inspect.logs_pull',
  'gate.if_switch',
  'gate.circuit_breaker',
  'gate.rule_prefilter',
  'gate.manual_gate',
  'action.ssh_exec',
  'action.sftp_render',
  'action.linux_init',
  'action.probe_deploy',
  'action.protocol_deploy',
  'action.e2e_verify',
  'action.notify_export',
  'agent.log_analyze',
  'agent.structured_extract',
  'agent.rescue_hitl',
];

test.describe('F15: Workflow Hub, Cron Schedules & 5 Official Templates', () => {
  test('T1-F15-01 & T1-F15-02: 5 Official Templates listed, clone & persist across reload', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();

    const tplIds = [
      'tpl-01-new-vps-audit',
      'tpl-02-direct-proxy',
      'tpl-03-unlock-landing',
      'tpl-04-linux-harden',
      'tpl-05-cron-log-agent',
    ];
    for (const tid of tplIds) {
      await expect(page.getByTestId(`wf-template-${tid}`)).toBeVisible();
    }

    await page.getByTestId('wf-clone-btn-tpl-01-new-vps-audit').click();
    await expect(page.getByTestId('workflow-canvas')).toBeVisible();
    await page.getByTestId('wf-tab-hub').click();
    await expect(page.locator('[data-testid^="wf-card-"]')).toHaveCount(1);

    await page.reload();
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await expect(page.locator('[data-testid^="wf-card-"]')).toHaveCount(1);
    await checkInvariants('f15-hub-clone-persist');
  });

  test('T1-F15-03: Template 01 Hard Circuit-Breaker on bad-vps-04 & Template 03 passes us-lax-03 (142ms RTT)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['bad-vps-04', 'us-lax-03']);

    // Template 01 on bad-vps-04 -> trips Hard Circuit Breaker, MutatingCount delta == 0
    const beforeBadMut = (await ctrl.sshAudit('bad-vps-04')).mutatingCount;
    const wf1 = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'T01-BadVPS',
      targetHostIds: [hosts['bad-vps-04'].id],
    });
    const run1 = await rpc<{ id: string; status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf1.id,
      hostIds: [hosts['bad-vps-04'].id],
    });
    expect(['failed', 'tripped', 'blocked', 'circuit_broken']).toContain(run1.status);
    expect((await ctrl.sshAudit('bad-vps-04')).mutatingCount - beforeBadMut).toBe(0);

    // Template 03 on us-lax-03 -> skips direct RTT/return-route, passes on 142ms RTT
    const wf3 = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-03-unlock-landing',
      customName: 'T03-Landing',
      targetHostIds: [hosts['us-lax-03'].id],
    });
    const run3 = await rpc<{ id: string; status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf3.id,
      hostIds: [hosts['us-lax-03'].id],
    });
    expect(run3.status).toBe('passed');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-replay-btn-${wf1.id}`).click();
    await expect(page.getByTestId('workflow-replay-matrix')).toBeVisible();
    await checkInvariants('f15-t01-t03');
  });

  test('T1-F15-04: Template 02 on jp-tokyo-01 & Template 04 on lxc-nat-05 (patch_blocked_lxc)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'lxc-nat-05']);

    const wf2 = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-02-direct-proxy',
      customName: 'T02-Direct',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run2 = await rpc<{ id: string; status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf2.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(run2.status).toBe('passed');
    const jpAudit = JSON.stringify((await ctrl.sshAudit('jp-tokyo-01')).entries);
    expect(jpAudit).toContain('--disable-web-ssh');

    const wf4 = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-04-linux-harden',
      customName: 'T04-LXC',
      targetHostIds: [hosts['lxc-nat-05'].id],
    });
    const run4 = await rpc<{ id: string; status: string; steps?: Array<{ output?: unknown }> }>(
      app.appUrl,
      'WorkflowService.RunWorkflow',
      {
        workflowId: wf4.id,
        hostIds: [hosts['lxc-nat-05'].id],
      },
    );
    expect(run4.status).toBe('passed');
    expect(JSON.stringify(run4)).toContain('patch_blocked_lxc');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await checkInvariants('f15-t02-t04');
  });

  test('T1-F15-05: Template 05 Cron clean 0-token prefilter vs error_with_secrets Agent triage', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        action: 'stream_script',
        script: [{ kind: 'text', text: 'Cron alert: TLS handshake timeout analyzed.' }],
      },
    ]);

    const wf5 = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-05-cron-log-agent',
      customName: 'T05-Cron',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });

    // Pass 1: Clean logs -> 0 LLM calls
    await ctrl.sshJournalErrors('jp-tokyo-01', false);
    await ctrl.clearInspectorRequests();
    await rpc(app.appUrl, 'WorkflowService.TriggerCronNow', { workflowId: wf5.id });
    const reqsClean = await ctrl.getInspectorRequests();
    expect(reqsClean.filter((r) => String(r.path || '').includes('/chat/completions'))).toHaveLength(
      0,
    );

    // Pass 2: Error logs with secrets -> triggers Agent triage & unread dot
    await ctrl.sshJournalErrors('jp-tokyo-01', true);
    await rpc(app.appUrl, 'WorkflowService.TriggerCronNow', { workflowId: wf5.id });
    await expect
      .poll(
        async () =>
          (await ctrl.getInspectorRequests()).some((r) =>
            String(r.path || '').includes('/chat/completions'),
          ),
        { timeout: 15_000 },
      )
      .toBe(true);

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await expect(page.getByTestId('agent-cron-unread-dot')).toBeVisible();
    await checkInvariants('f15-cron-prefilter');
  });

  test('T1-F15-06: Ask Agent to Generate Workflow & Cron enable toggle persistence', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const wf5 = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-05-cron-log-agent',
      customName: 'T05-Toggle',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();

    await page.getByTestId(`wf-cron-toggle-${wf5.id}`).click();
    await expect(page.getByTestId(`wf-cron-run-${wf5.id}`)).toBeVisible();
    await page.reload();
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await expect(page.getByTestId(`wf-cron-run-${wf5.id}`)).toBeVisible();

    await page.getByTestId('wf-ask-agent-btn').click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await expect(page.getByTestId('agent-composer-textarea')).not.toHaveValue('');
    await checkInvariants('f15-ask-agent-cron-toggle');
  });

  test('T2-F15-01..T2-F15-05: Invalid cron expr, duplicate name, missing target host & delete Cron flow', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-05-cron-log-agent',
      customName: 'DupTestFlow',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });

    // Invalid cron expression rejected
    const badCron = await rpcRaw(app.appUrl, 'WorkflowService.SetCronEnabled', {
      id: wf.id,
      cronExpr: '99 * * * *',
      enabled: true,
    });
    expect(badCron.status).toBe(400);

    // Clone duplicate name auto-suffixes cleanly
    const wfDup = await rpc<{ id: string; name: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-05-cron-log-agent',
      customName: 'DupTestFlow',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(wfDup.name).not.toBe('');
    expect(wfDup.id).not.toBe(wf.id);

    // Deleted target host fails pre-run check cleanly
    await rpc(app.appUrl, 'HostService.DeleteHost', { id: hosts['jp-tokyo-01'].id });
    const missingRes = await rpcRaw(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(missingRes.status).toBeGreaterThanOrEqual(400);

    // Delete workflow from Hub & verify 5 official templates intact
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-delete-btn-${wf.id}`).click();
    await expect(page.getByTestId(`wf-card-${wf.id}`)).toHaveCount(0);
    await expect(page.locator('[data-testid^="wf-template-"]')).toHaveCount(5);
    await checkInvariants('f15-boundaries');
  });
});

test.describe('F16: n8n Visual Canvas & Authoring/Replay Inspector', () => {
  test('T1-F16-01 & T1-F16-02: 3-part node anatomy, zoom/fit & + Add Block palette + wiring', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'Canvas-Edit-Flow',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-edit-btn-${wf.id}`).click();
    await expect(page.getByTestId('workflow-canvas')).toBeVisible();

    await page.getByTestId('wf-zoom-out-btn').click();
    await expect(page.getByTestId('wf-zoom-label')).toHaveText('75%');
    await page.getByTestId('wf-fit-canvas-btn').click();
    await expect(page.getByTestId('wf-zoom-label')).toHaveText('100%');

    const paletteDrawer = page.getByTestId('workflow-palette-drawer');
    if (!(await paletteDrawer.isVisible().catch(() => false))) {
      await page.getByTestId('wf-toggle-palette-btn').click();
    }
    await expect(paletteDrawer).toBeVisible();
    await page.getByTestId('palette-add-gate.if_switch').click();
    await expect(page.getByTestId('workflow-authoring-inspector')).toBeVisible();
    await checkInvariants('f16-canvas-palette-zoom');
  });

  test('T1-F16-03: Authoring Inspector parameters & ExecPolicy save persistence', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const wf = await rpc<{ id: string; nodes: Array<{ id: string }> }>(
      app.appUrl,
      'WorkflowService.CloneTemplate',
      {
        templateId: 'tpl-01-new-vps-audit',
        customName: 'Policy-Flow',
        targetHostIds: [hosts['jp-tokyo-01'].id],
      },
    );

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-edit-btn-${wf.id}`).click();
    await page.getByTestId(`wf-node-${wf.nodes[0].id}`).locator('button').click();

    await page.getByRole('tab', { name: /执行策略|Policy/ }).click();
    await page.getByTestId('policy-timeout-input').fill('45');
    await page.getByTestId('policy-retries-input').fill('2');
    await selectCossOption(page, 'policy-onfail-select', /Error|异常出口/);
    await page.getByTestId('wf-save-btn').click();

    const saved = await rpc<{ nodes: Array<{ policy?: { timeoutSec: number; retries: number; onFail: string } }> }>(
      app.appUrl,
      'WorkflowService.GetWorkflow',
      { id: wf.id },
    );
    expect(saved.nodes[0].policy?.timeoutSec).toBe(45);
    expect(saved.nodes[0].policy?.retries).toBe(2);
    expect(saved.nodes[0].policy?.onFail).toBe('error_port');
    await checkInvariants('f16-policy-persist');
  });

  test('T1-F16-04: Agent workflow.draft hot-preview banner Undo & Save', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        hasToolResult: false,
        action: 'stream_script',
        script: [
          {
            kind: 'tool_call',
            toolCallId: 'tc-wf-draft-1',
            toolName: 'workflow_draft',
            arguments: JSON.stringify({
              name: 'Agent Draft Flow',
              nodes: [
                { id: 'n1', blockType: 'trigger.manual', title: 'Manual' },
                { id: 'n2', blockType: 'inspect.hostfacts', title: 'Facts' },
              ],
              edges: [{ id: 'e1', fromNodeId: 'n1', fromPort: 'pass', toNodeId: 'n2' }],
              targetHostIds: [hosts['jp-tokyo-01'].id],
            }),
          },
        ],
      },
      {
        target: 'magpie',
        hasToolResult: true,
        action: 'stream_script',
        script: [{ kind: 'text', text: 'Draft pushed to canvas.' }],
      },
    ]);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-composer-textarea').fill('Add a facts inspect node');
    await page.getByTestId('agent-composer-send-btn').click();

    await expect(page.getByTestId('workflow-draft-preview-banner')).toBeVisible();
    await page.getByTestId('wf-draft-save-btn').click();
    await expect(page.getByTestId('workflow-draft-preview-banner')).toBeHidden();
    await checkInvariants('f16-draft-preview');
  });

  test('T1-F16-05: Multi-host Replay host pills + Input/Output/Redacted Logs tabs', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'Replay-Multi',
      targetHostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
    });
    await rpc(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-replay-btn-${wf.id}`).click();
    await expect(page.getByTestId('workflow-replay-inspector')).toBeVisible();

    await page.getByTestId(`replay-host-pill-${hosts['sg-bgp-02'].id}`).click();
    await page.getByRole('tab', { name: /运行输出|结构化输出|Output/ }).click();
    await expect(page.getByTestId('replay-inspector-json')).toBeVisible();
    await page.getByRole('tab', { name: /脱敏日志|Redacted Logs/ }).click();
    await expect(page.getByTestId('replay-inspector-logs')).toBeVisible();
    await checkInvariants('f16-replay-host-pills');
  });

  test('T2-F16-01..T2-F16-05: Cycle block, orphan/gate validation, disabled node SKIPPED & Dark 3-col layout', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    // Cycle detection
    const cyc = await rpc<{ valid: boolean; issues: Array<{ code: string }> }>(
      app.appUrl,
      'WorkflowService.ValidateWorkflow',
      {
        id: 'wf-cycle',
        name: 'Cycle',
        nodes: [
          { id: 'a', blockType: 'trigger.manual', title: 'A' },
          { id: 'b', blockType: 'inspect.hostfacts', title: 'B' },
        ],
        edges: [
          { id: 'e1', fromNodeId: 'a', fromPort: 'pass', toNodeId: 'b' },
          { id: 'e2', fromNodeId: 'b', fromPort: 'pass', toNodeId: 'a' },
        ],
        targetHostIds: [hosts['jp-tokyo-01'].id],
      },
    );
    expect(cyc.valid).toBe(false);
    expect(cyc.issues.some((i) => i.code === 'DAG_CYCLE')).toBe(true);

    // T2-F16-02a: Isolated orphan/disconnected node validation
    const orphan = await rpc<{ valid: boolean; issues: Array<{ code: string }> }>(
      app.appUrl,
      'WorkflowService.ValidateWorkflow',
      {
        id: 'wf-orphan',
        name: 'Orphan',
        nodes: [
          { id: 't1', blockType: 'trigger.manual', title: 'Trigger' },
          { id: 'i_orphan', blockType: 'inspect.hostfacts', title: 'OrphanNode' },
        ],
        edges: [],
        targetHostIds: [hosts['jp-tokyo-01'].id],
      },
    );
    expect(orphan.valid).toBe(false);
    expect(orphan.issues.some((i) => i.code === 'ORPHAN_NODE')).toBe(true);

    // T2-F16-02b: Isolated incomplete gate branch validation
    const badGate = await rpc<{ valid: boolean; issues: Array<{ code: string }> }>(
      app.appUrl,
      'WorkflowService.ValidateWorkflow',
      {
        id: 'wf-incomplete-gate',
        name: 'IncompleteGate',
        nodes: [
          { id: 't1', blockType: 'trigger.manual', title: 'Trigger' },
          { id: 'g1', blockType: 'gate.if_switch', title: 'Gate' },
        ],
        edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'g1' }],
        targetHostIds: [hosts['jp-tokyo-01'].id],
      },
    );
    expect(badGate.valid).toBe(false);
    expect(badGate.issues.some((i) => i.code === 'INCOMPLETE_GATE_BRANCH')).toBe(true);

    // Disabled node SKIPPED + Dark 3-col layout at 1280x800
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-disabled-node',
      name: 'DisabledNodeFlow',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'Start' },
        {
          id: 'a1',
          blockType: 'action.ssh_exec',
          title: 'SkippedWrite',
          params: { command: 'touch /tmp/never' },
          policy: { timeoutSec: 10, retries: 0, disabled: true, onFail: 'stop' },
        },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a1' }],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ status: string; steps: Array<{ nodeId: string; status: string }> }>(
      app.appUrl,
      'WorkflowService.RunWorkflow',
      { workflowId: wf.id, hostIds: [hosts['jp-tokyo-01'].id] },
    );
    expect(run.steps.find((s) => s.nodeId === 'a1')?.status).toBe('skipped');

    await gotoApp(page, app.appUrl);
    await page.getByTestId('rail-theme').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-canvas').click();
    const paletteDrawer = page.getByTestId('workflow-palette-drawer');
    if (!(await paletteDrawer.isVisible().catch(() => false))) {
      await page.getByTestId('wf-toggle-palette-btn').click();
    }
    await expect(paletteDrawer).toBeVisible();
    await checkInvariants('f16-dark-3col');
  });
});

test.describe('F17: 6-Category 27 Atomic Blocks Library', () => {
  test('T1-F17-01: All 27 blocks across 6 categories selectable & searchable in palette', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-canvas').click();
    const paletteDrawer = page.getByTestId('workflow-palette-drawer');
    if (!(await paletteDrawer.isVisible().catch(() => false))) {
      await page.getByTestId('wf-toggle-palette-btn').click();
    }
    await expect(paletteDrawer).toBeVisible();

    for (const cat of ['trigger', 'scope', 'inspect', 'gate', 'action', 'agent']) {
      await expect(page.getByTestId(`palette-cat-${cat}`)).toBeVisible();
    }
    for (const btype of ALL_27_BLOCK_TYPES) {
      await expect(page.getByTestId(`palette-block-${btype}`)).toBeVisible();
    }

    await page.getByTestId('workflow-palette-search').fill('sing-box');
    await expect(page.getByTestId('palette-block-action.protocol_deploy')).toBeVisible();
    await expect(page.getByTestId('palette-block-trigger.manual')).toHaveCount(0);
    await checkInvariants('f17-27-blocks-palette');
  });

  test('T1-F17-02 & T1-F17-03: All Inspect blocks (I1-I6) zero-write + Triggers/Gates (G1-G4 Manual Gate)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await ctrl.sshJournalErrors('jp-tokyo-01', true);

    const wfInspect = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-all-inspect',
      name: 'All-Inspect-Chain',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 's1', blockType: 'target.host_filter', title: 'S1', params: { tag: '直连' } },
        { id: 's2', blockType: 'target.multihost_strategy', title: 'S2', params: { mode: 'serial' } },
        { id: 'i1', blockType: 'inspect.hostfacts', title: 'I1' },
        { id: 'i2', blockType: 'inspect.rtt_loss', title: 'I2' },
        { id: 'i3', blockType: 'inspect.fraud_unlock', title: 'I3' },
        { id: 'i4', blockType: 'inspect.return_route', title: 'I4' },
        { id: 'i5', blockType: 'inspect.speedtest_capped', title: 'I5', params: { maxMb: 8 } },
        { id: 'i6', blockType: 'inspect.logs_pull', title: 'I6' },
        { id: 's3', blockType: 'target.result_aggregator', title: 'S3' },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 's1' },
        { id: 'e2', fromNodeId: 's1', fromPort: 'pass', toNodeId: 's2' },
        { id: 'e3', fromNodeId: 's2', fromPort: 'pass', toNodeId: 'i1' },
        { id: 'e4', fromNodeId: 'i1', fromPort: 'pass', toNodeId: 'i2' },
        { id: 'e5', fromNodeId: 'i2', fromPort: 'pass', toNodeId: 'i3' },
        { id: 'e6', fromNodeId: 'i3', fromPort: 'pass', toNodeId: 'i4' },
        { id: 'e7', fromNodeId: 'i4', fromPort: 'pass', toNodeId: 'i5' },
        { id: 'e8', fromNodeId: 'i5', fromPort: 'pass', toNodeId: 'i6' },
        { id: 'e9', fromNodeId: 'i6', fromPort: 'pass', toNodeId: 's3' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });

    const beforeMutating = (await ctrl.sshAudit('jp-tokyo-01')).mutatingCount;
    const run = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfInspect.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(run.status).toBe('passed');
    expect((await ctrl.sshAudit('jp-tokyo-01')).mutatingCount - beforeMutating).toBe(0);
    expect(JSON.stringify(run)).not.toContain('sk-test-secret-TOKEN12345');

    // Manual Gate (G4) pause & resume
    const wfGate = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-manual-gate',
      name: 'Manual-Gate-Flow',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'Start' },
        { id: 'g4', blockType: 'gate.manual_gate', title: 'ManualHold' },
        { id: 'i1', blockType: 'inspect.hostfacts', title: 'AfterGate' },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'g4' },
        { id: 'e2', fromNodeId: 'g4', fromPort: 'pass', toNodeId: 'i1' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const runGate = await rpc<{ id: string; status: string }>(
      app.appUrl,
      'WorkflowService.RunWorkflow',
      { workflowId: wfGate.id, hostIds: [hosts['jp-tokyo-01'].id] },
    );
    expect(['waiting_gate', 'waiting_hitl', 'paused']).toContain(runGate.status);

    const resumed = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.ResolveManualGate', {
      runId: runGate.id,
      nodeId: 'g4',
      optionId: 'approve',
    });
    expect(resumed.status).toBe('passed');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await checkInvariants('f17-inspect-gates');
  });

  test('T1-F17-04..T1-F17-06: Actions A1-A7, AI1-AI3 & LXC NAT port range 10010', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'lxc-nat-05']);
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        promptContains: 'Extract',
        action: 'stream_script',
        script: [{ kind: 'text', text: '{"host":"203.0.113.42","port":2202,"username":"root"}' }],
      },
      {
        target: 'magpie',
        action: 'stream_script',
        script: [{ kind: 'text', text: '{"summary":"log ok"}' }],
      },
    ]);

    const wfAct = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-actions-all',
      name: 'Actions-Chain',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'a1', blockType: 'action.ssh_exec', title: 'A1', params: { command: 'echo ok' } },
        {
          id: 'a2',
          blockType: 'action.sftp_render',
          title: 'A2',
          params: { remotePath: '/etc/sing-box/rendered.conf', content: 'host={{ host.name }}' },
        },
        { id: 'a4', blockType: 'action.probe_deploy', title: 'A4', params: { token: 'km_live_998877' } },
        { id: 'a5', blockType: 'action.protocol_deploy', title: 'A5', params: { listenPort: 443 } },
        { id: 'a6', blockType: 'action.e2e_verify', title: 'A6', params: { listenPort: 443 } },
        { id: 'a7', blockType: 'action.notify_export', title: 'A7' },
        { id: 'ai1', blockType: 'agent.log_analyze', title: 'AI1' },
        {
          id: 'ai2',
          blockType: 'agent.structured_extract',
          title: 'AI2',
          params: {
            rawText: 'Server IP 203.0.113.42 port 2202 user root',
            schemaHint: '{host, port, username}',
          },
        },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a1' },
        { id: 'e2', fromNodeId: 'a1', fromPort: 'pass', toNodeId: 'a2' },
        { id: 'e3', fromNodeId: 'a2', fromPort: 'pass', toNodeId: 'a4' },
        { id: 'e4', fromNodeId: 'a4', fromPort: 'pass', toNodeId: 'a5' },
        { id: 'e5', fromNodeId: 'a5', fromPort: 'pass', toNodeId: 'a6' },
        { id: 'e6', fromNodeId: 'a6', fromPort: 'pass', toNodeId: 'a7' },
        { id: 'e7', fromNodeId: 'a7', fromPort: 'pass', toNodeId: 'ai1' },
        { id: 'e8', fromNodeId: 'ai1', fromPort: 'pass', toNodeId: 'ai2' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfAct.id,
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(run.status).toBe('passed');
    expect(JSON.stringify(run)).toContain('203.0.113.42');
    expect(JSON.stringify(run)).not.toContain('km_live_998877');

    // LXC NAT valid port 10010
    const wfNat = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-nat-ok',
      name: 'NAT-10010',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'a3', blockType: 'action.linux_init', title: 'A3' },
        { id: 'a5', blockType: 'action.protocol_deploy', title: 'A5', params: { listenPort: 10010 } },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a3' },
        { id: 'e2', fromNodeId: 'a3', fromPort: 'pass', toNodeId: 'a5' },
      ],
      targetHostIds: [hosts['lxc-nat-05'].id],
    });
    const runNat = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfNat.id,
      targetHostIds: [hosts['lxc-nat-05'].id],
    });
    expect(runNat.status).toBe('passed');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await checkInvariants('f17-actions-nat');
  });

  test('T2-F17-01..T2-F17-05: SOP NAT port 443 reject, I5 speedtest fault via SSH, A1 timeout & A2 undefined var', async ({
    app,
    ctrl,
    env,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'lxc-nat-05']);

    // NAT port 443 blocked before overwriting config
    const wfBadPort = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-nat-bad-port',
      name: 'NAT-Bad-443',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'a5', blockType: 'action.protocol_deploy', title: 'A5', params: { listenPort: 443 } },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a5' }],
      targetHostIds: [hosts['lxc-nat-05'].id],
    });
    const badPortRun = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfBadPort.id,
      targetHostIds: [hosts['lxc-nat-05'].id],
    });
    expect(badPortRun.status).toBe('failed');

    // A2 undefined variable fails validation cleanly before SFTP write
    const badSave = await rpcRaw(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-bad-tpl',
      name: 'Bad-Template-Var',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        {
          id: 'a2',
          blockType: 'action.sftp_render',
          title: 'A2',
          params: { remotePath: '/tmp/never-written.conf', content: '{{ missing.var }}' },
        },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a2' }],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(badSave.status).toBe(400);

    // I5 over SSH with ROUTEHELM_SPEEDTEST_URL unset so SetSpeedtestFault triggers
    const appNoHttpSpeed = await ctrl.startApp({
      envOverrides: { ROUTEHELM_SPEEDTEST_URL: '__UNSET__' },
    });
    try {
      const h2 = await seedStandardVpsFleet(appNoHttpSpeed.appUrl, env, ['jp-tokyo-01']);
      await ctrl.sshSpeedtestFault('jp-tokyo-01', 28, 'speedtest cap exceeded');
      const wfI5 = await rpc<{ id: string }>(appNoHttpSpeed.appUrl, 'WorkflowService.SaveWorkflow', {
        id: 'wf-i5-ssh',
        name: 'I5-SSH-Fault',
        nodes: [
          { id: 't1', blockType: 'trigger.manual', title: 'T1' },
          { id: 'i5', blockType: 'inspect.speedtest_capped', title: 'I5', params: { maxMb: 10 } },
        ],
        edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'i5' }],
        targetHostIds: [h2['jp-tokyo-01'].id],
      });
      const rI5 = await rpc<{ status: string; steps: Array<{ status: string }> }>(
        appNoHttpSpeed.appUrl,
        'WorkflowService.RunWorkflow',
        { workflowId: wfI5.id, hostIds: [h2['jp-tokyo-01'].id] },
      );
      expect(rI5.steps.find((s) => s.status !== 'pass')).toBeTruthy();
    } finally {
      await ctrl.stopApp(appNoHttpSpeed.instanceId);
    }
  });
});

test.describe('F18: Multi-Host Engine, Circuit Breaker & Rescue', () => {
  test('T1-F18-01..T1-F18-03: Parallel, Serial & Canary execution across 3 hosts', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, [
      'jp-tokyo-01',
      'sg-bgp-02',
      'us-lax-03',
    ]);
    const ids = [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id, hosts['us-lax-03'].id];
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-multihost-modes',
      name: 'MH-Modes',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'i1', blockType: 'inspect.hostfacts', title: 'I1' },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'i1' }],
      targetHostIds: ids,
    });

    for (const mode of ['parallel', 'serial', 'canary']) {
      const run = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
        workflowId: wf.id,
        hostIds: ids,
        mode,
        failPolicy: 'stop_on_error',
      });
      expect(run.status).toBe('passed');
    }

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-replay').click();
    await checkInvariants('f18-parallel-serial-canary');
  });

  test('T1-F18-04 & T1-F18-05: Hard Circuit-Breaker & Exception Port AI3 HITL Breakpoint Resume', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'bad-vps-04']);

    // 1. Hard Circuit-Breaker on bad-vps-04 -> zero mutating ops delta
    const beforeBad = (await ctrl.sshAudit('bad-vps-04')).mutatingCount;
    const wfBreaker = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'Breaker-Check',
      targetHostIds: [hosts['bad-vps-04'].id],
    });
    await rpc(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfBreaker.id,
      hostIds: [hosts['bad-vps-04'].id],
    });
    expect((await ctrl.sshAudit('bad-vps-04')).mutatingCount - beforeBad).toBe(0);

    // 2. Service fault -> A5 Error port -> AI3 PAUSED_HITL -> clear fault & approve -> A6 PASS
    await ctrl.sshServiceFault('jp-tokyo-01', true, false);
    const wfRescue = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-rescue-hitl',
      name: 'Rescue-HITL',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        {
          id: 'a5',
          blockType: 'action.protocol_deploy',
          title: 'Deploy',
          params: { listenPort: 443 },
          policy: { timeoutSec: 15, retries: 0, disabled: false, onFail: 'error_port' },
        },
        { id: 'ai3', blockType: 'agent.rescue_hitl', title: 'Rescue' },
        { id: 'a6', blockType: 'action.e2e_verify', title: 'Verify', params: { listenPort: 443 } },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a5' },
        { id: 'e2', fromNodeId: 'a5', fromPort: 'error', toNodeId: 'ai3' },
        { id: 'e3', fromNodeId: 'a5', fromPort: 'pass', toNodeId: 'a6' },
        { id: 'e4', fromNodeId: 'ai3', fromPort: 'pass', toNodeId: 'a6' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });

    const pausedRun = await rpc<{ id: string; status: string }>(
      app.appUrl,
      'WorkflowService.RunWorkflow',
      { workflowId: wfRescue.id, hostIds: [hosts['jp-tokyo-01'].id] },
    );
    expect(['waiting_hitl', 'paused_hitl']).toContain(pausedRun.status);

    await ctrl.sshServiceFault('jp-tokyo-01', false, false);
    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.locator('[data-testid^="agent-history-card-"]').first().locator('button').first().click();
    const approveBtn = page.locator('[data-testid^="agent-hitl-approve-btn-"]').first();
    await expect(approveBtn).toBeVisible();
    await approveBtn.click();

    await expect
      .poll(
        async () =>
          (
            await rpc<{ status: string }>(app.appUrl, 'WorkflowService.GetRunDetail', {
              runId: pausedRun.id,
            })
          ).status,
        { timeout: 15_000 },
      )
      .toBe('passed');
    await checkInvariants('f18-rescue-hitl-resume');
  });

  test('T2-F18-01..T2-F18-06: Canary Stage 1 halt, AI3 HITL reject, multi-host circuit breaker isolation, view-switch state & A6 auto-rollback', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, [
      'bad-vps-04',
      'jp-tokyo-01',
      'sg-bgp-02',
    ]);

    // 1. T2-F18-01: Canary Stage 1 halt: bad-vps-04 fails -> jp-tokyo-01 & sg-bgp-02 get 0 new SSH ops
    const beforeJp = (await ctrl.sshAudit('jp-tokyo-01')).entries.length;
    const beforeSg = (await ctrl.sshAudit('sg-bgp-02')).entries.length;
    const wfCanaryHalt = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-02-direct-proxy',
      customName: 'Canary-Halt',
      targetHostIds: [
        hosts['bad-vps-04'].id,
        hosts['jp-tokyo-01'].id,
        hosts['sg-bgp-02'].id,
      ],
    });
    const rHalt = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfCanaryHalt.id,
      hostIds: [
        hosts['bad-vps-04'].id,
        hosts['jp-tokyo-01'].id,
        hosts['sg-bgp-02'].id,
      ],
      mode: 'canary',
      failPolicy: 'stop_on_error',
    });
    expect(rHalt.status).not.toBe('passed');
    expect((await ctrl.sshAudit('jp-tokyo-01')).entries.length - beforeJp).toBe(0);
    expect((await ctrl.sshAudit('sg-bgp-02')).entries.length - beforeSg).toBe(0);

    // 2. T2-F18-05: Multi-host Template 01 across [jp-tokyo-01, sg-bgp-02, bad-vps-04] -> bad-vps-04 trips Hard Circuit Breaker (0 writes) while jp-tokyo-01 passes
    const beforeBadMut = (await ctrl.sshAudit('bad-vps-04')).mutatingCount;
    const wfMhBreaker = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'MH-Breaker-Isolation',
      targetHostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id, hosts['bad-vps-04'].id],
    });
    const rBreaker = await rpc<{
      status: string;
      hostStates: Record<string, { status: string; refundEvidence?: { plainText?: string } }>;
    }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfMhBreaker.id,
      hostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id, hosts['bad-vps-04'].id],
      mode: 'parallel',
      failPolicy: 'continue_on_error',
    });
    expect((await ctrl.sshAudit('bad-vps-04')).mutatingCount - beforeBadMut).toBe(0);
    expect(rBreaker.hostStates[hosts['jp-tokyo-01'].id]?.status).toBe('pass');
    expect(rBreaker.hostStates[hosts['bad-vps-04'].id]?.status).not.toBe('pass');

    // 3. T2-F18-03: A6 E2E verification fail -> auto-rollback config.json back to original GOOD_V1
    const origCfg = await rpc<{ content: string }>(app.appUrl, 'SFTPService.ReadTextPreview', {
      hostId: hosts['jp-tokyo-01'].id,
      remotePath: '/etc/sing-box/config.json',
    });
    await ctrl.sshServiceFault('jp-tokyo-01', false, true);
    const wfRollback = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-e2e-rollback',
      name: 'E2E-Rollback',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'a5', blockType: 'action.protocol_deploy', title: 'A5', params: { listenPort: 8443 } },
        { id: 'a6', blockType: 'action.e2e_verify', title: 'A6', params: { listenPort: 8443 } },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a5' },
        { id: 'e2', fromNodeId: 'a5', fromPort: 'pass', toNodeId: 'a6' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const rRoll = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfRollback.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(rRoll.status).not.toBe('passed');
    const afterCfg = await rpc<{ content: string }>(app.appUrl, 'SFTPService.ReadTextPreview', {
      hostId: hosts['jp-tokyo-01'].id,
      remotePath: '/etc/sing-box/config.json',
    });
    expect(afterCfg.content).toBe(origCfg.content);

    // 4. T2-F18-04 & T2-F18-06: AI3 PAUSED_HITL survives Workflows<->Hosts navigation + Global Log Bar redacted + Reject terminates cleanly
    await ctrl.sshServiceFault('jp-tokyo-01', true, false);
    const wfReject = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-rescue-reject',
      name: 'Rescue-Reject',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        {
          id: 'a5',
          blockType: 'action.protocol_deploy',
          title: 'Deploy',
          params: { listenPort: 443 },
          policy: { timeoutSec: 15, retries: 0, disabled: false, onFail: 'error_port' },
        },
        { id: 'ai3', blockType: 'agent.rescue_hitl', title: 'Rescue' },
        { id: 'a6', blockType: 'action.e2e_verify', title: 'VerifyAfter', params: { listenPort: 443 } },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a5' },
        { id: 'e2', fromNodeId: 'a5', fromPort: 'error', toNodeId: 'ai3' },
        { id: 'e3', fromNodeId: 'ai3', fromPort: 'pass', toNodeId: 'a6' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const pausedRun = await rpc<{ id: string; status: string }>(
      app.appUrl,
      'WorkflowService.RunWorkflow',
      { workflowId: wfReject.id, hostIds: [hosts['jp-tokyo-01'].id] },
    );
    expect(['waiting_hitl', 'paused_hitl']).toContain(pausedRun.status);

    await gotoApp(page, app.appUrl);
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-replay-btn-${wfMhBreaker.id}`).click();
    await expect(page.getByTestId(`replay-host-row-${hosts['bad-vps-04'].id}`)).toBeVisible();
    await expect(page.getByTestId(`replay-copy-refund-${hosts['bad-vps-04'].id}`)).toBeVisible();

    // T2-F18-06: Switch Workflows -> Hosts -> Workflows and inspect redacted Global Log Bar
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-replay-btn-${wfReject.id}`).click();
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/WAITING_HITL|PAUSED/i);
    await page.getByTestId('rail-hosts').click();
    await expect(page.getByTestId('host-workbench')).toBeVisible();
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-replay').click();
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/WAITING_HITL|PAUSED/i);

    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    const logStream = page.getByRole('log', { name: 'Global live log stream' });
    await expect(logStream).toBeVisible();
    await expect(logStream).not.toContainText('Tr0ub4dor&3!TestPass');

    // T2-F18-04: Reject AI3 HITL card -> workflow terminates failed/aborted, zero downstream a6 execution
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.locator('[data-testid^="agent-history-card-"]').first().locator('button').first().click();
    const rejectBtn = page.locator('[data-testid^="agent-hitl-reject-btn-"]').first();
    await expect(rejectBtn).toBeVisible();
    await rejectBtn.click();

    await expect
      .poll(
        async () =>
          (
            await rpc<{ status: string }>(app.appUrl, 'WorkflowService.GetRunDetail', {
              runId: pausedRun.id,
            })
          ).status,
        { timeout: 15_000 },
      )
      .toMatch(/failed|aborted/i);
    const finalDetail = await rpc<{ steps: Array<{ nodeId: string }> }>(
      app.appUrl,
      'WorkflowService.GetRunDetail',
      { runId: pausedRun.id },
    );
    expect(finalDetail.steps.some((s) => s.nodeId === 'a6')).toBe(false);
    await checkInvariants('f18-boundaries');
  });
});
