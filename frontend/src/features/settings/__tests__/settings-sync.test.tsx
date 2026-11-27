import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { I18nApi, SettingsApi } from '@/lib/bridge';
import { registerExternalLocale } from '@/lib/i18n';

describe('Settings Two-Way Sync, Hot Preview & HITL Gate', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('supports low-risk hot preview + Undo and blocks high-risk changes behind HitlDiffModal', async () => {
    render(<App initialRoute="settings" />);

    // 1. Trigger low-risk dark preset preview -> banner shows -> Undo restores light
    const darkPreset = await screen.findByTestId('preset-obsidian-charcoal-v2');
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
    const updatedJson = textarea.value.replace('"autonomy": "controlled"', '"autonomy": "hot-preview"');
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
      '"autonomy": "hot-preview"',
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
    await waitFor(() => {
      expect(document.documentElement.getAttribute('data-density')).toBe('compact');
    });

    // Preview B: dark preset
    fireEvent.click(screen.getByTestId('preset-obsidian-charcoal-v2'));
    await screen.findByTestId('hot-preview-banner');
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');

    // Preview C: change radius via JSON or Appearance preview -> simulate sequential preview via radius/teal
    const tealBtn = screen.getByRole('button', { name: /Apply Teal accent token/i });
    fireEvent.click(tealBtn);
    await waitFor(() => {
      expect(document.documentElement.style.getPropertyValue('--rh-primary')).toBe('#0d9488');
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
    fireEvent.click(await screen.findByTestId('view-mode-json'));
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
    await waitFor(() => {
      expect(getPackSpy).toHaveBeenCalledWith('ja-JP');
      expect(screen.getByTestId('settings-nav-appearance').textContent).toBe('外観とテーマ');
    });
  });
});
