import {
  appPageUrl,
  expect,
  gotoApp,
  reloadApp,
  rpc,
  seedStandardVpsFleet,
  test,
} from '../fixtures';
import { assertScreenInvariants, contrastRatio } from '../invariants';

async function visitAll15FigmaScreens(
  page: import('@playwright/test').Page,
  appUrl: string,
  hosts: Record<string, { id: string }>,
  checkFn: (label: string) => Promise<void>,
  locale: 'zh-CN' | 'en-US',
): Promise<void> {
  const isZh = locale === 'zh-CN';
  // 1. Host Workbench - Overview (Collapsed Rail)
  await page.getByTestId('rail-hosts').click();
  await expect(page.getByTestId('host-workbench')).toBeVisible();
  await page.getByTestId('host-tab-overview').click();
  await expect(page.getByTestId('host-overview-tab')).toBeVisible();
  await checkFn(`01-host-overview-collapsed-rail-${locale}`);

  // 2. Host Workbench - SSH Terminal (Expanded 172px Rail)
  await page.getByRole('button', { name: /navigation rail/i }).click();
  await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
  await page.getByTestId('host-tab-ssh').click();
  await expect(page.getByTestId('host-ssh-tab')).toBeVisible();
  await checkFn(`02-host-ssh-expanded-rail-${locale}`);
  // Collapse back
  await page.getByRole('button', { name: /navigation rail/i }).click();

  // 3. Host Workbench - SFTP Files + Expanded Log Bar
  await page.getByTestId('host-tab-sftp').click();
  await expect(page.getByTestId('host-sftp-tab')).toBeVisible();
  await page.getByTestId('logbar-toggle').click();
  await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
  await checkFn(`03-host-sftp-expanded-logbar-${locale}`);
  await page.getByTestId('logbar-toggle').click();

  // 4. Host Flows & Logs Tab
  await page.getByTestId('host-tab-logs').click();
  await expect(page.getByTestId('host-logs-tab')).toBeVisible();
  await checkFn(`04-host-logs-${locale}`);

  // 5. Add Host Modal
  await page.getByTestId('add-host-btn').click();
  await expect(page.getByTestId('add-host-modal')).toBeVisible();
  await checkFn(`05-add-host-modal-${locale}`);
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('add-host-modal')).toBeHidden();

  // 6. Command Palette Overlay
  await page.keyboard.press('Control+k');
  await expect(page.getByTestId('palette-input')).toBeVisible();
  await checkFn(`06-command-palette-${locale}`);
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('palette-input')).toBeHidden();

  // 7. Agent Drawer Chat + Model Picker Popover
  await page.keyboard.press('Control+j');
  await expect(page.getByTestId('agent-drawer')).toBeVisible();
  await page.getByTestId('agent-model-picker-trigger').click();
  await expect(page.getByTestId('agent-model-picker-popover')).toBeVisible();
  await checkFn(`07-agent-chat-model-picker-${locale}`);
  await page.keyboard.press('Escape');

  // 8. Agent History Drawer
  await page.getByTestId('agent-history-toggle-btn').click();
  await expect(page.getByTestId('agent-history-view')).toBeVisible();
  await checkFn(`08-agent-history-${locale}`);
  await page.getByTestId('agent-close-btn').click();
  await expect(page.getByTestId('agent-drawer')).toBeHidden();

  // 9. Workflow Hub (5 Official Templates)
  await page.getByTestId('rail-workflows').click();
  await page.getByTestId('wf-tab-hub').click();
  await expect(page.getByTestId('workflow-hub')).toBeVisible();
  await checkFn(`09-workflow-hub-${locale}`);

  // 10. Workflow Canvas Authoring + Block Palette
  await page.getByTestId('wf-tab-canvas').click();
  await expect(page.getByTestId('workflow-canvas')).toBeVisible();
  const paletteDrawer = page.getByTestId('workflow-palette-drawer');
  if (!(await paletteDrawer.isVisible().catch(() => false))) {
    await page.getByTestId('wf-toggle-palette-btn').click();
  }
  await expect(paletteDrawer).toBeVisible();
  await checkFn(`10-workflow-canvas-palette-${locale}`);

  // 11. Workflow Replay
  await page.getByTestId('wf-tab-replay').click();
  await expect(page.getByTestId('workflow-replay-inspector')).toBeVisible();
  await checkFn(`11-workflow-replay-${locale}`);

  // 12. Settings Appearance & Theme + Hot-Preview Banner
  await page.getByTestId('rail-settings').click();
  await page.getByTestId('settings-nav-appearance').click();
  await expect(page.getByTestId('appearance-tab')).toBeVisible();
  await page.getByRole('button', { name: 'Apply Teal accent token' }).click();
  await expect(page.getByTestId('hot-preview-banner')).toBeVisible();
  await checkFn(`12-settings-appearance-hot-preview-${locale}`);
  await page.getByTestId('preview-undo-btn').click();

  // 13. Settings Models & Agent
  await page.getByTestId('settings-nav-agent').click();
  await expect(page.getByTestId('agent-settings-tab')).toBeVisible();
  await checkFn(`13-settings-agent-${locale}`);

  // 14. Settings Vault + settings.json Split/Toggle
  await page.getByTestId('settings-nav-vault').click();
  await expect(page.getByTestId('vault-tab')).toBeVisible();
  await checkFn(`14-settings-vault-${locale}`);
  await page.getByTestId('view-mode-json').click();
  await expect(page.getByTestId('settings-json-editor')).toBeVisible();
  await checkFn(`14b-settings-json-editor-${locale}`);
  await page.getByTestId('view-mode-form').click();

  // 15. Settings General / i18n / Updater
  await page.getByTestId('settings-nav-general').click();
  await expect(page.getByTestId('general-i18n-tab')).toBeVisible();
  await checkFn(`15-settings-general-${locale}`);

  // Keep lint happy on unused vars
  void appUrl;
  void hosts;
  void isZh;
}

test.describe('F1: 15 Figma v2 Screens, Tokens & Visual/i18n Matrix', () => {
  test('T1-F01-01: Full 15-screen render matrix in Light Mode & zh-CN at 1280x800', async ({
    page,
    app,
    env,
    errors,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await rpc(app.appUrl, 'WorkflowService.CloneTemplate', {
      templateId: 'tpl-01-new-vps-audit',
      customName: 'Matrix-T01',
      targetHostIds: [hosts['jp-tokyo-01'].id],
    });
    await rpc(app.appUrl, 'AgentService.CreateSession', {
      title: 'Matrix Session',
      category: 'manual',
    });

    await page.setViewportSize({ width: 1280, height: 800 });
    await gotoApp(page, app.appUrl);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    await expect(page.getByTestId(`vps-item-${hosts['jp-tokyo-01'].id}`)).toBeVisible();

    await visitAll15FigmaScreens(
      page,
      app.appUrl,
      hosts,
      async (label) => {
        await assertScreenInvariants(page, {
          label,
          tracker: errors,
          skipTokenExactMatch: label.includes('hot-preview'),
        });
      },
      'zh-CN',
    );
  });

  test('T1-F01-02: Full 15-screen render matrix in Dark Mode (obsidian-charcoal-v2) & zh-CN at 1280x800', async ({
    page,
    app,
    env,
    errors,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await rpc(app.appUrl, 'SettingsService.Patch', {
      caller: 'user',
      ops: [
        { path: 'appearance.mode', value: 'dark' },
        { path: 'appearance.theme', value: 'obsidian-charcoal-v2' },
      ],
    });

    await page.setViewportSize({ width: 1280, height: 800 });
    await gotoApp(page, app.appUrl);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

    await visitAll15FigmaScreens(
      page,
      app.appUrl,
      hosts,
      async (label) => {
        await assertScreenInvariants(page, {
          label,
          tracker: errors,
          skipTokenExactMatch: label.includes('hot-preview'),
        });
      },
      'zh-CN',
    );
  });

  test('T1-F01-03: Full 15-screen render matrix in en-US (Light & Dark) at 1280x800', async ({
    page,
    app,
    env,
    errors,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: 'en-US' });

    await page.setViewportSize({ width: 1280, height: 800 });
    await gotoApp(page, app.appUrl);
    await expect(page.getByRole('button', { name: 'Quick switch interface language' })).toContainText(
      'en-US',
    );

    // Light en-US sweep
    await visitAll15FigmaScreens(
      page,
      app.appUrl,
      hosts,
      async (label) => {
        await assertScreenInvariants(page, {
          label: `light-${label}`,
          tracker: errors,
          skipTokenExactMatch: label.includes('hot-preview'),
        });
      },
      'en-US',
    );

    // Dark en-US sweep
    await page.getByTestId('titlebar-theme').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await visitAll15FigmaScreens(
      page,
      app.appUrl,
      hosts,
      async (label) => {
        await assertScreenInvariants(page, {
          label: `dark-${label}`,
          tracker: errors,
          skipTokenExactMatch: label.includes('hot-preview'),
        });
      },
      'en-US',
    );
  });

  test('T1-F01-04: Figma design reference viewport (1360x840) geometry fidelity', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.setViewportSize({ width: 1360, height: 840 });
    await gotoApp(page, app.appUrl);

    const titlebarBox = await page.getByTestId('titlebar').boundingBox();
    expect(titlebarBox?.height).toBeGreaterThanOrEqual(29);
    expect(titlebarBox?.height).toBeLessThanOrEqual(31);

    const railCollapsed = await page.getByTestId('nav-rail').boundingBox();
    expect(railCollapsed?.width).toBeGreaterThanOrEqual(51);
    expect(railCollapsed?.width).toBeLessThanOrEqual(53);

    const treeBox = await page.getByTestId('vps-tree').boundingBox();
    expect(treeBox?.width).toBeGreaterThanOrEqual(228);
    expect(treeBox?.width).toBeLessThanOrEqual(236);

    const logCollapsed = await page.getByTestId('live-log-bar').boundingBox();
    expect(logCollapsed?.height).toBeGreaterThanOrEqual(31);
    expect(logCollapsed?.height).toBeLessThanOrEqual(33);

    // Expand rail -> 172px, open Agent -> 376px, expand log bar -> 186px
    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await page.keyboard.press('Control+j');
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);

    const railExpanded = await page.getByTestId('nav-rail').boundingBox();
    expect(railExpanded?.width).toBeGreaterThanOrEqual(171);
    expect(railExpanded?.width).toBeLessThanOrEqual(173);

    const drawerBox = await page.getByTestId('agent-drawer').boundingBox();
    expect(drawerBox?.width).toBeGreaterThanOrEqual(374);
    expect(drawerBox?.width).toBeLessThanOrEqual(378);

    const logExpanded = await page.getByTestId('live-log-bar').boundingBox();
    expect(logExpanded?.height).toBeGreaterThanOrEqual(184);
    expect(logExpanded?.height).toBeLessThanOrEqual(188);

    await checkInvariants('1360x840-geometry');
  });

  test('T1-F01-05: Thin components/ui/ semantic accessibility & keyboard smoke', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));
    await checkInvariants('a11y-host-workbench');

    // Open Add Host modal and check dialog semantics & keyboard focus
    await page.getByTestId('add-host-btn').click();
    const dlg = page.getByRole('dialog');
    await expect(dlg).toBeVisible();
    await expect(dlg).toHaveAttribute('aria-modal', 'true');
    await page.keyboard.press('Tab');
    const focusedTag = await page.evaluate(() => document.activeElement?.tagName ?? '');
    expect(focusedTag.length).toBeGreaterThan(0);
    await page.keyboard.press('Escape');
    await expect(dlg).toBeHidden();

    // Check Settings controls
    await page.getByTestId('rail-settings').click();
    await checkInvariants('a11y-settings');
  });

  test('T2-F01-01: Extreme narrow desktop & mobile breakpoints (720x800 & 390x844)', async ({
    page,
    app,
    env,
    errors,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await page.goto(appPageUrl(app.appUrl));

    for (const vp of [
      { width: 720, height: 800 },
      { width: 390, height: 844 },
    ]) {
      await page.setViewportSize(vp);
      await page.getByTestId('rail-hosts').click();
      await assertScreenInvariants(page, {
        label: `bp-${vp.width}x${vp.height}-hosts`,
        tracker: errors,
      });

      await page.getByTestId('add-host-btn').click();
      const modalBox = await page.getByTestId('add-host-modal').boundingBox();
      expect(modalBox?.width ?? 0).toBeLessThanOrEqual(vp.width);
      await page.keyboard.press('Escape');

      await page.getByTestId('rail-settings').click();
      await assertScreenInvariants(page, {
        label: `bp-${vp.width}x${vp.height}-settings`,
        tracker: errors,
      });
    }
  });

  test('T2-F01-02: Long hostname / log line / en-US translation stress test', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const longName = 'us-west-oregon-very-long-production-edge-node-001.example.internal';
    const sshPorts = ((env.ssh ?? {}) as { ports?: Record<string, number> }).ports ?? {};
    await rpc(app.appUrl, 'HostService.AddHost', {
      name: longName,
      host: '127.0.0.1',
      port: sshPorts['jp-tokyo-01'],
      username: 'root',
      authKind: 'ssh_password',
      secret: 'Tr0ub4dor&3!TestPass',
      role: 'direct',
    });
    await rpc(app.appUrl, 'I18nService.SetUILocale', { locale: 'en-US' });
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'workflow',
      level: 'info',
      source: 'stress-test',
      message: 'A'.repeat(500),
    });

    await gotoApp(page, app.appUrl);
    const treeBox = await page.getByTestId('vps-tree').boundingBox();
    expect(treeBox?.width).toBeLessThanOrEqual(236);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    await checkInvariants('long-hostname-500char-log');
  });

  test('T2-F01-03: CJK contamination detection in monospace zones (cjkInMonoCount === 0)', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'workflow',
      level: 'warn',
      source: '东京节点探针',
      message: '东京节点延迟升高 142ms via vault://ssh/jp',
    });

    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    await checkInvariants('cjk-mono-logbar-and-overview');

    await page.getByTestId('host-tab-sftp').click();
    await expect(page.getByTestId('host-sftp-tab')).toBeVisible();
    await checkInvariants('cjk-mono-sftp');

    await page.getByTestId('rail-settings').click();
    await page.getByTestId('settings-nav-vault').click();
    await checkInvariants('cjk-mono-vault');
    await page.getByTestId('view-mode-json').click();
    await checkInvariants('cjk-mono-settings-json');
    void hosts;
  });

  test('T2-F01-04: Offline zero-CDN asset integrity verification', async ({
    page,
    app,
    checkInvariants,
  }) => {
    const externalRequests: string[] = [];
    await page.route('**/*', async (route) => {
      const url = route.request().url();
      if (
        url.startsWith('http://127.0.0.1') ||
        url.startsWith('ws://127.0.0.1') ||
        url.startsWith('data:') ||
        url.startsWith('blob:')
      ) {
        await route.continue();
      } else {
        externalRequests.push(url);
        await route.abort();
      }
    });

    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('rail-hosts').click();

    expect(externalRequests, 'External CDN/network requests must be 0').toEqual([]);
    const brokenImages = await page.evaluate(() =>
      Array.from(document.querySelectorAll('img')).filter((img) => img.naturalWidth === 0).length,
    );
    expect(brokenImages).toBe(0);
    await checkInvariants('offline-zero-cdn');
  });

  test('T2-F01-05: Rapid theme & locale thrashing stability', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    await page.keyboard.press('Control+j');
    await expect(page.getByTestId('agent-drawer')).toBeVisible();

    const themeBtn = page.getByTestId('titlebar-theme');
    const localeBtn = page.getByTestId('titlebar-locale-trigger');
    const localeSequence = ['en-US', 'zh-CN', 'en-US', 'zh-CN', 'en-US'];
    for (const nextLoc of localeSequence) {
      await themeBtn.click();
      await localeBtn.click();
      await page.getByTestId(`titlebar-locale-option-${nextLoc}`).click();
    }
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(localeBtn).toContainText('en-US');
    await checkInvariants('rapid-thrash-dark-en');
  });

  test('T2-F01-06: Contrast verification under Light & Dark presets', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    await checkInvariants('contrast-light');

    const lightPrimaryRatio = await page.evaluate(() => {
      const s = getComputedStyle(document.documentElement);
      return {
        fg: s.getPropertyValue('--rh-text-primary').trim(),
        bg: s.getPropertyValue('--rh-bg-canvas').trim(),
      };
    });
    expect(contrastRatio(lightPrimaryRatio.fg, lightPrimaryRatio.bg)).toBeGreaterThanOrEqual(4.5);

    await page.getByTestId('titlebar-theme').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await checkInvariants('contrast-dark');
  });
});

test.describe('F2: Minimal 30px Titlebar & 52px<->172px Nav Rail', () => {
  test('T1-F02-01: 30px titlebar structure & no-brand-clutter contract', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    const header = page.getByTestId('titlebar');
    const box = await header.boundingBox();
    expect(box?.height).toBeGreaterThanOrEqual(29);
    expect(box?.height).toBeLessThanOrEqual(31);
    await expect(header.locator('input')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Minimize window' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Maximize window' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Close window' })).toBeVisible();
    await checkInvariants('f2-titlebar');
  });

  test('T1-F02-02: 52px collapsed icon-only rail with tooltips', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    const rail = page.getByTestId('nav-rail');
    const railBox = await rail.boundingBox();
    expect(railBox?.width).toBeGreaterThanOrEqual(51);
    expect(railBox?.width).toBeLessThanOrEqual(53);

    // No inline text visible inside 52px collapsed rail items (ignore aria-hidden badge dots)
    const inlineTexts = await rail.locator('button.rh-rail-item').evaluateAll((btns) =>
      btns.map((b) => (b as HTMLElement).innerText.trim()).filter(Boolean),
    );
    expect(inlineTexts).toEqual([]);

    await page.getByTestId('rail-hosts').hover();
    await expect(page.locator('[data-slot="tooltip-popup"], [role="tooltip"]').first()).toBeVisible({
      timeout: 5000,
    });
    await checkInvariants('f2-collapsed-rail');
  });

  test('T1-F02-03: Toggle 52px <-> 172px expanded rail w/ Ctrl+K search & active sessions', async ({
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

    await gotoApp(page, app.appUrl);
    await page.getByRole('button', { name: /navigation rail/i }).click();
    const rail = page.getByTestId('nav-rail');
    await expect(rail).toHaveClass(/is-expanded/);
    const expandedBox = await rail.boundingBox();
    expect(expandedBox?.width).toBeGreaterThanOrEqual(171);
    expect(expandedBox?.width).toBeLessThanOrEqual(173);

    const sessionBtn = page.getByTestId(`rail-session-${hosts['jp-tokyo-01'].id}`);
    await expect(sessionBtn).toBeVisible();
    await page.getByTestId('rail-settings').click();
    await sessionBtn.click();
    await expect(page.getByTestId('host-ssh-tab')).toBeVisible();

    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(rail).not.toHaveClass(/is-expanded/);
    const collapsedBox = await rail.boundingBox();
    expect(collapsedBox?.width).toBeLessThanOrEqual(53);
    await checkInvariants('f2-expanded-rail-sessions');
  });

  test('T1-F02-04: Responsive center pane squeeze without overflow at 1360x840 & 1280x800', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01']);
    for (const vp of [
      { width: 1360, height: 840 },
      { width: 1280, height: 800 },
    ]) {
      await rpc(app.appUrl, 'ShellService.SetRailExpanded', { expanded: false });
      await page.setViewportSize(vp);
      await gotoApp(page, app.appUrl);
      await page.keyboard.press('Control+j');
      await expect(page.getByTestId('agent-drawer')).toBeVisible();

      const centerBefore = await page.locator('.rh-host-workbench .rh-center').boundingBox();
      await page.getByRole('button', { name: /navigation rail/i }).click();
      await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
      const centerAfter = await page.locator('.rh-host-workbench .rh-center').boundingBox();
      expect((centerBefore?.width ?? 0) - (centerAfter?.width ?? 0)).toBeGreaterThan(100);
      await checkInvariants(`f2-squeeze-${vp.width}`);
    }
  });

  test('T1-F02-05: Titlebar theme switcher (no duplicate rail toggle) & quiet Settings navigation', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    await expect(page.getByTestId('rail-theme')).toHaveCount(0);
    await page.getByTestId('titlebar-theme').click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

    await reloadApp(page);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

    await page.getByTestId('rail-settings').click();
    await expect(page.getByTestId('settings-workspace')).toBeVisible();
    await page.getByTestId('rail-hosts').click();
    await expect(page.getByTestId('host-workbench')).toBeVisible();
    await checkInvariants('f2-theme-persist-and-nav');
  });

  test('T2-F02-01: Rail state persistence across route transitions & reload', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);

    await page.getByTestId('rail-workflows').click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await page.getByTestId('rail-settings').click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);

    await reloadApp(page);
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await checkInvariants('f2-rail-persist');
  });

  test('T2-F02-02: Zero active background sessions empty state in 172px rail', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await expect(page.locator('.rh-rail-sessions')).toHaveCount(0);
    await checkInvariants('f2-zero-sessions');
  });

  test('T2-F02-03: High count (15+) active background sessions scroll containment', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    for (let i = 1; i <= 16; i++) {
      const reg = await ctrl.sshRegisterProfile({
        hostId: `scale-host-${i}`,
        publicIp: `203.0.113.${10 + i}`,
        username: 'root',
        allowPassword: true,
      });
      const h = await rpc<{ host?: { id: string }; id?: string }>(app.appUrl, 'HostService.AddHost', {
        name: `Scale-Host-${i}`,
        host: '127.0.0.1',
        port: Number(reg.port),
        username: 'root',
        authKind: 'ssh_password',
        secret: 'Tr0ub4dor&3!TestPass',
        role: 'direct',
      });
      await rpc(app.appUrl, 'SSHService.OpenOrAttachPTY', {
        hostId: h.host?.id ?? h.id,
        cols: 80,
        rows: 24,
      });
    }

    await gotoApp(page, app.appUrl);
    await page.getByRole('button', { name: /navigation rail/i }).click();
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    const settingsBtn = await page.getByTestId('rail-settings').boundingBox();
    expect((settingsBtn?.y ?? 0) + (settingsBtn?.height ?? 0)).toBeLessThanOrEqual(800);
    await checkInvariants('f2-16-active-sessions');
  });

  test('T2-F02-04: Titlebar long breadcrumb truncation under narrow window (720x800)', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.setViewportSize({ width: 720, height: 800 });
    await page.goto(appPageUrl(app.appUrl));
    await page.getByTestId('rail-settings').click();
    const tb = await page.getByTestId('titlebar').boundingBox();
    expect(tb?.height).toBeLessThanOrEqual(31);
    await expect(page.getByRole('button', { name: 'Close window' })).toBeVisible();
    await checkInvariants('f2-720-titlebar');
  });

  test('T2-F02-05: Rapid toggle clicks & titlebar drag whitespace safety', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    const toggle = page.getByRole('button', { name: /navigation rail/i });
    for (let i = 0; i < 5; i++) {
      await toggle.click();
    }
    const header = page.getByTestId('titlebar');
    const hb = await header.boundingBox();
    if (hb) {
      await page.mouse.click(hb.x + hb.width * 0.5, hb.y + hb.height * 0.5);
    }
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(page.getByTestId('nav-rail')).toHaveClass(/is-expanded/);
    await checkInvariants('f2-rapid-toggle-drag-safe');
  });
});

test.describe('F3: Ctrl+K Command Palette & 32px/186px Global Live Log Bar', () => {
  test('T1-F03-01: Open Command Palette via Ctrl+K, search & execute target', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    const hosts = await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await page.goto(appPageUrl(app.appUrl));

    await page.keyboard.press('Control+k');
    const input = page.getByTestId('palette-input');
    await expect(input).toBeVisible();
    await expect(input).toBeFocused();
    await input.fill('jp-tokyo');
    await expect(page.getByRole('button', { name: /JP-Tokyo-01/i }).first()).toBeVisible();
    await input.press('Enter');
    await expect(input).toBeHidden();
    await expect(page.getByTestId(`vps-item-${hosts['jp-tokyo-01'].id}`)).toHaveAttribute(
      'aria-selected',
      'true',
    );
    await checkInvariants('f3-palette-search');
  });

  test('T1-F03-02: Quick locale switch & Check-for-Updates via Command Palette', async ({
    page,
    app,
    ctrl,
    checkInvariants,
  }) => {
    await ctrl.clearReleaseRequests();
    await page.goto(appPageUrl(app.appUrl));

    // Locale switch item via Ctrl+K
    await page.keyboard.press('Control+k');
    await page.getByTestId('palette-input').fill('en-US');
    const localeResult = page.getByRole('button', { name: /en-US|English/i }).first();
    await expect(localeResult).toBeVisible();
    await localeResult.click();
    await expect(page.getByRole('button', { name: 'Quick switch interface language' })).toContainText(
      'en-US',
    );

    // Check for Updates via Ctrl+K
    await page.keyboard.press('Control+k');
    await page.getByTestId('palette-input').fill('Update');
    await page.getByTestId('palette-input').press('Enter');
    await expect
      .poll(async () => (await ctrl.getReleaseRequests()).length, { timeout: 10_000 })
      .toBeGreaterThanOrEqual(1);
    await checkInvariants('f3-palette-locale-updater');
  });

  test('T1-F03-03: Collapsible bottom Global Live Log Bar (32px <-> 186px)', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    const bar = page.getByTestId('live-log-bar');
    expect((await bar.boundingBox())?.height).toBeLessThanOrEqual(33);

    await page.getByTestId('logbar-toggle').click();
    await expect(bar).toHaveClass(/is-expanded/);
    const expBox = await bar.boundingBox();
    expect(expBox?.height).toBeGreaterThanOrEqual(184);
    expect(expBox?.height).toBeLessThanOrEqual(188);

    await page.getByTestId('rail-workflows').click();
    await expect(bar).toHaveClass(/is-expanded/);

    await page.getByTestId('logbar-toggle').click();
    await expect(bar).not.toHaveClass(/is-expanded/);
    await checkInvariants('f3-logbar-heights');
  });

  test('T1-F03-04: Global Log Bar category filter tabs', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'workflow',
      level: 'info',
      source: 'wf-engine',
      message: 'wf-marker-111',
    });
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'cron',
      level: 'info',
      source: 'cron-sched',
      message: 'cron-marker-222',
    });
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'agent_audit',
      level: 'info',
      source: 'agent-bus',
      message: 'agent-marker-333',
    });
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'alert',
      level: 'error',
      source: 'probe-alert',
      message: 'alert-marker-444',
    });

    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    const stream = page.getByRole('log', { name: 'Global live log stream' });
    await expect(stream).toContainText('wf-marker-111');

    await page.getByRole('button', { name: /^(流程运行|Workflow)$/ }).click();
    await expect(stream).toContainText('wf-marker-111');
    await expect(stream).not.toContainText('cron-marker-222');

    await page.getByRole('button', { name: /^(告警|Alerts)$/ }).click();
    await expect(stream).toContainText('alert-marker-444');
    await expect(stream).not.toContainText('wf-marker-111');
    await checkInvariants('f3-logbar-filters');
  });

  test('T1-F03-05: vault:// redaction in live logs & Ask Agent handoff', async ({
    page,
    app,
    checkInvariants,
  }) => {
    const secret = 's3cr3t-ssh-pass-999';
    await rpc(app.appUrl, 'VaultService.StoreCredential', {
      scope: 'ssh',
      label: 'LogRedactionKey',
      kind: 'ssh_password',
      secret,
    });
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'alert',
      level: 'warn',
      source: 'ssh-client',
      message: `Auth debug password=${secret}`,
    });

    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    const stream = page.getByRole('log', { name: 'Global live log stream' });
    await expect(stream).toContainText(/\[REDACTED_SECRET\]|vault:\/\//);
    await expect(stream).not.toContainText(secret);

    await page.getByRole('button', { name: /交给 Agent 诊断|Ask Agent/ }).click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await expect(page.getByTestId('agent-composer-textarea')).not.toHaveValue(
      new RegExp(secret),
    );
    await checkInvariants('f3-log-redaction-ask-agent');
  });

  test('T2-F03-01: Command Palette empty results & Escape / backdrop dismissal', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+k');
    await page.getByTestId('palette-input').fill('zzzz-nonexistent-query-999');
    await expect(page.getByRole('dialog')).toContainText(/No matching|无匹配|没有匹配/);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toBeHidden();

    // Backdrop click
    await page.keyboard.press('Control+k');
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.mouse.click(5, 5);
    await expect(page.getByRole('dialog')).toBeHidden();
    await checkInvariants('f3-palette-dismiss');
  });

  test('T2-F03-02: Command Palette keyboard-only ArrowDown/ArrowUp & Tab focus trap', async ({
    page,
    app,
    env,
    checkInvariants,
  }) => {
    await seedStandardVpsFleet(app.appUrl, env, ['jp-tokyo-01', 'sg-bgp-02']);
    await page.goto(appPageUrl(app.appUrl));
    await page.keyboard.press('Control+k');

    const input = page.getByTestId('palette-input');
    await expect(input).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowUp');

    // Verify Tab keeps focus inside dialog
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press('Tab');
      const insideDialog = await page.evaluate(() =>
        Boolean(document.activeElement?.closest('[role="dialog"]')),
      );
      expect(insideDialog, `Focus escaped dialog on Tab #${i + 1}`).toBe(true);
    }
    await page.keyboard.press('Escape');
    await checkInvariants('f3-palette-kbd');
  });

  test('T2-F03-03: High-volume log burst (1,000+ lines) performance & scroll stability', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await gotoApp(page, app.appUrl);
    await page.evaluate(async (baseUrl) => {
      const token =
        document.querySelector('meta[name="rh-bridge-token"]')?.getAttribute('content')?.trim() ?? '';
      const headers: Record<string, string> = { 'Content-Type': 'application/json' };
      if (token) headers['Authorization'] = `Bearer ${token}`;
      const total = 1050;
      const batchSize = 50;
      for (let start = 0; start < total; start += batchSize) {
        const promises: Array<Promise<Response>> = [];
        for (let i = start; i < Math.min(start + batchSize, total); i++) {
          promises.push(
            fetch(`${baseUrl}/api/rpc/LogService.PublishClientAudit`, {
              method: 'POST',
              headers,
              body: JSON.stringify({
                category: i % 10 === 0 ? 'alert' : 'workflow',
                level: i % 10 === 0 ? 'warn' : 'info',
                source: 'burst',
                message: `burst-line-${i}-metric-ok`,
              }),
            }),
          );
        }
        await Promise.all(promises);
      }
    }, app.appUrl);

    const t0 = Date.now();
    await page.getByTestId('logbar-toggle').click();
    const bar = page.getByTestId('live-log-bar');
    await expect(bar).toHaveClass(/is-expanded/);
    await expect(bar).toBeVisible();
    const expandMs = Date.now() - t0;
    expect(expandMs).toBeLessThan(500);

    const box = await bar.boundingBox();
    expect(box?.height).toBeGreaterThanOrEqual(180);
    expect(box?.height).toBeLessThanOrEqual(190);

    const tFilter = Date.now();
    await bar.getByRole('button', { name: /告警|Alert/i }).click();
    await bar.getByRole('button', { name: /全部|All/i }).click();
    expect(Date.now() - tFilter).toBeLessThan(500);
    await checkInvariants('f3-log-burst');
  });

  test('T2-F03-04: Log stream XSS & ANSI escape injection neutralization', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await rpc(app.appUrl, 'LogService.PublishClientAudit', {
      category: 'alert',
      level: 'warn',
      source: 'xss-probe',
      message: '<img src=x onerror="window.__xssLog=1"> \x1b[31mFAKE\x1b[0m',
    });

    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    const stream = page.getByRole('log', { name: 'Global live log stream' });
    await expect(stream).toContainText('<img src=x');
    const xssVal = await page.evaluate(() => (window as unknown as { __xssLog?: number }).__xssLog);
    expect(xssVal).toBeUndefined();
    await checkInvariants('f3-log-xss');
  });

  test('T2-F03-05: Ask Agent when log stream is empty or has zero warnings', async ({
    page,
    app,
    checkInvariants,
  }) => {
    await rpc(app.appUrl, 'LogService.ClearLogs', {});
    await gotoApp(page, app.appUrl);
    await page.getByTestId('logbar-toggle').click();
    await expect(page.getByTestId('live-log-bar')).toHaveClass(/is-expanded/);
    await page.getByRole('button', { name: /交给 Agent 诊断|Ask Agent/ }).click();
    await expect(page.getByTestId('agent-drawer')).toBeVisible();
    await checkInvariants('f3-empty-ask-agent');
  });

  test('T5-FE-01: TabsTab shows keyboard focus-visible ring and rapid Titlebar/Settings/Preview mutations converge cleanly', async ({
    page,
    app,
    errors,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await gotoApp(page, app.appUrl);

    await page.getByTestId('rail-settings').click();
    await expect(page.getByTestId('appearance-tab')).toBeVisible();

    // Keyboard-navigate onto view-mode-form TabsTab and verify :focus-visible ring is rendered
    const formTab = page.getByTestId('view-mode-form');
    await page.getByTestId('settings-nav-general').focus();
    await page.keyboard.press('Tab');
    await formTab.focus();
    const focusStyles = await formTab.evaluate((el) => {
      const st = getComputedStyle(el);
      return {
        matchesFocusVisible: el.matches(':focus-visible'),
        boxShadow: st.boxShadow,
        outlineStyle: st.outlineStyle,
      };
    });
    expect(focusStyles.matchesFocusVisible).toBe(true);
    expect(
      focusStyles.boxShadow !== 'none' || focusStyles.outlineStyle !== 'none',
    ).toBe(true);

    // Interleave rapid Settings GeneralI18nTab locale switch, Titlebar theme toggle, and AppearanceTab preview save
    await page.getByTestId('settings-nav-general').click();
    await page.getByTestId('ui-locale-select').click();
    await page.getByRole('option', { name: /en-US/i }).click();

    await page.getByTestId('titlebar-theme').click();

    await page.getByTestId('settings-nav-appearance').click();
    await page.getByRole('button', { name: 'Apply Teal accent token' }).click();
    await expect(page.getByTestId('hot-preview-banner')).toBeVisible();
    await page.getByTestId('preview-save-btn').click();

    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.locator('html')).toHaveAttribute('lang', 'en-US');
    await expect(page.getByTestId('hot-preview-banner')).toHaveCount(0);
    expect(errors.pageErrors).toEqual([]);
    await assertScreenInvariants(page, {
      label: 't5-fe-01-tabs-focus-and-settings-convergence',
      tracker: errors,
      skipTokenExactMatch: true,
    });
  });
});
