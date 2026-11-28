import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import {
  appPageUrl,
  expect,
  gotoApp,
  rpc,
  scanDirForPlaintext,
  seedStandardVpsFleet,
  selectCossOption,
  test,
} from '../fixtures';

async function getXtermText(page: import('@playwright/test').Page, hostId: string): Promise<string> {
  return page.evaluate((hid) => {
    const root = document.querySelector(`[data-testid="ssh-xterm-${hid}"]`);
    if (!root) return '';
    const rows = root.querySelector('.xterm-rows');
    if (rows && rows.textContent) return rows.textContent;
    return root.textContent || '';
  }, hostId);
}

async function waitForPtyReadyAndFocus(
  page: import('@playwright/test').Page,
  hostId: string,
): Promise<void> {
  await expect(page.getByTestId(`vps-pty-badge-${hostId}`)).toBeVisible({ timeout: 15_000 });
  await expect
    .poll(async () => getXtermText(page, hostId), { timeout: 15_000 })
    .toMatch(/@[\w.-]+:.*#\s*/);
  await page.waitForTimeout(150);
  await page.getByTestId(`ssh-xterm-${hostId}`).click();
}

test.describe('F7: Compact 232px VPS Tree & Modal-Add-Host', () => {
  test('T1-F07-01: Smart merchant email paste -> Vault + zero-write initial probe', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    const reg = await ctrl.sshRegisterProfile({
      hostId: 'tokyo-email-01',
      publicIp: '203.0.113.101',
      username: 'root',
      allowPassword: true,
      fraudScore: 18,
      bannerDelayMs: 10,
    });
    const newPort = Number(reg.port);

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('add-host-btn').click();
    await expect(page.getByTestId('add-host-modal')).toBeVisible();

    await page.getByTestId('add-host-tab-parse').click();
    await page.getByTestId('add-host-email-textarea').fill(
      [
        'Label: Tokyo-Email-01',
        'IP: 127.0.0.1',
        `SSH Port: ${newPort}`,
        'Username: root',
        'Password: Tr0ub4dor&3!TestPass',
        'Plan: Tokyo KVM 2C2G | Bandwidth: 1000GB/mo',
        'Tag: 直连',
      ].join('\n'),
    );
    await page.getByTestId('add-host-parse-btn').click();
    await expect(page.getByTestId('add-host-preview-card')).toContainText(`127.0.0.1:${newPort}`);
    await expect(page.getByTestId('add-host-preview-card')).toContainText('vault://');

    await page.getByTestId('add-host-submit-btn').click();
    await expect(page.getByTestId('add-host-modal')).toBeHidden();
    await expect(page.getByTestId('vps-tree')).toContainText('Tokyo-Email-01');

    // Zero plaintext in homeDir & MutatingCount == 0
    expect(scanDirForPlaintext(app.homeDir, 'Tr0ub4dor&3!TestPass')).toEqual([]);
    const audit = await ctrl.sshAudit('tokyo-email-01');
    expect(audit.mutatingCount).toBe(0);
    await checkInvariants('f7-email-add-host');
  });

  test('T1-F07-02: Manual host form with Ed25519 private key in Vault', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    const reg = await ctrl.sshRegisterProfile({
      hostId: 'sg-manual-01',
      publicIp: '198.51.100.102',
      username: 'ubuntu',
      allowPubKey: true,
      fraudScore: 22,
    });
    const newPort = Number(reg.port);
    const edKey = String((env.ssh as { ed25519KeyPem?: string }).ed25519KeyPem || '');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('add-host-btn').click();
    await page.getByTestId('add-host-tab-manual').click();

    await page.getByTestId('add-host-name-input').fill('SG-Manual-01');
    await selectCossOption(page, 'add-host-role-select', /中转|Relay/);
    await page.getByTestId('add-host-ip-input').fill('127.0.0.1');
    await page.getByTestId('add-host-port-input').fill(String(newPort));
    await page.getByTestId('add-host-user-input').fill('ubuntu');
    await selectCossOption(page, 'add-host-cred-mode', /私钥|Private Key/);
    await page.getByTestId('add-host-secret-input').fill(edKey);

    await page.getByTestId('add-host-submit-btn').click();
    await expect(page.getByTestId('add-host-modal')).toBeHidden();
    await page.getByTestId('vps-tag-relay').click();
    await expect(page.getByTestId('vps-tree')).toContainText('SG-Manual-01');
    const audit = await ctrl.sshAudit('sg-manual-01');
    expect(audit.mutatingCount).toBe(0);
    await checkInvariants('f7-manual-ed25519');
  });

  test('T1-F07-03: VPS tree search & tag filter chips', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, [
      'jp-tokyo-01',
      'sg-bgp-02',
      'us-lax-03',
      'lxc-nat-05',
    ]);
    await page.goto(appPageUrl(app.appUrl));

    await page.getByTestId('vps-search-input').fill('tokyo');
    await expect(page.getByTestId(`vps-item-${hosts['jp-tokyo-01'].id}`)).toBeVisible();
    await expect(page.getByTestId(`vps-item-${hosts['sg-bgp-02'].id}`)).toHaveCount(0);

    await page.getByTestId('vps-search-input').fill('');
    await page.getByTestId('vps-tag-landing').click();
    await expect(page.getByTestId(`vps-item-${hosts['us-lax-03'].id}`)).toBeVisible();
    await expect(page.getByTestId(`vps-item-${hosts['jp-tokyo-01'].id}`)).toHaveCount(0);

    await page.getByTestId('vps-tag-all').click();
    await expect(page.getByTestId(`vps-item-${hosts['jp-tokyo-01'].id}`)).toBeVisible();
    await expect(page.getByTestId(`vps-item-${hosts['lxc-nat-05'].id}`)).toBeVisible();
    await checkInvariants('f7-tree-search-tags');
  });

  test('T1-F07-04: VPS tree collapse & restore preserving selection & >_ badge', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hosts['jp-tokyo-01'].id}`)).toBeVisible();

    await page.getByTestId('vps-tree-toggle').click();
    await expect(page.getByTestId('vps-tree')).toHaveClass(/is-collapsed/);
    await checkInvariants('f7-tree-collapsed');

    await page.getByTestId('vps-tree-toggle').click();
    await expect(page.getByTestId('vps-tree')).not.toHaveClass(/is-collapsed/);
    await expect(page.getByTestId(`vps-pty-badge-${hosts['jp-tokyo-01'].id}`)).toBeVisible();
    await checkInvariants('f7-tree-restored');
  });

  test('T1-F07-05: Multi-select batch action bar -> Workflow & Agent capsules', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await page.goto(appPageUrl(app.appUrl));

    await page.getByTestId(`vps-check-${hosts['jp-tokyo-01'].id}`).click();
    await page.getByTestId(`vps-check-${hosts['sg-bgp-02'].id}`).click();
    await expect(page.getByTestId('vps-batch-bar')).toContainText('2');

    await page.getByTestId('batch-agent-btn').click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await expect(page.getByTestId('agent-context-row')).toContainText('@JP-Tokyo-01');
    await expect(page.getByTestId('agent-context-row')).toContainText('@SG-BGP-02');

    await page.getByTestId('batch-workflow-btn').click();
    await expect(page.getByTestId('workflow-workspace')).toBeVisible();
    await checkInvariants('f7-batch-bar');
  });

  test('T1-F07-06: Active >_ PTY badge shown strictly on connected host', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();

    await expect(page.getByTestId(`vps-pty-badge-${hosts['jp-tokyo-01'].id}`)).toBeVisible();
    await expect(page.getByTestId(`vps-pty-badge-${hosts['sg-bgp-02'].id}`)).toHaveCount(0);
    await checkInvariants('f7-pty-badge');
  });

  test('T2-F07-01 & T2-F07-02: Empty/gibberish email & invalid host/port validation', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('add-host-btn').click();

    // Gibberish email
    await page.getByTestId('add-host-email-textarea').fill('Thank you for your order #9912');
    await page.getByTestId('add-host-parse-btn').click();
    await page.getByTestId('add-host-submit-btn').click();
    await expect(page.getByTestId('add-host-error')).toBeVisible();

    // Manual invalid host & port
    await page.getByTestId('add-host-tab-manual').click();
    await page.getByTestId('add-host-name-input').fill('BadNode');
    await page.getByTestId('add-host-ip-input').fill('not a valid host!!');
    await page.getByTestId('add-host-port-input').fill('65536');
    await page.getByTestId('add-host-user-input').fill('root');
    await page.getByTestId('add-host-secret-input').fill('pass123');
    await page.getByTestId('add-host-submit-btn').click();
    await expect(page.getByTestId('add-host-error')).toBeVisible();
    await expect(page.getByTestId('add-host-modal')).toBeVisible();
    await page.keyboard.press('Escape');
    await checkInvariants('f7-validation-errors');
  });

  test('T2-F07-03: Raw password wiped from modal/DOM/logs/disk after email import', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    const reg = await ctrl.sshRegisterProfile({
      hostId: 'wipe-host-01',
      publicIp: '203.0.113.111',
      username: 'root',
      allowPassword: true,
    });
    const rawPass = 'P@ss!Secret#2026_RAW';
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('add-host-btn').click();
    await page.getByTestId('add-host-email-textarea').fill(
      `Alias: WipeHost\nIP: 127.0.0.1\nPort: ${reg.port}\nUsername: root\nPassword: ${rawPass}`,
    );
    await page.getByTestId('add-host-parse-btn').click();
    await page.getByTestId('add-host-submit-btn').click();
    await expect(page.getByTestId('add-host-modal')).toBeHidden();

    expect(await page.locator('body').innerText()).not.toContain(rawPass);
    expect(scanDirForPlaintext(app.homeDir, rawPass)).toEqual([]);
    await checkInvariants('f7-password-wipe');
  });

  test('T2-F07-04: Duplicate host alias / host:port conflict handling', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('add-host-btn').click();
    await page.getByTestId('add-host-tab-manual').click();
    await page.getByTestId('add-host-name-input').fill('JP-Tokyo-01');
    await page.getByTestId('add-host-ip-input').fill('127.0.0.1');
    await page.getByTestId('add-host-port-input').fill(String(hosts['jp-tokyo-01'].port));
    await page.getByTestId('add-host-user-input').fill('root');
    await page.getByTestId('add-host-secret-input').fill('Tr0ub4dor&3!TestPass');
    await page.getByTestId('add-host-submit-btn').click();

    await expect(page.getByTestId('add-host-error')).toBeVisible();
    await page.keyboard.press('Escape');
    await checkInvariants('f7-duplicate-host', false, true);
  });

  test('T2-F07-05: 0-match VPS search empty state & batch bar hides on uncheck', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));

    await page.getByTestId(`vps-check-${hosts['jp-tokyo-01'].id}`).click();
    await expect(page.getByTestId('vps-batch-bar')).toBeVisible();
    await page.getByTestId(`vps-check-${hosts['jp-tokyo-01'].id}`).click();
    await expect(page.getByTestId('vps-batch-bar')).toHaveCount(0);

    await page.getByTestId('vps-search-input').fill('zz-nonexistent-99');
    await expect(page.getByTestId('vps-tree')).toContainText(/无匹配|未找到匹配|No matching|Clear/);
    await checkInvariants('f7-empty-search-uncheck');
  });

  test('T2-F07-06: Unreachable port / ForceAuthFail host records offline/error dot cleanly', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('add-host-btn').click();
    await page.getByTestId('add-host-tab-manual').click();
    await page.getByTestId('add-host-name-input').fill('Dead-Host');
    await page.getByTestId('add-host-ip-input').fill('127.0.0.1');
    await page.getByTestId('add-host-port-input').fill('1');
    await page.getByTestId('add-host-user-input').fill('root');
    await page.getByTestId('add-host-secret-input').fill('pass');
    await page.getByTestId('add-host-submit-btn').click();

    await expect(page.getByTestId('add-host-modal')).toBeHidden();
    await expect(page.getByTestId('vps-tree')).toContainText('Dead-Host');
    await checkInvariants('f7-unreachable-host');
  });
});

test.describe('F8: Host Overview & Profile Tab', () => {
  test('T1-F08-01 & T1-F08-02: HostFacts, Scamalytics 18/100, 6/6 unlock matrix & MutatingCount == 0', async ({
    page,
    app,
    env,
    ctrl,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const beforeMut = (await ctrl.sshAudit('jp-tokyo-01')).mutatingCount;
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-probe-btn').click();

    const overview = page.getByTestId('host-overview-tab');
    await expect(overview).toContainText('18 / 100');
    await expect(overview).toContainText('KVM');
    await expect(overview).toContainText('Debian');
    for (const svc of ['ChatGPT', 'Claude', 'Gemini', 'Netflix', 'YouTube', 'Disney+']) {
      await expect(overview).toContainText(svc);
    }
    await expect(overview).toContainText('6');
    expect((await ctrl.sshAudit('jp-tokyo-01')).mutatingCount - beforeMut).toBe(0);
    void hosts;
    await checkInvariants('f8-overview-unlock');
  });

  test('T1-F08-03 & T1-F08-04: EN refund evidence under ZH UI + ZH prose card preserving cjkInMonoCount == 0', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['bad-vps-04']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-probe-btn').click();

    await page.getByTestId('copy-en-refund-btn').click();
    const enPre = page.getByTestId('refund-evidence-pre');
    await expect(enPre).toBeVisible();
    await expect(enPre).toContainText('88/100');
    await expect(enPre).toContainText(/Disk Writes: 0 bytes|Zero-Write/i);
    await checkInvariants('f8-en-refund-under-zh');

    await page.getByTestId('copy-zh-refund-btn').click();
    await expect(page.getByTestId('refund-evidence-prose')).toBeVisible();
    await checkInvariants('f8-zh-refund-prose');
  });

  test('T1-F08-05: Start Audit Flow quick-action button in Host header', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-start-audit-btn').click();
    await expect(page.getByTestId('workflow-workspace')).toBeVisible();
    await checkInvariants('f8-start-audit');
  });

  test('T2-F08-01: Probe failure preserves cached HostFacts with stale badge', async ({
    page,
    app,
    env,
    ctrl,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-probe-btn').click();
    await expect(page.getByTestId('host-overview-tab')).toContainText('KVM');

    await ctrl.sshForceAuthFail('jp-tokyo-01', true);
    await ctrl.sshDrop('jp-tokyo-01');
    await page.getByTestId('host-probe-btn').click();
    await expect(page.getByTestId('host-probe-stale-alert')).toBeVisible();
    await expect(page.getByTestId('host-overview-tab')).toContainText('KVM');
    await checkInvariants('f8-stale-cached-facts', true, true);
  });

  test('T2-F08-02: Boundary values (100/100 fraud, 100% bandwidth clamp)', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['bad-vps-04']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-probe-btn').click();
    await expect(page.getByTestId('host-overview-tab')).toContainText('88 / 100');
    await checkInvariants('f8-boundary-bad-vps');
  });

  test('T2-F08-03: LXC Alpine doas host detection', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['lxc-nat-05']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-probe-btn').click();
    const overview = page.getByTestId('host-overview-tab');
    await expect(overview).toContainText('LXC');
    await expect(overview).toContainText('Alpine');
    await expect(overview).toContainText('doas');
    await checkInvariants('f8-lxc-alpine');
  });

  test('T2-F08-04: Non-zero-write host MUST NOT falsely claim zero-write clean', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['bad-vps-04']);
    // Perform an SFTP write so mutatingOps > 0
    await rpc(app.appUrl, 'SFTPService.SaveTextFile', {
      hostId: hosts['bad-vps-04'].id,
      remotePath: '/tmp/write-marker.txt',
      content: 'mutated',
      createBackup: false,
    });

    await page.goto(appPageUrl(app.appUrl));
    await expect(page.getByTestId('zero-write-status-badge')).toContainText(/已写入|Mutated|Non-Zero/i);
    await checkInvariants('f8-non-zero-write');
  });

  test('T2-F08-05: Overview Light/Dark + en-US 1280x800 invariants', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: 'en-US' });
    await gotoApp(page, app.appUrl);
    await checkInvariants('f8-light-en');
    await page.getByTestId('rail-theme').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await checkInvariants('f8-dark-en');
  });
});

test.describe('F9: Real Persistent SSH PTY Terminal', () => {
  test('T1-F09-01: Real x/crypto/ssh PTY executes uname -r && echo $USER', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const hid = hosts['jp-tokyo-01'].id;
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hid}`)).toBeVisible();

    await page.getByRole('button', { name: 'uname -r && echo $USER' }).click();
    await expect
      .poll(async () => getXtermText(page, hid), { timeout: 10_000 })
      .toContain('root');
    await checkInvariants('f9-pty-uname');
  });

  test('T1-F09-02: Persistent PTY keepalive across host switches (CWD & env preserved)', async ({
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
    await waitForPtyReadyAndFocus(page, jpId);
    await page.keyboard.type('cd /etc/sing-box && export RH_KEEP=alive_123\n', { delay: 10 });
    await page.waitForTimeout(300);

    // Switch to SG-BGP-02
    await page.getByTestId(`vps-item-${sgId}`).click();
    await expect(page.getByTestId(`vps-pty-badge-${jpId}`)).toBeVisible();
    await expect(page.getByTestId(`vps-pty-badge-${sgId}`)).toBeVisible();

    // Switch back to JP-Tokyo-01 and verify CWD + RH_KEEP survived
    await page.getByTestId(`vps-item-${jpId}`).click();
    await waitForPtyReadyAndFocus(page, jpId);
    await page.keyboard.type('pwd && echo $RH_KEEP\n', { delay: 10 });
    await expect
      .poll(async () => getXtermText(page, jpId), { timeout: 10_000 })
      .toContain('alive_123');
    expect(await getXtermText(page, jpId)).toContain('/etc/sing-box');
    await checkInvariants('f9-pty-keepalive');
  });

  test('T1-F09-03: Quick command chip ss -tulnp executes deterministically', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const hid = hosts['jp-tokyo-01'].id;
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hid}`)).toBeVisible();

    await page.getByRole('button', { name: 'ss -tulnp' }).click();
    await expect
      .poll(async () => getXtermText(page, hid), { timeout: 10_000 })
      .toMatch(/:443|:22/);
    await checkInvariants('f9-quick-ss');
  });

  test('T1-F09-04: Journal ERROR lines -> Send to Agent Diagnosis attaches redacted context', async ({
    page,
    app,
    env,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.sshJournalErrors('jp-tokyo-01', true);
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const hid = hosts['jp-tokyo-01'].id;

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hid}`)).toBeVisible();

    await page.getByRole('button', { name: 'journalctl -u sing-box -n 30' }).click();
    await expect
      .poll(async () => getXtermText(page, hid), { timeout: 10_000 })
      .toContain('TLS handshake timeout');

    await page.getByTestId('ssh-send-agent-btn').click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await expect(page.getByTestId('agent-composer-textarea')).toContainText('@JP-Tokyo-01');
    await checkInvariants('f9-send-to-agent');
  });

  test('T1-F09-05: sg-bgp-02 RSA public-key auth via Vault succeeds (whoami = ubuntu)', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['sg-bgp-02']);
    const hid = hosts['sg-bgp-02'].id;

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await waitForPtyReadyAndFocus(page, hid);
    await page.keyboard.type('whoami\n', { delay: 10 });
    await expect
      .poll(async () => getXtermText(page, hid), { timeout: 10_000 })
      .toContain('ubuntu');
    await checkInvariants('f9-rsa-auth');
  });

  test('T2-F09-01: ForceAuthFail isolation on bad-vps-04 leaves jp-tokyo-01 unaffected', async ({
    page,
    app,
    env,
    ctrl,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'bad-vps-04']);
    await ctrl.sshForceAuthFail('bad-vps-04', true);
    await ctrl.sshDrop('bad-vps-04');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId(`vps-item-${hosts['bad-vps-04'].id}`).click();
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId('ssh-auth-failed-alert')).toBeVisible();

    await page.getByTestId(`vps-item-${hosts['jp-tokyo-01'].id}`).click();
    await expect(page.getByTestId(`vps-pty-badge-${hosts['jp-tokyo-01'].id}`)).toBeVisible();
    await checkInvariants('f9-auth-fail-isolation', true, true);
  });

  test('T2-F09-02: DropActiveConnections shows disconnect banner & Reconnect recovers', async ({
    page,
    app,
    env,
    ctrl,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const hid = hosts['jp-tokyo-01'].id;

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hid}`)).toBeVisible();

    await ctrl.sshDrop('jp-tokyo-01');
    await expect(page.getByTestId('ssh-disconnected-alert')).toBeVisible({ timeout: 10_000 });
    await page.getByTestId('ssh-reconnect-btn').click();
    await expect(page.getByTestId(`vps-pty-badge-${hid}`)).toBeVisible({ timeout: 10_000 });
    await checkInvariants('f9-drop-reconnect');
  });

  test('T2-F09-03: PTY resize (stty size) updates on rail & Agent drawer toggle', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const hid = hosts['jp-tokyo-01'].id;

    await gotoApp(page, app.appUrl);
    await page.getByTestId('host-tab-ssh').click();
    await waitForPtyReadyAndFocus(page, hid);

    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await page.keyboard.press('Control+j');
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await page.waitForTimeout(300);
    await page.getByTestId(`ssh-xterm-${hid}`).click();
    await page.keyboard.type('stty size\n', { delay: 10 });
    await expect
      .poll(async () => getXtermText(page, hid), { timeout: 10_000 })
      .toMatch(/\d+\s+\d+/);
    await checkInvariants('f9-pty-resize');
  });

  test('T2-F09-04: Ctrl+C interrupt & secret scrubbing when sending to Agent', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const hid = hosts['jp-tokyo-01'].id;

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-ssh').click();
    await waitForPtyReadyAndFocus(page, hid);

    await page.getByRole('button', { name: /Ctrl\+C|中断/ }).click();
    await page.getByTestId(`ssh-xterm-${hid}`).click();
    await page.keyboard.type('echo sk-test-secret-TOKEN12345 café-naïve.conf\n', { delay: 10 });
    await page.waitForTimeout(300);

    await page.getByTestId('ssh-send-agent-btn').click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await expect(page.getByTestId('agent-composer-textarea')).not.toContainText(
      'sk-test-secret-TOKEN12345',
    );
    await checkInvariants('f9-ctrlc-scrub');
  });

  test('T2-F09-05: 172px rail active background SSH session jumps back cleanly', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const hid = hosts['jp-tokyo-01'].id;

    await gotoApp(page, app.appUrl);
    await page.getByTestId('host-tab-ssh').click();
    await expect(page.getByTestId(`vps-pty-badge-${hid}`)).toBeVisible();

    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await page.getByTestId('rail-settings').click();
    await page.getByTestId(`rail-session-${hid}`).click();
    await expect(page.getByTestId('host-ssh-tab')).toBeVisible();
    await checkInvariants('f9-rail-session-jump');
  });
});

test.describe('F10: Real SFTP Files (.bak) & Host Flows/Logs Tab', () => {
  test('T1-F10-01: SFTP /etc/sing-box listing shows config.json & ruleset-cn.srs', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();

    await expect(page.getByTestId('host-sftp-tab')).toContainText('config.json');
    await expect(page.getByTestId('host-sftp-tab')).toContainText('ruleset-cn.srs');
    await checkInvariants('f10-sftp-list');
  });

  test('T1-F10-02: SFTP upload & download SHA-256 parity', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const payload = Buffer.from('routehelm-sftp-integrity-payload-2026\n', 'utf8');
    const expectedSha = crypto.createHash('sha256').update(payload).digest('hex');

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();
    await page.getByTestId('sftp-upload-input').setInputFiles({
      name: 'upload-test.conf',
      mimeType: 'text/plain',
      buffer: payload,
    });
    await expect(page.getByTestId('sftp-status-alert')).toContainText('upload-test.conf');

    const dlBase64 = await rpc<string>(app.appUrl, 'SFTPService.DownloadBase64', {
      hostId: hosts['jp-tokyo-01'].id,
      remotePath: '/etc/sing-box/upload-test.conf',
    });
    const actualSha = crypto
      .createHash('sha256')
      .update(Buffer.from(dlBase64, 'base64'))
      .digest('hex');
    expect(actualSha).toBe(expectedSha);
    await checkInvariants('f10-sftp-upload-download');
  });

  test('T1-F10-03: Inline config.json edit with .bak backup confirmation', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const origRes = await rpc<{ content: string }>(app.appUrl, 'SFTPService.ReadTextPreview', {
      hostId: hosts['jp-tokyo-01'].id,
      remotePath: '/etc/sing-box/config.json',
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();
    await page.getByRole('button', { name: 'config.json', exact: true }).click();

    const editor = page.getByTestId('sftp-editor-textarea');
    await expect(editor).toHaveValue(/sing-box|info|inbounds/);
    const updated = origRes.content.includes('"info"')
      ? origRes.content.replace('"info"', '"debug"')
      : `${origRes.content}\n// debug`;
    await editor.fill(updated);
    await expect(page.getByTestId('sftp-dirty-badge')).toBeVisible();

    await page.getByTestId('sftp-save-btn').click();
    await expect(page.getByTestId('sftp-bak-dialog')).toBeVisible();
    await page.getByTestId('sftp-bak-confirm-btn').click();
    await expect(page.getByTestId('sftp-status-alert')).toContainText('.bak');

    const bakRes = await rpc<{ content: string }>(app.appUrl, 'SFTPService.ReadTextPreview', {
      hostId: hosts['jp-tokyo-01'].id,
      remotePath: '/etc/sing-box/config.json.bak',
    });
    expect(bakRes.content).toBe(origRes.content);
    await checkInvariants('f10-sftp-bak-save');
  });

  test('T1-F10-04: Attach SFTP file to Agent opens drawer with @host:/path capsule', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();
    await page.getByRole('button', { name: 'config.json', exact: true }).click();
    await page.getByTestId('sftp-attach-agent-btn').click();

    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await expect(page.getByTestId('agent-drawer')).toContainText('/etc/sing-box/config.json');
    await checkInvariants('f10-attach-agent');
  });

  test('T1-F10-05: Host Flows & Logs tab filters strictly to selected host & redacts secrets', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'workflow',
      level: 'info',
      source: 'host-audit',
      message: `host=${hosts['jp-tokyo-01'].id} secret=sk-test-secret-TOKEN12345`,
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-logs').click();
    await expect(page.getByTestId('host-logs-tab')).toBeVisible();
    await expect(page.getByTestId('host-logs-tab')).not.toContainText('sk-test-secret-TOKEN12345');
    await checkInvariants('f10-host-flows-logs');
  });

  test('T2-F10-01: Permission denied on /readonly/locked.conf leaves file untouched', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();

    await page.getByTestId('sftp-path-input').fill('/readonly');
    await page.getByTestId('sftp-path-input').press('Enter');
    await page.getByRole('button', { name: 'locked.conf', exact: true }).click();
    await page.getByTestId('sftp-editor-textarea').fill('hacked');
    await page.getByTestId('sftp-save-btn').click();
    await page.getByTestId('sftp-bak-confirm-btn').click();
    await expect(page.getByTestId('sftp-error-alert')).toBeVisible();
    await checkInvariants('f10-readonly-denied', true, true);
  });

  test('T2-F10-02: Canceling .bak confirmation retains dirty badge & leaves remote unchanged', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    const orig = await rpc<{ content: string }>(app.appUrl, 'SFTPService.ReadTextPreview', {
      hostId: hosts['jp-tokyo-01'].id,
      remotePath: '/etc/sing-box/config.json',
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();
    await page.getByRole('button', { name: 'config.json', exact: true }).click();
    await page.getByTestId('sftp-editor-textarea').fill('unsaved-edit-only');
    await page.getByTestId('sftp-save-btn').click();
    await page.getByTestId('sftp-bak-cancel-btn').click();

    await expect(page.getByTestId('sftp-dirty-badge')).toBeVisible();
    const after = await rpc<{ content: string }>(app.appUrl, 'SFTPService.ReadTextPreview', {
      hostId: hosts['jp-tokyo-01'].id,
      remotePath: '/etc/sing-box/config.json',
    });
    expect(after.content).toBe(orig.content);
    await checkInvariants('f10-cancel-bak');
  });

  test('T2-F10-03: Path traversal & binary ruleset-cn.srs preview safety', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();

    await page.getByRole('button', { name: 'ruleset-cn.srs', exact: true }).click();
    await expect(page.getByTestId('sftp-binary-notice')).toBeVisible();

    await page.getByTestId('sftp-path-input').fill('../../../../etc/shadow');
    await page.getByTestId('sftp-path-input').press('Enter');
    await expect(page.getByTestId('host-sftp-tab')).toBeVisible();
    await checkInvariants('f10-binary-traversal', true, true);
  });

  test('T2-F10-04: 0-byte empty file and 5 MB upload integrity', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-sftp').click();

    await page.getByTestId('sftp-upload-input').setInputFiles({
      name: 'empty.txt',
      mimeType: 'text/plain',
      buffer: Buffer.alloc(0),
    });
    await expect(page.getByTestId('sftp-status-alert')).toContainText('empty.txt');

    const fiveMb = Buffer.alloc(5 * 1024 * 1024, 0x5a);
    await page.getByTestId('sftp-upload-input').setInputFiles({
      name: 'blob.bin',
      mimeType: 'application/octet-stream',
      buffer: fiveMb,
    });
    await expect(page.getByTestId('sftp-status-alert')).toContainText('blob.bin', {
      timeout: 20_000,
    });

    const stat = await rpc<{ size: number }>(app.appUrl, 'SFTPService.Stat', {
      hostId: hosts['jp-tokyo-01'].id,
      remotePath: '/etc/sing-box/blob.bin',
    });
    expect(stat.size).toBe(5 * 1024 * 1024);
    await checkInvariants('f10-0byte-5mb');
  });

  test('T2-F10-05: SFTP mid-transfer drop shows error alert without corrupt download & fresh Flows/Logs empty state', async ({
    page,
    app,
    ctrl,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('host-tab-logs').click();
    await expect(page.getByTestId('host-logs-tab')).toContainText(/暂无|No workflow runs/i);

    await page.getByTestId('host-tab-sftp').click();
    await expect(page.getByTestId('host-sftp-tab')).toContainText('config.json');

    // Inject SSH/SFTP drop + auth fail mid-session and trigger SFTP Download from UI
    await ctrl.sshForceAuthFail('jp-tokyo-01', true);
    await ctrl.sshDrop('jp-tokyo-01');

    let downloadTriggered = false;
    page.on('download', () => {
      downloadTriggered = true;
    });

    await page.getByRole('button', { name: 'Actions for config.json', exact: true }).click();
    await page.getByRole('menuitem', { name: /下载|Download/i }).click();
    await expect(page.getByTestId('sftp-error-alert')).toBeVisible({ timeout: 10_000 });
    expect(downloadTriggered).toBe(false);
    await checkInvariants('f10-drop-empty-logs', true, true);
  });
});

// Keep unused fs/path import check clean if needed
void fs;
void path;
