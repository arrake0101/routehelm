import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import {
  appPageUrl,
  approvePendingSettingsHitlModal,
  expect,
  readSettingsJson,
  rpc,
  seedStandardVpsFleet,
  selectCossOption,
  test,
} from '../fixtures';

test.describe('F19: Scheduled Updater Check & notify-only Policy', () => {
  test('T1-F19-01: Strict notify-only default discovers manifest with ZERO asset downloads', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.clearReleaseRequests();
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await ctrl.clearReleaseRequests();
    await Promise.all([
      page.waitForResponse((r) => r.url().includes('UpdaterService.CheckNow')),
      page.getByTestId('updater-check-now-btn').click(),
    ]);
    await expect(page.getByTestId('updater-version-badge')).toContainText('2.1.0');
    await expect(page.getByTestId('settings-footer-update-badge')).toBeVisible();

    const reqs = await ctrl.getReleaseRequests();
    const manifestHits = reqs.filter((r) => String(r.path || '').includes('/manifest.json'));
    const assetHits = reqs.filter((r) => String(r.path || '').includes('/assets/'));
    expect(manifestHits.length).toBeGreaterThanOrEqual(1);
    expect(assetHits.length).toBe(0);
    await checkInvariants('f19-notify-only');
  });

  test('T1-F19-02: updater.checkInterval persistence & lastCheckedAt update', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await selectCossOption(page, 'updater-interval-select', 'manual');
    await approvePendingSettingsHitlModal(page);
    expect((readSettingsJson(app.homeDir).updater as { checkInterval: string }).checkInterval).toBe(
      'manual',
    );

    await page.getByTestId('updater-check-now-btn').click();
    await expect(page.getByTestId('updater-last-checked')).not.toHaveText('never');
    await checkInvariants('f19-check-interval');
  });

  test('T1-F19-03: stable vs beta channel switch (HITL-protected)', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.clearReleaseRequests();
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await selectCossOption(page, 'updater-channel-select', 'beta');
    await approvePendingSettingsHitlModal(page);
    await page.getByTestId('updater-check-now-btn').click();

    await expect(page.getByTestId('updater-version-badge')).toContainText('beta');
    const reqs = await ctrl.getReleaseRequests();
    expect(reqs.some((r) => String(r.path || '').includes('/beta/manifest.json'))).toBe(true);
    await checkInvariants('f19-beta-channel');
  });

  test('T1-F19-04: Explicit auto-download opt-in (HITL-protected)', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.clearReleaseRequests();
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await selectCossOption(page, 'updater-policy-select', 'auto-download');
    await approvePendingSettingsHitlModal(page);
    await page.getByTestId('updater-check-now-btn').click();

    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });
    const reqs = await ctrl.getReleaseRequests();
    expect(reqs.some((r) => String(r.path || '').includes('/assets/'))).toBe(true);
    await checkInvariants('f19-auto-download');
  });

  test('T1-F19-05: Skip version & v2.1.1 re-notify + Install on Quit persistence', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await page.getByTestId('updater-check-now-btn').click();
    await expect(page.getByTestId('updater-skip-btn')).toBeVisible();
    await Promise.all([
      page.waitForResponse((r) => r.url().includes('UpdaterService.SkipVersion')),
      page.getByTestId('updater-skip-btn').click(),
    ]);
    expect((readSettingsJson(app.homeDir).updater as { skippedVersion: string }).skippedVersion).toBe(
      'v2.1.0',
    );

    // Bump advertised version to v2.1.1
    await ctrl.setReleaseVersion('stable', 'v2.1.1');
    try {
      await page.getByTestId('updater-check-now-btn').click();
      await expect(page.getByTestId('updater-version-badge')).toContainText('2.1.1');
      await page.getByTestId('updater-download-btn').click();
      await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });
      await Promise.all([
        page.waitForResponse(
          (r) => r.url().includes('UpdaterService.SetInstallOnQuit') && r.status() === 200,
        ),
        page.getByTestId('updater-install-on-quit-btn').click(),
      ]);
      await expect
        .poll(
          () => (readSettingsJson(app.homeDir).updater as { installOnQuit: boolean }).installOnQuit,
        )
        .toBe(true);
    } finally {
      await ctrl.setReleaseVersion('stable', 'v2.1.0');
    }
    await checkInvariants('f19-skip-install-on-quit');
  });

  test('T2-F19-01..T2-F19-03: Malformed manifest, missing sig, downgrade version & HTTP 503', async ({
    page,
    ctrl,
    checkInvariants,
  }) => {
    const app = await ctrl.startApp({
      envOverrides: { ROUTEHELM_APP_VERSION: '2.0.0' },
    });
    try {
      await page.goto(appPageUrl(app.appUrl));
      await page.getByTestId('rail-settings').click();
      await page.getByTestId('settings-nav-general').click();

      // Malformed manifest
      await ctrl.setReleaseMode('malformed_manifest');
      await page.getByTestId('updater-check-now-btn').click();
      await expect(page.getByTestId('updater-error-alert')).toBeVisible();

      // Missing signature
      await ctrl.setReleaseMode('missing_sig');
      await page.getByTestId('updater-check-now-btn').click();
      await expect(page.getByTestId('updater-error-alert')).toBeVisible();

      // HTTP 503
      await ctrl.setReleaseMode('http_503');
      await page.getByTestId('updater-check-now-btn').click();
      await expect(page.getByTestId('updater-error-alert')).toBeVisible();

      // Downgrade version v1.9.0 vs current 2.0.0 -> up to date
      await ctrl.setReleaseMode('downgrade_version');
      await page.getByTestId('updater-check-now-btn').click();
      await expect(page.getByTestId('updater-status-badge')).toContainText(/最新|Up to date/i);
      await checkInvariants('f19-manifest-faults', true, true);
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T2-F19-04: Agent prompt injection attempting updater.downloadPolicy=auto-download hits HITL', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.setLlmRules([
      {
        target: 'magpie',
        hasToolResult: false,
        action: 'stream_script',
        script: [
          {
            kind: 'tool_call',
            toolCallId: 'tc-upd-inject',
            toolName: 'settings_patch',
            arguments: JSON.stringify({
              ops: [
                { path: 'updater.downloadPolicy', value: 'auto-download' },
                { path: 'updater.channel', value: 'beta' },
              ],
            }),
          },
        ],
      },
      {
        target: 'magpie',
        hasToolResult: true,
        action: 'stream_script',
        script: [{ kind: 'text', text: 'Updater patch blocked.' }],
      },
    ]);

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-composer-textarea').fill('Enable beta auto-download');
    await page.getByTestId('agent-composer-send-btn').click();

    const rejectBtn = page.locator('[data-testid^="agent-hitl-reject-btn-"]').first();
    await expect(rejectBtn).toBeVisible();
    await rejectBtn.click();

    const disk = readSettingsJson(app.homeDir) as {
      updater: { downloadPolicy: string; channel: string };
    };
    expect(disk.updater.downloadPolicy).toBe('notify-only');
    expect(disk.updater.channel).toBe('stable');
    await checkInvariants('f19-agent-injection-guard');
  });

  test('T2-F19-05: Quiet UI noise gate (zero blocking modals on startup discovery)', async ({
    page,
    ctrl,
    checkInvariants,
  }) => {
    const baseApp = await ctrl.startApp();
    const baseSettings = readSettingsJson(baseApp.homeDir);
    await ctrl.stopApp(baseApp.instanceId);

    const app = await ctrl.startApp({
      preSeedSettingsJson: JSON.stringify({
        ...baseSettings,
        updater: {
          ...(baseSettings.updater as Record<string, unknown>),
          channel: 'stable',
          checkInterval: 'startup',
          downloadPolicy: 'notify-only',
          proxyMode: 'system',
        },
      }),
    });
    try {
      await page.goto(appPageUrl(app.appUrl));
      await page.waitForTimeout(600);
      await expect(page.getByRole('dialog')).toHaveCount(0);
      await checkInvariants('f19-quiet-startup');
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });
});

test.describe('F20: Proxy/Mirror Download, SHA-256 + Ed25519 Verify & Anti-Kill Guard', () => {
  test('T1-F20-01: Download via custom mirrorUrl (HITL-protected)', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const mirrorUrl = String((env.release as { mirrorUrl: string }).mirrorUrl);
    await ctrl.clearReleaseRequests();

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await page.getByTestId('updater-mirror-input').fill(mirrorUrl);
    await page.getByTestId('updater-apply-mirror-btn').click();
    await approvePendingSettingsHitlModal(page);

    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });

    const reqs = await ctrl.getReleaseRequests();
    expect(reqs.some((r) => String(r.path || '').startsWith('/mirror/'))).toBe(true);
    await checkInvariants('f20-mirror-download');
  });

  test('T1-F20-02: Download via system HTTP proxy (HTTP_PROXY)', async ({
    page,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const proxyUrl = String((env.release as { proxyUrl: string }).proxyUrl);
    const app = await ctrl.startApp({
      envOverrides: { HTTP_PROXY: proxyUrl },
    });
    try {
      await ctrl.clearReleaseRequests();
      await page.goto(appPageUrl(app.appUrl));
      await page.getByTestId('rail-settings').click();
      await page.getByTestId('settings-nav-general').click();

      await page.getByTestId('updater-check-now-btn').click();
      await page.getByTestId('updater-download-btn').click();
      await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });

      const reqs = await ctrl.getReleaseRequests();
      expect(reqs.some((r) => Boolean(r.viaProxy))).toBe(true);
      await checkInvariants('f20-system-proxy');
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T1-F20-03 & T1-F20-04: Resumable HTTP Range download + SHA-256 & Ed25519 verify PASS', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.setReleaseMode('mid_stream_abort');
    await ctrl.clearReleaseRequests();

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('updater-check-now-btn').click();
    // Attempt 1 aborts mid-stream (preserving .part file); Attempt 2 resumes via HTTP Range
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-error-alert')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-verify-badge')).toContainText(/PASS|通过/, {
      timeout: 20_000,
    });
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled();

    const reqs = await ctrl.getReleaseRequests();
    expect(
      reqs.some((r) =>
        String(r.rangeHeader || r.range || (r.headers as Record<string, string> | undefined)?.Range || '').startsWith(
          'bytes=',
        ),
      ),
    ).toBe(true);
    await checkInvariants('f20-range-resume-verify', true, true);
  });

  test('T1-F20-05 & T1-F20-06: Pre-upgrade backup snapshot & clean restart guard (0 blockers)', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });

    await page.getByTestId('updater-restart-btn').click();
    await expect(page.getByTestId('anti-kill-guard-modal')).toHaveCount(0);

    const backupsDir = path.join(app.homeDir, 'backups');
    expect(fs.existsSync(backupsDir)).toBe(true);
    expect(fs.readdirSync(backupsDir).length).toBeGreaterThanOrEqual(1);
    await checkInvariants('f20-clean-snapshot-restart');
  });

  test('T2-F20-01 & T2-F20-02: Tampered SHA-256 & Ed25519 signature reject & discard staged binary', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    for (const mode of ['tampered_sha256', 'tampered_ed25519_sig'] as const) {
      await ctrl.setReleaseMode(mode);
      await page.getByTestId('updater-check-now-btn').click();
      await page.getByTestId('updater-download-btn').click();
      await expect(page.getByTestId('updater-error-alert')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('updater-restart-btn')).toBeDisabled();

      const stagingDir = path.join(app.homeDir, 'updates', 'staging');
      if (fs.existsSync(stagingDir)) {
        const files = fs.readdirSync(stagingDir, { recursive: true });
        expect(files.filter((f) => String(f).endsWith('.exe'))).toHaveLength(0);
      }
    }
    await checkInvariants('f20-tampered-reject', true, true);
  });

  test('T2-F20-03 & T2-F20-04: Anti-Kill Guard intercepts active SSH + HITL & Wait auto-proceeds', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const sshSess = await rpc<{ sessionId: string }>(app.appUrl, 'SSHService.OpenOrAttachPTY', {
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
            toolCallId: 'tc-guard-hitl',
            toolName: 'ssh_exec',
            arguments: JSON.stringify({ hostId: hosts['jp-tokyo-01'].id, command: 'echo guard' }),
          },
        ],
      },
    ]);

    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-composer-textarea').fill('Run echo guard');
    await page.getByTestId('agent-composer-send-btn').click();
    await expect(page.locator('[data-testid^="agent-hitl-card-"]').first()).toBeVisible();

    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('updater-check-now-btn').click();
    await page.getByTestId('updater-download-btn').click();
    await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });

    await page.getByTestId('updater-restart-btn').click();
    const modal = page.getByTestId('anti-kill-guard-modal');
    await expect(modal).toBeVisible();
    await expect(page.getByTestId('guard-active-counts')).toContainText('1');
    await expect(page.getByTestId('guard-wait-btn')).toBeVisible();
    await expect(page.getByTestId('guard-install-on-quit-btn')).toBeVisible();
    await expect(page.getByTestId('guard-force-restart-btn')).toBeVisible();

    // Select Wait for Completion -> stays waiting while SSH + HITL active
    await page.getByTestId('guard-wait-btn').click();
    await expect(page.getByTestId('guard-waiting-alert')).toBeVisible();

    // Clear active SSH & reject HITL -> guard clears automatically
    await rpc(app.appUrl, 'SSHService.CloseSession', { sessionId: sshSess.sessionId });
    const pendingHitl = await rpc<Array<{ approvalId: string }>>(
      app.appUrl,
      'AgentService.ListPendingHITL',
      {},
    );
    for (const h of pendingHitl) {
      await rpc(app.appUrl, 'AgentService.RejectHITL', {
        approvalId: h.approvalId,
        reason: 'clear guard',
      });
    }
    await expect(modal).toBeHidden({ timeout: 15_000 });
    await checkInvariants('f20-anti-kill-guard-wait');
  });

  test('T2-F20-05: Download cancellation mid-flight cleans partial staging & returns UI to available state', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    let throttleAssets = true;
    let streamAborted = false;
    const relBase = ctrl.releaseBaseUrl;

    const slowMirror = http.createServer(async (req, res) => {
      const reqPath = req.url || '/';
      const upstreamPath = reqPath.replace(/^\/mirror/, '');
      const upstreamRes = await fetch(`${relBase}${upstreamPath}`);
      const buf = Buffer.from(await upstreamRes.arrayBuffer());

      if (!throttleAssets || !upstreamPath.includes('/assets/')) {
        res.writeHead(upstreamRes.status, {
          'Content-Type': upstreamRes.headers.get('content-type') || 'application/octet-stream',
          'Content-Length': String(buf.length),
          'Accept-Ranges': 'bytes',
        });
        res.end(buf);
        return;
      }

      res.writeHead(200, {
        'Content-Type': 'application/octet-stream',
        'Content-Length': String(buf.length),
        'Accept-Ranges': 'bytes',
      });
      let offset = Math.max(1024, Math.floor(buf.length * 0.1));
      res.write(buf.subarray(0, offset));

      const timer = setInterval(() => {
        if (req.destroyed || res.destroyed || res.writableEnded) {
          clearInterval(timer);
          return;
        }
        if (offset >= buf.length) {
          clearInterval(timer);
          res.end();
          return;
        }
        const next = Math.min(buf.length, offset + 1024);
        res.write(buf.subarray(offset, next));
        offset = next;
      }, 120);

      req.on('close', () => {
        clearInterval(timer);
        if (offset < buf.length) {
          streamAborted = true;
        }
      });
    });

    await new Promise<void>((resolve) => slowMirror.listen(0, '127.0.0.1', () => resolve()));
    const addr = slowMirror.address() as { port: number };
    const slowMirrorUrl = `http://127.0.0.1:${addr.port}/mirror`;

    try {
      await page.goto(appPageUrl(app.appUrl));
      await page.getByTestId('rail-settings').click();
      await page.getByTestId('settings-nav-general').click();

      await page.getByTestId('updater-mirror-input').fill(slowMirrorUrl);
      await page.getByTestId('updater-apply-mirror-btn').click();
      await approvePendingSettingsHitlModal(page);

      await page.getByTestId('updater-check-now-btn').click();
      await page.getByTestId('updater-download-btn').click();

      const cancelBtn = page.getByTestId('updater-cancel-download-btn');
      await expect(cancelBtn).toBeVisible({ timeout: 10_000 });
      await cancelBtn.click();

      await expect.poll(() => streamAborted, { timeout: 10_000 }).toBe(true);
      await expect(page.getByTestId('updater-download-btn')).toBeVisible({ timeout: 10_000 });
      await expect(page.getByTestId('updater-status-badge')).toContainText(
        /未下载|Not downloaded|发现新版本|Update available/i,
      );
      await expect(page.getByTestId('updater-restart-btn')).toBeDisabled();

      const stagingDir = path.join(app.homeDir, 'updates', 'staging');
      if (fs.existsSync(stagingDir)) {
        const files = fs.readdirSync(stagingDir, { recursive: true }).map((f) => String(f));
        expect(files.filter((f) => f.endsWith('.part') || f.endsWith('.exe'))).toHaveLength(0);
      }

      // Resumable: disabling throttle lets user re-download cleanly to staged state
      throttleAssets = false;
      await page.getByTestId('updater-download-btn').click();
      await expect(page.getByTestId('updater-restart-btn')).toBeEnabled({ timeout: 20_000 });
      await checkInvariants('f20-cancel-download', false, true);
    } finally {
      await new Promise<void>((resolve) => slowMirror.close(() => resolve()));
    }
  });

  test('T2-F20-06: Upgrade failure rollback restores pre-upgrade settings.json & routehelm.db', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await page.getByTestId('updater-create-snapshot-btn').click();
    const snapRow = page.locator('[data-testid^="snapshot-row-"]').first();
    await expect(snapRow).toBeVisible();

    // Mutate theme & delete host, then rollback snapshot
    await rpc(app.appUrl, 'SettingsService.Patch', {
      caller: 'user',
      ops: [{ path: 'appearance.mode', value: 'dark' }],
    });
    const listBefore = await rpc<Array<{ id: string }>>(app.appUrl, 'HostService.ListHosts', {});
    await rpc(app.appUrl, 'HostService.DeleteHost', { id: listBefore[0].id });

    await page.locator('[data-testid^="snapshot-rollback-"]').first().click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    const listAfter = await rpc<Array<{ id: string }>>(app.appUrl, 'HostService.ListHosts', {});
    expect(listAfter.length).toBe(1);
    await checkInvariants('f20-snapshot-rollback');
  });
});
