import fs from 'node:fs';
import path from 'node:path';
import {
  appPageUrl,
  approvePendingSettingsHitlModal,
  expect,
  gotoApp,
  readSettingsJson,
  reloadApp,
  rpc,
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

test.describe('Tier 4: Real-World End-to-End Application Scenarios (T4-01 .. T4-12)', () => {
  test('T4-01: Merchant Email Paste -> Vault -> Template 01 Hard Circuit-Breaker -> EN Refund Export under zh-CN UI', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    const vendorPass = 'VendorInitPass!88';
    const reg = await ctrl.sshRegisterProfile({
      hostId: 'us-test-refund',
      publicIp: '203.0.113.201',
      username: 'root',
      password: vendorPass,
      allowPassword: true,
      virt: 'kvm',
      os: 'Debian GNU/Linux 12 (bookworm)',
      fraudScore: 86,
      bannerDelayMs: 310,
      unlock: {
        ChatGPT: 'Blocked',
        Netflix: 'Blocked',
      },
    });
    const beforeMut = (await ctrl.sshAudit('us-test-refund')).mutatingCount;

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('add-host-btn').click();
    await page.getByTestId('add-host-email-textarea').fill(
      `Label: US-Test-Refund\nIP: 127.0.0.1\nSSH Port: ${reg.port}\nUser: root\nPassword: ${vendorPass}`,
    );
    await page.getByTestId('add-host-parse-btn').click();
    await page.getByTestId('add-host-submit-btn').click();
    await expect(page.getByTestId('add-host-modal')).toBeHidden();
    expect(scanDirForPlaintext(app.homeDir, vendorPass)).toEqual([]);

    const hosts = await rpc<Array<{ id: string; name: string }>>(app.appUrl, 'HostService.ListHosts', {});
    const target = hosts.find((h) => h.name === 'US-Test-Refund')!;
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'T4-01-Audit',
      targetHostIds: [target.id],
    });
    const run = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [target.id],
    });
    expect(run.status).not.toBe('passed');
    expect((await ctrl.sshAudit('us-test-refund')).mutatingCount - beforeMut).toBe(0);

    await page.getByTestId(`vps-item-${target.id}`).click();
    await page.getByTestId('copy-en-refund-btn').click();
    await expect(page.getByTestId('refund-evidence-pre')).toContainText('86/100');
    await expect(page.getByTestId('refund-evidence-pre')).toContainText(/Disk Writes: 0 bytes|Zero-Write/i);
    await checkInvariants('T4-01');
  });

  test('T4-02: Template 02 Direct Proxy Deploy -> Error Port -> Agent HITL Fix & Resume -> NIC E2E Pass', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await ctrl.sshServiceFault('jp-tokyo-01', true, false);

    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-02-direct-proxy',
      customName: 'T4-02-Direct-Proxy',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ id: string; status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(['waiting_hitl', 'paused_hitl']).toContain(run.status);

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
    await ctrl.assertInspectorNoLeaks();
    await checkInvariants('T4-02');
  });

  test('T4-03: Template 03 Unlock Landing VPS (Skip RTT/Route, pass 142ms + fraud<=45 + Unlock)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['us-lax-03', 'bad-vps-04']);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-03-unlock-landing',
      customName: 'T4-03-Landing',
      targetHostIds: [hosts['us-lax-03'].id],
    });
    const passRun = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['us-lax-03'].id],
    });
    expect(passRun.status).toBe('passed');

    const beforeBad = (await ctrl.sshAudit('bad-vps-04')).mutatingCount;
    const failRun = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['bad-vps-04'].id],
    });
    expect(failRun.status).not.toBe('passed');
    expect((await ctrl.sshAudit('bad-vps-04')).mutatingCount - beforeBad).toBe(0);

    await page.goto(appPageUrl(app.appUrl));
    await checkInvariants('T4-03');
  });

  test('T4-04: Template 04 Generic Linux Init & Hardening across 3 hosts in Canary Mode (Pass & Halt)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const reg1 = await ctrl.sshRegisterProfile({ hostId: 'linux-01', username: 'root', allowPassword: true, fraudScore: 10 });
    const reg2 = await ctrl.sshRegisterProfile({ hostId: 'linux-02', username: 'root', allowPassword: true, fraudScore: 12 });
    const reg3 = await ctrl.sshRegisterProfile({ hostId: 'linux-03', username: 'root', allowPassword: true, fraudScore: 14 });
    const pass = String((env.ssh as { defaultPassword: string }).defaultPassword);

    const h1Res = await rpc<{ host?: { id: string }; id?: string }>(app.appUrl, 'HostService.AddHost', {
      name: 'linux-01', host: '127.0.0.1', port: Number(reg1.port), username: 'root', authKind: 'ssh_password', secret: pass, role: 'general',
    });
    const h2Res = await rpc<{ host?: { id: string }; id?: string }>(app.appUrl, 'HostService.AddHost', {
      name: 'linux-02', host: '127.0.0.1', port: Number(reg2.port), username: 'root', authKind: 'ssh_password', secret: pass, role: 'general',
    });
    const h3Res = await rpc<{ host?: { id: string }; id?: string }>(app.appUrl, 'HostService.AddHost', {
      name: 'linux-03', host: '127.0.0.1', port: Number(reg3.port), username: 'root', authKind: 'ssh_password', secret: pass, role: 'general',
    });
    const h1 = { id: h1Res.host?.id ?? h1Res.id ?? '' };
    const h2 = { id: h2Res.host?.id ?? h2Res.id ?? '' };
    const h3 = { id: h3Res.host?.id ?? h3Res.id ?? '' };

    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-04-linux-harden',
      customName: 'T4-04-Canary',
      targetHostIds: [h1.id, h2.id, h3.id],
    });
    const rPass = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [h1.id, h2.id, h3.id],
      mode: 'canary',
      failPolicy: 'stop_on_error',
    });
    expect(rPass.status).toBe('passed');

    // Variant B: linux-01 auth fail halts canary before touching linux-02/03
    const before2 = (await ctrl.sshAudit('linux-02')).entries.length;
    const before3 = (await ctrl.sshAudit('linux-03')).entries.length;
    await ctrl.sshForceAuthFail('linux-01', true);
    await ctrl.sshDrop('linux-01');
    const rHalt = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [h1.id, h2.id, h3.id],
      mode: 'canary',
      failPolicy: 'stop_on_error',
    });
    expect(rHalt.status).not.toBe('passed');
    expect((await ctrl.sshAudit('linux-02')).entries.length).toBe(before2);
    expect((await ctrl.sshAudit('linux-03')).entries.length).toBe(before3);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-replay-btn-${wf.id}`).click();
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText('linux-01');
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText('linux-02');
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText('linux-03');
    await checkInvariants('T4-04');
  });

  test('T4-05: Template 05 Hourly Cron -> 0-Token Prefilter vs Cron Report vs High-Severity Pin', async ({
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
        script: [{ kind: 'text', text: 'Critical sing-box timeout detected and logged.' }],
      },
    ]);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-05-cron-log-agent',
      customName: 'T4-05-Cron',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });

    // 1. Clean INFO -> 0 LLM requests
    await ctrl.sshJournalErrors('jp-tokyo-01', false);
    await ctrl.clearInspectorRequests();
    await rpc(app.appUrl, 'WorkflowService.TriggerCronNow', { workflowId: wf.id });
    expect(
      (await ctrl.getInspectorRequests()).filter((r) => String(r.path || '').includes('/chat/completions')),
    ).toHaveLength(0);

    // 2. Error logs -> Magpie writes cron_report + unread dot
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
    await checkInvariants('T4-05');
  });

  test('T4-06: Multi-Host Agent Batch Op (Approval Card -> Progress Matrix -> Single-Host Retry)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, [
      'jp-tokyo-01',
      'sg-bgp-02',
      'us-lax-03',
    ]);
    await ctrl.sshForceAuthFail('sg-bgp-02', true);
    await ctrl.sshDrop('sg-bgp-02');
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        hasToolResult: false,
        action: 'stream_script',
        script: [
          {
            kind: 'tool_call',
            toolCallId: 'tc-t406',
            toolName: 'multihost_exec',
            arguments: JSON.stringify({
              hostIds: [hosts['jp-tokyo-01'].id, hosts['sg-bgp-02'].id, hosts['us-lax-03'].id],
              command: 'systemctl reload sing-box',
              mode: 'parallel',
              failPolicy: 'continue_on_error',
            }),
          },
        ],
      },
      {
        target: 'magpie',
        hasToolResult: true,
        action: 'stream_script',
        script: [{ kind: 'text', text: 'Batch reload summary ready.' }],
      },
    ]);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId(`vps-check-${hosts['jp-tokyo-01'].id}`).click();
    await page.getByTestId(`vps-check-${hosts['sg-bgp-02'].id}`).click();
    await page.getByTestId(`vps-check-${hosts['us-lax-03'].id}`).click();
    await page.getByTestId('batch-agent-btn').click();

    await page.getByTestId('agent-composer-textarea').fill('Reload sing-box across all 3 hosts');
    await page.getByTestId('agent-composer-send-btn').click();
    await page.locator('[data-testid^="agent-hitl-approve-btn-"]').first().click();

    const retrySg = page.getByTestId(`agent-hitl-retry-host-${hosts['sg-bgp-02'].id}`);
    await expect(retrySg).toBeVisible({ timeout: 15_000 });
    await ctrl.sshForceAuthFail('sg-bgp-02', false);
    await retrySg.click();
    await expect(page.getByTestId('agent-message-scroll')).toContainText(/parallel \(3\/3\)|3\/3/);
    await expect(retrySg).toHaveCount(0);
    await checkInvariants('T4-06');
  });

  test('T4-07: Persistent SSH (>_ keepalive) + SFTP .bak inline edit + Terminal -> Agent Diagnosis', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    const jpId = hosts['jp-tokyo-01'].id;
    const sgId = hosts['sg-bgp-02'].id;

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${jpId}`)).toBeVisible({ timeout: 15_000 });
    await expect
      .poll(async () => page.locator(`[data-testid="ssh-xterm-${jpId}"]`).innerText(), {
        timeout: 15_000,
      })
      .toMatch(/@[\w.-]+:.*#\s*/);
    await page.waitForTimeout(150);
    await page.getByTestId(`ssh-xterm-${jpId}`).click();
    await page.keyboard.type('export KEEP_VAR=routehelm_alive\n', { delay: 10 });
    await page.waitForTimeout(250);

    await page.getByTestId(`vps-item-${sgId}`).click();
    await page.getByTestId('host-tab-sftp').click();
    await expect(page.getByTestId(`vps-pty-badge-${jpId}`)).toBeVisible();

    await page.getByTestId(`vps-item-${jpId}`).click();
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${jpId}`)).toBeVisible({ timeout: 15_000 });
    await expect
      .poll(async () => page.locator(`[data-testid="ssh-xterm-${jpId}"]`).innerText(), {
        timeout: 15_000,
      })
      .toMatch(/@[\w.-]+:.*#\s*/);
    await page.waitForTimeout(150);
    await page.getByTestId(`ssh-xterm-${jpId}`).click();
    await page.keyboard.type('echo $KEEP_VAR\n', { delay: 10 });
    await expect
      .poll(async () => page.locator(`[data-testid="ssh-xterm-${jpId}"]`).innerText(), {
        timeout: 10_000,
      })
      .toContain('routehelm_alive');

    await page.getByTestId('ssh-send-agent-btn').click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();

    await page.getByTestId('host-tab-sftp').click();
    await page.getByRole('button', { name: 'config.json', exact: true }).click();
    await page.getByTestId('sftp-editor-textarea').fill('{"log":{"level":"debug"}}');
    await page.getByTestId('sftp-save-btn').click();
    await page.getByTestId('sftp-bak-confirm-btn').click();
    await expect(page.getByTestId('sftp-status-alert')).toContainText('.bak');
    await page.getByTestId('sftp-attach-agent-btn').click();
    await expect(page.getByTestId('agent-drawer')).toContainText('/etc/sing-box/config.json');
    await checkInvariants('T4-07');
  });

  test('T4-08: settings.json + Theme Slice + Hot Preview/Undo + High-Risk HITL + Failover to Magpie', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const oaiUrl = String((env.agentHttp as { oaiUrl: string }).oaiUrl);
    const cred = await rpc<{ ref: string }>(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'providers',
      label: 'T408-OAI',
      kind: 'llm_api_key',
      secret: 'sk-t408-oai',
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

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await selectCossOption(page, 'appearance-density-select', 'compact');
    await page.getByTestId('preview-save-btn').click();
    await page.getByTestId('export-theme-slice-btn').click();
    const sliceTextarea = page.getByTestId('theme-slice-textarea');
    await expect(sliceTextarea).toHaveValue(/"appearance"/, { timeout: 10_000 });
    const slice = await sliceTextarea.inputValue();
    const parsedSlice = JSON.parse(slice) as Record<string, unknown>;
    expect(parsedSlice.appearance).toBeTruthy();
    expect(slice).not.toContain('vault://');

    // High-risk autonomy HITL
    await page.getByTestId('settings-nav-agent').click();
    await selectCossOption(page, 'agent-autonomy-select', /热预览|Hot Preview/);
    await approvePendingSettingsHitlModal(page);
    expect((readSettingsJson(app.homeDir).agent as { autonomy: string }).autonomy).toBe(
      'hot-preview',
    );

    // Fault OAI 503 -> automatic failover to Magpie
    await ctrl.setLlmRules([
      { target: 'oai', action: 'http_error', statusCode: 503 },
      { target: 'magpie', action: 'stream_script', script: [{ kind: 'text', text: 'Failover Magpie OK' }] },
    ]);
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-composer-textarea').fill('Ping failover');
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.getByTestId('agent-message-scroll')).toContainText('Failover Magpie OK');
    await checkInvariants('T4-08');
  });

  test('T4-09: Full i18n Lifecycle (zh-CN -> en-US -> External ja-JP w/ Fallback) + 1280x800 Sweep', async ({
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
          'core.shell.nav.settings': '設定',
        }),
      },
    });
    try {
      await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
      await page.setViewportSize({ width: 1280, height: 800 });
      await gotoApp(page, app.appUrl);

      for (const loc of ['zh-CN', 'en-US', 'ja-JP']) {
        await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: loc });
        await reloadApp(page);
        await page.getByTestId('rail-hosts').click();
        await checkInvariants(`T4-09-hosts-${loc}`);
        await page.getByTestId('rail-workflows').click();
        await checkInvariants(`T4-09-workflows-${loc}`);
        await page.getByTestId('rail-settings').click();
        await checkInvariants(`T4-09-settings-${loc}`);
      }
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T4-10: Safe Updater Lifecycle (notify-only -> Tampered Reject -> Mirror Download -> Snapshot -> Anti-Kill)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await ctrl.clearReleaseRequests();

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    // 1. notify-only -> 0 asset downloads
    await page.getByTestId('updater-check-now-btn').click();
    await expect(page.getByTestId('updater-version-badge')).toContainText('2.1.0');
    expect(
      (await ctrl.getReleaseRequests()).filter((r) => String(r.path || '').includes('/assets/')),
    ).toHaveLength(0);

    // 2. Tampered SHA-256 rejected
    await ctrl.setReleaseMode('tampered_sha256');
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-error-alert')).toBeVisible({ timeout: 15_000 });

    // 3. Normal mirror download + verify
    await ctrl.setReleaseMode('normal');
    await page.getByTestId('updater-mirror-input').fill(
      String((env.release as { mirrorUrl: string }).mirrorUrl),
    );
    await page.getByTestId('updater-apply-mirror-btn').click();
    await approvePendingSettingsHitlModal(page);
    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });

    // 4. Active SSH session triggers Anti-Kill Guard
    const ssh = await rpc<{ sessionId: string }>(app.appUrl, 'SSHService.OpenOrAttachPTY', {
      hostId: hosts['jp-tokyo-01'].id,
      cols: 80,
      rows: 24,
    });
    await page.getByTestId('updater-restart-btn').click();
    await expect(page.getByTestId('anti-kill-guard-modal')).toBeVisible();
    await page.getByTestId('guard-wait-btn').click();
    await rpc(app.appUrl, 'SSHService.CloseSession', { sessionId: ssh.sessionId });
    await expect(page.getByTestId('anti-kill-guard-modal')).toBeHidden({ timeout: 15_000 });
    expect(fs.readdirSync(path.join(app.homeDir, 'backups')).length).toBeGreaterThanOrEqual(1);
    await checkInvariants('T4-10', true, true);
  });

  test('T4-11: NAT / LXC Alpine VPS Init & Port-Range Guardrail (nat-lxc-bbr SOP)', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['lxc-nat-05']);
    const hid = hosts['lxc-nat-05'].id;

    const wfBad = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-t4-11-bad',
      name: 'T4-11-BadPort',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'a5', blockType: 'action.protocol_deploy', title: 'A5', params: { listenPort: 443 } },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a5' }],
      targetHostIds: [hid],
    });
    expect(
      (await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
        workflowId: wfBad.id,
        hostIds: [hid],
      })).status,
    ).toBe('failed');

    const wfOk = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-t4-11-ok',
      name: 'T4-11-GoodPort',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        { id: 'a3', blockType: 'action.linux_init', title: 'A3' },
        { id: 'a5', blockType: 'action.protocol_deploy', title: 'A5', params: { listenPort: 10020 } },
      ],
      edges: [
        { id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a3' },
        { id: 'e2', fromNodeId: 'a3', fromPort: 'pass', toNodeId: 'a5' },
      ],
      targetHostIds: [hid],
    });
    const rOk = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wfOk.id,
      hostIds: [hid],
    });
    expect(rOk.status).toBe('passed');
    expect(JSON.stringify(rOk)).toContain('patch_blocked_lxc');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-probe-btn').click();
    const overview = page.getByTestId('host-overview-tab');
    await expect(overview).toContainText('LXC');
    await expect(overview).toContainText('Alpine');
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('wf-tab-hub').click();
    await page.getByTestId(`wf-replay-btn-${wfOk.id}`).click();
    await expect(page.getByTestId('workflow-replay-matrix')).toContainText(/PASSED/i);
    await checkInvariants('T4-11');
  });

  test('T4-12: Non-Destructive Legacy data/ Import & Komari --disable-web-ssh Probe', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const beforeHashes = await ctrl.snapshotDataHashes();
    const report = await rpc<{ hostsImported: number; sanitizedHints: number }>(
      app.appUrl,
      'VaultService.ImportLegacyFromDataDir',
      { dataDir: 'data' },
    );
    expect(report.sanitizedHints).toBeGreaterThanOrEqual(1);
    expect(await ctrl.snapshotDataHashes()).toEqual(beforeHashes);

    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const wf = await rpc<{ id: string }>(app.appUrl, 'WorkflowService.SaveWorkflow', {
      id: 'wf-t4-12-komari',
      name: 'T4-12-Komari',
      nodes: [
        { id: 't1', blockType: 'trigger.manual', title: 'T1' },
        {
          id: 'a4',
          blockType: 'action.probe_deploy',
          title: 'Komari',
          params: { probeType: 'komari', token: 'km_live_998877' },
        },
      ],
      edges: [{ id: 'e1', fromNodeId: 't1', fromPort: 'pass', toNodeId: 'a4' }],
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    const run = await rpc<{ status: string }>(app.appUrl, 'WorkflowService.RunWorkflow', {
      workflowId: wf.id,
      hostIds: [hosts['jp-tokyo-01'].id],
    });
    expect(run.status).toBe('passed');
    expect(JSON.stringify(run)).not.toContain('km_live_998877');
    expect(JSON.stringify((await ctrl.sshAudit('jp-tokyo-01')).entries)).toContain(
      '--disable-web-ssh',
    );
    expect(await ctrl.snapshotDataHashes()).toEqual(beforeHashes);

    await page.goto(appPageUrl(app.appUrl));
    await checkInvariants('T4-12');
  });
});
