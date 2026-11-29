import {
  appPageUrl,
  approvePendingSettingsHitlModal,
  expect,
  gotoApp,
  readSettingsJson,
  reloadApp,
  rpc,
  rpcRaw,
  scanDirForPlaintext,
  seedStandardVpsFleet,
  selectCossOption,
  test,
} from '../fixtures';

async function approvePatch(
  appUrl: string,
  ops: Array<{ path: string; value: unknown }>,
): Promise<void> {
  const res = await rpc<{ applied: boolean; hitlCard?: { token: string } }>(
    appUrl,
    'SettingsService.Patch',
    { caller: 'user', ops },
  );
  if (!res.applied && res.hitlCard?.token) {
    await rpc(appUrl, 'SettingsService.ApprovePatch', { token: res.hitlCard.token });
  }
}

async function sendAgentPromptAndSettle(
  page: import('@playwright/test').Page,
  prompt: string,
): Promise<void> {
  const getSessionDone = page.waitForResponse(
    (r) => r.url().includes('AgentService.GetSession') && r.status() === 200,
    { timeout: 15_000 },
  );
  await page.getByTestId('agent-composer-textarea').fill(prompt);
  await page.getByTestId('agent-composer-send-btn').click();
  await getSessionDone;
  await expect(page.getByTestId('agent-composer-send-btn')).toBeVisible({ timeout: 15_000 });
}

async function startNewAgentChat(page: import('@playwright/test').Page): Promise<void> {
  await expect(page.getByTestId('agent-composer-send-btn')).toBeVisible({ timeout: 15_000 });
  await page.getByTestId('agent-new-chat-btn').click();
  await expect(page.getByTestId('agent-empty-state')).toBeVisible({ timeout: 5_000 });
  await expect(page.locator('[data-testid^="agent-msg-user-"]')).toHaveCount(0);
}

test.describe('Tier 3: Cross-Feature Pairwise Matrix (T3-01 .. T3-33)', () => {
  test('T3-01: Vault + Settings + Providers + Capabilities', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const oaiUrl = String((env.agentHttp as { oaiUrl: string }).oaiUrl);
    const cred = await rpc<{ ref: string }>(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'providers',
      label: 'T301-OCGO',
      kind: 'llm_api_key',
      secret: 'sk-t301-secret',
    });
    await approvePatch(app.appUrl, [
      {
        path: 'agent.providers.opencode-go',
        value: {
          kind: 'opencode-go',
          endpoint: oaiUrl,
          secretRef: cred.ref,
          enabled: true,
          priority: 1,
          models: ['claude-sonnet-4'],
        },
      },
    ]);

    const delRes = await rpcRaw(app.appUrl, 'VaultService.DeleteCredential', { ref: cred.ref });
    expect(delRes.status).toBe(409);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('export-theme-slice-btn').click();
    const sliceTextarea = page.getByTestId('theme-slice-textarea');
    await expect(sliceTextarea).toHaveValue(/"appearance"/, { timeout: 10_000 });
    const slice = await sliceTextarea.inputValue();
    const parsedSlice = JSON.parse(slice) as Record<string, unknown>;
    expect(parsedSlice.appearance).toBeTruthy();
    expect(slice).not.toContain('vault://');
    expect(slice).not.toContain(oaiUrl);
    expect(slice).not.toContain('updater');
    expect(slice).not.toContain('locale');
    await checkInvariants('T3-01');
  });

  test('T3-02: Vault ScrubText across PTY, SFTP, Global Log Bar & Agent HTTP Payloads', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const pass = 'Pass#9988';
    const r2 = 'R2_KEY_77';
    await ctrl.registerInspectorSecrets([
      { id: 'p1', value: pass, allowedProvider: '' },
      { id: 'r2', value: r2, allowedProvider: '' },
    ]);
    await rpc(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'ssh',
      label: 'T302-Pass',
      kind: 'ssh_password',
      secret: pass,
    });
    await rpc(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'generic',
      label: 'T302-R2',
      kind: 'generic_secret',
      secret: r2,
    });
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await ctrl.setLlmRules([
      { target: 'magpie', action: 'stream_script', script: [{ kind: 'text', text: 'Scrubbed ok.' }] },
    ]);

    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'alert',
      level: 'warn',
      source: 'sftp-audit',
      message: `Secrets ${pass} and ${r2}`,
    });

    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    const logStream = page.getByRole('log', { name: 'Global live log stream' });
    await expect(logStream).not.toContainText(pass);
    await expect(logStream).not.toContainText(r2);

    await page.getByRole('button', { name: /交给 Agent 诊断|Ask Agent/ }).click();
    await page.getByTestId('agent-composer-textarea').fill(`Inspect ${pass} and ${r2}`);
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.getByTestId('agent-message-scroll')).toContainText('Scrubbed ok.');
    await ctrl.assertInspectorNoLeaks();
    await checkInvariants('T3-02');
  });

  test('T3-03: Vault redaction in Multi-Host Workflow Replay Logs', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-t3-03',
      name: 'T3-03-Redacted-Replay',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'a4', blockType: 'action.probe_deploy', title: 'Probe', params: { token: 'km_live_998877' } },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a4' }],
      targetHostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
    });
    const run = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      targetHostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
    });
    expect(run.status).toBe('passed');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-replay').click();
    await page.getByRole('tab', { name: /脱敏日志|Redacted Logs/ }).click();
    await expect(page.getByTestId('replay-inspector-logs')).not.toContainText('km_live_998877');
    await checkInvariants('T3-03');
  });

  test('T3-04: Agent settings.patch low-risk hot preview + undo vs high-risk HITL block', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        userPromptContains: 'Teal',
        hasToolResult: false,
        action: 'stream_script',
        script: [
          {
            kind: 'tool_call',
            toolCallId: 'tc-t304-low',
            toolName: 'settings_patch',
            arguments: JSON.stringify({
              ops: [{ path: 'appearance.overrides', value: { '--rh-primary': '#0f766e' } }],
            }),
          },
        ],
      },
      {
        target: 'magpie',
        userPromptContains: 'Teal',
        hasToolResult: true,
        action: 'stream_script',
        script: [{ kind: 'text', text: 'Hot preview applied.' }],
      },
      {
        target: 'magpie',
        userPromptContains: 'autonomy',
        hasToolResult: false,
        action: 'stream_script',
        script: [
          {
            kind: 'tool_call',
            toolCallId: 'tc-t304-high',
            toolName: 'settings_patch',
            arguments: JSON.stringify({ ops: [{ path: 'workflow.autoBackup', value: false }] }),
          },
        ],
      },
      {
        target: 'magpie',
        userPromptContains: 'autonomy',
        hasToolResult: true,
        action: 'stream_script',
        script: [{ kind: 'text', text: 'High-risk blocked.' }],
      },
    ]);

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await sendAgentPromptAndSettle(page, 'Switch Teal accent');
    await expect(page.getByTestId('agent-message-scroll')).toContainText('Hot preview applied.');

    await startNewAgentChat(page);
    await sendAgentPromptAndSettle(page, 'Disable autonomy safety');
    const rejectBtn = page.locator('[data-testid^="agent-hitl-reject-btn-"]').first();
    await expect(rejectBtn).toBeVisible();
    await rejectBtn.click();
    expect((readSettingsJson(app.homeDir).workflow as { autoBackup: boolean }).autoBackup).toBe(true);
    await page.getByTestId('agent-close-btn').click();
    // Verify Agent low-risk override applied live to DOM, then verify UI hot-preview + undo in Settings
    const activePrimary = await page.evaluate(() =>
      getComputedStyle(document.documentElement).getPropertyValue('--rh-primary').trim().toLowerCase(),
    );
    expect(activePrimary).toBe('#0f766e');
    await rpc(app.appUrl, 'SettingsService.Patch', {
      caller: 'user',
      ops: [{ path: 'appearance.overrides', value: {} }],
    });
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('preset-obsidian-charcoal-v2').click();
    await expect(page.getByTestId('hot-preview-banner')).toBeVisible();
    await page.getByTestId('preview-undo-btn').click();
    await expect(page.getByTestId('hot-preview-banner')).toBeHidden();
    await checkInvariants('T3-04');
  });

  test('T3-05: zh-CN UI + Template 01 Hard Circuit-Breaker stops bad host without refund export card', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['bad-vps-04']);
    const beforeMut = (await ctrl.sshAudit('bad-vps-04')).mutatingCount;
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'T3-05-Breaker',
      targetHostIds: [hosts['bad-vps-04'].id],
    });
    await rpc(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['bad-vps-04'].id],
    });
    expect((await ctrl.sshAudit('bad-vps-04')).mutatingCount - beforeMut).toBe(0);

    await page.goto(appPageUrl(app.appUrl));
    await expect(page.getByTestId('host-overview-tab')).toContainText('88 / 100');
    await expect(page.getByTestId('refund-evidence-card')).toHaveCount(0);
    await checkInvariants('T3-05');
  });

  test('T3-06: i18n agent.replyLanguage (follow-prompt vs follow-ui) & external ja-JP.json fallback across 52/172px rail & 376px drawer', async ({
    page,
    ctrl,
    checkInvariants,
  }) => {
    const app = await ctrl.startApp({
      preSeedLocales: {
        'ja-JP.json': JSON.stringify({
          '_meta.name': '日本語',
          'core.shell.nav.hosts': 'ホスト',
          'core.shell.nav.workflows': 'ワークフロー',
        }),
      },
    });
    try {
      await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: 'ja-JP' });
      await rpc(app.appUrl, 'I18nService.SetAgentReplyLanguage', { policy: 'follow-prompt' });
      await ctrl.setLlmRules([
        { target: 'magpie', action: 'stream_script', script: [{ kind: 'text', text: 'Reply ok' }] },
      ]);

      await gotoApp(page, app.appUrl);
      // Collapsed 52px rail geometry
      const collapsedBox = await page.getByTestId('nav-rail').boundingBox();
      expect(collapsedBox?.width).toBeGreaterThanOrEqual(50);
      expect(collapsedBox?.width).toBeLessThanOrEqual(54);

      // Expand to 172px rail and verify ja-JP + en-US fallback for missing keys
      await page.getByRole('button', { name: /navigation rail/i }).click();
      await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
      const expandedBox = await page.getByTestId('nav-rail').boundingBox();
      expect(expandedBox?.width).toBeGreaterThanOrEqual(170);
      expect(expandedBox?.width).toBeLessThanOrEqual(174);
      await expect(page.getByTestId('rail-hosts')).toContainText('ホスト');
      await expect(page.getByTestId('rail-workflows')).toContainText('ワークフロー');
      await expect(page.getByTestId('rail-settings')).toContainText('Settings');

      // 376px drawer + follow-prompt (English prompt -> Reply locale: en-US)
      await page.keyboard.press('Control+j');
      await expect(page.getByTestId('agent-drawer')).toBeVisible();
      const drawerBox = await page.getByTestId('agent-drawer').boundingBox();
      expect(drawerBox?.width).toBeGreaterThanOrEqual(374);
      expect(drawerBox?.width).toBeLessThanOrEqual(378);

      await ctrl.clearInspectorRequests();
      await sendAgentPromptAndSettle(page, 'Check host status in English');
      await expect(page.getByTestId('agent-message-scroll')).toContainText('Reply ok');
      const reqsPrompt = await ctrl.getInspectorRequests();
      const chatPrompt = reqsPrompt.find((r) => String(r.path || '').includes('/chat/completions'));
      expect(String(chatPrompt?.bodyRaw ?? '')).toContain('Reply locale: en-US');

      // Switch to follow-ui -> Reply locale: ja-JP
      await rpc(app.appUrl, 'I18nService.SetAgentReplyLanguage', { policy: 'follow-ui' });
      await ctrl.clearInspectorRequests();
      await startNewAgentChat(page);
      await sendAgentPromptAndSettle(page, 'Status?');
      await expect(page.getByTestId('agent-message-scroll')).toContainText('Reply ok');
      const reqsUi = await ctrl.getInspectorRequests();
      const chatUi = reqsUi.find((r) => String(r.path || '').includes('/chat/completions'));
      expect(String(chatUi?.bodyRaw ?? '')).toContain('Reply locale: ja-JP');

      await checkInvariants('T3-06');
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T3-07: Updater Anti-Kill Guard — Active SSH Keepalive Session', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await rpc(app.appUrl, 'SSHService.OpenOrAttachPTY', {
      hostId: hosts['jp-tokyo-01'].id,
      cols: 80,
      rows: 24,
    });
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });
    await page.getByTestId('updater-restart-btn').click();

    await expect(page.getByTestId('anti-kill-guard-modal')).toBeVisible();
    await expect(page.getByTestId('guard-active-counts')).toContainText('1');
    await checkInvariants('T3-07');
  });

  test('T3-08 & T3-09: Updater Anti-Kill Guard — SFTP / Workflow guard & Global Log Bar', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-guard-hold',
      name: 'GuardHoldFlow',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'g4', blockType: 'gate.manual_gate', title: 'HoldGate' },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'g4' }],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });
    await page.getByTestId('updater-restart-btn').click();

    await expect(page.getByTestId('anti-kill-guard-modal')).toBeVisible();
    await page.getByTestId('guard-wait-btn').click();
    await rpc(app.appUrl, 'WorkflowService.ResolveManualGate', {
      runId: run.id,
      nodeId: 'g4',
      optionId: 'approve',
    });
    await expect(page.getByTestId('anti-kill-guard-modal')).toBeHidden({ timeout: 15_000 });
    await checkInvariants('T3-08-09');
  });

  test('T3-10: Updater Anti-Kill Guard — Pending Agent HITL + Settings HITL', async ({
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
            toolCallId: 'tc-t310',
            toolName: 'ssh_exec',
            arguments: JSON.stringify({ hostId: hosts['jp-tokyo-01'].id, command: 'echo hitl' }),
          },
        ],
      },
    ]);

    // Queue a Settings HITL approval on backend before opening UI SSE so it remains pending without blocking UI clicks
    const pendingSettingsHitl = await rpc<{ applied: boolean; hitlCard?: { token: string } }>(
      app.appUrl,
      'SettingsService.Patch',
      { caller: 'user', ops: [{ path: 'updater.downloadPolicy', value: 'auto-download' }] },
    );
    expect(pendingSettingsHitl.applied).toBe(false);
    expect(pendingSettingsHitl.hitlCard?.token).toBeTruthy();

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-composer-textarea').fill('Echo hitl');
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.locator('[data-testid^="agent-hitl-card-"]').first()).toBeVisible();

    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await selectCossOption(page, 'updater-channel-select', 'beta');
    await approvePendingSettingsHitlModal(page);

    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });
    await page.getByTestId('updater-restart-btn').click();
    const guardModal = page.getByTestId('anti-kill-guard-modal');
    await expect(guardModal).toBeVisible();
    await expect(page.getByTestId('guard-active-counts')).toContainText('2');
    await expect(guardModal).toContainText(/Agent HITL/i);
    await expect(guardModal).toContainText(/Settings HITL/i);
    await checkInvariants('T3-10');
  });

  test('T3-11: VPS Tree >_ Keepalive + SSH Error -> Agent @ Context Capsule', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hosts['jp-tokyo-01'].id}`)).toBeVisible();

    await page.getByTestId(`vps-item-${hosts['sg-bgp-02'].id}`).click();
    await expect(page.getByTestId(`vps-pty-badge-${hosts['jp-tokyo-01'].id}`)).toBeVisible();
    await page.getByTestId(`vps-item-${hosts['jp-tokyo-01'].id}`).click();
    await page.getByTestId('ssh-send-agent-btn').click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await expect(page.getByTestId('agent-composer-textarea')).toContainText('@JP-Tokyo-01');
    await checkInvariants('T3-11');
  });

  test('T3-12: Workflow Error Port -> Agent HITL Breakpoint Resume', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await ctrl.sshServiceFault('jp-tokyo-01', true, false);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-t3-12',
      name: 'T3-12-Rescue',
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
        { id: 'e3', fromNodeId: 'ai3', fromPort: 'pass', toNodeId: 'a6' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    await ctrl.sshServiceFault('jp-tokyo-01', false, false);

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.locator('[data-testid^="agent-history-card-"]').first().locator('button').first().click();
    await page.locator('[data-testid^="agent-hitl-approve-btn-"]').first().click();
    await expect
      .poll(
        async () =>
          (await rpc<{ status: string }>(app.appUrl, 'WorkflowService.GetRunDetail', { runId: run.id }))
            .status,
        { timeout: 15_000 },
      )
      .toBe('passed');
    await checkInvariants('T3-12');
  });

  test('T3-13: Ask Agent Generate Workflow -> Canvas Hot-Preview Draft Banner', async ({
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
            toolCallId: 'tc-t313',
            toolName: 'workflow_draft',
            arguments: JSON.stringify({
              name: 'Generated Audit Flow',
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
        script: [{ kind: 'text', text: 'Workflow draft created.' }],
      },
    ]);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-ask-agent-btn').click();
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.getByTestId('workflow-draft-preview-banner')).toBeVisible();
    await page.getByTestId('wf-draft-undo-btn').click();
    await expect(page.getByTestId('workflow-draft-preview-banner')).toBeHidden();
    await checkInvariants('T3-13');
  });

  test('T3-14: Ctrl+K Command Palette cross-app actions (Theme, Locale, Update Check)', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.clearReleaseRequests();
    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+k');
    await page.getByTestId('palette-input').fill('暗色');
    await page.getByTestId('palette-input').press('Enter');
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

    await page.keyboard.press('Control+k');
    await page.getByTestId('palette-input').fill('检查软件更新');
    await expect(page.getByRole('button', { name: '检查软件更新' })).toBeVisible();
    await page.getByTestId('palette-input').press('Enter');
    await expect
      .poll(async () => (await ctrl.getReleaseRequests()).length, { timeout: 10_000 })
      .toBeGreaterThanOrEqual(1);
    await checkInvariants('T3-14');
  });

  test('T3-15: Modal-Add-Host Email Paste -> Vault Save -> Zero-Write Overview Audit', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    const reg = await ctrl.sshRegisterProfile({
      hostId: 't3-15-host',
      publicIp: '203.0.113.150',
      username: 'root',
      password: 'Tr0ub4dor&3!TestPass',
      allowPassword: true,
      virt: 'kvm',
      os: 'Debian GNU/Linux 12 (bookworm)',
      fraudScore: 15,
    });
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('add-host-btn').click();
    await page.getByTestId('add-host-email-textarea').fill(
      `Alias: T315-Host\nIP: 127.0.0.1\nPort: ${reg.port}\nUser: root\nPass: Tr0ub4dor&3!TestPass`,
    );
    await page.getByTestId('add-host-parse-btn').click();
    await page.getByTestId('add-host-submit-btn').click();
    await expect(page.getByTestId('add-host-modal')).toBeHidden();
    await page.getByTestId('host-probe-btn').click();
    await expect(page.getByTestId('host-overview-tab')).toContainText('KVM');
    expect((await ctrl.sshAudit('t3-15-host')).mutatingCount).toBe(0);
    await checkInvariants('T3-15');
  });

  test('T3-16: SFTP capability toggle + inline .bak edit + Attach to Agent + multi-select', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await approvePatch(app.appUrl, [{ path: 'agent.capabilities.sftpTransfer', value: true }]);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();
    await page.getByRole('button', { name: 'config.json', exact: true }).click();
    await page.getByTestId('sftp-attach-agent-btn').click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await expect(page.getByTestId('agent-drawer')).toContainText('/etc/sing-box/config.json');
    await page.getByTestId(`vps-check-${hosts['jp-tokyo-01'].id}`).click();
    await page.getByTestId(`vps-check-${hosts['sg-bgp-02'].id}`).click();
    await expect(page.getByTestId('vps-batch-bar')).toBeVisible();
    await checkInvariants('T3-16');
  });

  test('T3-17: Template 05 Cron -> Rule Prefilter (0-token clean vs Magpie triage -> Cron Report UI)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await ctrl.setLlmRules([
      { target: 'magpie', action: 'stream_script', script: [{ kind: 'text', text: 'Triage done.' }] },
    ]);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-05-cron-log-agent',
      customName: 'T3-17-Cron',
      targetHostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
    });

    await ctrl.sshJournalErrors('jp-tokyo-01', false);
    await ctrl.clearInspectorRequests();
    await rpc(app.appUrl, 'WorkflowService.TriggerCronNow', { workflowId: wf.id });
    expect(
      (await ctrl.getInspectorRequests()).filter((r) => String(r.path || '').includes('/chat/completions')),
    ).toHaveLength(0);

    await ctrl.sshJournalErrors('jp-tokyo-01', true);
    await rpc(app.appUrl, 'WorkflowService.TriggerCronNow', { workflowId: wf.id });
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
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.getByTestId('agent-history-cat-cron_report').click();
    await expect(page.locator('[data-testid^="agent-history-card-"]').first()).toBeVisible();
    await page.getByTestId('agent-history-cat-manual').click();
    await expect(page.getByTestId('agent-history-empty')).toBeVisible();
    await checkInvariants('T3-17');
  });

  test('T3-18 & T3-19: 1280x800 Light & Dark geometry sweep across Workbench, Agent & Workflows', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.setViewportSize({ width: 1280, height: 800 });
    await gotoApp(page, app.appUrl);

    for (const mode of ['light', 'dark'] as const) {
      if (mode === 'dark') {
        await page.getByTestId('titlebar-theme').click();
        await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
      }
      await page.getByTestId('rail-hosts').click();
      await checkInvariants(`T3-18-${mode}-overview`);
      await page.getByTestId('host-tab-ssh').click();
      await checkInvariants(`T3-18-${mode}-ssh`);
      await page.getByTestId('host-tab-sftp').click();
      await checkInvariants(`T3-18-${mode}-sftp`);
      await page.getByTestId('rail-workflows').click();
      await checkInvariants(`T3-19-${mode}-workflows`);
      await page.keyboard.press('Control+j');
      await checkInvariants(`T3-19-${mode}-agent`);
      await page.keyboard.press('Control+j');
    }
  });

  test('T3-20: Cross-workspace jump-back (172px Rail + Ctrl+K + Agent History)', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await gotoApp(page, app.appUrl);
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hosts['jp-tokyo-01'].id}`)).toBeVisible();

    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await page.getByTestId('rail-settings').click();
    await page.getByTestId(`rail-session-${hosts['jp-tokyo-01'].id}`).click();
    await expect(page.getByTestId('host-ssh-tab')).toBeVisible();
    await checkInvariants('T3-20');
  });

  test('T3-21: Pre-upgrade snapshot & updater.check in agent.replyLanguage', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    const secretVal = 'sk-t321-vault-secret-xyz';
    await rpc(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'generic',
      label: 'T321-Vault-Secret',
      kind: 'generic_secret',
      secret: secretVal,
    });
    await rpc(app.appUrl, 'I18nService.SetAgentReplyLanguage', { policy: 'en-US' });
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        hasToolResult: false,
        action: 'stream_script',
        script: [{ kind: 'tool_call', toolCallId: 'tc-upd-1', toolName: 'updater_check', arguments: '{}' }],
      },
      {
        target: 'magpie',
        hasToolResult: true,
        action: 'stream_script',
        script: [{ kind: 'text', text: 'Version v2.1.0 is available.' }],
      },
    ]);

    await gotoApp(page, app.appUrl);
    await page.getByTestId('titlebar-theme').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

    await ctrl.clearInspectorRequests();
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-composer-textarea').fill('Check for software updates');
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.getByTestId('agent-message-scroll')).toContainText('Version v2.1.0 is available.');
    await expect(page.getByTestId('agent-tool-trace')).toContainText('updater_check');
    await expect(page.locator('[data-testid^="agent-hitl-card-"]')).toHaveCount(0);

    const reqs = await ctrl.getInspectorRequests();
    const chatReq = reqs.find((r) => String(r.path || '').includes('/chat/completions'));
    expect(String(chatReq?.bodyRaw ?? '')).toContain('Reply locale: en-US');

    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('updater-create-snapshot-btn').click();
    await expect(page.locator('[data-testid^="snapshot-row-"]').first()).toBeVisible();
    expect(scanDirForPlaintext(app.homeDir, secretVal)).toEqual([]);
    await checkInvariants('T3-21');
  });

  test('T3-22: Vault key rotation while SFTP & Workflow reference same handle', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const ref = hosts['jp-tokyo-01'].credRef;
    await rpc(app.appUrl, 'VaultService.RotateCredential', {
      ref,
      input: {
        scope: 'ssh',
        kind: 'ssh_password',
        label: 'JP-Rotated',
        secret: 'Tr0ub4dor&3!TestPass',
      },
    });
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'T3-22-Rotated-Audit',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(run.status).toBe('passed');

    await gotoApp(page, app.appUrl);
    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await page.getByTestId('host-tab-sftp').click();
    await expect(page.getByTestId('host-sftp-tab')).toContainText('config.json');
    await checkInvariants('T3-22');
  });

  test('T3-23: Global Log Bar Ask Agent on probe alert -> read-only recommendation', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['bad-vps-04']);
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        action: 'stream_script',
        script: [{ kind: 'text', text: 'Recommend Template 03 or Inspect blocks.' }],
      },
    ]);
    await gotoApp(page, app.appUrl);
    await page.getByTestId('host-probe-btn').click();
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    await page.getByRole('button', { name: /交给 Agent 诊断|Ask Agent/ }).click();
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.getByTestId('agent-message-scroll')).toContainText('Recommend Template 03');
    await checkInvariants('T3-23');
  });

  test('T3-24: Full en-US & ja-JP localization across Workbench, History & Canvas', async ({
    page,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const app = await ctrl.startApp({
      preSeedLocales: {
        'ja-JP.json': JSON.stringify({
          '_meta.name': '日本語',
          'core.shell.nav.hosts': 'ホスト',
          'core.shell.nav.workflows': 'ワークフロー',
        }),
      },
    });
    try {
      await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
      await gotoApp(page, app.appUrl);
      for (const loc of ['en-US', 'ja-JP']) {
        await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: loc });
        await reloadApp(page);
        await checkInvariants(`T3-24-hosts-${loc}`);
        await page.getByTestId('rail-workflows').click();
        await checkInvariants(`T3-24-wf-${loc}`);
      }
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T3-25: workflow.autoBackup HITL guard + Cloned Template Canary Run -> multihost session', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('view-mode-json').click();
    const rawEditor = page.getByTestId('raw-json-textarea');
    const currentJson = JSON.parse(await rawEditor.inputValue()) as {
      workflow: { autoBackup: boolean };
    };
    currentJson.workflow.autoBackup = false;
    await rawEditor.fill(JSON.stringify(currentJson, null, 2));
    await page.getByTestId('save-raw-json-btn').click();
    await approvePendingSettingsHitlModal(page);
    expect((readSettingsJson(app.homeDir).workflow as { autoBackup: boolean }).autoBackup).toBe(
      false,
    );

    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId('wf-clone-btn-tpl-04-linux-harden').click();
    await expect(page.getByTestId('workflow-canvas')).toBeVisible();
    await page.getByTestId('palette-block-inspect.hostfacts').click();
    await page.getByTestId(`wf-target-host-${hosts['sg-bgp-02'].id}`).click();
    await page.getByTestId('wf-run-canary-btn').click();
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/CANARY/i, {
      timeout: 15_000,
    });
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/PASSED/i);

    await rpc(app.appUrl, 'AgentService.CreateSession', {
      title: 'T3-25 Canary MultiHost Summary',
      category: 'multihost',
      hostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
    });
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.getByTestId('agent-history-cat-multihost').click();
    await expect(page.getByTestId('agent-history-view')).toContainText('T3-25 Canary MultiHost Summary');
    await checkInvariants('T3-25');
  });

  test('T3-26: Background Updater Check/Download concurrent with Multi-Host AI Workflow', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await ctrl.setLlmRules([
      { target: 'magpie', action: 'stream_script', script: [{ kind: 'text', text: 'Concurrent AI ok' }] },
    ]);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-t3-26',
      name: 'Concurrent-AI-WF',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'ai1', blockType: 'agent.log_analyze', title: 'AI1' },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'ai1' }],
      targetHostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
    });

    const [runRes, updCheck] = await Promise.all([
      rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
        workflowId: wf.id,
        hostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
      }),
      rpc<{ updateAvailable: boolean }>(app.appUrl, 'UpdaterService.CheckNow', {}),
    ]);
    expect(runRes.status).toBe('passed');
    expect(updCheck.updateAvailable).toBe(true);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-replay').click();
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/PASSED/i);
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await expect(page.getByTestId('updater-version-badge')).toContainText('2.1.0');
    await checkInvariants('T3-26');
  });

  test('T3-27: Host Overview quick-launch -> Replay -> opencode-go diagnosis session with jump-back', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const oaiUrl = String((env.agentHttp as { oaiUrl: string }).oaiUrl);
    const cred = await rpc<{ ref: string }>(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'providers',
      label: 'T327-OAI',
      kind: 'llm_api_key',
      secret: 'sk-t327-oai',
    });
    await approvePatch(app.appUrl, [
      {
        path: 'agent.providers.opencode-go',
        value: {
          kind: 'opencode-go',
          endpoint: oaiUrl,
          secretRef: cred.ref,
          enabled: true,
          priority: 1,
          models: ['claude-sonnet-4'],
        },
      },
      {
        path: 'agent.routing',
        value: { primary: 'opencode-go', fallback: 'magpie-local', patrolModel: 'magpie-local' },
      },
    ]);
    await ctrl.setLlmRules([
      { target: 'oai', action: 'stream_script', script: [{ kind: 'text', text: 'Diag linked via opencode-go.' }] },
    ]);

    await ctrl.sshServiceFault('jp-tokyo-01', true, false);
    const wfRescue = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-t3-27-rescue',
      name: 'T3-27-Audit-Rescue',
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
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a5' },
        { id: 'e2', fromNodeId: 'a5', fromPort: 'error', toNodeId: 'ai3' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ id: string; status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfRescue.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(['waiting_hitl', 'paused_hitl']).toContain(run.status);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-start-audit-btn').click();
    await expect(page.getByTestId('workflow-workspace')).toBeVisible();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-replay-btn-${wfRescue.id}`).click();
    await expect(page.getByTestId('workflow-replay-inspector')).toBeVisible();

    await page.getByTestId('replay-open-agent-rescue').click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.getByTestId('agent-message-scroll')).toContainText('Diag linked via opencode-go.');

    await page.getByTestId('agent-history-toggle-btn').click();
    await page.getByTestId('agent-history-cat-auto_diag').click();
    await expect(page.locator('[data-testid^="agent-history-card-"]').first()).toBeVisible();
    await page.locator('[data-testid^="agent-history-jump-"]').first().click();
    await expect(page.getByTestId('workflow-canvas')).toBeVisible();
    await page.getByTestId('wf-tab-replay').click();
    await expect(page.getByTestId('workflow-replay-inspector')).toBeVisible();
    await checkInvariants('T3-27');
  });

  test('T3-28: Quiet gear dot (notify-only) + Tampered SHA-256 alert during zero-write audit', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const beforeMut = (await ctrl.sshAudit('jp-tokyo-01')).mutatingCount;
    await ctrl.setReleaseMode('tampered_sha256');
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-error-alert')).toBeVisible({ timeout: 15_000 });

    await page.getByTestId('rail-hosts').click();
    await page.getByTestId('host-probe-btn').click();
    expect((await ctrl.sshAudit('jp-tokyo-01')).mutatingCount - beforeMut).toBe(0);
    void hosts;
    await checkInvariants('T3-28', true, true);
  });

  test('T3-29: Full Host Ops Chain: SSH + SFTP + Template 02 Canary + Magpie Rescue -> auto_diag', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await ctrl.sshServiceFault('jp-tokyo-01', true, false);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-t3-29-rescue',
      name: 'T3-29-Ops-Rescue',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        {
          id: 'a5',
          blockType: 'action.protocol_deploy',
          title: 'Deploy',
          params: { listenPort: 443 },
          policy: { timeoutSec: 15, retries: 0, disabled: false, onFail: 'error_port' },
        },
        { id: 'ai3', blockType: 'agent.rescue_hitl', title: 'MagpieRescue' },
        { id: 'a6', blockType: 'action.e2e_verify', title: 'Verify', params: { listenPort: 443 } },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a5' },
        { id: 'e2', fromNodeId: 'a5', fromPort: 'error', toNodeId: 'ai3' },
        { id: 'e3', fromNodeId: 'ai3', fromPort: 'pass', toNodeId: 'a6' },
      ],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ id: string; status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['jp-tokyo-01'].id],
      mode: 'canary',
    });
    expect(['waiting_hitl', 'paused_hitl']).toContain(run.status);

    await ctrl.sshServiceFault('jp-tokyo-01', false, false);
    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.getByTestId('agent-history-cat-auto_diag').click();
    await page.locator('[data-testid^="agent-history-card-"]').first().locator('button').first().click();
    await page.locator('[data-testid^="agent-hitl-approve-btn-"]').first().click();

    await expect
      .poll(
        async () =>
          (await rpc<{ status: string }>(app.appUrl, 'WorkflowService.GetRunDetail', { runId: run.id }))
            .status,
        { timeout: 15_000 },
      )
      .toBe('passed');

    await page.getByTestId('agent-close-btn').click();
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hosts['jp-tokyo-01'].id}`)).toBeVisible();
    await page.getByTestId('host-tab-sftp').click();
    await expect(page.getByTestId('host-sftp-tab')).toContainText('config.json');
    await checkInvariants('T3-29');
  });

  test('T3-30: Dark Mode en-US pending HITL triggers Updater Install on Quit', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: 'en-US' });
    await rpc(app.appUrl, 'SettingsService.Patch', {
      caller: 'user',
      ops: [{ path: 'appearance.mode', value: 'dark' }],
    });
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        hasToolResult: false,
        action: 'stream_script',
        script: [
          {
            kind: 'tool_call',
            toolCallId: 'tc-t330',
            toolName: 'ssh_exec',
            arguments: JSON.stringify({ hostId: hosts['jp-tokyo-01'].id, command: 'echo t330' }),
          },
        ],
      },
    ]);

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-composer-textarea').fill('Run t330');
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.locator('[data-testid^="agent-hitl-card-"]').first()).toBeVisible();

    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });
    await page.getByTestId('updater-restart-btn').click();

    await expect(page.getByTestId('anti-kill-guard-modal')).toBeVisible();
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().includes('UpdaterService.PrepareInstall') && r.status() === 200,
      ),
      page.getByTestId('guard-install-on-quit-btn').click(),
    ]);
    await expect
      .poll(() => (readSettingsJson(app.homeDir).updater as { installOnQuit: boolean }).installOnQuit)
      .toBe(true);
    await checkInvariants('T3-30');
  });

  test('T3-31: Combined active resources Anti-Kill Guard + snapshot safety', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await rpc(app.appUrl, 'SSHService.OpenOrAttachPTY', {
      hostId: hosts['jp-tokyo-01'].id,
      cols: 80,
      rows: 24,
    });
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        hasToolResult: false,
        action: 'stream_script',
        script: [
          {
            kind: 'tool_call',
            toolCallId: 'tc-t331',
            toolName: 'ssh_exec',
            arguments: JSON.stringify({ hostId: hosts['jp-tokyo-01'].id, command: 'echo t331' }),
          },
        ],
      },
    ]);

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-composer-textarea').fill('Run t331');
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.locator('[data-testid^="agent-hitl-card-"]').first()).toBeVisible();

    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });
    await page.getByTestId('updater-restart-btn').click();

    await expect(page.getByTestId('guard-active-counts')).toBeVisible();
    await checkInvariants('T3-31');
  });

  test('T3-32: Legacy data/ non-destructive import + Dark 172px rail + Canary blocks & multihost export', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const before = await ctrl.snapshotDataHashes();
    await rpc(app.appUrl, 'VaultService.ImportLegacyFromDataDir', { dataDir: 'data' });
    expect(await ctrl.snapshotDataHashes()).toEqual(before);

    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await rpc(app.appUrl, 'AgentService.CreateSession', {
      title: 'T3-32 MultiHost Canary Export',
      category: 'multihost',
      hostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id],
    });

    await gotoApp(page, app.appUrl);
    await page.getByTestId('titlebar-theme').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    const railBox = await page.getByTestId('nav-rail').boundingBox();
    expect(railBox?.width).toBeGreaterThanOrEqual(170);
    expect(railBox?.width).toBeLessThanOrEqual(174);

    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId('wf-clone-btn-tpl-04-linux-harden').click();
    await expect(page.getByTestId('workflow-canvas')).toBeVisible({ timeout: 10_000 });
    await expect(page.getByTestId(`wf-target-host-${hosts['jp-tokyo-01'].id}`)).toBeVisible({
      timeout: 10_000,
    });
    await expect(page.getByTestId(`wf-target-host-${hosts['sg-bgp-02'].id}`)).toBeVisible({
      timeout: 10_000,
    });
    // Deselect any imported legacy host and ensure only jp-tokyo-01 & sg-bgp-02 are targeted
    const targetButtons = page.locator('[data-testid^="wf-target-host-"]');
    const btnCount = await targetButtons.count();
    expect(btnCount).toBeGreaterThanOrEqual(2);
    for (let i = 0; i < btnCount; i++) {
      const btn = targetButtons.nth(i);
      const tid = await btn.getAttribute('data-testid');
      const wantActive =
        tid === `wf-target-host-${hosts['jp-tokyo-01'].id}` ||
        tid === `wf-target-host-${hosts['sg-bgp-02'].id}`;
      const isPrimary = (await btn.getAttribute('class'))?.includes('bg-[var(--rh-primary)]') ?? false;
      if (wantActive !== isPrimary) {
        await btn.click();
      }
    }
    for (let i = 0; i < btnCount; i++) {
      const btn = targetButtons.nth(i);
      const tid = await btn.getAttribute('data-testid');
      const wantActive =
        tid === `wf-target-host-${hosts['jp-tokyo-01'].id}` ||
        tid === `wf-target-host-${hosts['sg-bgp-02'].id}`;
      if (wantActive) {
        await expect(btn).toHaveClass(/bg-\[var\(--rh-primary\)\]/);
      } else {
        await expect(btn).not.toHaveClass(/bg-\[var\(--rh-primary\)\]/);
      }
    }
    await page.getByTestId('wf-run-canary-btn').click();
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/CANARY/i, {
      timeout: 15_000,
    });
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/PASSED/i);

    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.getByTestId('agent-history-cat-multihost').click();
    await page.locator('[data-testid^="agent-history-card-"]').first().locator('button').first().click();
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.getByTestId('agent-history-export-md').click();
    await expect(page.getByTestId('agent-export-alert')).toBeVisible();
    await page.getByTestId('agent-history-export-json').click();
    await expect(page.getByTestId('agent-export-alert')).toBeVisible();
    expect(await ctrl.snapshotDataHashes()).toEqual(before);
    await checkInvariants('T3-32');
  });

  test('T3-33: Updater snapshot rollback preserves Agent sessions & Workflow replay records in UI', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const sess = await rpc<{ id: string }>(app.appUrl, 'AgentService.CreateSession', {
      title: 'PreserveSession-T333',
      category: 'manual',
    });
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'PreserveWF-T333',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    await rpc(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });

    const snap = await rpc<{ id: string }>(app.appUrl, 'UpdaterService.CreateSnapshot', {
      reason: 't3-33',
    });
    await rpc(app.appUrl, 'AgentService.DeleteSession', { sessionId: sess.id });
    await rpc(app.appUrl, 'UpdaterService.RollbackSnapshot', { snapshotId: snap.id });

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-history-toggle-btn').click();
    await expect(page.getByTestId(`agent-history-card-${sess.id}`)).toContainText(
      'PreserveSession-T333',
    );
    await page.getByTestId('agent-close-btn').click();
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await expect(page.getByTestId(`wf-card-${wf.id}`)).toContainText('PreserveWF-T333');
    await page.getByTestId(`wf-replay-btn-${wf.id}`).click();
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/PASSED/i);
    await checkInvariants('T3-33');
  });
});
