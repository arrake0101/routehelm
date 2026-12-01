import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { I18nApi, SettingsApi, ShellApi, VaultApi } from '@/lib/bridge';
import { registerExternalLocale } from '@/lib/i18n';
import { defaultSettings, type Settings } from '@/lib/settings-schema';

describe('Settings Two-Way Sync, Hot Preview & HITL Gate', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('supports low-risk hot preview + Undo and blocks high-risk changes behind HitlDiffModal', async () => {
    render(<App initialRoute="settings" />);

    // 1. Trigger low-risk dark preset preview -> banner shows -> Undo restores light
    const darkPreset = await screen.findByTestId('preset-obsidian-charcoal-v2', undefined, {
      timeout: 5000,
    });
    fireEvent.click(darkPreset);

    await screen.findByTestId('hot-preview-banner');
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');

    fireEvent.click(screen.getByTestId('preview-undo-btn'));
    await waitFor(() => {
      expect(document.documentElement.getAttribute('data-theme')).toBe('light');
    });

    // 2. Switch to settings.json editor and verify live two-way JSON content
    fireEvent.click(screen.getByTestId('view-mode-json'));
    const textarea = (await screen.findByTestId('raw-json-textarea')) as HTMLTextAreaElement;
    expect(textarea.value).toContain('"downloadPolicy": "notify-only"');

    // 3. Edit a high-risk key in settings.json and click save -> HitlDiffModal blocks silent write
    const updatedJson = textarea.value.replace(/"autonomy":\s*"[^"]+"/, '"autonomy": "auto_ops"');
    fireEvent.change(textarea, { target: { value: updatedJson } });
    fireEvent.click(screen.getByTestId('save-raw-json-btn'));

    const modal = await screen.findByTestId('hitl-diff-modal');
    expect(modal).toBeInTheDocument();
    expect(modal.textContent).toContain('agent.autonomy');

    // Approve HITL diff -> modal closes and settings update
    fireEvent.click(screen.getByTestId('hitl-approve-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('hitl-diff-modal')).not.toBeInTheDocument();
    });
    expect(((await screen.findByTestId('raw-json-textarea')) as HTMLTextAreaElement).value).toContain(
      '"autonomy": "auto_ops"',
    );
  });

  it('composes sequential low-risk previews and discards preview without clobbering prior saved settings', async () => {
    const undoSpy = vi.spyOn(SettingsApi, 'undoLast');
    // Save setting A: density = compact (pushes to undoStack)
    await SettingsApi.patch({
      caller: 'user',
      ops: [{ path: 'appearance.density', value: 'compact' }],
    });

    render(<App initialRoute="settings" />);
    await waitFor(
      () => {
        expect(document.documentElement.getAttribute('data-density')).toBe('compact');
      },
      { timeout: 5000 },
    );

    // Preview B: dark preset
    fireEvent.click(
      await screen.findByTestId('preset-obsidian-charcoal-v2', undefined, { timeout: 5000 }),
    );
    await screen.findByTestId('hot-preview-banner');
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');

    // Preview C: change radius via JSON or Appearance preview -> simulate sequential preview via radius/teal
    const tealBtn = screen.getByRole('button', { name: /青色强调|Teal Accent/i });
    fireEvent.click(tealBtn);
    await waitFor(() => {
      expect(document.documentElement.style.getPropertyValue('--rh-primary')).toBe('#0f766e');
    });
    // Both B (dark) and C (teal) must still be active together
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
    expect(document.documentElement.getAttribute('data-density')).toBe('compact');

    // Click preview-undo-btn -> MUST NOT call undoLast(); A remains saved, B & C revert
    fireEvent.click(screen.getByTestId('preview-undo-btn'));
    await waitFor(() => {
      expect(document.documentElement.getAttribute('data-theme')).toBe('light');
    });
    expect(undoSpy).not.toHaveBeenCalled();
    expect(document.documentElement.getAttribute('data-density')).toBe('compact');
    expect(document.documentElement.style.getPropertyValue('--rh-primary')).toBe('');

    const persisted = await SettingsApi.get();
    expect(persisted.appearance.density).toBe('compact');
    expect(persisted.appearance.mode).toBe('light');

    // Invalid theme slice import shows error alert instead of throwing unhandled rejection
    const sliceBox = screen.getByTestId('theme-slice-textarea') as HTMLTextAreaElement;
    fireEvent.change(sliceBox, { target: { value: '{broken json' } });
    fireEvent.click(screen.getByTestId('import-theme-slice-btn'));
    await screen.findByTestId('theme-import-error-alert');
  });

  it('syncs non-mode JSON edits (appearance.density) back to Form View immediately', async () => {
    await SettingsApi.patch({
      caller: 'user',
      ops: [
        { path: 'appearance.mode', value: 'light' },
        { path: 'appearance.theme', value: 'routehelm-daylight' },
        { path: 'appearance.density', value: 'balanced' },
      ],
    });

    render(<App initialRoute="settings" />);
    fireEvent.click(await screen.findByTestId('view-mode-json', undefined, { timeout: 5000 }));
    const textarea = (await screen.findByTestId('raw-json-textarea')) as HTMLTextAreaElement;

    const edited = textarea.value.replace('"density": "balanced"', '"density": "comfortable"');
    fireEvent.change(textarea, { target: { value: edited } });

    // Switch back to Form View without clicking Save
    fireEvent.click(screen.getByTestId('view-mode-form'));
    await screen.findByTestId('appearance-tab');
    expect(document.documentElement.getAttribute('data-density')).toBe('comfortable');
    await screen.findByTestId('hot-preview-banner');
  });

  it('fetches external locale pack via I18nApi.getPack when switching to non-builtin locale', async () => {
    vi.spyOn(I18nApi, 'listLocales').mockResolvedValue([
      { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
      { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
      { code: 'ja-JP', name: '日本語', builtIn: false, coverage: 50, valid: true },
    ]);
    const getPackSpy = vi.spyOn(I18nApi, 'getPack').mockImplementation(async (loc) => {
      const pack = { 'core.settings.tab.appearance': '外観とテーマ' };
      if (loc === 'ja-JP') {
        registerExternalLocale('ja-JP', pack);
      }
      return pack;
    });

    await SettingsApi.patch({
      caller: 'user',
      ops: [{ path: 'ui.locale', value: 'ja-JP' }],
    });

    render(<App initialRoute="settings" />);
    await waitFor(
      () => {
        expect(getPackSpy).toHaveBeenCalledWith('ja-JP');
        expect(screen.getByTestId('settings-nav-appearance').textContent).toBe('外観とテーマ');
      },
      { timeout: 5000 },
    );
  });

  it('serializes App titlebar-theme against SettingsWorkspace mutations and guards out-of-order Appearance previews', async () => {
    let state: Settings = defaultSettings();
    let inFlight = 0;
    let maxInFlight = 0;

    vi.spyOn(SettingsApi, 'get').mockImplementation(async () => structuredClone(state));
    vi.spyOn(ShellApi, 'toggleThemeMode').mockImplementation(async () => {
      inFlight += 1;
      maxInFlight = Math.max(maxInFlight, inFlight);
      await new Promise((r) => setTimeout(r, 35));
      const nextMode = state.appearance.mode === 'dark' ? 'light' : 'dark';
      state = {
        ...state,
        appearance: {
          ...state.appearance,
          mode: nextMode,
          theme: nextMode === 'dark' ? 'obsidian-charcoal-v2' : 'routehelm-daylight',
        },
      };
      inFlight -= 1;
      return structuredClone(state);
    });
    // Out-of-order previewSettings responses: slow #1 (dark) resolves AFTER fast #2 (Teal accent in light) -> Teal+light must win
    let resolvePreview1!: (s: Settings) => void;
    let previewCall = 0;
    vi.spyOn(SettingsApi, 'patch').mockImplementation(async (req) => {
      if (req.previewOnly) {
        previewCall += 1;
        if (previewCall === 1) {
          const s = await new Promise<Settings>((resolve) => {
            resolvePreview1 = resolve;
          });
          return { applied: false, settings: s, diffs: [] };
        }
        const next = structuredClone(state);
        for (const op of req.ops) {
          if (op.path === 'appearance.mode') next.appearance.mode = op.value as Settings['appearance']['mode'];
          if (op.path === 'appearance.theme') next.appearance.theme = String(op.value);
          if (op.path === 'appearance.overrides') {
            next.appearance.overrides = op.value as Record<string, string>;
          }
        }
        return { applied: false, settings: next, diffs: [] };
      }
      inFlight += 1;
      maxInFlight = Math.max(maxInFlight, inFlight);
      await new Promise((r) => setTimeout(r, 5));
      for (const op of req.ops) {
        if (op.path === 'appearance.overrides') {
          state = {
            ...state,
            appearance: {
              ...state.appearance,
              overrides: op.value as Record<string, string>,
            },
          };
        }
      }
      inFlight -= 1;
      return { applied: true, settings: structuredClone(state), diffs: [] };
    });

    render(<App initialRoute="settings" />);
    const darkPreset = await screen.findByTestId('preset-obsidian-charcoal-v2', undefined, {
      timeout: 5000,
    });
    const tealBtn = screen.getByRole('button', { name: /青色强调|Teal Accent/i });

    fireEvent.click(darkPreset);
    fireEvent.click(tealBtn);
    await waitFor(() => {
      expect(document.documentElement.style.getPropertyValue('--rh-primary')).toBe('#0f766e');
    });

    const staleDark = defaultSettings();
    staleDark.appearance.mode = 'dark';
    staleDark.appearance.theme = 'obsidian-charcoal-v2';
    resolvePreview1(staleDark);
    await new Promise((r) => setTimeout(r, 10));
    expect(document.documentElement.style.getPropertyValue('--rh-primary')).toBe('#0f766e');

    // Now interleave App titlebar-theme toggle (35ms) with SettingsWorkspace handleSavePreview (5ms)
    const savePreviewBtn = await screen.findByTestId('preview-save-btn');
    fireEvent.click(screen.getByTestId('titlebar-theme'));
    fireEvent.click(savePreviewBtn);

    await waitFor(() => {
      expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
      expect(state.appearance.overrides?.['--rh-primary']).toBe('#0f766e');
    });
    expect(maxInFlight).toBe(1);
  });

  it('exercises VaultTab rotate/cleanup/importLegacy/refs and GeneralI18nTab reloadExternal & custom proxy', async () => {
    await SettingsApi.patch({
      caller: 'user',
      ops: [{ path: 'ui.locale', value: 'zh-CN' }],
    });
    const rotateSpy = vi.spyOn(VaultApi, 'rotate');
    const cleanupSpy = vi.spyOn(VaultApi, 'cleanupOrphans');
    const importSpy = vi.spyOn(VaultApi, 'importLegacy');
    const getRefsSpy = vi.spyOn(VaultApi, 'refs');
    const reloadSpy = vi.spyOn(I18nApi, 'reloadExternal').mockResolvedValue([
      { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
      { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
    ]);

    render(<App initialRoute="settings" />);
    fireEvent.click(await screen.findByTestId('settings-nav-vault', undefined, { timeout: 5000 }));

    const cleanupBtn = await screen.findByRole('button', { name: /清理未使用凭据|Clean Up Unused/i });
    fireEvent.click(cleanupBtn);
    await waitFor(() => expect(cleanupSpy).toHaveBeenCalledTimes(1));

    const importBtn = screen.getByRole('button', { name: /只读导入旧版|Import Legacy/i });
    fireEvent.click(importBtn);
    await waitFor(() => expect(importSpy).toHaveBeenCalledWith('data'));
    await screen.findByTestId('vault-status-alert');

    const refButtons = screen.getAllByRole('button', {
      name: /查看 .* 的引用关系|Inspect references for /i,
    });
    fireEvent.click(refButtons[0]);
    await waitFor(() => expect(getRefsSpy).toHaveBeenCalled());

    const rotateButtons = screen.getAllByRole('button', {
      name: /轮换 .* 的密钥|Rotate secret for /i,
    });
    fireEvent.click(rotateButtons[0]);
    await screen.findByTestId('vault-rotate-dialog');
    fireEvent.change(screen.getByTestId('vault-rotate-secret-input'), {
      target: { value: 'NewRotatedSecret_42!' },
    });
    fireEvent.click(screen.getByTestId('vault-rotate-confirm-btn'));
    await waitFor(() => expect(rotateSpy).toHaveBeenCalled());

    fireEvent.click(screen.getByTestId('settings-nav-general'));
    const reloadBtn = await screen.findByRole('button', { name: /重载 ~\/\.routehelm\/locales|Reload/i });
    fireEvent.click(reloadBtn);
    await waitFor(() => expect(reloadSpy).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByTestId('updater-proxy-mode-select'));
    const customOpt = await screen.findByRole('option', { name: /自定义代理地址|Custom Proxy/i });
    fireEvent.pointerDown(customOpt);
    fireEvent.mouseDown(customOpt);
    fireEvent.pointerUp(customOpt);
    fireEvent.mouseUp(customOpt);
    fireEvent.click(customOpt);
    const modal = await screen.findByTestId('hitl-diff-modal');
    expect(within(modal).getByTestId('hitl-approve-btn')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('hitl-approve-btn'));
    await screen.findByTestId('updater-custom-proxy-input');
  });

  it('validates legacy settings.json with export.refundTicketLocale cleanly and surfaces actionable errors when invalid', async () => {
    const legacySettings: Settings = {
      ...defaultSettings(),
      export: { refundTicketLocale: 'zh-CN' },
    };
    const getSpy = vi.spyOn(SettingsApi, 'get').mockResolvedValueOnce(legacySettings);

    const { unmount } = render(<App initialRoute="settings" />);
    await waitFor(
      () => {
        expect(getSpy).toHaveBeenCalledTimes(1);
      },
      { timeout: 5000 },
    );
    const validBadge = await screen.findByTestId('settings-schema-badge', undefined, {
      timeout: 5000,
    });
    expect(validBadge.textContent).toMatch(/配置校验正常|Config Valid/);
    expect(screen.queryByTestId('settings-schema-alert')).not.toBeInTheDocument();
    unmount();

    // When an invalid setting is present, Form view displays the exact failing field and jumps to JSON view on click
    const brokenSettings = {
      ...defaultSettings(),
      unknownBrokenField: true,
    } as unknown as Settings;
    getSpy.mockResolvedValueOnce(brokenSettings);

    render(<App initialRoute="settings" />);
    await waitFor(() => {
      expect(screen.getByTestId('settings-schema-badge').textContent).toMatch(
        /配置格式有误|Invalid Config/,
      );
    });
    expect(screen.getByTestId('settings-schema-error-hint').textContent).toContain(
      'Unknown top-level field: unknownBrokenField',
    );
    const alert = screen.getByTestId('settings-schema-alert');
    expect(alert.textContent).toContain('Unknown top-level field: unknownBrokenField');

    fireEvent.click(screen.getByTestId('settings-schema-jump-json'));
    await screen.findByTestId('settings-json-editor');
  });
});
