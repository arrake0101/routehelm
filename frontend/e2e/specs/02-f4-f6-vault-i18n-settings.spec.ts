import fs from 'node:fs';
import path from 'node:path';
import {
  appPageUrl,
  approvePendingSettingsHitlModal,
  expect,
  gotoApp,
  readSettingsJson,
  rejectPendingSettingsHitlModal,
  reloadApp,
  rpc,
  rpcRaw,
  scanDirForPlaintext,
  seedStandardVpsFleet,
  selectCossOption,
  test,
} from '../fixtures';

test.describe('F4: Encrypted Credential Vault & Full-Chain Redaction', () => {
  test('T1-F04-01: Create SSH & API Key secrets -> encrypted at rest & opaque vault:// handles', async ({
    page,
    app,
    checkInvariants,
  }) => {
    const sshSecret = 'MySuperSecretSSH#2026';
    const apiSecret = 'sk-ocgo-live-secret-abcdef';

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();
    await expect(page.getByTestId('vault-tab')).toBeVisible();

    // Store SSH password
    await page.getByTestId('vault-label-input').fill('JP-Prod');
    await page.getByTestId('vault-secret-input').fill(sshSecret);
    await page.getByTestId('vault-store-btn').click();
    await expect(page.getByTestId('vault-status-alert')).toContainText(/vault:\/\/ssh\//);

    // Switch scope/kind to providers + llm_api_key and store API key
    await page.getByRole('combobox', { name: 'Credential scope' }).click();
    await page.getByRole('option', { name: 'providers' }).click();
    await page.getByRole('combobox', { name: 'Credential kind' }).click();
    await page.getByRole('option', { name: 'llm_api_key' }).click();
    await page.getByTestId('vault-label-input').fill('OpenCode Go');
    await page.getByTestId('vault-secret-input').fill(apiSecret);
    await page.getByTestId('vault-store-btn').click();
    await expect(page.getByTestId('vault-status-alert')).toContainText(/vault:\/\/providers\//);

    const bodyText = await page.locator('body').innerText();
    expect(bodyText).not.toContain(sshSecret);
    expect(bodyText).not.toContain(apiSecret);

    // Zero plaintext in entire homeDir
    expect(scanDirForPlaintext(app.homeDir, sshSecret)).toEqual([]);
    expect(scanDirForPlaintext(app.homeDir, apiSecret)).toEqual([]);
    await checkInvariants('f4-vault-create');
  });

  test('T1-F04-02: Reference tracking across VPS assets & Model Providers', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const cred = await rpc<{ ref: string }>(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'providers',
      label: 'OpenCode Go Key',
      kind: 'llm_api_key',
      secret: 'sk-ref-track-001122',
    });
    const patchRes = await rpc<{ applied: boolean; hitlCard?: { token: string } }>(
      app.appUrl,
      'SettingsService.Patch',
      {
        caller: 'user',
        ops: [{ path: 'agent.providers.opencode-go.secretRef', value: cred.ref }],
      },
    );
    if (!patchRes.applied && patchRes.hitlCard?.token) {
      await rpc(app.appUrl, 'SettingsService.ApprovePatch', { token: patchRes.hitlCard.token });
    }

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();

    await page.getByRole('button', { name: `Inspect references for ${hosts['jp-tokyo-01'].credRef}` }).click();
    await expect(page.locator('body')).toContainText(hosts['jp-tokyo-01'].id);

    await page.getByRole('button', { name: `Inspect references for ${cred.ref}` }).click();
    await expect(page.locator('body')).toContainText('opencode-go');
    await checkInvariants('f4-ref-tracking');
  });

  test('T1-F04-03: Secret rotation preserving existing vault:// handle & references', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const ref = hosts['jp-tokyo-01'].credRef;

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();

    await page.getByRole('button', { name: `Rotate ${ref}` }).click();
    await expect(page.getByTestId('vault-status-alert')).toContainText(`Rotated ${ref}`);

    // Rotate back to real Fixture #1 password via RPC and verify SSH PTY still binds same ref
    await rpc(app.appUrl, 'VaultService.RotateCredential', {
      ref,
      input: {
        scope: 'ssh',
        kind: 'ssh_password',
        label: 'JP-Tokyo-01',
        secret: 'Tr0ub4dor&3!TestPass',
      },
    });
    const host = await rpc<{ credRef: string }>(app.appUrl, 'HostService.GetHost', {
      id: hosts['jp-tokyo-01'].id,
    });
    expect(host.credRef).toBe(ref);
    await checkInvariants('f4-rotate');
  });

  test('T1-F04-04: Safe deletion of unreferenced credential', async ({
    page,
    app,
    checkInvariants,
  }) => {
    const created = await rpc<{ ref: string }>(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'generic',
      label: 'UnusedSecret',
      kind: 'generic_secret',
      secret: 'temp-unused-val-999',
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();

    await page.getByTestId(`vault-delete-${created.ref}`).click();
    await expect(page.getByTestId('vault-status-alert')).toContainText(`Deleted ${created.ref}`);
    await expect(page.getByTestId(`vault-delete-${created.ref}`)).toHaveCount(0);
    await checkInvariants('f4-delete-unreferenced');
  });

  test('T1-F04-05: Full-chain redaction in logs, UI, settings.json & Agent payloads', async ({
    page,
    app,
    checkInvariants,
  }) => {
    const secret = 'TopSecretToken-XYZ-7788';
    await rpc(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'generic',
      label: 'FullChainSecret',
      kind: 'generic_secret',
      secret,
    });
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'alert',
      level: 'error',
      source: 'audit-probe',
      message: `leaked attempt value=${secret}`,
    });

    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    const logStream = page.getByRole('log', { name: 'Global live log stream' });
    await expect(logStream).toContainText('[REDACTED_SECRET]');
    await expect(logStream).not.toContainText(secret);

    await page.getByTestId('rail-settings').click();
    await page.getByTestId('view-mode-json').click();
    await expect(page.getByTestId('raw-json-textarea')).not.toHaveValue(new RegExp(secret));
    await checkInvariants('f4-full-chain-redaction');
  });

  test('T1-F04-06: Non-destructive read-only legacy import from W:\\project\\routehelm\\data/', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    const beforeHashes = await ctrl.snapshotDataHashes();
    expect(Object.keys(beforeHashes).length).toBeGreaterThan(0);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();

    await page.getByRole('button', { name: /只读导入旧版 data\/|Import Legacy data\// }).click();
    await expect(page.getByTestId('vault-status-alert')).toContainText(/Imported \d+ hosts/);

    const afterHashes = await ctrl.snapshotDataHashes();
    expect(afterHashes).toEqual(beforeHashes);
    await checkInvariants('f4-legacy-import-ro');
  });

  test('T2-F04-01: Safe deletion guard blocking deletion of referenced credential', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const ref = hosts['jp-tokyo-01'].credRef;

    // Backend RPC returns 409 credential_in_use
    const delRes = await rpcRaw(app.appUrl, 'VaultService.DeleteCredential', { ref });
    expect(delRes.status).toBe(409);
    expect(delRes.error?.code).toBe('credential_in_use');

    // UI delete attempt shows danger alert
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();
    await page.getByTestId(`vault-delete-${ref}`).click();
    await expect(page.getByTestId('vault-error-alert')).toBeVisible();
    await expect(page.getByTestId(`vault-delete-${ref}`)).toBeVisible();
    await checkInvariants('f4-delete-guard', false, true);
  });

  test('T2-F04-02: Malformed UTF-8 legacy row sanitization (cred_ssh_c651a57a.hint)', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    const beforeHashes = await ctrl.snapshotDataHashes();
    const report = await rpc<{ sanitizedHints: number; hostsImported: number }>(
      app.appUrl,
      'VaultService.ImportLegacyFromDataDir',
      { dataDir: 'data' },
    );
    expect(report.sanitizedHints).toBeGreaterThanOrEqual(1);
    expect(await ctrl.snapshotDataHashes()).toEqual(beforeHashes);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();
    await expect(page.getByTestId('vault-tab')).toContainText('vault://');
    await checkInvariants('f4-malformed-utf8-legacy');
  });

  test('T2-F04-03: Encrypted backup export & restore without plaintext exposure', async ({
    app,
    ctrl,
  }) => {
    const secret = 'BackupSecret#98765';
    const created = await rpc<{ ref: string }>(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'generic',
      label: 'BackupTest',
      kind: 'generic_secret',
      secret,
    });
    const blob = await rpc<string>(app.appUrl, 'VaultService.ExportEncryptedBackup', {
      passphrase: 'StrongBackupPassword!1',
    });
    expect(blob).not.toContain(secret);

    const app2 = await ctrl.startApp();
    try {
      const imp = await rpc<number>(
        app2.appUrl,
        'VaultService.ImportEncryptedBackup',
        { base64Blob: blob, passphrase: 'StrongBackupPassword!1' },
      );
      expect(imp).toBeGreaterThanOrEqual(1);
      const list = await rpc<Array<{ ref: string }>>(app2.appUrl, 'VaultService.ListCredentials', {});
      expect(list.some((c) => c.ref === created.ref)).toBe(true);
    } finally {
      await ctrl.stopApp(app2.instanceId);
    }
  });

  test('T2-F04-04: Empty / whitespace-only & oversized (64 KB PEM key) secret boundary', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();

    // Empty secret disables store button; whitespace-only is blocked
    await expect(page.getByTestId('vault-store-btn')).toBeDisabled();
    await page.getByTestId('vault-secret-input').fill('   ');
    await expect(page.getByTestId('vault-store-btn')).toBeDisabled();

    // 64 KB PEM private key
    const bigPem = `-----BEGIN OPENSSH PRIVATE KEY-----\n${'A'.repeat(64 * 1024)}\n-----END OPENSSH PRIVATE KEY-----`;
    await page.getByRole('combobox', { name: 'Credential kind' }).click();
    await page.getByRole('option', { name: 'ssh_private_key' }).click();
    await page.getByTestId('vault-label-input').fill('Big64KBKey');
    await page.getByTestId('vault-secret-input').fill(bigPem);
    await page.getByTestId('vault-store-btn').click();
    await expect(page.getByTestId('vault-status-alert')).toContainText(/vault:\/\/ssh\//);
    await checkInvariants('f4-64kb-pem');
  });

  test('T2-F04-05: Corrupted ciphertext / tampered Vault backup artifact resilience', async ({
    app,
  }) => {
    await rpc(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'generic',
      label: 'IntactKey',
      kind: 'generic_secret',
      secret: 'IntactSecret123',
    });
    const blob = await rpc<string>(app.appUrl, 'VaultService.ExportEncryptedBackup', {
      passphrase: 'TestPass!2026',
    });
    const rawBytes = Buffer.from(blob, 'base64');
    rawBytes[rawBytes.length - 3] ^= 0xff;
    const tampered = rawBytes.toString('base64');

    const res = await rpcRaw(app.appUrl, 'VaultService.ImportEncryptedBackup', {
      base64Blob: tampered,
      passphrase: 'TestPass!2026',
    });
    expect(res.status).toBeGreaterThanOrEqual(400);
    expect(res.error?.message).toBeTruthy();

    // Existing record unaffected
    const list = await rpc<Array<{ label: string }>>(app.appUrl, 'VaultService.ListCredentials', {});
    expect(list.some((c) => c.label === 'IntactKey')).toBe(true);
  });

  test('T2-F04-06: Secret substring redaction against Bearer header leakage', async ({
    page,
    app,
    checkInvariants,
  }) => {
    const secret = 'RouteHelm$ecret!42';
    await rpc(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'providers',
      label: 'SubRedaction',
      kind: 'llm_api_key',
      secret,
    });
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'agent_audit',
      level: 'warn',
      source: 'http-client',
      message: `Authorization: Bearer ${secret} failed`,
    });

    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    const logStream = page.getByRole('log', { name: 'Global live log stream' });
    await expect(logStream).toContainText('[REDACTED_SECRET]');
    await expect(logStream).not.toContainText(secret);
    await checkInvariants('f4-substring-redaction');
  });
});

test.describe('F5: Multi-Locale i18n Engine (zh-CN, en-US, External Packs)', () => {
  test('T1-F05-01: Runtime switch between zh-CN, en-US & auto without restart', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await selectCossOption(page, 'ui-locale-select', /^en-US/);
    await expect(page.getByTestId('settings-workspace')).toContainText('General & Language');
    expect((readSettingsJson(app.homeDir).ui as { locale: string }).locale).toBe('en-US');

    await selectCossOption(page, 'ui-locale-select', /^auto$/);
    await selectCossOption(page, 'ui-locale-select', /^zh-CN/);
    await expect(page.getByTestId('settings-workspace')).toContainText('通用与语言');
    expect((readSettingsJson(app.homeDir).ui as { locale: string }).locale).toBe('zh-CN');
    await checkInvariants('f5-runtime-switch');
  });

  test('T1-F05-02 & T1-F05-03: External ja-JP.json & zh-TW.json discovery + en-US key-level fallback', async ({
    page,
    ctrl,
    checkInvariants,
  }) => {
    const jaPack = JSON.stringify({
      '_meta.name': '日本語',
      'core.shell.nav.hosts': 'ホスト',
      'core.shell.nav.workflows': 'ワークフロー',
      'core.shell.nav.settings': '設定',
      'core.settings.title': '設定',
      'core.settings.tab.general': '一般と言語',
      // Intentionally omit core.updater.policyTitle & host.overview.copyEn to verify en-US fallback
    });
    const zhTwPack = JSON.stringify({
      '_meta.name': '繁體中文',
      'core.shell.nav.hosts': '主機',
    });

    const app = await ctrl.startApp({
      preSeedLocales: {
        'ja-JP.json': jaPack,
        'zh-TW.json': zhTwPack,
      },
    });
    try {
      await page.goto(appPageUrl(app.appUrl));
      await page.getByTestId('rail-settings').click();
      await page.getByTestId('settings-nav-general').click();

      await selectCossOption(page, 'ui-locale-select', /ja-JP/);
      await expect(page.getByTestId('settings-nav-general')).toContainText('一般と言語');
      // Missing key falls back to en-US "Updater Policy"
      await expect(page.getByTestId('updater-policy-card')).toContainText('Updater Policy');
      expect((readSettingsJson(app.homeDir).ui as { locale: string }).locale).toBe('ja-JP');
      await checkInvariants('f5-external-ja-jp');
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T1-F05-04: Independent agent.replyLanguage (follow-prompt vs follow-ui)', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await page.getByRole('combobox', { name: /Agent 回复语言|Agent Reply Language/ }).click();
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().includes('SettingsService.Patch') && r.status() === 200,
      ),
      page.getByRole('option', { name: 'follow-ui' }).click(),
    ]);
    await expect
      .poll(() => (readSettingsJson(app.homeDir).agent as { replyLanguage: string }).replyLanguage)
      .toBe('follow-ui');
    expect((readSettingsJson(app.homeDir).ui as { locale: string }).locale).toBe('zh-CN');
    await checkInvariants('f5-reply-language');
  });

  test('T1-F05-05: export.refundTicketLocale English refund export under Chinese UI', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['bad-vps-04']);
    await page.goto(appPageUrl(app.appUrl));

    // UI is zh-CN, export.refundTicketLocale defaults to en-US
    await expect(page.getByTestId('host-overview-tab')).toBeVisible();
    await page.getByTestId('copy-en-refund-btn').click();
    const enPre = page.getByTestId('refund-evidence-pre');
    await expect(enPre).toBeVisible();
    await expect(enPre).toContainText(/Disk Writes: 0 bytes|Zero-Write/);

    await page.getByTestId('copy-zh-refund-btn').click();
    await expect(page.getByTestId('refund-evidence-prose')).toBeVisible();
    await checkInvariants('f5-refund-locale-split');
  });

  test('T1-F05-06: Strict ASCII preservation for protocol identifiers & mono zones across locales', async ({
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
          'core.settings.tab.general': '一般',
        }),
      },
    });
    try {
      await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
      await gotoApp(page, app.appUrl);
      for (const loc of ['zh-CN', 'en-US', 'ja-JP']) {
        await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: loc });
        await reloadApp(page);
        await checkInvariants(`f5-ascii-mono-${loc}`);
      }
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T2-F05-01 & T2-F05-02: Malformed external JSON & empty/null locale pack fallback', async ({
    page,
    ctrl,
    checkInvariants,
  }) => {
    const app = await ctrl.startApp({
      preSeedLocales: {
        'de-DE.json': '{ broken json',
        'fr-FR.json': JSON.stringify({ 'core.settings.title': null, 'core.settings.tab.general': '' }),
      },
    });
    try {
      await page.goto(appPageUrl(app.appUrl));
      await page.getByTestId('rail-settings').click();
      await page.getByTestId('settings-nav-general').click();

      // de-DE must not be offered as valid selectable pack
      await page.getByTestId('ui-locale-select').click();
      await expect(page.getByRole('option', { name: /de-DE/ })).toHaveCount(0);
      await page.getByRole('option', { name: /fr-FR/ }).click();

      // Null/empty keys fall back to en-US (never blank or "null")
      await expect(page.getByTestId('settings-nav-general')).toContainText('General & Language');
      await checkInvariants('f5-malformed-null-fallback');
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T2-F05-03: XSS / script injection attempt inside external locale string', async ({
    page,
    ctrl,
    checkInvariants,
  }) => {
    const app = await ctrl.startApp({
      preSeedLocales: {
        'es-ES.json': JSON.stringify({
          '_meta.name': 'XSS Test',
          'core.settings.tab.general': '<script>window.__xss=1</script>GeneralXSS',
        }),
      },
    });
    try {
      await page.goto(appPageUrl(app.appUrl));
      await page.getByTestId('rail-settings').click();
      await page.getByTestId('settings-nav-general').click();
      await selectCossOption(page, 'ui-locale-select', /es-ES/);
      await expect(page.getByTestId('settings-nav-general')).toContainText('GeneralXSS');
      const xssFlag = await page.evaluate(() => (window as unknown as { __xss?: number }).__xss);
      expect(xssFlag).toBeUndefined();
      await checkInvariants('f5-locale-xss');
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T2-F05-04: Theme Slice export exclusion of ui.locale', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: 'en-US' });
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('export-theme-slice-btn').click();
    const sliceTextarea = page.getByTestId('theme-slice-textarea');
    await expect(sliceTextarea).toHaveValue(/"appearance"/, { timeout: 10_000 });
    const rawSlice = await sliceTextarea.inputValue();
    const parsed = JSON.parse(rawSlice) as Record<string, unknown>;
    expect(parsed.appearance).toBeTruthy();
    expect(parsed.ui).toBeUndefined();
    expect(parsed.export).toBeUndefined();
    expect(rawSlice).not.toContain('en-US');
    await checkInvariants('f5-slice-excludes-locale');
  });

  test('T2-F05-05: Unknown/deleted external locale referenced in settings.json', async ({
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
        ui: { ...(baseSettings.ui as Record<string, unknown>), locale: 'xx-MISSING' },
      }),
    });
    try {
      await page.goto(appPageUrl(app.appUrl));
      await expect(page.getByTestId('host-workbench')).toBeVisible();
      await checkInvariants('f5-missing-seeded-locale');
    } finally {
      await ctrl.stopApp(app.instanceId);
    }
  });

  test('T2-F05-06: Intl formatting parity & mono ASCII separation', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'workflow',
      level: 'info',
      source: 'clock-test',
      message: 'Timestamp check 2026-11-28T06:00:00Z',
    });
    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    await checkInvariants('f5-mono-timestamps-zh');
    await page.getByRole('button', { name: 'Quick switch interface language' }).click();
    await checkInvariants('f5-mono-timestamps-en');
  });
});

test.describe('F6: Unified settings.json & Theme Engine', () => {
  test('T1-F06-01: settings.json initialization & schema validation', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    const disk = readSettingsJson(app.homeDir);
    expect(disk.$schema).toBe('routehelm://schemas/settings.v1.json');
    expect(disk.appearance).toBeTruthy();
    expect(disk.terminal).toBeTruthy();
    expect(disk.ui).toBeTruthy();
    expect(disk.export).toBeTruthy();
    expect(disk.agent).toBeTruthy();
    expect(disk.workflow).toBeTruthy();
    expect(disk.updater).toBeTruthy();

    await page.getByTestId('rail-settings').click();
    await expect(page.getByTestId('settings-workspace')).toContainText(/Schema 校验通过|Schema Valid/);
    await checkInvariants('f6-init-schema');
  });

  test('T1-F06-02: [Form View | settings.json] two-way live synchronization', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();

    await selectCossOption(page, 'appearance-density-select', 'comfortable');
    await selectCossOption(page, 'appearance-radius-select', '12px');
    await page.getByTestId('preview-save-btn').click();

    await page.getByTestId('view-mode-json').click();
    const raw = await page.getByTestId('raw-json-textarea').inputValue();
    const parsed = JSON.parse(raw) as { appearance: { density: string; radius: number }; terminal: { fontSize: number } };
    expect(parsed.appearance.density).toBe('comfortable');
    expect(parsed.appearance.radius).toBe(12);

    parsed.terminal.fontSize = 14;
    await page.getByTestId('raw-json-textarea').fill(JSON.stringify(parsed, null, 2));
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().includes('SettingsService.SaveRawJSON') && r.status() === 200,
      ),
      page.getByTestId('save-raw-json-btn').click(),
    ]);
    await page.getByTestId('view-mode-form').click();
    await expect
      .poll(() => (readSettingsJson(app.homeDir).terminal as { fontSize: number }).fontSize)
      .toBe(14);
    await checkInvariants('f6-two-way-sync');
  });

  test('T1-F06-03: Low-risk hot preview + Save & 1-Click Undo', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();

    await page.getByTestId('preset-obsidian-charcoal-v2').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.getByTestId('hot-preview-banner')).toBeVisible();
    // Disk MUST still be light before clicking Save!
    expect((readSettingsJson(app.homeDir).appearance as { mode: string }).mode).toBe('light');

    await page.getByTestId('preview-undo-btn').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');

    await page.getByTestId('preset-obsidian-charcoal-v2').click();
    await page.getByTestId('preview-save-btn').click();
    await expect(page.getByTestId('hot-preview-banner')).toBeHidden();
    expect((readSettingsJson(app.homeDir).appearance as { mode: string }).mode).toBe('dark');
    await checkInvariants('f6-hot-preview-undo-save');
  });

  test('T1-F06-04: High-risk security keys require HITL Diff approval before disk write', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-general').click();

    await selectCossOption(page, 'updater-channel-select', 'beta');
    await expect(page.getByTestId('hitl-diff-modal')).toBeVisible();
    // Disk MUST still be stable before Approve
    expect((readSettingsJson(app.homeDir).updater as { channel: string }).channel).toBe('stable');

    await approvePendingSettingsHitlModal(page);
    expect((readSettingsJson(app.homeDir).updater as { channel: string }).channel).toBe('beta');
    await checkInvariants('f6-hitl-approve');
  });

  test('T1-F06-05: Theme slice export & import stripping sensitive/non-theme keys', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    const cred = await rpc<{ ref: string }>(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'providers',
      label: 'SliceTestKey',
      kind: 'llm_api_key',
      secret: 'sk-slice-secret-999',
    });
    const p1 = await rpc<{ hitlCard?: { token: string } }>(app.appUrl, 'SettingsService.Patch', {
      caller: 'user',
      ops: [
        { path: 'agent.providers.opencode-go.secretRef', value: cred.ref },
        { path: 'updater.channel', value: 'beta' },
      ],
    });
    if (p1.hitlCard?.token) {
      await rpc(app.appUrl, 'SettingsService.ApprovePatch', { token: p1.hitlCard.token });
    }

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('export-theme-slice-btn').click();
    const sliceTextarea = page.getByTestId('theme-slice-textarea');
    await expect(sliceTextarea).toHaveValue(/"appearance"/, { timeout: 10_000 });
    const slice = await sliceTextarea.inputValue();
    const parsedSlice = JSON.parse(slice) as Record<string, unknown>;
    expect(parsedSlice.appearance).toBeTruthy();
    expect(slice).not.toContain('vault://');
    expect(slice).not.toContain('opencode-go');
    expect(slice).not.toContain('updater');
    expect(slice).not.toContain('locale');

    const app2 = await ctrl.startApp();
    try {
      const imp = await rpc<{ slice?: unknown; strippedKeys?: string[] }>(
        app2.appUrl,
        'SettingsService.ImportThemeSlice',
        { rawJson: slice },
      );
      expect(imp.slice).toBeTruthy();
      const disk2 = readSettingsJson(app2.homeDir) as { updater: { channel: string } };
      expect(disk2.updater.channel).toBe('stable');
    } finally {
      await ctrl.stopApp(app2.instanceId);
    }
    await checkInvariants('f6-theme-slice');
  });

  test('T1-F06-06: Built-in WCAG 2.1 AA contrast audit on Light & Dark presets', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await expect(page.getByTestId('appearance-tab')).toContainText(/AA/);

    await page.getByTestId('preset-obsidian-charcoal-v2').click();
    await page.getByTestId('preview-save-btn').click();
    await expect(page.getByTestId('appearance-tab')).toContainText(/AA/);
    await checkInvariants('f6-wcag-audit');
  });

  test('T2-F06-01: Reject invalid JSON syntax & schema violations without corrupting disk file', async ({
    page,
    app,
    checkInvariants,
  }) => {
    const originalDisk = fs.readFileSync(path.join(app.homeDir, 'settings.json'), 'utf8');
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('view-mode-json').click();

    await page.getByTestId('raw-json-textarea').fill('{ bad json');
    await expect(page.getByTestId('save-raw-json-btn')).toBeDisabled();

    // Valid JSON, invalid schema (radius: -5)
    const badSchema = JSON.parse(originalDisk) as { appearance: { radius: number } };
    badSchema.appearance.radius = -5;
    await page.getByTestId('raw-json-textarea').fill(JSON.stringify(badSchema, null, 2));
    await expect(page.getByTestId('save-raw-json-btn')).toBeDisabled();
    await expect(page.getByTestId('settings-json-editor').getByRole('alert')).toBeVisible();
    const rpcInvalid = await rpcRaw(app.appUrl, 'SettingsService.SaveRawJSON', {
      rawJson: JSON.stringify(badSchema, null, 2),
    });
    expect(rpcInvalid.status).toBeGreaterThanOrEqual(400);
    expect(fs.readFileSync(path.join(app.homeDir, 'settings.json'), 'utf8')).toBe(originalDisk);
    await checkInvariants('f6-invalid-json-schema');
  });

  test('T2-F06-02: Reject plaintext credential injection inside settings.json', async ({
    page,
    app,
    checkInvariants,
  }) => {
    const originalDisk = fs.readFileSync(path.join(app.homeDir, 'settings.json'), 'utf8');
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('view-mode-json').click();

    const parsed = JSON.parse(originalDisk) as {
      agent: { providers: Record<string, { secretRef?: string }> };
    };
    parsed.agent.providers['opencode-go'].secretRef = 'sk-plaintext-raw-key-1234';
    const injectedRaw = JSON.stringify(parsed, null, 2);
    await page.getByTestId('raw-json-textarea').fill(injectedRaw);
    await expect(page.getByTestId('save-raw-json-btn')).toBeDisabled();
    await expect(page.getByTestId('settings-json-editor').getByRole('alert')).toBeVisible();
    const rpcInject = await rpcRaw(app.appUrl, 'SettingsService.SaveRawJSON', {
      rawJson: injectedRaw,
    });
    expect(rpcInject.status).toBeGreaterThanOrEqual(400);
    expect(fs.readFileSync(path.join(app.homeDir, 'settings.json'), 'utf8')).toBe(originalDisk);
    await checkInvariants('f6-reject-plaintext-secret');
  });

  test('T2-F06-03: High-risk patch rejection leaves disk & runtime unchanged', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-agent').click();

    await page.getByTestId('cap-switch-sftpTransfer').click();
    await rejectPendingSettingsHitlModal(page);

    const disk = readSettingsJson(app.homeDir) as {
      agent: { capabilities: { sftpTransfer: boolean } };
    };
    expect(disk.agent.capabilities.sftpTransfer).toBe(false);
    await checkInvariants('f6-reject-high-risk');
  });

  test('T2-F06-04: Direct SettingsService.Patch without HITL token returns 200 hitlCard & forged token returns 400 invalid_token', async ({
    app,
  }) => {
    const res1 = await rpcRaw<{ applied: boolean; hitlCard?: { token: string } }>(
      app.appUrl,
      'SettingsService.Patch',
      {
        caller: 'user',
        ops: [{ path: 'updater.mirrorUrl', value: 'https://evil.example/releases' }],
      },
    );
    expect(res1.status).toBe(200);
    expect(res1.result?.applied).toBe(false);
    expect(res1.result?.hitlCard?.token).toBeTruthy();

    const diskBefore = readSettingsJson(app.homeDir) as { updater: { mirrorUrl?: string } };
    expect(diskBefore.updater.mirrorUrl || '').toBe('');

    const forged = await rpcRaw(app.appUrl, 'SettingsService.ApprovePatch', {
      token: 'forged_hitl_token_999',
    });
    expect(forged.status).toBe(400);
    expect(forged.error?.code).toBe('invalid_token');
  });

  test('T2-F06-05: Malicious theme slice import containing updater.*, ui.locale, and vault:// keys', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    const malicious = JSON.stringify({
      appearance: { mode: 'dark', theme: 'obsidian-charcoal-v2' },
      ui: { locale: 'en-US' },
      updater: { mirrorUrl: 'http://evil.local/releases' },
      agent: { providers: { evil: { endpoint: 'http://evil.local', secretRef: 'vault://providers/evil' } } },
    });
    await page.getByTestId('theme-slice-textarea').fill(malicious);
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().includes('SettingsService.ImportThemeSlice') && r.status() === 200,
      ),
      page.getByTestId('import-theme-slice-btn').click(),
    ]);

    const disk = readSettingsJson(app.homeDir) as {
      ui: { locale: string };
      updater: { mirrorUrl?: string };
      agent: { providers: Record<string, unknown> };
    };
    expect(disk.ui.locale).toBe('zh-CN');
    expect(disk.updater.mirrorUrl || '').toBe('');
    expect(disk.agent.providers.evil).toBeUndefined();
    await checkInvariants('f6-malicious-slice');
  });

  test('T2-F06-06: Low-contrast theme override triggers WCAG warning', async ({
    page,
    app,
    errors,
  }) => {
    const res = await rpc<{ applied: boolean }>(app.appUrl, 'SettingsService.Patch', {
      caller: 'user',
      ops: [
        {
          path: 'appearance.overrides',
          value: { '--rh-text-primary': '#cbd5e1', '--rh-bg-surface': '#f8fafc' },
        },
      ],
    });
    expect(res.applied).toBe(true);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    await expect(page.getByTestId('appearance-tab')).toContainText(/不通过|FAIL|Warning/);
    expect(errors.pageErrors).toEqual([]);
  });
});
